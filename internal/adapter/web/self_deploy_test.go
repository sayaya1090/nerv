package web_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/adapter/web"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestHealthzAndSelfDeployEndpointAndStartupReceiptReconcile(t *testing.T) {
	ctx := context.Background()
	stateRoot := t.TempDir()
	repoDir := t.TempDir()
	sdDir := filepath.Join(stateRoot, "self-deploy")
	t.Setenv("NERV_SELF_DEPLOY_DIR", sdDir)
	t.Setenv("NERV_SELF_DEPLOY_BINARY", filepath.Join(stateRoot, "nerv"))

	st, err := jsonl.New(stateRoot)
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, nil).WithRepos(map[string]string{"nerv": repoDir})

	if _, err := svc.PlanRelease(ctx, delivery.Release{
		ReleaseID: "REL-WEB-SD-1",
		Version:   "v0.6.1",
		Title:     "Web self-deploy test",
		Zone:      zone.Secure,
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "post-prod-self-deploy", Title: "Self deploy", Status: delivery.MilestonePending},
		},
		Deployment: delivery.DeploymentPlan{
			Environment:  "staging",
			Strategy:     "rolling",
			RollbackRef:  "v0.6.0",
			CandidateSHA: "abc1234",
		},
	}); err != nil {
		t.Fatal(err)
	}

	srv, err := web.NewServer(svc, st, web.Config{SessionToken: "mgr-tok", OpenToken: "open-tok"})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	// 1. /healthz works without auth
	hReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/healthz", nil)
	hRec := httptest.NewRecorder()
	srv.ServeHTTP(hRec, hReq)
	if hRec.Code != http.StatusOK || !strings.Contains(hRec.Body.String(), `"ok"`) {
		t.Fatalf("expected 200 ok on /healthz, got %d %s", hRec.Code, hRec.Body.String())
	}

	// 2. Open viewer token is denied on POST /api/releases/{id}/self-deploy
	openReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/releases/REL-WEB-SD-1/self-deploy", strings.NewReader(`{}`))
	openReq.Header.Set("X-Nerv-Token", "open-tok")
	openReq.Header.Set("Origin", "http://127.0.0.1")
	openRec := httptest.NewRecorder()
	srv.ServeHTTP(openRec, openReq)
	if openRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for open viewer on self-deploy, got %d", openRec.Code)
	}

	// 3. Secure manager token succeeds with 202 Accepted and writes trigger file
	mgrReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/releases/REL-WEB-SD-1/self-deploy", strings.NewReader(`{}`))
	mgrReq.Header.Set("X-Nerv-Token", "mgr-tok")
	mgrReq.Header.Set("Origin", "http://127.0.0.1")
	mgrRec := httptest.NewRecorder()
	srv.ServeHTTP(mgrRec, mgrReq)
	if mgrRec.Code != http.StatusAccepted {
		t.Fatalf("expected 202 Accepted for manager self-deploy, got %d: %s", mgrRec.Code, mgrRec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(sdDir, "self-deploy.trigger.json")); err != nil {
		t.Fatalf("expected trigger file to be written: %v", err)
	}

	// 4. Simulate out-of-band updater writing receipt and NERV restarting (NewServer)
	receiptBytes, _ := json.Marshal(app.SelfDeployReceipt{
		TriggerID:   "sd-web-1",
		ReleaseID:   "REL-WEB-SD-1",
		MilestoneID: "post-prod-self-deploy",
		Version:     "v0.6.1",
		SHA:         "abc1234",
		Status:      "passed",
		RolledBack:  false,
	})
	if err := os.WriteFile(filepath.Join(sdDir, "self-deploy.receipt.json"), receiptBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	srv2, err := web.NewServer(svc, st, web.Config{SessionToken: "mgr-tok", OpenToken: "open-tok"})
	if err != nil {
		t.Fatal(err)
	}
	defer srv2.Close()

	rels, err := svc.ListReleases(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	if rels["REL-WEB-SD-1"].TestSchedule[0].Status != delivery.MilestonePassed {
		t.Fatalf("expected startup NewServer to reconcile receipt into MilestonePassed, got %+v", rels["REL-WEB-SD-1"].TestSchedule[0])
	}
}
