package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"io"
	"log"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func validWorkspaceRole(role string) bool {
	return role == "admin" || role == "operator" || role == "viewer"
}

type workspaceChoice struct {
	ID   string `json:"workspace_id"`
	Name string `json:"name"`
	Role string `json:"role"`
}

// Workspace requests have a closed HTTP surface. Node handlers can return node-wide
// aggregates and must never run with a workspace administrator's privileges.
func (s *Server) serveWorkspace(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost && r.URL.Path == "/api/logout" {
		s.logout(w, r)
		return
	}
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
		return
	}
	z, ok := s.authorizeZoneParam(w, r)
	if !ok {
		return
	}
	_, pattern := s.mux.Handler(r)
	if current.Role != "viewer" && (pattern == "POST /api/cases" ||
		pattern == "POST /api/cases/archive-completed" ||
		pattern == "POST /api/cases/{caseID}/solve" ||
		pattern == "POST /api/cases/{caseID}/steer" ||
		pattern == "POST /api/cases/{caseID}/archive" ||
		pattern == "POST /api/cases/{caseID}/protected-paths/request" ||
		pattern == "POST /api/cases/{caseID}/steps" ||
		pattern == "POST /api/cases/{caseID}/plan-steps" ||
		pattern == "POST /api/cases/{caseID}/investigate" ||
		pattern == "POST /api/cases/{caseID}/run") {
		r.Header.Set("X-Nerv-Workspace", current.ID)
		s.mux.ServeHTTP(w, r)
		return
	}
	if current.Role != "viewer" && z == zone.Secure && (pattern == "POST /api/releases" || pattern == "POST /api/seats/{seatID}/ask" || pattern == "POST /api/seats/{seatID}/cancel" || pattern == "POST /api/decisions/ask") {
		r.Header.Set("X-Nerv-Workspace", current.ID)
		if pattern == "POST /api/seats/{seatID}/ask" {
			r = r.WithContext(app.WithMCPCallerScope(r.Context(), app.MCPCallerScope{
				WorkspaceID: current.ID,
				Role:        current.Role,
			}))
		}
		s.mux.ServeHTTP(w, r)
		return
	}
	r.Header.Set("X-Nerv-Workspace", current.ID)
	if current.Role == "admin" && z == zone.Secure && (pattern == "POST /api/decisions/evidence" || pattern == "POST /api/decisions/resolve") {
		s.mux.ServeHTTP(w, r)
		return
	}
	if pattern == "GET /api/releases/{releaseID}/milestones/{milestoneID}/attachments/{fileID}" {
		segment, _, _ := strings.Cut(strings.TrimPrefix(r.URL.EscapedPath(), "/api/releases/"), "/")
		id, err := url.PathUnescape(segment)
		if err != nil {
			writeJSONError(w, 404, "release unavailable")
			return
		}
		rels, err := s.svc.ListReleases(r.Context(), z)
		if err != nil {
			writeJSONError(w, 500, "cannot read workspace releases")
			return
		}
		if rel, ok := rels[id]; !ok || rel.WorkspaceID != current.ID || (z != zone.Secure && rel.Zone != zone.Open) {
			writeJSONError(w, 404, "attachment not found")
			return
		}
		s.mux.ServeHTTP(w, r)
		return
	}
	if current.Role != "viewer" && (z == zone.Secure || pattern == "POST /api/releases/{releaseID}/tests") {
		switch pattern {
		case "POST /api/releases/{releaseID}/tests", "POST /api/releases/{releaseID}/milestones/{milestoneID}", "POST /api/releases/{releaseID}/milestones/{milestoneID}/attachments", "POST /api/releases/{releaseID}/request-deploy", "POST /api/releases/{releaseID}/request-waive", "POST /api/releases/{releaseID}/deploy", "POST /api/releases/{releaseID}/merge-prs", "POST /api/releases/{releaseID}/rollback", "POST /api/releases/{releaseID}/archive", "PATCH /api/releases/{releaseID}":
			if pattern == "POST /api/releases/{releaseID}/rollback" && current.Role != "admin" {
				writeJSONError(w, 403, "workspace administrator required to roll back")
				return
			}
			segment, _, _ := strings.Cut(strings.TrimPrefix(r.URL.EscapedPath(), "/api/releases/"), "/")
			id, err := url.PathUnescape(segment)
			if err != nil {
				writeJSONError(w, 404, "release unavailable")
				return
			}
			rels, err := s.svc.ListReleases(r.Context(), z)
			if err != nil || rels[id].WorkspaceID != current.ID || rels[id].Zone != z {
				writeJSONError(w, 404, "release unavailable")
				return
			}
			s.mux.ServeHTTP(w, r)
			return
		}
	}
	switch {
	case r.Method == "POST" && r.URL.Path == "/api/stream/ticket":
		s.issueStreamTicket(w, r, current.ID)
	case r.Method == "GET" && r.URL.Path == "/api/menus":
		inboxBadge := len(s.managedHandoffsForWorkspace(r, z, current.ID))
		if cards, err := s.reviewInbox(r.Context()); err == nil {
			for _, card := range cards {
				c, err := s.svc.LoadCase(r.Context(), card.CaseID)
				if err != nil || c == nil || c.WorkspaceID != current.ID {
					continue
				}
				if _, ok := s.svc.Workspace(c.WorkspaceID); !ok {
					continue
				}
				if !nodeAdmin && !validWorkspaceRole(session.grant.WorkspaceRoles[c.WorkspaceID]) {
					continue
				}
				if z == zone.Open && (c.Zone != zone.Open || card.Zone == zone.Secure || card.Kind == caseflow.KindDeclassify) {
					continue
				}
				inboxBadge++
			}
		}
		caseBadge := 0
		if caseIDs, err := s.store.ListCases(r.Context()); err == nil {
			for _, cid := range caseIDs {
				c, err := s.svc.LoadCase(r.Context(), cid)
				if err != nil || c == nil || c.WorkspaceID != current.ID || c.IsDismissedProposal() {
					continue
				}
				if (z == zone.Secure || c.Zone == zone.Open) && !s.svc.GetCaseArchive(c.ID, z, c.Zone).Archived {
					caseBadge++
				}
			}
		}
		releaseBadge := 0
		if rels, err := s.svc.ListReleases(r.Context(), z); err == nil {
			for _, rel := range rels {
				if rel.WorkspaceID == current.ID && (z == zone.Secure || rel.Zone == zone.Open) && rel.State.CanDeploy() && !s.svc.GetReleaseArchive(rel.ReleaseID, z, rel.Zone).Archived {
					releaseBadge++
				}
			}
		}
		menus := []MenuEntry{
			{ID: "inbox", Title: "결정 수신함", Path: "/inbox", Badge: inboxBadge},
			{ID: "cases", Title: "케이스", Path: "/cases", Badge: caseBadge},
			{ID: "releases", Title: "릴리즈 및 배포", Path: "/releases", Badge: releaseBadge},
			{ID: "hub", Title: "산출물 저장소", Path: "/hub"},
		}
		writeNoStoreJSON(w, 200, map[string]any{"zone": z, "can_operate": current.Role != "viewer", "node_admin": nodeAdmin, "workspace": current, "workspaces": choices, "can_switch_zone": s.authenticate(r) != privOpenOnly, "menus": menus})
	case r.URL.Path == "/api/remote-handoffs" && (r.Method == "GET" || r.Method == "POST"):
		s.remoteInboxForWorkspace(w, r, current.ID)
	case r.Method == "GET" && r.URL.Path == "/api/settings":
		writeNoStoreJSON(w, 200, map[string]any{"zone": z, "workspace_id": current.ID, "workspace_role": current.Role, "node_admin": nodeAdmin, "deployment_tier": s.svc.DeploymentTier(), "issuer": s.users.externalIssuer()})
	case r.Method == "GET" && r.URL.Path == "/api/seats":
		s.handleWorkspaceSeats(w, r, current, z)
	case r.Method == "GET" && r.URL.Path == "/api/inbox":
		cards, err := s.reviewInbox(r.Context())
		if err != nil {
			writeJSONError(w, 500, "cannot read workspace inbox")
			return
		}
		wsObj, _ := s.svc.Workspace(current.ID)
		allSeats, _ := s.svc.ListSeats(r.Context(), z)
		wsSeats := make(map[string]archetype.Seat)
		for id, st := range allSeats {
			if slices.Contains(wsObj.Seats, id) {
				wsSeats[id] = st
			}
		}
		var fullCards []caseflow.DecisionItem
		var summaryCards []any
		for _, card := range cards {
			c, err := s.svc.LoadCase(r.Context(), card.CaseID)
			if err != nil {
				writeJSONError(w, 500, "cannot read workspace case")
				return
			}
			if c == nil || c.WorkspaceID != current.ID {
				continue
			}
			if _, ok := s.svc.Workspace(c.WorkspaceID); !ok {
				continue
			}
			if !nodeAdmin && !validWorkspaceRole(session.grant.WorkspaceRoles[c.WorkspaceID]) {
				continue
			}
			if z == zone.Open && (c.Zone != zone.Open || card.Zone == zone.Secure || card.Kind == caseflow.KindDeclassify) {
				continue
			}
			if current.Role == "admin" && z == zone.Secure && s.workspaceDecisionAllowed(r, card) {
				fullCards = append(fullCards, card)
				continue
			}
			summaryCards = append(summaryCards, map[string]any{"case_id": c.ID, "workspace_id": c.WorkspaceID, "decision_id": card.DecisionID, "kind": card.Kind, "headline": card.Headline, "blocking_impact": card.BlockingImpact})
		}
		preferred := make(map[string]string, len(wsSeats))
		for id := range wsSeats {
			preferred[id] = workspace.SeatSessionID(current.ID, id)
		}
		writeNoStoreJSON(w, 200, s.buildInboxPayload(r, z, cards, fullCards, summaryCards, wsSeats, preferred, current.ID))
	case r.Method == "POST" && r.URL.Path == "/api/workspace/sync-issues":
		if current.Role == "viewer" {
			writeJSONError(w, 403, "workspace operator or admin required")
			return
		}
		if s.svc.DeploymentTier() == "airgapped" {
			writeJSONError(w, 403, "external connector sync is disabled in airgapped tier")
			return
		}
		ws, ok := s.svc.Workspace(current.ID)
		if !ok {
			writeJSONError(w, 404, "workspace unavailable")
			return
		}
		wsConns := s.svc.WorkspaceConnectors(ws, z)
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
			if allIssues, lErr := s.svc.ListIssues(r.Context(), z); lErr == nil {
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
					if c, _, pErr := s.svc.ProposeCaseForIssues(r.Context(), []string{iid}); pErr == nil && c != nil {
						proposedCount++
					}
				}
			}
		}
		s.broadcastSSE(zone.Secure)
		if z == zone.Open {
			s.broadcastSSE(zone.Open)
		}
		writeNoStoreJSON(w, 200, map[string]any{
			"workspace_id": current.ID,
			"synced":       synced,
			"opened":       opened,
			"updated":      updated,
			"proposed":     proposedCount,
			"errors":       syncErrs,
		})
	case r.Method == "POST" && r.URL.Path == "/api/issues/propose":
		if current.Role == "viewer" || z != zone.Secure {
			writeJSONError(w, 403, "workspace operator or admin in secure zone required")
			return
		}
		ws, ok := s.svc.Workspace(current.ID)
		if !ok {
			writeJSONError(w, 404, "workspace unavailable")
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
			c, dec, pErr := s.svc.ProposeCaseForIssues(r.Context(), cleanIDs)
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
			if c, _, pErr := s.svc.ProposeCaseForIssues(r.Context(), []string{iid}); pErr == nil && c != nil {
				created = append(created, c.ID)
			}
		}
		if len(created) > 0 {
			s.broadcastSSE(zone.Secure)
		}
		writeNoStoreJSON(w, 201, map[string]any{"proposed": len(created) > 0, "count": len(created), "case_ids": created})
	case r.Method == "POST" && r.URL.Path == "/api/issues/triage":
		if current.Role == "viewer" || z != zone.Secure {
			writeJSONError(w, 403, "workspace operator or admin in secure zone required")
			return
		}
		ws, ok := s.svc.Workspace(current.ID)
		if !ok {
			writeJSONError(w, 404, "workspace unavailable")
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
			bundleSess = workspaceCaseSession(current.ID, req.AssignedSeat, bundleSess)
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
			if lErr != nil || targetCase == nil || targetCase.WorkspaceID != current.ID {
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
	case r.Method == "POST" && pattern == "POST /api/issues/{issueID}/close":
		if current.Role == "viewer" || z != zone.Secure {
			writeJSONError(w, 403, "workspace operator or admin in secure zone required")
			return
		}
		ws, ok := s.svc.Workspace(current.ID)
		if !ok {
			writeJSONError(w, 404, "workspace unavailable")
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
	case r.Method == "GET" && r.URL.Path == "/api/cases":
		ws, _ := s.svc.Workspace(current.ID)
		s.serveCases(w, r, &ws, current.Role)
	case r.Method == "GET" && r.URL.Path == "/api/secure/hub":
		if z != zone.Secure {
			writeJSONError(w, http.StatusForbidden, "secure hub requires secure zone access")
			return
		}
		s.serveHubForZone(w, r, zone.Secure, current.ID)
	case r.Method == "GET" && r.URL.Path == "/api/open/hub":
		s.serveHubForZone(w, r, zone.Open, current.ID)
	case r.Method == "POST" && r.URL.Path == "/api/declassify":
		if current.Role == "viewer" || z != zone.Secure {
			writeJSONError(w, http.StatusForbidden, "workspace operator access in secure zone required")
			return
		}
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
		if cErr != nil || cObj == nil || cObj.WorkspaceID != current.ID {
			writeJSONError(w, http.StatusForbidden, "case outside workspace")
			return
		}
		if s.svc.Artifacts() != nil {
			rec, ok, lErr := s.svc.Artifacts().Lookup(r.Context(), zone.Secure, strings.TrimSpace(req.SourceURI))
			wsCases, wsReleases, wsSeats := s.workspaceArtifactScope(r.Context(), zone.Secure, current.ID)
			if lErr != nil || !ok || !artifactBelongsToWorkspace(rec, current.ID, wsCases, wsReleases, wsSeats) {
				writeJSONError(w, http.StatusForbidden, "artifact outside workspace")
				return
			}
		}
		r.Body = io.NopCloser(bytes.NewReader(rawBody))
		s.handleRequestDeclassify(w, r)
	case r.Method == "GET" && r.URL.Path == "/api/releases":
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
			readiness := rel.CheckReadiness(issues, resolved)
			stageReadiness := s.computeStageReadiness(rel, issues, resolved)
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
			"can_rollback_workspace_release": current.Role == "admin" && z == zone.Secure,
			"can_manage_workspace_targets":   current.Role == "admin" && z == zone.Secure,
			"can_operate_workspace_release":  current.Role != "viewer" && z == zone.Secure,
			"can_plan_workspace_release":     current.Role != "viewer" && z == zone.Secure && len(profiles) > 0,
		})

	case r.URL.Path == "/api/workspace/projects" && z == zone.Secure:
		s.workspaceProjects(w, r, current)
	case r.Method == "GET" && r.URL.Path == "/api/projects":
		profiles := s.svc.ListProjects(z)
		writeNoStoreJSON(w, 200, map[string]any{"zone": z, "projects": slices.DeleteFunc(profiles, func(p delivery.Project) bool { return p.WorkspaceID != current.ID })})
	case r.Method == "POST" && r.URL.Path == "/api/projects" && current.Role == "admin" && z == zone.Secure:
		ws, ok := s.svc.Workspace(current.ID)
		if !ok {
			writeJSONError(w, 404, "workspace not found")
			return
		}
		s.upsertProject(w, r, &ws)
	case r.Method == "PUT" && strings.HasPrefix(r.URL.Path, "/api/projects/") && !strings.Contains(strings.TrimPrefix(r.URL.Path, "/api/projects/"), "/") && current.Role == "admin" && z == zone.Secure:
		ws, ok := s.svc.Workspace(current.ID)
		if !ok {
			writeJSONError(w, 404, "workspace not found")
			return
		}
		r.SetPathValue("projectID", strings.TrimPrefix(r.URL.Path, "/api/projects/"))
		s.upsertProject(w, r, &ws)
	case r.Method == "DELETE" && strings.HasPrefix(r.URL.Path, "/api/projects/") && !strings.Contains(strings.TrimPrefix(r.URL.Path, "/api/projects/"), "/") && current.Role == "admin" && z == zone.Secure:
		ws, ok := s.svc.Workspace(current.ID)
		if !ok {
			writeJSONError(w, 404, "workspace not found")
			return
		}
		s.deleteProject(w, r, strings.TrimPrefix(r.URL.Path, "/api/projects/"), &ws)
	case r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/api/projects/") && strings.HasSuffix(r.URL.Path, "/validate") && current.Role == "admin" && z == zone.Secure:
		ws, ok := s.svc.Workspace(current.ID)
		if !ok {
			writeJSONError(w, 404, "workspace not found")
			return
		}
		pid := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/projects/"), "/validate")
		s.validateProject(w, r, pid, &ws)
	case r.Method == "PUT" && r.URL.Path == "/api/workspace/membership" && current.Role == "admin" && s.users != nil:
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
		if session != nil && session.life.Err() != nil {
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
			delete(rec.WorkspaceRoles, current.ID)
		} else {
			rec.WorkspaceRoles[current.ID] = req.Role
		}
		if err := s.users.replaceLocked(rec, false); err != nil {
			writeJSONError(w, 500, "cannot persist membership")
			return
		}
		writeNoStoreJSON(w, 200, map[string]bool{"saved": true})
	default:
		writeJSONError(w, 403, "action unavailable for this workspace role")
	}
}

func (s *Server) saveWorkspace(w http.ResponseWriter, r *http.Request) {
	if s.authenticate(r) != privSecureManager {
		writeJSONError(w, 403, "node administrator required")
		return
	}
	var req struct {
		workspace.Workspace
		Description *string `json:"description"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	ws := req.Workspace
	ws.Name = strings.TrimSpace(ws.Name)
	if !workspace.ValidID(ws.ID) || ws.Name == "" || len(ws.Name) > 255 {
		writeJSONError(w, 400, "invalid workspace ID or name")
		return
	}
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	path := s.effectiveConfigPath()
	cfg, err := config.Load(path)
	if errors.Is(err, os.ErrNotExist) {
		cfg = &config.Config{}
	} else if err != nil {
		writeJSONError(w, 500, "cannot read node configuration")
		return
	}
	seats, err := s.svc.ListSeats(r.Context(), zone.Secure)
	if err != nil {
		writeJSONError(w, 500, "cannot read node agents")
		return
	}
	for _, id := range ws.Seats {
		if _, ok := seats[id]; !ok {
			writeJSONError(w, 400, "unknown agent")
			return
		}
	}
	for _, id := range ws.Repositories {
		if _, ok := cfg.Repos[id]; !ok {
			writeJSONError(w, 400, "unknown repository")
			return
		}
	}
	if len(ws.Connectors) > 0 {
		knownConns := make(map[string]bool)
		if conns, cErr := s.svc.ListConnectors(zone.Secure); cErr == nil {
			for _, c := range conns {
				knownConns[c.Name] = true
			}
		}
		for name := range cfg.Integrations {
			knownConns[name] = true
		}
		for _, id := range ws.Connectors {
			if !knownConns[id] {
				writeJSONError(w, 400, "unknown connector")
				return
			}
		}
	}
	if cfg.Workspaces == nil {
		cfg.Workspaces = map[string]workspace.Workspace{}
	}
	ws.Description = cfg.Workspaces[ws.ID].Description
	if req.Description != nil {
		ws.Description = strings.TrimSpace(*req.Description)
	}
	ws.Projects = cfg.Workspaces[ws.ID].Projects
	cfg.Workspaces[ws.ID] = ws
	projectsChanged := false
	for _, pid := range slices.Sorted(maps.Keys(cfg.Projects)) {
		p := cfg.Projects[pid]
		if p.WorkspaceID != ws.ID {
			continue
		}
		if p.RepoID != "" && !slices.Contains(ws.Repositories, p.RepoID) {
			writeJSONError(w, 400, fmt.Sprintf("deployment target %s uses repository %q which is not in workspace %s repositories", p.ProjectID, p.RepoID, ws.ID))
			return
		}
		if planner := strings.TrimSpace(p.DefaultPlannerSeat); planner != "" && !slices.Contains(ws.Seats, planner) {
			if _, exists := seats[planner]; !exists {
				// Clear orphaned planner seat reference left behind by a deleted or renamed agent
				// so updating workspace seats does not deadlock on stale config.
				p.DefaultPlannerSeat = ""
				cfg.Projects[pid] = p
				projectsChanged = true
				continue
			}
			writeJSONError(w, 400, fmt.Sprintf("deployment target %s uses default_planner_seat %q which is not in workspace %s seats", p.ProjectID, planner, ws.ID))
			return
		}
	}
	if err = config.SaveAtomic(path, cfg); err != nil {
		writeJSONError(w, 400, "could not save workspace configuration: "+err.Error())
		return
	}
	s.svc.WithWorkspaces(cfg.Workspaces)
	if projectsChanged {
		s.svc.WithProjects(cfg.Projects)
	}
	s.broadcastSSE(zone.Secure)
	writeNoStoreJSON(w, 200, ws)
}

// persistRenamedSeatInConfig updates [workspaces.*.seats] and [projects.*].default_planner_seat
// in nerv.toml when a seat is renamed so workspace and deployment stage bindings survive restarts.
func (s *Server) persistRenamedSeatInConfig(oldSeatID, newSeatID string) {
	if oldSeatID == "" || newSeatID == "" || oldSeatID == newSeatID {
		return
	}
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	path := s.effectiveConfigPath()
	if strings.TrimSpace(path) == "" {
		return
	}
	cfg, err := config.Load(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Printf("warn: persistRenamedSeatInConfig(%q -> %q) failed to load %s: %v", oldSeatID, newSeatID, path, err)
		}
		return
	}
	if cfg == nil || (len(cfg.Workspaces) == 0 && len(cfg.Projects) == 0) {
		return
	}
	changed := false
	for id, ws := range cfg.Workspaces {
		seats := make([]string, 0, len(ws.Seats))
		wsChanged := false
		for _, sid := range ws.Seats {
			if sid == oldSeatID {
				wsChanged = true
				if !slices.Contains(seats, newSeatID) {
					seats = append(seats, newSeatID)
				}
				continue
			}
			if !slices.Contains(seats, sid) {
				seats = append(seats, sid)
			}
		}
		if wsChanged {
			ws.Seats = seats
			cfg.Workspaces[id] = ws
			changed = true
		}
	}
	projectsChanged := false
	for pid, p := range cfg.Projects {
		if strings.TrimSpace(p.DefaultPlannerSeat) == oldSeatID {
			p.DefaultPlannerSeat = newSeatID
			cfg.Projects[pid] = p
			projectsChanged = true
			changed = true
		}
	}
	if !changed {
		return
	}
	if err := config.SaveAtomic(path, cfg); err != nil {
		log.Printf("warn: persistRenamedSeatInConfig(%q -> %q) failed to save %s: %v", oldSeatID, newSeatID, path, err)
		return
	}
	s.svc.WithWorkspaces(cfg.Workspaces)
	if projectsChanged {
		s.svc.WithProjects(cfg.Projects)
	}
}

func (s *Server) workspaceDecisionAllowed(r *http.Request, card caseflow.DecisionItem) bool {
	id := r.Header.Get("X-Nerv-Workspace")
	if id == "" {
		return true
	}
	c, err := s.svc.LoadCase(r.Context(), card.CaseID)
	if err != nil || c == nil || c.WorkspaceID != id || c.Zone != zone.Secure {
		return false
	}
	switch card.Kind {
	case caseflow.KindCasePropose,
		caseflow.KindPactRatify,
		caseflow.KindBudgetTripped,
		caseflow.KindRetriesExhausted,
		caseflow.KindContest,
		caseflow.KindContractRetire,
		caseflow.KindDelegateFailover,
		caseflow.KindAgentClarify,
		caseflow.KindProtectedPaths:
		return true
	case caseflow.KindDeployApprove, caseflow.KindMilestoneWaive:
		rels, err := s.svc.ListReleases(r.Context(), zone.Secure)
		if err != nil {
			return false
		}
		for _, rel := range rels {
			if rel.WorkspaceID != id || rel.Zone != zone.Secure {
				continue
			}
			if card.Kind == caseflow.KindDeployApprove && card.RefID == rel.ReleaseID {
				return true
			}
			if card.Kind == caseflow.KindMilestoneWaive && slices.ContainsFunc(rel.TestSchedule, func(m delivery.TestMilestone) bool { return card.RefID == rel.ReleaseID+":"+m.MilestoneID }) {
				return true
			}
		}
		return false
	default:
		// Node-level security gates (declassify, provision_seat, untaint/tainted_merge) stay node-admin only.
		return false
	}
}

// Namespace explicitly named conversations too, so names cannot select another
// workspace's session or a user's private transcript.
func workspaceCaseSession(ws, seat, name string) string {
	if strings.TrimSpace(seat) == "" {
		return ""
	}
	primary := workspace.SeatSessionID(ws, strings.TrimSpace(seat))
	name = strings.TrimSpace(name)
	if name == "" || name == "default" || name == primary {
		return primary
	}
	if strings.HasPrefix(name, primary+"-") && workspace.ValidID(name) {
		return name
	}
	if workspace.ValidID(name) && len(primary)+1+len(name) <= 64 {
		return primary + "-" + name
	}
	sum := sha256.Sum256([]byte(name))
	return primary + "-" + hex.EncodeToString(sum[:8])
}

func (s *Server) workspaceSessionAccessible(r *http.Request, ws, seat, session string) bool {
	primary := workspace.SeatSessionID(ws, seat)
	if session == primary || strings.HasPrefix(session, primary+"-") {
		return true
	}
	if strings.HasPrefix(session, "dock-u-") {
		return session == userDockSessionID(r, ws)
	}
	// Only a node manager may resume older sessions without a workspace binding.
	return !strings.HasPrefix(session, "ws-") && s.authenticate(r) == privSecureManager
}

// userDockSessionID derives a stable per-user dock session ID so concurrent workspace users
// sharing the same seat never mix their private dock conversations.
func userDockSessionID(r *http.Request, workspaceID string) string {
	sess := requestSession(r)
	identity := "node" // workspace routing authenticates static node administrators before calling here
	if sess != nil {
		identity = sess.grant.Issuer + "\x00" + sess.grant.Subject
	}
	sum := sha256.Sum256([]byte(workspaceID + "\x00" + identity))
	return "dock-u-" + hex.EncodeToString(sum[:16])
}

func (s *Server) handleWorkspaceSeats(w http.ResponseWriter, r *http.Request, current workspaceChoice, z zone.Zone) {
	ws, ok := s.svc.Workspace(current.ID)
	if !ok {
		writeJSONError(w, 404, "workspace not found")
		return
	}
	allSeats, err := s.svc.ListSeats(r.Context(), z)
	if err != nil {
		writeJSONError(w, 500, "cannot read workspace seats")
		return
	}
	filteredSeats := make(map[string]archetype.Seat)
	for id, st := range allSeats {
		if z == zone.Open && st.Zone != zone.Open {
			continue
		}
		if slices.Contains(ws.Seats, id) {
			filteredSeats[id] = st
		}
	}
	activeRuns := s.svc.ListActiveRuns(z)
	allInquiries, _ := s.svc.SeatInquiriesForRuns(r.Context(), z, activeRuns)
	preferred := make(map[string]string, len(filteredSeats))
	filteredInquiries := make(map[string][]app.SeatInquiry, len(filteredSeats))
	prefSess := userDockSessionID(r, current.ID)
	caseAccess := make(map[string]bool)
	for id := range filteredSeats {
		preferred[id] = workspace.SeatSessionID(current.ID, id)
		var visible []app.SeatInquiry
		for _, inq := range allInquiries[id] {
			if inq.WorkspaceID != current.ID {
				continue
			}
			if cid := strings.TrimSpace(inq.CaseID); cid != "" {
				allowed, checked := caseAccess[cid]
				if !checked {
					c, lErr := s.svc.LoadCase(r.Context(), cid)
					allowed = lErr == nil && c != nil && c.WorkspaceID == current.ID && zone.CanFlowDirect(c.Zone, z)
					caseAccess[cid] = allowed
				}
				if !allowed {
					continue
				}
			}
			if inq.CaseID == "" && !workspaceRunVisible(current.ID, prefSess, inq.WorkspaceID, inq.SessionID, id, "") {
				continue
			}
			visible = append(visible, inq)
		}
		if len(visible) > 0 {
			filteredInquiries[id] = visible
		}
	}
	var visibleRuns []app.ActiveRunInfo
	for _, run := range activeRuns {
		if _, ok := filteredSeats[run.SeatID]; !ok {
			continue
		}
		if !workspaceRunVisible(current.ID, prefSess, run.WorkspaceID, run.SessionID, run.SeatID, run.CaseID) {
			continue
		}
		visibleRuns = append(visibleRuns, run)
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"zone":               z,
		"workspace_id":       current.ID,
		"seats":              filteredSeats,
		"preferred_sessions": preferred,
		"private_session":    prefSess,
		"active_runs":        visibleRuns,
		"inquiries":          filteredInquiries,
	})
}

func (s *Server) seatRuntimeStatesForRequest(r *http.Request, z zone.Zone, seats map[string]archetype.Seat, runs []app.ActiveRunInfo) map[string]app.SeatRuntimeState {
	ws := r.Header.Get("X-Nerv-Workspace")
	if ws == "" {
		return s.svc.SeatRuntimeStates(z, runs)
	}
	private := userDockSessionID(r, ws)
	return s.svc.VisibleSeatRuntimeStates(z, runs, func(seat, session string) bool {
		_, ok := seats[seat]
		return ok && workspaceRunVisible(ws, private, ws, session, seat, "")
	})
}

// The same projection governs workspace snapshots and live output.
func workspaceRunVisible(workspaceID, dockSession, runWorkspace, runSession, seat, caseID string) bool {
	shared := workspace.SeatSessionID(workspaceID, seat)
	return workspaceID != "" && workspaceID == runWorkspace && (caseID != "" || runSession == dockSession || runSession == shared || strings.HasPrefix(runSession, shared+"-"))
}

func workspaceProjectList(ws workspace.Workspace, z zone.Zone) []workspace.Project {
	var projects []workspace.Project
	if z == zone.Secure {
		for _, id := range slices.Sorted(maps.Keys(ws.Projects)) {
			projects = append(projects, ws.Projects[id])
		}
	}
	return projects
}

func (s *Server) workspaceProjects(w http.ResponseWriter, r *http.Request, current workspaceChoice) {
	if r.Method == http.MethodGet {
		ws, _ := s.svc.Workspace(current.ID)
		ids, err := s.store.ListCases(r.Context())
		if err != nil {
			writeJSONError(w, 500, "cannot read project cases")
			return
		}
		cases := map[string][]map[string]string{}
		for _, id := range ids {
			c, err := s.svc.LoadCase(r.Context(), id)
			if err != nil {
				writeJSONError(w, 500, "cannot read project case")
				return
			}
			if c != nil && c.WorkspaceID == ws.ID && c.ProjectID != "" {
				cases[c.ProjectID] = append(cases[c.ProjectID], map[string]string{"id": id, "goal": c.Goal, "state": string(c.State)})
			}
		}
		writeNoStoreJSON(w, 200, map[string]any{"project_cases": cases, "workspace_projects": workspaceProjectList(ws, zone.Secure), "project_workspace": ws.ID, "can_manage_workspace_projects": current.Role == "admin", "project_repositories": ws.Repositories, "project_connectors": ws.Connectors, "projects": slices.DeleteFunc(s.svc.ListProjects(zone.Secure), func(p delivery.Project) bool { return p.WorkspaceID != ws.ID })})
		return
	}
	if current.Role != "admin" {
		writeJSONError(w, 403, "workspace administrator required")
		return
	}
	if r.Method != http.MethodPut && r.Method != http.MethodPost && r.Method != http.MethodDelete {
		writeJSONError(w, 405, "unsupported project operation")
		return
	}
	var p workspace.Project
	if !decodeRequiredJSONBody(w, r, &p) {
		return
	}
	p.Name = strings.TrimSpace(p.Name)
	if !workspace.ValidID(p.ID) || (r.Method != http.MethodDelete && p.Name == "") {
		writeJSONError(w, 400, "invalid project ID or name")
		return
	}
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	path := s.effectiveConfigPath()
	cfg, err := config.Load(path)
	if err != nil {
		writeJSONError(w, 500, "cannot read workspace configuration")
		return
	}
	ws, exists := cfg.Workspaces[current.ID]
	if !exists {
		writeJSONError(w, 404, "workspace unavailable")
		return
	}
	_, exists = ws.Projects[p.ID]
	if r.Method == http.MethodPost && exists {
		writeJSONError(w, 409, "project already exists")
		return
	}
	if r.Method != http.MethodPost && !exists {
		writeJSONError(w, 404, "project unavailable")
		return
	}
	if ws.Projects == nil {
		ws.Projects = make(map[string]workspace.Project)
	}
	if r.Method == http.MethodDelete {
		ids, err := s.store.ListCases(r.Context())
		if err != nil {
			writeJSONError(w, 500, "cannot check project cases")
			return
		}
		for _, id := range ids {
			c, err := s.svc.LoadCase(r.Context(), id)
			if err != nil {
				writeJSONError(w, 500, "cannot check project case")
				return
			}
			if c != nil && c.WorkspaceID == ws.ID && c.ProjectID == p.ID {
				writeJSONError(w, 409, "project is referenced by a case")
				return
			}
		}
		delete(ws.Projects, p.ID)
	} else {
		ws.Projects[p.ID] = p
	}
	cfg.Workspaces[current.ID] = ws
	if err := config.SaveAtomic(path, cfg); err != nil {
		writeJSONError(w, 400, "cannot save project: "+err.Error())
		return
	}
	s.svc.WithWorkspaces(cfg.Workspaces)
	s.broadcastSSE(zone.Secure)
	writeNoStoreJSON(w, 200, map[string]string{"project_id": p.ID})
}

func targetProjectMap(spaces []workspace.Workspace, z zone.Zone) map[string]workspace.Project {
	owners := make(map[string]workspace.Project)
	for _, ws := range spaces {
		for _, p := range workspaceProjectList(ws, z) {
			for _, target := range p.Targets {
				owners[target] = p
			}
		}
	}
	return owners
}

func workspaceContexts(spaces []workspace.Workspace, z zone.Zone) map[string]map[string]string {
	out := map[string]map[string]string{}
	if z == zone.Secure {
		for _, ws := range spaces {
			out[ws.ID] = map[string]string{"workspace_id": ws.ID, "name": ws.Name, "description": ws.Description}
		}
	}
	return out
}
