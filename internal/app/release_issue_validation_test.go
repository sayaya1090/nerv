package app

import (
	"context"
	"errors"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

type releaseIssueRaceStore struct {
	*jsonl.Store
	beforeWrite func()
}

func (s *releaseIssueRaceStore) AppendGlobalIfSeq(ctx context.Context, z zone.Zone, seq int64, events ...ledger.Event) ([]int64, error) {
	if s.beforeWrite != nil && len(events) > 0 && events[0].Type == ledger.ReleasePlanned {
		change := s.beforeWrite
		s.beforeWrite = nil
		change()
	}
	return s.Store.AppendGlobalIfSeq(ctx, z, seq, events...)
}

func TestReleaseIssueSnapshotRetry(t *testing.T) {
	ctx := t.Context()
	base, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store := &releaseIssueRaceStore{Store: base}
	svc := NewService(store, nil)
	svc.WithWorkspaces(map[string]workspace.Workspace{"alpha": {ID: "alpha"}})
	c, err := svc.OpenCaseWithOptions(ctx, OpenCaseOptions{WorkspaceID: "alpha", AutoGenerateID: true, Goal: "issue link", Zone: zone.Secure, MaxMinutes: 10, MaxCostUSD: 1})
	if err != nil {
		t.Fatal(err)
	}
	iss := delivery.Issue{IssueID: "ISS-1", Title: "example", Severity: delivery.SeverityHigh, Zone: zone.Secure, WorkspaceID: "alpha", ActiveCaseID: c.ID}
	if err := svc.OpenIssue(ctx, iss); err != nil {
		t.Fatal(err)
	}
	rel := delivery.Release{WorkspaceID: "alpha", Zone: zone.Secure, ReleaseID: "REL-race", Version: "1", IncludedIssue: []string{iss.IssueID}, TestSchedule: []delivery.TestMilestone{{MilestoneID: "check", Status: delivery.MilestonePending}}, Deployment: delivery.DeploymentPlan{RollbackRef: "base", Environment: delivery.EnvStaging}}
	unlink := func() {
		copy := iss
		copy.ActiveCaseID = ""
		if err := svc.UpdateIssue(ctx, copy); err != nil {
			t.Fatal(err)
		}
	}
	assertBlocked := func(err error) {
		t.Helper()
		var e *UnlinkedReleaseIssues
		if !errors.As(err, &e) || len(e.IDs) != 1 || e.IDs[0] != iss.IssueID {
			t.Fatalf("expected unlinked issue on retry, got %v", err)
		}
	}
	store.beforeWrite = unlink
	_, err = svc.PlanRelease(ctx, rel)
	assertBlocked(err)
	if err := svc.UpdateIssue(ctx, iss); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PlanRelease(ctx, rel); err != nil {
		t.Fatal(err)
	}
	store.beforeWrite = unlink
	_, err = svc.UpdateReleasePlan(ctx, rel.ReleaseID, ReleasePlanPatch{HasIssues: true, IncludedIssues: rel.IncludedIssue})
	assertBlocked(err)
}

func TestReleaseIssueReadFailure(t *testing.T) {
	base, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store := &faultyIssueLedgerStore{LedgerStore: base}
	store.failReadGlobal.Store(true)
	svc := NewService(store, nil)
	if err := svc.CheckReleaseIssues(t.Context(), "", zone.Secure, []string{"ISS-1"}); err != ErrReleaseIssueUnavailable {
		t.Fatal(err)
	}
	rel := delivery.Release{Zone: zone.Secure, ReleaseID: "REL-lookup", Version: "1", IncludedIssue: []string{"ISS-1"}, TestSchedule: []delivery.TestMilestone{{MilestoneID: "check", Status: delivery.MilestonePending}}, Deployment: delivery.DeploymentPlan{RollbackRef: "base", Environment: delivery.EnvStaging}}
	if _, err := svc.PlanReleaseWithLinkedIssues(t.Context(), rel); err != ErrReleaseIssueUnavailable {
		t.Fatal(err)
	}
	if _, err := svc.UpdateReleasePlan(t.Context(), rel.ReleaseID, ReleasePlanPatch{HasIssues: true, IncludedIssues: rel.IncludedIssue}); err != ErrReleaseIssueUnavailable {
		t.Fatal(err)
	}
	if _, err := svc.UpdateReleasePlan(t.Context(), rel.ReleaseID, ReleasePlanPatch{RequireLinkedIssues: true}); err != ErrReleaseIssueUnavailable {
		t.Fatal(err)
	}
}
