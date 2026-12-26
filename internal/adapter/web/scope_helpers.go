package web

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/delegate"
	"github.com/sayaya1090/nerv/internal/adapter/nodecatalog"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/dossier"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/telemetry"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

// scopedCasesSnapshot holds zone- and optional workspace-scoped case projections
// shared across node-level and workspace-level BFF handlers.
type scopedCasesSnapshot struct {
	openCaseIDs     map[string]bool
	wsCaseIDs       map[string]bool
	loadedCases     []*caseflow.Case
	loadedForMatrix []loadedCaseForMatrix
	caseBudgets     map[string]map[string]float64
}

func (s *Server) loadScopedCasesForMatrix(ctx context.Context, z zone.Zone, workspaceID string) scopedCasesSnapshot {
	caseIDs, _ := s.store.ListCases(ctx)
	snap := scopedCasesSnapshot{
		openCaseIDs:     make(map[string]bool),
		wsCaseIDs:       make(map[string]bool),
		loadedCases:     make([]*caseflow.Case, 0, len(caseIDs)),
		loadedForMatrix: make([]loadedCaseForMatrix, 0, len(caseIDs)),
		caseBudgets:     make(map[string]map[string]float64, len(caseIDs)),
	}
	wsFilter := strings.TrimSpace(workspaceID)
	for _, cid := range caseIDs {
		c, evs, lErr := s.svc.LoadCaseWithEvents(ctx, cid)
		if lErr != nil || c == nil {
			continue
		}
		if wsFilter != "" && c.WorkspaceID != wsFilter {
			continue
		}
		if c.Zone == zone.Open {
			snap.openCaseIDs[c.ID] = true
		}
		if c.IsDismissedProposal() {
			continue
		}
		if z == zone.Open && c.Zone != zone.Open {
			continue
		}
		snap.wsCaseIDs[c.ID] = true
		snap.loadedCases = append(snap.loadedCases, c)
		snap.caseBudgets[c.ID] = map[string]float64{
			"limit": c.Appetite.MaxCostUSD,
			"spent": c.Appetite.SpentCostUSD,
		}
		var rawPact *pact.Pact
		byTaskGate := make(map[string]matrixGateStatus)
		for _, ev := range evs {
			switch ev.Type {
			case ledger.PactDrafted, ledger.PactRevised:
				var pw struct {
					Pact *pact.Pact `json:"pact"`
				}
				if json.Unmarshal(ev.Data, &pw) == nil && pw.Pact != nil && len(pw.Pact.Tasks) > 0 {
					rawPact = pw.Pact
				}
			case ledger.GateEvaluated:
				var gp struct {
					Scope            string `json:"scope"`
					TaskID           string `json:"task_id"`
					Passed           bool   `json:"passed"`
					VerifierDelegate string `json:"verifier_delegate"`
				}
				if json.Unmarshal(ev.Data, &gp) == nil && gp.Scope == "task" && gp.TaskID != "" {
					byTaskGate[gp.TaskID] = matrixGateStatus{Passed: gp.Passed, Verifier: gp.VerifierDelegate}
				}
			}
		}
		if !s.svc.GetCaseArchive(c.ID, z, c.Zone).Archived {
			snap.loadedForMatrix = append(snap.loadedForMatrix, loadedCaseForMatrix{Case: c, RawPact: rawPact, ByGate: byTaskGate})
		}
	}
	return snap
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

	matrix := s.buildSquadMatrixFromLoadedWithFleet(r.Context(), z, snap.loadedForMatrix, fleet, visibleRuns, ws)
	seatSummaries := buildScopedSeatSummaries(allSeats, z, allowedSeats)
	var schedStatus app.SchedulerStatus
	if ws != nil && wc != nil {
		schedStatus = s.svc.SchedulerStatusForWorkspace(z, ws.ID)
	} else {
		schedStatus = s.svc.SchedulerStatus(z)
	}
	workloads := s.buildCompanionWorkloads(z, allSeats, allowedSeats, snap.loadedCases, visibleRuns, schedStatus.Routines)
	resp := map[string]any{
		"zone":                z,
		"agents":              fleet,
		"seats":               seatSummaries,
		"case_budgets":        snap.caseBudgets,
		"active_runs":         visibleRuns,
		"recent_outputs":      s.svc.LatestDelegateOutputsForCases(snap.loadedCases, z, visibleRuns),
		"squad_matrix":        matrix,
		"companion_workloads": workloads,
		"scheduler":           schedStatus,
	}
	if topo := s.buildClusterTopology(z, ws); topo != nil {
		resp["cluster_topology"] = topo
	}
	if ws != nil && wc != nil {
		resp["workspace_id"] = ws.ID
		resp["workspace_role"] = wc.current.Role
		resp["node_admin"] = wc.nodeAdmin
		resp["can_operate_workspace_agents"] = wc.canOperate() && wc.isSecure()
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

type companionWorkloadItem struct {
	Kind             WorkloadItemKind   `json:"kind"` // WorkloadItemKindCase | WorkloadItemKindRoutine
	ID               string             `json:"id"`
	Title            string             `json:"title"`
	Status           WorkloadItemStatus `json:"status"` // "running" | "queued" | "pending" | "ok" | "error" | "scheduled"
	At               string             `json:"at,omitempty"`
	Schedule         string             `json:"schedule,omitempty"`
	DurationMS       int64              `json:"duration_ms,omitempty"`
	TodoTotal        int                `json:"todo_total,omitempty"`
	TodoCompleted    int                `json:"todo_completed,omitempty"`
	TodoCurrentIndex int                `json:"todo_current_index,omitempty"`
	TodoCurrentTitle string             `json:"todo_current_title,omitempty"`
}

func summarizeCaseTodoProgress(steps []app.CaseStep) (total, completed, currentIdx int, currentTitle string) {
	list := steps
	if len(list) == 1 && len(list[0].Todos) > 0 {
		list = list[0].Todos
	}
	if len(list) == 0 {
		return 0, 0, 0, ""
	}
	total = len(list)
	firstPendingIdx := 0
	firstPendingTitle := ""
	firstFailedIdx := 0
	firstFailedTitle := ""
	for i, st := range list {
		status := app.NormalizeCaseStepStatus(string(st.Status))
		title := strings.TrimSpace(st.Title)
		switch status {
		case app.CaseStepDone, app.CaseStepSkipped:
			completed++
		case app.CaseStepInProgress:
			if currentIdx == 0 {
				currentIdx = i + 1
				currentTitle = title
			}
		case app.CaseStepPending:
			if firstPendingIdx == 0 {
				firstPendingIdx = i + 1
				firstPendingTitle = title
			}
		case app.CaseStepFailed:
			if firstFailedIdx == 0 {
				firstFailedIdx = i + 1
				firstFailedTitle = title
			}
		}
	}
	if currentIdx == 0 {
		switch {
		case firstPendingIdx > 0:
			currentIdx = firstPendingIdx
			currentTitle = firstPendingTitle
		case firstFailedIdx > 0:
			currentIdx = firstFailedIdx
			currentTitle = firstFailedTitle
		default:
			currentIdx = total
			currentTitle = strings.TrimSpace(list[total-1].Title)
		}
	}
	return total, completed, currentIdx, currentTitle
}

type companionWorkloadSummary struct {
	SeatID              string                  `json:"seat_id"`
	ArchetypeID         string                  `json:"archetype_id,omitempty"`
	Delegate            string                  `json:"delegate"`
	Model               string                  `json:"model,omitempty"`
	Zone                zone.Zone               `json:"zone"`
	Status              WorkloadSeatStatus      `json:"status"` // "running" | "scheduled" | "idle"
	CasesCount24h       int                     `json:"cases_count_24h"`
	RoutinesCount24h    int                     `json:"routines_count_24h"`
	CasesCount7d        int                     `json:"cases_count_7d"`
	RoutinesCount7d     int                     `json:"routines_count_7d"`
	ActiveMinutes24h    int                     `json:"active_minutes_24h"`
	ActiveMinutes7d     int                     `json:"active_minutes_7d"`
	ActiveRoutinesCount int                     `json:"active_routines_count"`
	RunningCount        int                     `json:"running_count"`
	RecentTotal         int                     `json:"recent_total,omitempty"`
	UpcomingTotal       int                     `json:"upcoming_total,omitempty"`
	CurrentWork         []companionWorkloadItem `json:"current_work,omitempty"`
	RecentWork          []companionWorkloadItem `json:"recent_work,omitempty"`
	UpcomingWork        []companionWorkloadItem `json:"upcoming_work,omitempty"`
}

func (s *Server) buildCompanionWorkloads(
	z zone.Zone,
	allSeats map[string]archetype.Seat,
	allowedSeats map[string]bool,
	loadedCases []*caseflow.Case,
	activeRuns []app.ActiveRunInfo,
	routines []app.CompanionRoutine,
) []companionWorkloadSummary {
	now := time.Now().UTC()
	cutoff24h := now.Add(-24 * time.Hour)
	cutoff7d := now.Add(-7 * 24 * time.Hour)
	parseTS := func(raw string) time.Time {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return time.Time{}
		}
		if ts, err := time.Parse(time.RFC3339Nano, raw); err == nil {
			return ts
		}
		if ts, err := time.Parse(time.RFC3339, raw); err == nil {
			return ts
		}
		return time.Time{}
	}

	caseByID := make(map[string]*caseflow.Case, len(loadedCases))
	for _, c := range loadedCases {
		if c != nil {
			caseByID[c.ID] = c
		}
	}

	type todoProgress struct {
		total        int
		completed    int
		currentIndex int
		currentTitle string
	}
	todoProgressByCase := make(map[string]todoProgress)
	applyCaseTodoProgress := func(item *companionWorkloadItem, c *caseflow.Case) {
		if item == nil || item.Kind != WorkloadItemKindCase || c == nil || s.svc == nil {
			return
		}
		prog, cached := todoProgressByCase[c.ID]
		if !cached {
			steps := s.svc.ListCaseSteps(c.ID, z, c.Zone)
			t, comp, idx, title := summarizeCaseTodoProgress(steps)
			prog = todoProgress{total: t, completed: comp, currentIndex: idx, currentTitle: title}
			todoProgressByCase[c.ID] = prog
		}
		if prog.total > 0 {
			item.TodoTotal = prog.total
			item.TodoCompleted = prog.completed
			item.TodoCurrentIndex = prog.currentIndex
			item.TodoCurrentTitle = prog.currentTitle
		}
	}

	type seatAcc struct {
		summary          companionWorkloadSummary
		seenCurrent      map[string]bool
		recentCaseByID   map[string]companionWorkloadItem
		seenCase24h      map[string]bool
		seenCase7d       map[string]bool
		durationMs24h    int64
		durationMs7d     int64
		recentCandidates []companionWorkloadItem
		upcomingCases    []companionWorkloadItem
		upcomingRoutines []companionWorkloadItem
	}
	bySeat := make(map[string]*seatAcc, len(allSeats))
	ensureSeat := func(seatID string, st *archetype.Seat) *seatAcc {
		if acc, ok := bySeat[seatID]; ok {
			return acc
		}
		var sum companionWorkloadSummary
		sum.SeatID = seatID
		sum.Zone = z
		if st != nil {
			sum.ArchetypeID = string(st.ArchetypeID)
			sum.Delegate = st.Delegate
			sum.Model = st.Model
			sum.Zone = st.Zone
		}
		acc := &seatAcc{
			summary:        sum,
			seenCurrent:    make(map[string]bool),
			recentCaseByID: make(map[string]companionWorkloadItem),
			seenCase24h:    make(map[string]bool),
			seenCase7d:     make(map[string]bool),
		}
		bySeat[seatID] = acc
		return acc
	}

	for id, st := range allSeats {
		if z == zone.Open && st.Zone != zone.Open {
			continue
		}
		if allowedSeats != nil && !allowedSeats[id] {
			continue
		}
		stCopy := st
		ensureSeat(id, &stCopy)
	}

	// 1. Active runs (currently running cases & routines)
	runningCasesBySeat := make(map[string]map[string]bool)
	for _, run := range activeRuns {
		sid := strings.TrimSpace(run.SeatID)
		if sid == "" || (z == zone.Open && run.Zone != zone.Open) {
			continue
		}
		if allowedSeats != nil && !allowedSeats[sid] {
			continue
		}
		acc := ensureSeat(sid, nil)
		if acc.summary.Delegate == "" {
			acc.summary.Delegate = run.Delegate
		}
		isRoutine := run.Mode == "routine" || strings.HasPrefix(run.TaskID, "routine:")
		kind := WorkloadItemKindCase
		itemID := strings.TrimSpace(run.CaseID)
		title := strings.TrimSpace(run.RequestSummary)
		if isRoutine {
			kind = WorkloadItemKindRoutine
			itemID = strings.TrimPrefix(run.TaskID, "routine:")
			if itemID == "" {
				itemID = run.RunID
			}
		} else {
			if c := caseByID[itemID]; c != nil {
				if c.Aborted || s.svc.GetCaseArchive(c.ID, z, c.Zone).Archived {
					continue
				}
				if strings.TrimSpace(c.Goal) != "" {
					title = c.Goal
				}
			}
			if itemID != "" {
				if runningCasesBySeat[sid] == nil {
					runningCasesBySeat[sid] = make(map[string]bool)
				}
				runningCasesBySeat[sid][itemID] = true
			}
		}
		if title == "" {
			title = itemID
		}
		key := workloadItemKey(kind, itemID)
		if !acc.seenCurrent[key] {
			acc.seenCurrent[key] = true
			wItem := companionWorkloadItem{
				Kind:   kind,
				ID:     itemID,
				Title:  title,
				Status: WorkloadItemStatusRunning,
				At:     run.StartedAt,
			}
			if kind == WorkloadItemKindCase {
				applyCaseTodoProgress(&wItem, caseByID[itemID])
			}
			acc.summary.CurrentWork = append(acc.summary.CurrentWork, wItem)
		}
		if ts := parseTS(run.StartedAt); !ts.IsZero() && now.After(ts) {
			elapsedMs := now.Sub(ts).Milliseconds()
			acc.durationMs24h += elapsedMs
			acc.durationMs7d += elapsedMs
		}
	}

	// 2. Case outputs & assigned waiting cases
	for _, c := range loadedCases {
		if c == nil || (z == zone.Open && c.Zone != zone.Open) {
			continue
		}
		isArchived := s.svc.GetCaseArchive(c.ID, z, c.Zone).Archived
		isFinal := isArchived || c.Aborted || c.State == caseflow.Verified || c.State == caseflow.Closed
		assignedSeat := strings.TrimSpace(c.AssignedSeat)
		outputs := s.svc.CaseAgentOutputsForLoaded(c, z, activeRuns)
		for _, out := range outputs {
			sid := strings.TrimSpace(out.SeatID)
			if sid == "" {
				continue
			}
			if allowedSeats != nil && !allowedSeats[sid] {
				continue
			}
			acc, ok := bySeat[sid]
			if !ok {
				continue
			}
			ts := parseTS(out.CreatedAt)
			if !ts.IsZero() {
				if !ts.Before(cutoff7d) {
					acc.seenCase7d[c.ID] = true
					acc.durationMs7d += out.DurationMS
				}
				if !ts.Before(cutoff24h) {
					acc.seenCase24h[c.ID] = true
					acc.durationMs24h += out.DurationMS
				}
			}
			// A non-final case still assigned to this seat belongs in upcoming_work (queued),
			// not in recent_work (done), so it never appears in both columns at once.
			if bucket, ok := classifyCaseWorkloadBucket(runningCasesBySeat[sid][c.ID], isFinal, isArchived, sid == assignedSeat); ok && bucket == WorkloadBucketDone {
				st := WorkloadItemStatusOK
				if out.Status.IsFailure() {
					st = WorkloadItemStatusError
				}
				title := strings.TrimSpace(c.Goal)
				if title == "" {
					title = strings.TrimSpace(out.Headline)
				}
				if title == "" {
					title = c.ID
				}
				cand := companionWorkloadItem{
					Kind:       WorkloadItemKindCase,
					ID:         c.ID,
					Title:      title,
					Status:     st,
					At:         out.CreatedAt,
					DurationMS: out.DurationMS,
				}
				applyCaseTodoProgress(&cand, c)
				if prev, exists := acc.recentCaseByID[c.ID]; !exists || strings.Compare(cand.At, prev.At) >= 0 {
					acc.recentCaseByID[c.ID] = cand
				}
			}
		}

		// Assigned waiting / active cases not currently running
		sid := assignedSeat
		if sid == "" || (allowedSeats != nil && !allowedSeats[sid]) {
			continue
		}
		acc, ok := bySeat[sid]
		if !ok {
			continue
		}
		if bucket, ok := classifyCaseWorkloadBucket(runningCasesBySeat[sid][c.ID], isFinal, isArchived, true); ok {
			switch bucket {
			case WorkloadBucketQueued:
				uItem := companionWorkloadItem{
					Kind:   WorkloadItemKindCase,
					ID:     c.ID,
					Title:  c.Goal,
					Status: WorkloadItemStatus(c.State),
				}
				applyCaseTodoProgress(&uItem, c)
				acc.upcomingCases = append(acc.upcomingCases, uItem)
			case WorkloadBucketDone:
				if !c.Aborted && (c.State == caseflow.Verified || c.State == caseflow.Closed) {
					if _, exists := acc.recentCaseByID[c.ID]; !exists {
						title := strings.TrimSpace(c.Goal)
						if title == "" {
							title = c.ID
						}
						rItem := companionWorkloadItem{
							Kind:   WorkloadItemKindCase,
							ID:     c.ID,
							Title:  title,
							Status: WorkloadItemStatusOK,
						}
						applyCaseTodoProgress(&rItem, c)
						acc.recentCaseByID[c.ID] = rItem
					}
				}
			}
		}
		if c.Appetite.SpentMinutes > 0 && acc.durationMs7d == 0 && len(outputs) == 0 {
			acc.seenCase7d[c.ID] = true
			acc.durationMs7d += int64(c.Appetite.SpentMinutes) * 60_000
		}
	}

	// 3. Companion autonomous routines
	for _, rt := range routines {
		sid := strings.TrimSpace(rt.SeatID)
		if sid == "" || (z == zone.Open && rt.Zone != zone.Open) {
			continue
		}
		if allowedSeats != nil && !allowedSeats[sid] {
			continue
		}
		acc, ok := bySeat[sid]
		if !ok {
			continue
		}
		if rt.LastStatus == "running" {
			key := workloadItemKey(WorkloadItemKindRoutine, rt.ID)
			if !acc.seenCurrent[key] {
				acc.seenCurrent[key] = true
				acc.summary.CurrentWork = append(acc.summary.CurrentWork, companionWorkloadItem{
					Kind:     WorkloadItemKindRoutine,
					ID:       rt.ID,
					Title:    rt.Title,
					Status:   WorkloadItemStatusRunning,
					At:       rt.LastRunAt,
					Schedule: rt.Schedule,
				})
			}
		}
		if rt.Enabled && !rt.AutoPaused {
			acc.summary.ActiveRoutinesCount++
			acc.upcomingRoutines = append(acc.upcomingRoutines, companionWorkloadItem{
				Kind:     WorkloadItemKindRoutine,
				ID:       rt.ID,
				Title:    rt.Title,
				Status:   WorkloadItemStatusScheduled,
				At:       rt.NextRunAt,
				Schedule: rt.Schedule,
			})
		}
		if ts := parseTS(rt.LastRunAt); !ts.IsZero() && rt.LastStatus != "running" && !acc.seenCurrent[workloadItemKey(WorkloadItemKindRoutine, rt.ID)] {
			if !ts.Before(cutoff7d) {
				acc.summary.RoutinesCount7d++
			}
			if !ts.Before(cutoff24h) {
				acc.summary.RoutinesCount24h++
			}
			st := WorkloadItemStatusOK
			if rt.LastStatus == "backoff" || rt.LastStatus == "paused" || rt.LastError != "" {
				st = WorkloadItemStatusError
			}
			acc.recentCandidates = append(acc.recentCandidates, companionWorkloadItem{
				Kind:     WorkloadItemKindRoutine,
				ID:       rt.ID,
				Title:    rt.Title,
				Status:   st,
				At:       rt.LastRunAt,
				Schedule: rt.Schedule,
			})
		}
	}

	out := make([]companionWorkloadSummary, 0, len(bySeat))
	for _, acc := range bySeat {
		sum := acc.summary
		sum.CasesCount24h = len(acc.seenCase24h)
		sum.CasesCount7d = len(acc.seenCase7d)
		sum.ActiveMinutes24h = int((acc.durationMs24h + 30_000) / 60_000)
		sum.ActiveMinutes7d = int((acc.durationMs7d + 30_000) / 60_000)
		sum.RunningCount = len(sum.CurrentWork)

		// Enforce strict per-companion mutual exclusion across buckets for cases:
		// WorkloadBucketRunning.Priority() > WorkloadBucketDone.Priority() > WorkloadBucketQueued.Priority().
		caseBucketByID := make(map[string]WorkloadBucket, len(sum.CurrentWork)+len(acc.recentCaseByID)+len(acc.upcomingCases))
		for _, item := range sum.CurrentWork {
			if item.Kind == WorkloadItemKindCase && item.ID != "" {
				caseBucketByID[item.ID] = WorkloadBucketRunning
			}
		}
		for cid, item := range acc.recentCaseByID {
			if prev, exists := caseBucketByID[cid]; exists && prev.Priority() >= WorkloadBucketDone.Priority() {
				continue
			}
			caseBucketByID[cid] = WorkloadBucketDone
			acc.recentCandidates = append(acc.recentCandidates, item)
		}
		slices.SortFunc(acc.recentCandidates, func(a, b companionWorkloadItem) int {
			if cmp := strings.Compare(b.At, a.At); cmp != 0 {
				return cmp
			}
			return strings.Compare(a.ID, b.ID)
		})
		sum.RecentTotal = len(acc.recentCandidates)
		const maxWorkloadListItems = 20
		if len(acc.recentCandidates) > maxWorkloadListItems {
			acc.recentCandidates = acc.recentCandidates[:maxWorkloadListItems]
		}
		sum.RecentWork = acc.recentCandidates

		slices.SortFunc(acc.upcomingRoutines, func(a, b companionWorkloadItem) int {
			if a.At == "" && b.At == "" {
				return strings.Compare(a.Title, b.Title)
			}
			if a.At == "" {
				return 1
			}
			if b.At == "" {
				return -1
			}
			return strings.Compare(a.At, b.At)
		})
		upcoming := make([]companionWorkloadItem, 0, len(acc.upcomingCases)+len(acc.upcomingRoutines))
		for _, item := range acc.upcomingCases {
			if item.Kind == WorkloadItemKindCase && item.ID != "" {
				if prev, exists := caseBucketByID[item.ID]; exists && prev.Priority() >= WorkloadBucketQueued.Priority() {
					continue
				}
				caseBucketByID[item.ID] = WorkloadBucketQueued
			}
			upcoming = append(upcoming, item)
		}
		upcoming = append(upcoming, acc.upcomingRoutines...)
		sum.UpcomingTotal = len(upcoming)
		if len(upcoming) > maxWorkloadListItems {
			upcoming = upcoming[:maxWorkloadListItems]
		}
		sum.UpcomingWork = upcoming

		switch {
		case sum.RunningCount > 0:
			sum.Status = WorkloadSeatStatusRunning
		case len(sum.UpcomingWork) > 0 || sum.ActiveRoutinesCount > 0:
			sum.Status = WorkloadSeatStatusScheduled
		default:
			sum.Status = WorkloadSeatStatusIdle
		}
		out = append(out, sum)
	}

	statusRank := func(st WorkloadSeatStatus) int {
		switch st {
		case WorkloadSeatStatusRunning:
			return 0
		case WorkloadSeatStatusScheduled:
			return 1
		default:
			return 2
		}
	}
	slices.SortFunc(out, func(a, b companionWorkloadSummary) int {
		if ra, rb := statusRank(a.Status), statusRank(b.Status); ra != rb {
			return ra - rb
		}
		return strings.Compare(a.SeatID, b.SeatID)
	})
	return out
}

// countScopedMenuBadges computes active case and deployable release badge counts
// for either the node-global scope (wsID == "") or a single workspace.
func (s *Server) countScopedMenuBadges(ctx context.Context, z zone.Zone, wsID string) (visibleCases int, activeReleases int) {
	wsFilter := strings.TrimSpace(wsID)
	if caseIDs, err := s.store.ListCases(ctx); err == nil {
		for _, cid := range caseIDs {
			c, lErr := s.svc.LoadCase(ctx, cid)
			if lErr != nil || c == nil || c.IsDismissedProposal() {
				continue
			}
			if wsFilter != "" && c.WorkspaceID != wsFilter {
				continue
			}
			if (z == zone.Secure || c.Zone == zone.Open) && !s.svc.GetCaseArchive(c.ID, z, c.Zone).Archived {
				visibleCases++
			}
		}
	}
	if rels, err := s.svc.ListReleases(ctx, z); err == nil {
		for _, rel := range rels {
			if wsFilter != "" && rel.WorkspaceID != wsFilter {
				continue
			}
			if (z == zone.Secure || rel.Zone == zone.Open) && rel.State.CanDeploy() && !s.svc.GetReleaseArchive(rel.ReleaseID, z, rel.Zone).Archived {
				activeReleases++
			}
		}
	}
	return visibleCases, activeReleases
}

// serveScopedMenus unifies node-level (`wc == nil`) and workspace-scoped (`wc != nil`)
// `GET /api/menus` responses on a single badge-counting and ETag response pipeline.
func (s *Server) serveScopedMenus(w http.ResponseWriter, r *http.Request, z zone.Zone, wc *workspaceRequestContext) {
	wsID := ""
	if wc != nil {
		wsID = wc.current.ID
	}
	visibleCases, activeReleases := s.countScopedMenuBadges(r.Context(), z, wsID)

	var menus []MenuEntry
	if wc != nil {
		inboxBadge := len(s.managedHandoffsForWorkspace(r, z, wsID))
		if cards, err := s.reviewInbox(r.Context()); err == nil {
			for _, card := range cards {
				if _, ok, err := s.canViewWorkspaceDecisionCard(r, *wc, card); err == nil && ok {
					inboxBadge++
				}
			}
		}
		menus = []MenuEntry{
			{ID: "inbox", Title: "결정 수신함", Path: "/inbox", Badge: inboxBadge},
			{ID: "cases", Title: "케이스", Path: "/cases", Badge: visibleCases},
			{ID: "releases", Title: "릴리즈 및 배포", Path: "/releases", Badge: activeReleases},
			{ID: "seats", Title: "컴패니언", Path: "/companions"},
			{ID: "agents", Title: "런타임 및 활동", Path: "/agents"},
			{ID: "hub", Title: "산출물 저장소", Path: "/hub"},
			{ID: "cost", Title: "비용 및 승인 품질", Path: "/cost"},
		}
		writeETagJSON(w, r, map[string]any{
			"zone":            z,
			"can_operate":     wc.canOperate(),
			"can_manage":      (wc.nodeAdmin || wc.isAdmin()) && wc.isSecure(),
			"node_admin":      wc.nodeAdmin,
			"workspace":       wc.current,
			"workspaces":      wc.choices,
			"can_switch_zone": s.authenticate(r) != privOpenOnly,
			"onboarding":      s.buildOnboardingStatus(r.Context(), z, wsID),
			"menus":           menus,
		})
		return
	}

	remoteCount := len(s.managedHandoffs(r, z))
	if z == zone.Secure && s.authenticate(r) == privSecureManager {
		inbox, _ := s.reviewInbox(r.Context())
		menus = append(menus, MenuEntry{ID: "inbox", Title: "결정 수신함", Path: "/inbox", Badge: len(inbox) + remoteCount})
	} else if s.canManageHandoffs(r, z) {
		menus = append(menus, MenuEntry{ID: "inbox", Title: "결정 수신함", Path: "/inbox", Badge: remoteCount})
	}
	menus = append(menus,
		MenuEntry{ID: "cases", Title: "케이스", Path: "/cases", Badge: visibleCases},
		MenuEntry{ID: "releases", Title: "릴리즈 및 배포", Path: "/releases", Badge: activeReleases},
		MenuEntry{ID: "hub", Title: "산출물 저장소", Path: "/hub"},
		MenuEntry{ID: "seats", Title: "컴패니언", Path: "/companions"},
		MenuEntry{ID: "agents", Title: "런타임 상태", Path: "/agents"},
		MenuEntry{ID: "cost", Title: "비용 및 승인 품질", Path: "/cost"},
	)
	writeETagJSON(w, r, map[string]any{
		"zone":            z,
		"can_switch_zone": s.authenticate(r) != privOpenOnly,
		"can_operate":     canOperate(r) || s.authenticate(r) == privSecureManager,
		"user_management": s.authenticate(r) == privSecureManager,
		"node_admin":      s.authenticate(r) == privSecureManager,
		"workspaces":      s.svc.Workspaces(),
		"external_login":  s.users.externalIssuer() != "",
		"can_manage":      s.authenticate(r) == privSecureManager,
		"onboarding":      s.buildOnboardingStatus(r.Context(), z, ""),
		"menus":           menus,
	})
}

type seatDossierView struct {
	*dossier.RoleDossier
	ActiveTokens int `json:"active_tokens"`
}

func filterScopedSeats(allSeats map[string]archetype.Seat, z zone.Zone, roles app.TeamRoles, allowedSeatIDs []string) map[string]archetype.Seat {
	out := make(map[string]archetype.Seat, len(allSeats))
	for id, st := range allSeats {
		if z == zone.Open && st.Zone != zone.Open {
			continue
		}
		if allowedSeatIDs != nil && !slices.Contains(allowedSeatIDs, id) {
			continue
		}
		if strings.TrimSpace(st.Responsibility) == "" {
			if ds := roles.Duties(id); len(ds) > 0 {
				st.Responsibility = strings.Join(ds, ", ")
			}
		}
		out[id] = st
	}
	return out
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

// requireWorkspaceSeat extracts the path seatID and verifies that it belongs to wc.current.
func (s *Server) requireWorkspaceSeat(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) (string, workspace.Workspace, bool) {
	seatID, ok := parseSeatPathSegment(r.URL.EscapedPath(), 0)
	if !ok {
		writeJSONError(w, http.StatusBadRequest, "seatID is required")
		return "", workspace.Workspace{}, false
	}
	ws, ok := s.requireWorkspace(w, wc.current.ID, "workspace not found")
	if !ok {
		return "", workspace.Workspace{}, false
	}
	if !slices.Contains(ws.Seats, seatID) {
		writeJSONError(w, http.StatusNotFound, "agent outside workspace")
		return "", workspace.Workspace{}, false
	}
	return seatID, ws, true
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
	dossiers := s.loadScopedSeatDossiers(r.Context(), z, seats)
	activeRuns := s.svc.ListActiveRuns(z)
	allInquiries, _ := s.svc.SeatInquiriesForRuns(r.Context(), z, activeRuns)
	if allInquiries == nil {
		allInquiries = make(map[string][]app.SeatInquiry)
	}

	resp := map[string]any{
		"zone":              z,
		"deployment_tier":   s.svc.DeploymentTier(),
		"templates":         archetype.All(),
		"template_routes":   s.svc.TemplateRoutes(z),
		"native_routes":     s.svc.NativeTemplateRoutes(z),
		"runtime_providers": delegate.DiscoverRuntimeProviders(r.Context()),
		"endpoints":         s.svc.ConfiguredEndpointNames(z),
		"endpoint_profiles": s.svc.VisibleEndpointProfiles(z),
		"seats":             seats,
		"dossiers":          dossiers,
	}

	if ws == nil || wc == nil {
		seatSessions, seatSessionMeta := s.svc.BuildSeatSessionsAndMeta(r.Context(), z, seats, allInquiries, activeRuns, nil, nil)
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
		resp["seat_sessions"] = seatSessions
		resp["seat_session_meta"] = seatSessionMeta
		resp["preferred_sessions"] = s.svc.PreferredSessions(z, seatSessionMeta)
		resp["resident_sessions"] = s.svc.ResidentSessions(z)
		resp["seat_runtime_states"] = s.svc.SeatRuntimeStates(z, activeRuns)
		resp["active_runs"] = activeRuns
		resp["inquiries"] = allInquiries
		resp["routines"] = s.svc.ListCompanionRoutines(z, "", "")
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
			if inq.CaseID == "" && !workspaceRunVisible(wc.current.ID, prefSess, inq.WorkspaceID, inq.SessionID, id, "") {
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

	r.Header.Set("X-Nerv-Workspace", wc.current.ID)
	resp["workspace_id"] = wc.current.ID
	resp["workspace_role"] = wc.current.Role
	resp["node_admin"] = wc.nodeAdmin
	resp["can_manage_workspace_seats"] = wc.isAdmin() && wc.isSecure()
	resp["can_operate_workspace_seats"] = wc.canOperate() && wc.isSecure()
	resp["repos"] = ws.Repositories
	resp["seat_sessions"] = seatSessions
	resp["seat_session_meta"] = seatSessionMeta
	resp["preferred_sessions"] = preferred
	resp["private_session"] = prefSess
	resp["seat_runtime_states"] = s.seatRuntimeStatesForRequest(r, z, seats, visibleRuns)
	resp["active_runs"] = visibleRuns
	resp["other_workspace_runs"] = otherWorkspaceRuns
	resp["inquiries"] = filteredInquiries
	resp["routines"] = s.svc.ListCompanionRoutines(z, wc.current.ID, "")
	writeETagJSON(w, r, resp)
}

// serveScopedInbox unifies node-level (`wc == nil`) and workspace-scoped (`wc != nil`)
// `GET /api/inbox` responses on a single decision-card filtering and ETag pipeline.
func (s *Server) serveScopedInbox(w http.ResponseWriter, r *http.Request, z zone.Zone, wc *workspaceRequestContext) {
	if wc == nil {
		remote := s.managedHandoffs(r, z)
		if s.authenticate(r) != privSecureManager || z != zone.Secure {
			if !s.canManageHandoffs(r, z) {
				writeJSONError(w, http.StatusForbidden, "inbox access denied")
				return
			}
			writeETagJSON(w, r, map[string]any{"remote_requests": remote})
			return
		}
		items, err := s.reviewInbox(r.Context())
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		seats, _ := s.svc.ListSeats(r.Context(), zone.Secure)
		writeETagJSON(w, r, s.buildInboxPayload(r, zone.Secure, items, items, nil, seats, nil, ""))
		return
	}

	cards, err := s.reviewInbox(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "cannot read workspace inbox")
		return
	}
	wsObj, _ := s.svc.Workspace(wc.current.ID)
	allSeats, _ := s.svc.ListSeats(r.Context(), z)
	allowed := wsObj.Seats
	if allowed == nil {
		allowed = []string{}
	}
	wsSeats := filterScopedSeats(allSeats, z, app.TeamRoles{}, allowed)

	var fullCards []caseflow.DecisionItem
	var summaryCards []any
	for _, card := range cards {
		c, ok, loadErr := s.canViewWorkspaceDecisionCard(r, *wc, card)
		if loadErr != nil {
			writeJSONError(w, http.StatusInternalServerError, "cannot read workspace case")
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
	writeETagJSON(w, r, s.buildInboxPayload(r, z, cards, fullCards, summaryCards, wsSeats, preferred, wc.current.ID))
}

type issueTriageRequest struct {
	Handling        string    `json:"handling"`
	Mode            string    `json:"mode"` // "set_handling" | "bundle_new_case" | "assign_existing_case"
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

func issueMutationErrorStatus(err error) int {
	switch {
	case errors.Is(err, app.ErrTierForbidsOpenZone), errors.Is(err, zone.ErrZoneWriteDownDenied):
		return http.StatusForbidden
	case errors.Is(err, app.ErrCaseAlreadyExists), errors.Is(err, app.ErrIssueAlreadyFinalized):
		return http.StatusConflict
	case errors.Is(err, app.ErrIssueNotFound), strings.Contains(err.Error(), "not found"):
		return http.StatusNotFound
	default:
		return http.StatusBadRequest
	}
}

// serveScopedIssuesPropose unifies node-level (`ws == nil`) and workspace-scoped (`ws != nil`)
// `POST /api/issues/propose` handlers.
func (s *Server) serveScopedIssuesPropose(w http.ResponseWriter, r *http.Request, ws *workspace.Workspace) {
	var req struct {
		IssueIDs []string `json:"issue_ids,omitempty"`
	}
	if err := decodeOptionalJSONBody(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}

	var allIssues map[string]delivery.Issue
	if ws != nil {
		var err error
		allIssues, err = s.svc.ListIssues(r.Context(), zone.Secure)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "cannot list issues")
			return
		}
	}

	var cleanIDs []string
	for _, raw := range req.IssueIDs {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if ws != nil {
			iss, exists := allIssues[id]
			if !exists || !s.svc.IssueBelongsToWorkspace(iss, *ws) {
				writeJSONError(w, http.StatusForbidden, "issue outside workspace")
				return
			}
		}
		cleanIDs = append(cleanIDs, id)
	}

	if len(cleanIDs) > 0 {
		var (
			c   *caseflow.Case
			dec *caseflow.DecisionItem
			err error
		)
		if ws != nil {
			c, dec, err = s.svc.ProposeCaseForIssuesInWorkspace(r.Context(), cleanIDs, ws.ID)
		} else {
			c, dec, err = s.svc.ProposeCaseForIssues(r.Context(), cleanIDs)
		}
		if err != nil {
			status := http.StatusBadRequest
			if ws == nil {
				status = issueMutationErrorStatus(err)
			}
			writeJSONError(w, status, err.Error())
			return
		}
		s.broadcastSSE(zone.Secure)
		if c != nil && c.Zone == zone.Open {
			s.broadcastSSE(zone.Open)
		}
		writeNoStoreJSON(w, http.StatusCreated, map[string]any{
			"proposed":    true,
			"count":       1,
			"case_id":     c.ID,
			"decision_id": dec.DecisionID,
			"case_ids":    []string{c.ID},
		})
		return
	}

	if ws != nil {
		var created []string
		for _, iid := range slices.Sorted(maps.Keys(allIssues)) {
			iss := allIssues[iid]
			if !s.svc.IssueBelongsToWorkspace(iss, *ws) || strings.TrimSpace(iss.ActiveCaseID) != "" {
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
		writeNoStoreJSON(w, http.StatusCreated, map[string]any{"proposed": len(created) > 0, "count": len(created), "case_ids": created})
		return
	}

	createdIDs, err := s.svc.ProposeCasesForUnlinkedIssues(r.Context())
	if err != nil && len(createdIDs) == 0 {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(createdIDs) > 0 {
		s.broadcastSSE(zone.Secure)
		s.broadcastSSE(zone.Open)
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"proposed": len(createdIDs) > 0,
		"count":    len(createdIDs),
		"case_ids": createdIDs,
	})
}

// serveScopedIssuesTriage unifies node-level (`ws == nil`) and workspace-scoped (`ws != nil`)
// `POST /api/issues/triage` handlers.
func (s *Server) serveScopedIssuesTriage(w http.ResponseWriter, r *http.Request, ws *workspace.Workspace, wc *workspaceRequestContext) {
	var req issueTriageRequest
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	if ws != nil {
		allIssues, err := s.svc.ListIssues(r.Context(), zone.Secure)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "cannot list issues")
			return
		}
		for _, raw := range req.IssueIDs {
			id := strings.TrimSpace(raw)
			if id == "" {
				continue
			}
			iss, exists := allIssues[id]
			if !exists || !s.svc.IssueBelongsToWorkspace(iss, *ws) {
				writeJSONError(w, http.StatusForbidden, "issue outside workspace")
				return
			}
		}
	}

	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	switch mode {
	case "set_handling":
		if len(req.IssueIDs) != 1 {
			writeJSONError(w, http.StatusBadRequest, "one issue is required")
			return
		}
		iz, hErr := s.svc.SetIssueHandling(r.Context(), req.IssueIDs[0], req.Handling)
		if hErr != nil {
			writeJSONError(w, http.StatusBadRequest, hErr.Error())
			return
		}
		s.broadcastSSE(zone.Secure)
		if iz == zone.Open {
			s.broadcastSSE(zone.Open)
		}
		writeNoStoreJSON(w, http.StatusOK, map[string]string{"mode": mode})

	case "bundle_new_case", "bundle":
		bundleSess := strings.TrimSpace(req.SessionID)
		if bundleSess == "" {
			bundleSess = strings.TrimSpace(req.AssignedSession)
		}
		if ws != nil && wc != nil {
			bundleSess = workspaceCaseSession(wc.current.ID, req.AssignedSeat, bundleSess)
			if seat := strings.TrimSpace(req.AssignedSeat); seat != "" && !slices.Contains(ws.Seats, seat) {
				writeJSONError(w, http.StatusForbidden, "agent outside workspace")
				return
			}
		}
		c, updated, bErr := s.svc.BundleIssuesIntoNewCaseWithSession(
			r.Context(), req.IssueIDs, req.CaseID, req.Goal, req.Details, req.AssignedSeat, bundleSess, req.Zone, req.MaxMinutes, req.MaxCostUSD,
		)
		if bErr != nil {
			status := http.StatusBadRequest
			if ws == nil {
				status = issueMutationErrorStatus(bErr)
			}
			writeJSONError(w, status, bErr.Error())
			return
		}
		if req.AutoInvestigate {
			s.startAutoInvestigationIfIdle(c.ID)
		}
		s.broadcastSSE(zone.Secure)
		s.broadcastSSE(zone.Open)
		writeNoStoreJSON(w, http.StatusCreated, map[string]any{
			"mode":    "bundle_new_case",
			"case":    c,
			"issues":  updated,
			"count":   len(updated),
			"case_id": c.ID,
		})

	case "assign_existing_case", "assign":
		if ws != nil && wc != nil {
			targetCase, lErr := s.svc.LoadCase(r.Context(), strings.TrimSpace(req.CaseID))
			if lErr != nil || targetCase == nil || targetCase.WorkspaceID != wc.current.ID {
				writeJSONError(w, http.StatusForbidden, "target case outside workspace")
				return
			}
		}
		updated, aErr := s.svc.AssignIssuesToCase(r.Context(), req.IssueIDs, req.CaseID)
		if aErr != nil {
			status := http.StatusBadRequest
			if ws == nil {
				status = issueMutationErrorStatus(aErr)
			}
			writeJSONError(w, status, aErr.Error())
			return
		}
		s.broadcastSSE(zone.Secure)
		s.broadcastSSE(zone.Open)
		writeNoStoreJSON(w, http.StatusOK, map[string]any{
			"mode":    "assign_existing_case",
			"case_id": strings.TrimSpace(req.CaseID),
			"issues":  updated,
			"count":   len(updated),
		})

	default:
		msg := "invalid triage mode (want bundle_new_case or assign_existing_case)"
		if ws != nil {
			msg = "invalid triage mode"
		}
		writeJSONError(w, http.StatusBadRequest, msg)
	}
}
