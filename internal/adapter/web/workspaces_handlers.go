package web

import (
	"bytes"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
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

func (s *Server) serveWorkspaceMenus(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	inboxBadge := len(s.managedHandoffsForWorkspace(r, wc.zone, wc.current.ID))
	if cards, err := s.reviewInbox(r.Context()); err == nil {
		for _, card := range cards {
			if _, ok, err := s.canViewWorkspaceDecisionCard(r, wc, card); err == nil && ok {
				inboxBadge++
			}
		}
	}
	caseBadge := 0
	if caseIDs, err := s.store.ListCases(r.Context()); err == nil {
		for _, cid := range caseIDs {
			c, err := s.svc.LoadCase(r.Context(), cid)
			if err != nil || c == nil || c.WorkspaceID != wc.current.ID || c.IsDismissedProposal() {
				continue
			}
			if (wc.isSecure() || c.Zone == zone.Open) && !s.svc.GetCaseArchive(c.ID, wc.zone, c.Zone).Archived {
				caseBadge++
			}
		}
	}
	releaseBadge := 0
	if rels, err := s.svc.ListReleases(r.Context(), wc.zone); err == nil {
		for _, rel := range rels {
			if rel.WorkspaceID == wc.current.ID && (wc.isSecure() || rel.Zone == zone.Open) && rel.State.CanDeploy() && !s.svc.GetReleaseArchive(rel.ReleaseID, wc.zone, rel.Zone).Archived {
				releaseBadge++
			}
		}
	}
	menus := []MenuEntry{
		{ID: "inbox", Title: "결정 수신함", Path: "/inbox", Badge: inboxBadge},
		{ID: "cases", Title: "케이스", Path: "/cases", Badge: caseBadge},
		{ID: "releases", Title: "릴리즈 및 배포", Path: "/releases", Badge: releaseBadge},
		{ID: "seats", Title: "컴패니언", Path: "/companions"},
		{ID: "agents", Title: "런타임 및 활동", Path: "/agents"},
		{ID: "hub", Title: "산출물 저장소", Path: "/hub"},
		{ID: "cost", Title: "비용 및 승인 품질", Path: "/cost"},
	}
	writeNoStoreJSON(w, 200, map[string]any{
		"zone":            wc.zone,
		"can_operate":     wc.canOperate(),
		"node_admin":      wc.nodeAdmin,
		"workspace":       wc.current,
		"workspaces":      wc.choices,
		"can_switch_zone": s.authenticate(r) != privOpenOnly,
		"onboarding":      s.buildOnboardingStatus(r.Context(), wc.zone, wc.current.ID),
		"menus":           menus,
	})
}

func (s *Server) serveWorkspaceInbox(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	cards, err := s.reviewInbox(r.Context())
	if err != nil {
		writeJSONError(w, 500, "cannot read workspace inbox")
		return
	}
	wsObj, _ := s.svc.Workspace(wc.current.ID)
	allSeats, _ := s.svc.ListSeats(r.Context(), wc.zone)
	wsSeats := make(map[string]archetype.Seat)
	for id, st := range allSeats {
		if slices.Contains(wsObj.Seats, id) {
			wsSeats[id] = st
		}
	}
	var fullCards []caseflow.DecisionItem
	var summaryCards []any
	for _, card := range cards {
		c, ok, loadErr := s.canViewWorkspaceDecisionCard(r, wc, card)
		if loadErr != nil {
			writeJSONError(w, 500, "cannot read workspace case")
			return
		}
		if !ok {
			continue
		}
		if wc.isAdmin() && wc.isSecure() && s.workspaceDecisionAllowed(r, card) {
			fullCards = append(fullCards, card)
			continue
		}
		summaryCaseID := card.CaseID
		summaryWSID := wc.current.ID
		if c != nil {
			summaryCaseID = c.ID
			summaryWSID = c.WorkspaceID
		}
		summaryCards = append(summaryCards, map[string]any{
			"case_id":         summaryCaseID,
			"workspace_id":    summaryWSID,
			"decision_id":     card.DecisionID,
			"kind":            card.Kind,
			"headline":        card.Headline,
			"blocking_impact": card.BlockingImpact,
		})
	}
	preferred := make(map[string]string, len(wsSeats))
	for id := range wsSeats {
		preferred[id] = workspace.SeatSessionID(wc.current.ID, id)
	}
	writeNoStoreJSON(w, 200, s.buildInboxPayload(r, wc.zone, cards, fullCards, summaryCards, wsSeats, preferred, wc.current.ID))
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
	var req struct {
		IssueIDs []string `json:"issue_ids,omitempty"`
	}
	if err := decodeOptionalJSONBody(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	allIssues, err := s.svc.ListIssues(r.Context(), zone.Secure)
	if err != nil {
		writeJSONError(w, 500, "cannot list issues")
		return
	}
	var cleanIDs []string
	for _, raw := range req.IssueIDs {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		iss, exists := allIssues[id]
		if !exists || !s.svc.IssueBelongsToWorkspace(iss, ws) {
			writeJSONError(w, 403, "issue outside workspace")
			return
		}
		cleanIDs = append(cleanIDs, id)
	}
	if len(cleanIDs) > 0 {
		c, dec, pErr := s.svc.ProposeCaseForIssuesInWorkspace(r.Context(), cleanIDs, ws.ID)
		if pErr != nil {
			writeJSONError(w, 400, pErr.Error())
			return
		}
		s.broadcastSSE(zone.Secure)
		writeNoStoreJSON(w, 201, map[string]any{
			"proposed":    true,
			"count":       1,
			"case_id":     c.ID,
			"decision_id": dec.DecisionID,
			"case_ids":    []string{c.ID},
		})
		return
	}
	var created []string
	for _, iid := range slices.Sorted(maps.Keys(allIssues)) {
		iss := allIssues[iid]
		if !s.svc.IssueBelongsToWorkspace(iss, ws) || strings.TrimSpace(iss.ActiveCaseID) != "" {
			continue
		}
		if iss.Status != delivery.IssueOpen && iss.Status != delivery.IssueTriaged {
			continue
		}
		if c, _, pErr := s.svc.ProposeCaseForIssuesInWorkspace(r.Context(), []string{iid}, ws.ID); pErr == nil && c != nil {
			created = append(created, c.ID)
		}
	}
	if len(created) > 0 {
		s.broadcastSSE(zone.Secure)
	}
	writeNoStoreJSON(w, 201, map[string]any{"proposed": len(created) > 0, "count": len(created), "case_ids": created})
}

func (s *Server) handleWorkspaceIssuesTriage(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	ws, ok := s.requireWorkspaceSecureOperator(w, wc)
	if !ok {
		return
	}
	var req struct {
		Handling        string    `json:"handling"`
		Mode            string    `json:"mode"`
		IssueIDs        []string  `json:"issue_ids"`
		CaseID          string    `json:"case_id"`
		Goal            string    `json:"goal,omitempty"`
		Details         string    `json:"details,omitempty"`
		AssignedSeat    string    `json:"assigned_seat,omitempty"`
		SessionID       string    `json:"session_id,omitempty"`
		AssignedSession string    `json:"assigned_session,omitempty"`
		Zone            zone.Zone `json:"zone,omitempty"`
		MaxMinutes      int       `json:"max_minutes,omitempty"`
		MaxCostUSD      float64   `json:"max_cost_usd,omitempty"`
		AutoInvestigate bool      `json:"auto_investigate,omitempty"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	allIssues, err := s.svc.ListIssues(r.Context(), zone.Secure)
	if err != nil {
		writeJSONError(w, 500, "cannot list issues")
		return
	}
	for _, raw := range req.IssueIDs {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		iss, exists := allIssues[id]
		if !exists || !s.svc.IssueBelongsToWorkspace(iss, ws) {
			writeJSONError(w, 403, "issue outside workspace")
			return
		}
	}
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	switch mode {
	case "set_handling":
		if len(req.IssueIDs) != 1 {
			writeJSONError(w, 400, "one issue is required")
			return
		}
		iz, hErr := s.svc.SetIssueHandling(r.Context(), req.IssueIDs[0], req.Handling)
		if hErr != nil {
			writeJSONError(w, 400, hErr.Error())
			return
		}
		s.broadcastSSE(zone.Secure)
		if iz == zone.Open {
			s.broadcastSSE(zone.Open)
		}
		writeNoStoreJSON(w, 200, map[string]string{"mode": mode})
	case "bundle_new_case", "bundle":
		bundleSess := strings.TrimSpace(req.SessionID)
		if bundleSess == "" {
			bundleSess = strings.TrimSpace(req.AssignedSession)
		}
		bundleSess = workspaceCaseSession(wc.current.ID, req.AssignedSeat, bundleSess)
		if seat := strings.TrimSpace(req.AssignedSeat); seat != "" && !slices.Contains(ws.Seats, seat) {
			writeJSONError(w, 403, "agent outside workspace")
			return
		}
		c, updated, bErr := s.svc.BundleIssuesIntoNewCaseWithSession(
			r.Context(), req.IssueIDs, req.CaseID, req.Goal, req.Details, req.AssignedSeat, bundleSess, req.Zone, req.MaxMinutes, req.MaxCostUSD,
		)
		if bErr != nil {
			writeJSONError(w, 400, bErr.Error())
			return
		}
		if req.AutoInvestigate {
			s.startAutoInvestigationIfIdle(c.ID)
		}
		s.broadcastSSE(zone.Secure)
		s.broadcastSSE(zone.Open)
		writeNoStoreJSON(w, 201, map[string]any{"mode": "bundle_new_case", "case": c, "issues": updated, "count": len(updated), "case_id": c.ID})
	case "assign_existing_case", "assign":
		targetCase, lErr := s.svc.LoadCase(r.Context(), strings.TrimSpace(req.CaseID))
		if lErr != nil || targetCase == nil || targetCase.WorkspaceID != wc.current.ID {
			writeJSONError(w, 403, "target case outside workspace")
			return
		}
		updated, aErr := s.svc.AssignIssuesToCase(r.Context(), req.IssueIDs, req.CaseID)
		if aErr != nil {
			writeJSONError(w, 400, aErr.Error())
			return
		}
		s.broadcastSSE(zone.Secure)
		s.broadcastSSE(zone.Open)
		writeNoStoreJSON(w, 200, map[string]any{"mode": "assign_existing_case", "case_id": strings.TrimSpace(req.CaseID), "issues": updated, "count": len(updated)})
	default:
		writeJSONError(w, 400, "invalid triage mode")
	}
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
	z := wc.zone
	current := wc.current
	rels, err := s.svc.ListReleases(r.Context(), z)
	if err != nil {
		writeJSONError(w, 500, "cannot list workspace releases")
		return
	}
	issues, err := s.svc.ListIssues(r.Context(), z)
	if err != nil {
		writeJSONError(w, 500, "cannot read issues")
		return
	}
	var resolved map[string]delivery.VerifiedDecision
	if z == zone.Secure {
		resolved, err = s.svc.AllResolvedDecisions(r.Context())
		if err != nil {
			writeJSONError(w, 500, "cannot read decisions")
			return
		}
	}
	pendingDeployDecs := s.pendingDeployDecisionIDs(r.Context(), z)
	existingArtifacts := map[string]bool{}
	if s.svc.Artifacts() != nil {
		if list, aErr := s.svc.Artifacts().ListVisible(r.Context(), z); aErr == nil {
			for _, rec := range list {
				existingArtifacts[rec.ArtifactURI] = true
			}
		}
	}
	wsRelIDs := make([]string, 0, len(rels))
	relArchiveByID := make(map[string]app.ReleaseArchiveMeta, len(rels))
	extTargets := make([]releaseExternalTarget, 0, len(rels))
	for _, id := range slices.Sorted(maps.Keys(rels)) {
		rel := rels[id]
		if rel.WorkspaceID != current.ID {
			continue
		}
		wsRelIDs = append(wsRelIDs, id)
		relArch := s.svc.GetReleaseArchive(rel.ReleaseID, z, rel.Zone)
		relArchiveByID[id] = relArch
		extTargets = append(extTargets, releaseExternalTarget{
			Release:  rel,
			Archived: relArch.Archived,
		})
	}
	asyncMode := r.URL.Query().Get("async") == "1"
	forceRefresh := r.URL.Query().Get("refresh") == "1"
	extSnapshots, extRefreshing := s.resolveReleaseExternalSnapshots(r.Context(), z, extTargets, nil, asyncMode, forceRefresh)

	rows := []map[string]any{}
	for _, id := range wsRelIDs {
		rel := rels[id]
		relArch := relArchiveByID[id]
		extSnap := extSnapshots[rel.ReleaseID]
		ciRep := extSnap.CIReport
		prRep := extSnap.PRReport

		if rel.State.CanDeploy() {
			s.reconcileReleaseCIAndPromote(r.Context(), &rel, ciRep, z)
		} else if !relArch.Archived && rel.State == delivery.ReleaseReleased && ciRep == nil {
			needsArtifactBackfill := slices.ContainsFunc(rel.TestSchedule, func(m delivery.TestMilestone) bool {
				return m.Workflow != "" && strings.TrimSpace(m.PublishArtifact) != "" &&
					!existingArtifacts["releases/"+rel.ReleaseID+"/"+m.MilestoneID] &&
					s.markArtifactBackfillAttempted(rel.ReleaseID, m.MilestoneID)
			})
			if needsArtifactBackfill {
				ciRep, _ = s.svc.InspectCommitCI(r.Context(), rel, rel.Deployment.CandidateSHA, z)
			}
		}
		waives := map[string]string{}
		for decID, d := range resolved {
			if mid, ok := strings.CutPrefix(d.RefID, rel.ReleaseID+":"); ok && d.Kind == string(caseflow.KindMilestoneWaive) && d.SelectedOption == "approve_waive" && d.ConsumedByEntity == "" {
				waives[mid] = decID
			}
		}
		effectiveIssues := s.svc.EffectiveIssuesForReadiness(r.Context(), rel, issues)
		readiness := rel.CheckReadiness(effectiveIssues, resolved)
		stageReadiness := s.computeStageReadiness(rel, effectiveIssues, resolved)
		if rel.State.CanDeploy() && prRep != nil {
			delivery.ApplyPRReadinessBlockers(&readiness, prRep)
			for stID, stRep := range stageReadiness {
				if rel.StageStates != nil && rel.StageStates[stID] == delivery.ReleaseReleased {
					continue
				}
				delivery.ApplyPRReadinessBlockers(&stRep, prRep)
				stageReadiness[stID] = stRep
			}
		}
		row := map[string]any{
			"release":                   rel,
			"readiness":                 readiness,
			"stage_readiness":           stageReadiness,
			"deploy_approval_requested": isDeployApprovalRequested(rel, pendingDeployDecs, resolved),
			"deploy_approval_approved":  isDeployApprovalApproved(rel, resolved),
			"approved_waive_decisions":  waives,
		}
		if ciRep != nil {
			row["ci_report"] = ciRep
		}
		if prRep != nil {
			row["pr_report"] = prRep
		}
		if relArch.Archived {
			row["archived"] = true
			row["archived_at"] = relArch.ArchivedAt
		}
		rows = append(rows, row)
	}
	profiles := slices.DeleteFunc(s.svc.ListProjects(z), func(p delivery.Project) bool { return p.WorkspaceID != current.ID })
	ws, _ := s.svc.Workspace(current.ID)
	targets := slices.DeleteFunc(slices.Clone(profiles), func(p delivery.Project) bool { return !slices.Contains(ws.Repositories, p.RepoID) })
	wsConns := s.svc.WorkspaceConnectors(ws, z)
	allSeats, _ := s.svc.ListSeats(r.Context(), z)
	wsSeats := map[string]archetype.Seat{}
	wsSeatIDs := make([]string, 0, len(ws.Seats))
	for _, sid := range ws.Seats {
		if st, ok := allSeats[sid]; ok {
			wsSeats[sid] = st
			wsSeatIDs = append(wsSeatIDs, sid)
		}
	}
	slices.Sort(wsSeatIDs)
	repoHeads, planners := s.buildRepoReleaseDefaults(r.Context(), z, ws.Repositories, wsConns, wsSeats)
	for _, p := range profiles {
		if p.DefaultPlannerSeat != "" && p.Zone == z {
			planners[p.RepoID] = p.DefaultPlannerSeat
		}
	}
	caseIDs, err := s.store.ListCases(r.Context())
	if err != nil {
		writeJSONError(w, 500, "cannot read workspace cases")
		return
	}
	releasedCases := map[string]bool{}
	for _, rel := range rels {
		if rel.State == delivery.ReleaseReleased {
			for _, cid := range rel.IncludedCases {
				releasedCases[cid] = true
			}
		}
	}
	visibleCases := map[string]bool{}
	cases := []map[string]any{}
	for _, id := range caseIDs {
		c, err := s.svc.LoadCase(r.Context(), id)
		if err != nil {
			writeJSONError(w, 500, "cannot read workspace case")
			return
		}
		if c != nil && !c.IsDismissedProposal() && c.WorkspaceID == current.ID && (z == zone.Secure || c.Zone == z) {
			visibleCases[c.ID] = true
			repoID := ""
			if c.AssignedSeat != "" {
				if st, ok := wsSeats[c.AssignedSeat]; ok {
					repoID = strings.TrimSpace(st.RepoID)
					if repoID == "" && strings.TrimSpace(st.Folder) != "" {
						repoID = filepath.Base(strings.TrimSpace(st.Folder))
					}
				}
			}
			arch := s.svc.GetCaseArchive(c.ID, z, c.Zone)
			cases = append(cases, map[string]any{
				"case_id":  c.ID,
				"goal":     c.Goal,
				"state":    string(c.State),
				"zone":     string(c.Zone),
				"repo_id":  repoID,
				"archived": arch.Archived,
				"released": releasedCases[c.ID],
			})
		}
	}
	visibleRels := make(map[string]bool, len(rels))
	for id, rel := range rels {
		if rel.WorkspaceID == current.ID && (z == zone.Secure || rel.Zone == zone.Open) {
			visibleRels[id] = true
		}
	}
	feedbacks, _ := s.svc.ListFeedback(r.Context(), z)
	fbByID := make(map[string]delivery.Feedback, len(feedbacks))
	for _, fb := range feedbacks {
		fbByID[fb.FeedbackID] = fb
	}
	origins := s.svc.ConnectorProviderOrigins(z)
	type wsIssueView struct {
		delivery.Issue
		Tainted       bool                    `json:"tainted"`
		ExternalLinks []delivery.ExternalLink `json:"external_links,omitempty"`
	}
	visibleIssues := make(map[string]bool)
	items := make([]wsIssueView, 0)
	for _, key := range slices.Sorted(maps.Keys(issues)) {
		issue := issues[key]
		if !visibleCases[issue.ActiveCaseID] && !s.svc.IssueBelongsToWorkspace(issue, ws) {
			continue
		}
		proj, ok := delivery.ProjectIssueForZone(issue, z, visibleCases, visibleRels, nil)
		if !ok {
			continue
		}
		if issArch := s.svc.GetIssueArchive(proj.IssueID, z, proj.Zone); issArch.Archived {
			proj.Archived = true
			proj.ArchivedAt = issArch.ArchivedAt
		}
		visibleIssues[proj.IssueID] = true
		items = append(items, wsIssueView{
			Issue:         proj,
			Tainted:       proj.IsTainted(fbByID),
			ExternalLinks: delivery.ResolveExternalLinks(proj.ExternalRef, proj.ExternalURL, proj.ExternalPRRefs, proj.ExternalPRURLs, origins),
		})
	}
	type wsFeedbackView struct {
		delivery.Feedback
		Tainted       bool                    `json:"tainted"`
		ExternalLinks []delivery.ExternalLink `json:"external_links,omitempty"`
	}
	fbViews := make([]wsFeedbackView, 0)
	for _, fb := range feedbacks {
		if fb.LinkedIssueID == "" || !visibleIssues[fb.LinkedIssueID] {
			continue
		}
		var linkedPtr *delivery.Issue
		if iss, ok := issues[fb.LinkedIssueID]; ok {
			linkedPtr = &iss
		}
		fb.Status = delivery.DeriveFeedbackStatus(fb, linkedPtr)
		if fbArch := s.svc.GetFeedbackArchive(fb.FeedbackID, z, fb.OriginZone); fbArch.Archived {
			fb.Archived = true
			fb.ArchivedAt = fbArch.ArchivedAt
		}
		fbViews = append(fbViews, wsFeedbackView{
			Feedback:      fb,
			Tainted:       fb.IsTainted(),
			ExternalLinks: delivery.ResolveExternalLinks(fb.ExternalRef, fb.ExternalURL, nil, nil, origins),
		})
	}
	writeNoStoreJSON(w, 200, map[string]any{
		"zone":                           z,
		"releases":                       rows,
		"external_refreshing":            extRefreshing,
		"projects":                       profiles,
		"connectors":                     wsConns,
		"workspaces":                     []workspace.Workspace{ws},
		"seat_ids":                       wsSeatIDs,
		"repo_heads":                     repoHeads,
		"workspace_contexts":             workspaceContexts([]workspace.Workspace{ws}, z),
		"target_projects":                targetProjectMap([]workspace.Workspace{ws}, z),
		"release_targets":                s.releaseTargetDefaults(r.Context(), targets, rels, z),
		"today":                          time.Now().Format("2006-01-02"),
		"cases":                          cases,
		"issues":                         items,
		"feedbacks":                      fbViews,
		"release_planners":               planners,
		"can_rollback_workspace_release": wc.isAdmin() && wc.isSecure(),
		"can_manage_workspace_targets":   wc.isAdmin() && wc.isSecure(),
		"can_operate_workspace_release":  wc.canOperate() && wc.isSecure(),
		"can_plan_workspace_release":     wc.canOperate() && wc.isSecure() && len(profiles) > 0,
	})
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
