package app_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/gitrepo"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// An arbitrary adapter, workflow, environment and job exercise the same gates
// used by the built-in GitHub and GitLab adapters.
type labCI struct {
	port.ExternalConnector
	state      delivery.CIStatusState
	jobs       map[string]bool
	calls      int
	lastInputs map[string]string
}

func (*labCI) Name() string                { return "lab" }
func (*labCI) Target() string              { return "org/controller" }
func (*labCI) Zone() zone.Zone             { return zone.Open }
func (*labCI) Provider() string            { return "custom-rig" }
func (*labCI) RequiredWorkflows() []string { return nil }
func (c *labCI) FetchCommitCIStatus(_ context.Context, sha string, _ []string) ([]delivery.CIWorkflowCheck, error) {
	run := ""
	if c.state != delivery.CIStatusMissing {
		run = "run-67"
	}
	return []delivery.CIWorkflowCheck{{Workflow: "power-cycle", Repo: c.Target(), CommitSHA: sha, RunID: run, Status: c.state}}, nil
}
func (c *labCI) FetchReleaseJobs(context.Context, delivery.CIWorkflowCheck) (map[string]bool, error) {
	return c.jobs, nil
}
func (c *labCI) DispatchReleaseWorkflow(_ context.Context, _ string, _ string, _ string, inputs map[string]string) error {
	c.calls++
	c.lastInputs = inputs
	return nil
}

func TestReleaseCandidateRequiresUserDefinedJobs(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ci := &labCI{state: delivery.CIStatusMissing}
	s := app.NewService(st, nil).WithRepositoryPorts(gitrepo.Local()).WithConnectors(map[string]port.ExternalConnector{"lab": ci})
	p, r := planLabRelease(t, s)
	// A process restart uses the durable release and discovers the same pending request.
	if err := s.RecoverReleaseTests(ctx); err != nil {
		t.Fatal(err)
	}
	s = app.NewService(st, nil).WithRepositoryPorts(gitrepo.Local()).WithConnectors(map[string]port.ExternalConnector{"lab": ci})
	if _, err := s.UpsertProject(ctx, p); err != nil {
		t.Fatal(err)
	}
	if err := s.RecoverReleaseTests(ctx); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err = s.StartReleaseTests(ctx, r.ReleaseID, true); err != nil {
			t.Fatal(err)
		}
	}
	if ci.calls != 1 {
		t.Fatalf("expected a single dispatch, got %d", ci.calls)
	}
	if ci.lastInputs["target_version"] != "rel-1" || ci.lastInputs["stage"] != "controller" || ci.lastInputs["sha7"] != "aaaaaaa" || ci.lastInputs["dry_run"] != "false" {
		t.Fatalf("unexpected expanded workflow inputs: %+v", ci.lastInputs)
	}
	if _, _, err = s.UpdateReleaseMilestone(ctx, r.ReleaseID, "bench", delivery.MilestonePassed, "", "", "operator"); err == nil {
		t.Fatal("manual pass accepted")
	}
	// A process that died around the HTTP send leaves an ambiguous reservation.
	// An ordinary retry cannot replay it, even after the cooldown.
	uncertain := r
	uncertain.ReleaseID = "uncertain"
	reserved := time.Now().UTC().Add(-time.Hour)
	uncertain.TestDispatches = map[string]delivery.TestDispatch{"power-cycle": {State: "sending", CandidateSHA: r.Deployment.CandidateSHA, RequestedAt: reserved}}
	if _, err := s.PlanRelease(ctx, uncertain); err != nil {
		t.Fatal(err)
	}
	if err := s.RecoverReleaseTests(ctx); err != nil {
		t.Fatal(err)
	}
	var pending *app.UnconfirmedTestRequest
	if err := s.StartReleaseTests(ctx, uncertain.ReleaseID, true); !errors.As(err, &pending) || ci.calls != 1 {
		t.Fatalf("unsafe retry: %v, %d sends", err, ci.calls)
	}
	if err := s.StartReleaseTests(ctx, uncertain.ReleaseID, true, pending.Token); err != nil || ci.calls != 2 {
		t.Fatalf("confirmed retry: %v, %d sends", err, ci.calls)
	}
	ci.state = delivery.CIStatusPassed
	ci.jobs = map[string]bool{"bench-12": true}
	if err := s.RecoverReleaseTests(ctx); err != nil {
		t.Fatal(err)
	}
	rels, err := s.ListReleases(ctx, zone.Open)
	if err != nil {
		t.Fatal(err)
	}
	if got := rels[r.ReleaseID].TestDispatches["power-cycle"]; got.State != "observed" || got.RunID != "run-67" || ci.calls != 2 {
		t.Fatalf("recovered receipt: %+v, dispatches %d", got, ci.calls)
	}
	if _, err = s.DeployRelease(ctx, r.ReleaseID, ""); !errors.Is(err, delivery.ErrReleaseNotReady) {
		t.Fatalf("missing required environment job: %v", err)
	}
	ci.jobs["bench-13"] = true
	if _, err = s.DeployRelease(ctx, r.ReleaseID, strings.Repeat("b", 40)); !errors.Is(err, delivery.ErrDeployCandidateMismatch) {
		t.Fatalf("unexpected candidate accepted: %v", err)
	}
	done, err := s.DeployRelease(ctx, r.ReleaseID, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range done.TestSchedule {
		if m.Status != delivery.MilestonePassed || m.VerifiedSHA != r.Deployment.CandidateSHA {
			t.Fatalf("missing exact candidate evidence: %+v", m)
		}
	}
}

func TestRepoTestPolicyUsesCandidateTree(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git: %s %v", out, err)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	git("config", "user.name", "test")
	git("config", "user.email", "test@localhost")
	raw := "version = 1\n[milestones.cold]\nworkflow = 'power-cycle'\nenvironment = 'bench-42'\ntest_kind = '電源試験'\nreport='results.json'\n[milestones.cold.platforms]\nboard='bench'\n[[milestones.cold.required]]\ntest_id='power'\nplatforms=['board']\n"
	path := filepath.Join(dir, "policy.toml")
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	git("add", "policy.toml")
	git("commit", "-qm", "candidate")
	sha := git("rev-parse", "HEAD")
	if err := os.WriteFile(path, []byte("different working tree"), 0600); err != nil {
		t.Fatal(err)
	}
	s := app.NewService(nil, nil).WithRepositoryPorts(gitrepo.Local()).WithRepos(map[string]string{"board": dir})
	p := delivery.Project{BackMergeSettings: delivery.BackMergeSettings{BackMergeMode: "disabled", PRUsage: "allowed"}, ProjectID: "controller", RepoID: "board", Zone: zone.Secure, CIConnector: "lab", MilestoneSource: delivery.MilestoneSourceRepoFile, RepoMilestoneFile: "policy.toml"}
	if _, err := s.UpsertProject(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	r := delivery.Release{Deployment: delivery.DeploymentPlan{CandidateSHA: sha}}
	if err := s.ResolveReleaseDefaultsFromProject(t.Context(), p.ProjectID, &r, "", ""); err != nil {
		t.Fatal(err)
	}
	if len(r.TestSchedule) != 1 || len(r.TestSchedule[0].Required) != 1 || r.TestSchedule[0].Report != "results.json" || r.TestSchedule[0].TestKind != "電源試験" || r.TestSchedule[0].Workflow != "power-cycle" {
		t.Fatalf("%+v", r.TestSchedule)
	}
}

func TestReviewedReleaseScopeChanges(t *testing.T) {
	t.Parallel()
	r := delivery.Release{
		Deployment:     delivery.DeploymentPlan{CandidateSHA: "A", RollbackRef: "base", Environment: delivery.EnvStaging},
		TestPlanReview: &delivery.TestPlanReview{CandidateSHA: "A", Baseline: "base"},
		TestSchedule:   []delivery.TestMilestone{{Title: "verify startup", Status: delivery.MilestonePassed, Covers: []string{"CASE-1"}}},
		IncludedCases:  []string{"CASE-1"},
	}
	if !r.CheckReadiness(nil, nil, time.Now()).Ready {
		t.Fatal("matching plan blocked")
	}
	r.IncludedCases = append(r.IncludedCases, "CASE-2")
	if r.CheckReadiness(nil, nil, time.Now()).Ready {
		t.Fatal("new case without test passed")
	}
	r.TestSchedule[0].Covers = append(r.TestSchedule[0].Covers, "CASE-2")
	r.Deployment.CandidateSHA = "B"
	if r.CheckReadiness(nil, nil, time.Now()).Ready {
		t.Fatal("old review passed new candidate")
	}
	r.TestPlanReview.CandidateSHA = "B"
	if !r.CheckReadiness(nil, nil, time.Now()).Ready {
		t.Fatal("updated review blocked")
	}
}

func planLabRelease(t *testing.T, s *app.Service) (delivery.Project, delivery.Release) {
	t.Helper()
	ctx := t.Context()
	p := delivery.Project{BackMergeSettings: delivery.BackMergeSettings{BackMergeMode: "disabled", PRUsage: "allowed"}, ProjectID: "controller", RepoID: "board", Zone: zone.Open, DefaultBranch: "next", CIConnector: "lab", Milestones: []delivery.ProjectMilestoneSpec{{MilestoneID: "bench", Title: "Cold boot", Workflow: "power-cycle", Trigger: "dispatch", Mode: "ci_auto", Environment: "chamber-43", TestKind: "thermal cycling", Platforms: map[string]string{"rev-c": "bench-12", "rev-d": "bench-13"}, WorkflowInputs: map[string]string{"target_version": "rel-{version}", "stage": "{stage_id}", "sha7": "{short_sha}", "dry_run": "false"}}}}
	if _, err := s.UpsertProject(ctx, p); err != nil {
		t.Fatal(err)
	}
	r := delivery.Release{ReleaseID: "r1", Version: "1", Title: "controller", Zone: zone.Open, Deployment: delivery.DeploymentPlan{Environment: delivery.EnvStaging, RollbackRef: "v0", CandidateSHA: strings.Repeat("a", 40)}, TestSchedule: []delivery.TestMilestone{{MilestoneID: "case-step", Title: "Restart after voltage drop", VerifyWith: "bench"}}}
	if err := s.ResolveReleaseDefaultsFromProject(ctx, p.ProjectID, &r, "", "2026-12-04"); err != nil {
		t.Fatal(err)
	}
	if len(r.TestSchedule) != 2 || r.TestSchedule[0].Workflow != "power-cycle" {
		t.Fatal(r.TestSchedule)
	}
	if _, err := s.PlanRelease(ctx, r); err != nil {
		t.Fatal(err)
	}
	return p, r
}

type preflightCI struct {
	*labCI
	conflict error
}

func (c *preflightCI) CheckReleaseWorkflow(_ context.Context, workflow, sha string, in map[string]string) error {
	if workflow != "power-cycle" || in["sha7"] != sha[:7] || in["target_version"] != "rel-1" {
		return errors.New("unexpanded workflow inputs")
	}
	return c.conflict
}

func TestReleasePreflightBeforeDispatchReceipt(t *testing.T) {
	ctx := t.Context()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	conflict := errors.New("tag conflict")
	ci := &preflightCI{&labCI{state: delivery.CIStatusMissing}, conflict}
	s := app.NewService(st, nil).WithRepositoryPorts(gitrepo.Local()).WithConnectors(map[string]port.ExternalConnector{"lab": ci})
	_, r := planLabRelease(t, s)
	for _, force := range []bool{false, true} {
		err = s.StartReleaseTestsWithOptions(ctx, r.ReleaseID, app.ReleaseTestStartOptions{Force: force})
		if !errors.Is(err, conflict) {
			t.Fatalf("force %v: %v", force, err)
		}
	}
	rels, err := s.ListReleases(ctx, zone.Open)
	if err != nil || len(rels[r.ReleaseID].TestDispatches) != 0 || ci.calls != 0 {
		t.Fatalf("unexpected dispatch: %v %v %d", err, rels[r.ReleaseID].TestDispatches, ci.calls)
	}
	ci.conflict = nil
	if err = s.StartReleaseTests(ctx, r.ReleaseID, false); err != nil || ci.calls != 1 {
		t.Fatalf("recovery: %v %d", err, ci.calls)
	}
}
