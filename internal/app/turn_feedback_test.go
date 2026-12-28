package app

import (
	"context"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type feedbackJudge struct{}

func (feedbackJudge) Judge(context.Context, string, any) (port.Judgment, error) {
	return port.Judgment{Verdict: "incomplete", Reason: "누락된 결과\n제출 증빙 TEST-742\nAPI_KEY=redactionMarker"}, nil
}

func TestIncompleteTurnFeedback(t *testing.T) {
	for _, tc := range []struct{ name, step, answer string }{
		{"resume", "case_solve", ""}, {"answer", "case_solve", "직접 지시"},
		{"step-resume", "verify", ""}, {"step-answer", "verify", "직접 지시"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			const id = "CASE-JUDGE"
			s, d := setupLiveChatAutonomousTest(t, id, false)
			d.turns = 1 // Use the delegate's regular execution path without dock messages.
			s.judges[zone.Secure] = feedbackJudge{}
			if tc.step != "case_solve" {
				_, err := s.SaveCaseSteps(id, zone.Secure, []CaseStep{{StepID: tc.step, Title: "검증", AssignedSeat: "magi", Completion: "report", Status: "pending"}})
				if err != nil {
					t.Fatal(err)
				}
			}
			req := AutonomousSolveRequest{CaseID: id, SeatID: "magi", TargetBranch: "main"}
			first, err := s.SolveCaseAutonomously(ctx, req)
			if err != nil || first.ResultingHillState != caseflow.BlockedOnDecision {
				t.Fatal(first, err)
			}
			c, err := s.LoadCase(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			var decision string
			for _, card := range c.Decisions {
				if ref := card.NativeQuestion; ref != nil && ref.Incomplete && ref.StepID == tc.step {
					decision = card.DecisionID
				}
			}
			if decision == "" {
				t.Fatal(c.Decisions)
			}
			if tc.answer != "" {
				err = s.AnswerNativeQuestion(ctx, id, decision, tc.answer)
				req.Prompt = "추가 메모 확인"
			} else {
				err = s.ResolveDecision(ctx, id, decision, "resume_autonomous")
			}
			if err != nil {
				t.Fatal(err)
			}
			replay := NewService(s.store, nil)
			fresh, events, err := replay.LoadCaseWithEvents(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if fresh.ProtectedPathsAllowed() {
				t.Fatal("feedback granted permission")
			}
			for _, ev := range events {
				if strings.Contains(string(ev.Data), "redactionMarker") {
					t.Fatal("secret persisted")
				}
			}
			for _, key := range [][3]string{{"other", first.SessionID, tc.step}, {"magi", "other", tc.step}, {"magi", first.SessionID, "other"}} {
				if r, e := replay.pendingTurnAnswer(ctx, fresh, key[0], key[1], key[2]); e != nil || r != (turnReply{}) {
					t.Fatal(key, r, e)
				}
			}
			r, e := replay.pendingTurnAnswer(ctx, fresh, "magi", first.SessionID, tc.step)
			if e != nil || !strings.Contains(r.feedback, "TEST-742") || r.answer != tc.answer {
				t.Fatal(r, e)
			}
			s.judges[zone.Secure] = &stubCompletionJudge{verdict: "complete"}
			if _, err = s.SolveCaseAutonomously(ctx, req); err != nil {
				t.Fatal(err)
			}
			if len(d.prompts) != 2 {
				t.Fatal("unexpected executions", len(d.prompts))
			}
			got := d.prompts[1]
			if strings.Contains(s.BuildSeatSessionContext(c.Zone, "magi", first.SessionID), "TEST-742") {
				t.Fatal("feedback leaked into session history")
			}
			if strings.Count(got, "TEST-742") != 1 || !strings.Contains(got, "누락된 결과") || strings.Contains(got, "redactionMarker") || !strings.Contains(got, c.Goal) ||
				strings.Contains(got, "[운영자 답변]") != (tc.answer != "") || !strings.Contains(got, tc.answer) || !strings.Contains(got, req.Prompt) {
				t.Fatal(got)
			}
			for _, ev := range events {
				if ev.Type == ledger.DecisionResolved {
					_, err = s.store.AppendCase(ctx, id, ledger.Event{Type: ev.Type, CaseID: id, Zone: c.Zone, Actor: ev.Actor, Data: ev.Data})
					if err != nil {
						t.Fatal(err)
					}
				}
			}
			if r, e = replay.pendingTurnAnswer(ctx, fresh, "magi", first.SessionID, tc.step); e != nil || r != (turnReply{}) {
				t.Fatal("stale feedback", r, e)
			}
		})
	}
}

func TestOrdinaryQuestionDoesNotCarryFeedback(t *testing.T) {
	ctx := t.Context()
	s, _ := setupLiveChatAutonomousTest(t, "CASE-PLAIN", false)
	for _, id := range []string{"CASE-PLAIN", "CASE-OTHER"} {
		if id == "CASE-OTHER" {
			if _, err := s.OpenCase(ctx, id, "다른 케이스", zone.Secure, 30, 1); err != nil {
				t.Fatal(err)
			}
		}
		if err := s.EscalateCaseForAgentClarify(ctx, id, "magi", "shared", 0, "일반 질문"); err != nil {
			t.Fatal(err)
		}
		c, err := s.LoadCase(ctx, id)
		if err != nil || len(c.Decisions) != 1 {
			t.Fatal(c, err)
		}
		for key := range c.Decisions {
			if id == "CASE-PLAIN" {
				err = s.AnswerNativeQuestion(ctx, id, key, "첫 케이스 답변")
			} else {
				err = s.ResolveDecision(ctx, id, key, "resume_autonomous")
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		r, err := s.pendingTurnAnswer(ctx, c, "magi", "shared", "case_solve")
		want := ""
		if id == "CASE-PLAIN" {
			want = "첫 케이스 답변"
		}
		if err != nil || r.prompt("") != want || r.feedback != "" {
			t.Fatal(id, r, err)
		}
	}
}
