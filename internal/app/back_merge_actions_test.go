package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

const backRepo = "sayaya1090/nerv"

type actionFake struct {
	expectedBase, seenBase string
	actorBlock             string
	fakeBackMergeConnector
	dispatch   int
	status     string
	head       string
	reflected  bool
	observeErr error
}

func (f *actionFake) BackMergeActor(context.Context) (string, string)    { return "robot", f.actorBlock }
func (f *actionFake) BranchHead(context.Context, string) (string, error) { return f.head, nil }
func (f *actionFake) DispatchBackMerge(ctx context.Context, id string, m delivery.BackMergeMilestone) (int64, error) {
	f.dispatch++
	return int64(f.dispatch), nil
}
func (f *actionFake) ObserveBackMerge(ctx context.Context, m delivery.BackMergeMilestone) (delivery.BackMergeMilestone, error) {
	if f.observeErr != nil {
		return m, f.observeErr
	}
	m.PRNumber = 1058
	m.HeadSHA = f.head
	m.BaseSHA = strings.Repeat("b", 40)
	m.Pending = false
	m.Status = f.status
	if m.Status == "merged" {
		m.MergeSHA = strings.Repeat("c", 40)
	}
	return m, nil
}
func (f *actionFake) GetPullRequestDetail(ctx context.Context, n int) (port.GitHubPRDetail, error) {
	base := f.expectedBase
	if base == "" {
		base = "main"
	}
	return port.GitHubPRDetail{Number: n, HeadRef: "release/v1", BaseRef: base, HeadSHA: f.head, Merged: true, MergeSHA: strings.Repeat("c", 40)}, nil
}
func (f *actionFake) CompareRefs(ctx context.Context, base, head string) (port.GitHubCompareResult, error) {
	f.seenBase = head
	if f.reflected {
		return port.GitHubCompareResult{Status: "ahead"}, nil
	}
	return port.GitHubCompareResult{Status: "behind", BehindBy: 1}, nil
}

type configuredActions struct{ *actionFake }

func (*configuredActions) CheckBackMergePolicy(context.Context, delivery.BackMergePolicy) error {
	return nil
}

func TestDeploymentEntersBackMergeGate(t *testing.T) {
	ctx := t.Context()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &actionFake{head: strings.Repeat("a", 40)}
	f.name = "gh"
	f.target = backRepo
	f.allowPush = true
	s := NewService(st, nil).WithDeploymentTier("hybrid-zones").WithConnectors(map[string]port.ExternalConnector{"gh": &configuredActions{f}})
	binding := delivery.LegacyBackMergePolicy(f.name)
	stage := delivery.Project{ProjectID: "stage", Zone: zone.Secure, RepoID: "nerv", DefaultBranch: "main", CIConnector: f.name, Policy: &delivery.ReleasePolicy{Repo: backRepo, BackMerge: &binding}, BackMergeSettings: delivery.BackMergeSettings{BackMergeMode: "actions", PRUsage: "allowed", BackMergeMethod: "merge", BackMergeWorkflow: binding.Workflow, BackMergeCI: binding.CIWorkflow, BackMergeCheck: "pr-gate"}}
	s.WithProjects(map[string]delivery.Project{"stage": stage})
	r := delivery.Release{ProjectID: "stage", ReleaseID: "REL-2026.12.28-v1", Version: "v1.0.0", Title: "test", Zone: zone.Secure, TargetRepoID: "nerv", BaseBranch: "main", ReleaseBranch: "release/v1", TestSchedule: []delivery.TestMilestone{{MilestoneID: "gate", Title: "CI", Status: delivery.MilestonePassed, VerifiedSHA: f.head}}, Deployment: delivery.DeploymentPlan{Connector: "gh", Environment: delivery.EnvStaging, CandidateSHA: f.head, RollbackRef: "v0"}}
	for _, branch := range []string{"off", "main", "release/unsafe.lock"} {
		draft := r
		draft.ReleaseBranch = branch
		if _, err := s.PlanRelease(ctx, draft); err == nil {
			t.Fatal("unbound release branch", branch)
		}
	}
	wrong := stage
	wrong.BackMergeWorkflow = "other.yml"
	s.WithProjects(map[string]delivery.Project{"stage": wrong})
	if _, err := s.PlanRelease(ctx, r); err == nil {
		t.Fatal("conflicting workflow policies accepted")
	}
	s.WithProjects(map[string]delivery.Project{"stage": stage})
	if _, err := s.PlanRelease(ctx, r); err != nil {
		t.Fatal(err)
	}
	got, err := s.DeployRelease(ctx, r.ReleaseID, f.head)
	if err != nil || got.State != delivery.ReleaseBackMerging || got.BackMerge == nil || got.BackMergeCaseID != "" || len(got.DeploymentReceipts) != 1 || len(f.createdPRs) != 0 {
		t.Fatal(got, err)
	}
	if err = s.ReconcileBackMerges(ctx); err != nil || f.dispatch != 1 {
		t.Fatal(f.dispatch, err)
	}
	first := readBackMergeRelease(t, s, r).BackMerge
	if delay := first.RetryAt - first.Updated; delay < 14 || delay > 15 {
		t.Fatal("initial Actions poll", delay)
	}
	f.observeErr = context.DeadlineExceeded
	for range 6 {
		rels, err := s.ListReleases(ctx, r.Zone)
		if err != nil {
			t.Fatal(err)
		}
		current := rels[r.ReleaseID]
		if !current.BackMerge.Pending || current.BackMerge.RunID != 1 || f.dispatch != 1 {
			t.Fatal("lost known run during API outage", current.BackMerge)
		}
		if err := s.stepBackMerge(ctx, current, true); err != nil {
			t.Fatal(err)
		}
	}
}

func TestBackMergeActions(t *testing.T) {
	for _, conflict := range []bool{false, true} {
		ctx := t.Context()
		store, err := jsonl.New(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		f := &actionFake{head: strings.Repeat("a", 40)}
		f.name = "gh"
		f.target = backRepo
		f.allowPush = true
		closer := &stubReleaseCloseConnector{name: "tracker", zone: zone.Secure}
		restart := func() *Service {
			return NewService(store, nil).WithDeploymentTier("hybrid-zones").WithConnectors(map[string]port.ExternalConnector{"gh": f, "tracker": closer})
		}
		s := restart()
		r := delivery.Release{Zone: zone.Secure, ReleaseID: "R", TargetRepoID: "nerv", ReleaseBranch: "release/v1", State: delivery.ReleaseBackMerging, Deployment: delivery.DeploymentPlan{Connector: "gh", CandidateSHA: f.head}, DeploymentReceipts: []delivery.DeploymentReceipt{{ReceiptID: "success"}}}
		r.IncludedIssue = []string{"ISS-GATE"}
		r.BackMerge = newBackMerge(r)
		raw, _ := json.Marshal(r)
		if err = s.appendGlobalIfSeq(ctx, r.Zone, 0, ledger.Event{Type: ledger.ReleaseDeployed, Zone: r.Zone, Actor: ledger.Actor{Kind: "manager", ID: "test"}, Data: raw}); err != nil {
			t.Fatal(err)
		}
		if err := s.UpdateIssue(ctx, delivery.Issue{IssueID: "ISS-GATE", Title: "waiting", Status: delivery.IssueVerified, Severity: delivery.SeverityMedium, Zone: r.Zone, SourceConnector: "tracker", ExternalRef: "github:sayaya1090/nerv#44"}); err != nil {
			t.Fatal(err)
		}
		read := func() delivery.Release {
			rels, e := s.ListReleases(ctx, r.Zone)
			if e != nil {
				t.Fatal(e)
			}
			return rels["R"]
		}
		step := func(status string) {
			t.Helper()
			f.status = status
			if err := s.stepBackMerge(ctx, read(), true); err != nil {
				t.Fatal(err)
			}
			s = restart()
		}
		step("")
		if f.dispatch != 1 || !read().BackMerge.Pending {
			t.Fatal(read().BackMerge)
		}
		if err := s.stepBackMerge(ctx, r, true); err == nil || f.dispatch != 1 {
			t.Fatal("stale dispatch")
		}
		step("ci_running")
		if read().BackMerge.PRNumber != 1058 {
			t.Fatal("lost PR")
		}
		wake := func(n int, sha string) {
			raw, _ := json.Marshal(map[string]any{"repository": map[string]string{"full_name": backRepo}, "pull_request": map[string]any{"number": n, "base": map[string]string{"ref": "main"}, "head": map[string]string{"sha": sha}}})
			s.wakeBackMerge(ctx, "gh", "pull_request_review", raw)
		}
		wake(1, f.head)
		wake(1058, strings.Repeat("d", 40))
		if f.dispatch != 1 {
			t.Fatal("wrong event")
		}
		wake(1058, f.head)
		wake(1058, f.head)
		if read().BackMerge.Polls != 2 || read().BackMerge.Failures != 0 || f.dispatch != 1 {
			t.Fatal("review did not resume")
		}
		for range 8 {
			step("approval")
		}
		gate := read().BackMerge
		if gate.Attempt != 1 || gate.RetryAt-gate.Updated < 59 || gate.RetryAt-gate.Updated > 60 || gate.Failures != 0 || gate.Status != "approval" {
			t.Fatal(gate)
		}
		ciCompleted := func(n int, sha string) {
			pr := map[string]any{"number": n, "base": map[string]string{"ref": "main"}, "head": map[string]string{"sha": sha}}
			run := map[string]any{"path": ".github/workflows/ci.yml", "head_sha": sha, "pull_requests": []any{pr}}
			body, _ := json.Marshal(map[string]any{"repository": map[string]string{"full_name": backRepo}, "action": "completed", "workflow_run": run})
			s.wakeBackMerge(ctx, "gh", "workflow_run", body)
		}
		ciCompleted(1, f.head)
		ciCompleted(1058, strings.Repeat("e", 40))
		if f.dispatch != 1 {
			t.Fatal("unrelated CI resumed back-merge")
		}
		ciCompleted(1058, f.head)
		f.status = "ci_failed"
		ciCompleted(1058, f.head)
		if f.dispatch != 1 || read().BackMerge.Status != "ci_failed" || read().BackMergeCaseID != "" {
			t.Fatal("duplicate dispatch or case for recoverable CI failure")
		}
		if conflict {
			for range 2 {
				step("checking")
				step("conflict")
			}
			if read().BackMergeCaseID == "" {
				t.Fatal("exception missing")
			}
			id := read().BackMergeCaseID
			before := f.dispatch
			if _, err := s.SetCaseArchived(ctx, id, true); err != nil {
				t.Fatal(err)
			}
			step("")
			if f.dispatch != before || read().BackMerge.Status != "paused" {
				t.Fatal("dispatch during exception hold")
			}
			if _, err := s.SetCaseArchived(ctx, id, false); err != nil {
				t.Fatal(err)
			}
			f.head = strings.Repeat("d", 40)
		}
		step("checking")
		f.observeErr = context.DeadlineExceeded
		step("ready")
		if read().BackMerge.Status != "ci_unknown" || f.dispatch != 1 {
			t.Fatal("dispatched on error")
		}
		f.observeErr = nil
		step("ready")
		if read().BackMerge.Status != "merging" {
			t.Fatal("missing SHA-bound merge reservation")
		}
		step("merged")
		if read().State != delivery.ReleaseBackMerging || read().BackMerge.Status != "verifying" {
			t.Fatal("premature completion")
		}
		f.allowPush = false
		step("run_failed")
		if read().BackMerge.Status != "verifying" {
			t.Fatal("connector outage discarded main readback proof")
		}
		f.allowPush = true
		if s.ReconcilePendingReleaseCloses(ctx, r.Zone) != 0 || len(closer.pushes) != 0 {
			t.Fatal("closed before remote confirmation")
		}
		f.reflected = true
		step("run_failed") // Actions history is no longer needed for main readback.
		got := read()
		if s.ReconcilePendingReleaseCloses(ctx, r.Zone) != 0 || len(closer.pushes) != 1 || !closer.pushes[0].CloseIssue {
			t.Fatal("missing or duplicate closure", closer.pushes)
		}
		if f.dispatch != 2 || len(got.BackMergeRuns) != 2 || got.BackMergeRuns[0].Result != "ci_running" || got.BackMergeRuns[1].Purpose != "merge" || got.BackMergeRuns[1].Result != "merged" || got.State != delivery.ReleaseReleased || got.BackMerge.PRNumber != 1058 || got.DeploymentReceipts[0].ReceiptID != "success" {
			t.Fatal(got)
		}
		cases, _ := store.ListCases(ctx)
		if conflict && len(cases) != 1 || !conflict && len(cases) != 0 {
			t.Fatal(cases)
		}
		count := f.dispatch
		wake(1058, f.head)
		if err := s.ReconcileBackMerges(ctx); err != nil || count != f.dispatch || len(f.createdPRs) != 0 {
			t.Fatal("duplicate execution")
		}
	}
}

func TestBackMergeActorRetry(t *testing.T) {
	ctx := t.Context()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &actionFake{head: strings.Repeat("a", 40), actorBlock: "actor_missing"}
	f.name, f.target, f.allowPush = "gh", backRepo, true
	restart := func() *Service {
		return NewService(st, nil).WithDeploymentTier("hybrid-zones").WithConnectors(map[string]port.ExternalConnector{"gh": f})
	}
	s := restart()
	r := delivery.Release{Zone: zone.Secure, ReleaseID: "REL-ACTOR", TargetRepoID: "nerv", ReleaseBranch: "release/v1", State: delivery.ReleaseBackMerging, Deployment: delivery.DeploymentPlan{Connector: "gh", CandidateSHA: f.head}}
	r.BackMerge = newBackMerge(r)
	raw, _ := json.Marshal(r)
	if err := s.appendGlobalIfSeq(ctx, r.Zone, 0, ledger.Event{Type: ledger.ReleaseDeployed, Zone: r.Zone, Data: raw}); err != nil {
		t.Fatal(err)
	}
	if err := s.ReconcileBackMerges(ctx); err != nil {
		t.Fatal(err)
	}
	blocked := readBackMergeRelease(t, s, r)
	if blocked.BackMerge.Status != "actor_missing" || f.dispatch != 0 || len(blocked.BackMergeRuns) > 0 {
		t.Fatal(blocked.BackMerge)
	}
	f.actorBlock = ""
	s = restart()
	if err := s.stepBackMerge(ctx, blocked, true); err != nil || f.dispatch != 0 {
		t.Fatal("webhook bypassed administrator", err)
	}
	retry := func(attempt int, sha, actor string) (delivery.BackMergeMilestone, error) {
		return s.RetryBackMerge(ctx, r.ReleaseID, "", r.BackMerge.Intent, sha, attempt, actor)
	}
	if _, err := retry(0, f.head, ""); err == nil {
		t.Fatal("anonymous retry")
	}
	if _, err := retry(0, strings.Repeat("b", 40), "admin"); err == nil {
		t.Fatal("stale candidate")
	}
	first, err := retry(0, f.head, "manager-A")
	if err != nil || first.RunID != 1 || first.RetryBy != "manager-A" || first.DispatchActor != "robot" || f.dispatch != 1 {
		t.Fatal(first, err)
	}
	if _, err := retry(0, f.head, "manager-B"); err == nil {
		t.Fatal("duplicate request accepted")
	}
	f.status = "actor_mismatch"
	if err := s.stepBackMerge(ctx, readBackMergeRelease(t, s, r), true); err != nil {
		t.Fatal(err)
	}
	s = restart()
	f.status = "ready"
	if _, err := retry(0, f.head, "manager-B"); err == nil {
		t.Fatal("old request accepted")
	}
	f.status = "approval"
	waiting, err := retry(1, f.head, "manager-B")
	if err != nil || waiting.PendingRetryBy != "manager-B" || f.dispatch != 1 {
		t.Fatal(waiting, err)
	}
	s = restart()
	f.status = "ready"
	err = s.stepBackMerge(ctx, readBackMergeRelease(t, s, r), true)
	next := readBackMergeRelease(t, s, r).BackMerge
	if err != nil || f.dispatch != 2 || next.RunID != 2 || next.PRNumber != 1058 || next.JobURL != "" || next.Outcome != "" || next.Status != "merging" {
		t.Fatal(next, err)
	}
	runs := readBackMergeRelease(t, s, r).BackMergeRuns
	if len(runs) != 2 || runs[0].Result != "actor_mismatch" || runs[0].RetryBy != "manager-A" || runs[1].RetryBy != "manager-B" || runs[1].DispatchActor != "robot" || runs[1].Completed != 0 {
		t.Fatal(runs)
	}
}

func TestCustomBackMergeAfterRestart(t *testing.T) {
	ctx := t.Context()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := delivery.BackMergeBinding{Repo: "octo/shop", Connector: "store", BaseBranch: "stable/next", Workflow: "reconcile.yaml", CIWorkflow: "checks.yml"}
	f := &actionFake{head: strings.Repeat("a", 40), expectedBase: p.BaseBranch, reflected: true}
	f.name, f.target, f.allowPush = p.Connector, p.Repo, true
	restart := func() *Service {
		return NewService(store, nil).WithDeploymentTier("hybrid-zones").WithConnectors(map[string]port.ExternalConnector{p.Connector: f})
	}
	s := restart()
	r := delivery.Release{Zone: zone.Secure, ReleaseID: "S", TargetRepoID: "shop", ReleaseBranch: "release/v1", BaseBranch: p.BaseBranch, State: delivery.ReleaseBackMerging, Deployment: delivery.DeploymentPlan{Connector: f.name, CandidateSHA: f.head}, Policy: &delivery.ReleasePolicy{Repo: p.Repo}}
	if s.useBackMergeActions(r) {
		t.Fatal("missing policy enabled Actions")
	}
	r.Policy.BackMerge = &p
	if !s.useBackMergeActions(r) {
		t.Fatal("configured policy disabled")
	}
	r.BackMerge = newBackMerge(r)
	r.BackMerge.PRNumber = 3
	r.BackMerge.HeadSHA = f.head
	raw, _ := json.Marshal(r)
	if err := s.appendGlobalIfSeq(ctx, r.Zone, 0, ledger.Event{Type: ledger.ReleaseDeployed, Zone: r.Zone, Data: raw}); err != nil {
		t.Fatal(err)
	}
	read := func() delivery.Release {
		rels, e := restart().ListReleases(ctx, r.Zone)
		if e != nil {
			t.Fatal(e)
		}
		return rels[r.ReleaseID]
	}
	bad := read()
	bad.BackMerge.Workflow = "another.yml"
	if err := s.stepBackMerge(ctx, bad, true); err == nil {
		t.Fatal("policy substitution")
	}
	wake := func(repo, base, workflow string) {
		pr := map[string]any{"number": 3, "base": map[string]string{"ref": base}, "head": map[string]string{"sha": f.head}}
		run := map[string]any{"path": ".github/workflows/" + workflow, "head_sha": f.head, "pull_requests": []any{pr}}
		body, _ := json.Marshal(map[string]any{"repository": map[string]string{"full_name": repo}, "action": "completed", "workflow_run": run})
		restart().wakeBackMerge(ctx, f.name, "workflow_run", body)
	}
	wake("other/shop", p.BaseBranch, p.CIWorkflow)
	wake(p.Repo, "main", p.CIWorkflow)
	wake(p.Repo, p.BaseBranch, "ci.yml")
	if f.dispatch != 0 {
		t.Fatal("unrelated webhook")
	}
	wake(p.Repo, p.BaseBranch, p.CIWorkflow)
	if f.dispatch != 1 || !read().BackMerge.Pending {
		t.Fatal("missing dispatch")
	}
	f.status = "merged"
	f.expectedBase = "main"
	if err := restart().stepBackMerge(ctx, read(), true); err != nil || read().State != delivery.ReleaseBackMerging {
		t.Fatal("wrong base accepted", err)
	}
	f.expectedBase = p.BaseBranch
	if err := restart().stepBackMerge(ctx, read(), true); err != nil || read().State != delivery.ReleaseReleased || f.seenBase != p.BaseBranch || f.dispatch != 1 {
		t.Fatal("readback after restart", read().BackMerge, err)
	}
}
