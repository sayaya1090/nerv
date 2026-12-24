package web

import (
	"errors"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"net/http"
	"strings"
)

func (s *Server) handleSyncCaseIssues(w http.ResponseWriter, r *http.Request) {
	caseID := strings.TrimSpace(r.PathValue("caseID"))
	if !s.allowCaseWork(w, r, caseID) {
		return
	}
	if caseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing caseID")
		return
	}
	if err := s.svc.SyncLinkedIssuesForVerifiedCase(r.Context(), caseID); err != nil {
		status := http.StatusInternalServerError
		if strings.Contains(err.Error(), "not found") {
			status = http.StatusNotFound
		} else if strings.Contains(err.Error(), "requires verified or closed case") {
			status = http.StatusConflict
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	s.broadcastSSE(zone.Open)
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"case_id": caseID,
		"synced":  true,
	})
}

func (s *Server) handleTriageIssues(w http.ResponseWriter, r *http.Request) {
	s.serveScopedIssuesTriage(w, r, nil, nil)
}

func (s *Server) handleProposeIssues(w http.ResponseWriter, r *http.Request) {
	s.serveScopedIssuesPropose(w, r, nil)
}

func (s *Server) handleCloseIssue(w http.ResponseWriter, r *http.Request) {
	issueID := strings.TrimSpace(r.PathValue("issueID"))
	if issueID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing issueID")
		return
	}
	var req struct {
		SeatID       string `json:"seat_id,omitempty"`
		Resolution   string `json:"resolution"`
		Comment      string `json:"comment,omitempty"`
		PushExternal bool   `json:"push_external,omitempty"`
		Connector    string `json:"connector,omitempty"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	res, err := s.svc.CloseIssueWithAgentComment(r.Context(), app.CloseIssueRequest{
		IssueID:      issueID,
		SeatID:       req.SeatID,
		Resolution:   req.Resolution,
		Comment:      req.Comment,
		PushExternal: req.PushExternal,
		Connector:    req.Connector,
	})
	if err != nil {
		status := http.StatusBadRequest
		switch {
		case errors.Is(err, app.ErrOutboundCommentBlocked) || errors.Is(err, app.ErrConnectorCannotCloseIssue):
			status = http.StatusUnprocessableEntity
		case errors.Is(err, app.ErrTierForbidsOpenZone) ||
			errors.Is(err, app.ErrTierForbidsExternalConnect) ||
			errors.Is(err, app.ErrSecurePublicPushBlocked) ||
			errors.Is(err, zone.ErrZoneWriteDownDenied):
			status = http.StatusForbidden
		case errors.Is(err, app.ErrIssueAlreadyFinalized) || errors.Is(err, app.ErrIssueVerificationRequired):
			status = http.StatusConflict
		case errors.Is(err, app.ErrIssueNotFound) || strings.Contains(err.Error(), "not provisioned"):
			status = http.StatusNotFound
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	if res.Issue.Zone == zone.Open {
		s.broadcastSSE(zone.Open)
	}
	writeNoStoreJSON(w, http.StatusOK, res)
}
