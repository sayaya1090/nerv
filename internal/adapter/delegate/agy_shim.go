package delegate

import (
	"bytes"
	"context"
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

// IsAntigravityOAuthEndpoint reports whether ep is a secure Antigravity gemini_oauth endpoint.
func IsAntigravityOAuthEndpoint(ep zone.EndpointProfile) bool {
	return isAntigravityOAuthEndpoint(ep)
}

// CompleteViaAntigravityOAuth executes a single sandboxed chat completion against an Antigravity
// gemini_oauth endpoint using the same ephemeral OAuth staging and CONNECT proxy as the OpenAI shim.
func CompleteViaAntigravityOAuth(ctx context.Context, ep zone.EndpointProfile, model, systemPrompt, userPrompt string, policy ProxySandboxPolicy) (string, error) {
	resolvedModel, err := resolveAntigravityShimModel(ep, model, "")
	if err != nil {
		return "", err
	}
	sysJSON, _ := json.Marshal(systemPrompt)
	usrJSON, _ := json.Marshal(userPrompt)
	prompt, _, _, _, _, err := renderAntigravityShimPrompt(openAIChatRequest{
		Model: resolvedModel,
		Messages: []openAIChatMessage{
			{Role: "system", Content: sysJSON},
			{Role: "user", Content: usrJSON},
		},
	})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ep.BaseURL, nil)
	if err != nil {
		return "", err
	}
	replyText, _, _, err := runSandboxedAgyModelCompletion(req, ep, resolvedModel, prompt, policy)
	return replyText, err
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
	ToolChoice      json.RawMessage       `json:"tool_choice,omitempty"`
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
		prompt, allowedTools, callMarker, choiceMode, forcedName, err := renderAntigravityShimPrompt(req)
		if err != nil {
			writeOpenAIShimError(w, http.StatusBadRequest, err.Error())
			return
		}
		replyText, promptToks, completionToks, err := runSandboxedAgyModelCompletion(r, ep, resolvedModel, prompt, policy)
		if err != nil {
			writeOpenAIShimError(w, http.StatusBadGateway, err.Error())
			return
		}
		calls, prose := splitAntigravityToolCalls(replyText, allowedTools, callMarker)
		if (choiceMode == "required" || choiceMode == "forced") && len(calls) == 0 {
			writeOpenAIShimError(w, http.StatusBadGateway, fmt.Sprintf("model response omitted required tool call (tool_choice=%s)", choiceMode))
			return
		}
		if choiceMode == "forced" {
			for _, c := range calls {
				if c.Name != forcedName {
					writeOpenAIShimError(w, http.StatusBadGateway, fmt.Sprintf("model invoked %q instead of forced tool %q", c.Name, forcedName))
					return
				}
			}
		}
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

func resolveEndpointBaseAlias(ep zone.EndpointProfile, baseModel string) (string, bool) {
	cleanBase := strings.TrimSpace(baseModel)
	if cleanBase == "" {
		return "", false
	}
	if fb := strings.TrimSpace(ep.FallbackModel); fb != "" {
		if fbBase, ok := stripEffortSuffix(fb); ok && strings.EqualFold(fbBase, cleanBase) && endpointDeclaresModel(ep, fb) {
			return fb, true
		}
	}
	for _, suf := range []string{"-medium", "-high", "-low", "-xhigh"} {
		cand := cleanBase + suf
		for _, dm := range ep.DeclaredModels() {
			if strings.EqualFold(strings.TrimSpace(dm.Name), cand) {
				return strings.TrimSpace(dm.Name), true
			}
		}
	}
	for _, dm := range ep.DeclaredModels() {
		name := strings.TrimSpace(dm.Name)
		if b, ok := stripEffortSuffix(name); ok && strings.EqualFold(b, cleanBase) {
			return name, true
		}
	}
	return "", false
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
	if eff != "" {
		switch eff {
		case "low", "medium", "high", "xhigh":
		default:
			return "", fmt.Errorf("unsupported reasoning_effort %q", rawEffort)
		}
	}
	if base, alreadyHas := stripEffortSuffix(m); alreadyHas {
		if eff != "" && !strings.HasSuffix(strings.ToLower(m), "-"+eff) {
			m = base + "-" + eff
		}
	} else if eff != "" {
		m = m + "-" + eff
	} else {
		if hasCatalog && !endpointDeclaresModel(ep, m) {
			if resolved, ok := resolveEndpointBaseAlias(ep, m); ok {
				m = resolved
			}
		} else if !hasCatalog && strings.EqualFold(m, "gemini-4-carbon") {
			m = "gemini-4-carbon-medium"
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

func newToolCallMarker() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "TOOL_CALL_" + hex.EncodeToString(b[:])
}

func resolveAllowedToolsByChoice(tools []openAIToolSpec, rawChoice json.RawMessage) (map[string]bool, string, string, error) {
	declared := make(map[string]bool, len(tools))
	for _, t := range tools {
		if name := strings.TrimSpace(t.Function.Name); name != "" {
			declared[name] = true
		}
	}
	trimmed := bytes.TrimSpace(rawChoice)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		if len(declared) == 0 {
			return nil, "none", "", nil
		}
		return declared, "auto", "", nil
	}
	var choiceStr string
	if json.Unmarshal(trimmed, &choiceStr) == nil {
		switch strings.ToLower(strings.TrimSpace(choiceStr)) {
		case "none":
			return nil, "none", "", nil
		case "auto":
			if len(declared) == 0 {
				return nil, "none", "", nil
			}
			return declared, "auto", "", nil
		case "required":
			if len(declared) == 0 {
				return nil, "", "", errors.New(`tool_choice "required" requires at least one declared tool`)
			}
			return declared, "required", "", nil
		default:
			return nil, "", "", fmt.Errorf("unsupported tool_choice %q", choiceStr)
		}
	}
	var choiceObj struct {
		Type     string `json:"type"`
		Function struct {
			Name string `json:"name"`
		} `json:"function"`
	}
	if err := json.Unmarshal(trimmed, &choiceObj); err != nil {
		return nil, "", "", fmt.Errorf("invalid tool_choice: %w", err)
	}
	if !strings.EqualFold(strings.TrimSpace(choiceObj.Type), "function") {
		return nil, "", "", fmt.Errorf("unsupported tool_choice type %q", choiceObj.Type)
	}
	fnName := strings.TrimSpace(choiceObj.Function.Name)
	if fnName == "" || !declared[fnName] {
		return nil, "", "", fmt.Errorf("tool_choice function %q is not declared in tools", fnName)
	}
	return map[string]bool{fnName: true}, "forced", fnName, nil
}

func renderAntigravityShimPrompt(req openAIChatRequest) (string, map[string]bool, string, string, string, error) {
	allowedTools, choiceMode, forcedName, err := resolveAllowedToolsByChoice(req.Tools, req.ToolChoice)
	if err != nil {
		return "", nil, "", "", "", err
	}
	var callMarker string
	var out []string
	add := func(s string) { out = append(out, s) }

	add("You are being used as a LANGUAGE MODEL by another agent runtime. Do not use any tools of")
	add("your own, do not touch any files, do not run anything: read the conversation below and")
	add("reply with your next message as plain text.")
	add("Focus your response on the latest user request or tool results at the bottom of the conversation.")
	add("Do not repeat, re-answer, or re-execute actions for previous already-resolved requests.")
	add("")
	if choiceMode != "none" && len(allowedTools) > 0 {
		callMarker = newToolCallMarker()
		add("The runtime executes tools FOR you. ONLY when you want the runtime to execute a tool right now,")
		add("emit one unindented top-level line per call at the VERY END of your reply (never inside Markdown")
		add("code fences, never indented or blockquoted, and with NO text after the tool-call lines) reading:")
		add(callMarker + ` {"name":"<tool name>","arguments":{...}}`)
		add("Never emit " + callMarker + " when merely explaining usage or showing code/documentation examples.")
		switch choiceMode {
		case "required":
			add("IMPORTANT: tool_choice=required — you MUST emit at least one tool call at the end of your reply.")
		case "forced":
			add("IMPORTANT: tool_choice forces function " + forcedName + " — you MUST invoke ONLY " + forcedName + ".")
		}
		add("Available tools:")
		for _, t := range req.Tools {
			fn := t.Function
			name := strings.TrimSpace(fn.Name)
			if name == "" || !allowedTools[name] {
				continue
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
	} else if len(req.Tools) > 0 && choiceMode == "none" {
		add("Tool execution is disabled for this turn (tool_choice=none). Reply in plain text only and do NOT invoke any tools.")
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
			return "", nil, "", "", "", err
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
				add(fmt.Sprintf("[invoked tool %s with arguments %s]", strings.TrimSpace(tc.Function.Name), args))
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
	return full, allowedTools, callMarker, choiceMode, forcedName, nil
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
