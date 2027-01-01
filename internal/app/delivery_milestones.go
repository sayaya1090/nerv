package app

import (
	"context"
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

// CheckMilestoneWaiver uses the same ledger projection as the write CAS.
func (s *Service) CheckMilestoneWaiver(ctx context.Context, releaseID, milestoneID, decisionID string) (delivery.TestMilestone, error) {
	snap, err := s.loadConsistentDeliverySnapshot(ctx)
	if err != nil {
		return delivery.TestMilestone{}, err
	}
	rel, ok := snap.releases[releaseID]
	if !ok {
		return delivery.TestMilestone{}, fmt.Errorf("release %q not found", releaseID)
	}
	for _, m := range rel.TestSchedule {
		if m.MilestoneID == milestoneID {
			if err := validateWaiver(snap, releaseID, milestoneID, decisionID); err != nil {
				return m, err
			}
			if m.Status != delivery.MilestoneWaived {
				if err := s.checkPublicationWaiver(ctx, rel, m); err != nil {
					return m, err
				}
				if !rel.State.CanUpdateMilestones() {
					return m, ErrReleaseFinalized
				}
				if err := checkMilestoneUpstream(rel, m); err != nil {
					return m, err
				}
			}
			return m, nil
		}
	}
	return delivery.TestMilestone{}, fmt.Errorf("milestone %q not found", milestoneID)
}

func validateWaiver(snap consistentDeliverySnapshot, releaseID, milestoneID, waiveDecisionID string) error {
	expectedRef := releaseID + ":" + milestoneID
	vd, exists := snap.resolved[waiveDecisionID]
	if waiveDecisionID == "" || !exists || vd.Kind != string(caseflow.KindMilestoneWaive) ||
		vd.RefID != expectedRef || vd.SelectedOption != "approve_waive" ||
		(vd.ConsumedByEntity != "" && vd.ConsumedByEntity != expectedRef) {
		return fmt.Errorf("%w: decision_id=%q target=%s", ErrWaiveApprovalRequired, waiveDecisionID, expectedRef)
	}
	return nil
}

// UpdateReleaseMilestone updates a test milestone status/evidence on a non-finalized Release,
// enforcing resolved approve_waive decisions when status == waived, and publishes version N+1!
func (s *Service) UpdateReleaseMilestone(
	ctx context.Context,
	releaseID, milestoneID string,
	status delivery.MilestoneStatus,
	artifactURI, waiveDecisionID, actorID string,
	evidence ...delivery.TestEvidence,
) (delivery.Release, string, error) {
	return s.UpdateReleaseMilestoneWithMeta(ctx, releaseID, milestoneID, status, artifactURI, waiveDecisionID, actorID, nil, evidence...)
}

// UpdateReleaseMilestoneWithMeta atomically validates and applies both metadata (labels, comments,
// attachments, due date, owner, checklist) and status/evidence changes in a single ledger CAS write.
func (s *Service) UpdateReleaseMilestoneWithMeta(
	ctx context.Context,
	releaseID, milestoneID string,
	status delivery.MilestoneStatus,
	artifactURI, waiveDecisionID, actorID string,
	meta *MilestoneMetaPatch,
	evidence ...delivery.TestEvidence,
) (delivery.Release, string, error) {
	if !status.Valid() {
		return delivery.Release{}, "", fmt.Errorf("invalid milestone status %q", status)
	}
	for _, e := range evidence {
		if strings.TrimSpace(e.Name) == "" || strings.TrimSpace(e.Value) == "" || (e.URL != "" && delivery.SanitizeExternalHTTPURL(e.URL) == "") {
			return delivery.Release{}, "", errors.New("test evidence requires a name, value and valid optional HTTP URL")
		}
	}
	if strings.TrimSpace(actorID) == "" {
		actorID = "local"
	}
	var wake *delivery.Release
	defer func() {
		if wake != nil {
			s.wakeVerificationWaiters(ctx, *wake, milestoneID)
		}
	}()
	s.releaseMu.Lock()
	defer s.releaseMu.Unlock()

	requestedStatus := status
	for casAttempt := 0; casAttempt < 3; casAttempt++ {
		status = requestedStatus
		var (
			snap    consistentDeliverySnapshot
			snapErr error
		)
		if status == delivery.MilestoneWaived {
			snap, snapErr = s.loadConsistentDeliverySnapshot(ctx)
		} else {
			snap, snapErr = s.loadReleaseGlobalSnapshot(ctx)
		}
		if snapErr != nil {
			return delivery.Release{}, "", snapErr
		}
		rel, ok := snap.releases[releaseID]
		if !ok {
			return delivery.Release{}, "", fmt.Errorf("release %q not found", releaseID)
		}
		if !rel.State.CanUpdateMilestones() {
			return delivery.Release{}, "", fmt.Errorf("%w: %s is %s", ErrReleaseFinalized, releaseID, rel.State)
		}
		expectedSeq := snap.seqByZone[rel.Zone]
		if status == delivery.MilestoneWaived {
			if err := validateWaiver(snap, releaseID, milestoneID, waiveDecisionID); err != nil {
				return delivery.Release{}, "", err
			}
		}

		found := false
		var completed *delivery.TestMilestone
		for i := range rel.TestSchedule {
			if rel.TestSchedule[i].MilestoneID == milestoneID {
				scope, _ := mcpCallerScopeFrom(ctx)
				m := rel.TestSchedule[i]
				if status == delivery.MilestoneWaived && m.Status != status {
					if err := s.checkPublicationWaiver(ctx, rel, m); err != nil {
						return delivery.Release{}, "", err
					}
				}
				if status == delivery.MilestoneWaived && m.Status == status {
					// Never append another comment or replace the original waiver reason.
					return delivery.Release{}, "", fmt.Errorf("%w: milestone already waived; reload the release", ErrInvalidReleaseState)
				}
				if rel.Policy != nil && rel.Policy.ObservationSource == "script:"+m.MilestoneID && (len(evidence) > 0 || status == delivery.MilestonePassed && m.Status != status) {
					return delivery.Release{}, "", errors.New("observation evidence requires the registered script run")
				}
				if err := validateSmoke(rel, m.MilestoneID, soakCandidate(rel, m), evidence); err != nil {
					return delivery.Release{}, "", err
				}
				replaying := meta != nil && meta.retryScope != ""
				if err := checkVerificationBinding(rel, m, scope.CaseID, scope.VerificationTarget); err != nil {
					// Observations made before self-deployment describe the previous
					// binary. They cannot be replayed once the new server starts.
					if !replaying && status == delivery.MilestonePassed && errors.Is(err, ErrInvalidReleaseState) && !errors.Is(err, errSelfDeployPending) {
						if saveErr := s.rememberVerification(ctx, scope, rel, m, actorID, artifactURI, meta, evidence, err.Error()); saveErr != nil {
							return delivery.Release{}, "", errors.Join(err, saveErr)
						}
					}
					return delivery.Release{}, "", err
				}
				if scope.VerificationTarget != nil {
					if err := s.checkOperatorHold(ctx, scope.CaseID); err != nil {
						return delivery.Release{}, "", err
					}
				}
				if replaying {
					if archived, err := s.verificationArchived(rel, scope.CaseID); err != nil {
						return delivery.Release{}, "", err
					} else if archived {
						return delivery.Release{}, "", errStaleVerification
					}
					current, evs, err := s.LoadCaseWithEvents(ctx, scope.CaseID)
					if err != nil {
						return delivery.Release{}, "", err
					}
					if current.State != caseflow.Verified && verificationStopped(current, evs) {
						return delivery.Release{}, "", errStaleVerification
					}
					if current.WorkspaceID != rel.WorkspaceID || current.Zone != rel.Zone || m.OwnerSeat != "" && current.AssignedSeat != m.OwnerSeat {
						return delivery.Release{}, "", errStaleVerification
					}
					seats, err := s.loadVerificationSeats(ctx, rel.Zone, rel.WorkspaceID)
					if err != nil {
						return delivery.Release{}, "", err
					}
					if _, ok := seats[current.AssignedSeat]; !ok {
						return delivery.Release{}, "", errStaleVerification
					}
					if rel.WorkspaceID != scope.WorkspaceID || rel.Zone != zone.Secure {
						return delivery.Release{}, "", ErrVerificationMilestoneScopeDenied
					}
					if m.Status == delivery.MilestonePassed {
						// The release CAS may have succeeded before a restart interrupted
						// the case transition. Require the original submission to match.
						if !matchesVerificationSubmission(m, meta, actorID, artifactURI, evidence) {
							return delivery.Release{}, "", errStaleVerification
						}
						if m.CompletionKind == "agent" {
							expected, ok := rel.ExpectedCandidateForMilestone(m)
							if !ok || m.VerifiedSHA != expected.CommitSHA || m.CompletionActor != actorID {
								return delivery.Release{}, "", errStaleVerification
							}
							// Only the case-side completion and archive are missing.
							return rel, "", s.finalizeVerificationCase(ctx, rel, m)
						}
						return rel, "", nil
					}
					if (m.Status != delivery.MilestoneRunning && m.Status != delivery.MilestoneBlocked) || verificationScope(rel, m) != meta.retryScope {
						return delivery.Release{}, "", errStaleVerification
					}
				}
				if rel.TestSchedule[i].Workflow != "" {
					return delivery.Release{}, "", errors.New("automatic test status is supplied by candidate CI")
				}
				if len(evidence) > 0 && m.Status != status && scope.VerificationTarget == nil {
					return delivery.Release{}, "", errors.New("test status changed; refresh before recording evidence")
				}
				if err := s.checkPrerequisiteUpdate(ctx, rel, m, scope, status, actorID, meta, evidence); err != nil {
					return delivery.Release{}, "", err
				}
				effective, err := classifyVerification(rel, &rel.TestSchedule[i], status, meta, scope.VerificationTarget != nil)
				if err != nil {
					return delivery.Release{}, "", err
				}
				status = effective
				// Journal a complete, scoped submission before the release write so
				// a restart between the case and release streams needs no new turn.
				if !replaying && scope.VerificationTarget != nil && status == delivery.MilestonePassed && (m.Status == delivery.MilestoneRunning || m.Status == delivery.MilestoneBlocked) && (meta == nil || meta.OwnerSeat == nil) {
					if err := s.rememberVerification(ctx, scope, rel, m, actorID, artifactURI, meta, evidence, "검증 결과 저장 대기"); err != nil {
						return delivery.Release{}, "", err
					}
				}
				if meta != nil {
					if err := s.validateOwnerChange(ctx, rel, rel.TestSchedule[i], meta.OwnerSeat); err != nil {
						return delivery.Release{}, "", err
					}
					metaActor := strings.TrimSpace(actorID)
					if metaActor == "" {
						metaActor = "local"
					}
					if err := applyMilestoneMetaPatch(&rel, &rel.TestSchedule[i], *meta, metaActor, time.Now().UTC().Format(time.RFC3339), false); err != nil {
						return delivery.Release{}, "", err
					}
				}
				if m.Status != status {
					rel.TestSchedule[i].VerificationRecovery = ""
				}
				rel.TestSchedule[i].Status = status
				refreshHold(&rel.TestSchedule[i], rel.Policy)
				if evidence != nil {
					rel.TestSchedule[i].Evidence = append(rel.TestSchedule[i].Evidence, evidence...)
				}
				if status == delivery.MilestoneWaived {
					rel.TestSchedule[i].WaiveDecisionID = waiveDecisionID
				} else {
					rel.TestSchedule[i].WaiveDecisionID = ""
				}
				if artifactURI != "" {
					rel.TestSchedule[i].ArtifactURI = artifactURI
				}
				if meta != nil && len(meta.PrerequisiteIDs) > 0 {
					if err := bindPrerequisites(rel, &rel.TestSchedule[i], meta); err != nil {
						return delivery.Release{}, "", err
					}
				}
				if repeatedHold(m, rel.TestSchedule[i]) {
					rel.TestSchedule[i] = m
					return rel, "", nil
				}
				if status == delivery.MilestonePassed {
					if exp, hasExp := rel.ExpectedCandidateForMilestone(rel.TestSchedule[i]); hasExp {
						rel.TestSchedule[i].VerifiedSHA = exp.CommitSHA
						rel.TestSchedule[i].VerifiedRepo = exp.Repo
						rel.TestSchedule[i].VerifiedArtifactID = exp.ArtifactID
						rel.TestSchedule[i].VerifiedArtifactDigest = exp.ArtifactDigest
					}
					verEnv := strings.TrimSpace(rel.TestSchedule[i].Environment)
					if verEnv == "" && strings.TrimSpace(rel.TestSchedule[i].StageID) != "" {
						if proj, hasProj := s.GetProject(rel.TestSchedule[i].StageID, rel.Zone); hasProj && proj.DefaultEnvironment != "" {
							verEnv = string(proj.DefaultEnvironment)
						}
					}
					if verEnv == "" {
						verEnv = string(rel.Deployment.Environment)
					}
					rel.TestSchedule[i].VerifiedEnvironment = verEnv
				} else {
					rel.TestSchedule[i].VerifiedSHA = ""
					rel.TestSchedule[i].VerifiedRepo = ""
					rel.TestSchedule[i].VerifiedEnvironment = ""
					rel.TestSchedule[i].VerifiedArtifactID = ""
					rel.TestSchedule[i].VerifiedArtifactDigest = ""
				}
				if status == delivery.MilestonePassed || status == delivery.MilestoneWaived {
					next := &rel.TestSchedule[i]
					if m.Status != status || m.CompletedAt == "" {
						next.CompletedAt = time.Now().Format(time.RFC3339)
					}
					if m.Mode == delivery.MilestoneModeAgentAuto && m.Status != status {
						next.MilestoneCompletion = s.verificationCompletion(rel, *next, scope.VerificationTarget != nil, actorID, meta)
					}
					if next.VerificationCaseID != "" && next.CompletionKind != "" {
						completed = next
					}
				} else {
					rel.TestSchedule[i].CompletedAt = ""
					rel.TestSchedule[i].MilestoneCompletion = delivery.MilestoneCompletion{}
				}

				found = true
				break
			}
		}
		if !found {
			return delivery.Release{}, "", fmt.Errorf("milestone %q not found in release %s", milestoneID, releaseID)
		}
		rel.State = delivery.ReleaseTesting
		b, err := json.Marshal(rel)
		if err != nil {
			return delivery.Release{}, "", err
		}
		appErr := s.appendGlobalIfSeq(ctx, rel.Zone, expectedSeq, ledger.Event{
			Type:  ledger.ReleaseTestUpdated,
			Zone:  rel.Zone,
			Actor: ledger.Actor{Kind: "manager", ID: actorID},
			Data:  b,
		})
		if errors.Is(appErr, port.ErrLedgerSeqConflict) && casAttempt < 2 {
			continue
		}
		if appErr != nil {
			return delivery.Release{}, "", appErr
		}
		if status == delivery.MilestonePassed {
			wake = &rel
		}
		uri, err := s.publishReleaseDeliverable(ctx, rel)
		if completed != nil {
			err = errors.Join(err, s.finalizeVerificationCase(ctx, rel, *completed))
		}
		return rel, uri, err
	}
	return delivery.Release{}, "", port.ErrLedgerSeqConflict
}

// UpdateReleaseMilestoneOwner sets or clears the free-text assignee (person or seat) on a milestone.
func (s *Service) UpdateReleaseMilestoneOwner(ctx context.Context, releaseID, milestoneID, ownerSeat, actorID string) (delivery.Release, error) {
	if strings.TrimSpace(actorID) == "" {
		actorID = "local"
	}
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
		if !rel.State.CanUpdateMilestones() {
			return delivery.Release{}, fmt.Errorf("%w: %s is %s", ErrReleaseFinalized, releaseID, rel.State)
		}
		found := false
		for i := range rel.TestSchedule {
			if rel.TestSchedule[i].MilestoneID == milestoneID {
				if err := s.validateOwnerChange(ctx, rel, rel.TestSchedule[i], &ownerSeat); err != nil {
					return delivery.Release{}, err
				}
				rel.TestSchedule[i].OwnerSeat = strings.TrimSpace(ownerSeat)
				refreshHold(&rel.TestSchedule[i], rel.Policy)
				found = true
				break
			}
		}
		if !found {
			return delivery.Release{}, fmt.Errorf("milestone %q not found in release %s", milestoneID, releaseID)
		}
		b, err := json.Marshal(rel)
		if err != nil {
			return delivery.Release{}, err
		}
		appErr := s.appendGlobalIfSeq(ctx, rel.Zone, snap.seqByZone[rel.Zone], ledger.Event{
			Type:  ledger.ReleaseTestUpdated,
			Zone:  rel.Zone,
			Actor: ledger.Actor{Kind: "manager", ID: actorID},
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

// PublicationApproval is accepted only by the secure manager endpoint.
type PublicationApproval struct {
	Kind           string `json:"kind"`
	CandidateSHA   string `json:"candidate_sha"`
	WorkflowSHA256 string `json:"workflow_sha256"`
	PublishSHA256  string `json:"publish_run_sha256"`
	Reason         string `json:"reason"`
}

// Only the secure manager publication endpoint can opt an existing gate into
// the registered recovery template. Never reuse checks from the old scope.
func (s *Service) approveRecovery(rel *delivery.Release, m *delivery.TestMilestone, a PublicationApproval, actor string) error {
	if rel.Zone != zone.Secure || !m.IndependentDeployment() || m.RecoveryOnly ||
		(m.Status != delivery.MilestonePending && m.Status != delivery.MilestoneBlocked) ||
		rel.StageStates[m.StageID] == delivery.ReleaseReleased || m.WaiveDecisionID != "" {
		return ErrInvalidReleaseState
	}
	if !delivery.ValidCommitRevision(a.CandidateSHA) || a.CandidateSHA != rel.Deployment.CandidateSHA ||
		strings.TrimSpace(a.Reason) == "" || a.WorkflowSHA256 != "" || a.PublishSHA256 != "" {
		return errors.New("recovery policy change requires current candidate and reason")
	}
	next := *m
	next.TestKind, next.Checklist = "", nil
	if err := s.pinRecoveryTemplate(*rel, &next); err != nil {
		return err
	}
	if !next.RecoveryOnly {
		return errors.New("register recovery_only on the selected stage first")
	}
	prev := "unsupported"
	if _, target := rel.Policy.PublicationTarget(); target != nil {
		prev = target.PublicationMethod()
	}
	if m.PublicationScope != nil {
		prev = m.PublicationScope.Kind
	}
	now := time.Now().UTC()
	audit := fmt.Sprintf("publication_scope %s → recovery_only candidate=%s reason=%q; reverify chk-1 and chk-2", prev, a.CandidateSHA, strings.TrimSpace(a.Reason))
	invalidateVerificationCase(rel.Policy, &next, "독립 배포 증빙 정책 변경", false)
	next.Status = delivery.MilestonePending
	next.Evidence, next.ArtifactURI, next.CompletedAt = nil, "", ""
	next.VerifiedSHA, next.VerifiedRepo, next.VerifiedEnvironment = "", "", ""
	next.VerifiedArtifactID, next.VerifiedArtifactDigest = "", ""
	next.Comments = append(next.Comments, delivery.MilestoneComment{ID: fmt.Sprintf("cmt-policy-%d", now.UnixNano()), Author: actor, Text: audit, CreatedAt: now.Format(time.RFC3339Nano)})
	*m = next
	rel.Deployment.DeployDecisionID = ""
	return nil
}

func approvePublication(rel *delivery.Release, m *delivery.TestMilestone, a PublicationApproval, actor string) error {
	if rel.Zone != zone.Secure || !m.IndependentDeployment() || m.RecoveryOnly || (m.Status != delivery.MilestonePending && m.Status != delivery.MilestoneBlocked) {
		return ErrInvalidReleaseState
	}
	_, target := rel.Policy.PublicationTarget()
	if target == nil {
		return errors.New("publication policy missing from plan")
	}
	scope := &delivery.PublicationScope{Kind: a.Kind, CandidateSHA: a.CandidateSHA, WorkflowSHA256: a.WorkflowSHA256, PublishSHA256: a.PublishSHA256, Reason: strings.TrimSpace(a.Reason), ApprovedAt: time.Now().UTC(), ApprovedBy: actor}
	if !scope.ValidFor(rel.Deployment.CandidateSHA, rel.Policy, scope.ApprovedAt) {
		return errors.New("publication approval requires current candidate, reason and matching digest fields")
	}
	prev := target.PublicationMethod()
	if old := m.PublicationScope; old != nil {
		prev = old.Kind
	}
	if prev == a.Kind {
		return errors.New("publication type already selected")
	}
	audit := fmt.Sprintf("publication_scope %s → %s candidate=%s workflow_sha256=%s publish_run_sha256=%s reason=%q", prev, a.Kind, a.CandidateSHA, a.WorkflowSHA256, a.PublishSHA256, scope.Reason)
	for i := range m.Checklist {
		item := &m.Checklist[i]
		if item.ID == "chk-3" {
			audit += fmt.Sprintf(" previous chk-3=%t by=%q at=%q", item.Checked, item.CheckedBy, item.CheckedAt)
			item.Checked, item.CheckedBy, item.CheckedAt = false, "", ""
		}
	}
	m.PublicationScope = scope
	if p := m.DeploymentProof; p != nil {
		audit += fmt.Sprintf(" prior_drill=%q", p.DrillRunID)
		m.DeploymentProof = nil
		if p.ValidDrill() && p.CandidateSHA == a.CandidateSHA {
			copyProof := *p
			copyProof.Pages, copyProof.Offline, copyProof.ReuseBasis = nil, nil, ""
			m.DeploymentProof = &copyProof
		}
	}
	if h := m.VerificationHold; h != nil {
		audit += fmt.Sprintf(" prior_hold=%q prior_needed=%q", h.Reason, h.Needed)
		h.Reason = "게시 증빙 유형 변경 후 재검증 대기"
		h.Needed = "deployment_proof." + a.Kind
	}
	m.Comments = append(m.Comments, delivery.MilestoneComment{ID: fmt.Sprintf("cmt-%d", len(m.Comments)+1), Author: actor, Text: audit, CreatedAt: scope.ApprovedAt.Format(time.RFC3339Nano)})
	return nil
}

// MilestoneMetaPatch carries Trello-style metadata updates that apply to both manual and CI-auto gates.
type MilestoneMetaPatch struct {
	PrerequisiteIDs     []string
	PublicationApproval *PublicationApproval
	BlockReason         string
	NeededEvidence      string
	DefectRef           string
	DeploymentProof     *delivery.DeploymentProof
	retryScope          string
	StageID             *string
	OwnerSeat           *string
	DueDate             *string
	Labels              *[]string
	AddComment          string
	Attachments         *[]delivery.MilestoneAttachment
	Checklist           *[]delivery.ChecklistItem
}

func applyMilestoneMetaPatch(rel *delivery.Release, m *delivery.TestMilestone, patch MilestoneMetaPatch, actorID, now string, autoAdvancePending bool) error {
	if patch.PublicationApproval != nil {
		if !autoAdvancePending {
			return ErrInvalidReleaseState
		}
		return approvePublication(rel, m, *patch.PublicationApproval, actorID)
	}
	if m.IndependentDeployment() || m.VerificationHold != nil {
		if patch.StageID != nil && *patch.StageID != m.StageID {
			return errors.New("change the verification stage through a plan reset")
		}
		if patch.Checklist != nil {
			if len(*patch.Checklist) != len(m.Checklist) {
				return errors.New("verification checklist identity changed")
			}
			for i, it := range *patch.Checklist {
				if it.ID != m.Checklist[i].ID || it.Label != m.Checklist[i].Label {
					return errors.New("verification checklist identity changed")
				}
			}
		}
	}
	if patch.StageID != nil {
		if strings.TrimSpace(m.Workflow) != "" {
			return errors.New("cannot change stage_id on CI-auto milestone")
		}
		cleanStage := strings.TrimSpace(*patch.StageID)
		if cleanStage != "" && rel != nil {
			allowed := rel.ProjectID == cleanStage || slices.Contains(rel.TargetIDs, cleanStage)
			if !allowed {
				return fmt.Errorf("stage %q is not included in release %s", cleanStage, rel.ReleaseID)
			}
		}
		m.StageID = cleanStage
	}
	if patch.OwnerSeat != nil {
		m.OwnerSeat = strings.TrimSpace(*patch.OwnerSeat)
	}
	if patch.DueDate != nil {
		m.DueDate = strings.TrimSpace(*patch.DueDate)
	}
	if patch.Labels != nil {
		seen := make(map[string]bool, len(*patch.Labels))
		clean := make([]string, 0, len(*patch.Labels))
		for _, raw := range *patch.Labels {
			lbl := strings.TrimSpace(raw)
			if lbl != "" && !seen[lbl] {
				seen[lbl] = true
				clean = append(clean, lbl)
			}
		}
		m.Labels = clean
	}
	if txt := strings.TrimSpace(patch.AddComment); txt != "" {
		m.Comments = append(m.Comments, delivery.MilestoneComment{
			ID:        fmt.Sprintf("cmt-%d", len(m.Comments)+1),
			Author:    actorID,
			Text:      txt,
			CreatedAt: now,
		})
	}
	if patch.Attachments != nil {
		cleanAtt := make([]delivery.MilestoneAttachment, 0, len(*patch.Attachments))
		for idx, att := range *patch.Attachments {
			rawURL := strings.TrimSpace(att.URL)
			u := delivery.SanitizeExternalHTTPURL(rawURL)
			if u == "" && strings.HasPrefix(rawURL, "/api/releases/") && strings.Contains(rawURL, "/attachments/") && !strings.Contains(rawURL, "..") {
				u = rawURL
			}
			if u == "" {
				return errors.New("attachment requires a valid http(s) URL or uploaded file path")
			}
			title := strings.TrimSpace(att.Title)
			if title == "" {
				title = u
			}
			id := strings.TrimSpace(att.ID)
			if id == "" {
				id = fmt.Sprintf("att-%d", idx+1)
			}
			addedBy := strings.TrimSpace(att.AddedBy)
			if addedBy == "" {
				addedBy = actorID
			}
			addedAt := strings.TrimSpace(att.AddedAt)
			if addedAt == "" {
				addedAt = now
			}
			cleanAtt = append(cleanAtt, delivery.MilestoneAttachment{
				ID: id, Title: title, URL: u, AddedBy: addedBy, AddedAt: addedAt,
			})
		}
		m.Attachments = cleanAtt
	}
	if patch.Checklist != nil {
		prevByID := make(map[string]delivery.ChecklistItem, len(m.Checklist))
		for _, prev := range m.Checklist {
			prevByID[prev.ID] = prev
		}
		cleaned := make([]delivery.ChecklistItem, 0, len(*patch.Checklist))
		anyChecked := false
		for idx, it := range *patch.Checklist {
			lbl := strings.TrimSpace(it.Label)
			if lbl == "" {
				continue
			}
			id := strings.TrimSpace(it.ID)
			if id == "" {
				id = fmt.Sprintf("chk-%d", idx+1)
			}
			item := delivery.ChecklistItem{ID: id, Label: lbl, Checked: it.Checked}
			if it.Checked {
				anyChecked = true
				if prev, existed := prevByID[id]; existed && prev.Checked {
					item.CheckedBy = prev.CheckedBy
					item.CheckedAt = prev.CheckedAt
				} else {
					item.CheckedBy = actorID
					item.CheckedAt = now
				}
			}
			cleaned = append(cleaned, item)
		}
		m.Checklist = cleaned
		if autoAdvancePending && m.Workflow == "" && anyChecked && (m.Status == "" || m.Status == delivery.MilestonePending) {
			m.Status = delivery.MilestoneRunning
		}
	}
	return nil
}

// UpdateReleaseMilestoneMeta updates non-status metadata (labels, comments, attachments, due date,
// owner, checklist) on either manual or CI-automated verification gates without mutating CI status.
func (s *Service) UpdateReleaseMilestoneMeta(ctx context.Context, releaseID, milestoneID string, patch MilestoneMetaPatch, actorID string) (delivery.Release, error) {
	if strings.TrimSpace(actorID) == "" {
		actorID = "local"
	}
	var wake *delivery.Release
	defer func() {
		if wake != nil {
			s.wakeVerificationWaiters(ctx, *wake, milestoneID)
		}
	}()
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
		if !rel.State.CanUpdateMilestones() {
			return delivery.Release{}, fmt.Errorf("%w: %s is %s", ErrReleaseFinalized, releaseID, rel.State)
		}
		found := false
		now := time.Now().UTC().Format(time.RFC3339)
		for i := range rel.TestSchedule {
			if rel.TestSchedule[i].MilestoneID != milestoneID {
				continue
			}
			if err := s.validateOwnerChange(ctx, rel, rel.TestSchedule[i], patch.OwnerSeat); err != nil {
				return delivery.Release{}, err
			}
			prevStatus := rel.TestSchedule[i].Status
			if approval := patch.PublicationApproval; approval != nil && approval.Kind == delivery.RecoveryOnly {
				if err := s.approveRecovery(&rel, &rel.TestSchedule[i], *approval, actorID); err != nil {
					return delivery.Release{}, err
				}
			} else if err := applyMilestoneMetaPatch(&rel, &rel.TestSchedule[i], patch, actorID, now, true); err != nil {
				return delivery.Release{}, err
			}
			refreshHold(&rel.TestSchedule[i], rel.Policy)
			if prevStatus == delivery.MilestonePending && rel.TestSchedule[i].Status == delivery.MilestoneRunning {
				rel.State = delivery.ReleaseTesting
			}
			found = true
			break
		}
		if !found {
			return delivery.Release{}, fmt.Errorf("milestone %q not found in release %s", milestoneID, releaseID)
		}
		b, err := json.Marshal(rel)
		if err != nil {
			return delivery.Release{}, err
		}
		appErr := s.appendGlobalIfSeq(ctx, rel.Zone, snap.seqByZone[rel.Zone], ledger.Event{
			Type:  ledger.ReleaseTestUpdated,
			Zone:  rel.Zone,
			Actor: ledger.Actor{Kind: "manager", ID: actorID},
			Data:  b,
		})
		if errors.Is(appErr, port.ErrLedgerSeqConflict) && casAttempt < 2 {
			continue
		}
		if appErr != nil {
			return delivery.Release{}, appErr
		}
		_, _ = s.publishReleaseDeliverable(ctx, rel)
		if patch.Checklist != nil {
			wake = &rel
		}
		return rel, nil
	}
	return delivery.Release{}, port.ErrLedgerSeqConflict
}

// UpdateReleaseMilestoneChecklist updates checklist items on a milestone.
// Checking any item while a manual milestone is pending automatically moves it to running;
// manual pass/fail remains flexible (B-mode).
func (s *Service) UpdateReleaseMilestoneChecklist(ctx context.Context, releaseID, milestoneID string, items []delivery.ChecklistItem, actorID string) (delivery.Release, error) {
	return s.UpdateReleaseMilestoneMeta(ctx, releaseID, milestoneID, MilestoneMetaPatch{Checklist: &items}, actorID)
}

// RequestDeployApproval queues a target-bound `deploy_approve` DecisionItem (`ref_id == releaseID`,
// `target_sha256 == rel.Deployment.CandidateSHA`) required to unlock production deployment for releaseID.
func (s *Service) RequestDeployApproval(ctx context.Context, caseID, decisionID, releaseID string) error {
	return s.RequestDeployApprovalWithCandidate(ctx, caseID, decisionID, releaseID, "")
}

// RequestDeployApprovalWithCandidate pins both `releaseID` and `candidateSHA` onto a `deploy_approve` DecisionItem
// stored on the secure global ledger (independent of any Case) so post-approval candidate swaps are blocked fail-closed.
func (s *Service) RequestDeployApprovalWithCandidate(ctx context.Context, _ string, decisionID, releaseID, candidateSHA string) error {
	return s.requestDeployApproval(ctx, decisionID, releaseID, candidateSHA, "")
}

// A nonempty automaticBinding pins an automatic request to the evaluated candidate.
func (s *Service) requestDeployApproval(ctx context.Context, decisionID, releaseID, candidateSHA, automaticBinding string) error {
	snap, err := s.loadReleaseGlobalSnapshot(ctx)
	if err != nil {
		return err
	}
	rel, exists := snap.releases[releaseID]
	if !exists {
		return fmt.Errorf("release %q does not exist", releaseID)
	}
	if automaticBinding != "" {
		if rel.Zone != zone.Secure || rel.Deployment.CandidateBindingHash() != automaticBinding {
			return delivery.ErrDeployCandidateMismatch
		}
		// A hold or verification reset may have landed after the promotion
		// scan without changing the candidate. Recheck before the ledger CAS.
		at := time.Now()
		for _, m := range rel.TestSchedule {
			if m.Status == delivery.MilestoneBlocked || (m.IndependentDeployment() && m.Status != delivery.MilestoneWaived &&
				(m.Status != delivery.MilestonePassed || !m.ValidDeploymentProof(rel, at))) {
				return delivery.ErrReleaseNotReady
			}
		}
		for _, d := range snap.globalDecs {
			if d.Kind == caseflow.KindDeployApprove && d.RefID == releaseID && d.TargetSHA256 == automaticBinding {
				return nil
			}
		}
	}
	if !rel.State.CanUpdateMilestones() {
		return fmt.Errorf("%w: %s is %s", ErrReleaseFinalized, releaseID, rel.State)
	}
	if !strings.HasPrefix(decisionID, "dec_") {
		decisionID = "dec_" + decisionID
	}
	if snap.consumedDeploy[decisionID] {
		return errors.New("deploy approval was already consumed; request a fresh decision")
	}
	pinnedSHA := strings.TrimSpace(candidateSHA)
	effectiveRel := rel
	if pinnedSHA != "" && len(effectiveRel.Deployment.Candidates) == 0 {
		effectiveRel.Deployment.CandidateSHA = pinnedSHA
	}
	pinnedBinding := effectiveRel.Deployment.CandidateBindingHash()
	if pinnedBinding == "" {
		pinnedBinding = pinnedSHA
	}
	if pinnedSHA == "" {
		pinnedSHA = strings.TrimSpace(rel.Deployment.CandidateSHA)
	}
	if rel.Deployment.Environment == delivery.EnvProduction && pinnedBinding == "" {
		return fmt.Errorf("%w: release %q requires candidate_sha before requesting production deploy approval", delivery.ErrCandidateSHARequired, releaseID)
	}
	// Block deploy approval requests when passed milestones belong to a stale candidate,
	// or when a multi-repo candidate snapshot has unverified milestones.
	for _, m := range effectiveRel.TestSchedule {
		if m.Status == delivery.MilestonePassed {
			if ok, reason := effectiveRel.MilestoneVerificationMatchesCandidate(m); !ok {
				return fmt.Errorf("%w: %s", delivery.ErrReleaseNotReady, reason)
			}
			continue
		}
		if len(effectiveRel.Deployment.Candidates) > 0 && m.Status != delivery.MilestoneWaived {
			return fmt.Errorf("%w: 후보 검증 미완료로 배포 승인을 요청할 수 없습니다: %s (%s)", delivery.ErrReleaseNotReady, m.Title, m.Status)
		}
	}
	if effectiveRel.Deployment.CandidateSHA != "" {
		var prs *delivery.ReleasePRReport
		if effectiveRel.EffectiveReleaseBranch() != "" && effectiveRel.Deployment.Connector != "" {
			prs = s.InspectReleasePRs(ctx, effectiveRel)
			gate := delivery.ReadinessReport{Ready: true}
			delivery.ApplyPRReadinessBlockers(&gate, prs)
			if !gate.Ready {
				return fmt.Errorf("%w: %s", delivery.ErrReleaseNotReady, strings.Join(gate.Blockers, "; "))
			}
		}
		if err := s.checkReleaseCandidate(ctx, effectiveRel, prs); err != nil {
			return fmt.Errorf("%w: %w", delivery.ErrReleaseNotReady, err)
		}
	}
	tag, err := publicationFor(rel)
	if err != nil {
		return err
	}
	if tag.name != "" {
		if effectiveRel.Deployment.CandidateSHA != rel.Deployment.CandidateSHA {
			return delivery.ErrDeployCandidateMismatch
		}
		if err := s.checkProductionTag(ctx, &effectiveRel); err != nil {
			return fmt.Errorf("%w: %w", delivery.ErrReleaseNotReady, err)
		}
	}
	needPlanUpdate := false
	if pinnedSHA != "" && len(rel.Deployment.Candidates) == 0 && rel.Deployment.CandidateSHA != pinnedSHA {
		needPlanUpdate = true
	}
	if rel.Deployment.DeployDecisionID != decisionID {
		needPlanUpdate = true
	}
	if needPlanUpdate && automaticBinding == "" && tag.name == "" {
		if _, err := s.updateExistingReleaseDeploymentCAS(ctx, releaseID, func(cur *delivery.Release) error {
			if len(cur.Deployment.Candidates) == 0 && pinnedSHA != cur.Deployment.CandidateSHA && (cur.ProjectID != "" || cur.TestPlanReview != nil) {
				return errors.New("update candidate in release plan before requesting approval")
			}
			if len(cur.Deployment.Candidates) == 0 && pinnedSHA != "" {
				cur.Deployment.CandidateSHA = pinnedSHA
			}
			cur.Deployment.DeployDecisionID = decisionID
			return nil
		}); err != nil {
			return err
		}
	}
	evLines := []string{fmt.Sprintf("target_release: %s", releaseID)}
	if pinnedBinding != "" {
		label := "candidate_sha"
		if strings.HasPrefix(pinnedBinding, "cand:") {
			label = "candidate_binding"
		}
		evLines = append(evLines, label+": "+pinnedBinding)
	}
	var targets []caseflow.ApprovalCandidate
	for _, c := range effectiveRel.Deployment.Candidates {
		targets = append(targets, caseflow.ApprovalCandidate{Repo: c.Repo, CommitSHA: c.CommitSHA})
		line := fmt.Sprintf("candidate_target: %s@%s", c.Repo, c.CommitSHA)
		if c.ArtifactID != "" {
			line += " (artifact=" + c.ArtifactID + ")"
		}
		evLines = append(evLines, line)
	}
	dec := caseflow.DecisionItem{
		DecisionID:       decisionID,
		Zone:             zone.Secure,
		RefID:            releaseID,
		TargetSHA256:     pinnedBinding,
		CandidateTargets: targets,
		CaseID:           "",
		Kind:             caseflow.KindDeployApprove,
		RiskTier:         caseflow.DefaultRiskTier(caseflow.KindDeployApprove),
		BlockingCase:     false,
		Headline:         fmt.Sprintf("릴리즈 %s 운영(production) 배포 승인 요청", releaseID),
		BlockingImpact:   "승인 전까지 운영 배포 잠금 유지",
		TriedAndEvidence: evLines,
		Options: []caseflow.DecisionOption{
			{OptionID: "approve_deploy", Label: "(권장) 운영 배포 승인", ExpectedOutcome: "배포 잠금 해제 (고정 후보 SHA 1회 유효)", Risk: "운영 트래픽 반영"},
			{OptionID: "reject_deploy", Label: "배포 보류/거절", ExpectedOutcome: "배포 차단 유지", Risk: "출시 일정 연기"},
		},
		ApproveOptions: []string{"approve_deploy"},
		SystemActions:  []string{"defer"},
		Recommendation: "approve_deploy",
	}
	b, err := json.Marshal(dec)
	if err != nil {
		return err
	}
	request := ledger.Event{
		Type:  ledger.DecisionRequested,
		Zone:  zone.Secure,
		Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"},
		Data:  b,
	}
	if automaticBinding != "" || tag.name != "" {
		rel.PublishedTag = effectiveRel.PublishedTag
		// Commit the decision and its release reference at the same ledger sequence.
		// On conflict, recovery must evaluate the new plan and gates from scratch.
		rel.Deployment.DeployDecisionID = decisionID
		plan, err := json.Marshal(rel)
		if err != nil {
			return err
		}
		if err := s.appendGlobalIfSeq(ctx, zone.Secure, snap.seqByZone[zone.Secure],
			ledger.Event{Type: ledger.ReleasePlanned, Zone: zone.Secure, Actor: request.Actor, Data: plan}, request); err != nil {
			return err
		}
		_, _ = s.publishReleaseDeliverable(ctx, rel)
		return nil
	}
	_, err = s.store.AppendGlobal(ctx, zone.Secure, request)
	return err
}

// RequestMilestoneWaive queues a target-bound `milestone_waive` DecisionItem (`ref_id == releaseID:milestoneID`)
// on the secure global ledger (independent of any Case) required before a milestone can be marked `waived`.
func (s *Service) RequestMilestoneWaive(ctx context.Context, _ string, decisionID, releaseID, milestoneID, reason string) error {
	rels, err := s.ListReleases(ctx, zone.Secure)
	if err != nil {
		return err
	}
	rel, exists := rels[releaseID]
	if !exists {
		return fmt.Errorf("release %q does not exist", releaseID)
	}
	if !rel.State.CanUpdateMilestones() {
		return fmt.Errorf("%w: %s is %s", ErrReleaseFinalized, releaseID, rel.State)
	}
	msFound := false
	for _, ms := range rel.TestSchedule {
		if ms.MilestoneID == milestoneID {
			if err := s.checkPublicationWaiver(ctx, rel, ms); err != nil {
				return err
			}
			msFound = true
			break
		}
	}
	if !msFound {
		return fmt.Errorf("milestone %q does not exist in release %q", milestoneID, releaseID)
	}
	if !strings.HasPrefix(decisionID, "dec_") {
		decisionID = "dec_" + decisionID
	}
	targetRef := releaseID + ":" + milestoneID
	dec := caseflow.DecisionItem{
		DecisionID:       decisionID,
		Zone:             zone.Secure,
		RefID:            targetRef,
		CaseID:           "",
		Kind:             caseflow.KindMilestoneWaive,
		RiskTier:         caseflow.DefaultRiskTier(caseflow.KindMilestoneWaive),
		BlockingCase:     false,
		Headline:         fmt.Sprintf("릴리즈 %s 테스트 관문 %s 면제(waive) 승인 요청", releaseID, milestoneID),
		BlockingImpact:   "승인 전까지 waived 처리 및 배포 진행 불가",
		TriedAndEvidence: []string{fmt.Sprintf("target: %s, 사유: %s", targetRef, reason)},
		Options: []caseflow.DecisionOption{
			{OptionID: "approve_waive", Label: "해당 마일스톤 1회 면제 승인", ExpectedOutcome: "관문 예외 통과", Risk: "미검증 경로 잔존 위험"},
			{OptionID: "reject_waive", Label: "면제 거절 (정식 테스트 수행 강제)", ExpectedOutcome: "차단 유지", Risk: "일정 지연"},
		},
		ApproveOptions: []string{"approve_waive"},
		SystemActions:  []string{"defer"},
		Recommendation: "reject_waive",
	}
	b, err := json.Marshal(dec)
	if err != nil {
		return err
	}
	_, err = s.store.AppendGlobal(ctx, zone.Secure, ledger.Event{
		Type:  ledger.DecisionRequested,
		Zone:  zone.Secure,
		Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"},
		Data:  b,
	})
	return err
}

func remainingVerificationTodos(steps []CaseStep) int {
	n := 0
	for _, step := range steps {
		if !step.Status.IsTerminal() {
			n++
		}
		n += remainingVerificationTodos(step.Todos)
	}
	return n
}

// Snapshot residual work independently of the outcome. The verification
// report, task plan and milestone checklist have separate lifecycles.
func (s *Service) verificationCompletion(rel delivery.Release, m delivery.TestMilestone, bound bool, actor string, meta *MilestoneMetaPatch) delivery.MilestoneCompletion {
	result := delivery.MilestoneCompletion{CompletionKind: "manual", CompletionActor: actor}
	if m.Status == delivery.MilestoneWaived {
		result.CompletionKind = "waived"
	} else if bound {
		result.CompletionKind = "agent"
	}
	if meta != nil {
		result.CompletionReason = strings.TrimSpace(meta.AddComment)
	}
	checks := 0
	for _, item := range m.Checklist {
		if !item.Checked {
			checks++
		}
	}
	result.RemainingChecks = &checks
	if m.VerificationCaseID != "" {
		remaining := remainingVerificationTodos(s.ListCaseSteps(m.VerificationCaseID, rel.Zone, rel.Zone))
		result.RemainingTodos = &remaining
	}
	return result
}
