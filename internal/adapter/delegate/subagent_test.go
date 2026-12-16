package delegate

import (
	"testing"
)

func TestNormalizeAgentStreamLine_SubagentEventsAcrossHarnesses(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		line string
		want string
	}{
		{
			name: "magi child.started",
			line: `{"type":"child.started","data":{"role":"reviewer","task":"Inspect auth middleware"}}`,
			want: `[subagent:start] reviewer | Inspect auth middleware`,
		},
		{
			name: "magi child.finished ok",
			line: `{"type":"child.finished","data":{"role":"reviewer","summary":"No vulnerabilities found"}}`,
			want: `[subagent:done] reviewer | No vulnerabilities found`,
		},
		{
			name: "magi child.finished failed",
			line: `{"type":"child.finished","data":{"role":"reviewer","failed":true,"error":"timeout"}}`,
			want: `[subagent:fail] reviewer | timeout`,
		},
		{
			name: "magi tool.started spawn",
			line: `{"type":"tool.started","data":{"tool":"spawn","args":{"role":"researcher","task":"Find call sites"}}}`,
			want: `[subagent:start] researcher | Find call sites`,
		},
		{
			name: "claude Task tool call",
			line: `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Task","input":{"subagent_type":"Explore","description":"Trace API handlers"}}]}}`,
			want: `[subagent:start] Explore | Trace API handlers`,
		},
		{
			name: "claude Agent tool call",
			line: `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Agent","input":{"subagent_type":"code-reviewer","description":"Review PR diff"}}]}}`,
			want: `[subagent:start] code-reviewer | Review PR diff`,
		},
		{
			name: "agy invoke_subagent tool call",
			line: `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"invoke_subagent","input":{"Role":"Database Debugger","TypeName":"research","Prompt":"Inspect schema migrations"}}]}}`,
			want: `[subagent:start] Database Debugger | Inspect schema migrations`,
		},
		{
			name: "opencode part subagent completed",
			line: `{"type":"tool","part":{"tool":"task","state":{"status":"completed","input":{"subagent_type":"qa","description":"Run smoke"},"output":"All 12 checks passed"}}}`,
			want: `[subagent:done] qa | All 12 checks passed`,
		},
		{
			name: "opencode part subagent failed",
			line: `{"type":"tool","part":{"tool":"task","state":{"status":"error","input":{"subagent_type":"qa"},"error":"exit status 1"}}}`,
			want: `[subagent:fail] qa | exit status 1`,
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
