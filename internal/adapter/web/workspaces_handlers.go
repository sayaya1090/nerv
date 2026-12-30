package web

import (
	"bytes"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

type workspaceRequestContext struct {
	session   *loginSession
	nodeAdmin bool
	current   workspaceChoice
	choices   []workspaceChoice
	zone      zone.Zone
	pattern   string
}

func (wc workspaceRequestContext) role() WorkspaceRole { return WorkspaceRole(wc.current.Role) }
func (wc workspaceRequestContext) canOperate() bool    { return wc.role().Allows(WorkspaceRoleOperator) }
func (wc workspaceRequestContext) isAdmin() bool       { return wc.role().Allows(WorkspaceRoleAdmin) }
func (wc workspaceRequestContext) isSecure() bool      { return wc.zone == zone.Secure }

// enforceWorkspaceRoutePolicy centrally enforces declarative RouteSpec.MinWorkspaceRole
// and RouteSpec.EffectiveWorkspaceZoneScope before any workspace handler executes.
func (s *Server) enforceWorkspaceRoutePolicy(w http.ResponseWriter, wc workspaceRequestContext, spec RouteSpec) bool {
	if !wc.role().Allows(spec.MinWorkspaceRole) {
		if spec.Path == "/api/releases/{releaseID}/rollback" {
			writeJSONError(w, 403, "workspace administrator required to roll back")
			return false
		}
		writeJSONError(w, 403, "action unavailable for this workspace role")
		return false
	}
	if spec.WorkspaceScope != WorkspaceScopeCaseMutation && spec.EffectiveWorkspaceZoneScope() == ZoneScopeSecureOnly && !wc.isSecure() {
		writeJSONError(w, 403, "action unavailable for this workspace role")
		return false
	}
	return true
}

func (s *Server) resolveWorkspaceRequest(w http.ResponseWriter, r *http.Request) (workspaceRequestContext, bool) {
	session := requestSession(r)
	nodeAdmin := s.authenticate(r) == privSecureManager
	selected := r.Header.Get("X-Nerv-Workspace")
	var current workspaceChoice
	choices := []workspaceChoice{}
	for _, ws := range s.svc.Workspaces() {
		role := ""
		if nodeAdmin {
			role = "admin"
		} else if session != nil {
			role = session.grant.WorkspaceRoles[ws.ID]
		}
		if !validWorkspaceRole(role) {
			continue
		}
		entry := workspaceChoice{ws.ID, ws.Name, role}
		choices = append(choices, entry)
		if selected == ws.ID || selected == "" && current.ID == "" {
			current = entry
		}
	}
	if current.ID == "" {
		writeJSONError(w, 403, "no access to workspace")
		return workspaceRequestContext{}, false
	}
	z, ok := s.authorizeZoneParam(w, r)
	if !ok {
		return workspaceRequestContext{}, false
	}
	_, pattern := s.mux.Handler(r)
	return workspaceRequestContext{
		session:   session,
		nodeAdmin: nodeAdmin,
		current:   current,
		choices:   choices,
		zone:      z,
		pattern:   pattern,
	}, true
}

func (s *Server) requireWorkspace(w http.ResponseWriter, id, notFoundMsg string) (workspace.Workspace, bool) {
	ws, ok := s.svc.Workspace(id)
	if !ok {
		writeJSONError(w, 404, notFoundMsg)
		return workspace.Workspace{}, false
	}
	return ws, true
}

func (s *Server) canViewWorkspaceDecisionCard(r *http.Request, wc workspaceRequestContext, card caseflow.DecisionItem) (*caseflow.Case, bool, error) {
	if strings.TrimSpace(card.CaseID) == "" && (card.Kind == caseflow.KindDeployApprove || card.Kind == caseflow.KindMilestoneWaive || card.Kind == caseflow.KindReleaseFailureTriage) {
		if wc.zone == zone.Open || card.Zone != zone.Secure {
			return nil, false, nil
		}
		rels, err := s.svc.ListReleases(r.Context(), zone.Secure)
		if err != nil {
			return nil, false, err
		}
		for _, rel := range rels {
			if rel.WorkspaceID != wc.current.ID || rel.Zone != zone.Secure {
				continue
			}
			matched := (card.Kind == caseflow.KindDeployApprove && card.RefID == rel.ReleaseID) ||
				((card.Kind == caseflow.KindMilestoneWaive || card.Kind == caseflow.KindReleaseFailureTriage) && slices.ContainsFunc(rel.TestSchedule, func(m delivery.TestMilestone) bool { return card.RefID == rel.ReleaseID+":"+m.MilestoneID }))
			if !matched {
				continue
			}
			if _, ok := s.svc.Workspace(rel.WorkspaceID); !ok {
				return nil, false, nil
			}
			if !wc.nodeAdmin && !validWorkspaceRole(wc.session.grant.WorkspaceRoles[rel.WorkspaceID]) {
				return nil, false, nil
			}
			return nil, true, nil
		}
		return nil, false, nil
	}
	c, err := s.svc.LoadCase(r.Context(), card.CaseID)
	if err != nil {
		return nil, false, err
	}
	if c == nil || c.WorkspaceID != wc.current.ID {
		return nil, false, nil
	}
	if _, ok := s.svc.Workspace(c.WorkspaceID); !ok {
		return nil, false, nil
	}
	if !wc.nodeAdmin && !validWorkspaceRole(wc.session.grant.WorkspaceRoles[c.WorkspaceID]) {
		return nil, false, nil
	}
	if wc.zone == zone.Open && (c.Zone != zone.Open || card.Zone == zone.Secure || card.Kind == caseflow.KindDeclassify) {
		return nil, false, nil
	}
	return c, true, nil
}

func (s *Server) wsMuxDelegate(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	r.Header.Set("X-Nerv-Workspace", wc.current.ID)
	s.mux.ServeHTTP(w, r)
}

func (s *Server) wsSeatAskDelegate(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	r.Header.Set("X-Nerv-Workspace", wc.current.ID)
	r = r.WithContext(app.WithMCPCallerScope(r.Context(), app.MCPCallerScope{
		WorkspaceID: wc.current.ID,
		Role:        zone.NormalizeCallerRole(wc.current.Role),
	}))
	s.mux.ServeHTTP(w, r)
}

func (s *Server) wsReleaseAttachmentDelegate(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	r.Header.Set("X-Nerv-Workspace", wc.current.ID)
	segment, _, _ := strings.Cut(strings.TrimPrefix(r.URL.EscapedPath(), "/api/releases/"), "/")
	id, err := url.PathUnescape(segment)
	if err != nil {
		writeJSONError(w, 404, "release unavailable")
		return
	}
	rels, err := s.svc.ListReleases(r.Context(), wc.zone)
	if err != nil {
		writeJSONError(w, 500, "cannot read workspace releases")
		return
	}
	if rel, ok := rels[id]; !ok || rel.WorkspaceID != wc.current.ID || (wc.zone != zone.Secure && rel.Zone != zone.Open) {
		writeJSONError(w, 404, "attachment not found")
		return
	}
	s.mux.ServeHTTP(w, r)
}

// serveWorkspaceMuxDelegation forwards WorkspaceScopeCaseMutation and
// WorkspaceScopeReleaseMutation routes to node mux handlers after
// enforceWorkspaceRoutePolicy has verified role and zone preconditions.
func (s *Server) serveWorkspaceMuxDelegation(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext, spec RouteSpec) bool {
	switch spec.WorkspaceScope {
	case WorkspaceScopeCaseMutation:
		r.Header.Set("X-Nerv-Workspace", wc.current.ID)
		s.mux.ServeHTTP(w, r)
		return true
	case WorkspaceScopeReleaseMutation:
		r.Header.Set("X-Nerv-Workspace", wc.current.ID)
		segment, _, _ := strings.Cut(strings.TrimPrefix(r.URL.EscapedPath(), "/api/releases/"), "/")
		id, err := url.PathUnescape(segment)
		if err != nil {
			writeJSONError(w, 404, "release unavailable")
			return true
		}
		rels, err := s.svc.ListReleases(r.Context(), wc.zone)
		if err != nil || rels[id].WorkspaceID != wc.current.ID || rels[id].Zone != wc.zone {
			writeJSONError(w, 404, "release unavailable")
			return true
		}
		s.mux.ServeHTTP(w, r)
		return true
	default:
		return false
	}
}

func isWorkspaceCaseMutationPattern(pattern string) bool {
	spec, ok := LookupRouteSpec(pattern)
	return ok && spec.WorkspaceScope == WorkspaceScopeCaseMutation
}

func isWorkspaceReleaseMutationPattern(pattern string) bool {
	spec, ok := LookupRouteSpec(pattern)
	return ok && spec.WorkspaceScope == WorkspaceScopeReleaseMutation
}

func (s *Server) workspaceRoutineOwned(wc workspaceRequestContext, routineID string) bool {
	for _, rt := range s.svc.ListCompanionRoutines(wc.zone, wc.current.ID, "") {
		if rt.ID == routineID {
			return true
		}
	}
	return false
}

func (s *Server) handleWorkspaceListSchedulerRoutines(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	ws, ok := s.requireWorkspace(w, wc.current.ID, "workspace not found")
	if !ok {
		return
	}
	seatID := strings.TrimSpace(r.URL.Query().Get("seat_id"))
	if seatID != "" && !slices.Contains(ws.Seats, seatID) {
		writeJSONError(w, http.StatusNotFound, "seat not found in workspace")
		return
	}
	st := s.svc.Scheduler().StatusFiltered(wc.zone, wc.current.ID, seatID)
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"zone":      wc.zone,
		"scheduler": st,
		"routines":  st.Routines,
	})
}

func (s *Server) handleWorkspaceSchedulerRun(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	var req struct {
		Job string `json:"job"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	st, err := s.svc.Scheduler().TriggerNow(r.Context(), req.Job)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	s.broadcastSSE(zone.Open)
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"job_status": st,
		"scheduler":  s.svc.Scheduler().StatusFiltered(wc.zone, wc.current.ID, ""),
	})
}

func (s *Server) handleWorkspaceCreateSchedulerRoutine(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	ws, ok := s.requireWorkspace(w, wc.current.ID, "workspace not found")
	if !ok {
		return
	}
	var req app.CompanionRoutine
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	req.WorkspaceID = wc.current.ID
	if seatID := strings.TrimSpace(req.SeatID); seatID != "" && !slices.Contains(ws.Seats, seatID) {
		writeJSONError(w, http.StatusForbidden, "seat outside workspace")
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
		"scheduler": s.svc.Scheduler().StatusFiltered(wc.zone, wc.current.ID, ""),
	})
}

func (s *Server) handleWorkspaceUpdateSchedulerRoutine(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	ws, ok := s.requireWorkspace(w, wc.current.ID, "workspace not found")
	if !ok {
		return
	}
	id := strings.TrimSpace(strings.TrimPrefix(r.URL.Path, "/api/scheduler/routines/"))
	if id == "" || strings.Contains(id, "/") {
		writeJSONError(w, http.StatusBadRequest, "routine id is required")
		return
	}
	if !s.workspaceRoutineOwned(wc, id) {
		writeJSONError(w, http.StatusNotFound, "routine not found")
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
			"scheduler": s.svc.Scheduler().StatusFiltered(wc.zone, wc.current.ID, ""),
		})
		return
	}
	if seatID := strings.TrimSpace(payload.SeatID); seatID != "" && !slices.Contains(ws.Seats, seatID) {
		writeJSONError(w, http.StatusForbidden, "seat outside workspace")
		return
	}
	in := app.CompanionRoutine{
		ID:          id,
		SeatID:      payload.SeatID,
		WorkspaceID: wc.current.ID,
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
		"scheduler": s.svc.Scheduler().StatusFiltered(wc.zone, wc.current.ID, ""),
	})
}

func (s *Server) handleWorkspaceDeleteSchedulerRoutine(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	id := strings.TrimSpace(strings.TrimPrefix(r.URL.Path, "/api/scheduler/routines/"))
	if id == "" || strings.Contains(id, "/") {
		writeJSONError(w, http.StatusBadRequest, "routine id is required")
		return
	}
	if !s.workspaceRoutineOwned(wc, id) {
		writeJSONError(w, http.StatusNotFound, "routine not found")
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
		"scheduler": s.svc.Scheduler().StatusFiltered(wc.zone, wc.current.ID, ""),
	})
}

func (s *Server) handleWorkspaceRunSchedulerRoutine(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	trimmed := strings.TrimPrefix(r.URL.Path, "/api/scheduler/routines/")
	id := strings.TrimSpace(strings.TrimSuffix(trimmed, "/run"))
	if id == "" || strings.Contains(id, "/") {
		writeJSONError(w, http.StatusBadRequest, "routine id is required")
		return
	}
	if !s.workspaceRoutineOwned(wc, id) {
		writeJSONError(w, http.StatusNotFound, "routine not found")
		return
	}
	ctx := app.WithMCPCallerScope(r.Context(), app.MCPCallerScope{WorkspaceID: wc.current.ID, Role: zone.NormalizeCallerRole(wc.current.Role)})
	rt, err := s.svc.TriggerRoutineNow(ctx, id)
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
		"scheduler": s.svc.Scheduler().StatusFiltered(wc.zone, wc.current.ID, ""),
	})
}

func (s *Server) serveWorkspaceMenus(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	s.serveScopedMenus(w, r, wc.zone, &wc)
}

func (s *Server) serveWorkspaceInbox(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	s.serveScopedInbox(w, r, wc.zone, &wc)
}

func (s *Server) serveWorkspaceSyncIssues(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	if s.svc.DeploymentTier().ForbidsExternalConnectors() {
		writeJSONError(w, 403, "external connector sync is disabled in airgapped tier")
		return
	}
	ws, ok := s.requireWorkspace(w, wc.current.ID, "workspace unavailable")
	if !ok {
		return
	}
	wsConns := s.svc.WorkspaceConnectors(ws, wc.zone)
	synced := 0
	opened := 0
	updated := 0
	var syncErrs []string
	for _, c := range wsConns {
		switch c.Provider {
		case "confluence", "argocd", "prometheus", "slack", "webhook":
			continue
		}
		sum, pErr := s.svc.PullWorkspaceConnector(r.Context(), ws.ID, c.Name)
		if pErr != nil {
			syncErrs = append(syncErrs, c.Name+": "+pErr.Error())
			continue
		}
		synced++
		opened += sum.IssuesOpened
		updated += sum.IssuesUpdated
	}
	proposedCount := 0
	if s.svc.AutoProposeCasesEnabled() {
		if allIssues, lErr := s.svc.ListIssues(r.Context(), wc.zone); lErr == nil {
			for _, iid := range slices.Sorted(maps.Keys(allIssues)) {
				iss := allIssues[iid]
				if !s.svc.IssueBelongsToWorkspace(iss, ws) {
					continue
				}
				if strings.TrimSpace(iss.ActiveCaseID) != "" {
					continue
				}
				if iss.Status != delivery.IssueOpen && iss.Status != delivery.IssueTriaged {
					continue
				}
				if c, _, pErr := s.svc.ProposeCaseForIssuesInWorkspace(r.Context(), []string{iid}, ws.ID); pErr == nil && c != nil {
					proposedCount++
				}
			}
		}
	}
	s.broadcastSSE(zone.Secure)
	if wc.zone == zone.Open {
		s.broadcastSSE(zone.Open)
	}
	writeNoStoreJSON(w, 200, map[string]any{
		"workspace_id": wc.current.ID,
		"synced":       synced,
		"opened":       opened,
		"updated":      updated,
		"proposed":     proposedCount,
		"errors":       syncErrs,
	})
}

func (s *Server) handleWorkspaceIssuesPropose(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	ws, ok := s.requireWorkspace(w, wc.current.ID, "workspace unavailable")
	if !ok {
		return
	}
	s.serveScopedIssuesPropose(w, r, &ws)
}

func (s *Server) handleWorkspaceIssuesTriage(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	ws, ok := s.requireWorkspace(w, wc.current.ID, "workspace unavailable")
	if !ok {
		return
	}
	s.serveScopedIssuesTriage(w, r, &ws, &wc)
}

func (s *Server) handleWorkspaceIssueClose(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	ws, ok := s.requireWorkspace(w, wc.current.ID, "workspace unavailable")
	if !ok {
		return
	}
	seg, _, _ := strings.Cut(strings.TrimPrefix(r.URL.EscapedPath(), "/api/issues/"), "/")
	issueID, uErr := url.PathUnescape(seg)
	if uErr != nil || strings.TrimSpace(issueID) == "" {
		writeJSONError(w, 404, "issue unavailable")
		return
	}
	allIssues, lErr := s.svc.ListIssues(r.Context(), zone.Secure)
	iss, exists := allIssues[issueID]
	if lErr != nil || !exists || !s.svc.IssueBelongsToWorkspace(iss, ws) {
		writeJSONError(w, 403, "issue outside workspace")
		return
	}
	s.mux.ServeHTTP(w, r)
}

func (s *Server) handleWorkspaceSecureHub(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	s.serveHubForZone(w, r, zone.Secure, wc.current.ID, zone.NormalizeCallerRole(wc.current.Role))
}

func (s *Server) handleWorkspaceOpenHub(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	s.serveHubForZone(w, r, zone.Open, wc.current.ID, zone.NormalizeCallerRole(wc.current.Role))
}

func (s *Server) handleWorkspaceHubSyncDocs(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	defZone := zone.Open
	if wc.isSecure() {
		defZone = zone.Secure
	}
	actorID := "operator"
	if wc.session != nil && strings.TrimSpace(wc.session.grant.Subject) != "" {
		actorID = strings.TrimSpace(wc.session.grant.Subject)
	}
	s.serveHubSyncDocs(w, r, defZone, wc.current.ID, actorID)
}

func (s *Server) handleWorkspaceDeclassify(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	rawBody, readErr := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if readErr != nil {
		writeJSONError(w, http.StatusBadRequest, "cannot read request body")
		return
	}
	var req struct {
		CaseID    string `json:"case_id"`
		SourceURI string `json:"source_uri"`
	}
	if err := json.Unmarshal(rawBody, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	cObj, cErr := s.svc.LoadCase(r.Context(), strings.TrimSpace(req.CaseID))
	if cErr != nil || cObj == nil || cObj.WorkspaceID != wc.current.ID {
		writeJSONError(w, http.StatusForbidden, "case outside workspace")
		return
	}
	if s.svc.Artifacts() != nil {
		rec, ok, lErr := s.svc.Artifacts().Lookup(r.Context(), zone.Secure, strings.TrimSpace(req.SourceURI))
		wsCases, wsReleases, wsSeats := s.workspaceArtifactScope(r.Context(), zone.Secure, wc.current.ID)
		if lErr != nil || !ok || !artifactBelongsToWorkspace(rec, wc.current.ID, wsCases, wsReleases, wsSeats) {
			writeJSONError(w, http.StatusForbidden, "artifact outside workspace")
			return
		}
	}
	r.Body = io.NopCloser(bytes.NewReader(rawBody))
	s.handleRequestDeclassify(w, r)
}

func (s *Server) serveWorkspaceReleasesCI(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	z := wc.zone
	names := []string{}
	if ws, ok := s.svc.Workspace(wc.current.ID); ok {
		for _, c := range s.svc.WorkspaceConnectors(ws, z) {
			names = append(names, c.Name)
		}
	}
	filtered := s.svc.ListConnectorCIReports(r.Context(), z, names...)
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"zone":         z,
		"connector_ci": filtered,
	})
}

func (s *Server) serveWorkspaceReleases(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	ws, _ := s.svc.Workspace(wc.current.ID)
	s.serveScopedReleases(w, r, wc.zone, &ws, &wc)
}

func (s *Server) handleWorkspaceListProjects(w http.ResponseWriter, _ *http.Request, wc workspaceRequestContext) {
	profiles := s.svc.ListProjects(wc.zone)
	writeNoStoreJSON(w, 200, map[string]any{
		"zone":     wc.zone,
		"projects": slices.DeleteFunc(profiles, func(p delivery.Project) bool { return p.WorkspaceID != wc.current.ID }),
	})
}

func (s *Server) handleWorkspaceCreateProject(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	if ws, ok := s.requireWorkspace(w, wc.current.ID, "workspace not found"); ok {
		s.upsertProject(w, r, &ws)
	}
}

func (s *Server) handleWorkspaceUpdateProject(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	if ws, ok := s.requireWorkspace(w, wc.current.ID, "workspace not found"); ok {
		r.SetPathValue("projectID", strings.TrimPrefix(r.URL.Path, "/api/projects/"))
		s.upsertProject(w, r, &ws)
	}
}

func (s *Server) handleWorkspaceDeleteProject(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	if ws, ok := s.requireWorkspace(w, wc.current.ID, "workspace not found"); ok {
		s.deleteProject(w, r, strings.TrimPrefix(r.URL.Path, "/api/projects/"), &ws)
	}
}

func (s *Server) handleWorkspaceValidateProject(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	if ws, ok := s.requireWorkspace(w, wc.current.ID, "workspace not found"); ok {
		pid := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/projects/"), "/validate")
		s.validateProject(w, r, pid, &ws)
	}
}

func (s *Server) serveWorkspaceMembership(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	var req struct{ Issuer, Subject, Role string }
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	if !validWorkspaceRole(req.Role) && req.Role != "" {
		writeJSONError(w, 400, "invalid workspace role")
		return
	}
	s.users.mu.Lock()
	defer s.users.mu.Unlock()
	if wc.session != nil && wc.session.life.Err() != nil {
		writeJSONError(w, 403, "session expired")
		return
	}
	i := grantIndex(s.users.grants, userGrant{Issuer: req.Issuer, Subject: strings.TrimSpace(req.Subject)})
	if i < 0 || s.users.grants[i].Role != zone.RoleMember || s.users.grants[i].Scope == zone.Secure && s.authenticate(r) == privOpenOnly {
		writeJSONError(w, 404, "workspace account unavailable")
		return
	}
	rec := s.users.grants[i]
	rec.WorkspaceRoles = maps.Clone(rec.WorkspaceRoles)
	if rec.WorkspaceRoles == nil {
		rec.WorkspaceRoles = map[string]string{}
	}
	if req.Role == "" {
		delete(rec.WorkspaceRoles, wc.current.ID)
	} else {
		rec.WorkspaceRoles[wc.current.ID] = req.Role
	}
	if err := s.users.replaceLocked(rec, false); err != nil {
		writeJSONError(w, 500, "cannot persist membership")
		return
	}
	writeNoStoreJSON(w, 200, map[string]bool{"saved": true})
}
