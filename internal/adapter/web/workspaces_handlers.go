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

func (wc workspaceRequestContext) canOperate() bool { return wc.current.Role != "viewer" }
func (wc workspaceRequestContext) isAdmin() bool    { return wc.current.Role == "admin" }
func (wc workspaceRequestContext) isSecure() bool   { return wc.zone == zone.Secure }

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

func (s *Server) requireWorkspaceSecureOperator(w http.ResponseWriter, wc workspaceRequestContext) (workspace.Workspace, bool) {
	if !wc.canOperate() || !wc.isSecure() {
		writeJSONError(w, 403, "workspace operator or admin in secure zone required")
		return workspace.Workspace{}, false
	}
	return s.requireWorkspace(w, wc.current.ID, "workspace unavailable")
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

// serveWorkspaceMuxDelegation forwards workspace-scoped routes that reuse node mux handlers
// after verifying workspace role, zone, and resource ownership.
func (s *Server) serveWorkspaceMuxDelegation(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) bool {
	if wc.canOperate() && isWorkspaceCaseMutationPattern(wc.pattern) {
		r.Header.Set("X-Nerv-Workspace", wc.current.ID)
		s.mux.ServeHTTP(w, r)
		return true
	}
	if wc.canOperate() && wc.isSecure() && (wc.pattern == "POST /api/releases" ||
		wc.pattern == "POST /api/seats/{seatID}/ask" ||
		wc.pattern == "POST /api/seats/{seatID}/cancel" ||
		wc.pattern == "POST /api/runs/{runID}/interrupt" ||
		wc.pattern == "POST /api/runs/{runID}/steer" ||
		wc.pattern == "POST /api/decisions/ask") {
		r.Header.Set("X-Nerv-Workspace", wc.current.ID)
		if wc.pattern == "POST /api/seats/{seatID}/ask" {
			r = r.WithContext(app.WithMCPCallerScope(r.Context(), app.MCPCallerScope{
				WorkspaceID: wc.current.ID,
				Role:        wc.current.Role,
			}))
		}
		s.mux.ServeHTTP(w, r)
		return true
	}
	r.Header.Set("X-Nerv-Workspace", wc.current.ID)
	if wc.isAdmin() && wc.isSecure() && (wc.pattern == "POST /api/decisions/evidence" || wc.pattern == "POST /api/decisions/resolve") {
		s.mux.ServeHTTP(w, r)
		return true
	}
	if wc.pattern == "GET /api/releases/{releaseID}/milestones/{milestoneID}/attachments/{fileID}" {
		segment, _, _ := strings.Cut(strings.TrimPrefix(r.URL.EscapedPath(), "/api/releases/"), "/")
		id, err := url.PathUnescape(segment)
		if err != nil {
			writeJSONError(w, 404, "release unavailable")
			return true
		}
		rels, err := s.svc.ListReleases(r.Context(), wc.zone)
		if err != nil {
			writeJSONError(w, 500, "cannot read workspace releases")
			return true
		}
		if rel, ok := rels[id]; !ok || rel.WorkspaceID != wc.current.ID || (wc.zone != zone.Secure && rel.Zone != zone.Open) {
			writeJSONError(w, 404, "attachment not found")
			return true
		}
		s.mux.ServeHTTP(w, r)
		return true
	}
	if wc.canOperate() && (wc.isSecure() || wc.pattern == "POST /api/releases/{releaseID}/tests") && isWorkspaceReleaseMutationPattern(wc.pattern) {
		if wc.pattern == "POST /api/releases/{releaseID}/rollback" && !wc.isAdmin() {
			writeJSONError(w, 403, "workspace administrator required to roll back")
			return true
		}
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
	}
	return false
}

func isWorkspaceCaseMutationPattern(pattern string) bool {
	switch pattern {
	case "POST /api/cases",
		"POST /api/cases/archive-completed",
		"POST /api/cases/{caseID}/solve",
		"POST /api/cases/{caseID}/resolve-conflict",
		"POST /api/cases/{caseID}/steer",
		"POST /api/cases/{caseID}/archive",
		"POST /api/cases/{caseID}/extend-budget",
		"POST /api/cases/{caseID}/release-options",
		"POST /api/cases/{caseID}/protected-paths/request",
		"POST /api/cases/{caseID}/steps",
		"POST /api/cases/{caseID}/plan-steps",
		"POST /api/cases/{caseID}/investigate",
		"POST /api/cases/{caseID}/pact/submit",
		"POST /api/cases/{caseID}/pact/ratify",
		"POST /api/cases/{caseID}/run",
		"POST /api/cases/{caseID}/docs",
		"POST /api/cases/{caseID}/retro",
		"POST /api/cases/{caseID}/sync-issues":
		return true
	default:
		return false
	}
}

func isWorkspaceReleaseMutationPattern(pattern string) bool {
	switch pattern {
	case "POST /api/releases/{releaseID}/tests",
		"POST /api/releases/{releaseID}/milestones/{milestoneID}",
		"POST /api/releases/{releaseID}/milestones/{milestoneID}/attachments",
		"POST /api/releases/{releaseID}/request-deploy",
		"POST /api/releases/{releaseID}/request-waive",
		"POST /api/releases/{releaseID}/deploy",
		"POST /api/releases/{releaseID}/merge-prs",
		"POST /api/releases/{releaseID}/rollback",
		"POST /api/releases/{releaseID}/archive",
		"POST /api/releases/{releaseID}/docs",
		"PATCH /api/releases/{releaseID}":
		return true
	default:
		return false
	}
}

func (s *Server) workspaceRoutineOwned(wc workspaceRequestContext, routineID string) bool {
	for _, rt := range s.svc.ListCompanionRoutines(wc.zone, wc.current.ID, "") {
		if rt.ID == routineID {
			return true
		}
	}
	return false
}

func (s *Server) serveWorkspaceScheduler(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) bool {
	switch wc.pattern {
	case "GET /api/scheduler/routines":
		ws, ok := s.requireWorkspace(w, wc.current.ID, "workspace not found")
		if !ok {
			return true
		}
		seatID := strings.TrimSpace(r.URL.Query().Get("seat_id"))
		if seatID != "" && !slices.Contains(ws.Seats, seatID) {
			writeJSONError(w, http.StatusNotFound, "seat not found in workspace")
			return true
		}
		st := s.svc.Scheduler().StatusFiltered(wc.zone, wc.current.ID, seatID)
		writeNoStoreJSON(w, http.StatusOK, map[string]any{
			"zone":      wc.zone,
			"scheduler": st,
			"routines":  st.Routines,
		})
		return true

	case "POST /api/scheduler/run":
		if !wc.canOperate() || !wc.isSecure() {
			writeJSONError(w, http.StatusForbidden, "workspace operator or admin in secure zone required")
			return true
		}
		var req struct {
			Job string `json:"job"`
		}
		if !decodeRequiredJSONBody(w, r, &req) {
			return true
		}
		st, err := s.svc.Scheduler().TriggerNow(r.Context(), req.Job)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return true
		}
		s.broadcastSSE(zone.Secure)
		s.broadcastSSE(zone.Open)
		writeNoStoreJSON(w, http.StatusOK, map[string]any{
			"job_status": st,
			"scheduler":  s.svc.Scheduler().StatusFiltered(wc.zone, wc.current.ID, ""),
		})
		return true

	case "POST /api/scheduler/routines":
		if !wc.canOperate() || !wc.isSecure() {
			writeJSONError(w, http.StatusForbidden, "workspace operator or admin in secure zone required")
			return true
		}
		ws, ok := s.requireWorkspace(w, wc.current.ID, "workspace not found")
		if !ok {
			return true
		}
		var req app.CompanionRoutine
		if !decodeRequiredJSONBody(w, r, &req) {
			return true
		}
		req.WorkspaceID = wc.current.ID
		if seatID := strings.TrimSpace(req.SeatID); seatID != "" && !slices.Contains(ws.Seats, seatID) {
			writeJSONError(w, http.StatusForbidden, "seat outside workspace")
			return true
		}
		rt, err := s.svc.UpsertCompanionRoutine(r.Context(), req)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return true
		}
		s.broadcastSSE(zone.Secure)
		if rt.Zone == zone.Open {
			s.broadcastSSE(zone.Open)
		}
		writeNoStoreJSON(w, http.StatusCreated, map[string]any{
			"routine":   rt,
			"scheduler": s.svc.Scheduler().StatusFiltered(wc.zone, wc.current.ID, ""),
		})
		return true

	case "PUT /api/scheduler/routines/{routineID}":
		if !wc.canOperate() || !wc.isSecure() {
			writeJSONError(w, http.StatusForbidden, "workspace operator or admin in secure zone required")
			return true
		}
		ws, ok := s.requireWorkspace(w, wc.current.ID, "workspace not found")
		if !ok {
			return true
		}
		id := strings.TrimSpace(strings.TrimPrefix(r.URL.Path, "/api/scheduler/routines/"))
		if id == "" || strings.Contains(id, "/") {
			writeJSONError(w, http.StatusBadRequest, "routine id is required")
			return true
		}
		if !s.workspaceRoutineOwned(wc, id) {
			writeJSONError(w, http.StatusNotFound, "routine not found")
			return true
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
			return true
		}
		if payload.Enabled != nil &&
			strings.TrimSpace(payload.SeatID) == "" &&
			strings.TrimSpace(payload.Title) == "" &&
			strings.TrimSpace(payload.Schedule) == "" &&
			strings.TrimSpace(payload.Prompt) == "" {
			rt, err := s.svc.ToggleCompanionRoutine(id, *payload.Enabled)
			if err != nil {
				writeJSONError(w, http.StatusBadRequest, err.Error())
				return true
			}
			s.broadcastSSE(zone.Secure)
			if rt.Zone == zone.Open {
				s.broadcastSSE(zone.Open)
			}
			writeNoStoreJSON(w, http.StatusOK, map[string]any{
				"routine":   rt,
				"scheduler": s.svc.Scheduler().StatusFiltered(wc.zone, wc.current.ID, ""),
			})
			return true
		}
		if seatID := strings.TrimSpace(payload.SeatID); seatID != "" && !slices.Contains(ws.Seats, seatID) {
			writeJSONError(w, http.StatusForbidden, "seat outside workspace")
			return true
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
			return true
		}
		s.broadcastSSE(zone.Secure)
		if rt.Zone == zone.Open {
			s.broadcastSSE(zone.Open)
		}
		writeNoStoreJSON(w, http.StatusOK, map[string]any{
			"routine":   rt,
			"scheduler": s.svc.Scheduler().StatusFiltered(wc.zone, wc.current.ID, ""),
		})
		return true

	case "DELETE /api/scheduler/routines/{routineID}":
		if !wc.canOperate() || !wc.isSecure() {
			writeJSONError(w, http.StatusForbidden, "workspace operator or admin in secure zone required")
			return true
		}
		id := strings.TrimSpace(strings.TrimPrefix(r.URL.Path, "/api/scheduler/routines/"))
		if id == "" || strings.Contains(id, "/") {
			writeJSONError(w, http.StatusBadRequest, "routine id is required")
			return true
		}
		if !s.workspaceRoutineOwned(wc, id) {
			writeJSONError(w, http.StatusNotFound, "routine not found")
			return true
		}
		if err := s.svc.DeleteCompanionRoutine(id); err != nil {
			writeJSONError(w, http.StatusNotFound, err.Error())
			return true
		}
		s.broadcastSSE(zone.Secure)
		s.broadcastSSE(zone.Open)
		writeNoStoreJSON(w, http.StatusOK, map[string]any{
			"deleted":   true,
			"id":        id,
			"scheduler": s.svc.Scheduler().StatusFiltered(wc.zone, wc.current.ID, ""),
		})
		return true

	case "POST /api/scheduler/routines/{routineID}/run":
		if !wc.canOperate() || !wc.isSecure() {
			writeJSONError(w, http.StatusForbidden, "workspace operator or admin in secure zone required")
			return true
		}
		trimmed := strings.TrimPrefix(r.URL.Path, "/api/scheduler/routines/")
		id := strings.TrimSpace(strings.TrimSuffix(trimmed, "/run"))
		if id == "" || strings.Contains(id, "/") {
			writeJSONError(w, http.StatusBadRequest, "routine id is required")
			return true
		}
		if !s.workspaceRoutineOwned(wc, id) {
			writeJSONError(w, http.StatusNotFound, "routine not found")
			return true
		}
		rt, err := s.svc.TriggerRoutineNow(r.Context(), id)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return true
		}
		s.broadcastSSE(zone.Secure)
		if rt.Zone == zone.Open {
			s.broadcastSSE(zone.Open)
		}
		writeNoStoreJSON(w, http.StatusOK, map[string]any{
			"routine":   rt,
			"scheduler": s.svc.Scheduler().StatusFiltered(wc.zone, wc.current.ID, ""),
		})
		return true

	default:
		return false
	}
}

func (s *Server) serveWorkspaceMenus(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	s.serveScopedMenus(w, r, wc.zone, &wc)
}

func (s *Server) serveWorkspaceInbox(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	s.serveScopedInbox(w, r, wc.zone, &wc)
}

func (s *Server) serveWorkspaceSyncIssues(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	if !wc.canOperate() {
		writeJSONError(w, 403, "workspace operator or admin required")
		return
	}
	if s.svc.DeploymentTier() == "airgapped" {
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
		sum, pErr := s.svc.PullExternalConnector(r.Context(), c.Name)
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

func (s *Server) serveWorkspaceIssues(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) bool {
	switch {
	case r.Method == "POST" && r.URL.Path == "/api/issues/propose":
		s.handleWorkspaceIssuesPropose(w, r, wc)
		return true
	case r.Method == "POST" && r.URL.Path == "/api/issues/triage":
		s.handleWorkspaceIssuesTriage(w, r, wc)
		return true
	case r.Method == "POST" && wc.pattern == "POST /api/issues/{issueID}/close":
		s.handleWorkspaceIssueClose(w, r, wc)
		return true
	default:
		return false
	}
}

func (s *Server) handleWorkspaceIssuesPropose(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	ws, ok := s.requireWorkspaceSecureOperator(w, wc)
	if !ok {
		return
	}
	s.serveScopedIssuesPropose(w, r, &ws)
}

func (s *Server) handleWorkspaceIssuesTriage(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	ws, ok := s.requireWorkspaceSecureOperator(w, wc)
	if !ok {
		return
	}
	s.serveScopedIssuesTriage(w, r, &ws, &wc)
}

func (s *Server) handleWorkspaceIssueClose(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	ws, ok := s.requireWorkspaceSecureOperator(w, wc)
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

func (s *Server) serveWorkspaceHub(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) bool {
	switch {
	case r.Method == "GET" && r.URL.Path == "/api/secure/hub":
		if !wc.isSecure() {
			writeJSONError(w, http.StatusForbidden, "secure hub requires secure zone access")
			return true
		}
		s.serveHubForZone(w, r, zone.Secure, wc.current.ID)
		return true
	case r.Method == "GET" && r.URL.Path == "/api/open/hub":
		s.serveHubForZone(w, r, zone.Open, wc.current.ID)
		return true
	case r.Method == "POST" && r.URL.Path == "/api/hub/sync-docs":
		if !wc.canOperate() {
			writeJSONError(w, http.StatusForbidden, "workspace operator access required")
			return true
		}
		defZone := zone.Open
		if wc.isSecure() {
			defZone = zone.Secure
		}
		actorID := "operator"
		if wc.session != nil && strings.TrimSpace(wc.session.grant.Subject) != "" {
			actorID = strings.TrimSpace(wc.session.grant.Subject)
		}
		s.serveHubSyncDocs(w, r, defZone, wc.current.ID, actorID)
		return true
	case r.Method == "POST" && r.URL.Path == "/api/declassify":
		if !wc.canOperate() || !wc.isSecure() {
			writeJSONError(w, http.StatusForbidden, "workspace operator access in secure zone required")
			return true
		}
		rawBody, readErr := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if readErr != nil {
			writeJSONError(w, http.StatusBadRequest, "cannot read request body")
			return true
		}
		var req struct {
			CaseID    string `json:"case_id"`
			SourceURI string `json:"source_uri"`
		}
		if err := json.Unmarshal(rawBody, &req); err != nil {
			writeJSONError(w, http.StatusBadRequest, "invalid JSON body")
			return true
		}
		cObj, cErr := s.svc.LoadCase(r.Context(), strings.TrimSpace(req.CaseID))
		if cErr != nil || cObj == nil || cObj.WorkspaceID != wc.current.ID {
			writeJSONError(w, http.StatusForbidden, "case outside workspace")
			return true
		}
		if s.svc.Artifacts() != nil {
			rec, ok, lErr := s.svc.Artifacts().Lookup(r.Context(), zone.Secure, strings.TrimSpace(req.SourceURI))
			wsCases, wsReleases, wsSeats := s.workspaceArtifactScope(r.Context(), zone.Secure, wc.current.ID)
			if lErr != nil || !ok || !artifactBelongsToWorkspace(rec, wc.current.ID, wsCases, wsReleases, wsSeats) {
				writeJSONError(w, http.StatusForbidden, "artifact outside workspace")
				return true
			}
		}
		r.Body = io.NopCloser(bytes.NewReader(rawBody))
		s.handleRequestDeclassify(w, r)
		return true
	default:
		return false
	}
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

func (s *Server) serveWorkspaceProjects(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) bool {
	switch {
	case r.URL.Path == "/api/workspace/projects" && wc.isSecure():
		s.workspaceProjects(w, r, wc.current)
		return true
	case r.Method == "GET" && r.URL.Path == "/api/projects":
		profiles := s.svc.ListProjects(wc.zone)
		writeNoStoreJSON(w, 200, map[string]any{
			"zone":     wc.zone,
			"projects": slices.DeleteFunc(profiles, func(p delivery.Project) bool { return p.WorkspaceID != wc.current.ID }),
		})
		return true
	case r.Method == "POST" && r.URL.Path == "/api/projects" && wc.isAdmin() && wc.isSecure():
		if ws, ok := s.requireWorkspace(w, wc.current.ID, "workspace not found"); ok {
			s.upsertProject(w, r, &ws)
		}
		return true
	case r.Method == "PUT" && strings.HasPrefix(r.URL.Path, "/api/projects/") && !strings.Contains(strings.TrimPrefix(r.URL.Path, "/api/projects/"), "/") && wc.isAdmin() && wc.isSecure():
		if ws, ok := s.requireWorkspace(w, wc.current.ID, "workspace not found"); ok {
			r.SetPathValue("projectID", strings.TrimPrefix(r.URL.Path, "/api/projects/"))
			s.upsertProject(w, r, &ws)
		}
		return true
	case r.Method == "DELETE" && strings.HasPrefix(r.URL.Path, "/api/projects/") && !strings.Contains(strings.TrimPrefix(r.URL.Path, "/api/projects/"), "/") && wc.isAdmin() && wc.isSecure():
		if ws, ok := s.requireWorkspace(w, wc.current.ID, "workspace not found"); ok {
			s.deleteProject(w, r, strings.TrimPrefix(r.URL.Path, "/api/projects/"), &ws)
		}
		return true
	case r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/api/projects/") && strings.HasSuffix(r.URL.Path, "/validate") && wc.isAdmin() && wc.isSecure():
		if ws, ok := s.requireWorkspace(w, wc.current.ID, "workspace not found"); ok {
			pid := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/projects/"), "/validate")
			s.validateProject(w, r, pid, &ws)
		}
		return true
	default:
		return false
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
	if i < 0 || s.users.grants[i].Role != "member" || s.users.grants[i].Scope == zone.Secure && s.authenticate(r) == privOpenOnly {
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
