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
		if ciReport != nil {
			rel.ProjectCIMilestones(ciReport)
		} else if slices.ContainsFunc(rel.TestSchedule, func(m delivery.TestMilestone) bool { return m.Workflow != "" }) {
			if rep, ciErr := s.InspectCommitCI(ctx, rel, rel.Deployment.CandidateSHA, rel.Zone); ciErr == nil && rep != nil {
				rel.ProjectCIMilestones(rep)
			}
		}
		issues, _ := s.ListIssues(ctx, zone.Secure)
		resolved, _ := s.AllResolvedDecisions(ctx)
		var prRep *delivery.ReleasePRReport
		prChecked := false
		nextStage := ""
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
			}
			if stageEnv == delivery.EnvProduction {
				continue
			}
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
			rep := rel.CheckStageReadiness(stID, stageEnv, issues, resolved)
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
				continue
			}
			nextStage = stID
			break
		}
		if nextStage == "" {
			if updatedRel, autoReq := s.autoRequestProductionDeployApproval(ctx, lastRel, ciReport); autoReq {
				lastRel = updatedRel
				s.notifyRuntimeChange(lastRel.Zone)
			}
			_, _ = s.AutoRequestReleaseFailureTriage(ctx, lastRel.ReleaseID, ciReport)
			return lastRel, promoted, nil
		}
		updated, err := s.DeployReleaseStage(ctx, releaseID, rel.Deployment.CandidateSHA, nextStage)
		if err != nil {
			return lastRel, promoted, err
		}
		lastRel = updated
		promoted = append(promoted, nextStage)
		ciReport = nil
	}
	if updatedRel, autoReq := s.autoRequestProductionDeployApproval(ctx, lastRel, ciReport); autoReq {
		lastRel = updatedRel
		s.notifyRuntimeChange(lastRel.Zone)
	}
	_, _ = s.AutoRequestReleaseFailureTriage(ctx, lastRel.ReleaseID, ciReport)
	return lastRel, promoted, nil
}

// autoRequestProductionDeployApproval checks whether any unreleased production stage on rel
// has all upstream stages released and all stage-scoped verification milestones and PR gates
// satisfied. When ready and no deploy_approve decision has been issued for the current
// (release_id, candidate_binding) pair yet, it automatically queues a deploy_approve card in /inbox.
func (s *Service) autoRequestProductionDeployApproval(ctx context.Context, rel delivery.Release, ciReport *delivery.ReleaseCIReport) (delivery.Release, bool) {
	if !rel.State.CanDeploy() || rel.Zone != zone.Secure || s.GetReleaseArchive(rel.ReleaseID, zone.Secure, rel.Zone).Archived {
		return rel, false
	}
	stages := rel.TargetIDs
	if len(stages) == 0 && strings.TrimSpace(rel.ProjectID) != "" {
		stages = []string{strings.TrimSpace(rel.ProjectID)}
	}
	if len(stages) == 0 {
		return rel, false
	}
	candBinding := strings.TrimSpace(rel.Deployment.CandidateBindingHash())
	if candBinding == "" {
		candBinding = strings.TrimSpace(rel.Deployment.CandidateSHA)
	}
	if candBinding == "" {
		return rel, false
	}

	checkRel := rel
	if ciReport != nil {
		checkRel.ProjectCIMilestones(ciReport)
	} else if slices.ContainsFunc(checkRel.TestSchedule, func(m delivery.TestMilestone) bool { return m.Workflow != "" }) {
		if rep, ciErr := s.InspectCommitCI(ctx, checkRel, checkRel.Deployment.CandidateSHA, checkRel.Zone); ciErr == nil && rep != nil {
			checkRel.ProjectCIMilestones(rep)
		}
	}

	issues, _ := s.ListIssues(ctx, zone.Secure)
	resolved, _ := s.AllResolvedDecisions(ctx)
	var prRep *delivery.ReleasePRReport
	prChecked := false
	prodReady := false
	for _, stID := range stages {
		if checkRel.StageStates != nil && checkRel.StageStates[stID] == delivery.ReleaseReleased {
			continue
		}
		stageEnv := checkRel.Deployment.Environment
		var ups []string
		if proj, hasProj := s.GetProject(stID, checkRel.Zone); hasProj {
			if proj.DefaultEnvironment != "" {
				stageEnv = proj.DefaultEnvironment
			}
			ups = proj.UpstreamTargets
		}
		if stageEnv != delivery.EnvProduction {
			continue
		}
		if len(ups) == 0 && checkRel.StageUpstreams != nil {
			ups = checkRel.StageUpstreams[stID]
		}
		upBlocked := false
		for _, up := range ups {
			if slices.Contains(stages, up) && (checkRel.StageStates == nil || checkRel.StageStates[up] != delivery.ReleaseReleased) {
				upBlocked = true
				break
			}
		}
		if upBlocked {
			continue
		}
		// Check all production stage gates excluding deploy_approve itself (by evaluating as EnvStaging).
		rep := checkRel.CheckStageReadiness(stID, delivery.EnvStaging, issues, resolved)
		if !rep.Ready {
			continue
		}
		if !prChecked {
			prRep = s.InspectReleasePRs(ctx, checkRel)
			prChecked = true
		}
		if prRep != nil {
			delivery.ApplyPRReadinessBlockers(&rep, prRep)
		}
		if !rep.Ready {
			continue
		}
		prodReady = true
		break
	}
	if !prodReady {
		return rel, false
	}

	// Idempotency & rejection guard: never re-issue for the same (release_id, candidate_binding),
	// whether pending, approved, or previously rejected. A new candidate_sha gets a fresh card.
	globalDecs, _ := s.GlobalDecisions(ctx)
	for _, d := range globalDecs {
		if d.Kind == caseflow.KindDeployApprove && d.RefID == rel.ReleaseID && strings.TrimSpace(d.TargetSHA256) == candBinding {
			return rel, false
		}
	}
	if legacyCaseID := strings.TrimSpace(rel.Deployment.DeployCaseID); legacyCaseID != "" {
		if c, cErr := s.LoadCase(ctx, legacyCaseID); cErr == nil && c != nil {
			for _, d := range c.Decisions {
				if d.Kind == caseflow.KindDeployApprove && d.RefID == rel.ReleaseID && strings.TrimSpace(d.TargetSHA256) == candBinding {
					return rel, false
				}
			}
		}
	}
	for _, vd := range resolved {
		if vd.Kind == "deploy_approve" && vd.RefID == rel.ReleaseID && strings.TrimSpace(vd.TargetSHA) == candBinding {
			return rel, false
		}
	}

	decID := "dec_deploy_" + rel.ReleaseID
	_, usedInGlobal := globalDecs[decID]
	_, usedInResolved := resolved[decID]
	if usedInGlobal || usedInResolved {
		short := candBinding
		if len(short) > 8 {
			short = short[:8]
		}
		decID = fmt.Sprintf("dec_deploy_%s_%s", rel.ReleaseID, short)
	}

	if err := s.RequestDeployApprovalWithCandidate(ctx, "", decID, rel.ReleaseID, rel.Deployment.CandidateSHA); err != nil {
		return rel, false
	}
	if rels, lErr := s.ListReleases(ctx, zone.Secure); lErr == nil {
		if updated, ok := rels[rel.ReleaseID]; ok {
			return updated, true
		}
	}
	return rel, true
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
				rep = rel.CheckStageReadiness(targetStage, stageEnv, effectiveIssues, snap.resolved)
			} else {
				rep = rel.CheckReadiness(effectiveIssues, snap.resolved)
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

		var completedRollout *delivery.Rollout
		if observing || targetMode == delivery.DeployModeSync {
			if !observing {
				return s.beginRollout(ctx, snap, rel, targetStage, rel.Deployment.CandidateSHA, delivery.ReleaseDeploying, actor)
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
			rel.BackMergeCaseID = backMergeCaseID(rel)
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
		appErr := s.appendGlobalIfSeq(ctx, rel.Zone, expectedSeq, ledger.Event{
			Type:  ledger.ReleaseDeployed,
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
		if allStagesReleased {
			releasedSet := make(map[string]struct{}, len(rel.IncludedIssue))
			for _, iid := range rel.IncludedIssue {
				releasedSet[iid] = struct{}{}
			}
			for iid, iss := range issues {
				if _, listed := releasedSet[iid]; !listed && strings.TrimSpace(iss.ActiveCaseID) != "" && slices.Contains(rel.IncludedCases, strings.TrimSpace(iss.ActiveCaseID)) {
					releasedSet[iid] = struct{}{}
				}
			}
			releasedIDs := make([]string, 0, len(releasedSet))
			for iid := range releasedSet {
				releasedIDs = append(releasedIDs, iid)
			}
			slices.Sort(releasedIDs)
			closedAttemptIdx := 0
			for _, iid := range releasedIDs {
				iss, hasIss := issues[iid]
				if !hasIss {
					continue
				}
				if iss.Status == delivery.IssueVerified || iss.Status == delivery.IssueScheduled || iss.Status == delivery.IssueInCase {
					if closedAttemptIdx > 0 && releaseIssueClosePaceDelay > 0 {
						sleepWithContext(ctx, releaseIssueClosePaceDelay)
					}
					closedAttemptIdx++
					iss.Status = delivery.IssueReleased
					if note, closedExt := s.closeExternalIssueOnRelease(ctx, rel, iss); closedExt && note != "" {
						iss.ResolutionKind = "released"
						iss.ResolutionNote = note
						iss.ClosedBySeat = "nerv-release"
					}
					_ = s.UpdateIssue(ctx, iss)
				}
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
	if errors.Is(err, zone.ErrZoneWriteDownDenied) || errors.Is(err, ErrTierForbidsExternalConnect) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "http 404") || strings.Contains(msg, "http 401") || strings.Contains(msg, "invalid external target")
}

// closeExternalIssueOnRelease posts a release completion comment and closes the linked external tracker issue
// when a release finishes, respecting outbound connector policy, zone direction, declassification scanning,
// and transient rate-limit/network retries with backoff.
func (s *Service) closeExternalIssueOnRelease(ctx context.Context, rel delivery.Release, iss delivery.Issue) (string, bool) {
	targetRef := strings.TrimSpace(iss.ExternalRef)
	if targetRef == "" {
		return "", false
	}
	conn, err := s.resolveConnectorForIssueClose(iss, "")
	if err != nil {
		return "", false
	}
	if err := s.checkOutboundConnectorPolicy(conn); err != nil {
		return "", false
	}
	if !zone.CanFlowDirect(iss.Zone, conn.Zone()) {
		return "", false
	}
	closer, canClose := conn.(externalIssueCloser)
	if !canClose || !closer.SupportsIssueClose(targetRef) {
		return "", false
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
			return "", false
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
			return "", false
		}
		if !sleepWithContext(ctx, releaseIssueCloseRetryDelays[attempt]) {
			return "", false
		}
	}
	return "", false
}

// ReconcilePendingReleaseCloses retries external issue closing for any `released` issues
// whose initial close during release deployment failed (leaving ClosedBySeat empty).
func (s *Service) ReconcilePendingReleaseCloses(ctx context.Context, z zone.Zone) int {
	return s.ReconcilePendingReleaseClosesForConnector(ctx, z, "")
}

// ReconcilePendingReleaseClosesForConnector retries external issue closing for `released`
// issues with empty ClosedBySeat, optionally scoped to a single connector name.
func (s *Service) ReconcilePendingReleaseClosesForConnector(ctx context.Context, z zone.Zone, connectorName string) int {
	if s.DeploymentTier() == "airgapped" {
		return 0
	}
	issues, err := s.ListIssues(ctx, z)
	if err != nil || len(issues) == 0 {
		return 0
	}
	rels, _ := s.ListReleases(ctx, z)
	cleanConn := strings.TrimSpace(connectorName)

	findReleaseForIssue := func(iss delivery.Issue) delivery.Release {
		cid := strings.TrimSpace(iss.ActiveCaseID)
		var matched delivery.Release
		for _, r := range rels {
			if r.State != delivery.ReleaseReleased {
				continue
			}
			if slices.Contains(r.IncludedIssue, iss.IssueID) || (cid != "" && slices.Contains(r.IncludedCases, cid)) {
				if matched.ReleaseID == "" || r.ReleaseID > matched.ReleaseID {
					matched = r
				}
			}
		}
		if matched.ReleaseID != "" {
			return matched
		}
		return delivery.Release{
			ReleaseID: "released-reconciled",
			Version:   "released",
			Zone:      iss.Zone,
		}
	}

	pendingIDs := make([]string, 0)
	for iid, iss := range issues {
		if iss.Status != delivery.IssueReleased {
			continue
		}
		if strings.TrimSpace(iss.ClosedBySeat) != "" || strings.TrimSpace(iss.ExternalRef) == "" {
			continue
		}
		if cleanConn != "" && strings.TrimSpace(iss.SourceConnector) != "" && !strings.EqualFold(strings.TrimSpace(iss.SourceConnector), cleanConn) {
			continue
		}
		pendingIDs = append(pendingIDs, iid)
	}
	if len(pendingIDs) == 0 {
		return 0
	}
	slices.Sort(pendingIDs)

	closedCount := 0
	for i, iid := range pendingIDs {
		if ctx.Err() != nil {
			break
		}
		if i > 0 && releaseIssueClosePaceDelay > 0 {
			if !sleepWithContext(ctx, releaseIssueClosePaceDelay) {
				break
			}
		}
		iss := issues[iid]
		rel := findReleaseForIssue(iss)
		if note, closedExt := s.closeExternalIssueOnRelease(ctx, rel, iss); closedExt && note != "" {
			iss.ResolutionKind = "released"
			iss.ResolutionNote = note
			iss.ClosedBySeat = "nerv-release"
			_ = s.UpdateIssue(ctx, iss)
			closedCount++
		}
	}
	return closedCount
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
		ver := delivery.EvaluatePostDeployVerification(rel, stageID, goRep, canRep)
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
			return s.beginRollout(ctx, snap, rel, target.StageID, target.RollbackSHA, delivery.ReleaseRollingBack, actor)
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
				return s.beginRollout(ctx, snap, rel, "", revision, delivery.ReleaseRollingBack, actor)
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
	md := delivery.RenderReleaseMarkdown(rel, effectiveIssues, resolved)
	if err := os.MkdirAll(filepath.Dir(outPath), 0o700); err != nil {
		return delivery.ReadinessReport{}, err
	}
	if err := os.WriteFile(outPath, []byte(md), 0o600); err != nil {
		return delivery.ReadinessReport{}, err
	}
	return rel.CheckReadiness(effectiveIssues, resolved), nil
}
