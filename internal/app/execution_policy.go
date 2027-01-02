package app

import (
	"encoding/json"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/telemetry"
	"strings"
)

// Only explicit operator actions can release an interrupt. Retain the cause
// separately from the work stage so queue snapshots cannot conceal it.
func executionStop(c *caseflow.Case, events []ledger.Event) CaseProgress {
	if c.Aborted || c.State == caseflow.Closed || c.State == caseflow.Verified {
		return CaseProgress{State: "finished"}
	}
	if c.Interrupted {
		return CaseProgress{State: "blocked", Owner: "operator", Reason: "작업 중단", Next: "케이스에서 명시적으로 재개"}
	}
	if hold := operatorHold(c, events); hold != "" {
		return CaseProgress{State: "blocked", Owner: "operator", Reason: errOperatorHold.Error() + " (" + hold + ")", Next: "케이스에서 명시적으로 재개"}
	}
	if hasUnresolvedBlockingDecision(c) {
		p := CaseProgress{State: "decision", Owner: "operator", Next: "수신함 확인"}
		for _, d := range c.Decisions {
			if !d.BlockingCase || d.Resolved || d.Kind != caseflow.KindRetriesExhausted {
				continue
			}
			reason := strings.Join(d.TriedAndEvidence, " ")
			if telemetry.ClassifyDelegateError(reason).State == telemetry.StateAuthExpired || strings.HasPrefix(reason, "auth_expired:") {
				return CaseProgress{State: "blocked", Owner: "operator", Reason: "인증 만료", Next: "담당 프로필 재인증 후 수신함에서 재개", Target: d.DecisionID}
			}
			if strings.Contains(reason, "재통합 한도") || strings.HasPrefix(reason, publicationBlocked) {
				p.Reason = "후보 또는 PR 변경"
				p.Next = "체크포인트와 최신 후보를 대조한 뒤 재통합"
			} else if p.Reason == "" {
				p.Reason = d.Headline
				p.Next = "직전 검증 증빙과 반려 사유 확인 후 재개"
			}
		}
		return p
	}
	return CaseProgress{}
}

// ApplyRuntime keeps the existing state for consumers which predate execution_state.
func (p CaseProgress) ApplyRuntime(c *caseflow.Case, queued bool, runs []ActiveRunInfo) CaseProgress {
	p.Stage = c.State
	switch {
	case c.Aborted || c.State == caseflow.Closed || c.State == caseflow.Verified:
		p.ExecutionState = "finished"
		return p
	case p.History || p.State == "blocked" || p.State == "decision":
	case len(runs) > 0:
		p = CaseProgress{Stage: c.State, State: "running", Owner: runs[0].SeatID, Target: runs[0].RunID}
	case queued:
		p = CaseProgress{Stage: c.State, State: "queued", Owner: c.AssignedSeat, Next: "대기열 순서대로 실행"}
	}
	p.ExecutionState = p.State
	return p
}

// Older releases resolved retry_after_fix without recording dispatch.
// Surface only the last outstanding request. Never enqueue from a read.
func unclaimedRecheck(c *caseflow.Case, events []ledger.Event) string {
	if c.State != caseflow.CellRunning {
		return ""
	}
	for i := len(events) - 1; i >= 0; i-- {
		e := events[i]
		switch e.Type {
		case ledger.CaseDispatch, ledger.CaseAssigned, ledger.DecisionRequested:
			return ""
		case ledger.DecisionResolved:
			var d decisionResolvedPayload
			if json.Unmarshal(e.Data, &d) == nil && strings.HasPrefix(d.DecisionID, "dec_recheck_") && d.Action == "retry_after_fix" {
				return d.DecisionID
			}
			return ""
		}
	}
	return ""
}
