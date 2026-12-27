package web

import (
	"errors"
	"net/http"

	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func (s *Server) findActiveRunByID(runID string) (app.ActiveRunInfo, bool) {
	id := strings.TrimSpace(runID)
	if id == "" {
		return app.ActiveRunInfo{}, false
	}
	for _, run := range s.svc.ListActiveRuns(zone.Secure) {
		if run.Zone == zone.Secure && run.Mode != "pipeline" && run.RunID == id && (run.CaseID != "" || run.Mode == "consult") {
			return run, true
		}
	}
	return app.ActiveRunInfo{}, false
}

func (s *Server) authorizeRunScope(w http.ResponseWriter, r *http.Request, run app.ActiveRunInfo) (wsID, allowedPrivate string, ok bool) {
	wsID = strings.TrimSpace(r.Header.Get("X-Nerv-Workspace"))
	z, ok := s.authorizeZoneParam(w, r)
	if !ok {
		return "", "", false
	}
	st, exists := s.lookupSeatInZone(r, z, run.SeatID)
	valid := exists && st.Zone == run.Zone && s.controlScope(r, z, run.SeatID, run.SessionID) && run.WorkspaceID == wsID
	if run.CaseID != "" {
		c, err := s.svc.LoadCase(r.Context(), run.CaseID)
		valid = valid && err == nil && c != nil && c.WorkspaceID == wsID && c.Zone == z
	}
	if !valid {
		writeJSONError(w, 404, "active run not found")
		return "", "", false
	}
	return wsID, userDockSessionID(r, wsID), true
}

func (s *Server) handleInterruptRun(w http.ResponseWriter, r *http.Request) {
	runID := strings.TrimSpace(r.PathValue("runID"))
	if runID == "" {
		writeJSONError(w, http.StatusBadRequest, "runID is required")
		return
	}
	var req struct {
		Reason string `json:"reason,omitempty"`
	}
	if err := decodeOptionalJSONBody(w, r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	run, found := s.findActiveRunByID(runID)
	if !found {
		writeJSONError(w, http.StatusNotFound, "active run not found")
		return
	}
	wsID, allowedPrivate, ok := s.authorizeRunScope(w, r, run)
	if !ok {
		return
	}
	nowISO := time.Now().UTC().Format(time.RFC3339)
	if run.CaseID != "" {
		res, err := s.svc.SteerCase(r.Context(), app.SteerCaseRequest{
			CaseID:        run.CaseID,
			RunID:         run.RunID,
			SeatID:        run.SeatID,
			SessionID:     run.SessionID,
			Action:        "interrupt",
			OnlyTargetRun: true,
		})
		if err != nil {
			status := http.StatusBadRequest
			if errors.Is(err, app.ErrInterruptUnconfirmed) {
				status = http.StatusConflict
			}
			writeJSONError(w, status, err.Error())
			return
		}
		if res.InterruptedCount != 1 {
			writeJSONError(w, 409, "interrupt not confirmed")
			return
		}
		s.broadcastSSE(zone.Secure)
		writeNoStoreJSON(w, http.StatusOK, map[string]any{
			"run_id":         run.RunID,
			"case_id":        run.CaseID,
			"seat_id":        run.SeatID,
			"interrupted":    true,
			"reason":         strings.TrimSpace(req.Reason),
			"interrupted_at": nowISO,
			"result":         res,
		})
		return
	}
	res, err := s.svc.CancelSeatRun(r.Context(), zone.Secure, app.CancelSeatRunRequest{
		SeatID:                run.SeatID,
		RunID:                 run.RunID,
		SessionID:             run.SessionID,
		WorkspaceID:           wsID,
		AllowedPrivateSession: allowedPrivate,
	})
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, app.ErrTierForbidsOpenZone) || errors.Is(err, zone.ErrZoneWriteDownDenied) {
			status = http.StatusForbidden
		} else if errors.Is(err, app.ErrInterruptUnconfirmed) {
			status = http.StatusConflict
		} else if strings.Contains(err.Error(), "not provisioned") {
			status = http.StatusNotFound
		}
		writeJSONError(w, status, err.Error())
		return
	}
	if res.InterruptedCount != 1 {
		writeJSONError(w, 409, "interrupt not confirmed")
		return
	}
	s.broadcastSSE(zone.Secure)
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"run_id":            run.RunID,
		"seat_id":           run.SeatID,
		"session_id":        run.SessionID,
		"interrupted":       true,
		"interrupted_count": res.InterruptedCount,
		"reason":            strings.TrimSpace(req.Reason),
		"interrupted_at":    nowISO,
	})
}

func (s *Server) handleSteerRun(w http.ResponseWriter, r *http.Request) {
	runID := strings.TrimSpace(r.PathValue("runID"))
	if runID == "" {
		writeJSONError(w, http.StatusBadRequest, "runID is required")
		return
	}
	var req struct {
		Directive    string `json:"directive"`
		PinToDossier bool   `json:"pin_to_dossier,omitempty"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	directive := strings.TrimSpace(req.Directive)
	if directive == "" {
		writeJSONError(w, http.StatusBadRequest, "directive is required")
		return
	}
	run, found := s.findActiveRunByID(runID)
	if !found {
		writeJSONError(w, http.StatusConflict, "the selected run is no longer active")
		return
	}
	_, _, ok := s.authorizeRunScope(w, r, run)
	if !ok {
		return
	}
	if run.CaseID != "" {
		res, err := s.svc.SteerCase(r.Context(), app.SteerCaseRequest{
			RequireActiveRun: true,
			CaseID:           run.CaseID,
			RunID:            run.RunID,
			SeatID:           run.SeatID,
			SessionID:        run.SessionID,
			Action:           "nudge",
			Directive:        directive,
			PinToDossier:     req.PinToDossier,
		})
		if err != nil {
			if errors.Is(err, app.ErrSteeringRunEnded) {
				writeJSONError(w, 409, "run ended")
				return
			}
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.broadcastSSE(zone.Secure)
		delivery := res.Entry.DeliveryStatus
		writeNoStoreJSON(w, http.StatusOK, map[string]any{
			"run_id":          run.RunID,
			"case_id":         run.CaseID,
			"seat_id":         run.SeatID,
			"session_id":      run.SessionID,
			"delivery_status": delivery,
			"fallback_queued": delivery == "registered" || delivery == "queued",
			"entry":           res.Entry,
		})
		return
	}
	if !s.svc.QueueDockDirective(run, directive) {
		writeJSONError(w, http.StatusConflict, "cannot queue directive for this conversation")
		return
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"run_id":          run.RunID,
		"seat_id":         run.SeatID,
		"session_id":      run.SessionID,
		"delivery_status": "queued_next_turn",
		"fallback_queued": true,
		"directive":       directive,
	})
}
