package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func (s *Service) judgeFor(z zone.Zone) port.JudgmentProvider {
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	return s.judges[z]
}

type completionWorkflowContext struct {
	WorktreeClosed bool
	AutoPREnabled  bool
}

func evaluateCompletion(ctx context.Context, j port.JudgmentProvider, goal, request, report string, todos []CaseStep, changed bool, wf completionWorkflowContext) (port.Judgment, error) {
	if j == nil {
		return port.Judgment{}, nil
	}
	r, err := j.Judge(ctx,
		"Assess whether the requested deliverable is fulfilled. A follow-up offer does not require user input. "+
			"Pre-existing baseline or sandbox-restricted test failures unrelated to the requested change (when clearly reported) do not make a completed implementation incomplete. "+
			"When auto_pr is true, NERV creates the commit, pushes the branch, and opens the pull request AFTER the agent turn ends; never mark a turn incomplete because a PR number or PR URL is not yet created. "+
			"When worktree_closed is true, close_worktree has already succeeded for this turn; never ask the agent to call or re-verify close_worktree. "+
			"When repository_change is true and worktree_closed is false, the agent has not finished NERV's worktree protocol yet—mark incomplete and remind it to call close_worktree after verification. "+
			"Do not mark complete if required todos remain pending/in_progress or if the agent stopped on an unresolved blocker without requesting operator input via ask_operator. "+
			"Use verdict complete, incomplete, or needs_input (only when the user must supply a decision or missing information). Explain what is missing or ask the concrete question.",
		map[string]any{
			"goal":              goal,
			"request":           request,
			"result":            report,
			"todos":             todos,
			"repository_change": changed,
			"worktree_closed":   wf.WorktreeClosed,
			"auto_pr":           wf.AutoPREnabled,
		},
	)
	if err != nil {
		return r, err
	}
	switch r.Verdict {
	case "complete", "incomplete", "needs_input":
		return r, nil
	}
	return r, errors.New("invalid completion verdict")
}

func judgeRanking(ctx context.Context, j port.JudgmentProvider, instruction, goal string, candidates map[string]string, limit int) (port.Judgment, error) {
	r, err := j.Judge(ctx, instruction+" Return ids selected from candidates in descending order of relevance.", map[string]any{"request": goal, "candidates": candidates})
	if err != nil {
		return r, err
	}
	if r.IDs == nil || len(r.IDs) > limit {
		return r, errors.New("invalid judge ranking length")
	}
	seen := map[string]bool{}
	for _, id := range r.IDs {
		if _, ok := candidates[id]; !ok || seen[id] {
			return r, fmt.Errorf("judge selected an unavailable candidate")
		}
		seen[id] = true
	}
	return r, nil
}

func (s *Service) recommendedSeat(ctx context.Context, z zone.Zone, goal string, seats map[string]archetype.Seat, fallback string) (string, error) {
	roles, err := s.TeamRoles(z)
	if err != nil {
		return "", err
	}
	matchByDuty := func() string {
		matched := ""
		for id, st := range seats {
			if st.Zone != z {
				continue
			}
			for _, duty := range roles.duties(id) {
				if strings.Contains(strings.ToLower(goal), strings.ToLower(duty)) {
					if matched != "" && matched != id {
						return fallback
					}
					matched = id
					break
				}
			}
		}
		if matched != "" {
			return matched
		}
		return fallback
	}
	j := s.judgeFor(z)
	if j == nil {
		return matchByDuty(), nil
	}
	candidates := map[string]string{}
	for id, st := range seats {
		if st.Zone == z {
			candidates[id] = strings.Join([]string{string(st.ArchetypeID), st.RepoID, strings.Join(st.AllowedNamespaces, ", "), st.Instructions, strings.Join(roles.duties(id), "\n")}, "\n")
		}
	}
	if len(candidates) == 0 {
		return "", nil
	}
	if len(candidates) == 1 {
		for id := range candidates {
			return id, nil
		}
	}
	r, err := judgeRanking(ctx, j, "Choose at most one suitable seat based on capabilities, repository scope and instructions.", goal, candidates, 1)
	if err != nil || len(r.IDs) == 0 {
		// Fall back to deterministic routing when Judge fails or returns no selection.
		return matchByDuty(), nil
	}
	return r.IDs[0], nil
}

// RoleGapDiagnosis summarizes the Judge agent's assessment of missing or overlapping responsibilities in a zone.
type RoleGapDiagnosis struct {
	Zone            zone.Zone `json:"zone"`
	Verdict         string    `json:"verdict"` // "balanced" | "gaps_found"
	Summary         string    `json:"summary"`
	SuggestedRoles  []string  `json:"suggested_roles,omitempty"`
	SeatsCount      int       `json:"seats_count"`
	UnassignedSeats []string  `json:"unassigned_seats,omitempty"`
}

// DiagnoseTeamRoleGaps asks the zone's JudgeAgent to inspect registered seats and identify missing or overlapping roles.
func (s *Service) DiagnoseTeamRoleGaps(ctx context.Context, z zone.Zone) (RoleGapDiagnosis, error) {
	if !z.Valid() {
		return RoleGapDiagnosis{}, zone.ErrInvalidZone
	}
	if err := s.checkZoneAllowedByTier(z); err != nil {
		return RoleGapDiagnosis{}, err
	}
	j := s.judgeFor(z)
	if j == nil {
		return RoleGapDiagnosis{}, errors.New("이 구역에 판정(Judge) 에이전트가 설정되어 있지 않습니다. 먼저 판정 에이전트를 저장하세요.")
	}
	seats, err := s.ListSeats(ctx, z)
	if err != nil {
		return RoleGapDiagnosis{}, err
	}
	roles, _ := s.TeamRoles(z)
	ids := make([]string, 0, len(seats))
	for id, st := range seats {
		if st.Zone == z {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	seatSummaries := make([]map[string]any, 0, len(ids))
	var unassigned []string
	for _, id := range ids {
		st := seats[id]
		resp := strings.TrimSpace(st.Responsibility)
		if resp == "" {
			if ds := roles.Duties(id); len(ds) > 0 {
				resp = strings.Join(ds, ", ")
			}
		}
		if resp == "" {
			unassigned = append(unassigned, id)
		}
		seatSummaries = append(seatSummaries, map[string]any{
			"seat_id":      id,
			"archetype":    st.ArchetypeID,
			"repo":         st.RepoID,
			"delegate":     st.Delegate,
			"model":        st.Model,
			"namespaces":   st.AllowedNamespaces,
			"responsibility": resp,
			"instructions": st.Instructions,
			"capabilities": st.EffectiveRequiredCapabilities(),
		})
	}
	evidence := map[string]any{
		"zone":             z,
		"repos":            s.ConfiguredRepoIDs(z),
		"seats":            seatSummaries,
		"unassigned_seats": unassigned,
	}
	instruction := "Audit the current agent team roster for this software delivery zone. Identify missing critical roles (such as architecture/review, QA/E2E verification, security/release ops, frontend/backend coverage) and any unclear or overlapping responsibilities. Set verdict to \"balanced\" if coverage is sufficient or \"gaps_found\" if roles are missing or unclear. Write a concise, actionable Korean analysis in reason. Put 0 to 5 concise Korean role names to add or strengthen into ids (e.g. \"QA/E2E 검증 전담\", \"보안/반출 검토\")."
	res, err := j.Judge(ctx, instruction, evidence)
	if err != nil {
		return RoleGapDiagnosis{}, err
	}
	verdict := strings.TrimSpace(res.Verdict)
	if verdict != "balanced" && verdict != "gaps_found" {
		if len(res.IDs) > 0 || len(unassigned) > 0 || len(ids) == 0 {
			verdict = "gaps_found"
		} else {
			verdict = "balanced"
		}
	}
	suggested := make([]string, 0, len(res.IDs))
	seen := map[string]bool{}
	for _, item := range res.IDs {
		clean := strings.TrimSpace(item)
		if clean != "" && !seen[clean] {
			seen[clean] = true
			suggested = append(suggested, clean)
		}
	}
	return RoleGapDiagnosis{
		Zone:            z,
		Verdict:         verdict,
		Summary:         strings.TrimSpace(res.Reason),
		SuggestedRoles:  suggested,
		SeatsCount:      len(ids),
		UnassignedSeats: unassigned,
	}, nil
}

func (s *Service) assessCaseTurn(ctx context.Context, c *caseflow.Case, request, report string, steps []CaseStep, changed bool, wf completionWorkflowContext, out *port.RunOutput) (bool, string) {
	v, err := evaluateCompletion(ctx, s.judgeFor(c.Zone), c.Goal, request, report, steps, changed, wf)
	if err != nil {
		// Fall back to default harness completion handling when Judge output remains malformed after retries.
		return false, ""
	}
	switch v.Verdict {
	case "incomplete":
		return false, v.Reason
	case "needs_input":
		out.QuestionText = v.Reason
		return true, ""
	}
	return false, ""
}
