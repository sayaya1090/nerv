package app

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestAutoMergeReleasePRs_MergesCleanSkipsConflictsAndUpdatesCandidateSHA(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mergeableTrue := true
	mergeableFalse := false
	fakeGH := &fakeReleasePRConnector{
		name:      "github-nerv",
		target:    "sayaya1090/nerv",
		allowPush: true,
		mergeSHA:  "9999888877776666555544443333222211110000",
		prs: map[int]port.GitHubPRDetail{
			101: {
				Number:    101,
				State:     "open",
				Mergeable: &mergeableTrue,
				HeadRef:   "nerv/case-101",
				BaseRef:   "main",
				HeadSHA:   "aaaa1111aaaa1111aaaa1111aaaa1111aaaa1111",
				URL:       "https://github.com/sayaya1090/nerv/pull/101",
			},
			102: {
				Number:    102,
				State:     "open",
				Mergeable: &mergeableFalse,
				HeadRef:   "nerv/case-102",
				BaseRef:   "main",
				HeadSHA:   "bbbb2222bbbb2222bbbb2222bbbb2222bbbb2222",
				URL:       "https://github.com/sayaya1090/nerv/pull/102",
			},
		},
	}

	svc := NewService(st, nil).WithConnectors(map[string]port.ExternalConnector{
		"github-nerv": fakeGH,
	})

	// Open two cases and link PR #101 (clean) and PR #102 (conflicted).
	for _, tc := range []struct {
		caseID string
		prNum  int
	}{
		{"CASE-101", 101},
		{"CASE-102", 102},
	} {
		if _, err := svc.OpenCase(ctx, tc.caseID, "test "+tc.caseID, zone.Secure, 30, 5); err != nil {
			t.Fatal(err)
		}
		prBytes, _ := json.Marshal(caseflow.CasePullRequest{
			Connector: "github-nerv",
			Repo:      "sayaya1090/nerv",
			Number:    tc.prNum,
			URL:       fakeGH.prs[tc.prNum].URL,
		})
		if _, err := st.AppendCase(ctx, tc.caseID, ledger.Event{
			Type:   ledger.CasePRLinked,
			CaseID: tc.caseID,
			Zone:   zone.Secure,
			Data:   prBytes,
		}); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := svc.PlanRelease(ctx, delivery.Release{
		ReleaseID:     "REL-AUTO-1",
		Version:       "v0.10.69",
		Title:         "Auto merge test",
		ReleaseBranch: "none",
		Zone:          zone.Secure,
		IncludedCases: []string{"CASE-101", "CASE-102"},
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "ci-build", Title: "CI Build", Status: delivery.MilestonePending},
		},
		Deployment: delivery.DeploymentPlan{
			Environment:  delivery.EnvStaging,
			Strategy:     delivery.StrategyRolling,
			Connector:    "github-nerv",
			RollbackRef:  "HEAD~1",
			CandidateSHA: "0000111100001111000011110000111100001111",
		},
	}); err != nil {
		t.Fatalf("PlanRelease: %v", err)
	}

	res := svc.AutoMergeReleasePRs(ctx, "REL-AUTO-1", "squash", "operator")
	if !res.Attempted {
		t.Fatal("expected Attempted=true")
	}
	if res.MergedCount != 1 || len(res.Merged) != 1 || res.Merged[0].Number != 101 {
		t.Fatalf("expected PR #101 merged, got %+v", res)
	}
	if len(res.ConflictPRs) != 1 || res.ConflictPRs[0].Number != 102 || res.ConflictPRs[0].Reason != "conflict" {
		t.Fatalf("expected PR #102 recorded as conflict, got %+v", res.ConflictPRs)
	}
	if res.CandidateSHA != fakeGH.mergeSHA {
		t.Fatalf("expected candidate_sha updated to %s, got %s", fakeGH.mergeSHA, res.CandidateSHA)
	}
	// Verify intermediate test dispatch was skipped so handlePlanRelease runs it once after all merges.
	if len(fakeGH.dispatchLog) != 0 {
		t.Fatalf("expected 0 intermediate workflow dispatches, got %d", len(fakeGH.dispatchLog))
	}
	rels, err := svc.ListReleases(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	if got := rels["REL-AUTO-1"].Deployment.CandidateSHA; got != fakeGH.mergeSHA {
		t.Fatalf("persisted release candidate_sha = %s, want %s", got, fakeGH.mergeSHA)
	}
}

func TestAutoMergeReleasePRs_AutoResolvesConflictsAndEnforcesRetryLimit(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mergeableTrue := true
	mergeableFalse := false
	fakeGH := &fakeReleasePRConnector{
		name:      "github-nerv",
		target:    "sayaya1090/nerv",
		allowPush: true,
		mergeSHA:  "1111222233334444555566667777888899990000",
		prs: map[int]port.GitHubPRDetail{
			201: {
				Number:    201,
				State:     "open",
				Mergeable: &mergeableTrue,
				HeadRef:   "nerv/case-201",
				BaseRef:   "main",
				HeadSHA:   "cccc1111cccc1111cccc1111cccc1111cccc1111",
				URL:       "https://github.com/sayaya1090/nerv/pull/201",
			},
			202: {
				Number:    202,
				State:     "open",
				Mergeable: &mergeableFalse,
				HeadRef:   "nerv/case-202",
				BaseRef:   "main",
				HeadSHA:   "dddd2222dddd2222dddd2222dddd2222dddd2222",
				URL:       "https://github.com/sayaya1090/nerv/pull/202",
			},
		},
	}

	svc := NewService(st, nil).WithConnectors(map[string]port.ExternalConnector{
		"github-nerv": fakeGH,
	})
	for _, tc := range []struct {
		caseID string
		prNum  int
	}{
		{"CASE-201", 201},
		{"CASE-202", 202},
	} {
		if _, err := svc.OpenCase(ctx, tc.caseID, "test "+tc.caseID, zone.Secure, 30, 5); err != nil {
			t.Fatal(err)
		}
		prBytes, _ := json.Marshal(caseflow.CasePullRequest{
			Connector: "github-nerv",
			Repo:      "sayaya1090/nerv",
			Number:    tc.prNum,
			URL:       fakeGH.prs[tc.prNum].URL,
		})
		if _, err := st.AppendCase(ctx, tc.caseID, ledger.Event{
			Type:   ledger.CasePRLinked,
			CaseID: tc.caseID,
			Zone:   zone.Secure,
			Data:   prBytes,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.PlanRelease(ctx, delivery.Release{
		ReleaseID:     "REL-AUTO-CONFLICT",
		Version:       "v0.10.71",
		Title:         "Auto conflict resolve test",
		ReleaseBranch: "none",
		Zone:          zone.Secure,
		IncludedCases: []string{"CASE-201", "CASE-202"},
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "ci-build", Title: "CI Build", Status: delivery.MilestonePending},
		},
		Deployment: delivery.DeploymentPlan{
			Environment:  delivery.EnvStaging,
			Strategy:     delivery.StrategyRolling,
			Connector:    "github-nerv",
			RollbackRef:  "HEAD~1",
			CandidateSHA: "0000111100001111000011110000111100001111",
		},
	}); err != nil {
		t.Fatalf("PlanRelease: %v", err)
	}

	var progressLabels []string
	resolveCalls := 0
	opts := AutoMergeOptions{
		OnProgress: func(ev ReleaseProgressEvent) {
			progressLabels = append(progressLabels, ev.Label)
		},
		OnConflictResolve: func(ctx context.Context, releaseID string, pr delivery.ReleasePRStatus) ConflictResolvingPR {
			resolveCalls++
			svc.RegisterPendingReleaseRemerge(pr.CaseID, releaseID, "squash", "operator")
			return ConflictResolvingPR{
				CaseID:    pr.CaseID,
				Repo:      pr.Repo,
				Number:    pr.Number,
				Status:    "delegated",
				RequestID: "req-conflict-1",
			}
		},
	}

	// Attempt 1: PR #201 merges, PR #202 triggers conflict delegation + registers pending re-merge.
	res1 := svc.AutoMergeReleasePRsWithOptions(ctx, "REL-AUTO-CONFLICT", "squash", "operator", opts)
	if res1.MergedCount != 1 || len(res1.ConflictResolving) != 1 || res1.ConflictResolving[0].Status != "delegated" {
		t.Fatalf("unexpected attempt 1 result: %+v", res1)
	}
	if len(progressLabels) < 3 {
		t.Fatalf("expected live progress events during AutoMergeReleasePRsWithOptions, got %v", progressLabels)
	}
	pending, ok := svc.ConsumePendingReleaseRemerge("CASE-202")
	if !ok || pending.ReleaseID != "REL-AUTO-CONFLICT" {
		t.Fatalf("expected pending re-merge registered for CASE-202, got ok=%v pending=%+v", ok, pending)
	}
	if _, dup := svc.ConsumePendingReleaseRemerge("CASE-202"); dup {
		t.Fatal("expected ConsumePendingReleaseRemerge to pop entry once")
	}

	// Attempt 2 (still within MaxAutoConflictResolveRetries=2): allowed.
	res2 := svc.AutoMergeReleasePRsWithOptions(ctx, "REL-AUTO-CONFLICT", "squash", "operator", opts)
	if len(res2.ConflictResolving) != 1 || res2.ConflictResolving[0].Status != "delegated" || resolveCalls != 2 {
		t.Fatalf("expected attempt 2 delegated (calls=%d), got %+v", resolveCalls, res2.ConflictResolving)
	}

	// Attempt 3 (exceeds MaxAutoConflictResolveRetries=2): blocked with limit_reached without calling resolver!
	res3 := svc.AutoMergeReleasePRsWithOptions(ctx, "REL-AUTO-CONFLICT", "squash", "operator", opts)
	if len(res3.ConflictResolving) != 1 || res3.ConflictResolving[0].Status != "limit_reached" || resolveCalls != 2 {
		t.Fatalf("expected attempt 3 limit_reached with resolveCalls still 2 (got %d): %+v", resolveCalls, res3.ConflictResolving)
	}
}

type fakeAutoMergeDispatchConnector struct {
	fakeReleasePRConnector
	dispatchCalls int
	lastWorkflow  string
	lastRef       string
}

func (f *fakeAutoMergeDispatchConnector) FetchCommitCIStatus(_ context.Context, sha string, _ []string) ([]delivery.CIWorkflowCheck, error) {
	return []delivery.CIWorkflowCheck{{
		Workflow:  "release-verify.yml",
		Repo:      f.target,
		CommitSHA: sha,
		Status:    delivery.CIStatusMissing,
	}}, nil
}

func (f *fakeAutoMergeDispatchConnector) DispatchReleaseWorkflow(_ context.Context, workflow, ref, _ string, _ map[string]string) error {
	f.dispatchCalls++
	f.lastWorkflow = workflow
	f.lastRef = ref
	return nil
}

func TestAutoMergeReleasePRs_DispatchesVerificationWorkflowOnceAfterBatchMerge(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mTrue := true
	fakeGH := &fakeAutoMergeDispatchConnector{
		fakeReleasePRConnector: fakeReleasePRConnector{
			name:      "github-nerv",
			target:    "sayaya1090/nerv",
			allowPush: true,
			mergeSHA:  "aaaa1111aaaa1111aaaa1111aaaa1111aaaa1111",
			prs: map[int]port.GitHubPRDetail{
				301: {Number: 301, State: "open", Mergeable: &mTrue, HeadRef: "nerv/case-301", BaseRef: "main", HeadSHA: "1111000011110000111100001111000011110000", URL: "https://github.com/sayaya1090/nerv/pull/301"},
				302: {Number: 302, State: "open", Mergeable: &mTrue, HeadRef: "nerv/case-302", BaseRef: "main", HeadSHA: "2222000022220000222200002222000022220000", URL: "https://github.com/sayaya1090/nerv/pull/302"},
				303: {Number: 303, State: "open", Mergeable: &mTrue, HeadRef: "nerv/case-303", BaseRef: "main", HeadSHA: "3333000033330000333300003333000033330000", URL: "https://github.com/sayaya1090/nerv/pull/303"},
			},
		},
	}
	svc := NewService(st, nil).
		WithConnectors(map[string]port.ExternalConnector{"github-nerv": fakeGH})

	if _, err := svc.UpsertProject(ctx, delivery.Project{
		BackMergeSettings: delivery.BackMergeSettings{BackMergeMode: "disabled", PRUsage: "allowed"}, ProjectID: "nerv-staging",
		Name:          "NERV Staging",
		Zone:          zone.Secure,
		RepoID:        "default",
		DefaultBranch: "main",
		CIConnector:   "github-nerv",
		Milestones: []delivery.ProjectMilestoneSpec{
			{
				MilestoneID: "ci-verify",
				Title:       "Staging Verification",
				Workflow:    "release-verify.yml",
				Trigger:     "dispatch",
				Mode:        "ci_auto",
			},
		},
	}); err != nil {
		t.Fatalf("UpsertProject: %v", err)
	}

	linkCasePR := func(caseID string, num int, head string) {
		b, _ := json.Marshal(caseflow.CasePullRequest{
			Connector:  "github-nerv",
			Repo:       "sayaya1090/nerv",
			Number:     num,
			HeadBranch: head,
			BaseBranch: "main",
			URL:        fakeGH.prs[num].URL,
		})
		if _, err := st.AppendCase(ctx, caseID, ledger.Event{Type: ledger.CasePRLinked, CaseID: caseID, Zone: zone.Secure, Data: b}); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := svc.OpenCase(ctx, "CASE-301", "Batch PR 1", zone.Secure, 30, 1.0); err != nil {
		t.Fatal(err)
	}
	linkCasePR("CASE-301", 301, "nerv/case-301")
	if _, err := svc.OpenCase(ctx, "CASE-302", "Batch PR 2", zone.Secure, 30, 1.0); err != nil {
		t.Fatal(err)
	}
	linkCasePR("CASE-302", 302, "nerv/case-302")

	if _, err := svc.PlanRelease(ctx, delivery.Release{
		ReleaseID:     "REL-AUTO-DISPATCH",
		ProjectID:     "nerv-staging",
		TargetRepoID:  "default",
		Version:       "v0.10.76",
		Title:         "Auto dispatch test",
		ReleaseBranch: "none",
		Zone:          zone.Secure,
		IncludedCases: []string{"CASE-301", "CASE-302"},
		TestSchedule: []delivery.TestMilestone{
			{
				MilestoneID: "ci-verify",
				Title:       "Staging Verification",
				Workflow:    "release-verify.yml",
				Trigger:     "dispatch",
				Mode:        "ci_auto",
				Status:      delivery.MilestonePending,
			},
		},
		Deployment: delivery.DeploymentPlan{
			Environment:  delivery.EnvStaging,
			Strategy:     delivery.StrategyRolling,
			Connector:    "github-nerv",
			RollbackRef:  "v0.10.75",
			CandidateSHA: "0000111100001111000011110000111100001111",
		},
	}); err != nil {
		t.Fatalf("PlanRelease: %v", err)
	}

	// 1. Batch auto-merge of 2 PRs triggers StartReleaseTests exactly ONCE (not once per PR).
	res := svc.AutoMergeReleasePRsWithOptions(ctx, "REL-AUTO-DISPATCH", "squash", "operator", AutoMergeOptions{})
	if res.MergedCount != 2 {
		t.Fatalf("expected 2 merged PRs, got %+v", res)
	}
	if !res.TestsChecked || res.TestDispatchError != "" {
		t.Fatalf("expected TestsChecked=true with no dispatch error, got %+v", res)
	}
	if fakeGH.dispatchCalls != 1 {
		t.Fatalf("expected verification workflow dispatched exactly 1 time after batch merge, got %d", fakeGH.dispatchCalls)
	}
	if fakeGH.lastWorkflow != "release-verify.yml" {
		t.Fatalf("expected release-verify.yml dispatched, got %q", fakeGH.lastWorkflow)
	}

	// 2. Subsequent single-case AutoMergeVerifiedCasePR advances candidate_sha and dispatches workflow once more.
	fakeGH.mergeSHA = "bbbb2222bbbb2222bbbb2222bbbb2222bbbb2222"
	c3, err := svc.OpenCaseWithOptions(ctx, OpenCaseOptions{
		ID:                "CASE-303",
		Goal:              "Post-verify auto-merge trigger",
		Zone:              zone.Secure,
		TargetReleaseID:   "REL-AUTO-DISPATCH",
		AutoMergeOnVerify: true,
		MaxMinutes:        30,
		MaxCostUSD:        1.0,
	})
	if err != nil {
		t.Fatal(err)
	}
	linkCasePR(c3.ID, 303, "nerv/case-303")
	solveRes, err := svc.completeAutonomousVerified(ctx, c3, "coder", "default", 3, "done", "33330000", fakeGH.prs[303].URL, "verified")
	if err != nil {
		t.Fatalf("completeAutonomousVerified: %v", err)
	}
	if solveRes.AutoMergeResult == nil || !solveRes.AutoMergeResult.Merged {
		t.Fatalf("expected CASE-303 auto-merged, got %+v", solveRes.AutoMergeResult)
	}
	if fakeGH.dispatchCalls != 2 {
		t.Fatalf("expected verification workflow dispatched a 2nd time for new candidate_sha, got %d", fakeGH.dispatchCalls)
	}
}

func TestAutoMergeReleasePRs_DedicatedReleaseBranchUpdatesCandidateSHAAndDispatchesOnReleaseBranch(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mergeableTrue := true
	const (
		relBranch = "release/v0.10.81"
		mergeSHA  = "deadbeefdeadbeefdeadbeefdeadbeefdeadbeef"
	)
	fakeGH := &fakeReleasePRConnector{
		name:       "github-nerv",
		target:     "sayaya1090/nerv",
		allowPush:  true,
		initialTip: "66fd2df4803da2d8fb8816729ca5ea8c9ca9c34b",
		mergeSHA:   mergeSHA,
		ciChecks: map[string][]delivery.CIWorkflowCheck{
			mergeSHA: {{
				Workflow:  "ci.yml",
				Repo:      "sayaya1090/nerv",
				CommitSHA: mergeSHA,
				Status:    delivery.CIStatusMissing,
			}},
		},
		prs: map[int]port.GitHubPRDetail{
			642: {
				Number:    642,
				State:     "open",
				Mergeable: &mergeableTrue,
				HeadRef:   "nerv/case-nerv-641",
				BaseRef:   relBranch,
				HeadSHA:   "1111222233334444555566667777888899990000",
				URL:       "https://github.com/sayaya1090/nerv/pull/642",
			},
		},
	}

	svc := NewService(st, nil).
		WithDeploymentTier("hybrid-zones").
		WithConnectors(map[string]port.ExternalConnector{"github-nerv": fakeGH})

	if _, err := svc.UpsertProject(ctx, delivery.Project{
		BackMergeSettings: delivery.BackMergeSettings{BackMergeMode: "disabled", PRUsage: "allowed"}, ProjectID: "nerv-staging",
		Name:               "Staging",
		RepoID:             "default",
		Zone:               zone.Secure,
		CIConnector:        "github-nerv",
		DefaultBranch:      "main",
		DefaultEnvironment: delivery.EnvStaging,
		DefaultStrategy:    delivery.StrategyRolling,
		Milestones: []delivery.ProjectMilestoneSpec{
			{
				MilestoneID: "console-build",
				Title:       "Staging CI",
				Workflow:    "ci.yml",
				Trigger:     "dispatch",
				Mode:        "ci_auto",
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.OpenCase(ctx, "CASE-NERV-641", "Dedicated branch PR", zone.Secure, 30, 1.0); err != nil {
		t.Fatal(err)
	}
	prBytes, _ := json.Marshal(caseflow.CasePullRequest{
		Connector:  "github-nerv",
		Repo:       "sayaya1090/nerv",
		Number:     642,
		HeadBranch: "nerv/case-nerv-641",
		BaseBranch: relBranch,
		URL:        fakeGH.prs[642].URL,
	})
	if _, err := st.AppendCase(ctx, "CASE-NERV-641", ledger.Event{
		Type:   ledger.CasePRLinked,
		CaseID: "CASE-NERV-641",
		Zone:   zone.Secure,
		Data:   prBytes,
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := svc.PlanRelease(ctx, delivery.Release{
		ReleaseID:     "REL-BRANCH-644",
		ProjectID:     "nerv-staging",
		TargetRepoID:  "default",
		Version:       "v0.10.81",
		Title:         "Dedicated release branch candidate SHA & CI dispatch",
		ReleaseBranch: relBranch,
		BaseBranch:    "main",
		Zone:          zone.Secure,
		IncludedCases: []string{"CASE-NERV-641"},
		TestSchedule: []delivery.TestMilestone{
			{
				MilestoneID: "console-build",
				StageID:     "nerv-staging",
				Title:       "Staging CI",
				Workflow:    "ci.yml",
				Trigger:     "dispatch",
				Mode:        "ci_auto",
				Status:      delivery.MilestonePending,
			},
		},
		Deployment: delivery.DeploymentPlan{
			Environment:  delivery.EnvStaging,
			Strategy:     delivery.StrategyRolling,
			Connector:    "github-nerv",
			RollbackRef:  "v0.10.80",
			CandidateSHA: "66fd2df4803da2d8fb8816729ca5ea8c9ca9c34b",
		},
	}); err != nil {
		t.Fatalf("PlanRelease: %v", err)
	}

	res := svc.AutoMergeReleasePRsWithOptions(ctx, "REL-BRANCH-644", "squash", "operator", AutoMergeOptions{})
	if res.MergedCount != 1 {
		t.Fatalf("expected 1 merged PR on %s, got %+v", relBranch, res)
	}
	if res.CandidateSHA != mergeSHA {
		t.Fatalf("expected candidate_sha updated to %s on %s merge, got %q", mergeSHA, relBranch, res.CandidateSHA)
	}
	rels, err := svc.ListReleases(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	if got := rels["REL-BRANCH-644"].Deployment.CandidateSHA; got != mergeSHA {
		t.Fatalf("expected persisted candidate_sha=%s, got %q", mergeSHA, got)
	}
	if len(fakeGH.dispatchLog) != 1 {
		t.Fatalf("expected 1 workflow dispatch after release branch merge, got %d (%+v)", len(fakeGH.dispatchLog), fakeGH.dispatchLog)
	}
	if fakeGH.dispatchLog[0].Workflow != "ci.yml" || fakeGH.dispatchLog[0].Ref != relBranch {
		t.Fatalf("expected ci.yml dispatched on ref %q, got %+v", relBranch, fakeGH.dispatchLog[0])
	}
}

func TestAutoMergeReleasePRs_BlocksFailedAndPendingCIAndMergesPassedCI(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mergeableTrue := true
	shaPassed := "1111111111111111111111111111111111111111"
	shaFailed := "2222222222222222222222222222222222222222"
	shaRunning := "3333333333333333333333333333333333333333"
	shaMissing := "4444444444444444444444444444444444444444"
	mergeSHA := "5555555555555555555555555555555555555555"

	fakeGH := &fakeReleasePRConnector{
		name:       "github-nerv",
		target:     "sayaya1090/nerv",
		allowPush:  true,
		initialTip: "0000000000000000000000000000000000000000",
		mergeSHA:   mergeSHA,
		prs: map[int]port.GitHubPRDetail{
			701: {
				Number: 701, State: "open", Mergeable: &mergeableTrue,
				HeadRef: "nerv/case-701", BaseRef: "release/v0.10.90", HeadSHA: shaPassed,
				URL: "https://github.com/sayaya1090/nerv/pull/701",
			},
			702: {
				Number: 702, State: "open", Mergeable: &mergeableTrue,
				HeadRef: "nerv/case-702", BaseRef: "release/v0.10.90", HeadSHA: shaFailed,
				URL: "https://github.com/sayaya1090/nerv/pull/702",
			},
			703: {
				Number: 703, State: "open", Mergeable: &mergeableTrue,
				HeadRef: "nerv/case-703", BaseRef: "release/v0.10.90", HeadSHA: shaRunning,
				URL: "https://github.com/sayaya1090/nerv/pull/703",
			},
			704: {
				Number: 704, State: "open", Mergeable: &mergeableTrue,
				HeadRef: "nerv/case-704", BaseRef: "release/v0.10.90", HeadSHA: shaMissing,
				URL: "https://github.com/sayaya1090/nerv/pull/704",
			},
		},
		ciChecks: map[string][]delivery.CIWorkflowCheck{
			shaPassed:  {{Workflow: "ci.yml", Status: delivery.CIStatusPassed}},
			shaFailed:  {{Workflow: "ci.yml", Status: delivery.CIStatusFailed}},
			shaRunning: {{Workflow: "ci.yml", Status: delivery.CIStatusRunning}},
			shaMissing: {{Workflow: "ci.yml", Status: delivery.CIStatusMissing}},
		},
	}

	svc := NewService(st, nil).WithConnectors(map[string]port.ExternalConnector{
		"github-nerv": fakeGH,
	})

	for _, tc := range []struct {
		caseID string
		prNum  int
	}{
		{"CASE-701", 701},
		{"CASE-702", 702},
		{"CASE-703", 703},
		{"CASE-704", 704},
	} {
		if _, err := svc.OpenCase(ctx, tc.caseID, "ci gate "+tc.caseID, zone.Secure, 30, 5); err != nil {
			t.Fatal(err)
		}
		prBytes, _ := json.Marshal(caseflow.CasePullRequest{
			Connector:  "github-nerv",
			Repo:       "sayaya1090/nerv",
			Number:     tc.prNum,
			BaseBranch: "release/v0.10.90",
			URL:        fakeGH.prs[tc.prNum].URL,
		})
		if _, err := st.AppendCase(ctx, tc.caseID, ledger.Event{
			Type:   ledger.CasePRLinked,
			CaseID: tc.caseID,
			Zone:   zone.Secure,
			Data:   prBytes,
		}); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := svc.PlanRelease(ctx, delivery.Release{
		ReleaseID:     "REL-CI-GATE-770",
		Version:       "v0.10.90",
		Title:         "PR CI gate verification",
		ReleaseBranch: "release/v0.10.90",
		Zone:          zone.Secure,
		IncludedCases: []string{"CASE-701", "CASE-702", "CASE-703", "CASE-704"},
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "console-build", Title: "CI", Status: delivery.MilestonePending},
		},
		Deployment: delivery.DeploymentPlan{
			Environment:  delivery.EnvStaging,
			Strategy:     delivery.StrategyRolling,
			Connector:    "github-nerv",
			RollbackRef:  "v0.10.89",
			CandidateSHA: "0000000000000000000000000000000000000000",
		},
	}); err != nil {
		t.Fatalf("PlanRelease: %v", err)
	}

	res := svc.AutoMergeReleasePRsWithOptions(ctx, "REL-CI-GATE-770", "squash", "operator", AutoMergeOptions{
		RequireCIPassed: true,
	})
	if !res.Attempted {
		t.Fatal("expected Attempted=true")
	}
	if res.MergedCount != 1 || len(res.Merged) != 1 || res.Merged[0].Number != 701 {
		t.Fatalf("expected only PR #701 (passed CI) to merge, got %+v", res)
	}
	if len(res.SkippedPRs) != 3 {
		t.Fatalf("expected 3 CI-blocked PRs in SkippedPRs, got %+v", res.SkippedPRs)
	}
	reasons := map[int]AutoMergeSkipReason{}
	for _, sk := range res.SkippedPRs {
		reasons[sk.Number] = sk.Reason
	}
	if reasons[702] != AutoMergeSkipCIFailed {
		t.Fatalf("PR #702 reason = %q, want ci_failed", reasons[702])
	}
	if reasons[703] != AutoMergeSkipCIPending {
		t.Fatalf("PR #703 reason = %q, want ci_pending", reasons[703])
	}
	if reasons[704] != AutoMergeSkipCIPending {
		t.Fatalf("PR #704 reason = %q, want ci_pending", reasons[704])
	}

	// Verify summarizePRCI handles skipped/neutral checks as passed (docs-only PR path filter).
	status, _ := summarizePRCI([]delivery.CIWorkflowCheck{
		{Workflow: "ci.yml", Status: "skipped"},
		{Workflow: "pr-gate", Status: delivery.CIStatusPassed},
	})
	if status != "passed" {
		t.Fatalf("expected skipped+passed checks to summarize as passed, got %q", status)
	}
}
