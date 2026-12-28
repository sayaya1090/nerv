package web

import (
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func (s *Server) handleListSchedulerRoutines(w http.ResponseWriter, r *http.Request) {
	z, ok := s.authorizeZoneParam(w, r)
	if !ok {
		return
	}
	seatID := strings.TrimSpace(r.URL.Query().Get("seat_id"))
	workspaceID := strings.TrimSpace(r.URL.Query().Get("workspace_id"))
	st := s.svc.Scheduler().StatusFiltered(z, workspaceID, seatID)
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"zone":      z,
		"scheduler": st,
		"routines":  st.Routines,
	})
}

func (s *Server) handleCreateSchedulerRoutine(w http.ResponseWriter, r *http.Request) {
	var req app.CompanionRoutine
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	rt, err := s.svc.UpsertCompanionRoutine(r.Context(), req)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	if rt.Zone == zone.Open {
		s.broadcastSSE(zone.Open)
	}
	writeNoStoreJSON(w, http.StatusCreated, map[string]any{
		"routine":   rt,
		"scheduler": s.svc.SchedulerStatus(zone.Secure),
	})
}

func (s *Server) handleUpdateSchedulerRoutine(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("routineID"))
	if id == "" {
		writeJSONError(w, http.StatusBadRequest, "routine id is required")
		return
	}
	var payload struct {
		SeatID               string   `json:"seat_id"`
		WorkspaceID          string   `json:"workspace_id"`
		Title                string   `json:"title"`
		Enabled              *bool    `json:"enabled"`
		Schedule             string   `json:"schedule"`
		Prompt               string   `json:"prompt"`
		ArtifactURI          string   `json:"artifact_uri"`
		NotifyOnChange       *bool    `json:"notify_on_change"`
		MaxCostUSD           *float64 `json:"max_cost_usd"`
		MaxTurns             *int     `json:"max_turns"`
		MaxConsecutiveErrors *int     `json:"max_consecutive_errors"`
	}
	if !decodeRequiredJSONBody(w, r, &payload) {
		return
	}

	// Quick enable/disable toggle when only `enabled` is provided.
	if payload.Enabled != nil &&
		strings.TrimSpace(payload.SeatID) == "" &&
		strings.TrimSpace(payload.Title) == "" &&
		strings.TrimSpace(payload.Schedule) == "" &&
		strings.TrimSpace(payload.Prompt) == "" {
		rt, err := s.svc.ToggleCompanionRoutine(id, *payload.Enabled)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.broadcastSSE(zone.Secure)
		if rt.Zone == zone.Open {
			s.broadcastSSE(zone.Open)
		}
		writeNoStoreJSON(w, http.StatusOK, map[string]any{
			"routine":   rt,
			"scheduler": s.svc.SchedulerStatus(zone.Secure),
		})
		return
	}

	in := app.CompanionRoutine{
		ID:          id,
		SeatID:      payload.SeatID,
		WorkspaceID: payload.WorkspaceID,
		Title:       payload.Title,
		Schedule:    payload.Schedule,
		Prompt:      payload.Prompt,
		ArtifactURI: payload.ArtifactURI,
	}
	if payload.Enabled != nil {
		in.Enabled = *payload.Enabled
	}
	if payload.NotifyOnChange != nil {
		in.NotifyOnChange = *payload.NotifyOnChange
	}
	if payload.MaxCostUSD != nil {
		in.MaxCostUSD = *payload.MaxCostUSD
	}
	if payload.MaxTurns != nil {
		in.MaxTurns = *payload.MaxTurns
	}
	if payload.MaxConsecutiveErrors != nil {
		in.MaxConsecutiveErrors = *payload.MaxConsecutiveErrors
	}
	rt, err := s.svc.UpsertCompanionRoutine(r.Context(), in)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	if rt.Zone == zone.Open {
		s.broadcastSSE(zone.Open)
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"routine":   rt,
		"scheduler": s.svc.SchedulerStatus(zone.Secure),
	})
}

func (s *Server) handleDeleteSchedulerRoutine(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("routineID"))
	if id == "" {
		writeJSONError(w, http.StatusBadRequest, "routine id is required")
		return
	}
	if err := s.svc.DeleteCompanionRoutine(id); err != nil {
		writeJSONError(w, http.StatusNotFound, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	s.broadcastSSE(zone.Open)
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"deleted":   true,
		"id":        id,
		"scheduler": s.svc.SchedulerStatus(zone.Secure),
	})
}

func (s *Server) handleRunSchedulerRoutine(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("routineID"))
	if id == "" {
		writeJSONError(w, http.StatusBadRequest, "routine id is required")
		return
	}
	rt, err := s.svc.TriggerRoutineNow(r.Context(), id)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	if rt.Zone == zone.Open {
		s.broadcastSSE(zone.Open)
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"routine":   rt,
		"scheduler": s.svc.SchedulerStatus(zone.Secure),
	})
}

type routineSeatSummary struct {
	DisplayName string    `json:"display_name,omitempty"`
	SeatID      string    `json:"seat_id"`
	Zone        zone.Zone `json:"zone"`
	ArchetypeID string    `json:"archetype_id"`
	Delegate    string    `json:"delegate"`
}

func parseRoutineRunQuery(r *http.Request, forcedWorkspaceID string) app.RoutineRunQuery {
	qv := r.URL.Query()
	wsID := strings.TrimSpace(forcedWorkspaceID)
	if wsID == "" {
		wsID = strings.TrimSpace(qv.Get("workspace_id"))
	}
	limit := 0
	if rawLim := strings.TrimSpace(qv.Get("limit")); rawLim != "" {
		if n, err := strconv.Atoi(rawLim); err == nil && n > 0 {
			limit = n
		}
	}
	return app.RoutineRunQuery{
		WorkspaceID: wsID,
		RoutineID:   strings.TrimSpace(qv.Get("routine_id")),
		SeatID:      strings.TrimSpace(qv.Get("seat_id")),
		Status:      strings.TrimSpace(qv.Get("status")),
		Query:       strings.TrimSpace(qv.Get("q")),
		Range:       strings.TrimSpace(qv.Get("range")),
		Cursor:      strings.TrimSpace(qv.Get("cursor")),
		Limit:       limit,
	}
}

func (s *Server) handleListRoutineRuns(w http.ResponseWriter, r *http.Request) {
	z, ok := s.authorizeZoneParam(w, r)
	if !ok {
		return
	}
	q := parseRoutineRunQuery(r, "")
	page := s.svc.ListRoutineRuns(z, q)
	routines := s.svc.ListCompanionRoutines(z, q.WorkspaceID, "")
	allSeats, _ := s.svc.ListSeats(r.Context(), z)
	seats := buildScopedSeatSummaries(allSeats, z, nil)
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"zone":        z,
		"runs":        page.Runs,
		"total":       page.Total,
		"next_cursor": page.NextCursor,
		"routines":    routines,
		"seats":       seats,
	})
}

func (s *Server) handleGetRoutineRun(w http.ResponseWriter, r *http.Request) {
	z, ok := s.authorizeZoneParam(w, r)
	if !ok {
		return
	}
	runID := strings.TrimSpace(r.PathValue("runID"))
	if runID == "" {
		writeJSONError(w, http.StatusBadRequest, "run_id is required")
		return
	}
	rec, found := s.svc.GetRoutineRun(z, runID)
	if !found {
		writeJSONError(w, http.StatusNotFound, "routine run not found")
		return
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"zone": z,
		"run":  rec,
	})
}

func (s *Server) serveWorkspaceRoutineRuns(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	ws, ok := s.requireWorkspace(w, wc.current.ID, "workspace not found")
	if !ok {
		return
	}
	q := parseRoutineRunQuery(r, wc.current.ID)
	if q.SeatID != "" && !slices.Contains(ws.Seats, q.SeatID) {
		writeJSONError(w, http.StatusNotFound, "seat not found in workspace")
		return
	}
	page := s.svc.ListRoutineRuns(wc.zone, q)
	routines := s.svc.ListCompanionRoutines(wc.zone, wc.current.ID, "")
	allSeats, _ := s.svc.ListSeats(r.Context(), wc.zone)
	allowed := make(map[string]bool, len(ws.Seats))
	for _, sid := range ws.Seats {
		allowed[sid] = true
	}
	seats := buildScopedSeatSummaries(allSeats, wc.zone, allowed)
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"zone":         wc.zone,
		"workspace_id": wc.current.ID,
		"runs":         page.Runs,
		"total":        page.Total,
		"next_cursor":  page.NextCursor,
		"routines":     routines,
		"seats":        seats,
	})
}

func (s *Server) serveWorkspaceRoutineRunDetail(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	ws, ok := s.requireWorkspace(w, wc.current.ID, "workspace not found")
	if !ok {
		return
	}
	runID := strings.TrimSpace(strings.TrimPrefix(r.URL.Path, "/api/routines/runs/"))
	if idx := strings.IndexByte(runID, '/'); idx >= 0 {
		runID = runID[:idx]
	}
	if runID == "" {
		writeJSONError(w, http.StatusBadRequest, "run_id is required")
		return
	}
	rec, found := s.svc.GetRoutineRun(wc.zone, runID)
	if !found {
		writeJSONError(w, http.StatusNotFound, "routine run not found")
		return
	}
	if rec.WorkspaceID != "" {
		if rec.WorkspaceID != wc.current.ID {
			writeJSONError(w, http.StatusNotFound, "routine run not found")
			return
		}
	} else if !slices.Contains(ws.Seats, rec.SeatID) {
		writeJSONError(w, http.StatusNotFound, "routine run not found")
		return
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"zone":         wc.zone,
		"workspace_id": wc.current.ID,
		"run":          rec,
	})
}
