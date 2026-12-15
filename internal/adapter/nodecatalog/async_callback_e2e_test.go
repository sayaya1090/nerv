package nodecatalog

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestCatalogAsyncCallbackPushAndNonBlockingPollMTLS(t *testing.T) {
	dir := t.TempDir()
	caPath, certAPath, keyAPath, certBPath, keyBPath := makePairingTestCerts(t, dir)

	cfgAPath := filepath.Join(dir, "nodes-a.json")
	cfgBPath := filepath.Join(dir, "nodes-b.json")
	rawA, _ := json.Marshal(config{ID: "node-a", Listen: "127.0.0.1:0", Cert: certAPath, Key: keyAPath, CA: caPath})
	rawB, _ := json.Marshal(config{ID: "node-b", Listen: "127.0.0.1:0", Cert: certBPath, Key: keyBPath, CA: caPath})
	_ = os.WriteFile(cfgAPath, rawA, 0o600)
	_ = os.WriteFile(cfgBPath, rawB, 0o600)

	catA, err := Load(cfgAPath, func(context.Context, Peer) ([]Seat, error) { return nil, nil })
	if err != nil {
		t.Fatal(err)
	}
	catB, err := Load(cfgBPath, func(context.Context, Peer) ([]Seat, error) {
		return []Seat{{ID: "staging-qa", Role: "스테이징 검증", Environment: "staging", Handoff: true}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := catB.EnableHandoffs(filepath.Join(dir, "handoffs-b"), func(_ context.Context, req port.RemoteRequest) (string, error) {
		return "draft:" + req.Request, nil
	}); err != nil {
		t.Fatal(err)
	}

	gotReplyCh := make(chan port.RemoteReply, 2)
	catA.SetRemoteReplyHandler(func(_ context.Context, reply port.RemoteReply) {
		gotReplyCh <- reply
	})

	srvA := httptest.NewUnstartedServer(catA)
	srvA.TLS = catA.TLSConfig()
	srvA.StartTLS()
	defer srvA.Close()

	srvB := httptest.NewUnstartedServer(catB)
	srvB.TLS = catB.TLSConfig()
	srvB.StartTLS()
	defer srvB.Close()

	// Mutual pairing with real HTTPS URLs for both A and B.
	if err := catB.UpsertPeer(Peer{
		ID:         "node-a",
		URL:        srvA.URL,
		CertSHA256: catA.localCertSHA256,
		Zone:       zone.Secure,
		Project:    "ws-nerv",
		Publish:    []Publication{{Seat: "staging-qa", Role: "스테이징 검증", Environment: "staging", Handoff: true}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := catA.UpsertPeer(Peer{
		ID:           "node-b",
		URL:          srvB.URL,
		CertSHA256:   catB.localCertSHA256,
		Zone:         zone.Secure,
		Project:      "ws-nerv",
		SendHandoffs: true,
	}); err != nil {
		t.Fatal(err)
	}

	ctx := t.Context()
	task := port.RemoteRequest{
		Fingerprint: catB.localCertSHA256,
		ID:          "peer-push-1",
		Parent:      "CASE-235",
		Seat:        "staging-qa",
		Project:     "ws-nerv",
		Zone:        zone.Secure,
		Request:     "run staging checks",
		Expected:    "pass/fail summary",
		Expires:     time.Now().Add(24 * time.Hour),
	}

	// 1. Synchronous Submit succeeds immediately.
	if res, err := catA.Submit(ctx, "node-b", task); err != nil || res.Status != "pending" {
		t.Fatalf("Submit: res=%+v err=%v", res, err)
	}

	// 2. Non-blocking Poll while still pending returns done=false immediately.
	if _, done, err := catA.Poll(ctx, "node-b", task); err != nil || done {
		t.Fatalf("expected non-blocking Poll to return done=false while pending, done=%v err=%v", done, err)
	}

	// 3. Approve + Release on B triggers asynchronous mTLS Push callback to A.
	if err := catB.Decide(ctx, zone.Secure, "node-a", task.ID, "approve", "op-b", ""); err != nil {
		t.Fatalf("Decide approve: %v", err)
	}
	if err := catB.Decide(ctx, zone.Secure, "node-a", task.ID, "release", "op-b", "staging green"); err != nil {
		t.Fatalf("Decide release: %v", err)
	}

	select {
	case rep := <-gotReplyCh:
		if rep.Node != "node-b" || rep.ID != task.ID || rep.Parent != "CASE-235" || rep.Status != "returned" || rep.Failed || rep.Result != "staging green" {
			t.Fatalf("unexpected pushed RemoteReply: %+v", rep)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for mTLS callback push from node-b to node-a")
	}

	// 4. Non-blocking Poll fallback also observes the terminal returned state.
	polled, done, err := catA.Poll(ctx, "node-b", task)
	if err != nil || !done || polled.Status != "returned" || polled.Result != "staging green" {
		t.Fatalf("expected Poll fallback to return completed reply, got polled=%+v done=%v err=%v", polled, done, err)
	}
}
