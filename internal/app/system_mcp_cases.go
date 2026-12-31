package app

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func splitCaseDecisions(decisions map[string]caseflow.DecisionItem) (pending, resolved []caseflow.DecisionItem) {
	for _, d := range decisions {
		if d.Resolved {
			resolved = append(resolved, d)
		} else {
			pending = append(pending, d)
		}
	}
	slices.SortFunc(pending, func(a, b caseflow.DecisionItem) int { return strings.Compare(a.DecisionID, b.DecisionID) })
	slices.SortFunc(resolved, func(a, b caseflow.DecisionItem) int { return strings.Compare(a.DecisionID, b.DecisionID) })
	return pending, resolved
}

type caseOutputSummary struct {
	Delegate  string `json:"delegate,omitempty"`
	OutputID  string `json:"output_id"`
	RunID     string `json:"run_id,omitempty"`
	SeatID    string `json:"seat_id"`
	Mode      string `json:"mode"`
	Status    string `json:"status"`
	Headline  string `json:"headline"`
	CreatedAt string `json:"created_at"`
}

func (s *Service) mcpCaseOverview(ctx context.Context, st archetype.Seat, args json.RawMessage) (any, error) {
	var a struct {
		CaseID                   string `json:"case_id"`
		IssueID                  string `json:"issue_id"`
		WorkspaceID              string `json:"workspace_id"`
		Query                    string `json:"query"`
		IncludeOutputs           bool   `json:"include_outputs"`
		IncludeResolvedDecisions bool   `json:"include_resolved_decisions"`
	}
	if len(args) > 0 {
		_ = json.Unmarshal(args, &a)
	}
	z := st.Zone
	wsScope, _, scoped := s.mcpScopedWorkspace(ctx)
	if iid := strings.TrimSpace(a.IssueID); iid != "" {
		allIssues, err := s.ListIssues(ctx, z)
		if err != nil {
			return nil, err
		}
		iss, ok := allIssues[iid]
		if !ok {
			return nil, fmt.Errorf("issue %q not found", iid)
		}
		if z == zone.Open && iss.Zone != zone.Open {
			return nil, zone.ErrZoneWriteDownDenied
		}
		if scoped && !s.IssueBelongsToWorkspace(iss, wsScope) {
			return nil, fmt.Errorf("issue %q not found", iid)
		}
		comments := iss.Comments
		if comments == nil {
			comments = []delivery.IssueComment{}
		}
		return map[string]any{
			"issue":         iss,
			"comments":      comments,
			"comment_count": len(comments),
			"workspace_id":  s.ResolveIssueWorkspaceID(iss),
		}, nil
	}
	caseID := strings.TrimSpace(a.CaseID)
	if caseID != "" {
		c, evs, err := s.LoadCaseWithEvents(ctx, caseID)
		if err != nil {
			return nil, err
		}
		if z == zone.Open && c.Zone != zone.Open {
			return nil, zone.ErrZoneWriteDownDenied
		}
		if scoped && c.WorkspaceID != wsScope.ID {
			return nil, fmt.Errorf("case %q not found", caseID)
		}
		steps := s.ListCaseSteps(c.ID, z, c.Zone)
		peerWork := CasePeerWork(evs)
		var childIDs []string
		var childCases []*caseflow.Case
		seenChild := make(map[string]bool)
		for _, pw := range peerWork {
			if pw.ChildCase == "" || pw.ChildCase == c.ID || seenChild[pw.ChildCase] {
				continue
			}
			seenChild[pw.ChildCase] = true
			childIDs = append(childIDs, pw.ChildCase)
			if ch, chErr := s.LoadCase(ctx, pw.ChildCase); chErr == nil && ch != nil && zone.CanFlowDirect(ch.Zone, z) && (!scoped || ch.WorkspaceID == wsScope.ID) {
				childCases = append(childCases, ch)
			}
		}
		activeByCase := make(map[string][]ActiveRunInfo)
		for _, ar := range s.ListActiveRuns(z) {
			if scoped && ar.WorkspaceID != "" && ar.WorkspaceID != wsScope.ID {
				continue
			}
			activeByCase[ar.CaseID] = append(activeByCase[ar.CaseID], ar)
		}
		caseActiveRuns := MergeCaseActiveRuns(c.ID, childIDs, activeByCase)
		outputs := s.CaseAgentOutputsWithPeers(c, childCases, z, caseActiveRuns)
		pending, resolved := splitCaseDecisions(c.Decisions)
		var linkedIssues []delivery.Issue
		if allIssues, iErr := s.ListIssues(ctx, z); iErr == nil {
			for _, iss := range allIssues {
				if iss.ActiveCaseID == c.ID && (!scoped || s.IssueBelongsToWorkspace(iss, wsScope) || c.WorkspaceID == wsScope.ID) {
					linkedIssues = append(linkedIssues, iss)
				}
			}
			slices.SortFunc(linkedIssues, func(a, b delivery.Issue) int { return strings.Compare(a.IssueID, b.IssueID) })
		}
		res := map[string]any{
			"case_id":             c.ID,
			"workspace_id":        c.WorkspaceID,
			"zone":                string(c.Zone),
			"goal":                c.Goal,
			"details":             c.Details,
			"seat_recommendation": c.SeatRecommendation,
			"assigned_seat":       c.AssignedSeat,
			"state":               c.State,
			"interrupted":         c.Interrupted,
			"retry_blocker":       s.CaseRetryBlocker(ctx, c, evs),
			"dispatch_history":    DispatchHistory(evs),
			"progress":            s.CaseProgress(ctx, c, evs),
			"aborted":             c.Aborted,
			"archived":            s.GetCaseArchive(c.ID, z, c.Zone).Archived,
			"pending_decisions":   pending,
			"linked_issues":       linkedIssues,
			"steps":               steps,
			"recent_output_count": len(outputs),
		}
		if c.Zone == zone.Secure {
			res["target_release_id"] = c.TargetReleaseID
			res["pull_requests"] = c.PullRequests
			if len(peerWork) > 0 {
				res["peer_work"] = peerWork
			}
			if cps, _, err := pendingCheckpointsFromEvents(evs); err == nil && len(cps) > 0 {
				res["pending_checkpoints"] = cps
				res["checkpoint_recovery"] = "대상 브랜치와 원본 변경을 대조하고 병합된 통합 PR로 recover-checkpoints를 실행하세요."
			}
		}
		if len(caseActiveRuns) > 0 {
			res["active_runs"] = caseActiveRuns
			if own := activeByCase[c.ID]; len(own) > 0 {
				res["progress"] = CaseProgress{State: "running", Owner: own[0].SeatID, Target: own[0].RunID}
			}
		}
		if len(resolved) > 0 {
			res["resolved_decision_count"] = len(resolved)
			if a.IncludeResolvedDecisions {
				res["resolved_decisions"] = resolved
			}
		}
		if c.ParentCase != "" {
			if parent, events, e := s.LoadCaseWithEvents(ctx, c.ParentCase); e == nil && parent.Zone == c.Zone && parent.WorkspaceID == c.WorkspaceID {
				for _, pw := range CasePeerWork(events) {
					if pw.Node == "" && pw.ChildCase == c.ID {
						res["parent_case"] = parent.ID
						res["handoff_status"] = pw.Status
						res["handoff_failed"] = pw.Failed
						res["handoff_resume_pending"] = pw.ResumePending
						break
					}
				}
			}
		}
		if a.IncludeOutputs {
			if len(outputs) > 10 {
				outputs = outputs[len(outputs)-10:]
			}
			res["recent_outputs"] = outputs
		} else if len(outputs) > 0 {
			tail := outputs
			if len(tail) > 5 {
				tail = tail[len(tail)-5:]
			}
			summaries := make([]caseOutputSummary, 0, len(tail))
			for _, o := range tail {
				summaries = append(summaries, caseOutputSummary{
					OutputID:  o.OutputID,
					Delegate:  o.Delegate,
					RunID:     o.RunID,
					SeatID:    o.SeatID,
					Mode:      string(o.Mode),
					Status:    string(o.Status),
					Headline:  o.Headline,
					CreatedAt: o.CreatedAt,
				})
			}
			res["recent_output_summaries"] = summaries
		}
		if len(c.PullRequests) > 0 {
			res["pull_requests"] = c.PullRequests
		}
		return res, nil
	}

	wsFilter := strings.TrimSpace(a.WorkspaceID)
	if scoped {
		wsFilter = wsScope.ID
	}
	wsObj, hasWS := s.Workspace(wsFilter)

	ids, err := s.store.ListCases(ctx)
	if err != nil {
		return nil, err
	}
	q := strings.ToLower(strings.TrimSpace(a.Query))
	type caseSummary struct {
		Progress         CaseProgress            `json:"progress"`
		CaseID           string                  `json:"case_id"`
		WorkspaceID      string                  `json:"workspace_id,omitempty"`
		Zone             string                  `json:"zone"`
		Goal             string                  `json:"goal"`
		AssignedSeat     string                  `json:"assigned_seat,omitempty"`
		State            caseflow.HillState      `json:"state"`
		Interrupted      bool                    `json:"interrupted,omitempty"`
		Archived         bool                    `json:"archived,omitempty"`
		PendingDecisions []caseflow.DecisionItem `json:"pending_decisions,omitempty"`
	}
	var out []caseSummary
	for _, id := range ids {
		c, events, loadErr := s.LoadCaseWithEvents(ctx, id)
		if loadErr != nil {
			continue
		}
		if z == zone.Open && c.Zone != zone.Open {
			continue
		}
		if wsFilter != "" && c.WorkspaceID != wsFilter {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(c.ID+" "+c.Goal), q) {
			continue
		}
		pending, _ := splitCaseDecisions(c.Decisions)
		out = append(out, caseSummary{Progress: s.CaseProgress(ctx, c, events),
			CaseID:           c.ID,
			WorkspaceID:      c.WorkspaceID,
			Zone:             string(c.Zone),
			Goal:             c.Goal,
			AssignedSeat:     c.AssignedSeat,
			State:            c.State,
			Interrupted:      c.Interrupted,
			Archived:         s.GetCaseArchive(c.ID, z, c.Zone).Archived,
			PendingDecisions: pending,
		})
		if len(out) >= 40 {
			break
		}
	}

	type issueSummary struct {
		IssueID         string               `json:"issue_id"`
		Title           string               `json:"title"`
		Status          delivery.IssueStatus `json:"status"`
		Severity        delivery.Severity    `json:"severity"`
		Kind            string               `json:"kind"`
		Zone            string               `json:"zone"`
		WorkspaceID     string               `json:"workspace_id,omitempty"`
		SourceConnector string               `json:"source_connector,omitempty"`
		SourceRepo      string               `json:"source_repo,omitempty"`
		ExternalRef     string               `json:"external_ref,omitempty"`
		ExternalURL     string               `json:"external_url,omitempty"`
		ActiveCaseID    string               `json:"active_case_id,omitempty"`
		Labels          []string             `json:"labels,omitempty"`
		CommentCount    int                  `json:"comment_count"`
	}
	var issueOut []issueSummary
	if allIssues, iErr := s.ListIssues(ctx, z); iErr == nil {
		issueIDs := make([]string, 0, len(allIssues))
		for iid := range allIssues {
			issueIDs = append(issueIDs, iid)
		}
		slices.Sort(issueIDs)
		for _, iid := range issueIDs {
			iss := allIssues[iid]
			if z == zone.Open && iss.Zone != zone.Open {
				continue
			}
			if wsFilter != "" {
				if !hasWS || !s.IssueBelongsToWorkspace(iss, wsObj) {
					continue
				}
			}
			if q != "" {
				hay := strings.ToLower(iss.IssueID + " " + iss.Title + " " + iss.Body + " " + issueCommentsText(iss.Comments) + " " + iss.ExternalRef + " " + iss.SourceRepo + " " + iss.SourceConnector)
				if !strings.Contains(hay, q) {
					continue
				}
			}
			issueOut = append(issueOut, issueSummary{
				IssueID:         iss.IssueID,
				Title:           iss.Title,
				Status:          iss.Status,
				Severity:        iss.Severity,
				Kind:            iss.Kind,
				Zone:            string(iss.Zone),
				WorkspaceID:     s.ResolveIssueWorkspaceID(iss),
				SourceConnector: iss.SourceConnector,
				SourceRepo:      iss.SourceRepo,
				ExternalRef:     iss.ExternalRef,
				ExternalURL:     iss.ExternalURL,
				ActiveCaseID:    iss.ActiveCaseID,
				Labels:          iss.Tags.Labels,
				CommentCount:    len(iss.Comments),
			})
			if len(issueOut) >= 50 {
				break
			}
		}
	}

	return map[string]any{
		"zone":        string(z),
		"count":       len(out),
		"cases":       out,
		"issue_count": len(issueOut),
		"issues":      issueOut,
	}, nil
}
