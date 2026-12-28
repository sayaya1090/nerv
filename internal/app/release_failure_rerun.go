package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// The decision records operator intent. Claim the side effect separately so a
// concurrent server or a replay cannot dispatch it twice, even after a crash.
type rerunClaim struct {
	DecisionID string `json:"decision_id"`
	Scope      string `json:"scope"`
}

func (s *Service) rerunFailedMilestone(ctx context.Context, card caseflow.DecisionItem, res ReleaseFailureTriageActionResult) (ReleaseFailureTriageActionResult, error) {
	snap, err := s.loadReleaseGlobalSnapshot(ctx)
	if err != nil {
		return res, err
	}
	d, ok := snap.globalDecs[card.DecisionID]
	if !ok || !d.Resolved || d.SelectedOption != "rerun_milestone" || d.RefID != card.RefID || d.Kind != caseflow.KindReleaseFailureTriage || d.Zone != zone.Secure || d.TargetSHA256 != card.TargetSHA256 || !hasDecisionOption(d, d.SelectedOption) {
		return res, ErrInvalidReleaseState
	}
	if snap.rerunClaims[d.DecisionID] {
		res.Deduplicated = true
		return res, nil
	}
	r := snap.releases[res.ReleaseID]
	if r.Zone != zone.Secure || d.TargetSHA256 == "" || d.TargetSHA256 != releaseCandidateBinding(r) || s.IsReleaseFailureTriageStale(d, snap.releases, nil) {
		return res, ErrInvalidReleaseState
	}
	if err := s.checkZoneAllowedByTier(r.Zone); err != nil {
		return res, err
	}
	idx := slices.IndexFunc(r.TestSchedule, func(m delivery.TestMilestone) bool { return m.MilestoneID == res.MilestoneID })
	if idx < 0 {
		return res, ErrInvalidReleaseState
	}
	m := r.TestSchedule[idx]
	scope := extractEvidenceField(d.TriedAndEvidence, "rerun_scope:")
	if scope != verificationScope(r, m) || m.VerificationHold != nil || m.Status == delivery.MilestoneRunning && m.Workflow == "" {
		return res, ErrInvalidReleaseState
	}
	if err := checkMilestoneUpstream(r, m); err != nil {
		return res, err
	}
	modes := milestoneModes(m)
	if !slices.Contains(modes, delivery.MilestoneModeCIAuto) && !slices.Contains(modes, delivery.MilestoneModeScript) && !slices.Contains(modes, delivery.MilestoneModeAgentAuto) {
		return res, errors.New("이 검증 유형은 재실행을 지원하지 않습니다")
	}
	if _, ok := s.store.(port.ConditionalLedgerStore); !ok {
		return res, errors.New("동시 실행 방지를 위한 원장 잠금 미지원")
	}
	raw, err := json.Marshal(rerunClaim{d.DecisionID, scope})
	if err != nil {
		return res, err
	}
	if err = s.appendGlobalIfSeq(ctx, r.Zone, snap.seqByZone[r.Zone], ledger.Event{Type: ledger.ReleaseRerunClaimed, Zone: r.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "triage"}, Data: raw}); err != nil {
		return res, err
	}

	opts := ReleaseTestStartOptions{StageID: m.StageID, MilestoneID: m.MilestoneID, Force: true, Retry: true, rerunScope: scope}
	switch {
	case slices.Contains(modes, delivery.MilestoneModeAgentAuto):
		opts.verificationCaseID = &res.VerificationCaseID
		_, err = (agentAutoRunner{}).Run(ctx, s, &r, &m, opts)
	case strings.TrimSpace(m.Script) != "":
		_, err = s.runReleaseScriptMilestone(ctx, r.ReleaseID, m.MilestoneID, true, scope)
	default:
		opts.Workflow = m.Workflow
		err = s.StartReleaseTestsWithOptions(ctx, r.ReleaseID, opts)
	}
	if err != nil {
		return res, err
	}
	res.RerunDispatched = true
	return res, nil
}

// A failed verification can still have an active consultation or an operator
// hold. Force on a failure card must never bypass those boundaries.
func (s *Service) validateFailedVerification(ctx context.Context, r delivery.Release, m delivery.TestMilestone, scope string) error {
	if r.Zone != zone.Secure || r.Deployment.CandidateSHA == "" || scope != verificationScope(r, m) || m.Mode != delivery.MilestoneModeAgentAuto || m.Status != delivery.MilestoneFailed ||
		m.VerificationHold != nil || m.VerificationRecovery != "" || s.GetReleaseArchive(r.ReleaseID, r.Zone, r.Zone).Archived {
		return ErrInvalidReleaseState
	}
	if m.VerifiedSHA != "" && m.VerifiedSHA != r.Deployment.CandidateSHA {
		return ErrInvalidReleaseState
	}
	if m.VerificationCaseID == "" {
		return nil
	}
	c, events, err := s.LoadCaseWithEvents(ctx, m.VerificationCaseID)
	if err != nil {
		return err
	}
	if c.VerificationTarget == nil || c.Zone != r.Zone || c.WorkspaceID != r.WorkspaceID || c.Aborted || c.Interrupted || c.RemoteHandoff != nil {
		return ErrInvalidReleaseState
	}
	if err := checkVerificationBinding(r, m, c.ID, c.VerificationTarget); err != nil {
		return err
	}
	if operatorHold(c, events) != "" || hasUnresolvedBlockingDecision(c) {
		return errOperatorHold
	}
	for _, p := range CasePeerWork(events) {
		if p.Status != "returned" || p.ResumePending {
			return errors.New("기존 검증의 협업이 진행 중입니다")
		}
	}
	if archived, err := s.verificationArchived(r, c.ID); err != nil {
		return err
	} else if archived {
		return ErrInvalidReleaseState
	}
	a, err := latestVerificationAttempt(events)
	if err != nil {
		return err
	}
	if busy, err := a.owned(); err != nil {
		return err
	} else if busy {
		return errors.New("기존 검증이 진행 중입니다")
	}
	if busy, err := s.verificationBusy(c.ID); err != nil {
		return err
	} else if busy {
		return errors.New("기존 케이스 실행이 진행 중입니다")
	}
	return nil
}

func (s *Service) finishTriageVerification(ctx context.Context, c *caseflow.Case, r delivery.Release, m delivery.TestMilestone, cause error) error {
	for range 3 {
		current, events, err := s.LoadCaseWithEvents(ctx, c.ID)
		if err != nil {
			return err
		}
		if pendingVerification(events) != nil || verificationStopped(current, events) {
			return nil
		}
		rels, err := s.ListReleases(ctx, r.Zone)
		if err != nil {
			return err
		}
		fresh := rels[r.ReleaseID]
		idx := slices.IndexFunc(fresh.TestSchedule, func(ms delivery.TestMilestone) bool {
			return ms.MilestoneID == m.MilestoneID && ms.Status == delivery.MilestoneRunning &&
				ms.VerificationCaseID == c.ID && ms.VerificationHold == nil && verificationPlan(fresh, ms) == verificationPlan(r, m)
		})
		if idx < 0 {
			return nil
		}
		if cause == nil {
			cause = errors.New("검증 결과가 저장되지 않았습니다")
		}
		note := fmt.Sprintf("검증 실행 실패 · %s · 담당 권한과 실행기를 확인하고 %s 검증을 재개하세요", s.redactObservabilityText(cause.Error()), c.ID)
		if err = s.blockVerification(ctx, current, events, fresh, fresh.TestSchedule[idx], note); !errors.Is(err, port.ErrLedgerSeqConflict) {
			return err
		}
	}
	return port.ErrLedgerSeqConflict
}

// VerificationRuns is derived from case-stream reservations and actual consult
// dispatches. Never infer an execution from a milestone status or case state.
func (s *Service) VerificationRuns(ctx context.Context, r delivery.Release) map[string]string {
	states := map[string]string{}
	for _, m := range r.TestSchedule {
		if m.Status != delivery.MilestoneRunning || m.Mode != delivery.MilestoneModeAgentAuto || m.VerificationCaseID == "" {
			continue
		}
		c, events, err := s.LoadCaseWithEvents(ctx, m.VerificationCaseID)
		if err != nil || c.WorkspaceID != r.WorkspaceID || c.Zone != r.Zone || c.VerificationTarget == nil || checkVerificationBinding(r, m, c.ID, c.VerificationTarget) != nil {
			continue
		}
		a, err := latestVerificationAttempt(events)
		if err != nil || !a.Triage || a.Session != c.AssignedSession {
			continue
		}
		state := "inactive"
		if owned, err := a.owned(); err == nil && owned {
			state = "accepted"
			if a.RunID != "" {
				state = "started"
			}
		}
		states[m.MilestoneID] = state
	}
	return states
}
