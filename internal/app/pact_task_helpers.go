package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/sayaya1090/nerv/internal/core/work"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// stagedTaskInputs holds the result of staging hub, local, and image inputs into a work cell.
type stagedTaskInputs struct {
	summary         []string
	combinedLineage []string
	sawExternal     bool
}

// stageTaskCellInputs stages HubInputs and local/image scratch blobs into workCell.Path
// while propagating taint provenance from local inputs.
func (s *Service) stageTaskCellInputs(
	ctx context.Context,
	workCellPath string,
	task pact.Task,
	taintedMap map[string]bool,
	stateMu *sync.Mutex,
	localScratchBlobs map[string][]byte,
	localProvenance map[string][]string,
	untaintedOutputs map[string]string,
	strictLocalWriteErr bool,
) (stagedTaskInputs, error) {
	var res stagedTaskInputs
	for _, inURI := range task.HubInputs {
		content, rec, rErr := s.artifacts.ReadContent(ctx, task.Zone, inURI)
		if rErr != nil {
			return res, rErr
		}
		inRel := filepath.Join("scratch", "hub_inputs", sanitizeArtifactFilename(inURI))
		inFull := filepath.Join(workCellPath, inRel)
		if err := os.MkdirAll(filepath.Dir(inFull), 0o700); err != nil {
			return res, err
		}
		if len(content) == 0 {
			metaBytes, _ := json.Marshal(rec)
			content = metaBytes
		}
		if err := os.WriteFile(inFull, content, 0o600); err != nil {
			return res, err
		}
		res.summary = append(res.summary, fmt.Sprintf("%s -> %s", inURI, filepath.ToSlash(inRel)))
	}

	allLocalAndImages := append(slices.Clone(task.LocalInputs), task.ImageInputs...)
	stateMu.Lock()
	for _, locIn := range allLocalAndImages {
		if untaintedOutputs[locIn] == "" && len(localProvenance[locIn]) > 0 {
			for _, upURI := range localProvenance[locIn] {
				if taintedMap[upURI] {
					res.sawExternal = true
				}
			}
		}
		if data, ok := localScratchBlobs[locIn]; ok {
			dst := filepath.Join(workCellPath, filepath.FromSlash(locIn))
			if mkErr := os.MkdirAll(filepath.Dir(dst), 0o700); mkErr != nil {
				if strictLocalWriteErr {
					stateMu.Unlock()
					return res, mkErr
				}
			}
			if wrErr := os.WriteFile(dst, data, 0o600); wrErr != nil {
				if strictLocalWriteErr {
					stateMu.Unlock()
					return res, wrErr
				}
			}
			res.summary = append(res.summary, locIn)
		}
	}
	res.combinedLineage = combineLineage(task.HubInputs, allLocalAndImages, localProvenance, untaintedOutputs)
	stateMu.Unlock()
	return res, nil
}

// resolveConsultSchemaPath checks task.VerifyCmds for an explicit schema path inside cellPath,
// falling back to defaultSchemaPath if none exists.
func resolveConsultSchemaPath(cellPath string, task pact.Task, defaultSchemaPath string) string {
	for _, vc := range task.VerifyCmds {
		if relS, ok := vc.Args["schema"].(string); ok && strings.TrimSpace(relS) != "" {
			cand := filepath.Join(cellPath, filepath.FromSlash(relS))
			if _, stErr := os.Stat(cand); stErr == nil {
				return cand
			}
		}
	}
	return defaultSchemaPath
}

// pactProducerTurnParams configures one producer Consult or Execute turn inside a work cell.
type pactProducerTurnParams struct {
	attempt           work.Attempt
	previousRunID     string
	runCtx            context.Context
	isInterrupted     func(stepCtx, parentRunCtx context.Context) bool
	p                 pact.Pact
	task              pact.Task
	seat              archetype.Seat
	sessionID         string
	prodDel           port.DelegateAdapter
	delegateName      string
	workCellPath      string
	runID             string
	modeLabel         string
	reqSummary        string
	reqPromptText     string
	consultPrompt     string
	recallPrompt      string
	extractSchemaPath string
	seatEP            *zone.EndpointProfile
	includeOnQuestion bool
}

type pactProducerTurnResult struct {
	turnOut     port.RunOutput
	interrupted bool
	setupErr    error
	runErr      error
}

// runPactProducerTurn executes a single producer Consult or Execute turn with active-run
// registration, output recording, steering acknowledgement, and interrupt detection.
func (s *Service) runPactProducerTurn(params pactProducerTurnParams) pactProducerTurnResult {
	attemptCtx, finishAttemptRun := s.registerActiveRun(params.runCtx, ActiveRunInfo{
		Trigger: "pact", Attempt: params.attempt, PreviousRunID: params.previousRunID,
		Model:          params.seat.Model,
		RunID:          params.runID,
		CaseID:         params.p.CaseID,
		TaskID:         params.task.TaskID,
		SeatID:         params.seat.SeatID,
		SessionID:      params.sessionID,
		Delegate:       params.delegateName,
		Zone:           effectiveVisibilityZone(params.p.Zone, params.task.Zone),
		Mode:           RunMode(params.modeLabel),
		RequestSummary: params.reqSummary,
		RequestPrompt:  params.reqPromptText,
	})

	var onQuestion port.NativeQuestionHandler
	if params.includeOnQuestion {
		onQuestion = s.nativeCaseQuestion(&caseflow.Case{ID: params.p.CaseID, Zone: params.task.Zone}, params.seat.SeatID, params.sessionID, params.task.TaskID, params.runID)
	}

	var turnOut port.RunOutput
	var err error
	if params.task.Mode == pact.ModeConsultExtractOnly {
		consultSchema := resolveConsultSchemaPath(params.workCellPath, params.task, params.extractSchemaPath)
		turnOut, err = params.prodDel.Consult(attemptCtx, port.ConsultRequest{
			StartDir:   params.seat.StartDir,
			RunID:      params.runID,
			SeatID:     params.seat.SeatID,
			SessionID:  params.sessionID,
			Workdir:    params.workCellPath,
			Zone:       params.task.Zone,
			Prompt:     params.consultPrompt,
			ImagePaths: slices.Clone(params.task.ImageInputs),
			JSONSchema: consultSchema,
			Endpoint:   params.seatEP,
			Model:      params.seat.Model,
			OnOutput:   func(chunk string) { s.UpdateActiveRunOutput(params.runID, chunk) },
			OnQuestion: onQuestion,
		})
		err = s.caseTurnError(attemptCtx, params.runID, turnOut, err)
		if err == nil && len(params.task.LocalOutputs) > 0 {
			outFile := filepath.Join(params.workCellPath, filepath.FromSlash(params.task.LocalOutputs[0]))
			if mkErr := os.MkdirAll(filepath.Dir(outFile), 0o700); mkErr != nil {
				err = mkErr
			} else {
				err = os.WriteFile(outFile, []byte(turnOut.Text), 0o600)
			}
		}
	} else {
		var proj *pact.ProjectedTaskSpec
		if params.task.Zone == zone.Open {
			pr, prErr := pact.ProjectForOpenTask(params.p, params.task.TaskID)
			if prErr != nil {
				finishAttemptRun()
				return pactProducerTurnResult{setupErr: prErr}
			}
			proj = &pr
		}
		turnOut, err = params.prodDel.Execute(attemptCtx, port.ExecuteRequest{
			StartDir:      params.seat.StartDir,
			RunID:         params.runID,
			CellPath:      params.workCellPath,
			Zone:          params.task.Zone,
			Task:          params.task,
			ImagePaths:    slices.Clone(params.task.ImageInputs),
			ProjectedSpec: proj,
			RecallContext: params.recallPrompt,
			Endpoint:      params.seatEP,
			Model:         params.seat.Model,
			OnOutput:      func(chunk string) { s.UpdateActiveRunOutput(params.runID, chunk) },
			OnQuestion:    onQuestion,
		})
		err = s.caseTurnError(attemptCtx, params.runID, turnOut, err)
	}

	wasInterrupted := params.isInterrupted(attemptCtx, params.runCtx)
	liveTail := s.ActiveRunOutputSnapshot(params.runID)

	turnStatus := OutputStatusCompleted
	turnExcerpt := strings.TrimSpace(turnOut.Text)
	if turnExcerpt == "" {
		turnExcerpt = strings.TrimSpace(liveTail)
	}
	if wasInterrupted || errors.Is(err, ErrManagerInterrupted) {
		turnStatus = OutputStatusInterrupted
	} else if err != nil {
		turnStatus = OutputStatusFailed
		if turnExcerpt == "" {
			turnExcerpt = err.Error()
		}
	}
	_ = s.RecordCaseAgentOutput(params.p.Zone, CaseAgentOutputEntry{
		RunID:          params.runID,
		CaseID:         params.p.CaseID,
		TaskID:         params.task.TaskID,
		SeatID:         params.seat.SeatID,
		SessionID:      params.sessionID,
		Delegate:       params.delegateName,
		Zone:           params.task.Zone,
		Mode:           RunMode(params.modeLabel),
		Status:         turnStatus,
		RuntimeError:   errorMessage(err),
		RequestSummary: params.reqSummary,
		RequestPrompt:  params.reqPromptText,
		Excerpt:        turnExcerpt,
		TokensUsed:     turnOut.TokensUsed,
		DurationMS:     turnOut.DurationMS,
	})
	if err == nil && !wasInterrupted {
		s.markCaseSteeringApplied(params.p.CaseID, params.seat.Zone, params.runID)
	}
	finishAttemptRun()

	return pactProducerTurnResult{
		turnOut:     turnOut,
		interrupted: wasInterrupted || errors.Is(err, ErrManagerInterrupted),
		runErr:      err,
	}
}

// accumulateRunOutput merges a single turn's RunOutput into the aggregate runOut.
func accumulateRunOutput(dst *port.RunOutput, turnOut port.RunOutput) {
	dst.Text = turnOut.Text
	dst.ModelFamily = turnOut.ModelFamily
	dst.NeedsUserInput = turnOut.NeedsUserInput
	dst.QuestionText = turnOut.QuestionText
	dst.TokensUsed += turnOut.TokensUsed
	dst.DurationMS += turnOut.DurationMS
	if turnOut.CacheUsage != nil {
		dst.CacheUsage = turnOut.CacheUsage
	}
}

// evaluateTaskRunnerResults checks whether all expected VerifyCmds passed and returns the passed runner IDs.
func evaluateTaskRunnerResults(runnerRes []port.RunnerResult, expectedCount int, runErr error) (bool, []string) {
	allPassed := runErr == nil && len(runnerRes) == expectedCount
	var passedNames []string
	for _, rr := range runnerRes {
		if !rr.Passed {
			allPassed = false
		} else {
			passedNames = append(passedNames, rr.RunnerID)
		}
	}
	return allPassed, passedNames
}

// runPactVerifierTurn executes one verifier turn against verifyCellPath with active-run
// registration, verifier output recording, and interrupt detection.
func (s *Service) runPactVerifierTurn(
	runCtx context.Context,
	isInterrupted func(stepCtx, parentRunCtx context.Context) bool,
	p pact.Pact,
	task pact.Task,
	seatID string,
	verDel port.DelegateAdapter,
	verRunID, verReqSummary, verPrompt, verifyCellPath, verdictSchemaPath string,
	verEP *zone.EndpointProfile,
) (port.RunOutput, bool, error) {
	verCtx, finishVerRun := s.registerActiveRun(runCtx, ActiveRunInfo{
		RunID:          verRunID,
		CaseID:         p.CaseID,
		TaskID:         task.TaskID,
		SeatID:         seatID,
		Delegate:       verDel.Name(),
		Zone:           effectiveVisibilityZone(p.Zone, task.Zone),
		Mode:           "verify",
		RequestSummary: verReqSummary,
		RequestPrompt:  verPrompt,
	})
	verOut, err := verDel.Verify(verCtx, port.VerifyRequest{
		RunID:          verRunID,
		VerifyCellPath: verifyCellPath,
		Zone:           task.Zone,
		SchemaPath:     verdictSchemaPath,
		Prompt:         verPrompt,
		Endpoint:       verEP,
		OnOutput:       func(chunk string) { s.UpdateActiveRunOutput(verRunID, chunk) },
	})
	err = s.caseTurnError(verCtx, verRunID, verOut, err)
	verInterrupted := isInterrupted(verCtx, runCtx)
	s.recordVerifierTurnOutput(p.Zone, p.CaseID, task.TaskID, seatID, verDel.Name(), task.Zone, verRunID, verReqSummary, verPrompt, verOut, err, verInterrupted)
	finishVerRun()
	return verOut, verInterrupted || errors.Is(err, ErrManagerInterrupted), err
}

// collectTaskPublishArtifacts reads structured JSON artifacts produced in workCellPath
// and builds the canonical ArtifactRecord list stamped with GateReceipt metadata.
func collectTaskPublishArtifacts(
	workCellPath string,
	p pact.Pact,
	task pact.Task,
	seat archetype.Seat,
	receiptID, untaintedVia string,
	combinedLineage, passedNames []string,
	prodDel, verDel port.DelegateAdapter,
	sameModel bool,
) []port.ArtifactRecord {
	var publishes []port.ArtifactRecord
	for _, pubURI := range task.PublishArtifacts {
		baseURI, ver := parseArtifactVersion(pubURI)
		relPath := filepath.Join("artifacts", baseURI, fmt.Sprintf("v%d", ver), "output.json")
		payloadBytes, _ := os.ReadFile(filepath.Join(workCellPath, relPath))
		publishes = append(publishes, port.ArtifactRecord{
			ArtifactURI:       baseURI,
			Version:           ver,
			SHA256:            sha256Hex(payloadBytes),
			Title:             task.Handoff.AnswerAs,
			Kind:              "structured_json",
			Canonical:         true,
			ProducerSeat:      seat.SeatID,
			ProducerArchetype: string(seat.ArchetypeID),
			SourceCaseID:      p.CaseID,
			OriginZone:        task.Zone,
			ExternalSourced:   task.Zone == zone.Open,
			UntaintedVia:      untaintedVia,
			DerivedFrom:       combinedLineage,
			Content:           string(payloadBytes),
			GateReceipt: port.GateReceipt{
				ReceiptID:           receiptID,
				PlaybookID:          task.PlaybookID,
				RunnersPassed:       passedNames,
				ProducerDelegate:    prodDel.Name(),
				ProducerModelFamily: prodDel.ModelFamily(),
				VerifierDelegate:    verDel.Name(),
				VerifierModelFamily: verDel.ModelFamily(),
				SameModelVerified:   sameModel,
			},
		})
	}
	return publishes
}

// appendProtectedPathTamperGateEvent records a failed gate.evaluated ledger event when
// a task or fan-out candidate modifies protected cell paths without approval.
func (s *Service) appendProtectedPathTamperGateEvent(ctx context.Context, p pact.Pact, taskID, producerDelegate string, tampered []string) {
	gateData, _ := json.Marshal(map[string]any{
		"receipt_id":        fmt.Sprintf("gate_tamper_%s_%s_%x", p.CaseID, taskID, time.Now().UTC().UnixNano()),
		"scope":             "task",
		"task_id":           taskID,
		"passed":            false,
		"reason":            "protected_path_tampered",
		"tampered_paths":    tampered,
		"producer_delegate": producerDelegate,
	})
	_, _ = s.store.AppendCase(ctx, p.CaseID, ledger.Event{
		Type: ledger.GateEvaluated, CaseID: p.CaseID, Zone: p.Zone,
		Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: gateData,
	})
}

// buildCellCompletedPayload marshals the standard cell.completed ledger payload.
// If fanOutSlot > 0, "fan_out_slot" is included for competitive fan-out accounting.
func buildCellCompletedPayload(task pact.Task, prodDel port.DelegateAdapter, runOut port.RunOutput, untaintedVia string, fanOutSlot int) []byte {
	payload := map[string]any{
		"task_id":       task.TaskID,
		"seat":          task.Seat,
		"task_class":    task.TaskClass,
		"mode":          task.Mode,
		"delegate":      prodDel.Name(),
		"model_family":  prodDel.ModelFamily(),
		"duration_ms":   runOut.DurationMS,
		"tokens_used":   runOut.TokensUsed,
		"cache_usage":   runOut.CacheUsage,
		"untainted_via": untaintedVia,
		"interrupted":   false,
	}
	if fanOutSlot > 0 {
		payload["fan_out_slot"] = fanOutSlot
	}
	data, _ := json.Marshal(payload)
	return data
}

// buildQuorumSplitGatePayload marshals the gate.evaluated payload for a 1:1 verify_quorum=2 split.
// If fanOutCount > 0, "fan_out" is included in the payload.
func buildQuorumSplitGatePayload(
	receiptID, pactDigest, taskID string,
	workCell port.Cell,
	untaintedVia, decID, candSHA string,
	runnerRes []port.RunnerResult,
	prodDel, verDel, verDel2 port.DelegateAdapter,
	sameModel bool,
	localBlobs map[string][]byte,
	localProv map[string][]string,
	publishes []port.ArtifactRecord,
	fanOutCount int,
) []byte {
	payload := map[string]any{
		"receipt_id":                   receiptID,
		"pact_sha256":                  pactDigest,
		"scope":                        "task",
		"task_id":                      taskID,
		"repo_id":                      workCell.RepoID,
		"base_sha":                     workCell.BaseSHA,
		"head_sha":                     workCell.HeadSHA,
		"untainted_via":                untaintedVia,
		"passed":                       false,
		"reason":                       "verify_quorum_split",
		"contest_decision_id":          decID,
		"candidate_sha256":             candSHA,
		"runner_results":               runnerRes,
		"producer_delegate":            prodDel.Name(),
		"producer_model_family":        prodDel.ModelFamily(),
		"verifier_delegate":            verDel.Name(),
		"verifier_model_family":        verDel.ModelFamily(),
		"second_verifier_delegate":     verDel2.Name(),
		"second_verifier_model_family": verDel2.ModelFamily(),
		"same_model_verified":          sameModel,
		"local_outputs":                localBlobs,
		"local_provenance":             localProv,
		"pending_publishes":            publishes,
	}
	if fanOutCount > 0 {
		payload["fan_out"] = fanOutCount
	}
	data, _ := json.Marshal(payload)
	return data
}
