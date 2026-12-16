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

func TestCatalogDecideTracksCaseIDAndInvokesFinalizedCallback(t *testing.T) {
	t.Parallel()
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

	var gotHint string
	if err := catB.EnableHandoffs(filepath.Join(dir, "handoffs-b"), func(ctx context.Context, req port.RemoteRequest) (string, error) {
		meta := port.RemoteHandoffContextFrom(ctx)
		gotHint = meta.WorkspaceHint
		if meta.OnCaseCreated != nil {
			meta.OnCaseCreated("CASE-REMOTE-42")
		}
		return "done:" + req.ID, nil
	}); err != nil {
		t.Fatal(err)
	}

	var finalizedAction, finalizedCaseID string
	catB.SetHandoffFinalized(func(_ context.Context, h Handoff, action string) {
		finalizedAction = action
		finalizedCaseID = h.CaseID
	})

	srvB := httptest.NewUnstartedServer(catB)
	srvB.TLS = catB.TLSConfig()
	srvB.StartTLS()
	defer srvB.Close()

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
		ID:          "peer-case-link-1",
		Parent:      "CASE-234",
		Seat:        "staging-qa",
		Project:     "ws-nerv",
		Zone:        zone.Secure,
		Request:     "verify staging",
		Expected:    "report",
		Expires:     time.Now().Add(time.Hour),
	}
	if _, err := catA.Submit(ctx, "node-b", task); err != nil {
		t.Fatalf("Submit: %v", err)
	}

	approveCtx := port.WithRemoteHandoffWorkspaceHint(ctx, "ws-nerv")
	if err := catB.Decide(approveCtx, zone.Secure, "node-a", task.ID, "approve", "operator", ""); err != nil {
		t.Fatalf("Decide approve: %v", err)
	}
	if gotHint != "ws-nerv" {
		t.Fatalf("expected WorkspaceHint=ws-nerv, got %q", gotHint)
	}
	inbox := catB.Inbox(zone.Secure)
	if len(inbox) != 1 || inbox[0].Status != "review" || inbox[0].CaseID != "CASE-REMOTE-42" {
		t.Fatalf("expected review handoff with CaseID=CASE-REMOTE-42, got %+v", inbox)
	}

	if err := catB.Decide(ctx, zone.Secure, "node-a", task.ID, "release", "operator", "approved report"); err != nil {
		t.Fatalf("Decide release: %v", err)
	}
	if finalizedAction != "release" || finalizedCaseID != "CASE-REMOTE-42" {
		t.Fatalf("expected finalized callback (release, CASE-REMOTE-42), got (%q, %q)", finalizedAction, finalizedCaseID)
	}
}
