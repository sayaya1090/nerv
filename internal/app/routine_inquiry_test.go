package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/work"
	"github.com/sayaya1090/nerv/internal/core/workspace"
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
			page := svc.ListRoutineRuns(tc.z, app.RoutineRunQuery{Query: run.InquiryID})
			if page.Total != 1 || len(page.Runs) != 1 || page.Runs[0].RunID != run.RunID {
				t.Fatalf("inquiry lookup returned wrong run: %+v", page)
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
		run.Reason != "interrupted" || run.SeatID != rt.SeatID || run.FinishedAt == "" || !strings.Contains(run.Error, "interrupted") {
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

func TestWorkRoutineScopeQuotaAndRestart(t *testing.T) {
	ctx := t.Context()
	svc, root := setupRoutineTestService(t)
	const ws = "project"
	const seat = "researcher-open"
	catalog := map[string]workspace.Workspace{ws: {ID: ws, Seats: []string{seat}}}
	svc.WithWorkspaces(catalog)
	propose := false
	rt, err := svc.UpsertCompanionRoutine(ctx, app.CompanionRoutine{ID: "rt-scope", WorkspaceID: ws, SeatID: seat, Title: "test", Prompt: "test", Enabled: true, Schedule: "1h", ProposeCaseOnError: &propose})
	if err != nil {
		t.Fatal(err)
	}
	for _, scope := range []app.MCPCallerScope{{WorkspaceID: ws, Role: zone.RoleViewer}, {WorkspaceID: "other", Role: zone.RoleOperator}} {
		if _, err := svc.TriggerRoutineNow(app.WithMCPCallerScope(ctx, scope), rt.ID); !errors.Is(err, zone.ErrZoneReadDenied) {
			t.Fatal(err)
		}
	}
	if got := svc.WorkView(zone.Open, ws, nil, work.Query{}, "all", true); got.Total != 0 {
		t.Fatal(got)
	}
	svc.WithExecutionEngine(nil, nil, map[string]port.DelegateAdapter{"agy": routineReply{text: "Individual quota reached."}})
	failed, err := svc.TriggerRoutineNow(app.WithMCPCallerScope(ctx, app.MCPCallerScope{WorkspaceID: ws, Role: zone.RoleOperator}), rt.ID)
	if err == nil || failed.LastStatus != "backoff" {
		t.Fatalf("%+v %v", failed, err)
	}
	first, ok := svc.GetRoutineRun(zone.Open, failed.LastRunID)
	if !ok || first.Reason != "quota_exhausted" || first.SessionID != workspace.SeatSessionID(ws, seat) ||
		first.InquiryID == "" || first.Delegate != "agy" || first.Attempt != work.Start {
		t.Fatal(first)
	}
	store, err := jsonl.New(root)
	if err != nil {
		t.Fatal(err)
	}
	after := app.NewService(store, declass.New()).WithDeploymentTier("hybrid-zones").WithExecutionEngine(nil, nil, map[string]port.DelegateAdapter{"agy": routineReply{text: "quota exceeded 설명 완료"}})
	after.WithWorkspaces(catalog)
	next, err := time.Parse(time.RFC3339, failed.NextRunAt)
	if err != nil {
		t.Fatal(err)
	}
	if ids := after.Scheduler().EvaluateDueRoutines(ctx, next.Add(-time.Second)); len(ids) != 0 {
		t.Fatal(ids)
	}
	if ids := after.Scheduler().EvaluateDueRoutines(ctx, next); len(ids) != 1 {
		t.Fatal(ids, after.ListCompanionRoutines(zone.Open, ws, seat))
	}
	runs := after.WorkView(zone.Open, ws, nil, work.Query{}, "all", true)
	if runs.Total != 2 {
		t.Fatal(runs)
	}
	for _, r := range runs.Runs {
		if r.RunID == first.RunID {
			if r.Reason != first.Reason || r.SessionID != first.SessionID || r.Delegate != first.Delegate || r.Status != "backoff" {
				t.Fatal(r)
			}
		} else if r.Attempt != work.Retry || r.PreviousRunID != first.RunID || r.Status != "ok" || r.Trigger != "scheduled" {
			t.Fatal(r)
		}
	}
	after.WithWorkspaces(map[string]workspace.Workspace{ws: {ID: ws}})
	if _, err := after.TriggerRoutineNow(ctx, rt.ID); !errors.Is(err, zone.ErrZoneReadDenied) {
		t.Fatalf("removed seat dispatched: %v", err)
	}
}
