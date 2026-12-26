package delegate

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"testing"
)

func TestCLICompletionRequiresTerminalEvent(t *testing.T) {
	for _, tc := range []struct{ harness, start, end string }{
		{"codex", `{"type":"turn.started"}
{"type":"item.completed","item":{"type":"agent_message","text":"partial"}}`, `{"type":"turn.completed"}`},
		{"magi", `{"type":"part.appended"}`, `{"type":"turn.finished"}`},
		{"claude", `{"type":"assistant"}`, `{"type":"result","subtype":"success"}`},
		{"opencode", `{"type":"step_start"}`, `{"type":"step_finish"}`},
	} {
		if err := checkCLICompletion(tc.harness, tc.start); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Errorf("%s: %v", tc.harness, err)
		}
		if err := checkCLICompletion(tc.harness, tc.start+"\n"+tc.end); err != nil {
			t.Error(err)
		}
		if err := checkCLICompletion(tc.harness, "plain report"); err != nil {
			t.Error(err)
		}
	}
	for name, raw := range map[string]string{
		"agy":      `{"response":"partial","status":"ERROR","error":"authentication expired"}`,
		"codex":    `{"type":"turn.failed"}`,
		"claude":   `{"type":"result","subtype":"error_max_turns","result":"partial"}`,
		"magi":     `{"type":"turn.failed"}`,
		"opencode": `{"type":"error"}`,
	} {
		if checkCLICompletion(name, raw) == nil {
			t.Errorf("%s: accepted failed turn", name)
		}
	}
}

func TestACPPartialTurnNeverSucceeds(t *testing.T) {
	for _, tc := range []struct {
		result string
		want   error
	}{
		{"", io.ErrUnexpectedEOF},
		{"{}", io.ErrUnexpectedEOF},
		{`{"stopReason":"cancelled"}`, context.Canceled},
		{`{"stopReason":"max_tokens"}`, nil},
	} {
		frames := make(chan rpcMessage, 2)
		frames <- rpcMessage{Method: "session/update", Params: json.RawMessage(`{"sessionId":"s","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"partial"}}}`)}
		if tc.result != "" {
			frames <- rpcMessage{ID: json.RawMessage("1"), Result: json.RawMessage(tc.result)}
		}
		close(frames)
		r := nativeRPC{input: json.NewEncoder(io.Discard), frames: frames}
		_, err := r.turn(t.Context(), t.Context(), "agy", "s", nil, residentTurn{prompt: "hello"}, nil)
		if err == nil || tc.want != nil && !errors.Is(err, tc.want) {
			t.Errorf("result=%q, err=%v", tc.result, err)
		}
	}
}
