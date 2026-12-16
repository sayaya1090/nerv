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
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type autonomousSolvePrep struct {
	c          *caseflow.Case
	seats      map[string]archetype.Seat
	seat       archetype.Seat
	del        port.DelegateAdapter
	sessID     string
	resetSteps bool
	resetFresh bool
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
	c, err := s.LoadCase(ctx, cleanCaseID)
	if err != nil {
		return nil, err
	}
	if err := s.checkZoneAllowedByTier(c.Zone); err != nil {
		return nil, err
	}
	if c.ParentCase != "" {
		return nil, fmt.Errorf("handoff execution is managed by case %s", c.ParentCase)
	}
	// Auto-resolve pending agent-clarify / retries-exhausted decisions when the operator explicitly starts or reassigns
	// an autonomous solve from the Case detail screen, while keeping governance decisions (declassify/deploy/pact) blocking.
	for _, d := range c.Decisions {
		if d.Resolved || !d.BlockingCase {
			continue
		}
		switch d.Kind {
		case caseflow.KindAgentClarify:
			_ = s.ResolveDecision(ctx, c.ID, d.DecisionID, "resume_autonomous")
		case caseflow.KindRetriesExhausted:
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
	if !hasSeat && strings.TrimSpace(req.SeatID) == "" {
		seatIDs := make([]string, 0, len(seats))
		for k := range seats {
			seatIDs = append(seatIDs, k)
		}
		slices.Sort(seatIDs)
		for _, k := range seatIDs {
			cand := seats[k]
			if cand.Zone == c.Zone {
				seat = cand
				hasSeat = true
				break
			}
		}
	}
	if !hasSeat {
		return nil, fmt.Errorf("no compatible seat provisioned for case %s", c.ID)
	}
	if err := s.checkZoneAllowedByTier(seat.Zone); err != nil {
		return nil, err
	}
	if !zone.CanFlowDirect(c.Zone, seat.Zone) || (seat.Zone == zone.Secure && c.Zone == zone.Open) {
		return nil, fmt.Errorf("%w: cannot run %s seat %q on %s case %q",
			zone.ErrZoneWriteDownDenied, seat.Zone, seat.SeatID, c.Zone, c.ID)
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
	return &autonomousSolvePrep{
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
	instForTurn, markInstDelivered := s.seatInstructionsForTurn(seat, sessID, resetFresh)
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
	stepInstForTurn, markStepInstDelivered := s.seatInstructionsForTurn(stepSeat, stepSessID, resetFresh)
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
	stepCondition string,
) autonomousIntegrationResult {
	needStepTests := stepCondition == "go-test" || stepCondition == "change+go-test"
	if usePR {
		if needStepTests {
			if testErr := s.checkStepTests(ctx, committedCell, stepID); testErr != nil {
				if saveErr := checkpoint.record(ctx, s, c, committedCell); saveErr != nil {
					return autonomousIntegrationResult{fatalErr: saveErr}
				}
				return autonomousIntegrationResult{incompleteMsg: testErr.Error()}
			}
		}
		createdPR, prErr := s.deliverCasePR(ctx, c, seat, sessID, stepID, committedCell, targetBranch, reportText, prConn, prCreator)
		if prErr != nil {
			_ = checkpoint.record(context.WithoutCancel(ctx), s, c, committedCell)
			return autonomousIntegrationResult{escalateMsg: prErr.Error()}
		}
		if err := s.clearCaseCheckpointsForScope(ctx, c, checkpoint.Step, checkpoint.Repo, checkpoint.Branch); err != nil {
			return autonomousIntegrationResult{fatalErr: err}
		}
		checkpoint.Head, checkpoint.Base = "", ""
		_ = s.cells.Cleanup(context.WithoutCancel(ctx), committedCell)
		return autonomousIntegrationResult{
			mergeSHA: committedCell.HeadSHA,
			prURL:    createdPR.URL,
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
		if testErr := s.checkStepTests(ctx, candidate, stepID); testErr != nil {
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
	if err := s.clearCaseCheckpointsForScope(ctx, c, checkpoint.Step, checkpoint.Repo, checkpoint.Branch); err != nil {
		return autonomousIntegrationResult{fatalErr: err}
	}
	checkpoint.Head, checkpoint.Base = "", ""
	return autonomousIntegrationResult{mergeSHA: mergedHead}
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
	if err := s.EscalateCaseForAgentClarify(ctx, c.ID, seatID, sessID, spentMinutes, clarifyText, caseflow.NativeQuestionRef{
		NextTurn:  true,
		SessionID: sessID,
		RunID:     runID,
		StepID:    stepID,
	}); err != nil {
		return AutonomousSolveResult{}, err
	}
	return AutonomousSolveResult{
		CaseID:             c.ID,
		SeatID:             seatID,
		SessionID:          sessID,
		Mode:               "execute",
		Output:             out.Text,
		MergeCommitSHA:     mergeSHA,
		ResultingHillState: caseflow.BlockedOnDecision,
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
	checkpoint, seq, err := s.pendingCaseCheckpoint(ctx, c.ID)
	if err != nil {
		return AutonomousSolveResult{}, err
	}
	if checkpoint.Head != "" {
		return s.escalateAutonomousSolveFailure(ctx, c, archetype.Seat{SeatID: seatID}, sessID, spentMinutes, fmt.Sprintf("미통합 작업 체크포인트(%s, %s, %s)가 남아 있어 verified 전이를 차단했습니다", checkpoint.Step, checkpoint.Seat, shortSHA(checkpoint.Head)))
	}
	if err := s.appendCaseIfSeq(ctx, c.ID, seq, hillMoveEvent(c, caseflow.CellRunning, caseflow.Verified, spentMinutes, seatID, sessID, reason)); err != nil {
		return AutonomousSolveResult{}, err
	}
	s.markLinkedIssuesVerified(ctx, c.ID, prURL)
	return AutonomousSolveResult{
		CaseID:             c.ID,
		SeatID:             seatID,
		SessionID:          sessID,
		Mode:               "execute",
		Output:             outputText,
		MergeCommitSHA:     mergeSHA,
		PullRequestURL:     prURL,
		ResultingHillState: caseflow.Verified,
		Steps:              s.ListCaseSteps(c.ID, c.Zone, c.Zone),
	}, nil
}

// githubPRRefFromURL converts a GitHub pull request URL (`https://github.com/owner/repo/pull/123`)
// into NERV's canonical external ref (`github:owner/repo#123`).
func githubPRRefFromURL(prURL string) string {
	trimmed := strings.TrimSpace(prURL)
	if trimmed == "" {
		return ""
	}
	const marker = "github.com/"
	idx := strings.Index(trimmed, marker)
	if idx < 0 {
		return ""
	}
	rest := strings.Trim(trimmed[idx+len(marker):], "/")
	parts := strings.Split(rest, "/")
	if len(parts) < 4 || parts[2] != "pull" {
		return ""
	}
	num := strings.TrimSpace(parts[3])
	if parts[0] == "" || parts[1] == "" || num == "" {
		return ""
	}
	return "github:" + parts[0] + "/" + parts[1] + "#" + num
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
	prRef := githubPRRefFromURL(cleanPRURL)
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
