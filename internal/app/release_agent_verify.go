package app

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

var errSelfDeployPending = fmt.Errorf("%w: 자체 배포 검증 대기", ErrInvalidReleaseState)

// Self-deployment restarts this server. A released upstream stage or a
// successfully spawned detached script does not prove the new build is live.
func selfDeployment(rel delivery.Release, m delivery.TestMilestone) bool {
	if rel.Policy != nil {
		return m.Script != "" && m.MilestoneID != "" && m.MilestoneID == rel.Policy.SelfDeployID
	}
	// Only historical plans use the previous ID and filename convention.
	return m.Script != "" && (m.MilestoneID == "post-prod-self-deploy" || filepath.Base(m.Script) == "nerv-self-deploy.sh")
}

func verificationDeployment(rel delivery.Release, m delivery.TestMilestone) (required bool, err error) {
	if m.Mode != delivery.MilestoneModeAgentAuto || m.Script != "" || m.Workflow != "" {
		return false, nil
	}
	required, err = stageDeploymentDependency(rel, m)
	if err != nil || m.MilestoneID != "post-release-retro" {
		return required, err
	}
	for _, prev := range rel.TestSchedule {
		if prev.StageID == m.StageID && soakMilestone(rel, prev.MilestoneID) && prev.MilestoneID != m.MilestoneID {
			if prev.Status != delivery.MilestonePassed || rel.Deployment.CandidateSHA == "" || !strings.EqualFold(prev.VerifiedSHA, rel.Deployment.CandidateSHA) {
				return true, fmt.Errorf("%w: %s 통과 후 회고를 시작할 수 있습니다", errSelfDeployPending, prev.MilestoneID)
			}
			return true, nil
		}
	}
	return required, nil
}

func stageDeploymentDependency(rel delivery.Release, m delivery.TestMilestone) (required bool, err error) {
	for _, deploy := range rel.TestSchedule {
		if deploy.StageID != m.StageID || !selfDeployment(rel, deploy) {
			continue
		}
		required = true
		if deploy.Status != delivery.MilestonePassed || rel.Deployment.CandidateSHA == "" || !strings.EqualFold(deploy.VerifiedSHA, rel.Deployment.CandidateSHA) {
			return true, fmt.Errorf("%w: %s 검증은 현재 후보의 %s 자체 배포와 재시작 점검이 통과한 뒤 시작할 수 있습니다", errSelfDeployPending, m.MilestoneID, deploy.MilestoneID)
		}
	}
	return required, nil
}

func checkMilestoneUpstream(rel delivery.Release, m delivery.TestMilestone) error {
	if _, err := verificationDeployment(rel, m); err != nil {
		return err
	}
	stage := m.StageID
	up, blocked := rel.BlockingUpstream(stage)
	if !blocked {
		return nil
	}
	history := ""
	if slices.ContainsFunc(rel.DeploymentReceipts, func(rc delivery.DeploymentReceipt) bool { return rc.StageID == up }) {
		history = " 과거 배포 영수증은 계획 재설정 후에도 남지만 현재 배포 완료를 증명하지 않습니다."
	}
	return fmt.Errorf("%w: 선행 스테이지 %s의 현재 계획에 유효한 배포가 없습니다.%s %s에서 현재 후보를 검증하고 배포 완료한 뒤 %s 검증을 다시 실행하세요.", ErrInvalidReleaseState, up, history, up, stage)
}

// Check the binding again inside the milestone write CAS. A consultation can
// outlive a plan reset, even when the replacement has exactly the same SHA.
func checkVerificationBinding(rel delivery.Release, m delivery.TestMilestone, caseID string, target *caseflow.VerificationTarget) error {
	if err := checkMilestoneUpstream(rel, m); err != nil {
		return err
	}
	if target != nil && (operatorCompleted(m) || target.ReleaseID != rel.ReleaseID || target.MilestoneID != m.MilestoneID ||
		target.StageID != m.StageID || target.CandidateSHA != rel.Deployment.CandidateSHA ||
		caseID == "" || m.VerificationCaseID != caseID || m.Status == delivery.MilestonePending) {
		return fmt.Errorf("%w: 계획 변경 또는 재검증으로 %s의 검증 연결이 유효하지 않습니다. 현재 릴리즈에서 %s 검증을 다시 실행하세요.", ErrVerificationMilestoneScopeDenied, caseID, m.MilestoneID)
	}
	return nil
}

func (s *Service) appendTurnIfCurrent(ctx context.Context, c *caseflow.Case, seq int64, events ...ledger.Event) error {
	unlock, err := s.guardVerificationWrite(ctx, c)
	if err != nil {
		return err
	}
	defer unlock()
	return s.appendCaseIfSeq(ctx, c.ID, seq, events...)
}

// Serialize late session writes with bindVerificationCaseToMilestone.
// Keep historical observations on the original case, never on its successor.
func (s *Service) guardVerificationWrite(ctx context.Context, c *caseflow.Case) (func(), error) {
	seen := map[string]bool{}
	for isPeerChild(c) {
		if seen[c.ID] {
			return nil, ErrVerificationMilestoneScopeDenied
		}
		seen[c.ID] = true
		parent, err := s.LoadCase(ctx, c.ParentCase)
		if err != nil {
			return nil, err
		}
		if parent.Zone != c.Zone || parent.WorkspaceID != c.WorkspaceID || parent.ID == c.ID {
			return nil, ErrVerificationMilestoneScopeDenied
		}
		c = parent
	}
	if c.VerificationTarget == nil {
		return func() {}, nil
	}
	s.releaseMu.Lock()
	if err := s.checkConsultationTarget(ctx, c, false); err != nil {
		s.releaseMu.Unlock()
		return nil, err
	}
	return s.releaseMu.Unlock, nil
}

func (s *Service) checkConsultationTarget(ctx context.Context, c *caseflow.Case, requireResult bool) error {
	target := c.VerificationTarget
	if target == nil {
		return nil
	}
	releases, err := s.ListReleases(ctx, c.Zone)
	if err != nil {
		return err
	}
	rel, ok := releases[target.ReleaseID]
	if !ok {
		// Remote consultations can reference a release hosted on another node.
		return nil
	}
	for _, m := range rel.TestSchedule {
		if m.MilestoneID == target.MilestoneID {
			if err := checkVerificationBinding(rel, m, c.ID, target); err != nil {
				return err
			}
			if requireResult && waitingOnMilestones(m) {
				if !milestonesPassed(rel, m) {
					return fmt.Errorf("%w: %s", ErrInvalidReleaseState, prerequisiteReason(rel, m))
				}
				return fmt.Errorf("%s · %s · %s", m.VerificationHold.Reason, m.VerificationHold.Needed, m.VerificationHold.Resume)
			}
			if requireResult && m.Status != delivery.MilestonePassed && m.Status != delivery.MilestoneFailed {
				return fmt.Errorf("%w: %s 검증 결과가 아직 저장되지 않았습니다. 선행 조건과 검증 근거를 확인한 뒤 재개하세요.", ErrInvalidReleaseState, m.MilestoneID)
			}
			return nil
		}
	}
	return fmt.Errorf("%w: 현재 계획에 검증 항목 %s이 없습니다", ErrVerificationMilestoneScopeDenied, target.MilestoneID)
}

// RunReleaseAgentVerificationMilestone creates (idempotently) a read-only verification Case
// bound to an `agent_auto` release milestone, links `milestone.verification_case_id`,
// transitions the milestone to `running`, and launches asynchronous read-only verification
// when a delegate harness is registered for the assigned seat.
func (s *Service) RunReleaseAgentVerificationMilestone(ctx context.Context, releaseID, milestoneID string, force bool) (delivery.Release, string, error) {
	return s.runAgentVerification(ctx, releaseID, milestoneID, force, "", "")
}

// A delayed receipt may only start the exact pending milestone seen by the scan.
func (s *Service) runAgentVerification(ctx context.Context, releaseID, milestoneID string, force bool, pendingScope, rerunScope string) (delivery.Release, string, error) {
	// Serialize lookup through binding so concurrent scheduler passes cannot
	// create orphan cases before the release CAS chooses a winner.
	s.verificationMu.Lock()
	defer s.verificationMu.Unlock()
	releaseID = strings.TrimSpace(releaseID)
	milestoneID = strings.TrimSpace(milestoneID)
	if releaseID == "" || milestoneID == "" {
		return delivery.Release{}, "", errors.New("release_id and milestone_id are required")
	}

	snap, err := s.loadConsistentDeliverySnapshot(ctx)
	if err != nil {
		return delivery.Release{}, "", err
	}
	rel, ok := snap.releases[releaseID]
	if !ok {
		return delivery.Release{}, "", fmt.Errorf("release %q not found", releaseID)
	}
	if !rel.State.CanUpdateMilestones() {
		return delivery.Release{}, "", fmt.Errorf("%w: %s is %s", ErrReleaseFinalized, releaseID, rel.State)
	}

	idx := slices.IndexFunc(rel.TestSchedule, func(m delivery.TestMilestone) bool { return m.MilestoneID == milestoneID })
	if idx < 0 {
		return delivery.Release{}, "", fmt.Errorf("milestone %q not found in release %s", milestoneID, releaseID)
	}
	ms := rel.TestSchedule[idx]
	if rerunScope != "" {
		if err := s.validateFailedVerification(ctx, rel, ms, rerunScope); err != nil {
			return rel, "", err
		}
	}
	if pendingScope != "" && (verificationScope(rel, ms) != pendingScope || s.GetReleaseArchive(rel.ReleaseID, rel.Zone, rel.Zone).Archived) {
		return rel, ms.VerificationCaseID, nil
	}
	if ms.Status == delivery.MilestoneBlocked {
		if waitingOnMilestones(ms) && ms.VerificationCaseID != "" {
			return rel, ms.VerificationCaseID, s.recoverVerification(ctx, rel, ms)
		}
		return rel, ms.VerificationCaseID, nil
	}
	if operatorCompleted(ms) && !force {
		return rel, ms.VerificationCaseID, nil
	}
	if strings.TrimSpace(ms.Workflow) != "" || strings.TrimSpace(ms.Script) != "" {
		return delivery.Release{}, "", fmt.Errorf("milestone %q is not an agent_auto checklist milestone", milestoneID)
	}
	if err := checkMilestoneUpstream(rel, ms); err != nil {
		return delivery.Release{}, "", err
	}

	if ms.VerificationCaseID != "" && (ms.Status == delivery.MilestoneRunning || ms.Status == delivery.MilestoneFailed) {
		current, events, err := s.LoadCaseWithEvents(ctx, ms.VerificationCaseID)
		if err != nil {
			return delivery.Release{}, "", err
		}
		if current.Zone != rel.Zone || current.WorkspaceID != rel.WorkspaceID || current.VerificationTarget == nil {
			return rel, "", ErrVerificationMilestoneScopeDenied
		}
		target := current.VerificationTarget
		if target.ReleaseID != rel.ReleaseID || target.MilestoneID != ms.MilestoneID || target.StageID != ms.StageID {
			return rel, "", ErrVerificationMilestoneScopeDenied
		}
		if target.CandidateSHA != rel.Deployment.CandidateSHA {
			// A previous candidate's pause must never capture this request.
			force = true
		} else if ms.Status == delivery.MilestoneFailed {
			// A recovery notice is stored as failed even while the original
			// session is waiting for permission or has resumed.
			if !force {
				if ms.VerificationRecovery != "" || hasUnresolvedBlockingDecision(current) || operatorHold(current, events) != "" || verificationPeersPending(events) {
					return rel, current.ID, nil
				}
				if busy, err := s.verificationBusy(current.ID); err != nil || busy {
					return rel, current.ID, err
				}
				a, err := latestVerificationAttempt(events)
				if err != nil {
					return rel, current.ID, err
				}
				if owned, err := a.owned(); err != nil || owned {
					return rel, current.ID, err
				}
			}
		} else {
			if !force {
				if verificationStopped(current, events) {
					return rel, current.ID, nil
				}
				if archived, err := s.verificationArchived(rel, current.ID); err != nil || archived {
					return rel, current.ID, err
				}
				a, err := latestVerificationAttempt(events)
				if err != nil {
					return rel, current.ID, err
				}
				if a.Node != "" {
					if err := s.recoverVerification(ctx, rel, ms); err != nil {
						return rel, current.ID, err
					}
					releases, err := s.ListReleases(ctx, rel.Zone)
					return releases[releaseID], current.ID, err
				}
			}
			if !force && (current.Aborted || current.State == caseflow.Closed || current.State == caseflow.Verified || unfinishedTodoReason(s.ListCaseSteps(current.ID, current.Zone, current.Zone)) != "") {
				return rel, current.ID, nil
			}
			if operatorHold(current, events) != "" || hasUnresolvedBlockingDecision(current) {
				return rel, current.ID, nil
			}
			if save := pendingVerification(events); save != nil && !force {
				if busy, err := s.verificationBusy(current.ID); err != nil || busy {
					return rel, current.ID, err
				}
				saved, err := s.savePendingVerification(ctx, current, save)
				if err != nil {
					return rel, current.ID, err
				}
				if saved {
					releases, err := s.ListReleases(ctx, rel.Zone)
					return releases[releaseID], current.ID, err
				}
				// A stale submission requires a fresh verification, not the old session.
				force = true
			}
		}
	}
	candSHA := strings.TrimSpace(rel.Deployment.CandidateSHA)
	// Hard Constraint 2 (Idempotency): Do not create duplicate verification cases for the same
	// (release_id, milestone_id, candidate_sha) when an active or passed verification case exists.
	// Pending links from older replan events and failed attempts require fresh cases.
	if !force && ms.Status != delivery.MilestonePending && ms.Status != delivery.MilestoneFailed && strings.TrimSpace(ms.VerificationCaseID) != "" {
		if ms.Status == delivery.MilestonePassed && (candSHA == "" || ms.VerifiedSHA == candSHA) {
			return rel, ms.VerificationCaseID, nil
		}
		if existing, lErr := s.LoadCase(ctx, ms.VerificationCaseID); lErr == nil && existing != nil && existing.VerificationTarget != nil {
			if strings.TrimSpace(existing.VerificationTarget.CandidateSHA) == candSHA &&
				(ms.Status == delivery.MilestoneRunning || !s.GetCaseArchive(existing.ID, existing.Zone, existing.Zone).Archived) {
				return rel, existing.ID, nil
			}
		}
	}

	chosenSeat, seatObj, err := s.pickVerificationSeatForRelease(ctx, rel, ms)
	if err != nil {
		return delivery.Release{}, "", err
	}

	if rerunScope != "" {
		if s.delegates[seatObj.Delegate] == nil || s.cells == nil && seatObj.Folder == "" {
			return rel, "", errors.New("검증 실행기 사용 불가")
		}
		if err := s.prepareWorkSeat(rel.WorkspaceID, rel.Zone, seatObj); err != nil {
			return rel, "", err
		}
	}
	goal := fmt.Sprintf("[%s] %s 검증 (%s)", rel.Version, strings.TrimSpace(ms.Title), ms.MilestoneID)
	if strings.TrimSpace(rel.Version) == "" {
		goal = fmt.Sprintf("[%s] %s 검증 (%s)", rel.ReleaseID, strings.TrimSpace(ms.Title), ms.MilestoneID)
	}
	remotePeers := s.remoteVerificationPeers(rel, seatObj)
	prompt := buildReleaseVerificationPromptWithPeers(rel, ms, remotePeers)
	// Isolate verification cases into a dedicated session ID so single-seat workspaces
	// never collide with the operator's active Agent Dock "default" session.
	verifySession := "verify-" + rand.Text()

	vc, err := s.OpenCaseWithOptions(ctx, OpenCaseOptions{
		AutoGenerateID:  true,
		WorkspaceID:     rel.WorkspaceID,
		Zone:            rel.Zone,
		Goal:            goal,
		Details:         prompt,
		AssignedSeat:    chosenSeat,
		AssignedSession: verifySession,
		MaxMinutes:      30,
		MaxCostUSD:      3.0,
		VerificationTarget: &caseflow.VerificationTarget{
			ReleaseID:    rel.ReleaseID,
			StageID:      ms.StageID,
			MilestoneID:  ms.MilestoneID,
			CandidateSHA: candSHA,
		},
	})
	if err != nil {
		return delivery.Release{}, "", err
	}

	updatedRel, err := s.bindVerificationCaseToMilestone(ctx, rel, ms, vc.ID, chosenSeat)
	if err != nil {
		return delivery.Release{}, "", err
	}

	if _, ok := s.delegates[seatObj.Delegate]; ok && seatObj.Delegate != "" {
		_, events, err := s.LoadCaseWithEvents(ctx, vc.ID)
		if err == nil {
			err = s.launchVerification(ctx, vc, events, updatedRel, updatedRel.TestSchedule[idx], 0, "", rerunScope != "")
		}
		if err != nil && rerunScope != "" {
			err = errors.Join(err, s.finishTriageVerification(context.WithoutCancel(ctx), vc, updatedRel, updatedRel.TestSchedule[idx], err))
		}
		if err != nil {
			return updatedRel, vc.ID, err
		}
	}
	return updatedRel, vc.ID, nil
}

func (s *Service) bindVerificationCaseToMilestone(ctx context.Context, plan delivery.Release, expected delivery.TestMilestone, caseID, ownerSeat string) (delivery.Release, error) {
	releaseID, milestoneID := plan.ReleaseID, expected.MilestoneID
	s.releaseMu.Lock()
	defer s.releaseMu.Unlock()

	for casAttempt := 0; casAttempt < 3; casAttempt++ {
		snap, err := s.loadReleaseGlobalSnapshot(ctx)
		if err != nil {
			return delivery.Release{}, err
		}
		rel, ok := snap.releases[releaseID]
		if !ok {
			return delivery.Release{}, fmt.Errorf("release %q not found", releaseID)
		}
		idx := slices.IndexFunc(rel.TestSchedule, func(m delivery.TestMilestone) bool { return m.MilestoneID == milestoneID })
		if idx < 0 {
			return delivery.Release{}, fmt.Errorf("milestone %q not found in release %s", milestoneID, releaseID)
		}
		m := rel.TestSchedule[idx]
		if err := checkMilestoneUpstream(rel, m); err != nil {
			return delivery.Release{}, err
		}
		if verificationScope(rel, m) != verificationScope(plan, expected) || !rel.State.CanUpdateMilestones() || rel.Deployment.CandidateBindingHash() != plan.Deployment.CandidateBindingHash() ||
			!slices.Equal(rel.IncludedCases, plan.IncludedCases) || m.StageID != expected.StageID || m.RecoveryOnly != expected.RecoveryOnly ||
			!reflect.DeepEqual(m.PublicationScope, expected.PublicationScope) || m.OwnerSeat != expected.OwnerSeat || m.VerificationCaseID != expected.VerificationCaseID || m.Status != expected.Status {
			return delivery.Release{}, fmt.Errorf("%w: verification plan changed before binding %s", ErrInvalidReleaseState, caseID)
		}
		if ms := &rel.TestSchedule[idx]; ms.DeploymentProof != nil && ms.DeploymentProof.CandidateSHA != "" {
			ms.DeploymentProof = nil
		}
		rel.TestSchedule[idx].DefectRef = ""
		rel.TestSchedule[idx].VerificationRecovery = ""
		rel.TestSchedule[idx].VerificationCaseID = caseID
		rel.TestSchedule[idx].MilestoneCompletion = delivery.MilestoneCompletion{}
		rel.TestSchedule[idx].CompletedAt = ""
		rel.TestSchedule[idx].WaiveDecisionID = ""
		rel.TestSchedule[idx].Status = delivery.MilestoneRunning
		if ownerSeat != "" {
			rel.TestSchedule[idx].OwnerSeat = ownerSeat
		}
		rel.State = delivery.ReleaseTesting

		b, err := json.Marshal(rel)
		if err != nil {
			return delivery.Release{}, err
		}
		appErr := s.appendGlobalIfSeq(ctx, rel.Zone, snap.seqByZone[rel.Zone], ledger.Event{
			Type:  ledger.ReleaseTestUpdated,
			Zone:  rel.Zone,
			Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"},
			Data:  b,
		})
		if errors.Is(appErr, port.ErrLedgerSeqConflict) && casAttempt < 2 {
			continue
		}
		if appErr != nil {
			return delivery.Release{}, appErr
		}
		_, _ = s.publishReleaseDeliverable(ctx, rel)
		return rel, nil
	}
	return delivery.Release{}, port.ErrLedgerSeqConflict
}

func operatorCompleted(m delivery.TestMilestone) bool {
	return m.Status == delivery.MilestoneWaived || m.Status == delivery.MilestonePassed && m.CompletionKind == "manual"
}

// Only a bound verification submission constitutes agent verification.
// Operator decisions close the case without marking unfinished work verified.
func (s *Service) finalizeVerificationCase(ctx context.Context, rel delivery.Release, m delivery.TestMilestone) error {
	for attempt := 0; attempt < 3; attempt++ {
		vc, events, err := s.LoadCaseWithEvents(ctx, m.VerificationCaseID)
		if err != nil {
			return err
		}
		if vc == nil || vc.VerificationTarget == nil || vc.Zone != rel.Zone || vc.WorkspaceID != rel.WorkspaceID || vc.VerificationTarget.ReleaseID != rel.ReleaseID || vc.VerificationTarget.MilestoneID != m.MilestoneID || len(events) == 0 {
			return ErrVerificationMilestoneScopeDenied
		}
		if !vc.Aborted && vc.State != caseflow.Verified && vc.State != caseflow.Closed {
			to := caseflow.Closed
			if m.CompletionKind == "agent" {
				if vc.Interrupted || hasUnresolvedBlockingDecision(vc) || operatorHold(vc, events) != "" {
					return nil
				}
				if ready, err := s.reconcileVerificationTodos(vc, m, rel.Policy); err != nil || !ready {
					return err
				}
				to = caseflow.Verified
			}
			reason := fmt.Sprintf("%s %s/%s %s %s %s", m.CompletionKind, rel.ReleaseID, m.MilestoneID, m.Status, m.CompletionReason, m.WaiveDecisionID)
			ev := hillMoveEvent(vc, vc.State, to, 0, vc.AssignedSeat, vc.AssignedSession, reason)
			ev.Actor = ledger.Actor{Kind: "manager", ID: m.CompletionActor}
			if err := s.appendCaseIfSeq(ctx, vc.ID, events[len(events)-1].Seq, ev); errors.Is(err, port.ErrLedgerSeqConflict) {
				continue
			} else if err != nil {
				return err
			}
			vc.State = to
		}
		if s.GetCaseArchive(vc.ID, vc.Zone, vc.Zone).Archived {
			return nil
		}
		_, err = s.persistCaseArchive(vc, true)
		s.notifyRuntimeChange(vc.Zone)
		return err
	}
	return port.ErrLedgerSeqConflict
}

// VerificationSeats filters a single ledger snapshot for both stage editing and dispatch.
// A scoped workspace with no members must never fall back to node-wide selection.
func (s *Service) VerificationSeats(ctx context.Context, z zone.Zone, workspaceID string, seats map[string]archetype.Seat) (map[string]archetype.Seat, error) {
	if err := s.checkZoneAllowedByTier(z); err != nil {
		return nil, err
	}
	ws, ok := s.Workspace(workspaceID)
	if workspaceID != "" && !ok {
		return nil, errors.New("워크스페이스를 확인하고 실행 컴패니언을 다시 지정하세요")
	}
	provisions, _, err := s.replayAllOrgProvisionsLocked(ctx, z)
	if err != nil {
		return nil, err
	}
	eligible := make(map[string]archetype.Seat)
	for id, st := range seats {
		if st.Zone != z || (workspaceID != "" && !slices.Contains(ws.Seats, id)) || strings.TrimSpace(st.Delegate) == "" || (s.delegates != nil && s.delegates[st.Delegate] == nil) {
			continue
		}
		if _, err := s.resolveSeatEndpoint(z, st.EndpointProfile); err != nil {
			continue
		}
		eligible[id] = st
	}
	for _, r := range provisions {
		if st, ok := eligible[r.SeatID]; ok && r.State != OrgProvisionStateCompleted && (r.CorrelationID == "" || seatMatchesCorrelation(st, r.CorrelationID)) {
			delete(eligible, r.SeatID)
		}
	}
	return eligible, nil
}

func unavailableVerifier(id, owner string) error {
	return fmt.Errorf("마일스톤 %q의 실행 컴패니언 %q이 삭제되었거나 이 워크스페이스·구역에서 검증할 수 없습니다. 실행자를 다시 지정하거나 자동 선택으로 변경하세요", id, owner)
}

func (s *Service) loadVerificationSeats(ctx context.Context, z zone.Zone, ws string) (map[string]archetype.Seat, error) {
	seats, err := s.ListSeats(ctx, z)
	if err != nil {
		return nil, err
	}
	return s.VerificationSeats(ctx, z, ws, seats)
}

// Reuse one eligibility snapshot per write, without replaying the ledger for unassigned milestones.
func (s *Service) verificationOwnerValidator(ctx context.Context, z zone.Zone, ws string) func(delivery.MilestoneMode, string, string) error {
	var eligible map[string]archetype.Seat
	return func(mode delivery.MilestoneMode, id, owner string) error {
		owner = strings.TrimSpace(owner)
		if mode != delivery.MilestoneModeAgentAuto || owner == "" {
			return nil
		}
		if eligible == nil {
			seats, err := s.loadVerificationSeats(ctx, z, ws)
			if err != nil {
				return err
			}
			eligible = seats
		}
		if _, ok := eligible[owner]; !ok {
			return unavailableVerifier(id, owner)
		}
		return nil
	}
}

func (s *Service) validateOwnerChange(ctx context.Context, rel delivery.Release, m delivery.TestMilestone, owner *string) error {
	if owner == nil || m.OwnerSeat == strings.TrimSpace(*owner) {
		return nil
	}
	return s.verificationOwnerValidator(ctx, rel.Zone, rel.WorkspaceID)(m.Mode, m.MilestoneID, *owner)
}

func (s *Service) pickVerificationSeatForRelease(ctx context.Context, rel delivery.Release, ms delivery.TestMilestone) (string, archetype.Seat, error) {
	seats, err := s.loadVerificationSeats(ctx, rel.Zone, rel.WorkspaceID)
	if err != nil {
		return "", archetype.Seat{}, err
	}
	if explicit := strings.TrimSpace(ms.OwnerSeat); explicit != "" {
		if st, ok := seats[explicit]; ok {
			return explicit, st, nil
		}
		return "", archetype.Seat{}, unavailableVerifier(ms.MilestoneID, explicit)
	}
	// Prefer cross-verification: pick a seat that did NOT author the release's included cases.
	authorSeats := make(map[string]bool)
	for _, cid := range rel.IncludedCases {
		if c, lErr := s.LoadCase(ctx, cid); lErr == nil && c != nil && strings.TrimSpace(c.AssignedSeat) != "" {
			authorSeats[strings.TrimSpace(c.AssignedSeat)] = true
		}
	}

	var candidates []archetype.Seat
	for _, st := range seats {
		candidates = append(candidates, st)
	}
	slices.SortFunc(candidates, func(a, b archetype.Seat) int {
		return strings.Compare(a.SeatID, b.SeatID)
	})
	for _, st := range candidates {
		if !authorSeats[st.SeatID] {
			return st.SeatID, st, nil
		}
	}
	if len(candidates) > 0 {
		return candidates[0].SeatID, candidates[0], nil
	}
	return "", archetype.Seat{}, fmt.Errorf("no provisioned %s seat available for agent_auto milestone %q", rel.Zone, ms.MilestoneID)
}

func (s *Service) remoteVerificationPeers(rel delivery.Release, seat archetype.Seat) []port.RemoteSeat {
	if s.remotePeers == nil {
		return nil
	}
	var scopes []string
	addScope := func(k string) {
		k = strings.TrimSpace(k)
		if k != "" && !slices.Contains(scopes, k) {
			scopes = append(scopes, k)
		}
	}
	if wsID := strings.TrimSpace(rel.WorkspaceID); wsID != "" {
		addScope(wsID)
		if ws, ok := s.Workspace(wsID); ok {
			for _, repoID := range ws.Repositories {
				addScope(repoID)
			}
		}
	}
	addScope(seat.RepoID)
	var out []port.RemoteSeat
	seen := map[string]bool{}
	for _, scope := range scopes {
		for _, rs := range s.remotePeers.RemoteSeats(rel.Zone, scope) {
			k := rs.Node + "\x00" + rs.Seat
			if seen[k] {
				continue
			}
			seen[k] = true
			out = append(out, rs)
		}
	}
	return out
}

func buildReleaseVerificationPrompt(rel delivery.Release, ms delivery.TestMilestone) string {
	return buildReleaseVerificationPromptWithPeers(rel, ms, nil)
}

func buildReleaseVerificationPromptWithPeers(rel delivery.Release, ms delivery.TestMilestone, remotePeers []port.RemoteSeat) string {
	var b strings.Builder
	b.WriteString("## 릴리즈 자동 검증 지시 (읽기 전용)\n")
	fmt.Fprintf(&b, "- 릴리즈: `%s` (%s) — %s\n", rel.ReleaseID, rel.Version, rel.Title)
	if ms.StageID != "" {
		fmt.Fprintf(&b, "- 스테이지: `%s`\n", ms.StageID)
	}
	fmt.Fprintf(&b, "- 마일스톤: `%s` (%s)\n", ms.MilestoneID, ms.Title)
	if sha := strings.TrimSpace(rel.Deployment.CandidateSHA); sha != "" {
		fmt.Fprintf(&b, "- 후보 커밋 SHA: `%s`\n", sha)
	}
	if len(rel.IncludedCases) > 0 {
		fmt.Fprintf(&b, "- 포함 케이스: %s\n", strings.Join(rel.IncludedCases, ", "))
	}
	if len(ms.Checklist) > 0 {
		b.WriteString("\n### 체크리스트 항목\n")
		for _, item := range ms.Checklist {
			mark := "[ ]"
			if item.Checked {
				mark = "[x]"
			}
			fmt.Fprintf(&b, "- %s `%s`: %s\n", mark, item.ID, verificationLabel(rel.Policy, ms, item))
		}
	}
	if len(remotePeers) > 0 {
		b.WriteString("\n### 원격 검증 에이전트 위임 절차 (스테이징/원격 환경 점검 시)\n")
		b.WriteString("현재 구역·워크스페이스에 온라인 원격 에이전트가 연결되어 있습니다. 원격 환경(스테이징 등)에서 실행·점검이 필요하면 아래 목록의 R&R과 환경을 보고 적합한 대상을 선택해 `request_work`로 위임하세요.\n")
		for _, rp := range remotePeers {
			fmt.Fprintf(&b, "- `node`: `%s`, `seat`: `%s`", rp.Node, rp.Seat)
			if strings.TrimSpace(rp.Environment) != "" {
				fmt.Fprintf(&b, ", `environment`: `%s`", rp.Environment)
			}
			if strings.TrimSpace(rp.Role) != "" {
				fmt.Fprintf(&b, ", `R&R`: %s", rp.Role)
			}
			b.WriteByte('\n')
		}
		first := remotePeers[0]
		exampleKey := normalizePeerWorkKey("verify-"+ms.MilestoneID+"-"+first.Seat, first.Node, first.Seat, ms.Title)
		b.WriteString("\n**단계별 실행 방법 (그대로 따라 하세요):**\n")
		b.WriteString("1. (선택) `list_peers`로 최신 원격 에이전트 상태를 확인하세요. 요청에 에이전트 이름이 모호하게 적혀 있으면 위 R&R과 `environment`를 보고 가장 적합한 `node`/`seat`를 고르세요.\n")
		fmt.Fprintf(&b, "2. `request_work`를 1회 호출하세요. 예시:\n   `{\"key\": %q, \"node\": %q, \"seat\": %q, \"request\": \"릴리즈 %s (%s) 마일스톤 %s 스테이징 검증 수행 및 결과 보고\", \"expected\": \"체크리스트 항목별 통과/실패 여부 및 실행 근거\"}`\n",
			exampleKey, first.Node, first.Seat, rel.ReleaseID, rel.Version, ms.MilestoneID)
		b.WriteString("3. `request_work` 응답에 `\"accepted\": true`가 확인되면 이 케이스에서 독립적으로 점검할 남은 항목이 있다면 먼저 마저 수행한 뒤 **턴을 종료하세요.** 턴 종료 후 좌석 락이 즉시 반납되며, 원격 운영자 승인 및 결과 회신이 도착하면 케이스가 자동으로 재개됩니다. 결과를 받기 전에는 같은 요청을 반복 호출하거나 `nerv_release_update_milestone`으로 임의 완료 처리하지 마세요. 실패 에러가 반환되면 사유를 확인해 재시도하거나 실패 근거를 보고하세요.\n")
	}
	b.WriteString("\n### 수행 규약\n")
	b.WriteString("1. 본 케이스는 **저장소 파일 수정만 금지되는 읽기 전용 검증 실행 케이스**입니다. 저장소 파일을 수정하거나 커밋/PR을 만들지 마세요.\n")
	if soakMilestone(rel, ms.MilestoneID) {
		b.WriteString("2. 가능한 읽기 전용 점검을 수행하고 nerv_release_update_milestone에 결과를 기록하세요. 필수 항목에 원격 점검이 필요한 경우에만 request_work를 사용하세요.\n")
	} else {
		b.WriteString("2. 하네스가 Plan Mode 안내를 표시하더라도 계획만 세우고 멈추지 말고, 실제 읽기 전용 점검·원격 `request_work`·`nerv_release_update_milestone` 기록을 반드시 수행하세요.\n")
	}
	b.WriteString("3. 위 체크리스트 각 항목을 코드·테스트·환경 근거로 점검하세요.\n")
	writeVerificationInstructions(&b, rel, ms)
	return b.String()
}

// Keep the original plan label intact for audit and for switching back to Pages.
func verificationLabel(policy *delivery.ReleasePolicy, m delivery.TestMilestone, item delivery.ChecklistItem) string {
	if m.IndependentDeployment() && !m.RecoveryOnly && item.ID == "chk-3" {
		if m.OfflinePublication() {
			return "격리 중단 중 별도 오프라인 러너에서 로컬 SSH 전송 대역 호출 확인 (원격 접속·인증·게시 제외)"
		}
		if policy != nil {
			if p := policy.Publication; p != nil {
				return fmt.Sprintf("격리 중단 중 %s 게시 원본 확인 · %s · %s · %s", p.PublicationMethod(), p.Workflow, p.Target, p.Branch)
			}
			return "게시 정책 미등록 · 검증 보류"
		}
		return "격리 NERV 중단 구간의 실제 Pages 게시 job과 데모 커밋 원본 확인 (로컬 호출만 검증하려면 보안구역 관리자 offline_call 등록 필요)"
	}
	return item.Label
}

func writeVerificationInstructions(b *strings.Builder, rel delivery.Release, ms delivery.TestMilestone) {
	if soakMilestone(rel, ms.MilestoneID) {
		b.WriteString("관측은 참고용입니다. 기존 체크리스트에 명시된 범위만 검증하세요. nerv_release_overview의 soak에서 후보 SHA, UTC 구간, gaps, samples를 대조할 수 있습니다. 표본 없음·관측 공백은 미확인이며 오류 0건이 아닙니다. 선택 관측의 누락만으로 보류·실패 처리하거나 추가 권한과 증빙을 요구하지 마세요. \n")
		if localObservation(rel) || legacySmoke(rel) {
			b.WriteString("인증 콘솔 스모크를 수행한 경우에만 evidence_name=authenticated-console-smoke, evidence_value=후보전체SHA/실행ID로 연결할 수 있습니다. 인증정보와 원문은 제외하세요.\n")
		} else if rel.Policy != nil && rel.Policy.ObservationSource != "" {
			fmt.Fprintf(b, "승인 관측원 %q의 배포 SHA·시각·표본 수·오류 수를 대조하세요.\n", rel.Policy.ObservationSource)
		} else {
			b.WriteString("관측원 미등록 · 서비스 상태 미확인.\n")
		}
	}
	if ms.MilestoneID == delivery.IndependentDeploymentID {
		repo, target := rel.Policy.PublicationTarget()
		if !ms.RecoveryOnly && target == nil {
			b.WriteString("게시 대상 정책 미등록. 게시 증빙을 추정하지 말고 blocked로 보고하세요.\n")
		} else if !ms.RecoveryOnly {
			fmt.Fprintf(b, "게시 방식=%s verifier=actions_commit evidence_host=%s\n", target.PublicationMethod(), target.Host())
			if !ms.OfflinePublication() && target.Guidance != "" {
				fmt.Fprintf(b, "프로젝트 게시 안내 %q\n", target.Guidance)
			}
			fmt.Fprintf(b, "승인된 게시 대상 repo=%q target=%q branch=%q workflow=%q labels=%q step=%q commit=%q\n", repo, target.Target, target.Branch, target.Workflow, target.Labels, target.PublishStep, target.CommitFormat)
		}
		if rel.Policy == nil {
			b.WriteString("\n독립 배포 검증은 nerv_hub_overview에서 후보 SHA로 검색하고 전체 SHA·환경·실행 시각을 대조하세요. 교체 증거가 없으면 승인된 격리 환경에서만 docs/OPERATIONS.md에 따라 신뢰된 현재 후보의 scripts/verify-out-of-band.py를 실행하고 실행 ID와 결과를 기록하세요. 운영 중단·외부 게시는 금지합니다.\n")
		} else {
			b.WriteString("nerv_hub_overview에서 후보 전체 SHA와 훈련 시각을 대조하세요. 승인된 격리 환경에서만 프로젝트 복구 절차를 사용하세요. 운영 중단·외부 게시 금지.\n")
		}
		if ms.RecoveryOnly && ms.PublicationScope == nil {
			b.WriteString("recovery_only: chk-1 현재 후보 교체·재기동·복원 원본과 chk-2 운영 복구 명령·백업 접근 근거를 대조하세요. deployment_proof에 candidate_sha, drill_run_id, replaced, restarted, restored만 제출하고 원본 위치를 comment에 남기세요. 중단 중 게시 호출은 검증 범위 밖이며 요청하거나 통과로 기록하지 마세요.\n")
		} else if target == nil {
			b.WriteString("관리자 정책 확인 필요.\n")
		} else if ms.OfflinePublication() {
			if rel.Policy == nil {
				b.WriteString("scripts/verify-out-of-band.py --offline-overview 및 --runner-image로 격리 훈련 후 --replay로 원본을 다시 확인하세요.\n")
			} else {
				b.WriteString("승인된 전송 대역에서 원본을 재생 대조하세요.\n")
			}
			fmt.Fprintf(b, "승인된 offline_call 전용. nerv_release_overview에서 승인과 후보를 재확인하세요. workflow_sha256=%s publish_run_sha256=%s. 현재 후보 교체 기록과 inputs, deployment_proof.offline_call을 제출하세요. 별도 러너(네트워크 없음, 전용 PID, 호스트 마운트·인증정보 없음)의 %s %s push와 SSH 대역 도달을 UTC down_samples(최대 간격 1초) 안에서 관측하고 백업·복원 해시와 시각을 기록하세요. 원격 접속·인증·게시는 미검증입니다. pages와 reuse_basis 금지. 실제 결함은 failed와 defect_ref를 제출하세요.\n", ms.PublicationScope.WorkflowSHA256, ms.PublicationScope.PublishSHA256, target.Destination(), target.Branch)
		} else {
			if rel.Policy == nil {
				b.WriteString("실제 결함은 failed와 defect_ref(재현 실패 기록)를 함께 제출하세요. 통과 시 deployment_proof에 현재 후보 교체 기록과 게시 증빙을 제출하세요. docs/RELEASE_TEST_MILESTONES.md의 증빙 계약을 따르세요. 로컬 데모나 중단 구간 밖의 게시 성공은 독립 게시 증거가 아닙니다. --pages-evidence 결과와 원본 러너 기록을 대조하세요.\n")
			} else {
				b.WriteString("중단 구간 내 실제 게시 job 및 커밋 원본을 대조하고 deployment_proof.pages에 branch와 러너 labels를 포함하세요.\n")
			}
		}
	}
	fmt.Fprintf(b, "\n검증 결과는 nerv_release_update_milestone으로 release_id=%q, milestone_id=%q, 항목별 checklist ([{id, checked}]), 근거 comment/report, status를 기록하세요.\n", rel.ReleaseID, ms.MilestoneID)
	b.WriteString("- 모든 필수 항목이 입증되면 passed, 실제 검증 실패가 확인되면 failed로 기록하세요.\n")
	b.WriteString("- 다른 검증의 통과만 기다린다면 blocked와 prerequisite_ids에 같은 릴리즈의 선행 마일스톤 ID 전체를 기록하세요. 다른 보류 사유도 있으면 block_reason과 needed_evidence를 함께 기록하세요.\n")
	b.WriteString("- 증거 부족이나 접근 권한 제한만으로 실패 처리하지 마세요. 가능한 점검을 마친 뒤 점검 중에는 running, 증빙 대기는 blocked로 기록하고 미확인 항목은 체크하지 마세요. block_reason과 needed_evidence를 명시하세요. 증빙 도착 시 같은 검증 케이스에서 이어가세요. 원격 회신 대기 중이면 위임 절차를 따르고, 운영자 조치가 필요하면 ask_operator로 요청하여 같은 검증 케이스에서 이어가세요.\n")
}
