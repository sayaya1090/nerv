package delegate

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestReadCacheUsage_MagiSeparatesCumulativeAndLastStepContext(t *testing.T) {
	t.Parallel()
	// 1. Multi-step stream: step.finished reports per-step input, turn.finished reports cumulative input.
	multiStep := "" +
		`{"type":"step.finished","data":{"usage":{"in":40000,"out":500,"cached":30000}}}` + "\n" +
		`{"type":"step.finished","data":{"usage":{"in":65000,"out":700,"cached":55000}}}` + "\n" +
		`{"type":"turn.finished","data":{"usage":{"in":105000,"out":1200,"cached":85000,"cacheReported":true}}}` + "\n"
	cu := readCacheUsage("magi", multiStep)
	if cu == nil {
		t.Fatal("expected non-nil CacheUsage for magi multi-step stream")
	}
	if cu.InputTokens != 105000 || cu.ReadTokens != 85000 || cu.OutputTokens != 1200 {
		t.Fatalf("unexpected cumulative totals: %+v", cu)
	}
	if cu.LastInputTokens != 65000 {
		t.Fatalf("expected LastInputTokens=65000 (last step), got %d", cu.LastInputTokens)
	}

	// 2. Explicit lastIn / contextTokens on turn.finished takes precedence over cumulative in.
	explicitCtx := `{"type":"turn.finished","data":{"usage":{"in":220000,"out":1500,"cached":200000,"lastIn":58000,"cacheReported":true}}}` + "\n"
	cu2 := readCacheUsage("magi", explicitCtx)
	if cu2 == nil || cu2.InputTokens != 220000 || cu2.LastInputTokens != 58000 {
		t.Fatalf("expected InputTokens=220000 LastInputTokens=58000, got %+v", cu2)
	}

	// 3. Fallback when only turn.finished without step events or explicit context is present.
	fallback := `{"type":"turn.finished","data":{"usage":{"in":32000,"out":400,"cached":20000,"cacheReported":true}}}` + "\n"
	cu3 := readCacheUsage("magi", fallback)
	if cu3 == nil || cu3.InputTokens != 32000 || cu3.LastInputTokens != 32000 {
		t.Fatalf("expected fallback LastInputTokens=32000, got %+v", cu3)
	}
}

func TestMagiClaudeTranscriptWindowCountsOnlyNewRequests(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	dir := filepath.Join(home, ".claude", "projects", "magi")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "session.jsonl")
	write := func(path, id string, output int) {
		t.Helper()
		f, e := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
		if e != nil {
			t.Fatal(e)
		}
		defer f.Close()
		_, e = fmt.Fprintf(f, `{"type":"assistant","timestamp":%q,"requestId":%q,"message":{"usage":{"input_tokens":2,"cache_creation_input_tokens":10,"cache_read_input_tokens":100,"output_tokens":%d}}}`+"\n", time.Now().UTC().Format(time.RFC3339Nano), id, output)
		if e != nil {
			t.Fatal(e)
		}
	}
	write(file, "earlier", 42)
	w := startClaudeTranscriptWindow(home)
	defer w.home.Close()
	write(file, "a", 2)
	write(file, "a", 4)
	write(filepath.Join(dir, "child.jsonl"), "b", 8)
	n, c := w.usage()
	if n != 236 || c == nil || c.InputTokens != 224 || c.ReadTokens != 200 || c.OutputTokens != 12 {
		t.Fatalf("tokens=%d cache=%+v", n, c)
	}
}
