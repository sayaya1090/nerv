package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func (s *Service) mcpReleaseOverview(ctx context.Context, st archetype.Seat, args json.RawMessage) (any, error) {
	var a struct {
		Retrospective bool   `json:"retrospective"`
		ReleaseID     string `json:"release_id"`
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
	if a.Retrospective && relID == "" {
		return nil, errors.New("retrospective requires release_id")
	}
	if relID != "" {
		rel, ok := rels[relID]
		if !ok || (scoped && rel.WorkspaceID != wsScope.ID) {
			return nil, fmt.Errorf("release %q not found", relID)
		}
		if a.Retrospective {
			if z != zone.Secure || rel.Zone != z {
				return nil, zone.ErrZoneReadDenied
			}
			return s.InspectReleaseRetrospective(ctx, rel, rels), nil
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
		readiness := rel.CheckReadiness(effectiveIssues, resolved, time.Now())
		if z == zone.Secure {
			if err := s.InspectProductionTag(ctx, rel); err != nil {
				readiness.Ready = false
				readiness.Blockers = append(readiness.Blockers, err.Error())
			}
		}
		prRep := s.InspectReleasePRs(ctx, rel)
		if rel.State.CanDeploy() && prRep != nil {
			delivery.ApplyPRReadinessBlockers(&readiness, prRep)
		} else if prRep != nil {
			readiness.Recoveries = prRep.Recoveries
		}
		var target *delivery.Project
		if p, found := s.GetProject(rel.ProjectID, z); found && (!scoped || p.WorkspaceID == wsScope.ID) {
			target = &p
		}
		res := map[string]any{
			"release":           verificationView(rel),
			"deployment_target": target,
			"readiness":         readiness,
		}
		if obs := ReleaseSoak(z, rel); obs != nil {
			res["soak"] = obs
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
		BackMergePolicy *delivery.BackMergePolicy `json:"back_merge_policy,omitempty"`
		ReleaseID       string                    `json:"release_id"`
		ProjectID       string                    `json:"project_id"`
		WorkspaceID     string                    `json:"workspace_id,omitempty"`
		Version         string                    `json:"version"`
		Title           string                    `json:"title,omitempty"`
		State           delivery.ReleaseState     `json:"state"`
		CandidateSHA    string                    `json:"candidate_sha,omitempty"`
		IncludedCases   []string                  `json:"included_cases,omitempty"`
		IncludedIssues  []string                  `json:"included_issues,omitempty"`
		Ready           bool                      `json:"ready"`
		Blockers        []string                  `json:"blockers,omitempty"`
	}
	list := make([]releaseSummary, 0, len(rels))
	for _, rel := range rels {
		if scoped && rel.WorkspaceID != wsScope.ID {
			continue
		}
		effectiveIssues := s.EffectiveIssuesForReadiness(ctx, rel, issues)
		rep := rel.CheckReadiness(effectiveIssues, resolved, time.Now())
		list = append(list, releaseSummary{
			BackMergePolicy: rel.BackMergePolicy,
			ReleaseID:       rel.ReleaseID,
			ProjectID:       rel.ProjectID,
			WorkspaceID:     rel.WorkspaceID,
			Version:         rel.Version,
			Title:           rel.Title,
			State:           rel.State,
			CandidateSHA:    rel.Deployment.CandidateSHA,
			IncludedCases:   rel.IncludedCases,
			IncludedIssues:  rel.IncludedIssue,
			Ready:           rep.Ready,
			Blockers:        rep.Blockers,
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
		if role.IsReadOnly() {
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
	if scoped && role.IsReadOnly() {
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
	if scoped && role.IsReadOnly() {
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
