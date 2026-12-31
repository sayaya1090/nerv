package app

import (
	"fmt"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
)

// Only a committed agent verdict can settle a matching report task. Never
// substitute checklist progress for a runner, another seat or a separate gate.
func settleVerificationTodos(steps []CaseStep, m delivery.TestMilestone, session string, policy *delivery.ReleasePolicy) {
	counts := map[string]int{}
	for _, it := range m.Checklist {
		counts[it.Label]++
		// Case planning imports the exact Markdown title from the verification prompt.
		counts[fmt.Sprintf("`%s`: %s", it.ID, verificationLabel(policy, m, it))]++
	}
	var count func([]CaseStep)
	count = func(items []CaseStep) {
		for _, st := range items {
			counts[st.Title]++
			count(st.Todos)
		}
	}
	count(steps)
	var settle func([]CaseStep)
	settle = func(steps []CaseStep) {
		for i, st := range steps {
			if st.Status != CaseStepPending && st.Status != CaseStepInProgress || st.Completion != "" && st.Completion != "report" || st.Phase == "post_merge" || st.VerificationKind != "" || st.AssignedSeat != "" && st.AssignedSeat != m.OwnerSeat || st.AssignedSession != "" && st.AssignedSession != session {
				continue
			}
			settle(st.Todos)
			if remainingVerificationTodos(st.Todos) > 0 {
				continue
			}
			for _, it := range m.Checklist {
				promptTitle := fmt.Sprintf("`%s`: %s", it.ID, verificationLabel(policy, m, it))
				if it.Checked && it.CheckedBy == m.CompletionActor && it.CheckedAt != "" && (it.Label == st.Title || promptTitle == st.Title) && counts[st.Title] == 2 && it.ID != "" {
					steps[i].Status = CaseStepDone
					steps[i].Detail = strings.TrimSpace(fmt.Sprintf("%s/%s · %s · %s %s", m.MilestoneID, it.ID, m.VerifiedSHA, it.CheckedAt, st.Detail))
				}
			}
		}
	}
	settle(steps)
}

func (s *Service) reconcileVerificationTodos(c *caseflow.Case, m delivery.TestMilestone, policy *delivery.ReleasePolicy) (bool, error) {
	steps, err := s.editCaseSteps(c.ID, c.Zone, func(steps []CaseStep) []CaseStep {
		if m.CompletionActor == "agent:"+c.AssignedSeat && m.OwnerSeat == c.AssignedSeat && m.VerifiedSHA != "" && m.VerifiedSHA == c.VerificationTarget.CandidateSHA && (strings.TrimSpace(m.CompletionReason) != "" || len(m.Evidence) > 0 || m.DeploymentProof != nil) {
			settleVerificationTodos(steps, m, c.AssignedSession, policy)
		}
		return steps
	})
	if err != nil {
		return false, err
	}
	var pending []string
	var collect func([]CaseStep)
	collect = func(items []CaseStep) {
		for _, st := range items {
			if !st.Status.IsTerminal() {
				pending = append(pending, fmt.Sprintf("%s %s (%s)", st.StepID, st.Title, firstNonEmptyStr(st.Completion, st.VerificationKind, "report")))
			}
			collect(st.Todos)
		}
	}
	collect(steps)
	if len(pending) > 0 {
		reason := strings.Join(pending, ", ")
		note := fmt.Sprintf("%s 후보 %s 검증 통과. 완료 항목은 반복하지 마세요. 독립 검증 근거가 필요한 %s", m.MilestoneID, m.VerifiedSHA, reason)
		for _, entry := range s.readCaseOutputEntries(c.Zone, c.ID) {
			if entry.Excerpt == note {
				return false, nil
			}
		}
		return false, s.RecordCaseAgentOutput(c.Zone, CaseAgentOutputEntry{CaseID: c.ID, SeatID: c.AssignedSeat, SessionID: c.AssignedSession, TaskID: "uphill_consult", Mode: "assessment", Status: OutputStatusIncomplete, Excerpt: note})
	}
	return true, nil
}
