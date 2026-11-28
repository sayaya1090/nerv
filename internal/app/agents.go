package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/telemetry"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

var ErrDelegateUnavailable = errors.New("assigned delegate is unavailable (quota_exhausted, auth_expired, or unreachable); failover decision queued")

// RecordDelegateStatus persists a live health/quota transition to the target Zone's global ledger.
func (s *Service) RecordDelegateStatus(ctx context.Context, st telemetry.DelegateStatus) error {
	if !st.Zone.Valid() {
		return zone.ErrInvalidZone
	}
	if !st.State.Valid() {
		return fmt.Errorf("invalid delegate health state %q", st.State)
	}
	st.ApplyQuotaHeadroom()
	if st.UpdatedAt == "" {
		st.UpdatedAt = time.Now().Format(time.RFC3339)
	}
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	_, err = s.store.AppendGlobal(ctx, st.Zone, ledger.Event{
		Type:  ledger.DelegateStatusChanged,
		Zone:  st.Zone,
		Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"},
		Data:  b,
	})
	return err
}

// ListDelegateStatuses reconstructs the latest operational health & quota state of each (Zone, Delegate)
// visible to readerZone.
func (s *Service) ListDelegateStatuses(ctx context.Context, readerZone zone.Zone) ([]telemetry.DelegateStatus, error) {
	if !readerZone.Valid() {
		return nil, zone.ErrInvalidZone
	}
	zones := []zone.Zone{zone.Open}
	if readerZone == zone.Secure {
		zones = []zone.Zone{zone.Secure, zone.Open}
	}
	byKey := make(map[string]telemetry.DelegateStatus)
	for _, z := range zones {
		evs, err := s.store.ReadGlobal(ctx, readerZone, z, 0)
		if err != nil {
			return nil, err
		}
		for _, ev := range evs {
			if ev.Type == ledger.DelegateStatusChanged {
				var st telemetry.DelegateStatus
				if err := json.Unmarshal(ev.Data, &st); err != nil {
					return nil, err
				}
				byKey[string(st.Zone)+":"+st.Delegate] = st
			}
		}
	}
	keys := make([]string, 0, len(byKey))
	for k := range byKey {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	out := make([]telemetry.DelegateStatus, 0, len(keys))
	for _, k := range keys {
		out = append(out, byKey[k])
	}
	return out, nil
}

// SwitchSeatDelegate hot-swaps a Seat's active Delegate harness while keeping its RoleDossier intact
// (so quota exhaustion on e.g. codex can immediately fail over to magi or claude without losing domain memory!).
func (s *Service) SwitchSeatDelegate(ctx context.Context, seatID string, seatZone zone.Zone, newDelegate, reason, decisionID string) error {
	seats, err := s.ListSeats(ctx, seatZone)
	if err != nil {
		return err
	}
	seat, ok := seats[seatID]
	if !ok {
		return fmt.Errorf("seat %q not found in zone %s", seatID, seatZone)
	}
	prev := seat.Delegate
	seat.Delegate = newDelegate

	swBytes, err := json.Marshal(map[string]any{
		"seat_id":       seatID,
		"prev_delegate": prev,
		"new_delegate":  newDelegate,
		"reason":        reason,
		"decision_id":   decisionID,
	})
	if err != nil {
		return err
	}
	provBytes, err := json.Marshal(seat)
	if err != nil {
		return err
	}
	_, err = s.store.AppendGlobal(ctx, seat.Zone,
		ledger.Event{
			Type:  ledger.SeatDelegateSwitched,
			Zone:  seat.Zone,
			Actor: ledger.Actor{Kind: "manager", ID: "local"},
			Data:  swBytes,
		},
		ledger.Event{
			Type:  ledger.SeatProvisioned,
			Zone:  seat.Zone,
			Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"},
			Data:  provBytes,
		},
	)
	return err
}

func (s *Service) escalateDelegateFailover(
	ctx context.Context,
	p pact.Pact,
	task pact.Task,
	modelFamily string,
	cls telemetry.FailureClassification,
	rawErr string,
) error {
	st := telemetry.DelegateStatus{
		Delegate:     task.Delegate,
		ModelFamily:  modelFamily,
		Zone:         task.Zone,
		State:        cls.State,
		ActiveCaseID: p.CaseID,
		ActiveTaskID: task.TaskID,
		ActiveSeatID: task.Seat,
		Quota:        telemetry.QuotaWindow{RemainingPct: -1},
		LastError:    rawErr,
		RecoveryHint: cls.RecoveryHint,
	}
	if cls.State == telemetry.StateQuotaExhausted {
		st.Quota.RemainingPct = 0
	}
	if err := s.RecordDelegateStatus(ctx, st); err != nil {
		return err
	}

	// Build candidate list from registered healthy delegates in the same Zone.
	fleet, err := s.ListDelegateStatuses(ctx, task.Zone)
	if err != nil {
		return err
	}
	known := make(map[string]bool, len(fleet))
	for _, f := range fleet {
		if f.Zone == task.Zone {
			known[f.Delegate] = true
		}
	}
	for name, del := range s.delegates {
		if !known[name] {
			fleet = append(fleet, telemetry.DelegateStatus{
				Delegate:    name,
				ModelFamily: del.ModelFamily(),
				Zone:        task.Zone,
				State:       telemetry.StateHealthy,
				Quota:       telemetry.QuotaWindow{RemainingPct: 100},
			})
		}
	}
	candidates := telemetry.SuggestFailoverDelegates(task.Delegate, task.Zone, fleet)

	var opts []caseflow.DecisionOption
	recommended := "wait_for_reset"
	for i, cand := range candidates {
		prefix := ""
		if i == 0 {
			prefix = "(권장) "
			recommended = "failover_" + cand
		}
		opts = append(opts, caseflow.DecisionOption{
			OptionID:        "failover_" + cand,
			Label:           fmt.Sprintf("%sSeat '%s'의 실행기를 '%s'로 전환 후 즉시 재개", prefix, task.Seat, cand),
			ExpectedOutcome: fmt.Sprintf("Role Dossier 도메인 기억을 그대로 승계해 %s로 작업 속행", cand),
			Risk:            "모델 특성에 따른 출력 문체 차이 (Verify Cell 동일 검증 적용)",
		})
	}
	opts = append(opts, caseflow.DecisionOption{
		OptionID:        "wait_for_reset",
		Label:           "쿼터 리셋 또는 인증 복구 시점까지 대기",
		ExpectedOutcome: "동일 하네스 유지",
		Risk:            "리셋 시각까지 케이스 내리막 일정 지연",
	})

	decID := fmt.Sprintf("dec_failover_%s_%s", p.CaseID, task.TaskID)
	dec := caseflow.DecisionItem{
		DecisionID:     decID,
		RefID:          task.Seat,
		CaseID:         p.CaseID,
		Kind:           caseflow.KindDelegateFailover,
		BlockingCase:   true,
		Headline:       fmt.Sprintf("에이전트 '%s' 가용 불가(%s) — Seat '%s' 대체 실행기 전환 요청", task.Delegate, cls.State, task.Seat),
		BlockingImpact: fmt.Sprintf("전환 또는 복구 전까지 %s 태스크 실행 대기", task.TaskID),
		TriedAndEvidence: []string{
			fmt.Sprintf("상태 분류: %s (%s)", cls.State, cls.RecoveryHint),
			fmt.Sprintf("원인 출력: %s", rawErr),
		},
		Options:        opts,
		SystemActions:  []string{"defer", "abort_case"},
		Recommendation: recommended,
	}
	decBytes, _ := json.Marshal(dec)
	mvBytes, _ := json.Marshal(hillMovedPayload{
		From: caseflow.CellRunning, To: caseflow.BlockedOnDecision, ResumeTarget: caseflow.CellRunning,
		Reason: fmt.Sprintf("delegate %s entered %s", task.Delegate, cls.State),
	})
	if _, err := s.store.AppendCase(ctx, p.CaseID,
		ledger.Event{Type: ledger.DecisionRequested, CaseID: p.CaseID, Zone: p.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: decBytes},
		ledger.Event{Type: ledger.HillMoved, CaseID: p.CaseID, Zone: p.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: mvBytes},
	); err != nil {
		return err
	}
	return fmt.Errorf("%w: delegate=%s state=%s (%s)", ErrDelegateUnavailable, task.Delegate, cls.State, rawErr)
}
