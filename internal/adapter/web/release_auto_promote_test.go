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
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestReleaseAutoPromote_ManualStagingDeployAndTestingMilestoneIssueProdApproval(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(store, nil).WithDeploymentTier("hybrid-zones")
	for _, proj := range []delivery.Project{
		{
			ProjectID:          "nerv-staging",
			Name:               "nerv-staging",
			Zone:               zone.Secure,
			RepoID:             "nerv",
			DefaultBranch:      "main",
			DefaultEnvironment: delivery.EnvStaging,
			DefaultStrategy:    delivery.StrategyRolling,
		},
		{
			ProjectID:          "nerv-prod",
			Name:               "nerv-prod",
			Zone:               zone.Secure,
			RepoID:             "nerv",
			DefaultBranch:      "main",
			UpstreamTargets:    []string{"nerv-staging"},
			DefaultEnvironment: delivery.EnvProduction,
			DefaultStrategy:    delivery.StrategyRolling,
		},
		{
			ProjectID:          "nerv-post-prod",
			Name:               "nerv-post-prod",
			Zone:               zone.Secure,
			RepoID:             "nerv",
			DefaultBranch:      "main",
			UpstreamTargets:    []string{"nerv-prod"},
			DefaultEnvironment: delivery.EnvPostRelease,
			DefaultStrategy:    delivery.StrategyRolling,
		},
	} {
		if _, err := svc.UpsertProject(ctx, proj); err != nil {
			t.Fatalf("UpsertProject(%s): %v", proj.ProjectID, err)
		}
	}

	if _, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{
		ID: "CASE-REL-301", Goal: "Release 301", Zone: zone.Secure, MaxMinutes: 30, MaxCostUSD: 2.0,
	}); err != nil {
		t.Fatal(err)
	}

	s, err := NewServer(svc, store, Config{
		UserFile:     filepath.Join(t.TempDir(), "users.json"),
		SessionToken: "admin-tok-301",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	postJSON := func(path, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1"+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer admin-tok-301")
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		return w
	}

	seedRelease := func(relID, sha string, stgStatus, prodStatus delivery.MilestoneStatus) {
		t.Helper()
		rel := delivery.Release{
			ReleaseID:     relID,
			Version:       "v0.10.56",
			Title:         "3-stage release " + relID,
			Zone:          zone.Secure,
			State:         delivery.ReleaseTesting,
			ProjectID:     "nerv-prod",
			TargetIDs:     []string{"nerv-staging", "nerv-prod", "nerv-post-prod"},
			IncludedCases: []string{"CASE-REL-301"},
			StageUpstreams: map[string][]string{
				"nerv-prod":      {"nerv-staging"},
				"nerv-post-prod": {"nerv-prod"},
			},
			Deployment: delivery.DeploymentPlan{
				Environment:  delivery.EnvStaging,
				Strategy:     delivery.StrategyRolling,
				CandidateSHA: sha,
				RollbackRef:  "v0.10.55",
				DeployCaseID: "CASE-REL-301",
			},
			TestSchedule: []delivery.TestMilestone{
				{MilestoneID: "stg-check", StageID: "nerv-staging", Title: "Staging check", Status: stgStatus},
				{MilestoneID: "prod-check", StageID: "nerv-prod", Title: "Prod check", Status: prodStatus},
				{MilestoneID: "post-check", StageID: "nerv-post-prod", Title: "Post-prod check", Status: delivery.MilestonePending},
			},
		}
		raw, err := json.Marshal(rel)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.AppendGlobal(ctx, zone.Secure, ledger.Event{
			Type:  ledger.ReleasePlanned,
			Zone:  zone.Secure,
			Actor: ledger.Actor{Kind: "manager", ID: "test"},
			Data:  raw,
		}); err != nil {
			t.Fatal(err)
		}
	}

	countDeployApprove := func(relID string) []caseflow.DecisionItem {
		t.Helper()
		c, err := svc.LoadCase(ctx, "CASE-REL-301")
		if err != nil {
			t.Fatal(err)
		}
		var out []caseflow.DecisionItem
		for _, d := range c.Decisions {
			if d.Kind == caseflow.KindDeployApprove && d.RefID == relID {
				out = append(out, d)
			}
		}
		return out
	}

	// Flow A: Prod milestone already passed while release is in testing; operator manually deploys staging ->
	// handleDeployRelease must return released=false AND trigger AutoPromoteNonProdStages to queue deploy_approve in /inbox.
	shaA := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	seedRelease("REL-301-A", shaA, delivery.MilestonePassed, delivery.MilestonePassed)
	wA := postJSON("/api/releases/REL-301-A/deploy", `{"stage_id":"nerv-staging","candidate_sha":"`+shaA+`"}`)
	if wA.Code != http.StatusOK {
		t.Fatalf("Flow A manual staging deploy: got %d (%s)", wA.Code, wA.Body.String())
	}
	var respA struct {
		Released bool             `json:"released"`
		Release  delivery.Release `json:"release"`
	}
	if err := json.Unmarshal(wA.Body.Bytes(), &respA); err != nil {
		t.Fatalf("Flow A decode response: %v", err)
	}
	if respA.Released {
		t.Fatalf("Flow A: staging deploy in 3-stage release must return released=false, got true")
	}
	if respA.Release.StageStates["nerv-staging"] != delivery.ReleaseReleased {
		t.Fatalf("Flow A: expected nerv-staging released, got %+v", respA.Release.StageStates)
	}
	if respA.Release.Deployment.DeployDecisionID == "" {
		t.Fatalf("Flow A: expected deploy_decision_id populated after manual staging deploy")
	}
	if decs := countDeployApprove("REL-301-A"); len(decs) != 1 || decs[0].TargetSHA256 != shaA || decs[0].Resolved {
		t.Fatalf("Flow A: expected 1 pending deploy_approve card for %s, got %+v", shaA, decs)
	}

	// Flow B: Release in testing; staging manually deployed first, then prod milestone passed via HTTP ->
	// handleUpdateMilestone triggers AutoPromoteNonProdStages and queues 1 deploy_approve card in /inbox.
	shaB := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	seedRelease("REL-301-B", shaB, delivery.MilestonePassed, delivery.MilestonePending)
	wB1 := postJSON("/api/releases/REL-301-B/deploy", `{"stage_id":"nerv-staging","candidate_sha":"`+shaB+`"}`)
	if wB1.Code != http.StatusOK {
		t.Fatalf("Flow B manual staging deploy: got %d (%s)", wB1.Code, wB1.Body.String())
	}
	if decs := countDeployApprove("REL-301-B"); len(decs) != 0 {
		t.Fatalf("Flow B: expected 0 deploy_approve before prod milestone passed, got %+v", decs)
	}
	wB2 := postJSON("/api/releases/REL-301-B/milestones/prod-check", `{"status":"passed","notes":"verified"}`)
	if wB2.Code != http.StatusOK {
		t.Fatalf("Flow B pass prod milestone: got %d (%s)", wB2.Code, wB2.Body.String())
	}
	if decs := countDeployApprove("REL-301-B"); len(decs) != 1 || decs[0].TargetSHA256 != shaB || decs[0].Resolved {
		t.Fatalf("Flow B: expected 1 pending deploy_approve card after prod milestone passed, got %+v", decs)
	}
}
