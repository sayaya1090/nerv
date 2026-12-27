package delegate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
	"io"
	"strings"
)

type streamTapWriter struct {
	strategy      HarnessStrategy
	buf           io.Writer
	redactSecrets []string
	onOutput      func(string)
	usageTracker  *liveUsageTracker
	onUsage       func(int, *port.CacheUsage)
	lineBuf       string
}

func newStreamTapWriter(buf io.Writer, redactSecrets []string, onOutput func(string)) *streamTapWriter {
	var cleaned []string
	for _, s := range redactSecrets {
		if t := strings.TrimSpace(s); t != "" {
			cleaned = append(cleaned, t)
		}
	}
	return &streamTapWriter{
		strategy:      strategyFor(""),
		buf:           buf,
		redactSecrets: cleaned,
		onOutput:      onOutput,
	}
}

func (w *streamTapWriter) withLiveUsage(harness string, onUsage func(int, *port.CacheUsage)) *streamTapWriter {
	w.strategy = strategyFor(harness)
	if onUsage != nil {
		w.usageTracker = newLiveUsageTracker(harness)
		w.onUsage = onUsage
	}
	return w
}

func (w *streamTapWriter) Write(p []byte) (int, error) {
	n, err := w.buf.Write(p)
	if (w.onOutput == nil && w.onUsage == nil) || len(p) == 0 {
		return n, err
	}
	w.lineBuf += string(p)
	for {
		idx := strings.IndexByte(w.lineBuf, '\n')
		if idx < 0 {
			break
		}
		rawLine := w.lineBuf[:idx]
		w.lineBuf = w.lineBuf[idx+1:]
		w.emitLine(rawLine, true)
	}
	if w.onOutput != nil {
		trimmed := strings.TrimSpace(w.lineBuf)
		if len(w.lineBuf) > maxStreamLineBytes {
			// Hard upper bound even for lines starting with `{` so malformed/huge single-line JSON never grows unboundedly.
			emitNow, holdTail := zone.SplitSafeRedactionWindow(w.lineBuf, streamChunkHoldBytes)
			w.emitChunk(emitNow)
			w.lineBuf = holdTail
		} else if len(w.lineBuf) > 1024 && !strings.HasPrefix(trimmed, "{") {
			emitNow, holdTail := zone.SplitSafeRedactionWindow(w.lineBuf, streamChunkHoldBytes)
			w.emitChunk(emitNow)
			w.lineBuf = holdTail
		}
	}
	return n, err
}

func (w *streamTapWriter) flush() {
	if (w.onOutput == nil && w.onUsage == nil) || strings.TrimSpace(w.lineBuf) == "" {
		w.lineBuf = ""
		return
	}
	w.emitLine(w.lineBuf, true)
	w.lineBuf = ""
}

func (w *streamTapWriter) emitChunk(rawChunk string) {
	if w.onOutput == nil || strings.TrimSpace(rawChunk) == "" {
		return
	}
	redacted := zone.RedactSecrets(rawChunk, w.redactSecrets...)
	w.onOutput(redacted)
}

func (w *streamTapWriter) emitLine(rawLine string, withNewline bool) {
	if w.usageTracker != nil && w.onUsage != nil {
		if tokens, cache, ok := w.usageTracker.FeedLine(rawLine); ok {
			w.onUsage(tokens, cache)
		}
	}
	if w.onOutput == nil {
		return
	}
	norm := w.strategy.parseLine(rawLine)
	if norm == "" {
		return
	}
	norm = zone.RedactSecrets(norm, w.redactSecrets...)
	if withNewline {
		w.onOutput(norm + "\n")
	} else {
		w.onOutput(norm)
	}
}

// DetectHarnessUserInputRequest reports whether a JSONL harness event stream contained a native
// user-input or question tool request across any supported harness (magi, claude, agy, codex, opencode).
func DetectHarnessUserInputRequest(raw string) bool {
	for _, line := range strings.Split(raw, "\n") {
		if frameRequestsUserInput([]byte(line)) {
			return true
		}
	}
	return false
}

func isUserQuestionToolName(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "askuserquestion", "ask_user_question", "ask_question", "ask_user", "request_user_input", "question":
		return true
	default:
		return false
	}
}

func frameRequestsUserInput(raw []byte) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) < 2 || trimmed[0] != '{' || trimmed[len(trimmed)-1] != '}' {
		return false
	}
	var obj map[string]any
	if json.Unmarshal(trimmed, &obj) != nil {
		return false
	}
	tp, _ := obj["type"].(string)
	ev, _ := obj["event"].(string)
	switch strings.ToLower(strings.TrimSpace(tp)) {
	case "question.requested", "request_user_input", "user_input.requested":
		return true
	}
	switch strings.ToLower(strings.TrimSpace(ev)) {
	case "question.requested", "question_requested", "request_user_input":
		return true
	}
	if dataMap, ok := obj["data"].(map[string]any); ok {
		if part, ok := dataMap["part"].(map[string]any); ok {
			if tc, ok := part["toolCall"].(map[string]any); ok {
				if name, _ := tc["name"].(string); isUserQuestionToolName(name) {
					return true
				}
			}
			if tc, ok := part["tool_call"].(map[string]any); ok {
				if name, _ := tc["name"].(string); isUserQuestionToolName(name) {
					return true
				}
			}
			if name, _ := part["name"].(string); isUserQuestionToolName(name) {
				return true
			}
		}
		if toolName, _ := dataMap["tool"].(string); isUserQuestionToolName(toolName) {
			return true
		}
		if name, _ := dataMap["name"].(string); isUserQuestionToolName(name) {
			return true
		}
	}
	if part, ok := obj["part"].(map[string]any); ok {
		if toolName, _ := part["tool"].(string); isUserQuestionToolName(toolName) {
			return true
		}
	}
	if item, ok := obj["item"].(map[string]any); ok {
		if name, _ := item["name"].(string); isUserQuestionToolName(name) {
			return true
		}
		if toolName, _ := item["tool"].(string); isUserQuestionToolName(toolName) {
			return true
		}
	}
	if msg, ok := obj["message"].(map[string]any); ok {
		if content, ok := msg["content"].([]any); ok {
			for _, c := range content {
				cm, ok := c.(map[string]any)
				if !ok {
					continue
				}
				cType, _ := cm["type"].(string)
				if cType == "tool_use" || cType == "tool-call" || cType == "function_call" {
					if name, _ := cm["name"].(string); isUserQuestionToolName(name) {
						return true
					}
				}
			}
		}
	}
	return false
}

func nativeTodoSnapshot(list any) string {
	items, ok := list.([]any)
	if !ok {
		return ""
	}
	rows := make([]map[string]any, 0, len(items))
	for _, item := range items {
		task, ok := item.(map[string]any)
		if !ok {
			return ""
		}
		row := map[string]any{}
		for _, key := range []string{"id", "content", "title", "text", "step", "status"} {
			if v, ok := task[key].(string); ok {
				row[key] = v
			}
		}
		if v, ok := task["completed"].(bool); ok {
			row["completed"] = v
		}
		rows = append(rows, row)
	}
	b, _ := json.Marshal(map[string]any{"todos": rows})
	return string(b)
}

func truncateStreamField(raw string, maxBytes int) string {
	s := strings.Join(strings.Fields(strings.ReplaceAll(raw, "\r\n", "\n")), " ")
	if maxBytes > 0 && len(s) > maxBytes {
		cut := maxBytes
		for cut > 0 && (s[cut]&0xC0) == 0x80 {
			cut--
		}
		s = strings.TrimSpace(s[:cut]) + "…"
	}
	return s
}

func formatMagiHarnessNotice(tag, toolName, decision, msg string) string {
	toolName = strings.TrimSpace(toolName)
	decision = strings.TrimSpace(decision)
	msg = truncateStreamField(msg, 500)
	var head string
	switch {
	case toolName != "" && decision != "":
		head = fmt.Sprintf("%s (%s)", toolName, decision)
	case toolName != "":
		head = toolName
	case decision != "":
		head = fmt.Sprintf("(%s)", decision)
	}
	switch {
	case head != "" && msg != "":
		return fmt.Sprintf("%s %s: %s", tag, head, msg)
	case head != "":
		return fmt.Sprintf("%s %s", tag, head)
	case msg != "":
		return fmt.Sprintf("%s %s", tag, msg)
	default:
		return ""
	}
}

// normalizeAgentStreamLine extracts human-readable agent output from stream-json / opencode JSONL events
// while preserving plain text output lines as-is.
func normalizeAgentStreamLine(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if !strings.HasPrefix(trimmed, "{") || !strings.HasSuffix(trimmed, "}") {
		return strings.TrimRight(raw, "\r\n")
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(trimmed), &obj); err != nil {
		return strings.TrimRight(raw, "\r\n")
	}
	tp, _ := obj["type"].(string)
	tpLower := strings.ToLower(strings.TrimSpace(tp))
	if tpLower == "step_start" || tpLower == "step_finish" || tpLower == "ping" {
		return ""
	}
	// Claude Code stream-json emits `system` frames for compaction status & boundary markers.
	if tpLower == "system" {
		subLower := strings.ToLower(jsonStringField(obj, "subtype"))
		statusLower := strings.ToLower(jsonStringField(obj, "status"))
		if subLower == "compact_boundary" || subLower == "compaction" {
			meta, _ := obj["compact_metadata"].(map[string]any)
			pre := jsonIntField(meta, "pre_tokens", "tokens_before", "tokensBefore")
			if pre == 0 {
				pre = jsonIntField(obj, "pre_tokens", "tokens_before", "tokensBefore")
			}
			post := jsonIntField(meta, "post_tokens", "tokens_after", "tokensAfter")
			trigger := jsonStringField(meta, "trigger", "reason")
			return formatCompactionDone(pre, post, trigger)
		}
		if statusLower == "compacting" || subLower == "compacting" || subLower == "compaction_started" {
			return formatCompactionStart(jsonStringField(obj, "trigger", "reason", "message"))
		}
		return ""
	}
	// Generic top-level compaction events across Codex, OpenCode, Claude, and AGY (skip when wrapped in Magi `data`).
	if _, hasDataMap := obj["data"].(map[string]any); !hasDataMap {
		switch tpLower {
		case "compaction.started", "compaction_started", "session.compacting", "context.compacting":
			return formatCompactionStart(jsonStringField(obj, "trigger", "reason", "message"))
		case "context_compacted", "compaction.completed", "compaction_completed", "session.compacted", "context_summary", "context.compacted":
			before := jsonIntField(obj, "tokens_before", "tokensBefore", "pre_tokens")
			after := jsonIntField(obj, "tokens_after", "tokensAfter", "post_tokens")
			return formatCompactionDone(before, after, jsonStringField(obj, "trigger", "reason"))
		}
		if strings.EqualFold(jsonStringField(obj, "status"), "compacting") {
			return formatCompactionStart(jsonStringField(obj, "trigger", "reason", "message"))
		}
	}
	// Nested tools can emit another CLI's envelope. Preserve precedence and
	// distinguish suppressed events ("", true) from unrecognized ones.
	if line, handled := parseMagiFrame(tp, tpLower, obj); handled {
		return line
	}
	if line, handled := parseOpenCodeFrame(obj); handled {
		return line
	}
	if line, handled := parseClaudeFrame(obj); handled {
		return line
	}
	if line, handled := parseCodexFrame(tpLower, obj); handled {
		return line
	}
	for _, k := range []string{"text", "result", "answer", "output", "summary", "message"} {
		if s, ok := obj[k].(string); ok && strings.TrimSpace(s) != "" {
			trimmedVal := strings.TrimSpace(s)
			if strings.Contains(trimmedVal, "<CONTEXT_SUMMARY>") {
				return formatCompactionDone(0, 0, "context summary")
			}
			return trimmedVal
		}
	}
	if tp != "" {
		return ""
	}
	return trimmed
}

func parseMagiFrame(tp, tpLower string, obj map[string]any) (string, bool) {
	// Magi `-output json` wraps event payloads inside `data` (`part.appended`, `tool.started`, `compaction`, `council.*`).
	if dataMap, ok := obj["data"].(map[string]any); ok {
		switch tpLower {
		case "todos.changed":
			return nativeTodoSnapshot(dataMap["todos"]), true
		case "compaction.started", "compaction_started", "compaction.running":
			return formatCompactionStart(jsonStringField(dataMap, "trigger", "reason", "message")), true
		case "tool.progress":
			if strings.EqualFold(jsonStringField(dataMap, "name", "tool"), "compact") {
				return formatCompactionProgress(dataMap), true
			}
			return "", true
		case "compaction", "compaction.completed", "compaction.finished", "compaction_completed":
			before := jsonIntField(dataMap, "tokensBefore", "tokens_before", "pre_tokens")
			after := jsonIntField(dataMap, "tokensAfter", "tokens_after", "post_tokens")
			return formatCompactionDone(before, after, jsonStringField(dataMap, "trigger", "reason")), true
		case "status":
			if strings.EqualFold(jsonStringField(dataMap, "status", "state"), "compacting") {
				return formatCompactionStart(jsonStringField(dataMap, "message", "detail")), true
			}
			if msg := jsonStringField(dataMap, "message", "detail", "note", "text"); msg != "" {
				return formatMagiHarnessNotice("[note]", "", "", msg), true
			}
			return "", true
		case "permission.requested", "permission.resolved", "permission.note", "permission_note":
			toolName := jsonStringField(dataMap, "name", "tool", "toolName", "command")
			dec := jsonStringField(dataMap, "decision", "outcome", "status")
			msg := jsonStringField(dataMap, "note", "message", "reason", "detail", "text")
			return formatMagiHarnessNotice("[permission]", toolName, dec, msg), true
		case "note", "system.note", "notice", "harness.note":
			msg := jsonStringField(dataMap, "note", "message", "detail", "text", "reason")
			return formatMagiHarnessNotice("[note]", "", "", msg), true
		case "harness.intervention", "harness.guardrail", "harness.policy", "guardrail", "policy.note":
			toolName := jsonStringField(dataMap, "name", "tool", "policy", "rule")
			msg := jsonStringField(dataMap, "message", "note", "detail", "text", "reason")
			return formatMagiHarnessNotice("[harness]", toolName, "", msg), true
		case "warning", "harness.warning":
			msg := jsonStringField(dataMap, "message", "note", "detail", "text", "reason")
			return formatMagiHarnessNotice("[warning]", "", "", msg), true
		case "part.delta", "thinking.delta", "reasoning.delta", "thought.delta":
			deltaKind := strings.ToLower(jsonStringField(dataMap, "kind", "partKind", "part_kind"))
			if deltaKind == "reasoning" || deltaKind == "thinking" || tpLower != "part.delta" {
				txt := jsonStringField(dataMap, "delta", "thinking", "reasoning", "thought", "text")
				if line := formatThinkingLine(txt); line != "" {
					return line, true
				}
			}
			return "", true
		case "part.appended":
			role, _ := dataMap["role"].(string)
			if part, ok := dataMap["part"].(map[string]any); ok {
				kind, _ := part["kind"].(string)
				if strings.EqualFold(kind, "reasoning") || strings.EqualFold(kind, "thinking") {
					txt, _ := part["text"].(string)
					if strings.TrimSpace(txt) == "" {
						txt, _ = part["thinking"].(string)
					}
					if line := formatThinkingLine(txt); line != "" {
						return line, true
					}
					return "", true
				}
				if role == "assistant" && (kind == "" || kind == "text") {
					if txt, _ := part["text"].(string); strings.TrimSpace(txt) != "" {
						return strings.TrimSpace(txt), true
					}
				}
				if kind == "tool-call" {
					if tc, ok := part["toolCall"].(map[string]any); ok {
						if name, _ := tc["name"].(string); strings.TrimSpace(name) != "" {
							rawArgs := firstNonNilField(tc, "args", "input", "arguments")
							if line, ok := formatSubagentToolCall(name, rawArgs); ok {
								return line, true
							}
							callID := jsonStringField(tc, "callId", "call_id", "id")
							if callID == "" {
								callID = jsonStringField(part, "callId", "call_id")
							}
							return formatToolStartLine(name, callID, rawArgs), true
						}
					}
				}
				if kind == "tool-result" {
					tr, _ := part["toolResult"].(map[string]any)
					if tr == nil {
						tr = part
					}
					callID := jsonStringField(tr, "callId", "call_id", "id")
					if callID == "" {
						callID = jsonStringField(part, "callId", "call_id")
					}
					durMs, _ := toolFailMapInt(tr, "durationMs", "duration_ms")
					errMsg := toolFailMapString(tr, "error", "err")
					exitCode, _ := toolFailMapInt(tr, "exitCode", "exit_code")
					isErr := toolFailMapBool(tr, "isError", "is_error", "failed") || errMsg != "" || exitCode != 0
					name := toolFailMapString(tr, "name", "tool", "toolName")
					if name == "" {
						name = toolFailMapString(part, "name", "tool")
					}
					detail := errMsg
					if detail == "" {
						detail = extractToolResultText(tr["output"])
					}
					if detail == "" {
						detail = extractToolResultText(tr["content"])
					}
					if detail == "" {
						detail = toolFailMapString(tr, "text", "message")
					}
					if isErr {
						return formatToolFailLineWithMeta(name, callID, exitCode, durMs, detail), true
					}
					if callID != "" || durMs > 0 {
						return formatToolDoneLine(name, callID, durMs, detail), true
					}
				}
				kindLower := strings.ToLower(strings.TrimSpace(kind))
				roleLower := strings.ToLower(strings.TrimSpace(role))
				switch kindLower {
				case "permission", "permission-note", "permission_note":
					toolName := jsonStringField(part, "name", "tool", "toolName")
					dec := jsonStringField(part, "decision", "outcome", "status")
					msg := jsonStringField(part, "text", "note", "message", "reason", "detail")
					return formatMagiHarnessNotice("[permission]", toolName, dec, msg), true
				case "warning":
					msg := jsonStringField(part, "text", "message", "note", "detail")
					return formatMagiHarnessNotice("[warning]", "", "", msg), true
				case "note", "notice", "system", "system-note", "system_note":
					msg := jsonStringField(part, "text", "note", "message", "detail")
					return formatMagiHarnessNotice("[note]", "", "", msg), true
				default:
					if roleLower != "" && roleLower != "assistant" && roleLower != "user" && roleLower != "tool" {
						if msg := jsonStringField(part, "text", "note", "message", "detail"); msg != "" {
							return formatMagiHarnessNotice("[note]", "", "", msg), true
						}
					}
				}
			}
			return "", true
		case "tool.started":
			if toolName, _ := dataMap["tool"].(string); strings.TrimSpace(toolName) != "" {
				rawArgs := firstNonNilField(dataMap, "args", "input", "arguments")
				if rawArgs == nil {
					// Magi emits `tool.started` (callId+tool only, no args) immediately after
					// `part.appended(tool-call)` which already carries full JSON args.
					return "", true
				}
				if line, ok := formatSubagentToolCall(toolName, rawArgs); ok {
					return line, true
				}
				callID := jsonStringField(dataMap, "callId", "call_id", "id")
				return formatToolStartLine(toolName, callID, rawArgs), true
			}
			return "", true
		case "tool.finished", "tool.failed", "tool.error":
			callID := jsonStringField(dataMap, "callId", "call_id", "id")
			durMs, _ := toolFailMapInt(dataMap, "durationMs", "duration_ms")
			errMsg := toolFailMapString(dataMap, "error", "err", "message")
			exitCode, _ := toolFailMapInt(dataMap, "exitCode", "exit_code")
			status := strings.ToLower(toolFailMapString(dataMap, "status"))
			failed := tp == "tool.failed" || tp == "tool.error" ||
				toolFailMapBool(dataMap, "failed", "isError", "is_error") ||
				status == "failed" || status == "error" ||
				errMsg != "" || exitCode != 0
			name := toolFailMapString(dataMap, "tool", "name", "command")
			if failed {
				detail := errMsg
				if detail == "" {
					detail = extractToolResultText(dataMap["output"])
				}
				return formatToolFailLineWithMeta(name, callID, exitCode, durMs, detail), true
			}
			detail := extractToolResultText(dataMap["output"])
			if callID != "" || durMs > 0 || detail != "" {
				return formatToolDoneLine(name, callID, durMs, detail), true
			}
			return "", true
		case "child.started", "subagent.started", "spawn.started":
			role := subagentMapString(dataMap, "role", "name", "agent", "session", "child")
			detail := subagentMapString(dataMap, "task", "prompt", "goal", "description", "title")
			return formatSubagentLine("start", role, detail), true
		case "child.finished", "child.completed", "subagent.finished", "subagent.completed", "spawn.finished":
			role := subagentMapString(dataMap, "role", "name", "agent", "session", "child")
			errMsg := subagentMapString(dataMap, "err", "error", "failure")
			failed, _ := dataMap["failed"].(bool)
			if failed || errMsg != "" {
				return formatSubagentLine("fail", role, errMsg), true
			}
			summary := subagentMapString(dataMap, "summary", "text", "result", "output", "title")
			return formatSubagentLine("done", role, summary), true
		case "child.failed", "subagent.failed", "spawn.failed":
			role := subagentMapString(dataMap, "role", "name", "agent", "session", "child")
			errMsg := subagentMapString(dataMap, "err", "error", "message", "failure")
			return formatSubagentLine("fail", role, errMsg), true
		case "council.convened":
			return "[council] consensus review started", true
		case "council.progress", "council.hint", "council.note":
			if hint := jsonStringField(dataMap, "progressHint", "hint", "message", "text", "note"); hint != "" {
				return "[council] " + truncateStreamField(hint, 500), true
			}
			return "", true
		case "council.verdict":
			member, _ := dataMap["member"].(string)
			decision, _ := dataMap["decision"].(string)
			if member != "" && decision != "" {
				return "[council/" + member + "] " + decision, true
			}
			return "", true
		case "council.decided":
			if dec, _ := dataMap["closingDecision"].(string); strings.TrimSpace(dec) != "" {
				return "[council] " + strings.TrimSpace(dec), true
			}
			return "", true
		case "error", "turn.failed":
			if msg, _ := dataMap["message"].(string); strings.TrimSpace(msg) != "" {
				return strings.TrimSpace(msg), true
			}
			if errStr, _ := dataMap["error"].(string); strings.TrimSpace(errStr) != "" {
				return strings.TrimSpace(errStr), true
			}
		default:
			return "", true
		}
	}
	return "", false
}

func parseOpenCodeFrame(obj map[string]any) (string, bool) {
	if part, ok := obj["part"].(map[string]any); ok {
		partType, _ := part["type"].(string)
		if strings.EqualFold(partType, "compaction") {
			partStatus := strings.ToLower(jsonStringField(part, "status", "state"))
			if partStatus == "running" || partStatus == "started" || partStatus == "compacting" || partStatus == "pending" {
				return formatCompactionStart(jsonStringField(part, "trigger", "reason")), true
			}
			before := jsonIntField(part, "tokens_before", "tokensBefore", "pre_tokens")
			after := jsonIntField(part, "tokens_after", "tokensAfter", "post_tokens")
			detail := jsonStringField(part, "trigger", "reason")
			if detail == "" {
				if autoVal, ok := part["auto"].(bool); ok && autoVal {
					detail = "auto"
				}
			}
			return formatCompactionDone(before, after, detail), true
		}
		if name, _ := part["tool"].(string); strings.TrimSpace(name) != "" {
			state, _ := part["state"].(map[string]any)
			if strings.EqualFold(name, "todowrite") && state != nil && state["status"] == "completed" {
				input, _ := state["input"].(map[string]any)
				if snap := nativeTodoSnapshot(input["todos"]); snap != "" {
					return snap, true
				}
			}
			if isSubagentToolName(name) {
				var inp any
				var st, outStr, errStr string
				if state != nil {
					inp = state["input"]
					st, _ = state["status"].(string)
					outStr, _ = state["output"].(string)
					errStr, _ = state["error"].(string)
				}
				switch strings.ToLower(strings.TrimSpace(st)) {
				case "error", "failed":
					if line, ok := formatSubagentToolResult(name, inp, true, errStr); ok {
						return line, true
					}
				case "completed", "done":
					if line, ok := formatSubagentToolResult(name, inp, false, outStr); ok {
						return line, true
					}
				default:
					if line, ok := formatSubagentToolCall(name, inp); ok {
						return line, true
					}
				}
			}
			callID := jsonStringField(part, "callID", "callId", "call_id", "id")
			stLower := ""
			if state != nil {
				stLower = strings.ToLower(strings.TrimSpace(jsonStringField(state, "status")))
			}
			if stLower == "running" || stLower == "pending" || stLower == "started" {
				var inp any
				if state != nil {
					inp = state["input"]
				}
				return formatToolStartLine(name, callID, inp), true
			}
			if (stLower == "completed" || stLower == "done") && callID != "" {
				var outStr string
				var durMs int
				if state != nil {
					if rawOut, _ := state["output"].(string); strings.TrimSpace(rawOut) != "" {
						outStr = rawOut
					}
					durMs, _ = toolFailMapInt(state, "durationMs", "duration_ms")
				}
				return formatToolDoneLine(name, callID, durMs, outStr), true
			}
			prefix := "[tool] "
			if stLower == "error" || stLower == "failed" {
				if callID != "" {
					var errStr string
					if state != nil {
						errStr = jsonStringField(state, "error", "output")
					}
					return formatToolFailLineWithMeta(name, callID, 0, 0, errStr), true
				}
				prefix = "[tool:fail] "
			}
			var argsStr, outStr string
			if state != nil {
				if inp, exists := state["input"]; exists && inp != nil {
					argsStr = formatToolArgsJSON(inp, defaultToolArgsMaxBytes)
				}
				if rawOut, _ := state["output"].(string); strings.TrimSpace(rawOut) != "" {
					outStr = truncateStreamField(rawOut, 220)
				} else if rawErr, _ := state["error"].(string); strings.TrimSpace(rawErr) != "" {
					outStr = truncateStreamField(rawErr, 220)
				}
			}
			line := prefix + strings.TrimSpace(name)
			if argsStr != "" {
				line += " | " + argsStr
			}
			if outStr != "" {
				line += " => " + outStr
			}
			return line, true
		}
		if txt, _ := part["text"].(string); strings.TrimSpace(txt) != "" {
			if strings.EqualFold(partType, "reasoning") || strings.EqualFold(partType, "thinking") {
				return formatThinkingLine(txt), true
			}
			return strings.TrimSpace(txt), true
		}
	}
	return "", false
}

func parseClaudeFrame(obj map[string]any) (string, bool) {
	if delta, ok := obj["delta"].(map[string]any); ok {
		deltaType, _ := delta["type"].(string)
		if thinking, _ := delta["thinking"].(string); strings.TrimSpace(thinking) != "" || strings.EqualFold(deltaType, "thinking_delta") {
			if line := formatThinkingLine(thinking); line != "" {
				return line, true
			}
		}
		if txt, _ := delta["text"].(string); strings.TrimSpace(txt) != "" {
			return strings.TrimSpace(txt), true
		}
	}
	if msg, ok := obj["message"].(map[string]any); ok {
		if content, ok := msg["content"].([]any); ok {
			var parts []string
			for _, c := range content {
				if cm, ok := c.(map[string]any); ok {
					cType, _ := cm["type"].(string)
					if strings.EqualFold(cType, "tool_result") {
						if toolFailMapBool(cm, "is_error", "isError") {
							name := toolFailMapString(cm, "name", "tool_name", "tool_use_id")
							detail := extractToolResultText(cm["content"])
							parts = append(parts, formatToolFailLine(name, 0, detail))
							continue
						}
						callID := jsonStringField(cm, "tool_use_id", "call_id", "id")
						if callID != "" {
							name := jsonStringField(cm, "name", "tool_name")
							detail := extractToolResultText(cm["content"])
							if line := formatToolDoneLine(name, callID, 0, detail); line != "" {
								parts = append(parts, line)
							}
						}
						continue
					}
					if strings.EqualFold(cType, "thinking") || strings.EqualFold(cType, "reasoning") {
						thinking, _ := cm["thinking"].(string)
						if strings.TrimSpace(thinking) == "" {
							thinking, _ = cm["text"].(string)
						}
						if line := formatThinkingLine(thinking); line != "" {
							parts = append(parts, line)
						}
						continue
					}
					if txt, _ := cm["text"].(string); strings.TrimSpace(txt) != "" {
						parts = append(parts, strings.TrimSpace(txt))
					} else if name, _ := cm["name"].(string); strings.TrimSpace(name) != "" {
						if strings.EqualFold(name, "TodoWrite") {
							input, _ := cm["input"].(map[string]any)
							if snap := nativeTodoSnapshot(input["todos"]); snap != "" {
								parts = append(parts, snap)
								continue
							}
						}
						if line, ok := formatSubagentToolCall(name, cm["input"]); ok {
							parts = append(parts, line)
							continue
						}
						callID := jsonStringField(cm, "id", "call_id")
						parts = append(parts, formatToolStartLine(name, callID, cm["input"]))
					}
				}
			}
			if len(parts) > 0 {
				return strings.Join(parts, "\n"), true
			}
		}
	}
	return "", false
}

func parseCodexFrame(tpLower string, obj map[string]any) (string, bool) {
	if item, ok := obj["item"].(map[string]any); ok {
		itemType := strings.ToLower(jsonStringField(item, "type"))
		if itemType == "todo_list" {
			return nativeTodoSnapshot(item["items"]), true
		}
		if itemType == "compaction" || itemType == "context_compaction" {
			if tpLower == "item.started" {
				return formatCompactionStart(jsonStringField(item, "trigger", "reason")), true
			}
			before := jsonIntField(item, "tokens_before", "tokensBefore", "pre_tokens")
			after := jsonIntField(item, "tokens_after", "tokensAfter", "post_tokens")
			return formatCompactionDone(before, after, jsonStringField(item, "trigger", "reason")), true
		}
		if itemType == "reasoning" || itemType == "thinking" {
			if line := formatThinkingLine(extractCodexReasoningText(item)); line != "" {
				return line, true
			}
			return "", true
		}
		exitCode, hasExit := toolFailMapInt(item, "exit_code", "exitCode")
		itemStatus := strings.ToLower(toolFailMapString(item, "status"))
		itemErr := toolFailMapString(item, "error", "err")
		if (hasExit && exitCode != 0) || itemStatus == "failed" || itemStatus == "error" || itemErr != "" {
			name := toolFailMapString(item, "command", "tool", "name", "type")
			detail := itemErr
			if detail == "" {
				detail = toolFailMapString(item, "aggregated_output", "output", "text")
			}
			return formatToolFailLine(name, exitCode, detail), true
		}
		if txt, _ := item["text"].(string); strings.TrimSpace(txt) != "" {
			return strings.TrimSpace(txt), true
		}
		if cmdStr, _ := item["command"].(string); formatSingleLineText(cmdStr) != "" {
			return "[cmd] " + formatSingleLineText(cmdStr), true
		}
	}
	return "", false
}

func harnessQuestionText(raw string) string {
	var latest string
	for line := range strings.SplitSeq(raw, "\n") {
		if !frameRequestsUserInput([]byte(line)) {
			continue
		}
		var obj map[string]any
		if json.Unmarshal([]byte(line), &obj) != nil {
			continue
		}
		var lines []string
		var walk func(any, int)
		walk = func(node any, depth int) {
			if depth > 10 {
				return
			}
			switch n := node.(type) {
			case []any:
				for _, v := range n {
					walk(v, depth+1)
				}
			case map[string]any:
				if q, ok := n["question"].(string); ok && q != "" {
					lines = append(lines, q)
					if opts, ok := n["options"].([]any); ok {
						for _, v := range opts {
							label, _ := v.(string)
							if m, ok := v.(map[string]any); ok {
								label, _ = m["label"].(string)
							}
							if label != "" {
								lines = append(lines, "- "+label)
							}
						}
					}
				}
				for _, key := range []string{"data", "message", "content", "part", "state", "item", "toolCall", "tool_call", "input", "arguments", "questions"} {
					if v, ok := n[key]; ok {
						walk(v, depth+1)
					}
				}
			case string:
				if strings.HasPrefix(n, "{") {
					var m map[string]any
					if json.Unmarshal([]byte(n), &m) == nil {
						walk(m, depth+1)
					}
				}
			}
		}
		walk(obj, 0)
		if len(lines) > 0 {
			latest = strings.Join(lines, "\n")
		}
	}
	return latest
}

// stagedSessionInstructionsDigest returns the SHA-256 hex digest of the isolated session-home
// global instructions file for harnesses that natively load system instructions from HOME.
// Including this digest in the resident worker signature ensures edits to seat.Instructions
// recycle the resident worker cleanly so updated system instructions apply on the next turn.
