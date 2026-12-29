package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/port"
)

func (s *Service) integrateAndVerifyPactRepos(env *pactExecutionEnv) ([]string, map[string]*repoIntegPlan, ExecuteSummary, bool, error) {
	ctx := env.outerCtx
	execCtx := env.execCtx
	p := env.p
	opts := env.opts
	isPipelineInterrupted := env.isPipelineInterrupted

	if isPipelineInterrupted() {
		return nil, nil, ExecuteSummary{}, false, ErrManagerInterrupted
	}

	// Coordinator Integration Cell Phase: merge in topological order per repository and re-verify before advancing TargetBranch.
	if err := s.appendHillMove(execCtx, p.CaseID, p.Zone, caseflow.GateChecking, caseflow.Integrating, "merging validated cells in topological order"); err != nil {
		if isPipelineInterrupted() {
			return nil, nil, ExecuteSummary{}, false, ErrManagerInterrupted
		}
		return nil, nil, ExecuteSummary{}, false, err
	}

	var repoOrder []string
	byRepo := make(map[string]*repoIntegPlan)
	for i, wc := range env.secureWorkCells {
		rID := wc.RepoID
		plan, ok := byRepo[rID]
		if !ok {
			plan = &repoIntegPlan{repoID: rID}
			byRepo[rID] = plan
			repoOrder = append(repoOrder, rID)
		}
		plan.cells = append(plan.cells, wc)
		plan.tasks = append(plan.tasks, env.secureExecTasks[i])
	}

	if len(repoOrder) > 0 {
		var allIntegResults []port.RunnerResult
		integPassed := true

		for _, rID := range repoOrder {
			if isPipelineInterrupted() {
				return nil, nil, ExecuteSummary{}, false, ErrManagerInterrupted
			}
			plan := byRepo[rID]
			integCell, err := s.createRepoIntegrationCell(execCtx, rID, p.CaseID, opts.TargetBranch)
			if err != nil {
				if isPipelineInterrupted() {
					return nil, nil, ExecuteSummary{}, false, ErrManagerInterrupted
				}
				return nil, nil, ExecuteSummary{}, false, err
			}
			defer func(ic port.Cell) { _ = s.cells.Cleanup(context.Background(), ic) }(integCell)

			plan.baseSHA = integCell.BaseSHA
			mergedSHA := integCell.HeadSHA
			for i, wc := range plan.cells {
				if wc.HeadSHA == "" || wc.HeadSHA == wc.BaseSHA {
					continue
				}
				if isPipelineInterrupted() {
					return nil, nil, ExecuteSummary{}, false, ErrManagerInterrupted
				}
				mergedSHA, err = s.cells.MergeIntoIntegration(execCtx, integCell, wc.HeadSHA,
					fmt.Sprintf("nerv(%s): integrate %s", p.CaseID, plan.tasks[i].TaskID))
				if isPipelineInterrupted() {
					return nil, nil, ExecuteSummary{}, false, ErrManagerInterrupted
				}
				if err != nil {
					_ = s.appendHillMove(ctx, p.CaseID, p.Zone, caseflow.Integrating, caseflow.CellRunning, "integration merge conflict")
					return nil, nil, ExecuteSummary{}, false, err
				}
			}
			plan.candidateSHA = mergedSHA

			for _, st := range plan.tasks {
				if isPipelineInterrupted() {
					return nil, nil, ExecuteSummary{}, false, ErrManagerInterrupted
				}
				resList, rErr := s.runners.RunTaskChecks(execCtx, integCell.Path, st)
				if isPipelineInterrupted() {
					return nil, nil, ExecuteSummary{}, false, ErrManagerInterrupted
				}
				allIntegResults = append(allIntegResults, resList...)
				if rErr != nil {
					integPassed = false
					break
				}
				for _, rr := range resList {
					if !rr.Passed {
						integPassed = false
					}
				}
			}
			if !integPassed {
				break
			}
		}

		if isPipelineInterrupted() {
			return nil, nil, ExecuteSummary{}, false, ErrManagerInterrupted
		}

		integGateBytes, _ := json.Marshal(map[string]any{
			"receipt_id":     fmt.Sprintf("gate_%s_integration_%x", p.CaseID, time.Now().UTC().UnixNano()),
			"scope":          "integration",
			"passed":         integPassed,
			"runner_results": allIntegResults,
		})
		if _, err := s.store.AppendCase(ctx, p.CaseID, ledger.Event{
			Type: ledger.GateEvaluated, CaseID: p.CaseID, Zone: p.Zone,
			Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: integGateBytes,
		}); err != nil {
			return nil, nil, ExecuteSummary{}, false, err
		}

		if !integPassed {
			if err := s.appendHillMove(ctx, p.CaseID, p.Zone, caseflow.Integrating, caseflow.CellRunning, "integration re-verification failed"); err != nil {
				return nil, nil, ExecuteSummary{}, false, err
			}
			return nil, nil, ExecuteSummary{}, false, ErrIntegrationVerifyFailed
		}

		if opts.Loop1TargetMet != nil && !*opts.Loop1TargetMet {
			closedBytes, _ := json.Marshal(map[string]any{
				"resolution":       "discarded",
				"measured_metrics": opts.MeasuredMetrics,
			})
			mvBytes, _ := json.Marshal(hillMovedPayload{
				From: caseflow.Integrating, To: caseflow.Closed, Reason: "Loop 1 target metric not met; discarded cleanly",
			})
			if _, err := s.store.AppendCase(ctx, p.CaseID,
				ledger.Event{Type: ledger.HillMoved, CaseID: p.CaseID, Zone: p.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: mvBytes},
				ledger.Event{Type: ledger.CaseClosed, CaseID: p.CaseID, Zone: p.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: closedBytes},
			); err != nil {
				return nil, nil, ExecuteSummary{}, false, err
			}
			s.syncPeerArchives(ctx, p.CaseID)
			s.pruneCaseCheckpoints(ctx, p.CaseID)
			return repoOrder, byRepo, ExecuteSummary{CaseID: p.CaseID, ExecutionOrder: env.order, Discarded: true}, true, nil
		}
	}
	return repoOrder, byRepo, ExecuteSummary{}, false, nil
}

func (s *Service) publishAndAdvancePactRepos(env *pactExecutionEnv, repoOrder []string, byRepo map[string]*repoIntegPlan) (ExecuteSummary, error) {
	ctx := env.outerCtx
	execCtx := env.execCtx
	p := env.p
	opts := env.opts
	pendingPublishes := env.pendingPublishes
	isPipelineInterrupted := env.isPipelineInterrupted

	if isPipelineInterrupted() {
		return ExecuteSummary{}, ErrManagerInterrupted
	}

	// Publish canonical artifacts (with physical file Content) BEFORE advancing TargetBranch!
	var caseWS string
	if cObj, cErr := s.LoadCase(ctx, p.CaseID); cErr == nil && cObj != nil {
		caseWS = cObj.WorkspaceID
	}
	var pubURIs []string
	for _, rec := range pendingPublishes {
		if rec.WorkspaceID == "" && caseWS != "" {
			rec.WorkspaceID = caseWS
		}
		if isPipelineInterrupted() {
			s.markPublishedArtifactsStale(context.Background(), p.CaseID, opts.TargetBranch, pendingPublishes)
			return ExecuteSummary{}, ErrManagerInterrupted
		}
		if err := s.artifacts.Publish(execCtx, rec); err != nil {
			if isPipelineInterrupted() {
				s.markPublishedArtifactsStale(context.Background(), p.CaseID, opts.TargetBranch, pendingPublishes)
				return ExecuteSummary{}, ErrManagerInterrupted
			}
			return ExecuteSummary{}, err
		}
		_, _ = s.PropagateUpstreamArtifactSupersede(ctx, rec)
		pubURIs = append(pubURIs, fmt.Sprintf("%s@v%d", rec.ArtifactURI, rec.Version))
	}

	if isPipelineInterrupted() {
		s.markPublishedArtifactsStale(context.Background(), p.CaseID, opts.TargetBranch, pendingPublishes)
		return ExecuteSummary{}, ErrManagerInterrupted
	}

	var finalMergeSHA string
	mergeCommitsByRepo := make(map[string]string)

	// 2-Phase Polyrepo Branch Advance:
	// Phase 1 (Pre-flight): verify fast-forward eligibility and clean working trees across ALL target repositories
	// BEFORE mutating any branch ref so a dirty/diverged second repo never leaves partial branch advances!
	prevTipsByRepo := make(map[string]string, len(repoOrder))
	for _, rID := range repoOrder {
		if isPipelineInterrupted() {
			s.markPublishedArtifactsStale(context.Background(), p.CaseID, opts.TargetBranch, pendingPublishes)
			return ExecuteSummary{}, ErrManagerInterrupted
		}
		plan := byRepo[rID]
		if plan.candidateSHA == "" || plan.candidateSHA == plan.baseSHA {
			continue
		}
		prevTip, pfErr := s.preflightRepoBranchAdvance(execCtx, rID, opts.TargetBranch, plan.candidateSHA)
		if pfErr != nil {
			s.markPublishedArtifactsStale(context.Background(), p.CaseID, opts.TargetBranch, pendingPublishes)
			if isPipelineInterrupted() {
				return ExecuteSummary{}, ErrManagerInterrupted
			}
			return ExecuteSummary{}, pfErr
		}
		prevTipsByRepo[rID] = prevTip
	}

	if isPipelineInterrupted() {
		s.markPublishedArtifactsStale(context.Background(), p.CaseID, opts.TargetBranch, pendingPublishes)
		return ExecuteSummary{}, ErrManagerInterrupted
	}

	// Phase 2 (Commit with compensating rollback): advance each repo branch; if a subsequent repo fails,
	// atomically roll back already-advanced repositories to their Phase-1 tip without wiping user edits,
	// and explicitly surface any repository whose rollback failed!
	var advancedRepos []string
	for _, rID := range repoOrder {
		plan := byRepo[rID]
		if plan.candidateSHA == "" || plan.candidateSHA == plan.baseSHA {
			continue
		}
		if err := s.advanceRepoBranch(ctx, rID, opts.TargetBranch, plan.candidateSHA); err != nil {
			var rbErrs []error
			var unrolledRepos []string
			for i := len(advancedRepos) - 1; i >= 0; i-- {
				prevRepo := advancedRepos[i]
				if rbErr := s.rollbackRepoBranchAdvance(ctx, prevRepo, opts.TargetBranch, byRepo[prevRepo].candidateSHA, prevTipsByRepo[prevRepo]); rbErr != nil {
					unrolledRepos = append(unrolledRepos, fmt.Sprintf("%s@%s", prevRepo, byRepo[prevRepo].candidateSHA))
					rbErrs = append(rbErrs, fmt.Errorf("rollback repo %q failed (left at %s, restore target %s): %w",
						prevRepo, byRepo[prevRepo].candidateSHA, prevTipsByRepo[prevRepo], rbErr))
				}
			}
			s.markPublishedArtifactsStale(ctx, p.CaseID, opts.TargetBranch, pendingPublishes)
			if len(rbErrs) > 0 {
				return ExecuteSummary{}, fmt.Errorf("advance repo %q failed (%w); compensating rollback incomplete on %v: %w",
					rID, err, unrolledRepos, errors.Join(rbErrs...))
			}
			return ExecuteSummary{}, err
		}
		advancedRepos = append(advancedRepos, rID)
		if finalMergeSHA == "" {
			finalMergeSHA = plan.candidateSHA
		}
		if rID != "" {
			mergeCommitsByRepo[rID] = plan.candidateSHA
		}
	}

	// Best-effort sync of manifest-mapped docs/*.md modified by this integration into /hub.
	if s.artifacts != nil && len(advancedRepos) > 0 {
		caseWsID := ""
		if cObj, cErr := s.LoadCase(ctx, p.CaseID); cErr == nil && cObj != nil {
			caseWsID = cObj.WorkspaceID
		}
		for _, rID := range advancedRepos {
			plan := byRepo[rID]
			repoPath := s.ConfiguredRepoPath(p.Zone, rID)
			if repoPath == "" {
				continue
			}
			changed := gitChangedPathsBetween(ctx, s.repository.Read, repoPath, plan.baseSHA, plan.candidateSHA)
			if len(changed) == 0 {
				continue
			}
			_, _ = s.SyncRepoDocsToHubAtRef(ctx, p.Zone, caseWsID, repoPath, plan.candidateSHA, p.CaseID, "nerv-integrate-sync", changed)
		}
	}

	verMove, _ := json.Marshal(hillMovedPayload{From: caseflow.Integrating, To: caseflow.Verified, Reason: "integration gate passed"})
	closeMove, _ := json.Marshal(hillMovedPayload{From: caseflow.Verified, To: caseflow.Closed, Reason: "artifacts published and case closed"})
	plan := planLearning(p, env.order, env.taskByID, env.seats, env.retriedBySeat, env.verifiedNotesByTask, env.taintedNotesByTask)
	closeData, _ := json.Marshal(map[string]any{
		"learning":         plan,
		"resolution":       "verified",
		"merge_commit_sha": finalMergeSHA,
		"measured_metrics": opts.MeasuredMetrics,
	})
	_, err := s.store.AppendCase(ctx, p.CaseID,
		ledger.Event{Type: ledger.HillMoved, CaseID: p.CaseID, Zone: p.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: verMove},
		ledger.Event{Type: ledger.HillMoved, CaseID: p.CaseID, Zone: p.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: closeMove},
		ledger.Event{Type: ledger.CaseClosed, CaseID: p.CaseID, Zone: p.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: closeData},
	)
	var learningError string
	var issueSyncError string
	if err == nil {
		s.syncPeerArchives(ctx, p.CaseID)
		issueSyncError = s.syncLinkedIssuesAfterCaseVerified(ctx, &caseflow.Case{ID: p.CaseID, Zone: p.Zone}, "", "", "")
		s.pruneCaseCheckpoints(ctx, p.CaseID)
		if learningErr := s.applyLearning(ctx, p.CaseID, plan); learningErr != nil {
			learningError = learningErr.Error()
		}
	}
	verifierRotations := env.verifierRotations
	if len(verifierRotations) == 0 {
		verifierRotations = nil
	}
	if len(mergeCommitsByRepo) == 0 {
		mergeCommitsByRepo = nil
	}
	return ExecuteSummary{
		LearningError:      learningError,
		IssueSyncError:     issueSyncError,
		CaseID:             p.CaseID,
		ExecutionOrder:     env.order,
		ResumedTasks:       env.resumedTasks,
		VerifierRotations:  verifierRotations,
		MergeCommitSHA:     finalMergeSHA,
		MergeCommitsByRepo: mergeCommitsByRepo,
		PublishedArtifacts: pubURIs,
		UntaintedOutputs:   env.untaintedOutputs,
	}, err
}
