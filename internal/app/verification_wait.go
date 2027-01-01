package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/port"
)

// Pin the waiting submission and predecessor definitions, not their progress.
func prerequisiteScope(r delivery.Release, m delivery.TestMilestone) (string, bool) {
	hold := *m.VerificationHold
	hold.Scope = ""
	m.VerificationHold = &hold
	inputs := []any{verificationScope(r, m), r.Policy}
	ready := true
	for _, id := range hold.PrerequisiteIDs {
		pos := slices.IndexFunc(r.TestSchedule, func(p delivery.TestMilestone) bool { return p.MilestoneID == id })
		if pos < 0 || id == m.MilestoneID || id == "" {
			return "", false
		}
		p := r.TestSchedule[pos]
		if len(prerequisiteIssues(r, p)) > 0 {
			ready = false
		}
		// A predecessor may not have been dispatched when the wait was recorded.
		p.Status, p.VerificationCaseID, p.OwnerSeat = "", "", ""
		p.VerifiedSHA, p.VerifiedRepo, p.VerifiedArtifactID, p.VerifiedArtifactDigest, p.VerifiedEnvironment = "", "", "", "", ""
		p.MilestoneCompletion = delivery.MilestoneCompletion{}
		p.ArtifactURI, p.CompletedAt = "", ""
		inputs = append(inputs, verificationPlan(r, p))
	}
	raw, _ := json.Marshal(inputs)
	return sha256Hex(raw), ready
}

func prerequisiteIssues(r delivery.Release, p delivery.TestMilestone) []string {
	var issues []string
	expected, ok := r.ExpectedCandidateForMilestone(p)
	matches, _ := r.MilestoneVerificationMatchesCandidate(p)
	if p.Status != delivery.MilestonePassed {
		issues = append(issues, p.MilestoneID+" 통과 대기 ("+string(p.Status)+")")
	}
	if !ok || expected.CommitSHA == "" || p.VerifiedSHA != expected.CommitSHA || !matches {
		issues = append(issues, p.MilestoneID+" 현재 후보 검증 누락 또는 불일치")
	}
	if p.VerificationHold != nil {
		issues = append(issues, p.MilestoneID+" 검증 보류")
	}
	if p.IndependentDeployment() && !p.ValidDeploymentProof(r, time.Now()) {
		issues = append(issues, p.MilestoneID+" 배포 증빙 누락 또는 만료")
	}
	for _, item := range p.Checklist {
		if !item.Checked {
			label := verificationLabel(r.Policy, p, item)
			if selfDeployment(r, p) && item.ID == "chk-1" && label == oldDeployBranch {
				label = deployBranch
			}
			issues = append(issues, p.MilestoneID+"/"+item.ID+" 미확인 · "+label)
		}
	}
	return issues
}

func prerequisiteReason(r delivery.Release, m delivery.TestMilestone) string {
	var issues []string
	for _, id := range m.VerificationHold.PrerequisiteIDs {
		pos := slices.IndexFunc(r.TestSchedule, func(p delivery.TestMilestone) bool { return p.MilestoneID == id })
		if pos < 0 {
			issues = append(issues, id+" 선행 항목 없음")
			continue
		}
		issues = append(issues, prerequisiteIssues(r, r.TestSchedule[pos])...)
	}
	if len(issues) == 0 {
		return strings.Join(m.VerificationHold.PrerequisiteIDs, ", ") + " 후보 또는 검증 계획 변경"
	}
	return strings.Join(issues, " · ")
}

func waitingOnMilestones(m delivery.TestMilestone) bool {
	return m.Status == delivery.MilestoneBlocked && m.VerificationHold != nil && len(m.VerificationHold.PrerequisiteIDs) > 0
}

func milestonesPassed(r delivery.Release, m delivery.TestMilestone) bool {
	scope, ready := prerequisiteScope(r, m)
	return ready && (m.VerificationHold.Scope == "" || scope == m.VerificationHold.Scope)
}

func prerequisitesReady(r delivery.Release, m delivery.TestMilestone) bool {
	if !waitingOnMilestones(m) || m.VerificationHold.Scope == "" || r.Deployment.CandidateSHA == "" {
		return false
	}
	scope, ready := prerequisiteScope(r, m)
	return ready && scope == m.VerificationHold.Scope
}

func bindPrerequisites(r delivery.Release, m *delivery.TestMilestone, patch *MilestoneMetaPatch) error {
	if m.VerificationHold == nil || m.IndependentDeployment() || m.OwnerSeat == "" || r.Deployment.CandidateSHA == "" {
		return ErrInvalidReleaseState
	}
	ids := slices.Clone(patch.PrerequisiteIDs)
	slices.Sort(ids)
	if len(slices.Compact(slices.Clone(ids))) != len(ids) {
		return errors.New("duplicate prerequisite")
	}
	h := m.VerificationHold
	h.PrerequisiteIDs = ids
	scope, _ := prerequisiteScope(r, *m)
	if scope == "" {
		return errors.New("invalid prerequisite milestone")
	}
	if patch.NeededEvidence != "" || patch.BlockReason != "" || hasUncheckedItems(*m) {
		h.Needed += " · 선행 검증: " + strings.Join(ids, ", ")
		return nil
	}
	h.Reason = "선행 검증 대기"
	h.Needed = strings.Join(ids, ", ") + " 현재 후보 통과"
	h.Resume = "모든 선행 검증 통과 후 기존 케이스에서 자동 재판정"
	h.Missing = slices.Clone(ids)
	h.Scope, _ = prerequisiteScope(r, *m)
	return nil
}

// Only wake explicitly bound successors. The periodic scan uses the same
// admission checks and case-stream CAS if the notification was lost.
func (s *Service) wakeVerificationWaiters(ctx context.Context, r delivery.Release, id string) {
	for _, m := range r.TestSchedule {
		if !waitingOnMilestones(m) || !slices.Contains(m.VerificationHold.PrerequisiteIDs, id) || !r.State.CanDeploy() {
			continue
		}
		if err := s.recoverVerification(ctx, r, m); err != nil && !errors.Is(err, port.ErrLedgerSeqConflict) {
			log.Printf("verification wait %s/%s: %v", r.ReleaseID, m.MilestoneID, err)
		}
	}
}

func (s *Service) resumeWaitingVerification(ctx context.Context, c *caseflow.Case, events []ledger.Event, r delivery.Release, m delivery.TestMilestone, a verificationAttempt, steps []CaseStep) error {
	if !prerequisitesReady(r, m) || a.End == "cancelled" || a.Triage || a.Retry >= maxVerificationResumes || a.Session == "" || a.Session != c.AssignedSession || c.AssignedSeat != m.OwnerSeat || a.Node == "" {
		return nil
	}
	if _, ok := s.store.(port.ConditionalLedgerStore); !ok {
		return nil
	}
	original := m
	original.Status = delivery.MilestoneRunning
	if a.Scope != verificationPlan(r, original) && a.Scope != verificationPlan(r, m) {
		return nil
	}
	if a.WaitScope == m.VerificationHold.Scope && a.End == "returned" {
		return nil
	}
	prompt := remainingVerificationPrompt(r, m, steps) + fmt.Sprintf("\n선행 검증 %s 통과. 기존 증빙을 유지하고 선행 결과를 대조해 %s 최종 판정을 제출하세요. 통과 시 대조한 실행 근거를 evidence_name과 evidence_value로 첨부하세요. 체크만으로 통과시키지 마세요.", strings.Join(m.VerificationHold.PrerequisiteIDs, ", "), m.MilestoneID)
	return s.launchVerification(ctx, c, events, r, m, a.Retry+1, prompt, false)
}

func (s *Service) checkPrerequisiteUpdate(ctx context.Context, rel delivery.Release, m delivery.TestMilestone, scope MCPCallerScope, status delivery.MilestoneStatus, actorID string, meta *MilestoneMetaPatch, evidence []delivery.TestEvidence) error {
	if waitingOnMilestones(m) && status == delivery.MilestoneBlocked {
		// A second hold must not silently discard an outstanding prerequisite.
		for _, id := range m.VerificationHold.PrerequisiteIDs {
			if meta == nil || !slices.Contains(meta.PrerequisiteIDs, id) {
				return errors.New("retain all prerequisite_ids while blocked")
			}
		}
	}
	if meta != nil && len(meta.PrerequisiteIDs) > 0 && (status != delivery.MilestoneBlocked || scope.VerificationTarget == nil || m.Mode != delivery.MilestoneModeAgentAuto || actorID != "agent:"+m.OwnerSeat || (m.Status != delivery.MilestoneRunning && m.Status != delivery.MilestoneBlocked)) {
		return ErrVerificationMilestoneScopeDenied
	}
	if m.Status == delivery.MilestoneBlocked && meta != nil && len(meta.PrerequisiteIDs) > 0 && (m.VerificationHold == nil || m.VerificationHold.Scope == "") && meta.BlockReason == "" && meta.NeededEvidence == "" {
		return errors.New("resolve the existing evidence hold in the bound case first")
	}
	if waitingOnMilestones(m) && (status == delivery.MilestonePassed || status == delivery.MilestoneRunning) {
		if !milestonesPassed(rel, m) {
			return fmt.Errorf("%w: %s", ErrInvalidReleaseState, prerequisiteReason(rel, m))
		}
		current, events, err := s.LoadCaseWithEvents(ctx, m.VerificationCaseID)
		if err != nil {
			return err
		}
		if scope.VerificationTarget == nil || current.AssignedSeat != m.OwnerSeat || actorID != "agent:"+m.OwnerSeat || hasUnresolvedBlockingDecision(current) || current.Interrupted || current.Aborted || operatorHold(current, events) != "" {
			return ErrVerificationMilestoneScopeDenied
		}
		if _, _, err := s.pickVerificationSeatForRelease(ctx, rel, m); err != nil {
			return err
		}
		if status == delivery.MilestonePassed && len(evidence) == 0 {
			return errors.New("attach predecessor verification evidence")
		}
	}

	return nil
}
