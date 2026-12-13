package delegate

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestNormalizeAgentStreamLine_PreservesToolCallParametersAcrossHarnesses(t *testing.T) {
	cases := []struct {
		name string
		line string
		want string
	}{
		{
			name: "magi part.appended tool-call preserves args",
			line: `{"type":"part.appended","data":{"role":"assistant","part":{"kind":"tool-call","toolCall":{"name":"read","args":{"path":"internal/app/steering.go","start":10}}}}}`,
			want: `[tool] read | {"path":"internal/app/steering.go","start":10}`,
		},
		{
			name: "magi tool.started preserves args",
			line: `{"type":"tool.started","data":{"tool":"bash","args":{"command":"go test ./..."}}}`,
			want: `[tool] bash | {"command":"go test ./..."}`,
		},
		{
			name: "magi tool.started without args suppressed to avoid duplicate after part.appended",
			line: `{"type":"tool.started","data":{"callId":"c1","tool":"read"}}`,
			want: ``,
		},
		{
			name: "claude tool_use preserves input",
			line: `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Edit","input":{"file_path":"a.go","old_string":"x","new_string":"y"}}]}}`,
			want: `[tool] Edit | {"file_path":"a.go","new_string":"y","old_string":"x"}`,
		},
		{
			name: "opencode part tool preserves >240B input up to 2048B",
			line: `{"type":"tool","part":{"tool":"bash","state":{"status":"completed","input":{"command":"` + strings.Repeat("a", 300) + `"},"output":"ok"}}}`,
			want: `[tool] bash | {"command":"` + strings.Repeat("a", 300) + `"} => ok`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := normalizeAgentStreamLine(tc.line)
			if got != tc.want {
				t.Fatalf("normalizeAgentStreamLine = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestFormatToolArgsJSON_CapsAt2048BytesOnUTF8Boundary(t *testing.T) {
	raw := json.RawMessage(`{"content":"` + strings.Repeat("가", 1000) + `"}`)
	got := compactToolArgs(raw)
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("expected truncated suffix …, got len=%d", len(got))
	}
	if len(got) > defaultToolArgsMaxBytes+len("…") {
		t.Fatalf("expected bounded length <= %d, got %d", defaultToolArgsMaxBytes+len("…"), len(got))
	}
}
