package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/work"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type autonomousSolvePrep struct {
	recovered  *AutonomousSolveResult
	attempt    work.Attempt
	c          *caseflow.Case
	seats      map[string]archetype.Seat
	seat       archetype.Seat
	del        port.DelegateAdapter
	sessID     string
	resetSteps bool
	resetFresh bool
}

func (s *Service) previousSolveRun(c *caseflow.Case, reader zone.Zone, attempt work.Attempt, trigger, task string) string {
	if attempt != work.Retry && attempt != work.Resume {
		return ""
	}
	history := s.caseOutputHistory(c, reader, nil, true)
	for i := len(history) - 1; i >= 0; i-- {
		if history[i].Trigger == trigger && history[i].TaskID == task {
			return history[i].RunID
		}
	}
	return ""
}

// An operator may resolve the card before starting the solve. A subsequent
// execution consumes that decision, including when the ledger is replayed.
func resolvedSolveAttempt(events []ledger.Event) work.Attempt {
	for i := len(events) - 1; i >= 0; i-- {
		ev := events[i]
		switch ev.Type {
		case ledger.HillMoved:
			var move hillMovedPayload
			if json.Unmarshal(ev.Data, &move) == nil && move.To == caseflow.CellRunning {
				return work.Start
			}
		case ledger.DecisionResolved:
			var decision decisionResolvedPayload
			if json.Unmarshal(ev.Data, &decision) != nil {
				continue
			}
			switch decision.Action {
			case "retry_autonomous":
				return work.Retry
			case "resume_autonomous":
				return work.Resume
			}
		}
	}
	return work.Start
}

// prepareAutonomousSolveContext validates the solve request, auto-resolves resumable
// decisions, picks a compatible seat/delegate, resolves/rolls over the session, and
// reseeds case steps when requested.
func (s *Service) prepareAutonomousSolveContext(ctx context.Context, req AutonomousSolveRequest) (*autonomousSolvePrep, error) {
	cleanCaseID := strings.TrimSpace(req.CaseID)
	if cleanCaseID == "" {
		return nil, errors.New("case_id is required")
	}
	if _, err := normalizeOptionalSessionID(req.SessionID); err != nil {
		return nil, err
	}
	c, events, err := s.LoadCaseWithEvents(ctx, cleanCaseID)
	if err != nil {
		return nil, err
	}
	if err := authorizeWork(ctx, c.WorkspaceID, c.ID); err != nil {
		return nil, err
	}
	if err := s.checkZoneAllowedByTier(c.Zone); err != nil {
		return nil, err
	}
	if err := s.WaitForDependencies(ctx, c); err != nil {
		return nil, err
	}
	if c.Interrupted && !req.OperatorResume && req.Dispatch.Request != "" {
		return nil, errOperatorHold
	}
	if req.Dispatch.ResumeSeq != 0 && (c.Interrupted || c.Aborted || c.State != caseflow.Coordinating || c.AssignedSeat != req.SeatID || c.AssignedSession != req.SessionID || hasUnresolvedBlockingDecision(c) || s.GetCaseArchive(c.ID, c.Zone, c.Zone).Archived) {
		return nil, errResumeChanged
	}
	if c.BackMerge != nil && (req.ConflictHeadBranch == "" || c.BackMerge.Status != "resolving") {
		return nil, errors.New("back-merge requires a pending conflict")
	}
	if c.ParentCase != "" {
		return nil, fmt.Errorf("handoff execution is managed by case %s", c.ParentCase)
	}
	if req.RepairDecisionID != "" && (c.Repair == nil || c.Repair.DecisionID != req.RepairDecisionID || c.AssignedSession != req.SessionID || c.State != caseflow.Coordinating) {
		return nil, errors.New("수정 배정 상태가 변경되었습니다. 기존 케이스를 확인하세요")
	}
	if c.Repair != nil {
		if err := s.checkRepair(ctx, c, c.Repair); err != nil {
			return nil, err
		}
		if c.AssignedSeat != c.Repair.TargetSeat || (req.SeatID != "" && req.SeatID != c.AssignedSeat) || (req.RepairDecisionID != "" && hasUnresolvedBlockingDecision(c)) || c.State == caseflow.Closed || c.State == caseflow.Verified {
			return nil, errors.New("수정 배정 또는 상태가 변경되었습니다. 담당자와 수신함을 확인하세요")
		}
	}
	for _, d := range c.Decisions {
		if !d.Resolved && (assessmentRetry(d) || completionProcessingCard(d)) && !req.OperatorResume {
			return nil, fmt.Errorf("case %s awaits evidence retry decision %s", c.ID, d.DecisionID)
		}
	}
	if operatorHold(c, events) == "" && req.Dispatch.ResumeSeq == 0 && c.State != caseflow.Verified && req.Prompt == "" && !req.ResetFresh && req.ConflictHeadBranch == "" && req.TargetBranch == "" && (req.SeatID == "" || req.SeatID == c.AssignedSeat) {
		result, err := s.reconcileCheckpoint(ctx, c, events, false, 0)
		if err != nil {
			return nil, err
		}
		if result != nil {
			return &autonomousSolvePrep{recovered: result}, nil
		}
	}
	if c.State == caseflow.Coordinating && req.ConflictHeadBranch == "" {
		if l := pendingPostMerge(events); l != nil {
			p, _ := s.postMergeProgress(ctx, c, l)
			return &autonomousSolvePrep{recovered: &AutonomousSolveResult{CaseID: c.ID, ResultingHillState: c.State, PullRequestURL: l.URL, Output: p.Reason + " · " + p.Next}}, nil
		}
	}
	attempt := resolvedSolveAttempt(events)
	if req.Dispatch.ResumeSeq != 0 {
		attempt = work.Resume
	}
	if hold := operatorHold(c, events); hold != "" {
		attempt = work.Resume
		if !req.OperatorResume {
			return nil, fmt.Errorf("%w: %s", errOperatorHold, hold)
		}
		if err := s.resumeHeldCase(ctx, c, events); err != nil {
			return nil, err
		}
	}
	// Auto-resolve pending agent-clarify / retries-exhausted decisions when the operator explicitly starts or reassigns
	// an autonomous solve from the Case detail screen, while keeping governance decisions (declassify/deploy/pact) blocking.
	for _, d := range c.Decisions {
		if d.Resolved || !d.BlockingCase {
			continue
		}
		switch d.Kind {
		case caseflow.KindAgentClarify:
			if attempt != work.Retry {
				attempt = work.Resume
			}
			_ = s.ResolveDecision(ctx, c.ID, d.DecisionID, "resume_autonomous")
		case caseflow.KindRetriesExhausted:
			attempt = work.Retry
			_ = s.ResolveDecision(ctx, c.ID, d.DecisionID, "retry_autonomous")
		case caseflow.KindCasePropose:
			_ = s.ResolveDecision(ctx, c.ID, d.DecisionID, "admit_case")
		}
	}
	c, err = s.LoadCase(ctx, cleanCaseID)
	if err != nil {
		return nil, err
	}
	if hasUnresolvedBlockingDecision(c) {
		return nil, fmt.Errorf("case %s has an unresolved blocking decision awaiting approval", c.ID)
	}
	if s.cells == nil || len(s.delegates) == 0 {
		return nil, ErrEngineNotConfigured
	}

	seats, err := s.caseSeats(ctx, c)
	if err != nil {
		return nil, err
	}
	prevSeatID := strings.TrimSpace(c.AssignedSeat)
	prevSessID := strings.TrimSpace(c.AssignedSession)
	targetSeatID := strings.TrimSpace(req.SeatID)
	if targetSeatID == "" {
		targetSeatID = prevSeatID
	}
	var seat archetype.Seat
	var hasSeat bool
	if targetSeatID != "" {
		seat, hasSeat = seats[targetSeatID]
	}
	if a := c.SeatRecommendation; hasSeat && a != nil && a.Selected == targetSeatID && (s.seatExclusion(seat, a.Required) != "" || s.IsSeatProvisionIncomplete(ctx, c.Zone, targetSeatID)) {
		return nil, errors.New("추천 담당자의 실행 권한 또는 준비 상태가 변경되었습니다. 담당자를 다시 선택하세요.")
	}
	if !hasSeat && strings.TrimSpace(req.SeatID) == "" {
		audit, e := s.refreshRecommendation(ctx, c)
		if e != nil {
			return nil, e
		}
		if audit.Selected == "" {
			return nil, errors.New(audit.Reason)
		}
		seat, hasSeat = seats[audit.Selected]
		c.SeatRecommendation = audit
	}
	if !hasSeat {
		return nil, fmt.Errorf("no compatible seat provisioned for case %s", c.ID)
	}
	if err := s.prepareWorkSeat(c.WorkspaceID, c.Zone, seat); err != nil {
		return nil, err
	}
	del, ok := s.delegates[seat.Delegate]
	if !ok {
		return nil, fmt.Errorf("delegate %q is not registered", seat.Delegate)
	}

	seatChanged := prevSeatID != "" && seat.SeatID != prevSeatID
	resetSteps := req.ResetFresh || seatChanged || c.Aborted
	resetFresh := resetSteps || c.State == caseflow.Verified || c.State == caseflow.Closed
	var sessID string
	if req.ResetFresh && (strings.TrimSpace(req.SessionID) == "" || strings.TrimSpace(req.SessionID) == prevSessID) {
		sessID = fmt.Sprintf("session-%x", time.Now().UTC().UnixNano())
	} else {
		sessID, err = s.caseRunSession(ctx, req.SessionID, c, seat)
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(req.SessionID) == "" {
			if rolled, didRoll := s.maybeRolloverOversizedCaseSession(ctx, c, seat, sessID); didRoll {
				sessID = rolled
			}
		}
	}
	if req.ResetFresh {
		attempt = work.Start
	}
	return &autonomousSolvePrep{
		attempt:    attempt,
		c:          c,
		seats:      seats,
		seat:       seat,
		del:        del,
		sessID:     sessID,
		resetSteps: resetSteps,
		resetFresh: resetFresh,
	}, nil
}

// buildAutonomousSolvePrompt assembles the direct prompt for SolveCaseAutonomously,
// injecting once-per-session onboarding and seat instructions.
func (s *Service) buildAutonomousSolvePrompt(
	ctx context.Context,
	c *caseflow.Case,
	seat archetype.Seat,
	sessID string,
	resetFresh bool,
	coreGoal string,
) (string, func(), func()) {
	var sections []string
	onboardingForTurn, markOnboardingDelivered := s.nervOnboardingForTurn(seat, sessID, resetFresh)
	if onboardingForTurn != "" {
		sections = append(sections, onboardingForTurn)
	}
	instForTurn, markInstDelivered := s.scopedInstructions(seat, sessID, c.WorkspaceID, resetFresh)
	if instForTurn != "" {
		sections = append(sections, instForTurn)
	}
	sections = append(sections, coreGoal)
	if det := strings.TrimSpace(c.Details); det != "" && !strings.Contains(coreGoal, det) {
		sections = append(sections, "케이스 상세 설명 및 요구사항:\n"+det)
	}
	if issueCtx := s.formatLinkedCaseIssueContext(ctx, c, seat.Zone); issueCtx != "" {
		sections = append(sections, issueCtx)
	}
	if !resetFresh {
		if !s.hasPersistedNativeConsultSession(seat, sessID) {
			if sessCtx := s.BuildSeatSessionContext(seat.Zone, seat.SeatID, sessID); sessCtx != "" {
				sections = append(sections, sessCtx)
			}
		}
	}
	sections = append(sections, "사용자 확인이나 방향 선택이 필요하면 일반 텍스트로만 묻고 종료하지 말고, 가능한 경우 구조화된 질문 도구(ask_user 등)로 구체적인 선택지 2~3개를 제시해 바로 선택받을 수 있게 하세요.")
	return strings.Join(sections, "\n\n"), markOnboardingDelivered, markInstDelivered
}

// buildAutonomousStepPrompt assembles the base prompt for one step inside solveCaseBySteps.
func (s *Service) buildAutonomousStepPrompt(
	c *caseflow.Case,
	stepSeat archetype.Seat,
	stepSessID string,
	resetFresh bool,
	stepIdx, totalSteps int,
	stepTitle, prevSummary, extraPrompt, prNote string,
) (string, func(), func()) {
	var sections []string
	stepOnboardingForTurn, markStepOnboardingDelivered := s.nervOnboardingForTurn(stepSeat, stepSessID, resetFresh)
	if stepOnboardingForTurn != "" {
		sections = append(sections, stepOnboardingForTurn)
	}
	stepInstForTurn, markStepInstDelivered := s.scopedInstructions(stepSeat, stepSessID, c.WorkspaceID, resetFresh)
	if stepInstForTurn != "" {
		sections = append(sections, stepInstForTurn)
	}
	sections = append(sections, fmt.Sprintf("케이스(%s) 목표: %s", c.ID, strings.TrimSpace(c.Goal)))
	if det := strings.TrimSpace(c.Details); det != "" {
		sections = append(sections, "케이스 상세 요구사항:\n"+det)
	}
	if prevSummary != "" {
		sections = append(sections, "이전 단계 완료 요약:\n"+prevSummary)
	}
	sections = append(sections, fmt.Sprintf("현재 담당 단계 (%d/%d): %s", stepIdx+1, totalSteps, stepTitle))
	if extra := strings.TrimSpace(extraPrompt); extra != "" {
		sections = append(sections, "추가 메모:\n"+extra)
	}
	if prNote != "" {
		sections = append(sections, prNote)
	}
	return strings.Join(sections, "\n\n"), markStepOnboardingDelivered, markStepInstDelivered
}

func turnElapsedMinutes(durationMS int64) int {
	m := int(durationMS / 60000)
	if m == 0 && durationMS > 0 {
		return 1
	}
	return m
}

func (s *Service) appendCaseHillMove(ctx context.Context, c *caseflow.Case, from, to caseflow.HillState, spentMinutes int, seatID, sessID, reason string) error {
	if to == caseflow.CellRunning && c.Repair != nil {
		fresh, events, err := s.LoadCaseWithEvents(ctx, c.ID)
		if err != nil {
			return err
		}
		if fresh.Repair == nil || *fresh.Repair != *c.Repair || from == caseflow.CellRunning || fresh.State != from || fresh.AssignedSeat != seatID || fresh.AssignedSession != c.AssignedSession || seatID != fresh.Repair.TargetSeat || hasUnresolvedBlockingDecision(fresh) || operatorHold(fresh, events) != "" {
			return errors.New("수정 시작 전 담당 또는 상태가 변경되었습니다. 기존 케이스를 확인하세요")
		}
		if err := s.checkRepair(ctx, fresh, fresh.Repair); err != nil {
			return err
		}
		return s.appendCaseIfSeq(ctx, c.ID, events[len(events)-1].Seq, hillMoveEvent(c, from, to, spentMinutes, seatID, sessID, reason))
	}
	_, err := s.store.AppendCase(ctx, c.ID, hillMoveEvent(c, from, to, spentMinutes, seatID, sessID, reason))
	return err
}

func hillMoveEvent(c *caseflow.Case, from, to caseflow.HillState, spentMinutes int, seatID, sessID, reason string) ledger.Event {
	payload := hillMovedPayload{
		From:            from,
		To:              to,
		SpentMinutes:    spentMinutes,
		AssignedSeat:    seatID,
		AssignedSession: sessID,
		Reason:          reason,
	}
	data, _ := json.Marshal(payload)
	return ledger.Event{
		Type:   ledger.HillMoved,
		CaseID: c.ID,
		Zone:   c.Zone,
		Actor:  ledger.Actor{Kind: "coordinator", ID: "nerv"},
		Data:   data,
	}
}

type autonomousIntegrationResult struct {
	moved         bool
	tested        bool
	mergeSHA      string
	prURL         string
	incompleteMsg string
	escalateMsg   string
	fatalErr      error
}

// integrateAutonomousCommittedCell delivers a verified committed work cell either via
// the repo's auto-PR workflow or by merging into an integration cell and advancing targetBranch.
func (s *Service) integrateAutonomousCommittedCell(
	ctx context.Context,
	c *caseflow.Case,
	seat archetype.Seat,
	sessID, stepID string,
	committedCell port.Cell,
	checkpoint *caseCheckpoint,
	targetBranch, reportText, mergeCommitMsg string,
	prConn port.ExternalConnector,
	prCreator port.PullRequestCreator,
	usePR bool,
	stepCondition string, check *postMergeCheck, publication *casePRTarget,
) autonomousIntegrationResult {
	if c.BackMerge != nil {
		if err := s.pushBackMergeResolution(ctx, c, seat, committedCell, stepID, stepCondition); err != nil {
			if e := checkpoint.record(ctx, s, c, committedCell); e != nil {
				return autonomousIntegrationResult{fatalErr: e}
			}
			return autonomousIntegrationResult{escalateMsg: err.Error()}
		}
		if err := s.clearCaseCheckpointsForScope(ctx, c, *checkpoint, committedCell.HeadSHA); err != nil {
			return autonomousIntegrationResult{fatalErr: err}
		}
		checkpoint.Head, checkpoint.Base = "", ""
		return autonomousIntegrationResult{tested: true, mergeSHA: committedCell.HeadSHA, prURL: c.BackMerge.PRURL}
	}
	needStepTests := stepRunner(stepCondition) != ""
	if usePR {
		if needStepTests {
			if testErr := s.checkStepTests(ctx, c, seat, committedCell, stepID, stepCondition); testErr != nil {
				if saveErr := checkpoint.record(ctx, s, c, committedCell); saveErr != nil {
					return autonomousIntegrationResult{fatalErr: saveErr}
				}
				return autonomousIntegrationResult{incompleteMsg: testErr.Error()}
			}
		}
		createdPR, prErr := s.publishCasePR(ctx, c, seat, sessID, stepID, committedCell, targetBranch, reportText, prConn, prCreator, publication, check)
		if prErr != nil {
			if e := checkpoint.record(context.WithoutCancel(ctx), s, c, committedCell); e != nil {
				return autonomousIntegrationResult{fatalErr: e}
			}
			if errors.Is(prErr, errReleaseMoved) {
				return autonomousIntegrationResult{moved: true, incompleteMsg: prErr.Error()}
			}
			return autonomousIntegrationResult{escalateMsg: prErr.Error()}
		}
		if err := s.clearCaseCheckpointsForScope(ctx, c, *checkpoint, committedCell.HeadSHA); err != nil {
			return autonomousIntegrationResult{fatalErr: err}
		}
		checkpoint.Head, checkpoint.Base = "", ""
		_ = s.cells.Cleanup(context.WithoutCancel(ctx), committedCell)
		s.pruneCaseWorkBranchesBestEffort(context.WithoutCancel(ctx), c.ID)
		return autonomousIntegrationResult{
			tested: needStepTests, mergeSHA: committedCell.HeadSHA,
			prURL: createdPR.URL,
		}
	}

	integCell, iErr := s.createRepoIntegrationCell(ctx, seat.RepoID, c.ID, targetBranch)
	if iErr != nil {
		_ = checkpoint.record(context.WithoutCancel(ctx), s, c, committedCell)
		return autonomousIntegrationResult{escalateMsg: fmt.Sprintf("통합 작업공간 생성 오류: %v", iErr)}
	}
	mergedHead, mErr := s.cells.MergeIntoIntegration(ctx, integCell, committedCell.HeadSHA, mergeCommitMsg)
	_ = s.cells.Cleanup(ctx, integCell)
	if mErr != nil {
		_ = checkpoint.record(context.WithoutCancel(ctx), s, c, committedCell)
		return autonomousIntegrationResult{escalateMsg: fmt.Sprintf("브랜치 병합 충돌 또는 오류: %v", mErr)}
	}
	if needStepTests {
		candidate := committedCell
		candidate.HeadSHA = mergedHead
		if testErr := s.checkStepTests(ctx, c, seat, candidate, stepID, stepCondition); testErr != nil {
			if saveErr := checkpoint.record(ctx, s, c, committedCell); saveErr != nil {
				return autonomousIntegrationResult{fatalErr: saveErr}
			}
			return autonomousIntegrationResult{incompleteMsg: testErr.Error()}
		}
	}
	if aErr := s.advanceRepoBranch(ctx, seat.RepoID, targetBranch, mergedHead); aErr != nil {
		_ = checkpoint.record(context.WithoutCancel(ctx), s, c, committedCell)
		return autonomousIntegrationResult{escalateMsg: fmt.Sprintf("대상 브랜치(%s) 반영 오류: %v", targetBranch, aErr)}
	}
	if err := s.clearCaseCheckpointsForScope(ctx, c, *checkpoint, mergedHead); err != nil {
		return autonomousIntegrationResult{fatalErr: err}
	}
	checkpoint.Head, checkpoint.Base = "", ""
	s.pruneCaseWorkBranchesBestEffort(context.WithoutCancel(ctx), c.ID)
	return autonomousIntegrationResult{tested: needStepTests, mergeSHA: mergedHead}
}

func (s *Service) escalateAutonomousClarify(
	ctx context.Context,
	c *caseflow.Case,
	seatID, sessID, runID, stepID string,
	spentMinutes int,
	out port.RunOutput,
	excerptText, mergeSHA string,
) (AutonomousSolveResult, error) {
	clarifyText := excerptText
	if out.QuestionText != "" {
		clarifyText = out.QuestionText
	}
	nextState, err := s.requestTurnClarification(ctx, c.ID, seatID, sessID, spentMinutes, clarifyText, caseflow.NativeQuestionRef{
		NextTurn:  true,
		SessionID: sessID,
		RunID:     runID,
		StepID:    stepID,
	})
	if err != nil {
		return AutonomousSolveResult{}, err
	}
	return AutonomousSolveResult{
		CaseID:             c.ID,
		SeatID:             seatID,
		SessionID:          sessID,
		Mode:               "execute",
		Output:             out.Text,
		MergeCommitSHA:     mergeSHA,
		ResultingHillState: nextState,
		Steps:              s.ListCaseSteps(c.ID, c.Zone, c.Zone),
	}, nil
}

func (s *Service) completeAutonomousVerified(
	ctx context.Context,
	c *caseflow.Case,
	seatID, sessID string,
	spentMinutes int,
	outputText, mergeSHA, prURL, reason string,
) (AutonomousSolveResult, error) {
	events, err := s.store.ReadCase(ctx, c.ID, 0)
	if err != nil {
		return AutonomousSolveResult{}, err
	}
	if reason := s.pendingPeerReview(ctx, c, events); reason != "" {
		return s.escalateSolveFailure(ctx, c, archetype.Seat{SeatID: seatID}, sessID, spentMinutes, reason, events[len(events)-1].Seq)
	}
	pending, seq, err := pendingCheckpointsFromEvents(events)
	var checkpoint caseCheckpoint
	if len(pending) > 0 {
		checkpoint = pending[len(pending)-1]
	}
	if err != nil {
		return AutonomousSolveResult{}, err
	}
	if checkpoint.Head != "" {
		fresh, events, err := s.LoadCaseWithEvents(ctx, c.ID)
		if err != nil {
			return AutonomousSolveResult{}, err
		}
		result, err := s.reconcileCheckpoint(ctx, fresh, events, true, spentMinutes)
		if err != nil {
			return AutonomousSolveResult{}, err
		}
		if result != nil {
			result.Output = outputText
			return *result, nil
		}
		return s.escalateAutonomousSolveFailure(ctx, c, archetype.Seat{SeatID: seatID}, sessID, spentMinutes, checkpointBlock(checkpoint))
	}
	if l := pendingPostMerge(events); l != nil {
		reason := "PR 병합 후 " + l.Check.verifier() + " 검증 대기 · " + l.HeadSHA
		err := s.appendCaseIfSeq(ctx, c.ID, seq, hillMoveEvent(c, caseflow.CellRunning, caseflow.Coordinating, spentMinutes, seatID, sessID, reason))
		var am *CaseAutoMergeResult
		if err == nil && c.AutoMergeOnVerify {
			result := s.autoMergePublishedCase(ctx, c.ID, true)
			am = &result
		}
		return AutonomousSolveResult{CaseID: c.ID, SeatID: seatID, SessionID: sessID, Mode: "execute", AutoMergeResult: am, Output: outputText + "\n" + reason, MergeCommitSHA: mergeSHA, PullRequestURL: prURL, ResultingHillState: caseflow.Coordinating}, err
	}
	if c.BackMerge != nil {
		err := s.appendCaseIfSeq(ctx, c.ID, seq, hillMoveEvent(c, caseflow.CellRunning, caseflow.Coordinating, spentMinutes, seatID, sessID, "충돌 해소 작업 종료 · 원격 병합 확인 대기"))
		return AutonomousSolveResult{CaseID: c.ID, SeatID: seatID, SessionID: sessID, Mode: "execute", Output: outputText, MergeCommitSHA: mergeSHA, PullRequestURL: prURL, ResultingHillState: caseflow.Coordinating}, err
	}
	if err := s.appendCaseIfSeq(ctx, c.ID, seq, hillMoveEvent(c, caseflow.CellRunning, caseflow.Verified, spentMinutes, seatID, sessID, reason)); err != nil {
		return AutonomousSolveResult{}, err
	}
	issueSyncErr := s.syncLinkedIssuesAfterCaseVerified(ctx, c, seatID, sessID, prURL)
	var autoMergePtr *CaseAutoMergeResult
	if am := s.AutoMergeVerifiedCasePR(ctx, c.ID); am.Attempted || am.SkippedReason != "" || am.Error != "" {
		amCopy := am
		autoMergePtr = &amCopy
	}
	return AutonomousSolveResult{
		CaseID:             c.ID,
		SeatID:             seatID,
		SessionID:          sessID,
		Mode:               "execute",
		Output:             outputText,
		MergeCommitSHA:     mergeSHA,
		PullRequestURL:     prURL,
		AutoMergeResult:    autoMergePtr,
		IssueSyncError:     issueSyncErr,
		ResultingHillState: caseflow.Verified,
		Steps:              s.ListCaseSteps(c.ID, c.Zone, c.Zone),
	}, nil
}

// markLinkedIssuesVerified advances issues actively linked to caseID from open/triaged/in_case to verified
// once the case reaches Verified/Closed, and attaches the case's PR URL/ref onto the issue automatically.
func (s *Service) markLinkedIssuesVerified(ctx context.Context, caseID, prURL string) error {
	cid := strings.TrimSpace(caseID)
	if cid == "" {
		return nil
	}
	allIssues, err := s.ListIssues(ctx, zone.Secure)
	if err != nil {
		log.Printf("warn: markLinkedIssuesVerified(%s): list issues failed: %v", cid, err)
		return err
	}
	cleanPRURL := strings.TrimSpace(prURL)
	prRef := ""
	if cleanPRURL != "" {
		c, err := s.LoadCase(ctx, cid)
		if err != nil || c == nil {
			cleanPRURL = ""
		} else if pr, ok := s.githubCasePR(c, "", 0, cleanPRURL); ok {
			cleanPRURL = pr.URL
			prRef = fmt.Sprintf("github:%s#%d", pr.Repo, pr.Number)
		} else if !gitlabMRURLRe.MatchString(cleanPRURL) {
			cleanPRURL = ""
		}
	}
	var errs []error
	for _, iss := range allIssues {
		if strings.TrimSpace(iss.ActiveCaseID) != cid {
			continue
		}
		updated := iss
		changed := false
		switch updated.Status {
		case delivery.IssueOpen, delivery.IssueTriaged, delivery.IssueInCase:
			updated.Status = delivery.IssueVerified
			changed = true
		}
		if cleanPRURL != "" {
			refKey := prRef
			if refKey == "" {
				refKey = cleanPRURL
			}
			if !slices.Contains(updated.ExternalPRRefs, refKey) {
				updated.ExternalPRRefs = append(updated.ExternalPRRefs, refKey)
				changed = true
			}
			if updated.ExternalPRURLs == nil {
				updated.ExternalPRURLs = make(map[string]string)
			}
			if updated.ExternalPRURLs[refKey] != cleanPRURL {
				updated.ExternalPRURLs[refKey] = cleanPRURL
				changed = true
			}
		}
		if changed {
			if uErr := s.UpdateIssue(ctx, updated); uErr != nil {
				// Retry once on transient failure before logging and collecting the error.
				if retryErr := s.UpdateIssue(ctx, updated); retryErr != nil {
					log.Printf("warn: markLinkedIssuesVerified(%s): update issue %s failed: %v", cid, updated.IssueID, retryErr)
					errs = append(errs, fmt.Errorf("issue %s: %w", updated.IssueID, retryErr))
				}
			}
		}
	}
	return errors.Join(errs...)
}

// syncLinkedIssuesAfterCaseVerified runs markLinkedIssuesVerified after a case reaches Verified/Closed
// and surfaces any final error to the operator via case output history and a non-blocking Inbox decision
// so linked-issue sync can be retried without repeating completed work or PR creation.
func (s *Service) syncLinkedIssuesAfterCaseVerified(ctx context.Context, c *caseflow.Case, seatID, sessID, prURL string) string {
	if c == nil || strings.TrimSpace(c.ID) == "" {
		return ""
	}
	err := s.markLinkedIssuesVerified(ctx, c.ID, prURL)
	if err == nil {
		return ""
	}
	s.recordLinkedIssueSyncFailure(ctx, c, seatID, sessID, prURL, err)
	return err.Error()
}

func (s *Service) recordLinkedIssueSyncFailure(ctx context.Context, c *caseflow.Case, seatID, sessID, prURL string, syncErr error) {
	if c == nil || syncErr == nil {
		return
	}
	errText := s.redactObservabilityText(syncErr.Error())
	cleanPR := strings.TrimSpace(prURL)
	_ = s.RecordCaseAgentOutput(c.Zone, CaseAgentOutputEntry{
		CaseID:         c.ID,
		TaskID:         "linked_issue_sync",
		SeatID:         seatID,
		SessionID:      sessID,
		Zone:           c.Zone,
		Mode:           "issue_sync",
		Status:         "failed",
		RuntimeError:   errText,
		RequestSummary: "케이스 완료 후 연결 이슈 verified/PR 동기화 실패",
		Excerpt:        fmt.Sprintf("연결 이슈 동기화에 실패했습니다(완료된 작업·PR은 유지됨): %s", errText),
	})

	// Avoid duplicating an already-open retry_issue_sync Inbox decision on the same case.
	hasOpenSyncDecision := false
	if loaded, err := s.LoadCase(ctx, c.ID); err == nil && loaded != nil {
		for _, d := range loaded.Decisions {
			if !d.Resolved && hasDecisionOption(d, "retry_issue_sync") {
				hasOpenSyncDecision = true
				break
			}
		}
	}
	if !hasOpenSyncDecision && s.store != nil {
		evidence := []string{errText}
		if cleanPR != "" {
			evidence = append(evidence, "연결 대상 PR: "+cleanPR)
		}
		dec := caseflow.DecisionItem{
			DecisionID:       fmt.Sprintf("dec_issue_sync_%s_%x", strings.ToLower(sanitizeSeatFilename(c.ID)), time.Now().UTC().UnixNano()),
			Zone:             c.Zone,
			CaseID:           c.ID,
			RefID:            cleanPR,
			Kind:             caseflow.KindRetriesExhausted,
			RiskTier:         caseflow.RiskLow,
			BlockingCase:     false,
			Headline:         fmt.Sprintf("케이스 %s 완료 후 연결 이슈 동기화 실패", c.ID),
			BlockingImpact:   "케이스와 PR은 완료되었으나 연결 이슈의 verified/PR 반영에 실패해 릴리즈가 차단될 수 있습니다",
			TriedAndEvidence: evidence,
			Options: []caseflow.DecisionOption{
				{
					OptionID:        "retry_issue_sync",
					Label:           "(권장) 연결 이슈 동기화만 재시도",
					ExpectedOutcome: "완료된 코드·PR을 다시 실행하지 않고 누락된 연결 이슈의 verified 상태와 PR 링크만 갱신합니다",
					Risk:            "없음 (이슈 메타데이터만 갱신)",
				},
			},
			ApproveOptions: []string{"retry_issue_sync"},
			SystemActions:  []string{"defer"},
			Recommendation: "retry_issue_sync",
		}
		if decBytes, mErr := json.Marshal(dec); mErr == nil {
			_, _ = s.store.AppendCase(ctx, c.ID, ledger.Event{
				Type:   ledger.DecisionRequested,
				CaseID: c.ID,
				Zone:   c.Zone,
				Actor:  ledger.Actor{Kind: "coordinator", ID: "nerv"},
				Data:   decBytes,
			})
		}
	}
	s.notifyRuntimeChange(c.Zone)
}

func hasDecisionOption(d caseflow.DecisionItem, optionID string) bool {
	for _, opt := range d.Options {
		if opt.OptionID == optionID {
			return true
		}
	}
	return false
}

func (s *Service) latestProtectedPathsAllowed(ctx context.Context, caseID string, fallback bool) bool {
	if s.store == nil || strings.TrimSpace(caseID) == "" {
		return fallback
	}
	if fresh, err := s.LoadCase(ctx, caseID); err == nil && fresh != nil {
		return fresh.ProtectedPathsAllowed()
	}
	return fallback
}

// syncLinkedIssuesForCaseOnly retries ONLY linked-issue verified status and PR URL linking
// for an already Verified/Closed case, without repeating agent execution or PR creation.
func (s *Service) syncLinkedIssuesForCaseOnly(ctx context.Context, c *caseflow.Case) error {
	if c == nil {
		return errors.New("case is required")
	}
	if c.Aborted || (c.State != caseflow.Verified && c.State != caseflow.Closed) {
		return fmt.Errorf("case %s is in state %s; linked issue sync retry requires verified or closed case", c.ID, c.State)
	}
	prURLs := make([]string, 0, len(c.PullRequests)+1)
	seenPR := make(map[string]bool)
	addPR := func(u string) {
		u = strings.TrimSpace(u)
		if u == "" || seenPR[u] {
			return
		}
		seenPR[u] = true
		prURLs = append(prURLs, u)
	}
	for _, pr := range c.PullRequests {
		addPR(pr.URL)
	}
	for _, d := range c.Decisions {
		if hasDecisionOption(d, "retry_issue_sync") && (strings.HasPrefix(d.RefID, "https://") || strings.HasPrefix(d.RefID, "http://")) {
			addPR(d.RefID)
		}
	}
	if len(prURLs) == 0 {
		if err := s.markLinkedIssuesVerified(ctx, c.ID, ""); err != nil {
			s.recordLinkedIssueSyncFailure(ctx, c, c.AssignedSeat, c.AssignedSession, "", err)
			return err
		}
	} else {
		var errs []error
		for _, u := range prURLs {
			if err := s.markLinkedIssuesVerified(ctx, c.ID, u); err != nil {
				errs = append(errs, err)
			}
		}
		if err := errors.Join(errs...); err != nil {
			s.recordLinkedIssueSyncFailure(ctx, c, c.AssignedSeat, c.AssignedSession, prURLs[len(prURLs)-1], err)
			return err
		}
	}
	_ = s.RecordCaseAgentOutput(c.Zone, CaseAgentOutputEntry{
		CaseID:         c.ID,
		TaskID:         "linked_issue_sync",
		SeatID:         c.AssignedSeat,
		SessionID:      c.AssignedSession,
		Zone:           c.Zone,
		Mode:           "issue_sync",
		Status:         "completed",
		RequestSummary: "연결 이슈 verified/PR 동기화 재시도 완료",
		Excerpt:        "완료된 케이스의 연결 이슈 상태와 PR 링크를 정상 동기화했습니다.",
	})
	s.notifyRuntimeChange(c.Zone)
	return nil
}

// SyncLinkedIssuesForVerifiedCase retries ONLY linked-issue verified/PR synchronization for an
// already Verified or Closed case without repeating completed work or PR creation, and resolves
// any open retry_issue_sync Inbox decision once synchronization succeeds.
func (s *Service) SyncLinkedIssuesForVerifiedCase(ctx context.Context, caseID string) error {
	cid := strings.TrimSpace(caseID)
	if cid == "" {
		return errors.New("case_id is required")
	}
	c, err := s.LoadCase(ctx, cid)
	if err != nil {
		return err
	}
	if c == nil {
		return fmt.Errorf("case %q not found", cid)
	}
	if err := s.syncLinkedIssuesForCaseOnly(ctx, c); err != nil {
		return err
	}
	for _, d := range c.Decisions {
		if !d.Resolved && hasDecisionOption(d, "retry_issue_sync") {
			_ = s.resolveDecisionRecordOnly(ctx, c, c.ID, d.DecisionID, "retry_issue_sync", "self_reported_programmatic", "", nil)
		}
	}
	return nil
}
