package delegate

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// BuildOpenCodeInlineConfig constructs an in-memory OPENCODE_CONFIG_CONTENT JSON document routing
// OpenCode requests through NERV's authorized endpoint/proxy URL without touching Workdir on disk:
//   - When proxyToken != "" (authenticated egress reverse proxy), authenticates to the local proxy via proxyToken.
//   - When proxyToken == "" (direct open endpoint or open allowlist proxy), references `{env:<authEnvName>}` when
//     configured so authenticated open model servers receive the operator's declared API key, falling back to
//     `nerv-local` only for unauthenticated local endpoints.
func BuildOpenCodeInlineConfig(effectiveEndpointURL, proxyToken, authEnvName string, argv []string) (string, []string) {
	baseURL := strings.TrimSpace(effectiveEndpointURL)
	cleanProxyTok := strings.TrimSpace(proxyToken)
	cleanAuthEnv := strings.TrimSpace(authEnvName)
	if baseURL == "" && cleanProxyTok == "" && cleanAuthEnv == "" {
		return "", argv
	}
	var apiKey string
	switch {
	case cleanProxyTok != "":
		apiKey = cleanProxyTok
	case cleanAuthEnv != "":
		apiKey = "{env:" + cleanAuthEnv + "}"
	default:
		apiKey = "nerv-local"
	}

	var rawModel string
	modelIdx := -1
	for i := 0; i < len(argv)-1; i++ {
		if argv[i] == "--model" || argv[i] == "-m" {
			rawModel = strings.TrimSpace(argv[i+1])
			modelIdx = i + 1
			break
		}
	}

	if baseURL == "" {
		// Default upstream provider URL with an explicit open-zone auth_env: bind apiKey onto the provider
		// without overriding baseURL so native provider routing (or HTTPS_PROXY) works seamlessly.
		provName, _, hasSlash := strings.Cut(rawModel, "/")
		if !hasSlash || strings.TrimSpace(provName) == "" {
			return "", argv
		}
		doc := map[string]any{
			"$schema": "https://opencode.ai/config.json",
			"provider": map[string]any{
				strings.TrimSpace(provName): map[string]any{
					"options": map[string]any{
						"apiKey": apiKey,
					},
				},
			},
		}
		b, err := json.Marshal(doc)
		if err != nil {
			return "", argv
		}
		return string(b), argv
	}

	provName := "nerv"
	modelKey := rawModel
	adjustedArgv := append([]string(nil), argv...)
	if rawModel != "" {
		if prov, rest, hasSlash := strings.Cut(rawModel, "/"); hasSlash && prov != "" && rest != "" {
			provName = prov
			modelKey, _, _ = strings.Cut(rest, "#")
		} else {
			modelKey, _, _ = strings.Cut(rawModel, "#")
			if modelIdx >= 0 {
				adjustedArgv[modelIdx] = "nerv/" + rawModel
			}
		}
	}

	modelsMap := map[string]any{}
	if modelKey != "" {
		ctxLimit, outLimit := inferOpenCodeModelLimit(modelKey)
		modelsMap[modelKey] = map[string]any{
			"name": modelKey,
			"limit": map[string]int{
				"context": ctxLimit,
				"output":  outLimit,
			},
		}
	}
	provObj := map[string]any{
		"npm":  "@ai-sdk/openai-compatible",
		"name": "NERV Authorized Endpoint",
		"options": map[string]any{
			"baseURL": baseURL,
			"apiKey":  apiKey,
		},
	}
	if len(modelsMap) > 0 {
		provObj["models"] = modelsMap
	}
	providers := map[string]any{
		provName: provObj,
	}
	if provName != "nerv" {
		providers["nerv"] = provObj
	}

	doc := map[string]any{
		"$schema":  "https://opencode.ai/config.json",
		"provider": providers,
	}
	b, err := json.Marshal(doc)
	if err != nil {
		return "", argv
	}
	return string(b), adjustedArgv
}

// inferOpenCodeModelLimit returns a conservative (context, output) token window so OpenCode's
// automatic compaction always has a finite ceiling instead of treating custom endpoints as unknown (Infinity).
func inferOpenCodeModelLimit(modelKey string) (int, int) {
	low := strings.ToLower(strings.TrimSpace(modelKey))
	switch {
	case strings.Contains(low, "gemini"):
		return 1000000, 65536
	case strings.Contains(low, "claude"):
		return 200000, 32000
	case strings.Contains(low, "gpt-5"), strings.Contains(low, "codex"), strings.Contains(low, "o3"), strings.Contains(low, "o4"):
		return 200000, 32000
	case strings.Contains(low, "gpt-4"), strings.Contains(low, "qwen"), strings.Contains(low, "llama"), strings.Contains(low, "gpt-oss"), strings.Contains(low, "deepseek"):
		return 128000, 16384
	default:
		return 200000, 32000
	}
}

// EnsureOpenCodeSandboxModelLimits fills missing `limit.context` / `limit.output` fields on custom
// provider models inside `sandboxHome`'s copied `opencode.json` / `opencode.jsonc` (never modifying
// the host's config files) so OpenCode's automatic compaction triggers reliably for custom providers.
func EnsureOpenCodeSandboxModelLimits(sandboxHome string) {
	for _, rel := range []string{
		filepath.Join(".config", "opencode", "opencode.json"),
		filepath.Join(".config", "opencode", "opencode.jsonc"),
	} {
		p := filepath.Join(sandboxHome, rel)
		raw, err := os.ReadFile(p)
		if err != nil || len(raw) == 0 {
			continue
		}
		var doc map[string]any
		if err := json.Unmarshal(stripJSONCComments(raw), &doc); err != nil || doc == nil {
			continue
		}
		changed := false
		for _, rootKey := range []string{"providers", "provider"} {
			provs, ok := doc[rootKey].(map[string]any)
			if !ok {
				continue
			}
			for _, rawProv := range provs {
				provMap, ok := rawProv.(map[string]any)
				if !ok {
					continue
				}
				models, ok := provMap["models"].(map[string]any)
				if !ok {
					continue
				}
				for modelKey, rawModel := range models {
					modelMap, ok := rawModel.(map[string]any)
					if !ok {
						continue
					}
					limMap, _ := modelMap["limit"].(map[string]any)
					hasCtx := false
					if limMap != nil {
						if v, ok := limMap["context"].(float64); ok && v > 0 {
							hasCtx = true
						}
					}
					if hasCtx {
						continue
					}
					ctxLim, outLim := inferOpenCodeModelLimit(modelKey)
					if limMap == nil {
						limMap = map[string]any{}
					}
					limMap["context"] = ctxLim
					if v, ok := limMap["output"].(float64); !ok || v <= 0 {
						limMap["output"] = outLim
					}
					modelMap["limit"] = limMap
					changed = true
				}
			}
		}
		if !changed {
			continue
		}
		if out, err := json.MarshalIndent(doc, "", "  "); err == nil {
			_ = os.WriteFile(p, out, 0o600)
		}
	}
}

func stripJSONCComments(in []byte) []byte {
	var out []byte
	inStr := false
	esc := false
	for i := 0; i < len(in); i++ {
		c := in[i]
		if inStr {
			out = append(out, c)
			if esc {
				esc = false
			} else if c == '\\' {
				esc = true
			} else if c == '"' {
				inStr = false
			}
			continue
		}
		if c == '"' {
			inStr = true
			out = append(out, c)
			continue
		}
		if c == '/' && i+1 < len(in) && in[i+1] == '/' {
			for i < len(in) && in[i] != '\n' {
				i++
			}
			if i < len(in) {
				out = append(out, '\n')
			}
			continue
		}
		if c == '/' && i+1 < len(in) && in[i+1] == '*' {
			i += 2
			for i+1 < len(in) && !(in[i] == '*' && in[i+1] == '/') {
				i++
			}
			i++
			continue
		}
		out = append(out, c)
	}
	return out
}

// startSandboxedOpenCodeServer launches an ephemeral, password-protected `opencode serve` sidecar
// inside the exact same OS sandbox on a single reserved loopback port so macOS Seatbelt never needs
// broad `localhost:*` access while `opencode run --server` communicates cleanly with its private server.
func startSandboxedOpenCodeServer(
	ctx context.Context,
	binPath, workdir string,
	baseEnv []string,
	spec SandboxSpec,
	grace time.Duration,
) (serverURL string, extraPort string, pw string, stop func(), exited <-chan struct{}, err error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", "", "", nil, nil, err
	}
	portNum := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	portStr := strconv.Itoa(portNum)

	var pwBytes [24]byte
	if _, err := rand.Read(pwBytes[:]); err != nil {
		return "", "", "", nil, nil, err
	}
	secretPW := hex.EncodeToString(pwBytes[:])

	spec.ExtraAllowedLocalPort = portStr
	srvArgs := []string{"serve", "--stdio", "--hostname", "127.0.0.1", "--port", portStr}
	sbBin, sbArgv, err := WrapWithOSSandbox(binPath, srvArgs, spec)
	if err != nil {
		return "", "", "", nil, nil, err
	}

	srvEnv := append([]string(nil), baseEnv...)
	srvEnv = append(srvEnv,
		"OPENCODE_SERVER_PASSWORD="+secretPW,
		"OPENCODE_PASSWORD="+secretPW,
	)
	cmd := exec.Command(sbBin, sbArgv...)
	cmd.Dir = workdir
	cmd.Env = srvEnv
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	srvStderr := cappedBuffer{limit: 8192}
	cmd.Stderr = &srvStderr
	lease, err := cmd.StdinPipe()
	if err != nil {
		return "", "", "", nil, nil, err
	}
	if err := cmd.Start(); err != nil {
		_ = lease.Close()
		return "", "", "", nil, nil, err
	}

	pgid := cmd.Process.Pid
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()

	cleanup := func() {
		_ = lease.Close()
		select {
		case <-done:
			return
		default:
		}
		_ = syscall.Kill(-pgid, syscall.SIGTERM)
		select {
		case <-done:
		case <-time.After(grace):
			_ = syscall.Kill(-pgid, syscall.SIGKILL)
			<-done
		}
	}

	healthURL := "http://127.0.0.1:" + portStr + "/global/health"
	httpClient := &http.Client{Timeout: 300 * time.Millisecond}
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			cleanup()
			return "", "", "", nil, nil, ctx.Err()
		case <-done:
			cleanup()
			if detail := strings.TrimSpace(srvStderr.String()); detail != "" {
				return "", "", "", nil, nil, fmt.Errorf("opencode sandboxed server exited prematurely: %s", detail)
			}
			return "", "", "", nil, nil, fmt.Errorf("opencode sandboxed server exited prematurely")
		default:
		}
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, healthURL, nil)
		req.SetBasicAuth("opencode", secretPW)
		if resp, rErr := httpClient.Do(req); rErr == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return "http://127.0.0.1:" + portStr, portStr, secretPW, cleanup, done, nil
			}
		}
		time.Sleep(80 * time.Millisecond)
	}
	cleanup()
	return "", "", "", nil, nil, fmt.Errorf("timed out waiting for sandboxed opencode server on port %s", portStr)
}

func rewriteOpenCodeServerArgs(argv []string, serverURL string) []string {
	out := make([]string, 0, len(argv)+1)
	replaced := false
	for _, a := range argv {
		if a == "--standalone" {
			out = append(out, "--server", serverURL)
			replaced = true
			continue
		}
		out = append(out, a)
	}
	if !replaced {
		out = append(out, "--server", serverURL)
	}
	return out
}

func hasFlagArg(argv []string, names ...string) bool {
	for _, a := range argv {
		for _, n := range names {
			if a == n || strings.HasPrefix(a, n+"=") {
				return true
			}
		}
	}
	return false
}

// NormalizeOpenCodeOutput extracts accumulated assistant text and token usage from OpenCode's
// `--format json` JSONL stream, falling back cleanly to raw trimmed stdout when non-JSONL.
func NormalizeOpenCodeOutput(raw string, stripCodeFence bool) (string, int) {
	seen := make(map[string]string)
	var order []string
	var errMsgs []string
	var totalTokens int
	lastToolOrderIdx := 0

	sc := bufio.NewScanner(strings.NewReader(raw))
	sc.Buffer(make([]byte, 64*1024), 8*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || !strings.HasPrefix(line, "{") {
			continue
		}
		var ev struct {
			Type  string `json:"type"`
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
			Part struct {
				ID     string `json:"id"`
				Type   string `json:"type"`
				Text   string `json:"text"`
				Tokens struct {
					Input  int `json:"input"`
					Output int `json:"output"`
				} `json:"tokens"`
			} `json:"part"`
		}
		if json.Unmarshal([]byte(line), &ev) != nil {
			continue
		}
		if ev.Type == "error" && ev.Error != nil && strings.TrimSpace(ev.Error.Message) != "" {
			errMsgs = append(errMsgs, strings.TrimSpace(ev.Error.Message))
		}
		if ev.Type == "tool_use" || ev.Part.Type == "tool" || ev.Part.Type == "tool-invocation" || ev.Part.Type == "tool_call" {
			lastToolOrderIdx = len(order)
		}
		if ev.Part.Type == "text" && ev.Part.Text != "" {
			id := ev.Part.ID
			if id == "" {
				id = strconv.Itoa(len(order))
			}
			if _, ok := seen[id]; !ok {
				order = append(order, id)
			}
			seen[id] = ev.Part.Text
		}
		if ev.Part.Tokens.Input > 0 || ev.Part.Tokens.Output > 0 {
			totalTokens += ev.Part.Tokens.Input + ev.Part.Tokens.Output
		}
	}

	var text string
	if len(order) > 0 {
		selected := order
		if lastToolOrderIdx > 0 && lastToolOrderIdx < len(order) {
			selected = order[lastToolOrderIdx:]
		}
		var sb strings.Builder
		for i, id := range selected {
			if i > 0 {
				sb.WriteString("\n")
			}
			sb.WriteString(seen[id])
		}
		text = strings.TrimSpace(sb.String())
	} else if len(errMsgs) > 0 {
		text = strings.Join(errMsgs, "\n")
	} else {
		text = strings.TrimSpace(raw)
	}

	if stripCodeFence && strings.HasPrefix(text, "```") {
		if nl := strings.IndexByte(text, '\n'); nl >= 0 {
			inner := strings.TrimSpace(text[nl+1:])
			if strings.HasSuffix(inner, "```") {
				text = strings.TrimSpace(strings.TrimSuffix(inner, "```"))
			}
		}
	}
	return text, totalTokens
}
