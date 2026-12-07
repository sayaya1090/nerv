package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type fakeReleasePRConnector struct {
	name      string
	target    string
	allowPush bool
	prs       map[int]port.GitHubPRDetail
	ciChecks  map[string][]delivery.CIWorkflowCheck
	mergeSHA     string
	mergedLog    []port.GitHubPRMergeRequest
	dispatchLog  []struct {
		Workflow string
		Ref      string
		SHA      string
		Inputs   map[string]string
	}
}

func (f *fakeReleasePRConnector) Name() string   { return f.name }
func (f *fakeReleasePRConnector) Provider() string { return "github" }
func (f *fakeReleasePRConnector) Target() string { return f.target }
func (f *fakeReleasePRConnector) Zone() zone.Zone { return zone.Secure }
func (f *fakeReleasePRConnector) FetchOpenItems(_ context.Context) ([]port.ExternalIssueEnvelope, []port.ExternalPREnvelope, error) {
	return nil, nil, nil
}
func (f *fakeReleasePRConnector) VerifyAndParseWebhook(_ map[string]string, _ []byte) ([]port.ExternalIssueEnvelope, []port.ExternalPREnvelope, error) {
	return nil, nil, nil
}
func (f *fakeReleasePRConnector) PushGovernanceStatus(_ context.Context, _ port.ExternalStatusPush) error {
	return nil
}
func (f *fakeReleasePRConnector) AllowsPublicPush() bool { return f.allowPush }
func (f *fakeReleasePRConnector) EndpointOrigin() string { return "https://api.github.com" }
func (f *fakeReleasePRConnector) CommentOnIssue(_ context.Context, _ int, _ string) (port.GitHubCommentResult, error) {
	return port.GitHubCommentResult{}, nil
}
func (f *fakeReleasePRConnector) CreateIssue(_ context.Context, _ port.GitHubIssueCreateRequest) (port.GitHubIssueResult, error) {
	return port.GitHubIssueResult{}, nil
}
func (f *fakeReleasePRConnector) UpdateIssue(_ context.Context, _ int, _ port.GitHubIssueUpdateRequest) (port.GitHubIssueResult, error) {
	return port.GitHubIssueResult{}, nil
}
func (f *fakeReleasePRConnector) AddIssueLabels(_ context.Context, _ int, labels []string) ([]string, error) {
	return labels, nil
}
func (f *fakeReleasePRConnector) RemoveIssueLabel(_ context.Context, _ int, _ string) error { return nil }
func (f *fakeReleasePRConnector) AssignIssue(_ context.Context, _ int, _ []string) (port.GitHubIssueResult, error) {
	return port.GitHubIssueResult{}, nil
}
func (f *fakeReleasePRConnector) UnassignIssue(_ context.Context, _ int, _ []string) (port.GitHubIssueResult, error) {
	return port.GitHubIssueResult{}, nil
}
func (f *fakeReleasePRConnector) SetIssuePinned(_ context.Context, _ int, _ bool) (port.GitHubIssueResult, error) {
	return port.GitHubIssueResult{}, nil
}
func (f *fakeReleasePRConnector) GetPullRequestDetail(_ context.Context, number int) (port.GitHubPRDetail, error) {
	pr, ok := f.prs[number]
	if !ok {
		return port.GitHubPRDetail{}, errors.New("pr not found")
	}
	return pr, nil
}
func (f *fakeReleasePRConnector) SubmitPRReview(_ context.Context, _ int, _ port.GitHubPRReviewRequest) (port.GitHubPRReviewEntry, error) {
	return port.GitHubPRReviewEntry{}, nil
}
func (f *fakeReleasePRConnector) RequestPRReviewers(_ context.Context, _ int, _, _ []string) error {
	return nil
}
func (f *fakeReleasePRConnector) UpdatePullRequest(_ context.Context, number int, _ port.GitHubPRUpdateRequest) (port.GitHubPRDetail, error) {
	return f.prs[number], nil
}
func (f *fakeReleasePRConnector) MergePullRequest(_ context.Context, number int, req port.GitHubPRMergeRequest) (port.GitHubPRMergeResult, error) {
	pr, ok := f.prs[number]
	if !ok {
		return port.GitHubPRMergeResult{}, errors.New("pr not found")
	}
	f.mergedLog = append(f.mergedLog, req)
	pr.MergeSHA = f.mergeSHA
	pr.Merged = true
	pr.State = "closed"
	f.prs[number] = pr
	return port.GitHubPRMergeResult{
		Merged:  true,
		SHA:     f.mergeSHA,
		Message: "Pull Request successfully merged",
	}, nil
}
func (f *fakeReleasePRConnector) RequiredWorkflows() []string { return nil }
func (f *fakeReleasePRConnector) FetchCommitCIStatus(_ context.Context, commitSHA string, _ []string) ([]delivery.CIWorkflowCheck, error) {
	return f.ciChecks[commitSHA], nil
}
func (f *fakeReleasePRConnector) DispatchReleaseWorkflow(_ context.Context, workflow, ref, candidateSHA string, inputs map[string]string) error {
	f.dispatchLog = append(f.dispatchLog, struct {
		Workflow string
		Ref      string
		SHA      string
		Inputs   map[string]string
	}{Workflow: workflow, Ref: ref, SHA: candidateSHA, Inputs: inputs})
	return nil
}

func boolPtr(v bool) *bool { return &v }

func TestReleasePRGateInspectBlockMergeAndUpdateCandidateSHA(t *testing.T) {
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("fsstore.New: %v", err)
	}
	svc := NewService(st, nil).WithDeploymentTier("hybrid-zones")

	const (
		prHeadSHA  = "1111111111111111111111111111111111111111"
		oldCandSHA = "2222222222222222222222222222222222222222"
		mergeSHA   = "3333333333333333333333333333333333333333"
	)

	conn := &fakeReleasePRConnector{
		name:      "github-nerv",
		target:    "sayaya1090/nerv",
		allowPush: true,
		mergeSHA:  mergeSHA,
		prs: map[int]port.GitHubPRDetail{
			16: {
				Number:    16,
				Title:     "[CASE-28] 릴리즈 노트 워크플로 추가",
				State:     "open",
				Merged:    false,
				Mergeable: boolPtr(true),
				URL:       "https://github.com/sayaya1090/nerv/pull/16",
				HeadRef:   "nerv/case-28",
				HeadSHA:   prHeadSHA,
				BaseRef:   "main",
			},
		},
		ciChecks: map[string][]delivery.CIWorkflowCheck{
			prHeadSHA: {
				{Workflow: "ci.yml", Status: delivery.CIStatusPassed, CommitSHA: prHeadSHA},
			},
		},
	}
	svc.connectors = map[string]port.ExternalConnector{conn.Name(): conn}

	// 1. Open Case and record CasePRLinked event.
	c, err := svc.OpenCase(ctx, "CASE-28", "릴리즈 노트 워크플로 추가", zone.Secure, 30, 5.0)
	if err != nil {
		t.Fatalf("OpenCase: %v", err)
	}
	prPayload, _ := json.Marshal(caseflow.CasePullRequest{
		Connector:  "github-nerv",
		Repo:       "sayaya1090/nerv",
		Number:     16,
		URL:        "https://github.com/sayaya1090/nerv/pull/16",
		HeadBranch: "nerv/case-28",
		BaseBranch: "main",
		HeadSHA:    prHeadSHA,
		Title:      "[CASE-28] 릴리즈 노트 워크플로 추가",
	})
	if _, err := svc.store.AppendCase(ctx, c.ID, ledger.Event{
		Type:   ledger.CasePRLinked,
		CaseID: c.ID,
		Zone:   zone.Secure,
		Actor:  ledger.Actor{Kind: "coordinator", ID: "auto_pr"},
		Data:   prPayload,
	}); err != nil {
		t.Fatalf("AppendCase CasePRLinked: %v", err)
	}

	loadedCase, err := svc.LoadCase(ctx, c.ID)
	if err != nil || len(loadedCase.PullRequests) != 1 || loadedCase.PullRequests[0].Number != 16 {
		t.Fatalf("expected Case.PullRequests to contain PR #16, got %+v err=%v", loadedCase, err)
	}

	// 2. Plan a staging release including CASE-28 with passed milestone.
	rel := delivery.Release{
		ReleaseID:     "REL-PR-GATE-1",
		Version:       "v0.4.0",
		Title:         "PR 머지 게이트 테스트",
		Zone:          zone.Secure,
		IncludedCases: []string{"CASE-28"},
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "qa", Title: "QA", Status: delivery.MilestonePassed},
		},
		Deployment: delivery.DeploymentPlan{
			Environment:  delivery.EnvStaging,
			Strategy:     delivery.StrategyRolling,
			Connector:    "github-nerv",
			CandidateSHA: oldCandSHA,
			RollbackRef:  "v0.3.0",
		},
	}
	if _, err := svc.PlanRelease(ctx, rel); err != nil {
		t.Fatalf("PlanRelease: %v", err)
	}

	// 3. InspectReleasePRs reports 1 open PR with CI passed, and readiness blocks deployment.
	prRep := svc.InspectReleasePRs(ctx, rel)
	if prRep == nil || prRep.OpenCount != 1 || prRep.AllMerged || len(prRep.PullRequests) != 1 {
		t.Fatalf("unexpected initial PR report: %+v", prRep)
	}
	if prRep.PullRequests[0].CIStatus != "passed" {
		t.Fatalf("expected CIStatus=passed, got %+v", prRep.PullRequests[0])
	}
	readiness := rel.CheckReadiness(nil, nil)
	delivery.ApplyPRReadinessBlockers(&readiness, prRep)
	if readiness.Ready || len(readiness.Blockers) == 0 || !strings.Contains(readiness.Blockers[0], "PR #16") {
		t.Fatalf("expected readiness blocked by PR #16, got %+v", readiness)
	}
	if _, err := svc.DeployRelease(ctx, rel.ReleaseID, oldCandSHA); !errors.Is(err, delivery.ErrReleaseNotReady) {
		t.Fatalf("expected DeployRelease blocked by unmerged PR, got err=%v", err)
	}

	// 4. MergeReleasePRs merges PR #16 (squash) and automatically updates candidate_sha to mergeSHA.
	mRes, err := svc.MergeReleasePRs(ctx, rel.ReleaseID, MergeReleasePRsRequest{ActorID: "alice"})
	if err != nil {
		t.Fatalf("MergeReleasePRs failed: %v", err)
	}
	if !mRes.UpdatedSHA || mRes.CandidateSHA != mergeSHA || mRes.Release.Deployment.CandidateSHA != mergeSHA {
		t.Fatalf("expected candidate_sha updated to %s, got %+v", mergeSHA, mRes)
	}
	if len(conn.mergedLog) != 1 || conn.mergedLog[0].MergeMethod != "squash" || conn.mergedLog[0].SHA != prHeadSHA {
		t.Fatalf("unexpected merge request: %+v", conn.mergedLog)
	}
	if mRes.PRReport == nil || !mRes.PRReport.AllMerged || mRes.PRReport.MergedCount != 1 {
		t.Fatalf("expected refreshed PRReport all_merged=true, got %+v", mRes.PRReport)
	}

	// 5. After PR merge, DeployRelease succeeds with the updated candidate_sha!
	// Note: UpdateReleasePlan resets milestones when candidate_sha changes, so re-pass manual milestone first.
	if _, _, err := svc.UpdateReleaseMilestone(ctx, rel.ReleaseID, "qa", delivery.MilestonePassed, "", "", "alice"); err != nil {
		t.Fatalf("UpdateReleaseMilestone: %v", err)
	}
	deployed, err := svc.DeployRelease(ctx, rel.ReleaseID, mergeSHA)
	if err != nil {
		t.Fatalf("DeployRelease after PR merge failed: %v", err)
	}
	if deployed.State != delivery.ReleaseReleased {
		t.Fatalf("expected released state, got %s", deployed.State)
	}
}

func TestReleasePRGateBlocksConflictAndDraft(t *testing.T) {
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("fsstore.New: %v", err)
	}
	svc := NewService(st, nil).WithDeploymentTier("hybrid-zones")

	conn := &fakeReleasePRConnector{
		name:      "github-nerv",
		target:    "sayaya1090/nerv",
		allowPush: true,
		prs: map[int]port.GitHubPRDetail{
			21: {
				Number:    21,
				Title:     "충돌 PR",
				State:     "open",
				Mergeable: boolPtr(false),
				HeadRef:   "nerv/case-21",
				BaseRef:   "main",
			},
		},
	}
	svc.connectors = map[string]port.ExternalConnector{conn.Name(): conn}

	c, err := svc.OpenCase(ctx, "CASE-21", "충돌 케이스", zone.Secure, 30, 5.0)
	if err != nil {
		t.Fatalf("OpenCase: %v", err)
	}
	prPayload, _ := json.Marshal(caseflow.CasePullRequest{
		Connector: "github-nerv",
		Repo:      "sayaya1090/nerv",
		Number:    21,
	})
	_, _ = svc.store.AppendCase(ctx, c.ID, ledger.Event{
		Type:   ledger.CasePRLinked,
		CaseID: c.ID,
		Zone:   zone.Secure,
		Actor:  ledger.Actor{Kind: "coordinator", ID: "auto_pr"},
		Data:   prPayload,
	})

	rel := delivery.Release{
		ReleaseID:     "REL-PR-CONFLICT",
		Version:       "v0.4.1",
		Title:         "충돌 테스트",
		Zone:          zone.Secure,
		IncludedCases: []string{"CASE-21"},
		TestSchedule:  []delivery.TestMilestone{{MilestoneID: "qa", Title: "QA", Status: delivery.MilestonePassed}},
		Deployment: delivery.DeploymentPlan{
			Environment:  delivery.EnvStaging,
			Strategy:     delivery.StrategyRolling,
			Connector:    "github-nerv",
			CandidateSHA: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			RollbackRef:  "v0.4.0",
		},
	}
	if _, err := svc.PlanRelease(ctx, rel); err != nil {
		t.Fatalf("PlanRelease: %v", err)
	}

	prRep := svc.InspectReleasePRs(ctx, rel)
	if prRep == nil || prRep.ConflictCount != 1 {
		t.Fatalf("expected ConflictCount=1, got %+v", prRep)
	}
	if _, err := svc.MergeReleasePRs(ctx, rel.ReleaseID, MergeReleasePRsRequest{}); err == nil || !strings.Contains(err.Error(), "병합 충돌") {
		t.Fatalf("expected conflict error on MergeReleasePRs, got %v", err)
	}
}

func TestMergeReleasePRsAutoDispatchesCITests(t *testing.T) {
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	svc := NewService(st, nil).WithDeploymentTier("hybrid-zones")

	const (
		prHeadSHA  = "1111111111111111111111111111111111111111"
		oldCandSHA = "2222222222222222222222222222222222222222"
		mergeSHA   = "3333333333333333333333333333333333333333"
	)
	conn := &fakeReleasePRConnector{
		name:      "github-nerv",
		target:    "sayaya1090/nerv",
		allowPush: true,
		mergeSHA:  mergeSHA,
		prs: map[int]port.GitHubPRDetail{
			30: {
				Number:    30,
				Title:     "[CASE-37] auto dispatch after PR merge",
				State:     "open",
				Mergeable: boolPtr(true),
				HeadRef:   "nerv/case-37",
				BaseRef:   "main",
				HeadSHA:   prHeadSHA,
				URL:       "https://github.com/sayaya1090/nerv/pull/30",
			},
		},
		ciChecks: map[string][]delivery.CIWorkflowCheck{
			prHeadSHA: {
				{Workflow: "ci.yml", CommitSHA: prHeadSHA, Status: delivery.CIStatusPassed},
			},
			mergeSHA: {
				{Workflow: "ci.yml", CommitSHA: mergeSHA, Status: delivery.CIStatusMissing},
			},
		},
	}
	svc.WithConnectors(map[string]port.ExternalConnector{"github-nerv": conn})

	if _, err := svc.UpsertProject(ctx, delivery.Project{
		ProjectID:     "nerv-staging",
		Name:          "nerv-staging",
		RepoID:        "nerv",
		Zone:          zone.Secure,
		DefaultBranch: "main",
		CIConnector:   "github-nerv",
		Milestones: []delivery.ProjectMilestoneSpec{
			{
				MilestoneID:    "console-build",
				Title:          "Go 테스트(-race) · GWT 콘솔 빌드 · 데모 스모크",
				Mode:           "ci_auto",
				Workflow:       "ci.yml",
				Trigger:        "dispatch",
				WorkflowInputs: map[string]string{"stage": "{stage_id}", "version": "{version}"},
			},
		},
	}); err != nil {
		t.Fatalf("UpsertProject: %v", err)
	}

	c, err := svc.OpenCase(ctx, "CASE-37", "auto dispatch after merge", zone.Secure, 10, 1.0)
	if err != nil {
		t.Fatalf("OpenCase: %v", err)
	}
	prPayload, _ := json.Marshal(caseflow.CasePullRequest{
		Connector:  "github-nerv",
		Repo:       "sayaya1090/nerv",
		Number:     30,
		URL:        "https://github.com/sayaya1090/nerv/pull/30",
		HeadBranch: "nerv/case-37",
		BaseBranch: "main",
		HeadSHA:    prHeadSHA,
		Title:      "[CASE-37] auto dispatch after PR merge",
	})
	if _, err := svc.store.AppendCase(ctx, c.ID, ledger.Event{
		Type:   ledger.CasePRLinked,
		CaseID: c.ID,
		Zone:   zone.Secure,
		Actor:  ledger.Actor{Kind: "coordinator", ID: "auto_pr"},
		Data:   prPayload,
	}); err != nil {
		t.Fatalf("AppendCase CasePRLinked: %v", err)
	}

	rel := delivery.Release{
		ReleaseID:     "REL-PR-DISPATCH-1",
		ProjectID:     "nerv-staging",
		TargetIDs:     []string{"nerv-staging"},
		TargetRepoID:  "nerv",
		Version:       "v0.5.0",
		Title:         "PR 머지 후 자동 CI 디스패치 검증",
		Zone:          zone.Secure,
		IncludedCases: []string{"CASE-37"},
		TestSchedule: []delivery.TestMilestone{
			{
				MilestoneID:    "console-build",
				StageID:        "nerv-staging",
				Title:          "Go 테스트(-race) · GWT 콘솔 빌드 · 데모 스모크",
				Workflow:       "ci.yml",
				Trigger:        "dispatch",
				WorkflowInputs: map[string]string{"stage": "{stage_id}", "version": "{version}"},
				Status:         delivery.MilestonePending,
			},
		},
		Deployment: delivery.DeploymentPlan{
			Environment:       delivery.EnvStaging,
			Strategy:          delivery.StrategyRolling,
			Connector:         "github-nerv",
			CandidateSHA:      oldCandSHA,
			RequiredWorkflows: []string{"ci.yml"},
			RollbackRef:       "v0.4.0",
		},
	}
	if _, err := svc.PlanRelease(ctx, rel); err != nil {
		t.Fatalf("PlanRelease: %v", err)
	}

	mRes, err := svc.MergeReleasePRs(ctx, rel.ReleaseID, MergeReleasePRsRequest{ActorID: "alice"})
	if err != nil {
		t.Fatalf("MergeReleasePRs failed: %v", err)
	}
	if !mRes.UpdatedSHA || mRes.CandidateSHA != mergeSHA {
		t.Fatalf("expected UpdatedSHA=true and CandidateSHA=%s, got %+v", mergeSHA, mRes)
	}
	if mRes.TestDispatchError != "" {
		t.Fatalf("unexpected TestDispatchError: %q", mRes.TestDispatchError)
	}
	if len(conn.dispatchLog) != 1 {
		t.Fatalf("expected 1 automatic CI workflow dispatch after PR merge, got %d (%+v)", len(conn.dispatchLog), conn.dispatchLog)
	}
	d := conn.dispatchLog[0]
	if d.Workflow != "ci.yml" || d.Ref != "main" || d.SHA != mergeSHA {
		t.Fatalf("unexpected dispatch args: %+v", d)
	}
	if d.Inputs["stage"] != "nerv-staging" || d.Inputs["version"] != "v0.5.0" {
		t.Fatalf("expected expanded workflow inputs, got %+v", d.Inputs)
	}
	disp, ok := mRes.Release.TestDispatchFor("nerv-staging", "ci.yml")
	if !ok || disp.CandidateSHA != mergeSHA || disp.State != "accepted" {
		t.Fatalf("expected recorded accepted TestDispatch for mergeSHA, got ok=%v disp=%+v", ok, disp)
	}
	retry, err := svc.MergeReleasePRs(ctx, rel.ReleaseID, MergeReleasePRsRequest{Repo: conn.target, PRNumber: 30})
	if err != nil || retry.TestDispatchError != "" || !retry.TestsChecked || retry.UpdatedSHA || len(conn.dispatchLog) != 1 || len(conn.mergedLog) != 1 {
		t.Fatalf("repeat merge should reconcile without duplicate merge or CI dispatch: %+v, %v", retry, err)
	}
}
