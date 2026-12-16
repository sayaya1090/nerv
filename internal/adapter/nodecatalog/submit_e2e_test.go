package nodecatalog

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestCatalogSubmitAndCollectEndToEndMTLS(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	caPath, certAPath, keyAPath, certBPath, keyBPath := makePairingTestCerts(t, dir)

	// Start remote node B first (TLS 1.3 + RequireAndVerifyClientCert).
	cfgBPath := filepath.Join(dir, "nodes-b.json")
	cfgAPath := filepath.Join(dir, "nodes-a.json")

	// Precompute fingerprints via temporary catalogs.
	initCfg := func(id, certP, keyP string) config {
		return config{ID: id, Listen: "127.0.0.1:0", Cert: certP, Key: keyP, CA: caPath}
	}
	rawA, _ := json.Marshal(initCfg("node-a", certAPath, keyAPath))
	rawB, _ := json.Marshal(initCfg("node-b", certBPath, keyBPath))
	_ = os.WriteFile(cfgAPath, rawA, 0o600)
	_ = os.WriteFile(cfgBPath, rawB, 0o600)

	catA, err := Load(cfgAPath, func(context.Context, Peer) ([]Seat, error) { return nil, nil })
	if err != nil {
		t.Fatal(err)
	}
	catB, err := Load(cfgBPath, func(_ context.Context, _ Peer) ([]Seat, error) {
		return []Seat{{ID: "staging-qa", Role: "스테이징 검증", Environment: "staging", Handoff: true}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := catB.EnableHandoffs(filepath.Join(dir, "handoffs-b"), func(_ context.Context, req port.RemoteRequest) (string, error) {
		return "verified:" + req.Seat + ":" + req.Request, nil
	}); err != nil {
		t.Fatal(err)
	}

	srvB := httptest.NewUnstartedServer(catB)
	srvB.TLS = catB.TLSConfig()
	srvB.StartTLS()
	defer srvB.Close()

	// Pair A <-> B with send_handoffs enabled on A and staging-qa published on B.
	if err := catB.UpsertPeer(Peer{
		ID:         "node-a",
		URL:        "https://127.0.0.1:19443",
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
		ID:          "peer-e2e-1",
		Parent:      "CASE-232",
		Seat:        "staging-qa",
		Project:     "ws-nerv",
		Zone:        zone.Secure,
		Request:     "run staging smoke test",
		Expected:    "pass/fail report",
		Expires:     time.Now().Add(time.Hour),
	}

	// 1. Synchronous Submit verifies immediate remote inbox receipt.
	subRes, err := catA.Submit(ctx, "node-b", task)
	if err != nil {
		t.Fatalf("Submit failed: %v", err)
	}
	if subRes.Status != "pending" || subRes.Failed {
		t.Fatalf("expected pending receipt, got %+v", subRes)
	}
	inbox := catB.Inbox(zone.Secure)
	if len(inbox) != 1 || inbox[0].ID != task.ID || inbox[0].Status != "pending" {
		t.Fatalf("expected handoff immediately visible in remote inbox, got %+v", inbox)
	}

	// 2. Unpublished seat returns immediate 403 error from Submit (never false success).
	badTask := task
	badTask.ID = "peer-e2e-403"
	badTask.Seat = "secret-seat"
	if _, err := catA.Submit(ctx, "node-b", badTask); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("expected immediate 403 refusal for unpublished seat, got %v", err)
	}

	// 3. Approve + Release on remote node B, then Collect on A receives the released result.
	collectDone := make(chan struct {
		res    string
		failed bool
		err    error
	}, 1)
	go func() {
		res, failed, err := catA.Collect(ctx, "node-b", task)
		collectDone <- struct {
			res    string
			failed bool
			err    error
		}{res, failed, err}
	}()

	if err := catB.Decide(ctx, zone.Secure, "node-a", task.ID, "approve", "operator", ""); err != nil {
		t.Fatalf("Decide approve: %v", err)
	}
	if err := catB.Decide(ctx, zone.Secure, "node-a", task.ID, "release", "operator", "staging all green"); err != nil {
		t.Fatalf("Decide release: %v", err)
	}

	got := <-collectDone
	if got.err != nil || got.failed || got.res != "staging all green" {
		t.Fatalf("expected released result from Collect, got %+v", got)
	}

	// 4. Disabling send_handoffs causes Submit to fail immediately with a clear error.
	if err := catA.UpsertPeer(Peer{
		ID:           "node-b",
		URL:          srvB.URL,
		CertSHA256:   catB.localCertSHA256,
		Zone:         zone.Secure,
		Project:      "ws-nerv",
		SendHandoffs: false,
	}); err != nil {
		t.Fatal(err)
	}
	task3 := task
	task3.ID = "peer-e2e-disabled"
	if _, err := catA.Submit(ctx, "node-b", task3); err == nil || !strings.Contains(err.Error(), "send_handoffs disabled") {
		t.Fatalf("expected send_handoffs disabled error, got %v", err)
	}
}
