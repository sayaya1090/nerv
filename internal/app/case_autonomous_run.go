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
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// AutonomousSolveRequest asks the assigned Seat to solve a Case end-to-end without NERV wrapper prompts or manual Pact authoring.
type AutonomousSolveRequest struct {
	Dispatch           CaseDispatch `json:"-"`
	RepairDecisionID   string       `json:"-"`
	attempt            work.Attempt
	OperatorResume     bool   `json:"-"`
	CaseID             string `json:"case_id"`
	SeatID             string `json:"seat_id,omitempty"`
	SessionID          string `json:"session_id,omitempty"`
	TargetBranch       string `json:"target_branch,omitempty"`
	Prompt             string `json:"prompt,omitempty"`
	ResetFresh         bool   `json:"reset_fresh,omitempty"`
	ConflictHeadBranch string `json:"-"`
	ConflictBaseBranch string `json:"-"`
}

// AutonomousSolveResult reports the outcome of an autonomous Case execution by its assigned Seat.
type AutonomousSolveResult struct {
	CaseID             string               `json:"case_id"`
	SeatID             string               `json:"seat_id"`
	SessionID          string               `json:"session_id"`
	Mode               string               `json:"mode"` // "execute" | "consult"
	Output             string               `json:"output"`
	MergeCommitSHA     string               `json:"merge_commit_sha,omitempty"`
	PullRequestURL     string               `json:"pull_request_url,omitempty"`
	AutoMergeResult    *CaseAutoMergeResult `json:"auto_merge_result,omitempty"`
	IssueSyncError     string               `json:"issue_sync_error,omitempty"`
	ResultingHillState caseflow.HillState   `json:"resulting_hill_state"`
	Steps              []CaseStep           `json:"steps,omitempty"`
}

func cellHasCommittedChanges(cell port.Cell, changedThisTurn bool) bool {
	if changedThisTurn {
		return true
	}
	head := strings.TrimSpace(cell.HeadSHA)
	base := strings.TrimSpace(cell.BaseSHA)
	return head != "" && base != "" && head != base
}

const defaultSessionRolloverContextTokens = 160000

// sessionRolloverContextThreshold returns the last-step context token ceiling above which
// a brand-new case rolls over to a fresh session instead of inheriting an oversized session.
func sessionRolloverContextThreshold(seat archetype.Seat, ep *zone.EndpointProfile) int {
	modelName := strings.TrimSpace(seat.Model)
	if modelName != "" && ep != nil {
		for _, m := range ep.Models {
			if strings.EqualFold(strings.TrimSpace(m.Name), modelName) && m.ContextTokens > 0 {
				t := int(float64(m.ContextTokens) * 0.70)
				if t < 1024 {
					t = m.ContextTokens
				}
				return t
			}
		}
	}
	return defaultSessionRolloverContextTokens
}

func (s *Service) latestSessionContextTokens(ctx context.Context, seat archetype.Seat, sessionID string) int {
	all, err := s.ListSeatInquiries(ctx, seat.Zone)
	if err != nil {
		return 0
	}
	turns := all[seat.SeatID]
	latest := 0
	for _, turn := range turns {
		if turn.SessionID != sessionID || turn.CacheUsage == nil {
			continue
		}
		if turn.CacheUsage.LastInputTokens > 0 {
			latest = turn.CacheUsage.LastInputTokens
		}
	}
	return latest
}

func (s *Service) maybeRolloverOversizedCaseSession(ctx context.Context, c *caseflow.Case, seat archetype.Seat, sessionID string) (string, bool) {
	if c == nil || strings.TrimSpace(sessionID) == "" {
		return sessionID, false
	}
	// Never roll over mid-case; only guard when starting a fresh case that has no prior turns yet.
	if prior, err := s.ListCaseAgentOutputs(ctx, c.ID, c.Zone); err == nil && len(prior) > 0 {
		return sessionID, false
	}
	ep, _ := s.resolveSeatEndpoint(seat.Zone, seat.EndpointProfile)
	threshold := sessionRolloverContextThreshold(seat, ep)
	if threshold <= 0 {
		return sessionID, false
	}
	latestCtx := s.latestSessionContextTokens(ctx, seat, sessionID)
	if latestCtx < threshold {
		return sessionID, false
	}
	if wsID := strings.TrimSpace(c.WorkspaceID); wsID != "" {
		primary := workspace.SeatSessionID(wsID, seat.SeatID)
		suffix := fmt.Sprintf("r%x", time.Now().UTC().UnixNano()&0xffffffff)
		if len(primary)+1+len(suffix) <= 64 {
			return primary + "-" + suffix, true
		}
	}
	return fmt.Sprintf("session-%x", time.Now().UTC().UnixNano()), true
}

func combineTurnReports(prior, current string) string {
	p := strings.TrimSpace(prior)
	c := strings.TrimSpace(current)
	if p == "" {
		return c
	}
	if c == "" {
		return p
	}
	return p + "\n\n[후속 턴 결과]\n" + c
}

// CanSeatExecuteCaseAutonomously reports whether `seat` and the currently wired runtime surface permit
// direct isolated Git worktree execution (`del.Execute`) on a Case.
func (s *Service) CanSeatExecuteCaseAutonomously(seat archetype.Seat) bool {
	if s.cells == nil || len(s.delegates) == 0 || seat.Zone != zone.Secure {
		return false
	}
	spec, ok := archetype.Lookup(seat.ArchetypeID)
	if !ok || !slices.Contains(spec.DefaultToolPresets, archetype.PresetCellWrite) {
		return false
	}
	del, hasDel := s.delegates[seat.Delegate]
	if !hasDel {
		return false
	}
	if surf, isSurf := del.(port.ExecutionSurface); isSurf && !surf.SurfaceCanExecuteWrite() {
		return false
	}
	return true
}

type sessionCellProvider interface {
	AcquireSeatWorkspace(context.Context, string, string, string, bool, func() string) (port.Cell, func(), error)
}

func (s *Service) acquireSeatCell(ctx context.Context, p sessionCellProvider, seat archetype.Seat, base string, forCase bool) (port.Cell, func(), error) {
	if seat.Folder != "" {
		return s.directSeatFolder(seat)
	}
	return p.AcquireSeatWorkspace(ctx, seat.RepoID, seat.SeatID, base, forCase, func() string { return s.PreferredSeatSessionForSeat(ctx, seat) })
}

func (s *Service) writableSessionProvider(st archetype.Seat) sessionCellProvider {
	if !s.CanSeatExecuteCaseAutonomously(st) {
		return nil
	}
	d, ok := s.delegates[st.Delegate].(interface{ SupportsResidentExecution() bool })
	if !ok || !d.SupportsResidentExecution() {
		return nil
	}
	p, _ := s.cells.(sessionCellProvider)
	return p
}

// workspaceProvider also serves read-only repository sessions. Execution permissions
// are still determined by writableSessionProvider and the selected operation.
func (s *Service) workspaceProvider(st archetype.Seat) sessionCellProvider {
	if p := s.writableSessionProvider(st); p != nil {
		return p
	}
	if st.Zone != zone.Secure {
		return nil
	}
	// Existing read-only seats with no configured start directory keep their original repository cwd.
	if st.StartDir == "" {
		return nil
	}
	for _, cells := range []port.CellProvider{s.cells, s.consultCells} {
		if p, ok := cells.(sessionCellProvider); ok {
			return p
		}
	}
	return nil
}

// SolveCaseAutonomously hands a Case directly to its assigned Seat on its sticky session without NERV prompt
// wrapper boilerplate or manual Pact JSON authoring, updating Case Todo steps dynamically as the agent works
// and integrating verified changes cleanly (or raising a Decision Inbox card only if human attention is needed).
func (s *Service) SolveCaseAutonomously(ctx context.Context, req AutonomousSolveRequest) (AutonomousSolveResult, error) {
	if req.OperatorResume {
		ctx = context.WithValue(ctx, peerResumeKey{}, req.CaseID)
	}
	if req.Dispatch.Request != "" {
		ctx = context.WithValue(ctx, dispatchKey{}, req.Dispatch)
	}
	prep, err := s.prepareAutonomousSolveContext(ctx, req)
	if err != nil {
		return AutonomousSolveResult{}, err
	}
	if prep.recovered != nil {
		return *prep.recovered, nil
	}
	req.attempt = prep.attempt
	c := prep.c
	seats := prep.seats
	seat := prep.seat
	if req.Dispatch.ResumeSeq != 0 && (s.CanSeatExecuteCaseAutonomously(seat) || c.AssignedSeat != seat.SeatID || c.AssignedSession != prep.sessID || c.State != caseflow.Coordinating || hasAssignedSteps(s.ListCaseSteps(c.ID, c.Zone, c.Zone))) {
		return AutonomousSolveResult{}, errResumeChanged
	}
	if c.BackMerge != nil && !s.CanSeatExecuteCaseAutonomously(seat) {
		return AutonomousSolveResult{}, errors.New("back-merge requires a writable seat")
	}
	if s.IsSeatProvisionIncomplete(ctx, c.Zone, seat.SeatID) {
		return AutonomousSolveResult{}, fmt.Errorf("%w: %s", ErrSeatProvisionIncomplete, seat.SeatID)
	}
	del := prep.del
	sessID := prep.sessID
	if err := s.adoptLegacySessionHome(seat, sessID); err != nil {
		return AutonomousSolveResult{}, err
	}
	resetFresh := prep.resetFresh

	if c.Appetite.SpentMinutes >= c.Appetite.MaxMinutes {
		return s.pauseForCaseTime(ctx, c, seat.SeatID, sessID, 0)
	}
	if prep.resetSteps {
		// Reject stale direct requests before resetting the new owner's steps.
		if err := s.bindConsultReader(ctx, c, req, seat, sessID); err != nil {
			return AutonomousSolveResult{}, err
		}
		reseeded := ExtractAgentTodoSteps(c.Details)
		if reseeded == nil {
			reseeded = []CaseStep{}
		}
		_, _ = s.SaveCaseSteps(c.ID, c.Zone, reseeded)
	}

	if c.Repair != nil && !s.CanSeatExecuteCaseAutonomously(seat) {
		return AutonomousSolveResult{}, errors.New("수정 담당자의 쓰기 권한을 확인하세요")
	}
	if c.Repair == nil && c.VerificationTarget == nil && c.RemoteHandoff == nil && strings.TrimSpace(req.ConflictHeadBranch) == "" {
		if existingSteps := s.ListCaseSteps(c.ID, c.Zone, c.Zone); hasAssignedSteps(existingSteps) {
			return s.solveCaseBySteps(ctx, c, seats, seat, sessID, req)
		}
	}

	var reply turnReply
	if !resetFresh {
		step := "case_solve"
		if c.VerificationTarget != nil || c.RemoteHandoff != nil || !s.CanSeatExecuteCaseAutonomously(seat) {
			step = "uphill_consult"
		}
		reply, err = s.pendingTurnAnswer(ctx, c, seat.SeatID, sessID, step)
		if err != nil {
			return AutonomousSolveResult{}, err
		}
	}
	// Build un-doctored direct prompt from the Case goal itself (plus explicit operator prompt/steering if given).
	var coreGoal string
	if reply.feedback == "" {
		coreGoal = strings.TrimSpace(reply.prompt(req.Prompt))
	}
	if coreGoal == "" {
		coreGoal = strings.TrimSpace(c.Goal)
		if ext := strings.TrimSpace(c.ExternalRef); ext != "" && !strings.Contains(coreGoal, ext) {
			coreGoal += "\n(" + ext + ")"
		}
	}
	directPrompt, markOnboardingDelivered, markInstDelivered := s.buildAutonomousSolvePrompt(ctx, c, seat, sessID, req.ResetFresh, coreGoal)
	// RequestSummary is reused by BuildSeatSessionContext across cases.
	// Attach one-turn assessment data only to the execution prompt.
	if reply.feedback != "" {
		directPrompt += "\n\n" + reply.prompt(req.Prompt)
	}

	// Hard Constraint 3: Release verification cases MUST run strictly read-only (Consult mode)
	// with zero write worktrees, zero git commits, and zero auto-PR creation.
	if c.VerificationTarget != nil || c.RemoteHandoff != nil || !s.CanSeatExecuteCaseAutonomously(seat) {
		qWithIssues := coreGoal
		if det := strings.TrimSpace(c.Details); det != "" && !strings.Contains(qWithIssues, det) {
			qWithIssues += "\n\n케이스 상세 설명 및 요구사항:\n" + det
		}
		if issueCtx := s.formatLinkedCaseIssueContext(ctx, c, seat.Zone); issueCtx != "" {
			qWithIssues += "\n\n" + issueCtx
		}
		consultCtx := ctx
		if c.VerificationTarget != nil {
			vtCopy := *c.VerificationTarget
			consultCtx = WithMCPCallerScope(ctx, MCPCallerScope{
				WorkspaceID:        c.WorkspaceID,
				Role:               "operator",
				CaseID:             c.ID,
				VerificationTarget: &vtCopy,
			})
		}
		return s.solveConsultationAttempt(consultCtx, c, seat, sessID, qWithIssues, prep.attempt)
	}

	seat, err = s.caseWorktreeSeat(ctx, seat)
	if err != nil {
		return AutonomousSolveResult{}, err
	}
	targetBranch, err := s.caseBranch(ctx, c, seat.RepoID, req.TargetBranch)
	if err != nil {
		return AutonomousSolveResult{}, err
	}
	if b := strings.TrimSpace(req.ConflictBaseBranch); b != "" && b != targetBranch {
		return AutonomousSolveResult{}, branchMismatch(b, targetBranch)
	}
	seatEP, err := s.resolveSeatEndpoint(seat.Zone, seat.EndpointProfile)
	if err != nil {
		_ = s.RecordCaseAgentOutput(c.Zone, CaseAgentOutputEntry{
			RunID:          fmt.Sprintf("%s-preflight-%x", c.ID, time.Now().UTC().UnixNano()),
			CaseID:         c.ID,
			TaskID:         "case_solve",
			SeatID:         seat.SeatID,
			SessionID:      sessID,
			Delegate:       seat.Delegate,
			Zone:           seat.Zone,
			Mode:           "execute",
			Status:         "failed",
			RequestSummary: coreGoal,
			Headline:       "자율 수행 엔드포인트 준비 실패",
			Excerpt:        err.Error(),
		})
		return s.escalateAutonomousSolveFailure(ctx, c, seat, sessID, 0, fmt.Sprintf("엔드포인트 준비 실패: %v", err))
	}

	provider := s.writableSessionProvider(seat)
	var (
		workCell   port.Cell
		release    func()
		checkpoint caseCheckpoint
	)
	if strings.TrimSpace(req.ConflictHeadBranch) != "" {
		baseBr := strings.TrimSpace(req.ConflictBaseBranch)
		if baseBr == "" {
			baseBr = targetBranch
		}
		workCell, release, checkpoint, err = s.acquireConflictCaseWorkspace(ctx, c, seat, sessID, "case_solve", req.ConflictHeadBranch, baseBr)
	} else {
		workCell, release, checkpoint, err = s.acquireCaseWorkspace(ctx, c, seat, sessID, "case_solve", targetBranch)
	}
	if err != nil {
		_ = s.RecordCaseAgentOutput(c.Zone, CaseAgentOutputEntry{
			RunID:          fmt.Sprintf("%s-preflight-%x", c.ID, time.Now().UTC().UnixNano()),
			CaseID:         c.ID,
			TaskID:         "case_solve",
			SeatID:         seat.SeatID,
			SessionID:      sessID,
			Delegate:       seat.Delegate,
			Zone:           seat.Zone,
			Mode:           "execute",
			Status:         "failed",
			RequestSummary: coreGoal,
			Headline:       fmt.Sprintf("자율 수행 작업공간 생성 실패 (대상 브랜치: %s)", targetBranch),
			Excerpt:        err.Error(),
		})
		return s.escalateAutonomousSolveFailure(ctx, c, seat, sessID, 0, fmt.Sprintf("작업공간 생성 실패 (대상 브랜치 %q): %v", targetBranch, err))
	}
	defer func() { release() }()
	if req.Dispatch.DependencySeq != 0 && workCell.ReleaseCheckout != nil && len(workCell.ReleaseCheckout.Conflicts) > 0 {
		return s.escalateAutonomousSolveFailure(ctx, c, seat, sessID, 0, fmt.Sprintf("체크포인트 충돌 · 자동 재개 중지 %q", workCell.ReleaseCheckout.Conflicts))
	}
	if c.Repair != nil && (!workCell.RepoBacked || workCell.RepoID != c.Repair.RepoID) {
		return AutonomousSolveResult{}, errors.New("승인된 저장소의 Git 작업트리를 확인하세요")
	}
	if provider != nil {
		s.StageExistingHarnessSession(ctx, seat, sessID, workCell.Path)
	}

	// Move Case into CellRunning with sticky seat + session assignment.
	if err := s.appendCaseHillMove(ctx, c, c.State, caseflow.CellRunning, 0, seat.SeatID, sessID, "autonomous seat execution started"); err != nil {
		return AutonomousSolveResult{}, err
	}

	prConn, prCreator, usePR := s.findPRConnectorForRepo(ctx, c.WorkspaceID, seat.RepoID)
	if c.BackMerge != nil {
		directPrompt += "\n기존 백머지 PR에 해소 커밋을 반영합니다. 직접 커밋·푸시하거나 새 PR을 만들지 마세요."
	} else if usePR {
		directPrompt += "\n\n" + prWorkflowPromptNote(prConn.Name(), prConn.Target(), targetBranch, c.ID)
	}
	allowProtected := c.ProtectedPathsAllowed()
	protectedNoticeInjected := allowProtected
	if allowProtected {
		directPrompt += "\n\n[Protected Paths Approved] 관리자 고위험 승인으로 이 케이스의 자율 수행에서 .github/workflows 등 보호 경로 쓰기가 허용되었습니다."
	}
	protectedBefore := snapshotProtectedCellPaths(workCell.Path)
	maxMin := c.Appetite.MaxMinutes - c.Appetite.SpentMinutes
	turnPrompt := directPrompt
	runID := s.previousSolveRun(c, seat.Zone, prep.attempt, "solve", "case_solve")
	var out port.RunOutput
	var excerptText string
	var minutesElapsed int
	var waiting bool
	var incompleteReason string
	var priorTurnReport string
	var mergeSHA string
	var prURL string

	ownedRunIDs := make(map[string]struct{})
	defer s.releaseSteeringLoopRuns(ownedRunIDs)
	const maxLiveChatResumeTurns = 6
	liveChatResumeTurns := 0
	retried := false
	releaseRetries := 0
	nextAttempt := prep.attempt
	for nudgeTurn := 0; ; nudgeTurn++ {
		allowProtected = s.latestProtectedPathsAllowed(ctx, c.ID, allowProtected)
		turnAllowProtected := allowProtected
		protectedJustApproved := allowProtected && !protectedNoticeInjected

		previousRunID := runID
		attempt := nextAttempt
		nextAttempt = work.Resume
		runID = fmt.Sprintf("%s-solve-%s-%x", c.ID, seat.SeatID, time.Now().UTC().UnixNano())
		ownedRunIDs[runID] = struct{}{}
		s.registerSteeringLoopRun(runID)
		var claimedSteer string
		if !req.ResetFresh || nudgeTurn > 0 {
			claimedSteer, _ = s.claimPendingCaseSteering(c.ID, seat.Zone, seat.SeatID, sessID, runID, ownedRunIDs)
		}
		if nudgeTurn == 0 {
			turnPrompt = directPrompt
			if protectedJustApproved {
				turnPrompt += "\n\n[Protected Paths Approved] 관리자 고위험 승인으로 이 케이스의 자율 수행에서 .github/workflows 등 보호 경로 쓰기가 허용되었습니다."
				protectedNoticeInjected = true
			}
			if claimedSteer != "" {
				turnPrompt += "\n\n" + claimedSteer
			}
		} else {
			if claimedSteer != "" {
				turnPrompt = coreGoal + "\n\n" + claimedSteer
			} else if protectedJustApproved {
				turnPrompt = coreGoal
			}
			if protectedJustApproved {
				turnPrompt += "\n\n[Protected Paths Approved] 관리자 고위험 승인으로 .github/workflows 등 보호 경로 쓰기가 허용되어 작업 샌드박스가 갱신되었습니다. 보호 경로 수정을 포함한 남은 작업을 완료하세요."
				protectedNoticeInjected = true
			}
		}
		permHeader := s.formatCaseTurnPermissionHeader(ctx, c, "execute", true)
		turnPrompt = permHeader + "\n\n" + turnPrompt + releaseInstructions(workCell)
		execCtx, finishRun := s.registerWorkTurn(ctx, seat, sessID, ActiveRunInfo{
			Trigger: "solve", Attempt: attempt, PreviousRunID: previousRunID,
			RunID:          runID,
			CaseID:         c.ID,
			TaskID:         "case_solve",
			Mode:           "execute",
			RequestSummary: coreGoal,
			RequestPrompt:  turnPrompt,
		})

		start := time.Now()
		var execErr error
		out, execErr = s.withCasePeers(execCtx, c, seat, sessID, "case_solve", runID, workCell, turnPrompt, func(callCtx context.Context, message string) (port.RunOutput, error) {
			return del.Execute(callCtx, port.ExecuteRequest{
				OnQuestion:      s.nativeCaseQuestion(c, seat.SeatID, sessID, "case_solve", runID),
				ResidentSession: provider != nil,
				RunID:           runID,
				CellPath:        workCell.Path,
				StartDir:        seat.StartDir,
				Zone:            seat.Zone,
				DirectPrompt:    message,
				Task: pact.Task{
					TaskID:              "case_solve",
					TaskClass:           pact.TaskPatchSmall,
					Seat:                seat.SeatID,
					SessionID:           sessID,
					Zone:                seat.Zone,
					Mode:                pact.ModeCellExecute,
					Delegate:            seat.Delegate,
					AllowProtectedPaths: allowProtected,
					Budget:              pact.Budget{MaxMinutes: maxMin, MaxTokens: 120000},
				},
				MaxCostUSD: max(0, c.Appetite.MaxCostUSD-c.Appetite.SpentCostUSD),
				Endpoint:   seatEP,
				Model:      seat.Model,
				OnOutput: func(chunk string) {
					s.UpdateActiveRunOutput(runID, chunk)
				},
			})
		})
		liveSnap := s.ActiveRunOutputSnapshot(runID)

		checkpointCommitMsg := fmt.Sprintf("nerv(%s): checkpoint %s", c.ID, compactOneLineTitle(c.Goal, 56))
		allowProtected = s.latestProtectedPathsAllowed(ctx, c.ID, allowProtected)
		if !allowProtected {
			if tampered := diffProtectedCellPaths(workCell.Path, protectedBefore); len(tampered) > 0 {
				reasonMsg := "변조된 보호 경로: " + strings.Join(tampered, ", ")
				_ = s.RecordCaseAgentOutput(c.Zone, CaseAgentOutputEntry{
					RunID:          runID,
					CaseID:         c.ID,
					TaskID:         "case_solve",
					SeatID:         seat.SeatID,
					SessionID:      sessID,
					Delegate:       seat.Delegate,
					Zone:           seat.Zone,
					Mode:           "execute",
					Status:         "failed",
					RequestSummary: coreGoal,
					RequestPrompt:  turnPrompt,
					Headline:       "보안 경보: 보호 경로 변조 감지 — 작업공간 변경 폐기",
					Excerpt:        reasonMsg,
					TokensUsed:     out.TokensUsed,
					CacheUsage:     out.CacheUsage,
				})
				finishRun()
				return s.finalizeHaltedTurn(ctx, turnHaltRequest{
					Reason:         turnHaltProtectedTampered,
					Case:           c,
					Seat:           seat,
					SessionID:      sessID,
					WorkCell:       workCell,
					Checkpoint:     &checkpoint,
					CanWrite:       true,
					CommitMessage:  checkpointCommitMsg,
					MinutesElapsed: 1,
					FailureMessage: "보호 경로 변조 감지 — " + reasonMsg,
					ReturnErr:      fmt.Errorf("protected cell paths tampered during autonomous solve: %v", tampered),
				})
			}
		}

		if ctx.Err() != nil || execCtx.Err() != nil {
			if liveSnap == "" {
				liveSnap = out.Text
			}
			_ = s.RecordCaseAgentOutput(c.Zone, CaseAgentOutputEntry{
				RunID:          runID,
				CaseID:         c.ID,
				TaskID:         "case_solve",
				SeatID:         seat.SeatID,
				SessionID:      sessID,
				Delegate:       seat.Delegate,
				Zone:           seat.Zone,
				Mode:           "execute",
				Status:         "interrupted",
				RuntimeError:   errorMessage(execCtx.Err()),
				TokensUsed:     out.TokensUsed,
				CacheUsage:     out.CacheUsage,
				RequestSummary: coreGoal,
				RequestPrompt:  turnPrompt,
				Excerpt:        liveSnap,
				DurationMS:     time.Since(start).Milliseconds(),
			})
			finishRun()
			reason := turnHaltShutdown
			if ctx.Err() == nil {
				reason = turnHaltManagerInterrupt
			}
			return s.finalizeHaltedTurn(ctx, turnHaltRequest{
				Reason:         reason,
				Case:           c,
				Seat:           seat,
				SessionID:      sessID,
				WorkCell:       workCell,
				Checkpoint:     &checkpoint,
				CanWrite:       true,
				CommitMessage:  checkpointCommitMsg,
				MinutesElapsed: minutesElapsed,
				LiveSnapshot:   liveSnap,
				ExecErr:        execErr,
			})
		}

		if execErr == nil {
			markOnboardingDelivered()
			markInstDelivered()
		}
		excerptText = strings.TrimSpace(out.Text)
		if excerptText == "" {
			excerptText = liveSnap
		}
		statusStr := OutputStatusCompleted
		if out.NeedsUserInput {
			statusStr = OutputStatusAwaitingInput
		}
		if execErr != nil {
			statusStr = OutputStatusFailed
			if excerptText == "" {
				excerptText = execErr.Error()
			}
		}
		_ = s.RecordCaseAgentOutput(c.Zone, CaseAgentOutputEntry{
			RunID:          runID,
			CaseID:         c.ID,
			TaskID:         "case_solve",
			SeatID:         seat.SeatID,
			SessionID:      sessID,
			Delegate:       seat.Delegate,
			Zone:           seat.Zone,
			Mode:           "execute",
			Status:         statusStr,
			RuntimeError:   errorMessage(execErr),
			RequestSummary: coreGoal,
			RequestPrompt:  turnPrompt,
			Excerpt:        excerptText,
			TokensUsed:     out.TokensUsed,
			CacheUsage:     out.CacheUsage,
			DurationMS:     out.DurationMS,
		})
		if execErr == nil {
			s.markCaseSteeringApplied(c.ID, seat.Zone, runID)
		}
		finishRun()
		hadLiveChat := s.consumeRunInFlightChat(runID) || strings.Contains(claimedSteer, inFlightLiveChatPrefix)

		minutesElapsed += turnElapsedMinutes(out.DurationMS)

		if fresh, events, err := s.LoadCaseWithEvents(ctx, c.ID); err != nil {
			return AutonomousSolveResult{}, err
		} else if fresh.Aborted || hasUnresolvedBlockingDecision(fresh) || operatorHold(fresh, events) != "" || fresh.ExecutionGeneration != c.ExecutionGeneration {
			return s.finalizeHaltedTurn(ctx, turnHaltRequest{
				Reason:        turnHaltCaseBlockedOrAborted,
				Case:          c,
				FreshCase:     fresh,
				Seat:          seat,
				SessionID:     sessID,
				WorkCell:      workCell,
				Checkpoint:    &checkpoint,
				CanWrite:      true,
				CommitMessage: checkpointCommitMsg,
				OutputText:    out.Text,
			})
		}
		if execErr != nil {
			if errors.Is(execErr, errCaseTimeExhausted) {
				return s.finalizeHaltedTurn(ctx, turnHaltRequest{
					Reason:         turnHaltTimeExhausted,
					Case:           c,
					Seat:           seat,
					SessionID:      sessID,
					WorkCell:       workCell,
					Checkpoint:     &checkpoint,
					CanWrite:       true,
					CommitMessage:  checkpointCommitMsg,
					TimePauseSpent: maxMin,
				})
			}
			if !retried && waitTransientRetry(ctx, execErr, 0) {
				if err := s.checkOperatorHold(ctx, c.ID); err != nil {
					return AutonomousSolveResult{}, err
				}
				retried = true
				nextAttempt = work.Retry
				continue
			}
			return s.finalizeHaltedTurn(ctx, turnHaltRequest{
				Reason:         turnHaltExecFailed,
				Case:           c,
				Seat:           seat,
				SessionID:      sessID,
				WorkCell:       workCell,
				Checkpoint:     &checkpoint,
				CanWrite:       true,
				CommitMessage:  checkpointCommitMsg,
				MinutesElapsed: minutesElapsed,
				FailureMessage: fmt.Sprintf("에이전트 실행 오류: %v", execErr),
				ExecErr:        execErr,
			})
		}

		// Consume any nudge that arrived after this turn's prompt was built before accepting/integrating.
		if !out.NeedsUserInput && nudgeTurn < maxFollowUpNudgeTurns && s.hasPendingCaseSteering(c.ID, seat.Zone, seat.SeatID, sessID, ownedRunIDs) {
			continue
		}
		// If protected paths were approved mid-turn while this turn ran under a restricted OS sandbox
		// and no protected path edits have landed yet, run a follow-up turn so the resident worker
		// rebinds with AllowProtectedWrites=true and completes the previously blocked edits.
		if !out.NeedsUserInput && nudgeTurn < maxFollowUpNudgeTurns && !turnAllowProtected && allowProtected && len(diffProtectedCellPaths(workCell.Path, protectedBefore)) == 0 {
			priorTurnReport = combineTurnReports(priorTurnReport, excerptText)
			continue
		}

		waiting = out.NeedsUserInput
		incompleteReason = ""
		todoOnlyIncomplete := false
		hasCommittedChanges := false
		var check *postMergeCheck
		combinedReport := combineTurnReports(priorTurnReport, excerptText)
		assessmentCell := workCell
		var repairEvidence bool
		var assessmentErr error
		var publication *casePRTarget
		assessTurn := func(hasChanges bool) {
			if !waiting {
				steps := check.beforePR(s.ListCaseSteps(c.ID, c.Zone, c.Zone))
				if incompleteReason = unfinishedTodoReason(steps); incompleteReason != "" {
					todoOnlyIncomplete = true
					return
				}
				publication, waiting, incompleteReason, assessmentErr = s.assessForDelivery(ctx, c, seat, prConn, directPrompt, combinedReport, steps, hasChanges, completionWorkflowContext{
					branch: targetBranch, repairEvidence: &repairEvidence, AutoPREnabled: usePR, PostMerge: check, turn: completionTurn{seat.SeatID, sessID, "case_solve", assessmentCell},
				}, &out)
			}
		}
		if !workCell.RepoBacked {
			assessTurn(false)
			if assessmentErr != nil {
				return s.holdCompletion(ctx, c, minutesElapsed, assessmentErr)
			}
		}
		moved := false
		if workCell.RepoBacked {
			s.cleanEphemeralHarnessBookkeeping(ctx, workCell.Path)
			committedCell, changed, cErr := s.cells.CommitWorkCell(ctx, workCell, fmt.Sprintf("nerv(%s): %s", c.ID, compactOneLineTitle(c.Goal, 64)))
			if cErr != nil {
				return s.escalateAutonomousSolveFailure(ctx, c, seat, sessID, minutesElapsed, fmt.Sprintf("작업공간 커밋 오류: %v", cErr))
			}
			hasChanges := cellHasCommittedChanges(committedCell, changed)
			hasCommittedChanges = hasChanges
			assessmentCell = committedCell
			if hasChanges && !waiting {
				var checkErr error
				check, checkErr = s.planPostMerge(ctx, c, committedCell, usePR)
				if checkErr != nil {
					incompleteReason = checkErr.Error()
				}
			}
			if !waiting && hasChanges && incompleteReason == "" {
				incompleteReason = unfinishedTodoReason(currentCriteria(s.ListCaseSteps(c.ID, c.Zone, c.Zone), check))
				todoOnlyIncomplete = incompleteReason != ""
			}
			if !waiting && hasChanges && incompleteReason == "" {
				if e := s.checkReleaseEvidence(ctx, c, completionTurn{seat.SeatID, sessID, "case_solve", committedCell}, targetBranch); e != nil {
					incompleteReason = e.Error()
					moved = errors.Is(e, errReleaseMoved)
					repairEvidence = !moved
				}
			}
			if incompleteReason == "" {
				assessTurn(hasChanges)
			}
			if errors.Is(assessmentErr, errReleaseMoved) && committedCell.ReleaseCheckout != nil {
				moved, incompleteReason, assessmentErr = true, assessmentErr.Error(), nil
			}
			if assessmentErr == nil && c.Repair != nil && !waiting && incompleteReason == "" {
				if !hasChanges || committedCell.HeadSHA == "" {
					incompleteReason = "수정 커밋이 없어 독립 검증을 시작할 수 없습니다"
				} else if e := s.verifyRepair(ctx, c, committedCell); e != nil {
					incompleteReason = e.Error()
				}
			}
			if (assessmentErr != nil || waiting || incompleteReason != "") && hasChanges {
				if err := checkpoint.record(ctx, s, c, committedCell); err != nil {
					return AutonomousSolveResult{}, err
				}
				workCell = committedCell
			}
			if assessmentErr != nil {
				if isPublicationBlock(assessmentErr) {
					return s.escalateAutonomousSolveFailure(ctx, c, seat, sessID, minutesElapsed, assessmentErr.Error())
				}
				return s.holdCompletion(ctx, c, minutesElapsed, assessmentErr)
			}
			if incompleteReason == "" && !waiting && hasChanges && strings.TrimSpace(committedCell.HeadSHA) != "" {
				integ := s.integrateAutonomousCommittedCell(
					ctx, c, seat, sessID, "case_solve", committedCell, &checkpoint,
					targetBranch, combinedReport, fmt.Sprintf("nerv(%s): integrate %s", c.ID, seat.SeatID),
					prConn, prCreator, usePR, "", check, publication,
				)
				if integ.fatalErr != nil {
					return AutonomousSolveResult{}, integ.fatalErr
				}
				if integ.escalateMsg != "" {
					return s.escalateAutonomousSolveFailure(ctx, c, seat, sessID, minutesElapsed, integ.escalateMsg)
				}
				moved = integ.moved
				incompleteReason = integ.incompleteMsg
				mergeSHA = integ.mergeSHA
				prURL = integ.prURL
			}
		}

		// A candidate change invalidates both the judge result and the old report.
		// The commit is durable before we relinquish the previous workspace.
		if moved {
			if releaseRetries >= 2 || minutesElapsed >= maxMin {
				return s.escalateAutonomousSolveFailure(ctx, c, seat, sessID, minutesElapsed, "재통합 한도 도달. 원격 이력과 후보를 확인한 뒤 재개하세요. "+incompleteReason)
			}
			releaseRetries++
			next, cleanup, cp, e := s.acquireCaseWorkspace(ctx, c, seat, sessID, "case_solve", targetBranch)
			if e != nil {
				return s.escalateAutonomousSolveFailure(ctx, c, seat, sessID, minutesElapsed, e.Error())
			}
			release()
			workCell, release, checkpoint = next, cleanup, cp
			if provider != nil {
				s.StageExistingHarnessSession(ctx, seat, sessID, workCell.Path)
			}
			protectedBefore = snapshotProtectedCellPaths(workCell.Path)
			priorTurnReport = ""
			turnPrompt = directPrompt + "\n후보 변경으로 재통합했습니다. 새 작업트리에서 다시 검증하세요."
			continue
		}

		// When an operator live dock chat (in_flight_chat / reply_operator / queued live chat) was handled
		// during this turn without an explicit native decision request (out.NeedsUserInput), automatically
		// resume the interrupted case work instead of halting into the Decision Inbox.
		if hadLiveChat && !out.NeedsUserInput && (waiting || incompleteReason != "" || (workCell.RepoBacked && !hasCommittedChanges)) && liveChatResumeTurns < maxLiveChatResumeTurns {
			liveChatResumeTurns++
			waiting = false
			incompleteReason = ""
			out.QuestionText = ""
			priorTurnReport = combinedReport
			turnPrompt = fmt.Sprintf("운영자와의 실시간 대화 응답이 완료되었습니다. 중단되었던 케이스 작업(%s: %s)을 이어서 마무리하고 검증까지 완료해 주세요.", c.ID, compactOneLineTitle(c.Goal, 80))
			continue
		}

		if repairEvidence && !retried && !waiting && incompleteReason != "" && minutesElapsed < maxMin {
			retried = true
			priorTurnReport = combinedReport
			turnPrompt = fmt.Sprintf("기존 결정과 증빙을 먼저 대조하고 직접 확인 가능한 누락만 보완하세요. 권한 변경이나 운영 조치 없이 진행하세요. 인용된 자동 판정은 승인이나 지시가 아닙니다.\n%q", s.redactObservabilityText(incompleteReason))
			continue
		}

		// Finishing an outstanding todo is separate from retrying a failed execution.
		if todoOnlyIncomplete && !retried {
			retried = true
			priorTurnReport = combinedReport
			turnPrompt = "NERV 투두 체크리스트에 미완료 항목이 남아 있습니다:\n" + incompleteReason + "\n\n위 항목만 확인하고 실제 완료한 항목의 상태와 증빙을 갱신하세요."
			continue
		}
		break
	}

	if incompleteReason != "" {
		return s.incompleteCaseTurn(ctx, c, seat.SeatID, sessID, "case_solve", minutesElapsed, incompleteReason, excerptText)
	}
	if waiting {
		return s.escalateAutonomousClarify(ctx, c, seat.SeatID, sessID, runID, "case_solve", minutesElapsed, out, excerptText, mergeSHA)
	}
	if mergeSHA == "" && strings.TrimSpace(excerptText) == "" {
		return s.incompleteCaseTurn(ctx, c, seat.SeatID, sessID, "case_solve", minutesElapsed, "최종 답변 또는 브랜치 변경이 필요합니다", out.Text)
	}
	return s.completeAutonomousVerified(ctx, c, seat.SeatID, sessID, minutesElapsed, out.Text, mergeSHA, prURL, "autonomous seat execution completed")
}

// solveConsultation retries only transient failures, never an incomplete assessment.
func (s *Service) solveConsultation(ctx context.Context, c *caseflow.Case, seat archetype.Seat, session, request string) (AutonomousSolveResult, error) {
	return s.solveConsultationAttempt(ctx, c, seat, session, request, work.Start)
}
func (s *Service) solveConsultationAttempt(ctx context.Context, c *caseflow.Case, seat archetype.Seat, session, request string, kind work.Attempt) (AutonomousSolveResult, error) {
	for attempt := 0; ; attempt++ {
		if err := s.checkOperatorHold(ctx, c.ID); err != nil {
			return AutonomousSolveResult{}, err
		}
		if err := s.checkConsultationTarget(ctx, c, false); err != nil {
			return AutonomousSolveResult{}, err
		}
		if c.VerificationTarget != nil {
			current, events, err := s.LoadCaseWithEvents(ctx, c.ID)
			if err != nil {
				return AutonomousSolveResult{}, err
			}
			saved, err := s.savePendingVerification(ctx, current, pendingVerification(events))
			if err != nil {
				return AutonomousSolveResult{}, err
			}
			if saved {
				return AutonomousSolveResult{CaseID: c.ID, SeatID: seat.SeatID, SessionID: session, Mode: "consult", ResultingHillState: caseflow.Verified, Output: "기존 검증 결과 저장 완료"}, nil
			}
		}
		turn, err := s.InvestigateCase(ctx, InvestigateRequest{autonomous: true, attempt: kind, CaseID: c.ID, SeatID: seat.SeatID, SessionID: session, Question: request})
		if errors.Is(err, errCaseTimeExhausted) {
			return s.pauseForCaseTime(ctx, c, seat.SeatID, session, c.Appetite.MaxMinutes-c.Appetite.SpentMinutes)
		}
		if err != nil && waitTransientRetry(ctx, err, attempt) {
			kind = work.Retry
			continue
		}
		if err != nil {
			if ctx.Err() != nil {
				bgCtx, bgCancel := context.WithTimeout(context.Background(), 3*time.Second)
				defer bgCancel()
				_, _ = s.pauseCaseForShutdown(bgCtx, c, seat.SeatID, session, 0, ShutdownPauseReason, "")
			}
			return AutonomousSolveResult{}, err
		}
		result := AutonomousSolveResult{CaseID: c.ID, SeatID: seat.SeatID, SessionID: session, Mode: "consult", Output: turn.Findings, ResultingHillState: turn.ResultingHillState, Steps: s.ListCaseSteps(c.ID, c.Zone, c.Zone)}
		if (c.VerificationTarget != nil && turn.ResultingHillState == caseflow.Verified) || turn.AwaitingRemotePeer || turn.ResultingHillState == caseflow.BlockedOnDecision || turn.ResultingHillState == caseflow.Closed {
			return result, nil
		}
		// A hold or failed prerequisite takes precedence over completion judgment.
		blocker := s.checkOperatorHold(ctx, c.ID)
		if blocker == nil {
			blocker = s.checkConsultationTarget(ctx, c, !turn.NeedsUserInput)
		}
		if blocker != nil {
			result.Output += "\n\n" + blocker.Error()
			err := s.RecordCaseAgentOutput(c.Zone, CaseAgentOutputEntry{CaseID: c.ID, TaskID: "uphill_consult", SeatID: seat.SeatID, SessionID: session, Mode: "assessment", Status: OutputStatusIncomplete, Excerpt: blocker.Error()})
			return result, err
		}
		var verdict port.Judgment
		if turn.liveChat && !turn.NeedsUserInput {
			verdict = port.Judgment{Verdict: "incomplete", Reason: "실시간 문의 응답 후 원래 조사를 이어가세요."}
		} else if strings.TrimSpace(turn.Findings) == "" && !turn.NeedsUserInput {
			verdict = port.Judgment{Verdict: "incomplete", Reason: "조사 결과가 비어 있습니다."}
		} else if !turn.NeedsUserInput {
			v, jErr := s.judgeCaseCompletion(ctx, c, request, turn.Findings, result.Steps, false, completionWorkflowContext{turn: completionTurn{seat.SeatID, session, "uphill_consult", turn.cell}})
			if jErr != nil {
				return s.holdCompletion(ctx, c, 0, jErr)
			} else {
				verdict = v
			}
		}
		fresh, events, err := s.LoadCaseWithEvents(ctx, c.ID)
		if err != nil {
			return AutonomousSolveResult{}, err
		}
		result.ResultingHillState = fresh.State
		if fresh.Aborted || hasUnresolvedBlockingDecision(fresh) || operatorHold(fresh, events) != "" || (fresh.State != caseflow.Coordinating && fresh.State != caseflow.Investigating && fresh.State != caseflow.AtRisk) {
			return result, nil
		}
		if turn.NeedsUserInput || verdict.Verdict == "needs_input" {
			question := turn.QuestionText
			if !turn.NeedsUserInput {
				question = verdict.Reason
			}
			if question == "" {
				question = turn.Findings
			}
			ref := caseflow.NativeQuestionRef{NextTurn: true, RunID: turn.RunID, StepID: "uphill_consult", SessionID: session}
			nextState, err := s.requestTurnClarification(ctx, c.ID, seat.SeatID, session, 0, question, ref)
			if err != nil {
				return AutonomousSolveResult{}, err
			}
			result.ResultingHillState = nextState
			return result, nil
		}
		if reason := unfinishedTodoReason(result.Steps); reason != "" && verdict.Verdict != "incomplete" {
			verdict = port.Judgment{Verdict: "incomplete", Reason: reason}
		}
		if reason := s.pendingPeerReview(ctx, fresh, events); reason != "" {
			verdict = port.Judgment{Verdict: "incomplete", Reason: reason}
		}
		var follow *consultResume
		next, reason := caseflow.Verified, "consultation report delivered"
		if verdict.Verdict == "incomplete" {
			reason = s.redactObservabilityText(verdict.Reason)
			assessment := CaseAgentOutputEntry{CaseID: c.ID, TaskID: "uphill_consult", SeatID: seat.SeatID, SessionID: session, Mode: "assessment", Status: OutputStatusIncomplete, Excerpt: reason}
			if err := s.RecordCaseAgentOutput(c.Zone, assessment); err != nil {
				return AutonomousSolveResult{}, err
			}
			if fresh.AssignedSeat != seat.SeatID || fresh.AssignedSession != session {
				return result, errResumeChanged
			}
			if fresh.VerificationTarget == nil && fresh.RemoteHandoff == nil && fresh.ParentCase == "" && fresh.Repair == nil && fresh.BackMerge == nil {
				d, _ := ctx.Value(dispatchKey{}).(CaseDispatch)
				follow = &consultResume{Run: turn.RunID, Workspace: fresh.WorkspaceID}
				dep := s.consultDependency(ctx, fresh, follow, true)
				if d.ResumeSeq != 0 || dep.State == "blocked" {
					question := strings.TrimSpace(reason + " " + dep.Reason + " · 결과와 남은 작업을 확인한 뒤 재개 또는 보류를 선택하세요.")
					// Match the audited objection before adding dependency guidance.
					if repeatedAssessment(events, completionTurn{seat: seat.SeatID, session: session, step: "uphill_consult"}, reason) {
						question = reason
					}
					ref := caseflow.NativeQuestionRef{Incomplete: true, NextTurn: true, RunID: turn.RunID, StepID: "uphill_consult", SessionID: session}
					nextState, err := s.requestTurnClarification(ctx, c.ID, seat.SeatID, session, 0, question, ref)
					if err != nil {
						return result, err
					}
					result.ResultingHillState = nextState
					return result, nil
				}
			}
			next = caseflow.Coordinating
			result.Output += "\n\n" + reason
		} else if strings.TrimSpace(turn.Findings) == "" {
			return result, nil
		}
		keepSeat, keepSess := s.preserveReassignedOwner(ctx, c.ID, seat.SeatID, session)
		data, _ := json.Marshal(hillMovedPayload{FollowUp: follow, From: fresh.State, To: next, AssignedSeat: keepSeat, AssignedSession: keepSess, Reason: reason})
		if err := s.appendTurnIfCurrent(ctx, fresh, events[len(events)-1].Seq, ledger.Event{Type: ledger.HillMoved, CaseID: c.ID, Zone: c.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: data}); err != nil {
			return AutonomousSolveResult{}, err
		}
		if next == caseflow.Verified {
			result.IssueSyncError = s.syncLinkedIssuesAfterCaseVerified(ctx, c, seat.SeatID, session, "")
		}
		result.ResultingHillState = next
		return result, nil
	}
}

// PlanCaseStepsRequest asks a lead Seat to draft a multi-agent Todo step plan (`@seat_id`) for a Case.
type PlanCaseStepsRequest struct {
	CaseID    string `json:"case_id"`
	SeatID    string `json:"seat_id,omitempty"`
	SessionID string `json:"session_id,omitempty"`
}

// PlanCaseStepsResult returns the saved per-step Todo plan drafted by the lead Seat.
type PlanCaseStepsResult struct {
	CaseID    string     `json:"case_id"`
	SeatID    string     `json:"seat_id"`
	SessionID string     `json:"session_id"`
	Steps     []CaseStep `json:"steps"`
	Output    string     `json:"output"`
}

// PlanCaseSteps asks the lead Seat to draft a concise Todo checklist assigning each step (`@seat_id`)
// to the most suitable provisioned Seat in the Case's zone.
func (s *Service) PlanCaseSteps(ctx context.Context, req PlanCaseStepsRequest) (PlanCaseStepsResult, error) {
	cleanCaseID := strings.TrimSpace(req.CaseID)
	if cleanCaseID == "" {
		return PlanCaseStepsResult{}, errors.New("case_id is required")
	}
	c, err := s.LoadCase(ctx, cleanCaseID)
	if err != nil {
		return PlanCaseStepsResult{}, err
	}
	if s.DependencyRemaining(ctx, c) > 0 {
		return PlanCaseStepsResult{}, ErrDependenciesPending
	}
	seats, err := s.caseSeats(ctx, c)
	if err != nil || len(seats) == 0 {
		return PlanCaseStepsResult{}, errors.New("no provisioned seats available for planning")
	}
	seatID := strings.TrimSpace(req.SeatID)
	if seatID == "" {
		seatID = strings.TrimSpace(c.AssignedSeat)
	}
	var leadSeat archetype.Seat
	var found bool
	if seatID != "" {
		leadSeat, found = seats[seatID]
	}
	if !found && strings.TrimSpace(req.SeatID) != "" {
		return PlanCaseStepsResult{}, fmt.Errorf("lead seat %q is not provisioned", seatID)
	}
	if !found {
		ids := make([]string, 0, len(seats))
		for id, st := range seats {
			if st.Zone == c.Zone {
				ids = append(ids, id)
			}
		}
		slices.Sort(ids)
		if len(ids) == 0 {
			return PlanCaseStepsResult{}, fmt.Errorf("no provisioned seat in zone %q", c.Zone)
		}
		leadSeat = seats[ids[0]]
	}
	if leadSeat.Zone != c.Zone {
		return PlanCaseStepsResult{}, errors.New("리드 에이전트와 케이스의 구역이 다릅니다")
	}
	sessID, err := s.caseRunSession(ctx, req.SessionID, c, leadSeat)
	if err != nil {
		return PlanCaseStepsResult{}, err
	}

	seatIDs := make([]string, 0, len(seats))
	for id, st := range seats {
		if st.Zone == c.Zone {
			seatIDs = append(seatIDs, id)
		}
	}
	slices.Sort(seatIDs)
	runnerOptions := s.CaseRunnerOptions(ctx, c, seats)
	var rosterLines []string
	for _, id := range seatIDs {
		st := seats[id]
		line := fmt.Sprintf("- @%s (%s / %s", st.SeatID, st.ArchetypeID, st.Delegate)
		if len(st.AllowedNamespaces) > 0 {
			line += " / scope: " + strings.Join(st.AllowedNamespaces, ", ")
		}
		line += ")"
		if inst := compactOneLineTitle(st.Instructions, 80); inst != "" {
			line += ": " + inst
		}
		if ids := runnerOptions[id]; len(ids) > 0 {
			line += " / 승인 테스트 ID: " + strings.Join(ids, ", ")
		}
		rosterLines = append(rosterLines, line)
	}

	var promptParts []string
	promptParts = append(promptParts, fmt.Sprintf("케이스(%s)의 실행 단계(Todo) 초안을 작성해 주세요.\n목표: %s", c.ID, strings.TrimSpace(c.Goal)))
	if det := strings.TrimSpace(c.Details); det != "" {
		promptParts = append(promptParts, "상세 요구사항:\n"+det)
	}
	promptParts = append(promptParts, "사용 가능한 담당 에이전트 목록:\n"+strings.Join(rosterLines, "\n"))
	promptParts = append(promptParts, "각 단계는 한 줄에 하나씩 `- [ ] @에이전트ID [완료조건] 할 일 내용` 형식의 마크다운 체크리스트로 2~6개 작성해 주세요. 완료조건은 report(검토 결과), change(브랜치 반영), go-test(저장소 루트 Go 테스트 통과), change+go-test(반영과 테스트), test:ID(테스트), change+test:ID(반영과 테스트) 중 하나입니다. ID는 담당자의 승인 테스트 ID만 사용하세요. 명령과 인자는 금지합니다. 파일 수정은 하지 말고 계획 초안만 답해 주세요.")

	var saved []CaseStep
	var lastAnswer string
	planPrompt := strings.Join(promptParts, "\n\n")
	for attempt := 0; attempt < 2; attempt++ {
		inq, err := s.AskSeatDirectly(ctx, c.Zone, leadSeat.SeatID, sessID, planPrompt)
		if err != nil {
			return PlanCaseStepsResult{}, err
		}
		if strings.TrimSpace(inq.Error) != "" {
			return PlanCaseStepsResult{}, errors.New(inq.Error)
		}
		lastAnswer = inq.Answer
		steps := ExtractAgentTodoSteps(inq.Answer)
		if inq.Source != "delegate_consult" || len(steps) < 2 || len(steps) > 6 {
			return PlanCaseStepsResult{}, errors.New("리드 에이전트의 Todo 초안을 읽을 수 없습니다")
		}
		for i := range steps {
			step := &steps[i]
			st, ok := seats[step.AssignedSeat]
			if !ok || st.Zone != c.Zone || step.Completion == "" {
				return PlanCaseStepsResult{}, fmt.Errorf("단계 %d의 담당 에이전트 또는 완료 조건이 누락되었거나 잘못되었습니다", i+1)
			}
			if stepRunner(step.Completion) != "" {
				if err := s.authorizeStepRunner(ctx, c, st.RepoID, step.Completion); err != nil {
					return PlanCaseStepsResult{}, err
				}
			}
			if step.Completion != "report" {
				spec, known := archetype.Lookup(st.ArchetypeID)
				if !known || !slices.Contains(spec.DefaultToolPresets, archetype.PresetCellWrite) {
					return PlanCaseStepsResult{}, fmt.Errorf("단계 %d의 완료 조건을 수행할 수 없는 좌석입니다", i+1)
				}
			}
			step.Status = "pending"
			step.AssignedSession = sessID
			if st.SeatID != leadSeat.SeatID {
				step.AssignedSession = s.preferredCaseSession(ctx, c, st)
			}
		}
		if j := s.judgeFor(c.Zone); j != nil {
			review, jErr := j.Judge(ctx, "Review this proposed Todo plan against the case requirements, seat capabilities, ordering and completion criteria. Return verdict accept or revise, explaining any required corrections.", map[string]any{"goal": c.Goal, "requirements": c.Details, "plan": steps, "seats": rosterLines})
			if jErr == nil && review.Verdict != "accept" {
				if attempt == 0 && review.Verdict == "revise" && strings.TrimSpace(review.Reason) != "" {
					planPrompt = "방금 작성한 Todo 초안에 대해 다음 수정 요청이 있습니다:\n" + review.Reason + "\n\n위 피드백을 반영해 `- [ ] @에이전트ID [완료조건] 할 일 내용` 형식(2~6개)으로 체크리스트를 다시 작성해 주세요."
					continue
				}
				return PlanCaseStepsResult{}, fmt.Errorf("Todo review (%s): %s", review.Verdict, review.Reason)
			}
		}
		saved, err = s.SaveCaseSteps(c.ID, c.Zone, steps)
		if err != nil {
			return PlanCaseStepsResult{}, err
		}
		break
	}
	return PlanCaseStepsResult{
		CaseID:    c.ID,
		SeatID:    leadSeat.SeatID,
		SessionID: sessID,
		Steps:     saved,
		Output:    lastAnswer,
	}, nil
}
