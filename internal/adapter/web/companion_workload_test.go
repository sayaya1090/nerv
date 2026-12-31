package web

import (
	"context"
	"encoding/json"
	"fmt"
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
	"github.com/sayaya1090/nerv/internal/core/work"
	"github.com/sayaya1090/nerv/internal/core/workspace"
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
	reqCases := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18180/api/cases?zone=secure&view=full", nil)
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

	for _, tc := range []struct {
		query string
		want  int
	}{{"", 0}, {"&include_archived=0", 0}, {"&include_archived=1", 1}} {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18180/api/seats/orders-api/work-items?zone=secure&type=case"+tc.query, nil)
		req.Header.Set("X-Nerv-Token", "mgr-tok")
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		var page work.ItemPage
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &page) != nil || page.Total != tc.want || len(page.Items) != tc.want || (tc.want == 1 && (!page.Items[0].Archived || page.Items[0].ID != cArch.ID)) {
			t.Fatalf("seat items %q: %d %s", tc.query, rec.Code, rec.Body.String())
		}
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
	directWL := srv.buildCompanionWorkloads(zone.Secure, allSeats, nil, []*caseflow.Case{archivedCase, abortedCase}, staleRuns, nil, nil)
	if len(directWL) != 1 || directWL[0].Status != "idle" || len(directWL[0].CurrentWork) != 0 || len(directWL[0].UpcomingWork) != 0 {
		t.Fatalf("expected archived & aborted cases excluded from current_work/upcoming_work, got %+v", directWL)
	}
}

func TestCompanionWorkloads_DedupRunningLatestTimestampAndUncappedTotals(t *testing.T) {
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

	now := time.Now().UTC()
	outSeq := 0
	appendOutput := func(caseID string, status app.OutputStatus, at string) {
		outSeq++
		if err := svc.RecordCaseAgentOutput(zone.Secure, app.CaseAgentOutputEntry{
			OutputID:   fmt.Sprintf("out-%d", outSeq),
			CaseID:     caseID,
			SeatID:     "orders-api",
			Delegate:   "codex",
			Zone:       zone.Secure,
			Mode:       "execute",
			Status:     status,
			Headline:   caseID + " output",
			Excerpt:    caseID + " completed output",
			CreatedAt:  at,
			DurationMS: 15000,
		}); err != nil {
			t.Fatalf("RecordCaseAgentOutput %s: %v", caseID, err)
		}
	}

	var loaded []*caseflow.Case
	// 1. Running case with prior completed output: must appear ONLY in current_work, NOT in recent_work.
	cRunning, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{
		ID:           "CASE-RUN-DUP",
		Goal:         "실행 중 중복 방지 테스트",
		Zone:         zone.Secure,
		MaxMinutes:   60,
		MaxCostUSD:   2.0,
		AssignedSeat: "orders-api",
	})
	if err != nil {
		t.Fatalf("open running case: %v", err)
	}
	appendOutput(cRunning.ID, "ok", now.Add(-10*time.Minute).Format(time.RFC3339))
	loaded = append(loaded, cRunning)

	// 2. Completed case with 2 outputs (older then newest): newest timestamp must win sorting.
	cMulti, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{
		ID:           "CASE-MULTI-OUT",
		Goal:         "최신 완료 시각 정렬 테스트",
		Zone:         zone.Secure,
		MaxMinutes:   60,
		MaxCostUSD:   2.0,
		AssignedSeat: "orders-api",
	})
	if err != nil {
		t.Fatalf("open multi case: %v", err)
	}
	appendOutput(cMulti.ID, "ok", now.Add(-3*time.Hour).Format(time.RFC3339))
	appendOutput(cMulti.ID, "ok", now.Add(-1*time.Minute).Format(time.RFC3339))
	cMulti.State = caseflow.Verified
	loaded = append(loaded, cMulti)

	// 3. 5 additional completed cases (total 6 completed > old cap 3) + 6 queued cases (> old cap 4).
	for i := 1; i <= 5; i++ {
		cDone, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{
			ID:           fmt.Sprintf("CASE-DONE-%d", i),
			Goal:         fmt.Sprintf("완료 케이스 %d", i),
			Zone:         zone.Secure,
			MaxMinutes:   30,
			MaxCostUSD:   1.0,
			AssignedSeat: "orders-api",
		})
		if err != nil {
			t.Fatalf("open done case %d: %v", i, err)
		}
		appendOutput(cDone.ID, "ok", now.Add(-time.Duration(10+i)*time.Minute).Format(time.RFC3339))
		cDone.State = caseflow.Verified
		loaded = append(loaded, cDone)
	}
	for i := 1; i <= 6; i++ {
		cQueued, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{
			ID:           fmt.Sprintf("CASE-QUEUED-%d", i),
			Goal:         fmt.Sprintf("대기 케이스 %d", i),
			Zone:         zone.Secure,
			MaxMinutes:   30,
			MaxCostUSD:   1.0,
			AssignedSeat: "orders-api",
		})
		if err != nil {
			t.Fatalf("open queued case %d: %v", i, err)
		}
		loaded = append(loaded, cQueued)
	}

	srv, err := NewServer(svc, store, Config{
		SessionToken: "mgr-tok",
		OpenToken:    "view-tok",
		StaticRoot:   t.TempDir(),
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	allSeats, _ := svc.ListSeats(ctx, zone.Secure)
	activeRuns := []app.ActiveRunInfo{
		{
			RunID:     "run-dup",
			CaseID:    cRunning.ID,
			SeatID:    "orders-api",
			Zone:      zone.Secure,
			Mode:      "execute",
			StartedAt: now.Add(-30 * time.Second).Format(time.RFC3339),
		},
	}

	wls := srv.buildCompanionWorkloads(zone.Secure, allSeats, nil, loaded, activeRuns, nil, nil)
	if len(wls) != 1 {
		t.Fatalf("expected 1 workload summary, got %d", len(wls))
	}
	wl := wls[0]

	if len(wl.CurrentWork) != 1 || wl.CurrentWork[0].ID != "CASE-RUN-DUP" {
		t.Fatalf("expected CASE-RUN-DUP in current_work, got %+v", wl.CurrentWork)
	}
	for _, rw := range wl.RecentWork {
		if rw.ID == "CASE-RUN-DUP" {
			t.Fatalf("running case CASE-RUN-DUP must not appear in recent_work: %+v", wl.RecentWork)
		}
	}
	if wl.RecentTotal != 6 || len(wl.RecentWork) != 6 {
		t.Fatalf("expected 6 completed items without 3-item truncation, got recent_total=%d len=%d", wl.RecentTotal, len(wl.RecentWork))
	}
	if wl.RecentWork[0].ID != "CASE-MULTI-OUT" {
		t.Fatalf("expected CASE-MULTI-OUT first by latest output timestamp, got %q (%+v)", wl.RecentWork[0].ID, wl.RecentWork)
	}
	if wl.UpcomingTotal != 6 || len(wl.UpcomingWork) != 6 {
		t.Fatalf("expected 6 queued items without 4-item truncation, got upcoming_total=%d len=%d", wl.UpcomingTotal, len(wl.UpcomingWork))
	}
}

func TestCompanionWorkloads_ExcludesArchivedCasesFromRecentWork(t *testing.T) {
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

	now := time.Now().UTC()
	cArch, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{
		ID:           "CASE-DONE-ARCH",
		Goal:         "아카이브된 완료 케이스",
		Zone:         zone.Secure,
		MaxMinutes:   30,
		MaxCostUSD:   1.0,
		AssignedSeat: "orders-api",
	})
	if err != nil {
		t.Fatalf("open archived done case: %v", err)
	}
	cKeep, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{
		ID:           "CASE-DONE-KEEP",
		Goal:         "미아카이브 완료 케이스",
		Zone:         zone.Secure,
		MaxMinutes:   30,
		MaxCostUSD:   1.0,
		AssignedSeat: "orders-api",
	})
	if err != nil {
		t.Fatalf("open active done case: %v", err)
	}
	for i, c := range []*caseflow.Case{cArch, cKeep} {
		if err := svc.RecordCaseAgentOutput(zone.Secure, app.CaseAgentOutputEntry{
			OutputID:   fmt.Sprintf("out-arch-%d", i),
			CaseID:     c.ID,
			SeatID:     "orders-api",
			Delegate:   "codex",
			Zone:       zone.Secure,
			Mode:       "execute",
			Status:     "completed",
			Headline:   c.ID + " done",
			Excerpt:    c.ID + " completed output",
			CreatedAt:  now.Add(-time.Duration(i+1) * time.Minute).Format(time.RFC3339),
			DurationMS: 10000,
		}); err != nil {
			t.Fatalf("RecordCaseAgentOutput %s: %v", c.ID, err)
		}
		c.State = caseflow.Verified
	}
	moveRaw, _ := json.Marshal(map[string]any{"from": caseflow.Triage, "to": caseflow.Verified})
	if _, err := store.AppendCase(ctx, cArch.ID, ledger.Event{
		Type:   ledger.HillMoved,
		Zone:   cArch.Zone,
		CaseID: cArch.ID,
		Data:   moveRaw,
	}); err != nil {
		t.Fatalf("append HillMoved verified: %v", err)
	}
	if _, err := svc.SetCaseArchived(ctx, cArch.ID, true); err != nil {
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
	allSeats, _ := svc.ListSeats(ctx, zone.Secure)
	wls := srv.buildCompanionWorkloads(zone.Secure, allSeats, nil, []*caseflow.Case{cArch, cKeep}, nil, nil, nil)
	if len(wls) != 1 {
		t.Fatalf("expected 1 workload, got %d", len(wls))
	}
	wl := wls[0]
	if wl.RecentTotal != 1 || len(wl.RecentWork) != 1 || wl.RecentWork[0].ID != "CASE-DONE-KEEP" {
		t.Fatalf("expected archived case excluded from recent_work, got recent_total=%d recent_work=%+v", wl.RecentTotal, wl.RecentWork)
	}
}

func TestCompanionWorkloads_TodoProgressSummary(t *testing.T) {
	ctx := context.Background()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	svc := app.NewService(store, declass.New())
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID:            "seat-todo",
		ArchetypeID:       archetype.BackendDev,
		Delegate:          "agy",
		Model:             "gemini",
		Zone:              zone.Secure,
		EndpointProfile:   "local",
		AllowedNamespaces: []string{"services/orders/**"},
	}, zone.EndpointProfile{Name: "local", Zone: zone.Secure, ApprovedForSecure: true}); err != nil {
		t.Fatalf("ProvisionSeat: %v", err)
	}

	cRun, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{
		ID:           "CASE-TODO-RUN",
		Goal:         "진행 중 케이스",
		Zone:         zone.Secure,
		MaxMinutes:   30,
		MaxCostUSD:   1.0,
		AssignedSeat: "seat-todo",
	})
	if err != nil {
		t.Fatalf("OpenCase run: %v", err)
	}
	if _, err := svc.SaveCaseSteps(cRun.ID, zone.Secure, []app.CaseStep{
		{Title: "설계 확인", Status: "done"},
		{Title: "백엔드 API 확장", Status: "in_progress"},
		{Title: "UI 카드 반영", Status: "pending"},
		{Title: "테스트 검증", Status: "pending"},
	}); err != nil {
		t.Fatalf("SaveCaseSteps run: %v", err)
	}

	cQueue, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{
		ID:           "CASE-TODO-QUEUE",
		Goal:         "대기 중 케이스",
		Zone:         zone.Secure,
		MaxMinutes:   30,
		MaxCostUSD:   1.0,
		AssignedSeat: "seat-todo",
	})
	if err != nil {
		t.Fatalf("OpenCase queue: %v", err)
	}
	if _, err := svc.SaveCaseSteps(cQueue.ID, zone.Secure, []app.CaseStep{
		{Title: "원인 분석", Status: "done"},
		{Title: "패치 작성", Status: "pending"},
		{Title: "회귀 테스트", Status: "pending"},
	}); err != nil {
		t.Fatalf("SaveCaseSteps queue: %v", err)
	}

	cEmpty, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{
		ID:           "CASE-TODO-EMPTY",
		Goal:         "todo 없는 케이스",
		Zone:         zone.Secure,
		MaxMinutes:   30,
		MaxCostUSD:   1.0,
		AssignedSeat: "seat-todo",
	})
	if err != nil {
		t.Fatalf("OpenCase empty: %v", err)
	}

	srv, err := NewServer(svc, store, Config{
		SessionToken: "mgr-tok",
		OpenToken:    "view-tok",
		StaticRoot:   t.TempDir(),
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	allSeats := map[string]archetype.Seat{
		"seat-todo": {
			SeatID:   "seat-todo",
			Zone:     zone.Secure,
			Delegate: "agy",
			Model:    "gemini",
		},
	}
	activeRuns := []app.ActiveRunInfo{{
		RunID:     "run-todo-1",
		CaseID:    cRun.ID,
		SeatID:    "seat-todo",
		Delegate:  "agy",
		Zone:      zone.Secure,
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}}
	wls := srv.buildCompanionWorkloads(zone.Secure, allSeats, nil, []*caseflow.Case{cRun, cQueue, cEmpty}, activeRuns, nil, nil)
	if len(wls) != 1 {
		t.Fatalf("expected 1 workload, got %d", len(wls))
	}
	wl := wls[0]
	if len(wl.CurrentWork) != 1 {
		t.Fatalf("expected 1 current_work, got %+v", wl.CurrentWork)
	}
	cur := wl.CurrentWork[0]
	if cur.TodoTotal != 4 || cur.TodoCompleted != 1 || cur.TodoCurrentIndex != 2 || cur.TodoCurrentTitle != "백엔드 API 확장" {
		t.Fatalf("unexpected running todo summary: %+v", cur)
	}

	var queueItem, emptyItem *companionWorkloadItem
	for i := range wl.UpcomingWork {
		switch wl.UpcomingWork[i].ID {
		case cQueue.ID:
			queueItem = &wl.UpcomingWork[i]
		case cEmpty.ID:
			emptyItem = &wl.UpcomingWork[i]
		}
	}
	if queueItem == nil {
		t.Fatalf("missing queued case %s in upcoming_work: %+v", cQueue.ID, wl.UpcomingWork)
	}
	if queueItem.TodoTotal != 3 || queueItem.TodoCompleted != 1 || queueItem.TodoCurrentIndex != 2 || queueItem.TodoCurrentTitle != "패치 작성" {
		t.Fatalf("unexpected queued todo summary (should pick first pending): %+v", queueItem)
	}
	if emptyItem == nil {
		t.Fatalf("missing empty case %s in upcoming_work: %+v", cEmpty.ID, wl.UpcomingWork)
	}
	if emptyItem.TodoTotal != 0 || emptyItem.TodoCurrentIndex != 0 || emptyItem.TodoCurrentTitle != "" {
		t.Fatalf("expected empty todo fields when no steps exist, got %+v", emptyItem)
	}
}

func TestCompanionWorkloads_MutualExclusionBetweenQueuedAndDone(t *testing.T) {
	ctx := context.Background()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	svc := app.NewService(store, declass.New())
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID:            "seat-dedup",
		ArchetypeID:       archetype.BackendDev,
		Delegate:          "agy",
		Model:             "gemini",
		Zone:              zone.Secure,
		EndpointProfile:   "local",
		AllowedNamespaces: []string{"services/orders/**"},
	}, zone.EndpointProfile{Name: "local", Zone: zone.Secure, ApprovedForSecure: true}); err != nil {
		t.Fatalf("ProvisionSeat: %v", err)
	}

	now := time.Now().UTC()

	// 1. Non-final (coordinating) case assigned to seat-dedup with prior interrupted output:
	//    must appear ONLY in upcoming_work (queued), NEVER in recent_work (done).
	cInterrupted, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{
		ID:           "CASE-DEDUP-QUEUED",
		Goal:         "중단 후 대기 중인 케이스",
		Zone:         zone.Secure,
		MaxMinutes:   30,
		MaxCostUSD:   1.0,
		AssignedSeat: "seat-dedup",
	})
	if err != nil {
		t.Fatalf("OpenCase interrupted: %v", err)
	}
	cInterrupted.State = caseflow.Coordinating
	if err := svc.RecordCaseAgentOutput(zone.Secure, app.CaseAgentOutputEntry{
		OutputID:   "out-dedup-interrupted",
		CaseID:     cInterrupted.ID,
		SeatID:     "seat-dedup",
		Delegate:   "agy",
		Zone:       zone.Secure,
		Mode:       "execute",
		Status:     "interrupted",
		Headline:   "context canceled",
		Excerpt:    "interrupted turn",
		CreatedAt:  now.Add(-5 * time.Minute).Format(time.RFC3339),
		DurationMS: 12000,
	}); err != nil {
		t.Fatalf("RecordCaseAgentOutput interrupted: %v", err)
	}

	// 2. Completed (Verified) case with AssignedSeat + prior output:
	//    must appear ONLY in recent_work (done), NEVER in upcoming_work (queued).
	cVerified, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{
		ID:           "CASE-DEDUP-DONE",
		Goal:         "완료된 케이스",
		Zone:         zone.Secure,
		MaxMinutes:   30,
		MaxCostUSD:   1.0,
		AssignedSeat: "seat-dedup",
	})
	if err != nil {
		t.Fatalf("OpenCase verified: %v", err)
	}
	cVerified.State = caseflow.Verified
	if err := svc.RecordCaseAgentOutput(zone.Secure, app.CaseAgentOutputEntry{
		OutputID:   "out-dedup-verified",
		CaseID:     cVerified.ID,
		SeatID:     "seat-dedup",
		Delegate:   "agy",
		Zone:       zone.Secure,
		Mode:       "execute",
		Status:     "completed",
		Headline:   "done",
		Excerpt:    "completed turn",
		CreatedAt:  now.Add(-2 * time.Minute).Format(time.RFC3339),
		DurationMS: 18000,
	}); err != nil {
		t.Fatalf("RecordCaseAgentOutput verified: %v", err)
	}

	// 3. Closed case without outputs (AssignedSeat still set):
	//    must appear ONLY in recent_work (done), NEVER in upcoming_work (queued).
	cClosed, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{
		ID:           "CASE-DEDUP-CLOSED",
		Goal:         "종료된 케이스",
		Zone:         zone.Secure,
		MaxMinutes:   30,
		MaxCostUSD:   1.0,
		AssignedSeat: "seat-dedup",
	})
	if err != nil {
		t.Fatalf("OpenCase closed: %v", err)
	}
	cClosed.State = caseflow.Closed

	srv, err := NewServer(svc, store, Config{
		SessionToken: "mgr-tok",
		OpenToken:    "view-tok",
		StaticRoot:   t.TempDir(),
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	allSeats, _ := svc.ListSeats(ctx, zone.Secure)
	// Include duplicate cInterrupted entry to also verify in-bucket dedup.
	wls := srv.buildCompanionWorkloads(zone.Secure, allSeats, nil, []*caseflow.Case{cInterrupted, cInterrupted, cVerified, cClosed}, nil, nil, nil)
	if len(wls) != 1 {
		t.Fatalf("expected 1 workload summary, got %d", len(wls))
	}
	wl := wls[0]

	bucketOf := make(map[string]string)
	record := func(bucket string, items []companionWorkloadItem) {
		for _, it := range items {
			if it.Kind != "case" {
				continue
			}
			if prev, exists := bucketOf[it.ID]; exists {
				t.Fatalf("case %s appeared in multiple buckets or duplicated (%s and %s): upcoming=%+v current=%+v recent=%+v",
					it.ID, prev, bucket, wl.UpcomingWork, wl.CurrentWork, wl.RecentWork)
			}
			bucketOf[it.ID] = bucket
		}
	}
	record("current", wl.CurrentWork)
	record("recent", wl.RecentWork)
	record("upcoming", wl.UpcomingWork)

	if bucketOf[cInterrupted.ID] != "upcoming" {
		t.Fatalf("expected %s only in upcoming, got %q (upcoming=%+v recent=%+v)", cInterrupted.ID, bucketOf[cInterrupted.ID], wl.UpcomingWork, wl.RecentWork)
	}
	if bucketOf[cVerified.ID] != "recent" {
		t.Fatalf("expected %s only in recent, got %q (upcoming=%+v recent=%+v)", cVerified.ID, bucketOf[cVerified.ID], wl.UpcomingWork, wl.RecentWork)
	}
	if bucketOf[cClosed.ID] != "recent" {
		t.Fatalf("expected %s only in recent, got %q (upcoming=%+v recent=%+v)", cClosed.ID, bucketOf[cClosed.ID], wl.UpcomingWork, wl.RecentWork)
	}
	if wl.UpcomingTotal != 1 || wl.RecentTotal != 2 {
		t.Fatalf("unexpected totals: upcoming_total=%d recent_total=%d", wl.UpcomingTotal, wl.RecentTotal)
	}
}

func TestBuildCompanionWorkloads_StableOrderAcrossStatusTransitions(t *testing.T) {
	srv := &Server{}
	allSeats := map[string]archetype.Seat{
		"alpha-seat": {SeatID: "alpha-seat", Delegate: "codex", Zone: zone.Secure},
		"beta-seat":  {SeatID: "beta-seat", Delegate: "claude", Zone: zone.Secure},
		"gamma-seat": {SeatID: "gamma-seat", Delegate: "agy", Zone: zone.Secure},
	}

	// Step 1: gamma-seat is running while alpha/beta are idle -> order must still be alpha, beta, gamma.
	runGamma := []app.ActiveRunInfo{{
		RunID: "run-gamma-1", CaseID: "CASE-G1", SeatID: "gamma-seat", Delegate: "agy", Zone: zone.Secure,
	}}
	w1 := srv.buildCompanionWorkloads(zone.Secure, allSeats, nil, nil, runGamma, nil, nil)
	if len(w1) != 3 || w1[0].SeatID != "alpha-seat" || w1[1].SeatID != "beta-seat" || w1[2].SeatID != "gamma-seat" {
		t.Fatalf("expected deterministic SeatID order when gamma is running, got %+v", []string{w1[0].SeatID, w1[1].SeatID, w1[2].SeatID})
	}
	if w1[2].Status != WorkloadSeatStatusRunning || w1[0].Status != WorkloadSeatStatusIdle {
		t.Fatalf("unexpected statuses: alpha=%s gamma=%s", w1[0].Status, w1[2].Status)
	}

	// Step 2: gamma finishes and beta starts running -> order must remain alpha, beta, gamma.
	runBeta := []app.ActiveRunInfo{{
		RunID: "run-beta-1", CaseID: "CASE-B1", SeatID: "beta-seat", Delegate: "claude", Zone: zone.Secure,
	}}
	w2 := srv.buildCompanionWorkloads(zone.Secure, allSeats, nil, nil, runBeta, nil, nil)
	if len(w2) != 3 || w2[0].SeatID != "alpha-seat" || w2[1].SeatID != "beta-seat" || w2[2].SeatID != "gamma-seat" {
		t.Fatalf("expected deterministic SeatID order after status transition, got %+v", []string{w2[0].SeatID, w2[1].SeatID, w2[2].SeatID})
	}
}

func TestBuildCompanionWorkloads_UpcomingSortedByQueuePositionAsc(t *testing.T) {
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	svc := app.NewService(store, declass.New())
	srv, err := NewServer(svc, store, Config{
		SessionToken: "mgr-tok",
		OpenToken:    "view-tok",
		StaticRoot:   t.TempDir(),
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	// Seed seat queue with positions 1..13 so CASE-1=1, CASE-2=2, CASE-3=3, CASE-10=10, CASE-13=13.
	order := []string{
		"CASE-1", "CASE-2", "CASE-3", "CASE-4", "CASE-5",
		"CASE-6", "CASE-7", "CASE-8", "CASE-9", "CASE-10",
		"CASE-11", "CASE-12", "CASE-13",
	}
	srv.caseExecMu.Lock()
	srv.caseQueued = make(map[string]string, len(order))
	srv.seatQueues = map[string][]*queuedCaseSolve{
		"dev-seat": {},
	}
	for _, cid := range order {
		srv.caseQueued[cid] = "dev-seat"
		srv.seatQueues["dev-seat"] = append(srv.seatQueues["dev-seat"], &queuedCaseSolve{
			c: &caseflow.Case{ID: cid},
		})
	}
	srv.caseExecMu.Unlock()

	allSeats := map[string]archetype.Seat{
		"dev-seat": {SeatID: "dev-seat", Delegate: "codex", Zone: zone.Secure},
	}
	mkCase := func(id string) *caseflow.Case {
		return &caseflow.Case{
			ID:           id,
			Goal:         "Goal " + id,
			Zone:         zone.Secure,
			State:        caseflow.Coordinating,
			AssignedSeat: "dev-seat",
		}
	}
	// Pass cases in scrambled / lexicographical order: 10, 13, 1, 2, 3 + unqueued CASE-WAIT.
	loaded := []*caseflow.Case{
		mkCase("CASE-10"),
		mkCase("CASE-13"),
		mkCase("CASE-WAIT"),
		mkCase("CASE-1"),
		mkCase("CASE-2"),
		mkCase("CASE-3"),
	}
	wls := srv.buildCompanionWorkloads(zone.Secure, allSeats, nil, loaded, nil, nil, nil)
	if len(wls) != 1 {
		t.Fatalf("expected 1 workload, got %d", len(wls))
	}
	gotIDs := make([]string, 0, len(wls[0].UpcomingWork))
	gotPos := make([]int, 0, len(wls[0].UpcomingWork))
	for _, it := range wls[0].UpcomingWork {
		gotIDs = append(gotIDs, it.ID)
		gotPos = append(gotPos, it.QueuePosition)
	}
	wantIDs := []string{"CASE-1", "CASE-2", "CASE-3", "CASE-10", "CASE-13", "CASE-WAIT"}
	wantPos := []int{1, 2, 3, 10, 13, 0}
	for i := range wantIDs {
		if i >= len(gotIDs) || gotIDs[i] != wantIDs[i] || gotPos[i] != wantPos[i] {
			t.Fatalf("expected numeric ascending queue_position order %v (%v), got %v (%v)", wantIDs, wantPos, gotIDs, gotPos)
		}
	}
}

// TestCompanionWorkloads_NonFinalCaseNeverAppearsInOtherSeatRecentWork verifies CASE-NERV-1481:
//  1. CASE-NERV-1434 (coordinating): original assignee (seat-kip3liy5pcwvjxomukngkt526k) with prior
//     completed execute outputs stays ONLY in upcoming_work, while peer collaborator (release-qa)
//     with mode=="peer" output retains CASE-NERV-1434 in recent_work.
//  2. CASE-NERV-1449 (coordinating, operator-captured cross-seat mismatch): current assignee
//     (core-system) stays ONLY in upcoming_work, while non-peer outputs (execute/auto_pr) from a
//     prior assignee / other seat (ui-ux) are EXCLUDED from recent_work (while finalized child
//     CASE-peer-4dcd92e9 stays in ui-ux recent_work).
func TestCompanionWorkloads_NonFinalCaseNeverAppearsInOtherSeatRecentWork(t *testing.T) {
	ctx := context.Background()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	svc := app.NewService(store, declass.New())
	svc.WithWorkspaces(map[string]workspace.Workspace{
		"nerv": {
			ID:    "nerv",
			Name:  "nerv",
			Seats: []string{"core-system", "ui-ux", "seat-kip3liy5pcwvjxomukngkt526k", "release-qa"},
		},
	})
	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, ApprovedForSecure: true}
	for _, seat := range []archetype.Seat{
		{SeatID: "core-system", DisplayName: "코어 시스템", ArchetypeID: archetype.BackendDev, Delegate: "codex", Zone: zone.Secure, EndpointProfile: "local", AllowedNamespaces: []string{"services/core/**"}},
		{SeatID: "ui-ux", DisplayName: "UI/UX", ArchetypeID: archetype.BackendDev, Delegate: "agy", Zone: zone.Secure, EndpointProfile: "local", AllowedNamespaces: []string{"services/ui/**"}},
		{SeatID: "seat-kip3liy5pcwvjxomukngkt526k", DisplayName: "담당 컴패니언", ArchetypeID: archetype.BackendDev, Delegate: "codex", Zone: zone.Secure, EndpointProfile: "local", AllowedNamespaces: []string{"services/plugin/**"}},
		{SeatID: "release-qa", DisplayName: "Release QA", ArchetypeID: archetype.BackendDev, Delegate: "claude", Zone: zone.Secure, EndpointProfile: "local", AllowedNamespaces: []string{"services/qa/**"}},
	} {
		if err := svc.ProvisionSeat(ctx, seat, ep); err != nil {
			t.Fatalf("provision seat %s: %v", seat.SeatID, err)
		}
	}

	// Scenario A (CASE-NERV-1434): coordinating case assigned to seat-kip3liy5pcwvjxomukngkt526k
	// with completed execute output by assignee AND mode=="peer" output by release-qa.
	c1434, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{
		ID:           "CASE-NERV-1434",
		Goal:         "미종료 케이스 원담당 대기 + 협업 완료 유지",
		Zone:         zone.Secure,
		WorkspaceID:  "nerv",
		MaxMinutes:   60,
		MaxCostUSD:   2.0,
		AssignedSeat: "seat-kip3liy5pcwvjxomukngkt526k",
	})
	if err != nil {
		t.Fatalf("open CASE-NERV-1434: %v", err)
	}
	move1434, _ := json.Marshal(map[string]any{"from": c1434.State, "to": caseflow.Coordinating})
	if _, err := store.AppendCase(ctx, c1434.ID, ledger.Event{
		Type:   ledger.HillMoved,
		Zone:   c1434.Zone,
		CaseID: c1434.ID,
		Data:   move1434,
	}); err != nil {
		t.Fatalf("move 1434 to coordinating: %v", err)
	}

	// Scenario B (CASE-NERV-1449): non-final parent case (coordinating) assigned to "core-system"
	cParent, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{
		ID:           "CASE-NERV-1449",
		Goal:         "교차 좌석 미종료 케이스",
		Zone:         zone.Secure,
		WorkspaceID:  "nerv",
		MaxMinutes:   60,
		MaxCostUSD:   2.0,
		AssignedSeat: "core-system",
	})
	if err != nil {
		t.Fatalf("open parent case: %v", err)
	}
	moveCoord, _ := json.Marshal(map[string]any{"from": cParent.State, "to": caseflow.Coordinating})
	if _, err := store.AppendCase(ctx, cParent.ID, ledger.Event{
		Type:   ledger.HillMoved,
		Zone:   cParent.Zone,
		CaseID: cParent.ID,
		Data:   moveCoord,
	}); err != nil {
		t.Fatalf("move parent to coordinating: %v", err)
	}

	// Finalized peer child case assigned to "ui-ux" (UI/UX)
	cPeer, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{
		ID:           "CASE-peer-4dcd92e9",
		Goal:         "UI/UX 협업 검증 완료",
		Zone:         zone.Secure,
		WorkspaceID:  "nerv",
		MaxMinutes:   30,
		MaxCostUSD:   1.0,
		AssignedSeat: "ui-ux",
	})
	if err != nil {
		t.Fatalf("open peer child case: %v", err)
	}
	moveVerified, _ := json.Marshal(map[string]any{"from": cPeer.State, "to": caseflow.Verified})
	if _, err := store.AppendCase(ctx, cPeer.ID, ledger.Event{
		Type:   ledger.HillMoved,
		Zone:   cPeer.Zone,
		CaseID: cPeer.ID,
		Data:   moveVerified,
	}); err != nil {
		t.Fatalf("move peer child to verified: %v", err)
	}

	now := time.Now().UTC()
	// CASE-NERV-1434 outputs: assignee execute + Release QA peer collaboration
	for _, entry := range []app.CaseAgentOutputEntry{
		{
			OutputID:   "out-1434-owner",
			RunID:      "CASE-NERV-1434-solve-1",
			CaseID:     c1434.ID,
			TaskID:     "case_solve",
			SeatID:     "seat-kip3liy5pcwvjxomukngkt526k",
			Delegate:   "codex",
			Zone:       zone.Secure,
			Mode:       "execute",
			Status:     app.OutputStatusCompleted,
			Headline:   "owner turn completed",
			Excerpt:    "completed",
			CreatedAt:  now.Add(-30 * time.Minute).Format(time.RFC3339),
			DurationMS: 12000,
		},
		{
			OutputID:   "out-1434-qa-peer",
			RunID:      "peer-qa-1434",
			CaseID:     c1434.ID,
			TaskID:     "peer-qa-1434",
			SeatID:     "release-qa",
			Delegate:   "claude",
			Zone:       zone.Secure,
			Mode:       "peer",
			Status:     app.OutputStatusCompleted,
			Headline:   "QA peer verification submitted",
			Excerpt:    "verified",
			CreatedAt:  now.Add(-15 * time.Minute).Format(time.RFC3339),
			DurationMS: 8000,
		},
		// CASE-NERV-1449 outputs: prior assignee execute + auto_pr by ui-ux, plus current assignee execute
		{
			OutputID:   "out-1449-uiux-exec",
			RunID:      "CASE-NERV-1449-solve-prev",
			CaseID:     cParent.ID,
			TaskID:     "case_solve",
			SeatID:     "ui-ux",
			Delegate:   "agy",
			Zone:       zone.Secure,
			Mode:       "execute",
			Status:     app.OutputStatusCompleted,
			Headline:   "UI/UX prior assignee execute turn",
			Excerpt:    "completed",
			CreatedAt:  now.Add(-22 * time.Minute).Format(time.RFC3339),
			DurationMS: 14000,
		},
		{
			OutputID:   "out-1449-uiux-pr",
			RunID:      "CASE-NERV-1449-pr-1",
			CaseID:     cParent.ID,
			TaskID:     "peer-4dcd92e9",
			SeatID:     "ui-ux",
			Delegate:   "nerv",
			Zone:       zone.Secure,
			Mode:       "auto_pr",
			Status:     app.OutputStatusCompleted,
			Headline:   "UI/UX auto_pr recorded on parent",
			Excerpt:    "completed",
			CreatedAt:  now.Add(-20 * time.Minute).Format(time.RFC3339),
			DurationMS: 15000,
		},
		{
			OutputID:   "out-1449-core-solve",
			RunID:      "CASE-NERV-1449-solve-1",
			CaseID:     cParent.ID,
			TaskID:     "case_solve",
			SeatID:     "core-system",
			Delegate:   "codex",
			Zone:       zone.Secure,
			Mode:       "execute",
			Status:     app.OutputStatusCompleted,
			Headline:   "core turn completed",
			Excerpt:    "completed",
			CreatedAt:  now.Add(-10 * time.Minute).Format(time.RFC3339),
			DurationMS: 20000,
		},
		{
			OutputID:   "out-peer-uiux",
			RunID:      "peer-4dcd92e9",
			CaseID:     cPeer.ID,
			TaskID:     "peer-4dcd92e9",
			SeatID:     "ui-ux",
			Delegate:   "agy",
			Zone:       zone.Secure,
			Mode:       "peer",
			Status:     app.OutputStatusCompleted,
			Headline:   "peer verified",
			Excerpt:    "done",
			CreatedAt:  now.Add(-25 * time.Minute).Format(time.RFC3339),
			DurationMS: 10000,
		},
	} {
		if err := svc.RecordCaseAgentOutput(zone.Secure, entry); err != nil {
			t.Fatalf("record output %s: %v", entry.OutputID, err)
		}
	}

	srv, err := NewServer(svc, store, Config{
		SessionToken: "mgr-tok",
		OpenToken:    "view-tok",
		StaticRoot:   t.TempDir(),
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18180/api/agents?zone=secure&workspace_id=nerv&view=summary", nil)
	req.Header.Set("X-Nerv-Token", "mgr-tok")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/agents status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		WorkspaceID        string                     `json:"workspace_id"`
		CompanionWorkloads []companionWorkloadSummary `json:"companion_workloads"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal /api/agents: %v", err)
	}
	if resp.WorkspaceID != "nerv" {
		t.Fatalf("workspace_id = %q, want nerv", resp.WorkspaceID)
	}

	bySeat := make(map[string]companionWorkloadSummary, len(resp.CompanionWorkloads))
	for _, wl := range resp.CompanionWorkloads {
		bySeat[wl.SeatID] = wl
	}
	hasID := func(items []companionWorkloadItem, id string) bool {
		for _, it := range items {
			if it.Kind == WorkloadItemKindCase && it.ID == id {
				return true
			}
		}
		return false
	}

	// Scenario A (CASE-NERV-1434): original assignee queued only; peer collaborator retains done on parent case.
	ownerWL, ok := bySeat["seat-kip3liy5pcwvjxomukngkt526k"]
	if !ok {
		t.Fatalf("missing seat-kip3liy5pcwvjxomukngkt526k workload")
	}
	qaWL, ok := bySeat["release-qa"]
	if !ok {
		t.Fatalf("missing release-qa workload")
	}
	if !hasID(ownerWL.UpcomingWork, c1434.ID) {
		t.Fatalf("assignee upcoming_work must contain %s, got %+v", c1434.ID, ownerWL.UpcomingWork)
	}
	if hasID(ownerWL.RecentWork, c1434.ID) {
		t.Fatalf("assignee recent_work must NOT contain non-final %s, got %+v", c1434.ID, ownerWL.RecentWork)
	}
	if !hasID(qaWL.RecentWork, c1434.ID) {
		t.Fatalf("peer collaborator release-qa recent_work MUST retain %s, got %+v", c1434.ID, qaWL.RecentWork)
	}

	// Scenario B (CASE-NERV-1449): current assignee queued only; prior assignee / auto_pr excluded from recent_work.
	coreWL, ok := bySeat["core-system"]
	if !ok {
		t.Fatalf("missing core-system workload")
	}
	uiWL, ok := bySeat["ui-ux"]
	if !ok {
		t.Fatalf("missing ui-ux workload")
	}
	if !hasID(coreWL.UpcomingWork, cParent.ID) {
		t.Fatalf("core-system upcoming_work must contain %s, got %+v", cParent.ID, coreWL.UpcomingWork)
	}
	if hasID(coreWL.RecentWork, cParent.ID) {
		t.Fatalf("core-system recent_work must NOT contain non-final %s, got %+v", cParent.ID, coreWL.RecentWork)
	}
	if hasID(uiWL.RecentWork, cParent.ID) {
		t.Fatalf("ui-ux recent_work must NOT contain non-final %s from non-peer outputs, got %+v", cParent.ID, uiWL.RecentWork)
	}
	if hasID(uiWL.UpcomingWork, cParent.ID) {
		t.Fatalf("ui-ux upcoming_work must NOT contain unassigned %s, got %+v", cParent.ID, uiWL.UpcomingWork)
	}
	if !hasID(uiWL.RecentWork, cPeer.ID) {
		t.Fatalf("ui-ux recent_work must contain finalized peer child %s, got %+v", cPeer.ID, uiWL.RecentWork)
	}
	if uiWL.CasesCount7d < 2 {
		t.Fatalf("ui-ux cases_count_7d should still credit historical work on both cases, got %d", uiWL.CasesCount7d)
	}
}
