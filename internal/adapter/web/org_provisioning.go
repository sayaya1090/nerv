package web

import (
	"errors"
	"net/http"
	"strings"

	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func (s *Server) registerOrgProvisionRoutes() {
	s.mux.HandleFunc("POST /api/org-optimization/proposals/{proposalID}/provision", s.handleOrgOptProvision)
	s.mux.HandleFunc("GET /api/org-optimization/provisions", s.handleOrgOptListProvisions)
}

func (s *Server) handleOrgOptListProvisions(w http.ResponseWriter, r *http.Request) {
	z, ok := s.authorizeZoneParam(w, r)
	if !ok {
		return
	}
	list, err := s.svc.ListOrgProvisions(r.Context(), z)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"zone":       z,
		"provisions": list,
	})
}

func (s *Server) handleOrgOptProvision(w http.ResponseWriter, r *http.Request) {
	if s.authenticate(r) != privSecureManager {
		writeJSONError(w, http.StatusForbidden, "node administrator required for local seat provisioning")
		return
	}
	var req app.OrgProvisionRequest
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	if req.ProposalID == "" {
		req.ProposalID = strings.TrimSpace(r.PathValue("proposalID"))
	}
	if !req.Zone.Valid() {
		req.Zone = zone.Secure
	}
	if req.Actor == "" {
		req.Actor = "node_admin"
	}
	rec, err := s.svc.ExecuteOrRecoverOrgProvision(r.Context(), req)
	if err != nil {
		status := http.StatusBadRequest
		switch {
		case errors.Is(err, app.ErrRemoteNodeProvisionDenied):
			status = http.StatusForbidden
		case errors.Is(err, app.ErrProvisionConfigConflict), errors.Is(err, app.ErrProvisionSeatIDConflict), errors.Is(err, app.ErrProvisionInProgress):
			status = http.StatusConflict
		}
		writeJSONError(w, status, err.Error())
		return
	}
	writeNoStoreJSON(w, http.StatusOK, rec)
}
