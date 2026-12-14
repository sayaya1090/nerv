package web

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/adapter/config"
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

type orgProvisionTriggerBody struct {
	Zone            zone.Zone `json:"zone"`
	ApprovedVersion int       `json:"approved_version"`
}

func (s *Server) handleOrgOptProvision(w http.ResponseWriter, r *http.Request) {
	if s.authenticate(r) != privSecureManager {
		writeJSONError(w, http.StatusForbidden, "node administrator required for local seat provisioning")
		return
	}
	var body orgProvisionTriggerBody
	if !decodeRequiredJSONBody(w, r, &body) {
		return
	}
	proposalID := strings.TrimSpace(r.PathValue("proposalID"))
	if proposalID == "" {
		writeJSONError(w, http.StatusBadRequest, "proposalID is required")
		return
	}
	z := body.Zone
	if !z.Valid() {
		z = zone.Secure
	}
	rec, err := s.svc.ExecuteApprovedOrgProposal(r.Context(), z, proposalID, body.ApprovedVersion, s.webActorID(r), s.orgProvisionHooks())
	if err != nil {
		status := http.StatusBadRequest
		switch {
		case errors.Is(err, app.ErrOrgProposalNotFound):
			status = http.StatusNotFound
		case errors.Is(err, app.ErrRemoteNodeProvisionDenied):
			status = http.StatusForbidden
		case errors.Is(err, app.ErrOrgProposalNotApproved),
			errors.Is(err, app.ErrStaleProposalApproval),
			errors.Is(err, app.ErrProvisionConfigConflict),
			errors.Is(err, app.ErrProvisionSeatIDConflict),
			errors.Is(err, app.ErrProvisionInProgress):
			status = http.StatusConflict
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.broadcastSSE(z)
	writeNoStoreJSON(w, http.StatusOK, rec)
}

// RecoverPendingOrgProvisions automatically resumes any recoverable incomplete org provisioning
// runs recorded in global.jsonl when nerv-web starts up.
func (s *Server) RecoverPendingOrgProvisions(ctx context.Context) {
	recovered, err := s.svc.RecoverIncompleteOrgProvisions(ctx, s.orgProvisionHooks())
	if err != nil {
		log.Printf("warn: RecoverPendingOrgProvisions: %v", err)
	}
	for _, r := range recovered {
		s.broadcastSSE(r.Zone)
	}
}

func (s *Server) orgProvisionHooks() app.OrgProvisionHooks {
	return app.OrgProvisionHooks{
		PersistWorkspaceSeat: func(_ context.Context, workspaceID, seatID string) error {
			return s.persistWorkspaceSeatInConfig(workspaceID, seatID)
		},
		NotifyRoleChange: func(_ context.Context, z zone.Zone, _ string, _ string) error {
			s.broadcastSSE(z)
			return nil
		},
	}
}

// persistWorkspaceSeatInConfig atomically persists a newly provisioned seat into [workspaces.<id>.seats]
// in nerv.toml so workspace assignments survive server restarts.
func (s *Server) persistWorkspaceSeatInConfig(workspaceID, seatID string) error {
	cleanWS := strings.TrimSpace(workspaceID)
	cleanSeat := strings.TrimSpace(seatID)
	if cleanWS == "" || cleanSeat == "" {
		return nil
	}
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	path := s.effectiveConfigPath()
	if strings.TrimSpace(path) == "" {
		return nil
	}
	cfg, err := config.Load(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("load config for workspace seat persistence: %w", err)
	}
	if cfg == nil || cfg.Workspaces == nil {
		return fmt.Errorf("%w: %q", app.ErrProvisionWorkspaceNotFound, cleanWS)
	}
	ws, ok := cfg.Workspaces[cleanWS]
	if !ok {
		return fmt.Errorf("%w: %q", app.ErrProvisionWorkspaceNotFound, cleanWS)
	}
	if slices.Contains(ws.Seats, cleanSeat) {
		return nil
	}
	ws.Seats = append(ws.Seats, cleanSeat)
	cfg.Workspaces[cleanWS] = ws
	if err := config.SaveAtomic(path, cfg); err != nil {
		return fmt.Errorf("save config for workspace seat persistence: %w", err)
	}
	s.svc.WithWorkspaces(cfg.Workspaces)
	return nil
}
