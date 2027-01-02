package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
)

var errOperatorHold = errors.New("운영자 보류 중입니다. 케이스에서 명시적으로 재개하세요")

type retryUpdate struct {
	Completion     *completionAudit     `json:"completion,omitempty"`
	AssessmentHold string               `json:"assessment_hold,omitempty"`
	Verification   *verificationAttempt `json:"verification,omitempty"`
	Resume         bool                 `json:"resume,omitempty"`
	Pending        *verificationSave    `json:"pending,omitempty"`
}

// Bind plain-text delegate choices once at creation. Historical cards and
// custom answers have no stored action, so retain their original interpretation.
func answerAction(label string) string {
	if holdAnswer(label) {
		return "hold"
	}
	return "continue"
}

func holdAnswer(answer string) bool {
	answer = strings.TrimRight(strings.TrimSpace(answer), ".! ")
	return strings.HasSuffix(answer, "보류") || strings.HasSuffix(answer, "보류합니다") || strings.EqualFold(answer, "hold") || strings.EqualFold(answer, "defer")
}

// Decisions are ordered by ledger sequence, not by map iteration or model output.
// Native questions use opaque answer_N IDs, so inspect only the selected answer.
func operatorHold(c *caseflow.Case, events []ledger.Event) string {
	for i := len(events) - 1; i >= 0; i-- {
		ev := events[i]
		switch ev.Type {
		case ledger.CaseRetryUpdated:
			var update retryUpdate
			if json.Unmarshal(ev.Data, &update) == nil {
				if update.Resume {
					return ""
				}
				if update.AssessmentHold != "" {
					// A migrated hold is now governed by its blocking inbox decision.
					for _, card := range c.Decisions {
						if !card.Resolved && assessmentRetry(card) {
							return ""
						}
					}
					return update.AssessmentHold
				}
			}
		case ledger.DecisionResolved:
			var p decisionResolvedPayload
			if json.Unmarshal(ev.Data, &p) != nil {
				continue
			}
			d := c.Decisions[p.DecisionID]
			// Deferral concerns only this finding. The card's BlockingCase flag
			// controls execution independently of any existing operator hold.
			if d.Defect != nil || hasDecisionOption(d, "retry_after_fix") {
				continue
			}
			if d.Kind != caseflow.KindAgentClarify && d.Kind != caseflow.KindRetriesExhausted {
				continue
			}
			switch p.Action {
			case caseflow.AssignRepair, "resume_autonomous", "retry_autonomous", "custom_directive":
				return ""
			case "defer", "hold":
				return "결재 보류"
			}
			if !strings.HasPrefix(p.Action, "answer_") {
				continue
			}
			if p.ExecutionAction == "hold" {
				return "결재 보류"
			}
			if p.ExecutionAction == "continue" {
				return ""
			}
			answer := p.CorrectionNote
			for _, o := range d.Options {
				if o.OptionID == p.Action && p.Action != "answer_text" {
					answer = o.Label
					break
				}
			}
			if holdAnswer(answer) {
				return answer
			}
			// Answering a previously deferred question explicitly resolves that hold.
			if d.Resolved && d.SelectedOption == p.Action {
				return ""
			}
		}
	}
	return ""
}

// CaseRetryBlocker returns the current reason automatic dispatch must wait.
func (s *Service) CaseRetryBlocker(ctx context.Context, c *caseflow.Case, events []ledger.Event) string {
	if hold := operatorHold(c, events); hold != "" {
		return errOperatorHold.Error() + " (" + hold + ")"
	}
	if c.State != caseflow.Verified {
		if err := s.checkConsultationTarget(ctx, c, false); err != nil {
			return err.Error()
		}
	}
	return ""
}

func (s *Service) resumeHeldCase(ctx context.Context, c *caseflow.Case, events []ledger.Event) error {
	data, _ := json.Marshal(retryUpdate{Resume: true})
	return s.appendCaseIfSeq(ctx, c.ID, events[len(events)-1].Seq, ledger.Event{CaseID: c.ID, Zone: c.Zone, Type: ledger.CaseRetryUpdated, Actor: ledger.Actor{Kind: "manager", ID: "resume"}, Data: data})
}

func (s *Service) checkOperatorHold(ctx context.Context, id string) error {
	c, events, err := s.LoadCaseWithEvents(ctx, id)
	if err != nil {
		return err
	}
	if hold := operatorHold(c, events); hold != "" {
		return fmt.Errorf("%w: %s", errOperatorHold, hold)
	}
	return nil
}

// Older coordinators atomically wrote an assessment hold and a matching
// hill move. Only migrate that exact pair, without starting a new run.
func legacyAssessmentHold(c *caseflow.Case, events []ledger.Event) (completionTurn, string) {
	if c.State != caseflow.Coordinating || c.Aborted || c.Interrupted || hasUnresolvedBlockingDecision(c) {
		return completionTurn{}, ""
	}
	for i := len(events) - 1; i > 0; i-- {
		e := events[i]
		switch e.Type {
		case ledger.DecisionRequested, ledger.DecisionResolved, ledger.CaseRetryUpdated, ledger.CaseWorkspaceAssigned, ledger.CaseClosed:
			return completionTurn{}, ""
		case ledger.HillMoved:
			prev := events[i-1]
			var m hillMovedPayload
			var u retryUpdate
			if prev.Type != ledger.CaseRetryUpdated || prev.Actor.Kind != "coordinator" || prev.Actor.ID != "completion" ||
				e.Actor.Kind != "coordinator" || json.Unmarshal(prev.Data, &u) != nil || json.Unmarshal(e.Data, &m) != nil ||
				m.To != caseflow.Coordinating || m.Reason != u.AssessmentHold || u.AssessmentHold == "" ||
				m.AssignedSeat != c.AssignedSeat || m.AssignedSession != c.AssignedSession || operatorHold(c, events[:i-1]) != "" {
				return completionTurn{}, ""
			}
			turn := completionTurn{seat: c.AssignedSeat, session: c.AssignedSession}
			// The old hold did not carry a step. Recover it only from the
			// same turn's completion audit, never from another assignment.
			for j := i - 2; j >= 0; j-- {
				audit := events[j]
				if audit.Type == ledger.CellCheckpoint {
					continue
				}
				var record retryUpdate
				if audit.Type == ledger.CaseRetryUpdated && audit.Actor.Kind == "coordinator" && audit.Actor.ID == "completion" && json.Unmarshal(audit.Data, &record) == nil {
					if a := record.Completion; a != nil && a.Seat == turn.seat && a.Session == turn.session && a.Verdict == "incomplete" {
						turn.step = a.Step
					}
				}
				break
			}
			return turn, u.AssessmentHold
		}
	}
	return completionTurn{}, ""
}
