package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/port"
)

type liveQuestion struct {
	mu           sync.Mutex
	caseID       string
	runID        string
	closed, sent bool
	choices      map[string]string
	answer       func(context.Context, string) error
}

// hasOpenLiveQuestion reports whether an unanswered in-memory live question
// (e.g. MCP ask_operator or native question) is currently open for the given case or run.
func (s *Service) hasOpenLiveQuestion(caseID, runID string) bool {
	cleanCase := strings.TrimSpace(caseID)
	cleanRun := strings.TrimSpace(runID)
	found := false
	s.liveQuestions.Range(func(_, value any) bool {
		q, ok := value.(*liveQuestion)
		if !ok || q == nil {
			return true
		}
		q.mu.Lock()
		active := !q.closed && !q.sent
		qCase := q.caseID
		qRun := q.runID
		q.mu.Unlock()
		if !active {
			return true
		}
		if cleanRun != "" && qRun != "" {
			if qRun == cleanRun {
				found = true
				return false
			}
			return true
		}
		if cleanCase != "" && qCase == cleanCase {
			found = true
			return false
		}
		return true
	})
	return found
}

func (s *Service) nativeCaseQuestion(c *caseflow.Case, seat, session, step, run string) port.NativeQuestionHandler {
	return func(callID, question string, options []string, answer func(context.Context, string) error) (func(), error) {
		id := "dec_question_" + sha256Hex([]byte(run+"\x00"+callID))
		q := &liveQuestion{caseID: c.ID, runID: run, choices: make(map[string]string), answer: answer}
		headline := s.redactObservabilityText(question)
		card := caseflow.DecisionItem{
			DecisionID: id, Kind: caseflow.KindAgentClarify, CaseID: c.ID, Zone: c.Zone, RefID: seat,
			RiskTier: caseflow.RiskLow, BlockingCase: true,
			NativeQuestion: &caseflow.NativeQuestionRef{RunID: run, StepID: step, SessionID: session, CallID: callID},
			Headline:       headline, TriedAndEvidence: []string{headline}, SystemActions: []string{"defer", "abort_case"},
		}
		for i, label := range options {
			key := fmt.Sprintf("answer_%d", i+1)
			q.choices[key] = label
			card.Options = append(card.Options, caseflow.DecisionOption{OptionID: key, Label: s.redactObservabilityText(label), ExpectedOutcome: "현재 에이전트 호출에 답변"})
		}
		card.Options = append(card.Options, caseflow.DecisionOption{OptionID: "answer_text", Label: "직접 답변 입력"})
		card.Options = append(card.Options, caseflow.DecisionOption{OptionID: "resume_autonomous", Label: "질문 연결 종료 후 같은 세션에서 재개"})
		if strings.TrimSpace(question) == "" {
			return nil, fmt.Errorf("empty native question")
		}
		if _, loaded := s.liveQuestions.LoadOrStore(id, q); loaded {
			return nil, fmt.Errorf("duplicate native question")
		}
		data, _ := json.Marshal(card)
		move, _ := json.Marshal(hillMovedPayload{From: caseflow.CellRunning, To: caseflow.BlockedOnDecision, ResumeTarget: caseflow.Coordinating, AssignedSeat: seat, AssignedSession: session, Reason: "native question"})
		actor := ledger.Actor{Kind: "coordinator", ID: "nerv"}
		if _, err := s.store.AppendCase(context.Background(), c.ID, ledger.Event{Type: ledger.DecisionRequested, CaseID: c.ID, Zone: c.Zone, Actor: actor, Data: data}, ledger.Event{Type: ledger.HillMoved, CaseID: c.ID, Zone: c.Zone, Actor: actor, Data: move}); err != nil {
			s.liveQuestions.Delete(id)
			return nil, err
		}
		s.notifyRuntimeChange(c.Zone)
		return func() { q.mu.Lock(); defer q.mu.Unlock(); q.closed = true; s.liveQuestions.Delete(id) }, nil
	}
}

// Recover a deferred answer from the decision ledger until its matching run starts.
// A reply cannot transfer to another seat or session.
func (s *Service) pendingTurnAnswer(ctx context.Context, c *caseflow.Case, seat, session, step string) (string, error) {
	evs, err := s.store.ReadCase(ctx, c.ID, 0)
	if err != nil {
		return "", err
	}
	for i := len(evs) - 1; i >= 0; i-- {
		switch evs[i].Type {
		case ledger.HillMoved:
			var m hillMovedPayload
			if err := json.Unmarshal(evs[i].Data, &m); err != nil {
				return "", err
			}
			if m.To == caseflow.CellRunning || m.To == caseflow.Verified || m.To == caseflow.Closed {
				return "", nil
			}
		case ledger.DecisionResolved:
			var d decisionResolvedPayload
			if err := json.Unmarshal(evs[i].Data, &d); err != nil {
				return "", err
			}
			card := c.Decisions[d.DecisionID]
			if card.NativeQuestion != nil && card.NativeQuestion.StepID == step && card.RefID == seat && card.NativeQuestion.SessionID == session && strings.HasPrefix(d.Action, "answer_") && strings.TrimSpace(d.CorrectionNote) != "" {
				return d.CorrectionNote, nil
			}
		}
	}
	return "", nil
}
