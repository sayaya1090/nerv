package delegate

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestNormalizeAgentStreamLine_PreservesToolCallParametersAcrossHarnesses(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
	raw := json.RawMessage(`{"content":"` + strings.Repeat("가", 1000) + `"}`)
	got := compactToolArgs(raw)
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("expected truncated suffix …, got len=%d", len(got))
	}
	if len(got) > defaultToolArgsMaxBytes+len("…") {
		t.Fatalf("expected bounded length <= %d, got %d", defaultToolArgsMaxBytes+len("…"), len(got))
	}
}

func TestFormatToolCallAndCmd_FlattensMultilineQuotesAndMalformedJSON(t *testing.T) {
	t.Parallel()
	// 1. Multi-line [cmd] with single-quoted python script must stay on a single line.
	cmdLine := normalizeAgentStreamLine(`{"type":"item.started","item":{"type":"command_execution","command":"python3 -c 'import os\nprint(1)'"}}`)
	if strings.ContainsAny(cmdLine, "\r\n") {
		t.Fatalf("expected single-line [cmd], got %q", cmdLine)
	}
	if cmdLine != "[cmd] python3 -c 'import os print(1)'" {
		t.Fatalf("unexpected [cmd] line: %q", cmdLine)
	}

	// 2. Malformed JSON starting with '{' and ending with '}' must still flatten raw newlines.
	malformed := formatToolArgsJSON("{command: 'echo a\necho b'}", defaultToolArgsMaxBytes)
	if strings.ContainsAny(malformed, "\r\n") {
		t.Fatalf("expected malformed JSON fallback to flatten newlines, got %q", malformed)
	}
	if malformed != "{command: 'echo a echo b'}" {
		t.Fatalf("unexpected malformed JSON fallback: %q", malformed)
	}

	// 3. Tool call line with multiline title/name and single-quoted args stays single line.
	tcLine := formatToolCallLine("[tool] ", "Run command:\npython3 -c 'x'", map[string]any{
		"command": "git commit -m 'line1\nline2'",
	})
	if strings.ContainsAny(tcLine, "\r\n") {
		t.Fatalf("expected single-line tool call, got %q", tcLine)
	}
	if !strings.HasPrefix(tcLine, "[tool] Run command: python3 -c 'x' | ") {
		t.Fatalf("unexpected tool call line prefix: %q", tcLine)
	}
}

func TestNativeStreamEmitter_SeparatesStructuredMarkersFromPrecedingText(t *testing.T) {
	t.Parallel()
	var buf strings.Builder
	emit, emitStructured := newNativeStreamEmitter(func(s string) {
		buf.WriteString(s)
	}, nil)

	emit("작업을 시작합니다.")
	emitStructured(`[tool] Run update_steps | {"steps":[]}`)
	emitStructured(`[thinking] 다음 파일 확인`)
	emit("완료했습니다.\n")
	emitStructured(`[compaction:done] 10k -> 3k`)

	want := "작업을 시작합니다.\n[tool] Run update_steps | {\"steps\":[]}\n[thinking] 다음 파일 확인\n완료했습니다.\n[compaction:done] 10k -> 3k\n"
	if buf.String() != want {
		t.Fatalf("native stream output mismatch:\ngot:  %q\nwant: %q", buf.String(), want)
	}
}
