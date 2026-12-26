package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type routineReply struct {
	stubRoutineDelegate
	text string
	err  error
}

func (r routineReply) Consult(context.Context, port.ConsultRequest) (port.RunOutput, error) {
	return port.RunOutput{Text: r.text}, r.err
}

func TestRoutineInquiryOutcome(t *testing.T) {
	for _, tc := range []struct {
		seat string
		z    zone.Zone
	}{
		{"researcher-open", zone.Open}, {"architect-secure", zone.Secure},
	} {
		t.Run(tc.seat, func(t *testing.T) {
			ctx := context.Background()
			svc, _ := setupRoutineTestService(t)
			propose := false
			rt, err := svc.UpsertCompanionRoutine(ctx, app.CompanionRoutine{
				ID: "rt-inquiry", Title: "일일 점검", SeatID: tc.seat, Zone: tc.z,
				Enabled: true, Schedule: "1h", Prompt: "상태를 점검하세요.",
				MaxConsecutiveErrors: 2, ProposeCaseOnError: &propose,
			})
			if err != nil {
				t.Fatal(err)
			}
			rt, err = svc.TriggerRoutineNow(ctx, rt.ID)
			if err == nil || rt.LastStatus != "backoff" || rt.ConsecutiveErrors != 1 || !strings.Contains(rt.LastError, "empty_response") {
				t.Fatalf("empty reply: %v %+v", err, rt)
			}
			next, err := time.Parse(time.RFC3339, rt.NextRunAt)
			if err != nil || !next.After(time.Now()) {
				t.Fatalf("retry time %v %v", next, err)
			}
			setReply := func(r routineReply) { svc.WithExecutionEngine(nil, nil, map[string]port.DelegateAdapter{"agy": r}) }
			setReply(routineReply{err: errors.New("private-runtime-detail")})
			sc := svc.Scheduler()
			sc.EvaluateDueRoutines(ctx, next.Add(-time.Second))
			if got := svc.ListCompanionRoutines(tc.z, "", tc.seat)[0]; got.RunsTotal != 1 {
				t.Fatalf("early retry %+v", got)
			}
			if ids := sc.EvaluateDueRoutines(ctx, next.Add(time.Second)); len(ids) != 0 {
				t.Fatal(ids)
			}
			rt = svc.ListCompanionRoutines(tc.z, "", tc.seat)[0]
			if !rt.AutoPaused || rt.Enabled || rt.ConsecutiveErrors != 2 || rt.NextRunAt != "" || !strings.Contains(rt.LastError, "runtime_error") {
				t.Fatalf("failed retry %+v", rt)
			}
			run, ok := svc.GetRoutineRun(tc.z, rt.LastRunID)
			if !ok || run.Error != rt.LastError || strings.Contains(run.Error+run.Summary, "private-runtime-detail") {
				t.Fatalf("unsafe history %+v", run)
			}
			turns, err := svc.ListSeatInquiries(ctx, tc.z)
			if err != nil {
				t.Fatal(err)
			}
			matched := false
			for _, inq := range turns[tc.seat] {
				if inq.InquiryID == run.InquiryID && run.InquiryID != "" {
					matched = inq.Zone == tc.z && inq.Source == "runtime_unavailable" && inq.Error == run.Error
				}
			}
			if !matched {
				t.Fatalf("missing or unsafe inquiry for run %s inquiry %s", run.RunID, run.InquiryID)
			}
			if _, visible := svc.GetRoutineRun(zone.Open, rt.LastRunID); visible != (tc.z == zone.Open) {
				t.Fatal("wrong visibility")
			}
			rt.Enabled = true
			rt, err = svc.UpsertCompanionRoutine(ctx, rt)
			if err != nil {
				t.Fatal(err)
			}
			const answer = "안내 문구 ‘에이전트 응답 없음.’을 확인했습니다."
			setReply(routineReply{text: answer})
			rt, err = svc.TriggerRoutineNow(ctx, rt.ID)
			if err != nil || rt.LastStatus != "ok" || rt.LastSummary != answer || rt.LastError != "" || rt.ConsecutiveErrors != 0 {
				t.Fatalf("recovery %v %+v", err, rt)
			}
		})
	}
}

func TestRoutineInquiryInterruptedSnapshot(t *testing.T) {
	ctx := t.Context()
	svc, root := setupRoutineTestService(t)
	rt, err := svc.UpsertCompanionRoutine(ctx, app.CompanionRoutine{
		ID: "rt-interrupted", SeatID: "researcher-open", Zone: zone.Open,
		Title: "점검", Prompt: "점검하세요", Schedule: "1h", Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	svc.WithExecutionEngine(nil, nil, map[string]port.DelegateAdapter{
		"agy": routineReply{text: "partial", err: context.Canceled},
	})
	rt, err = svc.TriggerRoutineNow(ctx, rt.ID)
	if !errors.Is(err, context.Canceled) || !rt.AutoPaused || rt.Enabled || rt.NextRunAt != "" || rt.ConsecutiveErrors != 0 {
		t.Fatalf("interruption counted as a failure: %+v %v", rt, err)
	}
	run, ok := svc.GetRoutineRun(zone.Open, rt.LastRunID)
	if !ok || run.Status != app.RoutineStatusPaused || run.InquiryID == "" || run.Delegate != "agy" ||
		run.SeatID != rt.SeatID || run.FinishedAt == "" || !strings.Contains(run.Error, "interrupted") {
		t.Fatalf("lost interrupted run metadata: %+v", run)
	}
	st, err := jsonl.New(root)
	if err != nil {
		t.Fatal(err)
	}
	if ids, err := st.ListCases(ctx); err != nil || len(ids) != 0 {
		t.Fatalf("unexpected error proposal: %v %v", ids, err)
	}
}

func TestRoutineInquiryProposal(t *testing.T) {
	ctx := context.Background()
	svc, root := setupRoutineTestService(t)
	st, err := jsonl.New(root)
	if err != nil {
		t.Fatal(err)
	}
	rt, err := svc.UpsertCompanionRoutine(ctx, app.CompanionRoutine{
		ID: "rt-proposal", SeatID: "researcher-open", Zone: zone.Open, Title: "조사", Prompt: "조사하세요", Schedule: "1h", Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	svc.WithExecutionEngine(nil, nil, map[string]port.DelegateAdapter{"agy": routineReply{err: errors.New("private-runtime-detail")}})
	rt, err = svc.TriggerRoutineNow(ctx, rt.ID)
	if err == nil || !strings.Contains(rt.LastError, "runtime_error") {
		t.Fatalf("manual failure: %v", err)
	}
	svc.WithExecutionEngine(nil, nil, map[string]port.DelegateAdapter{"agy": routineReply{text: "  "}})
	next, err := time.Parse(time.RFC3339, rt.NextRunAt)
	if err != nil {
		t.Fatal(err)
	}
	svc.Scheduler().EvaluateDueRoutines(ctx, next)
	rt = svc.ListCompanionRoutines(zone.Open, "", rt.SeatID)[0]
	if rt.ConsecutiveErrors != 2 || !strings.Contains(rt.LastError, "empty_response") {
		t.Fatalf("scheduled failure %+v", rt)
	}
	ids, err := st.ListCases(ctx)
	if err != nil || len(ids) != 1 {
		t.Fatalf("expected one proposal: %v %v", ids, err)
	}
	c, err := svc.LoadCase(ctx, ids[0])
	if err != nil || c.Zone != zone.Open || c.SourceRoutineID != rt.ID {
		t.Fatalf("proposal scope: %v %+v", err, c)
	}
	data, err := json.Marshal(c)
	if err != nil || strings.Contains(string(data), "private-runtime-detail") || !strings.Contains(string(data), "runtime_error") {
		t.Fatalf("unsafe or missing proposal reason: %v", err)
	}
}
