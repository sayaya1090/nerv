package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/sayaya1090/nerv/internal/core/work"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/telemetry"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func (e *pactExecutionEnv) cleanupAllCells(cells port.CellProvider) {
	for _, wc := range e.cleanupCells {
		_ = cells.Cleanup(context.Background(), wc)
	}
}

// ExecutePact runs the complete Downhill pipeline across three explicit stages:
//  1. Pre-flight ratification/zone/DAG/decision validation and runtime schema staging (`validateAndPreparePactExecution`)
//  2. Wave-ordered isolated Work & Verify Cell execution (`executePactWaves` -> `runSinglePactTask`)
//  3. Coordinator Integration Cell merge/re-verification (`integrateAndVerifyPactRepos`) and canonical artifact
//     publication + 2-phase Polyrepo branch advance (`publishAndAdvancePactRepos`).
func (s *Service) ExecutePact(ctx context.Context, p pact.Pact, expectedSHA256 string, opts ExecuteOptions) (ExecuteSummary, error) {
	env, schemaDir, err := s.validateAndPreparePactExecution(ctx, p, expectedSHA256, opts)
	if err != nil {
		return ExecuteSummary{}, err
	}
	defer os.RemoveAll(schemaDir)

	pipeRunID := fmt.Sprintf("pipe_%s_%x", p.CaseID, time.Now().UTC().UnixNano())
	execCtx, finishPipelineRun := s.registerActiveRun(ctx, ActiveRunInfo{
		RunID:          pipeRunID,
		CaseID:         p.CaseID,
		TaskID:         "pact_pipeline",
		SeatID:         "coordinator",
		Delegate:       "coordinator",
		Zone:           effectiveVisibilityZone(env.c.Zone, p.Zone),
		Mode:           "pipeline",
		RequestSummary: env.c.Goal,
		RequestPrompt:  fmt.Sprintf("Pact: %s (%d tasks)\nGoal: %s", p.PactID, len(p.Tasks), env.c.Goal),
	})
	defer finishPipelineRun()
	defer env.cleanupAllCells(s.cells)

	env.execCtx = execCtx
	env.isInterruptedCtx = func(stepCtx, parentRunCtx context.Context) bool {
		if ctx.Err() != nil {
			return false
		}
		if errors.Is(execCtx.Err(), context.Canceled) {
			return true
		}
		return stepCtx != nil && errors.Is(stepCtx.Err(), context.Canceled) && parentRunCtx.Err() == nil
	}
	env.isPipelineInterrupted = func() bool {
		return env.isInterruptedCtx(nil, execCtx)
	}

	if env.c.State != caseflow.CellRunning {
		if err := s.appendHillMove(execCtx, p.CaseID, p.Zone, env.c.State, caseflow.CellRunning, "starting downhill execution"); err != nil {
			if env.isPipelineInterrupted() {
				return ExecuteSummary{}, ErrManagerInterrupted
			}
			return ExecuteSummary{}, err
		}
	}
	env.checkpoints = s.loadTaskCheckpoints(execCtx, env.c, env.digest)

	if err := s.executePactWaves(env); err != nil {
		return ExecuteSummary{}, err
	}
	repoOrder, byRepo, discardedSum, discarded, err := s.integrateAndVerifyPactRepos(env)
	if err != nil {
		return ExecuteSummary{}, err
	}
	if discarded {
		return discardedSum, nil
	}
	return s.publishAndAdvancePactRepos(env, repoOrder, byRepo)
}

func (s *Service) validateAndPreparePactExecution(ctx context.Context, p pact.Pact, expectedSHA256 string, opts ExecuteOptions) (*pactExecutionEnv, string, error) {
	if s.cells == nil || s.runners == nil || s.artifacts == nil || len(s.delegates) == 0 {
		return nil, "", ErrEngineNotConfigured
	}
	// SECURITY INVARIANT (Critical #2): always verify p's digest against the persisted pact.ratified event in the Case ledger!
	ledgerSHA, err := s.loadRatifiedPactDigest(ctx, p.CaseID, p.PactID)
	if err != nil {
		return nil, "", err
	}
	digest, err := pact.ComputeSHA256(p)
	if err != nil {
		return nil, "", err
	}
	if digest != ledgerSHA || (expectedSHA256 != "" && digest != expectedSHA256) {
		return nil, "", fmt.Errorf("%w: computed %s vs ledger %s", ErrPactIntegrityMismatch, digest, ledgerSHA)
	}

	c, err := s.LoadCase(ctx, p.CaseID)
	if err != nil {
		return nil, "", err
	}
	if err := s.checkZoneAllowedByTier(p.Zone); err != nil {
		return nil, "", err
	}
	if err := s.checkZoneAllowedByTier(c.Zone); err != nil {
		return nil, "", err
	}
	if err := s.verifyPhaseCPrerequisites(ctx, p, c); err != nil {
		return nil, "", err
	}
	if s.DependencyRemaining(ctx, c) > 0 {
		return nil, "", ErrDependenciesPending
	}
	switch c.State {
	case caseflow.CrestReview, caseflow.CellRunning, caseflow.GateChecking, caseflow.Integrating:
	default:
		return nil, "", fmt.Errorf("%w: current state is %s", ErrInvalidExecutionState, c.State)
	}

	seats, err := s.ListSeats(ctx, zone.Secure)
	if err != nil {
		return nil, "", err
	}
	repoHint := ""
	if len(p.Tasks) > 0 {
		repoHint = seats[p.Tasks[0].Seat].RepoID
	}
	opts.TargetBranch, err = s.caseBranch(ctx, c, repoHint, opts.TargetBranch)
	if err != nil {
		return nil, "", err
	}
	for _, t := range p.Tasks {
		if err := s.checkZoneAllowedByTier(t.Zone); err != nil {
			return nil, "", fmt.Errorf("task %q: %w", t.TaskID, err)
		}
		if st, ok := seats[t.Seat]; ok {
			if err := s.checkZoneAllowedByTier(st.Zone); err != nil {
				return nil, "", fmt.Errorf("seat %q: %w", t.Seat, err)
			}
		}
	}
	taintedMap, err := s.TransitiveTaintedArtifacts(ctx, zone.Secure)
	if err != nil {
		return nil, "", err
	}
	order, err := pact.Validate(p, s.runnerAllow, seats, taintedMap)
	if err != nil {
		return nil, "", err
	}
	if err := s.validatePactTaskRuntimes(p, seats); err != nil {
		return nil, "", err
	}

	// SECURITY INVARIANT (Critical #1): every referenced decision:<id> must be resolved WITH its exact RequiredOption!
	decNodes := make(map[string]pact.DecisionNode, len(p.Decisions))
	for _, dn := range p.Decisions {
		decNodes[dn.DecisionID] = dn
	}
	taskByID := make(map[string]pact.Task, len(p.Tasks))
	for _, t := range p.Tasks {
		taskByID[t.TaskID] = t
		for _, dep := range t.DependsOn {
			if decID, ok := strings.CutPrefix(dep, "decision:"); ok {
				dn, declared := decNodes[decID]
				dec, exists := c.Decisions[decID]
				if !declared || !exists || !dec.Resolved || dec.SelectedOption != dn.RequiredOption {
					gotOpt := ""
					if exists {
						gotOpt = dec.SelectedOption
					}
					return nil, "", fmt.Errorf("%w: task %q requires decision %s=%q (got %q)",
						ErrDecisionNotApproved, t.TaskID, decID, dn.RequiredOption, gotOpt)
				}
			}
		}
	}

	// Prepare temporary read-only JSON schema files inside isolated nerv-runtime-<uid> vault outside Cells
	// so Execute runs cannot read or tamper with verification schemas!
	rtRoot := filepath.Join(os.TempDir(), fmt.Sprintf("nerv-runtime-%d", os.Getuid()))
	if err := os.MkdirAll(rtRoot, 0o700); err != nil {
		return nil, "", err
	}
	schemaDir, err := os.MkdirTemp(rtRoot, "schemas-*")
	if err != nil {
		return nil, "", err
	}
	verdictSchemaPath := filepath.Join(schemaDir, "verdict.schema.json")
	extractSchemaPath := filepath.Join(schemaDir, "extract.schema.json")
	if err := os.WriteFile(verdictSchemaPath, []byte(verdictJSONSchema), 0o600); err != nil {
		_ = os.RemoveAll(schemaDir)
		return nil, "", err
	}
	if err := os.WriteFile(extractSchemaPath, []byte(defaultConsultExtractSchema), 0o600); err != nil {
		_ = os.RemoveAll(schemaDir)
		return nil, "", err
	}

	env := &pactExecutionEnv{
		outerCtx:            ctx,
		p:                   p,
		digest:              digest,
		opts:                opts,
		c:                   c,
		seats:               seats,
		taintedMap:          taintedMap,
		order:               order,
		taskByID:            taskByID,
		verdictSchemaPath:   verdictSchemaPath,
		extractSchemaPath:   extractSchemaPath,
		stateMu:             &sync.Mutex{},
		localScratchBlobs:   make(map[string][]byte),
		localProvenance:     make(map[string][]string),
		untaintedOutputs:    make(map[string]string),
		verifierRotations:   make(map[string]string),
		retriedBySeat:       make(map[string]bool),
		verifiedNotesByTask: make(map[string]string),
		taintedNotesByTask:  make(map[string]bool),
		cumulativeMinutes:   c.Appetite.SpentMinutes,
	}
	return env, schemaDir, nil
}

func (s *Service) resumeTaskFromCheckpoint(runCtx context.Context, p pact.Pact, digest string, task pact.Task, ckpt taskCheckpoint) (waveTaskOutcome, error) {
	if !ckpt.AlreadyPassedInLedger && ckpt.ContestDecisionID != "" {
		if err := s.appendHillMove(runCtx, p.CaseID, p.Zone, caseflow.CellRunning, caseflow.GateChecking, "contest accepted "+task.TaskID); err != nil {
			return waveTaskOutcome{}, err
		}
		accPayload := map[string]any{
			"receipt_id":            fmt.Sprintf("gate_%s_%s_contest_%x", p.CaseID, task.TaskID, time.Now().UTC().UnixNano()),
			"pact_sha256":           digest,
			"scope":                 "task",
			"task_id":               task.TaskID,
			"repo_id":               ckpt.RepoID,
			"base_sha":              ckpt.BaseSHA,
			"head_sha":              ckpt.HeadSHA,
			"untainted_via":         ckpt.UntaintedVia,
			"passed":                true,
			"reason":                "contest_accepted",
			"contest_decision_id":   ckpt.ContestDecisionID,
			"runner_results":        ckpt.RunnerResults,
			"producer_delegate":     ckpt.ProducerDelegate,
			"producer_model_family": ckpt.ProducerModelFamily,
			"verifier_delegate":     ckpt.VerifierDelegate,
			"verifier_model_family": ckpt.VerifierModelFamily,
			"local_outputs":         ckpt.LocalOutputs,
			"local_provenance":      ckpt.LocalProvenance,
			"pending_publishes":     ckpt.PendingPublishes,
		}
		accBytes, _ := json.Marshal(accPayload)
		if _, err := s.store.AppendCase(runCtx, p.CaseID, ledger.Event{
			Type: ledger.GateEvaluated, CaseID: p.CaseID, Zone: p.Zone,
			Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: accBytes,
		}); err != nil {
			return waveTaskOutcome{}, err
		}
	}
	out := waveTaskOutcome{
		task:       task,
		resumed:    true,
		localBlobs: ckpt.LocalOutputs,
		localProv:  ckpt.LocalProvenance,
		untainted:  make(map[string]string),
		publishes:  ckpt.PendingPublishes,
	}
	if ckpt.UntaintedVia != "" {
		for _, locOut := range task.LocalOutputs {
			out.untainted[locOut] = ckpt.UntaintedVia
		}
	}
	if task.Mode == pact.ModeCellExecute && task.Zone == zone.Secure && ckpt.HeadSHA != "" {
		restoredCell := port.Cell{
			ID:         "resumed-" + task.TaskID,
			Kind:       port.CellWork,
			Zone:       zone.Secure,
			RepoID:     ckpt.RepoID,
			BaseSHA:    ckpt.BaseSHA,
			HeadSHA:    ckpt.HeadSHA,
			RepoBacked: true,
		}
		out.workCell = &restoredCell
	}
	return out, nil
}

type resolvedTaskDelegates struct {
	activeDelegateName string
	prodDel            port.DelegateAdapter
	verDel             port.DelegateAdapter
	sameModel          bool
	rotatedVerifier    string
}

func (s *Service) resolveTaskDelegates(runCtx context.Context, p pact.Pact, c *caseflow.Case, task pact.Task, seat archetype.Seat, opts ExecuteOptions) (resolvedTaskDelegates, error) {
	activeDelegateName := task.Delegate
	if seat.Delegate != "" && seat.Delegate != task.Delegate {
		activeDelegateName = seat.Delegate
	}
	if failDec, hasFailDec := c.Decisions[fmt.Sprintf("dec_failover_%s_%s", p.CaseID, task.TaskID)]; hasFailDec && failDec.Resolved {
		if newDel, ok := strings.CutPrefix(failDec.SelectedOption, "failover_"); ok && newDel != "" {
			activeDelegateName = newDel
		}
	}
	prodDel, ok := s.delegates[activeDelegateName]
	if !ok {
		return resolvedTaskDelegates{}, fmt.Errorf("delegate %q is not registered", activeDelegateName)
	}
	if err := s.validateTaskDelegateForSeat(task, seat, activeDelegateName); err != nil {
		return resolvedTaskDelegates{}, err
	}

	explicitVer := opts.VerifierByTask[task.TaskID]
	if verFailDec, hasVerFail := c.Decisions[fmt.Sprintf("dec_verifier_failover_%s_%s", p.CaseID, task.TaskID)]; hasVerFail && verFailDec.Resolved {
		if newVer, ok := strings.CutPrefix(verFailDec.SelectedOption, "failover_"); ok && newVer != "" {
			explicitVer = newVer
		}
	}
	verName := explicitVer
	if verName == "" {
		verName = opts.DefaultVerifier
	}
	verDel, ok := s.delegates[verName]
	if !ok {
		return resolvedTaskDelegates{}, fmt.Errorf("verifier delegate %q is not registered", verName)
	}

	var rotatedVerifier string
	sameModel := prodDel.ModelFamily() == verDel.ModelFamily()
	if sameModel && !opts.AllowSameModelVerify {
		canAutoRotate := explicitVer == "" && (activeDelegateName != task.Delegate || opts.AutoRotateVerifier)
		if canAutoRotate {
			if alt, found := s.pickCrossModelVerifier(runCtx, task.Zone, prodDel.ModelFamily()); found {
				verDel = alt
				sameModel = false
				rotatedVerifier = alt.Name()
			}
		}
		if sameModel {
			return resolvedTaskDelegates{}, fmt.Errorf("%w: producer=%s(%s) verifier=%s(%s)",
				ErrSameModelForbidden, prodDel.Name(), prodDel.ModelFamily(), verDel.Name(), verDel.ModelFamily())
		}
	}
	return resolvedTaskDelegates{
		activeDelegateName: activeDelegateName,
		prodDel:            prodDel,
		verDel:             verDel,
		sameModel:          sameModel,
		rotatedVerifier:    rotatedVerifier,
	}, nil
}

func (s *Service) auditTaskHubInputs(runCtx context.Context, p pact.Pact, task pact.Task, taintedMap map[string]bool) (bool, error) {
	taskSawExternalInput := task.Zone == zone.Open
	for _, inURI := range task.HubInputs {
		if taintedMap[inURI] {
			taskSawExternalInput = true
		}
		if rec, found, lErr := s.artifacts.Lookup(runCtx, task.Zone, inURI); lErr != nil {
			return false, lErr
		} else if found {
			if rec.OriginZone == zone.Open || rec.ExternalSourced {
				taskSawExternalInput = true
			}
			if rec.OriginZone == zone.Open && task.Zone == zone.Secure {
				via := ""
				if task.Mode == pact.ModeConsultExtractOnly && hasStrictExtractRunner(task) {
					via = "pending_strict_extract"
				}
				readBytes, _ := json.Marshal(map[string]any{
					"artifact_uri":  rec.ArtifactURI,
					"version":       rec.Version,
					"sha256":        rec.SHA256,
					"origin_zone":   rec.OriginZone,
					"reader_seat":   task.Seat,
					"case_id":       p.CaseID,
					"task_id":       task.TaskID,
					"untainted_via": via,
				})
				if _, err := s.store.AppendGlobal(runCtx, zone.Secure, ledger.Event{
					Type: ledger.ArtifactRead, CaseID: p.CaseID, Zone: zone.Secure,
					Actor: ledger.Actor{Kind: "seat", ID: task.Seat}, Data: readBytes,
				}); err != nil {
					return false, err
				}
			}
		}
	}
	return taskSawExternalInput, nil
}

func (s *Service) runSinglePactTask(env *pactExecutionEnv, runCtx context.Context, task pact.Task) (waveTaskOutcome, error) {
	p := env.p
	c := env.c
	opts := env.opts
	digest := env.digest
	seats := env.seats
	taintedMap := env.taintedMap
	checkpoints := env.checkpoints
	verdictSchemaPath := env.verdictSchemaPath
	extractSchemaPath := env.extractSchemaPath
	isInterruptedCtx := env.isInterruptedCtx
	stateMu := env.stateMu
	localScratchBlobs := env.localScratchBlobs
	localProvenance := env.localProvenance
	untaintedOutputs := env.untaintedOutputs

	seat := seats[task.Seat]
	repoID := effectiveTaskRepoID(task, seat)
	if err := s.validateManagedFolderRepo(seat, repoID); err != nil {
		return waveTaskOutcome{}, err
	}

	// 0. Idempotent Checkpoint Resume: restore outputs/commit SHA without re-running the Delegate.
	if ckpt, ok := checkpoints[task.TaskID]; ok {
		return s.resumeTaskFromCheckpoint(runCtx, p, digest, task, ckpt)
	}

	// 1. Resolve producer & cross-model verifier delegates (with seat hot-swap/failover/auto-rotation).
	delRes, err := s.resolveTaskDelegates(runCtx, p, c, task, seat, opts)
	if err != nil {
		return waveTaskOutcome{}, err
	}
	activeDelegateName := delRes.activeDelegateName
	prodDel := delRes.prodDel
	verDel := delRes.verDel
	sameModel := delRes.sameModel
	rotatedVerifier := delRes.rotatedVerifier

	// 2. Audit cross-zone (open -> secure) artifact reads and taint provenance.
	taskSawExternalInput, err := s.auditTaskHubInputs(runCtx, p, task, taintedMap)
	if err != nil {
		return waveTaskOutcome{}, err
	}

	rawSessionID := strings.TrimSpace(task.SessionID)
	if rawSessionID == "" {
		rawSessionID = strings.TrimSpace(opts.DefaultSessionID)
	}
	effectiveSessionID, sErr := s.caseRunSession(runCtx, rawSessionID, c, seat)
	if sErr != nil {
		return waveTaskOutcome{}, sErr
	}
	task.SessionID = effectiveSessionID

	baseSessionCtx := s.BuildSeatSessionContext(seat.Zone, seat.SeatID, effectiveSessionID)
	combineRecall := func(steerPrompt string) string {
		var parts []string
		if inst := strings.TrimSpace(seat.Instructions); inst != "" {
			parts = append(parts, inst)
		}
		if sp := strings.TrimSpace(steerPrompt); sp != "" {
			parts = append(parts, sp)
		}
		if sc := strings.TrimSpace(baseSessionCtx); sc != "" {
			parts = append(parts, sc)
		}
		return strings.Join(parts, "\n\n")
	}

	maxAttempts := task.Budget.MaxRetries + 1
	if maxAttempts < 1 {
		maxAttempts = 1
	}

	if task.FanOut > 1 {
		return s.runCompetitiveFanOutTask(
			runCtx, isInterruptedCtx, p, digest, task, seat, repoID, prodDel, verDel, opts,
			verdictSchemaPath, extractSchemaPath, combineRecall(""), taintedMap,
			stateMu, localScratchBlobs, localProvenance, untaintedOutputs, taskSawExternalInput,
		)
	}

	// Pre-flight check: short-circuit immediately if assigned delegate is already offline/exhausted.
	if existingFleet, fErr := s.ListDelegateStatuses(runCtx, task.Zone); fErr == nil {
		for _, ds := range existingFleet {
			if ds.Delegate == activeDelegateName && ds.Zone == task.Zone && !ds.State.CanAcceptNewWork() && ds.State != telemetry.StateRateLimited {
				tCopy := task
				tCopy.Delegate = activeDelegateName
				return waveTaskOutcome{}, s.escalateDelegateFailover(runCtx, p, tCopy, seat.EndpointProfile, seat.Model, prodDel.ModelFamily(), telemetry.FailureClassification{
					State:                 ds.State,
					RetryableSameDelegate: false,
					RecoveryHint:          ds.RecoveryHint,
				}, ds.LastError)
			}
		}
	}

	var previousRunID string
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		workCell, err := s.createTaskWorkCell(runCtx, repoID, p.CaseID, task.TaskID, task.Zone, opts.TargetBranch)
		if err != nil {
			return waveTaskOutcome{}, err
		}

		staged, stageErr := s.stageTaskCellInputs(runCtx, workCell.Path, task, taintedMap, stateMu, localScratchBlobs, localProvenance, untaintedOutputs, true)
		if stageErr != nil {
			_ = s.cells.Cleanup(runCtx, workCell)
			return waveTaskOutcome{}, stageErr
		}
		if staged.sawExternal {
			taskSawExternalInput = true
		}
		stagedInputSummary := staged.summary

		protectedBefore := snapshotProtectedCellPaths(workCell.Path)
		if !task.AllowProtectedPaths && hasProtectedSnapshotError(protectedBefore) {
			_ = s.cells.Cleanup(runCtx, workCell)
			return waveTaskOutcome{}, fmt.Errorf("%w: failed to snapshot protected cell paths before task %s", ErrProtectedPathTampered, task.TaskID)
		}

		var runID string
		var runOut port.RunOutput
		modeLabel := "execute"
		if task.Mode == pact.ModeConsultExtractOnly {
			modeLabel = "consult_extract"
		}
		reqSummary := strings.TrimSpace(task.Handoff.AnswerAs)
		if reqSummary == "" {
			reqSummary = task.TaskID
		}
		ownedRunIDs := make(map[string]struct{})
		defer s.releaseSteeringLoopRuns(ownedRunIDs)
		for nudgeTurn := 0; ; nudgeTurn++ {
			runID = fmt.Sprintf("%s-%s-try%d", p.CaseID, task.TaskID, attempt)
			if nudgeTurn > 0 {
				runID = fmt.Sprintf("%s-%s-try%d-n%d", p.CaseID, task.TaskID, attempt, nudgeTurn)
			}
			ownedRunIDs[runID] = struct{}{}
			s.registerSteeringLoopRun(runID)
			claimedSteer, _ := s.claimPendingCaseSteering(p.CaseID, seat.Zone, seat.SeatID, effectiveSessionID, runID, ownedRunIDs)
			turnRecallPrompt := combineRecall(claimedSteer)
			var reqPromptLines []string
			reqPromptLines = append(reqPromptLines, fmt.Sprintf("Task: %s (seat=%s, mode=%s)", task.TaskID, task.Seat, task.Mode))
			if task.Handoff.AnswerAs != "" {
				reqPromptLines = append(reqPromptLines, "AnswerAs: "+task.Handoff.AnswerAs)
			}
			if task.Handoff.SoThat != "" {
				reqPromptLines = append(reqPromptLines, "SoThat: "+task.Handoff.SoThat)
			}
			if len(task.NonGoals) > 0 {
				reqPromptLines = append(reqPromptLines, "NonGoals: "+strings.Join(task.NonGoals, "; "))
			}
			if len(stagedInputSummary) > 0 {
				reqPromptLines = append(reqPromptLines, "Inputs: "+strings.Join(stagedInputSummary, ", "))
			}
			if strings.TrimSpace(turnRecallPrompt) != "" {
				reqPromptLines = append(reqPromptLines, strings.TrimSpace(turnRecallPrompt))
			}
			reqPromptText := strings.Join(reqPromptLines, "\n")

			seatEP, epErr := s.resolveSeatEndpoint(task.Zone, seat.EndpointProfile)
			if epErr != nil {
				_ = s.cells.Cleanup(runCtx, workCell)
				return waveTaskOutcome{}, epErr
			}
			consultPrompt := ""
			if task.Mode == pact.ModeConsultExtractOnly {
				consultPrompt = fmt.Sprintf("Task %s (%s)\nInputs: %s\nAnswerAs: %s\nNonGoals: %s",
					task.TaskID, task.Seat, strings.Join(stagedInputSummary, ", "),
					task.Handoff.AnswerAs, strings.Join(task.NonGoals, "; "))
				if turnRecallPrompt != "" {
					consultPrompt += "\n\n" + turnRecallPrompt
				}
			}

			kind := work.Start
			if nudgeTurn > 0 {
				kind = work.Resume
			} else if attempt > 1 {
				kind = work.Retry
			}
			prior := previousRunID
			previousRunID = runID
			turnRes := s.runPactProducerTurn(pactProducerTurnParams{
				attempt: kind, previousRunID: prior,
				runCtx:            runCtx,
				isInterrupted:     isInterruptedCtx,
				p:                 p,
				task:              task,
				seat:              seat,
				sessionID:         effectiveSessionID,
				prodDel:           prodDel,
				delegateName:      activeDelegateName,
				workCellPath:      workCell.Path,
				runID:             runID,
				modeLabel:         modeLabel,
				reqSummary:        reqSummary,
				reqPromptText:     reqPromptText,
				consultPrompt:     consultPrompt,
				recallPrompt:      turnRecallPrompt,
				extractSchemaPath: extractSchemaPath,
				seatEP:            seatEP,
				includeOnQuestion: true,
			})
			if turnRes.setupErr != nil {
				_ = s.cells.Cleanup(runCtx, workCell)
				return waveTaskOutcome{}, turnRes.setupErr
			}
			accumulateRunOutput(&runOut, turnRes.turnOut)

			if turnRes.interrupted {
				_ = s.cells.Cleanup(context.Background(), workCell)
				return waveTaskOutcome{}, ErrManagerInterrupted
			}
			if turnRes.runErr != nil {
				_ = s.cells.Cleanup(runCtx, workCell)
				if runCtx.Err() != nil {
					return waveTaskOutcome{}, runCtx.Err()
				}
				cls := telemetry.ClassifyDelegateError(turnRes.runErr.Error())
				if !cls.RetryableSameDelegate {
					tCopy := task
					tCopy.Delegate = activeDelegateName
					return waveTaskOutcome{}, s.escalateDelegateFailover(runCtx, p, tCopy, seat.EndpointProfile, seat.Model, prodDel.ModelFamily(), cls, turnRes.runErr.Error())
				}
				return waveTaskOutcome{}, turnRes.runErr
			}
			if !runOut.NeedsUserInput && nudgeTurn < maxFollowUpNudgeTurns && s.hasPendingCaseSteering(p.CaseID, seat.Zone, seat.SeatID, effectiveSessionID, ownedRunIDs) {
				continue
			}
			break
		}
		s.releaseSteeringLoopRuns(ownedRunIDs)

		if !task.AllowProtectedPaths {
			if tampered := diffProtectedCellPaths(workCell.Path, protectedBefore); len(tampered) > 0 {
				_ = s.cells.Cleanup(runCtx, workCell)
				s.appendProtectedPathTamperGateEvent(runCtx, p, task.TaskID, prodDel.Name(), tampered)
				return waveTaskOutcome{}, fmt.Errorf("%w: task %s modified %s", ErrProtectedPathTampered, task.TaskID, strings.Join(tampered, ", "))
			}
		}

		if task.Mode == pact.ModeCellExecute && workCell.RepoBacked {
			_ = os.RemoveAll(filepath.Join(workCell.Path, "scratch"))
			workCell, _, err = s.cells.CommitWorkCell(runCtx, workCell, fmt.Sprintf("nerv(%s): %s", p.CaseID, task.TaskID))
			if err != nil {
				_ = s.cells.Cleanup(runCtx, workCell)
				return waveTaskOutcome{}, err
			}
		}

		if err := s.appendHillMove(runCtx, p.CaseID, p.Zone, caseflow.CellRunning, caseflow.GateChecking, "verifying "+task.TaskID); err != nil {
			_ = s.cells.Cleanup(runCtx, workCell)
			return waveTaskOutcome{}, err
		}

		verifyCell, err := s.cells.CreateVerifyCell(runCtx, workCell)
		if err != nil {
			_ = s.cells.Cleanup(runCtx, workCell)
			return waveTaskOutcome{}, err
		}

		runnerRes, runCheckErr := s.runners.RunTaskChecks(runCtx, verifyCell.Path, task)
		if isInterruptedCtx(nil, runCtx) {
			_ = s.cells.Cleanup(context.Background(), verifyCell)
			_ = s.cells.Cleanup(context.Background(), workCell)
			return waveTaskOutcome{}, ErrManagerInterrupted
		}
		if runCtx.Err() != nil {
			_ = s.cells.Cleanup(context.Background(), verifyCell)
			_ = s.cells.Cleanup(context.Background(), workCell)
			return waveTaskOutcome{}, runCtx.Err()
		}
		allRunnersPassed, passedNames := evaluateTaskRunnerResults(runnerRes, len(task.VerifyCmds), runCheckErr)

		var verOut, verOut2 port.RunOutput
		var verDel2 port.DelegateAdapter
		var ver1Passed, ver2Passed bool
		var verFailureReason string
		verifierPassed := false
		isQuorumSplit := false
		if allRunnersPassed {
			verEP := s.defaultZoneEndpoint(task.Zone)
			var verInterrupted bool
			verOut, verInterrupted, err = s.runPactVerifierTurn(
				runCtx, isInterruptedCtx, p, task, seat.SeatID, verDel,
				runID+"-verify", fmt.Sprintf("검증 관문 심사 (%s)", task.TaskID),
				fmt.Sprintf("Verify task %s output and runner logs", task.TaskID),
				verifyCell.Path, verdictSchemaPath, verEP,
			)
			if verInterrupted {
				_ = s.cells.Cleanup(context.Background(), verifyCell)
				_ = s.cells.Cleanup(context.Background(), workCell)
				return waveTaskOutcome{}, ErrManagerInterrupted
			}
			if runCtx.Err() != nil {
				_ = s.cells.Cleanup(context.Background(), verifyCell)
				_ = s.cells.Cleanup(context.Background(), workCell)
				return waveTaskOutcome{}, runCtx.Err()
			}
			ver1Valid := err == nil && verOut.Verdict != nil
			ver1Passed = ver1Valid && verOut.Verdict.Passed
			if err != nil {
				if cls := telemetry.ClassifyDelegateError(err.Error()); !cls.RetryableSameDelegate {
					_ = s.cells.Cleanup(context.Background(), verifyCell)
					_ = s.cells.Cleanup(context.Background(), workCell)
					return waveTaskOutcome{}, s.escalateVerifierFailover(
						runCtx, p, task, 1, verDel.Name(), verDel.ModelFamily(), prodDel.ModelFamily(),
						opts.AllowSameModelVerify, []string{prodDel.Name()}, cls, err.Error(),
					)
				}
				verFailureReason = "verifier_error"
			} else if !ver1Valid {
				verFailureReason = "verifier_missing_verdict"
			}
			if task.VerifyQuorum == 2 {
				var err2 error
				if ver2FailDec, hasV2Fail := c.Decisions[fmt.Sprintf("dec_verifier2_failover_%s_%s", p.CaseID, task.TaskID)]; hasV2Fail && ver2FailDec.Resolved {
					if newVer2, ok := strings.CutPrefix(ver2FailDec.SelectedOption, "failover_"); ok && newVer2 != "" {
						cand2, ok2 := s.delegates[newVer2]
						if !ok2 {
							err2 = fmt.Errorf("second verifier delegate %q is not registered", newVer2)
						} else if cand2.Name() == verDel.Name() || (!opts.AllowSameModelVerify && cand2.ModelFamily() == prodDel.ModelFamily()) {
							err2 = fmt.Errorf("%w: second verifier=%s(%s) conflicts with producer=%s(%s) or first verifier=%s",
								ErrSameModelForbidden, cand2.Name(), cand2.ModelFamily(), prodDel.Name(), prodDel.ModelFamily(), verDel.Name())
						} else {
							verDel2 = cand2
						}
					}
				}
				if verDel2 == nil && err2 == nil {
					verDel2, err2 = s.selectSecondVerifier(prodDel, verDel)
				}
				if err2 != nil {
					_ = s.cells.Cleanup(context.Background(), verifyCell)
					_ = s.cells.Cleanup(context.Background(), workCell)
					return waveTaskOutcome{}, err2
				}
				verifyCell2, vc2Err := s.cells.CreateVerifyCell(runCtx, workCell)
				if vc2Err != nil {
					_ = s.cells.Cleanup(context.Background(), verifyCell)
					_ = s.cells.Cleanup(context.Background(), workCell)
					return waveTaskOutcome{}, vc2Err
				}
				var ver2Interrupted bool
				var v2Err error
				verOut2, ver2Interrupted, v2Err = s.runPactVerifierTurn(
					runCtx, isInterruptedCtx, p, task, seat.SeatID, verDel2,
					runID+"-verify2", fmt.Sprintf("검증 관문 2차 심사 (%s)", task.TaskID),
					fmt.Sprintf("Verify task %s output and runner logs (quorum reviewer 2)", task.TaskID),
					verifyCell2.Path, verdictSchemaPath, verEP,
				)
				_ = s.cells.Cleanup(context.Background(), verifyCell2)
				if ver2Interrupted {
					_ = s.cells.Cleanup(context.Background(), verifyCell)
					_ = s.cells.Cleanup(context.Background(), workCell)
					return waveTaskOutcome{}, ErrManagerInterrupted
				}
				if runCtx.Err() != nil {
					_ = s.cells.Cleanup(context.Background(), verifyCell)
					_ = s.cells.Cleanup(context.Background(), workCell)
					return waveTaskOutcome{}, runCtx.Err()
				}
				ver2Valid := v2Err == nil && verOut2.Verdict != nil
				ver2Passed = ver2Valid && verOut2.Verdict.Passed
				if v2Err != nil {
					if cls := telemetry.ClassifyDelegateError(v2Err.Error()); !cls.RetryableSameDelegate {
						_ = s.cells.Cleanup(context.Background(), verifyCell)
						_ = s.cells.Cleanup(context.Background(), workCell)
						return waveTaskOutcome{}, s.escalateVerifierFailover(
							runCtx, p, task, 2, verDel2.Name(), verDel2.ModelFamily(), prodDel.ModelFamily(),
							opts.AllowSameModelVerify, []string{prodDel.Name(), verDel.Name()}, cls, v2Err.Error(),
						)
					}
					verFailureReason = "second_verifier_error"
				} else if !ver2Valid && verFailureReason == "" {
					verFailureReason = "second_verifier_missing_verdict"
				}
				if ver1Valid && ver2Valid {
					if ver1Passed && ver2Passed {
						verifierPassed = true
					} else if ver1Passed != ver2Passed {
						isQuorumSplit = true
					}
				}
			} else if ver1Valid && ver1Passed {
				verifierPassed = true
			}
		}
		_ = s.cells.Cleanup(context.Background(), verifyCell)

		receiptID := fmt.Sprintf("gate_%s_%s_%x", p.CaseID, task.TaskID, time.Now().UTC().UnixNano())
		var untaintedVia string
		if allRunnersPassed && (verifierPassed || isQuorumSplit) && task.Mode == pact.ModeConsultExtractOnly && hasStrictExtractRunner(task) {
			untaintedVia = zone.UntaintStrictExtractPrefix + receiptID
		}

		verSummary := ""
		if !taskSawExternalInput && verOut.Verdict != nil && strings.TrimSpace(verOut.Verdict.Summary) != "" {
			verSummary = strings.TrimSpace(verOut.Verdict.Summary)
		}
		out := waveTaskOutcome{
			task:         task,
			rotatedVer:   rotatedVerifier,
			verifiedNote: fmt.Sprintf("gates=[%s] verdict=%s (%s)", strings.Join(passedNames, ","), verSummary, task.Handoff.AnswerAs),
			noteTainted:  taskSawExternalInput,
			firstPass:    attempt == 1,
			minutesUsed:  int((runOut.DurationMS + 59999) / 60000),
			localBlobs:   make(map[string][]byte),
			localProv:    make(map[string][]string),
			untainted:    make(map[string]string),
		}

		if allRunnersPassed && (verifierPassed || isQuorumSplit) {
			stateMu.Lock()
			combinedLineage := combineLineage(task.HubInputs, task.LocalInputs, localProvenance, untaintedOutputs)
			stateMu.Unlock()

			for _, locOut := range task.LocalOutputs {
				b, rErr := os.ReadFile(filepath.Join(workCell.Path, filepath.FromSlash(locOut)))
				if rErr == nil {
					out.localBlobs[locOut] = b
				}
				if untaintedVia != "" {
					out.untainted[locOut] = untaintedVia
				}
				out.localProv[locOut] = combinedLineage
			}
			recVerDel := verDel
			if isQuorumSplit && ver2Passed && verDel2 != nil {
				recVerDel = verDel2
			}
			out.publishes = collectTaskPublishArtifacts(
				workCell.Path, p, task, seat, receiptID, untaintedVia,
				combinedLineage, passedNames, prodDel, recVerDel, sameModel,
			)
		}

		cellBytes := buildCellCompletedPayload(task, prodDel, runOut, untaintedVia, 0)

		if isQuorumSplit {
			decID := fmt.Sprintf("dec_contest_%s_%s", p.CaseID, task.TaskID)
			if _, exists := c.Decisions[decID]; exists {
				for seq := 2; ; seq++ {
					cand := fmt.Sprintf("dec_contest_%s_%s_%d", p.CaseID, task.TaskID, seq)
					if _, taken := c.Decisions[cand]; !taken {
						decID = cand
						break
					}
				}
			}
			candSHA := computeCandidateOutputSHA256(digest, task.TaskID, workCell, out.localBlobs, out.publishes)
			splitGateBytes := buildQuorumSplitGatePayload(
				receiptID, digest, task.TaskID, workCell, untaintedVia, decID, candSHA,
				runnerRes, prodDel, verDel, verDel2, sameModel,
				out.localBlobs, out.localProv, out.publishes, 0,
			)
			if _, err := s.store.AppendCase(runCtx, p.CaseID,
				ledger.Event{Type: ledger.CellCompleted, CaseID: p.CaseID, Zone: p.Zone, Actor: ledger.Actor{Kind: "seat", ID: task.Seat}, Data: cellBytes},
				ledger.Event{Type: ledger.GateEvaluated, CaseID: p.CaseID, Zone: p.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: splitGateBytes},
			); err != nil {
				_ = s.cells.Cleanup(runCtx, workCell)
				return waveTaskOutcome{}, err
			}
			splitErr := s.escalateVerifySplitContest(runCtx, p, task, decID, candSHA, verDel, verOut, ver1Passed, verDel2, verOut2, ver2Passed)
			_ = s.cells.Cleanup(runCtx, workCell)
			return waveTaskOutcome{}, splitErr
		}

		var citations []string
		if verOut.Verdict != nil {
			citations = verOut.Verdict.Citations
		}
		gatePayload := map[string]any{
			"receipt_id":            receiptID,
			"pact_sha256":           digest,
			"scope":                 "task",
			"task_id":               task.TaskID,
			"repo_id":               workCell.RepoID,
			"base_sha":              workCell.BaseSHA,
			"head_sha":              workCell.HeadSHA,
			"untainted_via":         untaintedVia,
			"passed":                allRunnersPassed && verifierPassed,
			"runner_results":        runnerRes,
			"producer_delegate":     prodDel.Name(),
			"producer_model_family": prodDel.ModelFamily(),
			"verifier_delegate":     verDel.Name(),
			"verifier_model_family": verDel.ModelFamily(),
			"same_model_verified":   sameModel,
			"citations":             citations,
		}
		if verFailureReason != "" {
			gatePayload["reason"] = verFailureReason
		}
		if allRunnersPassed && verifierPassed {
			gatePayload["local_outputs"] = out.localBlobs
			gatePayload["local_provenance"] = out.localProv
			gatePayload["pending_publishes"] = out.publishes
		}
		gateBytes, _ := json.Marshal(gatePayload)
		if _, err := s.store.AppendCase(runCtx, p.CaseID,
			ledger.Event{Type: ledger.CellCompleted, CaseID: p.CaseID, Zone: p.Zone, Actor: ledger.Actor{Kind: "seat", ID: task.Seat}, Data: cellBytes},
			ledger.Event{Type: ledger.GateEvaluated, CaseID: p.CaseID, Zone: p.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: gateBytes},
		); err != nil {
			_ = s.cells.Cleanup(runCtx, workCell)
			return waveTaskOutcome{}, err
		}

		if allRunnersPassed && verifierPassed {
			if task.Mode == pact.ModeCellExecute && workCell.RepoBacked {
				wcCopy := workCell
				out.workCell = &wcCopy
				out.cleanupCell = &wcCopy
			} else {
				_ = s.cells.Cleanup(runCtx, workCell)
			}
			return out, nil
		}

		_ = s.cells.Cleanup(runCtx, workCell)
		if attempt < maxAttempts {
			if err := s.appendHillMove(runCtx, p.CaseID, p.Zone, caseflow.GateChecking, caseflow.CellRunning, "retrying "+task.TaskID); err != nil {
				return waveTaskOutcome{}, err
			}
		}
	}

	dec := caseflow.DecisionItem{
		DecisionID:       fmt.Sprintf("dec_retry_%s_%s", p.CaseID, task.TaskID),
		CaseID:           p.CaseID,
		Kind:             caseflow.KindRetriesExhausted,
		BlockingCase:     true,
		Headline:         fmt.Sprintf("태스크 %s 검증 관문 재시도 한도(%d회) 소진", task.TaskID, task.Budget.MaxRetries),
		BlockingImpact:   "관리자 개입 전까지 통합 병합 진행 중단",
		TriedAndEvidence: []string{fmt.Sprintf("%d회 실행 및 Verify Cell 검사 실패", maxAttempts)},
		Options: []caseflow.DecisionOption{
			{OptionID: "retry_once", Label: "1회 추가 재시도 허용", ExpectedOutcome: "CellRunning으로 복귀", Risk: "추가 토큰 소비"},
		},
		ApproveOptions: []string{"retry_once"},
		SystemActions:  []string{"defer", "abort_case"},
		Recommendation: "retry_once",
	}
	decBytes, _ := json.Marshal(dec)
	mvBytes, _ := json.Marshal(hillMovedPayload{
		From: caseflow.GateChecking, To: caseflow.BlockedOnDecision, ResumeTarget: caseflow.CellRunning, Reason: "retries exhausted",
	})
	if _, err := s.store.AppendCase(runCtx, p.CaseID,
		ledger.Event{Type: ledger.DecisionRequested, CaseID: p.CaseID, Zone: p.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: decBytes},
		ledger.Event{Type: ledger.HillMoved, CaseID: p.CaseID, Zone: p.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: mvBytes},
	); err != nil {
		return waveTaskOutcome{}, err
	}
	return waveTaskOutcome{}, fmt.Errorf("%w: %s", ErrTaskRetriesExhausted, task.TaskID)
}

func (s *Service) executePactWaves(env *pactExecutionEnv) error {
	p := env.p
	c := env.c
	opts := env.opts
	execCtx := env.execCtx
	isPipelineInterrupted := env.isPipelineInterrupted

	waves := buildTopologicalWaves(env.order, env.taskByID)
	for _, wave := range waves {
		if isPipelineInterrupted() {
			return ErrManagerInterrupted
		}
		outcomes := make([]waveTaskOutcome, len(wave))
		if len(wave) == 1 || opts.MaxParallelCells <= 1 {
			for i, tid := range wave {
				out, err := s.runSinglePactTask(env, execCtx, env.taskByID[tid])
				if err != nil {
					if isPipelineInterrupted() {
						return ErrManagerInterrupted
					}
					return err
				}
				outcomes[i] = out
			}
		} else {
			waveCtx, cancelWave := context.WithCancel(execCtx)
			sem := make(chan struct{}, opts.MaxParallelCells)
			errs := make([]error, len(wave))
			var wg sync.WaitGroup
			wg.Add(len(wave))
			for i, tid := range wave {
				go func(idx int, task pact.Task) {
					defer wg.Done()
					select {
					case sem <- struct{}{}:
						defer func() { <-sem }()
					case <-waveCtx.Done():
						errs[idx] = waveCtx.Err()
						return
					}
					out, err := s.runSinglePactTask(env, waveCtx, task)
					if err != nil {
						errs[idx] = err
						cancelWave()
						return
					}
					outcomes[idx] = out
				}(i, env.taskByID[tid])
			}
			wg.Wait()
			cancelWave()
			var firstRootErr, firstAnyErr error
			for _, wErr := range errs {
				if wErr != nil {
					if firstAnyErr == nil {
						firstAnyErr = wErr
					}
					if !errors.Is(wErr, context.Canceled) && firstRootErr == nil {
						firstRootErr = wErr
					}
				}
			}
			if isPipelineInterrupted() || firstAnyErr != nil {
				for _, o := range outcomes {
					if o.cleanupCell != nil {
						_ = s.cells.Cleanup(context.Background(), *o.cleanupCell)
					}
				}
				if isPipelineInterrupted() || errors.Is(firstRootErr, ErrManagerInterrupted) {
					return ErrManagerInterrupted
				}
				if firstRootErr != nil {
					return firstRootErr
				}
				return firstAnyErr
			}
		}

		// Deterministically commit wave outputs in exact topological wave order.
		env.stateMu.Lock()
		for _, out := range outcomes {
			if out.cleanupCell != nil {
				env.cleanupCells = append(env.cleanupCells, *out.cleanupCell)
			}
			if out.resumed {
				env.resumedTasks = append(env.resumedTasks, out.task.TaskID)
			}
			if out.rotatedVer != "" {
				env.verifierRotations[out.task.TaskID] = out.rotatedVer
			}

			if !out.resumed && !out.firstPass {
				env.retriedBySeat[out.task.Seat] = true
			}
			if out.verifiedNote != "" {
				env.verifiedNotesByTask[out.task.TaskID] = out.verifiedNote
			}
			if out.noteTainted {
				env.taintedNotesByTask[out.task.TaskID] = true
			}
			env.cumulativeMinutes += out.minutesUsed
			for k, v := range out.localBlobs {
				env.localScratchBlobs[k] = v
			}
			for k, v := range out.localProv {
				env.localProvenance[k] = v
			}
			for k, v := range out.untainted {
				env.untaintedOutputs[k] = v
			}
			env.pendingPublishes = append(env.pendingPublishes, out.publishes...)
			if out.workCell != nil {
				env.secureWorkCells = append(env.secureWorkCells, *out.workCell)
				env.secureExecTasks = append(env.secureExecTasks, out.task)
			}
		}
		env.stateMu.Unlock()

		if c.Appetite.MaxMinutes > 0 && env.cumulativeMinutes > c.Appetite.MaxMinutes {
			return fmt.Errorf("case %s exceeded appetite budget (%d/%d minutes)", p.CaseID, env.cumulativeMinutes, c.Appetite.MaxMinutes)
		}
	}
	return nil
}
