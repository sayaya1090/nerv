package delegate

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/soak"
)

type agyModelResult struct {
	Response        string
	Reasoning       string
	ConversationID  string
	InputTokens     int
	OutputTokens    int
	CacheReadTokens int
}

func runSandboxedAgyModelCompletion(
	r *http.Request,
	ep zone.EndpointProfile,
	model, prompt string,
	policy ProxySandboxPolicy,
) (agyModelResult, error) {
	return runSandboxedAgyModelCompletionWithSession(r.Context(), ep, model, prompt, policy, "", "", "")
}

func runSandboxedAgyModelCompletionWithSession(
	ctx context.Context,
	ep zone.EndpointProfile,
	model, prompt string,
	policy ProxySandboxPolicy,
	fixedHome, fixedWorkdir, resumeConvID string,
) (agyModelResult, error) {
	agyBin, err := resolveHostAgyBinary(policy.AgyBinOverride)
	if err != nil {
		return agyModelResult{}, err
	}
	rtRoot, err := NervRuntimeTempRoot()
	if err != nil {
		return agyModelResult{}, err
	}
	modelHome := fixedHome
	if modelHome == "" {
		modelHome, err = os.MkdirTemp(rtRoot, "agy-mhome-*")
		if err != nil {
			return agyModelResult{}, err
		}
		defer os.RemoveAll(modelHome)
	}

	modelTmp, err := os.MkdirTemp(rtRoot, "agy-mtmp-*")
	if err != nil {
		return agyModelResult{}, err
	}
	defer os.RemoveAll(modelTmp)

	modelWorkdir := fixedWorkdir
	if modelWorkdir == "" {
		modelWorkdir, err = os.MkdirTemp(rtRoot, "agy-mwork-*")
		if err != nil {
			return agyModelResult{}, err
		}
		defer os.RemoveAll(modelWorkdir)
	}

	// Step 1 (Host OAuth separation): Coordinator extracts short-lived access_token and strips refresh_token
	// before staging into `modelHome` — the model process NEVER receives host `HOME` or `refresh_token`.
	accessTok, settingsPath, err := StageEphemeralAntigravityOAuth(ctx, modelHome, ep, true, policy.OAuthFetcher)
	if err != nil {
		return agyModelResult{}, fmt.Errorf("stage ephemeral antigravity OAuth token: %w", err)
	}

	// Step 2 (Network confinement): dedicated CONNECT-only egress proxy restricted to `daily-cloudcode-pa.googleapis.com:443`
	// (plus `ep.AllowedDomains` and OAuth userinfo/AICode endpoints on `:443`).
	connectEP := ep
	connectEP.AllowedDomains = antigravityImplicitConnectDomains(ep)
	connectEP.AuthMode = zone.AuthModeNone
	connectProxy, err := startEndpointEgressProxy(connectEP, nil, ProxySandboxPolicy{EnforceOSSandbox: false})
	if err != nil {
		return agyModelResult{}, fmt.Errorf("start model egress proxy: %w", err)
	}
	defer connectProxy.Close()

	effectiveZone := policy.Zone
	if effectiveZone == "" {
		effectiveZone = zone.Secure
	}
	rawEnv := BuildSanitizedEnv(os.Environ(), modelHome, modelTmp, effectiveZone, connectEP, connectProxy.LocalTCPURL, connectProxy.ProxyToken, nil)
	childEnv := stripAgyGatewayEnvVars(rawEnv)

	args := []string{
		"--disable-slash-commands",
		"--output-format", "stream-json",
		"--model", model,
	}
	if strings.TrimSpace(resumeConvID) != "" {
		args = append(args, "--resume", strings.TrimSpace(resumeConvID))
	}
	if strings.TrimSpace(settingsPath) != "" {
		args = append(args, "--settings", settingsPath)
	}
	if !policy.EnforceOSSandbox || runtime.GOOS != "darwin" {
		args = append(args, "--sandbox")
	}
	args = append(args, "--print="+prompt)

	denied := EffectiveDeniedReadPaths(
		modelWorkdir,
		effectiveZone,
		policy.StateRoot,
		policy.RepoRoot,
		policy.ExtraRepoRoots,
		policy.DeniedReadPaths,
	)
	if strings.TrimSpace(policy.RepoRoot) != "" {
		denied = append(denied, policy.RepoRoot)
	}
	denied = append(denied, policy.ExtraRepoRoots...)

	var allowedReadFiles []string
	if strings.TrimSpace(policy.AgyBinOverride) != "" {
		allowedReadFiles = append(allowedReadFiles, agyBin)
	}

	execBin := agyBin
	execArgs := args
	if policy.EnforceOSSandbox {
		sbSpec := SandboxSpec{
			Workdir:          modelWorkdir,
			SandboxHome:      modelHome,
			SandboxTmp:       modelTmp,
			AllowedReadFiles: allowedReadFiles,
			ReadOnlyWorkdir:  true,
			Zone:             effectiveZone,
			AllowedLocalURL:  connectProxy.LocalTCPURL,
			ProxyUnixSocket:  connectProxy.UnixSocket,
			DeniedReadPaths:  denied,
		}
		execBin, execArgs, err = WrapWithOSSandbox(agyBin, args, sbSpec)
		if err != nil {
			return agyModelResult{}, err
		}
	}

	cmd := exec.Command(execBin, execArgs...)
	cmd.Dir = modelWorkdir
	cmd.Env = childEnv
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = 2 * time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return agyModelResult{}, fmt.Errorf("start sandboxed agy model process: %w", err)
	}
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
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

	redact := []string{connectProxy.ProxyToken}
	if strings.TrimSpace(accessTok) != "" {
		redact = append(redact, accessTok)
	}
	if waitErr != nil {
		errMsg := zone.RedactSecrets(strings.TrimSpace(stderr.String()), redact...)
		if errMsg != "" {
			return agyModelResult{}, fmt.Errorf("sandboxed agy model process failed: %w (%s)", waitErr, errMsg)
		}
		return agyModelResult{}, fmt.Errorf("sandboxed agy model process failed: %w", waitErr)
	}

	raw := zone.RedactSecrets(strings.TrimSpace(stdout.String()), redact...)
	res, parseErr := parseAgyModelStdout(raw)
	if parseErr != nil {
		return agyModelResult{}, parseErr
	}
	res.Response = zone.RedactSecrets(res.Response, redact...)
	res.Reasoning = zone.RedactSecrets(res.Reasoning, redact...)
	return res, nil
}

func rawJSONStringField(m map[string]any, keys ...string) string {
	if m == nil {
		return ""
	}
	for _, k := range keys {
		if raw, ok := m[k]; ok {
			if s, ok := raw.(string); ok && s != "" {
				return s
			}
		}
	}
	return ""
}

func extractAgyThinkingValue(v any) string {
	switch tv := v.(type) {
	case string:
		return tv
	case []any:
		var parts []string
		for _, item := range tv {
			if s := strings.TrimSpace(extractAgyThinkingValue(item)); s != "" {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, "\n")
	case map[string]any:
		return rawJSONStringField(tv, "thinking", "thought", "reasoning", "reasoning_content", "text", "content")
	default:
		return ""
	}
}

func applyAgyUsageMap(res *agyModelResult, u map[string]any) {
	if res == nil || u == nil {
		return
	}
	if v := jsonIntField(u, "input_tokens", "prompt_tokens"); v > 0 {
		res.InputTokens = v
	}
	if v := jsonIntField(u, "output_tokens", "completion_tokens"); v > 0 {
		res.OutputTokens = v
	}
	if v := jsonIntField(u, "cache_read_tokens", "cache_read_input_tokens", "cached_tokens"); v > 0 {
		res.CacheReadTokens = v
	}
	if details, ok := u["prompt_tokens_details"].(map[string]any); ok {
		if v := jsonIntField(details, "cached_tokens", "cache_read_tokens"); v > 0 {
			res.CacheReadTokens = v
		}
	}
}

func appendReasoningChunk(dst *strings.Builder, chunk string, isDelta bool) {
	if chunk == "" {
		return
	}
	if !isDelta && dst.Len() > 0 {
		cur := dst.String()
		if !strings.HasSuffix(cur, "\n") && !strings.HasPrefix(chunk, "\n") {
			dst.WriteByte('\n')
		}
	}
	dst.WriteString(chunk)
}

// parseAgyModelStdout parses both `agy --output-format stream-json` NDJSON event streams
// and legacy single-object `--output-format json` responses, extracting assistant prose,
// thinking/reasoning content, conversation_id, and token usage (including cache_read_tokens).
func parseAgyModelStdout(raw string) (agyModelResult, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return agyModelResult{}, nil
	}

	var res agyModelResult
	var streamedText strings.Builder
	var streamedReasoning strings.Builder
	var parsedAnyJSON bool
	var finalStatus, finalErr string

	applyResultDoc := func(doc map[string]any) {
		if cid := jsonStringField(doc, "conversation_id", "session_id"); cid != "" {
			res.ConversationID = cid
		}
		if u, ok := doc["usage"].(map[string]any); ok {
			applyAgyUsageMap(&res, u)
		}
		if u, ok := doc["stats"].(map[string]any); ok {
			applyAgyUsageMap(&res, u)
		}
		if st := jsonStringField(doc, "status"); st != "" {
			finalStatus = st
		}
		if em := jsonStringField(doc, "error"); em != "" {
			finalErr = em
		}
		if resp, ok := doc["response"].(string); ok && resp != "" {
			res.Response = resp
		} else if respStr, ok := doc["result"].(string); ok && respStr != "" {
			res.Response = respStr
		}
		for _, k := range []string{"thinking", "thought", "reasoning", "reasoning_content", "thoughts"} {
			if rawVal, exists := doc[k]; exists {
				appendReasoningChunk(&streamedReasoning, extractAgyThinkingValue(rawVal), false)
			}
		}
	}

	processObj := func(doc map[string]any) {
		parsedAnyJSON = true
		if cid := jsonStringField(doc, "conversation_id", "session_id"); cid != "" {
			res.ConversationID = cid
		}
		if u, ok := doc["usage"].(map[string]any); ok {
			applyAgyUsageMap(&res, u)
		}
		if u, ok := doc["stats"].(map[string]any); ok {
			applyAgyUsageMap(&res, u)
		}

		ev := strings.ToLower(jsonStringField(doc, "event"))
		tp := strings.ToLower(jsonStringField(doc, "type"))

		if ev == "result" || tp == "result" {
			if inner, ok := doc["result"].(map[string]any); ok {
				applyResultDoc(inner)
			}
			applyResultDoc(doc)
			return
		}

		// Legacy single-object `--output-format json` envelope (no event/type discriminator).
		if ev == "" && tp == "" {
			if _, hasResp := doc["response"]; hasResp || jsonStringField(doc, "status") != "" {
				applyResultDoc(doc)
				return
			}
		}

		if ev == "thinking" || ev == "thought" || ev == "reasoning" || ev == "thinking_delta" || ev == "reasoning_delta" ||
			tp == "thinking" || tp == "thought" || tp == "reasoning" || tp == "thinking_delta" || tp == "reasoning_delta" {
			isDelta := strings.HasSuffix(ev, "_delta") || strings.HasSuffix(tp, "_delta")
			if d, ok := doc["delta"].(map[string]any); ok {
				chunk := rawJSONStringField(d, "thinking", "thought", "reasoning", "reasoning_content", "text", "content")
				appendReasoningChunk(&streamedReasoning, chunk, true)
				return
			}
			if dStr, ok := doc["delta"].(string); ok && dStr != "" {
				appendReasoningChunk(&streamedReasoning, dStr, true)
				return
			}
			for _, k := range []string{"thinking", "thought", "reasoning", "reasoning_content", "thoughts", "text", "content"} {
				if rawVal, exists := doc[k]; exists {
					if chunk := extractAgyThinkingValue(rawVal); chunk != "" {
						appendReasoningChunk(&streamedReasoning, chunk, isDelta)
						return
					}
				}
			}
			return
		}

		if delta, ok := doc["delta"].(map[string]any); ok {
			dt := strings.ToLower(jsonStringField(delta, "type"))
			if dt == "thinking_delta" || dt == "reasoning_delta" || dt == "thinking" || dt == "thought" || dt == "reasoning" {
				chunk := rawJSONStringField(delta, "thinking", "thought", "reasoning", "reasoning_content", "text", "content")
				appendReasoningChunk(&streamedReasoning, chunk, true)
				return
			}
			if chunk := rawJSONStringField(delta, "thinking", "thought", "reasoning", "reasoning_content"); chunk != "" {
				appendReasoningChunk(&streamedReasoning, chunk, true)
			}
			if txt := rawJSONStringField(delta, "text", "content"); txt != "" {
				streamedText.WriteString(txt)
			}
			return
		}

		if part, ok := doc["part"].(map[string]any); ok {
			pt := strings.ToLower(jsonStringField(part, "type", "kind"))
			if pt == "thinking" || pt == "thought" || pt == "reasoning" {
				chunk := rawJSONStringField(part, "thinking", "thought", "reasoning", "reasoning_content", "text", "content")
				appendReasoningChunk(&streamedReasoning, chunk, false)
				return
			}
			if pt == "text" || pt == "" {
				if txt := rawJSONStringField(part, "text"); txt != "" {
					streamedText.WriteString(txt)
				}
			}
			return
		}

		if msg, ok := doc["message"].(map[string]any); ok {
			role := strings.ToLower(jsonStringField(msg, "role"))
			if role == "user" || role == "system" {
				return
			}
			if u, ok := msg["usage"].(map[string]any); ok {
				applyAgyUsageMap(&res, u)
			}
			for _, k := range []string{"thinking", "thought", "reasoning", "reasoning_content", "thoughts"} {
				if rawVal, exists := msg[k]; exists {
					appendReasoningChunk(&streamedReasoning, extractAgyThinkingValue(rawVal), false)
				}
			}
			switch content := msg["content"].(type) {
			case []any:
				for _, item := range content {
					cm, ok := item.(map[string]any)
					if !ok {
						continue
					}
					ct := strings.ToLower(jsonStringField(cm, "type"))
					if ct == "thinking" || ct == "thought" || ct == "reasoning" {
						chunk := rawJSONStringField(cm, "thinking", "thought", "reasoning", "reasoning_content", "text", "content")
						appendReasoningChunk(&streamedReasoning, chunk, false)
					} else if ct == "text" || ct == "" {
						if txt := rawJSONStringField(cm, "text"); txt != "" {
							streamedText.WriteString(txt)
						}
					}
				}
			case string:
				if content != "" {
					streamedText.WriteString(content)
				}
			}
			return
		}

		if ev == "text" || tp == "text" || ev == "assistant" || tp == "assistant" || ev == "message" || tp == "message" {
			role := strings.ToLower(jsonStringField(doc, "role"))
			if role == "user" || role == "system" {
				return
			}
			if txt := rawJSONStringField(doc, "text", "content"); txt != "" {
				streamedText.WriteString(txt)
			}
		}
	}

	// First try single JSON object (handles multi-line pretty-printed single JSON as well as compact single JSON).
	var singleDoc map[string]any
	if json.Unmarshal([]byte(raw), &singleDoc) == nil && singleDoc != nil {
		processObj(singleDoc)
	} else {
		sc := bufio.NewScanner(strings.NewReader(raw))
		sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" || !strings.HasPrefix(line, "{") {
				continue
			}
			var doc map[string]any
			if json.Unmarshal([]byte(line), &doc) != nil || doc == nil {
				continue
			}
			processObj(doc)
		}
	}

	if !parsedAnyJSON {
		text, total := NormalizeHarnessOutput("agy", raw, false)
		return agyModelResult{Response: text, InputTokens: total}, nil
	}

	if res.Response == "" {
		res.Response = streamedText.String()
	}
	res.Reasoning = strings.TrimSpace(streamedReasoning.String())
	if finalStatus != "" && finalStatus != "SUCCESS" && strings.TrimSpace(res.Response) == "" {
		return agyModelResult{}, fmt.Errorf("agy status %s: %s", finalStatus, finalErr)
	}
	return res, nil
}

func stripAgyGatewayEnvVars(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		k, _, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		if strings.HasPrefix(strings.ToUpper(k), "AGY_LLM_GATEWAY_") {
			continue
		}
		out = append(out, kv)
	}
	return out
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

// scanStrictBalancedJSONObject parses a single balanced `{...}` JSON object starting at openIdx WITHOUT
// auto-completing truncated/unclosed braces.
func scanStrictBalancedJSONObject(s string, openIdx int) (string, int, bool) {
	if openIdx < 0 || openIdx >= len(s) || s[openIdx] != '{' {
		return "", openIdx, false
	}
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
	return "", openIdx, false
}

func parseMarkdownFencePrefix(rawLine string) (fenceChar byte, count int) {
	s := strings.TrimRight(rawLine, "\r")
	spaces := 0
	for spaces < len(s) && spaces < 3 && s[spaces] == ' ' {
		spaces++
	}
	if spaces >= len(s) {
		return 0, 0
	}
	ch := s[spaces]
	if ch != '`' && ch != '~' {
		return 0, 0
	}
	n := 0
	for spaces+n < len(s) && s[spaces+n] == ch {
		n++
	}
	if n < 3 {
		return 0, 0
	}
	return ch, n
}

func markMarkdownFencedLines(lines []string) []bool {
	fenced := make([]bool, len(lines))
	var inFence bool
	var fenceChar byte
	var fenceLen int
	for i, rawLine := range lines {
		ch, n := parseMarkdownFencePrefix(rawLine)
		if !inFence {
			if ch != 0 {
				rest := strings.TrimRight(rawLine, "\r")
				idx := strings.IndexByte(rest, ch)
				afterFence := rest[idx+n:]
				// Backtick info strings cannot contain backticks (single-line ```inline``` is a code span, not an open block).
				if ch == '`' && strings.ContainsRune(afterFence, '`') {
					fenced[i] = true
					continue
				}
				inFence = true
				fenceChar = ch
				fenceLen = n
				fenced[i] = true
			}
			continue
		}
		fenced[i] = true
		if ch == fenceChar && n >= fenceLen {
			rest := strings.TrimRight(rawLine, "\r")
			idx := strings.IndexByte(rest, ch)
			if strings.TrimSpace(rest[idx+n:]) == "" {
				inFence = false
				fenceChar = 0
				fenceLen = 0
			}
		}
	}
	return fenced
}

func parseSingleCandidateToolCallLine(rawLine, marker string, allowedTools map[string]bool) (parsedToolCall, bool) {
	line := strings.TrimRight(rawLine, "\r")
	// Real execution lines are top-level and unindented (never 4-space code blocks, tabs, or `>` blockquotes).
	if !strings.HasPrefix(line, marker) {
		return parsedToolCall{}, false
	}
	rest := line[len(marker):]
	if len(rest) == 0 || (rest[0] != ' ' && rest[0] != '\t') {
		return parsedToolCall{}, false
	}
	jsonPart := strings.TrimSpace(rest)
	if !strings.HasPrefix(jsonPart, "{") {
		return parsedToolCall{}, false
	}
	obj, after, ok := scanStrictBalancedJSONObject(jsonPart, 0)
	if !ok || strings.TrimSpace(jsonPart[after:]) != "" {
		return parsedToolCall{}, false
	}
	var parsed struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	dec := json.NewDecoder(strings.NewReader(obj))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&parsed); err != nil {
		return parsedToolCall{}, false
	}
	toolName := strings.TrimSpace(parsed.Name)
	if toolName == "" || !allowedTools[toolName] {
		return parsedToolCall{}, false
	}
	argsStr := "{}"
	rawArgs := bytes.TrimSpace(parsed.Arguments)
	if len(rawArgs) > 0 && !bytes.Equal(rawArgs, []byte("null")) {
		var argObj map[string]any
		if json.Unmarshal(rawArgs, &argObj) != nil || argObj == nil {
			return parsedToolCall{}, false
		}
		var compact bytes.Buffer
		if json.Compact(&compact, rawArgs) != nil {
			return parsedToolCall{}, false
		}
		argsStr = compact.String()
	}
	return parsedToolCall{Name: toolName, Args: argsStr}, true
}

// splitAntigravityToolCalls extracts structured tool calls ONLY when:
//  1. Tool calling is permitted for this request (`len(allowedTools) > 0` after applying `tool_choice`),
//  2. The line starts at column 0 with this turn's per-request `callMarker` outside any Markdown code fence,
//  3. Candidate lines form a contiguous trailing execution block at the very end of the reply (no prose after them),
//  4. The JSON object is strictly balanced, `name` is in `allowedTools`, and `arguments` is a JSON object.
func splitAntigravityToolCalls(text string, allowedTools map[string]bool, callMarker string) ([]parsedToolCall, string) {
	if len(allowedTools) == 0 || strings.TrimSpace(callMarker) == "" {
		return nil, strings.TrimSpace(text)
	}
	lines := strings.Split(text, "\n")
	fenced := markMarkdownFencedLines(lines)
	candidates := make([]*parsedToolCall, len(lines))
	for i, rawLine := range lines {
		if fenced[i] {
			continue
		}
		if tc, ok := parseSingleCandidateToolCallLine(rawLine, callMarker, allowedTools); ok {
			tcCopy := tc
			candidates[i] = &tcCopy
		}
	}

	// Walk backwards from the end of the response to isolate the contiguous trailing execution block.
	accepted := make([]bool, len(lines))
	seenCallAtTail := false
	for i := len(lines) - 1; i >= 0; i-- {
		if !fenced[i] && strings.TrimSpace(lines[i]) == "" {
			continue
		}
		if candidates[i] != nil {
			accepted[i] = true
			seenCallAtTail = true
			continue
		}
		break
	}
	if !seenCallAtTail {
		return nil, strings.TrimSpace(text)
	}

	var calls []parsedToolCall
	var proseLines []string
	for i, rawLine := range lines {
		if accepted[i] {
			calls = append(calls, *candidates[i])
			continue
		}
		proseLines = append(proseLines, rawLine)
	}
	return calls, strings.TrimSpace(strings.Join(proseLines, "\n"))
}

func newToolCallID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "call_agy_" + hex.EncodeToString(b[:])
}

func buildAntigravityShimUsage(promptToks, completionToks, cacheReadToks int) map[string]any {
	usage := map[string]any{
		"prompt_tokens":     promptToks,
		"completion_tokens": completionToks,
		"total_tokens":      promptToks + completionToks,
	}
	if cacheReadToks > 0 {
		usage["prompt_tokens_details"] = map[string]any{
			"cached_tokens": cacheReadToks,
		}
	}
	return usage
}

func writeAntigravityShimSSE(w http.ResponseWriter, model, reasoning, prose string, calls []parsedToolCall, promptToks, completionToks, cacheReadToks int) {
	observed := soak.Process.SSEWriter(w)
	defer observed.Close()
	w = observed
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
	if reasoning != "" {
		delta := map[string]any{"role": "assistant", "reasoning_content": reasoning}
		sentRole = true
		writeChunk(map[string]any{
			"id":      "chatcmpl_agy",
			"object":  "chat.completion.chunk",
			"model":   model,
			"choices": []map[string]any{{"index": 0, "delta": delta, "finish_reason": nil}},
		})
	}
	if prose != "" {
		delta := map[string]any{"content": prose}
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
		"usage":   buildAntigravityShimUsage(promptToks, completionToks, cacheReadToks),
	})
	_, _ = w.Write([]byte("data: [DONE]\n\n"))
	if flusher != nil {
		flusher.Flush()
	}
}

func writeAntigravityShimJSON(w http.ResponseWriter, model, reasoning, prose string, calls []parsedToolCall, promptToks, completionToks, cacheReadToks int) {
	msg := map[string]any{
		"role":    "assistant",
		"content": prose,
	}
	if reasoning != "" {
		msg["reasoning_content"] = reasoning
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
		"usage":   buildAntigravityShimUsage(promptToks, completionToks, cacheReadToks),
	})
}

func writeOpenAIShimError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]any{
			"message": message,
			"type":    "invalid_request_error",
		},
	})
}
