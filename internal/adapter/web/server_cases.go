package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/forecast"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"time"
)

// Workspace routing matches with ServeMux.Handler, which does not populate PathValue.
// URL.Path is already unescaped. A slash inside an ID cannot match a stored ID.
func detailResourceID(r *http.Request, resource string) string {
	id, ok := strings.CutPrefix(r.URL.Path, "/api/"+resource+"/")
	if !ok {
		return ""
	}
	return id
}

func (s *Server) handleCases(w http.ResponseWriter, r *http.Request) {
	s.serveCases(w, r, nil, "", false)
}

func (s *Server) serveCases(w http.ResponseWriter, r *http.Request, wsScope *workspace.Workspace, wsRole string, workOnly bool) {
	z, ok := s.authorizeZoneParam(w, r)
	if !ok {
		return
	}
	ids, err := s.store.ListCases(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	type taskGateSummary struct {
		TaskID            string `json:"task_id"`
		Passed            bool   `json:"passed"`
		ProducerDelegate  string `json:"producer_delegate,omitempty"`
		VerifierDelegate  string `json:"verifier_delegate,omitempty"`
		SameModelVerified bool   `json:"same_model_verified,omitempty"`
	}
	type caseDAGNode struct {
		ID        string    `json:"id"`
		Kind      string    `json:"kind"` // "decision" | "task"
		Label     string    `json:"label"`
		Sub       string    `json:"sub,omitempty"`
		Zone      zone.Zone `json:"zone,omitempty"`
		Status    string    `json:"status"` // "blocked" | "pending" | "running" | "passed" | "failed"
		DependsOn []string  `json:"depends_on,omitempty"`
	}
	type caseView struct {
		DecisionSnapshots map[string]string `json:"decision_snapshots,omitempty"`
		app.DependencyStatus
		DependencyWaiting   bool                `json:"dependency_waiting"`
		DependencyRemaining int                 `json:"dependency_remaining"`
		RunnerOptions       map[string][]string `json:"verification_runners,omitempty"`
		DispatchHistory     []app.DispatchEntry `json:"dispatch_history,omitempty"`
		Progress            app.CaseProgress    `json:"progress"`
		*caseflow.Case
		Dashboard             *app.CaseDashboard             `json:"dashboard,omitempty"`
		PactID                string                         `json:"pact_id,omitempty"`
		PactRatified          bool                           `json:"pact_ratified,omitempty"`
		CanRatifyPact         bool                           `json:"can_ratify_pact,omitempty"`
		RatifyDecisionID      string                         `json:"ratify_decision_id,omitempty"`
		MaxRetries            int                            `json:"max_retries"`
		Forecast              forecast.View                  `json:"forecast"`
		GateTasks             []taskGateSummary              `json:"gate_tasks,omitempty"`
		DAGNodes              []caseDAGNode                  `json:"dag_nodes,omitempty"`
		ExternalLinks         []delivery.ExternalLink        `json:"external_links,omitempty"`
		DocRefs               []delivery.DocReference        `json:"doc_refs,omitempty"`
		PublishedDocs         []delivery.PublishedDocReceipt `json:"published_docs,omitempty"`
		SteeringNotes         []app.CaseSteeringEntry        `json:"steering_notes,omitempty"`
		ActiveRuns            []app.ActiveRunInfo            `json:"active_runs,omitempty"`
		RecentOutputs         []app.CaseAgentOutputEntry     `json:"recent_outputs,omitempty"`
		PeerWork              []app.PeerWork                 `json:"peer_work,omitempty"`
		Steps                 []app.CaseStep                 `json:"steps,omitempty"`
		SubmittedResults      []app.AssignmentResult         `json:"submitted_results,omitempty"`
		RemovedSteps          []app.CaseStep                 `json:"removed_steps,omitempty"`
		CanArchive            bool                           `json:"can_archive"`
		Archived              bool                           `json:"archived,omitempty"`
		ArchivedAt            string                         `json:"archived_at,omitempty"`
		ProtectedPathsAllowed bool                           `json:"protected_paths_allowed,omitempty"`
		ProtectedPathsPending bool                           `json:"protected_paths_pending,omitempty"`
		Queued                bool                           `json:"queued,omitempty"`
		QueuePosition         int                            `json:"queue_position,omitempty"`
		CanExportRetro        bool                           `json:"can_export_retro,omitempty"`
		CanPublishWiki        bool                           `json:"can_publish_wiki,omitempty"`
	}
	q := r.URL.Query()
	detailID := detailResourceID(r, "cases")
	reportCaseID := strings.TrimSpace(q.Get("report_case"))
	if detailID != "" {
		reportCaseID = detailID
	}
	legacy := detailID == "" && (q.Get("view") == "full" || reportCaseID != "")
	summary := !legacy && detailID == ""
	includeArchived := q.Get("include_archived") == "1" || (legacy && !q.Has("include_archived"))
	dashboardRequested := q.Get("dashboard") == "1"
	preloaded := make([]preloadedCase, 0, len(ids))
	openCaseIDs := make(map[string]bool)
	for _, id := range ids {
		var c *caseflow.Case
		var evs []ledger.Event
		var lErr error
		if (workOnly && z == zone.Secure) || (detailID != "" && id != detailID) {
			c, lErr = s.svc.LoadCase(r.Context(), id)
		} else {
			c, evs, lErr = s.svc.LoadCaseWithEvents(r.Context(), id)
		}
		if lErr != nil || c == nil {
			continue
		}
		if c.Zone == zone.Open {
			openCaseIDs[c.ID] = true
		}
		if c.IsDismissedProposal() {
			continue
		}
		if z == zone.Open && c.Zone != zone.Open {
			continue
		}
		if wsScope != nil && c.WorkspaceID != wsScope.ID {
			continue
		}
		preloaded = append(preloaded, preloadedCase{c: c, evs: evs})
	}

	activeRunsAll := s.svc.ListActiveRunsWithOpenCases(z, openCaseIDs)
	if wsScope != nil {
		private := userDockSessionID(r, wsScope.ID)
		activeRunsAll = slices.DeleteFunc(activeRunsAll, func(run app.ActiveRunInfo) bool {
			return !slices.Contains(wsScope.Seats, run.SeatID) || !workspaceRunVisible(wsScope.ID, private, run.WorkspaceID, run.SessionID, run.SeatID, run.CaseID)
		})
	}
	activeRunsByCase := make(map[string][]app.ActiveRunInfo)
	for _, ar := range activeRunsAll {
		activeRunsByCase[ar.CaseID] = append(activeRunsByCase[ar.CaseID], ar)
	}
	if workOnly {
		s.writeWork(w, r, z, wsScope, preloaded, activeRunsByCase)
		return
	}
	preloadedByID := make(map[string]*caseflow.Case, len(preloaded))
	childrenByParent := make(map[string][]*caseflow.Case)
	for _, pc := range preloaded {
		preloadedByID[pc.c.ID] = pc.c
		if pc.c.ParentCase != "" && pc.c.ParentCase != pc.c.ID {
			childrenByParent[pc.c.ParentCase] = append(childrenByParent[pc.c.ParentCase], pc.c)
		}
	}
	if detailID != "" && preloadedByID[detailID] == nil {
		writeJSONError(w, http.StatusNotFound, "case not found")
		return
	}
	queuedPositions := s.queuedCasePositions()
	dashboardOnly := summary && dashboardRequested
	var zoneIssues map[string]delivery.Issue
	if !dashboardOnly {
		zoneIssues, _ = s.svc.ListIssuesWithOpenCases(r.Context(), z, openCaseIDs)
	}
	issueIndex := indexCaseIssues(zoneIssues)
	origins := s.svc.ConnectorProviderOrigins(z)
	zoneVaults := s.svc.ListVaults(z)
	var zoneConns []app.ConnectorInfo
	if wsScope != nil {
		zoneConns = s.svc.WorkspaceConnectors(*wsScope, z)
	} else {
		zoneConns, _ = s.svc.ListConnectors(z)
	}
	hasVaultByZone := make(map[zone.Zone]bool, len(zoneVaults))
	for _, vc := range zoneVaults {
		hasVaultByZone[vc.Zone] = true
	}
	hasConfluenceForZone := func(srcZone zone.Zone) bool {
		for _, cs := range zoneConns {
			if cs.Provider == "confluence" && zone.CanFlowDirect(srcZone, cs.Zone) {
				return true
			}
		}
		return false
	}
	dependencySummary := s.svc.DependencyListSummary(r.Context())
	dashboardRows := make([]dashboardRow, 0)
	var cases []caseView
	var loadedForMatrix []loadedCaseForMatrix
	var allSteeringNotes []app.CaseSteeringEntry
	var allRecentOutputs []app.CaseAgentOutputEntry
	visibleCaseIDs := make(map[string]bool, len(preloaded))

	for _, pc := range preloaded {
		c := pc.c
		evs := pc.evs
		visibleCaseIDs[c.ID] = true
		if detailID != "" && detailID != c.ID {
			continue
		}
		archMeta := s.svc.GetCaseArchive(c.ID, z, c.Zone)
		if archMeta.Archived && !includeArchived && reportCaseID != c.ID {
			continue
		}
		cCopy := *c
		cCopy.Decisions = make(map[string]caseflow.DecisionItem, len(c.Decisions))
		for decID, decision := range c.Decisions {
			if z == zone.Open {
				if decision.Kind == caseflow.KindDeclassify || decision.Zone == zone.Secure {
					continue
				}
				if len(decision.Options) > 0 {
					filteredOpts := make([]caseflow.DecisionOption, 0, len(decision.Options))
					for _, opt := range decision.Options {
						if targetID, isMerge := strings.CutPrefix(opt.OptionID, "merge_case:"); isMerge {
							if !openCaseIDs[strings.TrimSpace(targetID)] {
								continue
							}
						}
						filteredOpts = append(filteredOpts, opt)
					}
					decision.Options = filteredOpts
				}
			}
			cCopy.Decisions[decID] = decision
		}
		var dashboard *app.CaseDashboard
		if dashboardRequested && cCopy.Zone == z {
			dashboard = app.ProjectCaseDashboard(&cCopy, evs)
		}
		progress := s.svc.CaseProgress(r.Context(), c, evs)
		canRun := progress.State != "blocked" && !c.Aborted && c.State != caseflow.Closed && c.State != caseflow.Verified
		if canRun && queuedPositions[c.ID] > 0 {
			progress = app.CaseProgress{State: "queued", Owner: c.AssignedSeat, Next: "대기열 순서대로 실행"}
		}
		if runs := activeRunsByCase[c.ID]; canRun && len(runs) > 0 {
			progress = app.CaseProgress{State: "running", Owner: runs[0].SeatID, Target: runs[0].RunID}
		}
		remaining, dependencyStatus := dependencySummary(c)
		if remaining > 0 && (c.State == caseflow.Investigating || c.State == caseflow.Coordinating) && (progress.State == "review" || progress.State == "assigned") {
			progress = app.CaseProgress{State: "waiting", Reason: "선행 케이스 완료 및 PR 병합 대기", Owner: c.AssignedSeat}
		}
		progress.Stage, progress.ExecutionState = c.State, progress.State
		ownActiveRuns := activeRunsByCase[c.ID]
		if summary {
			for i := range ownActiveRuns {
				run := &ownActiveRuns[i]
				run.LatestOutput, run.RequestPrompt, run.Question, run.RequestSummary = "", "", "", ""
			}

		}
		if dashboardOnly {
			row := dashboardRow{
				ID: c.ID, Goal: c.Goal, State: c.State, Zone: c.Zone, WorkspaceID: c.WorkspaceID,
				AssignedSeat: c.AssignedSeat, Aborted: c.Aborted, Archived: archMeta.Archived, Queued: queuedPositions[c.ID] > 0,
				Progress: progress, Dashboard: dashboard, VerificationTarget: c.VerificationTarget, ActiveRuns: ownActiveRuns,
			}
			if dashboard != nil {
				row.OutputStatuses = s.dashboardOutputStatuses(c, z, evs, ownActiveRuns)
			}
			dashboardRows = append(dashboardRows, row)
			continue
		}
		linked := issueIndex.forCase(&cCopy)
		caseLinks := s.svc.ResolveCaseExternalLinks(&cCopy, linked, origins, z)
		if summary || (archMeta.Archived && reportCaseID != c.ID) {
			isClosedCase := cCopy.State == caseflow.Verified || cCopy.State == caseflow.Closed
			if summary {
				cCopy.Details = ""
				cCopy.HandoffResult = nil
				for id, d := range cCopy.Decisions {
					if d.Resolved {
						delete(cCopy.Decisions, id)
						continue
					}
					d.TriedAndEvidence, d.Options, d.CandidateTargets = nil, nil, nil
					cCopy.Decisions[id] = d
				}
			}
			cases = append(cases, caseView{DependencyStatus: dependencyStatus, DependencyWaiting: remaining > 0, DependencyRemaining: remaining,
				Case:                  &cCopy,
				MaxRetries:            2,
				Forecast:              forecast.Compute(&cCopy, nil, nil, nil, nil, 1),
				ExternalLinks:         caseLinks,
				Progress:              progress,
				Dashboard:             dashboard,
				ActiveRuns:            ownActiveRuns,
				CanArchive:            app.CanArchiveCase(c, len(ownActiveRuns) > 0),
				Archived:              archMeta.Archived,
				ArchivedAt:            archMeta.ArchivedAt,
				ProtectedPathsAllowed: c.ProtectedPathsAllowed(),
				ProtectedPathsPending: c.HasPendingProtectedPathsRequest(),
				Queued:                queuedPositions[c.ID] > 0,
				QueuePosition:         queuedPositions[c.ID],
				CanExportRetro:        z == zone.Secure && isClosedCase && hasVaultByZone[cCopy.Zone],
				CanPublishWiki:        z == zone.Secure && isClosedCase && hasConfluenceForZone(cCopy.Zone),
			})
			continue
		}
		var gateTasks []taskGateSummary
		byTask := make(map[string]taskGateSummary)
		var rawPact *pact.Pact
		var latestPactID string
		ratifiedDigests := make(map[string]string)
		{
			var taskOrder []string
			for _, ev := range evs {
				switch ev.Type {
				case ledger.PactDrafted, ledger.PactRevised:
					pid, p := pactFromLedgerEvent(ev)
					if pid != "" {
						latestPactID = pid
					}
					if p != nil {
						rawPact = p
					}
				case ledger.PactRatified:
					var rp struct {
						PactID     string `json:"pact_id"`
						PactSHA256 string `json:"pact_sha256"`
					}
					if json.Unmarshal(ev.Data, &rp) == nil && rp.PactID != "" && rp.PactSHA256 != "" {
						ratifiedDigests[rp.PactID] = rp.PactSHA256
					}
				case ledger.GateEvaluated:
					var gp struct {
						Scope             string `json:"scope"`
						TaskID            string `json:"task_id"`
						Passed            bool   `json:"passed"`
						ProducerDelegate  string `json:"producer_delegate"`
						VerifierDelegate  string `json:"verifier_delegate"`
						SameModelVerified bool   `json:"same_model_verified"`
					}
					if json.Unmarshal(ev.Data, &gp) == nil && gp.Scope == "task" && gp.TaskID != "" {
						if _, seen := byTask[gp.TaskID]; !seen {
							taskOrder = append(taskOrder, gp.TaskID)
						}
						byTask[gp.TaskID] = taskGateSummary{
							TaskID:            gp.TaskID,
							Passed:            gp.Passed,
							ProducerDelegate:  gp.ProducerDelegate,
							VerifierDelegate:  gp.VerifierDelegate,
							SameModelVerified: gp.SameModelVerified,
						}
					}
				}
			}
			for _, tid := range taskOrder {
				gateTasks = append(gateTasks, byTask[tid])
			}
		}

		latestPact := projectPactForZone(rawPact, z)
		var visibleTasks []pact.Task
		visibleTaskSet := make(map[string]bool)
		var dagNodes []caseDAGNode
		if latestPact != nil {
			visibleIDs := make(map[string]bool)
			nodeStatus := make(map[string]string)
			for _, dn := range latestPact.Decisions {
				nid := "decision:" + dn.DecisionID
				visibleIDs[nid] = true
				st := "blocked"
				if dec, exists := cCopy.Decisions[dn.DecisionID]; exists && dec.Resolved {
					if dec.SelectedOption == dn.RequiredOption {
						st = "passed"
					} else {
						st = "failed"
					}
				}
				nodeStatus[nid] = st
				dagNodes = append(dagNodes, caseDAGNode{
					ID:     nid,
					Kind:   "decision",
					Label:  dn.DecisionID,
					Sub:    string(dn.Kind),
					Zone:   dn.ZoneVisibility,
					Status: st,
				})
			}
			for _, t := range latestPact.Tasks {
				visibleTasks = append(visibleTasks, t)
				visibleIDs[t.TaskID] = true
				visibleTaskSet[t.TaskID] = true
			}
			passedCount := 0
			caseCompletedClean := cCopy.State == caseflow.Verified ||
				(cCopy.State == caseflow.Closed && !cCopy.Aborted && cCopy.GatesTotal > 0 && cCopy.GatesPassed >= cCopy.GatesTotal)
			for _, t := range visibleTasks {
				var deps []string
				decBlocked := false
				upstreamIncomplete := false
				for _, rawDep := range t.DependsOn {
					norm := rawDep
					if !strings.HasPrefix(norm, "decision:") {
						norm = strings.TrimPrefix(norm, "task:")
					}
					if !visibleIDs[norm] {
						continue
					}
					deps = append(deps, norm)
					if strings.HasPrefix(norm, "decision:") {
						if nodeStatus[norm] != "passed" {
							decBlocked = true
						}
					} else if nodeStatus[norm] != "passed" {
						upstreamIncomplete = true
					}
				}
				st := "pending"
				if gt, evaluated := byTask[t.TaskID]; evaluated {
					if gt.Passed {
						st = "passed"
						passedCount++
					} else {
						st = "failed"
					}
				} else if caseCompletedClean {
					st = "passed"
					passedCount++
				} else if cCopy.Aborted || cCopy.State == caseflow.Closed {
					st = "cancelled"
				} else if decBlocked {
					st = "blocked"
				} else if !upstreamIncomplete && (cCopy.State == caseflow.CellRunning || cCopy.State == caseflow.GateChecking) {
					st = "running"
				}
				nodeStatus[t.TaskID] = st
				dagNodes = append(dagNodes, caseDAGNode{
					ID:        t.TaskID,
					Kind:      "task",
					Label:     t.TaskID,
					Sub:       t.Seat + " / " + t.Delegate,
					Zone:      t.Zone,
					Status:    st,
					DependsOn: deps,
				})
			}
			if cCopy.GatesTotal == 0 && len(visibleTasks) > 0 {
				cCopy.GatesTotal = len(visibleTasks)
				cCopy.GatesPassed = passedCount
			}
		}
		if z == zone.Open {
			openTasks := openVisibleTaskIDs(rawPact) // same rule as the /api/stream filter
			var openGates []taskGateSummary
			for _, gt := range gateTasks {
				if openTasks[gt.TaskID] {
					openGates = append(openGates, gt)
				}
			}
			gateTasks = openGates
		}

		var projectedPact *pact.Pact
		if len(visibleTasks) > 0 {
			projectedPact = &pact.Pact{Tasks: visibleTasks}
		}
		fv := forecast.Compute(&cCopy, projectedPact, nil, nil, nil, 1)
		docRefs, _ := s.svc.CaseDocReferencesFromLoaded(r.Context(), &cCopy, evs, z, true)
		pubDocs, _ := s.svc.CasePublishedDocsFromLoaded(&cCopy, evs, z)

		for _, pd := range pubDocs {
			if pd.URL != "" {
				caseLinks = append(caseLinks, delivery.ExternalLink{
					Provider: pd.Provider,
					Kind:     "doc",
					Ref:      fmt.Sprintf("%s:report:%s:%s", pd.Provider, cCopy.ID, pd.DocID),
					Label:    fmt.Sprintf("Confluence 보고서 #%s", pd.DocID),
					URL:      pd.URL,
				})
			}
		}
		isClosedCase := cCopy.State == caseflow.Verified || cCopy.State == caseflow.Closed
		canRetro := z == zone.Secure && isClosedCase && hasVaultByZone[cCopy.Zone]
		canWiki := z == zone.Secure && isClosedCase && hasConfluenceForZone(cCopy.Zone)
		var pactRatified, canRatifyPact bool
		var ratifyDecID string
		if z == zone.Secure && rawPact != nil && !isClosedCase {
			rawDigest, dErr := pact.ComputeSHA256(*rawPact)
			if dErr == nil && rawDigest != "" {
				if ratifiedDigests[rawPact.PactID] == rawDigest {
					pactRatified = true
				} else {
					canRatifyPact, ratifyDecID = app.ResolvePactRatifyEligibility(&cCopy, *rawPact, rawDigest)
				}
			}
		}
		var steeringNotes []app.CaseSteeringEntry
		if z == zone.Secure {
			steeringNotes = s.svc.CaseSteeringForLoaded(&cCopy, z)
		}
		peerWork := app.CasePeerWork(pc.evs)
		var childCaseIDs []string
		var childCases []*caseflow.Case
		seenChild := make(map[string]bool)
		addChild := func(childID string) {
			if childID == "" || childID == cCopy.ID || seenChild[childID] {
				return
			}
			seenChild[childID] = true
			childCaseIDs = append(childCaseIDs, childID)
			if ch, ok := preloadedByID[childID]; ok {
				childCases = append(childCases, ch)
			}
		}
		for _, ch := range childrenByParent[cCopy.ID] {
			addChild(ch.ID)
		}
		for _, pw := range peerWork {
			addChild(pw.ChildCase)
		}
		caseActiveRuns := app.MergeCaseActiveRuns(cCopy.ID, childCaseIDs, activeRunsByCase)
		ownRecentOutputs := s.svc.CaseAgentOutputsForLoaded(&cCopy, z, ownActiveRuns)
		recentOutputs := s.svc.CaseAgentOutputsWithPeers(&cCopy, childCases, z, caseActiveRuns)
		if z == zone.Open && rawPact != nil {
			openTasks := openVisibleTaskIDs(rawPact)
			filterOpen := func(in []app.CaseAgentOutputEntry) []app.CaseAgentOutputEntry {
				if len(in) == 0 {
					return in
				}
				var out []app.CaseAgentOutputEntry
				for _, ro := range in {
					if ro.Zone == zone.Open && (ro.TaskID == "" || openTasks[ro.TaskID] || ro.Mode == "peer") {
						out = append(out, ro)
					}
				}
				return out
			}
			ownRecentOutputs = filterOpen(ownRecentOutputs)
			recentOutputs = filterOpen(recentOutputs)
		}
		maxRetries := 2
		for _, vt := range visibleTasks {
			if vt.Budget.MaxRetries > maxRetries {
				maxRetries = vt.Budget.MaxRetries
			}
		}
		allSteeringNotes = append(allSteeringNotes, steeringNotes...)
		allRecentOutputs = append(allRecentOutputs, ownRecentOutputs...)
		var submissions []app.AssignmentResult
		if reportCaseID == cCopy.ID {
			submissions = app.AssignmentResults(pc.evs)
			for i := range recentOutputs {
				recentOutputs[i].Report = s.svc.LoadOutputReport(recentOutputs[i], z)
			}
		}
		steps, removedSteps := s.svc.CaseStepPlan(c.ID, z, c.Zone)
		cases = append(cases, caseView{DependencyStatus: dependencyStatus, DependencyWaiting: remaining > 0, DependencyRemaining: remaining,
			DispatchHistory:       app.DispatchHistory(evs),
			Progress:              progress,
			Case:                  &cCopy,
			PactID:                latestPactID,
			PactRatified:          pactRatified,
			CanRatifyPact:         canRatifyPact,
			RatifyDecisionID:      ratifyDecID,
			MaxRetries:            maxRetries,
			Forecast:              fv,
			GateTasks:             gateTasks,
			DAGNodes:              dagNodes,
			ExternalLinks:         caseLinks,
			DocRefs:               docRefs,
			PublishedDocs:         pubDocs,
			SteeringNotes:         steeringNotes,
			ActiveRuns:            caseActiveRuns,
			Dashboard:             dashboard,
			RecentOutputs:         recentOutputs,
			Steps:                 steps,
			RemovedSteps:          removedSteps,
			SubmittedResults:      submissions,
			PeerWork:              peerWork,
			CanArchive:            app.CanArchiveCase(c, len(caseActiveRuns) > 0),
			Archived:              archMeta.Archived,
			ArchivedAt:            archMeta.ArchivedAt,
			ProtectedPathsAllowed: c.ProtectedPathsAllowed(),
			ProtectedPathsPending: c.HasPendingProtectedPathsRequest(),
			Queued:                queuedPositions[c.ID] > 0,
			QueuePosition:         queuedPositions[c.ID],
			CanExportRetro:        canRetro,
			CanPublishWiki:        canWiki,
		})
		if legacy && !archMeta.Archived && !progress.History {
			byTaskGate := make(map[string]matrixGateStatus, len(gateTasks))
			for _, gt := range gateTasks {
				byTaskGate[gt.TaskID] = matrixGateStatus{Passed: gt.Passed, Verifier: gt.VerifierDelegate}
			}
			loadedForMatrix = append(loadedForMatrix, loadedCaseForMatrix{
				Case:    &cCopy,
				RawPact: rawPact,
				ByGate:  byTaskGate,
			})
		}
	}
	var matrix squadMatrixView
	if legacy {
		fleetForMatrix, _ := s.svc.ListDelegateStatusesWithOpenCases(r.Context(), z, openCaseIDs)
		matrix = s.buildSquadMatrixFromLoadedWithFleet(r.Context(), z, loadedForMatrix, fleetForMatrix, activeRunsAll, wsScope)
	}
	vaultNames := make([]map[string]any, 0, len(zoneVaults))
	for _, vc := range zoneVaults {
		vaultNames = append(vaultNames, map[string]any{"name": vc.Name, "zone": vc.Zone})
	}
	var seatList []map[string]any
	var workspaceSeatIDs []string
	var seatsMapForSessions map[string]archetype.Seat
	if z == zone.Secure || wsScope != nil {
		if seatsMap, sErr := s.svc.ListSeats(r.Context(), z); sErr == nil {
			if wsScope != nil {
				filtered := make(map[string]archetype.Seat, len(wsScope.Seats))
				for _, sid := range wsScope.Seats {
					if st, ok := seatsMap[sid]; ok && st.Zone == z {
						filtered[sid] = st
						workspaceSeatIDs = append(workspaceSeatIDs, sid)
					}
				}
				seatsMap = filtered
			}
			seatsMapForSessions = seatsMap
			if reportCaseID != "" && z == zone.Secure {
				for i := range cases {
					if cases[i].ID == reportCaseID && cases[i].Zone == z {
						cases[i].RunnerOptions = s.svc.CaseRunnerOptions(r.Context(), cases[i].Case, seatsMap)
						break
					}
				}
			}
			sids := make([]string, 0, len(seatsMap))
			for sid := range seatsMap {
				sids = append(sids, sid)
			}
			slices.Sort(sids)
			for _, sid := range sids {
				st := seatsMap[sid]
				seatList = append(seatList, map[string]any{
					"seat_id":            st.SeatID,
					"display_name":       st.DisplayName,
					"archetype_id":       st.ArchetypeID,
					"delegate":           st.Delegate,
					"zone":               st.Zone,
					"allowed_namespaces": st.AllowedNamespaces,
				})
			}
		}
	}
	if dashboardOnly {
		writeETagJSON(w, r, map[string]any{"zone": z, "cases": dashboardRows, "seats": seatList})
		return
	}
	type caseIssueView struct {
		delivery.Issue
		Tainted       bool                    `json:"tainted"`
		ExternalLinks []delivery.ExternalLink `json:"external_links,omitempty"`
	}
	feedbacks, _ := s.svc.ListFeedback(r.Context(), z)
	fbByID := make(map[string]delivery.Feedback, len(feedbacks))
	for _, fb := range feedbacks {
		fbByID[fb.FeedbackID] = fb
	}
	var openRelIDs map[string]bool
	if z == zone.Open {
		if rels, rErr := s.svc.ListReleases(r.Context(), z); rErr == nil {
			openRelIDs = make(map[string]bool, len(rels))
			for rid := range rels {
				openRelIDs[rid] = true
			}
		}
	}
	issIDs := make([]string, 0, len(zoneIssues))
	for iid := range zoneIssues {
		issIDs = append(issIDs, iid)
	}
	slices.Sort(issIDs)
	issList := make([]caseIssueView, 0, len(issIDs))
	for _, iid := range issIDs {
		rawIss := zoneIssues[iid]
		if detailID != "" && rawIss.ActiveCaseID != detailID {
			if _, ok := issueIndex.byCase[detailID][iid]; !ok {
				continue
			}
		}
		if summary {
			rawIss.Body, rawIss.Comments = "", nil
		}
		if wsScope != nil && !s.svc.IssueBelongsToWorkspace(rawIss, *wsScope) && !visibleCaseIDs[rawIss.ActiveCaseID] {
			continue
		}
		iss, ok := delivery.ProjectIssueForZone(rawIss, z, visibleCaseIDs, openRelIDs, nil)
		if !ok {
			continue
		}
		if issArch := s.svc.GetIssueArchive(iss.IssueID, z, iss.Zone); issArch.Archived {
			iss.Archived = true
			iss.ArchivedAt = issArch.ArchivedAt
		}
		issList = append(issList, caseIssueView{
			Issue:         iss,
			Tainted:       iss.IsTainted(fbByID),
			ExternalLinks: delivery.ResolveExternalLinks(iss.ExternalRef, iss.ExternalURL, iss.ExternalPRRefs, iss.ExternalPRURLs, origins),
		})
	}
	var seatSessions map[string][]string
	var seatSessionMeta map[string][]app.SeatSessionSummary
	var preferred map[string]string
	if legacy && wsScope == nil {
		seatSessions, seatSessionMeta = s.svc.BuildSeatSessionsAndMeta(r.Context(), z, seatsMapForSessions, nil, activeRunsAll, allSteeringNotes, allRecentOutputs)
		preferred = s.svc.PreferredSessions(z, seatSessionMeta)
	} else if legacy && wsScope != nil {
		seatSessions = make(map[string][]string)
		preferred = make(map[string]string)
		for seat := range seatsMapForSessions {
			primary := workspace.SeatSessionID(wsScope.ID, seat)
			preferred[seat] = primary
			seatSessions[seat] = []string{primary}
		}
		for _, pc := range preloaded {
			seat, session := pc.c.AssignedSeat, pc.c.AssignedSession
			if primary := preferred[seat]; primary != "" && strings.HasPrefix(session, primary+"-") && !slices.Contains(seatSessions[seat], session) {
				seatSessions[seat] = append(seatSessions[seat], session)
			}
		}
	} else if wsScope != nil {
		preferred = make(map[string]string, len(seatsMapForSessions))
		for id := range seatsMapForSessions {
			preferred[id] = workspace.SeatSessionID(wsScope.ID, id)
		}
	} else {
		// Only resident workers are known without a transcript scan.
		visible := make(map[string][]app.SeatSessionSummary, len(seatsMapForSessions))
		for id := range seatsMapForSessions {
			visible[id] = nil
		}
		preferred = s.svc.PreferredSessions(z, visible)
		for id, session := range preferred {
			if strings.HasPrefix(session, "dock-u-") {
				preferred[id] = "default"
			}
		}
	}
	syncingAll := s.svc.SyncingConnectors(z)
	var syncingScoped []string
	if len(syncingAll) > 0 {
		if wsScope != nil {
			allowed := make(map[string]bool, len(zoneConns))
			for _, c := range zoneConns {
				allowed[c.Name] = true
			}
			for _, name := range syncingAll {
				if allowed[name] {
					syncingScoped = append(syncingScoped, name)
				}
			}
		} else {
			syncingScoped = syncingAll
		}
	}
	if syncingScoped == nil {
		syncingScoped = []string{}
	}
	activeReleases := make([]map[string]any, 0)
	if z == zone.Secure {
		if rels, rErr := s.svc.ListReleases(r.Context(), zone.Secure); rErr == nil {
			relIDs := make([]string, 0, len(rels))
			for rid := range rels {
				relIDs = append(relIDs, rid)
			}
			slices.Sort(relIDs)
			for _, rid := range relIDs {
				rel := rels[rid]
				if !rel.State.CanUpdateMilestones() {
					continue
				}
				if s.svc.GetReleaseArchive(rel.ReleaseID, z, rel.Zone).Archived {
					continue
				}
				if wsScope != nil && rel.WorkspaceID != "" && rel.WorkspaceID != wsScope.ID {
					continue
				}
				activeReleases = append(activeReleases, map[string]any{
					"release_id":   rel.ReleaseID,
					"version":      rel.Version,
					"title":        rel.Title,
					"state":        rel.State,
					"workspace_id": rel.WorkspaceID,
				})
			}
		}
	}
	resp := map[string]any{
		"zone":                      z,
		"deployment_tier":           s.svc.DeploymentTier(),
		"investigate_enabled":       z == zone.Secure && s.svc.HasInvestigationEngine(),
		"execution_enabled":         z == zone.Secure && s.svc.HasExecutionEngine(),
		"cases":                     cases,
		"issues":                    issList,
		"active_releases":           activeReleases,
		"squad_matrix":              matrix,
		"seats":                     seatList,
		"seat_sessions":             seatSessions,
		"seat_session_meta":         seatSessionMeta,
		"preferred_sessions":        preferred,
		"seat_runtime_states":       s.seatRuntimeStatesForRequest(r, z, seatsMapForSessions, activeRunsAll),
		"repo_default_branches":     s.svc.RepoDefaultBranches(z),
		"vaults":                    vaultNames,
		"connectors":                zoneConns,
		"issues_syncing":            len(syncingScoped) > 0,
		"issues_syncing_connectors": syncingScoped,
	}
	if wsScope != nil {
		if workspaceSeatIDs == nil {
			workspaceSeatIDs = []string{}
		}
		resp["workspace_seats"] = workspaceSeatIDs
		resp["workspace_projects"] = workspaceProjectList(*wsScope, z)
		resp["can_create_workspace_case"] = wsRole != "viewer"
		resp["can_sync_workspace_issues"] = zone.NormalizeCallerRole(wsRole).CanOperate() && len(zoneConns) > 0 && !s.svc.DeploymentTier().ForbidsExternalConnectors()
	} else if z == zone.Secure && s.authenticate(r) == privSecureManager {
		allWS := s.svc.Workspaces()
		wsOptions := make([]map[string]any, 0, len(allWS))
		for _, ws := range allWS {
			wsOptions = append(wsOptions, map[string]any{
				"workspace_id": ws.ID,
				"name":         ws.Name,
				"seats":        ws.Seats,
			})
		}
		resp["workspaces"] = wsOptions
		resp["can_assign_case_workspace"] = len(wsOptions) > 0
	}
	if !legacy {
		delete(resp, "squad_matrix")
		delete(resp, "seat_session_meta")
		delete(resp, "seat_sessions")
	}
	// Summary rows omit options and evidence. Bind only complete, unchanged
	// decisions to the exact queue projection used by resolve.
	if z == zone.Secure && !summary {
		var snapshot string
		var queue map[[2]string]caseflow.DecisionItem
		for i := range cases {
			row := &cases[i]
			for id, d := range row.Decisions {
				if d.Resolved {
					continue
				}
				if queue == nil {
					cards, err := s.reviewInbox(r.Context())
					if err != nil {
						writeJSONError(w, http.StatusInternalServerError, err.Error())
						return
					}
					snapshot = webInboxSnapshot(cards)
					queue = make(map[[2]string]caseflow.DecisionItem, len(cards))
					for _, card := range cards {
						queue[[2]string{card.CaseID, card.DecisionID}] = card
					}
				}
				if card, ok := queue[[2]string{row.ID, id}]; ok && reflect.DeepEqual(card, d) {
					if row.DecisionSnapshots == nil {
						row.DecisionSnapshots = make(map[string]string)
					}
					row.DecisionSnapshots[id] = snapshot
				}
			}
		}
	}
	writeETagJSON(w, r, resp)
}

func (s *Server) handleAssignCaseWorkspace(w http.ResponseWriter, r *http.Request) {
	if s.authenticate(r) != privSecureManager {
		writeJSONError(w, http.StatusForbidden, "workspace assignment requires node manager session")
		return
	}
	if strings.TrimSpace(r.Header.Get("X-Nerv-Workspace")) != "" {
		writeJSONError(w, http.StatusForbidden, "workspace assignment requires node-wide manager context")
		return
	}
	caseID := strings.TrimSpace(r.PathValue("caseID"))
	if caseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing caseID")
		return
	}
	var req struct {
		WorkspaceID string `json:"workspace_id"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	wsID := strings.TrimSpace(req.WorkspaceID)
	if wsID == "" {
		writeJSONError(w, http.StatusBadRequest, "workspace_id is required")
		return
	}
	c, err := s.svc.AssignCaseWorkspace(r.Context(), caseID, wsID)
	if err != nil {
		if strings.Contains(err.Error(), "not found") {
			writeJSONError(w, http.StatusNotFound, err.Error())
			return
		}
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	if c.Zone == zone.Open {
		s.broadcastSSE(zone.Open)
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"case":         c,
		"workspace_id": c.WorkspaceID,
	})
}

func (s *Server) handleUpdateCaseReleaseOptions(w http.ResponseWriter, r *http.Request) {
	caseID := strings.TrimSpace(r.PathValue("caseID"))
	if caseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing caseID")
		return
	}
	wsID := strings.TrimSpace(r.Header.Get("X-Nerv-Workspace"))
	if wsID != "" {
		if _, ok := s.authorizeZoneParam(w, r); !ok {
			return
		}
		if cur, err := s.svc.LoadCase(r.Context(), caseID); err != nil {
			writeJSONError(w, http.StatusNotFound, err.Error())
			return
		} else if cur.WorkspaceID != wsID {
			writeJSONError(w, http.StatusNotFound, "case not found")
			return
		}
	} else if s.authenticate(r) != privSecureManager {
		writeJSONError(w, http.StatusForbidden, "updating case release options requires manager session")
		return
	}
	var req struct {
		TargetReleaseID   string `json:"target_release_id"`
		AutoMergeOnVerify bool   `json:"auto_merge_on_verify"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	c, err := s.svc.UpdateCaseReleaseOptions(r.Context(), caseID, req.TargetReleaseID, req.AutoMergeOnVerify)
	if err != nil {
		if strings.Contains(err.Error(), "not found") {
			writeJSONError(w, http.StatusNotFound, err.Error())
			return
		}
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	if c.Zone == zone.Open {
		s.broadcastSSE(zone.Open)
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"case":                 c,
		"target_release_id":    c.TargetReleaseID,
		"auto_merge_on_verify": c.AutoMergeOnVerify,
	})
}

func (s *Server) handleAttachCaseDoc(w http.ResponseWriter, r *http.Request) {
	caseID := strings.TrimSpace(r.PathValue("caseID"))
	if caseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing caseID")
		return
	}
	if !s.allowCaseWork(w, r, caseID) {
		return
	}
	var req struct {
		Provider   string `json:"provider"`
		DecisionID string `json:"decision_id,omitempty"`
		Vault      string `json:"vault,omitempty"`
		File       string `json:"file,omitempty"`
		Connector  string `json:"connector,omitempty"`
		Page       string `json:"page,omitempty"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	var ref delivery.DocReference
	var err error
	switch strings.ToLower(strings.TrimSpace(req.Provider)) {
	case "", "obsidian", "markdown":
		ref, err = s.svc.AttachVaultDoc(r.Context(), caseID, req.DecisionID, req.Vault, req.File)
	case "confluence":
		ref, err = s.svc.AttachConfluenceDoc(r.Context(), caseID, req.DecisionID, req.Connector, req.Page)
	default:
		writeJSONError(w, http.StatusBadRequest, "unsupported provider (want obsidian or confluence)")
		return
	}
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	s.broadcastSSE(zone.Open)
	writeNoStoreJSON(w, http.StatusOK, map[string]any{"doc_ref": ref})
}

func (s *Server) handleExportCaseRetro(w http.ResponseWriter, r *http.Request) {
	caseID := strings.TrimSpace(r.PathValue("caseID"))
	if caseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing caseID")
		return
	}
	if !s.allowCaseWork(w, r, caseID) {
		return
	}
	var req struct {
		Provider  string `json:"provider,omitempty"` // "obsidian" (default) | "confluence"
		Vault     string `json:"vault,omitempty"`
		Connector string `json:"connector,omitempty"`
	}
	if err := decodeOptionalJSONBody(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	prov := strings.ToLower(strings.TrimSpace(req.Provider))
	var receipt delivery.RetroExportReceipt
	var err error
	switch prov {
	case "", "obsidian", "markdown":
		receipt, err = s.svc.ExportCaseRetrospective(r.Context(), caseID, req.Vault)
	case "confluence":
		receipt, err = s.svc.PublishCaseReportToConfluence(r.Context(), caseID, req.Connector)
	default:
		writeJSONError(w, http.StatusBadRequest, "unsupported provider (want obsidian or confluence)")
		return
	}
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	receipt.AbsPath = ""
	s.broadcastSSE(zone.Secure)
	s.broadcastSSE(zone.Open)
	writeNoStoreJSON(w, http.StatusOK, map[string]any{"retro": receipt})
}

const caseIdempotencyTTL = 10 * time.Minute

func (s *Server) lookupCaseIdempotency(scopeKey string) string {
	s.caseIdemMu.Lock()
	defer s.caseIdemMu.Unlock()
	if s.caseIdem == nil {
		return ""
	}
	now := time.Now()
	ent, ok := s.caseIdem[scopeKey]
	if !ok {
		return ""
	}
	if now.After(ent.expiresAt) {
		delete(s.caseIdem, scopeKey)
		return ""
	}
	return ent.caseID
}

func (s *Server) rememberCaseIdempotency(scopeKey, caseID string) {
	if scopeKey == "" || caseID == "" {
		return
	}
	s.caseIdemMu.Lock()
	defer s.caseIdemMu.Unlock()
	if s.caseIdem == nil {
		s.caseIdem = make(map[string]caseIdemEntry)
	}
	now := time.Now()
	if len(s.caseIdem) >= 512 {
		for k, v := range s.caseIdem {
			if now.After(v.expiresAt) {
				delete(s.caseIdem, k)
			}
		}
	}
	s.caseIdem[scopeKey] = caseIdemEntry{caseID: caseID, expiresAt: now.Add(caseIdempotencyTTL)}
}

func (s *Server) handleCreateCase(w http.ResponseWriter, r *http.Request) {
	var req struct {
		WorkspaceID       string    `json:"workspace_id,omitempty"`
		ProjectID         string    `json:"project_id,omitempty"`
		CaseID            string    `json:"case_id"`
		IdempotencyKey    string    `json:"idempotency_key,omitempty"`
		Goal              string    `json:"goal"`
		Details           string    `json:"details,omitempty"`
		AssignedSeat      string    `json:"assigned_seat,omitempty"`
		SessionID         string    `json:"session_id,omitempty"`
		AssignedSession   string    `json:"assigned_session,omitempty"`
		Zone              zone.Zone `json:"zone"`
		ExternalRef       string    `json:"external_ref,omitempty"`
		TargetReleaseID   string    `json:"target_release_id,omitempty"`
		AutoMergeOnVerify bool      `json:"auto_merge_on_verify,omitempty"`
		MaxMinutes        int       `json:"max_minutes,omitempty"`
		MaxCostUSD        float64   `json:"max_cost_usd,omitempty"`
		AutoInvestigate   bool      `json:"auto_investigate,omitempty"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Goal) == "" && strings.TrimSpace(req.Details) == "" {
		writeJSONError(w, http.StatusBadRequest, "goal or details is required")
		return
	}
	wsID := strings.TrimSpace(r.Header.Get("X-Nerv-Workspace"))
	z := req.Zone
	if wsID != "" {
		authZ, ok := s.authorizeZoneParam(w, r)
		if !ok {
			return
		}
		z = authZ
		req.WorkspaceID = wsID
		if seat := strings.TrimSpace(req.AssignedSeat); seat != "" {
			if ws, ok := s.svc.Workspace(wsID); !ok || !slices.Contains(ws.Seats, seat) {
				writeJSONError(w, http.StatusForbidden, "agent outside workspace")
				return
			}
		}
	}
	if z == "" {
		z = zone.Secure
	}
	idemKey := strings.TrimSpace(req.IdempotencyKey)
	idemScopeKey := ""
	if idemKey != "" {
		idemScopeKey = string(z) + "\x00" + wsID + "\x00" + idemKey
		if existingID := s.lookupCaseIdempotency(idemScopeKey); existingID != "" {
			if existing, err := s.svc.LoadCase(r.Context(), existingID); err == nil && existing != nil {
				writeNoStoreJSON(w, http.StatusOK, existing)
				return
			}
		}
	}
	maxMin := req.MaxMinutes
	if maxMin <= 0 {
		maxMin = 45
	}
	maxCost := req.MaxCostUSD
	if maxCost <= 0 {
		maxCost = 2.0
	}
	reqSess := strings.TrimSpace(req.SessionID)
	if reqSess == "" {
		reqSess = strings.TrimSpace(req.AssignedSession)
	}
	if wsID != "" {
		reqSess = workspaceCaseSession(wsID, req.AssignedSeat, reqSess)
	}
	if req.ProjectID != "" {
		s.settingsMu.Lock()
	}
	c, err := s.svc.OpenCaseWithOptions(r.Context(), app.OpenCaseOptions{
		WorkspaceID:       req.WorkspaceID,
		ProjectID:         strings.TrimSpace(req.ProjectID),
		ID:                strings.TrimSpace(req.CaseID),
		AutoGenerateID:    strings.TrimSpace(req.CaseID) == "",
		Goal:              strings.TrimSpace(req.Goal),
		Details:           req.Details,
		AssignedSeat:      strings.TrimSpace(req.AssignedSeat),
		AssignedSession:   reqSess,
		TargetReleaseID:   strings.TrimSpace(req.TargetReleaseID),
		AutoMergeOnVerify: req.AutoMergeOnVerify,
		ExternalRef:       strings.TrimSpace(req.ExternalRef),
		Zone:              z,
		MaxMinutes:        maxMin,
		MaxCostUSD:        maxCost,
	})
	if req.ProjectID != "" {
		s.settingsMu.Unlock()
	}
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, app.ErrTierForbidsOpenZone) {
			status = http.StatusForbidden
		}
		writeJSONError(w, status, err.Error())
		return
	}
	if idemScopeKey != "" {
		s.rememberCaseIdempotency(idemScopeKey, c.ID)
	}
	if req.AutoInvestigate {
		s.startAutoInvestigationIfIdle(c.ID)
	}
	s.broadcastSSE(zone.Secure)
	if c.Zone == zone.Open {
		s.broadcastSSE(zone.Open)
	}
	writeNoStoreJSON(w, http.StatusCreated, c)
}
