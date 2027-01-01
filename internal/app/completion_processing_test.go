package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

var errCompletionProbe = errors.New("sensitive-marker /private/agent API_KEY=redactionMarker")

type processingLedger struct {
	port.ConditionalLedgerStore
	reads, writes, failRead, failWrite int
	lostReply                          bool
	onConflict                         func()
}

func (l *processingLedger) ReadCase(ctx context.Context, id string, from int64) ([]ledger.Event, error) {
	l.reads++
	if l.reads <= l.failRead {
		return nil, errCompletionProbe
	}
	return l.ConditionalLedgerStore.ReadCase(ctx, id, from)
}

func (l *processingLedger) AppendCaseIfSeq(ctx context.Context, id string, seq int64, evs ...ledger.Event) ([]int64, error) {
	cas := l.ConditionalLedgerStore
	if len(evs) == 1 && evs[0].Actor.ID == "completion" {
		l.writes++
		if l.writes <= l.failWrite {
			if l.onConflict != nil {
				l.onConflict()
			}
			if l.lostReply {
				if _, err := cas.AppendCaseIfSeq(ctx, id, seq, evs...); err != nil {
					return nil, err
				}
			}
			return nil, port.ErrLedgerSeqConflict
		}
	}
	return cas.AppendCaseIfSeq(ctx, id, seq, evs...)
}

type processingPaths struct {
	port.RepositoryReader
	calls, fail int
}

func (p *processingPaths) ChangedPaths(context.Context, string, string, string) (string, error) {
	p.calls++
	if p.calls <= p.fail {
		return "", errCompletionProbe
	}
	return "settings.go", nil
}

type processingJudge struct {
	calls, fail int
	onJudge     func()
	verdict     port.Judgment
}

func (j *processingJudge) Judge(_ context.Context, _ string, input any) (port.Judgment, error) {
	if _, ok := input.(map[string]any)["repository_change"]; !ok {
		return port.Judgment{}, nil
	}
	j.calls++
	if j.onJudge != nil {
		j.onJudge()
	}
	if j.calls <= j.fail {
		return port.Judgment{}, errCompletionProbe
	}
	return j.verdict, nil
}

func TestCompletionProcessingStages(t *testing.T) {
	for _, tc := range []struct {
		name, stage              string
		read, path, judge, audit int
		paths, judges, writes    int
		held                     bool
	}{
		{"history", "history", 2, 0, 0, 0, 0, 0, 0, true},
		{"paths", "changed_paths", 0, 2, 0, 0, 2, 0, 0, true},
		{"judge", "evaluate", 0, 0, 2, 0, 1, 2, 0, true},
		{"audit", "audit", 0, 0, 0, 2, 1, 1, 2, true},
		{"retry_history", "history", 1, 0, 0, 0, 1, 1, 1, false},
		{"retry_paths", "changed_paths", 0, 1, 0, 0, 2, 1, 1, false},
		{"retry_judge", "evaluate", 0, 0, 1, 0, 1, 2, 1, false},
		{"retry_audit", "audit", 0, 0, 0, 1, 1, 1, 2, false},
		{"invalid_details", "evaluate", 0, 0, 0, 0, 1, 2, 0, true},
		{"concurrent_judge", "audit", 0, 0, 0, 0, 2, 2, 2, false},
		{"lost_reply", "audit", 0, 0, 0, 1, 1, 1, 1, false},
		{"candidate", "binding", 0, 0, 0, 1, 1, 1, 1, true},
		{"revision", "binding", 0, 0, 0, 1, 1, 1, 1, true},
		{"criteria", "binding", 0, 0, 0, 1, 1, 1, 1, true},
		{"approval", "binding", 0, 0, 0, 1, 1, 1, 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			s, guard, rel := newBranchGuardFixture(t)
			const id = "CASE-TEST"
			answer457(t, s, id, "범위", "로컬 검증만")
			c, err := s.LoadCase(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			cells := &evidenceCells{revision: "tree"}
			s.cells = cells
			cell := port.Cell{RepoID: "repo", Path: t.TempDir(), RepoBacked: true, BaseSHA: guard.mergeSHA, HeadSHA: strings.Repeat("c", 40)}
			turn := completionTurn{"magi", "sess", "case_solve", cell}
			group := peerGroup{svc: s, c: c, owner: archetype.Seat{SeatID: "magi", Zone: c.Zone}, session: "sess", step: "case_solve", cell: cell}
			submitted, err := group.submitResult(ctx, []byte(`{"key":"test","report":"tested"}`))
			if err != nil {
				t.Fatal(err)
			}
			resultID := submitted.(map[string]string)["result_id"]
			l := &processingLedger{ConditionalLedgerStore: s.store.(port.ConditionalLedgerStore), failRead: tc.read, failWrite: tc.audit, lostReply: tc.name == "lost_reply"}
			l.onConflict = func() {
				switch tc.name {
				case "candidate":
					next := strings.Repeat("b", 40)
					guard.mergeSHA = next
					if _, e := s.UpdateReleasePlan(ctx, rel.ReleaseID, ReleasePlanPatch{CandidateSHA: &next}); e != nil {
						t.Fatal(e)
					}
				case "revision":
					cells.revision = "updated"
				case "criteria":
					if _, e := s.SaveCaseSteps(id, c.Zone, []CaseStep{{StepID: "new", Title: "추가 검증", Status: "pending"}}); e != nil {
						t.Fatal(e)
					}
				case "approval":
					answer457(t, s, id, "승인 변경", "철회")
				case "retry_audit":
					if _, e := l.AppendCase(ctx, id, ledger.Event{Type: ledger.CaseRetryUpdated, Zone: c.Zone, CaseID: id, Data: json.RawMessage("{}")}); e != nil {
						t.Fatal(e)
					}
				}
			}
			s.store = l
			paths := &processingPaths{fail: tc.path}
			s.repository.Read = paths
			j := &processingJudge{fail: tc.judge, verdict: port.Judgment{Verdict: "complete", Reason: "ok"}}
			if tc.name == "invalid_details" {
				j.verdict = port.Judgment{Verdict: "incomplete", Reason: "사유 누락 · 미충족 기준 GWT · 요구 증빙 "}
			}
			s.judges = map[zone.Zone]port.JudgmentProvider{c.Zone: j}
			if tc.name == "concurrent_judge" {
				j.onJudge = func() {
					j.onJudge = nil
					if _, err := s.judgeCaseCompletion(ctx, c, c.Goal, "done", nil, true, completionWorkflowContext{turn: turn}); err != nil {
						t.Fatal(err)
					}
				}
			}
			repair := false
			v, err := s.judgeCaseCompletion(ctx, c, c.Goal, "done", nil, true, completionWorkflowContext{turn: turn, repairEvidence: &repair})
			if repair || (err != nil) != tc.held || paths.calls != tc.paths || j.calls != tc.judges || l.writes != tc.writes {
				t.Fatalf("repair=%v err=%v paths=%d judges=%d writes=%d", repair, err, paths.calls, j.calls, l.writes)
			}
			if tc.held {
				if v.Verdict != "" {
					t.Fatal(v)
				}
				for range 2 {
					res, e := s.holdCompletion(ctx, c, 0, err)
					if e != nil || res.ResultingHillState != caseflow.BlockedOnDecision {
						t.Fatal(res, e)
					}
				}
			} else if v.Verdict != "complete" {
				t.Fatal(v)
			}
			fresh, events, e := s.LoadCaseWithEvents(ctx, id)
			if e != nil {
				t.Fatal(e)
			}
			var audits, holds int
			for _, ev := range events {
				if strings.Contains(string(ev.Data), "sensitive-marker") {
					t.Fatal("raw error leaked")
				}
				if ev.Type != ledger.CaseRetryUpdated || ev.Actor.ID != "completion" {
					continue
				}
				audits++
				var u retryUpdate
				if e := json.Unmarshal(ev.Data, &u); e != nil {
					t.Fatal(e)
				}
				a := u.Completion
				if a == nil || a.Results[resultID] == "" || a.Checkpoint != cell.HeadSHA || (a.Verdict == "processing_error") != tc.held {
					t.Fatalf("audit %+v", a)
				}
				if a.Current.Candidate != cell.BaseSHA {
					t.Fatal(a.Current)
				}
				if tc.name != "lost_reply" && tc.name != "concurrent_judge" {
					if len(a.Incidents) == 0 {
						t.Fatal("missing incident")
					}
					i := a.Incidents[len(a.Incidents)-1]
					if i.Stage != tc.stage || i.Code == "" || i.At.IsZero() {
						t.Fatal(i)
					}
				}
			}
			for _, card := range fresh.Decisions {
				if card.Resolved {
					continue
				}
				if !completionProcessingCard(card) || assessmentRetry(card) || !strings.Contains(card.Headline, tc.stage) || card.BlockingImpact == "" || hasDecisionOption(card, "complete_without_changes") {
					t.Fatal(card)
				}
				holds++
			}
			if audits != 1 || holds > 1 || (holds == 1) != tc.held {
				t.Fatal(audits, holds)
			}
		})
	}
}

func TestCompletionProcessingNoRework(t *testing.T) {
	for _, v := range []port.Judgment{{Verdict: "incomplete", Reason: "  "}, {Verdict: "unknown", Reason: "sensitive-marker"}, {Verdict: "needs_input"}, {Verdict: "incomplete", Reason: "완료 판단 근거 확인 필요"}} {
		t.Run(v.Verdict, func(t *testing.T) {
			const id = "CASE-JUDGE-HOLD"
			s, d := setupLiveChatAutonomousTest(t, id, false)
			d.turns = 1
			j := &processingJudge{verdict: v}
			s.judges[zone.Secure] = j
			req := AutonomousSolveRequest{CaseID: id, SeatID: "magi", SessionID: "sess", TargetBranch: "main"}
			r, err := s.SolveCaseAutonomously(t.Context(), req)
			if err != nil || r.ResultingHillState != caseflow.BlockedOnDecision || j.calls != 2 || len(d.prompts) != 1 {
				t.Fatal(r, err, j.calls, len(d.prompts))
			}
			for range 2 {
				if _, err = s.SolveCaseAutonomously(t.Context(), req); err == nil || len(d.prompts) != 1 {
					t.Fatal("automatic rework", err)
				}
			}
			_, inbox, err := s.OrderedInbox(t.Context())
			if err != nil || len(inbox) != 1 || !completionProcessingCard(inbox[0]) || !strings.Contains(inbox[0].Headline, "invalid_response") {
				t.Fatal(inbox, err)
			}
		})
	}
}

func TestCompletionProcessingRejectionFeedback(t *testing.T) {
	ctx := t.Context()
	const id = "CASE-1543"
	s, _ := setupLiveChatAutonomousTest(t, id, false)
	answer457(t, s, id, "검증 범위", "로컬만")
	const reason = "사유 · 측정값 누락\n미충족 기준 · 모바일 레이아웃\n요구 증빙 · 폭 390px 측정 결과"
	j := &processingJudge{verdict: port.Judgment{Verdict: "incomplete", Reason: reason + "\nAPI_KEY=redactionMarker"}}
	s.judges[zone.Secure] = j
	var prompts []string
	s.delegates["magi"] = &worktreeCloseAndTodoDelegate{onExecute: func(ctx context.Context, req port.ExecuteRequest) (port.RunOutput, error) {
		prompts = append(prompts, req.DirectPrompt)
		if len(prompts) == 1 {
			if _, e := port.CasePeerTools(ctx)(ctx, "submit_result", []byte(`{"key":"layout","report":"desktop"}`)); e != nil {
				return port.RunOutput{}, e
			}
		}
		return port.RunOutput{Text: "검증 보고"}, nil
	}}
	req := AutonomousSolveRequest{CaseID: id, SeatID: "magi", SessionID: "sess", TargetBranch: "main"}
	result, err := s.SolveCaseAutonomously(ctx, req)
	if err != nil || result.ResultingHillState != caseflow.BlockedOnDecision || len(prompts) != 2 {
		t.Fatal(result, err, len(prompts))
	}
	card := onlyAssessmentRetry(t, s, id)
	if !strings.Contains(card.TriedAndEvidence[0], reason) {
		t.Fatal(card)
	}
	_, events, err := s.LoadCaseWithEvents(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, ev := range events {
		if strings.Contains(string(ev.Data), "redactionMarker") {
			t.Fatal("secret persisted")
		}
		if ev.Type == ledger.CaseRetryUpdated && ev.Actor.ID == "completion" {
			var u retryUpdate
			if json.Unmarshal(ev.Data, &u) != nil || u.Completion == nil || u.Completion.Verdict != "incomplete" || !strings.Contains(u.Completion.Reason, reason) {
				t.Fatal(string(ev.Data))
			}
			count++
		}
	}
	if count != 2 {
		t.Fatal(count)
	}
	if err = s.ResolveDecision(ctx, id, card.DecisionID, "retry_autonomous"); err != nil {
		t.Fatal(err)
	}
	j.verdict = port.Judgment{Verdict: "complete", Reason: "검증 완료"}
	if _, err = s.SolveCaseAutonomously(ctx, req); err != nil || len(prompts) != 3 {
		t.Fatal(err, len(prompts))
	}
	for _, prompt := range prompts[1:] {
		for _, field := range strings.Split(reason, "\n") {
			if !strings.Contains(prompt, field) || strings.Contains(prompt, "redactionMarker") {
				t.Fatal(prompt)
			}
		}
	}
}
