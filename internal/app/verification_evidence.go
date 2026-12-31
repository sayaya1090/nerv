package app

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/delivery"
)

// Only an existing, validated observation can cross a candidate boundary.
// The new verifier must independently attest the new inputs and replacement.
func retainPages(m *delivery.TestMilestone, policy *delivery.ReleasePolicy) {
	at := time.Now()
	m.VerificationHold = nil
	m.DefectRef = ""
	old := m.DeploymentProof
	m.DeploymentProof = nil
	if m.IndependentDeployment() && !m.OfflinePublication() && old != nil && old.Offline == nil && old.Pages != nil && old.Pages.ValidFor(policy, at) && old.Pages.Inputs.Complete() {
		m.DeploymentProof = &delivery.DeploymentProof{Pages: old.Pages}
	}
}

func deploymentSubmission(r delivery.Release, m delivery.TestMilestone, p *delivery.DeploymentProof, at time.Time) (*delivery.DeploymentProof, error) {
	if p == nil {
		return m.DeploymentProof, nil
	}
	policy := r.Policy
	next := *p
	if !m.IndependentDeployment() || next.CandidateSHA == "" || next.CandidateSHA != r.Deployment.CandidateSHA {
		return nil, errors.New("deployment proof must match the current independent deployment candidate")
	}
	if !m.PublicationScope.ValidFor(next.CandidateSHA, policy, at) {
		return nil, errors.New("invalid publication approval for candidate")
	}
	if m.RecoveryOnly && m.PublicationScope == nil {
		if next.Offline != nil || next.Pages != nil || next.ReuseBasis != "" {
			return nil, errors.New("recovery_only accepts only the current drill")
		}
		return &next, nil
	}
	if m.OfflinePublication() {
		if next.Pages != nil || next.ReuseBasis != "" {
			return nil, errors.New("offline verification cannot use publication evidence")
		}
		m.DeploymentProof = &next
		if next.Offline != nil && !m.ValidOfflineCallFor(next.CandidateSHA, policy, at) {
			return nil, errors.New("invalid offline call: verify approved hashes, runner isolation, outage observations, SSH push and restore")
		}
		return &next, nil
	}
	if next.Offline != nil {
		return nil, errors.New("offline call is not publication evidence")
	}
	if next.Pages != nil {
		if next.Pages.DrillRunID != next.DrillRunID || next.Pages.SourceSHA != next.CandidateSHA || !next.Pages.ValidFor(policy, at) || next.Pages.Inputs != next.Inputs {
			return nil, errors.New("invalid publication job, commit, inputs or outage window; omit pages and report blocked")
		}
		next.ReuseBasis = ""
	} else if old := m.DeploymentProof; old != nil && old.Offline == nil && old.Pages != nil && old.Pages.ValidFor(policy, at) {
		if old.Pages.SourceSHA == next.CandidateSHA && old.CandidateSHA == next.CandidateSHA && old.Pages.DrillRunID == next.DrillRunID && old.Pages.Inputs == next.Inputs {
			next.Pages = old.Pages
		} else if old.Pages.SourceSHA != next.CandidateSHA && old.Pages.DrillRunID != next.DrillRunID && next.Inputs.Complete() && next.Inputs == old.Pages.Inputs && strings.TrimSpace(next.ReuseBasis) != "" {
			next.Pages = old.Pages
		}
	}
	return &next, nil
}

func refreshHold(m *delivery.TestMilestone, policy *delivery.ReleasePolicy) {
	at := time.Now()
	if m.VerificationHold == nil {
		return
	}
	hold := *m.VerificationHold
	hold.Owner = m.OwnerSeat
	hold.Missing = nil
	for _, it := range m.Checklist {
		if !it.Checked {
			hold.Missing = append(hold.Missing, it.ID)
		}
	}
	if m.IndependentDeployment() {
		p := m.DeploymentProof
		if !p.ValidDrill() {
			hold.Missing = append(hold.Missing, "candidate_drill")
		}
		if m.OfflinePublication() {
			if !m.ValidOfflineCallFor(m.PublicationScope.CandidateSHA, policy, at) {
				hold.Missing = append(hold.Missing, "offline_call")
			}
		} else if (!m.RecoveryOnly || m.PublicationScope != nil) && (p == nil || p.Pages == nil || p.CandidateSHA == "") {
			kind := "publication"
			if _, target := policy.PublicationTarget(); target != nil {
				kind = target.PublicationMethod()
			}
			hold.Missing = append(hold.Missing, kind+"_during_outage")
		}
	}
	if len(hold.Missing) == 0 {
		hold.Missing = []string{"verification_evidence"}
	}
	m.VerificationHold = &hold
}

// A transport retry may repeat the last comment and evidence batch.
func repeatedHold(prev, next delivery.TestMilestone) bool {
	if prev.Status != delivery.MilestoneBlocked || next.Status != delivery.MilestoneBlocked {
		return false
	}
	if n := len(prev.Comments); n > 0 && len(next.Comments) == n+1 && next.Comments[n].Author == prev.Comments[n-1].Author && next.Comments[n].Text == prev.Comments[n-1].Text {
		next.Comments = next.Comments[:n]
	}
	if n := len(prev.Evidence); len(next.Evidence) > n {
		added := next.Evidence[n:]
		if len(added) <= n && slices.Equal(prev.Evidence[n-len(added):], added) {
			next.Evidence = next.Evidence[:n]
		}
	}
	// The digest includes the submitted evidence. Ignore only the derived
	// digest when comparing a retried batch with the previous hold.
	if waitingOnMilestones(prev) && waitingOnMilestones(next) && prev.VerificationHold.Scope != "" && next.VerificationHold.Scope != "" {
		h := *next.VerificationHold
		h.Scope = prev.VerificationHold.Scope
		next.VerificationHold = &h
	}
	return reflect.DeepEqual(prev, next)
}

// Classify under the release CAS, before journaling a pass. Never infer a
// defect from free text, or allow an unchecked historical result to pass.
func classifyVerification(r delivery.Release, m *delivery.TestMilestone, status delivery.MilestoneStatus, meta *MilestoneMetaPatch, bound bool) (delivery.MilestoneStatus, error) {
	at := time.Now()
	var patch MilestoneMetaPatch
	if meta != nil {
		patch = *meta
	}
	reason, needed := strings.TrimSpace(patch.BlockReason), strings.TrimSpace(patch.NeededEvidence)
	defect := strings.TrimSpace(patch.DefectRef)
	if status == delivery.MilestoneWaived {
		m.VerificationHold = nil
		return status, nil
	}
	if m.Mode != delivery.MilestoneModeAgentAuto {
		if status == delivery.MilestoneBlocked || reason != "" || needed != "" || patch.DeploymentProof != nil || defect != "" {
			return status, errors.New("verification evidence fields require agent_auto")
		}
		return status, nil
	}
	if m.IndependentDeployment() && bound && (m.Status == delivery.MilestonePassed || m.Status == delivery.MilestoneWaived) {
		return status, errStaleVerification
	}
	if m.Status == delivery.MilestoneBlocked && !bound {
		return status, errors.New("resume in the bound verification case or request an approved waiver")
	}
	if patch.DeploymentProof != nil && !bound {
		return status, ErrVerificationMilestoneScopeDenied
	}
	if m.IndependentDeployment() && defect != "" && !bound {
		return status, ErrVerificationMilestoneScopeDenied
	}
	if defect != "" && (status != delivery.MilestoneFailed || reason != "" || needed != "") {
		return status, errors.New("defect_ref requires failed without a hold")
	}
	if reason != "" || needed != "" || status == delivery.MilestoneFailed && m.IndependentDeployment() && defect == "" {
		status = delivery.MilestoneBlocked
	}
	if status == delivery.MilestoneBlocked && (!bound || m.VerificationCaseID == "") {
		return status, errors.New("evidence hold requires a verification case")
	}
	if m.Status == delivery.MilestoneBlocked && status == delivery.MilestoneRunning && patch.DeploymentProof == nil && strings.TrimSpace(patch.AddComment) == "" {
		return status, errors.New("provide new evidence in the bound case to resume")
	}
	if m.Status == delivery.MilestoneBlocked && status == delivery.MilestonePending {
		return status, ErrInvalidReleaseState
	}
	proof, err := deploymentSubmission(r, *m, patch.DeploymentProof, at)
	if err != nil {
		return status, err
	}
	m.DeploymentProof = proof
	m.DefectRef = defect
	m.VerificationHold = nil
	if status == delivery.MilestoneBlocked {
		if reason == "" {
			reason = strings.TrimSpace(patch.AddComment)
		}
		if reason == "" {
			reason = "미확인 증빙 또는 접근 제한"
		}
		if needed == "" {
			needed = "미확인 항목의 원본 실행 기록 또는 실제 결함의 근거"
		}
		m.VerificationHold = &delivery.VerificationHold{Reason: reason, Needed: needed, Resume: fmt.Sprintf("%s에서 증빙을 추가하고 같은 후보를 재검증하세요.", m.VerificationCaseID)}
	}
	if status == delivery.MilestonePassed && m.IndependentDeployment() {
		next := *m
		if patch.Checklist != nil {
			next.Checklist = *patch.Checklist
		}
		if next.RecoveryOnly && next.PublicationScope == nil && (!bound || strings.TrimSpace(patch.AddComment) == "") {
			return status, errors.New("recovery_only requires a bound verification report citing drill and recovery access records")
		}
		if !next.ValidDeploymentProof(r, at) {
			if next.RecoveryOnly && next.PublicationScope == nil {
				return status, errors.New("recovery_only requires a current replacement, restart and restore drill and both recovery checks")
			}
			if next.OfflinePublication() {
				return status, errors.New("independent deployment requires current drill, complete checklist and approved offline_call proof; use blocked")
			}
			return status, errors.New("independent deployment requires current drill, complete checklist and validated publication outage proof; use blocked or request a waiver")
		}
	}
	return status, nil
}
