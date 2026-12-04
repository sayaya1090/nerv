package web

import (
	"errors"
	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"maps"
	"net/http"
	"net/url"
	"os"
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
	if current.Role != "viewer" && (pattern == "POST /api/cases/{caseID}/solve" || pattern == "POST /api/cases/{caseID}/steer") {
		r.Header.Set("X-Nerv-Workspace", current.ID)
		s.mux.ServeHTTP(w, r)
		return
	}
	if current.Role != "viewer" && z == zone.Secure && (pattern == "POST /api/releases" || pattern == "POST /api/seats/{seatID}/ask") {
		r.Header.Set("X-Nerv-Workspace", current.ID)
		s.mux.ServeHTTP(w, r)
		return
	}
	r.Header.Set("X-Nerv-Workspace", current.ID)
	if current.Role == "admin" && z == zone.Secure && (pattern == "POST /api/decisions/evidence" || pattern == "POST /api/decisions/resolve") {
		s.mux.ServeHTTP(w, r)
		return
	}
	if current.Role != "viewer" && (z == zone.Secure || pattern == "POST /api/releases/{releaseID}/tests") {
		switch pattern {
		case "POST /api/releases/{releaseID}/tests", "POST /api/releases/{releaseID}/milestones/{milestoneID}", "POST /api/releases/{releaseID}/request-deploy", "POST /api/releases/{releaseID}/request-waive", "POST /api/releases/{releaseID}/deploy", "PATCH /api/releases/{releaseID}":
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
		writeNoStoreJSON(w, 200, map[string]any{"zone": z, "can_operate": current.Role != "viewer", "node_admin": nodeAdmin, "workspace": current, "workspaces": choices, "can_switch_zone": s.authenticate(r) != privOpenOnly, "menus": []MenuEntry{{ID: "inbox", Title: "결정 수신함", Path: "/inbox"}, {ID: "cases", Title: "케이스", Path: "/cases"}, {ID: "releases", Title: "릴리즈 및 배포", Path: "/releases"}}})
	case r.URL.Path == "/api/remote-handoffs" && (r.Method == "GET" || r.Method == "POST"):
		s.remoteInbox(w, r)
	case r.Method == "GET" && r.URL.Path == "/api/settings":
		writeNoStoreJSON(w, 200, map[string]any{"zone": z, "workspace_id": current.ID, "workspace_role": current.Role, "node_admin": nodeAdmin, "deployment_tier": s.svc.DeploymentTier(), "issuer": s.users.externalIssuer()})
	case r.Method == "GET" && r.URL.Path == "/api/inbox":
		cards, err := s.reviewInbox(r.Context())
		if err != nil {
			writeJSONError(w, 500, "cannot read workspace inbox")
			return
		}
		visible := []any{}
		for _, card := range cards {
			c, err := s.svc.LoadCase(r.Context(), card.CaseID)
			if err != nil {
				writeJSONError(w, 500, "cannot read workspace case")
				return
			}
			if c == nil || c.WorkspaceID == "" {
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
			if current.Role == "admin" && z == zone.Secure && c.WorkspaceID == current.ID && s.workspaceDecisionAllowed(r, card) {
				card.SystemActions = nil
				visible = append(visible, card)
				continue
			}
			visible = append(visible, map[string]any{"case_id": c.ID, "workspace_id": c.WorkspaceID, "decision_id": card.DecisionID, "kind": card.Kind, "headline": card.Headline, "blocking_impact": card.BlockingImpact})
		}
		writeNoStoreJSON(w, 200, map[string]any{"snapshot_token": webInboxSnapshot(cards), "items": visible, "remote_requests": s.managedHandoffs(r, z)})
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
	case r.Method == "GET" && r.URL.Path == "/api/cases":
		ids, err := s.store.ListCases(r.Context())
		if err != nil {
			writeJSONError(w, 500, "cannot list workspace cases")
			return
		}
		rows := []*caseflow.Case{}
		visibleCaseIDs := make(map[string]bool)
		for _, id := range ids {
			c, err := s.svc.LoadCase(r.Context(), id)
			if err != nil {
				writeJSONError(w, 500, "cannot read workspace cases")
				return
			}
			if c != nil && c.WorkspaceID == current.ID && (z == zone.Secure || c.Zone == z) && !c.IsDismissedProposal() {
				c.Decisions = nil
				visibleCaseIDs[c.ID] = true
				rows = append(rows, c)
			}
		}
		ws, _ := s.svc.Workspace(current.ID)
		seats, err := s.svc.ListSeats(r.Context(), z)
		if err != nil {
			writeJSONError(w, 500, "cannot load workspace agents")
			return
		}
		options := []string{}
		seatList := []map[string]any{}
		for _, id := range ws.Seats {
			if seat, ok := seats[id]; ok && seat.Zone == z {
				options = append(options, id)
				seatList = append(seatList, map[string]any{
					"seat_id":            seat.SeatID,
					"archetype_id":       seat.ArchetypeID,
					"delegate":           seat.Delegate,
					"zone":               seat.Zone,
					"allowed_namespaces": seat.AllowedNamespaces,
				})
			}
		}
		allIssues, _ := s.svc.ListIssues(r.Context(), z)
		origins := s.svc.ConnectorProviderOrigins(z)
		feedbacks, _ := s.svc.ListFeedback(r.Context(), z)
		fbByID := make(map[string]delivery.Feedback, len(feedbacks))
		for _, fb := range feedbacks {
			fbByID[fb.FeedbackID] = fb
		}
		type wsIssueView struct {
			delivery.Issue
			Tainted       bool                    `json:"tainted"`
			ExternalLinks []delivery.ExternalLink `json:"external_links,omitempty"`
		}
		issList := make([]wsIssueView, 0)
		for _, iid := range slices.Sorted(maps.Keys(allIssues)) {
			rawIss := allIssues[iid]
			if !s.svc.IssueBelongsToWorkspace(rawIss, ws) && !visibleCaseIDs[rawIss.ActiveCaseID] {
				continue
			}
			iss, ok := delivery.ProjectIssueForZone(rawIss, z, visibleCaseIDs, nil, nil)
			if !ok {
				continue
			}
			issList = append(issList, wsIssueView{
				Issue:         iss,
				Tainted:       iss.IsTainted(fbByID),
				ExternalLinks: delivery.ResolveExternalLinks(iss.ExternalRef, iss.ExternalURL, iss.ExternalPRRefs, iss.ExternalPRURLs, origins),
			})
		}
		wsConns := s.svc.WorkspaceConnectors(ws, z)
		writeNoStoreJSON(w, 200, map[string]any{
			"zone":                      z,
			"deployment_tier":           s.svc.DeploymentTier(),
			"cases":                     rows,
			"issues":                    issList,
			"connectors":                wsConns,
			"seats":                     seatList,
			"workspace_seats":           options,
			"can_create_workspace_case": current.Role != "viewer",
			"can_sync_workspace_issues": current.Role != "viewer" && len(wsConns) > 0 && s.svc.DeploymentTier() != "airgapped",
			"execution_enabled":         s.svc.HasExecutionEngine(),
			"investigate_enabled":       s.svc.HasInvestigationEngine(),
		})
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
		rows := []map[string]any{}
		for _, id := range slices.Sorted(maps.Keys(rels)) {
			rel := rels[id]
			if rel.WorkspaceID == current.ID {
				if rel.State.CanDeploy() && slices.ContainsFunc(rel.TestSchedule, func(m delivery.TestMilestone) bool { return m.Workflow != "" }) {
					report, _ := s.svc.InspectCommitCI(r.Context(), rel, rel.Deployment.CandidateSHA, z)
					rel.ProjectCIMilestones(report)
				}
				waives := map[string]string{}
				for id, d := range resolved {
					if mid, ok := strings.CutPrefix(d.RefID, rel.ReleaseID+":"); ok && d.Kind == string(caseflow.KindMilestoneWaive) && d.SelectedOption == "approve_waive" && d.ConsumedByEntity == "" {
						waives[mid] = id
					}
				}
				rows = append(rows, map[string]any{"release": rel, "readiness": rel.CheckReadiness(issues, resolved), "approved_waive_decisions": waives})

			}
		}
		profiles := slices.DeleteFunc(s.svc.ListProjects(z), func(p delivery.Project) bool { return p.WorkspaceID != current.ID })
		ws, _ := s.svc.Workspace(current.ID)
		targets := slices.DeleteFunc(slices.Clone(profiles), func(p delivery.Project) bool { return !slices.Contains(ws.Repositories, p.RepoID) })
		planners := map[string]string{}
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
		visibleCases := map[string]bool{}
		cases := []map[string]string{}
		for _, id := range caseIDs {
			c, err := s.svc.LoadCase(r.Context(), id)
			if err != nil {
				writeJSONError(w, 500, "cannot read workspace case")
				return
			}
			if c != nil && c.WorkspaceID == current.ID && (z == zone.Secure || c.Zone == z) {
				visibleCases[c.ID] = true
				cases = append(cases, map[string]string{"case_id": c.ID, "goal": c.Goal, "state": string(c.State), "zone": string(c.Zone)})
			}
		}
		items := []map[string]string{}
		for _, key := range slices.Sorted(maps.Keys(issues)) {
			issue := issues[key]
			if visibleCases[issue.ActiveCaseID] {
				items = append(items, map[string]string{"issue_id": issue.IssueID, "title": issue.Title, "status": string(issue.Status), "active_case_id": issue.ActiveCaseID})
			}
		}
		writeNoStoreJSON(w, 200, map[string]any{"zone": z, "releases": rows, "projects": profiles, "release_targets": s.releaseTargetDefaults(r.Context(), targets, rels, z), "today": time.Now().Format("2006-01-02"), "cases": cases, "issues": items, "release_planners": planners, "can_operate_workspace_release": current.Role != "viewer" && z == zone.Secure, "can_plan_workspace_release": current.Role != "viewer" && z == zone.Secure && len(profiles) > 0})

	case r.Method == "GET" && r.URL.Path == "/api/projects":
		profiles := s.svc.ListProjects(z)
		writeNoStoreJSON(w, 200, map[string]any{"zone": z, "projects": slices.DeleteFunc(profiles, func(p delivery.Project) bool { return p.WorkspaceID != current.ID })})
	case r.Method == "POST" && r.URL.Path == "/api/cases" && current.Role != "viewer":
		var req struct {
			CaseID      string  `json:"case_id,omitempty"`
			Goal        string  `json:"goal"`
			Details     string  `json:"details"`
			Seat        string  `json:"assigned_seat"`
			ExternalRef string  `json:"external_ref,omitempty"`
			MaxMinutes  int     `json:"max_minutes,omitempty"`
			MaxCostUSD  float64 `json:"max_cost_usd,omitempty"`
		}
		if !decodeRequiredJSONBody(w, r, &req) {
			return
		}
		maxMin := req.MaxMinutes
		if maxMin <= 0 {
			maxMin = 45
		}
		maxCost := req.MaxCostUSD
		if maxCost <= 0 {
			maxCost = 2
		}
		cleanID := strings.TrimSpace(req.CaseID)
		c, err := s.svc.OpenCaseWithOptions(r.Context(), app.OpenCaseOptions{
			ID:             cleanID,
			AutoGenerateID: cleanID == "",
			WorkspaceID:    current.ID,
			Goal:           req.Goal,
			Details:        req.Details,
			AssignedSeat:   req.Seat,
			ExternalRef:    strings.TrimSpace(req.ExternalRef),
			Zone:           z,
			MaxMinutes:     maxMin,
			MaxCostUSD:     maxCost,
		})
		if err != nil {
			writeJSONError(w, 400, err.Error())
			return
		}
		writeNoStoreJSON(w, 201, c)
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
	var ws workspace.Workspace
	if !decodeRequiredJSONBody(w, r, &ws) {
		return
	}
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
	cfg.Workspaces[ws.ID] = ws
	if err = config.SaveAtomic(path, cfg); err != nil {
		writeJSONError(w, 400, "could not save workspace configuration: "+err.Error())
		return
	}
	s.svc.WithWorkspaces(cfg.Workspaces)
	s.broadcastSSE(zone.Secure)
	writeNoStoreJSON(w, 200, ws)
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
}
