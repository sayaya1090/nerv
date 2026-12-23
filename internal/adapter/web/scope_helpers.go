package web

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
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
	resp := map[string]any{
		"zone":           z,
		"agents":         fleet,
		"seats":          seatSummaries,
		"case_budgets":   snap.caseBudgets,
		"active_runs":    visibleRuns,
		"recent_outputs": s.svc.LatestDelegateOutputsForCases(snap.loadedCases, z, visibleRuns),
		"squad_matrix":   matrix,
	}
	if ws != nil && wc != nil {
		resp["workspace_id"] = ws.ID
		resp["workspace_role"] = wc.current.Role
		resp["node_admin"] = wc.nodeAdmin
		resp["can_operate_workspace_agents"] = wc.canOperate() && wc.isSecure()
		resp["scheduler"] = s.svc.SchedulerStatusForWorkspace(z, ws.ID)
	} else {
		resp["scheduler"] = s.svc.SchedulerStatus(z)
	}
	writeNoStoreJSON(w, http.StatusOK, resp)
}
