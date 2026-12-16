package app

import (
	"context"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestProposeCaseForIssues_RestrictsSuggestedSeatToWorkspaceSeats(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, declass.New()).WithRepos(map[string]string{"nerv": t.TempDir()})
	svc.WithWorkspaces(map[string]workspace.Workspace{
		"nerv": {
			ID:           "nerv",
			Name:         "NERV",
			Repositories: []string{"nerv"},
			Seats:        []string{"agy"},
			Connectors:   []string{"github-nerv"},
		},
	})

	prof := zone.EndpointProfile{Name: "corp-sec", Zone: zone.Secure, BaseURL: "http://127.0.0.1:11434/v1", ApprovedForSecure: true}
	svc.WithEndpoints([]zone.EndpointProfile{prof})
	// Provision a non-workspace seat whose SeatID matches repoHint ("nerv") AND the actual workspace seat ("agy").
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID:          "nerv",
		ArchetypeID:     archetype.BackendDev,
		Delegate:        "codex",
		Zone:            zone.Secure,
		RepoID:          "nerv",
		EndpointProfile:   prof.Name,
		AllowedNamespaces: []string{"services/nerv/**"},
	}, prof); err != nil {
		t.Fatalf("ProvisionSeat nerv: %v", err)
	}
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID:          "agy",
		ArchetypeID:     archetype.BackendDev,
		Delegate:        "agy",
		Zone:            zone.Secure,
		RepoID:          "nerv",
		EndpointProfile:   prof.Name,
		AllowedNamespaces: []string{"services/nerv/**"},
	}, prof); err != nil {
		t.Fatalf("ProvisionSeat agy: %v", err)
	}

	if _, err := svc.IngestExternalItems(ctx, "github-nerv", zone.Secure, []port.ExternalIssueEnvelope{
		{
			ExternalRef: "github:sayaya1090/nerv#101",
			Title:       "secure 샌드박스: --perms를 무조건 사용해 bubblewrap < 0.5.0에서 실패",
			State:       "open",
			Kind:        "bug",
			Severity:    "medium",
		},
	}, nil); err != nil {
		t.Fatalf("IngestExternalItems: %v", err)
	}
	allIssues, err := svc.ListIssues(ctx, zone.Secure)
	if err != nil {
		t.Fatalf("ListIssues: %v", err)
	}
	var issID string
	for id, iss := range allIssues {
		if iss.ExternalRef == "github:sayaya1090/nerv#101" {
			issID = id
			break
		}
	}
	if issID == "" {
		t.Fatal("ingested issue not found")
	}

	c, dec, err := svc.ProposeCaseForIssues(ctx, []string{issID})
	if err != nil {
		t.Fatalf("ProposeCaseForIssues: %v", err)
	}
	if c.WorkspaceID != "nerv" {
		t.Fatalf("expected workspace_id=nerv, got %q", c.WorkspaceID)
	}
	if c.AssignedSeat != "agy" {
		t.Fatalf("expected assigned_seat=agy (workspace seat), got %q", c.AssignedSeat)
	}
	if dec.CaseProposal == nil || dec.CaseProposal.SuggestedSeat != "agy" {
		t.Fatalf("expected suggested_seat=agy, got %+v", dec.CaseProposal)
	}
	wsSeats, err := svc.caseSeats(ctx, c)
	if err != nil {
		t.Fatalf("caseSeats: %v", err)
	}
	if _, ok := wsSeats[c.AssignedSeat]; !ok {
		t.Fatalf("assigned seat %q not present in caseSeats %+v", c.AssignedSeat, wsSeats)
	}
}

func TestAdmitCase_FallsBackToWorkspaceSeatWhenProposalSeatRemoved(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, declass.New()).WithRepos(map[string]string{"nerv": t.TempDir()})
	svc.WithWorkspaces(map[string]workspace.Workspace{
		"nerv": {
			ID:           "nerv",
			Name:         "NERV",
			Repositories: []string{"nerv"},
			Seats:        []string{"nerv", "agy"},
			Connectors:   []string{"github-nerv"},
		},
	})

	prof := zone.EndpointProfile{Name: "corp-sec", Zone: zone.Secure, BaseURL: "http://127.0.0.1:11434/v1", ApprovedForSecure: true}
	svc.WithEndpoints([]zone.EndpointProfile{prof})
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID:          "nerv",
		ArchetypeID:     archetype.BackendDev,
		Delegate:        "codex",
		Zone:            zone.Secure,
		RepoID:          "nerv",
		EndpointProfile:   prof.Name,
		AllowedNamespaces: []string{"services/nerv/**"},
	}, prof); err != nil {
		t.Fatalf("ProvisionSeat nerv: %v", err)
	}
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID:          "agy",
		ArchetypeID:     archetype.BackendDev,
		Delegate:        "agy",
		Zone:            zone.Secure,
		RepoID:          "nerv",
		EndpointProfile:   prof.Name,
		AllowedNamespaces: []string{"services/nerv/**"},
	}, prof); err != nil {
		t.Fatalf("ProvisionSeat agy: %v", err)
	}

	if _, err := svc.IngestExternalItems(ctx, "github-nerv", zone.Secure, []port.ExternalIssueEnvelope{
		{
			ExternalRef: "github:sayaya1090/nerv#102",
			Title:       "bwrap fallback check",
			State:       "open",
			Kind:        "bug",
			Severity:    "medium",
		},
	}, nil); err != nil {
		t.Fatalf("IngestExternalItems: %v", err)
	}
	allIssues, err := svc.ListIssues(ctx, zone.Secure)
	if err != nil {
		t.Fatalf("ListIssues: %v", err)
	}
	var issID string
	for id, iss := range allIssues {
		if iss.ExternalRef == "github:sayaya1090/nerv#102" {
			issID = id
			break
		}
	}
	if issID == "" {
		t.Fatal("ingested issue not found")
	}

	c, dec, err := svc.ProposeCaseForIssues(ctx, []string{issID})
	if err != nil {
		t.Fatalf("ProposeCaseForIssues: %v", err)
	}

	// Remove the originally proposed seat from workspace before admit_case is resolved.
	otherSeat := "agy"
	if c.AssignedSeat == "agy" {
		otherSeat = "nerv"
	}
	svc.WithWorkspaces(map[string]workspace.Workspace{
		"nerv": {
			ID:           "nerv",
			Name:         "NERV",
			Repositories: []string{"nerv"},
			Seats:        []string{otherSeat},
			Connectors:   []string{"github-nerv"},
		},
	})

	if err := svc.ResolveDecision(ctx, c.ID, dec.DecisionID, "admit_case"); err != nil {
		t.Fatalf("ResolveDecision(admit_case): %v", err)
	}
	reloaded, err := svc.LoadCase(ctx, c.ID)
	if err != nil {
		t.Fatalf("LoadCase: %v", err)
	}
	if reloaded.AssignedSeat != otherSeat {
		t.Fatalf("expected admit_case to fall back to remaining workspace seat %q, got %q", otherSeat, reloaded.AssignedSeat)
	}
}
