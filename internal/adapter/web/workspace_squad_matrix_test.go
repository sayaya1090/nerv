package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestWorkspaceSquadMatrixExcludesNonWorkspaceSeats(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(store, nil).WithDeploymentTier("hybrid-zones")
	ep := zone.EndpointProfile{Name: "local-dev", Zone: zone.Secure, BaseURL: "http://127.0.0.1:11434/v1", ApprovedForSecure: true}
	svc = svc.WithEndpoints([]zone.EndpointProfile{ep})
	for _, st := range []archetype.Seat{
		{SeatID: "seat-alpha", ArchetypeID: archetype.BackendDev, Delegate: "agy", Zone: zone.Secure, EndpointProfile: ep.Name, AllowedNamespaces: []string{"services/**"}},
		{SeatID: "seat-beta", ArchetypeID: archetype.BackendDev, Delegate: "claude", Zone: zone.Secure, EndpointProfile: ep.Name, AllowedNamespaces: []string{"services/**"}},
	} {
		if err := svc.ProvisionSeat(ctx, st, ep); err != nil {
			t.Fatalf("ProvisionSeat(%s): %v", st.SeatID, err)
		}
	}
	if err := svc.ApplyRuntimeConfig(app.RuntimeConfigBundle{
		Workspaces: map[string]workspace.Workspace{
			"alpha": {ID: "alpha", Name: "Alpha", Seats: []string{"seat-alpha"}},
			"beta":  {ID: "beta", Name: "Beta", Seats: []string{"seat-beta"}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{
		AutoGenerateID: true, Goal: "Alpha work", AssignedSeat: "seat-alpha",
		WorkspaceID: "alpha", Zone: zone.Secure, MaxMinutes: 30, MaxCostUSD: 5.0,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{
		AutoGenerateID: true, Goal: "Beta work", AssignedSeat: "seat-beta",
		WorkspaceID: "beta", Zone: zone.Secure, MaxMinutes: 30, MaxCostUSD: 5.0,
	}); err != nil {
		t.Fatal(err)
	}

	s, err := NewServer(svc, store, Config{SessionToken: "mgr-tok", OpenToken: "open-tok"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	fetchTeamIDs := func(wsHeader string) []string {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8570/api/cases?zone=secure&view=full", nil)
		r.Header.Set("X-Nerv-Token", "mgr-tok")
		if wsHeader != "" {
			r.Header.Set("X-Nerv-Workspace", wsHeader)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("GET /api/cases (ws=%q) returned %d: %s", wsHeader, w.Code, w.Body.String())
		}
		var payload struct {
			SquadMatrix struct {
				Teams []struct {
					SeatID string `json:"seat_id"`
				} `json:"teams"`
			} `json:"squad_matrix"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		ids := make([]string, 0, len(payload.SquadMatrix.Teams))
		for _, tm := range payload.SquadMatrix.Teams {
			ids = append(ids, tm.SeatID)
		}
		return ids
	}

	// 1. Workspace "alpha" should ONLY include seat-alpha, excluding seat-beta.
	alphaTeams := fetchTeamIDs("alpha")
	if !slices.Equal(alphaTeams, []string{"seat-alpha"}) {
		t.Fatalf("workspace alpha squad_matrix.teams = %v, want [seat-alpha]", alphaTeams)
	}

	// 2. Workspace "beta" should ONLY include seat-beta, excluding seat-alpha.
	betaTeams := fetchTeamIDs("beta")
	if !slices.Equal(betaTeams, []string{"seat-beta"}) {
		t.Fatalf("workspace beta squad_matrix.teams = %v, want [seat-beta]", betaTeams)
	}

	// 3. Node-wide (no workspace header) should include both seats.
	allTeams := fetchTeamIDs("")
	if !slices.Equal(allTeams, []string{"seat-alpha", "seat-beta"}) {
		t.Fatalf("node-wide squad_matrix.teams = %v, want [seat-alpha seat-beta]", allTeams)
	}
}
