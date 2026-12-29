package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/gitrepo"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestInvestigateCaseWaitsForBusySeatFolderLock(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(store, nil).WithRepositoryPorts(gitrepo.Local())
	svc.stateRoot = t.TempDir()

	folder := t.TempDir()
	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, ApprovedForSecure: true}
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID:            "env-doctor",
		ArchetypeID:       archetype.BackendDev,
		Zone:              zone.Secure,
		EndpointProfile:   "local",
		Delegate:          "spy",
		Folder:            folder,
		AllowedNamespaces: []string{"services/**"},
	}, ep); err != nil {
		t.Fatal(err)
	}
	spy := &spyConsultDelegate{}
	svc.WithExecutionEngine(&spyCellProvider{dir: t.TempDir()}, nil, map[string]port.DelegateAdapter{"spy": spy})

	c, err := svc.OpenCaseWithOptions(ctx, OpenCaseOptions{
		AutoGenerateID: true,
		Zone:           zone.Secure,
		Goal:           "folder busy wait verify",
		AssignedSeat:   "env-doctor",
		MaxMinutes:     10,
		MaxCostUSD:     1,
	})
	if err != nil {
		t.Fatal(err)
	}

	seats, err := svc.ListSeats(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	resolvedFolder := seats["env-doctor"].Folder

	// Simulate an active Agent Dock turn holding the seat's folder lock.
	lock := svc.consultSessionLock("folder:" + resolvedFolder)
	lock.Lock()
	released := make(chan struct{})
	go func() {
		time.Sleep(150 * time.Millisecond)
		lock.Unlock()
		close(released)
	}()

	res, err := svc.InvestigateCase(ctx, InvestigateRequest{
		CaseID:   c.ID,
		SeatID:   "env-doctor",
		Question: "check staging environment",
	})
	<-released
	if err != nil {
		t.Fatalf("expected InvestigateCase to wait for busy seat lock and succeed, got %v", err)
	}
	if spy.consultCalled == 0 || strings.TrimSpace(res.Findings) == "" {
		t.Fatalf("expected consult to run after lock release, res=%+v consultCalled=%d", res, spy.consultCalled)
	}

	// Verify context cancellation stops waiting promptly when lock remains held.
	lock.Lock()
	defer lock.Unlock()
	shortCtx, cancel := context.WithTimeout(ctx, 180*time.Millisecond)
	defer cancel()
	if _, err := svc.InvestigateCase(shortCtx, InvestigateRequest{
		CaseID:   c.ID,
		SeatID:   "env-doctor",
		Question: "should cancel while waiting",
	}); err == nil {
		t.Fatal("expected canceled context to abort busy wait")
	}
}

func TestRunReleaseAgentVerificationMilestoneIsolatesSessionAndPrompt(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(store, nil)
	svc.stateRoot = t.TempDir()
	svc.WithWorkspaces(map[string]workspace.Workspace{
		"ws-win": {ID: "ws-win", Name: "Windows", Seats: []string{"env-doctor"}},
	})
	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, ApprovedForSecure: true}
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID:            "env-doctor",
		ArchetypeID:       archetype.BackendDev,
		Zone:              zone.Secure,
		EndpointProfile:   "local",
		Delegate:          "spy",
		AllowedNamespaces: []string{"services/**"},
	}, ep); err != nil {
		t.Fatal(err)
	}
	rel := delivery.Release{
		ReleaseID:   "REL-WIN-1",
		WorkspaceID: "ws-win",
		Version:     "v1.0.1",
		Title:       "Windows Gate",
		Zone:        zone.Secure,
		State:       delivery.ReleaseTesting,
		Deployment: delivery.DeploymentPlan{
			Environment:  delivery.EnvStaging,
			Strategy:     delivery.StrategyRolling,
			CandidateSHA: "abc1234",
			RollbackRef:  "v1.0.0",
		},
		TestSchedule: []delivery.TestMilestone{{
			MilestoneID: "win-smoke",
			StageID:     "windows",
			Title:       "윈도우즈 스모크",
			Mode:        "agent_auto",
			PlannedDate: "2026-12-15",
			Status:      delivery.MilestonePending,
		}},
	}
	if _, err := svc.PlanRelease(ctx, rel); err != nil {
		t.Fatal(err)
	}

	_, vcID, err := svc.RunReleaseAgentVerificationMilestone(ctx, rel.ReleaseID, "win-smoke", false)
	if err != nil {
		t.Fatalf("RunReleaseAgentVerificationMilestone: %v", err)
	}
	vc, err := svc.LoadCase(ctx, vcID)
	if err != nil {
		t.Fatal(err)
	}
	if vc.AssignedSession == "" || vc.AssignedSession == "default" || !strings.HasPrefix(vc.AssignedSession, "verify-") {
		t.Fatalf("expected dedicated verification session isolated from default, got %q", vc.AssignedSession)
	}
	if !strings.Contains(vc.Details, "Plan Mode") || !strings.Contains(vc.Details, "nerv_release_update_milestone") {
		t.Fatalf("expected anti-Plan-Mode execution directive in verification prompt, got:\n%s", vc.Details)
	}
}
