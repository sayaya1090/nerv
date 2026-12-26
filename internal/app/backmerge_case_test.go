package app

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type trackedMergeConnector struct {
	fakeBackMergeConnector
	fail           error
	creates, reads int
	drift          bool
}

func (g *trackedMergeConnector) CreatePullRequest(ctx context.Context, req port.CreatePRRequest) (port.CreatedPR, error) {
	g.creates++
	if g.fail != nil {
		return port.CreatedPR{}, g.fail
	}
	return g.fakeBackMergeConnector.CreatePullRequest(ctx, req)
}
func (g *trackedMergeConnector) GetPullRequestDetail(ctx context.Context, n int) (port.GitHubPRDetail, error) {
	g.reads++
	pr, err := g.fakeBackMergeConnector.GetPullRequestDetail(ctx, n)
	if g.drift && g.reads == 2 {
		pr.BaseSHA = "new-base"
	}
	return pr, err
}

func TestBackMergeRecovery(t *testing.T) {
	ctx := context.Background()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	gh := &trackedMergeConnector{}
	gh.name = "github-nerv"
	gh.target = "sayaya1090/nerv"
	gh.allowPush = true
	service := func() *Service {
		return NewService(store, nil).WithConnectors(map[string]port.ExternalConnector{gh.name: gh})
	}
	svc := service()
	r := delivery.Release{ReleaseID: "REL-A", Zone: zone.Secure, State: delivery.ReleaseReleased, ReleaseBranch: "release/v1", BaseBranch: "main", Deployment: delivery.DeploymentPlan{Connector: gh.name}}
	r.BackMergeCaseID = backMergeCaseID(r)
	raw, _ := json.Marshal(r)
	if err := svc.appendGlobalIfSeq(ctx, r.Zone, 0, ledger.Event{Type: ledger.ReleaseDeployed, Zone: r.Zone, Actor: ledger.Actor{Kind: "manager", ID: "test"}, Data: raw}); err != nil {
		t.Fatal(err)
	}
	reconcile := func(s *Service, want string) *caseflow.Case {
		t.Helper()
		if err := s.ReconcileBackMerges(ctx); err != nil {
			t.Fatal(err)
		}
		c, e := s.LoadCase(ctx, r.BackMergeCaseID)
		if e != nil || c.BackMerge == nil || c.BackMerge.Status != want || (c.State == caseflow.Verified) != (want == "merged") {
			t.Fatalf("want %s, case=%+v err=%v", want, c, e)
		}
		return c
	}
	gh.fail = errors.New("HTTP 503")
	c := reconcile(service(), "retry")
	if c.BackMerge.RetryAt == 0 || c.AssignedSeat != "" || c.TargetReleaseID != "" {
		t.Fatal(c)
	}
	svc = service()
	reconcile(svc, "retry")
	if gh.creates != 1 {
		t.Fatal("duplicate attempt after restart")
	}
	gh.fail = nil
	gh.drift = true
	if res, e := svc.ResumeBackMerge(ctx, c.ID); e != nil || res.Merged || len(gh.mergedLog) != 0 {
		t.Fatal(res, e)
	}
	reconcile(service(), "waiting")
	if res, e := svc.ResumeBackMerge(ctx, c.ID); e != nil || !res.Merged {
		t.Fatal(res, e)
	}
	reconcile(service(), "merged")
	if len(gh.mergedLog) != 1 || gh.creates != 2 {
		t.Fatal("duplicate merge or PR")
	}
}

func TestBackMergeAgentOutputWaitsForRemote(t *testing.T) {
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	gh := &fakeBackMergeConnector{}
	gh.name = "github-nerv"
	gh.target = "sayaya1090/nerv"
	gh.allowPush = true
	no := false
	gh.prs = map[int]port.GitHubPRDetail{900: {Number: 900, HeadRef: "release/v1", BaseRef: "main", HeadSHA: "old", Mergeable: &no, State: "open"}}
	s := NewService(st, nil).WithConnectors(map[string]port.ExternalConnector{gh.name: gh})
	r := delivery.Release{ReleaseID: "REL-B", Zone: zone.Secure, State: delivery.ReleaseReleased, ReleaseBranch: "release/v1", BaseBranch: "main", Deployment: delivery.DeploymentPlan{Connector: gh.name}}
	calls := 0
	s.SetAutoMergeConflictResolver(func(ctx context.Context, _ string, pr delivery.ReleasePRStatus) ConflictResolvingPR {
		calls++
		c, e := s.LoadCase(ctx, pr.CaseID)
		if e != nil || c.BackMerge.PRNumber != 900 || c.ID != backMergeCaseID(r) {
			t.Fatalf("missing case before dispatch %v", e)
		}
		return ConflictResolvingPR{CaseID: c.ID, Status: ConflictResolveDelegated}
	})
	res := s.BackMergeReleasedBranchToMain(ctx, r)
	s.BackMergeReleasedBranchToMain(ctx, r)
	if calls != 1 || res.Merged {
		t.Fatal(res, calls)
	}
	c, _ := s.LoadCase(ctx, res.CaseID)
	if _, e := s.completeAutonomousVerified(ctx, c, "seat", "session", 1, "resolved", "sha", "", ""); e != nil {
		t.Fatal(e)
	}
	c, _ = s.LoadCase(ctx, c.ID)
	if c.State != caseflow.Coordinating {
		t.Fatal(c.State)
	}
	pr := gh.prs[900]
	pr.HeadSHA = "resolved"
	yes := true
	pr.Mergeable = &yes
	pr.MergeableState = "blocked"
	gh.prs[900] = pr
	if s.runBackMerge(ctx, r, true).Merged || len(gh.mergedLog) > 0 {
		t.Fatal("approval bypassed")
	}
	pr.MergeableState = "clean"
	gh.prs[900] = pr
	if !s.runBackMerge(ctx, r, true).Merged || len(gh.createdPRs) != 1 || calls != 1 {
		t.Fatal("failed to reuse same PR")
	}
	c, _ = s.LoadCase(ctx, c.ID)
	if c.State != caseflow.Verified {
		t.Fatal(c.State)
	}
}

func TestBackMergePermissionFailureIsDurable(t *testing.T) {
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := delivery.Release{ReleaseID: "REL-C", Zone: zone.Secure, ReleaseBranch: "release/v1"}
	res := NewService(st, nil).BackMergeReleasedBranchToMain(ctx, r)
	s := NewService(st, nil)
	c, e := s.LoadCase(ctx, res.CaseID)
	if e != nil || c.BackMerge.Status != "blocked" || c.BackMerge.Reason == "" || c.BackMerge.NextAction == "" {
		t.Fatal(c, e)
	}
	if s.BackMergeReleasedBranchToMain(ctx, r).SkippedReason != "blocked" {
		t.Fatal("unexpected automatic retry")
	}
}

func TestBackMergeRetryLimitAndAlreadyMerged(t *testing.T) {
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	gh := &trackedMergeConnector{fail: errors.New("HTTP 503")}
	gh.name = "github"
	gh.allowPush = true
	gh.target = "org/repo"
	svc := NewService(st, nil).WithConnectors(map[string]port.ExternalConnector{"github": gh})
	r := delivery.Release{ReleaseID: "REL-D", Zone: zone.Secure, ReleaseBranch: "release/v1", Deployment: delivery.DeploymentPlan{Connector: "github"}}
	for i := 1; i <= 4; i++ {
		res := svc.BackMergeReleasedBranchToMain(ctx, r)
		c, e := svc.LoadCase(ctx, res.CaseID)
		if e != nil || c.BackMerge.Attempts != i {
			t.Fatal(c, e)
		}
		p := *c.BackMerge
		if i == 4 && (p.Status != "blocked" || p.RetryAt != 0) {
			t.Fatal(p)
		}
		if i < 4 && (p.Status != "retry" || p.RetryAt == 0) {
			t.Fatal(p)
		}
		p.RetryAt = 0
		if err = svc.saveBackMerge(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	svc.BackMergeReleasedBranchToMain(ctx, r)
	if gh.creates != 4 {
		t.Fatal(gh.creates)
	}
	gh.fail = nil
	gh.prs = map[int]port.GitHubPRDetail{900: {Number: 900, HeadRef: "release/v1", BaseRef: "main", HeadSHA: "resolved", Merged: true, State: "closed"}}
	if res := svc.runBackMerge(ctx, r, true); !res.Merged || len(gh.mergedLog) != 0 {
		t.Fatal(res)
	}
}

func TestBackMergeRequiresCIForExactHead(t *testing.T) {
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	gh := &fakeBackMergeConnector{}
	gh.name = "github"
	gh.allowPush = true
	gh.target = "org/repo"
	svc := NewService(st, nil).WithConnectors(map[string]port.ExternalConnector{"github": gh})
	r := delivery.Release{ReleaseID: "REL-E", Zone: zone.Secure, ReleaseBranch: "release/v1", Deployment: delivery.DeploymentPlan{Connector: "github", RequiredWorkflows: []string{"ci.yml"}}}
	if res := svc.BackMergeReleasedBranchToMain(ctx, r); res.SkippedReason != "waiting" {
		t.Fatal(res)
	}
	head := gh.prs[900].HeadSHA
	gh.ciChecks = map[string][]delivery.CIWorkflowCheck{head: {{Workflow: "ci.yml", CommitSHA: "stale", Status: delivery.CIStatusPassed}}}
	if res := svc.runBackMerge(ctx, r, true); res.Merged || len(gh.mergedLog) > 0 {
		t.Fatal(res)
	}
	gh.ciChecks[head][0].CommitSHA = head
	if res := svc.runBackMerge(ctx, r, true); !res.Merged || len(gh.mergedLog) != 1 {
		t.Fatal(res)
	}
}
