package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// Store only a fully checked submission from the bound verifier. Never derive
// a pass from an agent's prose, completed todos or a historical receipt.
type verificationSave struct {
	Digest          string
	Session         string
	Seat            string
	Captured        time.Time
	DeploymentProof *delivery.DeploymentProof `json:",omitempty"`
	Scope           string
	Reason          string
	Actor           string
	Artifact        string
	Checklist       []delivery.ChecklistItem
	Report          string
	Evidence        []delivery.TestEvidence
}

func (v verificationSave) digest() string {
	v.Digest = ""
	data, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return sha256Hex(data)
}
func (v verificationSave) validAt(now time.Time) bool {
	return v.Digest != "" && v.Digest == v.digest() && !now.Before(v.Captured) && now.Sub(v.Captured) < 24*time.Hour
}

func verificationScope(r delivery.Release, m delivery.TestMilestone) string {
	// Exclude rollout progress and receipts: these change when the prerequisite clears.
	data, _ := json.Marshal([]any{r.ReleaseID, r.Zone, r.WorkspaceID, r.ProjectID, r.Version, r.TargetRepoID, r.TargetIDs, r.StageUpstreams,
		r.Deployment.CandidateSHA, r.Deployment.CandidateBindingHash(), r.Deployment.Environment, r.IncludedCases, r.IncludedIssue, r.PinnedPRs, r.TestPlanReview, m})
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func pendingVerification(events []ledger.Event) *verificationSave {
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].Type != ledger.CaseRetryUpdated || events[i].Actor.ID == "step_check" {
			continue
		}
		var u retryUpdate
		if json.Unmarshal(events[i].Data, &u) != nil {
			return nil
		}
		if u.Verification != nil || u.Completion != nil || u.AssessmentHold != "" {
			continue
		}
		if u.Pending != nil && (!u.Pending.validAt(time.Now()) || events[i].Actor.Kind != "coordinator" || events[i].Actor.ID != "nerv") {
			return nil
		}
		if !u.Resume {
			return u.Pending
		}
	}
	return nil
}

func (s *Service) rememberVerification(ctx context.Context, scope MCPCallerScope, r delivery.Release, m delivery.TestMilestone, actor, artifact string, meta *MilestoneMetaPatch, evidence []delivery.TestEvidence, reason string) error {
	if r.Zone != zone.Secure || scope.VerificationTarget == nil || scope.CaseID == "" || scope.CaseID != m.VerificationCaseID ||
		m.Mode != delivery.MilestoneModeAgentAuto || (m.Status != delivery.MilestoneRunning && m.Status != delivery.MilestoneBlocked) || r.Deployment.CandidateSHA == "" ||
		meta == nil || meta.Checklist == nil || len(m.Checklist) == 0 || len(*meta.Checklist) != len(m.Checklist) ||
		(strings.TrimSpace(meta.AddComment) == "" && len(evidence) == 0 && meta.DeploymentProof == nil) {
		return nil
	}
	for i, item := range *meta.Checklist {
		if !item.Checked || item.ID != m.Checklist[i].ID || item.Label != m.Checklist[i].Label {
			return nil
		}
	}
	c, events, err := s.LoadCaseWithEvents(ctx, scope.CaseID)
	if err != nil {
		return err
	}
	if c.Zone != r.Zone || c.WorkspaceID != r.WorkspaceID || c.VerificationTarget == nil || *c.VerificationTarget != *scope.VerificationTarget ||
		c.VerificationTarget.CandidateSHA != r.Deployment.CandidateSHA || c.VerificationTarget.ReleaseID != r.ReleaseID ||
		c.VerificationTarget.MilestoneID != m.MilestoneID || c.VerificationTarget.StageID != m.StageID {
		return nil
	}
	save := verificationSave{DeploymentProof: meta.DeploymentProof, Scope: verificationScope(r, m), Reason: reason, Actor: actor, Artifact: artifact, Checklist: *meta.Checklist, Report: meta.AddComment, Evidence: evidence}
	save.Session, save.Seat, save.Captured = c.AssignedSession, c.AssignedSeat, time.Now().UTC()
	save.Digest = save.digest()
	data, err := json.Marshal(retryUpdate{Pending: &save})
	if err != nil {
		return err
	}
	return s.appendCaseIfSeq(ctx, c.ID, events[len(events)-1].Seq, ledger.Event{Type: ledger.CaseRetryUpdated, CaseID: c.ID, Zone: c.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: data})
}

var errStaleVerification = errors.New("검증 범위 또는 근거가 변경되어 재검증이 필요합니다")

// A successful retry goes through the original authorization, upstream and
// global sequence checks. Recheck the scope under the release lock on every CAS.
func (s *Service) savePendingVerification(ctx context.Context, c *caseflow.Case, save *verificationSave) (bool, error) {
	if save == nil || !save.validAt(time.Now()) || save.Session != c.AssignedSession || save.Seat != c.AssignedSeat || c.VerificationTarget == nil || c.Aborted || c.State == caseflow.Closed || hasUnresolvedBlockingDecision(c) {
		return false, nil
	}
	if c.Interrupted || s.GetCaseArchive(c.ID, c.Zone, c.Zone).Archived || c.State == caseflow.Verified || remainingVerificationTodos(s.ListCaseSteps(c.ID, c.Zone, c.Zone)) != 0 {
		return false, nil
	}
	target := c.VerificationTarget
	ctx = WithMCPCallerScope(ctx, MCPCallerScope{CaseID: c.ID, WorkspaceID: c.WorkspaceID, Role: "operator", VerificationTarget: target})
	meta := &MilestoneMetaPatch{DeploymentProof: save.DeploymentProof, Checklist: &save.Checklist, AddComment: save.Report, retryScope: save.Scope}
	_, _, err := s.UpdateReleaseMilestoneWithMeta(ctx, target.ReleaseID, target.MilestoneID, delivery.MilestonePassed, save.Artifact, "", save.Actor, meta, save.Evidence...)
	if errors.Is(err, errStaleVerification) {
		return false, nil
	}
	if err != nil {
		return true, err
	}
	fresh, events, err := s.LoadCaseWithEvents(ctx, c.ID)
	if err != nil {
		return true, err
	}
	if fresh.State == caseflow.Verified {
		return true, nil
	}
	if fresh.Aborted || fresh.State == caseflow.Closed || hasUnresolvedBlockingDecision(fresh) || operatorHold(fresh, events) != "" {
		return true, ErrInvalidReleaseState
	}
	data, _ := json.Marshal(hillMovedPayload{From: fresh.State, To: caseflow.Verified, Reason: "선행 배포 확인 후 기존 검증 결과 저장 완료"})
	err = s.appendCaseIfSeq(ctx, c.ID, events[len(events)-1].Seq, ledger.Event{Type: ledger.HillMoved, CaseID: c.ID, Zone: c.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: data})
	if errors.Is(err, port.ErrLedgerSeqConflict) {
		if latest, e := s.LoadCase(ctx, c.ID); e == nil && latest.State == caseflow.Verified {
			return true, nil
		}
	}
	return true, err
}

func matchesVerificationSubmission(m delivery.TestMilestone, meta *MilestoneMetaPatch, actor, artifact string, evidence []delivery.TestEvidence) bool {
	if artifact != "" && artifact != m.ArtifactURI || len(m.Checklist) != len(*meta.Checklist) || len(m.Evidence) < len(evidence) || !slices.Equal(m.Evidence[len(m.Evidence)-len(evidence):], evidence) {
		return false
	}
	for i, item := range *meta.Checklist {
		got := m.Checklist[i]
		if item.ID != got.ID || item.Label != got.Label || !got.Checked {
			return false
		}
	}
	if report := strings.TrimSpace(meta.AddComment); report != "" {
		if len(m.Comments) == 0 {
			return false
		}
		last := m.Comments[len(m.Comments)-1]
		return last.Author == actor && last.Text == report
	}
	return len(evidence) > 0 || meta.DeploymentProof != nil
}
