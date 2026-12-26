package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
	"slices"
	"strconv"
	"strings"
)

func (s *Service) mcpWorkspaceOverview(ctx context.Context, st archetype.Seat) (any, error) {
	z := st.Zone
	seatsMap, err := s.ListSeats(ctx, z)
	if err != nil {
		return nil, err
	}
	type seatSummary struct {
		SeatID         string `json:"seat_id"`
		ArchetypeID    string `json:"archetype_id,omitempty"`
		Zone           string `json:"zone"`
		Delegate       string `json:"delegate,omitempty"`
		Model          string `json:"model,omitempty"`
		RepoID         string `json:"repo_id,omitempty"`
		Responsibility string `json:"responsibility,omitempty"`
	}
	wsScope, _, scoped := s.mcpScopedWorkspace(ctx)
	seats := make([]seatSummary, 0, len(seatsMap))
	for _, seat := range seatsMap {
		if scoped && !slices.Contains(wsScope.Seats, seat.SeatID) {
			continue
		}
		seats = append(seats, seatSummary{
			SeatID:         seat.SeatID,
			ArchetypeID:    string(seat.ArchetypeID),
			Zone:           string(seat.Zone),
			Delegate:       seat.Delegate,
			Model:          seat.Model,
			RepoID:         seat.RepoID,
			Responsibility: seat.Responsibility,
		})
	}
	slices.SortFunc(seats, func(a, b seatSummary) int { return strings.Compare(a.SeatID, b.SeatID) })

	projects := s.ListProjects(z)
	type targetSummary struct {
		ProjectID     string `json:"project_id"`
		Name          string `json:"name"`
		WorkspaceID   string `json:"workspace_id,omitempty"`
		TargetRepoID  string `json:"target_repo_id,omitempty"`
		DefaultBranch string `json:"default_branch,omitempty"`
		Environment   string `json:"default_environment,omitempty"`
		Description   string `json:"description,omitempty"`
		DefaultSeat   string `json:"default_planner_seat,omitempty"`
		CIConnector   string `json:"ci_connector,omitempty"`
	}
	targets := make([]targetSummary, 0, len(projects))
	for _, p := range projects {
		if scoped && p.WorkspaceID != wsScope.ID {
			continue
		}
		targets = append(targets, targetSummary{
			ProjectID:     p.ProjectID,
			Name:          p.Name,
			WorkspaceID:   p.WorkspaceID,
			TargetRepoID:  p.RepoID,
			DefaultBranch: p.DefaultBranch,
			Environment:   string(p.DefaultEnvironment),
			Description:   p.Description,
			DefaultSeat:   p.DefaultPlannerSeat,
			CIConnector:   p.CIConnector,
		})
	}

	connectorsRaw, _ := s.ListConnectors(z)
	if scoped {
		connectorsRaw = s.WorkspaceConnectors(wsScope, z)
	}
	type connectorSummary struct {
		Name        string `json:"name"`
		Provider    string `json:"provider"`
		Target      string `json:"target,omitempty"`
		CIStatus    bool   `json:"ci_status,omitempty"`
		CanDispatch bool   `json:"can_dispatch,omitempty"`
	}
	connectors := make([]connectorSummary, 0, len(connectorsRaw))
	for _, c := range connectorsRaw {
		connectors = append(connectors, connectorSummary{
			Name:        c.Name,
			Provider:    c.Provider,
			Target:      c.Target,
			CIStatus:    c.CIStatus,
			CanDispatch: c.CanDispatch,
		})
	}

	roles, _ := s.TeamRoles(z)
	workspaces := s.Workspaces()
	repos := s.ConfiguredRepoIDs(z)
	if scoped {
		workspaces = []workspace.Workspace{wsScope}
		repos = slices.Clone(wsScope.Repositories)
		roles = TeamRoles{}
	}

	projectCatalog := map[string]map[string]workspace.Project{}
	if z == zone.Secure {
		for _, ws := range workspaces {
			projectCatalog[ws.ID] = ws.Projects
		}
	}
	return map[string]any{
		"projects_by_workspace": projectCatalog,
		"zone":                  string(z),
		"current_seat_id":       st.SeatID,
		"deployment_tier":       s.DeploymentTier(),
		"workspaces":            workspaces,
		"repositories":          repos,
		"connectors":            connectors,
		"deployment_targets":    targets,
		"seats":                 seats,
		"team_roles":            roles,
	}, nil
}

func (s *Service) mcpRuntimeOverview(ctx context.Context, st archetype.Seat, args json.RawMessage) (any, error) {
	var a struct {
		Section string `json:"section"`
	}
	if len(args) > 0 {
		_ = json.Unmarshal(args, &a)
	}
	sec := strings.ToLower(strings.TrimSpace(a.Section))
	if sec == "" {
		sec = "all"
	}
	z := st.Zone
	wsScope, _, scoped := s.mcpScopedWorkspace(ctx)
	out := map[string]any{
		"zone":    string(z),
		"section": sec,
	}
	if scoped {
		out["workspace_id"] = wsScope.ID
	}
	want := func(name string) bool { return sec == "all" || sec == name }
	if want("runs") {
		runs := s.ListActiveRuns(z)
		if scoped {
			var filtered []ActiveRunInfo
			for _, run := range runs {
				if !slices.Contains(wsScope.Seats, run.SeatID) {
					continue
				}
				cid := strings.TrimSpace(run.CaseID)
				if cid == "" {
					continue
				}
				c, lErr := s.LoadCase(ctx, cid)
				if lErr != nil || c == nil || c.WorkspaceID != wsScope.ID {
					continue
				}
				filtered = append(filtered, run)
			}
			runs = filtered
		}
		out["active_runs"] = runs
		if !scoped {
			if fleet, err := s.ListDelegateStatuses(ctx, z); err == nil {
				out["delegates"] = fleet
			}
		}
	}
	if want("scheduler") && !scoped {
		out["scheduler"] = s.SchedulerStatus(z)
	}
	if want("cost") && !scoped {
		if usage, err := s.ComputeUsageProjection(ctx, z); err == nil {
			out["usage"] = usage
		}
	}
	if want("vaults") && !scoped {
		out["vaults"] = s.ListVaults(z)
	}
	if want("doctor") && z == zone.Secure && !scoped {
		out["doctor"] = s.RunDoctor(ctx, s.DeploymentTier(), "", nil, nil)
	}
	return out, nil
}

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
			"assigned_seat":       c.AssignedSeat,
			"state":               c.State,
			"interrupted":         c.Interrupted,
			"aborted":             c.Aborted,
			"archived":            s.GetCaseArchive(c.ID, z, c.Zone).Archived,
			"pending_decisions":   pending,
			"linked_issues":       linkedIssues,
			"steps":               steps,
			"recent_output_count": len(outputs),
		}
		if len(caseActiveRuns) > 0 {
			res["active_runs"] = caseActiveRuns
		}
		if len(resolved) > 0 {
			res["resolved_decision_count"] = len(resolved)
			if a.IncludeResolvedDecisions {
				res["resolved_decisions"] = resolved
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
		c, loadErr := s.LoadCase(ctx, id)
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
		out = append(out, caseSummary{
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

func (s *Service) mcpReleaseOverview(ctx context.Context, st archetype.Seat, args json.RawMessage) (any, error) {
	var a struct {
		ReleaseID string `json:"release_id"`
	}
	if len(args) > 0 {
		_ = json.Unmarshal(args, &a)
	}
	z := st.Zone
	wsScope, _, scoped := s.mcpScopedWorkspace(ctx)
	rels, err := s.ListReleases(ctx, z)
	if err != nil {
		return nil, err
	}
	issues, _ := s.ListIssues(ctx, z)
	resolved := map[string]delivery.VerifiedDecision{}
	if snap, snapErr := s.loadConsistentDeliverySnapshot(ctx); snapErr == nil {
		resolved = snap.resolved
	}

	relID := strings.TrimSpace(a.ReleaseID)
	if relID != "" {
		rel, ok := rels[relID]
		if !ok || (scoped && rel.WorkspaceID != wsScope.ID) {
			return nil, fmt.Errorf("release %q not found", relID)
		}
		var ciRep *delivery.ReleaseCIReport
		hasWorkflow := slices.ContainsFunc(rel.TestSchedule, func(m delivery.TestMilestone) bool {
			return strings.TrimSpace(m.Workflow) != ""
		})
		if hasWorkflow && strings.TrimSpace(rel.Deployment.CandidateSHA) != "" && rel.State.CanDeploy() {
			if rep, ciErr := s.InspectCommitCI(ctx, rel, rel.Deployment.CandidateSHA, z); ciErr == nil && rep != nil {
				ciRep = rep
				rel.ProjectCIMilestones(ciRep)
			}
		}
		effectiveIssues := s.EffectiveIssuesForReadiness(ctx, rel, issues)
		readiness := rel.CheckReadiness(effectiveIssues, resolved)
		prRep := s.InspectReleasePRs(ctx, rel)
		if rel.State.CanDeploy() && prRep != nil {
			delivery.ApplyPRReadinessBlockers(&readiness, prRep)
		}
		var target *delivery.Project
		if p, found := s.GetProject(rel.ProjectID, z); found && (!scoped || p.WorkspaceID == wsScope.ID) {
			target = &p
		}
		res := map[string]any{
			"release":           rel,
			"deployment_target": target,
			"readiness":         readiness,
		}
		if ciRep != nil {
			res["ci_report"] = ciRep
		}
		if prRep != nil {
			res["pr_report"] = prRep
		}
		return res, nil
	}

	type releaseSummary struct {
		ReleaseID      string                `json:"release_id"`
		ProjectID      string                `json:"project_id"`
		WorkspaceID    string                `json:"workspace_id,omitempty"`
		Version        string                `json:"version"`
		Title          string                `json:"title,omitempty"`
		State          delivery.ReleaseState `json:"state"`
		CandidateSHA   string                `json:"candidate_sha,omitempty"`
		IncludedCases  []string              `json:"included_cases,omitempty"`
		IncludedIssues []string              `json:"included_issues,omitempty"`
		Ready          bool                  `json:"ready"`
		Blockers       []string              `json:"blockers,omitempty"`
	}
	list := make([]releaseSummary, 0, len(rels))
	for _, rel := range rels {
		if scoped && rel.WorkspaceID != wsScope.ID {
			continue
		}
		effectiveIssues := s.EffectiveIssuesForReadiness(ctx, rel, issues)
		rep := rel.CheckReadiness(effectiveIssues, resolved)
		list = append(list, releaseSummary{
			ReleaseID:      rel.ReleaseID,
			ProjectID:      rel.ProjectID,
			WorkspaceID:    rel.WorkspaceID,
			Version:        rel.Version,
			Title:          rel.Title,
			State:          rel.State,
			CandidateSHA:   rel.Deployment.CandidateSHA,
			IncludedCases:  rel.IncludedCases,
			IncludedIssues: rel.IncludedIssue,
			Ready:          rep.Ready,
			Blockers:       rep.Blockers,
		})
	}
	slices.SortFunc(list, func(a, b releaseSummary) int { return strings.Compare(a.ReleaseID, b.ReleaseID) })
	projects := s.ListProjects(z)
	if scoped {
		var wsProjects []delivery.Project
		for _, p := range projects {
			if p.WorkspaceID == wsScope.ID {
				wsProjects = append(wsProjects, p)
			}
		}
		projects = wsProjects
	}
	return map[string]any{
		"zone":               string(z),
		"deployment_targets": projects,
		"releases":           list,
	}, nil
}

func (s *Service) mcpReleaseUpdatePlan(ctx context.Context, st archetype.Seat, args json.RawMessage) (any, error) {
	if st.Zone != zone.Secure {
		return nil, zone.ErrZoneWriteDownDenied
	}
	var a struct {
		ReleaseID      string   `json:"release_id"`
		Version        *string  `json:"version"`
		Title          *string  `json:"title"`
		CandidateSHA   *string  `json:"candidate_sha"`
		RollbackRef    *string  `json:"rollback_ref"`
		IncludedCases  []string `json:"included_cases"`
		HasCases       bool     `json:"has_cases"`
		IncludedIssues []string `json:"included_issues"`
		HasIssues      bool     `json:"has_issues"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, fmt.Errorf("invalid arguments: %w", err)
	}
	relID := strings.TrimSpace(a.ReleaseID)
	if relID == "" {
		return nil, errors.New("release_id is required")
	}
	if wsScope, role, scoped := s.mcpScopedWorkspace(ctx); scoped {
		if role == "viewer" {
			return nil, errors.New("viewer role cannot modify releases")
		}
		rels, err := s.ListReleases(ctx, st.Zone)
		if err != nil {
			return nil, err
		}
		rel, ok := rels[relID]
		if !ok || rel.WorkspaceID != wsScope.ID {
			return nil, fmt.Errorf("release %q not found", relID)
		}
	}
	patch := ReleasePlanPatch{
		Version:        a.Version,
		Title:          a.Title,
		CandidateSHA:   a.CandidateSHA,
		RollbackRef:    a.RollbackRef,
		IncludedCases:  a.IncludedCases,
		HasCases:       a.HasCases || a.IncludedCases != nil,
		IncludedIssues: a.IncludedIssues,
		HasIssues:      a.HasIssues || a.IncludedIssues != nil,
	}
	updated, err := s.UpdateReleasePlan(ctx, relID, patch)
	if err != nil {
		return nil, err
	}
	recordMCPChange(ctx, updated.ReleaseID, fmt.Sprintf("릴리즈 %s (%s) 계획을 업데이트했습니다.", updated.ReleaseID, updated.Version), "/releases")
	return map[string]any{
		"updated":    true,
		"release_id": updated.ReleaseID,
		"version":    updated.Version,
		"state":      updated.State,
		"release":    updated,
	}, nil
}

func (s *Service) mcpReleaseUpdateMilestone(ctx context.Context, st archetype.Seat, args json.RawMessage) (any, error) {
	if st.Zone != zone.Secure {
		return nil, zone.ErrZoneWriteDownDenied
	}
	var a struct {
		ReleaseID    string `json:"release_id"`
		MilestoneID  string `json:"milestone_id"`
		Status       string `json:"status"`
		ArtifactURI  string `json:"artifact_uri"`
		EvidenceName string `json:"evidence_name"`
		EvidenceVal  string `json:"evidence_value"`
		EvidenceURL  string `json:"evidence_url"`
		Comment      string `json:"comment"`
		Report       string `json:"report"`
		Checklist    []struct {
			ID      string `json:"id"`
			Label   string `json:"label"`
			Checked bool   `json:"checked"`
		} `json:"checklist"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, fmt.Errorf("invalid arguments: %w", err)
	}
	relID := strings.TrimSpace(a.ReleaseID)
	msID := strings.TrimSpace(a.MilestoneID)
	if relID == "" || msID == "" {
		return nil, errors.New("release_id and milestone_id are required")
	}
	// Hard Constraint 4: Verification case sessions may only update their own bound (release_id, milestone_id).
	if scope, ok := ctx.Value(mcpCallerScopeKey{}).(MCPCallerScope); ok && scope.VerificationTarget != nil {
		if relID != strings.TrimSpace(scope.VerificationTarget.ReleaseID) || msID != strings.TrimSpace(scope.VerificationTarget.MilestoneID) {
			return nil, fmt.Errorf("%w: allowed=%s:%s requested=%s:%s",
				ErrVerificationMilestoneScopeDenied,
				scope.VerificationTarget.ReleaseID, scope.VerificationTarget.MilestoneID,
				relID, msID)
		}
	}
	rels, err := s.ListReleases(ctx, st.Zone)
	if err != nil {
		return nil, err
	}
	rel, relFound := rels[relID]
	if wsScope, role, scoped := s.mcpScopedWorkspace(ctx); scoped {
		if role == "viewer" {
			return nil, errors.New("viewer role cannot modify releases")
		}
		if !relFound || rel.WorkspaceID != wsScope.ID {
			return nil, fmt.Errorf("release %q not found", relID)
		}
	}
	status := delivery.MilestoneStatus(strings.TrimSpace(a.Status))
	if status == delivery.MilestoneWaived {
		return nil, errors.New("waived status requires operator approval in inbox")
	}
	var evs []delivery.TestEvidence
	if strings.TrimSpace(a.EvidenceName) != "" && strings.TrimSpace(a.EvidenceVal) != "" {
		evs = append(evs, delivery.TestEvidence{
			Name:  strings.TrimSpace(a.EvidenceName),
			Value: strings.TrimSpace(a.EvidenceVal),
			URL:   strings.TrimSpace(a.EvidenceURL),
		})
	}
	var metaPatch *MilestoneMetaPatch
	commentText := strings.TrimSpace(a.Comment)
	reportText := strings.TrimSpace(a.Report)
	if reportText != "" {
		if commentText != "" {
			commentText = commentText + "\n\n" + reportText
		} else {
			commentText = reportText
		}
	}
	if commentText != "" || len(a.Checklist) > 0 {
		mp := MilestoneMetaPatch{AddComment: commentText}
		if len(a.Checklist) > 0 {
			var existing []delivery.ChecklistItem
			if relFound {
				for _, m := range rel.TestSchedule {
					if m.MilestoneID == msID {
						existing = slices.Clone(m.Checklist)
						break
					}
				}
			}
			byID := make(map[string]int, len(existing))
			for i, item := range existing {
				byID[strings.TrimSpace(item.ID)] = i
			}
			for _, upd := range a.Checklist {
				uid := strings.TrimSpace(upd.ID)
				ulbl := strings.TrimSpace(upd.Label)
				if idx, ok := byID[uid]; ok && uid != "" {
					existing[idx].Checked = upd.Checked
					if ulbl != "" {
						existing[idx].Label = ulbl
					}
				} else if ulbl != "" || uid != "" {
					if uid == "" {
						uid = fmt.Sprintf("chk-%d", len(existing)+1)
					}
					if ulbl == "" {
						ulbl = uid
					}
					byID[uid] = len(existing)
					existing = append(existing, delivery.ChecklistItem{
						ID:      uid,
						Label:   ulbl,
						Checked: upd.Checked,
					})
				}
			}
			mp.Checklist = &existing
		}
		metaPatch = &mp
	}
	var curStatus delivery.MilestoneStatus
	if relFound {
		for _, m := range rel.TestSchedule {
			if m.MilestoneID == msID {
				curStatus = m.Status
				break
			}
		}
	}
	var updated delivery.Release
	if len(evs) > 0 && curStatus != "" && curStatus != status {
		// Transition status and checklist/comment first, then attach evidence in the target status.
		updated, _, err = s.UpdateReleaseMilestoneWithMeta(ctx, relID, msID, status, a.ArtifactURI, "", "agent:"+st.SeatID, metaPatch)
		if err != nil {
			return nil, err
		}
		updated, _, err = s.UpdateReleaseMilestone(ctx, relID, msID, status, a.ArtifactURI, "", "agent:"+st.SeatID, evs...)
		if err != nil {
			return nil, err
		}
	} else {
		updated, _, err = s.UpdateReleaseMilestoneWithMeta(ctx, relID, msID, status, a.ArtifactURI, "", "agent:"+st.SeatID, metaPatch, evs...)
		if err != nil {
			return nil, err
		}
	}
	recordMCPChange(ctx, updated.ReleaseID, fmt.Sprintf("릴리즈 %s 검증 단계 %s 상태를 %s로 변경했습니다.", updated.ReleaseID, msID, status), "/releases")
	return map[string]any{
		"updated":      true,
		"release_id":   updated.ReleaseID,
		"milestone_id": msID,
		"status":       status,
		"release":      updated,
	}, nil
}

func (s *Service) mcpReleaseRequestDeploy(ctx context.Context, st archetype.Seat, args json.RawMessage) (any, error) {
	if st.Zone != zone.Secure {
		return nil, zone.ErrZoneWriteDownDenied
	}
	var a struct {
		ReleaseID    string `json:"release_id"`
		CaseID       string `json:"case_id"`
		CandidateSHA string `json:"candidate_sha"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, fmt.Errorf("invalid release deploy approval arguments: %w", err)
	}
	relID := strings.TrimSpace(a.ReleaseID)
	if relID == "" {
		return nil, errors.New("release_id is required")
	}
	wsScope, role, scoped := s.mcpScopedWorkspace(ctx)
	if scoped && role == "viewer" {
		return nil, errors.New("viewer role cannot request deployment approval")
	}
	rels, err := s.ListReleases(ctx, st.Zone)
	if err != nil {
		return nil, err
	}
	rel, ok := rels[relID]
	if !ok || (scoped && rel.WorkspaceID != wsScope.ID) {
		return nil, fmt.Errorf("release %q not found", relID)
	}
	candidateSHA := strings.TrimSpace(a.CandidateSHA)
	if candidateSHA == "" {
		candidateSHA = strings.TrimSpace(rel.Deployment.CandidateSHA)
	}
	decID, err := s.NextDeployDecisionIDForCase(ctx, relID, "")
	if err != nil {
		return nil, err
	}
	if err := s.RequestDeployApprovalWithCandidate(ctx, "", decID, relID, candidateSHA); err != nil {
		return nil, err
	}
	s.notifyRuntimeChange(zone.Secure)
	recordMCPChange(ctx, relID, fmt.Sprintf("결정 수신함에 릴리즈 %s 운영 배포 승인 요청(%s)을 상정했습니다.", relID, decID), "/inbox")
	return map[string]any{
		"requested":     true,
		"decision_id":   decID,
		"release_id":    relID,
		"candidate_sha": candidateSHA,
		"inbox_path":    "/inbox",
	}, nil
}

func (s *Service) mcpReleaseRequestWaive(ctx context.Context, st archetype.Seat, args json.RawMessage) (any, error) {
	if st.Zone != zone.Secure {
		return nil, zone.ErrZoneWriteDownDenied
	}
	var a struct {
		ReleaseID   string `json:"release_id"`
		MilestoneID string `json:"milestone_id"`
		Reason      string `json:"reason"`
		CaseID      string `json:"case_id"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, fmt.Errorf("invalid release waive request arguments: %w", err)
	}
	relID := strings.TrimSpace(a.ReleaseID)
	msID := strings.TrimSpace(a.MilestoneID)
	reason := strings.TrimSpace(a.Reason)
	if relID == "" || msID == "" || reason == "" {
		return nil, errors.New("release_id, milestone_id, and reason are required")
	}
	wsScope, role, scoped := s.mcpScopedWorkspace(ctx)
	if scoped && role == "viewer" {
		return nil, errors.New("viewer role cannot request milestone waive")
	}
	rels, err := s.ListReleases(ctx, st.Zone)
	if err != nil {
		return nil, err
	}
	rel, ok := rels[relID]
	if !ok || (scoped && rel.WorkspaceID != wsScope.ID) {
		return nil, fmt.Errorf("release %q not found", relID)
	}
	decID := fmt.Sprintf("dec_waive_%s_%s", relID, msID)
	if err := s.RequestMilestoneWaive(ctx, "", decID, relID, msID, reason); err != nil {
		return nil, err
	}
	s.notifyRuntimeChange(zone.Secure)
	recordMCPChange(ctx, relID, fmt.Sprintf("결정 수신함에 릴리즈 %s 검증 단계 %s 면제 승인 요청(%s)을 상정했습니다.", relID, msID, decID), "/inbox")
	return map[string]any{
		"requested":    true,
		"decision_id":  decID,
		"release_id":   relID,
		"milestone_id": msID,
		"inbox_path":   "/inbox",
	}, nil
}

func (s *Service) mcpHubRequestDeclassify(ctx context.Context, st archetype.Seat, args json.RawMessage) (any, error) {
	if st.Zone != zone.Secure {
		return nil, zone.ErrZoneWriteDownDenied
	}
	var a struct {
		SourceURI  string `json:"source_uri"`
		Summary    string `json:"summary"`
		CaseID     string `json:"case_id"`
		DecisionID string `json:"decision_id"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, fmt.Errorf("invalid declassify request arguments: %w", err)
	}
	srcURI := strings.TrimSpace(a.SourceURI)
	summary := strings.TrimSpace(a.Summary)
	caseID := strings.TrimSpace(a.CaseID)
	if srcURI == "" || summary == "" || caseID == "" {
		return nil, errors.New("source_uri, summary, and case_id are required")
	}
	wsScope, role, scoped := s.mcpScopedWorkspace(ctx)
	if scoped && role == "viewer" {
		return nil, errors.New("viewer role cannot request declassification")
	}
	c, cErr := s.LoadCase(ctx, caseID)
	if cErr != nil || c == nil || c.Zone != zone.Secure || (scoped && c.WorkspaceID != wsScope.ID) {
		return nil, fmt.Errorf("case %q unavailable", caseID)
	}
	decID := strings.TrimSpace(a.DecisionID)
	if decID == "" {
		decID = "dec_declass_" + sha256Hex([]byte(caseID + "|" + srcURI + "|" + summary))[:8]
	}
	rec, err := s.RequestDeclassification(ctx, caseID, decID, srcURI, summary)
	if err != nil {
		return nil, err
	}
	s.notifyRuntimeChange(zone.Secure)
	recordMCPChange(ctx, srcURI, fmt.Sprintf("결정 수신함에 산출물 %s 보안 반출 승인 요청(%s)을 상정했습니다.", srcURI, decID), "/inbox")
	return map[string]any{
		"requested":   true,
		"decision_id": decID,
		"case_id":     caseID,
		"source_uri":  srcURI,
		"record":      rec,
		"inbox_path":  "/inbox",
	}, nil
}

func (s *Service) mcpHubPublishArtifact(ctx context.Context, st archetype.Seat, args json.RawMessage) (any, error) {
	if s.Artifacts() == nil {
		return nil, errors.New("artifact hub store is not configured")
	}
	if !st.Zone.Valid() {
		return nil, zone.ErrInvalidZone
	}
	var a struct {
		Name        string   `json:"name"`
		Content     string   `json:"content"`
		Title       string   `json:"title"`
		CaseID      string   `json:"case_id"`
		ContentType string   `json:"content_type"`
		DerivedFrom []string `json:"derived_from"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return nil, fmt.Errorf("invalid publish artifact arguments: %w", err)
	}
	rawName := strings.TrimSpace(a.Name)
	if rawName == "" {
		return nil, errors.New("name is required")
	}
	if strings.TrimSpace(a.Content) == "" {
		return nil, errors.New("content is required")
	}

	wsScope, role, scoped := s.mcpScopedWorkspace(ctx)
	if scoped && role == "viewer" {
		return nil, errors.New("viewer role cannot publish artifacts")
	}

	baseURI := rawName
	version := 0
	if idx := strings.LastIndex(rawName, "@v"); idx > 0 {
		vStr := strings.TrimSpace(rawName[idx+2:])
		parsedV, err := strconv.Atoi(vStr)
		if err != nil || parsedV <= 0 {
			return nil, fmt.Errorf("invalid artifact version suffix in %q", rawName)
		}
		baseURI = strings.TrimSpace(rawName[:idx])
		version = parsedV
	}
	if baseURI == "" || strings.HasPrefix(baseURI, "/") || strings.Contains(baseURI, "..") || strings.Contains(baseURI, "\\") {
		return nil, fmt.Errorf("invalid artifact name %q", rawName)
	}

	caseID := strings.TrimSpace(a.CaseID)
	wsID := ""
	if scoped {
		wsID = wsScope.ID
	}
	if caseID != "" {
		c, cErr := s.LoadCase(ctx, caseID)
		if cErr != nil || c == nil {
			return nil, fmt.Errorf("case %q not found", caseID)
		}
		if st.Zone == zone.Open && c.Zone == zone.Secure {
			return nil, zone.ErrZoneWriteDownDenied
		}
		if scoped && c.WorkspaceID != wsScope.ID {
			return nil, fmt.Errorf("case %q unavailable in workspace %q", caseID, wsScope.ID)
		}
		if wsID == "" && c.WorkspaceID != "" {
			wsID = c.WorkspaceID
		}
	}

	title := strings.TrimSpace(a.Title)
	if title == "" {
		title = baseURI
	}

	// Open-zone publication must pass declassification secret scanning (fail closed).
	if st.Zone == zone.Open {
		if s.declass == nil {
			return nil, fmt.Errorf("%w: open-zone secret scanner is not configured", zone.ErrZoneWriteDownDenied)
		}
		if scan := s.declass.Scan(title + "\n" + a.Content); !scan.Passed {
			return nil, fmt.Errorf("%w: open-zone artifact blocked by secret scan (%s)", zone.ErrZoneWriteDownDenied, strings.Join(scan.Findings, ", "))
		}
	}

	s.hubPublishMu.Lock()
	defer s.hubPublishMu.Unlock()
	// Auto-assign the next monotonic version when @vN is omitted.
	existing, err := s.Artifacts().ListVisible(ctx, st.Zone)
	if err != nil {
		return nil, err
	}
	maxVer := 0
	for _, rec := range existing {
		if rec.OriginZone != st.Zone || rec.ArtifactURI != baseURI {
			continue
		}
		if version == rec.Version && rec.WorkspaceID != wsID {
			return nil, fmt.Errorf("artifact version unavailable")
		}
		maxVer = max(maxVer, rec.Version)
	}
	if version == 0 {
		version = maxVer + 1
	}

	contentType := strings.TrimSpace(a.ContentType)
	if contentType == "" {
		contentType = "text/markdown"
	}
	kind := "markdown_deliverable"
	if strings.Contains(strings.ToLower(contentType), "json") {
		kind = "json_deliverable"
	} else if !strings.EqualFold(contentType, "text/markdown") {
		kind = contentType
	}

	derivedFrom := make([]string, 0, len(a.DerivedFrom))
	for _, ref := range a.DerivedFrom {
		if clean := strings.TrimSpace(ref); clean != "" {
			derivedFrom = append(derivedFrom, clean)
		}
	}

	routineRunCtx, hasRoutineCtx := routineRunContextFrom(ctx)
	sourceRoutineID := ""
	sourceRoutineRunID := ""
	if hasRoutineCtx {
		sourceRoutineID = strings.TrimSpace(routineRunCtx.RoutineID)
		sourceRoutineRunID = strings.TrimSpace(routineRunCtx.RunID)
		if wsID == "" && strings.TrimSpace(routineRunCtx.WorkspaceID) != "" {
			wsID = strings.TrimSpace(routineRunCtx.WorkspaceID)
		}
	}

	digest := sha256Hex([]byte(a.Content))
	rec := port.ArtifactRecord{
		ArtifactURI:        baseURI,
		Version:            version,
		SHA256:             digest,
		Title:              title,
		Kind:               kind,
		Canonical:          true,
		ProducerSeat:       strings.TrimSpace(st.SeatID),
		ProducerArchetype:  strings.TrimSpace(string(st.ArchetypeID)),
		SourceCaseID:       caseID,
		SourceRoutineID:    sourceRoutineID,
		SourceRoutineRunID: sourceRoutineRunID,
		WorkspaceID:        wsID,
		OriginZone:         st.Zone,
		DerivedFrom:        derivedFrom,
		Content:            a.Content,
	}
	if err := s.Artifacts().Publish(ctx, rec); err != nil {
		return nil, err
	}
	if hasRoutineCtx {
		routineRunCtx.recordArtifact(baseURI, version, title)
	}
	s.notifyRuntimeChange(st.Zone)
	artifactRef := fmt.Sprintf("%s@v%d", baseURI, version)
	recordMCPChange(ctx, artifactRef, fmt.Sprintf("산출물 %s을(를) /hub 위키에 게시했습니다.", artifactRef), "/hub")
	return map[string]any{
		"published":             true,
		"artifact_uri":          artifactRef,
		"base_uri":              baseURI,
		"version":               version,
		"sha256":                digest,
		"zone":                  string(st.Zone),
		"title":                 title,
		"content_type":          contentType,
		"case_id":               caseID,
		"source_routine_id":     sourceRoutineID,
		"source_routine_run_id": sourceRoutineRunID,
		"workspace_id":          wsID,
		"derived_from":          derivedFrom,
		"hub_path":              "/hub",
	}, nil
}

func (s *Service) mcpHubArtifactInWorkspace(ctx context.Context, z zone.Zone, wsID string, rec port.ArtifactRecord, wsCases, wsReleases, wsSeats map[string]bool) bool {
	if rec.WorkspaceID != "" {
		return rec.WorkspaceID == wsID
	}
	if rec.SourceCaseID != "" {
		return wsCases[rec.SourceCaseID]
	}
	if strings.HasPrefix(rec.ArtifactURI, "releases/") {
		rest := strings.TrimPrefix(rec.ArtifactURI, "releases/")
		for rid := range wsReleases {
			if rest == rid || strings.HasPrefix(rest, rid+"/") || strings.HasPrefix(rest, rid+"@") {
				return true
			}
		}
		return false
	}
	return rec.ProducerSeat != "" && wsSeats[rec.ProducerSeat]
}

func (s *Service) mcpHubWorkspaceSets(ctx context.Context, z zone.Zone, wsID string) (map[string]bool, map[string]bool, map[string]bool) {
	wsCases := make(map[string]bool)
	wsReleases := make(map[string]bool)
	wsSeats := make(map[string]bool)
	if ws, ok := s.Workspace(wsID); ok {
		for _, sid := range ws.Seats {
			if clean := strings.TrimSpace(sid); clean != "" {
				wsSeats[clean] = true
			}
		}
	}
	if s.store != nil {
		if cids, err := s.store.ListCases(ctx); err == nil {
			for _, cid := range cids {
				if c, err := s.LoadCase(ctx, cid); err == nil && c != nil && c.WorkspaceID == wsID {
					wsCases[c.ID] = true
				}
			}
		}
	}
	if rels, err := s.ListReleases(ctx, z); err == nil {
		for _, rel := range rels {
			if rel.WorkspaceID == wsID {
				wsReleases[rel.ReleaseID] = true
			}
		}
	}
	return wsCases, wsReleases, wsSeats
}

func (s *Service) mcpHubOverview(ctx context.Context, st archetype.Seat, args json.RawMessage) (any, error) {
	var a struct {
		ArtifactURI string `json:"artifact_uri"`
		WorkspaceID string `json:"workspace_id"`
		Query       string `json:"query"`
	}
	if len(args) > 0 {
		_ = json.Unmarshal(args, &a)
	}
	z := st.Zone
	wsScope, _, scoped := s.mcpScopedWorkspace(ctx)
	wsFilter := strings.TrimSpace(a.WorkspaceID)
	if scoped {
		wsFilter = wsScope.ID
	}
	if s.Artifacts() == nil {
		if strings.TrimSpace(a.ArtifactURI) != "" {
			return nil, fmt.Errorf("artifact %q not found", strings.TrimSpace(a.ArtifactURI))
		}
		return map[string]any{
			"zone":      string(z),
			"count":     0,
			"artifacts": []any{},
		}, nil
	}

	list, err := s.Artifacts().ListVisible(ctx, z)
	if err != nil {
		return nil, err
	}
	tainted, _ := s.TransitiveTaintedArtifacts(ctx, z)
	var wsCases, wsReleases, wsSeats map[string]bool
	if wsFilter != "" {
		wsCases, wsReleases, wsSeats = s.mcpHubWorkspaceSets(ctx, z, wsFilter)
	}

	visible := make([]port.ArtifactRecord, 0, len(list))
	for _, rec := range list {
		if z == zone.Open && rec.OriginZone != zone.Open {
			continue
		}
		if wsFilter != "" && !s.mcpHubArtifactInWorkspace(ctx, z, wsFilter, rec, wsCases, wsReleases, wsSeats) {
			continue
		}
		visible = append(visible, rec)
	}

	if wantRaw := strings.TrimSpace(a.ArtifactURI); wantRaw != "" {
		wantBase := wantRaw
		wantVer := 0
		if idx := strings.LastIndex(wantRaw, "@v"); idx > 0 {
			wantBase = wantRaw[:idx]
			_, _ = fmt.Sscanf(wantRaw[idx+2:], "%d", &wantVer)
		}
		var matched *port.ArtifactRecord
		var versions []int
		for i := range visible {
			rec := visible[i]
			if rec.ArtifactURI != wantBase {
				continue
			}
			versions = append(versions, rec.Version)
			if wantVer > 0 {
				if rec.Version == wantVer {
					cp := rec
					matched = &cp
				}
			} else if matched == nil || rec.Version > matched.Version {
				cp := rec
				matched = &cp
			}
		}
		if matched == nil {
			if z == zone.Open {
				if secList, sErr := s.Artifacts().ListVisible(ctx, zone.Secure); sErr == nil {
					for _, rec := range secList {
						if rec.ArtifactURI == wantBase && (wantVer == 0 || rec.Version == wantVer) {
							return nil, zone.ErrZoneWriteDownDenied
						}
					}
				}
			}
			return nil, fmt.Errorf("artifact %q not found", wantRaw)
		}
		slices.Sort(versions)
		key := fmt.Sprintf("%s@v%d", matched.ArtifactURI, matched.Version)
		content := matched.Content
		if content == "" {
			if bodyBytes, _, cErr := s.Artifacts().ReadContent(ctx, z, key); cErr == nil && len(bodyBytes) > 0 {
				content = string(bodyBytes)
			}
		}
		const maxContentBytes = 16384
		if len(content) > maxContentBytes {
			content = content[:maxContentBytes] + "\n\n... (truncated)"
		}
		res := map[string]any{
			"artifact_ref":  key,
			"artifact_uri":  matched.ArtifactURI,
			"version":       matched.Version,
			"versions":      versions,
			"title":         matched.Title,
			"kind":          matched.Kind,
			"origin_zone":   string(matched.OriginZone),
			"workspace_id":  matched.WorkspaceID,
			"producer_seat": matched.ProducerSeat,
			"tainted":       tainted[key],
			"stale":         matched.Stale,
			"derived_from":  matched.DerivedFrom,
			"sha256":        matched.SHA256,
			"content":       content,
		}
		if z == zone.Secure || matched.OriginZone == zone.Open {
			res["source_case_id"] = matched.SourceCaseID
			if matched.SourceRoutineID != "" {
				res["source_routine_id"] = matched.SourceRoutineID
			}
			if matched.SourceRoutineRunID != "" {
				res["source_routine_run_id"] = matched.SourceRoutineRunID
			}
		}
		return res, nil
	}

	q := strings.ToLower(strings.TrimSpace(a.Query))
	type artifactSummary struct {
		ArtifactRef        string   `json:"artifact_ref"`
		ArtifactURI        string   `json:"artifact_uri"`
		Version            int      `json:"version"`
		Title              string   `json:"title"`
		Kind               string   `json:"kind,omitempty"`
		OriginZone         string   `json:"origin_zone"`
		WorkspaceID        string   `json:"workspace_id,omitempty"`
		SourceCaseID       string   `json:"source_case_id,omitempty"`
		SourceRoutineID    string   `json:"source_routine_id,omitempty"`
		SourceRoutineRunID string   `json:"source_routine_run_id,omitempty"`
		ProducerSeat       string   `json:"producer_seat,omitempty"`
		Tainted            bool     `json:"tainted,omitempty"`
		Stale              bool     `json:"stale,omitempty"`
		DerivedFrom        []string `json:"derived_from,omitempty"`
	}
	out := make([]artifactSummary, 0, len(visible))
	for _, rec := range visible {
		key := fmt.Sprintf("%s@v%d", rec.ArtifactURI, rec.Version)
		if q != "" {
			hay := strings.ToLower(key + " " + rec.Title + " " + rec.Kind + " " + rec.SourceCaseID + " " + rec.SourceRoutineID + " " + rec.SourceRoutineRunID + " " + rec.ProducerSeat)
			if !strings.Contains(hay, q) {
				continue
			}
		}
		out = append(out, artifactSummary{
			ArtifactRef:        key,
			ArtifactURI:        rec.ArtifactURI,
			Version:            rec.Version,
			Title:              rec.Title,
			Kind:               rec.Kind,
			OriginZone:         string(rec.OriginZone),
			WorkspaceID:        rec.WorkspaceID,
			SourceCaseID:       rec.SourceCaseID,
			SourceRoutineID:    rec.SourceRoutineID,
			SourceRoutineRunID: rec.SourceRoutineRunID,
			ProducerSeat:       rec.ProducerSeat,
			Tainted:            tainted[key],
			Stale:              rec.Stale,
			DerivedFrom:        rec.DerivedFrom,
		})
	}
	slices.SortFunc(out, func(a, b artifactSummary) int {
		if c := strings.Compare(a.ArtifactURI, b.ArtifactURI); c != 0 {
			return c
		}
		return b.Version - a.Version
	})
	if len(out) > 60 {
		out = out[:60]
	}
	return map[string]any{
		"zone":      string(z),
		"count":     len(out),
		"artifacts": out,
	}, nil
}
