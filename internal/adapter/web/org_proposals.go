package web

import (
	"errors"
	"net/http"
	"strings"

	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func (s *Server) registerOrgOptimizationRoutes() {
	s.mux.HandleFunc("POST /api/org-optimization/diagnose", s.handleOrgOptDiagnose)
	s.mux.HandleFunc("GET /api/org-optimization/proposals", s.handleOrgOptListProposals)
	s.mux.HandleFunc("POST /api/org-optimization/proposals", s.handleOrgOptCreateProposal)
	s.mux.HandleFunc("POST /api/org-optimization/proposals/{proposalID}/decide", s.handleOrgOptDecideProposal)
}

func (s *Server) serveWorkspaceOrgOpt(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) bool {
	p := r.URL.Path
	switch {
	case r.Method == http.MethodPost && p == "/api/org-optimization/diagnose":
		s.handleOrgOptDiagnoseScoped(w, r, wc.zone, wc.current.ID)
		return true
	case r.Method == http.MethodGet && p == "/api/org-optimization/proposals":
		s.handleOrgOptListProposalsScoped(w, r, wc.zone, wc.current.ID)
		return true
	case r.Method == http.MethodPost && p == "/api/org-optimization/proposals":
		if wc.current.Role == "viewer" {
			writeJSONError(w, http.StatusForbidden, "workspace operator or admin required")
			return true
		}
		s.handleOrgOptCreateProposalScoped(w, r, wc.zone, wc.current.ID, s.webActorID(r))
		return true
	case r.Method == http.MethodPost && strings.HasPrefix(p, "/api/org-optimization/proposals/") && strings.HasSuffix(p, "/decide"):
		propID := strings.TrimSuffix(strings.TrimPrefix(p, "/api/org-optimization/proposals/"), "/decide")
		if wc.current.Role == "viewer" {
			writeJSONError(w, http.StatusForbidden, "workspace operator or admin required")
			return true
		}
		s.handleOrgOptDecideProposalScoped(w, r, wc.zone, wc.current.ID, propID, wc.nodeAdmin)
		return true
	case r.Method == http.MethodPost && strings.HasPrefix(p, "/api/org-optimization/proposals/") && strings.HasSuffix(p, "/provision"):
		propID := strings.TrimSuffix(strings.TrimPrefix(p, "/api/org-optimization/proposals/"), "/provision")
		s.handleOrgOptProvisionScoped(w, r, wc.zone, wc.current.ID, propID, wc.nodeAdmin)
		return true
	case r.Method == http.MethodGet && p == "/api/org-optimization/provisions":
		s.handleOrgOptListProvisionsScoped(w, r, wc.zone, wc.current.ID)
		return true
	}
	return false
}

func (s *Server) handleOrgOptDiagnose(w http.ResponseWriter, r *http.Request) {
	z, ok := s.authorizeZoneParam(w, r)
	if !ok {
		return
	}
	wsID := strings.TrimSpace(r.URL.Query().Get("workspace_id"))
	if wsID == "" {
		wsID = strings.TrimSpace(r.URL.Query().Get("ws"))
	}
	s.handleOrgOptDiagnoseScoped(w, r, z, wsID)
}

func (s *Server) handleOrgOptDiagnoseScoped(w http.ResponseWriter, r *http.Request, z zone.Zone, forcedWorkspaceID string) {
	var body struct {
		Zone        string   `json:"zone"`
		WorkspaceID string   `json:"workspace_id"`
		RepoIDs     []string `json:"repo_ids"`
		WindowDays  int      `json:"window_days"`
		MinSamples  int      `json:"min_samples"`
		UseJudge    *bool    `json:"use_judge"`
	}
	if err := decodeOptionalJSONBody(w, r, &body); err != nil {
		return
	}
	if body.Zone != "" && zone.Zone(body.Zone) != z {
		if s.authenticate(r) != privSecureManager && zone.Zone(body.Zone) == zone.Secure {
			writeJSONError(w, http.StatusForbidden, "secure zone access denied")
			return
		}
		if zone.Zone(body.Zone).Valid() {
			z = zone.Zone(body.Zone)
		}
	}
	wsID := forcedWorkspaceID
	if wsID == "" {
		wsID = strings.TrimSpace(body.WorkspaceID)
	}
	res, err := s.svc.DiagnoseOrgOptimization(r.Context(), app.OrgDiagnosisRequest{
		Zone:        z,
		WorkspaceID: wsID,
		RepoIDs:     body.RepoIDs,
		WindowDays:  body.WindowDays,
		MinSamples:  body.MinSamples,
		UseJudge:    body.UseJudge,
	})
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeNoStoreJSON(w, http.StatusOK, res)
}

func (s *Server) handleOrgOptListProposals(w http.ResponseWriter, r *http.Request) {
	z, ok := s.authorizeZoneParam(w, r)
	if !ok {
		return
	}
	wsID := strings.TrimSpace(r.URL.Query().Get("workspace_id"))
	if wsID == "" {
		wsID = strings.TrimSpace(r.URL.Query().Get("ws"))
	}
	s.handleOrgOptListProposalsScoped(w, r, z, wsID)
}

func (s *Server) handleOrgOptListProposalsScoped(w http.ResponseWriter, r *http.Request, z zone.Zone, wsID string) {
	includeClosed := r.URL.Query().Get("include_closed") == "1" || r.URL.Query().Get("include_closed") == "true"
	list, err := s.svc.ListOrgProposals(r.Context(), z, wsID, includeClosed)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"zone":         z,
		"workspace_id": wsID,
		"proposals":    list,
	})
}

func (s *Server) handleOrgOptCreateProposal(w http.ResponseWriter, r *http.Request) {
	if s.authenticate(r) != privSecureManager {
		writeJSONError(w, http.StatusForbidden, "secure manager required")
		return
	}
	z := zone.Zone(strings.TrimSpace(r.URL.Query().Get("zone")))
	if !z.Valid() {
		z = zone.Secure
	}
	s.handleOrgOptCreateProposalScoped(w, r, z, "", s.webActorID(r))
}

func (s *Server) handleOrgOptCreateProposalScoped(w http.ResponseWriter, r *http.Request, z zone.Zone, forcedWorkspaceID, actor string) {
	var req app.CreateOrgProposalRequest
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	if req.Scope.Zone == "" {
		req.Scope.Zone = z
	}
	if forcedWorkspaceID != "" {
		req.Scope.WorkspaceID = forcedWorkspaceID
		req.Scope.Zone = z
		req.ExpectedWorkspaceID = forcedWorkspaceID
	}
	req.CreatedBy = strings.TrimSpace(actor)
	prop, err := s.svc.CreateOrReviseOrgProposal(r.Context(), req)
	if err != nil {
		status := http.StatusBadRequest
		switch {
		case errors.Is(err, app.ErrOrgProposalScopeDenied):
			status = http.StatusForbidden
		case errors.Is(err, app.ErrOrgProposalCooldownActive), errors.Is(err, app.ErrOrgProposalRejectedGuard), errors.Is(err, port.ErrLedgerSeqConflict):
			status = http.StatusConflict
		}
		writeJSONError(w, status, err.Error())
		return
	}
	writeNoStoreJSON(w, http.StatusCreated, prop)
}

func (s *Server) handleOrgOptDecideProposal(w http.ResponseWriter, r *http.Request) {
	isNodeAdmin := s.authenticate(r) == privSecureManager
	if !isNodeAdmin {
		writeJSONError(w, http.StatusForbidden, "node administrator required")
		return
	}
	z := zone.Zone(strings.TrimSpace(r.URL.Query().Get("zone")))
	if !z.Valid() {
		z = zone.Secure
	}
	propID := strings.TrimSpace(r.PathValue("proposalID"))
	s.handleOrgOptDecideProposalScoped(w, r, z, "", propID, true)
}

func (s *Server) handleOrgOptDecideProposalScoped(w http.ResponseWriter, r *http.Request, z zone.Zone, forcedWorkspaceID, propID string, isNodeAdmin bool) {
	var body struct {
		Zone               string `json:"zone"`
		Action             string `json:"action"`
		Reason             string `json:"reason"`
		ExpectedVersion    int    `json:"expected_version"`
		ExpectedConfigHash string `json:"expected_config_hash"`
		TargetNode         string `json:"target_node"`
		CooldownDays       *int   `json:"cooldown_days"`
	}
	if !decodeRequiredJSONBody(w, r, &body) {
		return
	}
	if forcedWorkspaceID == "" && body.Zone != "" && zone.Zone(body.Zone).Valid() {
		z = zone.Zone(body.Zone)
	}
	action := strings.ToLower(strings.TrimSpace(body.Action))
	// RBAC: seat provisioning and zone R&R changes may ONLY be approved by a node administrator.
	if action == "approve" && !isNodeAdmin {
		writeJSONError(w, http.StatusForbidden, "node administrator required to approve seat provisioning or zone R&R changes")
		return
	}
	actor := s.webActorID(r)
	cooldownDays := 0
	cooldownSet := false
	if body.CooldownDays != nil {
		cooldownDays = *body.CooldownDays
		cooldownSet = true
	}
	decided, err := s.svc.DecideOrgProposal(r.Context(), app.DecideOrgProposalRequest{
		Zone:                z,
		ExpectedWorkspaceID: forcedWorkspaceID,
		ProposalID:          propID,
		Action:              action,
		Actor:               actor,
		Reason:              body.Reason,
		ExpectedVersion:     body.ExpectedVersion,
		ExpectedConfigHash:  body.ExpectedConfigHash,
		TargetNode:          body.TargetNode,
		CooldownDays:        cooldownDays,
		CooldownDaysSet:     cooldownSet,
	})
	if err != nil {
		status := http.StatusBadRequest
		switch {
		case errors.Is(err, app.ErrOrgProposalScopeDenied):
			status = http.StatusForbidden
		case errors.Is(err, app.ErrOrgProposalNotFound):
			status = http.StatusNotFound
		case errors.Is(err, app.ErrStaleProposalApproval), errors.Is(err, app.ErrOrgProposalNotApprovable), errors.Is(err, port.ErrLedgerSeqConflict):
			status = http.StatusConflict
		}
		writeJSONError(w, status, err.Error())
		return
	}
	resp := struct {
		app.OrgProposal
		Provision      *app.OrgProvisionRecord `json:"provision,omitempty"`
		ProvisionError string                  `json:"provision_error,omitempty"`
	}{
		OrgProposal: decided,
	}
	// When an admin approves a local provision_seat proposal from /inbox, immediately trigger
	// the ledger-backed 4-step provisioning pipeline instead of leaving it unstarted.
	if action == "approve" && decided.ActionKind == app.OrgActionProvisionSeat {
		provRec, pErr := s.svc.ExecuteApprovedOrgProposal(r.Context(), z, decided.ProposalID, decided.Version, actor, s.orgProvisionHooks())
		if provRec.ProvisionID != "" {
			resp.Provision = &provRec
		}
		if pErr != nil {
			resp.ProvisionError = pErr.Error()
		}
	}
	s.broadcastSSE(z)
	writeNoStoreJSON(w, http.StatusOK, resp)
}
