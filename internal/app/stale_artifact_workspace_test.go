package app_test

import (
	"context"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestTriageStaleArtifacts_InheritsWorkspaceAndProducerSeat(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, declass.New())
	ep := zone.EndpointProfile{
		Name:              "sec-gw",
		Zone:              zone.Secure,
		BaseURL:           "https://llm.corp.internal/v1",
		ApprovedForSecure: true,
	}
	svc.WithEndpoints([]zone.EndpointProfile{ep}).WithRepos(map[string]string{
		"nerv": "/tmp/nerv",
		"beta": "/tmp/beta",
	}).WithWorkspaces(map[string]workspace.Workspace{
		"ws-nerv": {ID: "ws-nerv", Name: "NERV", Repositories: []string{"nerv"}, Seats: []string{"nerv-lead"}},
		"ws-beta": {ID: "ws-beta", Name: "Beta", Repositories: []string{"beta"}, Seats: []string{"beta-lead"}},
	})
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "nerv-lead", ArchetypeID: archetype.BackendDev, Zone: zone.Secure,
		Delegate: "codex", RepoID: "nerv", EndpointProfile: "sec-gw",
		AllowedNamespaces: []string{"services/nerv/**"},
	}, ep); err != nil {
		t.Fatal(err)
	}
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "beta-lead", ArchetypeID: archetype.BackendDev, Zone: zone.Secure,
		Delegate: "codex", RepoID: "beta", EndpointProfile: "sec-gw",
		AllowedNamespaces: []string{"services/beta/**"},
	}, ep); err != nil {
		t.Fatal(err)
	}

	// Open a source case owned by ws-beta for fallback #2 (SourceCaseID -> WorkspaceID).
	srcCase, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{
		ID: "CASE-SRC-BETA", Goal: "원본 베타 케이스", WorkspaceID: "ws-beta", Zone: zone.Secure, MaxMinutes: 30, MaxCostUSD: 2.0,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Direct rec.WorkspaceID -> ws-nerv
	if err := st.Publish(ctx, port.ArtifactRecord{
		ArtifactURI: "docs/direct-ws", Version: 1, SHA256: "aaa", Title: "Direct WS", Kind: "guide",
		OriginZone: zone.Secure, WorkspaceID: "ws-nerv", ProducerSeat: "nerv-lead", Stale: true,
	}); err != nil {
		t.Fatal(err)
	}
	// 2. Empty rec.WorkspaceID, falls back via rec.SourceCaseID -> ws-beta
	if err := st.Publish(ctx, port.ArtifactRecord{
		ArtifactURI: "docs/case-fallback", Version: 1, SHA256: "bbb", Title: "Case Fallback", Kind: "guide",
		OriginZone: zone.Secure, SourceCaseID: srcCase.ID, Stale: true,
	}); err != nil {
		t.Fatal(err)
	}
	// 3. Empty rec.WorkspaceID and SourceCaseID, falls back via rec.ProducerSeat -> ws-nerv
	if err := st.Publish(ctx, port.ArtifactRecord{
		ArtifactURI: "docs/seat-fallback", Version: 1, SHA256: "ccc", Title: "Seat Fallback", Kind: "guide",
		OriginZone: zone.Secure, ProducerSeat: "nerv-lead", Stale: true,
	}); err != nil {
		t.Fatal(err)
	}

	issues, err := svc.TriageStaleArtifacts(ctx, false)
	if err != nil {
		t.Fatalf("TriageStaleArtifacts: %v", err)
	}
	if len(issues) != 3 {
		t.Fatalf("expected 3 stale issues, got %d", len(issues))
	}

	wantWSBySuffix := map[string]string{
		"docs/direct-ws@v1":     "ws-nerv",
		"docs/case-fallback@v1": "ws-beta",
		"docs/seat-fallback@v1": "ws-nerv",
	}
	for _, iss := range issues {
		var wantWS string
		for suffix, ws := range wantWSBySuffix {
			if len(iss.Title) >= len(suffix) && iss.Title[len(iss.Title)-len(suffix):] == suffix {
				wantWS = ws
				break
			}
		}
		if wantWS == "" {
			t.Fatalf("unexpected stale issue title: %q", iss.Title)
		}
		if gotWS := svc.ResolveIssueWorkspaceID(iss); gotWS != wantWS {
			t.Fatalf("issue %s (%s): ResolveIssueWorkspaceID = %q, want %q", iss.IssueID, iss.Title, gotWS, wantWS)
		}
		propCase, _, err := svc.ProposeCaseForIssues(ctx, []string{iss.IssueID})
		if err != nil {
			t.Fatalf("ProposeCaseForIssues(%s): %v", iss.IssueID, err)
		}
		if propCase.WorkspaceID != wantWS {
			t.Fatalf("proposed case %s for %s: WorkspaceID = %q, want %q", propCase.ID, iss.Title, propCase.WorkspaceID, wantWS)
		}
	}
}
