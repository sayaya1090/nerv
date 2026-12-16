package web_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/adapter/web"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

type streamFixture struct {
	svc *app.Service
	t   *testing.T
	st  *jsonl.Store
	srv *web.Server
	ts  *httptest.Server
	ctx context.Context
}

func newStreamFixture(t *testing.T, ttl time.Duration) *streamFixture {
	t.Helper()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, declass.New())
	srv, err := web.NewServer(svc, st, web.Config{SSEPollPeriod: 20 * time.Millisecond, StreamTicketTTL: ttl})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)
	return &streamFixture{svc: svc, t: t, st: st, srv: srv, ts: ts, ctx: context.Background()}
}

func (f *streamFixture) openCase(id string, z zone.Zone) {
	f.t.Helper()
	if _, err := f.st.AppendCase(f.ctx, id, ledger.Event{Type: ledger.CaseOpened, CaseID: id, Zone: z,
		Actor: ledger.Actor{Kind: "manager", ID: "test"}, Data: json.RawMessage(`{"goal":"g"}`)}); err != nil {
		f.t.Fatal(err)
	}
}

func (f *streamFixture) move(id string, z zone.Zone, from, to string) {
	f.t.Helper()
	data, _ := json.Marshal(map[string]any{"from": from, "to": to, "reason": "secret internal reasoning"})
	if _, err := f.st.AppendCase(f.ctx, id, ledger.Event{Type: ledger.HillMoved, CaseID: id, Zone: z,
		Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: data}); err != nil {
		f.t.Fatal(err)
	}
}

func (f *streamFixture) ticket(token, z string) (int, string) {
	f.t.Helper()
	req, _ := http.NewRequest(http.MethodPost, f.ts.URL+"/api/stream/ticket?zone="+z, nil)
	req.Header.Set("X-Nerv-Token", token)
	req.Header.Set("Origin", f.ts.URL)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer res.Body.Close()
	var body struct {
		Ticket string `json:"ticket"`
	}
	_ = json.NewDecoder(res.Body).Decode(&body)
	return res.StatusCode, body.Ticket
}

func (f *streamFixture) dial(ticket, origin string) (*websocket.Conn, int) {
	f.t.Helper()
	h := http.Header{}
	if origin != "" {
		h.Set("Origin", origin)
	}
	wsURL := "ws" + strings.TrimPrefix(f.ts.URL, "http") + "/api/stream?ticket=" + ticket
	conn, res, err := websocket.DefaultDialer.Dial(wsURL, h)
	if err != nil {
		if res != nil {
			return nil, res.StatusCode
		}
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { conn.Close() })
	return conn, http.StatusSwitchingProtocols
}

// connect obtains a ticket, upgrades, sends resume, and waits for stream.ready.
func (f *streamFixture) connect(token, z string, after map[string]int64) *websocket.Conn {
	f.t.Helper()
	code, tk := f.ticket(token, z)
	if code != http.StatusOK {
		f.t.Fatalf("ticket status %d", code)
	}
	conn, st := f.dial(tk, f.ts.URL)
	if st != http.StatusSwitchingProtocols {
		f.t.Fatalf("upgrade status %d", st)
	}
	if after == nil {
		after = map[string]int64{}
	}
	if err := conn.WriteJSON(map[string]any{"op": "resume", "after": after}); err != nil {
		f.t.Fatal(err)
	}
	for {
		env := readEnv(f.t, conn, 3*time.Second)
		if env.Type == "stream.ready" {
			return conn
		}
	}
}

func readEnv(t *testing.T, conn *websocket.Conn, wait time.Duration) web.StreamEnvelope {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(wait))
	var env web.StreamEnvelope
	if err := conn.ReadJSON(&env); err != nil {
		t.Fatalf("read envelope: %v", err)
	}
	return env
}

// collect reads envelopes until pred matches or the deadline elapses; returns everything seen.
func collect(conn *websocket.Conn, wait time.Duration, pred func(web.StreamEnvelope) bool) ([]web.StreamEnvelope, bool) {
	var seen []web.StreamEnvelope
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		_ = conn.SetReadDeadline(deadline)
		var env web.StreamEnvelope
		if err := conn.ReadJSON(&env); err != nil {
			return seen, false
		}
		seen = append(seen, env)
		if pred(env) {
			return seen, true
		}
	}
	return seen, false
}

func TestStreamDeliversCaseLedgerChangesFromOtherWriters(t *testing.T) {
	t.Parallel()
	f := newStreamFixture(t, 0)
	f.openCase("CASE-S1", zone.Secure)
	conn := f.connect(f.srv.Token(), "secure", nil)

	// A different writer (CLI / execution engine) appends to the CASE ledger — previously invisible to SSE.
	f.move("CASE-S1", zone.Secure, "cell_running", "gate_checking")
	seen, ok := collect(conn, 3*time.Second, func(e web.StreamEnvelope) bool { return e.Type == "hill.moved" })
	if !ok {
		t.Fatalf("hill.moved not delivered; saw %+v", seen)
	}
	env := seen[len(seen)-1]
	if env.Stream != "case:CASE-S1" || env.CaseID != "CASE-S1" || env.Zone != zone.Secure || env.Seq <= 0 {
		t.Fatalf("unexpected envelope %+v", env)
	}
	if env.Data["from"] != "cell_running" || env.Data["to"] != "gate_checking" {
		t.Fatalf("missing whitelisted data: %+v", env.Data)
	}
	if _, leaked := env.Data["reason"]; leaked {
		t.Fatalf("free-text field must not be streamed: %+v", env.Data)
	}

	// A case created after connecting is picked up, including its case.opened.
	f.openCase("CASE-S2", zone.Secure)
	if seen, ok := collect(conn, 3*time.Second, func(e web.StreamEnvelope) bool { return e.Type == "case.opened" && e.CaseID == "CASE-S2" }); !ok {
		t.Fatalf("new case not delivered; saw %+v", seen)
	}
}

func TestStreamOpenViewerNeverReceivesSecureOrDecisionEvents(t *testing.T) {
	t.Parallel()
	f := newStreamFixture(t, 0)
	f.openCase("CASE-SEC", zone.Secure)
	f.openCase("CASE-OPN", zone.Open)

	if code, _ := f.ticket(f.srv.OpenToken(), "secure"); code != http.StatusForbidden {
		t.Fatalf("viewer must not obtain a secure ticket, got %d", code)
	}
	conn := f.connect(f.srv.OpenToken(), "open", nil)

	f.move("CASE-SEC", zone.Secure, "cell_running", "gate_checking")
	dec, _ := json.Marshal(map[string]any{"decision_id": "dec_hidden_1", "kind": "declassify"})
	if _, err := f.st.AppendCase(f.ctx, "CASE-OPN", ledger.Event{Type: ledger.DecisionRequested, CaseID: "CASE-OPN", Zone: zone.Open,
		Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: dec}); err != nil {
		t.Fatal(err)
	}
	f.move("CASE-OPN", zone.Open, "investigating", "coordinating")

	seen, ok := collect(conn, 3*time.Second, func(e web.StreamEnvelope) bool { return e.Type == "hill.moved" && e.CaseID == "CASE-OPN" })
	if !ok {
		t.Fatalf("open case event not delivered; saw %+v", seen)
	}
	for _, e := range seen {
		if e.CaseID == "CASE-SEC" || e.Zone == zone.Secure || strings.HasPrefix(e.Type, "decision.") || strings.Contains(e.Stream, "secure") {
			t.Fatalf("open viewer received forbidden event %+v", e)
		}
	}
}

func TestStreamRejectsBadOriginReusedAndExpiredTickets(t *testing.T) {
	t.Parallel()
	f := newStreamFixture(t, 80*time.Millisecond)

	_, tk := f.ticket(f.srv.Token(), "secure")
	if _, code := f.dial(tk, ""); code != http.StatusForbidden {
		t.Fatalf("missing Origin must be rejected, got %d", code)
	}
	_, tk = f.ticket(f.srv.Token(), "secure")
	if _, code := f.dial(tk, "http://evil.example"); code != http.StatusForbidden {
		t.Fatalf("cross-site Origin must be rejected, got %d", code)
	}
	_, tk = f.ticket(f.srv.Token(), "secure")
	if _, code := f.dial(tk, f.ts.URL); code != http.StatusSwitchingProtocols {
		t.Fatalf("valid ticket must upgrade, got %d", code)
	}
	if _, code := f.dial(tk, f.ts.URL); code != http.StatusUnauthorized {
		t.Fatalf("reused ticket must be rejected, got %d", code)
	}
	_, tk = f.ticket(f.srv.Token(), "secure")
	time.Sleep(150 * time.Millisecond)
	if _, code := f.dial(tk, f.ts.URL); code != http.StatusUnauthorized {
		t.Fatalf("expired ticket must be rejected, got %d", code)
	}
	if _, code := f.dial("", f.ts.URL); code != http.StatusUnauthorized {
		t.Fatalf("missing ticket must be rejected, got %d", code)
	}
	// Tickets themselves require a session token.
	if code, _ := f.ticket("bogus", "secure"); code != http.StatusUnauthorized {
		t.Fatalf("ticket without valid session token must be 401, got %d", code)
	}
}

func TestStreamResumeReplaysMissedEvents(t *testing.T) {
	t.Parallel()
	f := newStreamFixture(t, 0)
	f.openCase("CASE-R", zone.Secure)
	conn := f.connect(f.srv.Token(), "secure", nil)
	f.move("CASE-R", zone.Secure, "triage", "investigating")
	seen, ok := collect(conn, 3*time.Second, func(e web.StreamEnvelope) bool { return e.Type == "hill.moved" })
	if !ok {
		t.Fatalf("first move not delivered: %+v", seen)
	}
	last := seen[len(seen)-1].Seq
	conn.Close()

	// Missed while disconnected.
	f.move("CASE-R", zone.Secure, "investigating", "coordinating")
	f.move("CASE-R", zone.Secure, "coordinating", "pact_drafted")

	// Replayed events arrive before stream.ready.
	conn3code, tk := f.ticket(f.srv.Token(), "secure")
	if conn3code != http.StatusOK {
		t.Fatal(conn3code)
	}
	conn3, _ := f.dial(tk, f.ts.URL)
	_ = conn3.WriteJSON(map[string]any{"op": "resume", "after": map[string]int64{"case:CASE-R": last}})
	var tos []string
	for {
		e := readEnv(t, conn3, 3*time.Second)
		if e.Type == "stream.ready" {
			break
		}
		if e.Type == "hill.moved" {
			tos = append(tos, e.Data["to"].(string))
		}
	}
	if strings.Join(tos, ",") != "coordinating,pact_drafted" {
		t.Fatalf("resume replay mismatch: %v", tos)
	}

	// Resuming a stream the subscriber can no longer see yields stream.resync instead of data.
	_, tk = f.ticket(f.srv.OpenToken(), "open")
	conn4, _ := f.dial(tk, f.ts.URL)
	_ = conn4.WriteJSON(map[string]any{"op": "resume", "after": map[string]int64{"case:CASE-R": 0}})
	var gotResync bool
	for {
		e := readEnv(t, conn4, 3*time.Second)
		if e.Type == "stream.ready" {
			break
		}
		if e.Type == "hill.moved" || e.CaseID == "CASE-R" {
			t.Fatalf("open viewer must not get secure replay: %+v", e)
		}
		if e.Type == "stream.resync" {
			gotResync = true
		}
	}
	if !gotResync {
		t.Fatal("expected stream.resync for an invisible resumed stream")
	}
}

func (f *streamFixture) appendCase(id string, z zone.Zone, typ ledger.Type, data map[string]any) {
	f.t.Helper()
	raw, _ := json.Marshal(data)
	if _, err := f.st.AppendCase(f.ctx, id, ledger.Event{Type: typ, CaseID: id, Zone: z,
		Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: raw}); err != nil {
		f.t.Fatal(err)
	}
}

// Review P1 (88bb72f): REST hides secure tasks inside an open case (projectPactForZone); the stream must apply the
// same task visibility instead of trusting the case zone alone.
func TestStreamOpenViewerNeverReceivesSecureTaskEventsInsideOpenCase(t *testing.T) {
	t.Parallel()
	f := newStreamFixture(t, 0)
	f.openCase("CASE-MIX", zone.Open)
	f.appendCase("CASE-MIX", zone.Open, ledger.PactDrafted, map[string]any{"pact_id": "pact_mix", "pact": map[string]any{
		"pact_id": "pact_mix", "case_id": "CASE-MIX",
		"tasks": []map[string]any{{"task_id": "t_open", "zone": "open"}, {"task_id": "t_sec", "zone": "secure"}},
	}})
	viewer := f.connect(f.srv.OpenToken(), "open", nil)
	manager := f.connect(f.srv.Token(), "secure", nil)

	f.appendCase("CASE-MIX", zone.Open, ledger.CellCompleted, map[string]any{"task_id": "t_sec", "seat_id": "secure-seat"})
	f.appendCase("CASE-MIX", zone.Open, ledger.GateEvaluated, map[string]any{"scope": "task", "task_id": "t_sec", "receipt_id": "rcpt_sec", "passed": true})
	f.appendCase("CASE-MIX", zone.Open, ledger.CellCompleted, map[string]any{"seat_id": "secure-seat"}) // task-less: fail closed
	f.appendCase("CASE-MIX", zone.Open, ledger.GateEvaluated, map[string]any{"scope": "task", "task_id": "t_open", "receipt_id": "rcpt_open", "passed": true})

	seen, ok := collect(viewer, 3*time.Second, func(e web.StreamEnvelope) bool { return e.Type == "gate.evaluated" && e.Data["task_id"] == "t_open" })
	if !ok {
		t.Fatalf("open task gate not delivered; saw %+v", seen)
	}
	for _, e := range seen {
		if e.Data["task_id"] == "t_sec" || e.Data["seat_id"] == "secure-seat" || e.Data["receipt_id"] == "rcpt_sec" {
			t.Fatalf("open viewer received secure task event %+v", e)
		}
		if _, has := e.Data["receipt_id"]; has {
			t.Fatalf("receipt IDs are not exposed to open viewers by REST either: %+v", e)
		}
	}
	// The manager still sees everything.
	if seen, ok := collect(manager, 3*time.Second, func(e web.StreamEnvelope) bool { return e.Data["task_id"] == "t_sec" && e.Type == "gate.evaluated" }); !ok {
		t.Fatalf("manager must receive secure task gate; saw %+v", seen)
	}
}

// Review P2 (88bb72f): with many cases the resume frame built from stream.ready cursors exceeds the server's 4KB
// client-frame limit and the server closes the socket before stream.ready. Clients must then fall back to an empty
// resume (+ REST resync), which this test shows the server accepts.
func TestStreamOversizedResumeIsRejectedButEmptyResumeRecovers(t *testing.T) {
	t.Parallel()
	f := newStreamFixture(t, 0)
	for i := 0; i < 260; i++ {
		f.openCase(fmt.Sprintf("CASE-BULK-%04d", i), zone.Secure)
	}
	_, tk := f.ticket(f.srv.Token(), "secure")
	conn, _ := f.dial(tk, f.ts.URL)
	_ = conn.WriteJSON(map[string]any{"op": "resume", "after": map[string]int64{}})
	var ready struct {
		Type    string           `json:"type"`
		Cursors map[string]int64 `json:"cursors"`
	}
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	if err := conn.ReadJSON(&ready); err != nil || ready.Type != "stream.ready" {
		t.Fatalf("expected stream.ready, got %+v err=%v", ready, err)
	}
	conn.Close()
	hello, _ := json.Marshal(map[string]any{"op": "resume", "after": ready.Cursors})
	if len(hello) <= 4096 {
		t.Fatalf("fixture too small: resume frame is %d bytes", len(hello))
	}

	_, tk = f.ticket(f.srv.Token(), "secure")
	big, _ := f.dial(tk, f.ts.URL)
	_ = big.WriteMessage(websocket.TextMessage, hello)
	_ = big.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, msg, err := big.ReadMessage(); err == nil {
		t.Fatalf("oversized resume must close the socket before stream.ready, got %s", msg)
	}

	again := f.connect(f.srv.Token(), "secure", map[string]int64{})
	_ = again
}

func TestIdleConnectionsDoNotReadLedgers(t *testing.T) {
	t.Parallel()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	counted := &countingLedgerStore{Store: st}
	srv, err := web.NewServer(app.NewService(counted, declass.New()), counted, web.Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	ts := httptest.NewServer(srv)
	defer ts.Close()
	f := &streamFixture{t: t, st: st, srv: srv, ts: ts, ctx: context.Background()}
	f.openCase("CASE-IDLE", zone.Secure)
	left := f.connect(srv.Token(), "secure", nil)
	right := f.connect(srv.Token(), "secure", nil)
	counted.resetReadCaseCount()
	time.Sleep(650 * time.Millisecond) // longer than the former 500ms idle scan
	if n := counted.getReadCaseCount(); n != 0 {
		t.Fatalf("idle case reads: %d", n)
	}
	f.move("CASE-IDLE", zone.Secure, "triage", "investigating")
	for _, ws := range []*websocket.Conn{left, right} {
		if env := readEnv(t, ws, time.Second); env.Type != string(ledger.HillMoved) {
			t.Fatalf("unexpected frame: %+v", env)
		}
	}
}

func TestResidentSessionChangesWakeSeatView(t *testing.T) {
	t.Parallel()
	f := newStreamFixture(t, time.Minute)
	conn := f.connect(f.srv.Token(), "secure", nil)
	for _, live := range []bool{true, false} {
		f.svc.SetResidentSession(zone.Secure, "agent", "chat", live)
		if _, ok := collect(conn, 2*time.Second, func(e web.StreamEnvelope) bool { return e.Type == "seat.sessions.changed" }); !ok {
			t.Fatalf("missing worker transition to running=%v", live)
		}
		if got := f.svc.ResidentSessions(zone.Secure)["agent"]; (len(got) == 1 && got[0] == "chat") != live {
			t.Fatalf("running=%v, got %v", live, got)
		}
		if got := f.svc.ResidentSessions(zone.Open); len(got) != 0 {
			t.Fatalf("secure session visible in open zone: %v", got)
		}
	}
}
