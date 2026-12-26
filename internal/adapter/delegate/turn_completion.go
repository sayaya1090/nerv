package delegate

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// A zero exit code only describes the CLI process. Once a harness opens a
// framed turn, its terminal event is required even if text has already arrived.
// Plain output and standalone schema documents have no such envelope.
func checkCLICompletion(harness, raw string) error {
	if harness == "agy" {
		var env struct {
			Status         string
			Response       *string
			ConversationID string `json:"conversation_id"`
			Error          json.RawMessage
		}
		if json.Unmarshal([]byte(raw), &env) == nil && (env.Response != nil || env.ConversationID != "" || len(env.Error) > 0) {
			switch strings.ToUpper(env.Status) {
			case "ERROR", "FAILED", "FAILURE", "CANCELLED", "CANCELED", "INTERRUPTED", "TIMEOUT", "TIMED_OUT", "ABORTED":
				return fmt.Errorf("agy execution status: %s", env.Status)
			}
		}
		return nil
	}
	pending := false
	for line := range strings.SplitSeq(raw, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var ev struct {
			Type, Subtype string
			IsError       bool `json:"is_error"`
			Data          json.RawMessage
		}
		if json.Unmarshal([]byte(line), &ev) != nil {
			continue
		}
		switch harness {
		case "codex":
			switch ev.Type {
			case "turn.started", "item.started", "item.completed":
				pending = true
			case "turn.completed":
				pending = false
			case "turn.failed", "turn.interrupted", "turn.cancelled":
				return fmt.Errorf("codex: %s", ev.Type)
			case "error":
				// A reconnect notice can be followed by a successful turn.
				pending = true
			}
		case "claude":
			switch ev.Type {
			case "assistant", "stream_event":
				pending = true
			case "result":
				if ev.IsError || strings.HasPrefix(ev.Subtype, "error") {
					return fmt.Errorf("claude reported an unsuccessful result")
				}
				pending = false
			case "error":
				pending = true
			}
		case "magi":
			switch ev.Type {
			case "prompt.submitted", "turn.started", "part.appended":
				pending = true
			case "turn.finished":
				pending = false
			case "turn.failed", "turn.cancelled", "error":
				var data struct{ Recovered bool }
				if json.Unmarshal(ev.Data, &data) != nil || !data.Recovered {
					return fmt.Errorf("magi: %s", ev.Type)
				}
			}
		case "opencode":
			switch ev.Type {
			case "step_start":
				pending = true
			case "step_finish":
				pending = false
			case "error":
				return fmt.Errorf("opencode: error event")
			}
		}
	}
	if pending {
		return fmt.Errorf("%s: missing terminal event: %w", harness, io.ErrUnexpectedEOF)
	}
	return nil
}
