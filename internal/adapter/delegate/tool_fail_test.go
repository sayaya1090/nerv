package delegate

import "testing"

func TestNormalizeAgentStreamLine_ToolFailAcrossHarnesses(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		line string
		want string
	}{
		{
			name: "magi tool.finished error",
			line: `{"type":"tool.finished","data":{"tool":"bash","failed":true,"exitCode":2,"error":"permission denied"}}`,
			want: `[tool:fail] bash (exit 2) => permission denied`,
		},
		{
			name: "magi tool.finished success suppressed",
			line: `{"type":"tool.finished","data":{"tool":"bash","failed":false,"exitCode":0}}`,
			want: ``,
		},
		{
			name: "magi part.appended tool-result isError",
			line: `{"type":"part.appended","data":{"role":"tool","part":{"kind":"tool-result","toolResult":{"name":"edit","isError":true,"output":"target not found"}}}}`,
			want: `[tool:fail] edit => target not found`,
		},
		{
			name: "claude tool_result is_error string content",
			line: `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_1","name":"Bash","is_error":true,"content":"exit status 1: build failed"}]}}`,
			want: `[tool:fail] Bash => exit status 1: build failed`,
		},
		{
			name: "claude tool_result is_error array content",
			line: `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_2","is_error":true,"content":[{"type":"text","text":"file does not exist"}]}]}}`,
			want: `[tool:fail] toolu_2 => file does not exist`,
		},
		{
			name: "codex command_execution non-zero exit_code",
			line: `{"type":"item.completed","item":{"type":"command_execution","command":"go test ./...","exit_code":1,"aggregated_output":"FAIL internal/app"}}`,
			want: `[tool:fail] go test ./... (exit 1) => FAIL internal/app`,
		},
		{
			name: "codex tool item failed status",
			line: `{"type":"item.completed","item":{"type":"mcp_tool_call","tool":"github_pr","status":"failed","error":"403 Forbidden"}}`,
			want: `[tool:fail] github_pr => 403 Forbidden`,
		},
		{
			name: "opencode part tool error preserved",
			line: `{"type":"tool","part":{"tool":"bash","state":{"status":"error","error":"command not found"}}}`,
			want: `[tool:fail] bash => command not found`,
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
