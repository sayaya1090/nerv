package app

import (
	"context"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestUsageProjectionIncludesAutonomousOutputsAndLiveActiveRunTokens(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	st, err := jsonl.New(root)
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, nil)
	svc.stateRoot = root

	ep := zone.EndpointProfile{Name: "openai-codex", Zone: zone.Secure, BaseURL: "http://127.0.0.1:2455/v1", ApprovedForSecure: true}
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "codex-dev", ArchetypeID: archetype.BackendDev, Zone: zone.Secure,
		EndpointProfile: ep.Name, Delegate: "codex", AllowedNamespaces: []string{"services/**"},
	}, ep); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.OpenCase(ctx, "CASE-LIVE-1", "Fix codex token tracking", zone.Secure, 30, 2.0); err != nil {
		t.Fatal(err)
	}

	// 1. Live in-flight Codex turn emits incremental token usage via ReportLiveUsage.
	runCtx, finishRun := svc.registerActiveRun(ctx, ActiveRunInfo{
		RunID:    "run-codex-1",
		CaseID:   "CASE-LIVE-1",
		TaskID:   "case_solve",
		SeatID:   "codex-dev",
		Delegate: "codex",
		Zone:     zone.Secure,
		Mode:     "execute",
	})
	port.ReportLiveUsage(runCtx, 12500, &port.CacheUsage{InputTokens: 10000, ReadTokens: 8000})

	liveProj, err := svc.ComputeUsageProjection(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	if liveProj.TotalTokens != 12500 {
		t.Fatalf("expected live TotalTokens=12500, got %d", liveProj.TotalTokens)
	}
	if liveProj.CacheUsage == nil || liveProj.CacheUsage.InputTokens != 10000 || liveProj.CacheUsage.ReadTokens != 8000 {
		t.Fatalf("unexpected live CacheUsage: %+v", liveProj.CacheUsage)
	}
	if len(liveProj.ByCase) != 1 || liveProj.ByCase[0].TokensUsed != 12500 {
		t.Fatalf("unexpected live ByCase: %+v", liveProj.ByCase)
	}
	if len(liveProj.ByDelegate) != 1 || liveProj.ByDelegate[0].Delegate != "codex" || liveProj.ByDelegate[0].TokensUsed != 12500 {
		t.Fatalf("unexpected live ByDelegate: %+v", liveProj.ByDelegate)
	}

	// Open-zone reader must NOT see secure active-run tokens.
	openProj, err := svc.ComputeUsageProjection(ctx, zone.Open)
	if err != nil {
		t.Fatal(err)
	}
	if openProj.TotalTokens != 0 {
		t.Fatalf("expected open zone TotalTokens=0, got %d", openProj.TotalTokens)
	}

	// 2. When the turn finishes and writes RecordCaseAgentOutput before finishRun(),
	//    the run must NOT be double-counted.
	if err := svc.RecordCaseAgentOutput(zone.Secure, CaseAgentOutputEntry{
		RunID:      "run-codex-1",
		CaseID:     "CASE-LIVE-1",
		TaskID:     "case_solve",
		SeatID:     "codex-dev",
		Delegate:   "codex",
		Zone:       zone.Secure,
		Mode:       "execute",
		Status:     "completed",
		Excerpt:    "Codex 작업 완료",
		TokensUsed: 18400,
		CacheUsage: &port.CacheUsage{InputTokens: 15000, ReadTokens: 12000},
		DurationMS: 4200,
	}); err != nil {
		t.Fatal(err)
	}
	overlapProj, err := svc.ComputeUsageProjection(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	if overlapProj.TotalTokens != 18400 {
		t.Fatalf("expected deduplicated TotalTokens=18400 while active run is still closing, got %d", overlapProj.TotalTokens)
	}
	finishRun()

	doneProj, err := svc.ComputeUsageProjection(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	if doneProj.TotalTokens != 18400 {
		t.Fatalf("expected completed TotalTokens=18400, got %d", doneProj.TotalTokens)
	}
	if len(doneProj.BySeat) != 1 || doneProj.BySeat[0].TokensUsed != 18400 || doneProj.BySeat[0].RunsTotal != 1 {
		t.Fatalf("unexpected completed BySeat: %+v", doneProj.BySeat)
	}
}

func TestUpdateActiveRunUsageTracksLastInputAndOutputChanges(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	st, err := jsonl.New(root)
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, nil)
	svc.stateRoot = root

	runCtx, finishRun := svc.registerActiveRun(ctx, ActiveRunInfo{
		RunID:    "run-ctx-1",
		CaseID:   "CASE-CTX-1",
		TaskID:   "case_solve",
		SeatID:   "agy",
		Delegate: "agy",
		Zone:     zone.Secure,
		Mode:     "execute",
	})
	defer finishRun()

	port.ReportLiveUsage(runCtx, 50000, &port.CacheUsage{InputTokens: 48000, ReadTokens: 40000, OutputTokens: 200, LastInputTokens: 22000})
	// Even when InputTokens/ReadTokens stay the same, updated LastInputTokens/OutputTokens must propagate.
	port.ReportLiveUsage(runCtx, 50000, &port.CacheUsage{InputTokens: 48000, ReadTokens: 40000, OutputTokens: 450, LastInputTokens: 26000})

	runs := svc.ListActiveRuns(zone.Secure)
	if len(runs) != 1 || runs[0].CacheUsage == nil {
		t.Fatalf("expected active run with CacheUsage, got %+v", runs)
	}
	cu := runs[0].CacheUsage
	if cu.LastInputTokens != 26000 || cu.OutputTokens != 450 || cu.InputTokens != 48000 {
		t.Fatalf("unexpected active run CacheUsage: %+v", cu)
	}
	proj, err := svc.ComputeUsageProjection(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	if proj.CacheUsage == nil || proj.CacheUsage.OutputTokens != 450 {
		t.Fatalf("expected projection OutputTokens=450, got %+v", proj.CacheUsage)
	}
}

func TestFailedRunPersistsUsageBeforeQuotaError(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	root := t.TempDir()
	store, err := jsonl.New(root)
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(store, nil)
	svc.stateRoot = root
	const id = "CASE-QUOTA"
	if _, err := svc.OpenCase(ctx, id, "Review", zone.Secure, 30, 2); err != nil {
		t.Fatal(err)
	}
	runCtx, finish := svc.registerActiveRun(ctx, ActiveRunInfo{RunID: "q1", CaseID: id, SeatID: "reviewer", Delegate: "magi", Zone: zone.Secure})
	port.ReportLiveUsage(runCtx, 1050, &port.CacheUsage{InputTokens: 1000, ReadTokens: 800, OutputTokens: 50})
	const failure = "You've hit your 5-hour limit · resets 7:40pm (Asia/Seoul)"
	entry := CaseAgentOutputEntry{RunID: "q1", CaseID: id, SeatID: "reviewer", Delegate: "magi", Zone: zone.Secure, Mode: "execute", Status: "failed", Excerpt: "Read the release diff", RuntimeError: failure}
	if err := svc.RecordCaseAgentOutput(zone.Secure, entry); err != nil {
		t.Fatal(err)
	}
	finish()
	entry.RunID = "q2"
	if err := svc.RecordCaseAgentOutput(zone.Secure, entry); err != nil {
		t.Fatal(err)
	}
	reopened := NewService(store, nil)
	reopened.stateRoot = root
	rows, err := reopened.ListCaseAgentOutputs(ctx, id, zone.Secure)
	if err != nil || len(rows) != 2 {
		t.Fatalf("output rows=%v err=%v", rows, err)
	}
	for _, row := range rows {
		if row.RuntimeError != failure || !strings.Contains(row.Excerpt, "Read the release diff") {
			t.Fatalf("lost failure or progress: %+v", row)
		}
		if row.RunID == "q1" && (row.TokensUsed != 1050 || row.CacheUsage == nil || row.CacheUsage.ReadTokens != 800 || row.UsageStatus != "reported_before_stop") {
			t.Fatalf("lost measured usage: %+v", row)
		}
		if row.RunID == "q2" && (row.UsageStatus != "unreported" || row.CacheUsage != nil) {
			t.Fatalf("invented usage: %+v", row)
		}
	}
	projection, err := reopened.ComputeUsageProjection(ctx, zone.Secure)
	if err != nil || projection.TotalTokens != 1050 {
		t.Fatalf("projection=%+v err=%v", projection, err)
	}
}
