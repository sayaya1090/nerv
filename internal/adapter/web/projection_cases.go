package web

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

// scopedCasesSnapshot holds zone- and optional workspace-scoped case projections
// shared across node-level and workspace-level BFF handlers.
type scopedCasesSnapshot struct {
	progress        map[string]*app.CaseProgress
	openCaseIDs     map[string]bool
	wsCaseIDs       map[string]bool
	loadedCases     []*caseflow.Case
	loadedForMatrix []loadedCaseForMatrix
	caseBudgets     map[string]map[string]float64
}

func (s *Server) loadScopedCasesForMatrix(ctx context.Context, z zone.Zone, workspaceID string) scopedCasesSnapshot {
	caseIDs, _ := s.store.ListCases(ctx)
	snap := scopedCasesSnapshot{
		progress:        make(map[string]*app.CaseProgress),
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
			progress := s.svc.CaseProgress(ctx, c, evs)
			snap.progress[c.ID] = &progress
			if progress.History {
				continue
			}
			snap.loadedForMatrix = append(snap.loadedForMatrix, loadedCaseForMatrix{Case: c, RawPact: rawPact, ByGate: byTaskGate})
		}
	}
	return snap
}

// serveScopedInbox unifies node-level (`wc == nil`) and workspace-scoped (`wc != nil`)
// `GET /api/inbox` responses on a single decision-card filtering and ETag pipeline.
func (s *Server) serveScopedInbox(w http.ResponseWriter, r *http.Request, z zone.Zone, wc *workspaceRequestContext) {
	detail := detailResourceID(r, "inbox")
	if wc == nil && (s.authenticate(r) != privSecureManager || z != zone.Secure) {
		if !s.canManageHandoffs(r, z) {
			writeJSONError(w, http.StatusForbidden, "inbox access denied")
			return
		}
		if detail != "" {
			writeJSONError(w, http.StatusNotFound, "decision not found")
			return
		}
		writeETagJSON(w, r, map[string]any{"remote_requests": s.managedHandoffs(r, z)})
		return
	}
	cards, err := s.reviewInbox(r.Context())
	if err != nil {
		msg := "cannot read workspace inbox"
		if wc == nil {
			msg = err.Error()
		}
		writeJSONError(w, http.StatusInternalServerError, msg)
		return
	}
	q := r.URL.Query()
	var fullCards []caseflow.DecisionItem
	var summaryCards []any
	for _, card := range cards {
		if detail != "" && (card.DecisionID != detail || q.Has("case_id") && card.CaseID != q.Get("case_id")) {
			continue
		}
		if wc == nil {
			fullCards = append(fullCards, card)
			continue
		}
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
	if detail != "" && len(fullCards)+len(summaryCards) != 1 {
		writeJSONError(w, http.StatusNotFound, "decision not found")
		return
	}
	// The dashboard needs ranking and labels only. Never include evidence,
	// approval options or additional fields on viewer-only cards.
	if detail == "" && q.Get("view") == "summary" && q.Get("board") != "1" {
		items := make([]any, 0, len(fullCards)+len(summaryCards))
		for _, card := range fullCards {
			items = append(items, map[string]any{
				"case_id": card.CaseID, "decision_id": card.DecisionID, "kind": card.Kind,
				"zone": card.Zone, "ref_id": card.RefID, "risk_tier": card.RiskTier,
				"headline": card.Headline, "blocking_case": card.BlockingCase,
				"blocking_impact": card.BlockingImpact, "resolved": card.Resolved,
			})
		}
		writeETagJSON(w, r, map[string]any{"items": append(items, summaryCards...), "snapshot_token": webInboxSnapshot(cards)})
		return
	}
	seats, _ := s.svc.ListSeats(r.Context(), z)
	var preferred map[string]string
	var wsID string
	if wc != nil {
		wsID = wc.current.ID
		wsObj, _ := s.svc.Workspace(wsID)
		allowed := wsObj.Seats
		if allowed == nil {
			allowed = []string{}
		}
		seats = filterScopedSeats(seats, z, app.TeamRoles{}, allowed)
		preferred = make(map[string]string, len(seats))
		for id := range seats {
			preferred[id] = workspace.SeatSessionID(wsID, id)
		}
	}
	// Even a single visible card must use the complete approval snapshot.
	writeETagJSON(w, r, s.buildInboxPayload(r, z, cards, fullCards, summaryCards, seats, preferred, wsID))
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
