package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/work"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func hasAssignedSteps(steps []CaseStep) bool {
	for _, step := range steps {
		if step.AssignedSeat != "" || step.AssignedSession != "" || step.Completion != "" {
			return true
		}
	}
	return false
}

func (s *Service) solveCaseBySteps(
	ctx context.Context,
	c *caseflow.Case,
	seats map[string]archetype.Seat,
	leadSeat archetype.Seat,
	leadSessID string,
	req AutonomousSolveRequest,
) (AutonomousSolveResult, error) {
	var lastSeatID = leadSeat.SeatID
	var lastSessID = leadSessID
	var lastMergeSHA string
	var lastPRURL string
	prHeadByRepo := map[string]string{}
	var outputs []string
	var prevSummary string
	totalMinutes := 0
	var follow *postMergeCheck
	releaseRetries := map[string]int{}

	for {
		workingSteps := s.ListCaseSteps(c.ID, c.Zone, c.Zone)
		i := slices.IndexFunc(workingSteps, func(st CaseStep) bool { return !st.Status.IsTerminal() && (follow == nil || !follow.tracked(st)) })
		if i < 0 {
			break
		}
		remaining := c.Appetite.MaxMinutes - c.Appetite.SpentMinutes - totalMinutes
		if remaining <= 0 {
			return s.pauseForCaseTime(ctx, c, lastSeatID, lastSessID, totalMinutes)
		}
		saveProgress := func() ([]CaseStep, error) {
			matched := false
			updated, err := s.editCaseSteps(c.ID, c.Zone, func(current []CaseStep) []CaseStep {
				for j := range current {
					if current[j].StepID == workingSteps[i].StepID {
						if current[j].OwnerGeneration != workingSteps[i].OwnerGeneration {
							return current
						}
						matched = true
						if current[j].Completion == workingSteps[i].Completion && current[j].Title == workingSteps[i].Title && current[j].AssignedSeat == workingSteps[i].AssignedSeat {
							current[j].verifiedNow = workingSteps[i].verifiedNow
						}
						current[j].Status = workingSteps[i].Status
						current[j].Detail = workingSteps[i].Detail
						current[j].AssignedSeat = workingSteps[i].AssignedSeat
						current[j].AssignedSession = workingSteps[i].AssignedSession
						break
					}
				}
				return current
			})
			if err == nil && !matched {
				return nil, errResumeChanged
			}
			if err == nil {
				for _, st := range updated {
					if st.StepID == workingSteps[i].StepID {
						workingSteps[i].OwnerGeneration = st.OwnerGeneration
						break
					}
				}
			}
			return updated, err
		}
		stepSeatID := firstNonEmptyStr(workingSteps[i].AssignedSeat, leadSeat.SeatID)
		stepSeat, ok := seats[stepSeatID]
		if !ok {
			return s.escalateAutonomousSolveFailure(ctx, c, leadSeat, leadSessID, totalMinutes, fmt.Sprintf("단계 %d 담당 에이전트(%s)가 등록되어 있지 않습니다", i+1, stepSeatID))
		}
		if stepSeat.Zone != c.Zone {
			return s.escalateAutonomousSolveFailure(ctx, c, stepSeat, leadSessID, totalMinutes, fmt.Sprintf("단계 %d 담당 에이전트(%s)의 구역(%s)이 케이스 구역(%s)과 다릅니다", i+1, stepSeat.SeatID, stepSeat.Zone, c.Zone))
		}
		del, ok := s.delegates[stepSeat.Delegate]
		if !ok {
			return s.escalateAutonomousSolveFailure(ctx, c, stepSeat, leadSessID, totalMinutes, fmt.Sprintf("단계 %d 런타임(%s)이 등록되어 있지 않습니다", i+1, stepSeat.Delegate))
		}
		stepSessID := leadSessID
		if stepSeat.SeatID != leadSeat.SeatID {
			stepSessID = s.preferredCaseSession(ctx, c, stepSeat)
		}
		if workingSteps[i].AssignedSession != "" {
			stepSessID = workingSteps[i].AssignedSession
		}
		if err := s.adoptLegacySessionHome(stepSeat, stepSessID); err != nil {
			return AutonomousSolveResult{}, err
		}
		workingSteps[i].AssignedSession = stepSessID
		lastSeatID = stepSeat.SeatID
		lastSessID = stepSessID

		workingSteps[i].Detail = ""
		workingSteps[i].Status = "in_progress"
		workingSteps[i].AssignedSeat = stepSeat.SeatID
		if _, err := saveProgress(); err != nil {
			return AutonomousSolveResult{}, err
		}

		seatEP, epErr := s.resolveSeatEndpoint(stepSeat.Zone, stepSeat.EndpointProfile)
		if epErr != nil {
			workingSteps[i].Status = "failed"
			_, _ = saveProgress()
			return s.escalateAutonomousSolveFailure(ctx, c, stepSeat, stepSessID, totalMinutes, fmt.Sprintf("엔드포인트 준비 실패: %v", epErr))
		}

		stepSeat, err := s.caseWorktreeSeat(ctx, stepSeat)
		if err != nil {
			return AutonomousSolveResult{}, err
		}
		stepTargetBranch, err := s.caseBranch(ctx, c, stepSeat.RepoID, req.TargetBranch)
		if err != nil {
			return AutonomousSolveResult{}, err
		}
		canWrite := s.CanSeatExecuteCaseAutonomously(stepSeat)
		if !canWrite && workingSteps[i].Completion != "" && workingSteps[i].Completion != "report" {
			return s.escalateAutonomousSolveFailure(ctx, c, stepSeat, stepSessID, totalMinutes, "이 단계에는 실행 권한이 있는 좌석이 필요합니다")
		}
		condition := workingSteps[i].Completion
		needsTest := stepRunner(condition) != ""
		if needsTest {
			if err := s.authorizeStepRunner(ctx, c, stepSeat.RepoID, condition); err != nil {
				return s.escalateAutonomousSolveFailure(ctx, c, stepSeat, stepSessID, totalMinutes, err.Error())
			}
		}
		provider := s.writableSessionProvider(stepSeat)
		stepPRConn, stepPRCreator, stepUsePR := s.findPRConnectorForRepo(ctx, c.WorkspaceID, stepSeat.RepoID)
		checkoutBase := stepTargetBranch
		if stepUsePR && prHeadByRepo[stepSeat.RepoID] != "" {
			checkoutBase = prHeadByRepo[stepSeat.RepoID]
		}
		workCell, release, checkpoint, cellErr := s.acquireCaseWorkspace(ctx, c, stepSeat, stepSessID, workingSteps[i].StepID, checkoutBase)
		if cellErr != nil {
			workingSteps[i].Status = "failed"
			_, _ = saveProgress()
			return s.escalateAutonomousSolveFailure(ctx, c, stepSeat, stepSessID, totalMinutes, fmt.Sprintf("작업공간 생성 실패 (%s): %v", stepSeat.SeatID, cellErr))
		}
		needsChange := condition == "change" || strings.HasPrefix(condition, "change+")
		var folderBefore string
		if stepSeat.Folder != "" && needsChange {
			folderBefore, cellErr = s.cells.TreeHash(ctx, workCell.Path)
			if cellErr != nil {
				release()
				return AutonomousSolveResult{}, cellErr
			}
		}
		if provider != nil {
			s.StageExistingHarnessSession(ctx, stepSeat, stepSessID, workCell.Path)
		}

		if !req.ResetFresh {
			answer, err := s.pendingTurnAnswer(ctx, c, stepSeatID, stepSessID, workingSteps[i].StepID)
			if err != nil {
				release()
				return AutonomousSolveResult{}, err
			}
			req.Prompt = answer.prompt(req.Prompt)
		}
		if err := s.appendCaseHillMove(ctx, c, c.State, caseflow.CellRunning, 0, stepSeat.SeatID, stepSessID, fmt.Sprintf("step %d/%d (%s) assigned to %s", i+1, len(workingSteps), workingSteps[i].Title, stepSeat.SeatID)); err != nil {
			release()
			return AutonomousSolveResult{}, err
		}
		c.State = caseflow.CellRunning

		extraPrompt := req.Prompt
		if strings.TrimSpace(extraPrompt) != "" {
			req.Prompt = ""
		}
		prNote := ""
		if stepUsePR {
			prNote = prWorkflowPromptNote(stepPRConn.Name(), stepPRConn.Target(), stepTargetBranch, c.ID)
		}
		baseStepPrompt, markStepOnboardingDelivered, markStepInstDelivered := s.buildAutonomousStepPrompt(
			c, stepSeat, stepSessID, req.ResetFresh, i, len(workingSteps), workingSteps[i].Title, prevSummary, extraPrompt, prNote,
		)
		protectedBefore := snapshotProtectedCellPaths(workCell.Path)
		runID := s.previousSolveRun(c, stepSeat.Zone, req.attempt, "step", workingSteps[i].StepID)
		var stepPrompt string
		var out port.RunOutput
		var excerptText string
		stepReassigned := false
		stepOwnedRunIDs := make(map[string]struct{})
		defer s.releaseSteeringLoopRuns(stepOwnedRunIDs)
		const maxStepLiveChatResumeTurns = 6
		stepLiveChatResumes := 0
		stepResumePrompt := ""

		for stepTurn := 0; ; stepTurn++ {
			previousRunID := runID
			attempt := req.attempt
			if stepTurn > 0 {
				attempt = work.Resume
			}
			runID = fmt.Sprintf("%s-%s-%x", c.ID, workingSteps[i].StepID, time.Now().UTC().UnixNano())
			stepOwnedRunIDs[runID] = struct{}{}
			s.registerSteeringLoopRun(runID)
			claimedSteer, _ := s.claimPendingCaseSteering(c.ID, stepSeat.Zone, stepSeat.SeatID, stepSessID, runID, stepOwnedRunIDs)
			if stepTurn == 0 {
				stepPrompt = baseStepPrompt
				if claimedSteer != "" {
					stepPrompt += "\n\n" + claimedSteer
				}
			} else if stepResumePrompt != "" {
				stepPrompt = stepResumePrompt
				if claimedSteer != "" {
					stepPrompt += "\n\n" + claimedSteer
				}
				stepResumePrompt = ""
			} else {
				stepPrompt = fmt.Sprintf("현재 담당 단계 (%d/%d): %s\n\n%s", i+1, len(workingSteps), workingSteps[i].Title, claimedSteer)
			}
			execCtx, finishRun := s.registerWorkTurn(ctx, stepSeat, stepSessID, ActiveRunInfo{
				Trigger: "step", Attempt: attempt, PreviousRunID: previousRunID,
				RunID:          runID,
				CaseID:         c.ID,
				TaskID:         workingSteps[i].StepID,
				Mode:           "execute",
				RequestSummary: workingSteps[i].Title,
				RequestPrompt:  stepPrompt,
			})

			stepMode := "consult"
			if canWrite {
				stepMode = "execute"
			}
			stepPrompt = s.formatCaseTurnPermissionHeader(ctx, c, stepMode, canWrite) + "\n\n" + stepPrompt + releaseInstructions(workCell)
			stepAllowProtected := s.latestProtectedPathsAllowed(ctx, c.ID, c.ProtectedPathsAllowed())
			execReq := port.ExecuteRequest{
				OnQuestion:      s.nativeCaseQuestion(c, stepSeatID, stepSessID, workingSteps[i].StepID, runID),
				ResidentSession: provider != nil,
				RunID:           runID,
				CellPath:        workCell.Path,
				StartDir:        stepSeat.StartDir,
				Zone:            stepSeat.Zone,
				DirectPrompt:    stepPrompt,
				Task: pact.Task{
					TaskID:              workingSteps[i].StepID,
					TaskClass:           pact.TaskPatchSmall,
					Seat:                stepSeat.SeatID,
					SessionID:           stepSessID,
					AllowProtectedPaths: stepAllowProtected,
					Zone:                stepSeat.Zone,
					Delegate:            stepSeat.Delegate,
					Budget:              pact.Budget{MaxMinutes: remaining, MaxTokens: 32000, MaxRetries: 1},
				},
				MaxCostUSD: c.Appetite.MaxCostUSD,
				Endpoint:   seatEP,
				Model:      stepSeat.Model,
				OnOutput: func(chunk string) {
					s.UpdateActiveRunOutput(runID, chunk)
				},
			}
			var execErr error
			stepCase := *c
			stepCase.Appetite.SpentMinutes += totalMinutes
			out, execErr = s.withCasePeers(execCtx, &stepCase, stepSeat, stepSessID, workingSteps[i].StepID, runID, workCell, stepPrompt, func(callCtx context.Context, message string) (port.RunOutput, error) {
				if canWrite {
					execReq.DirectPrompt = message
					return del.Execute(callCtx, execReq)
				} else {
					return del.Consult(callCtx, port.ConsultRequest{StartDir: stepSeat.StartDir, RunID: runID, SeatID: stepSeatID, SessionID: stepSessID, Workdir: workCell.Path, Zone: stepSeat.Zone, Prompt: message, Endpoint: seatEP, Model: stepSeat.Model, OnOutput: execReq.OnOutput, OnQuestion: execReq.OnQuestion})
				}
			})
			liveSnap := s.ActiveRunOutputSnapshot(runID)
			totalMinutes += turnElapsedMinutes(out.DurationMS)

			stepAllowProtected = s.latestProtectedPathsAllowed(ctx, c.ID, stepAllowProtected)
			var tampered []string
			if !stepAllowProtected {
				tampered = diffProtectedCellPaths(workCell.Path, protectedBefore)
			}
			excerptText = strings.TrimSpace(out.Text)
			if excerptText == "" {
				excerptText = liveSnap
			}
			statusStr := OutputStatusCompleted
			if out.NeedsUserInput {
				statusStr = OutputStatusAwaitingInput
			}
			if len(tampered) > 0 || execErr != nil {
				statusStr = OutputStatusFailed
			}
			if len(tampered) == 0 && execCtx.Err() != nil {
				statusStr = OutputStatusInterrupted
				if execErr == nil {
					execErr = execCtx.Err()
				}
			}
			_ = s.RecordCaseAgentOutput(c.Zone, CaseAgentOutputEntry{
				RunID:          runID,
				CaseID:         c.ID,
				TaskID:         workingSteps[i].StepID,
				SeatID:         stepSeat.SeatID,
				SessionID:      stepSessID,
				Delegate:       stepSeat.Delegate,
				Zone:           stepSeat.Zone,
				Mode:           "execute",
				Status:         statusStr,
				RuntimeError:   errorMessage(execErr),
				RequestSummary: workingSteps[i].Title,
				RequestPrompt:  stepPrompt,
				Excerpt:        excerptText,
				TokensUsed:     out.TokensUsed,
				CacheUsage:     out.CacheUsage,
				DurationMS:     out.DurationMS,
			})
			stillAssigned := false
			for _, step := range s.ListCaseSteps(c.ID, c.Zone, c.Zone) {
				if step.StepID == workingSteps[i].StepID {
					// A streamed done marker cannot turn a failed execution into success.
					// Legacy rows can retain only the session. Resolve the same
					// lead fallback as dispatch, never the current worker by default.
					sameOwner := step.OwnerGeneration == workingSteps[i].OwnerGeneration && firstNonEmptyStr(step.AssignedSeat, leadSeat.SeatID) == stepSeatID && step.AssignedSession == stepSessID
					stillAssigned = sameOwner && (step.Status == "in_progress" || execErr != nil)
					workingSteps[i].Todos = step.Todos
					break
				}
			}
			interrupted := execCtx.Err() != nil && ctx.Err() == nil
			if len(tampered) == 0 && execErr == nil {
				markStepOnboardingDelivered()
				markStepInstDelivered()
				s.markCaseSteeringApplied(c.ID, stepSeat.Zone, runID)
			}
			finishRun()
			hadLiveChat := s.consumeRunInFlightChat(runID) || strings.Contains(claimedSteer, inFlightLiveChatPrefix)

			stepCheckpointMsg := fmt.Sprintf("nerv(%s/%s): checkpoint %s", c.ID, workingSteps[i].StepID, compactOneLineTitle(workingSteps[i].Title, 48))
			if len(tampered) > 0 {
				return s.finalizeHaltedTurn(ctx, turnHaltRequest{
					Reason:         turnHaltProtectedTampered,
					Case:           c,
					Seat:           stepSeat,
					SessionID:      stepSessID,
					WorkCell:       workCell,
					Checkpoint:     &checkpoint,
					CanWrite:       canWrite,
					CommitMessage:  stepCheckpointMsg,
					MinutesElapsed: totalMinutes,
					FailureMessage: "보호 경로 변조 감지: " + strings.Join(tampered, ", "),
					ReturnErr:      fmt.Errorf("protected cell paths tampered during step %s: %v", workingSteps[i].StepID, tampered),
					BeforeReturn: func() {
						release()
						workingSteps[i].Status = "failed"
						_, _ = saveProgress()
					},
				})
			}
			if ctx.Err() != nil {
				return s.finalizeHaltedTurn(ctx, turnHaltRequest{
					Reason:         turnHaltShutdown,
					Case:           c,
					Seat:           stepSeat,
					SessionID:      stepSessID,
					WorkCell:       workCell,
					Checkpoint:     &checkpoint,
					CanWrite:       canWrite,
					CommitMessage:  stepCheckpointMsg,
					MinutesElapsed: totalMinutes,
					LiveSnapshot:   liveSnap,
					BeforeReturn:   release,
				})
			}
			if fresh, events, err := s.LoadCaseWithEvents(ctx, c.ID); err != nil {
				release()
				return AutonomousSolveResult{}, err
			} else if fresh.Aborted || hasUnresolvedBlockingDecision(fresh) || operatorHold(fresh, events) != "" || fresh.ExecutionGeneration != c.ExecutionGeneration {
				return s.finalizeHaltedTurn(ctx, turnHaltRequest{
					Reason:        turnHaltCaseBlockedOrAborted,
					Case:          c,
					FreshCase:     fresh,
					Seat:          stepSeat,
					SessionID:     stepSessID,
					WorkCell:      workCell,
					Checkpoint:    &checkpoint,
					CanWrite:      canWrite,
					CommitMessage: stepCheckpointMsg,
					OutputText:    out.Text,
					BeforeReturn:  release,
				})
			}
			if interrupted && execErr == nil {
				execErr = context.Canceled
			}
			if !stillAssigned && execErr == nil {
				stepReassigned = true
				break
			}
			if execErr != nil {
				reason := turnHaltExecFailed
				beforeRet := func() {
					release()
					workingSteps[i].Status = "failed"
					_, _ = saveProgress()
				}
				if interrupted {
					reason = turnHaltManagerInterrupt
					beforeRet = release
				} else if errors.Is(execErr, errCaseTimeExhausted) {
					reason = turnHaltTimeExhausted
					beforeRet = release
				}
				return s.finalizeHaltedTurn(ctx, turnHaltRequest{
					Reason:         reason,
					Case:           c,
					Seat:           stepSeat,
					SessionID:      stepSessID,
					WorkCell:       workCell,
					Checkpoint:     &checkpoint,
					CanWrite:       canWrite,
					CommitMessage:  stepCheckpointMsg,
					MinutesElapsed: totalMinutes,
					TimePauseSpent: c.Appetite.MaxMinutes - c.Appetite.SpentMinutes,
					FailureMessage: fmt.Sprintf("단계 %d(%s) 실행 오류: %v", i+1, stepSeat.SeatID, execErr),
					ExecErr:        execErr,
					BeforeReturn:   beforeRet,
				})
			}
			// A nudge can arrive during any step (including the final step). Consume it in the
			// same checkout and session before committing, merging, or finalizing the step.
			if !out.NeedsUserInput && stepTurn < maxFollowUpNudgeTurns && s.hasPendingCaseSteering(c.ID, stepSeat.Zone, stepSeat.SeatID, stepSessID, stepOwnedRunIDs) {
				continue
			}
			if hadLiveChat && !out.NeedsUserInput && stepLiveChatResumes < maxStepLiveChatResumeTurns {
				// A writable checkout must first be committed and checked below.
				if canWrite && workCell.RepoBacked {
					if strings.TrimSpace(excerptText) == "" {
						stepLiveChatResumes++
						stepResumePrompt = "실시간 대화 이후 담당 단계 작업을 마무리하세요."
						continue
					}
					break
				}
				stepWaiting, stepIncomplete, judgeErr := s.assessCaseTurn(ctx, c, stepPrompt, excerptText, workingSteps[i:i+1], false, completionWorkflowContext{
					branch: stepTargetBranch, AutoPREnabled: stepUsePR, turn: completionTurn{stepSeatID, stepSessID, workingSteps[i].StepID, workCell},
				}, &out)
				if judgeErr != nil {
					s.releaseSteeringLoopRuns(stepOwnedRunIDs)
					if canWrite && workCell.RepoBacked {
						s.checkpointDirtyWorkCell(ctx, c, workCell, &checkpoint, "nerv: preserve interrupted assessment")
					}
					release()
					return s.holdCompletion(ctx, c, totalMinutes, judgeErr)
				}
				if !stepWaiting && stepIncomplete == "" {
					stepIncomplete = unfinishedTodoReason(workingSteps[i].Todos)
				}
				if stepWaiting || stepIncomplete != "" || strings.TrimSpace(excerptText) == "" {
					stepLiveChatResumes++
					out.QuestionText = ""
					stepResumePrompt = fmt.Sprintf("운영자와의 실시간 대화 응답이 완료되었습니다. 중단되었던 단계 작업(%d/%d: %s)을 이어서 마무리해 주세요.", i+1, len(workingSteps), workingSteps[i].Title)
					continue
				}
			}
			break
		}
		s.releaseSteeringLoopRuns(stepOwnedRunIDs)
		if stepReassigned {
			release()
			continue
		}

		waiting := out.NeedsUserInput
		var incompleteReason string
		var check *postMergeCheck
		assessmentCell := workCell
		var assessmentErr error
		var publication *casePRTarget
		assessTurn := func(changed bool) {
			if !waiting {
				step := workingSteps[i]
				step.Todos = check.beforePR(step.Todos)
				local := []CaseStep{step}
				if check != nil {
					for _, other := range workingSteps {
						if check.deferred(other) {
							check.Todos = append(check.Todos, other)
						}
					}
				}
				publication, waiting, incompleteReason, assessmentErr = s.assessForDelivery(ctx, c, stepSeat, stepPRConn, stepPrompt, excerptText, local, changed, completionWorkflowContext{
					branch: stepTargetBranch, AutoPREnabled: stepUsePR, turn: completionTurn{stepSeatID, stepSessID, workingSteps[i].StepID, assessmentCell}, PostMerge: check,
				}, &out)
			}
		}
		folderChanged := false
		if folderBefore != "" {
			after, err := s.cells.TreeHash(ctx, workCell.Path)
			if err != nil {
				release()
				return AutonomousSolveResult{}, err
			}
			folderChanged = after != folderBefore
		}
		if !(canWrite && workCell.RepoBacked) {
			assessTurn(folderChanged)
			if assessmentErr != nil {
				release()
				return s.holdCompletion(ctx, c, totalMinutes, assessmentErr)
			}
			if stepSeat.Folder != "" && !waiting && incompleteReason == "" && needsTest {
				if err := s.checkStepTests(ctx, c, stepSeat, workCell, workingSteps[i].StepID, condition); err != nil {
					incompleteReason = err.Error()
				} else {
					workingSteps[i].verifiedNow = true
				}
			}
		}
		var stepMergeSHA string
		if canWrite && workCell.RepoBacked {
			s.cleanEphemeralHarnessBookkeeping(ctx, workCell.Path)
			committedCell, changed, cErr := s.cells.CommitWorkCell(ctx, workCell, fmt.Sprintf("nerv(%s/%s): %s", c.ID, workingSteps[i].StepID, compactOneLineTitle(workingSteps[i].Title, 56)))
			if cErr != nil {
				release()
				workingSteps[i].Status = "failed"
				_, _ = saveProgress()
				return s.escalateAutonomousSolveFailure(ctx, c, stepSeat, stepSessID, totalMinutes, fmt.Sprintf("작업공간 커밋 오류: %v", cErr))
			}
			assessmentCell = committedCell
			hasChanges := cellHasCommittedChanges(committedCell, changed)
			if hasChanges && !waiting {
				var checkErr error
				check, checkErr = s.planPostMerge(ctx, c, committedCell, stepUsePR)
				if checkErr != nil {
					incompleteReason = checkErr.Error()
				}
			}
			if !waiting && hasChanges && incompleteReason == "" {
				incompleteReason = completionTodoReason(workingSteps[i].StepID, currentCriteria(s.ListCaseSteps(c.ID, c.Zone, c.Zone), check))
			}
			if !waiting && hasChanges && incompleteReason == "" {
				if e := s.checkReleaseEvidence(ctx, c, completionTurn{stepSeatID, stepSessID, workingSteps[i].StepID, committedCell}, stepTargetBranch); e != nil {
					if errors.Is(e, errReleaseMoved) {
						saveErr := checkpoint.record(ctx, s, c, committedCell)
						release()
						if saveErr != nil {
							return AutonomousSolveResult{}, saveErr
						}
						if releaseRetries[checkpoint.Step] >= 2 {
							return s.escalateAutonomousSolveFailure(ctx, c, stepSeat, stepSessID, totalMinutes, "재통합 한도 도달. 후보 및 PR을 확인하세요. "+e.Error())
						}
						releaseRetries[checkpoint.Step]++
						continue
					}
					incompleteReason = e.Error()
				}
			}
			if incompleteReason == "" {
				assessTurn(hasChanges)
			}
			if (assessmentErr != nil || waiting || incompleteReason != "") && hasChanges {
				if err := checkpoint.record(ctx, s, c, committedCell); err != nil {
					release()
					return AutonomousSolveResult{}, err
				}
			}
			if assessmentErr != nil {
				release()
				if errors.Is(assessmentErr, errReleaseMoved) && committedCell.ReleaseCheckout != nil && releaseRetries[checkpoint.Step] < 2 {
					releaseRetries[checkpoint.Step]++
					continue
				}
				if isPublicationBlock(assessmentErr) {
					return s.escalateAutonomousSolveFailure(ctx, c, stepSeat, stepSessID, totalMinutes, assessmentErr.Error())
				}
				return s.holdCompletion(ctx, c, totalMinutes, assessmentErr)
			}
			if !waiting && needsTest && hasChanges && strings.TrimSpace(committedCell.HeadSHA) == "" {
				incompleteReason = "테스트 미실행: 대상 SHA 누락"
			}
			if !waiting && !hasChanges && needsTest && !needsChange {
				verifyErr := s.checkStepTests(ctx, c, stepSeat, committedCell, workingSteps[i].StepID, condition)
				workingSteps[i].verifiedNow = verifyErr == nil
				if verifyErr != nil {
					release()
					return s.incompleteCaseTurn(ctx, c, stepSeatID, stepSessID, workingSteps[i].StepID, totalMinutes, verifyErr.Error(), out.Text)
				}
			}
			if incompleteReason == "" && !waiting && hasChanges && strings.TrimSpace(committedCell.HeadSHA) != "" {
				integ := s.integrateAutonomousCommittedCell(
					ctx, c, stepSeat, stepSessID, workingSteps[i].StepID, committedCell, &checkpoint,
					stepTargetBranch, excerptText, fmt.Sprintf("nerv(%s/%s): integrate %s", c.ID, workingSteps[i].StepID, stepSeat.SeatID),
					stepPRConn, stepPRCreator, stepUsePR, condition, check, publication,
				)
				if integ.fatalErr != nil {
					release()
					return AutonomousSolveResult{}, integ.fatalErr
				}
				if integ.moved && releaseRetries[checkpoint.Step] < 2 {
					release()
					releaseRetries[checkpoint.Step]++
					continue
				}
				if integ.moved {
					release()
					return s.escalateAutonomousSolveFailure(ctx, c, stepSeat, stepSessID, totalMinutes, "재통합 한도 도달. 원격 이력과 후보를 확인한 뒤 재개하세요. "+integ.incompleteMsg)
				}
				if integ.incompleteMsg != "" {
					release()
					return s.incompleteCaseTurn(ctx, c, stepSeatID, stepSessID, workingSteps[i].StepID, totalMinutes, integ.incompleteMsg, out.Text)
				}
				if integ.escalateMsg != "" {
					release()
					workingSteps[i].Status = "failed"
					_, _ = saveProgress()
					return s.escalateAutonomousSolveFailure(ctx, c, stepSeat, stepSessID, totalMinutes, integ.escalateMsg)
				}
				follow = check
				workingSteps[i].verifiedNow = integ.tested
				stepMergeSHA = integ.mergeSHA
				lastMergeSHA = integ.mergeSHA
				if integ.prURL != "" {
					lastPRURL = integ.prURL
					if committedCell.ReleaseCheckout == nil {
						prHeadByRepo[stepSeat.RepoID] = integ.mergeSHA
					}
				}
			}
		}
		release()

		if incompleteReason != "" {
			return s.incompleteCaseTurn(ctx, c, stepSeatID, stepSessID, workingSteps[i].StepID, totalMinutes, incompleteReason, excerptText)
		}
		if waiting {
			return s.escalateAutonomousClarify(ctx, c, stepSeat.SeatID, stepSessID, runID, workingSteps[i].StepID, totalMinutes, out, excerptText, lastMergeSHA)
		}
		if (needsTest && !workingSteps[i].verifiedNow) || (needsChange && stepMergeSHA == "" && !folderChanged) || (condition == "report" && strings.TrimSpace(excerptText) == "") || (condition == "" && strings.TrimSpace(excerptText) == "" && stepMergeSHA == "") {
			return s.incompleteCaseTurn(ctx, c, stepSeatID, stepSessID, workingSteps[i].StepID, totalMinutes, "단계 완료 조건을 충족하는 결과가 없습니다: "+workingSteps[i].Title, out.Text)
		}
		workingSteps[i].Status = "done"
		if _, err := saveProgress(); err != nil {
			return AutonomousSolveResult{}, err
		}
		if excerptText != "" {
			outputs = append(outputs, fmt.Sprintf("[%s / %s] %s", stepSeat.SeatID, workingSteps[i].Title, excerptText))
			prevSummary = fmt.Sprintf("[%s] %s: %s", stepSeat.SeatID, workingSteps[i].Title, compactOneLineTitle(excerptText, 400))
		}
	}

	return s.completeAutonomousVerified(ctx, c, lastSeatID, lastSessID, totalMinutes, strings.Join(outputs, "\n\n"), lastMergeSHA, lastPRURL, "multi-seat step execution completed")
}

// RequestProtectedPathsApproval creates a high-risk `protected_paths` decision card in the
// Manager Decision Inbox so an operator can explicitly authorize writes to protected harness/CI
// paths (such as `.github/workflows`) for a secure-zone case's autonomous execution.
func (s *Service) RequestProtectedPathsApproval(ctx context.Context, caseID, reason string) (caseflow.DecisionItem, error) {
	c, err := s.LoadCase(ctx, strings.TrimSpace(caseID))
	if err != nil {
		return caseflow.DecisionItem{}, err
	}
	if c.Zone != zone.Secure {
		return caseflow.DecisionItem{}, errors.New("보호 경로 쓰기 예외는 보안 구역(secure) 케이스에서만 요청할 수 있습니다")
	}
	if c.Aborted || c.State == caseflow.Closed || c.State == caseflow.Verified {
		return caseflow.DecisionItem{}, fmt.Errorf("케이스 %s는 이미 종료 상태(%s)입니다", c.ID, c.State)
	}
	for _, d := range c.Decisions {
		if d.Kind == caseflow.KindProtectedPaths && (d.Resolved && d.IsApprovalOption(d.SelectedOption) || !d.Resolved) {
			return d, nil
		}
	}
	cleanReason := strings.TrimSpace(reason)
	if cleanReason == "" {
		cleanReason = "CI 워크플로(.github/workflows) 등 보호 경로 파일 생성 또는 수정 필요"
	}
	decID := "dec_protected_paths_" + strings.ToLower(c.ID)
	if _, exists := c.Decisions[decID]; exists {
		decID = fmt.Sprintf("dec_protected_paths_%s_%d", strings.ToLower(c.ID), time.Now().Unix())
	}
	dec := caseflow.DecisionItem{
		DecisionID:     decID,
		Zone:           zone.Secure,
		RefID:          c.ID,
		CaseID:         c.ID,
		Kind:           caseflow.KindProtectedPaths,
		RiskTier:       caseflow.RiskHigh,
		BlockingCase:   false,
		Headline:       fmt.Sprintf("보호 경로 쓰기 예외 승인: %s (%s)", c.ID, compactOneLineTitle(c.Goal, 80)),
		BlockingImpact: "승인 전까지 OS 샌드박스가 .github/workflows, .git, .nerv 등 보호 경로 쓰기를 차단합니다",
		TriedAndEvidence: []string{
			fmt.Sprintf("대상 케이스: %s — %s", c.ID, compactOneLineTitle(c.Goal, 160)),
			"요청 사유: " + compactOneLineTitle(cleanReason, 240),
			"보안 주의: 승인 시 이 케이스의 자율 수행 세션에서 .github/workflows 등 보호 경로 쓰기가 허용됩니다. PR/커밋 변경 범위를 반드시 검토하세요.",
		},
		Options: []caseflow.DecisionOption{
			{
				OptionID:        "approve_protected_paths",
				Label:           "이 케이스의 보호 경로 쓰기 허용",
				ExpectedOutcome: fmt.Sprintf("%s 자율 수행에서 .github/workflows 등 보호 경로 쓰기를 허용합니다", c.ID),
				Risk:            "CI 워크플로 또는 설정 파일 변경이 가능해지므로 PR 검토가 필수입니다",
			},
			{
				OptionID:        "reject_protected_paths",
				Label:           "거부 — 보호 경로 쓰기 차단 유지",
				ExpectedOutcome: "샌드박스 보호 경로 차단을 그대로 유지합니다",
				Risk:            "보호 경로 파일은 운영자가 직접 추가해야 합니다",
			},
		},
		ApproveOptions: []string{"approve_protected_paths"},
		SystemActions:  []string{"defer"},
		Recommendation: "",
	}
	if err := c.RequestDecision(dec); err != nil {
		return caseflow.DecisionItem{}, err
	}
	raw, err := json.Marshal(c.Decisions[decID])
	if err != nil {
		return caseflow.DecisionItem{}, err
	}
	if _, err := s.store.AppendCase(ctx, c.ID, ledger.Event{
		Type:   ledger.DecisionRequested,
		CaseID: c.ID,
		Zone:   c.Zone,
		Actor:  ledger.Actor{Kind: "manager", ID: "local"},
		Data:   raw,
	}); err != nil {
		return caseflow.DecisionItem{}, err
	}
	return c.Decisions[decID], nil
}

// ShutdownPauseReason is recorded on HillMoved when a running case is paused cleanly during server shutdown.
const ShutdownPauseReason = "서버 종료 또는 요청 취소로 중단됨 — 재개 가능"

// ShutdownQueueReason is recorded on HillMoved when a queued auto-solve case is persisted during server shutdown.
const ShutdownQueueReason = "서버 종료로 대기열 일시 중단됨 — 재개 가능"

// PauseQueuedCaseForShutdown persists a queued autonomous-solve case into the case ledger during
// server shutdown so ResumeShutdownPausedCases can safely re-enqueue it on the next startup.
func (s *Service) PauseQueuedCaseForShutdown(ctx context.Context, caseID, seat, session string) error {
	c, err := s.LoadCase(ctx, caseID)
	if err != nil || c == nil {
		return err
	}
	if c.Aborted || c.State == caseflow.Verified || c.State == caseflow.Closed || c.State == caseflow.BlockedOnDecision || hasUnresolvedBlockingDecision(c) {
		return nil
	}
	if s.GetCaseArchive(c.ID, zone.Secure, c.Zone).Archived {
		return nil
	}
	seat = strings.TrimSpace(seat)
	if seat == "" {
		seat = strings.TrimSpace(c.AssignedSeat)
	}
	if seat == "" {
		return nil
	}
	session = strings.TrimSpace(session)
	if session == "" {
		session = strings.TrimSpace(c.AssignedSession)
	}
	data, err := json.Marshal(hillMovedPayload{
		From:            c.State,
		To:              caseflow.Coordinating,
		AssignedSeat:    seat,
		AssignedSession: session,
		Reason:          ShutdownQueueReason,
	})
	if err != nil {
		return err
	}
	_, err = s.store.AppendCase(ctx, c.ID, ledger.Event{
		Type:   ledger.HillMoved,
		CaseID: c.ID,
		Zone:   c.Zone,
		Actor:  ledger.Actor{Kind: "coordinator", ID: "nerv"},
		Data:   data,
	})
	return err
}

// ListShutdownPausedCases returns active, non-archived cases whose latest HillMoved transition
// paused execution or queued execution due to server shutdown so the web server can auto-resume them on startup.
func (s *Service) ListShutdownPausedCases(ctx context.Context) ([]*caseflow.Case, error) {
	ids, err := s.store.ListCases(ctx)
	if err != nil {
		return nil, err
	}
	slices.Sort(ids)
	var out []*caseflow.Case
	for _, id := range ids {
		evs, err := s.store.ReadCase(ctx, id, 0)
		if err != nil || len(evs) == 0 {
			continue
		}
		c, err := s.LoadCase(ctx, id)
		if err != nil || c == nil || c.Aborted || c.State != caseflow.Coordinating {
			continue
		}
		if strings.TrimSpace(c.AssignedSeat) == "" || hasUnresolvedBlockingDecision(c) || operatorHold(c, evs) != "" {
			continue
		}
		if s.GetCaseArchive(c.ID, zone.Secure, c.Zone).Archived {
			continue
		}
		var lastMove *hillMovedPayload
		for i := len(evs) - 1; i >= 0; i-- {
			if evs[i].Type == ledger.HillMoved {
				var p hillMovedPayload
				if json.Unmarshal(evs[i].Data, &p) == nil {
					lastMove = &p
				}
				break
			}
		}
		if lastMove == nil {
			continue
		}
		if (lastMove.From == caseflow.CellRunning && lastMove.To == caseflow.Coordinating && lastMove.Reason == ShutdownPauseReason) ||
			(lastMove.To == caseflow.Coordinating && lastMove.Reason == ShutdownQueueReason) {
			out = append(out, c)
		}
	}
	return out, nil
}

func (s *Service) pauseCaseForShutdown(ctx context.Context, c *caseflow.Case, seat, session string, minutes int, reason, output string) (AutonomousSolveResult, error) {
	reason = s.redactObservabilityText(reason)
	steps := s.ListCaseSteps(c.ID, c.Zone, c.Zone)
	for i := range steps {
		if steps[i].AssignedSeat == seat && steps[i].AssignedSession == session && steps[i].Status == "in_progress" {
			steps[i].Status = "pending"
			steps[i].Detail = compactOneLineTitle(reason, 160)
			if _, err := s.SaveCaseSteps(c.ID, c.Zone, steps); err != nil {
				return AutonomousSolveResult{}, err
			}
			break
		}
	}
	data, err := json.Marshal(hillMovedPayload{From: caseflow.CellRunning, To: caseflow.Coordinating, SpentMinutes: minutes, AssignedSeat: seat, AssignedSession: session, Reason: reason})
	if err != nil {
		return AutonomousSolveResult{}, err
	}
	_, err = s.store.AppendCase(ctx, c.ID, ledger.Event{Type: ledger.HillMoved, CaseID: c.ID, Zone: c.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: data})
	return AutonomousSolveResult{CaseID: c.ID, SeatID: seat, SessionID: session, Mode: "execute", Output: output, Steps: s.ListCaseSteps(c.ID, c.Zone, c.Zone), ResultingHillState: caseflow.Coordinating}, err
}

func (s *Service) incompleteCaseTurn(ctx context.Context, c *caseflow.Case, seat, session, stepID string, minutes int, reason, output string) (AutonomousSolveResult, error) {
	reason = s.redactObservabilityText(reason)
	steps := s.ListCaseSteps(c.ID, c.Zone, c.Zone)
	for i := range steps {
		if steps[i].StepID == stepID && steps[i].AssignedSeat == seat && steps[i].AssignedSession == session && steps[i].Status == "in_progress" {
			steps[i].Status = "pending"
			steps[i].Detail = compactOneLineTitle(reason, 160)
			if _, err := s.SaveCaseSteps(c.ID, c.Zone, steps); err != nil {
				return AutonomousSolveResult{}, err
			}
			break
		}
	}
	nextState, err := s.requestTurnClarification(ctx, c.ID, seat, session, minutes, reason, caseflow.NativeQuestionRef{
		Incomplete: strings.TrimSpace(reason) != "",
		NextTurn:   true,
		SessionID:  session,
		StepID:     stepID,
	})
	if err != nil {
		return AutonomousSolveResult{}, err
	}
	return AutonomousSolveResult{
		CaseID:             c.ID,
		SeatID:             seat,
		SessionID:          session,
		Mode:               "execute",
		Output:             output,
		Steps:              s.ListCaseSteps(c.ID, c.Zone, c.Zone),
		ResultingHillState: nextState,
	}, nil
}

var errCaseTimeExhausted = errors.New("케이스 실행 시간 예산을 모두 사용했습니다")

func (s *Service) pauseForCaseTime(ctx context.Context, c *caseflow.Case, seat, session string, spent int) (AutonomousSolveResult, error) {
	fresh, events, err := s.LoadCaseWithEvents(ctx, c.ID)
	if err != nil {
		return AutonomousSolveResult{}, err
	}
	result := AutonomousSolveResult{CaseID: c.ID, SeatID: seat, SessionID: session, ResultingHillState: fresh.State}
	if hasUnresolvedBlockingDecision(fresh) || fresh.Aborted || operatorHold(fresh, events) != "" {
		return result, nil
	}
	decision := caseflow.DecisionItem{
		DecisionID:       fmt.Sprintf("dec_time_%s_%x", c.ID, time.Now().UnixNano()),
		CaseID:           c.ID,
		Zone:             c.Zone,
		Kind:             caseflow.KindBudgetTripped,
		RefID:            "autonomous_time",
		BlockingCase:     true,
		RiskTier:         caseflow.RiskLow,
		Headline:         fmt.Sprintf("케이스 %s 실행 시간 예산 소진", c.ID),
		BlockingImpact:   "시간을 연장하면 기존 담당 세션에서 작업을 재개합니다",
		TriedAndEvidence: []string{fmt.Sprintf("누적 사용 %d분 / 승인된 시간 %d분", fresh.Appetite.SpentMinutes+spent, fresh.Appetite.MaxMinutes)},
		Options:          budgetExtensionDecisionOptions(),
		ApproveOptions:   budgetExtensionApproveOptions(),
		SystemActions:    []string{"defer", "abort_case"},
		Recommendation:   "extend_60m",
	}
	card, _ := json.Marshal(decision)
	move, _ := json.Marshal(hillMovedPayload{From: fresh.State, To: caseflow.BlockedOnDecision, ResumeTarget: caseflow.Coordinating, SpentMinutes: spent, AssignedSeat: seat, AssignedSession: session, Reason: errCaseTimeExhausted.Error()})
	actor := ledger.Actor{Kind: "coordinator", ID: "nerv"}
	err = s.appendCaseIfSeq(ctx, c.ID, events[len(events)-1].Seq, ledger.Event{Type: ledger.DecisionRequested, CaseID: c.ID, Zone: c.Zone, Actor: actor, Data: card}, ledger.Event{Type: ledger.HillMoved, CaseID: c.ID, Zone: c.Zone, Actor: actor, Data: move})
	if err != nil {
		return AutonomousSolveResult{}, err
	}
	result.ResultingHillState = caseflow.BlockedOnDecision
	return result, nil
}
