package app

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type fakePropagationConnector struct {
	fakeBackMergeConnector
	mu           sync.Mutex
	failBase     string
	compareTable map[string]port.GitHubCompareResult
	propPRs      []port.CreatePRRequest
	mergedPRs    []int
	conflictBase map[string]bool
	nextNum      int
}

const (
	shaV81 = "8181818181818181818181818181818181818181"
	shaV83 = "8383838383838383838383838383838383838383"
	shaV90 = "9090909090909090909090909090909090909090"
	shaV91 = "9191919191919191919191919191919191919191"
	shaV92 = "9292929292929292929292929292929292929292"
	shaV93 = "9393939393939393939393939393939393939393"
	shaV94 = "9494949494949494949494949494949494949494"
)

func (f *fakePropagationConnector) BranchHead(_ context.Context, branch string) (string, error) {
	return map[string]string{
		"release/v0.10.83": shaV83,
		"release/v0.10.89": shaV91, "release/equal": shaV91, "release/preview": shaV91,
		"release/v0.10.90": shaV90,
		"release/v0.10.91": shaV91,
		"release/v0.10.92": shaV92,
		"release/v0.10.93": shaV93,
		"release/v0.10.94": shaV94,
	}[branch], nil
}

func (f *fakePropagationConnector) CompareRefs(_ context.Context, baseRef, headRef string) (port.GitHubCompareResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failBase != "" && baseRef == f.failBase {
		return port.GitHubCompareResult{}, errors.New("comparison offline")
	}
	if res, ok := f.compareTable[baseRef+"..."+headRef]; ok {
		return res, nil
	}
	return port.GitHubCompareResult{Status: "identical", AheadBy: 0, BehindBy: 0}, nil
}

func (f *fakePropagationConnector) CreatePullRequest(_ context.Context, req port.CreatePRRequest) (port.CreatedPR, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nextNum++
	num := 950 + f.nextNum
	f.propPRs = append(f.propPRs, req)
	return port.CreatedPR{
		Number: num,
		URL:    fmt.Sprintf("https://github.com/org/repo/pull/%d", num),
	}, nil
}

func (f *fakePropagationConnector) GetPullRequestDetail(_ context.Context, number int) (port.GitHubPRDetail, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	idx := number - 951
	var req port.CreatePRRequest
	if idx >= 0 && idx < len(f.propPRs) {
		req = f.propPRs[idx]
	}
	mergeable := !f.conflictBase[req.BaseBranch]
	return port.GitHubPRDetail{
		Number:    number,
		State:     "open",
		URL:       fmt.Sprintf("https://github.com/org/repo/pull/%d", number),
		HeadRef:   req.HeadBranch,
		BaseRef:   req.BaseBranch,
		HeadSHA:   shaV90,
		Mergeable: &mergeable,
	}, nil
}

func (f *fakePropagationConnector) MergePullRequest(_ context.Context, number int, _ port.GitHubPRMergeRequest) (port.GitHubPRMergeResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.mergedPRs = append(f.mergedPRs, number)
	return port.GitHubPRMergeResult{
		Merged: true,
		SHA:    fmt.Sprintf("mergesha-%d", number),
	}, nil
}

func TestForwardMergeReleasedBranchToActiveReleases_PropagatesSkipsAndHandlesConflict(t *testing.T) {
	ctx := context.Background()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	fakeGH := &fakePropagationConnector{
		fakeBackMergeConnector: fakeBackMergeConnector{
			fakeReleasePRConnector: fakeReleasePRConnector{
				name:      "github-nerv",
				target:    "org/repo",
				allowPush: true,
			},
		},
		compareTable: map[string]port.GitHubCompareResult{
			"release/v0.10.91..." + shaV90: {Status: "ahead", AheadBy: 3},
			"release/v0.10.92..." + shaV90: {Status: "identical", AheadBy: 0},
			"release/v0.10.93..." + shaV90: {Status: "diverged", AheadBy: 2, BehindBy: 1},
		},
		conflictBase: map[string]bool{
			"release/v0.10.93": true,
		},
	}
	svc := NewService(store, nil).WithConnectors(map[string]port.ExternalConnector{"github-nerv": fakeGH})

	var conflictCalled []string
	svc.SetAutoMergeConflictResolver(func(_ context.Context, releaseID string, pr delivery.ReleasePRStatus) ConflictResolvingPR {
		conflictCalled = append(conflictCalled, releaseID+":"+pr.HeadBranch+"->"+pr.BaseBranch)
		return ConflictResolvingPR{Number: pr.Number, URL: pr.URL, Status: "resolving"}
	})

	planRel := func(id, ver, branch, sha string) delivery.Release {
		spec := delivery.Release{
			ReleaseID:     id,
			Version:       ver,
			Title:         "NERV " + ver,
			Zone:          zone.Secure,
			TargetRepoID:  "nerv",
			BaseBranch:    "main",
			ReleaseBranch: branch,
			TestSchedule: []delivery.TestMilestone{
				{MilestoneID: "ms-1", Title: "CI", Status: delivery.MilestonePassed, VerifiedSHA: sha},
			},
			Deployment: delivery.DeploymentPlan{
				Connector:    "github-nerv",
				Environment:  delivery.EnvProduction,
				CandidateSHA: sha,
				RollbackRef:  "v0.10.89",
			},
		}
		if _, err := svc.PlanRelease(ctx, spec); err != nil {
			t.Fatalf("PlanRelease %s: %v", id, err)
		}
		rels, _ := svc.ListReleases(ctx, zone.Secure)
		return rels[id]
	}

	rel90 := planRel("REL-2026.12.25-v0.10.90", "v0.10.90", "release/v0.10.90", shaV90)
	_ = planRel("REL-2026.12.25-v0.10.91", "v0.10.91", "release/v0.10.91", shaV91)
	_ = planRel("REL-2026.12.25-v0.10.92", "v0.10.92", "release/v0.10.92", shaV92)
	_ = planRel("REL-2026.12.25-v0.10.93", "v0.10.93", "release/v0.10.93", shaV93)

	rel90.State = delivery.ReleaseReleased
	planRel("REL-89", "v0.10.89", "release/v0.10.89", shaV91)
	planRel("REL-equal", "v0.10.90", "release/equal", shaV91)
	planRel("REL-unknown", "preview", "release/preview", shaV91)
	planRel("REL-94", "v0.10.94", "release/v0.10.94", shaV94)
	fakeGH.failBase = "release/v0.10.94"
	res := svc.ForwardMergeReleasedBranchToActiveReleases(ctx, rel90)
	if len(res.Targets) != 7 {
		t.Fatalf("expected 7 target results, got %+v", res.Targets)
	}
	byID := map[string]ReleaseBackMergeResult{}
	for _, tr := range res.Targets {
		byID[tr.ReleaseID] = tr
	}
	for id, want := range map[string]string{"REL-89": "not_later_release", "REL-equal": "not_later_release", "REL-unknown": "version_order_unknown", "REL-94": "comparison_failed"} {
		if got := byID[id]; got.SkippedReason != want || got.Attempted || got.Merged {
			t.Errorf("%s: %+v", id, got)
		}
	}
	if len(fakeGH.propPRs) != 2 {
		t.Fatalf("unexpected PRs: %+v", fakeGH.propPRs)
	}
	for _, change := range []func(*delivery.Release){func(r *delivery.Release) { r.Zone = zone.Open }, func(r *delivery.Release) { r.WorkspaceID = "foreign" }, func(r *delivery.Release) { r.TargetRepoID = "foreign" }} {
		dst := rel90
		dst.Version = "v0.10.99"
		change(&dst)
		if got := forwardScopeReason(rel90, dst); got != "release_scope_mismatch" {
			t.Fatal(got)
		}
	}
	if !byID["REL-2026.12.25-v0.10.91"].Merged {
		t.Fatalf("expected v0.10.91 clean forward-merge, got %+v", byID["REL-2026.12.25-v0.10.91"])
	}
	if byID["REL-2026.12.25-v0.10.92"].SkippedReason != "already_included" {
		t.Fatalf("expected v0.10.92 skipped as already_included, got %+v", byID["REL-2026.12.25-v0.10.92"])
	}
	if !byID["REL-2026.12.25-v0.10.93"].ConflictTriggered || len(conflictCalled) != 1 {
		t.Fatalf("expected v0.10.93 conflict resolver triggered, got %+v called=%v", byID["REL-2026.12.25-v0.10.93"], conflictCalled)
	}
}

func TestDeployRelease_PredecessorInclusionGateBlocksAndAllowsAfterMerge(t *testing.T) {
	ctx := context.Background()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	fakeGH := &fakePropagationConnector{
		fakeBackMergeConnector: fakeBackMergeConnector{
			fakeReleasePRConnector: fakeReleasePRConnector{
				name:      "github-nerv",
				target:    "org/repo",
				allowPush: true,
			},
		},
		compareTable: map[string]port.GitHubCompareResult{
			shaV91 + "..." + shaV90:        {Status: "ahead", AheadBy: 2},
			"release/v0.10.91..." + shaV90: {Status: "ahead", AheadBy: 2},
		},
	}
	svc := NewService(store, nil).WithConnectors(map[string]port.ExternalConnector{"github-nerv": fakeGH})

	// 1. Plan & deploy predecessor REL-V90 (no prior released predecessor -> succeeds)
	if _, err := svc.PlanRelease(ctx, delivery.Release{
		ReleaseID:     "REL-2026.12.25-v0.10.90",
		Version:       "v0.10.90",
		Title:         "NERV v0.10.90",
		Zone:          zone.Secure,
		TargetRepoID:  "nerv",
		BaseBranch:    "main",
		ReleaseBranch: "release/v0.10.90",
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "ms-1", Title: "CI", Status: delivery.MilestonePassed, VerifiedSHA: shaV90},
		},
		Deployment: delivery.DeploymentPlan{
			Connector:    "github-nerv",
			Environment:  delivery.EnvStaging,
			CandidateSHA: shaV90,
			RollbackRef:  "v0.10.89",
		},
	}); err != nil {
		t.Fatalf("PlanRelease v90: %v", err)
	}
	if _, err := svc.DeployRelease(ctx, "REL-2026.12.25-v0.10.90", shaV90); err != nil {
		t.Fatalf("DeployRelease v90 failed: %v", err)
	}

	// 2. Plan subsequent REL-V91 whose candidate SHA does NOT contain sha-v90
	if _, err := svc.PlanRelease(ctx, delivery.Release{
		ReleaseID:     "REL-2026.12.25-v0.10.91",
		Version:       "v0.10.91",
		Title:         "NERV v0.10.91",
		Zone:          zone.Secure,
		TargetRepoID:  "nerv",
		BaseBranch:    "main",
		ReleaseBranch: "release/v0.10.91",
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "ms-1", Title: "CI", Status: delivery.MilestonePassed, VerifiedSHA: shaV91},
		},
		Deployment: delivery.DeploymentPlan{
			Connector:    "github-nerv",
			Environment:  delivery.EnvStaging,
			CandidateSHA: shaV91,
			RollbackRef:  "v0.10.90",
		},
	}); err != nil {
		t.Fatalf("PlanRelease v91: %v", err)
	}
	rels, _ := svc.ListReleases(ctx, zone.Secure)
	rel91 := rels["REL-2026.12.25-v0.10.91"]

	older := rel91
	older.Version = "v0.10.89"
	if gap, err := svc.CheckPredecessorReleaseInclusion(ctx, older, ""); err != nil || gap == nil || gap.BlockedReason != "not_later_release" {
		t.Fatalf("reverse merge advertised %+v %v", gap, err)
	}
	// A delayed retry must recheck the branch even when the PR is clean.
	fakeGH.failBase = rel91.ReleaseBranch
	fakeGH.propPRs = append(fakeGH.propPRs, port.CreatePRRequest{HeadBranch: "release/v0.10.90", BaseBranch: rel91.ReleaseBranch})
	retry := svc.RetryReleaseBranchPRMerge(ctx, PendingReleaseRemerge{ReleaseID: rel91.ReleaseID, Kind: RemergeKindForwardMerge, HeadBranch: "release/v0.10.90", BaseBranch: rel91.ReleaseBranch, Connector: "github-nerv", PRNumber: 951})
	if retry.SkippedReason != "forward_merge_blocked" || len(fakeGH.mergedPRs) != 0 {
		t.Fatalf("unsafe retry: %+v", retry)
	}
	fakeGH.failBase = ""
	gap, err := svc.CheckPredecessorReleaseInclusion(ctx, rel91, "")
	if err != nil || gap == nil || gap.MissingCommits != 2 || gap.PredecessorReleaseID != "REL-2026.12.25-v0.10.90" {
		t.Fatalf("expected PredecessorReleaseGap with 2 missing commits, got gap=%+v err=%v", gap, err)
	}

	// Deploy must be BLOCKED with ErrPredecessorReleaseNotIncluded
	if _, err := svc.DeployRelease(ctx, rel91.ReleaseID, shaV91); !errors.Is(err, ErrPredecessorReleaseNotIncluded) {
		t.Fatalf("expected ErrPredecessorReleaseNotIncluded, got %v", err)
	}

	// 3. On-demand merge predecessor into REL-V91
	mergeRes, err := svc.MergePredecessorReleaseInto(ctx, rel91.ReleaseID, "")
	if err != nil || !mergeRes.Merged {
		t.Fatalf("MergePredecessorReleaseInto failed: res=%+v err=%v", mergeRes, err)
	}

	// 4. Once predecessor commits are included (AheadBy == 0), DeployRelease succeeds!
	fakeGH.mu.Lock()
	fakeGH.compareTable[shaV91+"..."+shaV90] = port.GitHubCompareResult{Status: "behind", AheadBy: 0, BehindBy: 1}
	fakeGH.mu.Unlock()

	deployed91, err := svc.DeployRelease(ctx, rel91.ReleaseID, shaV91)
	if err != nil {
		t.Fatalf("DeployRelease v91 after merge failed: %v", err)
	}
	if deployed91.State != delivery.ReleaseReleased {
		t.Fatalf("expected REL-V91 released, got %s", deployed91.State)
	}
}

func TestSuggestReleaseBaseBranch_PrefersAheadPredecessorBranch(t *testing.T) {
	ctx := context.Background()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	fakeGH := &fakePropagationConnector{
		fakeBackMergeConnector: fakeBackMergeConnector{
			fakeReleasePRConnector: fakeReleasePRConnector{
				name:      "github-nerv",
				target:    "org/repo",
				allowPush: true,
			},
		},
		compareTable: map[string]port.GitHubCompareResult{
			"main...release/v0.10.90": {Status: "ahead", AheadBy: 4},
		},
	}
	svc := NewService(store, nil).WithConnectors(map[string]port.ExternalConnector{"github-nerv": fakeGH})

	if _, err := svc.PlanRelease(ctx, delivery.Release{
		ReleaseID:     "REL-2026.12.25-v0.10.90",
		Version:       "v0.10.90",
		Title:         "NERV v0.10.90",
		Zone:          zone.Secure,
		TargetRepoID:  "nerv",
		BaseBranch:    "main",
		ReleaseBranch: "release/v0.10.90",
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "ms-1", Title: "CI", Status: delivery.MilestonePassed},
		},
		Deployment: delivery.DeploymentPlan{
			Connector:   "github-nerv",
			Environment: delivery.EnvStaging,
			RollbackRef: "v0.10.89",
			DeployedAt:  time.Now().UTC().Format(time.RFC3339),
		},
	}); err != nil {
		t.Fatalf("PlanRelease: %v", err)
	}

	sug := svc.SuggestReleaseBaseBranch(ctx, zone.Secure, "nerv", "github-nerv", "main")
	if sug == nil || sug.Branch != "release/v0.10.90" || sug.AheadCommits != 4 {
		t.Fatalf("expected suggested base branch release/v0.10.90 (ahead=4), got %+v", sug)
	}

	fakeGH.mu.Lock()
	fakeGH.compareTable["main...release/v0.10.90"] = port.GitHubCompareResult{Status: "identical", AheadBy: 0}
	fakeGH.mu.Unlock()
	if sug2 := svc.SuggestReleaseBaseBranch(ctx, zone.Secure, "nerv", "github-nerv", "main"); sug2 != nil {
		t.Fatalf("expected nil suggestion once back-merged, got %+v", sug2)
	}
}

func TestCheckPredecessorReleaseInclusion_StaleCandidateSHAIgnoredWhenReleaseBranchIncludesPredecessor(t *testing.T) {
	ctx := context.Background()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	fakeGH := &fakePropagationConnector{
		fakeBackMergeConnector: fakeBackMergeConnector{
			fakeReleasePRConnector: fakeReleasePRConnector{
				name:      "github-nerv",
				target:    "org/repo",
				allowPush: true,
			},
		},
		compareTable: map[string]port.GitHubCompareResult{
			// Stale local HEAD (sha-v81) is behind predecessor sha-v83 by 7 commits,
			// but live release/v0.10.94 is ahead of sha-v81 and already includes sha-v83.
			shaV81 + "..." + shaV83:        {Status: "ahead", AheadBy: 7},
			shaV81 + "...release/v0.10.94": {Status: "ahead", AheadBy: 120},
			"release/v0.10.94..." + shaV83: {Status: "behind", AheadBy: 0, BehindBy: 113},
		},
	}
	svc := NewService(store, nil).WithConnectors(map[string]port.ExternalConnector{"github-nerv": fakeGH})

	if _, err := svc.PlanRelease(ctx, delivery.Release{
		ReleaseID:     "REL-2026.12.24-v0.10.83",
		Version:       "v0.10.83",
		Title:         "NERV v0.10.83",
		Zone:          zone.Secure,
		TargetRepoID:  "nerv",
		BaseBranch:    "main",
		ReleaseBranch: "release/v0.10.83",
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "ms-1", Title: "CI", Status: delivery.MilestonePassed, VerifiedSHA: shaV83},
		},
		Deployment: delivery.DeploymentPlan{
			Connector:    "github-nerv",
			Environment:  delivery.EnvStaging,
			CandidateSHA: shaV83,
			RollbackRef:  "v0.10.82",
		},
	}); err != nil {
		t.Fatalf("PlanRelease v83: %v", err)
	}
	if _, err := svc.DeployRelease(ctx, "REL-2026.12.24-v0.10.83", shaV83); err != nil {
		t.Fatalf("DeployRelease v83: %v", err)
	}

	if _, err := svc.PlanRelease(ctx, delivery.Release{
		ReleaseID:     "REL-2026.12.26-v0.10.94",
		Version:       "v0.10.94",
		Title:         "NERV v0.10.94",
		Zone:          zone.Secure,
		TargetRepoID:  "nerv",
		BaseBranch:    "main",
		ReleaseBranch: "release/v0.10.94",
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "ms-1", Title: "CI", Status: delivery.MilestonePending},
		},
		Deployment: delivery.DeploymentPlan{
			Connector:    "github-nerv",
			Environment:  delivery.EnvStaging,
			CandidateSHA: shaV81,
			RollbackRef:  "v0.10.93",
		},
	}); err != nil {
		t.Fatalf("PlanRelease v94: %v", err)
	}
	rels, _ := svc.ListReleases(ctx, zone.Secure)
	rel94 := rels["REL-2026.12.26-v0.10.94"]

	if actual, err := svc.checkPredecessorInclusion(ctx, rel94, "", true); err != nil || actual == nil || actual.MissingCommits != 7 {
		t.Fatalf("stale deployment candidate must remain blocked: %+v %v", actual, err)
	}
	gap, err := svc.CheckPredecessorReleaseInclusion(ctx, rel94, "")
	if err != nil {
		t.Fatalf("CheckPredecessorReleaseInclusion err: %v", err)
	}
	if gap != nil {
		t.Fatalf("expected nil gap when live release/v0.10.94 includes predecessor, got %+v", gap)
	}
}

func TestCheckPredecessorReleaseInclusion_SelectsHighestSemVerWhenDeployedAtEmpty(t *testing.T) {
	ctx := context.Background()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	fakeGH := &fakePropagationConnector{
		fakeBackMergeConnector: fakeBackMergeConnector{
			fakeReleasePRConnector: fakeReleasePRConnector{
				name:      "github-nerv",
				target:    "org/repo",
				allowPush: true,
			},
		},
		compareTable: map[string]port.GitHubCompareResult{
			shaV94 + "..." + shaV92: {Status: "ahead", AheadBy: 5},
			shaV94 + "..." + shaV93: {Status: "ahead", AheadBy: 1},
		},
	}
	svc := NewService(store, nil).WithConnectors(map[string]port.ExternalConnector{"github-nerv": fakeGH})

	// Lexicographically "REL-2026.12.26-v0.10.92" > "REL-2026.12.26",
	// so without SemVer sorting v0.10.92 would wrongly beat v0.10.93 when DeployedAt is empty!
	for _, spec := range []delivery.Release{
		{
			ReleaseID:     "REL-2026.12.26-v0.10.92",
			Version:       "v0.10.92",
			Title:         "NERV v0.10.92",
			Zone:          zone.Secure,
			State:         delivery.ReleaseReleased,
			TargetRepoID:  "nerv",
			BaseBranch:    "main",
			ReleaseBranch: "release/v0.10.92",
			TestSchedule:  []delivery.TestMilestone{{MilestoneID: "ms-1", Title: "CI", Status: delivery.MilestonePassed}},
			Deployment:    delivery.DeploymentPlan{Connector: "github-nerv", Environment: delivery.EnvStaging, CandidateSHA: shaV92, RollbackRef: "v0.10.91"},
		},
		{
			ReleaseID:     "REL-2026.12.26",
			Version:       "v0.10.93",
			Title:         "NERV v0.10.93",
			Zone:          zone.Secure,
			State:         delivery.ReleaseReleased,
			TargetRepoID:  "nerv",
			BaseBranch:    "main",
			ReleaseBranch: "release/v0.10.93",
			TestSchedule:  []delivery.TestMilestone{{MilestoneID: "ms-1", Title: "CI", Status: delivery.MilestonePassed}},
			Deployment:    delivery.DeploymentPlan{Connector: "github-nerv", Environment: delivery.EnvStaging, CandidateSHA: shaV93, RollbackRef: "v0.10.92"},
		},
		{
			ReleaseID:     "REL-2026.12.26-v0.10.94",
			Version:       "v0.10.94",
			Title:         "NERV v0.10.94",
			Zone:          zone.Secure,
			State:         delivery.ReleasePlanning,
			TargetRepoID:  "nerv",
			BaseBranch:    "main",
			ReleaseBranch: "release/v0.10.94",
			TestSchedule:  []delivery.TestMilestone{{MilestoneID: "ms-1", Title: "CI", Status: delivery.MilestonePending}},
			Deployment:    delivery.DeploymentPlan{Connector: "github-nerv", Environment: delivery.EnvStaging, CandidateSHA: shaV94, RollbackRef: "v0.10.93"},
		},
	} {
		if _, err := svc.PlanRelease(ctx, spec); err != nil {
			t.Fatalf("PlanRelease %s: %v", spec.ReleaseID, err)
		}
	}
	rels, _ := svc.ListReleases(ctx, zone.Secure)
	gap, err := svc.CheckPredecessorReleaseInclusion(ctx, rels["REL-2026.12.26-v0.10.94"], "")
	if err != nil || gap == nil {
		t.Fatalf("expected predecessor gap for v0.10.93, got gap=%+v err=%v", gap, err)
	}
	if gap.PredecessorVersion != "v0.10.93" || gap.PredecessorReleaseID != "REL-2026.12.26" {
		t.Fatalf("expected highest SemVer predecessor v0.10.93 (REL-2026.12.26), got %s (%s)", gap.PredecessorVersion, gap.PredecessorReleaseID)
	}
}

func TestPredecessorStageReleasedBeforePostProductionFinishes(t *testing.T) {
	ctx := t.Context()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	gh := &fakePropagationConnector{
		fakeBackMergeConnector: fakeBackMergeConnector{fakeReleasePRConnector: fakeReleasePRConnector{name: "gh", target: "org/repo", allowPush: true}},
		compareTable:           map[string]port.GitHubCompareResult{shaV91 + "..." + shaV90: {Status: "diverged", AheadBy: 4}},
	}
	s := NewService(st, nil).WithConnectors(map[string]port.ExternalConnector{"gh": gh})
	prev := delivery.Release{
		ReleaseID: "REL-PREV", Version: "v0.10.90", Title: "previous", Zone: zone.Secure, State: delivery.ReleaseTesting,
		ReleaseBranch: "release/v0.10.90", TargetIDs: []string{"prod", "post"},
		StageStates:      map[string]delivery.ReleaseState{"prod": delivery.ReleaseReleased},
		StageDeployedSHA: map[string]string{"prod": shaV90},
		TestSchedule:     []delivery.TestMilestone{{MilestoneID: "after", StageID: "post", Title: "after", Status: delivery.MilestonePending}},
		Deployment:       delivery.DeploymentPlan{Environment: delivery.EnvStaging, Connector: "gh", CandidateSHA: shaV90, RollbackRef: "v0.10.89"},
	}
	if _, err := s.PlanRelease(ctx, prev); err != nil {
		t.Fatal(err)
	}
	next := delivery.Release{ReleaseID: "REL-NEXT", Version: "v0.10.91", Zone: zone.Secure, ReleaseBranch: "release/v0.10.91", Deployment: delivery.DeploymentPlan{Connector: "gh", CandidateSHA: shaV91}}
	gap, err := s.checkPredecessorInclusion(ctx, next, "prod", true)
	if err != nil || gap == nil || gap.MissingCommits != 4 || gap.PredecessorSHA != shaV90 {
		t.Fatal(gap, err)
	}
	if gap, err := s.checkPredecessorInclusion(ctx, next, "post", true); err != nil || gap != nil {
		t.Fatal(gap, err)
	}
}
