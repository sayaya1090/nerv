package web

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type countingCIConnector struct {
	stubWebCIConnector
	ciCalls atomic.Int32
}

func (c *countingCIConnector) FetchCommitCIStatus(ctx context.Context, sha string, wfs []string) ([]delivery.CIWorkflowCheck, error) {
	c.ciCalls.Add(1)
	return c.stubWebCIConnector.FetchCommitCIStatus(ctx, sha, wfs)
}

func TestWorkspaceReleases_SkipsArchivedAndReleasedExternalCallsAndCachesActive(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const sha = "a1b2c3d4e5f6a1b2c3d4e5f6a1b2c3d4e5f6a1b2"
	conn := &countingCIConnector{
		stubWebCIConnector: stubWebCIConnector{
			name: "github-nerv",
			repo: "sayaya1090/nerv",
			z:    zone.Secure,
			checks: []delivery.CIWorkflowCheck{
				{
					Provider:  "github",
					Repo:      "sayaya1090/nerv",
					Workflow:  "ci.yml",
					CommitSHA: sha,
					Status:    delivery.CIStatusPassed,
					RunID:     "1001",
				},
			},
		},
	}
	svc := app.NewService(st, declass.New()).WithConnectors(map[string]port.ExternalConnector{
		"github-nerv": conn,
	})
	srv := &Server{
		svc:             svc,
		store:           st,
		releaseExtCache: newReleaseExternalCache(defaultReleaseExternalCacheTTL),
	}

	targets := []releaseExternalTarget{
		{
			Release: delivery.Release{
				ReleaseID: "REL-ARCHIVED",
				Zone:      zone.Secure,
				State:     delivery.ReleaseTesting,
				Deployment: delivery.DeploymentPlan{
					CandidateSHA: sha,
					Connector:    "github-nerv",
				},
			},
			Archived: true,
		},
		{
			Release: delivery.Release{
				ReleaseID: "REL-RELEASED",
				Zone:      zone.Secure,
				State:     delivery.ReleaseReleased,
				Deployment: delivery.DeploymentPlan{
					CandidateSHA: sha,
					Connector:    "github-nerv",
				},
			},
			Archived: false,
		},
		{
			Release: delivery.Release{
				ReleaseID: "REL-ACTIVE",
				Zone:      zone.Secure,
				State:     delivery.ReleaseTesting,
				Deployment: delivery.DeploymentPlan{
					CandidateSHA: sha,
					Connector:    "github-nerv",
				},
			},
			Archived: false,
		},
	}

	// First sync call: only REL-ACTIVE queries CI (REL-ARCHIVED and REL-RELEASED are skipped).
	snaps1, _ := srv.resolveReleaseExternalSnapshots(ctx, zone.Secure, targets, nil, false, false)
	if conn.ciCalls.Load() != 1 {
		t.Fatalf("expected exactly 1 CI call for active release only, got %d", conn.ciCalls.Load())
	}
	if snaps1["REL-ACTIVE"].CIReport == nil || snaps1["REL-RELEASED"].CIReport != nil || snaps1["REL-ARCHIVED"].CIReport != nil {
		t.Fatalf("unexpected snapshot map: active=%v released=%v archived=%v",
			snaps1["REL-ACTIVE"].CIReport != nil, snaps1["REL-RELEASED"].CIReport != nil, snaps1["REL-ARCHIVED"].CIReport != nil)
	}

	// Second call within TTL: served completely from cache with 0 additional CI calls.
	_, _ = srv.resolveReleaseExternalSnapshots(ctx, zone.Secure, targets, nil, false, false)
	if conn.ciCalls.Load() != 1 {
		t.Fatalf("expected 0 additional CI calls on cache hit, got total %d", conn.ciCalls.Load())
	}
}

func TestMarkArtifactBackfillAttempted_OnlyOncePerMilestone(t *testing.T) {
	t.Parallel()
	srv := &Server{
		releaseExtCache: newReleaseExternalCache(defaultReleaseExternalCacheTTL),
	}
	if !srv.markArtifactBackfillAttempted("REL-1", "release-notes") {
		t.Fatal("expected first backfill attempt to return true")
	}
	if srv.markArtifactBackfillAttempted("REL-1", "release-notes") {
		t.Fatal("expected second backfill attempt for same milestone to return false")
	}
	if !srv.markArtifactBackfillAttempted("REL-1", "other-milestone") {
		t.Fatal("expected distinct milestone to still allow first backfill attempt")
	}
}
