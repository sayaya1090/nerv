package delegate

import "testing"

func TestNormalizeAgentStreamLine_ThinkingAcrossHarnesses(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		line string
		want string
	}{
		{
			name: "magi part.appended reasoning",
			line: `{"type":"part.appended","data":{"role":"assistant","part":{"kind":"reasoning","text":"Checking auth middleware invariants"}}}`,
			want: `[thinking] Checking auth middleware invariants`,
		},
		{
			name: "magi part.appended thinking field",
			line: `{"type":"part.appended","data":{"role":"assistant","part":{"kind":"thinking","thinking":"Inspecting router table"}}}`,
			want: `[thinking] Inspecting router table`,
		},
		{
			name: "magi normal assistant text stays plain",
			line: `{"type":"part.appended","data":{"role":"assistant","part":{"kind":"text","text":"Final answer"}}}`,
			want: `Final answer`,
		},
		{
			name: "claude content thinking block and text separated",
			line: `{"type":"assistant","message":{"content":[{"type":"thinking","thinking":"Tracing race condition"},{"type":"text","text":"Root cause found."}]}}`,
			want: "[thinking] Tracing race condition\nRoot cause found.",
		},
		{
			name: "claude thinking_delta",
			line: `{"type":"content_block_delta","delta":{"type":"thinking_delta","thinking":"Comparing lock order"}}`,
			want: `[thinking] Comparing lock order`,
		},
		{
			name: "codex reasoning item with text",
			line: `{"type":"item.completed","item":{"type":"reasoning","text":"Analyzing SQL migration safety"}}`,
			want: `[thinking] Analyzing SQL migration safety`,
		},
		{
			name: "codex reasoning item with structured summary array",
			line: `{"type":"item.completed","item":{"type":"reasoning","summary":[{"type":"summary_text","text":"Step 1 check."},{"type":"summary_text","text":"Step 2 verify."}]}}`,
			want: `[thinking] Step 1 check. Step 2 verify.`,
		},
		{
			name: "opencode reasoning part preserved",
			line: `{"type":"message.part.updated","part":{"type":"reasoning","text":"Evaluating test coverage"}}`,
			want: `[thinking] Evaluating test coverage`,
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
