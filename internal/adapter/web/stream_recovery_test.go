package web_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/sayaya1090/nerv/internal/adapter/web"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestStreamRecovery_SeqQueryReplaysMissedEventsWithoutDuplicates(t *testing.T) {
	t.Parallel()
	f := newStreamFixture(t, 0)

	// 1. Seed initial global event and connect to capture initial global seq cursor.
	if _, err := f.st.AppendGlobal(f.ctx, zone.Secure, ledger.Event{
		Type: ledger.SeatProvisioned,
		Data: json.RawMessage(`{"seat_id":"s1"}`),
	}); err != nil {
		t.Fatal(err)
	}

	code1, tk1 := f.ticket(f.srv.Token(), "secure")
	if code1 != http.StatusOK || tk1 == "" {
		t.Fatalf("ticket1 failed: code=%d", code1)
	}
	ws1, st1 := f.dial(tk1, f.ts.URL)
	if st1 != http.StatusSwitchingProtocols {
		t.Fatalf("dial1 failed: %d", st1)
	}
	if err := ws1.WriteJSON(map[string]any{"op": "resume", "after": map[string]int64{}}); err != nil {
		t.Fatal(err)
	}
	var ready1 struct {
		Type    string           `json:"type"`
		Seq     int64            `json:"seq"`
		Cursors map[string]int64 `json:"cursors"`
	}
	if err := ws1.ReadJSON(&ready1); err != nil {
		t.Fatalf("read initial stream.ready: %v", err)
	}
	if ready1.Type != "stream.ready" || ready1.Seq <= 0 || ready1.Cursors["global:secure"] != ready1.Seq {
		t.Fatalf("unexpected initial ready frame: %+v", ready1)
	}
	_ = ws1.Close()

	// 2. While disconnected, emit 2 new global events.
	if _, err := f.st.AppendGlobal(f.ctx, zone.Secure, ledger.Event{
		Type: ledger.SeatProvisioned,
		Data: json.RawMessage(`{"seat_id":"s2"}`),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.AppendGlobal(f.ctx, zone.Secure, ledger.Event{
		Type: ledger.SeatProvisioned,
		Data: json.RawMessage(`{"seat_id":"s3"}`),
	}); err != nil {
		t.Fatal(err)
	}

	// 3. Reconnect passing ?seq=<ready1.Seq> query parameter (empty resume after map).
	code2, tk2 := f.ticket(f.srv.Token(), "secure")
	if code2 != http.StatusOK || tk2 == "" {
		t.Fatalf("ticket2 failed: code=%d tk=%q", code2, tk2)
	}
	wsURL := fmt.Sprintf("ws%s/api/stream?ticket=%s&seq=%d", strings.TrimPrefix(f.ts.URL, "http"), tk2, ready1.Seq)
	h := http.Header{"Origin": []string{f.ts.URL}}
	ws2, _, err := websocket.DefaultDialer.Dial(wsURL, h)
	if err != nil {
		t.Fatalf("reconnect dial: %v", err)
	}
	defer ws2.Close()
	if err := ws2.WriteJSON(map[string]any{"op": "resume", "after": map[string]int64{}}); err != nil {
		t.Fatal(err)
	}

	_ = ws2.SetReadDeadline(time.Now().Add(3 * time.Second))
	var replayed []web.StreamEnvelope
	var ready2 struct {
		Type string `json:"type"`
		Seq  int64  `json:"seq"`
	}
	for {
		var raw json.RawMessage
		if err := ws2.ReadJSON(&raw); err != nil {
			t.Fatalf("read replayed frame: %v", err)
		}
		var probe struct {
			Type string `json:"type"`
		}
		_ = json.Unmarshal(raw, &probe)
		if probe.Type == "stream.ready" {
			_ = json.Unmarshal(raw, &ready2)
			break
		}
		var env web.StreamEnvelope
		if err := json.Unmarshal(raw, &env); err == nil {
			replayed = append(replayed, env)
		}
	}

	if len(replayed) != 2 {
		t.Fatalf("expected 2 missed events replayed via ?seq=%d, got %d (%+v)", ready1.Seq, len(replayed), replayed)
	}
	if replayed[0].Seq != ready1.Seq+1 || replayed[1].Seq != ready1.Seq+2 {
		t.Fatalf("unexpected replayed seqs: got [%d, %d], want [%d, %d]", replayed[0].Seq, replayed[1].Seq, ready1.Seq+1, ready1.Seq+2)
	}
	if ready2.Seq != ready1.Seq+2 {
		t.Fatalf("expected stream.ready seq=%d, got %d", ready1.Seq+2, ready2.Seq)
	}
}
