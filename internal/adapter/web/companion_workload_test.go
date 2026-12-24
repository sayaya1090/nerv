package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestCompanionWorkloadsAndSquadMatrixRoutines(t *testing.T) {
	ctx := context.Background()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	svc := app.NewService(store, declass.New())
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID:            "orders-api",
		ArchetypeID:       archetype.BackendDev,
		Delegate:          "codex",
		Zone:              zone.Secure,
		EndpointProfile:   "local",
		AllowedNamespaces: []string{"services/orders/**"},
	}, zone.EndpointProfile{Name: "local", Zone: zone.Secure, ApprovedForSecure: true}); err != nil {
		t.Fatalf("provision secure seat: %v", err)
	}
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID:            "public-helper",
		ArchetypeID:       archetype.BackendDev,
		Delegate:          "gemini",
		Zone:              zone.Open,
		EndpointProfile:   "open-ep",
		AllowedNamespaces: []string{"services/public/**"},
	}, zone.EndpointProfile{Name: "open-ep", Zone: zone.Open}); err != nil {
		t.Fatalf("provision open seat: %v", err)
	}

	if _, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{
		ID:           "CASE-WL-1",
		Goal:         "주문 응답 지연 개선",
		Zone:         zone.Secure,
		MaxMinutes:   60,
		MaxCostUSD:   2.0,
		AssignedSeat: "orders-api",
	}); err != nil {
		t.Fatalf("open case: %v", err)
	}

	now := time.Now().UTC()
	rt, err := svc.UpsertCompanionRoutine(ctx, app.CompanionRoutine{
		ID:        "rt-orders-daily",
		SeatID:    "orders-api",
		Zone:      zone.Secure,
		Title:     "일일 주문 지연 점검",
		Enabled:   true,
		Schedule:  "24h",
		Prompt:    "p99 지연을 점검합니다.",
		LastRunAt: now.Add(-2 * time.Hour).Format(time.RFC3339),
		NextRunAt: now.Add(22 * time.Hour).Format(time.RFC3339),
	})
	if err != nil {
		t.Fatalf("upsert routine: %v", err)
	}
	if rt.ID == "" {
		t.Fatalf("expected non-empty routine id")
	}

	srv, err := NewServer(svc, store, Config{
		SessionToken: "mgr-tok",
		OpenToken:    "view-tok",
		StaticRoot:   t.TempDir(),
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	// 1. /api/agents includes companion_workloads with scheduled routine + assigned case
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18180/api/agents?zone=secure", nil)
	req.Header.Set("X-Nerv-Token", "mgr-tok")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/agents status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var agentsResp struct {
		CompanionWorkloads []companionWorkloadSummary `json:"companion_workloads"`
		SquadMatrix        squadMatrixView            `json:"squad_matrix"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &agentsResp); err != nil {
		t.Fatalf("unmarshal /api/agents: %v", err)
	}
	var ordersWL *companionWorkloadSummary
	for i := range agentsResp.CompanionWorkloads {
		if agentsResp.CompanionWorkloads[i].SeatID == "orders-api" {
			ordersWL = &agentsResp.CompanionWorkloads[i]
		}
	}
	if ordersWL == nil {
		t.Fatalf("expected orders-api in companion_workloads, got %+v", agentsResp.CompanionWorkloads)
	}
	if ordersWL.Status != "scheduled" {
		t.Fatalf("orders-api workload status = %q, want scheduled", ordersWL.Status)
	}
	if ordersWL.ActiveRoutinesCount != 1 {
		t.Fatalf("orders-api active_routines_count = %d, want 1", ordersWL.ActiveRoutinesCount)
	}
	if len(ordersWL.UpcomingWork) < 2 {
		t.Fatalf("expected assigned case + scheduled routine in upcoming_work, got %+v", ordersWL.UpcomingWork)
	}

	// 2. /api/cases squad_matrix.teams includes active_routines and next_routine_at
	reqCases := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18180/api/cases?zone=secure", nil)
	reqCases.Header.Set("X-Nerv-Token", "mgr-tok")
	recCases := httptest.NewRecorder()
	srv.ServeHTTP(recCases, reqCases)
	if recCases.Code != http.StatusOK {
		t.Fatalf("GET /api/cases status = %d, body = %s", recCases.Code, recCases.Body.String())
	}
	var casesResp struct {
		SquadMatrix squadMatrixView `json:"squad_matrix"`
	}
	if err := json.Unmarshal(recCases.Body.Bytes(), &casesResp); err != nil {
		t.Fatalf("unmarshal /api/cases: %v", err)
	}
	var ordersCol *squadTeamCol
	for i := range casesResp.SquadMatrix.Teams {
		if casesResp.SquadMatrix.Teams[i].SeatID == "orders-api" {
			ordersCol = &casesResp.SquadMatrix.Teams[i]
		}
	}
	if ordersCol == nil {
		t.Fatalf("expected orders-api in squad_matrix.teams, got %+v", casesResp.SquadMatrix.Teams)
	}
	if ordersCol.ActiveRoutines != 1 {
		t.Fatalf("orders-api squad_matrix active_routines = %d, want 1", ordersCol.ActiveRoutines)
	}
	if ordersCol.NextRoutineAt == "" {
		t.Fatalf("expected orders-api next_routine_at to be populated")
	}

	// 3. Open zone must not leak secure companion workloads
	reqOpen := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18180/api/agents?zone=open", nil)
	reqOpen.Header.Set("X-Nerv-Token", "view-tok")
	recOpen := httptest.NewRecorder()
	srv.ServeHTTP(recOpen, reqOpen)
	if recOpen.Code != http.StatusOK {
		t.Fatalf("GET /api/agents?zone=open status = %d", recOpen.Code)
	}
	var openResp struct {
		CompanionWorkloads []companionWorkloadSummary `json:"companion_workloads"`
	}
	if err := json.Unmarshal(recOpen.Body.Bytes(), &openResp); err != nil {
		t.Fatalf("unmarshal open /api/agents: %v", err)
	}
	for _, wl := range openResp.CompanionWorkloads {
		if wl.SeatID == "orders-api" {
			t.Fatalf("open zone /api/agents leaked secure seat orders-api")
		}
	}
}

func TestCompanionWorkloads_ExcludesArchivedAndAbortedCasesFromActiveQueues(t *testing.T) {
	ctx := context.Background()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	svc := app.NewService(store, declass.New())
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID:            "orders-api",
		ArchetypeID:       archetype.BackendDev,
		Delegate:          "codex",
		Zone:              zone.Secure,
		EndpointProfile:   "local",
		AllowedNamespaces: []string{"services/orders/**"},
	}, zone.EndpointProfile{Name: "local", Zone: zone.Secure, ApprovedForSecure: true}); err != nil {
		t.Fatalf("provision seat: %v", err)
	}

	// Open a case, transition to coordinating (like CASE-NERV-381), and archive it.
	cArch, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{
		ID:           "CASE-ARCH-381",
		Goal:         "아카이브된 coordinating 케이스",
		Zone:         zone.Secure,
		MaxMinutes:   60,
		MaxCostUSD:   2.0,
		AssignedSeat: "orders-api",
	})
	if err != nil {
		t.Fatalf("open case: %v", err)
	}
	moveRaw, _ := json.Marshal(map[string]any{"from": cArch.State, "to": caseflow.Coordinating})
	if _, err := store.AppendCase(ctx, cArch.ID, ledger.Event{
		Type:   ledger.HillMoved,
		Zone:   cArch.Zone,
		CaseID: cArch.ID,
		Data:   moveRaw,
	}); err != nil {
		t.Fatalf("append HillMoved coordinating: %v", err)
	}
	if _, err := svc.SetCaseArchived(ctx, "CASE-ARCH-381", true); err != nil {
		t.Fatalf("SetCaseArchived: %v", err)
	}

	srv, err := NewServer(svc, store, Config{
		SessionToken: "mgr-tok",
		OpenToken:    "view-tok",
		StaticRoot:   t.TempDir(),
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	// 1. HTTP /api/agents must NOT include the archived case in upcoming_work or squad_matrix,
	// and the companion must remain idle (not scheduled).
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18180/api/agents?zone=secure", nil)
	req.Header.Set("X-Nerv-Token", "mgr-tok")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/agents status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var agentsResp struct {
		CompanionWorkloads []companionWorkloadSummary `json:"companion_workloads"`
		SquadMatrix        squadMatrixView            `json:"squad_matrix"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &agentsResp); err != nil {
		t.Fatalf("unmarshal /api/agents: %v", err)
	}
	if len(agentsResp.CompanionWorkloads) != 1 {
		t.Fatalf("expected 1 companion workload, got %+v", agentsResp.CompanionWorkloads)
	}
	wl := agentsResp.CompanionWorkloads[0]
	if wl.Status != "idle" {
		t.Fatalf("archived case must not make companion scheduled/running: got status=%q (%+v)", wl.Status, wl)
	}
	if len(wl.UpcomingWork) != 0 || len(wl.CurrentWork) != 0 {
		t.Fatalf("expected empty upcoming_work and current_work for archived case, got upcoming=%+v current=%+v", wl.UpcomingWork, wl.CurrentWork)
	}
	if len(agentsResp.SquadMatrix.Squads) != 0 {
		t.Fatalf("expected archived case excluded from squad_matrix, got %+v", agentsResp.SquadMatrix.Squads)
	}

	// 2. Direct unit check: even if activeRuns references an archived or aborted case,
	// buildCompanionWorkloads excludes it from current_work and upcoming_work.
	allSeats, _ := svc.ListSeats(ctx, zone.Secure)
	archivedCase := &caseflow.Case{
		ID:           "CASE-ARCH-381",
		Goal:         "아카이브된 케이스",
		Zone:         zone.Secure,
		State:        caseflow.Coordinating,
		AssignedSeat: "orders-api",
	}
	abortedCase := &caseflow.Case{
		ID:           "CASE-ABORT-1",
		Goal:         "중단된 케이스",
		Zone:         zone.Secure,
		State:        caseflow.CellRunning,
		Aborted:      true,
		AssignedSeat: "orders-api",
	}
	staleRuns := []app.ActiveRunInfo{
		{RunID: "run-arch", CaseID: "CASE-ARCH-381", SeatID: "orders-api", Zone: zone.Secure, Mode: "execute", StartedAt: time.Now().UTC().Format(time.RFC3339)},
		{RunID: "run-abort", CaseID: "CASE-ABORT-1", SeatID: "orders-api", Zone: zone.Secure, Mode: "execute", StartedAt: time.Now().UTC().Format(time.RFC3339)},
	}
	directWL := srv.buildCompanionWorkloads(zone.Secure, allSeats, nil, []*caseflow.Case{archivedCase, abortedCase}, staleRuns, nil)
	if len(directWL) != 1 || directWL[0].Status != "idle" || len(directWL[0].CurrentWork) != 0 || len(directWL[0].UpcomingWork) != 0 {
		t.Fatalf("expected archived & aborted cases excluded from current_work/upcoming_work, got %+v", directWL)
	}
}
