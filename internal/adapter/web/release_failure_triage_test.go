package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestWebReleaseFailureTriage_WorkspaceScopingStaleFilterAndResolve(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(store, nil).WithDeploymentTier("hybrid-zones")
	svc.WithWorkspaces(map[string]workspace.Workspace{
		"ws-a": {ID: "ws-a", Name: "Workspace A"},
		"ws-b": {ID: "ws-b", Name: "Workspace B"},
	})

	s, err := NewServer(svc, store, Config{
		UserFile:     filepath.Join(t.TempDir(), "users.json"),
		SessionToken: "admin-tok-325",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	sha := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	rel := delivery.Release{
		ReleaseID:   "REL-WEB-325",
		Version:     "v0.12.0",
		Title:       "Web Triage Release",
		Zone:        zone.Secure,
		WorkspaceID: "ws-a",
		State:       delivery.ReleaseTesting,
		TestSchedule: []delivery.TestMilestone{
			{
				MilestoneID:    "ms-build",
				StageID:        "stg",
				Title:          "Build",
				Workflow:       "ci.yml",
				Status:         delivery.MilestoneFailed,
				VerifiedSHA:    sha,
				FailureSummary: "compile error in handler.go",
				FailureLog:     "handler.go:12: undefined: foo",
			},
			{
				MilestoneID:    "ms-smoke",
				StageID:        "stg",
				Title:          "Smoke",
				Script:         "echo smoke",
				Status:         delivery.MilestoneFailed,
				VerifiedSHA:    sha,
				FailureSummary: "smoke failed",
			},
		},
		Deployment: delivery.DeploymentPlan{
			Environment:  delivery.EnvStaging,
			CandidateSHA: sha,
		},
	}
	raw, _ := json.Marshal(rel)
	if _, err := store.AppendGlobal(ctx, zone.Secure, ledger.Event{
		Type:  ledger.ReleasePlanned,
		Zone:  zone.Secure,
		Actor: ledger.Actor{Kind: "manager", ID: "test"},
		Data:  raw,
	}); err != nil {
		t.Fatal(err)
	}

	if created, err := svc.AutoRequestReleaseFailureTriage(ctx, rel.ReleaseID, nil); err != nil || created != 2 {
		t.Fatalf("AutoRequestReleaseFailureTriage: created=%d err=%v", created, err)
	}

	// 1. Workspace scoping: ws-a sees both triage cards; ws-b sees neither.
	reqA := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/inbox", nil)
	reqA.Header.Set("Authorization", "Bearer admin-tok-325")
	reqA.Header.Set("X-Nerv-Workspace", "ws-a")
	wA := httptest.NewRecorder()
	s.ServeHTTP(wA, reqA)
	if wA.Code != http.StatusOK {
		t.Fatalf("GET /api/inbox (ws-a): status=%d body=%s", wA.Code, wA.Body.String())
	}
	var inboxA struct {
		SnapshotToken string                  `json:"snapshot_token"`
		Items         []caseflow.DecisionItem `json:"items"`
		Contexts map[string]struct {
			Release *struct {
				ReleaseID string `json:"release_id"`
			} `json:"release"`
		} `json:"decision_contexts"`
	}
	if err := json.Unmarshal(wA.Body.Bytes(), &inboxA); err != nil {
		t.Fatalf("decode inboxA: %v", err)
	}
	if len(inboxA.Items) != 2 {
		t.Fatalf("expected 2 triage items in ws-a, got %d", len(inboxA.Items))
	}
	var buildCard caseflow.DecisionItem
	for _, it := range inboxA.Items {
		if it.RefID == "REL-WEB-325:ms-build" {
			buildCard = it
		}
		if ctxObj, ok := inboxA.Contexts[it.DecisionID]; !ok || ctxObj.Release == nil || ctxObj.Release.ReleaseID != "REL-WEB-325" {
			t.Fatalf("expected release context for %s, got %+v", it.DecisionID, ctxObj)
		}
	}
	if buildCard.DecisionID == "" {
		t.Fatalf("ms-build triage card not found in ws-a inbox")
	}

	reqB := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/inbox", nil)
	reqB.Header.Set("Authorization", "Bearer admin-tok-325")
	reqB.Header.Set("X-Nerv-Workspace", "ws-b")
	wB := httptest.NewRecorder()
	s.ServeHTTP(wB, reqB)
	if wB.Code != http.StatusOK {
		t.Fatalf("GET /api/inbox (ws-b): status=%d", wB.Code)
	}
	var inboxB struct {
		Items []caseflow.DecisionItem `json:"items"`
	}
	if err := json.Unmarshal(wB.Body.Bytes(), &inboxB); err != nil {
		t.Fatalf("decode inboxB: %v", err)
	}
	if len(inboxB.Items) != 0 {
		t.Fatalf("expected 0 triage items in ws-b, got %d", len(inboxB.Items))
	}

	// 2. Resolve ms-build with create_fix_case -> creates fix case in ws-a.
	body, _ := json.Marshal(map[string]any{
		"case_id":        "",
		"decision_id":    buildCard.DecisionID,
		"option":         "create_fix_case",
		"snapshot_token": inboxA.SnapshotToken,
	})
	resolveReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/decisions/resolve", strings.NewReader(string(body)))
	resolveReq.Header.Set("Authorization", "Bearer admin-tok-325")
	resolveReq.Header.Set("X-Nerv-Workspace", "ws-a")
	resolveReq.Header.Set("Content-Type", "application/json")
	wRes := httptest.NewRecorder()
	s.ServeHTTP(wRes, resolveReq)
	if wRes.Code != http.StatusOK {
		t.Fatalf("POST /api/decisions/resolve: status=%d body=%s", wRes.Code, wRes.Body.String())
	}
	var resPayload struct {
		Resolved      bool   `json:"resolved"`
		CreatedCaseID string `json:"created_case_id"`
		ReleaseID     string `json:"release_id"`
		MilestoneID   string `json:"milestone_id"`
	}
	if err := json.Unmarshal(wRes.Body.Bytes(), &resPayload); err != nil {
		t.Fatalf("decode resolve response: %v", err)
	}
	if !resPayload.Resolved || resPayload.CreatedCaseID == "" || resPayload.ReleaseID != "REL-WEB-325" || resPayload.MilestoneID != "ms-build" {
		t.Fatalf("unexpected resolve response: %+v", resPayload)
	}
	createdCase, err := svc.LoadCase(ctx, resPayload.CreatedCaseID)
	if err != nil || createdCase == nil {
		t.Fatalf("LoadCase(%s): %v", resPayload.CreatedCaseID, err)
	}
	if createdCase.WorkspaceID != "ws-a" {
		t.Fatalf("expected created case in ws-a, got %q", createdCase.WorkspaceID)
	}

	// 3. Stale filtering: passing ms-smoke removes its pending triage card from /api/inbox.
	if _, _, err := svc.UpdateReleaseMilestone(ctx, rel.ReleaseID, "ms-smoke", delivery.MilestonePassed, "", "", "manager"); err != nil {
		t.Fatalf("UpdateReleaseMilestone(ms-smoke passed): %v", err)
	}
	reqAfter := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/inbox", nil)
	reqAfter.Header.Set("Authorization", "Bearer admin-tok-325")
	reqAfter.Header.Set("X-Nerv-Workspace", "ws-a")
	wAfter := httptest.NewRecorder()
	s.ServeHTTP(wAfter, reqAfter)
	if wAfter.Code != http.StatusOK {
		t.Fatalf("GET /api/inbox (after pass): status=%d", wAfter.Code)
	}
	var inboxAfter struct {
		Items []caseflow.DecisionItem `json:"items"`
	}
	if err := json.Unmarshal(wAfter.Body.Bytes(), &inboxAfter); err != nil {
		t.Fatalf("decode inboxAfter: %v", err)
	}
	if len(inboxAfter.Items) != 0 {
		t.Fatalf("expected 0 items after resolving ms-build and passing ms-smoke, got %+v", inboxAfter.Items)
	}
}
