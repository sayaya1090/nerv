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
	"time"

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
	wsID := strings.TrimSpace(r.URL.Query().Get("workspace_id"))
	if wsID == "" {
		wsID = strings.TrimSpace(r.URL.Query().Get("ws"))
	}
	s.handleOrgOptListProvisionsScoped(w, r, z, wsID)
}

func (s *Server) handleOrgOptListProvisionsScoped(w http.ResponseWriter, r *http.Request, z zone.Zone, forcedWorkspaceID string) {
	list, err := s.svc.ListOrgProvisions(r.Context(), z)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if forcedWorkspaceID != "" {
		filtered := make([]app.OrgProvisionRecord, 0, len(list))
		for _, rec := range list {
			if s.provisionBelongsToWorkspace(r.Context(), z, rec, forcedWorkspaceID) {
				filtered = append(filtered, rec)
			}
		}
		list = filtered
	}
	if list == nil {
		list = []app.OrgProvisionRecord{}
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"zone":       z,
		"provisions": list,
	})
}

type inboxOrgProvisionCard struct {
	ProvisionID     string    `json:"provision_id"`
	ProposalID      string    `json:"proposal_id"`
	ApprovedVersion int       `json:"approved_version"`
	Zone            zone.Zone `json:"zone"`
	SeatID          string    `json:"seat_id"`
	State           string    `json:"state"`
	FailedStep      string    `json:"failed_step,omitempty"`
	LastError       string    `json:"last_error,omitempty"`
	Recoverable     bool      `json:"recoverable"`
}

func (s *Server) provisionBelongsToWorkspace(ctx context.Context, z zone.Zone, rec app.OrgProvisionRecord, wsID string) bool {
	if wsID == "" {
		return true
	}
	if slices.Contains(rec.WorkspaceIDs, wsID) {
		return true
	}
	if rec.ApprovedSnapshot != nil && slices.Contains(rec.ApprovedSnapshot.WorkspaceIDs, wsID) {
		return true
	}
	if rec.ProposalID != "" {
		if prop, err := s.svc.GetOrgProposal(ctx, z, rec.ProposalID); err == nil {
			if strings.TrimSpace(prop.Scope.WorkspaceID) == wsID || slices.Contains(prop.ProposedConfig.WorkspaceIDs, wsID) {
				return true
			}
		}
	}
	return false
}

// inboxOrgProvisionsForWorkspace returns minimal, workspace-isolated recovery cards for /api/inbox,
// stripping ApprovedSnapshot and all cross-workspace provisioning records.
func (s *Server) inboxOrgProvisionsForWorkspace(ctx context.Context, z zone.Zone, wsID string) []inboxOrgProvisionCard {
	list, err := s.svc.ListOrgProvisions(ctx, z)
	if err != nil {
		return []inboxOrgProvisionCard{}
	}
	out := make([]inboxOrgProvisionCard, 0, len(list))
	for _, rec := range list {
		if rec.State == app.OrgProvisionStateCompleted {
			continue
		}
		if wsID != "" && !s.provisionBelongsToWorkspace(ctx, z, rec, wsID) {
			continue
		}
		out = append(out, inboxOrgProvisionCard{
			ProvisionID:     rec.ProvisionID,
			ProposalID:      rec.ProposalID,
			ApprovedVersion: rec.ApprovedVersion,
			Zone:            rec.Zone,
			SeatID:          rec.SeatID,
			State:           rec.State,
			FailedStep:      rec.FailedStep,
			LastError:       rec.LastError,
			Recoverable:     rec.Recoverable,
		})
	}
	return out
}

type orgProvisionTriggerBody struct {
	Zone            zone.Zone `json:"zone"`
	ApprovedVersion int       `json:"approved_version"`
}

func (s *Server) handleOrgOptProvision(w http.ResponseWriter, r *http.Request) {
	isNodeAdmin := s.authenticate(r) == privSecureManager
	proposalID := strings.TrimSpace(r.PathValue("proposalID"))
	s.handleOrgOptProvisionScoped(w, r, "", "", proposalID, isNodeAdmin)
}

func (s *Server) handleOrgOptProvisionScoped(w http.ResponseWriter, r *http.Request, forcedZone zone.Zone, forcedWorkspaceID, proposalID string, isNodeAdmin bool) {
	if !isNodeAdmin {
		writeJSONError(w, http.StatusForbidden, "node administrator required for local seat provisioning")
		return
	}
	var body orgProvisionTriggerBody
	if !decodeRequiredJSONBody(w, r, &body) {
		return
	}
	proposalID = strings.TrimSpace(proposalID)
	if proposalID == "" {
		writeJSONError(w, http.StatusBadRequest, "proposalID is required")
		return
	}
	z := forcedZone
	if !z.Valid() {
		z = body.Zone
	}
	if !z.Valid() {
		z = zone.Secure
	}
	if forcedWorkspaceID != "" {
		prop, err := s.svc.GetOrgProposal(r.Context(), z, proposalID)
		if err != nil {
			if errors.Is(err, app.ErrOrgProposalNotFound) {
				writeJSONError(w, http.StatusNotFound, err.Error())
				return
			}
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		if strings.TrimSpace(prop.Scope.WorkspaceID) != forcedWorkspaceID && !slices.Contains(prop.ProposedConfig.WorkspaceIDs, forcedWorkspaceID) {
			writeJSONError(w, http.StatusForbidden, app.ErrOrgProposalScopeDenied.Error())
			return
		}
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
			errors.Is(err, app.ErrOrgProposalNotProvisionable),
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
// runs (and approved-but-unstarted provision_seat proposals) recorded in global.jsonl.
func (s *Server) RecoverPendingOrgProvisions(ctx context.Context) {
	recovered, err := s.svc.RecoverIncompleteOrgProvisions(ctx, s.orgProvisionHooks())
	if err != nil {
		log.Printf("warn: RecoverPendingOrgProvisions: %v", err)
	}
	for _, r := range recovered {
		s.broadcastSSE(r.Zone)
	}
}

// StartOrgProvisionRecoveryLoop runs startup recovery immediately and then periodically re-checks
// so provisions blocked by a still-valid crash lease (e.g. fast restart within the 5-minute lease)
// are automatically resumed as soon as the lease expires.
func (s *Server) StartOrgProvisionRecoveryLoop(ctx context.Context, interval time.Duration) {
	s.RecoverPendingOrgProvisions(ctx)
	if interval <= 0 {
		interval = 30 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.RecoverPendingOrgProvisions(ctx)
		}
	}
}

func (s *Server) orgProvisionHooks() app.OrgProvisionHooks {
	return app.OrgProvisionHooks{
		PersistWorkspaceSeat: func(ctx context.Context, workspaceID, seatID string) error {
			return s.persistWorkspaceSeatInConfig(ctx, workspaceID, seatID)
		},
		NotifyRoleChange: func(_ context.Context, z zone.Zone, _ string, _ string) error {
			s.broadcastSSE(z)
			return nil
		},
	}
}

// persistWorkspaceSeatInConfig atomically persists a newly provisioned seat into [workspaces.<id>.seats]
// in nerv.toml so workspace assignments survive server restarts.
func (s *Server) persistWorkspaceSeatInConfig(ctx context.Context, workspaceID, seatID string) error {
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
	if err := context.Cause(ctx); err != nil {
		return err
	}
	if err := config.SaveAtomic(path, cfg); err != nil {
		return fmt.Errorf("save config for workspace seat persistence: %w", err)
	}
	s.svc.WithWorkspaces(cfg.Workspaces)
	return nil
}
