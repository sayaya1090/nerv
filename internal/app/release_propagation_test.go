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
	compareTable map[string]port.GitHubCompareResult
	propPRs      []port.CreatePRRequest
	mergedPRs    []int
	conflictBase map[string]bool
	nextNum      int
}

func (f *fakePropagationConnector) CompareRefs(_ context.Context, baseRef, headRef string) (port.GitHubCompareResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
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
		HeadSHA:   "headsha1234",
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
			"release/v0.10.91...sha-v90": {Status: "ahead", AheadBy: 3},
			"release/v0.10.92...sha-v90": {Status: "identical", AheadBy: 0},
			"release/v0.10.93...sha-v90": {Status: "diverged", AheadBy: 2, BehindBy: 1},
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

	rel90 := planRel("REL-2026.12.25-v0.10.90", "v0.10.90", "release/v0.10.90", "sha-v90")
	_ = planRel("REL-2026.12.25-v0.10.91", "v0.10.91", "release/v0.10.91", "sha-v91")
	_ = planRel("REL-2026.12.25-v0.10.92", "v0.10.92", "release/v0.10.92", "sha-v92")
	_ = planRel("REL-2026.12.25-v0.10.93", "v0.10.93", "release/v0.10.93", "sha-v93")

	res := svc.ForwardMergeReleasedBranchToActiveReleases(ctx, rel90)
	if len(res.Targets) != 3 {
		t.Fatalf("expected 3 target results, got %+v", res.Targets)
	}
	byID := map[string]ReleaseBackMergeResult{}
	for _, tr := range res.Targets {
		byID[tr.ReleaseID] = tr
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
			"sha-v91...sha-v90": {Status: "ahead", AheadBy: 2},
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
			{MilestoneID: "ms-1", Title: "CI", Status: delivery.MilestonePassed, VerifiedSHA: "sha-v90"},
		},
		Deployment: delivery.DeploymentPlan{
			Connector:    "github-nerv",
			Environment:  delivery.EnvStaging,
			CandidateSHA: "sha-v90",
			RollbackRef:  "v0.10.89",
		},
	}); err != nil {
		t.Fatalf("PlanRelease v90: %v", err)
	}
	if _, err := svc.DeployRelease(ctx, "REL-2026.12.25-v0.10.90", "sha-v90"); err != nil {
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
			{MilestoneID: "ms-1", Title: "CI", Status: delivery.MilestonePassed, VerifiedSHA: "sha-v91"},
		},
		Deployment: delivery.DeploymentPlan{
			Connector:    "github-nerv",
			Environment:  delivery.EnvStaging,
			CandidateSHA: "sha-v91",
			RollbackRef:  "v0.10.90",
		},
	}); err != nil {
		t.Fatalf("PlanRelease v91: %v", err)
	}
	rels, _ := svc.ListReleases(ctx, zone.Secure)
	rel91 := rels["REL-2026.12.25-v0.10.91"]

	gap, err := svc.CheckPredecessorReleaseInclusion(ctx, rel91, "")
	if err != nil || gap == nil || gap.MissingCommits != 2 || gap.PredecessorReleaseID != "REL-2026.12.25-v0.10.90" {
		t.Fatalf("expected PredecessorReleaseGap with 2 missing commits, got gap=%+v err=%v", gap, err)
	}

	// Deploy must be BLOCKED with ErrPredecessorReleaseNotIncluded
	if _, err := svc.DeployRelease(ctx, rel91.ReleaseID, "sha-v91"); !errors.Is(err, ErrPredecessorReleaseNotIncluded) {
		t.Fatalf("expected ErrPredecessorReleaseNotIncluded, got %v", err)
	}

	// 3. On-demand merge predecessor into REL-V91
	mergeRes, err := svc.MergePredecessorReleaseInto(ctx, rel91.ReleaseID, "")
	if err != nil || !mergeRes.Merged {
		t.Fatalf("MergePredecessorReleaseInto failed: res=%+v err=%v", mergeRes, err)
	}

	// 4. Once predecessor commits are included (AheadBy == 0), DeployRelease succeeds!
	fakeGH.mu.Lock()
	fakeGH.compareTable["sha-v91...sha-v90"] = port.GitHubCompareResult{Status: "behind", AheadBy: 0, BehindBy: 1}
	fakeGH.mu.Unlock()

	deployed91, err := svc.DeployRelease(ctx, rel91.ReleaseID, "sha-v91")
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
