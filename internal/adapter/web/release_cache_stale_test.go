package web

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestInvalidateReleaseExternalCache_PreservesStaleSnapshotForAsyncRefresh(t *testing.T) {
	t.Parallel()
	st, err := jsonl.New(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	bgCtx, bgCancel := context.WithCancel(context.Background())
	t.Cleanup(bgCancel)
	srv := &Server{
		svc:             app.NewService(st, nil),
		caseExecManager: newCaseExecManager(bgCtx, bgCancel),
		releaseWatcher:  newReleaseWatcher(30 * time.Second),
	}
	rel := delivery.Release{
		ReleaseID: "REL-STALE-1",
		Version:   "v0.10.22",
		State:     delivery.ReleaseTesting,
		Zone:      zone.Secure,
		Deployment: delivery.DeploymentPlan{
			CandidateSHA: "abc1234",
		},
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "ci", StageID: "nerv-staging", Workflow: "ci.yml", Status: delivery.MilestonePending},
		},
	}
	key := releaseExternalCacheKey(zone.Secure, rel.ReleaseID)
	fp := releaseExternalFingerprint(rel, false)
	origCI := &delivery.ReleaseCIReport{
		CandidateSHA: "abc1234",
		Checks: []delivery.CIWorkflowCheck{
			{Workflow: "ci.yml", Status: "in_progress"},
		},
	}
	origPR := &delivery.ReleasePRReport{OpenCount: 1}
	srv.releaseExtCache.entries[key] = releaseExternalSnapshot{
		Fingerprint: fp,
		FetchedAt:   time.Now().UTC(),
		CIReport:    origCI,
		PRReport:    origPR,
	}

	// 1. Invalidating by releaseID must mark FetchedAt stale without deleting the snapshot.
	srv.invalidateReleaseExternalCache(rel.ReleaseID)
	snaps, refreshing := srv.resolveReleaseExternalSnapshots(
		context.Background(),
		zone.Secure,
		[]releaseExternalTarget{{Release: rel}},
		nil,
		true,  // asyncMode
		false, // forceRefresh
	)
	if !refreshing {
		t.Fatal("expected async refresh to be triggered after invalidation")
	}
	got, ok := snaps[rel.ReleaseID]
	if !ok || got.CIReport == nil || got.PRReport == nil {
		t.Fatalf("expected stale snapshot (non-nil CIReport & PRReport) during async refresh, got (%+v, %v)", got, ok)
	}
	if len(got.CIReport.Checks) != 1 || got.CIReport.Checks[0].Status != "in_progress" {
		t.Fatalf("unexpected stale CIReport: %+v", got.CIReport)
	}

	// 2. updateReleaseExternalCIReport updates CIReport in-place while keeping PRReport intact.
	nextCI := &delivery.ReleaseCIReport{
		CandidateSHA: "abc1234",
		Checks: []delivery.CIWorkflowCheck{
			{Workflow: "ci.yml", Status: "passed"},
		},
	}
	srv.updateReleaseExternalCIReport(rel.ReleaseID, nextCI)
	snaps2, refreshing2 := srv.resolveReleaseExternalSnapshots(
		context.Background(),
		zone.Secure,
		[]releaseExternalTarget{{Release: rel}},
		nil,
		true,
		false,
	)
	if !refreshing2 {
		t.Fatal("expected async refresh to remain triggered after in-place CIReport update")
	}
	got2 := snaps2[rel.ReleaseID]
	if got2.CIReport == nil || len(got2.CIReport.Checks) != 1 || got2.CIReport.Checks[0].Status != "passed" {
		t.Fatalf("expected updated CIReport(passed) immediately, got %+v", got2.CIReport)
	}
	if got2.PRReport == nil || got2.PRReport.OpenCount != 1 {
		t.Fatalf("expected existing PRReport preserved on CIReport update, got %+v", got2.PRReport)
	}

	// 3. Global invalidation (empty releaseID) also preserves stale snapshots instead of clearing map.
	srv.invalidateReleaseExternalCache("")
	snaps3, _ := srv.resolveReleaseExternalSnapshots(
		context.Background(),
		zone.Secure,
		[]releaseExternalTarget{{Release: rel}},
		nil,
		true,
		false,
	)
	if snaps3[rel.ReleaseID].CIReport == nil {
		t.Fatal("expected global invalidation to preserve stale snapshot for async callers")
	}
}
