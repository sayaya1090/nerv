package delegate

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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

var (
	errShimImageInputUnsupported = errors.New("antigravity chat-completions gateway does not support image inputs; select a native multimodal harness")
	errShimResponsesUnsupported  = errors.New("endpoint auth_mode gemini_oauth does not support OpenAI Responses API (/responses)")
)

// ProxySandboxPolicy carries the Seat's OS sandbox & filesystem read-deny policy into StartEndpointEgressProxy
// so any Coordinator-managed model adapter subprocess is confined under the exact same OS sandbox guarantees.
type ProxySandboxPolicy struct {
	EnforceOSSandbox bool
	Zone             zone.Zone
	StateRoot        string
	RepoRoot         string
	ExtraRepoRoots   []string
	DeniedReadPaths  []string
	AgyBinOverride   string
	OAuthFetcher     AntigravityOAuthFetcher
}

func defaultProxySandboxPolicy(ep zone.EndpointProfile) ProxySandboxPolicy {
	z := ep.Zone
	if z == "" {
		z = zone.Secure
	}
	return ProxySandboxPolicy{
		EnforceOSSandbox: true,
		Zone:             z,
	}
}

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

func antigravityImplicitConnectDomains(ep zone.EndpointProfile) []string {
	if !isAntigravityOAuthEndpoint(ep) {
		return nil
	}
	out := slices.Clone(ep.AllowedDomains)
	for _, dom := range []string{"www.googleapis.com", "aicode.googleapis.com"} {
		if !slices.Contains(out, dom) {
			out = append(out, dom)
		}
	}
	return out
}

func isOpenAIShimEndpointPath(relPath string) bool {
	switch strings.TrimRight(strings.TrimSpace(relPath), "/") {
	case "/models", "/v1/models", "/chat/completions", "/v1/chat/completions", "/responses", "/v1/responses":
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

func serveAntigravityOpenAIShim(w http.ResponseWriter, r *http.Request, relPath string, ep zone.EndpointProfile, policy ProxySandboxPolicy) {
	cleanPath := strings.TrimRight(strings.TrimSpace(relPath), "/")
	switch cleanPath {
	case "/responses", "/v1/responses":
		writeOpenAIShimError(w, http.StatusBadRequest, errShimResponsesUnsupported.Error())
		return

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
			writeOpenAIShimError(w, http.StatusBadRequest, "invalid or oversized chat completion request body")
			return
		}
		var req openAIChatRequest
		if err := json.Unmarshal(rawBody, &req); err != nil {
			writeOpenAIShimError(w, http.StatusBadRequest, fmt.Sprintf("invalid JSON request: %v", err))
			return
		}
		resolvedModel, err := resolveAntigravityShimModel(ep, req.Model, req.ReasoningEffort)
		if err != nil {
			writeOpenAIShimError(w, http.StatusBadRequest, err.Error())
			return
		}
		prompt, declaredTools, err := renderAntigravityShimPrompt(req)
		if err != nil {
			writeOpenAIShimError(w, http.StatusBadRequest, err.Error())
			return
		}
		replyText, promptToks, completionToks, err := runSandboxedAgyModelCompletion(r, ep, resolvedModel, prompt, policy)
		if err != nil {
			writeOpenAIShimError(w, http.StatusBadGateway, err.Error())
			return
		}
		calls, prose := splitAntigravityToolCalls(replyText, declaredTools)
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

func endpointHasExplicitModelCatalog(ep zone.EndpointProfile) bool {
	if strings.TrimSpace(ep.FallbackModel) != "" {
		return true
	}
	for _, m := range ep.Models {
		if strings.TrimSpace(m.Name) != "" {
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
	hasCatalog := endpointHasExplicitModelCatalog(ep)
	eff := strings.ToLower(strings.TrimSpace(rawEffort))
	if _, alreadyHas := stripEffortSuffix(m); !alreadyHas {
		switch eff {
		case "low", "medium", "high", "xhigh":
			withEff := m + "-" + eff
			lowerM := strings.ToLower(m)
			if endpointDeclaresModel(ep, withEff) || (!hasCatalog && (strings.HasPrefix(lowerM, "gemini-4-") ||
				strings.HasPrefix(lowerM, "gemini-3.") ||
				strings.HasPrefix(lowerM, "claude-") ||
				strings.HasPrefix(lowerM, "gpt-oss-"))) {
				m = withEff
			}
		}
	}
	if err := ValidateModelName(m); err != nil {
		return "", fmt.Errorf("invalid model identifier %q: %w", m, err)
	}
	if hasCatalog && !endpointDeclaresModel(ep, m) {
		return "", fmt.Errorf("model %q is not declared on endpoint %q", m, ep.Name)
	}
	return m, nil
}

func extractAndValidateMessageText(raw json.RawMessage) (string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "", nil
	}
	var s string
	if json.Unmarshal(trimmed, &s) == nil {
		return s, nil
	}
	var parts []map[string]any
	if err := json.Unmarshal(trimmed, &parts); err != nil {
		return "", fmt.Errorf("unsupported chat message content format: %w", err)
	}
	var out []string
	for _, p := range parts {
		tp, _ := p["type"].(string)
		cleanType := strings.ToLower(strings.TrimSpace(tp))
		if _, hasImg := p["image_url"]; hasImg {
			return "", errShimImageInputUnsupported
		}
		switch cleanType {
		case "image_url", "input_image", "image", "file", "audio", "input_audio":
			return "", errShimImageInputUnsupported
		case "", "text", "input_text", "output_text":
			txt, _ := p["text"].(string)
			out = append(out, txt)
		default:
			return "", fmt.Errorf("unsupported content part type %q on antigravity chat-completions gateway", cleanType)
		}
	}
	return strings.Join(out, "\n"), nil
}

func renderAntigravityShimPrompt(req openAIChatRequest) (string, map[string]bool, error) {
	declaredTools := make(map[string]bool, len(req.Tools))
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
				continue
			}
			declaredTools[name] = true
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
		text, err := extractAndValidateMessageText(m.Content)
		if err != nil {
			return "", nil, err
		}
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
	return full, declaredTools, nil
}

func runSandboxedAgyModelCompletion(
	r *http.Request,
	ep zone.EndpointProfile,
	model, prompt string,
	policy ProxySandboxPolicy,
) (string, int, int, error) {
	agyBin, err := resolveHostAgyBinary(policy.AgyBinOverride)
	if err != nil {
		return "", 0, 0, err
	}
	rtRoot, err := NervRuntimeTempRoot()
	if err != nil {
		return "", 0, 0, err
	}
	modelHome, err := os.MkdirTemp(rtRoot, "agy-mhome-*")
	if err != nil {
		return "", 0, 0, err
	}
	defer os.RemoveAll(modelHome)

	modelTmp, err := os.MkdirTemp(rtRoot, "agy-mtmp-*")
	if err != nil {
		return "", 0, 0, err
	}
	defer os.RemoveAll(modelTmp)

	modelWorkdir, err := os.MkdirTemp(rtRoot, "agy-mwork-*")
	if err != nil {
		return "", 0, 0, err
	}
	defer os.RemoveAll(modelWorkdir)

	// Step 1 (Host OAuth separation): Coordinator extracts short-lived access_token and strips refresh_token
	// before staging into `modelHome` — the model process NEVER receives host `HOME` or `refresh_token`.
	accessTok, settingsPath, err := StageEphemeralAntigravityOAuth(r.Context(), modelHome, ep, true, policy.OAuthFetcher)
	if err != nil {
		return "", 0, 0, fmt.Errorf("stage ephemeral antigravity OAuth token: %w", err)
	}

	// Step 2 (Network confinement): dedicated CONNECT-only egress proxy restricted to `daily-cloudcode-pa.googleapis.com:443`
	// (plus `ep.AllowedDomains` and OAuth userinfo/AICode endpoints on `:443`).
	connectEP := ep
	connectEP.AllowedDomains = antigravityImplicitConnectDomains(ep)
	connectEP.AuthMode = zone.AuthModeNone
	connectProxy, err := startEndpointEgressProxy(connectEP, nil, ProxySandboxPolicy{EnforceOSSandbox: false})
	if err != nil {
		return "", 0, 0, fmt.Errorf("start model egress proxy: %w", err)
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
		"--output-format", "json",
		"--model", model,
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
			return "", 0, 0, err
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
		return "", 0, 0, fmt.Errorf("start sandboxed agy model process: %w", err)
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

	redact := []string{connectProxy.ProxyToken}
	if strings.TrimSpace(accessTok) != "" {
		redact = append(redact, accessTok)
	}
	if waitErr != nil {
		errMsg := zone.RedactSecrets(strings.TrimSpace(stderr.String()), redact...)
		if errMsg != "" {
			return "", 0, 0, fmt.Errorf("sandboxed agy model process failed: %w (%s)", waitErr, errMsg)
		}
		return "", 0, 0, fmt.Errorf("sandboxed agy model process failed: %w", waitErr)
	}

	raw := zone.RedactSecrets(strings.TrimSpace(stdout.String()), redact...)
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

// splitAntigravityToolCalls extracts structured tool calls ONLY when:
//  1. The caller explicitly declared one or more tools (`len(declaredTools) > 0`),
//  2. `TOOL_CALL {...}` appears as a standalone line (no preceding prose and no trailing text on that line),
//  3. The JSON object is strictly balanced (never auto-closed), `name` is in `declaredTools`, and `arguments`
//     is a valid JSON object (`map[string]any` or omitted/null).
func splitAntigravityToolCalls(text string, declaredTools map[string]bool) ([]parsedToolCall, string) {
	if len(declaredTools) == 0 {
		return nil, strings.TrimSpace(text)
	}
	const marker = "TOOL_CALL"
	lines := strings.Split(text, "\n")
	var calls []parsedToolCall
	var proseLines []string

	for _, rawLine := range lines {
		trimmed := strings.TrimSpace(rawLine)
		if !strings.HasPrefix(trimmed, marker) {
			proseLines = append(proseLines, rawLine)
			continue
		}
		rest := trimmed[len(marker):]
		if len(rest) == 0 || (rest[0] != ' ' && rest[0] != '\t') {
			proseLines = append(proseLines, rawLine)
			continue
		}
		jsonPart := strings.TrimSpace(rest)
		if !strings.HasPrefix(jsonPart, "{") {
			proseLines = append(proseLines, rawLine)
			continue
		}
		obj, after, ok := scanStrictBalancedJSONObject(jsonPart, 0)
		if !ok || strings.TrimSpace(jsonPart[after:]) != "" {
			proseLines = append(proseLines, rawLine)
			continue
		}
		var parsed struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		dec := json.NewDecoder(strings.NewReader(obj))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&parsed); err != nil {
			proseLines = append(proseLines, rawLine)
			continue
		}
		toolName := strings.TrimSpace(parsed.Name)
		if toolName == "" || !declaredTools[toolName] {
			proseLines = append(proseLines, rawLine)
			continue
		}
		argsStr := "{}"
		rawArgs := bytes.TrimSpace(parsed.Arguments)
		if len(rawArgs) > 0 && !bytes.Equal(rawArgs, []byte("null")) {
			var argObj map[string]any
			if json.Unmarshal(rawArgs, &argObj) != nil || argObj == nil {
				proseLines = append(proseLines, rawLine)
				continue
			}
			var compact bytes.Buffer
			if json.Compact(&compact, rawArgs) != nil {
				proseLines = append(proseLines, rawLine)
				continue
			}
			argsStr = compact.String()
		}
		calls = append(calls, parsedToolCall{
			Name: toolName,
			Args: argsStr,
		})
	}
	return calls, strings.TrimSpace(strings.Join(proseLines, "\n"))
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
			"type":    "invalid_request_error",
		},
	})
}
