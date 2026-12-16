package app

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestActiveRunCompactionStateTransitions(t *testing.T) {
	t.Parallel()
	st, err := jsonl.New(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, nil)
	_, finish := svc.registerActiveRun(context.Background(), ActiveRunInfo{
		RunID:    "run-compact-1",
		CaseID:   "CASE-170",
		SeatID:   "magi",
		Delegate: "magi",
		Zone:     zone.Secure,
		Mode:     "execute",
	})
	defer finish()

	lookup := func() ActiveRunInfo {
		t.Helper()
		for _, r := range svc.ListActiveRuns(zone.Secure) {
			if r.RunID == "run-compact-1" {
				return r
			}
		}
		t.Fatal("active run not found")
		return ActiveRunInfo{}
	}

	// 1. Start compaction sets Compacting=true and CompactionNote.
	svc.UpdateActiveRunOutput("run-compact-1", "[compaction:start] auto\n")
	r := lookup()
	if !r.Compacting || r.CompactionNote != "auto" {
		t.Fatalf("expected Compacting=true note=auto, got (%v, %q)", r.Compacting, r.CompactionNote)
	}

	// 2. Compaction done clears Compacting and records reduction note.
	svc.UpdateActiveRunOutput("run-compact-1", "[compaction:done] 128k → 34k (-73%)\n")
	r = lookup()
	if r.Compacting || r.CompactionNote != "128k → 34k (-73%)" {
		t.Fatalf("expected Compacting=false note='128k → 34k (-73%%)', got (%v, %q)", r.Compacting, r.CompactionNote)
	}

	// 3. Starting compaction and resuming normal output auto-clears Compacting=false.
	svc.UpdateActiveRunOutput("run-compact-1", "[compaction:start]\n")
	if !lookup().Compacting {
		t.Fatal("expected Compacting=true after second start")
	}
	svc.UpdateActiveRunOutput("run-compact-1", "[tool] read foo.go\n")
	if lookup().Compacting {
		t.Fatal("expected Compacting=false once normal output resumed")
	}

	// 4. Periodic Magi tool.progress compaction updates refresh CompactionNote in-place without log spam.
	svc.UpdateActiveRunOutput("run-compact-1", "[compaction:start] part 1/3 · 120 chars · 2s\n")
	svc.UpdateActiveRunOutput("run-compact-1", "[compaction:start] part 1/3 · 420 chars · 4s\n")
	svc.UpdateActiveRunOutput("run-compact-1", "[compaction:start] part 2/3 · 880 chars · 8s\n")
	r = lookup()
	if !r.Compacting || r.CompactionNote != "part 2/3 · 880 chars · 8s" {
		t.Fatalf("expected Compacting=true with latest progress note, got (%v, %q)", r.Compacting, r.CompactionNote)
	}
	if strings.Contains(r.LatestOutput, "part 1/3") {
		t.Fatalf("expected prior compaction progress lines to be replaced in-place, got %q", r.LatestOutput)
	}
	if strings.Count(r.LatestOutput, "[compaction:start] part 2/3 · 880 chars · 8s") != 1 {
		t.Fatalf("expected exactly one latest compaction progress line, got %q", r.LatestOutput)
	}
}

func TestUpdateActiveRunUsage_AGYImplicitCompactionDrop(t *testing.T) {
	t.Parallel()
	st, err := jsonl.New(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, nil)
	_, finish := svc.registerActiveRun(context.Background(), ActiveRunInfo{
		RunID:    "run-agy-drop",
		CaseID:   "CASE-170",
		SeatID:   "Gemini 4 Neon",
		Delegate: "agy",
		Zone:     zone.Secure,
		Mode:     "execute",
	})
	defer finish()

	svc.UpdateActiveRunUsage("run-agy-drop", 100000, &port.CacheUsage{InputTokens: 100000, LastInputTokens: 100000})
	svc.UpdateActiveRunUsage("run-agy-drop", 130000, &port.CacheUsage{InputTokens: 130000, LastInputTokens: 30000})

	var found ActiveRunInfo
	for _, r := range svc.ListActiveRuns(zone.Secure) {
		if r.RunID == "run-agy-drop" {
			found = r
		}
	}
	if !strings.Contains(found.CompactionNote, "100k → 30k (-70%)") {
		t.Fatalf("expected implicit AGY compaction note, got %q", found.CompactionNote)
	}
	if !strings.Contains(found.LatestOutput, "[compaction:done] 100k → 30k (-70%)") {
		t.Fatalf("expected implicit AGY compaction line in LatestOutput, got %q", found.LatestOutput)
	}
}

func TestUpdateActiveRunOutput_PreservesAbove3KBAndTrimsOnLineBoundary(t *testing.T) {
	t.Parallel()
	st, err := jsonl.New(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, nil)
	_, finish := svc.registerActiveRun(context.Background(), ActiveRunInfo{
		RunID:    "run-long-stream",
		CaseID:   "CASE-249",
		SeatID:   "magi-neon",
		Delegate: "magi",
		Zone:     zone.Secure,
		Mode:     "consult",
	})
	defer finish()

	lookupOutput := func() string {
		t.Helper()
		for _, r := range svc.ListActiveRuns(zone.Secure) {
			if r.RunID == "run-long-stream" {
				return r.LatestOutput
			}
		}
		t.Fatal("active run not found")
		return ""
	}

	firstTool := "[tool] read internal/app/steering.go\n"
	svc.UpdateActiveRunOutput("run-long-stream", firstTool)
	// Append ~12KB of output (well past the legacy 3KB excerpt cap).
	chunk := strings.Repeat("한글 스트림 응답 라인 테스트입니다.\n", 20)
	for i := 0; i < 12; i++ {
		svc.UpdateActiveRunOutput("run-long-stream", chunk)
	}
	got := lookupOutput()
	if !strings.HasPrefix(got, firstTool) {
		t.Fatalf("expected 12KB live stream to preserve leading tool call without 3KB truncation, got prefix %q (len=%d)", got[:min(80, len(got))], len(got))
	}

	// Exceed maxLiveRunOutputBytes (64KB) and verify trimming aligns to a clean line boundary.
	line := "[tool] inspect_module_step_line_payload_0123456789abcdef\n"
	svc.UpdateActiveRunOutput("run-long-stream", strings.Repeat(line, 1400))
	trimmed := lookupOutput()
	if len(trimmed) > maxLiveRunOutputBytes {
		t.Fatalf("expected LatestOutput <= %d bytes, got %d", maxLiveRunOutputBytes, len(trimmed))
	}
	if !strings.HasPrefix(trimmed, "[tool] ") {
		t.Fatalf("expected tail trim to start on a clean line boundary, got prefix %q", trimmed[:min(60, len(trimmed))])
	}
}
