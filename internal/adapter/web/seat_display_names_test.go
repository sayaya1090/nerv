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

// TestSeatDisplayNamesAllActiveSeatsInAPIs verifies that /api/inbox, /api/cases,
// and /api/releases expose display_name mappings for every active seat —
// including auto-generated seat-* IDs — without omission in both node-level
// and workspace-scoped views.
func TestSeatDisplayNamesAllActiveSeatsInAPIs(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ep := zone.EndpointProfile{
		Name:              "local-dev",
		Zone:              zone.Secure,
		BaseURL:           "http://127.0.0.1:11434/v1",
		ApprovedForSecure: true,
	}
	svc := app.NewService(st, nil).
		WithDeploymentTier("hybrid-zones").
		WithEndpoints([]zone.EndpointProfile{ep})

	const (
		autoSeatID   = "seat-kip3liy5pcwvjxomukngkt526k"
		autoSeatName = "조직분석 컴패니언"
		namedSeatID  = "core-system"
		namedName    = "코어 시스템"
		noNameSeatID = "seat-fallback-noname"
	)
	wsSeats := []string{autoSeatID, namedSeatID, noNameSeatID}
	if err := svc.ApplyRuntimeConfig(app.RuntimeConfigBundle{
		Workspaces: map[string]workspace.Workspace{
			"nerv": {ID: "nerv", Name: "NERV", Seats: wsSeats},
		},
	}); err != nil {
		t.Fatal(err)
	}
	fixtures := []archetype.Seat{
		{
			SeatID:            autoSeatID,
			DisplayName:       autoSeatName,
			Zone:              zone.Secure,
			ArchetypeID:       archetype.BackendDev,
			Delegate:          "agy",
			EndpointProfile:   ep.Name,
			AllowedNamespaces: []string{"services/**"},
		},
		{
			SeatID:            namedSeatID,
			DisplayName:       namedName,
			Zone:              zone.Secure,
			ArchetypeID:       archetype.BackendDev,
			Delegate:          "codex",
			EndpointProfile:   ep.Name,
			AllowedNamespaces: []string{"services/**"},
		},
		{
			SeatID:            noNameSeatID,
			DisplayName:       "",
			Zone:              zone.Secure,
			ArchetypeID:       archetype.BackendDev,
			Delegate:          "codex",
			EndpointProfile:   ep.Name,
			AllowedNamespaces: []string{"services/**"},
		},
	}
	for _, seat := range fixtures {
		if err := svc.ProvisionSeat(ctx, seat, ep); err != nil {
			t.Fatalf("ProvisionSeat(%s): %v", seat.SeatID, err)
		}
	}

	activeSeats, err := svc.ListSeats(ctx, zone.Secure)
	if err != nil {
		t.Fatalf("ListSeats: %v", err)
	}
	if len(activeSeats) != len(fixtures) {
		t.Fatalf("expected %d active seats, got %d", len(fixtures), len(activeSeats))
	}

	srv, err := NewServer(svc, st, Config{SessionToken: "sec-tok", OpenToken: "open-tok"})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	doGET := func(path string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8570"+path, nil)
		req.Header.Set("X-Nerv-Token", "sec-tok")
		if wsID := req.URL.Query().Get("workspace_id"); wsID != "" {
			req.Header.Set("X-Nerv-Workspace", wsID)
		}
		req.Header.Set("Origin", "http://127.0.0.1:8570")
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s returned %d: %s", path, rec.Code, rec.Body.String())
		}
		return rec
	}

	for _, scopeQuery := range []string{"zone=secure", "zone=secure&workspace_id=nerv"} {
		// 1. /api/inbox: available_seats + seat_names
		inboxRec := doGET("/api/inbox?" + scopeQuery)
		var inboxResp struct {
			AvailableSeats []string          `json:"available_seats"`
			SeatNames      map[string]string `json:"seat_names"`
		}
		if err := json.Unmarshal(inboxRec.Body.Bytes(), &inboxResp); err != nil {
			t.Fatalf("unmarshal /api/inbox?%s: %v", scopeQuery, err)
		}
		for sid, seat := range activeSeats {
			if !slices.Contains(inboxResp.AvailableSeats, sid) {
				t.Errorf("/api/inbox?%s missing active seat %q in available_seats=%v", scopeQuery, sid, inboxResp.AvailableSeats)
			}
			gotName := inboxResp.SeatNames[sid]
			if seat.DisplayName != "" && gotName != seat.DisplayName {
				t.Errorf("/api/inbox?%s seat_names[%q]=%q, want %q", scopeQuery, sid, gotName, seat.DisplayName)
			}
			if seat.DisplayName == "" && gotName != "" {
				t.Errorf("/api/inbox?%s seat_names[%q]=%q, want empty fallback", scopeQuery, sid, gotName)
			}
		}

		// 2. /api/cases: seats[].{seat_id, display_name}
		casesRec := doGET("/api/cases?" + scopeQuery)
		var casesResp struct {
			Seats []struct {
				SeatID      string `json:"seat_id"`
				DisplayName string `json:"display_name"`
			} `json:"seats"`
		}
		if err := json.Unmarshal(casesRec.Body.Bytes(), &casesResp); err != nil {
			t.Fatalf("unmarshal /api/cases?%s: %v", scopeQuery, err)
		}
		casesSeatMap := make(map[string]string, len(casesResp.Seats))
		for _, item := range casesResp.Seats {
			casesSeatMap[item.SeatID] = item.DisplayName
		}
		for sid, seat := range activeSeats {
			gotName, exists := casesSeatMap[sid]
			if !exists {
				t.Errorf("/api/cases?%s missing active seat %q in seats=%+v", scopeQuery, sid, casesResp.Seats)
				continue
			}
			if gotName != seat.DisplayName {
				t.Errorf("/api/cases?%s seats[%q].display_name=%q, want %q", scopeQuery, sid, gotName, seat.DisplayName)
			}
		}

		// 3. /api/releases: seat_ids + seat_names
		relRec := doGET("/api/releases?" + scopeQuery)
		var relResp struct {
			SeatIDs   []string          `json:"seat_ids"`
			SeatNames map[string]string `json:"seat_names"`
		}
		if err := json.Unmarshal(relRec.Body.Bytes(), &relResp); err != nil {
			t.Fatalf("unmarshal /api/releases?%s: %v", scopeQuery, err)
		}
		for sid, seat := range activeSeats {
			if !slices.Contains(relResp.SeatIDs, sid) {
				t.Errorf("/api/releases?%s missing active seat %q in seat_ids=%v", scopeQuery, sid, relResp.SeatIDs)
			}
			gotName := relResp.SeatNames[sid]
			if seat.DisplayName != "" && gotName != seat.DisplayName {
				t.Errorf("/api/releases?%s seat_names[%q]=%q, want %q", scopeQuery, sid, gotName, seat.DisplayName)
			}
			if seat.DisplayName == "" && gotName != "" {
				t.Errorf("/api/releases?%s seat_names[%q]=%q, want empty fallback", scopeQuery, sid, gotName)
			}
		}
	}
}
