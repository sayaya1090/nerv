package app_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/adapter/connector"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestPinnedRolloutRecoveryAndRollback(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	calls := 0
	id, revision, phase := "", "", "Running"
	argo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method + " " + r.URL.Path {
		case "POST /api/v1/applications/shop/sync":
			var body struct {
				Revision string
				Infos    []struct{ Name, Value string }
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Infos) != 1 || body.Infos[0].Name != "nerv-rollout" {
				t.Errorf("bad sync payload %+v", body)
				w.WriteHeader(400)
				return
			}
			id, revision = body.Infos[0].Value, body.Revision
			calls++
		case "GET /api/v1/applications/shop":
			_ = json.NewEncoder(w).Encode(map[string]any{"status": map[string]any{"operationState": map[string]any{"phase": phase, "operation": map[string]any{"info": []map[string]string{{"name": "nerv-rollout", "value": id}}}}, "sync": map[string]string{"status": "Synced", "revision": revision}, "health": map[string]string{"status": "Healthy"}}})
		default:
			w.WriteHeader(404)
		}
	}))
	defer argo.Close()
	c, err := connector.NewArgoCDConnector(config.IntegrationProfile{Name: "argo", APIBaseURL: argo.URL, Zone: zone.Secure, AllowOutboundPush: true}, true)
	if err != nil {
		t.Fatal(err)
	}
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	target := delivery.Project{BackMergeSettings: delivery.BackMergeSettings{BackMergeMode: "disabled", PRUsage: "allowed"}, ProjectID: "shop-prod", RepoID: "shop", Zone: zone.Secure, GitOpsConnector: "argo", GitOpsApp: "shop", DefaultEnvironment: delivery.EnvStaging, DeploymentMode: "sync"}
	start := func() *app.Service {
		return app.NewService(st, nil).WithDeploymentTier("hybrid-zones").WithConnectors(map[string]port.ExternalConnector{"argo": c}).WithProjects(map[string]delivery.Project{target.ProjectID: target})
	}
	s := start()
	ctx := t.Context()
	r := delivery.Release{ReleaseID: "release", Version: "1", Zone: zone.Secure, Deployment: delivery.DeploymentPlan{Environment: delivery.EnvStaging, CandidateSHA: strings.Repeat("a", 40), RollbackRef: strings.Repeat("b", 40)}, TestSchedule: []delivery.TestMilestone{{MilestoneID: "check", Status: delivery.MilestonePassed}}}
	if err = s.ResolveReleaseDefaultsFromProject(ctx, target.ProjectID, &r, "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err = s.PlanRelease(ctx, r); err != nil {
		t.Fatal(err)
	}
	if _, err = s.DeployRelease(ctx, r.ReleaseID, strings.Repeat("c", 40)); err == nil {
		t.Fatal("deployed a different revision")
	}
	production := target
	production.DefaultEnvironment = delivery.EnvProduction
	production.ProjectID = "production"
	if _, err = s.UpsertProject(ctx, production); err != nil {
		t.Fatal(err)
	}
	unguarded := r
	unguarded.ReleaseID = "requires-approval"
	if err = s.ResolveReleaseDefaultsFromProject(ctx, production.ProjectID, &unguarded, "", ""); err == nil {
		t.Fatal("accepted production as staging")
	}
	unguarded.Deployment.Environment = delivery.EnvProduction
	if err = s.ResolveReleaseDefaultsFromProject(ctx, production.ProjectID, &unguarded, "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err = s.PlanRelease(ctx, unguarded); err != nil {
		t.Fatal(err)
	}
	if _, err = s.DeployRelease(ctx, unguarded.ReleaseID, ""); err == nil {
		t.Fatal("dispatched production without approval")
	}
	deploy, err := s.DeployRelease(ctx, r.ReleaseID, "")
	if err != nil || deploy.State != delivery.ReleaseDeploying {
		t.Fatalf("dispatch %s: %v", deploy.State, err)
	}
	second := r
	second.ReleaseID = "second"
	if _, err = s.PlanRelease(ctx, second); err != nil {
		t.Fatal(err)
	}
	if _, err = s.DeployRelease(ctx, second.ReleaseID, ""); err == nil {
		t.Fatal("dispatched over an active rollout")
	}
	s = start()
	pending, err := s.ObserveReleaseRollout(ctx, deploy)
	if err != nil || pending.State != delivery.ReleaseDeploying {
		t.Fatalf("premature completion %+v %v", pending, err)
	}
	mu.Lock()
	phase = "Failed"
	mu.Unlock()
	failed, err := s.ObserveReleaseRollout(ctx, deploy)
	if err == nil || failed.State != delivery.ReleaseDeployFailed {
		t.Fatalf("expected terminal failure: %+v %v", failed, err)
	}
	retry, err := s.DeployRelease(ctx, r.ReleaseID, "")
	if err != nil || retry.Deployment.Rollout.ID == deploy.Deployment.Rollout.ID {
		t.Fatalf("retry %+v %v", retry, err)
	}
	mu.Lock()
	phase = "Succeeded"
	mu.Unlock()
	if stale, err := s.ObserveReleaseRollout(ctx, deploy); err != nil || stale.ReleaseID != "" {
		t.Fatalf("stale observation %+v %v", stale, err)
	}
	done, err := s.ObserveReleaseRollout(ctx, retry)
	if err != nil || done.State != delivery.ReleaseReleased {
		t.Fatalf("completion %s %v", done.State, err)
	}
	rb, err := s.RollbackRelease(ctx, r.ReleaseID, "rollback check")
	if err != nil || rb.State != delivery.ReleaseRollingBack {
		t.Fatalf("rollback %s %v", rb.State, err)
	}
	done, err = s.ObserveReleaseRollout(ctx, rb)
	if err != nil || done.State != delivery.ReleaseRolledBack {
		t.Fatalf("rollback completion %s %v", done.State, err)
	}
	mu.Lock()
	initialCalls, finalRevision := calls, revision
	mu.Unlock()
	if initialCalls != 3 || finalRevision != r.Deployment.RollbackRef {
		t.Fatalf("calls=%d revision=%s", initialCalls, finalRevision)
	}

	if _, err = s.UpsertProject(ctx, production); err != nil {
		t.Fatal(err)
	}
	if _, err = s.OpenCase(ctx, "CASE-APPROVE", "Approve rollout", zone.Secure, 10, 1); err != nil {
		t.Fatal(err)
	}
	approve := func() string {
		t.Helper()
		decision, err := s.NextDeployDecisionID(ctx, unguarded.ReleaseID)
		if err != nil {
			t.Fatal(err)
		}
		if err = s.RequestDeployApproval(ctx, "CASE-APPROVE", decision, unguarded.ReleaseID); err != nil {
			t.Fatal(err)
		}
		if err = s.ResolveDecision(ctx, "CASE-APPROVE", decision, "approve_deploy"); err != nil {
			t.Fatal(err)
		}
		return decision
	}
	first := approve()
	prodRun, err := s.DeployRelease(ctx, unguarded.ReleaseID, "")
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	phase = "Failed"
	mu.Unlock()
	if _, err = s.ObserveReleaseRollout(ctx, prodRun); err == nil {
		t.Fatal("expected failed deployment")
	}
	if _, err = s.DeployRelease(ctx, unguarded.ReleaseID, ""); err == nil {
		t.Fatal("reused consumed approval")
	}
	if next := approve(); next == first {
		t.Fatal("approval ID reused")
	}
	prodRun, err = s.DeployRelease(ctx, unguarded.ReleaseID, "")
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	phase = "Succeeded"
	mu.Unlock()
	if _, err = s.ObserveReleaseRollout(ctx, prodRun); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	revision = strings.Repeat("c", 40)
	mu.Unlock()
	if _, err = s.RollbackRelease(ctx, unguarded.ReleaseID, "undo older release"); err == nil {
		t.Fatal("overwrote a newer live revision")
	}
}

type rolloutCI struct{ *labCI }

func (*rolloutCI) AllowsPublicPush() bool { return false }
func (*rolloutCI) EndpointOrigin() string { return "http://ci.internal" }
func (*rolloutCI) Zone() zone.Zone        { return zone.Secure }

func TestStageRolloutTracksActualAppsAcrossRestart(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	candidate := strings.Repeat("a", 40)
	before := map[string]string{"east": strings.Repeat("b", 40), "west": strings.Repeat("c", 40)}
	current := map[string]string{"east": before["east"], "west": before["west"]}
	operations := map[string]string{}
	var writes []string
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/v1/applications/"), "/sync")
		if _, ok := current[name]; !ok {
			http.NotFound(w, r)
			return
		}
		if r.Method == "POST" {
			var op struct {
				Revision string
				Infos    []struct{ Name, Value string }
			}
			if err := json.NewDecoder(r.Body).Decode(&op); err != nil || len(op.Infos) != 1 {
				http.Error(w, "invalid operation", 400)
				return
			}
			current[name] = op.Revision
			operations[name] = op.Infos[0].Value
			writes = append(writes, name)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"status": map[string]any{"operationState": map[string]any{"phase": "Succeeded", "operation": map[string]any{"info": []map[string]string{{"name": "nerv-rollout", "value": operations[name]}}}}, "sync": map[string]string{"status": "Synced", "revision": current[name]}, "health": map[string]string{"status": "Healthy"}}})
	}))
	defer api.Close()
	argo, err := connector.NewArgoCDConnector(config.IntegrationProfile{Name: "argo", APIBaseURL: api.URL, Zone: zone.Secure, AllowOutboundPush: true}, true)
	if err != nil {
		t.Fatal(err)
	}
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ci := &labCI{state: delivery.CIStatusMissing, jobs: map[string]bool{"bench": true}}
	targets := map[string]delivery.Project{}
	for _, id := range []string{"manual", "east", "west"} {
		p := delivery.Project{BackMergeSettings: delivery.BackMergeSettings{BackMergeMode: "disabled", PRUsage: "allowed"}, ProjectID: id, RepoID: "shop", Zone: zone.Secure, DefaultEnvironment: delivery.EnvStaging}
		if id != "manual" {
			p.GitOpsConnector = "argo"
			p.GitOpsApp = id
			p.DeploymentMode = "sync"
		}
		if id == "manual" {
			p.UpstreamTargets = []string{"west"}
			p.CIConnector = "lab"
			p.Milestones = []delivery.ProjectMilestoneSpec{{MilestoneID: "after-west", Title: "Post-rollout CI", Workflow: "power-cycle", Mode: "ci_auto", Trigger: "dispatch", Platforms: map[string]string{"host": "bench"}}}
		}
		targets[id] = p
	}
	start := func() *app.Service {
		return app.NewService(store, nil).WithDeploymentTier("hybrid-zones").WithConnectors(map[string]port.ExternalConnector{"argo": argo, "lab": &rolloutCI{ci}}).WithProjects(targets)
	}
	svc := start()
	rel := delivery.Release{ReleaseID: "mixed", Version: "1", Zone: zone.Secure, TargetIDs: []string{"manual", "east", "west"}, Deployment: delivery.DeploymentPlan{Environment: delivery.EnvStaging, CandidateSHA: candidate, RollbackRef: before["east"]}, TestSchedule: []delivery.TestMilestone{{MilestoneID: "check", Status: delivery.MilestonePassed}}}
	if err := svc.ResolveReleaseDefaultsFromProject(ctx, "manual", &rel, "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PlanRelease(ctx, rel); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"east", "west"} {
		rel, err = svc.DeployReleaseStage(ctx, "mixed", "", id)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = svc.DeployReleaseStage(ctx, "mixed", "", "manual"); err == nil {
			t.Fatal("cross-stage deploy while observing was accepted")
		}
		rel, err = start().ObserveReleaseRollout(ctx, rel)
		if err != nil {
			t.Fatal(err)
		}
	}
	if ci.calls != 1 {
		t.Fatalf("async stage completion dispatched downstream CI %d times", ci.calls)
	}
	ci.state = delivery.CIStatusPassed
	rel, err = svc.DeployReleaseStage(ctx, "mixed", "", "manual")
	if err != nil || rel.State != delivery.ReleaseReleased {
		t.Fatalf("%s: %v", rel.State, err)
	}
	rel, err = start().RollbackRelease(ctx, "mixed", "restore both apps")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"west", "east"} {
		if rel.State != delivery.ReleaseRollingBack || rel.Deployment.Rollout.StageID != id {
			t.Fatalf("expected rollback of %s, got %+v", id, rel.Deployment.Rollout)
		}
		rel, err = start().ObserveReleaseRollout(ctx, rel)
		if err != nil {
			t.Fatal(err)
		}
	}
	if rel.State != delivery.ReleaseRolledBack || strings.Join(writes, ",") != "east,west,west,east" || current["east"] != before["east"] || current["west"] != before["west"] {
		t.Fatalf("final state %s, writes %v, revisions %v", rel.State, writes, current)
	}
}
