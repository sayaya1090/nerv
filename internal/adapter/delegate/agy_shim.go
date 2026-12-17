package delegate

import (
	"bufio"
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
	"sync"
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

// AntigravityJudgeUsage records token and KV cache usage from the latest judge turn.
type AntigravityJudgeUsage struct {
	ConversationID  string
	InputTokens     int
	OutputTokens    int
	CacheReadTokens int
	Turn            int
}

// AntigravityJudgeRunner keeps a resident sandboxed Antigravity (`agy --input-format stream-json`)
// worker alive across judge turns so the in-memory conversation hits Gemini's prefix KV cache
// (~70-90%+) and avoids ~5s process startup per turn. It rotates cleanly after maxTurns or OAuth TTL.
type AntigravityJudgeRunner struct {
	gate             chan struct{}
	lifetime         context.Context
	cancel           context.CancelFunc
	usageMu          sync.Mutex
	ep               zone.EndpointProfile
	model            string
	policy           ProxySandboxPolicy
	lastSystemPrompt string
	turns            int
	maxTurns         int
	startedAt        time.Time
	lastUsage        AntigravityJudgeUsage

	// Resident worker state (protected by mu).
	cmd         *exec.Cmd
	stdin       io.WriteCloser
	scanner     *bufio.Scanner
	closeProxy  func()
	cleanupDirs []string
	redact      []string
}

// NewAntigravityJudgeRunner creates a resident Antigravity OAuth judge runner with KV cache reuse.
func NewAntigravityJudgeRunner(ep zone.EndpointProfile, model string, policy ProxySandboxPolicy) *AntigravityJudgeRunner {
	lifetime, cancel := context.WithCancel(context.Background())
	return &AntigravityJudgeRunner{gate: make(chan struct{}, 1), lifetime: lifetime, cancel: cancel,
		ep:       ep,
		model:    model,
		policy:   policy,
		maxTurns: 24,
	}
}

// LastUsage returns the token and KV cache read counts of the most recent Completed turn.
func (r *AntigravityJudgeRunner) LastUsage() AntigravityJudgeUsage {
	r.usageMu.Lock()
	defer r.usageMu.Unlock()
	return r.lastUsage
}

// Close terminates any resident Antigravity judge worker and cleans up its temporary directories.
func (r *AntigravityJudgeRunner) Close() {
	r.cancel()
	r.gate <- struct{}{}
	defer func() { <-r.gate }()
	r.stopLocked()
}

func (r *AntigravityJudgeRunner) stopLocked() {
	if r.stdin != nil {
		_ = r.stdin.Close()
		r.stdin = nil
	}
	if r.cmd != nil && r.cmd.Process != nil {
		_ = syscall.Kill(-r.cmd.Process.Pid, syscall.SIGTERM)
		done := make(chan struct{})
		go func(c *exec.Cmd) {
			_ = c.Wait()
			close(done)
		}(r.cmd)
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			_ = syscall.Kill(-r.cmd.Process.Pid, syscall.SIGKILL)
			<-done
		}
	}
	r.cmd = nil
	r.scanner = nil
	if r.closeProxy != nil {
		r.closeProxy()
		r.closeProxy = nil
	}
	for _, d := range r.cleanupDirs {
		_ = os.RemoveAll(d)
	}
	r.cleanupDirs = nil
	r.redact = nil
	r.lastSystemPrompt = ""
	r.turns = 0
	r.startedAt = time.Time{}
}

func (r *AntigravityJudgeRunner) startLocked(ctx context.Context, resolvedModel string) error {
	agyBin, err := resolveHostAgyBinary(r.policy.AgyBinOverride)
	if err != nil {
		return err
	}
	rtRoot, err := NervRuntimeTempRoot()
	if err != nil {
		return err
	}
	modelHome, err := os.MkdirTemp(rtRoot, "agy-jhome-*")
	if err != nil {
		return err
	}
	modelTmp, err := os.MkdirTemp(rtRoot, "agy-jtmp-*")
	if err != nil {
		_ = os.RemoveAll(modelHome)
		return err
	}
	modelWorkdir, err := os.MkdirTemp(rtRoot, "agy-jwork-*")
	if err != nil {
		_ = os.RemoveAll(modelHome)
		_ = os.RemoveAll(modelTmp)
		return err
	}
	cleanup := []string{modelHome, modelTmp, modelWorkdir}
	cleanOnErr := func() {
		for _, d := range cleanup {
			_ = os.RemoveAll(d)
		}
	}

	accessTok, settingsPath, err := StageEphemeralAntigravityOAuth(ctx, modelHome, r.ep, true, r.policy.OAuthFetcher)
	if err != nil {
		cleanOnErr()
		return fmt.Errorf("stage ephemeral antigravity OAuth token: %w", err)
	}
	connectEP := r.ep
	connectEP.AllowedDomains = antigravityImplicitConnectDomains(r.ep)
	connectEP.AuthMode = zone.AuthModeNone
	connectProxy, err := startEndpointEgressProxy(connectEP, nil, ProxySandboxPolicy{EnforceOSSandbox: false})
	if err != nil {
		cleanOnErr()
		return fmt.Errorf("start model egress proxy: %w", err)
	}

	effectiveZone := r.policy.Zone
	if effectiveZone == "" {
		effectiveZone = zone.Secure
	}
	rawEnv := BuildSanitizedEnv(os.Environ(), modelHome, modelTmp, effectiveZone, connectEP, connectProxy.LocalTCPURL, connectProxy.ProxyToken, nil)
	childEnv := stripAgyGatewayEnvVars(rawEnv)

	args := []string{
		"--disable-slash-commands",
		"--model", resolvedModel,
		"--input-format", "stream-json",
		"--output-format", "stream-json",
		"--print=",
	}
	if strings.TrimSpace(settingsPath) != "" {
		args = append(args, "--settings", settingsPath)
	}
	if !r.policy.EnforceOSSandbox || runtime.GOOS != "darwin" {
		args = append(args, "--sandbox")
	}

	denied := EffectiveDeniedReadPaths(
		modelWorkdir,
		effectiveZone,
		r.policy.StateRoot,
		r.policy.RepoRoot,
		r.policy.ExtraRepoRoots,
		r.policy.DeniedReadPaths,
	)
	if strings.TrimSpace(r.policy.RepoRoot) != "" {
		denied = append(denied, r.policy.RepoRoot)
	}
	denied = append(denied, r.policy.ExtraRepoRoots...)

	var allowedReadFiles []string
	if strings.TrimSpace(r.policy.AgyBinOverride) != "" {
		allowedReadFiles = append(allowedReadFiles, agyBin)
	}
	execBin := agyBin
	execArgs := args
	if r.policy.EnforceOSSandbox {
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
			connectProxy.Close()
			cleanOnErr()
			return err
		}
	}

	cmd := exec.Command(execBin, execArgs...)
	cmd.Dir = modelWorkdir
	cmd.Env = childEnv
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdinPipe, err := cmd.StdinPipe()
	if err != nil {
		connectProxy.Close()
		cleanOnErr()
		return err
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdinPipe.Close()
		connectProxy.Close()
		cleanOnErr()
		return err
	}
	if err := cmd.Start(); err != nil {
		_ = stdinPipe.Close()
		connectProxy.Close()
		cleanOnErr()
		return fmt.Errorf("start resident agy judge process: %w", err)
	}

	sc := bufio.NewScanner(stdoutPipe)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	redact := []string{connectProxy.ProxyToken}
	if strings.TrimSpace(accessTok) != "" {
		redact = append(redact, accessTok)
	}
	r.cmd = cmd
	r.stdin = stdinPipe
	r.scanner = sc
	r.closeProxy = connectProxy.Close
	r.cleanupDirs = cleanup
	r.redact = redact
	r.startedAt = time.Now()
	r.turns = 0
	r.lastSystemPrompt = ""
	return nil
}

func (r *AntigravityJudgeRunner) sendTurnLocked(ctx context.Context, prompt string) (string, AntigravityJudgeUsage, error) {
	// A worker that stops reading can block the pipe write before the result wait.
	stdin := r.stdin
	finished := make(chan struct{})
	stop := context.AfterFunc(ctx, func() { defer close(finished); _ = stdin.Close() })
	defer func() {
		if !stop() {
			<-finished
		}
	}()
	if err := json.NewEncoder(stdin).Encode(map[string]any{
		"event":   "user",
		"message": map[string]string{"role": "user", "content": prompt},
	}); err != nil {
		return "", AntigravityJudgeUsage{}, err
	}

	type scanResult struct {
		raw string
		err error
	}
	ch := make(chan scanResult, 1)
	go func(sc *bufio.Scanner) {
		for sc.Scan() {
			var frame struct {
				Event  string          `json:"event"`
				Result json.RawMessage `json:"result"`
			}
			if json.Unmarshal(sc.Bytes(), &frame) == nil && frame.Event == "result" {
				ch <- scanResult{raw: string(frame.Result)}
				return
			}
		}
		if err := sc.Err(); err != nil {
			ch <- scanResult{err: err}
			return
		}
		ch <- scanResult{err: io.ErrUnexpectedEOF}
	}(r.scanner)

	var res scanResult
	select {
	case res = <-ch:
	case <-ctx.Done():
		return "", AntigravityJudgeUsage{}, ctx.Err()
	}
	if res.err != nil {
		return "", AntigravityJudgeUsage{}, res.err
	}

	raw := zone.RedactSecrets(strings.TrimSpace(res.raw), r.redact...)
	var envDoc struct {
		ConversationID string `json:"conversation_id"`
		Status         string `json:"status"`
		Response       string `json:"response"`
		Error          string `json:"error"`
		Usage          struct {
			InputTokens     int `json:"input_tokens"`
			OutputTokens    int `json:"output_tokens"`
			CacheReadTokens int `json:"cache_read_tokens"`
		} `json:"usage"`
	}
	if json.Unmarshal([]byte(raw), &envDoc) != nil || (envDoc.Status == "" && envDoc.Response == "") {
		return "", AntigravityJudgeUsage{}, errors.New("invalid resident agy judge response")
	}
	if envDoc.Status != "" && envDoc.Status != "SUCCESS" && strings.TrimSpace(envDoc.Response) == "" {
		return "", AntigravityJudgeUsage{}, fmt.Errorf("agy status %s: %s", envDoc.Status, envDoc.Error)
	}
	usage := AntigravityJudgeUsage{
		ConversationID:  strings.TrimSpace(envDoc.ConversationID),
		InputTokens:     envDoc.Usage.InputTokens,
		OutputTokens:    envDoc.Usage.OutputTokens,
		CacheReadTokens: envDoc.Usage.CacheReadTokens,
	}
	return envDoc.Response, usage, nil
}

// Complete executes a single judgment turn on the resident Antigravity worker for high KV cache hits.
func (r *AntigravityJudgeRunner) Complete(ctx context.Context, systemPrompt, userPrompt string) (string, error) {
	resolvedModel, err := resolveAntigravityShimModel(r.ep, r.model, "")
	if err != nil {
		return "", err
	}

	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	stop := context.AfterFunc(r.lifetime, cancel)
	defer stop()
	select {
	case r.gate <- struct{}{}:
		defer func() { <-r.gate }()
	case <-ctx.Done():
		return "", ctx.Err()
	}
	if err := r.lifetime.Err(); err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}

	// Rotate before OAuth access token (~60m) expires or context exceeds maxTurns.
	if r.cmd != nil && (r.turns >= r.maxTurns || time.Since(r.startedAt) > 30*time.Minute) {
		r.stopLocked()
	}

	buildPrompt := func(reused bool) string {
		if !reused {
			return systemPrompt + "\n\n" + userPrompt
		}
		if systemPrompt == r.lastSystemPrompt {
			return "[New independent judgment request — evaluate ONLY the JSON payload below with the same instructions and JSON schema.]\n\n" + userPrompt
		}
		return "[New independent judgment request — evaluate ONLY the payload below.]\n" + systemPrompt + "\n\n" + userPrompt
	}

	reused := r.cmd != nil
	if !reused {
		if err := r.startLocked(ctx, resolvedModel); err != nil {
			return "", err
		}
	}

	reply, usage, err := r.sendTurnLocked(ctx, buildPrompt(reused))
	if err != nil && reused && ctx.Err() == nil {
		r.stopLocked()
		if sErr := r.startLocked(ctx, resolvedModel); sErr != nil {
			return "", sErr
		}
		reply, usage, err = r.sendTurnLocked(ctx, buildPrompt(false))
	}
	if err != nil {
		r.stopLocked()
		return "", err
	}

	r.lastSystemPrompt = systemPrompt
	r.turns++
	usage.Turn = r.turns
	r.usageMu.Lock()
	r.lastUsage = usage
	r.usageMu.Unlock()
	return reply, nil
}

// CompleteViaAntigravityOAuth executes a single sandboxed chat completion against an Antigravity
// gemini_oauth endpoint using the same ephemeral OAuth staging and CONNECT proxy as the OpenAI shim.
func CompleteViaAntigravityOAuth(ctx context.Context, ep zone.EndpointProfile, model, systemPrompt, userPrompt string, policy ProxySandboxPolicy) (string, error) {
	runner := NewAntigravityJudgeRunner(ep, model, policy)
	defer runner.Close()
	return runner.Complete(ctx, systemPrompt, userPrompt)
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
		modelRes, err := runSandboxedAgyModelCompletion(r, ep, resolvedModel, prompt, policy)
		if err != nil {
			writeOpenAIShimError(w, http.StatusBadGateway, err.Error())
			return
		}
		calls, prose := splitAntigravityToolCalls(modelRes.Response, allowedTools, callMarker)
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
			writeAntigravityShimSSE(w, resolvedModel, modelRes.Reasoning, prose, calls, modelRes.InputTokens, modelRes.OutputTokens, modelRes.CacheReadTokens)
		} else {
			writeAntigravityShimJSON(w, resolvedModel, modelRes.Reasoning, prose, calls, modelRes.InputTokens, modelRes.OutputTokens, modelRes.CacheReadTokens)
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
		text, total := NormalizeAgyOutput(raw, false)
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
