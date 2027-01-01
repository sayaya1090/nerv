package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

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
	branch         string
	repairEvidence *bool
	turn           completionTurn
	history        *completionHistory
	AutoPREnabled  bool
	PostMerge      *postMergeCheck
}

func evaluateCompletion(ctx context.Context, j port.JudgmentProvider, goal, request, report string, todos []CaseStep, changed bool, wf completionWorkflowContext) (port.Judgment, error) {
	if j == nil {
		return port.Judgment{}, nil
	}
	instruction, input := completionInput(goal, request, report, todos, changed, wf)
	r, err := j.Judge(ctx, instruction, input)
	// A judge may ask for the future readback even without a corresponding todo.
	// Require a separate affirmative local verdict, never infer it from prose.
	if err == nil && validateCompletion(r) == nil && wf.PostMerge != nil && wf.AutoPREnabled && changed && r.Verdict == "incomplete" && len(r.IDs) == 1 && r.IDs[0] != "" && r.IDs[0] == wf.PostMerge.verifier() && !preMergeOnly(r.Reason) {
		input["previous_objection"] = r.Reason
		r, err = j.Judge(ctx, instruction+" Reassess pre-merge requirements once. Require explicit local evidence. Only the listed readback can wait.", input)
	}
	if err != nil {
		return r, err
	}
	if r.Verdict == "incomplete" && wf.history != nil && len(wf.history.Evidence) > 0 && !detailedRejection(r.Reason) {
		return r, errInvalidCompletion
	}
	return r, validateCompletion(r)
}

func completionInput(goal, request, report string, todos []CaseStep, changed bool, wf completionWorkflowContext) (string, map[string]any) {
	phase := ""
	if wf.PostMerge != nil && wf.AutoPREnabled && changed {
		phase = "Evaluate pre_merge requirements now. Only the exact verification_kind in post_merge_check can wait for NERV to verify on the merged candidate. If this alone causes an incomplete verdict, return just that verification_kind in ids. Never defer missing implementation, local tests, permissions, approval, security or independent QA. "
	}
	instruction := phase +
		"Assess whether the requested deliverable is fulfilled. A follow-up offer does not require user input. " +
		"Pre-existing baseline or sandbox-restricted test failures unrelated to the requested change (when clearly reported) do not make a completed implementation incomplete. " +
		"NERV harness automatically manages, commits, and closes the Git worktree after the agent turn ends; never mark a turn incomplete for worktree closing or committing. " +
		"When auto_pr is true, NERV creates the commit, pushes the branch, and opens the pull request AFTER the agent turn ends; never mark a turn incomplete because a PR number or PR URL is not yet created. " +
		"Do not mark complete if required todos remain pending/in_progress or if the agent stopped on an unresolved blocker without requesting operator input via ask_operator. " +
		"Use verdict complete, incomplete, or needs_input (only when the user must supply a decision or missing information). For incomplete, give a concrete reason, unmet criteria and specific required evidence together in reason, using these literal headings in order: 사유, 미충족 기준, 요구 증빙. Give non-empty text under each heading. Never use a generic placeholder. For needs_input, ask the concrete question."
	input := map[string]any{
		"phase":             "pre_merge",
		"goal":              goal,
		"request":           request,
		"result":            report,
		"todos":             todos,
		"repository_change": changed,
		"auto_pr":           wf.AutoPREnabled,
		"post_merge_check":  wf.PostMerge,
	}
	if wf.history != nil {
		input["case_history"] = wf.history
		instruction += " " + historyRules + " Compare changed_paths with the specifically authorized feature. Out-of-scope changes are incomplete. Evaluate each criterion against the latest valid evidence. Cite decision and result IDs in reason. Only use needs_input for a new unresolved choice, revocation or conflict. State what changed and ask only the remaining question. For needs_input set ids to exactly one of new_decision, scope_change, revoked, conflict. Never request confirmation for evidence the agent can retrieve. Use incomplete for work the agent can do itself."
	}
	return instruction, input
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
			"seat_id":        id,
			"archetype":      st.ArchetypeID,
			"repo":           st.RepoID,
			"delegate":       st.Delegate,
			"model":          st.Model,
			"namespaces":     st.AllowedNamespaces,
			"responsibility": resp,
			"instructions":   st.Instructions,
			"capabilities":   st.EffectiveRequiredCapabilities(),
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

func (s *Service) assessCaseTurn(ctx context.Context, c *caseflow.Case, request, report string, steps []CaseStep, changed bool, wf completionWorkflowContext, out *port.RunOutput) (bool, string, error) {
	v, err := s.judgeCaseCompletion(ctx, c, request, report, steps, changed, wf)
	if err != nil {
		return false, "", err
	}
	switch v.Verdict {
	case "incomplete":
		return false, v.Reason, nil
	case "needs_input":
		out.QuestionText = v.Reason
		return true, "", nil
	}
	return false, "", nil
}
