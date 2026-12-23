package app

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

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
		ReleaseID: "REL-AUTO-VERIFY",
		Version:   "v0.10.74",
		Title:     "Auto merge on verify test",
		Zone:      zone.Secure,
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

func TestCaseReleaseOptions_AutoMergeVerifiedStandaloneGeneralCase(t *testing.T) {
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

	c, err := svc.OpenCaseWithOptions(ctx, OpenCaseOptions{
		ID:                "CASE-STANDALONE-AUTO",
		Goal:              "Standalone auto-merge case without target release",
		Zone:              zone.Secure,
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
	if solveRes.AutoMergeResult == nil || !solveRes.AutoMergeResult.Merged || solveRes.AutoMergeResult.PRNumber != 491 {
		t.Fatalf("expected standalone PR #491 auto-merged, got %+v", solveRes.AutoMergeResult)
	}
	if solveRes.AutoMergeResult.MergeSHA != "fedcba0987654321fedcba0987654321fedcba09" {
		t.Fatalf("unexpected standalone merge SHA: %q", solveRes.AutoMergeResult.MergeSHA)
	}

	// Second call is idempotent.
	second := svc.AutoMergeVerifiedCasePR(ctx, c.ID)
	if second.Merged || second.SkippedReason != "already_merged" {
		t.Fatalf("expected already_merged on second call, got %+v", second)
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
