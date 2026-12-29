package web_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/adapter/web"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type gatedQueueDelegate struct {
	mu           sync.Mutex
	name         string
	started      chan string
	gates        map[string]chan struct{}
	activeBySeat map[string]int
	maxBySeat    map[string]int
	orderBySeat  map[string][]string
}

func newGatedQueueDelegate(name string) *gatedQueueDelegate {
	return &gatedQueueDelegate{
		name:         name,
		started:      make(chan string, 16),
		gates:        make(map[string]chan struct{}),
		activeBySeat: make(map[string]int),
		maxBySeat:    make(map[string]int),
		orderBySeat:  make(map[string][]string),
	}
}

func (d *gatedQueueDelegate) Name() string        { return d.name }
func (d *gatedQueueDelegate) ModelFamily() string { return "queue-test" }
func (d *gatedQueueDelegate) TemplateCapabilities() []archetype.Capability {
	return []archetype.Capability{archetype.CapRepoRead, archetype.CapCellWrite}
}
func (d *gatedQueueDelegate) Probe(context.Context) (port.ProbeResult, error) {
	return port.ProbeResult{Delegate: d.name, Healthy: true}, nil
}
func (d *gatedQueueDelegate) Execute(context.Context, port.ExecuteRequest) (port.RunOutput, error) {
	return port.RunOutput{}, nil
}
func (d *gatedQueueDelegate) Verify(context.Context, port.VerifyRequest) (port.RunOutput, error) {
	return port.RunOutput{}, nil
}
func (d *gatedQueueDelegate) Interrupt(context.Context, string) error { return nil }

func (d *gatedQueueDelegate) Consult(ctx context.Context, req port.ConsultRequest) (port.RunOutput, error) {
	caseKey := req.RunID
	for _, cid := range []string{"CASE-Q1", "CASE-Q2", "CASE-Q3", "CASE-OTHER", "CASE-427"} {
		if strings.HasPrefix(req.RunID, cid+"-") {
			caseKey = cid
			break
		}
	}
	d.mu.Lock()
	d.activeBySeat[req.SeatID]++
	if d.activeBySeat[req.SeatID] > d.maxBySeat[req.SeatID] {
		d.maxBySeat[req.SeatID] = d.activeBySeat[req.SeatID]
	}
	d.orderBySeat[req.SeatID] = append(d.orderBySeat[req.SeatID], caseKey)
	gate := d.gates[caseKey]
	d.mu.Unlock()

	d.started <- caseKey
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			d.mu.Lock()
			d.activeBySeat[req.SeatID]--
			d.mu.Unlock()
			return port.RunOutput{}, ctx.Err()
		}
	}

	d.mu.Lock()
	d.activeBySeat[req.SeatID]--
	d.mu.Unlock()
	return port.RunOutput{Text: "done " + caseKey}, nil
}

type noopCellProvider struct {
	root string
}

func (n noopCellProvider) CreateWorkCell(context.Context, string, string, zone.Zone, string) (port.Cell, error) {
	return port.Cell{Path: n.root, Zone: zone.Secure, Kind: port.CellWork}, nil
}
func (n noopCellProvider) CommitWorkCell(_ context.Context, c port.Cell, _ string) (port.Cell, bool, error) {
	return c, false, nil
}
func (n noopCellProvider) CreateVerifyCell(_ context.Context, c port.Cell) (port.Cell, error) {
	return c, nil
}
func (n noopCellProvider) CreateIntegrationCell(context.Context, string, string) (port.Cell, error) {
	return port.Cell{Path: n.root, Zone: zone.Secure, Kind: port.CellIntegration}, nil
}
func (n noopCellProvider) MergeIntoIntegration(context.Context, port.Cell, string, string) (string, error) {
	return "", nil
}
func (n noopCellProvider) AdvanceBranch(context.Context, string, string) error { return nil }
func (n noopCellProvider) TreeHash(context.Context, string) (string, error)    { return "hash", nil }
func (n noopCellProvider) Cleanup(context.Context, port.Cell) error            { return nil }

type alwaysCompleteJudge struct{}

func (alwaysCompleteJudge) Judge(context.Context, string, any) (port.Judgment, error) {
	return port.Judgment{Verdict: "complete"}, nil
}

func TestSeatCaseQueueSerializesSameSeatAndRunsOtherSeatsInParallel(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	del := newGatedQueueDelegate("codex")
	gateQ1 := make(chan struct{})
	gateQ2 := make(chan struct{})
	gateOther := make(chan struct{})
	del.gates["CASE-Q1"] = gateQ1
	del.gates["CASE-Q2"] = gateQ2
	del.gates["CASE-OTHER"] = gateOther

	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, ApprovedForSecure: true, Harnesses: []string{"codex"}, BaseURL: "https://gw.local/v1", FallbackModel: "m1"}
	svc := app.NewService(st, declass.New()).
		WithExecutionEngine(noopCellProvider{root: t.TempDir()}, nil, map[string]port.DelegateAdapter{"codex": del}).
		WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true })
	svc.WithEndpoints([]zone.EndpointProfile{ep})
	svc.WithJudges(map[zone.Zone]port.JudgmentProvider{zone.Secure: alwaysCompleteJudge{}})

	for _, seatID := range []string{"seat-a", "seat-b"} {
		if err := svc.ProvisionSeat(ctx, archetype.Seat{
			SeatID: seatID, ArchetypeID: archetype.CodeReadOnly, Zone: zone.Secure,
			EndpointProfile: "local", Delegate: "codex", Model: "m1", AllowedNamespaces: []string{"services/**"},
		}, ep); err != nil {
			t.Fatal(err)
		}
	}

	srv, err := web.NewServer(svc, st, web.Config{
		SessionToken: "mgr-tok",
		OpenToken:    "open-tok",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	doReq := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://127.0.0.1:8570"+path, bytes.NewBufferString(body))
		r.Host = "127.0.0.1:8570"
		r.Header.Set("Authorization", "Bearer mgr-tok")
		if body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, r)
		return rec
	}

	waitStarted := func(want string) {
		t.Helper()
		select {
		case got := <-del.started:
			if got != want {
				t.Fatalf("expected %s to start next, got %s", want, got)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("timed out waiting for %s to start", want)
		}
	}

	// 1. Start CASE-Q1 on seat-a.
	if rec := doReq(http.MethodPost, "/api/cases", `{"case_id":"CASE-Q1","goal":"CASE-Q1 첫 작업","zone":"secure","assigned_seat":"seat-a","auto_investigate":true}`); rec.Code != http.StatusCreated {
		t.Fatalf("create CASE-Q1: %d %s", rec.Code, rec.Body.String())
	}
	waitStarted("CASE-Q1")

	// 2. While seat-a is busy, create CASE-Q2 and CASE-Q3 on seat-a.
	if rec := doReq(http.MethodPost, "/api/cases", `{"case_id":"CASE-Q2","goal":"CASE-Q2 두 번째 작업","zone":"secure","assigned_seat":"seat-a","auto_investigate":true}`); rec.Code != http.StatusCreated {
		t.Fatalf("create CASE-Q2: %d %s", rec.Code, rec.Body.String())
	}
	if rec := doReq(http.MethodPost, "/api/cases", `{"case_id":"CASE-Q3","goal":"CASE-Q3 세 번째 작업","zone":"secure","assigned_seat":"seat-a","auto_investigate":true}`); rec.Code != http.StatusCreated {
		t.Fatalf("create CASE-Q3: %d %s", rec.Code, rec.Body.String())
	}

	// 3. Verify CASE-Q2 and CASE-Q3 are queued (NOT at_risk / blocked_on_decision / coordinating).
	casesRec := doReq(http.MethodGet, "/api/cases?zone=secure", "")
	if casesRec.Code != http.StatusOK {
		t.Fatalf("GET /api/cases: %d %s", casesRec.Code, casesRec.Body.String())
	}
	var casesPayload struct {
		Cases []struct {
			CaseID        string `json:"case_id"`
			State         string `json:"state"`
			Queued        bool   `json:"queued"`
			QueuePosition int    `json:"queue_position"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(casesRec.Body.Bytes(), &casesPayload); err != nil {
		t.Fatal(err)
	}
	byID := make(map[string]struct {
		state string
		q     bool
		pos   int
	})
	for _, c := range casesPayload.Cases {
		byID[c.CaseID] = struct {
			state string
			q     bool
			pos   int
		}{c.State, c.Queued, c.QueuePosition}
	}
	if !byID["CASE-Q2"].q || byID["CASE-Q2"].pos != 1 || byID["CASE-Q2"].state != string(caseflow.Investigating) {
		t.Fatalf("expected CASE-Q2 queued #1 in investigating, got %+v", byID["CASE-Q2"])
	}
	if !byID["CASE-Q3"].q || byID["CASE-Q3"].pos != 2 || byID["CASE-Q3"].state != string(caseflow.Investigating) {
		t.Fatalf("expected CASE-Q3 queued #2 in investigating, got %+v", byID["CASE-Q3"])
	}

	// 4. Duplicate solve request on queued CASE-Q2 must be rejected with 409 Conflict.
	if dupRec := doReq(http.MethodPost, "/api/cases/CASE-Q2/solve", `{}`); dupRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict for duplicate solve on queued CASE-Q2, got %d %s", dupRec.Code, dupRec.Body.String())
	}

	// 5. Creating CASE-OTHER on seat-b must start immediately in parallel while seat-a is busy.
	if rec := doReq(http.MethodPost, "/api/cases", `{"case_id":"CASE-OTHER","goal":"CASE-OTHER 다른 에이전트 작업","zone":"secure","assigned_seat":"seat-b","auto_investigate":true}`); rec.Code != http.StatusCreated {
		t.Fatalf("create CASE-OTHER: %d %s", rec.Code, rec.Body.String())
	}
	waitStarted("CASE-OTHER")
	close(gateOther)

	// 6. Release CASE-Q1 -> CASE-Q2 must start next automatically; release CASE-Q2 -> CASE-Q3 must start next.
	close(gateQ1)
	waitStarted("CASE-Q2")
	close(gateQ2)
	waitStarted("CASE-Q3")

	// Wait for CASE-Q3 to reach Verified.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		c3, lErr := svc.LoadCase(ctx, "CASE-Q3")
		if lErr == nil && c3.State == caseflow.Verified {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	c3, err := svc.LoadCase(ctx, "CASE-Q3")
	if err != nil || c3.State != caseflow.Verified {
		t.Fatalf("expected CASE-Q3 to complete as verified, got %+v (err=%v)", c3, err)
	}

	del.mu.Lock()
	defer del.mu.Unlock()
	for id, want := range map[string]string{"CASE-Q1": "accepted,dispatch,started", "CASE-Q2": "queued,dispatch,started"} {
		evs, err := st.ReadCase(ctx, id, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range app.DispatchHistory(evs) {
			if d.Actor != "coordinator" {
				t.Fatal(d)
			}
			t.Logf("%s %s %s %s %s %s pos=%d %s", id, d.At.Format(time.RFC3339Nano), d.Actor, d.Source, d.Request, d.Phase, d.Position, d.Run)
		}
		var phases []string
		var request string
		for _, e := range evs {
			if e.Type != ledger.CaseDispatch {
				continue
			}
			var d app.CaseDispatch
			if err := json.Unmarshal(e.Data, &d); err != nil {
				t.Fatal(err)
			}
			if d.Source != "assignment" || e.TS.IsZero() || d.Request == "" || request != "" && d.Request != request || d.Phase == "started" && d.Run == "" || d.Phase == "queued" && d.Position != 1 {
				t.Fatal(e, d)
			}
			request = d.Request
			phases = append(phases, d.Phase)
		}
		if strings.Join(phases, ",") != want {
			t.Fatal(id, phases)
		}
	}
	if del.maxBySeat["seat-a"] != 1 {
		t.Fatalf("expected max concurrency 1 on seat-a, got %d", del.maxBySeat["seat-a"])
	}
	if !slices.Equal(del.orderBySeat["seat-a"], []string{"CASE-Q1", "CASE-Q2", "CASE-Q3"}) {
		t.Fatalf("expected FIFO order on seat-a, got %v", del.orderBySeat["seat-a"])
	}
}

func TestSeatQueuePersistsAcrossShutdownAndResumesOnStartup(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	del := newGatedQueueDelegate("codex")
	gateQ1 := make(chan struct{})
	del.gates["CASE-Q1"] = gateQ1

	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, ApprovedForSecure: true, Harnesses: []string{"codex"}, BaseURL: "https://gw.local/v1", FallbackModel: "m1"}
	svc := app.NewService(st, declass.New()).
		WithExecutionEngine(noopCellProvider{root: t.TempDir()}, nil, map[string]port.DelegateAdapter{"codex": del}).
		WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true })
	svc.WithEndpoints([]zone.EndpointProfile{ep})
	svc.WithJudges(map[zone.Zone]port.JudgmentProvider{zone.Secure: alwaysCompleteJudge{}})

	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "seat-a", ArchetypeID: archetype.CodeReadOnly, Zone: zone.Secure,
		EndpointProfile: "local", Delegate: "codex", Model: "m1", AllowedNamespaces: []string{"services/**"},
	}, ep); err != nil {
		t.Fatal(err)
	}

	srv1, err := web.NewServer(svc, st, web.Config{SessionToken: "mgr-tok", OpenToken: "open-tok"})
	if err != nil {
		t.Fatal(err)
	}

	doReq := func(srv *web.Server, method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "http://127.0.0.1"+path, bytes.NewBufferString(body))
		req.Header.Set("X-Nerv-Token", "mgr-tok")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}
	waitStarted := func(want string) {
		t.Helper()
		select {
		case got := <-del.started:
			if got != want {
				t.Fatalf("expected %s to start, got %s", want, got)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out waiting for %s to start", want)
		}
	}

	// 1. Start CASE-Q1 (blocked on gateQ1) and enqueue CASE-Q2, CASE-Q3 behind it.
	if rec := doReq(srv1, http.MethodPost, "/api/cases", `{"case_id":"CASE-Q1","goal":"Q1","zone":"secure","assigned_seat":"seat-a","auto_investigate":true}`); rec.Code != http.StatusCreated {
		t.Fatalf("create CASE-Q1: %d %s", rec.Code, rec.Body.String())
	}
	waitStarted("CASE-Q1")
	if rec := doReq(srv1, http.MethodPost, "/api/cases", `{"case_id":"CASE-Q2","goal":"Q2","zone":"secure","assigned_seat":"seat-a","auto_investigate":true}`); rec.Code != http.StatusCreated {
		t.Fatalf("create CASE-Q2: %d %s", rec.Code, rec.Body.String())
	}
	if rec := doReq(srv1, http.MethodPost, "/api/cases", `{"case_id":"CASE-Q3","goal":"Q3","zone":"secure","assigned_seat":"seat-a","auto_investigate":true}`); rec.Code != http.StatusCreated {
		t.Fatalf("create CASE-Q3: %d %s", rec.Code, rec.Body.String())
	}
	// Also create a manual case (auto_investigate=false) that must NOT be auto-resumed.
	if rec := doReq(srv1, http.MethodPost, "/api/cases", `{"case_id":"CASE-MANUAL","goal":"Manual","zone":"secure","assigned_seat":"seat-a","auto_investigate":false}`); rec.Code != http.StatusCreated {
		t.Fatalf("create CASE-MANUAL: %d %s", rec.Code, rec.Body.String())
	}

	// 2. Shut down srv1 while CASE-Q1 is running and CASE-Q2/CASE-Q3 are queued.
	srv1.Close()

	// Remove gate so restarted server can complete all resumed cases.
	del.mu.Lock()
	delete(del.gates, "CASE-Q1")
	del.orderBySeat["seat-a"] = nil
	del.mu.Unlock()

	// 3. Start srv2 and invoke ResumeShutdownPausedCases.
	srv2, err := web.NewServer(svc, st, web.Config{SessionToken: "mgr-tok", OpenToken: "open-tok"})
	if err != nil {
		t.Fatal(err)
	}
	defer srv2.Close()

	resumed := srv2.ResumeShutdownPausedCases(ctx)
	if resumed != 3 {
		t.Fatalf("expected 3 cases resumed (1 running + 2 queued), got %d", resumed)
	}

	// Wait for CASE-Q1, CASE-Q2, CASE-Q3 to all reach Verified.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		allDone := true
		for _, id := range []string{"CASE-Q1", "CASE-Q2", "CASE-Q3"} {
			c, lErr := svc.LoadCase(ctx, id)
			if lErr != nil || c == nil || c.State != caseflow.Verified {
				allDone = false
				break
			}
		}
		if allDone {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	for _, id := range []string{"CASE-Q1", "CASE-Q2", "CASE-Q3"} {
		c, lErr := svc.LoadCase(ctx, id)
		if lErr != nil || c == nil || c.State != caseflow.Verified {
			t.Fatalf("expected %s to complete as verified after restart resume, got %+v (err=%v)", id, c, lErr)
		}
	}
	// CASE-MANUAL must remain untouched in Investigating.
	manual, err := svc.LoadCase(ctx, "CASE-MANUAL")
	if err != nil || manual == nil || manual.State != caseflow.Investigating {
		t.Fatalf("expected CASE-MANUAL to remain investigating (not auto-resumed), got %+v (err=%v)", manual, err)
	}
}
