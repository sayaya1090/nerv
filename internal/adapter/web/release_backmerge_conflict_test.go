package web

import (
	"context"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type fakeBackMergeWebCellProvider struct {
	port.CellProvider
	mergeResult port.PRConflictMergeResult
}

func (f *fakeBackMergeWebCellProvider) Cleanup(_ context.Context, _ port.Cell) error { return nil }
func (f *fakeBackMergeWebCellProvider) FetchRemoteBranch(_ context.Context, _, _, _ string) (string, error) {
	return "1111111111111111111111111111111111111111", nil
}
func (f *fakeBackMergeWebCellProvider) AttemptPRBaseMerge(_ context.Context, _, _, headBranch, baseBranch, _ string) (port.PRConflictMergeResult, error) {
	res := f.mergeResult
	if res.HeadBranch == "" {
		res.HeadBranch = headBranch
	}
	if res.BaseBranch == "" {
		res.BaseBranch = baseBranch
	}
	return res, nil
}
func (f *fakeBackMergeWebCellProvider) PrepareConflictWorkCell(_ context.Context, _, _, _, _, _, _ string) (port.Cell, []string, error) {
	return port.Cell{RepoBacked: true}, f.mergeResult.ConflictedFiles, nil
}

type fakeBackMergeWebConnector struct {
	port.ExternalConnector
	port.GitHubOperations
	detail      port.GitHubPRDetail
	mergedCount int
	lastMethod  string
}

func (f *fakeBackMergeWebConnector) Name() string          { return "github-nerv" }
func (f *fakeBackMergeWebConnector) Provider() string      { return "github" }
func (f *fakeBackMergeWebConnector) Target() string        { return "sayaya1090/nerv" }
func (f *fakeBackMergeWebConnector) Zone() zone.Zone       { return zone.Secure }
func (f *fakeBackMergeWebConnector) AllowsPublicPush() bool { return true }
func (f *fakeBackMergeWebConnector) PushAuthToken() string { return "tok" }
func (f *fakeBackMergeWebConnector) CreatePullRequest(_ context.Context, _ port.CreatePRRequest) (port.CreatedPR, error) {
	return port.CreatedPR{
		Number: 803,
		URL:    "https://github.com/sayaya1090/nerv/pull/803",
	}, nil
}
func (f *fakeBackMergeWebConnector) GetPullRequestDetail(_ context.Context, _ int) (port.GitHubPRDetail, error) {
	return f.detail, nil
}
func (f *fakeBackMergeWebConnector) MergePullRequest(_ context.Context, _ int, req port.GitHubPRMergeRequest) (port.GitHubPRMergeResult, error) {
	f.mergedCount++
	f.lastMethod = req.MergeMethod
	f.detail.Merged = true
	f.detail.State = "closed"
	return port.GitHubPRMergeResult{Merged: true, SHA: "9999999999999999999999999999999999999999"}, nil
}

func TestWebBackMergeConflictResolver_AutoResolvesWithoutRelIDLookupError(t *testing.T) {
	ctx := context.Background()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	mergeableFalse := false
	mergeableTrue := true
	conn := &fakeBackMergeWebConnector{
		detail: port.GitHubPRDetail{
			Number:    803,
			URL:       "https://github.com/sayaya1090/nerv/pull/803",
			State:     "open",
			HeadRef:   "release/v0.10.91",
			BaseRef:   "main",
			HeadSHA:   "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			Mergeable: &mergeableFalse,
		},
	}
	cellProv := &fakeBackMergeWebCellProvider{
		mergeResult: port.PRConflictMergeResult{
			AutoMerged: true,
			Pushed:     true,
			HeadSHA:    "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
			BaseSHA:    "cccccccccccccccccccccccccccccccccccccccc",
		},
	}

	svc := app.NewService(store, declass.New()).
		WithExecutionEngine(cellProv, nil, nil).
		WithConnectors(map[string]port.ExternalConnector{"github-nerv": conn})
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID:            "seat-ops",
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

	srv, err := NewServer(svc, store, Config{
		SessionToken: "mgr-tok",
		OpenToken:    "view-tok",
		StaticRoot:   t.TempDir(),
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	// Simulate post-push state becoming mergeable when RetryReleaseBranchPRMerge inspects PR #803.
	conn.detail.Mergeable = &mergeableTrue
	resolver := srv.makeReleaseConflictResolver("squash", "auto-merge")
	cr := resolver(ctx, rel.ReleaseID, delivery.ReleasePRStatus{
		Kind:       delivery.ReleasePRKindBackMerge,
		Connector:  "github-nerv",
		Repo:       "sayaya1090/nerv",
		Number:     803,
		URL:        "https://github.com/sayaya1090/nerv/pull/803",
		HeadBranch: "release/v0.10.91",
		BaseBranch: "main",
		State:      "open",
	})
	if cr.Status != "auto_merged" {
		t.Fatalf("expected back-merge conflict resolver status=auto_merged (no REL ID lookup error), got %+v", cr)
	}
	if conn.mergedCount != 1 || conn.lastMethod != "merge" {
		t.Fatalf("expected PR #803 merged once with method=merge, got count=%d method=%q", conn.mergedCount, conn.lastMethod)
	}

	// Verify runPostConflictAutoRemerge directly merges back-merge PR when Kind=RemergeKindBackMerge.
	conn.detail.Merged = false
	conn.detail.State = "open"
	conn.detail.Mergeable = &mergeableTrue
	srv.runPostConflictAutoRemerge(ctx, app.PendingReleaseRemerge{
		Kind:        app.RemergeKindBackMerge,
		ReleaseID:   rel.ReleaseID,
		Connector:   "github-nerv",
		PRNumber:    803,
		HeadBranch:  "release/v0.10.91",
		BaseBranch:  "main",
		MergeMethod: "merge",
		ActorID:     "auto-merge",
	})
	if conn.mergedCount != 2 {
		t.Fatalf("expected runPostConflictAutoRemerge to merge back-merge PR #803, got mergedCount=%d", conn.mergedCount)
	}
}
