package delegate

import (
	"bufio"
	"encoding/json"
	"slices"
	"strings"
)

func NormalizeHarnessOutput(harness, raw string, stripCodeFence bool) (string, int) {
	return strategyFor(harness).normalize(raw, stripCodeFence)
}

// NormalizeClaudeOutput extracts clean assistant text (or `structured_output` JSON when `--json-schema` is active)
// and token usage from `claude -p` plain text, `--output-format json`, and `--output-format stream-json`.
func NormalizeClaudeOutput(raw string, stripCodeFence bool) (string, int) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", 0
	}
	var assistantParts []string
	var finalResult string
	var structuredJSON string
	var totalTokens int
	sawClaudeEnvelope := false

	sc := bufio.NewScanner(strings.NewReader(trimmed))
	sc.Buffer(make([]byte, 64*1024), 8*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || !strings.HasPrefix(line, "{") {
			continue
		}
		var ev struct {
			Type             string          `json:"type"`
			Subtype          string          `json:"subtype"`
			SessionID        string          `json:"session_id"`
			Result           string          `json:"result"`
			StructuredOutput json.RawMessage `json:"structured_output"`
			Message          struct {
				Content []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
			} `json:"message"`
			Usage struct {
				InputTokens              int `json:"input_tokens"`
				CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
				CacheReadInputTokens     int `json:"cache_read_input_tokens"`
				OutputTokens             int `json:"output_tokens"`
			} `json:"usage"`
		}
		if json.Unmarshal([]byte(line), &ev) != nil {
			continue
		}
		if ev.Type != "system" && ev.Type != "assistant" && ev.Type != "user" && ev.Type != "result" {
			continue
		}
		sawClaudeEnvelope = true
		switch ev.Type {
		case "assistant":
			for _, c := range ev.Message.Content {
				if (c.Type == "" || c.Type == "text") && strings.TrimSpace(c.Text) != "" {
					assistantParts = append(assistantParts, strings.TrimSpace(c.Text))
				}
			}
		case "result":
			totalTokens = ev.Usage.InputTokens + ev.Usage.CacheCreationInputTokens + ev.Usage.CacheReadInputTokens + ev.Usage.OutputTokens
			if len(ev.StructuredOutput) > 0 && string(ev.StructuredOutput) != "null" {
				structuredJSON = strings.TrimSpace(string(ev.StructuredOutput))
			}
			if strings.TrimSpace(ev.Result) != "" {
				finalResult = strings.TrimSpace(ev.Result)
			}
		}
	}
	var text string
	switch {
	case structuredJSON != "":
		text = structuredJSON
	case finalResult != "":
		text = finalResult
	case len(assistantParts) > 0:
		text = strings.Join(assistantParts, "\n")
	case !sawClaudeEnvelope:
		text = trimmed
	}
	if stripCodeFence {
		text = unwrapMarkdownFence(text)
	}
	return text, totalTokens
}

// NormalizeCodexOutput extracts `agent_message` text and `turn.completed` token usage from `codex exec --json`.
func NormalizeCodexOutput(raw string, stripCodeFence bool) (string, int) {
	var messages []string
	var totalTokens int
	sawCodexEvent := false
	lastToolIdx := 0

	sc := bufio.NewScanner(strings.NewReader(raw))
	sc.Buffer(make([]byte, 64*1024), 8*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || !strings.HasPrefix(line, "{") {
			continue
		}
		var ev struct {
			Type string `json:"type"`
			Item struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"item"`
			Usage struct {
				InputTokens  int `json:"input_tokens"`
				OutputTokens int `json:"output_tokens"`
			} `json:"usage"`
		}
		if json.Unmarshal([]byte(line), &ev) != nil {
			continue
		}
		if ev.Type == "thread.started" || ev.Type == "turn.started" || ev.Type == "item.completed" || ev.Type == "turn.completed" {
			sawCodexEvent = true
		}
		if ev.Type == "item.completed" {
			if ev.Item.Type == "agent_message" && strings.TrimSpace(ev.Item.Text) != "" {
				messages = append(messages, strings.TrimSpace(ev.Item.Text))
			} else if ev.Item.Type != "" && ev.Item.Type != "agent_message" && ev.Item.Type != "reasoning" {
				lastToolIdx = len(messages)
			}
		}
		if ev.Type == "turn.completed" {
			totalTokens += ev.Usage.InputTokens + ev.Usage.OutputTokens
		}
	}
	var text string
	if len(messages) > 0 {
		selected := messages
		if lastToolIdx > 0 && lastToolIdx < len(messages) {
			selected = messages[lastToolIdx:]
		}
		text = strings.Join(selected, "\n")
	} else if !sawCodexEvent {
		text = strings.TrimSpace(raw)
	}
	if stripCodeFence {
		text = unwrapMarkdownFence(text)
	}
	return text, totalTokens
}

// NormalizeAgyOutput unwraps `agy --output-format json` (`{"status":"SUCCESS","response":...,"usage":...}`).
func NormalizeAgyOutput(raw string, stripCodeFence bool) (string, int) {
	trimmed := strings.TrimSpace(raw)
	if strings.HasPrefix(trimmed, "{") {
		var env struct {
			ConversationID string `json:"conversation_id"`
			Status         string `json:"status"`
			Response       string `json:"response"`
			Usage          struct {
				InputTokens  int `json:"input_tokens"`
				OutputTokens int `json:"output_tokens"`
				TotalTokens  int `json:"total_tokens"`
			} `json:"usage"`
		}
		if json.Unmarshal([]byte(trimmed), &env) == nil && (env.ConversationID != "" || env.Status == "SUCCESS" || env.Response != "") {
			toks := env.Usage.TotalTokens
			if toks == 0 {
				toks = env.Usage.InputTokens + env.Usage.OutputTokens
			}
			text := strings.TrimSpace(env.Response)
			if stripCodeFence {
				text = unwrapMarkdownFence(text)
			}
			return text, toks
		}
	}
	if stripCodeFence {
		trimmed = unwrapMarkdownFence(trimmed)
	}
	return trimmed, 0
}

// NormalizeMagiOutput extracts assistant `part.appended` text and `turn.finished` token usage from `magi -output json`.
func NormalizeMagiOutput(raw string, stripCodeFence bool) (string, int) {
	var parts []string
	var totalTokens int
	sawMagiEvent := false
	lastToolIdx := 0

	sc := bufio.NewScanner(strings.NewReader(raw))
	sc.Buffer(make([]byte, 64*1024), 8*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || !strings.HasPrefix(line, "{") {
			continue
		}
		var ev struct {
			SessionID string          `json:"sessionId"`
			Type      string          `json:"type"`
			Data      json.RawMessage `json:"data"`
		}
		if json.Unmarshal([]byte(line), &ev) != nil || ev.SessionID == "" {
			continue
		}
		sawMagiEvent = true
		switch ev.Type {
		case "part.appended":
			var pd struct {
				Role string `json:"role"`
				Part struct {
					Kind string `json:"kind"`
					Text string `json:"text"`
				} `json:"part"`
			}
			if json.Unmarshal(ev.Data, &pd) == nil && pd.Role == "assistant" {
				if pd.Part.Kind == "text" && strings.TrimSpace(pd.Part.Text) != "" {
					parts = append(parts, strings.TrimSpace(pd.Part.Text))
				} else if strings.Contains(strings.ToLower(pd.Part.Kind), "tool") {
					lastToolIdx = len(parts)
				}
			}
		case "turn.finished":
			var td struct {
				Usage struct {
					In  int `json:"in"`
					Out int `json:"out"`
				} `json:"usage"`
			}
			if json.Unmarshal(ev.Data, &td) == nil {
				totalTokens += td.Usage.In + td.Usage.Out
			}
		}
	}
	var text string
	if len(parts) > 0 {
		selected := parts
		if lastToolIdx > 0 && lastToolIdx < len(parts) {
			selected = parts[lastToolIdx:]
		}
		text = strings.Join(selected, "\n")
	} else if !sawMagiEvent {
		text = strings.TrimSpace(raw)
	}
	if stripCodeFence {
		text = unwrapMarkdownFence(text)
	}
	return text, totalTokens
}

// ExtractHarnessErrorMessage inspects structured JSON / JSONL stdout from CLI harnesses (`magi`, `agy`, `codex`)
// when a child process exits non-zero without writing a human-readable message to stderr.
func ExtractHarnessErrorMessage(harness, rawStdout string) string {
	return strategyFor(harness).errorMessage(rawStdout)
}

func (magiStrategy) errorMessage(rawStdout string) string {
	var lastErr string
	sc := bufio.NewScanner(strings.NewReader(rawStdout))
	sc.Buffer(make([]byte, 64*1024), 2*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var ev struct {
			Type string `json:"type"`
			Data struct {
				Message string `json:"message"`
				Error   string `json:"error"`
			} `json:"data"`
		}
		if json.Unmarshal([]byte(line), &ev) == nil && (ev.Type == "error" || ev.Type == "turn.failed") {
			if m := strings.TrimSpace(ev.Data.Message); m != "" {
				lastErr = m
			} else if e := strings.TrimSpace(ev.Data.Error); e != "" {
				lastErr = e
			}
		}
	}
	return lastErr
}

func (agyStrategy) errorMessage(rawStdout string) string {
	trimmed := strings.TrimSpace(rawStdout)
	if strings.HasPrefix(trimmed, "{") {
		var env struct {
			Status        string `json:"status"`
			Response      string `json:"response"`
			Error         string `json:"error"`
			DeniedActions []struct {
				Action      string `json:"action"`
				DisplayName string `json:"display_name"`
			} `json:"denied_actions"`
		}
		if json.Unmarshal([]byte(trimmed), &env) == nil {
			if env.Status != "SUCCESS" && strings.TrimSpace(env.Error) != "" {
				return strings.TrimSpace(env.Error)
			}
			if strings.TrimSpace(env.Response) == "" && len(env.DeniedActions) > 0 {
				act := strings.TrimSpace(env.DeniedActions[0].Action)
				if act == "" {
					act = strings.TrimSpace(env.DeniedActions[0].DisplayName)
				}
				return "headless permission denied for action " + act
			}
		}
	}
	return ""
}

func (claudeStrategy) errorMessage(rawStdout string) string {
	var lastErr string
	sc := bufio.NewScanner(strings.NewReader(rawStdout))
	sc.Buffer(make([]byte, 64*1024), 2*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "{") {
			var ev struct {
				Type    string `json:"type"`
				IsError bool   `json:"is_error"`
				Result  string `json:"result"`
				Error   string `json:"error"`
			}
			if json.Unmarshal([]byte(line), &ev) == nil && (ev.IsError || ev.Type == "error") {
				if r := strings.TrimSpace(ev.Result); r != "" {
					lastErr = r
				} else if e := strings.TrimSpace(ev.Error); e != "" {
					lastErr = e
				}
			}
			continue
		}
		if lastErr == "" {
			lastErr = line
		}
	}
	return lastErr
}

func (codexStrategy) errorMessage(rawStdout string) string {
	var lastErr string
	sc := bufio.NewScanner(strings.NewReader(rawStdout))
	sc.Buffer(make([]byte, 64*1024), 2*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var ev struct {
			Type    string `json:"type"`
			Message string `json:"message"`
			Error   struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal([]byte(line), &ev) == nil && (ev.Type == "error" || ev.Type == "turn.failed") {
			if m := strings.TrimSpace(ev.Message); m != "" {
				lastErr = m
			} else if m2 := strings.TrimSpace(ev.Error.Message); m2 != "" {
				lastErr = m2
			}
		}
	}
	return lastErr
}

// ExtractNativeSessionID extracts the underlying CLI harness's native conversation/session identifier
// from structured JSON / JSONL stdout so subsequent turns in the same NERV `(zone, seat, session)` can
// pass `--conversation` (`agy`) or `-session` (`magi`) against the isolated session home directory.
func ExtractNativeSessionID(harness, rawStdout string) string {
	return strategyFor(harness).sessionID(rawStdout)
}

func (agyStrategy) sessionID(rawStdout string) string {
	sc := bufio.NewScanner(strings.NewReader(rawStdout))
	sc.Buffer(make([]byte, 64*1024), 2*1024*1024)
	var found string
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var env struct {
			ConversationID string `json:"conversation_id"`
		}
		if json.Unmarshal([]byte(line), &env) == nil && strings.TrimSpace(env.ConversationID) != "" {
			found = strings.TrimSpace(env.ConversationID)
		}
	}
	return found
}

func (magiStrategy) sessionID(rawStdout string) string {
	sc := bufio.NewScanner(strings.NewReader(rawStdout))
	sc.Buffer(make([]byte, 64*1024), 2*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "{") {
			var ev struct {
				SessionID string `json:"sessionId"`
			}
			if json.Unmarshal([]byte(line), &ev) == nil && strings.TrimSpace(ev.SessionID) != "" {
				return strings.TrimSpace(ev.SessionID)
			}
		} else if strings.HasPrefix(line, "[magi] session:") {
			if cand := strings.TrimSpace(strings.TrimPrefix(line, "[magi] session:")); cand != "" {
				return cand
			}
		}
	}
	return ""
}

func (claudeStrategy) sessionID(rawStdout string) string {
	sc := bufio.NewScanner(strings.NewReader(rawStdout))
	sc.Buffer(make([]byte, 64*1024), 2*1024*1024)
	var found string
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var ev struct {
			SessionID string `json:"session_id"`
		}
		if json.Unmarshal([]byte(line), &ev) == nil && strings.TrimSpace(ev.SessionID) != "" {
			found = strings.TrimSpace(ev.SessionID)
		}
	}
	return found
}

func (codexStrategy) sessionID(rawStdout string) string {
	sc := bufio.NewScanner(strings.NewReader(rawStdout))
	sc.Buffer(make([]byte, 64*1024), 2*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var ev struct {
			Type      string `json:"type"`
			ThreadID  string `json:"thread_id"`
			SessionID string `json:"session_id"`
		}
		if json.Unmarshal([]byte(line), &ev) == nil {
			if ev.Type == "thread.started" && strings.TrimSpace(ev.ThreadID) != "" {
				return strings.TrimSpace(ev.ThreadID)
			}
			if strings.TrimSpace(ev.SessionID) != "" {
				return strings.TrimSpace(ev.SessionID)
			}
		}
	}
	return ""
}

func (openCodeStrategy) sessionID(rawStdout string) string {
	sc := bufio.NewScanner(strings.NewReader(rawStdout))
	sc.Buffer(make([]byte, 64*1024), 2*1024*1024)
	var found string
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var ev struct {
			SessionID string `json:"sessionID"`
		}
		if json.Unmarshal([]byte(line), &ev) == nil && strings.TrimSpace(ev.SessionID) != "" {
			found = strings.TrimSpace(ev.SessionID)
		}
	}
	return found
}

// InjectNativeResumeArg validates the session ID before applying CLI-specific syntax.
func InjectNativeResumeArg(harness string, argv []string, nativeSessionID string) ([]string, bool) {
	id := strings.TrimSpace(nativeSessionID)
	if id == "" || strings.HasPrefix(id, "-") || strings.ContainsAny(id, " \t\r\n()\"';|&$`") || ValidateModelName(id) != nil {
		return argv, false
	}
	return strategyFor(harness).resumeArgs(argv, id)
}

func (agyStrategy) resumeArgs(argv []string, id string) ([]string, bool) {
	if slices.Contains(argv, "--conversation") || slices.Contains(argv, "--resume") || slices.Contains(argv, "-r") {
		return argv, false
	}
	out := make([]string, 0, len(argv)+2)
	if len(argv) > 0 && argv[0] == "chat" {
		out = append(out, "chat", "--conversation", id)
		out = append(out, argv[1:]...)
	} else {
		out = append(out, "--conversation", id)
		out = append(out, argv...)
	}
	return out, true
}

func (magiStrategy) resumeArgs(argv []string, id string) ([]string, bool) {
	if slices.Contains(argv, "-session") {
		return argv, false
	}
	out := make([]string, 0, len(argv)+2)
	out = append(out, "-session", id)
	out = append(out, argv...)
	return out, true
}

func (claudeStrategy) resumeArgs(argv []string, id string) ([]string, bool) {
	if slices.Contains(argv, "--resume") || slices.Contains(argv, "-r") || slices.Contains(argv, "--continue") {
		return argv, false
	}
	out := make([]string, 0, len(argv)+2)
	out = append(out, "--resume", id)
	out = append(out, argv...)
	return out, true
}

func (codexStrategy) resumeArgs(argv []string, id string) ([]string, bool) {
	if len(argv) == 0 || argv[0] != "exec" || slices.Contains(argv, "resume") {
		return argv, false
	}
	out := make([]string, 0, len(argv)+3)
	for _, a := range argv {
		if a == "--ephemeral" || a == "-" {
			continue
		}
		out = append(out, a)
	}
	out = append(out, "resume", id, "-")
	return out, true
}

func (openCodeStrategy) resumeArgs(argv []string, id string) ([]string, bool) {
	if slices.Contains(argv, "--session") || slices.Contains(argv, "-s") || slices.Contains(argv, "--continue") {
		return argv, false
	}
	out := make([]string, 0, len(argv)+2)
	inserted := false
	for i, a := range argv {
		if a == "--archived" {
			continue
		}
		out = append(out, a)
		if i == 0 && a == "run" {
			out = append(out, "--session", id)
			inserted = true
		}
	}
	if !inserted {
		out = append([]string{"--session", id}, out...)
	}
	return out, true
}

func unwrapMarkdownFence(text string) string {
	if strings.HasPrefix(text, "```") {
		if nl := strings.IndexByte(text, '\n'); nl >= 0 {
			inner := strings.TrimSpace(text[nl+1:])
			if strings.HasSuffix(inner, "```") {
				return strings.TrimSpace(strings.TrimSuffix(inner, "```"))
			}
		}
	}
	return text
}
