package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func (s *Service) escalateAutonomousSolveFailure(
	ctx context.Context,
	c *caseflow.Case,
	seat archetype.Seat,
	sessID string,
	spentMin int,
	reason string,
) (AutonomousSolveResult, error) {
	var seq int64
	if strings.HasPrefix(reason, publicationBlocked) || strings.HasPrefix(reason, "피어 PR 게시 범위 변경") || strings.HasPrefix(reason, peerMissing) || reason == peerMismatch || reason == peerChanged || reason == peerFailed {
		current, events, err := s.LoadCaseWithEvents(ctx, c.ID)
		if err != nil {
			return AutonomousSolveResult{}, err
		}
		if len(events) == 0 || current.State != caseflow.CellRunning || hasUnresolvedBlockingDecision(current) {
			return AutonomousSolveResult{}, errResumeChanged
		}
		seq = events[len(events)-1].Seq
	}
	return s.escalateSolveFailure(ctx, c, seat, sessID, spentMin, reason, seq)
}

// Peer verdicts belong to one ledger snapshot. Use a blocking next-turn
// decision so unattended dispatch cannot resolve it as a generic retry.
func (s *Service) escalateSolveFailure(ctx context.Context, c *caseflow.Case, seat archetype.Seat, sessID string, spentMin int, reason string, peerSeq int64) (AutonomousSolveResult, error) {
	unlock, err := s.guardVerificationWrite(ctx, c)
	if err != nil {
		return AutonomousSolveResult{}, err
	}
	defer unlock()
	current, history, loadErr := s.LoadCaseWithEvents(ctx, c.ID)
	if loadErr != nil {
		return AutonomousSolveResult{}, loadErr
	}
	if len(history) == 0 || current.ExecutionGeneration != c.ExecutionGeneration || executionStop(current, history).State != "" {
		return AutonomousSolveResult{}, errResumeChanged
	}
	if !strings.HasPrefix(reason, publicationBlocked) {
		curSteps := s.ListCaseSteps(c.ID, c.Zone, c.Zone)
		for i := range curSteps {
			if curSteps[i].Status == "in_progress" {
				curSteps[i].Status = "failed"
				curSteps[i].Detail = compactOneLineTitle(reason, 120)
			}
		}
		if len(curSteps) > 0 {
			_, _ = s.SaveCaseSteps(c.ID, c.Zone, curSteps)
		}

	}
	decID := fmt.Sprintf("dec_solve_%s_%x", strings.ToLower(sanitizeSeatFilename(c.ID)), time.Now().UTC().UnixNano())
	dec := caseflow.DecisionItem{
		DecisionID:       decID,
		Zone:             c.Zone,
		CaseID:           c.ID,
		Kind:             caseflow.KindRetriesExhausted,
		RiskTier:         caseflow.RiskLow,
		BlockingCase:     true,
		Headline:         fmt.Sprintf("케이스 %s 자율 수행 중 관리자 확인 필요 (%s)", c.ID, seat.SeatID),
		BlockingImpact:   "확인 또는 추가 지시 전까지 케이스 자동 진행을 보류합니다",
		TriedAndEvidence: []string{s.redactObservabilityText(reason)},
		Options: []caseflow.DecisionOption{
			{OptionID: "retry_autonomous", Label: "(권장) 다시 시도 허용", ExpectedOutcome: "케이스 잠금을 해제하고 담당 에이전트 실행을 재개할 수 있습니다", Risk: "추가 토큰 소모"},
		},
		ApproveOptions: []string{"retry_autonomous"},
		SystemActions:  []string{"defer", "abort_case"},
		Recommendation: "retry_autonomous",
	}
	if peerSeq > 0 {
		dec.RefID = seat.SeatID
		dec.Headline = fmt.Sprintf("%s 피어 검증 보류 (%s)", c.ID, seat.SeatID)
		dec.BlockingImpact = dec.TriedAndEvidence[0]
		dec.Recommendation = ""
		dec.Options[0].Label = "원인 해소 후 피어 검증 재개"
		dec.Options[0].ExpectedOutcome = "현재 후보와 부모 PR을 다시 확인합니다. 동일한 검증 결과는 반복 실행하지 않습니다."
		if strings.HasPrefix(reason, publicationBlocked) {
			dec.Headline = c.ID + " PR 게시 보류"
			dec.Options[0].Label = "연결·권한 확인 후 게시 재개"
			dec.Options[0].ExpectedOutcome = "게시 조건과 필수 검증을 다시 확인합니다."
		}
		dec.NativeQuestion = &caseflow.NativeQuestionRef{NextTurn: true, Incomplete: true, StepID: "case_solve", SessionID: sessID}
	}
	decBytes, _ := json.Marshal(dec)
	keepSeat, keepSess := s.preserveReassignedOwner(ctx, c.ID, seat.SeatID, sessID)
	mvBytes, _ := json.Marshal(hillMovedPayload{
		From:            caseflow.CellRunning,
		To:              caseflow.BlockedOnDecision,
		ResumeTarget:    caseflow.Coordinating,
		SpentMinutes:    spentMin,
		AssignedSeat:    keepSeat,
		AssignedSession: keepSess,
		Reason:          "autonomous solve escalated to decision inbox",
	})
	events := []ledger.Event{
		{Type: ledger.DecisionRequested, CaseID: c.ID, Zone: c.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: decBytes},
		{Type: ledger.HillMoved, CaseID: c.ID, Zone: c.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: mvBytes},
	}
	if peerSeq > 0 {
		if err := s.appendCaseIfSeq(ctx, c.ID, peerSeq, events...); err != nil {
			return AutonomousSolveResult{}, err
		}
	} else {
		if err := s.appendCaseIfSeq(ctx, c.ID, history[len(history)-1].Seq, events...); err != nil {
			return AutonomousSolveResult{}, err
		}
	}
	return AutonomousSolveResult{
		CaseID:             c.ID,
		SeatID:             seat.SeatID,
		SessionID:          sessID,
		Mode:               "execute",
		ResultingHillState: caseflow.BlockedOnDecision,
		Steps:              s.ListCaseSteps(c.ID, c.Zone, c.Zone),
	}, errors.New(reason)
}

func (s *Service) formatLinkedCaseIssueContext(ctx context.Context, c *caseflow.Case, seatZone zone.Zone) string {
	if c == nil {
		return ""
	}
	allIssues, err := s.ListIssues(ctx, seatZone)
	if err != nil || len(allIssues) == 0 {
		return ""
	}
	feedbackList, _ := s.ListFeedback(ctx, seatZone)
	feedbackByID := make(map[string]delivery.Feedback, len(feedbackList))
	for _, fb := range feedbackList {
		feedbackByID[fb.FeedbackID] = fb
	}
	ids := make([]string, 0, len(allIssues))
	for id, iss := range allIssues {
		if iss.ActiveCaseID == c.ID && zone.CanFlowDirect(iss.Zone, seatZone) {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return ""
	}
	slices.Sort(ids)
	var b strings.Builder
	b.WriteString("연결된 이슈 상세:")
	for _, id := range ids {
		iss := allIssues[id]
		b.WriteString("\n- ")
		b.WriteString(iss.IssueID)
		if iss.ExternalRef != "" {
			b.WriteString(" [")
			b.WriteString(iss.ExternalRef)
			b.WriteString("]")
		}
		b.WriteString(": ")
		b.WriteString(strings.TrimSpace(iss.Title))
		canIncludeBody := iss.Zone == zone.Secure || seatZone == zone.Open || !iss.IsTainted(feedbackByID)
		if body := strings.TrimSpace(iss.Body); body != "" && canIncludeBody {
			b.WriteString("\n  원문:\n  ")
			b.WriteString(strings.ReplaceAll(body, "\n", "\n  "))
		}
		if len(iss.Comments) > 0 && canIncludeBody {
			b.WriteString("\n  댓글:")
			for _, cm := range iss.Comments {
				author := strings.TrimSpace(cm.Author)
				if author == "" {
					author = "unknown"
				}
				b.WriteString("\n  - [")
				b.WriteString(author)
				if ts := strings.TrimSpace(cm.CreatedAt); ts != "" {
					b.WriteString(" @ ")
					b.WriteString(ts)
				}
				b.WriteString("] ")
				b.WriteString(strings.ReplaceAll(strings.TrimSpace(cm.Body), "\n", "\n    "))
			}
		}
	}
	return b.String()
}

// EscalateCaseForAgentClarify raises a `KindAgentClarify` blocking Decision Inbox card whenever an assigned
// agent pauses waiting for human input, clarification, or confirmation without modifying repository files.
func (s *Service) EscalateCaseForAgentClarify(
	ctx context.Context,
	caseID, seatID, sessID string,
	spentMin int,
	agentReply string,
	refs ...caseflow.NativeQuestionRef,
) error {
	_, err := s.requestTurnClarification(ctx, caseID, seatID, sessID, spentMin, agentReply, refs...)
	return err
}

func (s *Service) requestTurnClarification(
	ctx context.Context,
	caseID, seatID, sessID string,
	spentMin int,
	agentReply string,
	refs ...caseflow.NativeQuestionRef,
) (caseflow.HillState, error) {
	c, events, err := s.LoadCaseWithEvents(ctx, caseID)
	if err != nil || c == nil {
		return "", err
	}
	if c.Aborted || c.State == caseflow.Verified || c.State == caseflow.Closed || hasUnresolvedBlockingDecision(c) {
		return c.State, nil
	}
	excerpt := strings.TrimSpace(s.redactObservabilityText(agentReply))
	if excerpt == "" {
		excerpt = "담당 에이전트가 추가 확인 또는 지시를 요청하며 대기 중입니다."
	}
	decID := fmt.Sprintf("dec_clarify_%s_%x", strings.ToLower(sanitizeSeatFilename(c.ID)), time.Now().UTC().UnixNano()&0xffffff)
	ref := caseflow.NativeQuestionRef{
		NextTurn:  true,
		StepID:    "case_solve",
		SessionID: sessID,
	}
	if len(refs) == 1 {
		ref = refs[0]
		ref.NextTurn = true
		if strings.TrimSpace(ref.SessionID) == "" {
			ref.SessionID = sessID
		}
	}

	if operatorHold(c, events) != "" {
		return c.State, nil
	}
	turn := completionTurn{seat: seatID, session: ref.SessionID, step: ref.StepID}
	h := completionHistory{Answers: s.operatorAnswers(c, events, turn)}
	duplicate := h.duplicate(excerpt, "")
	if duplicate != "" || (ref.Incomplete && repeatedAssessment(events, turn, excerpt)) {
		reason := "완료 증빙 보완 필요 · " + excerpt
		for _, answer := range h.Answers {
			if answer.ID == duplicate && !answer.ResumeOnly {
				reason = "기존 결정 " + duplicate + "에 이미 답변했습니다. 기존 답변을 반영한 결과와 검증 근거가 필요합니다."
				break
			}
		}
		return caseflow.BlockedOnDecision, s.requestAssessmentRetry(ctx, c, events, turn, spentMin, reason)
	}
	var opts []caseflow.DecisionOption
	var approveOpts []string
	if extracted := s.extractClarifyChoicesWithJudge(ctx, c.Zone, c.Goal, excerpt); len(extracted) > 0 {
		for i, label := range extracted {
			optID := fmt.Sprintf("answer_%d", i+1)
			opts = append(opts, caseflow.DecisionOption{
				OptionID: optID, ExecutionAction: answerAction(label),
				Label: label,
			})
			approveOpts = append(approveOpts, optID)
		}
	}
	opts = append(opts,
		caseflow.DecisionOption{
			OptionID: "answer_text",
			Label:    "직접 답변 입력 후 재개",
		},
		caseflow.DecisionOption{
			OptionID: "resume_autonomous",
			Label:    "추가 답변 없이 그대로 재개",
		},
		caseflow.DecisionOption{
			OptionID: "complete_without_changes",
			Label:    "코드 변경 없이 완료 처리",
		},
	)
	approveOpts = append(approveOpts, "answer_text", "resume_autonomous", "complete_without_changes")

	dec := caseflow.DecisionItem{
		DecisionID:       decID,
		Zone:             c.Zone,
		CaseID:           c.ID,
		Kind:             caseflow.KindAgentClarify,
		RiskTier:         caseflow.RiskLow,
		RefID:            seatID,
		BlockingCase:     true,
		NativeQuestion:   &ref,
		Headline:         fmt.Sprintf("담당 에이전트(%s) 확인 요청: %s", seatID, compactOneLineTitle(c.Goal, 72)),
		BlockingImpact:   "답변을 선택하거나 직접 입력하면 같은 세션에서 자율 수행이 이어집니다",
		TriedAndEvidence: []string{excerpt},
		Options:          opts,
		ApproveOptions:   approveOpts,
		SystemActions:    []string{"defer", "abort_case"},
		Recommendation:   "answer_text",
	}
	if len(h.Answers) > 0 {
		dec.BlockingImpact = "기존 결정 " + h.Answers[len(h.Answers)-1].ID + " 이후 남은 확인 사항 · " + excerpt
	}
	decBytes, _ := json.Marshal(dec)
	mvBytes, _ := json.Marshal(hillMovedPayload{
		From:            c.State,
		To:              caseflow.BlockedOnDecision,
		ResumeTarget:    caseflow.Coordinating,
		SpentMinutes:    spentMin,
		AssignedSeat:    seatID,
		AssignedSession: sessID,
		Reason:          "agent paused awaiting operator input in decision inbox",
	})
	appendErr := s.appendTurnIfCurrent(ctx, c, events[len(events)-1].Seq,
		ledger.Event{Type: ledger.DecisionRequested, CaseID: c.ID, Zone: c.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: decBytes},
		ledger.Event{Type: ledger.HillMoved, CaseID: c.ID, Zone: c.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: mvBytes},
	)
	return caseflow.BlockedOnDecision, appendErr
}

func (s *Service) extractClarifyChoicesWithJudge(ctx context.Context, z zone.Zone, goal, excerpt string) []string {
	j := s.judgeFor(z)
	if j == nil || strings.TrimSpace(excerpt) == "" {
		return nil
	}
	jCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	prompt := "Extract 2 to 3 concise, concrete action choices for the manager in the same language as the agent message (Korean if Korean). Put each choice label (max 80 chars, no leading numbering) as a string in the 'ids' array. If no clear discrete choices are implied, return an empty ids array."
	res, err := j.Judge(jCtx, prompt, map[string]any{
		"goal":          compactOneLineTitle(goal, 160),
		"agent_message": excerpt,
	})
	if err != nil || len(res.IDs) == 0 {
		return nil
	}
	seen := make(map[string]bool, 3)
	out := make([]string, 0, 3)
	for _, raw := range res.IDs {
		clean := compactOneLineTitle(raw, 96)
		if clean == "" || seen[clean] {
			continue
		}
		seen[clean] = true
		out = append(out, clean)
		if len(out) >= 3 {
			break
		}
	}
	return out
}

// ResolveDefaultBranchForRepo is also used for UI prefill. An empty result means
// there is no unambiguous integration branch.
func (s *Service) ResolveDefaultBranchForRepo(repoID string) string {
	return s.repoDefaultBranch(context.Background(), repoID, "", zone.Secure)
}

func (s *Service) validCaseBranch(ctx context.Context, branch string) bool {
	return branch != "" && branch != "HEAD" && !strings.HasPrefix(branch, "-") && !strings.HasPrefix(branch, "refs/") && s.repository.Read != nil && s.repository.Read.ValidRef(ctx, "refs/heads/"+branch) == nil
}

func (s *Service) repoDefaultBranch(ctx context.Context, repoID, workspace string, z zone.Zone) string {
	id := firstNonEmptyString(strings.TrimSpace(repoID), "default")
	var configured, provider string
	ambiguousProvider := false
	for _, p := range s.ListProjects(z) {
		if p.Zone != z || p.RepoID != id || workspace != "" && p.WorkspaceID != workspace {
			continue
		}
		if p.DefaultBranch != "" {
			if configured != "" && configured != p.DefaultBranch {
				return ""
			}
			configured = p.DefaultBranch
		}
		if p.CIConnector != "" {
			if provider != "" && provider != p.CIConnector {
				ambiguousProvider = true
			}
			provider = p.CIConnector
		}
	}
	if configured != "" {
		if s.validCaseBranch(ctx, configured) {
			return configured
		}
		return ""
	}
	if ambiguousProvider {
		return ""
	}
	if provider != "" {
		conn := s.connectorsSnapshot()[provider]
		if conn == nil || !s.caseConnectorAllowed(&caseflow.Case{WorkspaceID: workspace, Zone: z}, conn) {
			return ""
		}
		if reader, ok := conn.(interface {
			RepositoryDefaultBranch(context.Context) (string, error)
		}); ok {
			if s.enforceConnectorOutboundReadPolicy(conn, z) != nil {
				return ""
			}
			ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			branch, err := reader.RepositoryDefaultBranch(ctx)
			if err != nil || !s.validCaseBranch(ctx, branch) {
				return ""
			}
			return branch
		}
	}
	s.cfgMu.RLock()
	root := s.repos[id]
	s.cfgMu.RUnlock()
	if root == "" {
		if roots, ok := s.cells.(interface{ RepositoryRoot(string) string }); ok {
			root = roots.RepositoryRoot(id)
		}
	}
	if root == "" {
		return ""
	}
	repo := s.repository.Read
	if repo == nil {
		return ""
	}
	refs, err := repo.RemoteRefs(ctx, root)
	if err != nil {
		return ""
	}
	var branch string
	for _, line := range strings.Split(refs, "\n") {
		ref, target, _ := strings.Cut(line, "\t")
		prefix, ok := strings.CutSuffix(ref, "HEAD")
		if !ok || !strings.HasSuffix(prefix, "/") {
			continue
		}
		name, ok := strings.CutPrefix(target, prefix)
		if !ok || !s.validCaseBranch(ctx, name) || branch != "" && branch != name {
			return ""
		}
		branch = name
	}
	if branch != "" {
		return branch
	}
	// An isolated repository with a single branch has no remote write target.
	if remotes, err := repo.Remotes(ctx, root); err == nil && remotes == "" && refs == "" {
		if local, err := repo.LocalBranches(ctx, root); err == nil {
			// Concurrent work cells add temporary branches while peers resolve their base.
			for _, name := range strings.Split(local, "\n") {
				if strings.HasPrefix(name, "nerv/work/") {
					continue
				}
				if branch != "" || !s.validCaseBranch(ctx, name) {
					return ""
				}
				branch = name
			}
			return branch
		}
	}
	return ""
}

// RepoDefaultBranches returns a map of configured repo_id -> resolved default local branch for UI prefill.
func (s *Service) RepoDefaultBranches(readerZone zone.Zone) map[string]string {
	out := make(map[string]string)
	ids := s.ConfiguredRepoIDs(readerZone)
	if len(ids) == 0 {
		return out
	}
	for _, id := range ids {
		out[id] = s.ResolveDefaultBranchForRepo(id)
	}
	if _, hasDefault := out["default"]; !hasDefault {
		out["default"] = s.ResolveDefaultBranchForRepo("")
	}
	return out
}

// ReconcileStalledAgentClarifyCases surfaces any previously stalled pre-Pact Case that either:
//  1. Recorded an investigation awaiting native user input without an open decision, OR
//  2. Was admitted via `case_propose -> admit_case` and stalled in `investigating` with zero outputs (e.g. when a prior
//     server build failed worktree setup on a non-`main` repository).
//
// Idempotent: once a `KindAgentClarify` decision exists on the Case, it is never re-created automatically on restart.
func (s *Service) ReconcileStalledAgentClarifyCases(ctx context.Context) error {
	if s.store == nil {
		return nil
	}
	ids, err := s.store.ListCases(ctx)
	if err != nil {
		return err
	}
	seats, _ := s.ListSeats(ctx, zone.Secure)
	for _, cid := range ids {
		c, lErr := s.LoadCase(ctx, cid)
		if lErr != nil || c == nil || c.ParentCase != "" || c.Aborted || c.AssignedSeat == "" || c.GatesTotal > 0 {
			continue
		}
		if c.State == caseflow.CellRunning && !hasUnresolvedBlockingDecision(c) {
			activeForCase := false
			for _, ar := range s.ListActiveRuns(c.Zone) {
				if ar.CaseID == c.ID {
					activeForCase = true
					break
				}
			}
			if !activeForCase {
				steps := s.ListCaseSteps(c.ID, c.Zone, c.Zone)
				changedSteps := false
				for i := range steps {
					if steps[i].Status == "in_progress" {
						steps[i].Status = "pending"
						steps[i].Detail = "서버 재시작으로 중단됨 — 재개 가능"
						changedSteps = true
					}
				}
				if changedSteps {
					_, _ = s.SaveCaseSteps(c.ID, c.Zone, steps)
				}
				mvBytes, _ := json.Marshal(hillMovedPayload{
					From:            caseflow.CellRunning,
					To:              caseflow.Coordinating,
					AssignedSeat:    c.AssignedSeat,
					AssignedSession: c.AssignedSession,
					Reason:          stalledRunRecoveryReason,
					Interrupted:     true,
				})
				_, _ = s.store.AppendCase(ctx, c.ID, ledger.Event{
					Type:   ledger.HillMoved,
					CaseID: c.ID,
					Zone:   c.Zone,
					Actor:  ledger.Actor{Kind: "coordinator", ID: "nerv"},
					Data:   mvBytes,
				})
			}
			continue
		}
		if c.State != caseflow.Investigating && c.State != caseflow.Coordinating {
			continue
		}
		if hasUnresolvedBlockingDecision(c) {
			continue
		}
		alreadyClarified := false
		wasProposalAdmitted := false
		for _, d := range c.Decisions {
			if d.Kind == caseflow.KindAgentClarify || d.Kind == caseflow.KindRetriesExhausted {
				alreadyClarified = true
				break
			}
			if d.Kind == caseflow.KindCasePropose && d.Resolved && d.SelectedOption == "admit_case" {
				wasProposalAdmitted = true
			}
		}
		if alreadyClarified {
			continue
		}
		outs := s.CaseAgentOutputsForLoaded(c, c.Zone, nil)
		sess := strings.TrimSpace(c.AssignedSession)
		if sess == "" {
			if st, ok := seats[c.AssignedSeat]; ok {
				sess = s.preferredCaseSession(ctx, c, st)
			}
		}
		if len(outs) == 0 {
			if wasProposalAdmitted && c.State == caseflow.Investigating {
				defBr := s.repoDefaultBranch(ctx, seats[c.AssignedSeat].RepoID, c.WorkspaceID, c.Zone)
				msg := "작업공간의 기본 브랜치를 확인할 수 없습니다. 대상 브랜치를 지정해 주세요."
				if defBr != "" {
					msg = fmt.Sprintf("이전 자동 실행이 작업공간 기준 브랜치 준비 단계에서 중단되어 진행 기록이 없습니다. 감지된 기본 브랜치(%s)로 자율 수행을 재개하거나 케이스 상세 화면에서 대상 브랜치를 지정해 실행할 수 있습니다.", defBr)
				}
				_ = s.EscalateCaseForAgentClarify(ctx, c.ID, c.AssignedSeat, sess, 0, msg)
			}
			continue
		}
		last := outs[len(outs)-1]
		if last.Mode != "investigate" || last.Status != "awaiting_input" {
			continue
		}
		if last.SeatID != c.AssignedSeat || (c.AssignedSession != "" && c.AssignedSession != last.SessionID) {
			continue
		}
		if strings.TrimSpace(c.AssignedSession) == "" && strings.TrimSpace(last.SessionID) != "" {
			sess = strings.TrimSpace(last.SessionID)
		}
		_ = s.EscalateCaseForAgentClarify(ctx, c.ID, c.AssignedSeat, sess, 0, last.Excerpt, caseflow.NativeQuestionRef{NextTurn: true, RunID: last.RunID, StepID: last.TaskID, SessionID: sess})
	}
	return nil
}

// cleanEphemeralHarnessBookkeeping removes untracked harness-internal bookkeeping files (such as `.magi/experience/*`
// and untracked `SESSION_SUMMARY.md` emitted automatically at Magi turn teardown) before `CommitWorkCell` so a pure
// investigation/clarification turn never produces a phantom commit on the target branch or bypasses Inbox escalation.
func (s *Service) cleanEphemeralHarnessBookkeeping(ctx context.Context, cellPath string) {
	if s.repository.Read == nil {
		return
	}
	if strings.TrimSpace(cellPath) == "" {
		return
	}
	if tracked, err := s.repository.Read.Tracked(ctx, cellPath, ".magi"); err == nil && !tracked {
		_ = os.RemoveAll(filepath.Join(cellPath, ".magi"))
	}
	if tracked, err := s.repository.Read.Tracked(ctx, cellPath, "SESSION_SUMMARY.md"); err == nil && !tracked {
		_ = os.Remove(filepath.Join(cellPath, "SESSION_SUMMARY.md"))
	}
}

func errorMessage(err error) string {
	if err != nil {
		return err.Error()
	}
	return ""
}
