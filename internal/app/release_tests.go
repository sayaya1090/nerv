package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// ReleaseTestStartOptions controls targeted or forced re-dispatch of release CI workflows and script milestones.
type ReleaseTestStartOptions struct {
	StageID     string
	Workflow    string
	MilestoneID string
	Retry       bool
	Force       bool
	Confirm     []string
}

// StartReleaseTests dispatches only operator-configured workflows. Environment
// targets and stress-test limits belong to the reviewed CI workflow.
func (s *Service) StartReleaseTests(ctx context.Context, id string, retry bool, confirmed ...string) error {
	return s.StartReleaseTestsWithOptions(ctx, id, ReleaseTestStartOptions{
		Retry:   retry,
		Confirm: confirmed,
	})
}

// StartReleaseTestsWithOptions dispatches operator-configured workflows, optionally scoped to
// a single stage or workflow (and optionally forced) without resetting upstream stages.
func (s *Service) StartReleaseTestsWithOptions(ctx context.Context, id string, opts ReleaseTestStartOptions) error {
	retry := opts.Retry || opts.Force
	confirmed := opts.Confirm
	filterStage := strings.TrimSpace(opts.StageID)
	filterWorkflow := strings.TrimSpace(opts.Workflow)
	filterMilestone := strings.TrimSpace(opts.MilestoneID)
	snap, err := s.loadConsistentDeliverySnapshot(ctx)
	if err != nil {
		return err
	}
	r, ok := snap.releases[id]
	if !ok {
		return errors.New("release not found")
	}
	if !r.State.CanDeploy() {
		return ErrReleaseFinalized
	}
	p, hasProj := s.GetProject(r.ProjectID, r.Zone)
	projValid := hasProj && p.Zone == r.Zone && p.WorkspaceID == r.WorkspaceID && p.RepoID == r.TargetRepoID
	hasDispatchCI := slices.ContainsFunc(r.TestSchedule, func(m delivery.TestMilestone) bool {
		return m.Workflow != "" && m.Trigger == "dispatch"
	})
	if !projValid && (hasDispatchCI || filterWorkflow != "") {
		return errors.New("deployment target unavailable")
	}
	var report *delivery.ReleaseCIReport
	var workflowErrs []error
	dispatched := map[string]bool{}
	for _, m := range r.TestSchedule {
		if filterMilestone != "" && m.MilestoneID != filterMilestone {
			continue
		}
		stageScope := ""
		if len(r.TargetIDs) > 1 {
			stageScope = m.StageID
		}
		dispatchKey := delivery.TestDispatchKey(stageScope, m.Workflow)
		if m.Workflow == "" || m.Trigger != "dispatch" || dispatched[dispatchKey] {
			continue
		}
		if filterStage != "" && m.StageID != filterStage {
			continue
		}
		if filterWorkflow != "" && m.Workflow != filterWorkflow {
			continue
		}
		if m.StageID != "" && r.StageBlockedByUpstream(m.StageID) {
			continue
		}
		if p.CIConnector == "" || p.CIConnector != r.Deployment.Connector {
			workflowErrs = append(workflowErrs, errors.New("target CI connector mismatch"))
			break
		}
		if report == nil {
			report, err = s.InspectCommitCI(ctx, r, r.Deployment.CandidateSHA, r.Zone)
			if err != nil {
				workflowErrs = append(workflowErrs, err)
				break
			}
			if report == nil || report.Error != "" || report.Connector != p.CIConnector {
				workflowErrs = append(workflowErrs, errors.New("candidate CI unavailable for dispatch"))
				break
			}
		}
		shared := r.SharedWorkflow(m.StageID, m.Workflow)
		last, hasReceipt := r.TestDispatchFor(m.StageID, m.Workflow)
		needed := false
		previousRun := ""
		for _, check := range report.Checks {
			if check.Workflow != m.Workflow || check.CommitSHA != r.Deployment.CandidateSHA {
				continue
			}
			if last.CandidateSHA == r.Deployment.CandidateSHA && last.RunID != "" && check.RunID != last.RunID {
				continue
			}
			previousRun = check.RunID
			if !shared && last.RunID == "" && last.CandidateSHA == check.CommitSHA && check.RunID != "" && check.RunID != last.PreviousRun {
				observed := last
				observed.State, observed.RunID = "observed", check.RunID
				if err := s.recordTestDispatch(ctx, r, dispatchKey, m.StageID, m.Workflow, last, observed); err != nil {
					return err
				}
				if r.TestDispatches == nil {
					r.TestDispatches = map[string]delivery.TestDispatch{}
				}
				r.TestDispatches[dispatchKey] = observed
				last = observed
			}
			needed = opts.Force || check.Status == delivery.CIStatusMissing || retry && (check.Status == delivery.CIStatusFailed || check.Status == delivery.CIStatusCancelled)
			if !needed && retry && check.Status == delivery.CIStatusPassed {
				projected := r
				projected.TestSchedule = slices.Clone(r.TestSchedule)
				projected.ProjectCIMilestones(report)
				needed = slices.ContainsFunc(projected.TestSchedule, func(step delivery.TestMilestone) bool {
					return step.Workflow == m.Workflow && step.StageID == m.StageID && step.Status == delivery.MilestoneFailed
				})
			}
			break
		}
		if shared && (!hasReceipt || last.CandidateSHA != r.Deployment.CandidateSHA) {
			needed = true
		}
		if opts.Force {
			needed = true
		}
		if !needed {
			continue
		}
		conn, _, _ := s.selectCIConnectorForRelease(ctx, r, r.Zone)
		dispatch, ok := conn.(port.ReleaseWorkflowDispatcher)
		if !ok {
			workflowErrs = append(workflowErrs, fmt.Errorf("connector %s does not support workflow dispatch", p.CIConnector))
			break
		}
		branch := r.EffectiveReleaseBranch()
		if branch == "" {
			branch = p.DefaultBranch
			if branch == "" {
				branch = s.ResolveDefaultBranchForRepo(p.RepoID)
			}
		}
		if !opts.Force && last.CandidateSHA == r.Deployment.CandidateSHA && last.PreviousRun == previousRun && (!retry || time.Since(last.RequestedAt) < time.Minute) {
			continue
		}
		if !opts.Force && last.CandidateSHA == r.Deployment.CandidateSHA && last.PreviousRun == previousRun && last.RunID == "" {
			token := last.RequestedAt.Format(time.RFC3339Nano)
			if !slices.Contains(confirmed, token) {
				workflowErrs = append(workflowErrs, &UnconfirmedTestRequest{Token: token, Workflow: m.Workflow})
				continue
			}
		}
		runDispatch, supportsRun := conn.(port.ReleaseRunDispatcher)
		if shared && !supportsRun {
			workflowErrs = append(workflowErrs, errors.New("shared workflows require a CI provider that returns run IDs"))
			continue
		}
		stageProj := p
		if m.StageID != "" {
			if sp, hasSP := s.GetProject(m.StageID, r.Zone); hasSP {
				stageProj = sp
			}
		}
		expandedInputs, expErr := delivery.ExpandWorkflowInputs(m.WorkflowInputs, buildWorkflowInputVars(r, stageProj, m, branch))
		if expErr != nil {
			workflowErrs = append(workflowErrs, expErr)
			continue
		}
		receipt := delivery.TestDispatch{State: "sending", CandidateSHA: r.Deployment.CandidateSHA, PreviousRun: previousRun, RequestedAt: time.Now().UTC()}
		if err := s.recordTestDispatch(ctx, r, dispatchKey, m.StageID, m.Workflow, last, receipt); err != nil {
			workflowErrs = append(workflowErrs, err)
			continue
		}
		var finalRunID string
		var sendErr error
		if shared {
			receiptID, err := runDispatch.DispatchReleaseRun(ctx, m.Workflow, branch, r.Deployment.CandidateSHA, expandedInputs)
			sendErr = err
			if sendErr == nil && receiptID == "" {
				sendErr = errors.New("dispatch response missing run ID")
			}
			finalRunID = receiptID
		} else {
			sendErr = dispatch.DispatchReleaseWorkflow(ctx, m.Workflow, branch, r.Deployment.CandidateSHA, expandedInputs)
		}
		final := receipt
		final.RunID = finalRunID
		final.State = "accepted"
		if sendErr != nil {
			final.State = "unconfirmed"
		}
		if err := s.recordTestDispatch(ctx, r, dispatchKey, m.StageID, m.Workflow, receipt, final); err != nil {
			workflowErrs = append(workflowErrs, errors.Join(sendErr, err))
			continue
		}
		if sendErr != nil {
			workflowErrs = append(workflowErrs, sendErr)
			continue
		}
		dispatched[dispatchKey] = true
	}
	var allErrs []error
	allErrs = append(allErrs, workflowErrs...)
	if filterWorkflow == "" {
		for _, m := range r.TestSchedule {
			if strings.TrimSpace(m.Script) == "" {
				continue
			}
			if filterStage != "" && m.StageID != filterStage {
				continue
			}
			if filterMilestone != "" && m.MilestoneID != filterMilestone {
				continue
			}
			if m.StageID != "" && r.StageBlockedByUpstream(m.StageID) {
				continue
			}
			if _, sErr := s.RunReleaseScriptMilestone(ctx, r.ReleaseID, m.MilestoneID, opts.Force || opts.Retry); sErr != nil {
				allErrs = append(allErrs, sErr)
			}
		}
		for _, m := range r.TestSchedule {
			if m.Mode != "agent_auto" || strings.TrimSpace(m.Workflow) != "" || strings.TrimSpace(m.Script) != "" {
				continue
			}
			if filterStage != "" && m.StageID != filterStage {
				continue
			}
			if filterMilestone != "" && m.MilestoneID != filterMilestone {
				continue
			}
			if m.StageID != "" && r.StageBlockedByUpstream(m.StageID) {
				continue
			}
			if _, _, vErr := s.RunReleaseAgentVerificationMilestone(ctx, r.ReleaseID, m.MilestoneID, opts.Force || opts.Retry); vErr != nil {
				allErrs = append(allErrs, vErr)
			}
		}
		if mErr := s.activateUnlockedManualMilestones(ctx, r.ReleaseID, filterStage, filterMilestone); mErr != nil {
			allErrs = append(allErrs, mErr)
		}
	}
	return errors.Join(allErrs...)
}

// activateUnlockedManualMilestones transitions checkable manual milestones (no CI workflow or script,
// and not blocked by undeployed upstream stages) from pending to running so operators immediately
// see them in the active verification lane as soon as their stage unlocks.
func (s *Service) activateUnlockedManualMilestones(ctx context.Context, releaseID, filterStage, filterMilestone string) error {
	for range 4 {
		snap, err := s.loadConsistentDeliverySnapshot(ctx)
		if err != nil {
			return err
		}
		r, ok := snap.releases[releaseID]
		if !ok || !r.State.CanDeploy() {
			return nil
		}
		changed := false
		for i := range r.TestSchedule {
			m := &r.TestSchedule[i]
			if strings.TrimSpace(m.Workflow) != "" || strings.TrimSpace(m.Script) != "" || m.Mode == "agent_auto" {
				continue
			}
			if filterStage != "" && m.StageID != filterStage {
				continue
			}
			if filterMilestone != "" && m.MilestoneID != filterMilestone {
				continue
			}
			if m.StageID != "" && r.StageBlockedByUpstream(m.StageID) {
				continue
			}
			if m.Status == "" || m.Status == delivery.MilestonePending {
				m.Status = delivery.MilestoneRunning
				changed = true
			}
		}
		if !changed {
			return nil
		}
		raw, err := json.Marshal(r)
		if err != nil {
			return err
		}
		err = s.appendGlobalIfSeq(ctx, r.Zone, snap.seqByZone[r.Zone], ledger.Event{
			Type:  ledger.ReleaseTestUpdated,
			Zone:  r.Zone,
			Actor: ledger.Actor{Kind: "coordinator", ID: "release-tests"},
			Data:  raw,
		})
		if !errors.Is(err, port.ErrLedgerSeqConflict) {
			return err
		}
	}
	return port.ErrLedgerSeqConflict
}

// A reservation is conditional on both the current plan and the prior receipt.
// Provider calls run outside the ledger transaction.
func (s *Service) recordTestDispatch(ctx context.Context, plan delivery.Release, dispatchKey, stage, workflow string, before, after delivery.TestDispatch) error {
	for range 4 {
		snap, err := s.loadConsistentDeliverySnapshot(ctx)
		if err != nil {
			return err
		}
		r, ok := snap.releases[plan.ReleaseID]
		curDisp := r.TestDispatches[dispatchKey]
		if curDisp == (delivery.TestDispatch{}) && dispatchKey != workflow && !plan.SharedWorkflow(stage, workflow) {
			curDisp = r.TestDispatches[workflow]
		}
		if !ok || !r.State.CanDeploy() || r.Deployment.CandidateSHA != plan.Deployment.CandidateSHA || r.Deployment.Connector != plan.Deployment.Connector || curDisp != before || !slices.ContainsFunc(r.TestSchedule, func(m delivery.TestMilestone) bool {
			return m.Workflow == workflow && m.StageID == stage && m.Trigger == "dispatch"
		}) {
			return port.ErrLedgerSeqConflict
		}
		if r.TestDispatches == nil {
			r.TestDispatches = map[string]delivery.TestDispatch{}
		}
		r.TestDispatches[dispatchKey] = after
		raw, err := json.Marshal(r)
		if err != nil {
			return err
		}
		err = s.appendGlobalIfSeq(ctx, r.Zone, snap.seqByZone[r.Zone], ledger.Event{Type: ledger.ReleaseTestUpdated, Zone: r.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "release-tests"}, Data: raw})
		if !errors.Is(err, port.ErrLedgerSeqConflict) {
			return err
		}
	}
	return port.ErrLedgerSeqConflict
}

// RecoverReleaseTests checks existing CI runs and detached script receipts before sending any missing work.
// Ambiguous sends require an explicit retry by the operator.
func (s *Service) RecoverReleaseTests(ctx context.Context) error {
	var failures []error
	if _, rErr := s.ReconcileAllScriptReceipts(ctx); rErr != nil {
		failures = append(failures, fmt.Errorf("reconcile script receipts: %w", rErr))
	}
	rels, err := s.ListReleases(ctx, zone.Secure)
	if err != nil {
		return errors.Join(append(failures, err)...)
	}
	for _, id := range slices.Sorted(maps.Keys(rels)) {
		r := rels[id]
		if s.GetReleaseArchive(r.ReleaseID, zone.Secure, r.Zone).Archived {
			continue
		}
		if r.State.CanDeploy() {
			for _, m := range r.TestSchedule {
				if m.Mode != delivery.MilestoneModeAgentAuto || (m.Status != delivery.MilestoneRunning && m.Status != delivery.MilestonePassed) || m.VerificationCaseID == "" || r.StageBlockedByUpstream(m.StageID) {
					continue
				}
				current, events, err := s.LoadCaseWithEvents(ctx, m.VerificationCaseID)
				if err != nil {
					failures = append(failures, err)
					continue
				}
				save := pendingVerification(events)
				if save == nil || current.State == caseflow.Verified || operatorHold(current, events) != "" {
					continue
				}
				if m.Status == delivery.MilestonePassed {
					if current.VerificationTarget == nil || current.VerificationTarget.CandidateSHA != r.Deployment.CandidateSHA {
						continue
					}
					_, err = s.savePendingVerification(ctx, current, save)
				} else {
					_, _, err = s.RunReleaseAgentVerificationMilestone(ctx, id, m.MilestoneID, false)
				}
				if err != nil {
					failures = append(failures, err)
				}
			}
		}
		if r.State.CanDeploy() && slices.ContainsFunc(r.TestSchedule, func(m delivery.TestMilestone) bool {
			if m.Trigger == "dispatch" {
				return true
			}
			isPending := m.Status == "" || m.Status == delivery.MilestonePending
			if !isPending || (m.StageID != "" && r.StageBlockedByUpstream(m.StageID)) {
				return false
			}
			if strings.TrimSpace(m.Script) != "" {
				return strings.TrimSpace(r.Deployment.CandidateSHA) != ""
			}
			return strings.TrimSpace(m.Workflow) == ""
		}) {
			if err := s.StartReleaseTests(ctx, id, false); err != nil {
				failures = append(failures, fmt.Errorf("%s: %w", id, err))
			}
		}
	}
	return errors.Join(failures...)
}

type UnconfirmedTestRequest struct{ Token, Workflow string }

func (e *UnconfirmedTestRequest) Error() string { return "no new CI run observed for " + e.Workflow }

func buildWorkflowInputVars(r delivery.Release, stage delivery.Project, m delivery.TestMilestone, branch string) map[string]string {
	sha := strings.TrimSpace(r.Deployment.CandidateSHA)
	shortSHA := sha
	if len(shortSHA) > 7 {
		shortSHA = shortSHA[:7]
	}
	stageID := strings.TrimSpace(m.StageID)
	if stageID == "" {
		stageID = stage.ProjectID
	}
	stageName := strings.TrimSpace(stage.Name)
	if stageName == "" {
		stageName = stageID
	}
	env := string(stage.DefaultEnvironment)
	if env == "" {
		env = string(r.Deployment.Environment)
	}
	strategy := string(r.Deployment.Strategy)
	if r.StageStrategies != nil && stageID != "" && r.StageStrategies[stageID] != "" {
		strategy = string(r.StageStrategies[stageID])
	} else if stage.DefaultStrategy != "" && strategy == "" {
		strategy = string(stage.DefaultStrategy)
	}
	repoID := strings.TrimSpace(r.TargetRepoID)
	if repoID == "" {
		repoID = stage.RepoID
	}
	return map[string]string{
		"release_id":       r.ReleaseID,
		"version":          r.Version,
		"title":            r.Title,
		"release_date":     r.ReleaseDate,
		"candidate_sha":    sha,
		"short_sha":        shortSHA,
		"previous_tag":     strings.TrimSpace(r.Deployment.RollbackRef),
		"stage_id":         stageID,
		"stage_name":       stageName,
		"environment":      env,
		"strategy":         strategy,
		"repo_id":          repoID,
		"branch":           strings.TrimSpace(branch),
		"gate_id":          m.MilestoneID,
		"gate_title":       m.Title,
		"test_environment": m.Environment,
		"included_cases":   strings.Join(r.IncludedCases, ","),
		"included_issues":  strings.Join(r.IncludedIssue, ","),
	}
}
