package app

import (
	"context"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type wsAssignStubDelegate struct{}

func (wsAssignStubDelegate) Name() string        { return "claude" }
func (wsAssignStubDelegate) ModelFamily() string { return "claude" }
func (wsAssignStubDelegate) TemplateCapabilities() []archetype.Capability {
	return []archetype.Capability{archetype.CapRepoRead, archetype.CapCellWrite}
}
func (wsAssignStubDelegate) Probe(context.Context) (port.ProbeResult, error) {
	return port.ProbeResult{Delegate: "claude", Healthy: true}, nil
}
func (wsAssignStubDelegate) Consult(context.Context, port.ConsultRequest) (port.RunOutput, error) {
	return port.RunOutput{}, nil
}
func (wsAssignStubDelegate) Execute(context.Context, port.ExecuteRequest) (port.RunOutput, error) {
	return port.RunOutput{}, nil
}
func (wsAssignStubDelegate) Verify(context.Context, port.VerifyRequest) (port.RunOutput, error) {
	return port.RunOutput{}, nil
}
func (wsAssignStubDelegate) Interrupt(context.Context, string) error { return nil }

func TestAssignCaseWorkspace_LifecycleAndReleaseInclusion(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	svc := NewService(store, nil).
		WithExecutionEngine(nil, nil, map[string]port.DelegateAdapter{"claude": wsAssignStubDelegate{}}).
		WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true })
	ep := zone.EndpointProfile{Name: "ep-test", BaseURL: "https://api.example.com", Zone: zone.Secure, ApprovedForSecure: true, Harnesses: []string{"claude"}, Capabilities: []string{"file_edit", "shell_exec", "test_run", "git_ops"}}
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID:            "seat-a",
		ArchetypeID:       archetype.CodeReadWrite,
		Zone:              zone.Secure,
		Delegate:          "claude",
		EndpointProfile:   ep.Name,
		AllowedNamespaces: []string{"nerv"},
	}, ep); err != nil {
		t.Fatalf("ProvisionSeat seat-a: %v", err)
	}
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID:            "seat-b",
		ArchetypeID:       archetype.CodeReadWrite,
		Zone:              zone.Secure,
		Delegate:          "claude",
		EndpointProfile:   ep.Name,
		AllowedNamespaces: []string{"nerv"},
	}, ep); err != nil {
		t.Fatalf("ProvisionSeat seat-b: %v", err)
	}
	if err := svc.ApplyRuntimeConfig(RuntimeConfigBundle{
		Workspaces: map[string]workspace.Workspace{
			"nerv": {
				ID:    "nerv",
				Name:  "NERV",
				Seats: []string{"seat-a"},
			},
			"other": {
				ID:    "other",
				Name:  "Other",
				Seats: []string{"seat-b"},
			},
		},
		Projects: map[string]delivery.Project{
			"nerv-prod": {
				BackMergeSettings: delivery.BackMergeSettings{BackMergeMode: "disabled", PRUsage: "allowed"}, ProjectID: "nerv-prod",
				Name:        "nerv-prod",
				WorkspaceID: "nerv",
				Zone:        zone.Secure,
			},
		},
	}); err != nil {
		t.Fatalf("ApplyRuntimeConfig: %v", err)
	}

	c, err := svc.OpenCaseWithOptions(ctx, OpenCaseOptions{
		ID:              "CASE-1",
		Goal:            "Unassigned workspace case",
		Zone:            zone.Secure,
		AssignedSeat:    "seat-a",
		AssignedSession: "legacy-session-1",
		MaxMinutes:      30,
		MaxCostUSD:      5.0,
	})
	if err != nil {
		t.Fatalf("OpenCaseWithOptions: %v", err)
	}
	if c.WorkspaceID != "" {
		t.Fatalf("expected empty initial workspace_id, got %q", c.WorkspaceID)
	}

	// Before assignment, planning a release in workspace "nerv" must reject the unassigned case.
	if _, err := svc.PlanRelease(ctx, delivery.Release{
		ReleaseID:     "REL-1",
		ProjectID:     "nerv-prod",
		WorkspaceID:   "nerv",
		Zone:          zone.Secure,
		Version:       "v0.1.0",
		IncludedCases: []string{"CASE-1"},
		TestSchedule:  []delivery.TestMilestone{{MilestoneID: "ms-1", Title: "Smoke"}},
		Deployment:    delivery.DeploymentPlan{Environment: "staging", Strategy: "rolling", RollbackRef: "v0.0.9"},
	}); err == nil || !strings.Contains(err.Error(), "outside workspace") {
		t.Fatalf("expected release planning to reject unassigned case, got %v", err)
	}

	// Reject unknown workspace.
	if _, err := svc.AssignCaseWorkspace(ctx, "CASE-1", "missing-ws"); err == nil {
		t.Fatal("expected error for unknown workspace")
	}

	// Reject incompatible seat outside target workspace.
	if _, err := svc.AssignCaseWorkspace(ctx, "CASE-1", "other"); err == nil || !strings.Contains(err.Error(), "outside workspace") {
		t.Fatalf("expected seat outside workspace error, got %v", err)
	}

	// Assign to compatible workspace "nerv".
	assigned, err := svc.AssignCaseWorkspace(ctx, "CASE-1", "nerv")
	if err != nil {
		t.Fatalf("AssignCaseWorkspace(nerv): %v", err)
	}
	wantSess := workspace.SeatSessionID("nerv", "seat-a")
	if assigned.WorkspaceID != "nerv" {
		t.Fatalf("expected WorkspaceID=nerv, got %q", assigned.WorkspaceID)
	}
	if assigned.AssignedSession != wantSess {
		t.Fatalf("expected AssignedSession=%q, got %q", wantSess, assigned.AssignedSession)
	}

	// Replay from ledger must restore WorkspaceID and normalized AssignedSession.
	replayed, err := svc.LoadCase(ctx, "CASE-1")
	if err != nil {
		t.Fatalf("LoadCase replay: %v", err)
	}
	if replayed.WorkspaceID != "nerv" || replayed.AssignedSession != wantSess {
		t.Fatalf("replay mismatch: ws=%q sess=%q (want nerv, %q)", replayed.WorkspaceID, replayed.AssignedSession, wantSess)
	}

	// Idempotent repeat assignment to same workspace succeeds.
	if _, err := svc.AssignCaseWorkspace(ctx, "CASE-1", "nerv"); err != nil {
		t.Fatalf("idempotent AssignCaseWorkspace: %v", err)
	}

	// Overwriting an existing different workspace is blocked.
	if _, err := svc.AssignCaseWorkspace(ctx, "CASE-1", "other"); err == nil || !strings.Contains(err.Error(), "already assigned") {
		t.Fatalf("expected overwrite rejection, got %v", err)
	}

	// After assignment, planning a release in workspace "nerv" with CASE-1 succeeds.
	relID, err := svc.PlanRelease(ctx, delivery.Release{
		ReleaseID:     "REL-1",
		ProjectID:     "nerv-prod",
		WorkspaceID:   "nerv",
		Zone:          zone.Secure,
		Version:       "v0.1.0",
		IncludedCases: []string{"CASE-1"},
		TestSchedule:  []delivery.TestMilestone{{MilestoneID: "ms-1", Title: "Smoke"}},
		Deployment:    delivery.DeploymentPlan{Environment: "staging", Strategy: "rolling", RollbackRef: "v0.0.9"},
	})
	if err != nil {
		t.Fatalf("PlanRelease after workspace assignment: %v", err)
	}
	if !strings.Contains(relID, "REL-1") {
		t.Fatalf("unexpected release URI: %q", relID)
	}
	rels, err := svc.ListReleases(ctx, zone.Secure)
	if err != nil {
		t.Fatalf("ListReleases: %v", err)
	}
	if rel, ok := rels["REL-1"]; !ok || len(rel.IncludedCases) != 1 || rel.IncludedCases[0] != "CASE-1" {
		t.Fatalf("unexpected planned release: %+v", rel)
	}
}
