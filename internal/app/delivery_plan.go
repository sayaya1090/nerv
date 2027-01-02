package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/port"
)

var (
	ErrWaiveApprovalRequired = errors.New("waived milestone requires a target-bound, unconsumed approve_waive decision_id")
	ErrCrossZoneIDCollision  = errors.New("entity id already exists in a higher security zone")
	ErrReleaseAlreadyExists  = errors.New("release already exists")
	ErrReleaseFinalized      = errors.New("cannot mutate or re-deploy an already released or rolled_back release")
	ErrInvalidReleaseState   = errors.New("invalid release state transition")
)

func (s *Service) validateIncludedCasesNotVerification(ctx context.Context, caseIDs []string) error {
	for _, rawID := range caseIDs {
		cid := strings.TrimSpace(rawID)
		if cid == "" {
			continue
		}
		c, err := s.LoadCase(ctx, cid)
		if err != nil || c == nil {
			continue
		}
		if c.BackMerge != nil {
			return fmt.Errorf("back-merge case %s cannot be included in a release", cid)
		}
		if c.VerificationTarget != nil {
			return fmt.Errorf("%w: %s (target=%s:%s)", ErrVerificationCaseNotReleasable, cid, c.VerificationTarget.ReleaseID, c.VerificationTarget.MilestoneID)
		}
		if c.RemoteHandoff != nil {
			return fmt.Errorf("%w: %s (remote_handoff=%s:%s)", ErrVerificationCaseNotReleasable, cid, c.RemoteHandoff.Node, c.RemoteHandoff.HandoffID)
		}
	}
	return nil
}

// Pin at creation or explicit manager reset, never on refresh or replay. Client edits
// cannot select the policy or substitute easier checks for the two required ones.
func (s *Service) pinRecoveryTemplate(rel delivery.Release, m *delivery.TestMilestone) error {
	if m.RecoveryOnly {
		return errors.New("recovery_only is assigned by the release planner")
	}
	if m.MilestoneID != delivery.IndependentDeploymentID {
		if m.TestKind == delivery.RecoveryOnly {
			return errors.New("recovery_only requires independent deployment")
		}
		return nil
	}
	// Resolve the trusted stage from the selected targets, never from a
	// caller-supplied milestone alone. Duplicate IDs are ambiguous.
	var template *delivery.ProjectMilestoneSpec
	ids := rel.TargetIDs
	if !slices.Contains(ids, rel.ProjectID) {
		ids = append(slices.Clone(ids), rel.ProjectID)
	}
	for _, id := range ids {
		if id == "" {
			continue
		}
		project, ok := s.GetProject(id, rel.Zone)
		if !ok || project.WorkspaceID != rel.WorkspaceID || project.Zone != rel.Zone || project.RepoID != rel.TargetRepoID {
			continue
		}
		for i := range project.Milestones {
			spec := &project.Milestones[i]
			if spec.MilestoneID != m.MilestoneID || spec.Mode != delivery.MilestoneModeAgentAuto {
				continue
			}
			if m.StageID != id || m.Mode != spec.Mode || m.VerifyWith != "" || m.Workflow != "" {
				return errors.New("independent deployment must retain its project stage and verification mode")
			}
			template = spec
		}
	}
	if template == nil {
		if m.TestKind == delivery.RecoveryOnly {
			return errors.New("recovery_only requires a matching project template")
		}
		return nil
	}
	if m.TestKind != "" && m.TestKind != template.TestKind {
		return errors.New("independent deployment policy differs from project")
	}
	m.TestKind = template.TestKind
	if m.TestKind != delivery.RecoveryOnly && rel.Policy != nil && rel.Policy.Publication != nil {
		method := rel.Policy.Publication.PublicationMethod()
		if m.TestKind == "" {
			m.TestKind = method
		} else if m.TestKind != delivery.OfflinePublication && m.TestKind != method {
			return errors.New("independent deployment method differs from project publication policy")
		}
	}
	if template.TestKind != delivery.RecoveryOnly && len(template.Checklist) == 0 {
		return nil
	}
	if template.TestKind == delivery.RecoveryOnly && len(template.Checklist) != 2 {
		return errors.New("recovery_only requires two project checks")
	}
	checks := make([]delivery.ChecklistItem, len(template.Checklist))
	for i, label := range template.Checklist {
		checks[i] = delivery.ChecklistItem{ID: fmt.Sprintf("chk-%d", i+1), Label: label}
	}
	if len(m.Checklist) != 0 && !slices.Equal(m.Checklist, checks) {
		return errors.New("independent deployment checklist differs from the project template; refresh the plan")
	}
	m.Checklist = checks
	m.RecoveryOnly = template.TestKind == delivery.RecoveryOnly
	return nil
}

func (s *Service) PlanRelease(ctx context.Context, rel delivery.Release) (string, error) {
	return s.planRelease(ctx, rel, false)
}

// PlanReleaseWithLinkedIssues enforces the interactive planner contract even
// on nodes without a workspace catalog.
func (s *Service) PlanReleaseWithLinkedIssues(ctx context.Context, rel delivery.Release) (string, error) {
	return s.planRelease(ctx, rel, true)
}

func (s *Service) planRelease(ctx context.Context, rel delivery.Release, requireLinks bool) (string, error) {
	if !s.permits(rel.Zone, rel.WorkspaceID, port.ReleaseExecution) {
		return "", ErrCapabilityDenied
	}
	if len(rel.BackMergeRuns) > 0 || rel.PublishedTag != nil || rel.BackMerge != nil || rel.State == delivery.ReleaseBackMerging || rel.BackMergeCaseID != "" || len(rel.StageRollouts) > 0 || len(rel.DeploymentReceipts) > 0 || rel.Deployment.RollbackSHA != "" || rel.Deployment.Rollout != nil || rel.State == delivery.ReleaseDeploying || rel.State == delivery.ReleaseRollingBack || rel.State == delivery.ReleaseDeployFailed || rel.State == delivery.ReleaseRollbackFailed {
		return "", errors.New("deployment operations are created by the release executor")
	}
	if rel.State == "" {
		rel.State = delivery.ReleasePlanning
	}
	if err := s.pinReleasePolicy(&rel); err != nil {
		return "", err
	}
	validateOwner := s.verificationOwnerValidator(ctx, rel.Zone, rel.WorkspaceID)
	rel.TestSchedule = slices.Clone(rel.TestSchedule)
	for i, m := range rel.TestSchedule {
		if err := s.pinRecoveryTemplate(rel, &rel.TestSchedule[i]); err != nil {
			return "", err
		}
		if m.PublicationScope != nil || m.DeploymentProof != nil || m.VerificationHold != nil || m.DefectRef != "" || m.Status == delivery.MilestoneBlocked || m.IndependentDeployment() && m.Status == delivery.MilestonePassed {
			return "", errors.New("verification observations cannot be supplied in a release plan")
		}
		rel.TestSchedule[i].VerificationRecovery = ""
		rel.TestSchedule[i].MilestoneCompletion = delivery.MilestoneCompletion{}
		if err := validateOwner(m.Mode, m.MilestoneID, m.OwnerSeat); err != nil {
			return "", err
		}
	}
	rawBranch := strings.TrimSpace(rel.ReleaseBranch)
	switch {
	case strings.EqualFold(rawBranch, "none"), strings.EqualFold(rawBranch, "direct"), strings.EqualFold(rawBranch, "off"):
		rel.ReleaseBranch = ""
	case rawBranch == "", strings.EqualFold(rawBranch, "auto"):
		rel.ReleaseBranch = rel.PlannedBranch()
		if rel.ReleaseBranch == "" {
			return "", errors.New("invalid automatic release branch")
		}
	default:
		rel.ReleaseBranch = strings.TrimPrefix(rawBranch, "refs/heads/")
		if rel.ReleaseBranch == "" {
			return "", errors.New("invalid release branch")
		}
	}
	rel.BaseBranch = strings.TrimPrefix(strings.TrimSpace(rel.BaseBranch), "refs/heads/")
	if rel.BaseBranch == "" {
		if defBr := strings.TrimSpace(s.repoDefaultBranch(ctx, rel.TargetRepoID, rel.WorkspaceID, rel.Zone)); defBr != "" {
			rel.BaseBranch = delivery.NormalizeReleaseBranch(defBr)
		}
		if rel.BaseBranch == "" {
			if _, writes := s.cells.(port.ReleaseBranchEnsurer); writes {
				return "", errors.New("release default branch not confirmed")
			}
			rel.BaseBranch = "main"
		}
	}
	rel.PinnedPRs = delivery.NormalizePinnedReleasePRs(rel.PinnedPRs)
	rel.Deployment.Candidates = delivery.NormalizeReleaseCandidates(rel.Deployment.Candidates)
	if strings.TrimSpace(rel.Deployment.CandidateSHA) == "" && len(rel.Deployment.Candidates) > 0 {
		rel.Deployment.CandidateSHA = rel.Deployment.Candidates[0].CommitSHA
	}
	if err := s.checkZoneAllowedByTier(rel.Zone); err != nil {
		return "", err
	}

	s.releaseMu.Lock()
	defer s.releaseMu.Unlock()

	for casAttempt := 0; casAttempt < 3; casAttempt++ {
		snap, err := s.loadConsistentDeliverySnapshot(ctx)
		if err != nil {
			if len(rel.IncludedIssue) > 0 {
				return "", ErrReleaseIssueUnavailable
			}
			return "", err
		}
		if err := s.validateReleaseWorkspace(ctx, rel, snap, requireLinks); err != nil {
			return "", err
		}
		if err := s.validateIncludedCasesNotVerification(ctx, rel.IncludedCases); err != nil {
			return "", err
		}
		if err := delivery.ValidateRelease(rel); err != nil {
			return "", err
		}
		if prev, exists := snap.releases[rel.ReleaseID]; exists {
			if prev.Zone != rel.Zone {
				return "", fmt.Errorf("%w: release %s exists in zone %s", ErrCrossZoneIDCollision, rel.ReleaseID, prev.Zone)
			}
			// If a prior PlanRelease wrote ReleasePlanned to the ledger and failed while publishing the initial
			// Hub deliverable, allow retrying the missing deliverable publish while preserving `prev` untouched!
			if s.artifacts != nil && prev.State == delivery.ReleasePlanning && prev.Version == rel.Version && prev.Title == rel.Title {
				uri := "releases/" + prev.ReleaseID
				if _, found, lErr := s.artifacts.Lookup(ctx, prev.Zone, uri); lErr == nil && !found {
					changes, err := s.prepareAssignments(ctx, snap, prev)
					if err != nil {
						return "", err
					}
					if err := s.commitAssignments(ctx, prev.Zone, snap.seqByZone[prev.Zone], changes); err != nil {
						return "", err
					}
					return s.publishReleaseDeliverable(ctx, prev)
				}
			}
			return "", fmt.Errorf("%w: %s (state=%s)", ErrReleaseAlreadyExists, rel.ReleaseID, prev.State)
		}
		changes, err := s.prepareAssignments(ctx, snap, rel)
		if err != nil {
			return "", err
		}
		if casAttempt == 0 {
			if err := s.pinBackMerge(ctx, &rel); err != nil {
				return "", err
			}
		}
		if err := s.checkPlanStages(rel); err != nil {
			return "", err
		}
		if err := s.checkNewPublication(ctx, rel, snap.releases); err != nil {
			return "", err
		}
		if rb := rel.EffectiveReleaseBranch(); rb != "" {
			verified := false
			if _, ok := s.cells.(port.ReleaseBranchEnsurer); ok && !rel.PRForbidden() {
				if conn, _, auto := s.findPRConnectorForRepo(ctx, rel.WorkspaceID, rel.TargetRepoID); auto {
					if p := rel.BackMergePolicy; p != nil && !rel.BackMergeDisabled() && (conn.Name() != p.Connector || conn.Target() != p.Repo) {
						return "", errors.New("릴리즈 브랜치 생성 커넥터와 역병합 정책을 일치시키세요")
					}
					branchSHA, ensureErr := s.ensureRemoteReleaseBranch(ctx, rel.WorkspaceID, rel.TargetRepoID, rel)
					if ensureErr != nil {
						return "", ensureErr
					}
					verified = true
					if rel.Deployment.CandidateSHA == "" {
						rel.Deployment.CandidateSHA = branchSHA
					} else if err := releaseContains(ctx, conn, branchSHA, rel.Deployment.CandidateSHA); err != nil {
						return "", fmt.Errorf("%s 후보 확인 실패: %w", rb, err)
					}
				}
			}
			if !verified && rel.BackMergePolicy != nil && !rel.BackMergeDisabled() && rel.Deployment.CandidateSHA == "" {
				conn := s.connectorsSnapshot()[rel.BackMergePolicy.Connector]
				tip, err := releaseTip(ctx, conn, rb)
				if err != nil {
					return "", fmt.Errorf("%s 확인 불가 · 릴리즈 브랜치와 조회 권한을 확인하세요", rb)
				}
				rel.Deployment.CandidateSHA = tip
				verified = true
			}
			if !verified && rel.Deployment.CandidateSHA != "" {
				if err := s.checkReleaseCandidate(ctx, rel, nil); err != nil {
					return "", err
				}
			}
		}
		b, err := json.Marshal(rel)
		if err != nil {
			return "", err
		}
		expectedSeq := snap.seqByZone[rel.Zone]
		appErr := s.appendGlobalIfSeq(ctx, rel.Zone, expectedSeq, ledger.Event{
			Type:  ledger.ReleasePlanned,
			Zone:  rel.Zone,
			Actor: ledger.Actor{Kind: "manager", ID: "local"},
			Data:  b,
		})
		if errors.Is(appErr, port.ErrLedgerSeqConflict) && casAttempt < 2 {
			continue
		}
		if appErr != nil {
			return "", appErr
		}
		if err := s.commitAssignments(ctx, rel.Zone, expectedSeq+1, changes); err != nil {
			return "", err
		}
		return s.publishReleaseDeliverable(ctx, rel)
	}
	return "", port.ErrLedgerSeqConflict
}

// ReleasePlanPatch specifies editable fields for an existing non-finalized Release plan.
type ReleasePlanPatch struct {
	assignment         *assignmentChange
	assignmentSeq      int64
	addCaseID          string
	expectedBranch     *string
	expectedDeployment *delivery.DeploymentPlan
	TestPlanReview     *delivery.TestPlanReview
	TestSchedule       []delivery.TestMilestone
	Version            *string
	Title              *string
	ReleaseBranch      *string
	BaseBranch         *string
	FreezeDate         *string
	ReleaseDate        *string
	CandidateSHA       *string
	Candidates         []delivery.ReleaseCandidateTarget
	HasCandidates      bool
	RollbackRef        *string
	Connector          *string
	RequiredWorkflows  []string
	HasWorkflows       bool
	IncludedCases      []string
	HasCases           bool
	IncludedIssues     []string
	HasIssues          bool
	PinnedPRs          []delivery.PinnedReleasePR
	HasPinnedPRs       bool
	DeployCaseID       *string
	ResetFromStage     string
	ResetReason        string

	// RequireLinkedIssues applies the interactive rule to unscoped plans as well.
	RequireLinkedIssues bool
}

// A verification case belongs to one plan, even when the candidate SHA is unchanged.
func invalidateVerificationCase(policy *delivery.ReleasePolicy, m *delivery.TestMilestone, reason string, candidateChanged bool) {
	if !candidateChanged {
		m.DeploymentProof = nil
	}
	retainPages(m, policy)
	m.PublicationScope = nil
	m.VerificationRecovery = ""
	m.MilestoneCompletion = delivery.MilestoneCompletion{}
	if m.VerificationCaseID == "" {
		return
	}
	now := time.Now().UTC()
	m.Comments = append(m.Comments, delivery.MilestoneComment{
		ID: fmt.Sprintf("cmt-reset-%d", now.UnixNano()), Author: "nerv",
		Text:      fmt.Sprintf("%s으로 %s 검증 연결이 해제됐습니다. 현재 계획의 선행 배포를 확인한 뒤 검증을 다시 실행하세요.", reason, m.VerificationCaseID),
		CreatedAt: now.Format(time.RFC3339),
	})
	m.VerificationCaseID = ""
}

// UpdateReleasePlan updates mutable fields (version, title, schedule dates, included cases/issues,
// candidate SHA, rollback ref, CI settings) of an existing non-finalized Release atomically via CAS.
func (s *Service) UpdateReleasePlan(ctx context.Context, releaseID string, patch ReleasePlanPatch) (delivery.Release, error) {
	cleanID := strings.TrimSpace(releaseID)
	if cleanID == "" {
		return delivery.Release{}, errors.New("release_id is required")
	}
	if patch.CandidateSHA != nil || patch.HasCandidates {
		snap, err := s.loadReleaseGlobalSnapshot(ctx)
		if err != nil {
			return delivery.Release{}, err
		}
		if r, ok := snap.releases[cleanID]; ok {
			unlock, err := s.lockBranches(ctx, s.candidateKey(ctx, r))
			if err != nil {
				return delivery.Release{}, err
			}
			defer unlock()
			if patch.expectedBranch == nil {
				branch := r.EffectiveReleaseBranch()
				patch.expectedBranch = &branch
			}
			if patch.expectedDeployment == nil {
				patch.expectedDeployment = &r.Deployment
			}
		}
	}
	return s.applyReleasePlan(ctx, cleanID, patch)
}

func (s *Service) applyReleasePlan(ctx context.Context, cleanID string, patch ReleasePlanPatch) (delivery.Release, error) {
	s.releaseMu.Lock()
	defer s.releaseMu.Unlock()
	return s.updateReleasePlanLocked(ctx, cleanID, patch)
}

func (s *Service) updateReleasePlanLocked(ctx context.Context, cleanID string, patch ReleasePlanPatch) (delivery.Release, error) {
	for casAttempt := 0; casAttempt < 3; casAttempt++ {
		snap, err := s.loadConsistentDeliverySnapshot(ctx)
		if err != nil {
			// Without an explicit replacement, a web edit inherits the stored issue list.
			if (patch.RequireLinkedIssues && !patch.HasIssues) || (patch.HasIssues && len(patch.IncludedIssues) > 0) {
				return delivery.Release{}, ErrReleaseIssueUnavailable
			}
			return delivery.Release{}, err
		}
		cur, ok := snap.releases[cleanID]
		if !ok {
			return delivery.Release{}, fmt.Errorf("release %q not found", cleanID)
		}
		if !s.permits(cur.Zone, cur.WorkspaceID, port.ReleaseExecution) {
			return delivery.Release{}, ErrCapabilityDenied
		}
		if err := s.checkZoneAllowedByTier(cur.Zone); err != nil {
			return delivery.Release{}, err
		}
		if !cur.State.CanUpdateMilestones() {
			return delivery.Release{}, fmt.Errorf("%w: release %s is already %s", ErrReleaseFinalized, cleanID, cur.State)
		}
		if patch.assignment != nil && snap.seqByZone[cur.Zone] != patch.assignmentSeq {
			return delivery.Release{}, port.ErrLedgerSeqConflict
		}
		if patch.expectedBranch != nil && *patch.expectedBranch != cur.EffectiveReleaseBranch() {
			return delivery.Release{}, errors.New("release branch changed concurrently")
		}
		if expected := patch.expectedDeployment; expected != nil && (expected.CandidateSHA != cur.Deployment.CandidateSHA || expected.Connector != cur.Deployment.Connector) {
			return delivery.Release{}, errors.New("release candidate changed concurrently; retry merge reconciliation")
		}
		if patch.addCaseID != "" && slices.Contains(cur.IncludedCases, patch.addCaseID) {
			return cur, nil
		}
		if patch.CandidateSHA != nil && strings.TrimSpace(*patch.CandidateSHA) == cur.Deployment.CandidateSHA {
			rest := patch
			rest.CandidateSHA = nil
			// These preconditions were checked above. They do not mutate the plan.
			rest.expectedDeployment = nil
			rest.expectedBranch = nil
			if reflect.DeepEqual(rest, ReleasePlanPatch{}) {
				return cur, nil
			}
		}
		if err := s.requireUnusedVersion(ctx, cur); err != nil {
			return delivery.Release{}, err
		}
		resetFromStage := strings.TrimSpace(patch.ResetFromStage)
		var resetStages map[string]bool
		preservedMilestones := map[string]delivery.TestMilestone{}
		origCandidateSHA := strings.TrimSpace(cur.Deployment.CandidateSHA)
		shaChanged := patch.CandidateSHA != nil && strings.TrimSpace(*patch.CandidateSHA) != origCandidateSHA
		candidatesChanged := patch.HasCandidates && !slices.Equal(
			delivery.NormalizeReleaseCandidates(patch.Candidates),
			delivery.NormalizeReleaseCandidates(cur.Deployment.Candidates),
		)
		if resetFromStage != "" {
			resetIdx := slices.Index(cur.TargetIDs, resetFromStage)
			if resetIdx < 0 {
				return delivery.Release{}, fmt.Errorf("reset_from_stage %q not found in release stages", resetFromStage)
			}
			if resetIdx > 0 {
				if shaChanged || candidatesChanged {
					return delivery.Release{}, errors.New("cannot preserve upstream stage pass state when candidate_sha changes; reset from the first stage")
				}
				resetStages = make(map[string]bool, len(cur.TargetIDs)-resetIdx)
				for _, sid := range cur.TargetIDs[resetIdx:] {
					resetStages[sid] = true
				}
				for _, m := range cur.TestSchedule {
					if m.StageID != "" && !resetStages[m.StageID] {
						preservedMilestones[m.MilestoneID] = m
					}
				}
			}
		}
		if patch.Version != nil {
			if v := strings.TrimSpace(*patch.Version); v != "" {
				cur.Version = v
			}
		}
		if patch.Title != nil {
			if t := strings.TrimSpace(*patch.Title); t != "" {
				cur.Title = t
			}
		}
		if p := cur.BackMergePolicy; p != nil && !cur.BackMergeDisabled() && (patch.ReleaseBranch != nil && *patch.ReleaseBranch != p.Branch || patch.BaseBranch != nil && *patch.BaseBranch != p.Base || patch.Connector != nil && *patch.Connector != p.Connector) {
			return cur, errors.New("역병합 계획에 고정된 브랜치·커넥터는 변경할 수 없습니다")
		}
		if patch.ReleaseBranch != nil {
			rawBranch := strings.TrimSpace(*patch.ReleaseBranch)
			switch {
			case rawBranch == "", strings.EqualFold(rawBranch, "none"), strings.EqualFold(rawBranch, "direct"), strings.EqualFold(rawBranch, "off"):
				cur.ReleaseBranch = ""
			case strings.EqualFold(rawBranch, "auto"):
				cur.ReleaseBranch = cur.PlannedBranch()
				if cur.ReleaseBranch == "" {
					return cur, errors.New("invalid automatic release branch")
				}
			default:
				cur.ReleaseBranch = strings.TrimPrefix(rawBranch, "refs/heads/")
				if cur.ReleaseBranch == "" {
					return delivery.Release{}, errors.New("invalid release branch")
				}
			}
		}
		if patch.BaseBranch != nil {
			cur.BaseBranch = strings.TrimPrefix(strings.TrimSpace(*patch.BaseBranch), "refs/heads/")
		}
		if patch.ReleaseBranch != nil || patch.BaseBranch != nil {
			if p := cur.BackMergePolicy; p != nil && p.Base != "" && cur.EffectiveBaseBranch() != p.Base {
				return cur, errors.New("기준 브랜치가 승인된 계획과 다릅니다")
			}
			if err := cur.ValidateBranch(); err != nil {
				return cur, err
			}
		}
		if patch.ReleaseDate != nil {
			if d := strings.TrimSpace(*patch.ReleaseDate); d != "" {
				cur.ReleaseDate = d
				for i := range cur.TestSchedule {
					if cur.TestSchedule[i].Status == delivery.MilestonePending {
						cur.TestSchedule[i].PlannedDate = d
					}
				}
			}
		}
		if patch.FreezeDate != nil {
			if d := strings.TrimSpace(*patch.FreezeDate); d != "" {
				cur.FreezeDate = d
			}
		}
		if patch.TestPlanReview != nil {
			if len(patch.TestSchedule) == 0 {
				return delivery.Release{}, errors.New("reviewed test schedule is empty")
			}
			for _, m := range patch.TestSchedule {
				if m.PublicationScope != nil || m.DeploymentProof != nil || m.VerificationHold != nil || m.DefectRef != "" || m.VerificationRecovery != "" || m.MilestoneCompletion != (delivery.MilestoneCompletion{}) || m.Workflow != "" || m.Trigger != "" || m.VerifiedSHA != "" || m.WaiveDecisionID != "" || m.Status != delivery.MilestonePending || len(m.Evidence) != 0 {
					return delivery.Release{}, errors.New("replacement test steps must be pending")
				}
			}
			replacement := slices.Clone(patch.TestSchedule)
			if err := checkPolicyReview(cur, replacement); err != nil {
				return delivery.Release{}, err
			}
			for _, old := range cur.TestSchedule {
				if old.IndependentDeployment() && !slices.ContainsFunc(replacement, func(m delivery.TestMilestone) bool {
					return m.IndependentDeployment() && m.StageID == old.StageID && m.VerifyWith == old.VerifyWith
				}) {
					return delivery.Release{}, errors.New("cannot remove or rebind independent deployment")
				}
			}
			for i := range replacement {
				m := &replacement[i]
				prev := slices.IndexFunc(cur.TestSchedule, func(old delivery.TestMilestone) bool { return old.MilestoneID == m.MilestoneID })
				if (m.RecoveryOnly || m.TestKind == delivery.RecoveryOnly) && (prev < 0 || !cur.TestSchedule[prev].RecoveryOnly) {
					return delivery.Release{}, errors.New("cannot introduce recovery_only by editing a plan")
				}
				if prev >= 0 && cur.TestSchedule[prev].IndependentDeployment() {
					old := cur.TestSchedule[prev]
					if m.TestKind != "" && m.TestKind != old.TestKind {
						return delivery.Release{}, errors.New("cannot change independent deployment policy by editing a plan")
					}
					m.TestKind = old.TestKind
					m.PublicationScope = old.PublicationScope
					m.Comments = slices.Clone(old.Comments)
					if m.StageID != old.StageID || m.Mode != old.Mode || len(m.Checklist) != len(old.Checklist) {
						return delivery.Release{}, errors.New("cannot replace independent deployment checks")
					}
					for j, it := range m.Checklist {
						if it.ID != old.Checklist[j].ID || it.Label != old.Checklist[j].Label {
							return delivery.Release{}, errors.New("cannot replace independent deployment checks")
						}
					}
					m.RecoveryOnly = old.RecoveryOnly
				}
			}
			cur.TestSchedule = replacement
			cur.TestPlanReview = patch.TestPlanReview
		}
		if patch.TestPlanReview != nil && patch.CandidateSHA == nil {
			patch.CandidateSHA = &cur.Deployment.CandidateSHA
		}
		if patch.CandidateSHA != nil {
			next := strings.TrimSpace(*patch.CandidateSHA)
			if (next != cur.Deployment.CandidateSHA || patch.TestPlanReview != nil) && cur.ProjectID != "" {
				cur.Deployment.CandidateSHA = next
				cur.TestSchedule = slices.DeleteFunc(cur.TestSchedule, func(m delivery.TestMilestone) bool { return m.Workflow != "" && m.VerifyWith == "" })
				if err := s.ResolveReleaseDefaultsFromProject(ctx, cur.ProjectID, &cur, cur.FreezeDate, cur.ReleaseDate); err != nil {
					return delivery.Release{}, err
				}
			}
			cur.Deployment.CandidateSHA = next
		}
		if patch.HasCandidates {
			cur.Deployment.Candidates = delivery.NormalizeReleaseCandidates(patch.Candidates)
			if patch.CandidateSHA == nil && len(cur.Deployment.Candidates) > 0 && strings.TrimSpace(cur.Deployment.CandidateSHA) == "" {
				cur.Deployment.CandidateSHA = cur.Deployment.Candidates[0].CommitSHA
			}
		}
		if patch.RollbackRef != nil {
			if rb := strings.TrimSpace(*patch.RollbackRef); rb != "" {
				cur.Deployment.RollbackRef = rb
			}
		}
		if cur.TestPlanReview != nil && patch.TestPlanReview == nil {
			if patch.CandidateSHA != nil {
				cur.TestPlanReview.CandidateSHA = cur.Deployment.CandidateSHA
			}
			if patch.RollbackRef != nil {
				cur.TestPlanReview.Baseline = cur.Deployment.RollbackRef
			}
		}
		if patch.Connector != nil {
			if *patch.Connector != cur.Deployment.Connector && slices.ContainsFunc(cur.TestSchedule, func(m delivery.TestMilestone) bool { return m.Workflow != "" }) {
				return delivery.Release{}, errors.New("CI connector is bound to automatic release tests")
			}
			cur.Deployment.Connector = strings.TrimSpace(*patch.Connector)
		}
		if patch.HasWorkflows {
			cur.Deployment.RequiredWorkflows = slices.Clone(patch.RequiredWorkflows)
			for _, m := range cur.TestSchedule {
				if m.Workflow != "" && !slices.Contains(cur.Deployment.RequiredWorkflows, m.Workflow) {
					cur.Deployment.RequiredWorkflows = append(cur.Deployment.RequiredWorkflows, m.Workflow)
				}
			}
		}
		// Apply automatic additions against the current CAS snapshot. A stale
		// list must not reintroduce a retired case or drop a concurrent addition.
		if patch.addCaseID != "" {
			if slices.Contains(cur.IncludedCases, patch.addCaseID) {
				return cur, nil
			}
			patch.IncludedCases = append(slices.Clone(cur.IncludedCases), patch.addCaseID)
			patch.HasCases = true
		}
		if patch.HasCases {
			cur.IncludedCases = slices.Clone(patch.IncludedCases)
			if len(cur.IncludedCases) > 0 && strings.TrimSpace(cur.Deployment.DeployCaseID) == "" {
				cur.Deployment.DeployCaseID = cur.IncludedCases[0]
			}
		}
		if patch.HasIssues {
			cur.IncludedIssue = slices.Clone(patch.IncludedIssues)
		}
		if patch.HasPinnedPRs {
			if cur.PRForbidden() && len(patch.PinnedPRs) > 0 {
				return cur, errors.New("프로젝트 정책에서 고정 PR을 금지했습니다")
			}
			cur.PinnedPRs = delivery.NormalizePinnedReleasePRs(patch.PinnedPRs)
		}
		if patch.DeployCaseID != nil {
			cur.Deployment.DeployCaseID = strings.TrimSpace(*patch.DeployCaseID)
		}
		if err := s.validateReleaseWorkspace(ctx, cur, snap, patch.RequireLinkedIssues); err != nil {
			return delivery.Release{}, err
		}
		if patch.HasCases {
			if err := s.validateIncludedCasesNotVerification(ctx, cur.IncludedCases); err != nil {
				return delivery.Release{}, err
			}
		}
		var changes []assignmentChange
		if patch.HasCases {
			changes, err = s.prepareAssignments(ctx, snap, cur)
			if err != nil {
				return delivery.Release{}, err
			}
		}
		if a := patch.assignment; a != nil {
			// Commit the requested auto-merge setting in the same case event.
			changes = slices.DeleteFunc(changes, func(v assignmentChange) bool { return v.c.ID == a.c.ID })
			changes = append(changes, *a)
		}
		if patch.HasCases && slices.Equal(cur.IncludedCases, snap.releases[cleanID].IncludedCases) {
			rest := patch
			rest.HasCases = false
			rest.IncludedCases = nil
			if reflect.DeepEqual(rest, ReleasePlanPatch{}) {
				return cur, s.commitAssignments(ctx, cur.Zone, snap.seqByZone[cur.Zone], changes)
			}
		}
		// Any plan modification resets stage deployment states, test dispatches, verification milestones,
		// and prior deploy approval. When reset_from_stage is specified for a downstream stage (e.g.,
		// deploy-script/workflow fix unrelated to upstream stages), preserve upstream stages and reset
		// only from reset_from_stage onward.
		cur.Deployment.Rollout = nil
		cur.Deployment.RollbackSHA = ""
		cur.Deployment.DeployDecisionID = ""
		cur.PostDeploy = nil
		resetCause := "릴리즈 계획 변경"
		if shaChanged || candidatesChanged {
			resetCause = "배포 후보 변경"
		} else if patch.HasCases || patch.HasIssues || patch.HasPinnedPRs {
			resetCause = "릴리즈 범위 재설정"
		}
		if len(resetStages) == 0 {
			cur.State = delivery.ReleasePlanning
			cur.StageStates = nil
			cur.StageRollouts = nil
			cur.StageDeployedSHA = nil
			cur.TestDispatches = nil
			for i := range cur.TestSchedule {
				// Opening a fix case must retain the failure and its run evidence.
				// A new candidate still invalidates all applicable checks.
				if patch.addCaseID != "" && cur.TestSchedule[i].Status == delivery.MilestoneFailed {
					continue
				}
				// In multi-repo candidate updates, preserve repo-scoped milestones whose bound
				// target repo SHA and artifact did not change; invalidate everything else.
				if patch.HasCandidates && !cur.TestSchedule[i].IndependentDeployment() &&
					len(cur.Deployment.Candidates) > 0 &&
					cur.TestSchedule[i].Status == delivery.MilestonePassed &&
					strings.TrimSpace(cur.TestSchedule[i].TargetRepo) != "" {
					if ok, _ := cur.MilestoneVerificationMatchesCandidate(cur.TestSchedule[i]); ok {
						continue
					}
				}
				invalidateVerificationCase(cur.Policy, &cur.TestSchedule[i], resetCause, shaChanged && patch.Connector == nil && patch.TestPlanReview == nil)
				cur.TestSchedule[i].Status = delivery.MilestonePending
				cur.TestSchedule[i].Evidence = nil
				cur.TestSchedule[i].VerifiedSHA = ""
				cur.TestSchedule[i].VerifiedRepo = ""
				cur.TestSchedule[i].VerifiedEnvironment = ""
				cur.TestSchedule[i].VerifiedArtifactID = ""
				cur.TestSchedule[i].VerifiedArtifactDigest = ""
				cur.TestSchedule[i].CompletedAt = ""
				cur.TestSchedule[i].ArtifactURI = ""
				cur.TestSchedule[i].WaiveDecisionID = ""
				for j := range cur.TestSchedule[i].Checklist {
					cur.TestSchedule[i].Checklist[j].Checked = false
					cur.TestSchedule[i].Checklist[j].CheckedBy = ""
					cur.TestSchedule[i].Checklist[j].CheckedAt = ""
				}
				if strings.TrimSpace(cur.ReleaseDate) != "" {
					cur.TestSchedule[i].PlannedDate = cur.ReleaseDate
				}
			}
		} else {
			cur.State = delivery.ReleaseTesting
			for sid := range resetStages {
				delete(cur.StageStates, sid)
				delete(cur.StageDeployedSHA, sid)
			}
			if len(cur.StageRollouts) > 0 {
				kept := cur.StageRollouts[:0]
				for _, sr := range cur.StageRollouts {
					if !resetStages[sr.StageID] {
						kept = append(kept, sr)
					}
				}
				cur.StageRollouts = kept
			}
			resetReason := strings.TrimSpace(patch.ResetReason)
			reasonRecorded := false
			for i := range cur.TestSchedule {
				m := cur.TestSchedule[i]
				if m.StageID != "" && !resetStages[m.StageID] {
					if prev, ok := preservedMilestones[m.MilestoneID]; ok {
						cur.TestSchedule[i] = prev
					}
					continue
				}
				if m.Workflow != "" && cur.TestDispatches != nil {
					delete(cur.TestDispatches, delivery.TestDispatchKey(m.StageID, m.Workflow))
					delete(cur.TestDispatches, m.Workflow)
				}
				invalidateVerificationCase(cur.Policy, &cur.TestSchedule[i], resetCause, false)
				cur.TestSchedule[i].Status = delivery.MilestonePending
				cur.TestSchedule[i].Evidence = nil
				cur.TestSchedule[i].VerifiedSHA = ""
				cur.TestSchedule[i].CompletedAt = ""
				cur.TestSchedule[i].ArtifactURI = ""
				cur.TestSchedule[i].WaiveDecisionID = ""
				for j := range cur.TestSchedule[i].Checklist {
					cur.TestSchedule[i].Checklist[j].Checked = false
					cur.TestSchedule[i].Checklist[j].CheckedBy = ""
					cur.TestSchedule[i].Checklist[j].CheckedAt = ""
				}
				if strings.TrimSpace(cur.ReleaseDate) != "" {
					cur.TestSchedule[i].PlannedDate = cur.ReleaseDate
				}
				if resetReason != "" && !reasonRecorded && m.StageID == resetFromStage {
					cur.TestSchedule[i].Comments = append(cur.TestSchedule[i].Comments, delivery.MilestoneComment{
						ID:        fmt.Sprintf("cmt-reset-%d", time.Now().UTC().UnixNano()),
						Author:    "manager",
						Text:      fmt.Sprintf("[%s 부터 부분 재검증] %s", resetFromStage, resetReason),
						CreatedAt: time.Now().UTC().Format(time.RFC3339),
					})
					reasonRecorded = true
				}
			}
		}
		if (shaChanged || patch.ReleaseBranch != nil || patch.Connector != nil) && cur.Deployment.CandidateSHA != "" {
			if err := s.checkReleaseCandidate(ctx, cur, nil); err != nil {
				return delivery.Release{}, err
			}
		}
		oldTarget, err := publicationFor(snap.releases[cleanID])
		if err != nil {
			return delivery.Release{}, err
		}
		newTarget, err := publicationFor(cur)
		if err != nil {
			return delivery.Release{}, err
		}
		if oldTarget.milestone != newTarget.milestone || oldTarget.repo != newTarget.repo {
			return delivery.Release{}, errors.New("태그 게시 정책을 변경하려면 새 계획이 필요합니다")
		}
		if oldTarget.name != newTarget.name {
			if err := s.checkNewPublication(ctx, cur, snap.releases); err != nil {
				return delivery.Release{}, err
			}
		}
		if err := delivery.ValidateRelease(cur); err != nil {
			return delivery.Release{}, err
		}
		if err := s.checkPlanStages(cur); err != nil {
			return delivery.Release{}, err
		}
		b, err := json.Marshal(cur)
		if err != nil {
			return delivery.Release{}, err
		}
		expectedSeq := snap.seqByZone[cur.Zone]
		appErr := s.appendGlobalIfSeq(ctx, cur.Zone, expectedSeq, ledger.Event{
			Type:  ledger.ReleasePlanned,
			Zone:  cur.Zone,
			Actor: ledger.Actor{Kind: "manager", ID: "local"},
			Data:  b,
		})
		if errors.Is(appErr, port.ErrLedgerSeqConflict) && casAttempt < 2 && !patch.HasCases {
			continue
		}
		if appErr != nil {
			return delivery.Release{}, appErr
		}
		if err := s.commitAssignments(ctx, cur.Zone, expectedSeq+1, changes); err != nil {
			return cur, err
		}
		_, _ = s.publishReleaseDeliverable(ctx, cur)
		if shaChanged && strings.TrimSpace(cur.Deployment.CandidateSHA) != "" {
			cleaned, cleanupErr := s.cleanupReleaseFixesLocked(ctx, cur.ReleaseID, releaseCandidateBinding(cur), nil)
			if cleanupErr != nil {
				log.Printf("release fix cleanup %s: %v", cur.ReleaseID, cleanupErr)
			}
			if len(cleaned) > 0 || cleanupErr != nil {
				if snapshot, e := s.loadReleaseGlobalSnapshot(ctx); e == nil {
					cur = snapshot.releases[cur.ReleaseID]
				}
			}
		}
		return cur, nil
	}
	return delivery.Release{}, port.ErrLedgerSeqConflict
}

func (s *Service) updateExistingReleaseDeploymentCAS(ctx context.Context, releaseID string, mut func(*delivery.Release) error) (delivery.Release, error) {
	s.releaseMu.Lock()
	defer s.releaseMu.Unlock()

	for casAttempt := 0; casAttempt < 3; casAttempt++ {
		snap, err := s.loadReleaseGlobalSnapshot(ctx)
		if err != nil {
			return delivery.Release{}, err
		}
		cur, exists := snap.releases[releaseID]
		if !exists {
			return delivery.Release{}, fmt.Errorf("release %q does not exist", releaseID)
		}
		if !cur.State.CanUpdateMilestones() {
			return delivery.Release{}, fmt.Errorf("%w: %s is %s", ErrReleaseFinalized, releaseID, cur.State)
		}
		if err := mut(&cur); err != nil {
			return delivery.Release{}, err
		}
		b, err := json.Marshal(cur)
		if err != nil {
			return delivery.Release{}, err
		}
		expectedSeq := snap.seqByZone[cur.Zone]
		appErr := s.appendGlobalIfSeq(ctx, cur.Zone, expectedSeq, ledger.Event{
			Type:  ledger.ReleasePlanned,
			Zone:  cur.Zone,
			Actor: ledger.Actor{Kind: "manager", ID: "local"},
			Data:  b,
		})
		if errors.Is(appErr, port.ErrLedgerSeqConflict) && casAttempt < 2 {
			continue
		}
		if appErr != nil {
			return delivery.Release{}, appErr
		}
		_, _ = s.publishReleaseDeliverable(ctx, cur)
		return cur, nil
	}
	return delivery.Release{}, port.ErrLedgerSeqConflict
}
