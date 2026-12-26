package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/port"
)

var errOperatorHold = errors.New("운영자 보류 중입니다. 케이스에서 명시적으로 재개하세요")

type retryUpdate struct {
	Resume  bool              `json:"resume,omitempty"`
	Pending *verificationSave `json:"pending,omitempty"`
}

// Decisions are ordered by ledger sequence, not by map iteration or model output.
// Native questions use opaque answer_N IDs, so inspect only the selected answer.
func operatorHold(c *caseflow.Case, events []ledger.Event) string {
	for i := len(events) - 1; i >= 0; i-- {
		ev := events[i]
		switch ev.Type {
		case ledger.CaseRetryUpdated:
			var update retryUpdate
			if json.Unmarshal(ev.Data, &update) == nil && update.Resume {
				return ""
			}
		case ledger.DecisionResolved:
			var p decisionResolvedPayload
			if json.Unmarshal(ev.Data, &p) != nil {
				continue
			}
			d := c.Decisions[p.DecisionID]
			if d.Kind != caseflow.KindAgentClarify && d.Kind != caseflow.KindRetriesExhausted {
				continue
			}
			switch p.Action {
			case "resume_autonomous", "retry_autonomous", "custom_directive":
				return ""
			case "defer", "hold":
				return "결재 보류"
			}
			if !strings.HasPrefix(p.Action, "answer_") {
				continue
			}
			answer := p.CorrectionNote
			for _, o := range d.Options {
				if o.OptionID == p.Action && p.Action != "answer_text" {
					answer = o.Label
					break
				}
			}
			answer = strings.TrimRight(strings.TrimSpace(answer), ".! ")
			if strings.HasSuffix(answer, "보류") || strings.HasSuffix(answer, "보류합니다") || strings.EqualFold(answer, "hold") || strings.EqualFold(answer, "defer") {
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

// Only retry errors with an explicit transient signal. Never infer retryability
// from an incomplete verdict, a quota warning or an arbitrary report string.
func waitTransientRetry(ctx context.Context, err error, attempt int) bool {
	if attempt >= 1 || ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var temporary interface{ Temporary() bool }
	if !errors.Is(err, port.ErrSeatWorkspaceBusy) && !(errors.As(err, &temporary) && temporary.Temporary()) {
		return false
	}
	timer := time.NewTimer(500 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return ctx.Err() == nil
	}
}
