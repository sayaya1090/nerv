package web

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/forecast"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func (s *Server) handleCases(w http.ResponseWriter, r *http.Request) {
	s.serveCases(w, r, nil, "")
}

func (s *Server) serveCases(w http.ResponseWriter, r *http.Request, wsScope *workspace.Workspace, wsRole string) {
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
		*caseflow.Case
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
	type preloadedCase struct {
		c   *caseflow.Case
		evs []ledger.Event
	}
	preloaded := make([]preloadedCase, 0, len(ids))
	openCaseIDs := make(map[string]bool)
	for _, id := range ids {
		c, evs, lErr := s.svc.LoadCaseWithEvents(r.Context(), id)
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
	preloadedByID := make(map[string]*caseflow.Case, len(preloaded))
	childrenByParent := make(map[string][]*caseflow.Case)
	for _, pc := range preloaded {
		preloadedByID[pc.c.ID] = pc.c
		if pc.c.ParentCase != "" && pc.c.ParentCase != pc.c.ID {
			childrenByParent[pc.c.ParentCase] = append(childrenByParent[pc.c.ParentCase], pc.c)
		}
	}
	queuedPositions := s.queuedCasePositions()
	zoneIssues, _ := s.svc.ListIssuesWithOpenCases(r.Context(), z, openCaseIDs)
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
	var cases []any
	var loadedForMatrix []loadedCaseForMatrix
	var allSteeringNotes []app.CaseSteeringEntry
	var allRecentOutputs []app.CaseAgentOutputEntry
	visibleCaseIDs := make(map[string]bool, len(preloaded))
	for _, pc := range preloaded {
		c := pc.c
		evs := pc.evs
		visibleCaseIDs[c.ID] = true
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
		caseLinks := s.svc.ResolveCaseExternalLinks(&cCopy, zoneIssues, origins, z)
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
		ownActiveRuns := activeRunsByCase[cCopy.ID]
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
		if r.URL.Query().Get("report_case") == cCopy.ID {
			submissions = app.AssignmentResults(pc.evs)
			for i := range recentOutputs {
				recentOutputs[i].Report = s.svc.LoadOutputReport(recentOutputs[i], z)
			}
		}
		steps, removedSteps := s.svc.CaseStepPlan(c.ID, z, c.Zone)
		archMeta := s.svc.GetCaseArchive(c.ID, z, c.Zone)
		cases = append(cases, caseView{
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
		if !archMeta.Archived {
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
	fleetForMatrix, _ := s.svc.ListDelegateStatusesWithOpenCases(r.Context(), z, openCaseIDs)
	matrix := s.buildSquadMatrixFromLoadedWithFleet(r.Context(), z, loadedForMatrix, fleetForMatrix, activeRunsAll, wsScope)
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
			sids := make([]string, 0, len(seatsMap))
			for sid := range seatsMap {
				sids = append(sids, sid)
			}
			slices.Sort(sids)
			for _, sid := range sids {
				st := seatsMap[sid]
				seatList = append(seatList, map[string]any{
					"seat_id":            st.SeatID,
					"archetype_id":       st.ArchetypeID,
					"delegate":           st.Delegate,
					"zone":               st.Zone,
					"allowed_namespaces": st.AllowedNamespaces,
				})
			}
		}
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
	if wsScope == nil {
		seatSessions, seatSessionMeta = s.svc.BuildSeatSessionsAndMeta(r.Context(), z, seatsMapForSessions, nil, activeRunsAll, allSteeringNotes, allRecentOutputs)
		preferred = s.svc.PreferredSessions(z, seatSessionMeta)
	} else {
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
	resp := map[string]any{
		"zone":                      z,
		"deployment_tier":           s.svc.DeploymentTier(),
		"investigate_enabled":       z == zone.Secure && s.svc.HasInvestigationEngine(),
		"execution_enabled":         z == zone.Secure && s.svc.HasExecutionEngine(),
		"cases":                     cases,
		"issues":                    issList,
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
		resp["can_sync_workspace_issues"] = wsRole != "viewer" && len(zoneConns) > 0 && s.svc.DeploymentTier() != "airgapped"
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
	writeNoStoreJSON(w, http.StatusOK, resp)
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
		WorkspaceID     string    `json:"workspace_id,omitempty"`
		ProjectID       string    `json:"project_id,omitempty"`
		CaseID          string    `json:"case_id"`
		IdempotencyKey  string    `json:"idempotency_key,omitempty"`
		Goal            string    `json:"goal"`
		Details         string    `json:"details,omitempty"`
		AssignedSeat    string    `json:"assigned_seat,omitempty"`
		SessionID       string    `json:"session_id,omitempty"`
		AssignedSession string    `json:"assigned_session,omitempty"`
		Zone            zone.Zone `json:"zone"`
		ExternalRef     string    `json:"external_ref,omitempty"`
		MaxMinutes      int       `json:"max_minutes,omitempty"`
		MaxCostUSD      float64   `json:"max_cost_usd,omitempty"`
		AutoInvestigate bool      `json:"auto_investigate,omitempty"`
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
		WorkspaceID:     req.WorkspaceID,
		ProjectID:       strings.TrimSpace(req.ProjectID),
		ID:              strings.TrimSpace(req.CaseID),
		AutoGenerateID:  strings.TrimSpace(req.CaseID) == "",
		Goal:            strings.TrimSpace(req.Goal),
		Details:         req.Details,
		AssignedSeat:    strings.TrimSpace(req.AssignedSeat),
		AssignedSession: reqSess,
		ExternalRef:     strings.TrimSpace(req.ExternalRef),
		Zone:            z,
		MaxMinutes:      maxMin,
		MaxCostUSD:      maxCost,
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

type caseExecutionKind uint8

const (
	caseIdle caseExecutionKind = iota
	caseManualExecution
	caseAutonomousSolve
)

type queuedCaseSolve struct {
	c         *caseflow.Case
	req       app.AutonomousSolveRequest
	seatKey   string
	requestID string
}

func (s *Server) startAutoInvestigationIfIdle(caseID string) (string, bool) {
	return s.startAutoInvestigationWithTarget(caseID, "", "")
}

func (s *Server) startAutoInvestigationWithTarget(caseID, targetSeat, targetSession string) (string, bool) {
	if s.svc == nil || !s.svc.HasInvestigationEngine() || s.bgCtx == nil || s.bgCtx.Err() != nil {
		return "", false
	}
	c, err := s.svc.LoadCase(s.bgCtx, caseID)
	if err != nil || c == nil || (c.State != caseflow.Investigating && c.State != caseflow.Coordinating) {
		return "", false
	}
	seatID := strings.TrimSpace(targetSeat)
	if seatID == "" {
		seatID = strings.TrimSpace(c.AssignedSeat)
	}
	sessID := strings.TrimSpace(targetSession)
	if seatID == "" {
		recSeat, recSess, rErr := s.svc.RecommendSeatForCase(s.bgCtx, c)
		if rErr != nil || recSeat == "" {
			return "", false
		}
		seatID = recSeat
		if sessID == "" {
			sessID = recSess
		}
	} else if sessID == "" && seatID == strings.TrimSpace(c.AssignedSeat) {
		sessID = strings.TrimSpace(c.AssignedSession)
	}
	_, _, _, accepted := s.enqueueOrDispatchSolve(c, app.AutonomousSolveRequest{CaseID: c.ID, SeatID: seatID, SessionID: sessID})
	return seatID, accepted
}

func (s *Server) activeSeatSet() map[string]bool {
	busy := make(map[string]bool)
	if s.svc == nil {
		return busy
	}
	for _, ar := range s.svc.ListActiveRuns(zone.Secure) {
		// Standalone dock consultations (CaseID == "") do not drain seatQueues and must not block case dispatch.
		if strings.TrimSpace(ar.CaseID) == "" {
			continue
		}
		if id := strings.TrimSpace(ar.SeatID); id != "" {
			busy[id] = true
		}
	}
	return busy
}

// ResumeShutdownPausedCases automatically re-enqueues cases that were cleanly paused by
// server shutdown (app.ShutdownPauseReason) so restarts do not strand active work.
func (s *Server) ResumeShutdownPausedCases(ctx context.Context) int {
	if s.svc == nil {
		return 0
	}
	paused, err := s.svc.ListShutdownPausedCases(ctx)
	if err != nil || len(paused) == 0 {
		return 0
	}
	resumed := 0
	for _, c := range paused {
		if _, _, _, ok := s.enqueueOrDispatchSolve(c, app.AutonomousSolveRequest{
			CaseID:    c.ID,
			SeatID:    c.AssignedSeat,
			SessionID: c.AssignedSession,
		}); ok {
			resumed++
		}
	}
	if resumed > 0 {
		log.Printf("auto-resumed %d shutdown-paused case(s)", resumed)
	}
	return resumed
}

func (s *Server) resolveSolveSeatKey(c *caseflow.Case, req app.AutonomousSolveRequest) string {
	if id := strings.TrimSpace(req.SeatID); id != "" {
		return id
	}
	if c != nil {
		if id := strings.TrimSpace(c.AssignedSeat); id != "" {
			return id
		}
	}
	return ""
}

func (s *Server) enqueueOrDispatchSolve(c *caseflow.Case, req app.AutonomousSolveRequest) (requestID string, queued bool, queuePos int, accepted bool) {
	seatKey := s.resolveSolveSeatKey(c, req)
	activeSeats := s.activeSeatSet()
	s.caseExecMu.Lock()
	if s.bgCtx != nil && s.bgCtx.Err() != nil {
		s.caseExecMu.Unlock()
		return "", false, 0, false
	}
	if s.caseRunning[c.ID] != caseIdle || s.caseQueued[c.ID] != "" {
		s.caseExecMu.Unlock()
		return "", false, 0, false
	}
	requestID = rand.Text()
	if seatKey != "" && (s.seatRunning[seatKey] != "" || activeSeats[seatKey]) {
		item := &queuedCaseSolve{c: c, req: req, seatKey: seatKey, requestID: requestID}
		s.seatQueues[seatKey] = append(s.seatQueues[seatKey], item)
		s.caseQueued[c.ID] = seatKey
		queuePos = len(s.seatQueues[seatKey])
		wasSeatRunning := s.seatRunning[seatKey] != ""
		s.caseExecMu.Unlock()
		// Close the TOCTOU window where an active run on seatKey finished and ran
		// drainIdleSeatQueues() between activeSeatSet() and our append under caseExecMu.
		if !wasSeatRunning && !s.activeSeatSet()[seatKey] {
			s.drainIdleSeatQueues()
		}
		return requestID, true, queuePos, true
	}
	s.bgWG.Add(1)
	s.caseRunning[c.ID] = caseAutonomousSolve
	if seatKey != "" {
		s.seatRunning[seatKey] = c.ID
	}
	s.caseExecMu.Unlock()
	s.launchSolveGoroutine(c, req, seatKey, requestID, false)
	return requestID, false, 0, true
}

func (s *Server) launchSolveGoroutine(c *caseflow.Case, req app.AutonomousSolveRequest, seatKey, requestID string, fromQueue bool) {
	go func() {
		defer s.bgWG.Done()
		defer s.finishSeatSolveAndDrain(c.ID, seatKey)
		if s.bgCtx != nil && s.bgCtx.Err() != nil {
			return
		}
		if fromQueue {
			if fresh, lErr := s.svc.LoadCase(s.bgCtx, c.ID); lErr == nil && fresh != nil {
				if fresh.Aborted || fresh.State == caseflow.Closed || (fresh.State == caseflow.Verified && strings.TrimSpace(req.ConflictHeadBranch) == "") {
					return
				}
				if arch := s.svc.GetCaseArchive(c.ID, zone.Secure, fresh.Zone); arch.Archived {
					return
				}
			}
		}
		_, err := s.svc.SolveCaseAutonomously(s.bgCtx, req)
		if err != nil && s.bgCtx.Err() == nil && !errors.Is(err, app.ErrManagerInterrupted) {
			seat, session := req.SeatID, req.SessionID
			if seat == "" {
				seat = c.AssignedSeat
			}
			if session == "" && seat == c.AssignedSeat {
				session = c.AssignedSession
			}
			// Manager-supplied parameters and validation errors may describe secure resources.
			entry := app.CaseAgentOutputEntry{CaseID: c.ID, RunID: requestID, Zone: zone.Secure, TaskID: "case_solve", SeatID: seat, SessionID: session, Mode: "dispatch", Status: "failed", RequestSummary: c.Goal, Excerpt: err.Error()}
			if writeErr := s.svc.RecordCaseAgentOutput(c.Zone, entry); writeErr != nil {
				log.Printf("record solve error for %s (%s): %v", c.ID, requestID, writeErr)
			}
		}
		s.invalidateReleaseExternalCacheForCase(c.ID)
		s.broadcastSSE(zone.Secure)
		if c.Zone == zone.Open {
			s.broadcastSSE(zone.Open)
		}
	}()
}

func (s *Server) finishSeatSolveAndDrain(caseID, seatKey string) {
	var next *queuedCaseSolve
	s.caseExecMu.Lock()
	delete(s.caseRunning, caseID)
	if seatKey != "" && s.seatRunning[seatKey] == caseID {
		delete(s.seatRunning, seatKey)
	}
	if seatKey != "" && (s.bgCtx == nil || s.bgCtx.Err() == nil) {
		q := s.seatQueues[seatKey]
		for len(q) > 0 {
			cand := q[0]
			q = q[1:]
			delete(s.caseQueued, cand.c.ID)
			if s.caseRunning[cand.c.ID] != caseIdle {
				continue
			}
			s.bgWG.Add(1)
			s.caseRunning[cand.c.ID] = caseAutonomousSolve
			s.seatRunning[seatKey] = cand.c.ID
			next = cand
			break
		}
		if len(q) == 0 {
			delete(s.seatQueues, seatKey)
		} else {
			s.seatQueues[seatKey] = q
		}
	}
	s.caseExecMu.Unlock()
	if next != nil {
		s.launchSolveGoroutine(next.c, next.req, next.seatKey, next.requestID, true)
		s.broadcastSSE(zone.Secure)
		if next.c.Zone == zone.Open {
			s.broadcastSSE(zone.Open)
		}
	}
}

func (s *Server) drainIdleSeatQueues() {
	s.caseExecMu.Lock()
	if len(s.seatQueues) == 0 || (s.bgCtx != nil && s.bgCtx.Err() != nil) {
		s.caseExecMu.Unlock()
		return
	}
	var candidateSeats []string
	for seatKey, q := range s.seatQueues {
		if len(q) > 0 && s.seatRunning[seatKey] == "" {
			candidateSeats = append(candidateSeats, seatKey)
		}
	}
	s.caseExecMu.Unlock()
	if len(candidateSeats) == 0 {
		return
	}
	activeSeats := s.activeSeatSet()
	var toLaunch []*queuedCaseSolve
	s.caseExecMu.Lock()
	if s.bgCtx == nil || s.bgCtx.Err() == nil {
		for _, seatKey := range candidateSeats {
			if s.seatRunning[seatKey] != "" || activeSeats[seatKey] {
				continue
			}
			q := s.seatQueues[seatKey]
			for len(q) > 0 {
				cand := q[0]
				q = q[1:]
				delete(s.caseQueued, cand.c.ID)
				if s.caseRunning[cand.c.ID] != caseIdle {
					continue
				}
				s.bgWG.Add(1)
				s.caseRunning[cand.c.ID] = caseAutonomousSolve
				s.seatRunning[seatKey] = cand.c.ID
				toLaunch = append(toLaunch, cand)
				break
			}
			if len(q) == 0 {
				delete(s.seatQueues, seatKey)
			} else {
				s.seatQueues[seatKey] = q
			}
		}
	}
	s.caseExecMu.Unlock()
	for _, item := range toLaunch {
		s.launchSolveGoroutine(item.c, item.req, item.seatKey, item.requestID, true)
		s.broadcastSSE(zone.Secure)
		if item.c.Zone == zone.Open {
			s.broadcastSSE(zone.Open)
		}
	}
}

// cancelQueuedCaseSolve reports the kind of work present before the interruption.
func (s *Server) cancelQueuedCaseSolve(caseID string) caseExecutionKind {
	s.caseExecMu.Lock()
	defer s.caseExecMu.Unlock()
	seatKey, ok := s.caseQueued[caseID]
	if !ok {
		return s.caseRunning[caseID]
	}
	delete(s.caseQueued, caseID)
	q := s.seatQueues[seatKey]
	filtered := q[:0]
	for _, item := range q {
		if item.c.ID != caseID {
			filtered = append(filtered, item)
		}
	}
	if len(filtered) == 0 {
		delete(s.seatQueues, seatKey)
	} else {
		s.seatQueues[seatKey] = filtered
	}
	return caseAutonomousSolve
}

func (s *Server) queuedCasePositions() map[string]int {
	s.caseExecMu.Lock()
	defer s.caseExecMu.Unlock()
	if len(s.caseQueued) == 0 {
		return nil
	}
	pos := make(map[string]int, len(s.caseQueued))
	for _, q := range s.seatQueues {
		for i, item := range q {
			pos[item.c.ID] = i + 1
		}
	}
	return pos
}

func (s *Server) persistShutdownQueuedCases(stranded []*queuedCaseSolve) {
	if s.svc == nil || len(stranded) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	for _, item := range stranded {
		if item == nil || item.c == nil {
			continue
		}
		seat := item.req.SeatID
		if strings.TrimSpace(seat) == "" {
			seat = item.seatKey
		}
		sess := item.req.SessionID
		if strings.TrimSpace(sess) == "" {
			sess = item.c.AssignedSession
		}
		if err := s.svc.PauseQueuedCaseForShutdown(ctx, item.c.ID, seat, sess); err != nil {
			log.Printf("persist shutdown-queued case %s: %v", item.c.ID, err)
		}
	}
}

func (s *Server) startSeatQueueWatchdog() {
	if s.svc == nil || s.bgCtx == nil {
		return
	}
	s.bgWG.Add(1)
	go func() {
		defer s.bgWG.Done()
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-s.bgCtx.Done():
				return
			case <-ticker.C:
				s.drainIdleSeatQueues()
			}
		}
	}()
}

func (s *Server) acquireCaseExecutionSlot(caseID string) bool {
	s.caseExecMu.Lock()
	defer s.caseExecMu.Unlock()
	if s.caseRunning[caseID] != caseIdle || s.caseQueued[caseID] != "" || (s.bgCtx != nil && s.bgCtx.Err() != nil) {
		return false
	}
	s.caseRunning[caseID] = caseManualExecution
	return true
}

func (s *Server) releaseCaseExecutionSlot(caseID string) {
	s.caseExecMu.Lock()
	delete(s.caseRunning, caseID)
	s.caseExecMu.Unlock()
}

func splitTrimCSV(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if clean := strings.TrimSpace(part); clean != "" {
			out = append(out, clean)
		}
	}
	return out
}

func (s *Server) handleSolveCase(w http.ResponseWriter, r *http.Request) {
	caseID := strings.TrimSpace(r.PathValue("caseID"))
	if !s.allowCaseWork(w, r, caseID) {
		return
	}
	if caseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing caseID")
		return
	}
	var req struct {
		SeatID       string `json:"seat_id,omitempty"`
		SessionID    string `json:"session_id,omitempty"`
		TargetBranch string `json:"target_branch,omitempty"`
		Prompt       string `json:"prompt,omitempty"`
		ResetFresh   bool   `json:"reset_fresh,omitempty"`
	}
	if r.ContentLength != 0 {
		if !decodeRequiredJSONBody(w, r, &req) {
			return
		}
	}
	if !s.svc.HasInvestigationEngine() {
		writeJSONError(w, http.StatusServiceUnavailable, "웹 실행 엔진이 비활성 상태입니다 (nerv-web -enable-execution 옵션으로 기동하세요)")
		return
	}
	if s.bgCtx == nil || s.bgCtx.Err() != nil {
		writeJSONError(w, http.StatusServiceUnavailable, "서버가 종료 중입니다")
		return
	}
	cLoaded, lErr := s.svc.LoadCase(r.Context(), caseID)
	if lErr != nil || cLoaded == nil {
		writeJSONError(w, http.StatusNotFound, fmt.Sprintf("케이스 %q를 찾을 수 없습니다", caseID))
		return
	}
	solveReq := app.AutonomousSolveRequest{
		CaseID:       caseID,
		SeatID:       strings.TrimSpace(req.SeatID),
		SessionID:    strings.TrimSpace(req.SessionID),
		TargetBranch: strings.TrimSpace(req.TargetBranch),
		Prompt:       strings.TrimSpace(req.Prompt),
		ResetFresh:   req.ResetFresh,
	}
	if wsID := r.Header.Get("X-Nerv-Workspace"); wsID != "" {
		seat := solveReq.SeatID
		if seat == "" {
			seat = cLoaded.AssignedSeat
		}
		if seat == cLoaded.AssignedSeat && (solveReq.SessionID == "" || solveReq.SessionID == cLoaded.AssignedSession) && cLoaded.AssignedSession != "" && !s.workspaceSessionAccessible(r, wsID, seat, cLoaded.AssignedSession) {
			writeJSONError(w, 409, "case session is unavailable to this user")
			return
		}
		if seat != cLoaded.AssignedSeat || solveReq.SessionID != "" && solveReq.SessionID != cLoaded.AssignedSession {
			solveReq.SessionID = workspaceCaseSession(wsID, seat, solveReq.SessionID)
		}
	}
	requestID, queued, queuePos, accepted := s.enqueueOrDispatchSolve(cLoaded, solveReq)
	if !accepted {
		writeJSONError(w, http.StatusConflict, "해당 케이스에서 이미 에이전트 작업이 실행 중이거나 대기열에 등록되어 있습니다")
		return
	}

	s.broadcastSSE(zone.Secure)
	if cLoaded.Zone == zone.Open {
		s.broadcastSSE(zone.Open)
	}
	status := "accepted"
	if queued {
		status = "queued"
	}
	resp := map[string]any{
		"case_id":    caseID,
		"seat_id":    solveReq.SeatID,
		"session_id": solveReq.SessionID,
		"status":     status,
		"queued":     queued,
		"request_id": requestID,
		"async":      true,
	}
	if queuePos > 0 {
		resp["queue_position"] = queuePos
	}
	writeNoStoreJSON(w, http.StatusAccepted, resp)
}

func (s *Server) handleResolveCaseConflict(w http.ResponseWriter, r *http.Request) {
	caseID := strings.TrimSpace(r.PathValue("caseID"))
	if !s.allowCaseWork(w, r, caseID) {
		return
	}
	if caseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing caseID")
		return
	}
	cLoaded, lErr := s.svc.LoadCase(r.Context(), caseID)
	if lErr != nil || cLoaded == nil {
		writeJSONError(w, http.StatusNotFound, fmt.Sprintf("케이스 %q를 찾을 수 없습니다", caseID))
		return
	}
	if cLoaded.Zone != zone.Secure {
		writeJSONError(w, http.StatusForbidden, "PR 충돌 자동 해결은 secure 구역 케이스에서만 지원됩니다")
		return
	}

	res, err := s.svc.ResolveCasePRConflict(r.Context(), caseID)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	if res.Status == "auto_merged" {
		s.invalidateReleaseExternalCacheForCase(caseID)
		s.broadcastSSE(zone.Secure)
		writeNoStoreJSON(w, http.StatusOK, res)
		return
	}

	// Real merge conflicts detected: delegate conflict resolution to the assigned seat.
	if !s.svc.HasInvestigationEngine() {
		writeJSONError(w, http.StatusServiceUnavailable, fmt.Sprintf("병합 충돌 파일 %d건(%s)이 감지되었으나 웹 실행 엔진이 비활성 상태입니다", len(res.ConflictedFiles), strings.Join(res.ConflictedFiles, ", ")))
		return
	}
	if s.bgCtx == nil || s.bgCtx.Err() != nil {
		writeJSONError(w, http.StatusServiceUnavailable, "서버가 종료 중입니다")
		return
	}
	solveReq := app.AutonomousSolveRequest{
		CaseID:             caseID,
		SeatID:             strings.TrimSpace(res.SeatID),
		TargetBranch:       strings.TrimSpace(res.BaseBranch),
		Prompt:             res.SolvePrompt,
		ConflictHeadBranch: res.HeadBranch,
		ConflictBaseBranch: res.BaseBranch,
	}
	requestID, queued, queuePos, accepted := s.enqueueOrDispatchSolve(cLoaded, solveReq)
	if !accepted {
		writeJSONError(w, http.StatusConflict, "해당 케이스에서 이미 에이전트 작업이 실행 중이거나 대기열에 등록되어 있습니다")
		return
	}
	res.Status = "delegated"
	res.RequestID = requestID
	res.Queued = queued
	res.QueuePosition = queuePos
	s.broadcastSSE(zone.Secure)
	writeNoStoreJSON(w, http.StatusAccepted, res)
}

func isBudgetExtendOption(option string) bool {
	_, ok := app.ParseExtendMinutesOption(option)
	return ok
}

func (s *Server) handleExtendCaseBudget(w http.ResponseWriter, r *http.Request) {
	caseID := strings.TrimSpace(r.PathValue("caseID"))
	if !s.allowCaseWork(w, r, caseID) {
		return
	}
	if caseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing caseID")
		return
	}
	var req struct {
		AddMinutes int `json:"add_minutes"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	updated, err := s.svc.ExtendCaseBudget(r.Context(), caseID, req.AddMinutes)
	if err != nil {
		status := http.StatusBadRequest
		if strings.Contains(err.Error(), "not found") {
			status = http.StatusNotFound
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	s.broadcastSSE(zone.Open)
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"case_id":       updated.ID,
		"max_minutes":   updated.Appetite.MaxMinutes,
		"spent_minutes": updated.Appetite.SpentMinutes,
	})
}

func (s *Server) handleSyncCaseIssues(w http.ResponseWriter, r *http.Request) {
	caseID := strings.TrimSpace(r.PathValue("caseID"))
	if !s.allowCaseWork(w, r, caseID) {
		return
	}
	if caseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing caseID")
		return
	}
	if err := s.svc.SyncLinkedIssuesForVerifiedCase(r.Context(), caseID); err != nil {
		status := http.StatusInternalServerError
		if strings.Contains(err.Error(), "not found") {
			status = http.StatusNotFound
		} else if strings.Contains(err.Error(), "requires verified or closed case") {
			status = http.StatusConflict
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	s.broadcastSSE(zone.Open)
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"case_id": caseID,
		"synced":  true,
	})
}

func (s *Server) handleArchiveCase(w http.ResponseWriter, r *http.Request) {
	caseID := strings.TrimSpace(r.PathValue("caseID"))
	if !s.allowCaseWork(w, r, caseID) {
		return
	}
	if caseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing caseID")
		return
	}
	var req struct {
		Archived *bool `json:"archived"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	target := true
	if req.Archived != nil {
		target = *req.Archived
	}
	if target {
		s.cancelQueuedCaseSolve(caseID)
	}
	meta, err := s.svc.SetCaseArchived(r.Context(), caseID, target)
	if err != nil {
		status := http.StatusBadRequest
		if strings.Contains(err.Error(), "not found") {
			status = http.StatusNotFound
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	s.broadcastSSE(zone.Open)
	writeNoStoreJSON(w, http.StatusOK, meta)
}

func (s *Server) handleRequestProtectedPaths(w http.ResponseWriter, r *http.Request) {
	caseID := strings.TrimSpace(r.PathValue("caseID"))
	if !s.allowCaseWork(w, r, caseID) {
		return
	}
	if caseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing caseID")
		return
	}
	var req struct {
		Reason string `json:"reason"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	dec, err := s.svc.RequestProtectedPathsApproval(r.Context(), caseID, req.Reason)
	if err != nil {
		status := http.StatusBadRequest
		if strings.Contains(err.Error(), "not found") {
			status = http.StatusNotFound
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	writeNoStoreJSON(w, http.StatusCreated, map[string]any{
		"case_id":     caseID,
		"decision_id": dec.DecisionID,
		"resolved":    dec.Resolved,
	})
}

func (s *Server) handleArchiveCompletedCases(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Zone string `json:"zone"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	targetZone := zone.Secure
	if strings.TrimSpace(req.Zone) == "open" {
		targetZone = zone.Open
	}
	var count int
	var err error
	if wsID := strings.TrimSpace(r.Header.Get("X-Nerv-Workspace")); wsID != "" {
		authZ, ok := s.authorizeZoneParam(w, r)
		if !ok {
			return
		}
		targetZone = authZ
		caseIDs, lErr := s.store.ListCases(r.Context())
		if lErr != nil {
			writeJSONError(w, http.StatusInternalServerError, lErr.Error())
			return
		}
		for _, cid := range caseIDs {
			c, cErr := s.svc.LoadCase(r.Context(), cid)
			if cErr != nil || c == nil || c.WorkspaceID != wsID {
				continue
			}
			if targetZone == zone.Open && c.Zone != zone.Open {
				continue
			}
			finalized := c.State == caseflow.Verified || c.State == caseflow.Closed || c.Aborted
			if !finalized || s.svc.GetCaseArchive(c.ID, targetZone, c.Zone).Archived {
				continue
			}
			if _, aErr := s.svc.SetCaseArchived(r.Context(), c.ID, true); aErr == nil {
				count++
			}
		}
	} else {
		count, err = s.svc.ArchiveCompletedCases(r.Context(), targetZone)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	s.broadcastSSE(zone.Secure)
	if targetZone == zone.Open {
		s.broadcastSSE(zone.Open)
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"zone":  targetZone,
		"count": count,
	})
}

func (s *Server) handleUpdateCaseSteps(w http.ResponseWriter, r *http.Request) {
	caseID := strings.TrimSpace(r.PathValue("caseID"))
	if !s.allowCaseWork(w, r, caseID) {
		return
	}
	if caseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing caseID")
		return
	}
	var req struct {
		Steps []app.CaseStep `json:"steps"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	c, err := s.svc.LoadCase(r.Context(), caseID)
	if err != nil || c == nil {
		writeJSONError(w, http.StatusNotFound, "case not found")
		return
	}
	saved, err := s.svc.SaveCaseSteps(c.ID, c.Zone, req.Steps)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	if c.Zone == zone.Open {
		s.broadcastSSE(zone.Open)
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"case_id": c.ID,
		"steps":   saved,
	})
}

func (s *Server) handlePlanCaseSteps(w http.ResponseWriter, r *http.Request) {
	caseID := strings.TrimSpace(r.PathValue("caseID"))
	if !s.allowCaseWork(w, r, caseID) {
		return
	}
	if caseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing caseID")
		return
	}
	var req struct {
		SeatID    string `json:"seat_id,omitempty"`
		SessionID string `json:"session_id,omitempty"`
	}
	if err := decodeOptionalJSONBody(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	res, err := s.svc.PlanCaseSteps(r.Context(), app.PlanCaseStepsRequest{
		CaseID:    caseID,
		SeatID:    req.SeatID,
		SessionID: req.SessionID,
	})
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	writeNoStoreJSON(w, http.StatusOK, res)
}

func (s *Server) handleInvestigateCase(w http.ResponseWriter, r *http.Request) {
	caseID := strings.TrimSpace(r.PathValue("caseID"))
	if !s.allowCaseWork(w, r, caseID) {
		return
	}
	if caseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing caseID")
		return
	}
	var req struct {
		SeatID      string   `json:"seat_id"`
		SessionID   string   `json:"session_id,omitempty"`
		Question    string   `json:"question"`
		HubInputs   []string `json:"hub_inputs,omitempty"`
		BaseRef     string   `json:"base_ref,omitempty"`
		EvidenceRef string   `json:"evidence_ref,omitempty"`
		CostUSD     float64  `json:"cost_usd,omitempty"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.SeatID) == "" || strings.TrimSpace(req.Question) == "" {
		writeJSONError(w, http.StatusBadRequest, "seat_id and question are required")
		return
	}
	if !s.svc.HasInvestigationEngine() {
		writeJSONError(w, http.StatusServiceUnavailable, "웹 실행 엔진이 비활성 상태입니다 (nerv-web -enable-execution 옵션으로 기동하거나 nerv case investigate를 사용하세요)")
		return
	}
	if !s.acquireCaseExecutionSlot(caseID) {
		writeJSONError(w, http.StatusConflict, "해당 케이스에서 다른 조사 또는 실행 작업이 이미 진행 중입니다")
		return
	}
	defer s.releaseCaseExecutionSlot(caseID)

	res, err := s.svc.InvestigateCase(r.Context(), app.InvestigateRequest{
		CaseID:      caseID,
		SeatID:      strings.TrimSpace(req.SeatID),
		SessionID:   strings.TrimSpace(req.SessionID),
		Question:    strings.TrimSpace(req.Question),
		HubInputs:   req.HubInputs,
		BaseRef:     strings.TrimSpace(req.BaseRef),
		EvidenceRef: strings.TrimSpace(req.EvidenceRef),
		CostUSD:     req.CostUSD,
	})
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, app.ErrManagerInterrupted) {
			status = http.StatusConflict
		} else if errors.Is(err, app.ErrEngineNotConfigured) {
			status = http.StatusServiceUnavailable
		} else if errors.Is(err, app.ErrTierForbidsOpenZone) || errors.Is(err, zone.ErrZoneWriteDownDenied) {
			status = http.StatusForbidden
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	s.broadcastSSE(zone.Open)
	writeNoStoreJSON(w, http.StatusOK, res)
}

func (s *Server) handleSubmitCasePact(w http.ResponseWriter, r *http.Request) {
	caseID := strings.TrimSpace(r.PathValue("caseID"))
	if caseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing caseID")
		return
	}
	if !s.allowCaseWork(w, r, caseID) {
		return
	}
	var req struct {
		Pact       pact.Pact `json:"pact"`
		DecisionID string    `json:"decision_id,omitempty"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	sum, decID, err := s.svc.SubmitCasePact(r.Context(), caseID, req.Pact, req.DecisionID)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, app.ErrTierForbidsOpenZone) {
			status = http.StatusForbidden
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	s.broadcastSSE(zone.Open)
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"submitted":   true,
		"case_id":     caseID,
		"pact_id":     req.Pact.PactID,
		"pact_sha256": sum,
		"decision_id": decID,
	})
}

func (s *Server) handleRatifyCasePact(w http.ResponseWriter, r *http.Request) {
	caseID := strings.TrimSpace(r.PathValue("caseID"))
	if caseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing caseID")
		return
	}
	if !s.allowCaseWork(w, r, caseID) {
		return
	}
	var req struct {
		DecisionID string     `json:"decision_id,omitempty"`
		Pact       *pact.Pact `json:"pact,omitempty"`
	}
	if err := decodeOptionalJSONBody(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	sha, err := s.svc.RatifyCasePact(r.Context(), caseID, s.webActorID(r), req.DecisionID, req.Pact)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, app.ErrRatifyDecisionRequired) || errors.Is(err, app.ErrTierForbidsOpenZone) {
			status = http.StatusForbidden
		} else if errors.Is(err, app.ErrPactIntegrityMismatch) {
			status = http.StatusConflict
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	s.broadcastSSE(zone.Open)
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"ratified":    true,
		"case_id":     caseID,
		"pact_sha256": sha,
	})
}

func (s *Server) handleRunCase(w http.ResponseWriter, r *http.Request) {
	caseID := strings.TrimSpace(r.PathValue("caseID"))
	if !s.allowCaseWork(w, r, caseID) {
		return
	}
	if caseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing caseID")
		return
	}
	var req struct {
		TargetBranch         string `json:"target_branch,omitempty"`
		SessionID            string `json:"session_id,omitempty"`
		DefaultVerifier      string `json:"default_verifier,omitempty"`
		MaxParallelCells     int    `json:"max_parallel_cells,omitempty"`
		AllowSameModelVerify bool   `json:"allow_same_model_verify,omitempty"`
	}
	if err := decodeOptionalJSONBody(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	if !s.svc.HasExecutionEngine() {
		writeJSONError(w, http.StatusServiceUnavailable, "웹 실행 엔진이 비활성 상태입니다 (nerv-web -enable-execution 옵션으로 기동하거나 nerv case run을 사용하세요)")
		return
	}
	if !s.acquireCaseExecutionSlot(caseID) {
		writeJSONError(w, http.StatusConflict, "해당 케이스에서 다른 조사 또는 실행 작업이 이미 진행 중입니다")
		return
	}
	defer s.releaseCaseExecutionSlot(caseID)

	p, expectedSHA, err := s.svc.LoadRatifiedPact(r.Context(), caseID)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	branch := strings.TrimSpace(req.TargetBranch)
	if branch == "" {
		repoHint := ""
		if len(p.Tasks) > 0 {
			if seatsMap, sErr := s.svc.ListSeats(r.Context(), zone.Secure); sErr == nil {
				if st, ok := seatsMap[p.Tasks[0].Seat]; ok {
					repoHint = st.RepoID
				}
			}
		}
		branch = s.svc.ResolveDefaultBranchForRepo(repoHint)
	}
	defVer := strings.TrimSpace(req.DefaultVerifier)
	autoRotate := false
	if defVer == "" {
		defVer = "claude"
		autoRotate = true
	}
	sum, err := s.svc.ExecutePact(r.Context(), p, expectedSHA, app.ExecuteOptions{
		TargetBranch:         branch,
		DefaultSessionID:     strings.TrimSpace(req.SessionID),
		DefaultVerifier:      defVer,
		AutoRotateVerifier:   autoRotate,
		AllowSameModelVerify: req.AllowSameModelVerify,
		MaxParallelCells:     req.MaxParallelCells,
	})
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, app.ErrManagerInterrupted) {
			status = http.StatusConflict
		} else if errors.Is(err, app.ErrEngineNotConfigured) {
			status = http.StatusServiceUnavailable
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	s.broadcastSSE(zone.Open)
	writeNoStoreJSON(w, http.StatusOK, sum)
}

func (s *Server) handleSteerCase(w http.ResponseWriter, r *http.Request) {
	caseID := strings.TrimSpace(r.PathValue("caseID"))
	if !s.allowCaseWork(w, r, caseID) {
		return
	}
	if caseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing caseID")
		return
	}
	var req struct {
		RunID        string `json:"run_id,omitempty"`
		SeatID       string `json:"seat_id,omitempty"`
		SessionID    string `json:"session_id,omitempty"`
		Action       string `json:"action"` // "nudge" | "interrupt" | "interrupt_and_steer"
		Directive    string `json:"directive,omitempty"`
		PinToDossier bool   `json:"pin_to_dossier,omitempty"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	if ws := r.Header.Get("X-Nerv-Workspace"); ws != "" {
		c, err := s.svc.LoadCase(r.Context(), caseID)
		if err != nil || c == nil {
			writeJSONError(w, 404, "case unavailable")
			return
		}
		seat := strings.TrimSpace(req.SeatID)
		if seat == "" {
			seat = c.AssignedSeat
		}
		for _, binding := range []struct{ seat, session string }{{seat, strings.TrimSpace(req.SessionID)}, {c.AssignedSeat, c.AssignedSession}} {
			if binding.session != "" && !s.workspaceSessionAccessible(r, ws, binding.seat, binding.session) {
				writeJSONError(w, 409, "case session is unavailable to this user")
				return
			}
		}
	}
	// A dock nudge names the exact run the operator was watching. Reject a stale
	// selection before queuing a directive for its case and session.
	if req.RunID != "" {
		if req.Action != "nudge" || req.SeatID == "" || req.SessionID == "" {
			writeJSONError(w, http.StatusBadRequest, "a targeted nudge requires a seat and session")
			return
		}
		z, ok := s.authorizeZoneParam(w, r)
		if !ok {
			return
		}
		if !slices.ContainsFunc(s.svc.ListActiveRuns(z), func(run app.ActiveRunInfo) bool {
			return run.RunID == req.RunID && run.CaseID == caseID && run.SeatID == req.SeatID && run.SessionID == req.SessionID
		}) {
			writeJSONError(w, http.StatusConflict, "the selected case run is no longer active")
			return
		}
	}
	var priorExecution caseExecutionKind
	if req.Action == "interrupt" || req.Action == "interrupt_and_steer" {
		priorExecution = s.cancelQueuedCaseSolve(caseID)
	}
	res, err := s.svc.SteerCase(r.Context(), app.SteerCaseRequest{
		RequireActiveRun: req.RunID != "",
		CaseID:           caseID,
		RunID:            req.RunID,
		SeatID:           req.SeatID,
		SessionID:        req.SessionID,
		Action:           req.Action,
		Directive:        req.Directive,
		PinToDossier:     req.PinToDossier,
	})
	if err != nil {
		status := http.StatusBadRequest
		switch {
		case errors.Is(err, app.ErrTierForbidsOpenZone) || errors.Is(err, zone.ErrZoneWriteDownDenied):
			status = http.StatusForbidden
		case errors.Is(err, app.ErrCaseFinalized), errors.Is(err, app.ErrSteeringRunEnded):
			status = http.StatusConflict
		case errors.Is(err, app.ErrInterruptUnconfirmed):
			status = http.StatusGatewayTimeout
		case strings.Contains(err.Error(), "not found") || strings.Contains(err.Error(), "not provisioned"):
			status = http.StatusNotFound
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	if res.Entry.Zone == zone.Open {
		s.broadcastSSE(zone.Open)
	}
	// An explicit steer can also start an idle case. A manual investigation or Pact run
	// keeps its own execution path, including when another process owns the run.
	resumeSolve := priorExecution == caseAutonomousSolve || (priorExecution == caseIdle && res.InterruptedCount == 0)
	if req.Action == "interrupt_and_steer" && resumeSolve && res.ResultingState == caseflow.Coordinating {
		// Immediately resume execution with the newly recorded steering directive once the interrupted slot frees.
		go func(cid, seatID, sessID string) {
			bgCtx := s.bgCtx
			if bgCtx == nil {
				bgCtx = context.Background()
			}
			deadline := time.Now().Add(4 * time.Second)
			for time.Now().Before(deadline) {
				if bgCtx.Err() != nil {
					return
				}
				c, lErr := s.svc.LoadCase(bgCtx, cid)
				if lErr != nil || c == nil || c.Aborted {
					return
				}
				_, _, _, accepted := s.enqueueOrDispatchSolve(c, app.AutonomousSolveRequest{
					CaseID:    cid,
					SeatID:    seatID,
					SessionID: sessID,
				})
				if accepted {
					s.broadcastSSE(zone.Secure)
					if c.Zone == zone.Open {
						s.broadcastSSE(zone.Open)
					}
					return
				}
				time.Sleep(150 * time.Millisecond)
			}
		}(caseID, res.Entry.SeatID, res.Entry.SessionID)
	}
	writeNoStoreJSON(w, http.StatusOK, res)
}

func (s *Server) handleRequestDeclassify(w http.ResponseWriter, r *http.Request) {
	var req struct {
		CaseID     string `json:"case_id"`
		DecisionID string `json:"decision_id,omitempty"`
		SourceURI  string `json:"source_uri"`
		Summary    string `json:"summary"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	caseID := strings.TrimSpace(req.CaseID)
	srcURI := strings.TrimSpace(req.SourceURI)
	summary := strings.TrimSpace(req.Summary)
	if caseID == "" || srcURI == "" || summary == "" {
		writeJSONError(w, http.StatusBadRequest, "case_id, source_uri, and summary are required")
		return
	}
	decID := strings.TrimSpace(req.DecisionID)
	if decID == "" {
		sum := sha256.Sum256([]byte(caseID + "|" + srcURI + "|" + summary))
		decID = "dec_declass_" + hex.EncodeToString(sum[:])[:8]
	}
	rec, err := s.svc.RequestDeclassification(r.Context(), caseID, decID, srcURI, summary)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, app.ErrTierForbidsOpenZone) {
			status = http.StatusForbidden
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	if !rec.Passed {
		writeNoStoreJSON(w, http.StatusUnprocessableEntity, map[string]any{
			"passed":   false,
			"findings": rec.Findings,
			"error":    "반출 스캐너 차단: " + strings.Join(rec.Findings, "; "),
		})
		return
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"passed":        true,
		"decision_id":   decID,
		"checked_rules": rec.CheckedRules,
	})
}

func (s *Server) handleTriageIssues(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Handling        string    `json:"handling"`
		Mode            string    `json:"mode"` // "bundle_new_case" | "assign_existing_case"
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
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	switch mode {
	case "set_handling":
		if len(req.IssueIDs) != 1 {
			writeJSONError(w, http.StatusBadRequest, "one issue is required")
			return
		}
		z, err := s.svc.SetIssueHandling(r.Context(), req.IssueIDs[0], req.Handling)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.broadcastSSE(zone.Secure)
		if z == zone.Open {
			s.broadcastSSE(zone.Open)
		}
		writeNoStoreJSON(w, http.StatusOK, map[string]string{"mode": mode})
	case "bundle_new_case", "bundle":
		bundleSess := strings.TrimSpace(req.SessionID)
		if bundleSess == "" {
			bundleSess = strings.TrimSpace(req.AssignedSession)
		}
		c, updated, err := s.svc.BundleIssuesIntoNewCaseWithSession(
			r.Context(), req.IssueIDs, req.CaseID, req.Goal, req.Details, req.AssignedSeat, bundleSess, req.Zone, req.MaxMinutes, req.MaxCostUSD,
		)
		if err != nil {
			status := http.StatusBadRequest
			if errors.Is(err, app.ErrTierForbidsOpenZone) || errors.Is(err, zone.ErrZoneWriteDownDenied) {
				status = http.StatusForbidden
			} else if errors.Is(err, app.ErrCaseAlreadyExists) || errors.Is(err, app.ErrIssueAlreadyFinalized) {
				status = http.StatusConflict
			} else if errors.Is(err, app.ErrIssueNotFound) {
				status = http.StatusNotFound
			}
			writeJSONError(w, status, err.Error())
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
		updated, err := s.svc.AssignIssuesToCase(r.Context(), req.IssueIDs, req.CaseID)
		if err != nil {
			status := http.StatusBadRequest
			if errors.Is(err, app.ErrTierForbidsOpenZone) || errors.Is(err, zone.ErrZoneWriteDownDenied) {
				status = http.StatusForbidden
			} else if errors.Is(err, app.ErrIssueAlreadyFinalized) {
				status = http.StatusConflict
			} else if errors.Is(err, app.ErrIssueNotFound) || strings.Contains(err.Error(), "not found") {
				status = http.StatusNotFound
			}
			writeJSONError(w, status, err.Error())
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
		writeJSONError(w, http.StatusBadRequest, "invalid triage mode (want bundle_new_case or assign_existing_case)")
	}
}

func (s *Server) handleProposeIssues(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IssueIDs []string `json:"issue_ids,omitempty"`
	}
	if err := decodeOptionalJSONBody(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	var cleanIDs []string
	for _, raw := range req.IssueIDs {
		if trimmed := strings.TrimSpace(raw); trimmed != "" {
			cleanIDs = append(cleanIDs, trimmed)
		}
	}
	if len(cleanIDs) > 0 {
		c, dec, err := s.svc.ProposeCaseForIssues(r.Context(), cleanIDs)
		if err != nil {
			status := http.StatusBadRequest
			if errors.Is(err, app.ErrTierForbidsOpenZone) || errors.Is(err, zone.ErrZoneWriteDownDenied) {
				status = http.StatusForbidden
			} else if errors.Is(err, app.ErrIssueAlreadyFinalized) {
				status = http.StatusConflict
			} else if errors.Is(err, app.ErrIssueNotFound) {
				status = http.StatusNotFound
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

func (s *Server) handleCloseIssue(w http.ResponseWriter, r *http.Request) {
	issueID := strings.TrimSpace(r.PathValue("issueID"))
	if issueID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing issueID")
		return
	}
	var req struct {
		SeatID       string `json:"seat_id,omitempty"`
		Resolution   string `json:"resolution"`
		Comment      string `json:"comment,omitempty"`
		PushExternal bool   `json:"push_external,omitempty"`
		Connector    string `json:"connector,omitempty"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	res, err := s.svc.CloseIssueWithAgentComment(r.Context(), app.CloseIssueRequest{
		IssueID:      issueID,
		SeatID:       req.SeatID,
		Resolution:   req.Resolution,
		Comment:      req.Comment,
		PushExternal: req.PushExternal,
		Connector:    req.Connector,
	})
	if err != nil {
		status := http.StatusBadRequest
		switch {
		case errors.Is(err, app.ErrOutboundCommentBlocked) || errors.Is(err, app.ErrConnectorCannotCloseIssue):
			status = http.StatusUnprocessableEntity
		case errors.Is(err, app.ErrTierForbidsOpenZone) ||
			errors.Is(err, app.ErrTierForbidsExternalConnect) ||
			errors.Is(err, app.ErrSecurePublicPushBlocked) ||
			errors.Is(err, zone.ErrZoneWriteDownDenied):
			status = http.StatusForbidden
		case errors.Is(err, app.ErrIssueAlreadyFinalized) || errors.Is(err, app.ErrIssueVerificationRequired):
			status = http.StatusConflict
		case errors.Is(err, app.ErrIssueNotFound) || strings.Contains(err.Error(), "not provisioned"):
			status = http.StatusNotFound
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	if res.Issue.Zone == zone.Open {
		s.broadcastSSE(zone.Open)
	}
	writeNoStoreJSON(w, http.StatusOK, res)
}
