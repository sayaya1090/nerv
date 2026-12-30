package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// DeployRelease verifies state eligibility and full CheckReadiness (including target-bound, unconsumed
// deploy_approve decision for production) and atomically emits release.deployed via CAS (`AppendGlobalIfSeq`),
// while allowing idempotent Hub deliverable repair if a previous Hub write failed after ledger commit.
func (s *Service) DeployRelease(ctx context.Context, releaseID, candidateSHA string) (delivery.Release, error) {
	return s.deployReleaseByActor(ctx, releaseID, candidateSHA, "", "", ledger.Actor{Kind: "manager", ID: "local"})
}

// DeployReleaseStage deploys a specific stage (or the next eligible upstream-ready stage)
// of a multi-stage Release, enforcing upstream_targets completion order before downstream promotion.
func (s *Service) DeployReleaseStage(ctx context.Context, releaseID, candidateSHA, stageID string) (delivery.Release, error) {
	return s.DeployReleaseStageByActor(ctx, releaseID, candidateSHA, stageID, ledger.Actor{Kind: "manager", ID: "local"})
}

// DeployReleaseStageByActor deploys a specific stage while recording the authenticated actor
// in both the ledger event and the immutable DeploymentReceipt.
func (s *Service) DeployReleaseStageByActor(ctx context.Context, releaseID, candidateSHA, stageID string, actor ledger.Actor) (delivery.Release, error) {
	rel, err := s.deployReleaseByActor(ctx, releaseID, candidateSHA, "", strings.TrimSpace(stageID), actor)
	if err == nil && rel.State.CanDeploy() && (rel.ProjectID != "" || len(rel.TargetIDs) > 0) {
		// Trigger dispatch tests for any downstream stages newly unblocked by this stage's completion.
		_ = s.StartReleaseTests(ctx, rel.ReleaseID, false)
	}
	return rel, err
}

// AutoPromoteNonProdStages automatically deploys any non-production (dev/staging) stages
// whose upstream stages are released and whose stage-scoped verification gates have all passed.
// Production stages are never auto-promoted and always require explicit operator deployment.
func (s *Service) AutoPromoteNonProdStages(ctx context.Context, releaseID string, ciReport *delivery.ReleaseCIReport) (delivery.Release, []string, error) {
	// Serialize the decision lookup and append across web, MCP and recovery.
	// Re-read after waiting because a later event can complete another gate.
	lock, _ := s.promotionLocks.LoadOrStore(releaseID, make(chan struct{}, 1))
	sem := lock.(chan struct{})
	select {
	case sem <- struct{}{}:
		defer func() { <-sem }()
	case <-ctx.Done():
		return delivery.Release{}, nil, ctx.Err()
	}
	var promoted []string
	var lastRel delivery.Release
	for pass := 0; pass < 16; pass++ {
		rels, err := s.ListReleases(ctx, zone.Secure)
		if err != nil {
			return lastRel, promoted, err
		}
		rel, ok := rels[releaseID]
		if !ok || !rel.State.CanDeploy() || s.GetReleaseArchive(rel.ReleaseID, zone.Secure, rel.Zone).Archived {
			return rel, promoted, nil
		}
		lastRel = rel
		stages := rel.TargetIDs
		if len(stages) == 0 && strings.TrimSpace(rel.ProjectID) != "" {
			stages = []string{strings.TrimSpace(rel.ProjectID)}
		}
		if len(stages) == 0 {
			return rel, promoted, nil
		}
		if ciReport == nil && slices.ContainsFunc(rel.TestSchedule, func(m delivery.TestMilestone) bool { return m.Workflow != "" }) {
			ciReport, err = s.InspectCommitCI(ctx, rel, rel.Deployment.CandidateSHA, rel.Zone)
			if err != nil {
				return lastRel, promoted, fmt.Errorf("inspect CI: %w", err)
			}
		}
		if ciReport != nil {
			if ciReport.Error != "" {
				return lastRel, promoted, fmt.Errorf("inspect CI: %s", ciReport.Error)
			}
			if ciReport.CandidateSHA != "" && !strings.EqualFold(ciReport.CandidateSHA, rel.Deployment.CandidateSHA) {
				return lastRel, promoted, delivery.ErrDeployCandidateMismatch
			}
			rel.TestSchedule = slices.Clone(rel.TestSchedule)
			rel.ProjectCIMilestones(ciReport)
		}
		issues, err := s.ListIssues(ctx, zone.Secure)
		if err != nil {
			return lastRel, promoted, err
		}
		issues = s.EffectiveIssuesForReadiness(ctx, rel, issues)
		resolved, err := s.AllResolvedDecisions(ctx)
		if err != nil {
			return lastRel, promoted, err
		}
		prodReady := false
		var prRep *delivery.ReleasePRReport
		prChecked := false
		nextStage := ""
		evaluatedAt := time.Now()
		for _, stID := range stages {
			if rel.StageStates != nil && rel.StageStates[stID] == delivery.ReleaseReleased {
				continue
			}
			stageEnv := rel.Deployment.Environment
			var ups []string
			if proj, hasProj := s.GetProject(stID, rel.Zone); hasProj {
				if proj.DefaultEnvironment != "" {
					stageEnv = proj.DefaultEnvironment
				}
				ups = proj.UpstreamTargets
			} else if len(stages) > 1 {
				// A missing target must not inherit the staging environment for production.
				continue
			}
			production := stageEnv == delivery.EnvProduction
			if len(ups) == 0 && rel.StageUpstreams != nil {
				ups = rel.StageUpstreams[stID]
			}
			upBlocked := false
			for _, up := range ups {
				if slices.Contains(stages, up) && (rel.StageStates == nil || rel.StageStates[up] != delivery.ReleaseReleased) {
					upBlocked = true
					break
				}
			}
			if upBlocked {
				continue
			}
			rep := rel.CheckStagePrerequisites(stID, stageEnv, issues, resolved, evaluatedAt)
			if !rep.Ready {
				continue
			}
			if !prChecked {
				prRep = s.InspectReleasePRs(ctx, rel)
				prChecked = true
			}
			if prRep != nil {
				delivery.ApplyPRReadinessBlockers(&rep, prRep)
			}
			if !rep.Ready {
				log.Printf("release %s stage %s promotion deferred: %v", releaseID, stID, rep.Blockers)
				continue
			}
			if production {
				prodReady = true
				continue
			}
			nextStage = stID
			break
		}
		if nextStage == "" {
			if prodReady && rel.Zone == zone.Secure && rel.Deployment.CandidateBindingHash() != "" {
				updated, requested, err := s.autoRequestProductionDeployApproval(ctx, lastRel, resolved)
				if err != nil {
					return lastRel, promoted, fmt.Errorf("request production approval: %w", err)
				}
				if requested {
					log.Printf("release %s approval requested for %s", releaseID, rel.Deployment.CandidateBindingHash())
					lastRel = updated
					s.notifyRuntimeChange(lastRel.Zone)
				}
			}
			_, _ = s.AutoRequestReleaseFailureTriage(ctx, lastRel.ReleaseID, ciReport)
			return lastRel, promoted, nil
		}
		updated, err := s.DeployReleaseStage(ctx, releaseID, rel.Deployment.CandidateSHA, nextStage)
		if err != nil {
			return lastRel, promoted, err
		}
		lastRel = updated
		s.notifyRuntimeChange(updated.Zone)
		promoted = append(promoted, nextStage)
		ciReport = nil
	}
	return lastRel, promoted, fmt.Errorf("promotion pass limit reached for %s", releaseID)
}

// autoRequestProductionDeployApproval runs only after the production prerequisites pass.
func (s *Service) autoRequestProductionDeployApproval(ctx context.Context, rel delivery.Release, resolved map[string]delivery.VerifiedDecision) (delivery.Release, bool, error) {
	candBinding := rel.Deployment.CandidateBindingHash()
	// Idempotency & rejection guard: never re-issue for the same (release_id, candidate_binding),
	// whether pending, approved, or previously rejected. A new candidate_sha gets a fresh card.
	globalDecs, err := s.GlobalDecisions(ctx)
	if err != nil {
		return rel, false, err
	}
	for _, d := range globalDecs {
		if d.Kind == caseflow.KindDeployApprove && d.RefID == rel.ReleaseID && strings.TrimSpace(d.TargetSHA256) == candBinding {
			return rel, false, nil
		}
	}
	if legacyCaseID := strings.TrimSpace(rel.Deployment.DeployCaseID); legacyCaseID != "" {
		if c, cErr := s.LoadCase(ctx, legacyCaseID); cErr == nil && c != nil {
			for _, d := range c.Decisions {
				if d.Kind == caseflow.KindDeployApprove && d.RefID == rel.ReleaseID && strings.TrimSpace(d.TargetSHA256) == candBinding {
					return rel, false, nil
				}
			}
		}
	}
	for _, vd := range resolved {
		if vd.Kind == "deploy_approve" && vd.RefID == rel.ReleaseID && strings.TrimSpace(vd.TargetSHA) == candBinding {
			return rel, false, nil
		}
	}

	decID := "dec_deploy_" + rel.ReleaseID
	_, usedInGlobal := globalDecs[decID]
	_, usedInResolved := resolved[decID]
	if usedInGlobal || usedInResolved {
		decID = fmt.Sprintf("dec_deploy_%s_%s", rel.ReleaseID, strings.TrimPrefix(candBinding, "cand:"))
	}

	if err := s.requestDeployApproval(ctx, decID, rel.ReleaseID, rel.Deployment.CandidateSHA, candBinding); err != nil {
		return rel, false, err
	}
	if rels, lErr := s.ListReleases(ctx, zone.Secure); lErr == nil {
		if updated, ok := rels[rel.ReleaseID]; ok {
			return updated, true, nil
		}
	}
	return rel, true, nil
}

func (s *Service) deployRelease(ctx context.Context, releaseID, candidateSHA, observeID, stageID string) (delivery.Release, error) {
	return s.deployReleaseByActor(ctx, releaseID, candidateSHA, observeID, stageID, ledger.Actor{Kind: "manager", ID: "local"})
}

func (s *Service) deployReleaseByActor(ctx context.Context, releaseID, candidateSHA, observeID, stageID string, actor ledger.Actor) (delivery.Release, error) {
	if strings.TrimSpace(actor.Kind) == "" {
		actor.Kind = "manager"
	}
	if strings.TrimSpace(actor.ID) == "" {
		actor.ID = "local"
	}
	s.releaseMu.Lock()
	defer s.releaseMu.Unlock()

	for casAttempt := 0; casAttempt < 3; casAttempt++ {
		snap, err := s.loadConsistentDeliverySnapshot(ctx)
		if err != nil {
			return delivery.Release{}, err
		}
		rel, ok := snap.releases[releaseID]
		if ok && !s.permits(rel.Zone, rel.WorkspaceID, port.ReleaseExecution, port.StageExecution, port.RepositoryAccess) {
			return delivery.Release{}, ErrCapabilityDenied
		}
		if !ok {
			return delivery.Release{}, fmt.Errorf("release %q not found", releaseID)
		}
		if observeID != "" && (rel.State != delivery.ReleaseDeploying || rel.Deployment.Rollout == nil || rel.Deployment.Rollout.ID != observeID) {
			return delivery.Release{}, nil
		}
		if err := s.checkZoneAllowedByTier(rel.Zone); err != nil {
			return delivery.Release{}, err
		}
		observing := rel.State == delivery.ReleaseDeploying
		if observing && observeID == "" {
			return rel, fmt.Errorf("%w: deployment is already in progress", ErrInvalidReleaseState)
		}
		if observing && stageID == "" && len(rel.TargetIDs) > 1 {
			return rel, errors.New("cannot identify stage of legacy rollout")
		}
		if (observing || rel.Deployment.Mode == delivery.DeployModeSync) && candidateSHA != "" && candidateSHA != rel.Deployment.CandidateSHA {
			return rel, delivery.ErrDeployCandidateMismatch
		}
		if observing && rel.Deployment.Rollout != nil {
			if strings.TrimSpace(rel.Deployment.CandidateSHA) != "" &&
				strings.TrimSpace(rel.Deployment.Rollout.Revision) != "" &&
				!strings.EqualFold(strings.TrimSpace(rel.Deployment.Rollout.Revision), strings.TrimSpace(rel.Deployment.CandidateSHA)) {
				return rel, fmt.Errorf("%w: rollout revision %s != current candidate %s",
					delivery.ErrStaleRollout, rel.Deployment.Rollout.Revision, rel.Deployment.CandidateSHA)
			}
		}
		if !observing && rel.State == delivery.ReleaseDeployFailed &&
			strings.TrimSpace(candidateSHA) != "" &&
			strings.TrimSpace(rel.Deployment.CandidateSHA) != "" &&
			!strings.EqualFold(strings.TrimSpace(candidateSHA), strings.TrimSpace(rel.Deployment.CandidateSHA)) {
			return rel, fmt.Errorf("%w: retry candidate %s != planned candidate %s",
				delivery.ErrStaleRollout, strings.TrimSpace(candidateSHA), rel.Deployment.CandidateSHA)
		}
		if !observing && !rel.State.CanDeploy() {
			if casAttempt == 0 && rel.State == delivery.ReleaseReleased && !s.hasMatchingReleaseDeliverable(ctx, rel) {
				if _, pubErr := s.publishReleaseDeliverable(ctx, rel); pubErr != nil {
					return delivery.Release{}, pubErr
				}
				return rel, nil
			}
			return delivery.Release{}, fmt.Errorf("%w: %s is %s", ErrReleaseFinalized, releaseID, rel.State)
		}
		expectedSeq := snap.seqByZone[rel.Zone]
		issues := snap.issuesForZone(rel.Zone)
		reqSHA := strings.TrimSpace(candidateSHA)
		if reqSHA != "" {
			if len(rel.Deployment.Candidates) > 0 && reqSHA != rel.Deployment.CandidateSHA && reqSHA != rel.Deployment.CandidateBindingHash() {
				return rel, fmt.Errorf("%w: %w (expected=%s, requested=%s)",
					delivery.ErrReleaseNotReady, delivery.ErrDeployCandidateMismatch, rel.Deployment.CandidateBindingHash(), reqSHA)
			}
			if reqSHA != rel.Deployment.CandidateSHA &&
				(rel.EffectiveReleaseBranch() != "" && rel.Deployment.CandidateSHA != "" && len(rel.Deployment.Candidates) == 0 ||
					slices.ContainsFunc(rel.TestSchedule, func(m delivery.TestMilestone) bool { return m.Workflow != "" })) {
				return rel, fmt.Errorf("%w: %w", delivery.ErrReleaseNotReady, delivery.ErrDeployCandidateMismatch)
			}
			if rel.Deployment.Environment == delivery.EnvProduction {
				approvedSHA := ""
				if vd, hasVD := snap.resolved[rel.Deployment.DeployDecisionID]; hasVD {
					approvedSHA = strings.TrimSpace(vd.TargetSHA)
				}
				if approvedSHA != "" && reqSHA != approvedSHA && !(len(rel.Deployment.Candidates) > 0 && rel.Deployment.CandidateBindingHash() == approvedSHA && reqSHA == rel.Deployment.CandidateSHA) {
					return rel, fmt.Errorf("%w: %w (approved=%s, requested=%s)",
						delivery.ErrReleaseNotReady, delivery.ErrDeployCandidateMismatch, approvedSHA, reqSHA)
				}
			}
			if len(rel.Deployment.Candidates) == 0 {
				rel.Deployment.CandidateSHA = reqSHA
			}
		}
		// Resolve target stage and enforce upstream stage completion order before readiness checks.
		stages := rel.TargetIDs
		if len(stages) == 0 && strings.TrimSpace(rel.ProjectID) != "" {
			stages = []string{strings.TrimSpace(rel.ProjectID)}
		}
		targetStage := strings.TrimSpace(stageID)
		if len(stages) > 1 || targetStage != "" {
			if targetStage != "" {
				if !slices.Contains(stages, targetStage) {
					return delivery.Release{}, fmt.Errorf("%w: stage %q is not included in release %s", ErrInvalidReleaseState, targetStage, releaseID)
				}
				if rel.StageStates != nil && rel.StageStates[targetStage] == delivery.ReleaseReleased {
					return delivery.Release{}, fmt.Errorf("%w: stage %q is already released for %s", ErrInvalidReleaseState, targetStage, releaseID)
				}
			} else {
				for _, cand := range stages {
					if rel.StageStates != nil && rel.StageStates[cand] == delivery.ReleaseReleased {
						continue
					}
					readyStage := true
					if proj, ok := s.GetProject(cand, rel.Zone); ok {
						for _, up := range proj.UpstreamTargets {
							if slices.Contains(stages, up) && (rel.StageStates == nil || rel.StageStates[up] != delivery.ReleaseReleased) {
								readyStage = false
								break
							}
						}
					}
					if readyStage {
						targetStage = cand
						break
					}
				}
				if targetStage == "" {
					return delivery.Release{}, fmt.Errorf("%w: no eligible stage ready to deploy for %s", ErrInvalidReleaseState, releaseID)
				}
			}
			if proj, ok := s.GetProject(targetStage, rel.Zone); ok {
				for _, up := range proj.UpstreamTargets {
					if slices.Contains(stages, up) && (rel.StageStates == nil || rel.StageStates[up] != delivery.ReleaseReleased) {
						return delivery.Release{}, fmt.Errorf("%w: 선행 스테이지(%s)가 먼저 배포 완료되어야 %s 스테이지를 진행할 수 있습니다", ErrInvalidReleaseState, up, targetStage)
					}
				}
			}
		}

		if up, blocked := rel.BlockingUpstream(targetStage); blocked && !observing {
			return rel, fmt.Errorf("%w: 선행 스테이지 %s의 동일 후보 배포 필요", delivery.ErrReleaseNotReady, up)
		}

		targetMode := rel.Deployment.Mode
		effectiveEnv := rel.Deployment.Environment
		if targetStage != "" {
			if proj, ok := s.GetProject(targetStage, rel.Zone); ok {
				targetMode = proj.DeploymentMode
				if proj.DefaultEnvironment != "" {
					effectiveEnv = proj.DefaultEnvironment
				}
			}
		}
		if !observing {
			if rel.PostDeploy != nil &&
				(rel.PostDeploy.Status == delivery.PostDeployDrifted || rel.PostDeploy.Status == delivery.PostDeployDegraded) &&
				(rel.PostDeploy.StageID == "" || rel.PostDeploy.StageID != targetStage) {
				return rel, fmt.Errorf("%w: %s", delivery.ErrPostDeployUnhealthy, rel.PostDeploy.AlertSummary)
			}
			if effectiveEnv == delivery.EnvProduction {
				if decID := strings.TrimSpace(rel.Deployment.DeployDecisionID); decID != "" {
					if vd, hasVD := snap.resolved[decID]; hasVD {
						if vd.ConsumedByEntity != "" {
							return rel, fmt.Errorf("%w: %w (decision=%s, consumed_by=%s)",
								delivery.ErrReleaseNotReady, delivery.ErrDeployDecisionReused, decID, vd.ConsumedByEntity)
						}
						candBinding := rel.Deployment.CandidateBindingHash()
						if strings.TrimSpace(vd.TargetSHA) != "" && candBinding != "" &&
							!strings.EqualFold(strings.TrimSpace(vd.TargetSHA), candBinding) {
							return rel, fmt.Errorf("%w: %w (approved=%s, current=%s)",
								delivery.ErrReleaseNotReady, delivery.ErrDeployCandidateMismatch, vd.TargetSHA, candBinding)
						}
					}
				}
			}
			// Re-verify that passed milestones still match the current candidate snapshot.
			for _, m := range rel.TestSchedule {
				if targetStage != "" && m.StageID != "" && m.StageID != targetStage {
					continue
				}
				if m.Status == delivery.MilestonePassed {
					if ok, reason := rel.MilestoneVerificationMatchesCandidate(m); !ok {
						return rel, fmt.Errorf("%w: %s", delivery.ErrReleaseNotReady, reason)
					}
				}
			}
			requireCI := targetMode == delivery.DeployModeSync && len(rel.Deployment.RequiredWorkflows) > 0
			if requireCI || slices.ContainsFunc(rel.TestSchedule, func(m delivery.TestMilestone) bool { return m.Workflow != "" }) {
				report, err := s.InspectCommitCI(ctx, rel, rel.Deployment.CandidateSHA, rel.Zone)
				if err != nil {
					return rel, err
				}
				if requireCI {
					for _, workflow := range rel.Deployment.RequiredWorkflows {
						// Stage-owned workflows are checked by CheckStageReadiness using the stage's run.
						if targetStage != "" && slices.ContainsFunc(rel.TestSchedule, func(m delivery.TestMilestone) bool { return m.Workflow == workflow && m.StageID != "" }) {
							continue
						}
						if report == nil || report.Error != "" || !slices.ContainsFunc(report.Checks, func(check delivery.CIWorkflowCheck) bool {
							return check.Workflow == workflow && check.CommitSHA == rel.Deployment.CandidateSHA && check.Repo == report.Repo && check.RunID != "" && check.Status == delivery.CIStatusPassed
						}) {
							return rel, fmt.Errorf("%w: CI workflow %s has not passed for the deployment revision", delivery.ErrReleaseNotReady, workflow)
						}
					}
				}
				rel.ProjectCIMilestones(report)
			}
			effectiveIssues := s.EffectiveIssuesForReadiness(ctx, rel, issues)
			var rep delivery.ReadinessReport
			if targetStage != "" {
				stageEnv := rel.Deployment.Environment
				if proj, ok := s.GetProject(targetStage, rel.Zone); ok && proj.DefaultEnvironment != "" {
					stageEnv = proj.DefaultEnvironment
				}
				rep = rel.CheckStageReadiness(targetStage, stageEnv, effectiveIssues, snap.resolved, time.Now())
			} else {
				rep = rel.CheckReadiness(effectiveIssues, snap.resolved, time.Now())
			}
			prRep := s.InspectReleasePRs(ctx, rel)
			if prRep != nil {
				delivery.ApplyPRReadinessBlockers(&rep, prRep)
			}
			if !rep.Ready {
				return rel, fmt.Errorf("%w: %s", delivery.ErrReleaseNotReady, strings.Join(rep.Blockers, "; "))
			}
			if rel.EffectiveReleaseBranch() != "" && rel.Deployment.Connector != "" && s.connectorsSnapshot()[rel.Deployment.Connector] == nil {
				return rel, fmt.Errorf("%w: 배포 커넥터 미확인", delivery.ErrReleaseNotReady)
			}
			if err := s.checkReleaseCandidate(ctx, rel, prRep); err != nil {
				return rel, fmt.Errorf("%w: %w", delivery.ErrReleaseNotReady, err)
			}
			if gap, gErr := s.checkPredecessorInclusion(ctx, rel, targetStage, true); gErr != nil {
				return rel, fmt.Errorf("%w: %v", ErrPredecessorReleaseNotIncluded, gErr)
			} else if gap != nil {
				return rel, fmt.Errorf("%w: %s (%s) is missing %d commit(s) from released predecessor %s (%s); merge %s into %s first",
					ErrPredecessorReleaseNotIncluded,
					rel.ReleaseID, gap.TargetBranch, gap.MissingCommits,
					gap.PredecessorReleaseID, gap.PredecessorVersion,
					gap.PredecessorBranch, gap.TargetBranch)
			}
		}

		if !observing && targetMode != delivery.DeployModeSync && effectiveEnv == delivery.EnvProduction {
			if err := s.checkProductionTag(ctx, &rel); err != nil {
				return rel, fmt.Errorf("%w: %w", delivery.ErrReleaseNotReady, err)
			}
		}
		if !observing {
			if err := s.checkStageExecution(rel, targetStage); err != nil {
				return rel, fmt.Errorf("%w: %w", delivery.ErrReleaseNotReady, err)
			}
		}
		var completedRollout *delivery.Rollout
		if observing || targetMode == delivery.DeployModeSync {
			if !observing {
				return s.beginRollout(ctx, snap, rel, targetStage, rel.Deployment.CandidateSHA, delivery.ReleaseDeploying, actor, effectiveEnv == delivery.EnvProduction)
			}
			complete, checkErr := s.rolloutComplete(ctx, snap, &rel)
			if !complete || checkErr != nil {
				return rel, checkErr
			}
			op := rel.Deployment.Rollout
			completedRollout = op
			if op != nil && strings.TrimSpace(op.ActorID) != "" {
				actor = ledger.Actor{Kind: op.ActorKind, ID: op.ActorID}
				if strings.TrimSpace(actor.Kind) == "" {
					actor.Kind = "manager"
				}
			}
			rel.StageRollouts = append(rel.StageRollouts, delivery.StageRollout{StageID: op.StageID, Connector: op.GitOpsConnector, Application: op.GitOpsApp, CandidateSHA: op.Revision, RollbackSHA: rel.Deployment.RollbackSHA})
			rel.Deployment.Rollout = nil
		}

		nowRFC3339 := time.Now().UTC().Format(time.RFC3339)
		var verifiedMilestones []string
		for _, m := range rel.TestSchedule {
			if targetStage != "" && m.StageID != "" && m.StageID != targetStage {
				continue
			}
			if m.Status == delivery.MilestonePassed || m.Status == delivery.MilestoneWaived {
				verifiedMilestones = append(verifiedMilestones, m.MilestoneID)
			}
		}
		receiptDeployDecisionID := ""
		if effectiveEnv == delivery.EnvProduction {
			receiptDeployDecisionID = strings.TrimSpace(rel.Deployment.DeployDecisionID)
		}
		receipt := delivery.DeploymentReceipt{
			ReceiptID:          fmt.Sprintf("rcpt-%s-%d", rel.ReleaseID, len(rel.DeploymentReceipts)+1),
			StageID:            targetStage,
			Environment:        effectiveEnv,
			Version:            rel.Version,
			CandidateSHA:       strings.TrimSpace(rel.Deployment.CandidateSHA),
			ArtifactID:         strings.TrimSpace(rel.Deployment.ArtifactID),
			ArtifactURI:        strings.TrimSpace(rel.Deployment.ArtifactURI),
			ArtifactDigest:     strings.TrimSpace(rel.Deployment.ArtifactDigest),
			DeployDecisionID:   receiptDeployDecisionID,
			DeployCaseID:       strings.TrimSpace(rel.Deployment.DeployCaseID),
			VerifiedMilestones: verifiedMilestones,
			ActorKind:          actor.Kind,
			ActorID:            actor.ID,
			DeployedAt:         nowRFC3339,
		}
		if completedRollout != nil {
			receipt.RolloutID = completedRollout.ID
			receipt.GitOpsConnector = completedRollout.GitOpsConnector
			receipt.GitOpsApp = completedRollout.GitOpsApp
		}
		rel.DeploymentReceipts = append(rel.DeploymentReceipts, receipt)

		allStagesReleased := true
		if len(stages) > 0 {
			if rel.StageStates == nil {
				rel.StageStates = make(map[string]delivery.ReleaseState, len(stages))
			}
			if rel.StageDeployedSHA == nil {
				rel.StageDeployedSHA = make(map[string]string, len(stages))
			}
			if targetStage != "" {
				rel.StageStates[targetStage] = delivery.ReleaseReleased
				if strings.TrimSpace(rel.Deployment.CandidateSHA) != "" {
					rel.StageDeployedSHA[targetStage] = rel.Deployment.CandidateBindingHash()
				}
			} else {
				for _, st := range stages {
					rel.StageStates[st] = delivery.ReleaseReleased
					if strings.TrimSpace(rel.Deployment.CandidateSHA) != "" {
						rel.StageDeployedSHA[st] = rel.Deployment.CandidateBindingHash()
					}
				}
			}
			for _, st := range stages {
				if rel.StageStates[st] != delivery.ReleaseReleased {
					allStagesReleased = false
					break
				}
			}
		}
		if allStagesReleased {
			rel.State = delivery.ReleaseReleased
			if s.useBackMergeActions(rel) {
				rel.State = delivery.ReleaseBackMerging
				rel.BackMerge = newBackMerge(rel)
			} else {
				rel.BackMergeCaseID = backMergeCaseID(rel)
			}
			if strings.TrimSpace(rel.Deployment.DeployedAt) == "" {
				rel.Deployment.DeployedAt = time.Now().UTC().Format(time.RFC3339)
			}
		} else {
			rel.State = delivery.ReleaseReadyForDeploy
		}
		b, err := json.Marshal(rel)
		if err != nil {
			return delivery.Release{}, err
		}
		appErr := s.appendReleaseAndIssues(ctx, rel, expectedSeq, ledger.Event{
			Type:  ledger.ReleaseDeployed,
			Zone:  rel.Zone,
			Actor: actor,
			Data:  b,
		}, issues)
		if errors.Is(appErr, port.ErrLedgerSeqConflict) && casAttempt < 2 {
			continue
		}
		if appErr != nil {
			return delivery.Release{}, appErr
		}
		if allStagesReleased && rel.BackMerge == nil {
			if err := s.finishReleased(ctx, rel); err != nil {
				return delivery.Release{}, err
			}
		}
		return rel, nil
	}
	return delivery.Release{}, port.ErrLedgerSeqConflict
}

var (
	releaseIssueCloseRetryDelays = []time.Duration{400 * time.Millisecond, 1200 * time.Millisecond}
	releaseIssueClosePaceDelay   = 120 * time.Millisecond
)

func sleepWithContext(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func isPermanentExternalCloseError(err error) bool {
	if err == nil {
		return false
	}
	var blocked interface{ NoImmediateRetry() bool }
	if errors.As(err, &blocked) && blocked.NoImmediateRetry() {
		return true
	}
	if errors.Is(err, zone.ErrZoneWriteDownDenied) || errors.Is(err, ErrTierForbidsExternalConnect) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "expected closed/completed") || strings.Contains(msg, "http 422") || strings.Contains(msg, "http 404") || strings.Contains(msg, "http 401") || strings.Contains(msg, "invalid external target")
}

// closeExternalIssueOnRelease posts a release completion comment and closes the linked external tracker issue
// when a release finishes, respecting outbound connector policy, zone direction, declassification scanning,
// and transient rate-limit/network retries with backoff.
func (s *Service) closeExternalIssueOnRelease(ctx context.Context, rel delivery.Release, iss delivery.Issue) (string, bool) {
	targetRef := strings.TrimSpace(iss.ExternalRef)
	if targetRef == "" {
		return "대상 없음", false
	}
	conn, err := s.resolveConnectorForIssueClose(iss, "")
	if err != nil {
		return "커넥터 확인 실패", false
	}
	if err := s.checkOutboundConnectorPolicy(conn); err != nil {
		return "외부 전송 정책 제한", false
	}
	if !zone.CanFlowDirect(iss.Zone, conn.Zone()) {
		return "구역 제한", false
	}
	closer, canClose := conn.(externalIssueCloser)
	if !canClose || !closer.SupportsIssueClose(targetRef) {
		return "종료 미지원 또는 저장소 불일치", false
	}
	var lines []string
	ver := strings.TrimSpace(rel.Version)
	if ver == "" {
		ver = rel.ReleaseID
	}
	lines = append(lines, fmt.Sprintf("릴리즈 `%s` (%s)에 반영되어 배포가 완료되었습니다.", ver, rel.ReleaseID))
	if title := strings.TrimSpace(rel.Title); title != "" {
		lines = append(lines, fmt.Sprintf("- 릴리즈 내용: %s", title))
	}
	if cid := strings.TrimSpace(iss.ActiveCaseID); cid != "" {
		lines = append(lines, fmt.Sprintf("- 해결 케이스: `%s`", cid))
	}
	if len(iss.ExternalPRURLs) > 0 {
		prURLs := make([]string, 0, len(iss.ExternalPRURLs))
		for _, u := range iss.ExternalPRURLs {
			if trimmed := strings.TrimSpace(u); trimmed != "" {
				prURLs = append(prURLs, trimmed)
			}
		}
		slices.Sort(prURLs)
		if len(prURLs) > 0 {
			lines = append(lines, fmt.Sprintf("- 관련 PR: %s", strings.Join(prURLs, ", ")))
		}
	}
	if sha := shortSHA(rel.Deployment.CandidateSHA); sha != "" {
		lines = append(lines, fmt.Sprintf("- 배포 커밋: `%s`", sha))
	}
	commentBody := strings.Join(lines, "\n")
	if s.declass != nil {
		if scan := s.declass.Scan(commentBody); !scan.Passed {
			return "전송 내용 검사 실패", false
		}
	}
	pushReq := port.ExternalStatusPush{
		TargetRef:      targetRef,
		EntityKind:     "issue",
		EntityID:       iss.IssueID,
		SourceZone:     iss.Zone,
		State:          string(delivery.IssueReleased),
		Summary:        fmt.Sprintf("릴리즈 %s 반영 완료", ver),
		CommentBody:    commentBody,
		CloseIssue:     true,
		MergeCommitSHA: strings.TrimSpace(rel.Deployment.CandidateSHA),
	}
	maxAttempts := 1 + len(releaseIssueCloseRetryDelays)
	for attempt := 0; attempt < maxAttempts; attempt++ {
		err := conn.PushGovernanceStatus(ctx, pushReq)
		if err == nil {
			return commentBody, true
		}
		if isPermanentExternalCloseError(err) || attempt+1 >= maxAttempts {
			return closeFailureReason(err), false
		}
		if !sleepWithContext(ctx, releaseIssueCloseRetryDelays[attempt]) {
			return "요청 중단", false
		}
	}
	return "요청 중단", false
}

// Do not persist raw provider errors, URLs or response bodies.
func closeFailureReason(err error) string {
	for _, code := range []string{"HTTP 401", "HTTP 403", "HTTP 404", "HTTP 422", "HTTP 429", "HTTP 500", "HTTP 502", "HTTP 503", "HTTP 504", "closed/completed", "still open", "invalid external target", "rate limit"} {
		if strings.Contains(strings.ToLower(err.Error()), strings.ToLower(code)) {
			return "종료 실패 (" + code + ")"
		}
	}
	return "외부 요청 실패 또는 응답 미확인"
}

// ReconcilePendingReleaseCloses retries external issue closing for any `released` issues
// whose initial close during release deployment failed (leaving ClosedBySeat empty).
func (s *Service) ReconcilePendingReleaseCloses(ctx context.Context, z zone.Zone) int {
	return s.ReconcilePendingReleaseClosesForConnector(ctx, z, "")
}

// ReconcilePendingReleaseClosesForConnector retries external issue closing for `released`
// issues with empty ClosedBySeat, optionally scoped to a single connector name.
func (s *Service) ReconcilePendingReleaseClosesForConnector(ctx context.Context, z zone.Zone, connectorName string) int {
	return s.reconcileReleaseCloses(ctx, z, connectorName, "")
}

func (s *Service) reconcileReleaseCloses(ctx context.Context, z zone.Zone, connectorName, releaseID string) int {
	if s.DeploymentTier() == "airgapped" {
		return 0
	}
	s.releaseCloseMu.Lock()
	defer s.releaseCloseMu.Unlock()
	issues, err := s.ListIssues(ctx, z)
	if err != nil {
		log.Printf("release close: list issues: %v", err)
		return 0
	}
	ids := make([]string, 0)
	for id, i := range issues {
		if i.Zone != z || i.Status != delivery.IssueReleased || i.ClosedBySeat != "" || i.ExternalRef == "" {
			continue
		}
		if releaseID != "" && i.TargetReleaseID != releaseID {
			continue
		}
		if connectorName != "" {
			conn, err := s.resolveConnectorForIssueClose(i, "")
			if err != nil || conn.Name() != connectorName {
				continue
			}
		}
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return 0
	}
	rels, err := s.ListReleases(ctx, z)
	if err != nil {
		log.Printf("release close: list releases: %v", err)
		return 0
	}
	slices.Sort(ids)
	closed := 0
	for idx, id := range ids {
		if ctx.Err() != nil || idx > 0 && !sleepWithContext(ctx, releaseIssueClosePaceDelay) {
			break
		}
		i := issues[id]
		r := rels[i.TargetReleaseID]
		if i.TargetReleaseID == "" {
			// Legacy records require a unique matching completed release.
			for _, candidate := range rels {
				if releaseCloseReady(candidate) && releaseContainsIssue(candidate, i) {
					if r.ReleaseID != "" {
						r = delivery.Release{}
						break
					}
					r = candidate
				}
			}
		}
		if idx > 0 {
			// A slow earlier close may have spanned a rollback or reassignment.
			current, e := s.ListReleases(ctx, z)
			if e != nil {
				break
			}
			r = current[r.ReleaseID]
			latest, e := s.ListIssues(ctx, z)
			if e != nil {
				break
			}
			now := latest[id]
			if now.Status != delivery.IssueReleased || now.ClosedBySeat != "" || now.ExternalRef != i.ExternalRef || now.SourceConnector != i.SourceConnector {
				continue
			}
			i = now
		}
		if !releaseCloseReady(r) || !releaseContainsIssue(r, i) || !s.releaseCaseMergeDone(ctx, r) {
			continue
		}
		note, ok := s.closeExternalIssueOnRelease(ctx, r, i)
		// Do not overwrite concurrent edits with a pre-network snapshot.
		latest, err := s.ListIssues(ctx, z)
		if err != nil {
			log.Printf("release close %s: reload failed: %v", id, err)
			break
		}
		now := latest[id]
		if now.Status != delivery.IssueReleased || now.ClosedBySeat != "" || now.ExternalRef != i.ExternalRef || now.SourceConnector != i.SourceConnector || !releaseContainsIssue(r, now) {
			continue
		}
		if ok {
			now.ResolutionKind = "released"
			now.ResolutionNote = note
			if strings.HasPrefix(i.ExternalRef, "github:") {
				now.ResolutionNote += "\n- GitHub: closed (completed)"
			}
			now.ClosedBySeat = "nerv-release"
		} else {
			now.ResolutionKind = "release_close_pending"
			now.ResolutionNote = "외부 이슈 종료 확인 대기 · " + note + " · 커넥터 동기화 시 재시도"
			log.Printf("release close pending release=%s issue=%s target=%s reason=%s", r.ReleaseID, id, i.ExternalRef, note)
		}
		if err := s.UpdateIssue(ctx, now); err != nil {
			log.Printf("release close %s: save failed: %v", id, err)
			continue
		}
		if ok {
			closed++
		}
	}
	return closed
}

// VerifyReleasePostDeploy compares live GitOps sync/health and Prometheus canary telemetry
// against the deployed release candidate (or stage-deployed SHA), persists the structured
// PostDeployVerification verdict to the ledger, and refreshes the release deliverable.
func (s *Service) VerifyReleasePostDeploy(ctx context.Context, releaseID, stageID string, gitops *delivery.ReleaseGitOpsReport, canary *delivery.ReleaseCanaryReport) (delivery.Release, *delivery.PostDeployVerification, error) {
	cleanID := strings.TrimSpace(releaseID)
	if cleanID == "" {
		return delivery.Release{}, nil, errors.New("release_id is required")
	}
	s.releaseMu.Lock()
	defer s.releaseMu.Unlock()

	for casAttempt := 0; casAttempt < 3; casAttempt++ {
		snap, err := s.loadConsistentDeliverySnapshot(ctx)
		if err != nil {
			return delivery.Release{}, nil, err
		}
		rel, ok := snap.releases[cleanID]
		if !ok {
			return delivery.Release{}, nil, fmt.Errorf("release %q not found", cleanID)
		}
		if err := s.checkZoneAllowedByTier(rel.Zone); err != nil {
			return delivery.Release{}, nil, err
		}
		goRep := gitops
		if goRep == nil {
			goRep, _ = s.InspectAppGitOps(ctx, rel, rel.Zone)
		}
		canRep := canary
		if canRep == nil {
			canRep, _ = s.InspectPlanCanary(ctx, rel, rel.Zone)
		}
		ver := delivery.EvaluatePostDeployVerification(rel, stageID, goRep, canRep, time.Now())
		if ver == nil {
			return rel, nil, nil
		}
		rel.PostDeploy = ver
		b, err := json.Marshal(rel)
		if err != nil {
			return delivery.Release{}, nil, err
		}
		expectedSeq := snap.seqByZone[rel.Zone]
		appErr := s.appendGlobalIfSeq(ctx, rel.Zone, expectedSeq, ledger.Event{
			Type:  ledger.ReleaseTestUpdated,
			Zone:  rel.Zone,
			Actor: ledger.Actor{Kind: "coordinator", ID: "post_deploy_verify"},
			Data:  b,
		})
		if errors.Is(appErr, port.ErrLedgerSeqConflict) && casAttempt < 2 {
			continue
		}
		if appErr != nil {
			return delivery.Release{}, nil, appErr
		}
		_, _ = s.publishReleaseDeliverable(ctx, rel)
		return rel, ver, nil
	}
	return delivery.Release{}, nil, port.ErrLedgerSeqConflict
}

// RollbackRelease transitions an active `released` Release to `rolled_back` via atomic CAS (`AppendGlobalIfSeq`),
// recording the rollback reason, timestamp, and authenticated actor in the global ledger.
func (s *Service) RollbackRelease(ctx context.Context, releaseID, reason string) (delivery.Release, error) {
	return s.RollbackReleaseByActor(ctx, releaseID, reason, ledger.Actor{Kind: "manager", ID: "cli"})
}

// RollbackReleaseByActor transitions an active `released` Release to `rolled_back` with explicit actor & reason audit fields.
func (s *Service) RollbackReleaseByActor(ctx context.Context, releaseID, reason string, actor ledger.Actor) (delivery.Release, error) {
	return s.rollbackRelease(ctx, releaseID, reason, actor, "")
}

func (s *Service) rollbackRelease(ctx context.Context, releaseID, reason string, actor ledger.Actor, observeID string) (delivery.Release, error) {
	s.releaseMu.Lock()
	defer s.releaseMu.Unlock()

	cleanReason := strings.TrimSpace(reason)
	if cleanReason == "" {
		cleanReason = "operator emergency rollback"
	}
	if strings.TrimSpace(actor.Kind) == "" {
		actor.Kind = "manager"
	}
	if strings.TrimSpace(actor.ID) == "" {
		actor.ID = "local"
	}

	for casAttempt := 0; casAttempt < 3; casAttempt++ {
		snap, err := s.loadConsistentDeliverySnapshot(ctx)
		if err != nil {
			return delivery.Release{}, err
		}
		rel, ok := snap.releases[releaseID]
		if ok && !s.permits(rel.Zone, rel.WorkspaceID, port.ReleaseExecution, port.StageExecution, port.RepositoryAccess) {
			return delivery.Release{}, ErrCapabilityDenied
		}
		if !ok {
			return delivery.Release{}, fmt.Errorf("release %q not found", releaseID)
		}
		if observeID != "" && (rel.State != delivery.ReleaseRollingBack || rel.Deployment.Rollout == nil || rel.Deployment.Rollout.ID != observeID) {
			return delivery.Release{}, nil
		}
		if err := s.checkZoneAllowedByTier(rel.Zone); err != nil {
			return delivery.Release{}, err
		}
		if rel.State == delivery.ReleaseRollingBack && observeID == "" {
			return rel, fmt.Errorf("%w: rollback is already in progress", ErrInvalidReleaseState)
		}
		if !rel.State.CanRollback() && rel.State != delivery.ReleaseRollingBack {
			if casAttempt == 0 && rel.State == delivery.ReleaseRolledBack && !s.hasMatchingReleaseDeliverable(ctx, rel) {
				if _, pubErr := s.publishReleaseDeliverable(ctx, rel); pubErr != nil {
					return delivery.Release{}, pubErr
				}
				return rel, nil
			}
			return delivery.Release{}, fmt.Errorf("%w: cannot rollback release %s in state %s (must be released)", ErrInvalidReleaseState, releaseID, rel.State)
		}
		expectedSeq := snap.seqByZone[rel.Zone]
		if rel.State == delivery.ReleaseRollingBack {
			complete, err := s.rolloutComplete(ctx, snap, &rel)
			if !complete || err != nil {
				return rel, err
			}
			op := rel.Deployment.Rollout
			cleanReason = rel.Deployment.RollbackReason
			actor = ledger.Actor{Kind: op.ActorKind, ID: op.ActorID}
			if n := len(rel.StageRollouts); n > 0 {
				if op.StageID != "" && rel.StageStates != nil {
					rel.StageStates[op.StageID] = delivery.ReleaseRolledBack
				}
				if op.StageID != "" && rel.StageDeployedSHA != nil {
					delete(rel.StageDeployedSHA, op.StageID)
				}
				rel.StageRollouts = rel.StageRollouts[:n-1]
			}
		}
		if n := len(rel.StageRollouts); n > 0 {
			target := rel.StageRollouts[n-1]
			rel.Deployment.RollbackReason = cleanReason
			return s.beginRollout(ctx, snap, rel, target.StageID, target.RollbackSHA, delivery.ReleaseRollingBack, actor, false)
		}
		if rel.State != delivery.ReleaseRollingBack {
			if len(rel.TargetIDs) > 1 {
				for _, stage := range rel.TargetIDs {
					target, ok := s.GetProject(stage, rel.Zone)
					if !ok || target.DeploymentMode == delivery.DeployModeSync || rel.Deployment.Mode == delivery.DeployModeSync {
						return rel, errors.New("cannot identify deployed apps for legacy multi-stage rollback")
					}
				}
			}
			if rel.Deployment.Mode == delivery.DeployModeSync {
				revision, err := s.rollbackRevision(ctx, rel)
				if err != nil {
					return rel, err
				}
				rel.Deployment.RollbackReason = cleanReason
				return s.beginRollout(ctx, snap, rel, "", revision, delivery.ReleaseRollingBack, actor, false)
			}
		}
		rel.Deployment.Rollout = nil
		rel.State = delivery.ReleaseRolledBack
		finalReason := cleanReason
		if rel.PostDeploy != nil &&
			(rel.PostDeploy.Status == delivery.PostDeployDrifted || rel.PostDeploy.Status == delivery.PostDeployDegraded) &&
			!strings.Contains(finalReason, "[post-deploy ") {
			target := strings.TrimSpace(rel.PostDeploy.RollbackTarget)
			if target == "" {
				target = strings.TrimSpace(rel.Deployment.RollbackSHA)
			}
			if target == "" {
				target = strings.TrimSpace(rel.Deployment.RollbackRef)
			}
			finalReason = fmt.Sprintf("%s [post-deploy %s: %s | rollback_target=%s]",
				finalReason, rel.PostDeploy.Status, rel.PostDeploy.AlertSummary, target)
		}
		rel.Deployment.RollbackReason = finalReason
		rel.Deployment.RolledBackAt = time.Now().UTC().Format(time.RFC3339)
		b, err := json.Marshal(rel)
		if err != nil {
			return delivery.Release{}, err
		}
		appErr := s.appendGlobalIfSeq(ctx, rel.Zone, expectedSeq, ledger.Event{
			Type:  ledger.ReleaseRolledBack,
			Zone:  rel.Zone,
			Actor: actor,
			Data:  b,
		})
		if errors.Is(appErr, port.ErrLedgerSeqConflict) && casAttempt < 2 {
			continue
		}
		if appErr != nil {
			return delivery.Release{}, appErr
		}
		for _, cid := range rel.IncludedCases {
			_, _ = s.SetCaseArchived(ctx, cid, false)
		}
		if _, err := s.publishReleaseDeliverable(ctx, rel); err != nil {
			return delivery.Release{}, err
		}
		return rel, nil
	}
	return delivery.Release{}, port.ErrLedgerSeqConflict
}

// ExportReleaseDeliverable writes the human-readable Markdown deliverable using strictly rel.Zone-visible
// issues (never mixing secure issue titles into an open release!) with 0600 file permissions.
func (s *Service) ExportReleaseDeliverable(ctx context.Context, releaseID, outPath string) (delivery.ReadinessReport, error) {
	rels, err := s.ListReleases(ctx, zone.Secure)
	if err != nil {
		return delivery.ReadinessReport{}, err
	}
	rel, ok := rels[releaseID]
	if !ok {
		return delivery.ReadinessReport{}, fmt.Errorf("release %q not found", releaseID)
	}
	issues, err := s.ListIssues(ctx, rel.Zone)
	if err != nil {
		return delivery.ReadinessReport{}, err
	}
	resolved, err := s.AllResolvedDecisions(ctx)
	if err != nil {
		return delivery.ReadinessReport{}, err
	}
	effectiveIssues := s.EffectiveIssuesForReadiness(ctx, rel, issues)
	evaluatedAt := time.Now()
	md := delivery.RenderReleaseMarkdown(rel, effectiveIssues, resolved, evaluatedAt)
	if err := os.MkdirAll(filepath.Dir(outPath), 0o700); err != nil {
		return delivery.ReadinessReport{}, err
	}
	if err := os.WriteFile(outPath, []byte(md), 0o600); err != nil {
		return delivery.ReadinessReport{}, err
	}
	return rel.CheckReadiness(effectiveIssues, resolved, evaluatedAt), nil
}

// Commit the retry record with the terminal release event. A crash before
// finishReleased must leave enough information for connector sync to resume.
func (s *Service) appendReleaseAndIssues(ctx context.Context, r delivery.Release, seq int64, event ledger.Event, issues map[string]delivery.Issue) error {
	events := []ledger.Event{event}
	if releaseCloseReady(r) {
		ids := make([]string, 0)
		for id, iss := range issues {
			if !releaseContainsIssue(r, iss) {
				continue
			}
			if iss.ActiveCaseID != "" && !s.isCaseClosedOrVerified(ctx, iss.ActiveCaseID) {
				continue
			}
			switch iss.Status {
			case delivery.IssueVerified, delivery.IssueScheduled:
			case delivery.IssueInCase, delivery.IssueOpen, delivery.IssueTriaged:
				if iss.ActiveCaseID == "" || !slices.Contains(r.IncludedCases, iss.ActiveCaseID) {
					continue
				}
			default:
				continue
			}
			ids = append(ids, id)
		}
		slices.Sort(ids)
		for _, id := range ids {
			iss := issues[id]
			iss.Status = delivery.IssueReleased
			iss.TargetReleaseID = r.ReleaseID
			if iss.ExternalRef != "" && iss.ClosedBySeat == "" {
				iss.ResolutionKind = "release_close_pending"
				iss.ResolutionNote = "배포 완료 · 외부 이슈 종료 확인 대기"
				if r.BackMerge == nil && r.BackMergeCaseID != "" {
					iss.ResolutionNote = "배포 완료 · 역병합 확인 후 외부 이슈 종료 예정"
				}
			}
			item, _, err := s.prepareIssueForZonePersistence(ctx, iss)
			if err != nil {
				return err
			}
			raw, err := json.Marshal(item)
			if err != nil {
				return err
			}
			events = append(events, ledger.Event{Type: ledger.IssueUpdated, Zone: r.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv-release"}, Data: raw})
		}
	}
	return s.appendGlobalIfSeq(ctx, r.Zone, seq, events...)
}

func releaseCloseReady(r delivery.Release) bool {
	if r.State != delivery.ReleaseReleased || r.ReleaseID == "" {
		return false
	}
	if r.BackMerge != nil {
		return r.BackMerge.Status == "merged"
	}
	return r.BackMergePolicy == nil || r.BackMergePolicy.BackMergeMode != "actions"
}

// Case-based merges run after the release event. Only their own durable
// completion authorizes closing the issue. Actions are gated in storeBackGate.
func (s *Service) releaseCaseMergeDone(ctx context.Context, r delivery.Release) bool {
	if r.BackMerge != nil || r.BackMergeDisabled() {
		return true
	}
	if r.BackMergeCaseID == "" {
		return r.BackMergePolicy == nil || backMergeCaseID(r) == ""
	}
	if r.BackMergeCaseID != backMergeCaseID(r) {
		return false
	}
	c, err := s.LoadCase(ctx, r.BackMergeCaseID)
	return err == nil && c != nil && !c.Aborted && !c.Interrupted && c.Zone == r.Zone && c.WorkspaceID == r.WorkspaceID &&
		c.ExternalRef == "back-merge:"+r.ReleaseID && c.BackMerge != nil && c.BackMerge.ReleaseID == r.ReleaseID &&
		c.BackMerge.CaseID == c.ID && c.BackMerge.Status == "merged"
}

func releaseContainsIssue(r delivery.Release, i delivery.Issue) bool {
	if i.Zone != r.Zone || i.WorkspaceID != "" && i.WorkspaceID != r.WorkspaceID || i.TargetReleaseID != "" && i.TargetReleaseID != r.ReleaseID {
		return false
	}
	// Plans may mix explicit issue IDs and independently included cases.
	return slices.Contains(r.IncludedIssue, i.IssueID) || i.ActiveCaseID != "" && slices.Contains(r.IncludedCases, i.ActiveCaseID)
}

func (s *Service) finishReleased(ctx context.Context, rel delivery.Release) error {
	if rel.BackMerge != nil || rel.BackMergeCaseID == "" {
		s.reconcileReleaseCloses(ctx, rel.Zone, "", rel.ReleaseID)
	}
	for _, cid := range rel.IncludedCases {
		_, _ = s.SetCaseArchived(ctx, cid, true)
	}
	if res := s.BackMergeReleasedBranchToMain(ctx, rel); res.Error != "" {
		log.Printf("back-merge %s: %s", rel.ReleaseID, res.Error)
	}
	for _, target := range s.ForwardMergeReleasedBranchToActiveReleases(ctx, rel).Targets {
		if target.SkippedReason != "" || target.Error != "" {
			log.Printf("forward merge %s -> %s: %s %s", rel.ReleaseID, target.ReleaseID, target.SkippedReason, target.Error)
		}
	}
	if _, err := s.publishReleaseDeliverable(ctx, rel); err != nil {
		return err
	}

	return nil
}
