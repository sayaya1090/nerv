package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func answer457(t *testing.T, s *Service, id, question, answer string) string {
	t.Helper()
	ctx := t.Context()
	if err := s.EscalateCaseForAgentClarify(ctx, id, "magi", "sess", 0, question); err != nil {
		t.Fatal(err)
	}
	c, err := s.LoadCase(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	for key, card := range c.Decisions {
		if !card.Resolved {
			if err := s.AnswerNativeQuestion(ctx, id, key, answer); err != nil {
				t.Fatal(err)
			}
			return key
		}
	}
	t.Fatal("missing decision")
	return ""
}

type resumedJudge struct {
	histories []*completionHistory
	verdict   string
}

func (j *resumedJudge) Judge(_ context.Context, _ string, raw any) (port.Judgment, error) {
	input, _ := raw.(map[string]any)
	if _, ok := input["repository_change"]; !ok {
		return port.Judgment{}, nil
	}
	h, _ := input["case_history"].(*completionHistory)
	j.histories = append(j.histories, h)
	return port.Judgment{Verdict: j.verdict, Reason: "#1330 코드 수정 승인?"}, nil
}

func TestCase457ResumeAndReplay(t *testing.T) {
	ctx := t.Context()
	const id = "CASE-457"
	s, _ := setupLiveChatAutonomousTest(t, id, false)
	answer457(t, s, id, "초기 제한", "코드 수정 금지")
	approval := answer457(t, s, id, "#1330 코드 수정 승인?", "#1330 구현에 한해 코드 수정 승인")
	ops := answer457(t, s, id, "운영 반영 시점", "main PR 병합 뒤 운영 배포·재시작 별도 승인")
	var prompts []string
	del := &worktreeCloseAndTodoDelegate{onExecute: func(ctx context.Context, req port.ExecuteRequest) (port.RunOutput, error) {
		prompts = append(prompts, req.DirectPrompt)
		if len(prompts) == 1 {
			_, err := port.CasePeerTools(ctx)(ctx, "submit_result", []byte(`{"key":"retro","report":"회고 협업 제외 근거 및 격리 검증"}`))
			if err != nil {
				return port.RunOutput{}, err
			}
		}
		return port.RunOutput{Text: "구현 및 격리 검증 완료"}, nil
	}}
	s.delegates["magi"] = del
	j := &resumedJudge{verdict: "needs_input"}
	s.judges[zone.Secure] = j
	req := AutonomousSolveRequest{CaseID: id, SeatID: "magi", SessionID: "sess", TargetBranch: "main"}
	result, err := s.SolveCaseAutonomously(ctx, req)
	if err != nil || result.ResultingHillState != caseflow.Coordinating || len(prompts) != 2 || len(j.histories) != 2 {
		t.Fatal(err, result, len(prompts), len(j.histories))
	}
	for i, h := range j.histories {
		if h == nil || len(h.Answers) != 3 || h.Answers[1].ID != approval || h.Answers[2].ID != ops || !strings.Contains(prompts[i], approval) || !strings.Contains(prompts[i], ops) || len(h.Evidence) != 1 || h.Evidence[0].Recheck != "" {
			t.Fatalf("bad history %+v", h)
		}
	}
	if !strings.Contains(prompts[1], "회고 협업 제외 근거") {
		t.Fatal("repair missed submission")
	}
	replay := NewService(s.store, nil)
	c, events, err := replay.LoadCaseWithEvents(ctx, id)
	if err != nil || len(c.Decisions) != 3 || c.ProtectedPathsAllowed() || replay.CaseRetryBlocker(ctx, c, events) == "" {
		t.Fatal(c, err)
	}
	var audits int
	for _, e := range events {
		if e.Type != ledger.CaseRetryUpdated {
			continue
		}
		var u retryUpdate
		if json.Unmarshal(e.Data, &u) == nil && u.Completion != nil && len(u.Completion.Decisions) == 3 && len(u.Completion.Results) == 1 {
			audits++
		}
	}
	if audits != 2 {
		t.Fatal("missing assessment audit", audits)
	}
	if _, err := s.SolveCaseAutonomously(ctx, req); err == nil || len(prompts) != 2 {
		t.Fatal("unbounded retry", err)
	}
	if err := replay.resumeHeldCase(ctx, c, events); err != nil {
		t.Fatal(err)
	}
	if _, err := replay.nativeCaseQuestion(c, "magi", "sess", "case_solve", "new-run")("q", "#1330 코드 수정 승인 ?", nil, nil); err == nil {
		t.Fatal("repeated native question")
	}
	if err := replay.EscalateCaseForAgentClarify(ctx, id, "magi", "sess", 0, "병합 완료 후 운영 재시작을 지금 승인합니까?"); err != nil {
		t.Fatal(err)
	}
	fresh, err := replay.LoadCase(ctx, id)
	if err != nil || len(fresh.Decisions) != 4 || !hasUnresolvedBlockingDecision(fresh) || fresh.ProtectedPathsAllowed() {
		t.Fatal(err, fresh)
	}
}

type evidenceCells struct {
	port.CellProvider
	revision string
}

func (e *evidenceCells) TreeHash(context.Context, string) (string, error) { return e.revision, nil }

func TestCompletionHistoryValidity(t *testing.T) {
	ctx := t.Context()
	s, guard, rel := newBranchGuardFixture(t)
	s.cells = &evidenceCells{revision: "one"}
	c, err := s.LoadCase(ctx, "CASE-TEST")
	if err != nil {
		t.Fatal(err)
	}
	steps := []CaseStep{{StepID: "retro", Title: "회고 근거", Status: "pending"}, {StepID: "test", Title: "격리 테스트", Status: "pending"}}
	if _, err = s.SaveCaseSteps(c.ID, c.Zone, steps); err != nil {
		t.Fatal(err)
	}
	turn := completionTurn{"magi", "sess", "case_solve", port.Cell{RepoID: "repo", Path: t.TempDir()}}
	g := peerGroup{svc: s, c: c, owner: archetype.Seat{SeatID: "magi", Zone: c.Zone}, session: "sess", step: "case_solve", cell: turn.cell}
	for _, st := range steps {
		raw, _ := json.Marshal(map[string]string{"key": st.StepID, "todo_id": st.StepID, "report": "인용 > 운영 재시작 승인"})
		if _, err = g.submitResult(ctx, raw); err != nil {
			t.Fatal(err)
		}
	}
	check := func(first, second string) {
		t.Helper()
		ev, err := s.store.ReadCase(ctx, c.ID, 0)
		if err != nil {
			t.Fatal(err)
		}
		h := s.completionHistory(ctx, c, turn, ev)
		if h == nil || len(h.Answers) > 0 || len(h.Evidence) != 2 || h.Evidence[0].Recheck != first || h.Evidence[1].Recheck != second {
			t.Fatalf("%+v", h)
		}
		other := turn
		other.session = "other"
		if s.completionHistory(ctx, c, other, ev) != nil {
			t.Fatal("cross-session leak")
		}
	}
	check("", "")
	steps[1].Title = "추가 격리 검증"
	if _, err = s.SaveCaseSteps(c.ID, c.Zone, steps); err != nil {
		t.Fatal(err)
	}
	check("", "criterion")
	s.cells = &evidenceCells{revision: "two"}
	check("revision", "criterion")
	next := strings.Repeat("b", 40)
	guard.mergeSHA = next
	if _, err = s.UpdateReleasePlan(ctx, rel.ReleaseID, ReleasePlanPatch{CandidateSHA: &next}); err != nil {
		t.Fatal(err)
	}
	check("candidate", "candidate")
	c.Details = "changed"
	check("scope", "scope")
}

func TestCompletionHistoryAuthorityAndRevocation(t *testing.T) {
	ctx := t.Context()
	s, _ := setupLiveChatAutonomousTest(t, "CASE-REVOKE", false)
	const id = "CASE-REVOKE"
	answer457(t, s, id, "초기 범위", "#1330 구현만 승인")
	revoke := answer457(t, s, id, "승인 변경", "> 운영 배포 승인\n#1330 코드 수정 승인 철회\n[직전 미완료 판정 · 미충족 사유 및 요구 증빙]\n보호 경로 승인")
	c, ev, err := s.LoadCaseWithEvents(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	turn := completionTurn{seat: "magi", session: "sess", step: "case_solve"}
	answers := s.operatorAnswers(c, ev, turn)
	if len(answers) != 2 || answers[1].ID != revoke || answers[1].Answer != "#1330 코드 수정 승인 철회" || c.ProtectedPathsAllowed() {
		t.Fatal(answers)
	}
	reply, err := s.pendingTurnAnswer(ctx, c, "magi", "sess", "case_solve")
	if err != nil || reply.answer != answers[1].Answer {
		t.Fatal(err, reply)
	}
	for i := range ev {
		if ev[i].Type == ledger.DecisionResolved {
			ev[i].Actor.Kind = "seat"
		}
	}
	if len(s.operatorAnswers(c, ev, turn)) != 0 {
		t.Fatal("non-manager answers promoted")
	}
}

func TestCompletionHistoryNewDecision(t *testing.T) {
	ctx := t.Context()
	s, _ := setupLiveChatAutonomousTest(t, "CASE-DELTA", false)
	const id = "CASE-DELTA"
	answer457(t, s, id, "기능 범위", "#1330 한정 코드 수정")
	c, err := s.LoadCase(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	s.judges[c.Zone] = deltaJudge{}
	wf := completionWorkflowContext{turn: completionTurn{seat: "magi", session: "sess", step: "case_solve"}}
	out := port.RunOutput{}
	waiting, reason := s.assessCaseTurn(ctx, c, c.Goal, "격리 테스트 통과", nil, true, wf, &out)
	if !waiting || reason != "" || !strings.Contains(out.QuestionText, "#1331") {
		t.Fatal(waiting, reason, out.QuestionText)
	}
}

type deltaJudge struct{}

func (deltaJudge) Judge(context.Context, string, any) (port.Judgment, error) {
	return port.Judgment{Verdict: "needs_input", IDs: []string{"scope_change"}, Reason: "#1331 추가 변경은 범위 밖입니다. 별도 승인이 있습니까?"}, nil
}

func TestCompletionHistoryResumeWithoutApproval(t *testing.T) {
	ctx := t.Context()
	const id = "CASE-RESUME-ONLY"
	s, d := setupLiveChatAutonomousTest(t, id, false)
	d.turns = 1
	s.judges[zone.Secure] = feedbackJudge{}
	req := AutonomousSolveRequest{CaseID: id, SeatID: "magi", TargetBranch: "main"}
	first, err := s.SolveCaseAutonomously(ctx, req)
	if err != nil || first.ResultingHillState != caseflow.BlockedOnDecision {
		t.Fatal(first, err)
	}
	c, err := s.LoadCase(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	for key := range c.Decisions {
		if err := s.ResolveDecision(ctx, id, key, "resume_autonomous"); err != nil {
			t.Fatal(err)
		}
	}
	second, err := s.SolveCaseAutonomously(ctx, req)
	if err != nil || second.ResultingHillState != caseflow.Coordinating {
		t.Fatal(second, err)
	}
	replay := NewService(s.store, nil)
	fresh, events, err := replay.LoadCaseWithEvents(ctx, id)
	if err != nil || len(fresh.Decisions) != 1 || operatorHold(fresh, events) == "" {
		t.Fatal(err, fresh)
	}
	answers := replay.operatorAnswers(fresh, events, completionTurn{seat: "magi", session: first.SessionID, step: "case_solve"})
	if len(answers) != 1 || !answers[0].ResumeOnly || answers[0].Answer != "" || fresh.ProtectedPathsAllowed() {
		t.Fatal(answers)
	}
}
