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

// Never persist a provider error, command output or a workspace path.
type completionIncident struct {
	Stage string    `json:"stage"`
	Code  string    `json:"code"`
	At    time.Time `json:"at"`
}

type completionFailure struct {
	turn  completionTurn
	audit completionAudit
}

func (f *completionFailure) Error() string {
	i := f.audit.Incidents[len(f.audit.Incidents)-1]
	return fmt.Sprintf("완료 판정 처리 오류 (%s/%s)", i.Stage, i.Code)
}

func (f *completionFailure) record(stage, code string, err error) {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		code = "timeout"
	case errors.Is(err, context.Canceled):
		code = "cancelled"
	case errors.Is(err, port.ErrLedgerSeqConflict):
		code = "sequence_conflict"
	case errors.Is(err, errInvalidCompletion):
		code = "invalid_response"
	}
	f.audit.Incidents = append(f.audit.Incidents, completionIncident{stage, code, time.Now().UTC()})
}

func (f *completionFailure) bind(h *completionHistory) {
	if h == nil {
		return
	}
	a := &f.audit
	a.Current = h.Current
	for _, d := range h.Answers {
		a.Decisions = append(a.Decisions, d.ID)
	}
	a.Results = map[string]string{}
	for _, e := range h.Evidence {
		a.Results[e.ID] = firstNonEmptyString(e.Recheck, "current")
	}
}

func completionProcessingCard(d caseflow.DecisionItem) bool {
	return d.Kind == caseflow.KindRetriesExhausted && strings.HasPrefix(d.DecisionID, "dec_judge_")
}

// The error and the hold are written together. No evidence objection, automatic
// retry recommendation, or edit permission is attached to this decision.
func (s *Service) holdCompletion(ctx context.Context, c *caseflow.Case, minutes int, err error) (AutonomousSolveResult, error) {
	var f *completionFailure
	if !errors.As(err, &f) {
		return AutonomousSolveResult{}, err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	t := f.turn
	a := f.audit
	a.Verdict = "processing_error"
	a.Reason = f.Error()
	last := a.Incidents[len(a.Incidents)-1]
	recovery := map[string]string{
		"history":       "케이스 원장과 제출 이력을 읽을 수 있는지 확인하세요.",
		"changed_paths": "체크포인트와 기준 커밋의 변경 경로를 조회할 수 있는지 확인하세요.",
		"evaluate":      "판정 서비스 연결과 응답 형식, 거절 사유를 확인하세요.",
		"audit":         "원장 기록 상태와 동일 판정의 저장 여부를 확인하세요.",
		"binding":       "최신 후보와 제출본, 완료 기준 및 승인 범위를 다시 확인하세요.",
	}[last.Stage]
	result := AutonomousSolveResult{CaseID: c.ID, SeatID: t.seat, SessionID: t.session}
	for attempt := 0; attempt < 2; attempt++ {
		fresh, events, e := s.LoadCaseWithEvents(ctx, c.ID)
		if e != nil || len(events) == 0 {
			return result, f
		}
		result.ResultingHillState = fresh.State
		if fresh.Aborted || fresh.State == caseflow.Verified || fresh.State == caseflow.Closed || hasUnresolvedBlockingDecision(fresh) || operatorHold(fresh, events) != "" {
			return result, nil
		}
		if a.Results == nil {
			a.Results = map[string]string{}
			for _, r := range turnSubmissions(fresh, events, t) {
				a.Results[r.ID] = "unassessed"
			}
		}
		seq := events[len(events)-1].Seq
		card := caseflow.DecisionItem{
			DecisionID: fmt.Sprintf("dec_judge_%s_%x", strings.ToLower(sanitizeSeatFilename(c.ID)), seq),
			CaseID:     c.ID, Zone: c.Zone, RefID: t.seat, Kind: caseflow.KindRetriesExhausted, RiskTier: caseflow.RiskLow, BlockingCase: true,
			Headline: c.ID + " " + a.Reason, BlockingImpact: recovery + " 처리 오류로 완료 판정을 보류했습니다. 기존 권한과 필수 검사는 유지됩니다.",
			TriedAndEvidence: []string{last.At.Format(time.RFC3339) + " " + a.Reason + " · " + recovery},
			Options:          []caseflow.DecisionOption{{OptionID: "retry_autonomous", Label: "원인 해소 후 케이스 재개", ExpectedOutcome: "기존 권한으로 현재 기준에서 다시 진행합니다", Risk: "추가 실행 비용"}},
			ApproveOptions:   []string{"retry_autonomous"}, SystemActions: []string{"defer", "abort_case"},
		}
		audit, _ := json.Marshal(retryUpdate{Completion: &a})
		data, _ := json.Marshal(card)
		move, _ := json.Marshal(hillMovedPayload{From: fresh.State, To: caseflow.BlockedOnDecision, ResumeTarget: caseflow.Coordinating, SpentMinutes: minutes, AssignedSeat: t.seat, AssignedSession: t.session, Reason: a.Reason})
		actor := ledger.Actor{Kind: "coordinator", ID: "nerv"}
		e = s.appendTurnIfCurrent(ctx, fresh, seq,
			ledger.Event{Type: ledger.CaseRetryUpdated, CaseID: c.ID, Zone: c.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "completion"}, Data: audit},
			ledger.Event{Type: ledger.DecisionRequested, CaseID: c.ID, Zone: c.Zone, Actor: actor, Data: data},
			ledger.Event{Type: ledger.HillMoved, CaseID: c.ID, Zone: c.Zone, Actor: actor, Data: move})
		if e == nil {
			result.ResultingHillState = caseflow.BlockedOnDecision
			return result, nil
		}
	}
	return result, f
}

func findCompletionAudit(events []ledger.Event, id string) *completionAudit {
	for _, ev := range events {
		if ev.Type != ledger.CaseRetryUpdated || ev.Actor.Kind != "coordinator" || ev.Actor.ID != "completion" {
			continue
		}
		var u retryUpdate
		if json.Unmarshal(ev.Data, &u) == nil && u.Completion != nil && u.Completion.ID == id && u.Completion.Verdict != "processing_error" {
			return u.Completion
		}
	}
	return nil
}

var errInvalidCompletion = errors.New("invalid completion response")

func validateCompletion(v port.Judgment) error {
	switch v.Verdict {
	case "complete":
		return nil
	case "incomplete", "needs_input":
		switch strings.TrimSpace(v.Reason) {
		case "", "완료 판단 근거 확인 필요", "완료 증빙 부족", "병합 전 완료 증빙 부족":
			return errInvalidCompletion
		}
		return nil
	}
	return errInvalidCompletion
}

// ListCaseSteps deliberately tolerates an unavailable plan for UI reads.
// A failed read must not look like an empty criterion set during a retry.
func (s *Service) completionPlan(c *caseflow.Case) ([]CaseStep, error) {
	s.inquiryMu.Lock()
	defer s.inquiryMu.Unlock()
	rows, err := s.readStepRows(c.ID, c.Zone)
	if err != nil {
		return nil, err
	}
	active, _ := splitStepRows(rows)
	return active, nil
}

func detailedRejection(reason string) bool {
	cause, rest, ok := strings.Cut(reason, "미충족 기준")
	if !ok {
		return false
	}
	criterion, evidence, ok := strings.Cut(rest, "요구 증빙")
	if !ok {
		return false
	}
	for _, part := range []string{strings.TrimPrefix(strings.TrimSpace(cause), "사유"), criterion, evidence} {
		if strings.Trim(part, " ·:-#*\n\r\t") == "" {
			return false
		}
	}
	return true
}
