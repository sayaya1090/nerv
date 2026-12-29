package app

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/gitrepo"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestCaseReleaseOptions_AutoIncludesCaseInUnfinalizedReleaseOnOpenAndUpdate(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, nil)

	if _, err := svc.PlanRelease(ctx, delivery.Release{
		ReleaseID: "REL-CASE-OPT-1",
		Version:   "v0.10.74",
		Title:     "Release option test",
		Zone:      zone.Secure,
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "ci-build", Title: "CI Build", Status: delivery.MilestonePending},
		},
		Deployment: delivery.DeploymentPlan{
			Environment: delivery.EnvStaging,
			Strategy:    delivery.StrategyRolling,
			RollbackRef: "v0.10.73",
		},
	}); err != nil {
		t.Fatalf("PlanRelease failed: %v", err)
	}

	// 1) OpenCaseWithOptions with TargetReleaseID + AutoMergeOnVerify auto-includes the case in the release.
	c1, err := svc.OpenCaseWithOptions(ctx, OpenCaseOptions{
		ID:                "CASE-OPT-1",
		Goal:              "General case linked to release",
		Zone:              zone.Secure,
		TargetReleaseID:   "REL-CASE-OPT-1",
		AutoMergeOnVerify: true,
		MaxMinutes:        30,
		MaxCostUSD:        2.0,
	})
	if err != nil {
		t.Fatalf("OpenCaseWithOptions failed: %v", err)
	}
	if c1.TargetReleaseID != "REL-CASE-OPT-1" || !c1.AutoMergeOnVerify {
		t.Fatalf("unexpected opened case options: %+v", c1)
	}
	loaded1, err := svc.LoadCase(ctx, "CASE-OPT-1")
	if err != nil {
		t.Fatalf("LoadCase failed: %v", err)
	}
	if loaded1.TargetReleaseID != "REL-CASE-OPT-1" || !loaded1.AutoMergeOnVerify {
		t.Fatalf("replayed case lost release options: %+v", loaded1)
	}
	rels, err := svc.ListReleases(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(rels["REL-CASE-OPT-1"].IncludedCases, "CASE-OPT-1") {
		t.Fatalf("expected CASE-OPT-1 auto-included in REL-CASE-OPT-1, got %v", rels["REL-CASE-OPT-1"].IncludedCases)
	}

	// 2) OpenCase without TargetReleaseID, then attach via UpdateCaseReleaseOptions.
	if _, err := svc.OpenCase(ctx, "CASE-OPT-2", "Later attached case", zone.Secure, 30, 2.0); err != nil {
		t.Fatal(err)
	}
	updated2, err := svc.UpdateCaseReleaseOptions(ctx, "CASE-OPT-2", "REL-CASE-OPT-1", true)
	if err != nil {
		t.Fatalf("UpdateCaseReleaseOptions failed: %v", err)
	}
	if updated2.TargetReleaseID != "REL-CASE-OPT-1" || !updated2.AutoMergeOnVerify {
		t.Fatalf("unexpected updated case options: %+v", updated2)
	}
	rels, _ = svc.ListReleases(ctx, zone.Secure)
	if !slices.Contains(rels["REL-CASE-OPT-1"].IncludedCases, "CASE-OPT-2") {
		t.Fatalf("expected CASE-OPT-2 auto-included after UpdateCaseReleaseOptions, got %v", rels["REL-CASE-OPT-1"].IncludedCases)
	}
}

func TestCaseReleaseOptions_AutoMergeVerifiedCaseWithTargetReleaseUpdatesCandidateSHA(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mergeableTrue := true
	fakeGH := &fakeReleasePRConnector{
		name:      "github-nerv",
		target:    "sayaya1090/nerv",
		allowPush: true,
		mergeSHA:  "1234567890abcdef1234567890abcdef12345678",
		prs: map[int]port.GitHubPRDetail{
			490: {
				Number:    490,
				State:     "open",
				Mergeable: &mergeableTrue,
				HeadRef:   "nerv/case-490",
				BaseRef:   "main",
				HeadSHA:   "aaaa0000aaaa0000aaaa0000aaaa0000aaaa0000",
				URL:       "https://github.com/sayaya1090/nerv/pull/490",
			},
		},
	}
	svc := NewService(st, nil).WithConnectors(map[string]port.ExternalConnector{
		"github-nerv": fakeGH,
	})

	if _, err := svc.PlanRelease(ctx, delivery.Release{
		ReleaseID:     "REL-AUTO-VERIFY",
		Version:       "v0.10.74",
		Title:         "Auto merge on verify test",
		ReleaseBranch: "none",
		Zone:          zone.Secure,
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "ci-build", Title: "CI Build", Status: delivery.MilestonePending},
		},
		Deployment: delivery.DeploymentPlan{
			Environment:  delivery.EnvStaging,
			Strategy:     delivery.StrategyRolling,
			Connector:    "github-nerv",
			CandidateSHA: "0000000000000000000000000000000000000001",
			RollbackRef:  "v0.10.73",
		},
	}); err != nil {
		t.Fatal(err)
	}

	c, err := svc.OpenCaseWithOptions(ctx, OpenCaseOptions{
		ID:                "CASE-VERIFY-REL",
		Goal:              "Fix release failure",
		Zone:              zone.Secure,
		TargetReleaseID:   "REL-AUTO-VERIFY",
		AutoMergeOnVerify: true,
		MaxMinutes:        30,
		MaxCostUSD:        2.0,
	})
	if err != nil {
		t.Fatal(err)
	}

	prBytes, _ := json.Marshal(caseflow.CasePullRequest{
		Connector:  "github-nerv",
		Repo:       "sayaya1090/nerv",
		Number:     490,
		HeadBranch: "nerv/case-490",
		BaseBranch: "main",
		URL:        "https://github.com/sayaya1090/nerv/pull/490",
	})
	if _, err := st.AppendCase(ctx, c.ID, ledger.Event{
		Type:   ledger.CasePRLinked,
		CaseID: c.ID,
		Zone:   zone.Secure,
		Data:   prBytes,
	}); err != nil {
		t.Fatal(err)
	}

	// Transition case to Verified via completeAutonomousVerified, which triggers AutoMergeVerifiedCasePR.
	solveRes, err := svc.completeAutonomousVerified(ctx, c, "coder", "default", 5, "done", "aaaa0000", "https://github.com/sayaya1090/nerv/pull/490", "verified")
	if err != nil {
		t.Fatalf("completeAutonomousVerified failed: %v", err)
	}
	if solveRes.AutoMergeResult == nil || !solveRes.AutoMergeResult.Merged {
		t.Fatalf("expected AutoMergeResult.Merged=true, got %+v", solveRes.AutoMergeResult)
	}
	if solveRes.AutoMergeResult.CandidateSHA != "1234567890abcdef1234567890abcdef12345678" {
		t.Fatalf("expected updated candidate_sha, got %q", solveRes.AutoMergeResult.CandidateSHA)
	}
	rels, _ := svc.ListReleases(ctx, zone.Secure)
	if got := rels["REL-AUTO-VERIFY"].Deployment.CandidateSHA; got != "1234567890abcdef1234567890abcdef12345678" {
		t.Fatalf("expected release candidate_sha updated in ledger, got %q", got)
	}

	// Idempotent second call after PR is already merged.
	second := svc.AutoMergeVerifiedCasePR(ctx, c.ID)
	if second.Merged || second.Attempted {
		t.Fatalf("expected idempotent no-op after PR already merged, got %+v", second)
	}
}

func TestCaseReleaseOptions_AutoMergeRequiresTargetReleaseForStandaloneCase(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mergeableTrue := true
	fakeGH := &fakeReleasePRConnector{
		name:      "github-nerv",
		target:    "sayaya1090/nerv",
		allowPush: true,
		mergeSHA:  "fedcba0987654321fedcba0987654321fedcba09",
		prs: map[int]port.GitHubPRDetail{
			491: {
				Number:    491,
				State:     "open",
				Mergeable: &mergeableTrue,
				HeadRef:   "nerv/case-standalone",
				BaseRef:   "main",
				HeadSHA:   "bbbb0000bbbb0000bbbb0000bbbb0000bbbb0000",
				URL:       "https://github.com/sayaya1090/nerv/pull/491",
			},
		},
	}
	svc := NewService(st, nil).WithConnectors(map[string]port.ExternalConnector{
		"github-nerv": fakeGH,
	})

	// 1) Opening a standalone case without TargetReleaseID forces AutoMergeOnVerify=false.
	c, err := svc.OpenCaseWithOptions(ctx, OpenCaseOptions{
		ID:                "CASE-STANDALONE-AUTO",
		Goal:              "Standalone case without target release",
		Zone:              zone.Secure,
		AutoMergeOnVerify: true,
		MaxMinutes:        30,
		MaxCostUSD:        2.0,
	})
	if err != nil {
		t.Fatal(err)
	}
	if c.AutoMergeOnVerify {
		t.Fatalf("expected AutoMergeOnVerify=false when TargetReleaseID is empty")
	}
	prBytes, _ := json.Marshal(caseflow.CasePullRequest{
		Connector:  "github-nerv",
		Repo:       "sayaya1090/nerv",
		Number:     491,
		HeadBranch: "nerv/case-standalone",
		BaseBranch: "main",
		URL:        "https://github.com/sayaya1090/nerv/pull/491",
	})
	if _, err := st.AppendCase(ctx, c.ID, ledger.Event{
		Type:   ledger.CasePRLinked,
		CaseID: c.ID,
		Zone:   zone.Secure,
		Data:   prBytes,
	}); err != nil {
		t.Fatal(err)
	}

	solveRes, err := svc.completeAutonomousVerified(ctx, c, "coder", "default", 3, "done", "bbbb0000", "https://github.com/sayaya1090/nerv/pull/491", "verified")
	if err != nil {
		t.Fatalf("completeAutonomousVerified failed: %v", err)
	}
	if solveRes.AutoMergeResult != nil && solveRes.AutoMergeResult.Merged {
		t.Fatalf("standalone case without target release must NOT auto-merge into main, got %+v", solveRes.AutoMergeResult)
	}
	if fakeGH.prs[491].Merged {
		t.Fatalf("expected PR #491 to remain unmerged on main without target release")
	}

	// 2) Defense-in-depth: even if a legacy case has AutoMergeOnVerify=true with empty TargetReleaseID in the ledger,
	// AutoMergeVerifiedCasePR skips with target_release_required.
	legacyPayload, _ := json.Marshal(caseReleaseOptionsUpdatedPayload{TargetReleaseID: "", AutoMergeOnVerify: true})
	if _, err := st.AppendCase(ctx, c.ID, ledger.Event{
		Type:   ledger.CaseReleaseOptionsUpdated,
		CaseID: c.ID,
		Zone:   zone.Secure,
		Data:   legacyPayload,
	}); err != nil {
		t.Fatal(err)
	}
	res := svc.AutoMergeVerifiedCasePR(ctx, c.ID)
	if res.Merged || res.SkippedReason != "target_release_required" {
		t.Fatalf("expected SkippedReason=target_release_required, got %+v", res)
	}
}

type fakeBackMergeConnector struct {
	fakeReleasePRConnector
	createdPRs []port.CreatePRRequest
	nextPRNum  int
}

func (f *fakeBackMergeConnector) AutoPR() bool           { return true }
func (f *fakeBackMergeConnector) AllowsPublicPush() bool { return true }
func (f *fakeBackMergeConnector) PushAuthToken() string  { return "tok" }

func (f *fakeBackMergeConnector) CreatePullRequest(_ context.Context, req port.CreatePRRequest) (port.CreatedPR, error) {
	f.createdPRs = append(f.createdPRs, req)
	if f.nextPRNum == 0 {
		f.nextPRNum = 900
	}
	num := f.nextPRNum
	f.nextPRNum++
	if f.prs == nil {
		f.prs = make(map[int]port.GitHubPRDetail)
	}
	if _, exists := f.prs[num]; !exists {
		mTrue := true
		f.prs[num] = port.GitHubPRDetail{
			Number:    num,
			State:     "open",
			Mergeable: &mTrue,
			HeadRef:   req.HeadBranch,
			BaseRef:   req.BaseBranch,
			HeadSHA:   "cccc0000cccc0000cccc0000cccc0000cccc0000",
			URL:       "https://github.com/sayaya1090/nerv/pull/900",
		}
	}
	return port.CreatedPR{
		Number: num,
		URL:    f.prs[num].URL,
	}, nil
}

func TestReleaseBranchIsolation_ConcurrentReleasesDoNotMixCommits(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mTrue := true
	fakeGH := &fakeReleasePRConnector{
		name:      "github-nerv",
		target:    "sayaya1090/nerv",
		allowPush: true,
		mergeSHA:  "aaaa1111aaaa1111aaaa1111aaaa1111aaaa1111",
		prs: map[int]port.GitHubPRDetail{
			501: {Number: 501, State: "open", Mergeable: &mTrue, HeadRef: "nerv/case-a", BaseRef: "release/v1.0", HeadSHA: "1111000011110000111100001111000011110000", URL: "https://github.com/sayaya1090/nerv/pull/501"},
			502: {Number: 502, State: "open", Mergeable: &mTrue, HeadRef: "nerv/case-b", BaseRef: "release/v2.0", HeadSHA: "2222000022220000222200002222000022220000", URL: "https://github.com/sayaya1090/nerv/pull/502"},
			503: {Number: 503, State: "open", Mergeable: &mTrue, HeadRef: "nerv/case-wrong", BaseRef: "release/v2.0", HeadSHA: "3333000033330000333300003333000033330000", URL: "https://github.com/sayaya1090/nerv/pull/503"},
		},
	}
	svc := NewService(st, nil).WithRepositoryPorts(gitrepo.Local()).WithConnectors(map[string]port.ExternalConnector{"github-nerv": fakeGH})

	if _, err := svc.PlanRelease(ctx, delivery.Release{
		ReleaseID:     "REL-A",
		Version:       "v1.0",
		Title:         "Release A",
		Zone:          zone.Secure,
		ReleaseBranch: "auto",
		BaseBranch:    "main",
		TestSchedule:  []delivery.TestMilestone{{MilestoneID: "ci", Title: "CI", Status: delivery.MilestonePending}},
		Deployment:    delivery.DeploymentPlan{Environment: delivery.EnvStaging, Strategy: delivery.StrategyRolling, Connector: "github-nerv", RollbackRef: "v0.9"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PlanRelease(ctx, delivery.Release{
		ReleaseID:     "REL-B",
		Version:       "v2.0",
		Title:         "Release B",
		Zone:          zone.Secure,
		ReleaseBranch: "release/v2.0",
		BaseBranch:    "main",
		TestSchedule:  []delivery.TestMilestone{{MilestoneID: "ci", Title: "CI", Status: delivery.MilestonePending}},
		Deployment:    delivery.DeploymentPlan{Environment: delivery.EnvStaging, Strategy: delivery.StrategyRolling, Connector: "github-nerv", RollbackRef: "v1.0"},
	}); err != nil {
		t.Fatal(err)
	}

	rels, _ := svc.ListReleases(ctx, zone.Secure)
	if rels["REL-A"].EffectiveReleaseBranch() != "release/v1.0" || rels["REL-B"].EffectiveReleaseBranch() != "release/v2.0" {
		t.Fatalf("expected dedicated release branches, got A=%q B=%q", rels["REL-A"].ReleaseBranch, rels["REL-B"].ReleaseBranch)
	}

	cA, err := svc.OpenCaseWithOptions(ctx, OpenCaseOptions{ID: "CASE-A", Goal: "Feature A", Zone: zone.Secure, TargetReleaseID: "REL-A", AutoMergeOnVerify: true, MaxMinutes: 30, MaxCostUSD: 1})
	if err != nil {
		t.Fatal(err)
	}
	cB, err := svc.OpenCaseWithOptions(ctx, OpenCaseOptions{ID: "CASE-B", Goal: "Feature B", Zone: zone.Secure, TargetReleaseID: "REL-B", AutoMergeOnVerify: true, MaxMinutes: 30, MaxCostUSD: 1})
	if err != nil {
		t.Fatal(err)
	}

	linkPR := func(caseID string, num int, head, base string) {
		b, _ := json.Marshal(caseflow.CasePullRequest{Connector: "github-nerv", Repo: "sayaya1090/nerv", Number: num, HeadBranch: head, BaseBranch: base})
		if _, err := st.AppendCase(ctx, caseID, ledger.Event{Type: ledger.CasePRLinked, CaseID: caseID, Zone: zone.Secure, Data: b}); err != nil {
			t.Fatal(err)
		}
	}
	linkPR(cA.ID, 501, "nerv/case-a", "release/v1.0")
	linkPR(cA.ID, 503, "nerv/case-wrong", "release/v2.0") // mismatched branch must be skipped by REL-A
	linkPR(cB.ID, 502, "nerv/case-b", "release/v2.0")

	amA := svc.AutoMergeReleasePRs(ctx, "REL-A", "squash", "tester")
	if amA.MergedCount != 1 || len(amA.Merged) != 1 || amA.Merged[0].Number != 501 {
		t.Fatalf("REL-A should merge only PR #501 targeting release/v1.0, got %+v", amA)
	}
	if len(amA.SkippedPRs) != 1 || amA.SkippedPRs[0].Number != 503 || amA.SkippedPRs[0].Reason != "branch_mismatch" {
		t.Fatalf("REL-A should skip PR #503 with branch_mismatch, got %+v", amA.SkippedPRs)
	}
	if fakeGH.prs[502].Merged {
		t.Fatalf("REL-B PR #502 must NOT be touched by REL-A auto-merge")
	}

	fakeGH.mergeSHA = "bbbb2222bbbb2222bbbb2222bbbb2222bbbb2222"
	amB := svc.AutoMergeReleasePRs(ctx, "REL-B", "squash", "tester")
	if amB.MergedCount != 1 || len(amB.Merged) != 1 || amB.Merged[0].Number != 502 {
		t.Fatalf("REL-B should merge only PR #502 targeting release/v2.0, got %+v", amB)
	}
}

func TestReleaseBackMergeToMain_CleanAndConflictAutoResolve(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mFalse := false
	fakeGH := &fakeBackMergeConnector{
		fakeReleasePRConnector: fakeReleasePRConnector{
			name:      "github-nerv",
			target:    "sayaya1090/nerv",
			allowPush: true,
			mergeSHA:  "9999000099990000999900009999000099990000",
			prs: map[int]port.GitHubPRDetail{
				901: {
					Number:    901,
					State:     "open",
					Mergeable: &mFalse,
					HeadRef:   "release/v1.1",
					BaseRef:   "main",
					HeadSHA:   "dddd0000dddd0000dddd0000dddd0000dddd0000",
					URL:       "https://github.com/sayaya1090/nerv/pull/901",
				},
			},
		},
		nextPRNum: 900,
	}
	svc := NewService(st, nil).WithConnectors(map[string]port.ExternalConnector{"github-nerv": fakeGH})

	var resolvedPRs []delivery.ReleasePRStatus
	svc.SetAutoMergeConflictResolver(func(_ context.Context, releaseID string, pr delivery.ReleasePRStatus) ConflictResolvingPR {
		resolvedPRs = append(resolvedPRs, pr)
		return ConflictResolvingPR{
			CaseID: releaseID,
			Number: pr.Number,
			Status: "resolving",
			URL:    pr.URL,
		}
	})

	// 1. Clean back-merge of release/v1.0 -> main (PR #900)
	relClean := delivery.Release{
		ReleaseID:     "REL-BM-CLEAN",
		Version:       "v1.0",
		Zone:          zone.Secure,
		ReleaseBranch: "release/v1.0",
		BaseBranch:    "main",
		Deployment:    delivery.DeploymentPlan{Connector: "github-nerv"},
	}
	resClean := svc.BackMergeReleasedBranchToMain(ctx, relClean)
	if !resClean.Merged || resClean.PRNumber != 900 || resClean.MergeSHA != "9999000099990000999900009999000099990000" {
		t.Fatalf("expected clean back-merge of PR #900, got %+v", resClean)
	}
	if len(fakeGH.createdPRs) != 1 || fakeGH.createdPRs[0].HeadBranch != "release/v1.0" || fakeGH.createdPRs[0].BaseBranch != "main" {
		t.Fatalf("unexpected back-merge PR request: %+v", fakeGH.createdPRs)
	}

	// 2. Conflicted back-merge of release/v1.1 -> main (PR #901) triggers AutoMergeConflictResolver
	relConflict := delivery.Release{
		ReleaseID:     "REL-BM-CONFLICT",
		Version:       "v1.1",
		Zone:          zone.Secure,
		ReleaseBranch: "release/v1.1",
		BaseBranch:    "main",
		Deployment:    delivery.DeploymentPlan{Connector: "github-nerv"},
	}
	resConf := svc.BackMergeReleasedBranchToMain(ctx, relConflict)
	if !resConf.ConflictTriggered || resConf.Merged || resConf.ConflictResolve == nil || resConf.ConflictResolve.Status != "resolving" {
		t.Fatalf("expected conflict auto-resolver to trigger on PR #901, got %+v", resConf)
	}
	if len(resolvedPRs) != 1 || resolvedPRs[0].HeadBranch != "release/v1.1" || resolvedPRs[0].BaseBranch != "main" {
		t.Fatalf("unexpected conflict resolver payload: %+v", resolvedPRs)
	}
}

func TestCaseReleaseOptions_ReleaseFailureTriageSetsDefaults(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, nil)

	if _, err := svc.PlanRelease(ctx, delivery.Release{
		ReleaseID: "REL-FAIL-TRIAGE",
		Version:   "v0.10.74",
		Title:     "Failure triage defaults test",
		Zone:      zone.Secure,
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "console-build", Title: "Console Build", Status: delivery.MilestoneFailed},
		},
		Deployment: delivery.DeploymentPlan{
			Environment:  delivery.EnvStaging,
			Strategy:     delivery.StrategyRolling,
			CandidateSHA: "deadbeefdeadbeefdeadbeefdeadbeefdeadbeef",
			RollbackRef:  "v0.10.73",
		},
	}); err != nil {
		t.Fatal(err)
	}

	createdCount, err := svc.AutoRequestReleaseFailureTriage(ctx, "REL-FAIL-TRIAGE", nil)
	if err != nil || createdCount == 0 {
		t.Fatalf("AutoRequestReleaseFailureTriage failed: count=%d err=%v", createdCount, err)
	}
	decs, err := svc.GlobalDecisions(ctx)
	if err != nil || len(decs) == 0 {
		t.Fatalf("expected global decision for release failure triage, got %v err=%v", decs, err)
	}
	var card caseflow.DecisionItem
	for _, d := range decs {
		if d.Kind == "release_failure_triage" {
			card = d
			break
		}
	}
	if card.DecisionID == "" {
		t.Fatalf("release_failure_triage decision not found in %+v", decs)
	}
	res, err := svc.ExecuteReleaseFailureTriageAction(ctx, card, "create_fix_case")
	if err != nil {
		t.Fatalf("ExecuteReleaseFailureTriageAction(create_fix_case) failed: %v", err)
	}
	if res.CreatedCaseID == "" {
		t.Fatalf("expected CreatedCaseID from create_fix_case")
	}
	fixCase, err := svc.LoadCase(ctx, res.CreatedCaseID)
	if err != nil {
		t.Fatalf("LoadCase failed: %v", err)
	}
	if fixCase.TargetReleaseID != "REL-FAIL-TRIAGE" {
		t.Fatalf("expected TargetReleaseID=REL-FAIL-TRIAGE, got %q", fixCase.TargetReleaseID)
	}
	if !fixCase.AutoMergeOnVerify {
		t.Fatalf("expected AutoMergeOnVerify=true on release failure fix case")
	}
	rels, _ := svc.ListReleases(ctx, zone.Secure)
	if !slices.Contains(rels["REL-FAIL-TRIAGE"].IncludedCases, fixCase.ID) {
		t.Fatalf("expected fix case %s auto-included in REL-FAIL-TRIAGE, got %v", fixCase.ID, rels["REL-FAIL-TRIAGE"].IncludedCases)
	}
}

func TestPlanRelease_DefaultReleaseBranchAutoAndDirectOverride(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, nil)

	// 1. Omitted ReleaseBranch defaults to release/v{version} and BaseBranch defaults to main.
	if _, err := svc.PlanRelease(ctx, delivery.Release{
		ReleaseID: "REL-DEFAULT-BR",
		Version:   "v0.10.80",
		Title:     "Default dedicated release branch",
		Zone:      zone.Secure,
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "ci", Title: "CI", Status: delivery.MilestonePending},
		},
		Deployment: delivery.DeploymentPlan{
			Environment: delivery.EnvProduction,
			Strategy:    delivery.StrategyRolling,
			RollbackRef: "HEAD~1",
		},
	}); err != nil {
		t.Fatalf("PlanRelease default branch: %v", err)
	}

	// 2. Explicit "none" / "direct" disables dedicated release branch (direct main mode).
	if _, err := svc.PlanRelease(ctx, delivery.Release{
		ReleaseID:     "REL-DIRECT-BR",
		Version:       "v0.10.81",
		Title:         "Direct main release",
		Zone:          zone.Secure,
		ReleaseBranch: "none",
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "ci", Title: "CI", Status: delivery.MilestonePending},
		},
		Deployment: delivery.DeploymentPlan{
			Environment: delivery.EnvProduction,
			Strategy:    delivery.StrategyRolling,
			RollbackRef: "HEAD~1",
		},
	}); err != nil {
		t.Fatalf("PlanRelease direct branch: %v", err)
	}

	rels, err := svc.ListReleases(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	if got := rels["REL-DEFAULT-BR"].EffectiveReleaseBranch(); got != "release/v0.10.80" {
		t.Fatalf("expected default release_branch=release/v0.10.80, got %q", got)
	}
	if got := rels["REL-DEFAULT-BR"].BaseBranch; got != "main" {
		t.Fatalf("expected default base_branch=main, got %q", got)
	}
	if got := rels["REL-DIRECT-BR"].EffectiveReleaseBranch(); got != "" {
		t.Fatalf("expected direct release_branch=\"\", got %q", got)
	}

	// 3. UpdateReleasePlan supports updating release_branch and clearing it with "none".
	customBr := "release/v0.10.80-hotfix"
	updated, err := svc.UpdateReleasePlan(ctx, "REL-DEFAULT-BR", ReleasePlanPatch{ReleaseBranch: &customBr})
	if err != nil {
		t.Fatalf("UpdateReleasePlan custom branch: %v", err)
	}
	if updated.EffectiveReleaseBranch() != customBr {
		t.Fatalf("expected updated release_branch=%q, got %q", customBr, updated.EffectiveReleaseBranch())
	}
	noneBr := "none"
	cleared, err := svc.UpdateReleasePlan(ctx, "REL-DEFAULT-BR", ReleasePlanPatch{ReleaseBranch: &noneBr})
	if err != nil {
		t.Fatalf("UpdateReleasePlan none branch: %v", err)
	}
	if cleared.EffectiveReleaseBranch() != "" {
		t.Fatalf("expected cleared release_branch=\"\", got %q", cleared.EffectiveReleaseBranch())
	}
}
