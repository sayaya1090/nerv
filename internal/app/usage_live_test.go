package app

import (
	"context"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestUsageProjectionIncludesAutonomousOutputsAndLiveActiveRunTokens(t *testing.T) {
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
