package delegate

import (
	"strings"
	"testing"
)

func TestNormalizeAgentStreamLine_CompactionAcrossHarnesses(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		line string
		want string
	}{
		{
			name: "magi compaction started",
			line: `{"type":"compaction.started","data":{"trigger":"auto"}}`,
			want: `[compaction:start] auto`,
		},
		{
			name: "magi tool.progress compact with structured progress",
			line: `{"type":"tool.progress","data":{"callId":"compact","name":"compact","text":"compacting the conversation — summary part 1/3 · 420 chars received · 6s elapsed","progress":{"done":0,"total":3,"chars":420,"elapsedMs":6000}}}`,
			want: `[compaction:start] part 1/3 · 420 chars · 6s`,
		},
		{
			name: "magi tool.progress compact text fallback",
			line: `{"type":"tool.progress","data":{"name":"compact","text":"compacting the conversation"}}`,
			want: `[compaction:start] compacting the conversation`,
		},
		{
			name: "magi tool.progress non-compact ignored",
			line: `{"type":"tool.progress","data":{"name":"wait_for","text":"still waiting"}}`,
			want: ``,
		},
		{
			name: "magi compaction completed with reduction",
			line: `{"type":"compaction","data":{"tokensBefore":128000,"tokensAfter":34000}}`,
			want: `[compaction:done] 128k → 34k (-73%)`,
		},
		{
			name: "claude system status compacting",
			line: `{"type":"system","subtype":"status","status":"compacting"}`,
			want: `[compaction:start]`,
		},
		{
			name: "claude system compact_boundary",
			line: `{"type":"system","subtype":"compact_boundary","compact_metadata":{"trigger":"auto","pre_tokens":145000}}`,
			want: `[compaction:done] pre 145k · auto`,
		},
		{
			name: "claude ordinary system frame still suppressed",
			line: `{"type":"system","subtype":"init","session_id":"abc"}`,
			want: ``,
		},
		{
			name: "codex context_compacted",
			line: `{"type":"context_compacted","tokens_before":90000,"tokens_after":25000}`,
			want: `[compaction:done] 90k → 25k (-72%)`,
		},
		{
			name: "codex item started compaction",
			line: `{"type":"item.started","item":{"type":"compaction"}}`,
			want: `[compaction:start]`,
		},
		{
			name: "codex item completed compaction",
			line: `{"type":"item.completed","item":{"type":"compaction","tokens_before":60000,"tokens_after":18000}}`,
			want: `[compaction:done] 60k → 18k (-70%)`,
		},
		{
			name: "opencode session.compacted",
			line: `{"type":"session.compacted"}`,
			want: `[compaction:done]`,
		},
		{
			name: "opencode compaction part running",
			line: `{"type":"message.part.updated","part":{"type":"compaction","status":"running"}}`,
			want: `[compaction:start]`,
		},
		{
			name: "opencode compaction part auto done",
			line: `{"type":"message.part.updated","part":{"type":"compaction","auto":true}}`,
			want: `[compaction:done] auto`,
		},
		{
			name: "agy context summary marker",
			line: `{"type":"summary","text":"<CONTEXT_SUMMARY>prior summary</CONTEXT_SUMMARY>"}`,
			want: `[compaction:done] context summary`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := normalizeAgentStreamLine(tc.line)
			if got != tc.want {
				t.Fatalf("normalizeAgentStreamLine(%s) = %q, want %q", tc.line, got, tc.want)
			}
		})
	}
}

func TestDetectCompactionDrop_AGYImplicitCompaction(t *testing.T) {
	t.Parallel()
	line, ok := detectCompactionDrop(128000, 34000)
	if !ok || !strings.Contains(line, "[compaction:done]") || !strings.Contains(line, "128k → 34k (-73%)") {
		t.Fatalf("expected implicit compaction drop line, got (%q, %v)", line, ok)
	}
	if _, ok := detectCompactionDrop(5000, 1000); ok {
		t.Fatal("expected small context (<8k) not to trigger compaction drop")
	}
	if _, ok := detectCompactionDrop(100000, 75000); ok {
		t.Fatal("expected modest drop (<40%) not to trigger compaction drop")
	}
}
