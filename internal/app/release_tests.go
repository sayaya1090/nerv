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

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// ReleaseTestStartOptions controls targeted or forced release verification.
type ReleaseTestStartOptions struct {
	rerunScope         string
	verificationCaseID *string
	StageID            string
	Workflow           string
	MilestoneID        string
	Retry              bool
	Force              bool
	Confirm            []string
}

// StartReleaseTests dispatches only operator-configured workflows. Environment
// targets and stress-test limits belong to the reviewed CI workflow.
func (s *Service) StartReleaseTests(ctx context.Context, id string, retry bool, confirmed ...string) error {
	return s.StartReleaseTestsWithOptions(ctx, id, ReleaseTestStartOptions{
		Retry:   retry,
		Confirm: confirmed,
	})
}

// MilestoneRunner executes one eligible milestone. A runner belongs to one
// StartReleaseTestsWithOptions call so concurrent releases never share CI state.
type MilestoneRunner interface {
	Mode() delivery.MilestoneMode
	Run(context.Context, *Service, *delivery.Release, *delivery.TestMilestone, ReleaseTestStartOptions) (MilestoneRunControl, error)
}

// MilestoneRunControl distinguishes a failed check from a failure of the
// provider or the release snapshot itself.
type MilestoneRunControl uint8

const (
	nextMilestone MilestoneRunControl = iota
	stopMode
	stopRelease
)

type ciAutoRunner struct {
	project    delivery.Project
	report     *delivery.ReleaseCIReport
	dispatched map[string]bool
}
type scriptRunner struct{}
type agentAutoRunner struct{}
type manualRunner struct{}

func (*ciAutoRunner) Mode() delivery.MilestoneMode   { return delivery.MilestoneModeCIAuto }
func (scriptRunner) Mode() delivery.MilestoneMode    { return delivery.MilestoneModeScript }
func (agentAutoRunner) Mode() delivery.MilestoneMode { return delivery.MilestoneModeAgentAuto }
func (manualRunner) Mode() delivery.MilestoneMode    { return delivery.MilestoneModeManual }

type milestoneRegistry struct {
	byMode map[delivery.MilestoneMode]MilestoneRunner
	order  []delivery.MilestoneMode
}

func newMilestoneRegistry(p delivery.Project) milestoneRegistry {
	registry := milestoneRegistry{byMode: make(map[delivery.MilestoneMode]MilestoneRunner)}
	for _, runner := range []MilestoneRunner{
		&ciAutoRunner{project: p, dispatched: make(map[string]bool)},
		scriptRunner{},
		agentAutoRunner{},
		manualRunner{},
	} {
		registry.byMode[runner.Mode()] = runner
		registry.order = append(registry.order, runner.Mode())
	}
	return registry
}

func (opts ReleaseTestStartOptions) matches(r *delivery.Release, m *delivery.TestMilestone) bool {
	return (opts.StageID == "" || opts.StageID == m.StageID) &&
		(opts.MilestoneID == "" || opts.MilestoneID == m.MilestoneID) &&
		(opts.Workflow == "" || opts.Workflow == m.Workflow) &&
		(m.StageID == "" || !r.StageBlockedByUpstream(m.StageID))
}

// Workflow and script bindings predate Mode and can coexist. Only unbound
// checklists use Mode to distinguish agent verification from manual review.
func milestoneModes(m delivery.TestMilestone) []delivery.MilestoneMode {
	var modes []delivery.MilestoneMode
	if m.Workflow != "" && m.Trigger == delivery.TriggerDispatch {
		modes = append(modes, delivery.MilestoneModeCIAuto)
	}
	if strings.TrimSpace(m.Script) != "" {
		modes = append(modes, delivery.MilestoneModeScript)
	}
	if strings.TrimSpace(m.Workflow) == "" && strings.TrimSpace(m.Script) == "" {
		mode := m.Mode
		if !mode.Valid() || mode == delivery.MilestoneModeCIAuto || mode == delivery.MilestoneModeScript {
			mode = delivery.MilestoneModeManual
		}
		modes = append(modes, mode)
	}
	return modes
}

// StartReleaseTestsWithOptions preserves phase order even when the schedule
// interleaves milestones. A workflow filter selects CI dispatches exclusively.
func (s *Service) StartReleaseTestsWithOptions(ctx context.Context, id string, opts ReleaseTestStartOptions) error {
	opts.StageID = strings.TrimSpace(opts.StageID)
	opts.Workflow = strings.TrimSpace(opts.Workflow)
	opts.MilestoneID = strings.TrimSpace(opts.MilestoneID)
	snap, err := s.loadConsistentDeliverySnapshot(ctx)
	if err != nil {
		return err
	}
	r, ok := snap.releases[id]
	if !ok {
		return errors.New("release not found")
	}
	if !s.permits(r.Zone, r.WorkspaceID, port.ReleaseExecution) {
		return ErrCapabilityDenied
	}
	if !r.State.CanDeploy() {
		return ErrReleaseFinalized
	}
	if opts.rerunScope != "" && !slices.ContainsFunc(r.TestSchedule, func(m delivery.TestMilestone) bool {
		return opts.matches(&r, &m) && verificationScope(r, m) == opts.rerunScope && m.Trigger == delivery.TriggerDispatch
	}) {
		return ErrInvalidReleaseState
	}
	p, hasProj := s.GetProject(r.ProjectID, r.Zone)
	projValid := hasProj && p.Zone == r.Zone && p.WorkspaceID == r.WorkspaceID && p.RepoID == r.TargetRepoID
	// Build the phase queues from the initial snapshot. Manual activation
	// reloads its schedule inside the ledger retry loop below.
	queues := make(map[delivery.MilestoneMode][]*delivery.TestMilestone)
	for i := range r.TestSchedule {
		m := &r.TestSchedule[i]
		for _, mode := range milestoneModes(*m) {
			queues[mode] = append(queues[mode], m)
		}
	}
	if !projValid && (len(queues[delivery.MilestoneModeCIAuto]) != 0 || opts.Workflow != "") {
		return errors.New("deployment target unavailable")
	}

	registry := newMilestoneRegistry(p)
	var failures []error
	for _, mode := range registry.order {
		if opts.Workflow != "" && mode != delivery.MilestoneModeCIAuto {
			continue
		}
		runner := registry.byMode[mode]
		if mode == delivery.MilestoneModeManual {
			if err := s.activateUnlockedManualMilestones(ctx, r.ReleaseID, opts, runner); err != nil {
				failures = append(failures, err)
			}
			continue
		}
		for _, m := range queues[mode] {
			if !opts.matches(&r, m) {
				continue
			}
			if mode == delivery.MilestoneModeCIAuto && !s.permits(r.Zone, r.WorkspaceID, port.ConnectorAccess, port.StageExecution) {
				return ErrCapabilityDenied
			}
			control, err := runner.Run(ctx, s, &r, m, opts)
			if control == stopRelease {
				return err
			}
			if err != nil {
				failures = append(failures, err)
			}
			if control == stopMode {
				break
			}
		}
	}
	return errors.Join(failures...)
}

func (scriptRunner) Run(ctx context.Context, s *Service, r *delivery.Release, m *delivery.TestMilestone, opts ReleaseTestStartOptions) (MilestoneRunControl, error) {
	_, err := s.RunReleaseScriptMilestone(ctx, r.ReleaseID, m.MilestoneID, opts.Force || opts.Retry)
	if opts.MilestoneID == "" && errors.Is(err, errSelfDeployPending) {
		return nextMilestone, nil
	}
	return nextMilestone, err
}

func (agentAutoRunner) Run(ctx context.Context, s *Service, r *delivery.Release, m *delivery.TestMilestone, opts ReleaseTestStartOptions) (MilestoneRunControl, error) {
	if !opts.Force && !opts.Retry && m.VerificationCaseID != "" && (m.Status == delivery.MilestoneRunning || m.Status == delivery.MilestonePassed) {
		if operatorCompleted(*m) || s.GetReleaseArchive(r.ReleaseID, r.Zone, r.Zone).Archived {
			return nextMilestone, nil
		}
		return nextMilestone, s.recoverVerification(ctx, *r, *m)
	}
	_, id, err := s.runAgentVerification(ctx, r.ReleaseID, m.MilestoneID, opts.Force || opts.Retry, "", opts.rerunScope)
	if opts.verificationCaseID != nil {
		*opts.verificationCaseID = id
	}
	// A batch can continue other stages while the detached script is running.
	if opts.MilestoneID == "" && errors.Is(err, errSelfDeployPending) {
		return nextMilestone, nil
	}
	return nextMilestone, err
}

func (manualRunner) Run(_ context.Context, _ *Service, _ *delivery.Release, m *delivery.TestMilestone, _ ReleaseTestStartOptions) (MilestoneRunControl, error) {
	if m.Status == "" || m.Status == delivery.MilestonePending {
		m.Status = delivery.MilestoneRunning
	}
	return nextMilestone, nil
}

func (runner *ciAutoRunner) Run(ctx context.Context, s *Service, r *delivery.Release, m *delivery.TestMilestone, opts ReleaseTestStartOptions) (MilestoneRunControl, error) {
	p := runner.project
	retry := opts.Retry || opts.Force
	stageScope := ""
	if len(r.TargetIDs) > 1 {
		stageScope = m.StageID
	}
	dispatchKey := delivery.TestDispatchKey(stageScope, m.Workflow)
	if runner.dispatched[dispatchKey] {
		return nextMilestone, nil
	}
	if p.CIConnector == "" || p.CIConnector != r.Deployment.Connector {
		return stopMode, errors.New("target CI connector mismatch")
	}
	if runner.report == nil {
		var err error
		runner.report, err = s.InspectCommitCI(ctx, *r, r.Deployment.CandidateSHA, r.Zone)
		if err != nil {
			return stopMode, err
		}
		if runner.report == nil || runner.report.Error != "" || runner.report.Connector != p.CIConnector {
			return stopMode, errors.New("candidate CI unavailable for dispatch")
		}
	}
	shared := r.SharedWorkflow(m.StageID, m.Workflow)
	last, hasReceipt := r.TestDispatchFor(m.StageID, m.Workflow)
	needed := false
	previousRun := ""
	for _, check := range runner.report.Checks {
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
			if err := s.recordTestDispatch(ctx, *r, dispatchKey, m.StageID, m.Workflow, last, observed); err != nil {
				return stopRelease, err
			}
			if r.TestDispatches == nil {
				r.TestDispatches = map[string]delivery.TestDispatch{}
			}
			r.TestDispatches[dispatchKey] = observed
			last = observed
		}
		needed = opts.Force || check.Status == delivery.CIStatusMissing || retry && (check.Status == delivery.CIStatusFailed || check.Status == delivery.CIStatusCancelled)
		if !needed && retry && check.Status == delivery.CIStatusPassed {
			projected := *r
			projected.TestSchedule = slices.Clone(r.TestSchedule)
			projected.ProjectCIMilestones(runner.report)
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
		return nextMilestone, nil
	}
	conn, _, _ := s.selectCIConnectorForRelease(ctx, *r, r.Zone)
	target, err := publicationFor(*r)
	if err != nil {
		return nextMilestone, err
	}
	if target.name != "" && target.milestone == m.MilestoneID {
		if _, err := stageDeploymentDependency(*r, *m); err != nil {
			if opts.Force || opts.MilestoneID != "" || opts.Workflow != "" {
				return nextMilestone, err
			}
			// Leave the tag unreserved. Recovery replays the detached receipt
			// before rebuilding the queues on the replacement server.
			return nextMilestone, nil
		}
		if _, ok := conn.(port.ReleaseWorkflowPreflight); target.repo == "" && !ok {
			return nextMilestone, errors.New("태그 발행 직전 검사 지원 커넥터 필요")
		}
	}
	dispatch, ok := conn.(port.ReleaseWorkflowDispatcher)
	if !ok {
		return stopMode, fmt.Errorf("connector %s does not support workflow dispatch", p.CIConnector)
	}
	branch := r.EffectiveReleaseBranch()
	if branch == "" {
		branch = p.DefaultBranch
		if branch == "" {
			branch = s.ResolveDefaultBranchForRepo(p.RepoID)
		}
	}
	if !opts.Force && last.CandidateSHA == r.Deployment.CandidateSHA && last.PreviousRun == previousRun && (!retry || time.Since(last.RequestedAt) < time.Minute) {
		return nextMilestone, nil
	}
	if !opts.Force && last.CandidateSHA == r.Deployment.CandidateSHA && last.PreviousRun == previousRun && last.RunID == "" {
		token := last.RequestedAt.Format(time.RFC3339Nano)
		if !slices.Contains(opts.Confirm, token) {
			return nextMilestone, &UnconfirmedTestRequest{Token: token, Workflow: m.Workflow}
		}
	}
	runDispatch, supportsRun := conn.(port.ReleaseRunDispatcher)
	if shared && !supportsRun {
		return nextMilestone, errors.New("shared workflows require a CI provider that returns run IDs")
	}
	stageProj := p
	if m.StageID != "" {
		if sp, hasSP := s.GetProject(m.StageID, r.Zone); hasSP {
			stageProj = sp
		}
	}
	expandedInputs, expErr := delivery.ExpandWorkflowInputs(m.WorkflowInputs, buildWorkflowInputVars(*r, stageProj, *m, branch))
	if expErr != nil {
		return nextMilestone, expErr
	}
	if err := s.checkReleaseDispatch(ctx, conn, r, m, expandedInputs); err != nil {
		return nextMilestone, err
	}
	receipt := delivery.TestDispatch{State: "sending", CandidateSHA: r.Deployment.CandidateSHA, PreviousRun: previousRun, RequestedAt: time.Now().UTC()}
	if err := s.recordTestDispatch(ctx, *r, dispatchKey, m.StageID, m.Workflow, last, receipt); err != nil {
		return nextMilestone, err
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
	if err := s.recordTestDispatch(ctx, *r, dispatchKey, m.StageID, m.Workflow, receipt, final); err != nil {
		return nextMilestone, errors.Join(sendErr, err)
	}
	if sendErr != nil {
		return nextMilestone, sendErr
	}

	runner.dispatched[dispatchKey] = true
	return nextMilestone, nil
}

// activateUnlockedManualMilestones transitions checkable manual milestones (no CI workflow or script,
// and not blocked by undeployed upstream stages) from pending to running so operators immediately
// see them in the active verification lane as soon as their stage unlocks.
func (s *Service) activateUnlockedManualMilestones(ctx context.Context, releaseID string, opts ReleaseTestStartOptions, runner MilestoneRunner) error {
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
			if !slices.Contains(milestoneModes(*m), runner.Mode()) || !opts.matches(&r, m) {
				continue
			}
			before := m.Status
			if _, err := runner.Run(ctx, s, &r, m, opts); err != nil {
				return err
			}
			changed = changed || before != m.Status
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
		if !ok || !r.State.CanDeploy() || r.Version != plan.Version || r.Deployment.CandidateSHA != plan.Deployment.CandidateSHA || r.Deployment.Connector != plan.Deployment.Connector || curDisp != before || !slices.ContainsFunc(r.TestSchedule, func(m delivery.TestMilestone) bool {
			return m.Workflow == workflow && m.StageID == stage && m.Trigger == delivery.TriggerDispatch
		}) {
			return port.ErrLedgerSeqConflict
		}
		if after.State == "sending" {
			t, err := publicationFor(r)
			if err != nil {
				return err
			}
			for _, m := range r.TestSchedule {
				if m.MilestoneID == t.milestone && m.Workflow == workflow {
					if _, err := stageDeploymentDependency(r, m); err != nil {
						return err
					}
				}
			}
		}
		if !samePublicationScope(r, plan) {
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
		if err := s.recoverVerificationSchedule(ctx, r); err != nil {
			failures = append(failures, err)
		}
		if r.State.CanDeploy() && slices.ContainsFunc(r.TestSchedule, func(m delivery.TestMilestone) bool {
			if m.Trigger == delivery.TriggerDispatch {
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

// Only legacy plans select a GitHub tag check by filename. Other adapters may
// supply a generic preflight independent of the GitHub publication contract.
func (s *Service) checkReleaseDispatch(ctx context.Context, conn port.ExternalConnector, r *delivery.Release, m *delivery.TestMilestone, inputs map[string]string) error {
	preflight, canCheckTag := conn.(port.ReleaseTagPreflight)
	if r.Policy != nil {
		if tag := r.Policy.Tag; tag != nil {
			if err := tag.ValidateSchedule(r.TestSchedule); err != nil {
				return err
			}
			if m.MilestoneID == tag.MilestoneID {
				if !canCheckTag || !strings.EqualFold(conn.Target(), r.Policy.Repo) || r.Policy.Repo == "" {
					return errors.New("approved tag publication connector unavailable")
				}
				if err := s.enforceConnectorOutboundReadPolicy(conn, r.Zone); err != nil {
					return err
				}
				sha := r.Deployment.CandidateSHA
				if r.Version == "" || inputs[tag.VersionInput] != r.Version || !delivery.ValidCommitRevision(sha) || inputs[tag.SHAInput] != sha {
					return errors.New("tag publication inputs must match the release version and candidate")
				}
				return preflight.CheckReleaseTag(ctx, tag.TagName(r.Version), sha)
			}
		}
		if canCheckTag {
			return nil
		}
	}
	if generic, ok := conn.(port.ReleaseWorkflowPreflight); ok {
		if err := s.enforceConnectorOutboundReadPolicy(conn, r.Zone); err != nil {
			return err
		}
		return generic.CheckReleaseWorkflow(ctx, m.Workflow, r.Deployment.CandidateSHA, inputs)
	}
	return nil
}
