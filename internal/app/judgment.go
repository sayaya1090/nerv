package app

import (
	"context"
	"errors"
	"fmt"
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

func evaluateCompletion(ctx context.Context, j port.JudgmentProvider, goal, request, report string, todos []CaseStep, changed bool) (port.Judgment, error) {
	if j == nil {
		return port.Judgment{}, nil
	}
	r, err := j.Judge(ctx, "Assess whether the requested deliverable is fulfilled. A follow-up offer does not require user input. Use verdict complete, incomplete, or needs_input (only when the user must supply a decision or missing information). Explain what is missing or ask the concrete question.", map[string]any{"goal": goal, "request": request, "result": report, "todos": todos, "repository_change": changed})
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
	j := s.judgeFor(z)
	if j == nil {
		// An exact responsibility mentioned in the request is an explicit routing hint.
		// Ties leave the existing repository-based default in place.
		matched := ""
		for id, st := range seats {
			if st.Zone != z {
				continue
			}
			for _, duty := range roles.duties(id) {
				if strings.Contains(strings.ToLower(goal), strings.ToLower(duty)) {
					if matched != "" && matched != id {
						return fallback, nil
					}
					matched = id
					break
				}
			}
		}
		if matched != "" {
			return matched, nil
		}
		return fallback, nil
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
	r, err := judgeRanking(ctx, j, "Choose at most one suitable seat based on capabilities, repository scope and instructions.", goal, candidates, 1)
	if err != nil {
		return "", err
	}
	if len(r.IDs) == 0 {
		return "", nil
	}
	return r.IDs[0], nil
}

func (s *Service) assessCaseTurn(ctx context.Context, c *caseflow.Case, request, report string, steps []CaseStep, changed bool, out *port.RunOutput) (bool, string) {
	v, err := evaluateCompletion(ctx, s.judgeFor(c.Zone), c.Goal, request, report, steps, changed)
	if err != nil {
		return false, "판정 실패: " + err.Error()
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
