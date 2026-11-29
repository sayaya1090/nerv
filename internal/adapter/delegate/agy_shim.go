package delegate

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/sayaya1090/nerv/internal/core/zone"
)

const (
	maxAntigravityShimBodyBytes = 8 * 1024 * 1024
	maxAntigravityArgPromptLen  = 96 * 1024
)

func isAntigravityOAuthEndpoint(ep zone.EndpointProfile) bool {
	if ep.Zone != zone.Secure || strings.TrimSpace(ep.AuthEnv) != "" {
		return false
	}
	if !strings.EqualFold(strings.TrimSpace(ep.AuthMode), zone.AuthModeGeminiOAuth) {
		return false
	}
	u, err := url.Parse(strings.TrimSpace(ep.BaseURL))
	if err != nil {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(u.Hostname()), "daily-cloudcode-pa.googleapis.com")
}

func isOpenAIShimEndpointPath(relPath string) bool {
	switch strings.TrimRight(strings.TrimSpace(relPath), "/") {
	case "/models", "/v1/models", "/chat/completions", "/v1/chat/completions":
		return true
	default:
		return false
	}
}

type openAIChatRequest struct {
	Model           string                `json:"model"`
	ReasoningEffort string                `json:"reasoning_effort,omitempty"`
	Stream          bool                  `json:"stream,omitempty"`
	Messages        []openAIChatMessage   `json:"messages"`
	Tools           []openAIToolSpec      `json:"tools,omitempty"`
	ResponseFormat  *openAIResponseFormat `json:"response_format,omitempty"`
}

type openAIChatMessage struct {
	Role       string           `json:"role"`
	Content    json.RawMessage  `json:"content,omitempty"`
	ToolCallID string           `json:"tool_call_id,omitempty"`
	ToolCalls  []openAIToolCall `json:"tool_calls,omitempty"`
}

type openAIToolSpec struct {
	Type     string             `json:"type"`
	Function openAIToolFunction `json:"function"`
}

type openAIToolFunction struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
}

type openAIToolCall struct {
	Index    *int               `json:"index,omitempty"`
	ID       string             `json:"id"`
	Type     string             `json:"type"`
	Function openAIToolCallBody `json:"function"`
}

type openAIToolCallBody struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type openAIResponseFormat struct {
	Type       string          `json:"type"`
	JSONSchema json.RawMessage `json:"json_schema,omitempty"`
}

type parsedToolCall struct {
	Name string
	Args string
}

func serveAntigravityOpenAIShim(w http.ResponseWriter, r *http.Request, relPath string, ep zone.EndpointProfile, agyBinOverride string) {
	cleanPath := strings.TrimRight(strings.TrimSpace(relPath), "/")
	switch cleanPath {
	case "/models", "/v1/models":
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		models := collectAntigravityShimModels(ep)
		type modelItem struct {
			ID      string `json:"id"`
			Object  string `json:"object"`
			OwnedBy string `json:"owned_by"`
		}
		items := make([]modelItem, 0, len(models))
		for _, id := range models {
			items = append(items, modelItem{ID: id, Object: "model", OwnedBy: "antigravity"})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"object": "list",
			"data":   items,
		})
		return

	case "/chat/completions", "/v1/chat/completions":
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		defer r.Body.Close()
		rawBody, err := io.ReadAll(io.LimitReader(r.Body, maxAntigravityShimBodyBytes+1))
		if err != nil || len(rawBody) > maxAntigravityShimBodyBytes {
			http.Error(w, "invalid or oversized chat completion request body", http.StatusBadRequest)
			return
		}
		var req openAIChatRequest
		if err := json.Unmarshal(rawBody, &req); err != nil {
			http.Error(w, fmt.Sprintf("invalid JSON request: %v", err), http.StatusBadRequest)
			return
		}
		resolvedModel, err := resolveAntigravityShimModel(ep, req.Model, req.ReasoningEffort)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		prompt := renderAntigravityShimPrompt(req)
		replyText, promptToks, completionToks, err := runNeutralHostAgyCompletion(r, resolvedModel, prompt, agyBinOverride)
		if err != nil {
			writeOpenAIShimError(w, http.StatusBadGateway, err.Error())
			return
		}
		calls, prose := splitAntigravityToolCalls(replyText)
		if req.Stream {
			writeAntigravityShimSSE(w, resolvedModel, prose, calls, promptToks, completionToks)
		} else {
			writeAntigravityShimJSON(w, resolvedModel, prose, calls, promptToks, completionToks)
		}
		return
	default:
		http.NotFound(w, r)
	}
}

func collectAntigravityShimModels(ep zone.EndpointProfile) []string {
	var out []string
	add := func(id string) {
		id = strings.TrimSpace(id)
		if id != "" && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	for _, dm := range ep.DeclaredModels() {
		add(dm.Name)
		if base, ok := stripEffortSuffix(dm.Name); ok {
			add(base)
		}
	}
	if len(out) == 0 {
		fb := strings.TrimSpace(ep.FallbackModel)
		if fb == "" {
			fb = "gemini-4-carbon-medium"
		}
		add(fb)
		if base, ok := stripEffortSuffix(fb); ok {
			add(base)
		}
	}
	return out
}

func stripEffortSuffix(model string) (string, bool) {
	for _, suf := range []string{"-xhigh", "-high", "-medium", "-low"} {
		if strings.HasSuffix(strings.ToLower(model), suf) && len(model) > len(suf) {
			return model[:len(model)-len(suf)], true
		}
	}
	return model, false
}

func endpointDeclaresModel(ep zone.EndpointProfile, target string) bool {
	for _, dm := range ep.DeclaredModels() {
		if strings.EqualFold(strings.TrimSpace(dm.Name), strings.TrimSpace(target)) {
			return true
		}
	}
	return false
}

func resolveAntigravityShimModel(ep zone.EndpointProfile, rawModel, rawEffort string) (string, error) {
	m := strings.TrimSpace(rawModel)
	if m == "" {
		m = strings.TrimSpace(ep.FallbackModel)
	}
	if m == "" {
		m = "gemini-4-carbon-medium"
	}
	eff := strings.ToLower(strings.TrimSpace(rawEffort))
	if _, alreadyHas := stripEffortSuffix(m); !alreadyHas {
		switch eff {
		case "low", "medium", "high", "xhigh":
			withEff := m + "-" + eff
			lowerM := strings.ToLower(m)
			if endpointDeclaresModel(ep, withEff) ||
				strings.HasPrefix(lowerM, "gemini-4-") ||
				strings.HasPrefix(lowerM, "gemini-3.") ||
				strings.HasPrefix(lowerM, "claude-") ||
				strings.HasPrefix(lowerM, "gpt-oss-") {
				m = withEff
			}
		}
	}
	if err := ValidateModelName(m); err != nil {
		return "", fmt.Errorf("invalid model identifier %q: %w", m, err)
	}
	return m, nil
}

func extractMessageText(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}
	var s string
	if json.Unmarshal(trimmed, &s) == nil {
		return s
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(trimmed, &parts) == nil {
		var out []string
		for _, p := range parts {
			if p.Text != "" || p.Type == "text" || p.Type == "input_text" || p.Type == "output_text" {
				out = append(out, p.Text)
			}
		}
		return strings.Join(out, "\n")
	}
	return ""
}

func renderAntigravityShimPrompt(req openAIChatRequest) string {
	var out []string
	add := func(s string) { out = append(out, s) }

	add("You are being used as a LANGUAGE MODEL by another agent runtime. Do not use any tools of")
	add("your own, do not touch any files, do not run anything: read the conversation below and")
	add("reply with your next message as plain text.")
	add("Focus your response on the latest user request or tool results at the bottom of the conversation.")
	add("Do not repeat, re-answer, or re-execute actions for previous already-resolved requests.")
	add("")
	if len(req.Tools) > 0 {
		add("The runtime executes tools FOR you. To call one, reply with one line per call, each")
		add("reading exactly:")
		add(`TOOL_CALL {"name":"<tool name>","arguments":{...}}`)
		add("and NOTHING else on such a line. Any other text is your answer to the user. The tools:")
		for _, t := range req.Tools {
			fn := t.Function
			name := strings.TrimSpace(fn.Name)
			if name == "" {
				name = "?"
			}
			add("- " + name + ": " + strings.TrimSpace(fn.Description))
			if len(bytes.TrimSpace(fn.Parameters)) > 0 && !bytes.Equal(bytes.TrimSpace(fn.Parameters), []byte("null")) {
				var compact bytes.Buffer
				if json.Compact(&compact, fn.Parameters) == nil {
					add("  parameters: " + compact.String())
				}
			}
		}
		add("")
	}
	if req.ResponseFormat != nil {
		rfType := strings.ToLower(strings.TrimSpace(req.ResponseFormat.Type))
		if rfType == "json_schema" || rfType == "json_object" {
			add("IMPORTANT: Reply with ONLY a single valid JSON object matching the requested schema (no markdown fences, no commentary).")
			if len(bytes.TrimSpace(req.ResponseFormat.JSONSchema)) > 0 {
				var compact bytes.Buffer
				if json.Compact(&compact, req.ResponseFormat.JSONSchema) == nil {
					add("Requested JSON schema: " + compact.String())
				}
			}
			add("")
		}
	}
	add("The conversation so far:")
	add("")
	for _, m := range req.Messages {
		role := strings.TrimSpace(m.Role)
		if role == "" {
			role = "user"
		}
		text := extractMessageText(m.Content)
		if role == "tool" {
			if strings.TrimSpace(m.ToolCallID) != "" {
				add("[tool result for " + strings.TrimSpace(m.ToolCallID) + "]")
			} else {
				add("[tool result]")
			}
			add(text)
		} else {
			add("[" + role + "]")
			if text != "" {
				add(text)
			}
			for _, tc := range m.ToolCalls {
				args := strings.TrimSpace(tc.Function.Arguments)
				if args == "" {
					args = "{}"
				}
				nameJSON, _ := json.Marshal(tc.Function.Name)
				add(fmt.Sprintf(`TOOL_CALL {"name":%s,"arguments":%s}`, string(nameJSON), args))
			}
		}
		add("")
	}
	add("[system note: Respond ONLY to the latest user request or tool results at the bottom of the conversation above. All earlier tasks in the history are already completed; do NOT resume, re-execute, or repeat previous tasks.]")
	add("")
	add("[assistant]")
	full := strings.Join(out, "\n")
	if len(full) > maxAntigravityArgPromptLen {
		head := full[:32*1024]
		tail := full[len(full)-(maxAntigravityArgPromptLen-33*1024):]
		full = head + "\n...[middle conversation elided for CLI argv limit]...\n" + tail
	}
	return full
}

func runNeutralHostAgyCompletion(r *http.Request, model, prompt, agyBinOverride string) (string, int, int, error) {
	agyBin, err := resolveHostAgyBinary(agyBinOverride)
	if err != nil {
		return "", 0, 0, err
	}
	neutralDir, err := os.MkdirTemp("", "nerv-agy-llm-*")
	if err != nil {
		return "", 0, 0, err
	}
	defer os.RemoveAll(neutralDir)

	hostHome, _ := os.UserHomeDir()
	env := buildNeutralHostAgyEnv(hostHome, neutralDir, filepath.Dir(agyBin))
	args := []string{
		"--sandbox",
		"--disable-slash-commands",
		"--output-format", "json",
		"--model", model,
		"--print=" + prompt,
	}

	cmd := exec.Command(agyBin, args...)
	cmd.Dir = neutralDir
	cmd.Env = env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = 2 * time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return "", 0, 0, fmt.Errorf("start host agy backend: %w", err)
	}
	done := make(chan struct{})
	go func() {
		select {
		case <-r.Context().Done():
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			}
		case <-done:
		}
	}()
	waitErr := cmd.Wait()
	close(done)
	if waitErr != nil {
		errMsg := strings.TrimSpace(stderr.String())
		if errMsg != "" {
			return "", 0, 0, fmt.Errorf("host agy backend failed: %w (%s)", waitErr, errMsg)
		}
		return "", 0, 0, fmt.Errorf("host agy backend failed: %w", waitErr)
	}

	raw := strings.TrimSpace(stdout.String())
	var envDoc struct {
		Status   string `json:"status"`
		Response string `json:"response"`
		Error    string `json:"error"`
		Usage    struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
		} `json:"usage"`
	}
	if json.Unmarshal([]byte(raw), &envDoc) == nil && (envDoc.Status != "" || envDoc.Response != "") {
		if envDoc.Status != "" && envDoc.Status != "SUCCESS" && strings.TrimSpace(envDoc.Response) == "" {
			return "", 0, 0, fmt.Errorf("agy status %s: %s", envDoc.Status, envDoc.Error)
		}
		return envDoc.Response, envDoc.Usage.InputTokens, envDoc.Usage.OutputTokens, nil
	}
	text, total := NormalizeAgyOutput(raw, false)
	return text, total, 0, nil
}

func resolveHostAgyBinary(override string) (string, error) {
	if strings.TrimSpace(override) != "" {
		return exec.LookPath(strings.TrimSpace(override))
	}
	if p, err := exec.LookPath("agy"); err == nil {
		return p, nil
	}
	if hostHome, err := os.UserHomeDir(); err == nil && strings.TrimSpace(hostHome) != "" {
		cand := filepath.Join(hostHome, ".local", "bin", "agy")
		if info, stErr := os.Stat(cand); stErr == nil && !info.IsDir() {
			return cand, nil
		}
	}
	return "", fmt.Errorf("agy binary not found on coordinator host")
}

func buildNeutralHostAgyEnv(hostHome, neutralTmp, agyDir string) []string {
	var env []string
	pathVal := os.Getenv("PATH")
	if agyDir != "" && !strings.Contains(pathVal, agyDir) {
		if pathVal == "" {
			pathVal = agyDir
		} else {
			pathVal = agyDir + string(os.PathListSeparator) + pathVal
		}
	}
	if pathVal != "" {
		env = append(env, "PATH="+pathVal)
	}
	if strings.TrimSpace(hostHome) != "" {
		env = append(env, "HOME="+hostHome)
	}
	if strings.TrimSpace(neutralTmp) != "" {
		env = append(env, "TMPDIR="+neutralTmp)
	}
	for _, k := range []string{"USER", "LOGNAME", "LANG", "LC_ALL", "TERM"} {
		if v := os.Getenv(k); v != "" {
			env = append(env, k+"="+v)
		}
	}
	return env
}

func scanBalancedJSONObject(s string, openIdx int) (string, int, bool) {
	depth := 0
	inStr := false
	esc := false
	for k := openIdx; k < len(s); k++ {
		c := s[k]
		if inStr {
			if esc {
				esc = false
			} else if c == '\\' {
				esc = true
			} else if c == '"' {
				inStr = false
			}
			continue
		}
		switch c {
		case '"':
			inStr = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return s[openIdx : k+1], k + 1, true
			}
		}
	}
	if !inStr && depth > 0 {
		return s[openIdx:] + strings.Repeat("}", depth), len(s), true
	}
	return "", openIdx, false
}

func splitAntigravityToolCalls(text string) ([]parsedToolCall, string) {
	const marker = "TOOL_CALL"
	var calls []parsedToolCall
	var prose strings.Builder
	i := 0
	for i < len(text) {
		rel := strings.Index(text[i:], marker)
		if rel < 0 {
			break
		}
		s := i + rel
		e := s + len(marker)
		openRel := strings.IndexByte(text[e:], '{')
		if openRel < 0 || strings.TrimSpace(text[e:e+openRel]) != "" {
			prose.WriteString(text[i:e])
			i = e
			continue
		}
		openIdx := e + openRel
		obj, after, ok := scanBalancedJSONObject(text, openIdx)
		if ok {
			var parsed struct {
				Name      string          `json:"name"`
				Arguments json.RawMessage `json:"arguments"`
			}
			if json.Unmarshal([]byte(obj), &parsed) == nil && strings.TrimSpace(parsed.Name) != "" {
				prose.WriteString(text[i:s])
				argsStr := "{}"
				if len(bytes.TrimSpace(parsed.Arguments)) > 0 && !bytes.Equal(bytes.TrimSpace(parsed.Arguments), []byte("null")) {
					var compact bytes.Buffer
					if json.Compact(&compact, parsed.Arguments) == nil {
						argsStr = compact.String()
					}
				}
				calls = append(calls, parsedToolCall{
					Name: strings.TrimSpace(parsed.Name),
					Args: argsStr,
				})
				i = after
				continue
			}
		}
		prose.WriteString(text[i:e])
		i = e
	}
	prose.WriteString(text[i:])
	return calls, strings.TrimSpace(prose.String())
}

func newToolCallID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "call_agy_" + hex.EncodeToString(b[:])
}

func writeAntigravityShimSSE(w http.ResponseWriter, model, prose string, calls []parsedToolCall, promptToks, completionToks int) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	flusher, _ := w.(http.Flusher)

	writeChunk := func(payload any) {
		b, _ := json.Marshal(payload)
		_, _ = w.Write([]byte("data: "))
		_, _ = w.Write(b)
		_, _ = w.Write([]byte("\n\n"))
		if flusher != nil {
			flusher.Flush()
		}
	}

	sentRole := false
	if prose != "" {
		delta := map[string]any{"role": "assistant", "content": prose}
		sentRole = true
		writeChunk(map[string]any{
			"id":      "chatcmpl_agy",
			"object":  "chat.completion.chunk",
			"model":   model,
			"choices": []map[string]any{{"index": 0, "delta": delta, "finish_reason": nil}},
		})
	}
	for idx, c := range calls {
		tc := map[string]any{
			"index": idx,
			"id":    newToolCallID(),
			"type":  "function",
			"function": map[string]any{
				"name":      c.Name,
				"arguments": c.Args,
			},
		}
		delta := map[string]any{"tool_calls": []map[string]any{tc}}
		if !sentRole {
			delta["role"] = "assistant"
			sentRole = true
		}
		writeChunk(map[string]any{
			"id":      "chatcmpl_agy",
			"object":  "chat.completion.chunk",
			"model":   model,
			"choices": []map[string]any{{"index": 0, "delta": delta, "finish_reason": nil}},
		})
	}
	if !sentRole {
		writeChunk(map[string]any{
			"id":      "chatcmpl_agy",
			"object":  "chat.completion.chunk",
			"model":   model,
			"choices": []map[string]any{{"index": 0, "delta": map[string]any{"role": "assistant", "content": ""}, "finish_reason": nil}},
		})
	}
	finishReason := "stop"
	if len(calls) > 0 {
		finishReason = "tool_calls"
	}
	writeChunk(map[string]any{
		"id":      "chatcmpl_agy",
		"object":  "chat.completion.chunk",
		"model":   model,
		"choices": []map[string]any{{"index": 0, "delta": map[string]any{}, "finish_reason": finishReason}},
	})
	writeChunk(map[string]any{
		"id":      "chatcmpl_agy",
		"object":  "chat.completion.chunk",
		"model":   model,
		"choices": []any{},
		"usage": map[string]int{
			"prompt_tokens":     promptToks,
			"completion_tokens": completionToks,
			"total_tokens":      promptToks + completionToks,
		},
	})
	_, _ = w.Write([]byte("data: [DONE]\n\n"))
	if flusher != nil {
		flusher.Flush()
	}
}

func writeAntigravityShimJSON(w http.ResponseWriter, model, prose string, calls []parsedToolCall, promptToks, completionToks int) {
	msg := map[string]any{
		"role":    "assistant",
		"content": prose,
	}
	finishReason := "stop"
	if len(calls) > 0 {
		finishReason = "tool_calls"
		tcList := make([]map[string]any, 0, len(calls))
		for _, c := range calls {
			tcList = append(tcList, map[string]any{
				"id":   newToolCallID(),
				"type": "function",
				"function": map[string]any{
					"name":      c.Name,
					"arguments": c.Args,
				},
			})
		}
		msg["tool_calls"] = tcList
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"id":      "chatcmpl_agy",
		"object":  "chat.completion",
		"model":   model,
		"choices": []map[string]any{{"index": 0, "message": msg, "finish_reason": finishReason}},
		"usage": map[string]int{
			"prompt_tokens":     promptToks,
			"completion_tokens": completionToks,
			"total_tokens":      promptToks + completionToks,
		},
	})
}

func writeOpenAIShimError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]any{
			"message": message,
			"type":    "upstream_error",
		},
	})
}
