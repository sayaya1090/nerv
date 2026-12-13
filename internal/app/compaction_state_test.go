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
}

func TestUpdateActiveRunUsage_AGYImplicitCompactionDrop(t *testing.T) {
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
