package web

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"log"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"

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
	wc, ok := s.resolveWorkspaceRequest(w, r)
	if !ok {
		return
	}
	if s.serveWorkspaceMuxDelegation(w, r, wc) {
		return
	}
	switch {
	case r.Method == "POST" && r.URL.Path == "/api/stream/ticket":
		s.issueStreamTicket(w, r, wc.current.ID)
	case r.Method == "GET" && r.URL.Path == "/api/menus":
		s.serveWorkspaceMenus(w, r, wc)
	case r.URL.Path == "/api/remote-handoffs" && (r.Method == "GET" || r.Method == "POST"):
		s.remoteInboxForWorkspace(w, r, wc.current.ID)
	case r.Method == "GET" && r.URL.Path == "/api/settings":
		writeNoStoreJSON(w, 200, map[string]any{
			"zone":                           wc.zone,
			"workspace_id":                   wc.current.ID,
			"workspace_role":                 wc.current.Role,
			"node_admin":                     wc.nodeAdmin,
			"deployment_tier":                s.svc.DeploymentTier(),
			"issuer":                         s.users.externalIssuer(),
			"scheduler_status":               s.svc.SchedulerStatusForWorkspace(wc.zone, wc.current.ID),
			"can_manage_workspace_scheduler": wc.isSecure() && wc.canOperate(),
		})
	case r.Method == "GET" && r.URL.Path == "/api/seats":
		s.handleWorkspaceSeats(w, r, wc)
	case s.serveWorkspaceSeatActions(w, r, wc):
		return
	case r.Method == "GET" && r.URL.Path == "/api/agents":
		s.handleWorkspaceAgents(w, r, wc)
	case s.serveWorkspaceScheduler(w, r, wc):
		return
	case r.Method == "GET" && r.URL.Path == "/api/telemetry/usage":
		s.handleWorkspaceTelemetryUsage(w, r, wc)
	case r.Method == "GET" && r.URL.Path == "/api/telemetry/org-impact":
		s.serveWorkspaceOrgImpact(w, r, wc.current.ID, wc.zone)
	case r.Method == "GET" && r.URL.Path == "/api/inbox":
		s.serveWorkspaceInbox(w, r, wc)
	case r.Method == "POST" && r.URL.Path == "/api/workspace/sync-issues":
		s.serveWorkspaceSyncIssues(w, r, wc)
	case s.serveWorkspaceIssues(w, r, wc):
		return
	case r.Method == "GET" && r.URL.Path == "/api/cases":
		ws, _ := s.svc.Workspace(wc.current.ID)
		s.serveCases(w, r, &ws, wc.current.Role)
	case s.serveWorkspaceHub(w, r, wc):
		return
	case r.Method == "GET" && r.URL.Path == "/api/releases":
		s.serveWorkspaceReleases(w, r, wc)
	case r.Method == "GET" && r.URL.Path == "/api/releases/ci":
		s.serveWorkspaceReleasesCI(w, r, wc)
	case r.Method == "GET" && r.URL.Path == "/api/telemetry/org-coupling":
		s.serveWorkspaceOrgCoupling(w, r, wc)
	case s.serveWorkspaceProjects(w, r, wc):
		return
	case s.serveWorkspaceOrgOpt(w, r, wc):
		return
	case r.Method == "PUT" && r.URL.Path == "/api/workspace/membership" && wc.isAdmin() && s.users != nil:
		s.serveWorkspaceMembership(w, r, wc)
	case r.Method == "GET" && r.URL.Path == "/api/workspace/config" && wc.isAdmin() && wc.isSecure():
		s.serveWorkspaceConfig(w, r, wc)
	case r.Method == "PUT" && r.URL.Path == "/api/workspaces" && wc.isAdmin() && wc.isSecure():
		s.saveWorkspaceScoped(w, r, wc.current.ID)
	default:
		writeJSONError(w, 403, "action unavailable for this workspace role")
	}
}

func (s *Server) serveWorkspaceOrgCoupling(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	q := r.URL.Query()
	var repoIDs []string
	for _, raw := range q["repo_id"] {
		for _, part := range strings.Split(raw, ",") {
			if clean := strings.TrimSpace(part); clean != "" {
				repoIDs = append(repoIDs, clean)
			}
		}
	}
	windowDays := 0
	if rawWin := strings.TrimSpace(q.Get("window_days")); rawWin != "" {
		n, err := parseNonNegInt(rawWin)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, "window_days must be a non-negative integer")
			return
		}
		windowDays = n
	}
	snap, err := s.svc.ComputeOrgCoupling(r.Context(), app.OrgCouplingQuery{
		Zone:        wc.zone,
		WorkspaceID: wc.current.ID,
		RepoIDs:     repoIDs,
		WindowDays:  windowDays,
	})
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeNoStoreJSON(w, http.StatusOK, snap)
}

func parseNonNegInt(raw string) (int, error) {
	if raw == "" {
		return 0, nil
	}
	n := 0
	for i := 0; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			return 0, fmt.Errorf("invalid integer")
		}
		n = n*10 + int(raw[i]-'0')
	}
	return n, nil
}

func (s *Server) serveWorkspaceConfig(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	ws, ok := s.svc.Workspace(wc.current.ID)
	if !ok {
		writeJSONError(w, http.StatusNotFound, "workspace not found")
		return
	}
	seats, err := s.svc.ListSeats(r.Context(), zone.Secure)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "cannot read node agents")
		return
	}
	connNames := []string{}
	if conns, cErr := s.svc.ListConnectors(zone.Secure); cErr == nil {
		for _, c := range conns {
			connNames = append(connNames, c.Name)
		}
		slices.Sort(connNames)
	}
	wsList := []workspace.Workspace{ws}
	peerCounts, metaRevs := s.workspacePeerCountsAndRevisions()
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"workspaces":               wsList,
		"workspace_contexts":       workspaceContexts(wsList, zone.Secure),
		"workspace_peer_counts":    peerCounts,
		"workspace_meta_revisions": metaRevs,
		"repositories":             s.svc.ConfiguredRepoIDs(zone.Secure),
		"connectors":               connNames,
		"seats":                    seats,
	})
}

func (s *Server) saveWorkspace(w http.ResponseWriter, r *http.Request) {
	if s.authenticate(r) != privSecureManager {
		writeJSONError(w, 403, "node administrator required")
		return
	}
	s.saveWorkspaceScoped(w, r, "")
}

func (s *Server) saveWorkspaceScoped(w http.ResponseWriter, r *http.Request, forcedWorkspaceID string) {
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
	if forcedWorkspaceID != "" && ws.ID != forcedWorkspaceID {
		writeJSONError(w, 403, "cannot modify another workspace")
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
	if s.nodeCatalog != nil {
		go s.GossipWorkspaceMeta(context.Background(), ws.ID)
	}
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

	wsMap := make(map[string]workspace.Workspace)
	memChanged := false
	for _, ws := range s.svc.Workspaces() {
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
			memChanged = true
		}
		wsMap[ws.ID] = ws
	}
	if memChanged {
		s.svc.WithWorkspaces(wsMap)
	}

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
	switch card.Kind {
	case caseflow.KindDeployApprove, caseflow.KindMilestoneWaive, caseflow.KindReleaseFailureTriage:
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
			if (card.Kind == caseflow.KindMilestoneWaive || card.Kind == caseflow.KindReleaseFailureTriage) && slices.ContainsFunc(rel.TestSchedule, func(m delivery.TestMilestone) bool { return card.RefID == rel.ReleaseID+":"+m.MilestoneID }) {
				return true
			}
		}
		return false
	case caseflow.KindCasePropose,
		caseflow.KindPactRatify,
		caseflow.KindBudgetTripped,
		caseflow.KindRetriesExhausted,
		caseflow.KindContest,
		caseflow.KindContractRetire,
		caseflow.KindDelegateFailover,
		caseflow.KindAgentClarify,
		caseflow.KindProtectedPaths:
		c, err := s.svc.LoadCase(r.Context(), card.CaseID)
		if err != nil || c == nil || c.WorkspaceID != id || c.Zone != zone.Secure {
			return false
		}
		return true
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
