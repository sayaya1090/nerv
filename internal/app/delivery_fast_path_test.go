package app

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type countingCaseReadStore struct {
	port.LedgerStore
	readCaseCount atomic.Int64
}

func (c *countingCaseReadStore) ReadCase(ctx context.Context, caseID string, fromSeq int64) ([]ledger.Event, error) {
	c.readCaseCount.Add(1)
	return c.LedgerStore.ReadCase(ctx, caseID, fromSeq)
}

func TestReleaseMilestoneAndDeployApprovalAvoidFullCaseScan(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	rawStore, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	st := &countingCaseReadStore{LedgerStore: rawStore}
	svc := NewService(st, nil).WithDeploymentTier("hybrid-zones")

	// Seed 20 unrelated cases so any full-case scan would cause >=20 ReadCase calls.
	for i := 1; i <= 20; i++ {
		if _, err := svc.OpenCase(ctx, fmt.Sprintf("CASE-BG-%02d", i), "bg", zone.Secure, 15, 1); err != nil {
			t.Fatal(err)
		}
	}
	targetCase, err := svc.OpenCase(ctx, "CASE-REL-1", "release approval case", zone.Secure, 15, 1)
	if err != nil {
		t.Fatal(err)
	}

	rel := delivery.Release{
		ReleaseID:    "REL-FAST-1",
		Version:      "v1.0.0",
		Title:        "Fast Path Test",
		Zone:         zone.Secure,
		FreezeDate:   "2026-12-10",
		ReleaseDate:  "2026-12-10",
		TestSchedule: []delivery.TestMilestone{{MilestoneID: "qa-1", Title: "QA 1", Status: delivery.MilestonePending}},
		Deployment: delivery.DeploymentPlan{
			Environment:  delivery.EnvProduction,
			Strategy:     delivery.StrategyRolling,
			CandidateSHA: "1111111111111111111111111111111111111111",
			RollbackRef:  "v0.9.0",
		},
	}
	if _, err := svc.PlanRelease(ctx, rel); err != nil {
		t.Fatal(err)
	}

	// 1. UpdateReleaseMilestone (running / passed) must NOT scan any case files.
	st.readCaseCount.Store(0)
	if _, _, err := svc.UpdateReleaseMilestone(ctx, "REL-FAST-1", "qa-1", delivery.MilestoneRunning, "", "", "mgr"); err != nil {
		t.Fatalf("UpdateReleaseMilestone running: %v", err)
	}
	if _, _, err := svc.UpdateReleaseMilestone(ctx, "REL-FAST-1", "qa-1", delivery.MilestonePassed, "", "", "mgr"); err != nil {
		t.Fatalf("UpdateReleaseMilestone passed: %v", err)
	}
	if got := st.readCaseCount.Load(); got != 0 {
		t.Fatalf("expected 0 ReadCase calls during non-waived milestone updates, got %d", got)
	}

	// 2. UpdateReleaseMilestoneMeta (checklist/comment) must NOT scan any case files.
	st.readCaseCount.Store(0)
	if _, err := svc.UpdateReleaseMilestoneMeta(ctx, "REL-FAST-1", "qa-1", MilestoneMetaPatch{AddComment: "looks good"}, "mgr"); err != nil {
		t.Fatalf("UpdateReleaseMilestoneMeta: %v", err)
	}
	if got := st.readCaseCount.Load(); got != 0 {
		t.Fatalf("expected 0 ReadCase calls during milestone meta update, got %d", got)
	}

	// 3. NextDeployDecisionIDForCase + RequestDeployApprovalWithCandidate must only touch targetCase (<< 20).
	st.readCaseCount.Store(0)
	decID, err := svc.NextDeployDecisionIDForCase(ctx, "REL-FAST-1", targetCase.ID)
	if err != nil {
		t.Fatalf("NextDeployDecisionIDForCase: %v", err)
	}
	if decID != "dec_deploy_REL-FAST-1" {
		t.Fatalf("unexpected decID %q", decID)
	}
	if err := svc.RequestDeployApprovalWithCandidate(ctx, targetCase.ID, decID, "REL-FAST-1", ""); err != nil {
		t.Fatalf("RequestDeployApprovalWithCandidate: %v", err)
	}
	if got := st.readCaseCount.Load(); got > 4 {
		t.Fatalf("expected targeted ReadCase calls (<=4) during deploy approval request, got %d (full-case scan regressed)", got)
	}
}
