package app

import (
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/work"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestWorkViewBatchRunSummariesMatchHistoryAndRespectScope(t *testing.T) {
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := NewService(st, nil)
	zeroCase := &caseflow.Case{
		ID: "CASE-ZERO", WorkspaceID: "ws-a", Zone: zone.Secure,
		Goal: "No runs yet", State: caseflow.Triage, AssignedSeat: "dev-a",
		CreatedAt: "2026-12-31T01:00:00Z",
	}
	retriedCase := &caseflow.Case{
		ID: "CASE-RETRY", WorkspaceID: "ws-a", Zone: zone.Secure,
		Goal: "Failed then succeeded", State: caseflow.Verified, AssignedSeat: "dev-a",
		CreatedAt: "2026-12-31T01:05:00Z",
	}
	otherWsCase := &caseflow.Case{
		ID: "CASE-WSB", WorkspaceID: "ws-b", Zone: zone.Secure,
		Goal: "Other workspace case", State: caseflow.CellRunning, AssignedSeat: "dev-b",
		CreatedAt: "2026-12-31T01:10:00Z",
	}

	if err := s.RecordCaseAgentOutput(zone.Secure, CaseAgentOutputEntry{
		OutputID: "out-1", RunID: "run-1", CaseID: "CASE-RETRY", SeatID: "dev-a",
		Zone: zone.Secure, Status: OutputStatusFailed, StartedAt: "2026-12-31T02:00:00Z", CreatedAt: "2026-12-31T02:01:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordCaseAgentOutput(zone.Secure, CaseAgentOutputEntry{
		OutputID: "out-2", RunID: "run-2", CaseID: "CASE-RETRY", SeatID: "dev-a",
		Zone: zone.Secure, Status: OutputStatusCompleted, Excerpt: "done", StartedAt: "2026-12-31T02:10:00Z", CreatedAt: "2026-12-31T02:12:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordCaseAgentOutput(zone.Secure, CaseAgentOutputEntry{
		OutputID: "out-b", RunID: "run-b", CaseID: "CASE-WSB", SeatID: "dev-b",
		Zone: zone.Secure, Status: OutputStatusFailed, StartedAt: "2026-12-31T02:15:00Z", CreatedAt: "2026-12-31T02:16:00Z",
	}); err != nil {
		t.Fatal(err)
	}

	sc := s.Scheduler()
	sc.mu.Lock()
	sc.routines["RT-1"] = &CompanionRoutine{
		ID: "RT-1", WorkspaceID: "ws-a", Zone: zone.Secure, SeatID: "dev-a",
		Title: "Daily check", Enabled: true, LastStatus: RoutineStatusOK, CreatedAt: "2026-12-31T01:00:00Z",
	}
	sc.upsertRoutineRunLocked(RoutineRunRecord{RunID: "RRUN-1", RoutineID: "RT-1", WorkspaceID: "ws-a", Zone: zone.Secure, SeatID: "dev-a", Status: RoutineStatusBackoff, StartedAt: "2026-12-31T02:00:00Z", FinishedAt: "2026-12-31T02:01:00Z"})
	sc.upsertRoutineRunLocked(RoutineRunRecord{RunID: "RRUN-2", RoutineID: "RT-1", WorkspaceID: "ws-a", Zone: zone.Secure, SeatID: "dev-a", Status: RoutineStatusOK, StartedAt: "2026-12-31T02:20:00Z", FinishedAt: "2026-12-31T02:21:00Z"})
	sc.upsertRoutineRunLocked(RoutineRunRecord{RunID: "RRUN-OTHER", RoutineID: "RT-1", WorkspaceID: "ws-b", Zone: zone.Secure, SeatID: "dev-b", Status: RoutineStatusBackoff, StartedAt: "2026-12-31T02:30:00Z"})
	sc.mu.Unlock()

	cases := []WorkCase{{Case: zeroCase}, {Case: retriedCase}, {Case: otherWsCase}}

	// 1) Initial load with history=false: returns batch summaries WITHOUT serializing full runs array!
	summaryView := s.WorkView(zone.Secure, "ws-a", cases, work.Query{}, "all", false)
	if len(summaryView.Runs) != 0 {
		t.Fatalf("expected 0 serialized runs when history=false, got %d", len(summaryView.Runs))
	}
	byID := map[string]work.WorkItem{}
	for _, it := range summaryView.Items {
		byID[it.ID] = it
	}
	if _, leaked := byID["CASE-WSB"]; leaked {
		t.Fatal("ws-b case leaked into ws-a summary")
	}
	if got := byID["CASE-ZERO"]; got.RunCount != 0 || got.LastRunID != "" {
		t.Fatalf("CASE-ZERO expected 0 runs, got %+v", got)
	}
	if got := byID["CASE-RETRY"]; got.RunCount != 2 || got.LastRunID != "run-2" || got.LastRunStatus != "completed" {
		t.Fatalf("CASE-RETRY expected 2 runs / last run-2 completed, got %+v", got)
	}
	if got := byID["RT-1"]; got.RunCount != 2 || got.LastRunID != "RRUN-2" || got.LastRunStatus != "ok" {
		t.Fatalf("RT-1 expected 2 runs (excluding ws-b) / last RRUN-2 ok, got %+v", got)
	}

	// 2) Timeline view with status=failed still finds past failed runs of completed/verified work items!
	failedView := s.WorkView(zone.Secure, "ws-a", cases, work.Query{Status: "failed"}, "all", true)
	if len(failedView.Runs) != 2 {
		t.Fatalf("expected 2 failed runs in ws-a (run-1 and RRUN-1), got %+v", failedView.Runs)
	}
}

func TestWorkViewOpenZoneAndPermissionScopeConsistency(t *testing.T) {
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := NewService(st, nil)
	openCase := &caseflow.Case{
		ID: "CASE-MIXED", WorkspaceID: "ws-a", Zone: zone.Open,
		Goal: "Open case with public and private tasks", State: caseflow.Verified, AssignedSeat: "dev-a",
		CreatedAt: "2026-12-31T01:00:00Z",
	}
	secOnlyCase := &caseflow.Case{
		ID: "CASE-SEC-ONLY", WorkspaceID: "ws-a", Zone: zone.Secure,
		Goal: "Secure only case", State: caseflow.CellRunning, AssignedSeat: "dev-a",
		CreatedAt: "2026-12-31T01:05:00Z",
	}
	if err := s.RecordCaseAgentOutput(zone.Open, CaseAgentOutputEntry{
		OutputID: "o-pub", RunID: "run-pub", CaseID: "CASE-MIXED", TaskID: "task-pub", SeatID: "dev-a",
		Zone: zone.Open, Status: OutputStatusCompleted, Excerpt: "public ok",
		StartedAt: "2026-12-31T02:00:00Z", CreatedAt: "2026-12-31T02:01:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordCaseAgentOutput(zone.Open, CaseAgentOutputEntry{
		OutputID: "o-priv", RunID: "run-priv", CaseID: "CASE-MIXED", TaskID: "task-priv", SeatID: "dev-a",
		Zone: zone.Open, Status: OutputStatusFailed, Excerpt: "private fail",
		StartedAt: "2026-12-31T02:10:00Z", CreatedAt: "2026-12-31T02:11:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordCaseAgentOutput(zone.Secure, CaseAgentOutputEntry{
		OutputID: "o-sec", RunID: "run-sec", CaseID: "CASE-SEC-ONLY", TaskID: "task-sec", SeatID: "dev-a",
		Zone: zone.Secure, Status: OutputStatusCompleted, Excerpt: "sec ok",
		StartedAt: "2026-12-31T02:20:00Z", CreatedAt: "2026-12-31T02:21:00Z",
	}); err != nil {
		t.Fatal(err)
	}

	publicTasks := map[string]bool{"task-pub": true}
	workCases := []WorkCase{
		{Case: openCase, PublicTasks: publicTasks},
		{Case: secOnlyCase},
	}

	// Open zone: summary count & last run MUST match open-zone detail history (1 public run only; secure case excluded)
	openSummary := s.WorkView(zone.Open, "ws-a", workCases, work.Query{}, "all", false)
	openDetail := s.WorkView(zone.Open, "ws-a", workCases, work.Query{CaseID: "CASE-MIXED"}, "all", true)
	if len(openSummary.Items) != 1 || openSummary.Items[0].ID != "CASE-MIXED" {
		t.Fatalf("open zone must only expose open case, got %+v", openSummary.Items)
	}
	if openSummary.Items[0].RunCount != 1 || openSummary.Items[0].LastRunID != "run-pub" || openSummary.Items[0].LastRunStatus != "completed" {
		t.Fatalf("open zone summary mismatch: %+v", openSummary.Items[0])
	}
	if len(openDetail.Runs) != 1 || openDetail.Runs[0].RunID != "run-pub" {
		t.Fatalf("open zone detail history mismatch: %+v", openDetail.Runs)
	}

	// Secure zone: sees both cases and both runs of CASE-MIXED (summary count == detail count == 2)
	secSummary := s.WorkView(zone.Secure, "ws-a", workCases, work.Query{}, "all", false)
	secDetail := s.WorkView(zone.Secure, "ws-a", workCases, work.Query{CaseID: "CASE-MIXED"}, "all", true)
	if len(secSummary.Items) != 2 {
		t.Fatalf("secure zone expected 2 items, got %d", len(secSummary.Items))
	}
	if secSummary.Items[0].RunCount != 2 || secSummary.Items[0].LastRunID != "run-priv" || secSummary.Items[0].LastRunStatus != "failed" {
		t.Fatalf("secure zone summary mismatch: %+v", secSummary.Items[0])
	}
	if len(secDetail.Runs) != 2 {
		t.Fatalf("secure zone detail history expected 2 runs, got %d", len(secDetail.Runs))
	}
}
