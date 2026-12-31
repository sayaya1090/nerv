package web

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func (s *Server) handleTelemetryOrgImpact(w http.ResponseWriter, r *http.Request) {
	z, ok := s.authorizeZoneParam(w, r)
	if !ok {
		return
	}
	wsID := strings.TrimSpace(r.URL.Query().Get("workspace_id"))
	s.serveTelemetryOrgImpact(w, r, z, wsID)
}

func (s *Server) serveWorkspaceOrgImpact(w http.ResponseWriter, r *http.Request, activeWSID string, z zone.Zone) {
	reqWS := strings.TrimSpace(r.URL.Query().Get("workspace_id"))
	if reqWS != "" && reqWS != activeWSID {
		writeJSONError(w, http.StatusForbidden, "workspace_id does not match active workspace scope")
		return
	}
	s.serveTelemetryOrgImpact(w, r, z, activeWSID)
}

func (s *Server) serveTelemetryOrgImpact(w http.ResponseWriter, r *http.Request, z zone.Zone, wsID string) {
	windowDays := 0
	if raw := strings.TrimSpace(r.URL.Query().Get("window_days")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v <= 0 {
			writeJSONError(w, http.StatusBadRequest, "window_days must be a positive integer")
			return
		}
		windowDays = v
	}
	analysis, valid := s.analysisForRequest(w, r, z, wsID)
	if valid == nil {
		return
	}
	report, err := s.svc.EvaluateOrgImpact(r.Context(), app.OrgImpactRequest{Analysis: analysis,
		Zone:        z,
		WorkspaceID: wsID,
		ProvisionID: strings.TrimSpace(r.URL.Query().Get("provision_id")),
		WindowDays:  windowDays,
	})
	if err != nil {
		if analysisError(w, err) {
			return
		}
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !valid() {
		return
	}
	writeNoStoreJSON(w, http.StatusOK, report)
}
