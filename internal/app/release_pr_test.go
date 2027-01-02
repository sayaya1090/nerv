package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type fakeReleasePRConnector struct {
	name        string
	target      string
	allowPush   bool
	prs         map[int]port.GitHubPRDetail
	ciChecks    map[string][]delivery.CIWorkflowCheck
	initialTip  string
	mergeSHA    string
	mergedLog   []port.GitHubPRMergeRequest
	dispatchLog []struct {
		Workflow string
		Ref      string
		SHA      string
		Inputs   map[string]string
	}
}

func (f *fakeReleasePRConnector) Name() string     { return f.name }
func (f *fakeReleasePRConnector) Provider() string { return "github" }
func (f *fakeReleasePRConnector) Target() string   { return f.target }
func (f *fakeReleasePRConnector) Zone() zone.Zone  { return zone.Secure }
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
func (f *fakeReleasePRConnector) RemoveIssueLabel(_ context.Context, _ int, _ string) error {
	return nil
}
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
	t.Parallel()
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
		ReleaseBranch: "none",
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
	readiness := rel.CheckReadiness(nil, nil, time.Now())
	delivery.ApplyPRReadinessBlockers(&readiness, prRep)
	if readiness.Ready || len(readiness.Blockers) == 0 || !strings.Contains(readiness.Blockers[0], "PR #16") {
		t.Fatalf("expected readiness blocked by PR #16, got %+v", readiness)
	}
	if _, err := svc.DeployRelease(ctx, rel.ReleaseID, oldCandSHA); !errors.Is(err, delivery.ErrReleaseNotReady) {
		t.Fatalf("expected DeployRelease blocked by unmerged PR, got err=%v", err)
	}

	// 4. MergeReleasePRs merges PR #16 (squash) and automatically updates candidate_sha to mergeSHA.
	var progressEvents []ReleaseProgressEvent
	moveCaseState1601(t, st, c.ID, caseflow.Investigating, caseflow.Verified)
	mRes, err := svc.MergeReleasePRs(ctx, rel.ReleaseID, MergeReleasePRsRequest{
		ActorID: "alice",
		OnProgress: func(ev ReleaseProgressEvent) {
			progressEvents = append(progressEvents, ev)
		},
	})
	if err != nil {
		t.Fatalf("MergeReleasePRs failed: %v", err)
	}
	if len(progressEvents) < 4 {
		t.Fatalf("expected >=4 determinate progress events during MergeReleasePRs, got %d (%+v)", len(progressEvents), progressEvents)
	}
	prevCur := -1
	for _, ev := range progressEvents {
		if ev.ReleaseID != rel.ReleaseID || ev.Total != 3 || ev.Current < prevCur || ev.Current > ev.Total || strings.TrimSpace(ev.Label) == "" {
			t.Fatalf("invalid progress event: %+v (prev=%d)", ev, prevCur)
		}
		prevCur = ev.Current
	}
	if progressEvents[len(progressEvents)-1].Current != progressEvents[len(progressEvents)-1].Total {
		t.Fatalf("expected final progress event to reach 100%%, got %+v", progressEvents[len(progressEvents)-1])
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
	t.Parallel()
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
		ReleaseBranch: "none",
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
	moveCaseState1601(t, st, c.ID, caseflow.Investigating, caseflow.Verified)
	if _, err := svc.MergeReleasePRs(ctx, rel.ReleaseID, MergeReleasePRsRequest{}); err == nil || !strings.Contains(err.Error(), "Merge 충돌") {
		t.Fatalf("expected conflict error on MergeReleasePRs, got %v", err)
	}
}

func TestMergeReleasePRsAutoDispatchesCITests(t *testing.T) {
	t.Parallel()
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
		BackMergeSettings: delivery.BackMergeSettings{BackMergeMode: "disabled", PRUsage: "allowed"}, ProjectID: "nerv-staging",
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
	moveCaseState1601(t, svc.store.(*jsonl.Store), c.ID, caseflow.Investigating, caseflow.Verified)

	rel := delivery.Release{
		ReleaseID:     "REL-PR-DISPATCH-1",
		ProjectID:     "nerv-staging",
		TargetIDs:     []string{"nerv-staging"},
		TargetRepoID:  "nerv",
		ReleaseBranch: "none",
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

	var progressEvents []ReleaseProgressEvent
	mRes, err := svc.MergeReleasePRs(ctx, rel.ReleaseID, MergeReleasePRsRequest{
		ActorID: "alice",
		OnProgress: func(ev ReleaseProgressEvent) {
			progressEvents = append(progressEvents, ev)
		},
	})
	if err != nil {
		t.Fatalf("MergeReleasePRs failed: %v", err)
	}
	if len(progressEvents) < 4 {
		t.Fatalf("expected >=4 determinate progress events during MergeReleasePRs, got %d (%+v)", len(progressEvents), progressEvents)
	}
	prevCur := -1
	for _, ev := range progressEvents {
		if ev.ReleaseID != rel.ReleaseID || ev.Total != 3 || ev.Current < prevCur || ev.Current > ev.Total || strings.TrimSpace(ev.Label) == "" {
			t.Fatalf("invalid progress event: %+v (prev=%d)", ev, prevCur)
		}
		prevCur = ev.Current
	}
	if progressEvents[len(progressEvents)-1].Current != progressEvents[len(progressEvents)-1].Total {
		t.Fatalf("expected final progress event to reach 100%%, got %+v", progressEvents[len(progressEvents)-1])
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

func TestMergeReleasePRs_BlocksOnHeadSHADriftAndMergesAfterRepin(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	svc := NewService(st, nil).WithDeploymentTier("hybrid-zones")

	const (
		headV1   = "1111111111111111111111111111111111111111"
		headV2   = "2222222222222222222222222222222222222222"
		mergeSHA = "3333333333333333333333333333333333333333"
	)

	conn := &fakeReleasePRConnector{
		name:      "github-nerv",
		target:    "sayaya1090/nerv",
		allowPush: true,
		mergeSHA:  mergeSHA,
		prs: map[int]port.GitHubPRDetail{
			41: {
				Number:    41,
				Title:     "[CASE-PIN-1] PR HEAD SHA 고정 검증",
				State:     "open",
				Merged:    false,
				Mergeable: boolPtr(true),
				URL:       "https://github.com/sayaya1090/nerv/pull/41",
				HeadRef:   "nerv/case-pin-1",
				HeadSHA:   headV1,
				BaseRef:   "main",
			},
		},
	}
	svc.connectors = map[string]port.ExternalConnector{conn.Name(): conn}

	c, err := svc.OpenCase(ctx, "CASE-PIN-1", "PR HEAD SHA 고정 검증", zone.Secure, 30, 5.0)
	if err != nil {
		t.Fatalf("OpenCase: %v", err)
	}
	prPayload, _ := json.Marshal(caseflow.CasePullRequest{
		Connector:  "github-nerv",
		Repo:       "sayaya1090/nerv",
		Number:     41,
		URL:        "https://github.com/sayaya1090/nerv/pull/41",
		HeadBranch: "nerv/case-pin-1",
		BaseBranch: "main",
		HeadSHA:    headV1,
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
	moveCaseState1601(t, svc.store.(*jsonl.Store), c.ID, caseflow.Investigating, caseflow.Verified)

	rel := delivery.Release{
		ReleaseID:     "REL-PIN-1",
		ReleaseBranch: "none",
		Version:       "v0.7.0",
		Title:         "PR HEAD SHA 고정 테스트",
		Zone:          zone.Secure,
		IncludedCases: []string{"CASE-PIN-1"},
		PinnedPRs: []delivery.PinnedReleasePR{
			{
				CaseID:    "CASE-PIN-1",
				Connector: "github-nerv",
				Repo:      "sayaya1090/nerv",
				Number:    41,
				HeadSHA:   headV1,
			},
		},
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "qa", Title: "QA", Status: delivery.MilestonePassed},
		},
		Deployment: delivery.DeploymentPlan{
			Environment: delivery.EnvStaging,
			Strategy:    delivery.StrategyRolling,
			Connector:   "github-nerv",
			RollbackRef: "v0.6.0",
		},
	}
	if _, err := svc.PlanRelease(ctx, rel); err != nil {
		t.Fatalf("PlanRelease: %v", err)
	}

	// Simulate an extra unreviewed commit pushed onto PR #41 right before merge!
	pr41 := conn.prs[41]
	pr41.HeadSHA = headV2
	conn.prs[41] = pr41

	rel.ReleaseBranch = "" // PlanRelease normalizes the direct-mode sentinel.
	prRep := svc.InspectReleasePRs(ctx, rel)
	if prRep == nil || len(prRep.PullRequests) != 1 {
		t.Fatalf("expected 1 PR in report, got %+v", prRep)
	}
	if !prRep.PullRequests[0].HeadSHADrifted || prRep.PullRequests[0].PinnedHeadSHA != headV1 || prRep.PullRequests[0].HeadSHA != headV2 {
		t.Fatalf("expected HeadSHADrifted=true (pinned=%s, live=%s), got %+v", headV1, headV2, prRep.PullRequests[0])
	}
	readiness := rel.CheckReadiness(nil, nil, time.Now())
	delivery.ApplyPRReadinessBlockers(&readiness, prRep)
	if readiness.Ready || !strings.Contains(strings.Join(readiness.Blockers, " | "), "HEAD SHA가 고정 시점") {
		t.Fatalf("expected readiness blocker for HEAD SHA drift, got %+v", readiness)
	}

	// MergeReleasePRs MUST fail-closed without calling GitHub MergePullRequest!
	if _, err := svc.MergeReleasePRs(ctx, rel.ReleaseID, MergeReleasePRsRequest{ActorID: "alice"}); !errors.Is(err, delivery.ErrPRHeadSHAMismatch) {
		t.Fatalf("expected ErrPRHeadSHAMismatch when PR HEAD SHA drifted, got %v", err)
	}
	if len(conn.mergedLog) != 0 {
		t.Fatalf("expected 0 GitHub merge calls on HEAD SHA drift, got %d", len(conn.mergedLog))
	}

	// Re-pin PR #41 to headV2 via UpdateReleasePlan -> merge now succeeds with headV2!
	if _, err := svc.UpdateReleasePlan(ctx, rel.ReleaseID, ReleasePlanPatch{
		HasPinnedPRs: true,
		PinnedPRs: []delivery.PinnedReleasePR{
			{
				CaseID:    "CASE-PIN-1",
				Connector: "github-nerv",
				Repo:      "sayaya1090/nerv",
				Number:    41,
				HeadSHA:   headV2,
			},
		},
	}); err != nil {
		t.Fatalf("UpdateReleasePlan re-pin failed: %v", err)
	}

	mRes, err := svc.MergeReleasePRs(ctx, rel.ReleaseID, MergeReleasePRsRequest{ActorID: "alice"})
	if err != nil {
		t.Fatalf("MergeReleasePRs after re-pin failed: %v", err)
	}
	if len(conn.mergedLog) != 1 || conn.mergedLog[0].SHA != headV2 {
		t.Fatalf("expected 1 GitHub merge call with SHA=%s, got %+v", headV2, conn.mergedLog)
	}
	if mRes.CandidateSHA != mergeSHA || !mRes.UpdatedSHA {
		t.Fatalf("expected candidate_sha updated to %s, got %+v", mergeSHA, mRes)
	}
}

func TestMergeReleasePRs_BlocksOutOfScopeRepoAndUnincludedCasePRs(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	svc := NewService(st, nil).WithDeploymentTier("hybrid-zones")

	const (
		inScopeHead  = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		outScopeHead = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
		outsideHead  = "cccccccccccccccccccccccccccccccccccccccc"
		mergeSHA     = "dddddddddddddddddddddddddddddddddddddddd"
	)

	connMain := &fakeReleasePRConnector{
		name:      "github-nerv",
		target:    "sayaya1090/nerv",
		allowPush: true,
		mergeSHA:  mergeSHA,
		prs: map[int]port.GitHubPRDetail{
			51: {
				Number:    51,
				Title:     "[CASE-SCOPE-1] In-scope PR",
				State:     "open",
				Mergeable: boolPtr(true),
				URL:       "https://github.com/sayaya1090/nerv/pull/51",
				HeadRef:   "nerv/case-scope-1",
				HeadSHA:   inScopeHead,
				BaseRef:   "main",
			},
			77: {
				Number:    77,
				Title:     "[CASE-OUTSIDE] Unincluded Case PR",
				State:     "open",
				Mergeable: boolPtr(true),
				URL:       "https://github.com/sayaya1090/nerv/pull/77",
				HeadRef:   "nerv/case-outside",
				HeadSHA:   outsideHead,
				BaseRef:   "main",
			},
		},
	}
	connOther := &fakeReleasePRConnector{
		name:      "github-other",
		target:    "other-org/unrelated",
		allowPush: true,
		mergeSHA:  "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee",
		prs: map[int]port.GitHubPRDetail{
			99: {
				Number:    99,
				Title:     "[CASE-SCOPE-1] Out-of-scope Repo PR",
				State:     "open",
				Mergeable: boolPtr(true),
				URL:       "https://github.com/other-org/unrelated/pull/99",
				HeadRef:   "nerv/case-scope-1",
				HeadSHA:   outScopeHead,
				BaseRef:   "main",
			},
		},
	}
	svc.connectors = map[string]port.ExternalConnector{
		connMain.Name():  connMain,
		connOther.Name(): connOther,
	}

	cIn, err := svc.OpenCase(ctx, "CASE-SCOPE-1", "범위 검증 케이스", zone.Secure, 30, 5.0)
	if err != nil {
		t.Fatalf("OpenCase CASE-SCOPE-1: %v", err)
	}
	for _, link := range []caseflow.CasePullRequest{
		{Connector: "github-nerv", Repo: "sayaya1090/nerv", Number: 51, HeadBranch: "nerv/case-scope-1", BaseBranch: "main", HeadSHA: inScopeHead},
		{Connector: "github-other", Repo: "other-org/unrelated", Number: 99, HeadBranch: "nerv/case-scope-1", BaseBranch: "main", HeadSHA: outScopeHead},
	} {
		b, _ := json.Marshal(link)
		if _, err := svc.store.AppendCase(ctx, cIn.ID, ledger.Event{
			Type: ledger.CasePRLinked, CaseID: cIn.ID, Zone: zone.Secure,
			Actor: ledger.Actor{Kind: "coordinator", ID: "auto_pr"}, Data: b,
		}); err != nil {
			t.Fatalf("AppendCase CasePRLinked: %v", err)
		}
	}

	cOut, err := svc.OpenCase(ctx, "CASE-OUTSIDE", "미포함 케이스", zone.Secure, 30, 5.0)
	if err != nil {
		t.Fatalf("OpenCase CASE-OUTSIDE: %v", err)
	}
	bOut, _ := json.Marshal(caseflow.CasePullRequest{
		Connector: "github-nerv", Repo: "sayaya1090/nerv", Number: 77, HeadBranch: "nerv/case-outside", BaseBranch: "main", HeadSHA: outsideHead,
	})
	if _, err := svc.store.AppendCase(ctx, cOut.ID, ledger.Event{
		Type: ledger.CasePRLinked, CaseID: cOut.ID, Zone: zone.Secure,
		Actor: ledger.Actor{Kind: "coordinator", ID: "auto_pr"}, Data: bOut,
	}); err != nil {
		t.Fatalf("AppendCase CASE-OUTSIDE: %v", err)
	}
	moveCaseState1601(t, svc.store.(*jsonl.Store), cIn.ID, caseflow.Investigating, caseflow.Verified)
	moveCaseState1601(t, svc.store.(*jsonl.Store), cOut.ID, caseflow.Investigating, caseflow.Verified)

	rel := delivery.Release{
		ReleaseID:     "REL-SCOPE-1",
		ReleaseBranch: "none",
		TargetRepoID:  "sayaya1090/nerv",
		Version:       "v0.7.1",
		Title:         "범위 외 PR 차단 테스트",
		Zone:          zone.Secure,
		IncludedCases: []string{"CASE-SCOPE-1"},
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "qa", Title: "QA", Status: delivery.MilestonePassed},
		},
		Deployment: delivery.DeploymentPlan{
			Environment: delivery.EnvStaging,
			Strategy:    delivery.StrategyRolling,
			Connector:   "github-nerv",
			RollbackRef: "v0.7.0",
		},
	}
	if _, err := svc.PlanRelease(ctx, rel); err != nil {
		t.Fatalf("PlanRelease: %v", err)
	}

	// InspectReleasePRs must include ONLY PR #51 (sayaya1090/nerv), excluding #99 (other-org/unrelated) and #77 (CASE-OUTSIDE).
	prRep := svc.InspectReleasePRs(ctx, rel)
	if prRep == nil || len(prRep.PullRequests) != 1 || prRep.PullRequests[0].Number != 51 || prRep.PullRequests[0].Repo != "sayaya1090/nerv" {
		t.Fatalf("expected only in-scope PR #51, got %+v", prRep)
	}

	// Explicitly attempting to merge out-of-scope repo PR #99 or unincluded case PR #77 MUST fail with ErrPROutOfScope.
	if _, err := svc.MergeReleasePRs(ctx, rel.ReleaseID, MergeReleasePRsRequest{Repo: "other-org/unrelated", PRNumber: 99}); !errors.Is(err, delivery.ErrPROutOfScope) {
		t.Fatalf("expected ErrPROutOfScope for other-org/unrelated#99, got %v", err)
	}
	if _, err := svc.MergeReleasePRs(ctx, rel.ReleaseID, MergeReleasePRsRequest{Repo: "sayaya1090/nerv", PRNumber: 77}); !errors.Is(err, delivery.ErrPROutOfScope) {
		t.Fatalf("expected ErrPROutOfScope for unincluded case PR #77, got %v", err)
	}

	// Merging all release PRs merges ONLY #51 and never touches connOther or #77.
	if _, err := svc.MergeReleasePRs(ctx, rel.ReleaseID, MergeReleasePRsRequest{ActorID: "alice"}); err != nil {
		t.Fatalf("MergeReleasePRs in-scope failed: %v", err)
	}
	if len(connMain.mergedLog) != 1 || connMain.mergedLog[0].SHA != inScopeHead {
		t.Fatalf("expected only PR #51 merged on connMain, got %+v", connMain.mergedLog)
	}
	if len(connOther.mergedLog) != 0 {
		t.Fatalf("expected 0 merges on out-of-scope connector, got %+v", connOther.mergedLog)
	}
}

func TestReleasePRReportFiltersOutOfScopeBranchWhenReleaseBranchPRMatches(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	svc := NewService(st, nil).WithDeploymentTier("hybrid-zones")

	conn := &fakeReleasePRConnector{
		name:       "github-nerv",
		target:     "sayaya1090/nerv",
		initialTip: "ee8569ae9d414bda45f5a77bd8eec11a59c39d62",
		allowPush:  true,
		prs: map[int]port.GitHubPRDetail{
			// Legacy back-merge PR targeting main with a merge conflict.
			699: {
				Number:    699,
				Title:     "nerv(REL-2026.12.25-v0.10.86): back-merge release/v0.10.86 into main",
				State:     "open",
				Merged:    false,
				Mergeable: boolPtr(false),
				HeadRef:   "release/v0.10.86",
				BaseRef:   "main",
				HeadSHA:   "05e01b7589858a757f3f3b56b33a62deabe2b9af",
				URL:       "https://github.com/sayaya1090/nerv/pull/699",
			},
			// Current release branch PR for the same case, already merged.
			741: {
				Number:   741,
				Title:    "[CASE-NERV-699] nerv(REL-2026.12.25-v0.10.86): back-merge release/v0.10.86 into main",
				State:    "closed",
				Merged:   true,
				MergeSHA: "ee8569ae9d414bda45f5a77bd8eec11a59c39d62",
				HeadRef:  "nerv/case-nerv-699",
				BaseRef:  "release/v0.10.88",
				HeadSHA:  "80e205f711af27697d24f95b0343323038c7e248",
				URL:      "https://github.com/sayaya1090/nerv/pull/741",
			},
		},
	}
	svc.WithConnectors(map[string]port.ExternalConnector{conn.Name(): conn})

	c, err := svc.OpenCase(ctx, "CASE-NERV-699", "back-merge", zone.Secure, 30, 5.0)
	if err != nil {
		t.Fatalf("OpenCase: %v", err)
	}
	for _, pr := range []caseflow.CasePullRequest{
		{Connector: "github-nerv", Repo: "sayaya1090/nerv", Number: 741, HeadBranch: "nerv/case-nerv-699", BaseBranch: "release/v0.10.88"},
		{Connector: "github-nerv", Repo: "sayaya1090/nerv", Number: 699, HeadBranch: "release/v0.10.86", BaseBranch: "main"},
	} {
		payload, _ := json.Marshal(pr)
		if _, err := svc.store.AppendCase(ctx, c.ID, ledger.Event{
			Type:   ledger.CasePRLinked,
			CaseID: c.ID,
			Zone:   zone.Secure,
			Actor:  ledger.Actor{Kind: "coordinator", ID: "auto_pr"},
			Data:   payload,
		}); err != nil {
			t.Fatal(err)
		}
	}

	rel := delivery.Release{
		ReleaseID:     "REL-2026.12.25-v0.10.88",
		Version:       "v0.10.88",
		Title:         "NERV v0.10.88",
		Zone:          zone.Secure,
		ReleaseBranch: "release/v0.10.88",
		IncludedCases: []string{"CASE-NERV-699"},
		Deployment: delivery.DeploymentPlan{
			Environment: delivery.EnvStaging,
			Strategy:    delivery.StrategyRolling,
			Connector:   "github-nerv",
			RollbackRef: "v0.10.87",
		},
	}

	prRep := svc.InspectReleasePRs(ctx, rel)
	if prRep == nil {
		t.Fatalf("expected non-nil ReleasePRReport")
	}
	if len(prRep.PullRequests) != 1 || prRep.PullRequests[0].Number != 741 {
		t.Fatalf("expected only release-branch PR #741 in report, got %+v", prRep.PullRequests)
	}
	if !prRep.AllMerged || prRep.MergedCount != 1 || prRep.OpenCount != 0 || prRep.ConflictCount != 0 {
		t.Fatalf("expected all_merged=true, merged=1, open=0, conflict=0; got %+v", prRep)
	}
}
