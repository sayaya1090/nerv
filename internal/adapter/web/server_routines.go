package web

import (
	"net/http"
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
	SeatID      string    `json:"seat_id"`
	Zone        zone.Zone `json:"zone"`
	ArchetypeID string    `json:"archetype_id"`
	Delegate    string    `json:"delegate"`
}
