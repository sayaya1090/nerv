package web

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/sayaya1090/nerv/internal/adapter/delegate"
	"github.com/sayaya1090/nerv/internal/adapter/nodecatalog"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/dossier"
	"github.com/sayaya1090/nerv/internal/core/telemetry"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

// Only label IDs already authorized by the calling projection.
func seatDisplayNames(seats map[string]archetype.Seat, ids []string) map[string]string {
	names := make(map[string]string, len(ids))
	for _, id := range ids {
		if name := seats[id].DisplayName; name != "" {
			names[id] = name
		}
	}
	return names
}

func buildScopedSeatSummaries(allSeats map[string]archetype.Seat, z zone.Zone, allowedSeats map[string]bool) []routineSeatSummary {
	out := make([]routineSeatSummary, 0, len(allSeats))
	for id, st := range allSeats {
		if z == zone.Open && st.Zone != zone.Open {
			continue
		}
		if allowedSeats != nil && !allowedSeats[id] {
			continue
		}
		out = append(out, routineSeatSummary{
			SeatID:      st.SeatID,
			DisplayName: st.DisplayName,
			Zone:        st.Zone,
			ArchetypeID: string(st.ArchetypeID),
			Delegate:    st.Delegate,
		})
	}
	slices.SortFunc(out, func(a, b routineSeatSummary) int {
		return strings.Compare(a.SeatID, b.SeatID)
	})
	return out
}

// serveScopedAgents unifies node-level (`ws == nil`) and workspace-scoped (`ws != nil`)
// `/api/agents` responses on a single pipeline so both views stay strictly consistent.
func (s *Server) serveScopedAgents(w http.ResponseWriter, r *http.Request, z zone.Zone, ws *workspace.Workspace, wc *workspaceRequestContext) {
	allSeats, err := s.svc.ListSeats(r.Context(), z)
	if err != nil && ws != nil {
		writeJSONError(w, http.StatusInternalServerError, "cannot read workspace seats")
		return
	}
	var allowedSeats map[string]bool
	var allowedDelegates map[string]bool
	wsID := ""
	if ws != nil {
		wsID = ws.ID
		allowedSeats = make(map[string]bool, len(ws.Seats))
		allowedDelegates = make(map[string]bool)
		for id, st := range allSeats {
			if z == zone.Open && st.Zone != zone.Open {
				continue
			}
			if slices.Contains(ws.Seats, id) {
				allowedSeats[id] = true
				if d := strings.TrimSpace(st.Delegate); d != "" {
					allowedDelegates[string(st.Zone)+":"+d] = true
				}
			}
		}
	}

	snap := s.loadScopedCasesForMatrix(r.Context(), z, wsID)
	allFleet, err := s.svc.ListDelegateStatusesWithOpenCases(r.Context(), z, snap.openCaseIDs)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	allActiveRuns := s.svc.ListActiveRunsWithOpenCases(z, snap.openCaseIDs)

	fleet := allFleet
	visibleRuns := allActiveRuns
	if ws != nil {
		filteredFleet := make([]telemetry.DelegateStatus, 0, len(allFleet))
		for _, ag := range allFleet {
			if !allowedDelegates[string(ag.Zone)+":"+ag.Delegate] {
				continue
			}
			if (ag.ActiveCaseID != "" && !snap.wsCaseIDs[ag.ActiveCaseID]) || (ag.ActiveSeatID != "" && !allowedSeats[ag.ActiveSeatID]) {
				ag.ActiveCaseID = ""
				ag.ActiveTaskID = ""
				ag.ActiveSeatID = ""
			}
			filteredFleet = append(filteredFleet, ag)
		}
		fleet = filteredFleet

		prefSess := userDockSessionID(r, ws.ID)
		filteredRuns := make([]app.ActiveRunInfo, 0, len(allActiveRuns))
		for _, run := range allActiveRuns {
			if run.SeatID != "" && !allowedSeats[run.SeatID] {
				continue
			}
			if run.CaseID != "" {
				if !snap.wsCaseIDs[run.CaseID] {
					continue
				}
			} else if !workspaceRunVisible(ws.ID, prefSess, run.WorkspaceID, run.SessionID, run.SeatID, "") {
				continue
			}
			filteredRuns = append(filteredRuns, run)
		}
		visibleRuns = filteredRuns
	}

	var schedStatus app.SchedulerStatus
	if ws != nil && wc != nil {
		schedStatus = s.svc.SchedulerStatusForWorkspace(z, ws.ID)
	} else {
		schedStatus = s.svc.SchedulerStatus(z)
	}
	workloads := s.buildCompanionWorkloads(z, allSeats, allowedSeats, snap.loadedCases, visibleRuns, schedStatus.Routines, snap.progress)
	canRefresh := z == zone.Secure && s.authenticate(r) == privSecureManager
	if wc != nil {
		canRefresh = wc.canOperate() && wc.isSecure()
	}
	agents := s.quotaAgents(z, ws, allSeats, fleet, canRefresh)
	summary := r.URL.Query().Get("view") == "summary"
	if summary && r.URL.Query().Get("board") != "1" {
		writeETagJSON(w, r, map[string]any{
			"zone": z, "workspace_id": wsID, "agents": agents, "active_runs": visibleRuns, "companion_workloads": workloads,
		})
		return
	}
	matrix := s.buildSquadMatrixFromLoadedWithFleet(r.Context(), z, snap.loadedForMatrix, fleet, visibleRuns, ws)
	seatSummaries := buildScopedSeatSummaries(allSeats, z, allowedSeats)
	recent := s.svc.LatestDelegateOutputsForCases(snap.loadedCases, z, visibleRuns)
	resp := map[string]any{
		"zone":                         z,
		"agents":                       agents,
		"can_operate_workspace_agents": canRefresh,
		"seats":                        seatSummaries,
		"case_budgets":                 snap.caseBudgets,
		"active_runs":                  visibleRuns,
		"recent_outputs":               recent,
		"squad_matrix":                 matrix,
		"companion_workloads":          workloads,
		"scheduler":                    schedStatus,
	}
	if summary {
		labels := make([]map[string]string, 0, len(seatSummaries))
		for _, seat := range seatSummaries {
			labels = append(labels, map[string]string{"seat_id": seat.SeatID, "display_name": seat.DisplayName})
		}
		// The board expands the request and excerpt, not the report or artifacts.
		outputs := make(map[string]map[string]string, len(recent))
		for key, output := range recent {
			outputs[key] = map[string]string{
				"seat_id": output.SeatID, "run_id": output.RunID, "case_id": output.CaseID, "task_id": output.TaskID,
				"request_summary": output.RequestSummary, "request_prompt": output.RequestPrompt,
				"headline": output.Headline, "excerpt": output.Excerpt,
			}
		}
		resp["seats"], resp["recent_outputs"] = labels, outputs
	}
	if topo := s.buildClusterTopology(z, ws); topo != nil {
		resp["cluster_topology"] = topo
	}
	if ws != nil && wc != nil {
		resp["workspace_id"] = ws.ID
		resp["workspace_role"] = wc.current.Role
		resp["node_admin"] = wc.nodeAdmin
		resp["can_manage_workspace_agents"] = (wc.nodeAdmin || wc.isAdmin()) && wc.isSecure()
	}
	writeETagJSON(w, r, resp)
}

type clusterTopologyPeer struct {
	ID             string `json:"id"`
	Status         string `json:"status"`
	LatencyMS      int64  `json:"latency_ms,omitempty"`
	RemoteSeats    int    `json:"remote_seats,omitempty"`
	PublishedSeats int    `json:"published_seats,omitempty"`
	Version        string `json:"version,omitempty"`
}

type clusterTopologySummary struct {
	LocalNode       string                `json:"local_node"`
	LocalVersion    string                `json:"local_version,omitempty"`
	PublishedSeats  int                   `json:"published_seats,omitempty"`
	PendingHandoffs int                   `json:"pending_handoffs,omitempty"`
	Peers           []clusterTopologyPeer `json:"peers"`
}

func (s *Server) buildClusterTopology(z zone.Zone, ws *workspace.Workspace) *clusterTopologySummary {
	if s.nodeCatalog == nil {
		return nil
	}
	configured := s.nodeCatalog.ListPeers()
	if len(configured) == 0 {
		return nil
	}
	nodesByID := make(map[string]nodecatalog.Node)
	for _, n := range s.nodeCatalog.Nodes(z) {
		nodesByID[n.ID] = n
	}
	pubSet := make(map[string]bool)
	peers := make([]clusterTopologyPeer, 0, len(configured))
	for _, p := range configured {
		if ws != nil && strings.TrimSpace(ws.ID) != "" && p.Project != "" && !strings.EqualFold(p.Project, ws.ID) {
			continue
		}
		if p.Zone != "" && p.Zone != z {
			continue
		}
		for _, pub := range p.Publish {
			if strings.TrimSpace(pub.Seat) != "" {
				pubSet[strings.TrimSpace(pub.Seat)] = true
			}
		}
		item := clusterTopologyPeer{
			ID:             p.ID,
			Status:         "offline",
			PublishedSeats: len(p.Publish),
		}
		if n, ok := nodesByID[p.ID]; ok {
			if n.Online {
				item.Status = "online"
			}
			item.RemoteSeats = len(n.Seats)
		}
		peers = append(peers, item)
	}
	if len(peers) == 0 {
		return nil
	}
	localVer := strings.TrimSpace(s.nodeCatalog.LocalVersionInfo().Version)
	return &clusterTopologySummary{
		LocalNode:       s.nodeCatalog.LocalID(),
		LocalVersion:    localVer,
		PublishedSeats:  len(pubSet),
		PendingHandoffs: s.nodeCatalog.PendingHandoffs(z),
		Peers:           peers,
	}
}

type seatDossierView struct {
	*dossier.RoleDossier
	ActiveTokens int `json:"active_tokens"`
}

func (s *Server) loadScopedSeatDossiers(ctx context.Context, z zone.Zone, seats map[string]archetype.Seat) map[string]seatDossierView {
	dossiers := make(map[string]seatDossierView)
	if s.svc.Dossiers() == nil {
		return dossiers
	}
	for seatID, st := range seats {
		if z == zone.Open && st.Zone != zone.Open {
			continue
		}
		if dos, dErr := s.svc.Dossiers().LoadDossier(ctx, seatID, st.Zone); dErr == nil && dos != nil {
			rb := dos.Recall("")
			dossiers[seatID] = seatDossierView{RoleDossier: dos, ActiveTokens: rb.TokensUsed}
		}
	}
	return dossiers
}

// serveScopedSeats unifies node-level (`ws == nil`) and workspace-scoped (`ws != nil`)
// `GET /api/seats` responses on a single dossier/session/runtime/ETag pipeline.
func (s *Server) serveScopedSeats(w http.ResponseWriter, r *http.Request, z zone.Zone, ws *workspace.Workspace, wc *workspaceRequestContext) {
	allSeats, err := s.svc.ListSeats(r.Context(), z)
	if err != nil {
		msg := err.Error()
		if ws != nil {
			msg = "cannot read workspace seats"
		}
		writeJSONError(w, http.StatusInternalServerError, msg)
		return
	}
	roles, rolesErr := s.svc.TeamRoles(z)
	if rolesErr != nil && ws == nil {
		writeJSONError(w, http.StatusInternalServerError, rolesErr.Error())
		return
	}

	var allowedSeatIDs []string
	if ws != nil {
		allowedSeatIDs = ws.Seats
		if allowedSeatIDs == nil {
			allowedSeatIDs = []string{}
		}
	}
	seats := filterScopedSeats(allSeats, z, roles, allowedSeatIDs)
	q := r.URL.Query()
	detail := detailResourceID(r, "seats")
	dock := q.Get("dock")
	compact := dock == "summary" || dock == "history"
	summary := detail == "" && !compact && !q.Has("output_run") && q.Get("view") == "summary"
	if detail != "" {
		st, ok := seats[detail]
		if !ok {
			writeJSONError(w, http.StatusNotFound, "seat not found")
			return
		}
		seats = map[string]archetype.Seat{detail: st}
	}
	activeRuns := s.svc.ListActiveRuns(z)
	if detail != "" {
		activeRuns = slices.DeleteFunc(slices.Clone(activeRuns), func(run app.ActiveRunInfo) bool { return run.SeatID != detail })
	}
	var allInquiries map[string][]app.SeatInquiry
	var historyErr error
	if !summary {
		allInquiries, historyErr = s.svc.SeatInquiriesForRuns(r.Context(), z, activeRuns)
		if detail != "" {
			allInquiries = seatDetailMap(allInquiries, detail)
		}
	}
	if compact && historyErr != nil {
		writeJSONError(w, 503, "history unavailable")
		return
	}
	if allInquiries == nil {
		allInquiries = make(map[string][]app.SeatInquiry)
	}

	// Archive pages do not need runtime discovery or dossier loading.
	seatResponse := func() map[string]any {
		plugins := s.svc.RuntimePlugins()
		return map[string]any{
			"zone":              z,
			"deployment_tier":   s.svc.DeploymentTier(),
			"templates":         archetype.All(),
			"template_routes":   s.svc.TemplateRoutes(z),
			"native_routes":     s.svc.NativeTemplateRoutes(z),
			"runtime_providers": delegate.DiscoverUnmanagedProviders(r.Context(), plugins),
			"runtime_plugins":   plugins,
			"endpoints":         s.svc.ConfiguredEndpointNames(z),
			"endpoint_profiles": s.svc.VisibleEndpointProfiles(z),
			"seats":             seats,
			"dossiers":          s.loadScopedSeatDossiers(r.Context(), z, seats),
		}

	}
	if ws == nil || wc == nil {
		if s.serveDockOutput(w, r, z, activeRuns, allInquiries) {
			return
		}
		var seatSessions map[string][]string
		var seatSessionMeta map[string][]app.SeatSessionSummary
		if !summary {
			seatSessions, seatSessionMeta = s.svc.BuildSeatSessionsAndMeta(r.Context(), z, seats, allInquiries, activeRuns, nil, nil)
		}
		if compact {
			preferred := s.svc.PreferredSessions(z, seatSessionMeta)
			for id := range seats {
				if preferred[id] == "" || strings.HasPrefix(preferred[id], "dock-u-") {
					preferred[id] = "default"
				}
			}
			serveDockHistory(w, r, z, "", seats, preferred, allInquiries, activeRuns, nil)
			return
		}
		resp := seatResponse()
		var remote []nodecatalog.Node
		var localNode string
		var configuredPeers []nodecatalog.Peer
		if s.nodeCatalog != nil {
			localNode = s.nodeCatalog.LocalID()
			remote = s.nodeCatalog.Nodes(z)
			if s.authenticate(r) == privSecureManager {
				configuredPeers = s.nodeCatalog.ListPeers()
			}
		}
		resp["remote_nodes"] = remote
		resp["configured_peers"] = configuredPeers
		resp["local_node"] = localNode
		resp["team_roles"] = roles
		resp["judges"] = s.configuredJudges(z)
		resp["repos"] = s.svc.ConfiguredRepoIDs(z)
		if !summary {
			resp["seat_sessions"] = seatSessions
			resp["seat_session_meta"] = seatSessionMeta
			resp["preferred_sessions"] = s.svc.PreferredSessions(z, seatSessionMeta)
			resp["resident_sessions"] = seatDetailMap(s.svc.ResidentSessions(z), detail)
			resp["inquiries"] = allInquiries
		}
		resp["seat_runtime_states"] = seatDetailMap(s.svc.SeatRuntimeStates(z, activeRuns), detail)
		resp["active_runs"] = activeRuns
		resp["routines"] = s.svc.ListCompanionRoutines(z, "", detail)
		writeETagJSON(w, r, resp)
		return
	}

	preferred := make(map[string]string, len(seats))
	filteredInquiries := make(map[string][]app.SeatInquiry, len(seats))
	prefSess := userDockSessionID(r, wc.current.ID)
	caseAccess := make(map[string]bool)
	for id := range seats {
		preferred[id] = workspace.SeatSessionID(wc.current.ID, id)
		var visible []app.SeatInquiry
		for _, inq := range allInquiries[id] {
			if inq.WorkspaceID != wc.current.ID {
				continue
			}
			if cid := strings.TrimSpace(inq.CaseID); cid != "" {
				allowed, checked := caseAccess[cid]
				if !checked {
					c, lErr := s.svc.LoadCase(r.Context(), cid)
					allowed = lErr == nil && c != nil && c.WorkspaceID == wc.current.ID && zone.CanFlowDirect(c.Zone, z)
					caseAccess[cid] = allowed
				}
				if !allowed {
					continue
				}
			}
			if inq.CaseID == "" && !workspaceRunVisible(wc.current.ID, prefSess, inq.WorkspaceID, inq.SessionID, id, "") && !previousWorkspaceSession(wc.current.ID, inq.SessionID, seats[id]) {
				continue
			}
			visible = append(visible, inq)
		}
		if len(visible) > 0 {
			filteredInquiries[id] = visible
		}
	}
	type externalActiveRun struct {
		RunID          string `json:"run_id"`
		WorkspaceID    string `json:"workspace_id,omitempty"`
		CaseID         string `json:"case_id"`
		SeatID         string `json:"seat_id"`
		Mode           string `json:"mode"`
		RequestSummary string `json:"request_summary,omitempty"`
	}
	var visibleRuns []app.ActiveRunInfo
	var otherWorkspaceRuns []externalActiveRun
	for _, run := range activeRuns {
		if _, ok := seats[run.SeatID]; ok && workspaceRunVisible(wc.current.ID, prefSess, run.WorkspaceID, run.SessionID, run.SeatID, run.CaseID) {
			visibleRuns = append(visibleRuns, run)
			continue
		}
		if run.CaseID != "" && run.WorkspaceID != wc.current.ID && (run.Mode == "peer" || run.TaskID == "uphill_consult") {
			canSeeOther := wc.nodeAdmin || (run.WorkspaceID != "" && wc.session != nil && validWorkspaceRole(wc.session.grant.WorkspaceRoles[run.WorkspaceID]))
			if canSeeOther {
				otherWorkspaceRuns = append(otherWorkspaceRuns, externalActiveRun{
					RunID:          run.RunID,
					WorkspaceID:    run.WorkspaceID,
					CaseID:         run.CaseID,
					SeatID:         run.SeatID,
					Mode:           string(run.Mode),
					RequestSummary: run.RequestSummary,
				})
			}
		}
	}

	if s.serveDockOutput(w, r, z, visibleRuns, filteredInquiries) {
		return
	}
	if compact {
		serveDockHistory(w, r, z, wc.current.ID, seats, preferred, filteredInquiries, visibleRuns, otherWorkspaceRuns)
		return
	}
	resp := seatResponse()
	if !summary {
		rawSessions, rawSessionMeta := s.svc.BuildSeatSessionsAndMeta(r.Context(), z, seats, filteredInquiries, visibleRuns, nil, nil)
		seatSessions := make(map[string][]string, len(seats))
		seatSessionMeta := make(map[string][]app.SeatSessionSummary, len(seats))
		for seatID := range seats {
			var kept []string
			for _, sid := range rawSessions[seatID] {
				if s.workspaceSessionAccessible(r, wc.current.ID, seatID, sid) {
					kept = append(kept, sid)
				}
			}
			if len(kept) > 0 {
				seatSessions[seatID] = kept
			}
			if metaList := rawSessionMeta[seatID]; len(metaList) > 0 {
				var keptMeta []app.SeatSessionSummary
				for _, m := range metaList {
					if s.workspaceSessionAccessible(r, wc.current.ID, seatID, m.SessionID) {
						keptMeta = append(keptMeta, m)
					}
				}
				if len(keptMeta) > 0 {
					seatSessionMeta[seatID] = keptMeta
				}
			}
		}

		resp["seat_sessions"] = seatSessions
		resp["seat_session_meta"] = seatSessionMeta
		resp["inquiries"] = filteredInquiries
	}
	r.Header.Set("X-Nerv-Workspace", wc.current.ID)
	resp["workspace_id"] = wc.current.ID
	resp["workspace_role"] = wc.current.Role
	resp["node_admin"] = wc.nodeAdmin
	memory := map[string]app.SeatMemory{}
	for id, st := range seats {
		m := s.svc.SeatMemory(st, wc.current.ID)
		m.Provider = st.Delegate
		if !wc.isAdmin() || !wc.isSecure() {
			m.Preference = ""
		}
		memory[id] = m
	}
	resp["seat_memory"] = memory
	resp["can_manage_workspace_seats"] = wc.isAdmin() && wc.isSecure()
	resp["can_operate_workspace_seats"] = wc.canOperate() && wc.isSecure()
	resp["repos"] = ws.Repositories
	resp["preferred_sessions"] = preferred
	resp["private_session"] = prefSess
	resp["seat_runtime_states"] = s.seatRuntimeStatesForRequest(r, z, seats, visibleRuns)
	resp["active_runs"] = visibleRuns
	resp["other_workspace_runs"] = otherWorkspaceRuns
	resp["routines"] = s.svc.ListCompanionRoutines(z, wc.current.ID, detail)
	writeETagJSON(w, r, resp)
}

func seatDetailMap[T any](records map[string]T, id string) map[string]T {
	if id == "" {
		return records
	}
	if entry, ok := records[id]; ok {
		return map[string]T{id: entry}
	}
	return map[string]T{}
}

// Resolve an archive through the same private-session, workspace and case
// projection as GET /api/seats. Never resolve filesystem paths from query IDs.
func (s *Server) serveDockOutput(w http.ResponseWriter, r *http.Request, z zone.Zone, runs []app.ActiveRunInfo, history map[string][]app.SeatInquiry) bool {
	q := r.URL.Query()
	if !q.Has("output_run") {
		return false
	}
	id := q.Get("output_run")
	offset, err := strconv.ParseInt(q.Get("offset"), 10, 64)
	if err != nil || offset < 0 || id == "" {
		writeJSONError(w, 400, "invalid output range")
		return true
	}
	var total int64
	if q.Has("total") {
		total, err = strconv.ParseInt(q.Get("total"), 10, 64)
		if err != nil || total <= offset {
			writeJSONError(w, 400, "invalid output range")
			return true
		}
	}
	var selected app.ActiveRunInfo
	for _, run := range runs {
		if run.RunID == id {
			selected = run
			break
		}
	}
	if selected.RunID == "" {
	find:
		for _, turns := range history {
			for _, turn := range turns {
				if turn.RunID == id && turn.ArchiveBytes > 0 {
					selected = app.ActiveRunInfo{RunID: id, Zone: turn.Zone, SeatID: turn.SeatID, SessionID: turn.SessionID, WorkspaceID: turn.WorkspaceID, CaseID: turn.CaseID, ArchiveBytes: turn.ArchiveBytes}
					break find
				}
			}
		}
	}
	page, err := s.svc.ReadDockOutput(selected, z, offset, total)
	if err != nil {
		writeJSONError(w, 404, "output unavailable")
		return true
	}
	writeNoStoreJSON(w, 200, page)
	return true
}
