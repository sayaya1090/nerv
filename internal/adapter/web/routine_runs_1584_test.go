package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestRoutineRuns1584_ZoneWorkspaceAndSeatAccessDenial(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	st, err := jsonl.New(filepath.Join(tmp, "ledger"))
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, declass.New()).
		WithExecutionEngine(nil, nil, map[string]port.DelegateAdapter{"codex": stubRoutineWebDelegate{}})
	ctx := context.Background()

	secEP := zone.EndpointProfile{Name: "sec-ep", Zone: zone.Secure, BaseURL: "https://internal.example.com", ApprovedForSecure: true, Harnesses: []string{"codex"}, Capabilities: []string{"repo_read"}}
	seatA := archetype.Seat{SeatID: "seat-a", Zone: zone.Secure, ArchetypeID: archetype.CodeReadWrite, Delegate: "codex", EndpointProfile: "sec-ep", AllowedNamespaces: []string{"*"}}
	seatB := archetype.Seat{SeatID: "seat-b", Zone: zone.Secure, ArchetypeID: archetype.CodeReadWrite, Delegate: "codex", EndpointProfile: "sec-ep", AllowedNamespaces: []string{"*"}}
	if err := svc.ProvisionSeat(ctx, seatA, secEP); err != nil {
		t.Fatal(err)
	}
	if err := svc.ProvisionSeat(ctx, seatB, secEP); err != nil {
		t.Fatal(err)
	}
	svc.WithWorkspaces(map[string]workspace.Workspace{
		"ws-a": {ID: "ws-a", Name: "WS A", Seats: []string{"seat-a"}},
		"ws-b": {ID: "ws-b", Name: "WS B", Seats: []string{"seat-b"}},
	})

	rtA, err := svc.UpsertCompanionRoutine(ctx, app.CompanionRoutine{
		ID:          "rt-ws-a",
		Title:       "WS-A Routine",
		SeatID:      "seat-a",
		WorkspaceID: "ws-a",
		Zone:        zone.Secure,
		Schedule:    "24h",
		Prompt:      "ws-a prompt",
		Enabled:     true,
	})
	if err != nil {
		t.Fatal(err)
	}
	svc.Scheduler().SetRoutineExecutor(func(context.Context, app.RoutineExecutionRequest) (app.RoutineExecutionResult, error) {
		return app.RoutineExecutionResult{Summary: "ws-a ok", FinalAnswer: "ws-a secret answer"}, nil
	})
	updatedA, err := svc.TriggerRoutineNow(ctx, rtA.ID)
	if err != nil {
		t.Fatal(err)
	}

	srv, err := NewServer(svc, st, Config{
		SessionToken: "tok-admin",
		OpenToken:    "tok-open",
		UserFile:     filepath.Join(tmp, "users.json"),
	})
	if err != nil {
		t.Fatal(err)
	}
	h := srv
	viewerA := createWorkspaceTestSession(t, srv, "viewer-a", "ws-a", "viewer")
	viewerB := createWorkspaceTestSession(t, srv, "viewer-b", "ws-b", "viewer")

	// 1. Authorized workspace ws-a viewer can read ws-a run detail
	reqOK := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/routines/runs/"+updatedA.LastRunID+"?zone=secure", nil)
	reqOK.Header.Set("X-Nerv-Workspace", "ws-a")
	reqOK.AddCookie(viewerA)
	recOK := httptest.NewRecorder()
	h.ServeHTTP(recOK, reqOK)
	if recOK.Code != http.StatusOK {
		t.Fatalf("ws-a authorized detail expected 200, got %d body=%s", recOK.Code, recOK.Body.String())
	}

	// 2. Cross-workspace denial: ws-b viewer MUST NOT read ws-a's run detail (404) or list it
	reqCrossWS := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/routines/runs/"+updatedA.LastRunID+"?zone=secure", nil)
	reqCrossWS.Header.Set("X-Nerv-Workspace", "ws-b")
	reqCrossWS.AddCookie(viewerB)
	recCrossWS := httptest.NewRecorder()
	h.ServeHTTP(recCrossWS, reqCrossWS)
	if recCrossWS.Code != http.StatusNotFound {
		t.Fatalf("ws-b cross-workspace detail expected 404, got %d body=%s", recCrossWS.Code, recCrossWS.Body.String())
	}

	reqCrossList := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/routines/runs?zone=secure&workspace_id=ws-a&routine_id=rt-ws-a", nil)
	reqCrossList.Header.Set("X-Nerv-Workspace", "ws-b")
	reqCrossList.AddCookie(viewerB)
	recCrossList := httptest.NewRecorder()
	h.ServeHTTP(recCrossList, reqCrossList)
	if recCrossList.Code != http.StatusOK {
		t.Fatalf("ws-b list status=%d body=%s", recCrossList.Code, recCrossList.Body.String())
	}
	var listBody struct {
		Runs []json.RawMessage `json:"runs"`
	}
	_ = json.Unmarshal(recCrossList.Body.Bytes(), &listBody)
	if len(listBody.Runs) != 0 {
		t.Fatalf("ws-b must see 0 runs from ws-a, got %d", len(listBody.Runs))
	}

	// 3. Unauthorized seat denial: ws-a viewer requesting seat_id=seat-b (not in ws-a.Seats) -> 404
	reqBadSeat := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/routines/runs?zone=secure&seat_id=seat-b", nil)
	reqBadSeat.Header.Set("X-Nerv-Workspace", "ws-a")
	reqBadSeat.AddCookie(viewerA)
	recBadSeat := httptest.NewRecorder()
	h.ServeHTTP(recBadSeat, reqBadSeat)
	if recBadSeat.Code != http.StatusNotFound {
		t.Fatalf("unauthorized seat_id in ws-a expected 404, got %d body=%s", recBadSeat.Code, recBadSeat.Body.String())
	}

	// 4. Cross-zone denial: open zone caller MUST NOT read secure run detail (404/403)
	reqCrossZone := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/routines/runs/"+updatedA.LastRunID+"?zone=open", nil)
	reqCrossZone.Header.Set("Authorization", "Bearer tok-open")
	recCrossZone := httptest.NewRecorder()
	h.ServeHTTP(recCrossZone, reqCrossZone)
	if recCrossZone.Code != http.StatusNotFound && recCrossZone.Code != http.StatusForbidden {
		t.Fatalf("cross-zone open->secure detail expected 404/403, got %d body=%s", recCrossZone.Code, recCrossZone.Body.String())
	}
}
