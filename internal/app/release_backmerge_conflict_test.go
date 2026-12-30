package app

import (
	"context"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestResolveReleaseBranchPRConflict_AutoMergedAndDelegatedCaseCreation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}

	cellProv := &fakeConflictSyncCellProvider{
		fakePRCellProvider: fakePRCellProvider{slug: "sayaya1090/nerv"},
		mergeResult: port.PRConflictMergeResult{
			AutoMerged: true,
			Pushed:     true,
			HeadSHA:    "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			BaseSHA:    "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		},
	}
	mergeableTrue := true
	fakeGH := &fakeBackMergeConnector{
		fakeReleasePRConnector: fakeReleasePRConnector{
			name:      "github-nerv",
			target:    "sayaya1090/nerv",
			allowPush: true,
			prs: map[int]port.GitHubPRDetail{
				803: {
					Number:    803,
					URL:       "https://github.com/sayaya1090/nerv/pull/803",
					State:     "open",
					HeadRef:   "release/v0.10.91",
					BaseRef:   "main",
					HeadSHA:   "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
					Mergeable: &mergeableTrue,
				},
			},
		},
	}

	svc := NewService(store, nil).
		WithExecutionEngine(cellProv, nil, nil).
		WithConnectors(map[string]port.ExternalConnector{"github-nerv": fakeGH})

	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID:            "seat-planner",
		ArchetypeID:       archetype.BackendDev,
		Delegate:          "agy",
		Zone:              zone.Secure,
		EndpointProfile:   "local",
		AllowedNamespaces: []string{"services/orders/**"},
	}, zone.EndpointProfile{Name: "local", Zone: zone.Secure, ApprovedForSecure: true}); err != nil {
		t.Fatalf("ProvisionSeat: %v", err)
	}

	rel := delivery.Release{
		ReleaseID:     "REL-2026.12.25-v0.10.91",
		Version:       "v0.10.91",
		Title:         "NERV v0.10.91",
		Zone:          zone.Secure,
		TargetRepoID:  "nerv",
		ReleaseBranch: "release/v0.10.91",
		BaseBranch:    "main",
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "ms-1", Title: "CI", Status: delivery.MilestonePassed, VerifiedSHA: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
		},
		Deployment: delivery.DeploymentPlan{
			Environment: delivery.EnvProduction,
			Connector:   "github-nerv",
			RollbackRef: "v0.10.90",
		},
	}
	if _, err := svc.PlanRelease(ctx, rel); err != nil {
		t.Fatalf("PlanRelease: %v", err)
	}

	pr := delivery.ReleasePRStatus{
		Kind:       delivery.ReleasePRKindBackMerge,
		Connector:  "github-nerv",
		Repo:       "sayaya1090/nerv",
		Number:     803,
		Title:      "nerv(REL-2026.12.25-v0.10.91): back-merge release/v0.10.91 into main",
		URL:        "https://github.com/sayaya1090/nerv/pull/803",
		HeadBranch: "release/v0.10.91",
		BaseBranch: "main",
		State:      "open",
	}

	// 1. Clean coordinator merge -> Status="auto_merged" without creating a Case, then RetryReleaseBranchPRMerge merges PR #803
	resAuto, cAuto, err := svc.ResolveReleaseBranchPRConflict(ctx, rel.ReleaseID, pr)
	if err != nil {
		t.Fatalf("ResolveReleaseBranchPRConflict(auto): %v", err)
	}
	if resAuto.Status != "auto_merged" || cAuto != nil {
		t.Fatalf("expected auto_merged with nil case, got status=%q case=%v", resAuto.Status, cAuto)
	}
	missing := svc.RetryReleaseBranchPRMerge(ctx, PendingReleaseRemerge{Kind: RemergeKindBackMerge, ReleaseID: "missing", Connector: "github-nerv", PRNumber: 803, HeadBranch: pr.HeadBranch, BaseBranch: pr.BaseBranch})
	if missing.Merged || missing.Error != "back-merge release unavailable" {
		t.Fatal(missing)
	}
	retryRes := svc.RetryReleaseBranchPRMerge(ctx, PendingReleaseRemerge{
		Kind:        RemergeKindBackMerge,
		ReleaseID:   rel.ReleaseID,
		Connector:   "github-nerv",
		PRNumber:    803,
		HeadBranch:  "release/v0.10.91",
		BaseBranch:  "main",
		MergeMethod: "merge",
		ActorID:     "auto-merge",
	})
	if !retryRes.Merged || retryRes.PRNumber != 803 {
		t.Fatalf("expected PR #803 auto-merged into main, got %+v", retryRes)
	}

	// 2. Real merge conflict -> automatically opens dedicated unbound Case (TargetReleaseID == "") without REL ID lookup error
	cellProv.mergeResult = port.PRConflictMergeResult{
		AutoMerged:      false,
		ConflictedFiles: []string{"clients/web/ui/shell-ui/src/main/webapp/console.css", "internal/adapter/web/scope_releases.go"},
		HeadSHA:         "cccccccccccccccccccccccccccccccccccccccc",
		BaseSHA:         "dddddddddddddddddddddddddddddddddddddddd",
	}
	resDeleg, cDeleg, err := svc.ResolveReleaseBranchPRConflict(ctx, rel.ReleaseID, pr)
	if err != nil {
		t.Fatalf("ResolveReleaseBranchPRConflict(conflict): %v", err)
	}
	if resDeleg.Status != "needs_agent" || cDeleg == nil {
		t.Fatalf("expected needs_agent with dedicated case, got status=%q case=%v", resDeleg.Status, cDeleg)
	}
	if cDeleg.ID != "CASE-BM-PR-803" {
		t.Fatalf("expected deterministic back-merge case ID CASE-BM-PR-803, got %q", cDeleg.ID)
	}
	if cDeleg.TargetReleaseID != "" {
		t.Fatalf("back-merge conflict case must NOT bind to any target_release_id, got %q", cDeleg.TargetReleaseID)
	}
	if cDeleg.AutoMergeOnVerify {
		t.Fatalf("back-merge conflict case must keep AutoMergeOnVerify=false")
	}
	if cDeleg.AssignedSeat != "seat-planner" {
		t.Fatalf("expected AssignedSeat=seat-planner, got %q", cDeleg.AssignedSeat)
	}
	if !strings.Contains(resDeleg.SolvePrompt, "console.css") || !strings.Contains(resDeleg.SolvePrompt, "release/v0.10.91") {
		t.Fatalf("expected SolvePrompt to mention conflicted files and branch, got %q", resDeleg.SolvePrompt)
	}

	// 3. RegisterPendingReleaseRemergeSpec preserves Kind=RemergeKindBackMerge and PR metadata
	svc.RegisterPendingReleaseRemergeSpec(cDeleg.ID, PendingReleaseRemerge{
		Kind:        RemergeKindBackMerge,
		ReleaseID:   rel.ReleaseID,
		Connector:   "github-nerv",
		PRNumber:    803,
		HeadBranch:  "release/v0.10.91",
		BaseBranch:  "main",
		MergeMethod: "merge",
		ActorID:     "auto-merge",
	})
	popped, ok := svc.ConsumePendingReleaseRemerge(cDeleg.ID)
	if !ok {
		t.Fatalf("expected pending back-merge remerge entry for %s", cDeleg.ID)
	}
	if popped.Kind != RemergeKindBackMerge || popped.PRNumber != 803 || popped.BaseBranch != "main" {
		t.Fatalf("unexpected popped PendingReleaseRemerge: %+v", popped)
	}
}
