package delegate

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/zone"
)

// PrepareCodexRuntime writes a disposable per-run `$HOME/.codex/config.toml` inside `sandboxHome`
// when NERV routes Codex through an authorized endpoint/proxy URL, keeping host `~/.codex` untouched
// and NEVER copying reusable host OAuth files into `sandboxHome`.
func PrepareCodexRuntime(
	sandboxHome, workdir string,
	effectiveZone zone.Zone,
	outerOSSandboxActive bool,
	allowedLocalURL, proxyToken, authEnvName string,
	argv, childEnv []string,
) ([]string, []string, error) {
	adjustedArgv := slices.Clone(argv)
	adjustedEnv := slices.Clone(childEnv)
	// Always pass --skip-git-repo-check because isolated scratch dirs and ephemeral worktrees (.nerv/cells/*)
	// are not listed in a fresh disposable $HOME/.codex/config.toml [projects] trust table.
	if !slices.Contains(adjustedArgv, "--skip-git-repo-check") {
		adjustedArgv = append(adjustedArgv, "--skip-git-repo-check")
	}
	// macOS Seatbelt (`sandbox-exec`) forbids nested `sandbox_init` calls inside an already-sandboxed process.
	// When NERV's outer OS kernel sandbox is active, disable Codex's inner nested sandbox wrapper while keeping
	// NERV's outer kernel read/write/network Seatbelt/bwrap confinement strictly enforced.
	if outerOSSandboxActive && runtime.GOOS == "darwin" {
		for i := 0; i+1 < len(adjustedArgv); i++ {
			if adjustedArgv[i] == "--sandbox" && (adjustedArgv[i+1] == "read-only" || adjustedArgv[i+1] == "workspace-write") {
				adjustedArgv[i+1] = "danger-full-access"
			}
		}
	}
	baseURL := strings.TrimSpace(allowedLocalURL)
	if baseURL == "" {
		return adjustedArgv, adjustedEnv, nil
	}
	codexDir := filepath.Join(sandboxHome, ".codex")
	if err := os.MkdirAll(codexDir, 0o700); err != nil {
		return nil, nil, err
	}
	apiKeyVal := "nerv-local"
	switch {
	case strings.TrimSpace(proxyToken) != "":
		apiKeyVal = strings.TrimSpace(proxyToken)
	case strings.TrimSpace(authEnvName) != "":
		if v := strings.TrimSpace(os.Getenv(strings.TrimSpace(authEnvName))); v != "" {
			apiKeyVal = v
		}
	}
	cfgTOML := fmt.Sprintf("model_provider = \"nerv\"\n\n[model_providers.nerv]\nname = \"openai\"\nbase_url = %q\nwire_api = \"responses\"\nenv_key = \"NERV_CODEX_API_KEY\"\n", baseURL)
	if err := os.WriteFile(filepath.Join(codexDir, "config.toml"), []byte(cfgTOML), 0o600); err != nil {
		return nil, nil, err
	}
	adjustedEnv = append(adjustedEnv, "NERV_CODEX_API_KEY="+apiKeyVal)
	return adjustedArgv, adjustedEnv, nil
}

// PrepareAgyRuntime attaches the prompt cleanly to `--print=<prompt>` (avoiding `--print` consuming `--mode`)
// without copying any reusable host OAuth files or Keychain symlinks into `sandboxHome`.
func PrepareAgyRuntime(
	sandboxHome string,
	effectiveZone zone.Zone,
	outerOSSandboxActive bool,
	stdinText string,
	argv []string,
) (adjustedArgv []string, remainingStdin string, allowedReadSubpaths []string) {
	_ = sandboxHome
	_ = effectiveZone
	adjustedArgv = make([]string, 0, len(argv)+1)
	for _, a := range argv {
		if outerOSSandboxActive && runtime.GOOS == "darwin" && a == "--sandbox" {
			continue
		}
		adjustedArgv = append(adjustedArgv, a)
	}
	prompt := stdinText
	if strings.TrimSpace(prompt) == "" {
		prompt = " "
	} else if strings.HasPrefix(strings.TrimLeft(prompt, " \t"), "/") {
		// Prevent user text starting with `/...` from triggering slash command expansion while keeping `--mode plan` active.
		prompt = "\n" + prompt
	}
	if len(prompt) > maxAntigravityArgPromptLen {
		head := prompt[:32*1024]
		tail := prompt[len(prompt)-(maxAntigravityArgPromptLen-33*1024):]
		prompt = head + "\n...[middle conversation elided for CLI argv limit]...\n" + tail
	}
	adjustedArgv = append(adjustedArgv, "--print="+prompt)
	return adjustedArgv, "", nil
}

// PrepareAgyRuntimeForEndpoint configures a sandboxed `agy` invocation for `effectiveEP`:
//   - On `auth_mode = "gemini_oauth"` (`daily-cloudcode-pa.googleapis.com`), stages ONLY a short-lived,
//     refresh-token-stripped `access_token` inside `sandboxHome` plus a locked-down `--settings` file, and
//     strips `AGY_LLM_GATEWAY_*` so the single OS-sandboxed `agy` process speaks native CloudCode HTTPS
//     through NERV's `StartEndpointEgressProxy` (`CONNECT` tunnel) without any host subprocess!
//   - On all other endpoints (OpenAI-compatible or standard Gemini REST), preserves `AGY_LLM_GATEWAY_*`.
func PrepareAgyRuntimeForEndpoint(
	ctx context.Context,
	sandboxHome string,
	effectiveZone zone.Zone,
	effectiveEP zone.EndpointProfile,
	outerOSSandboxActive bool,
	stdinText string,
	argv, childEnv []string,
) (adjustedArgv []string, adjustedEnv []string, remainingStdin string, extraRedactSecret string, err error) {
	isPlanMode := false
	for i := 0; i+1 < len(argv); i++ {
		if argv[i] == "--mode" && argv[i+1] == "plan" {
			isPlanMode = true
			break
		}
	}
	effectiveStdin := stdinText
	if isPlanMode && isAntigravityOAuthEndpoint(effectiveEP) && strings.TrimSpace(effectiveStdin) != "" {
		effectiveStdin = effectiveStdin + "\n\n(Non-interactive headless consult: do not call ask_question, invoke_subagent, or run_command; answer directly from the context above.)"
	}
	baseArgv, remStdin, _ := PrepareAgyRuntime(sandboxHome, effectiveZone, outerOSSandboxActive, effectiveStdin, argv)
	adjustedEnv = slices.Clone(childEnv)
	if !isAntigravityOAuthEndpoint(effectiveEP) {
		return baseArgv, adjustedEnv, remStdin, "", nil
	}
	accessTok, settingsPath, stErr := stageEphemeralAntigravityOAuthWithMode(ctx, sandboxHome, effectiveEP, false, isPlanMode, nil)
	if stErr != nil {
		return nil, nil, "", "", stErr
	}
	adjustedEnv = stripAgyGatewayEnvVars(adjustedEnv)
	if strings.TrimSpace(settingsPath) != "" && len(baseArgv) > 0 {
		withSettings := make([]string, 0, len(baseArgv)+2)
		withSettings = append(withSettings, "--settings", settingsPath)
		withSettings = append(withSettings, baseArgv...)
		baseArgv = withSettings
	}
	return baseArgv, adjustedEnv, remStdin, accessTok, nil
}

// PrepareMagiRuntime wires NERV's authorized endpoint proxy via `-base-url` and run-scoped `MAGI_API_KEY`
// inside `sandboxHome` (`MAGI_CONFIG_DIR` / `MAGI_DATA_DIR` / `MAGI_SOCKET_DIR`) without copying or symlinking
// any reusable host OAuth files or Keychains into `sandboxHome`.
func PrepareMagiRuntime(
	sandboxHome string,
	effectiveZone zone.Zone,
	effectiveEP zone.EndpointProfile,
	allowedLocalURL, proxyToken string,
	argv, childEnv []string,
) (adjustedArgv []string, adjustedEnv []string, allowedReadSubpaths []string, err error) {
	return PrepareMagiRuntimeWithOptions(sandboxHome, effectiveZone, effectiveEP, false, false, allowedLocalURL, proxyToken, argv, childEnv)
}

// PrepareMagiRuntimeWithOptions configures `magi` inside `sandboxHome`:
//   - Disables nested `sandbox-exec` (`sandbox = "full"`) on macOS when NERV's outer OS Seatbelt sandbox is active,
//     preventing `sandbox_apply: Operation not permitted` inside `magi`'s bash tool while keeping NERV's outer Seatbelt active.
//   - When `nativeHarnessAuth` is true (`endpoint_profile == ""`), stages the operator's host `magi/config.toml` and
//     `plugin-data` into `sandboxHome` (scrubbed on exit) and grants read-only access to host `magi/plugins`.
func PrepareMagiRuntimeWithOptions(
	sandboxHome string,
	effectiveZone zone.Zone,
	effectiveEP zone.EndpointProfile,
	outerOSSandboxActive bool,
	nativeHarnessAuth bool,
	allowedLocalURL, proxyToken string,
	argv, childEnv []string,
) (adjustedArgv []string, adjustedEnv []string, allowedReadSubpaths []string, err error) {
	_ = effectiveZone
	adjustedArgv = slices.Clone(argv)
	adjustedEnv = slices.Clone(childEnv)
	isReadOnlyConsult := false
	for i := 0; i+1 < len(adjustedArgv); i++ {
		if adjustedArgv[i] == "-permission" && adjustedArgv[i+1] == "deny" {
			isReadOnlyConsult = true
			break
		}
	}
	if slices.Contains(adjustedArgv, "-daemon") && slices.Contains(adjustedArgv, "-client-owned") {
		rewritten := make([]string, 0, len(adjustedArgv)+4)
		for _, a := range adjustedArgv {
			if a == "-daemon" || a == "-client-owned" {
				continue
			}
			if outerOSSandboxActive && runtime.GOOS == "darwin" && a == "standard" {
				// Avoid `-profile standard` forcing workspace sandbox when outer macOS Seatbelt is already active.
				rewritten = append(rewritten, "yolo")
				continue
			}
			rewritten = append(rewritten, a)
		}
		rewritten = append([]string{"-p", "-", "-output", "json", "-permission", "allow"}, rewritten...)
		adjustedArgv = rewritten
	}
	if strings.TrimSpace(sandboxHome) != "" {
		cfgDir := filepath.Join(sandboxHome, ".magi-cfg")
		dataDir := filepath.Join(sandboxHome, ".magi-data")
		if mkErr := os.MkdirAll(cfgDir, 0o700); mkErr != nil {
			return nil, nil, nil, fmt.Errorf("create magi sandbox config dir: %w", mkErr)
		}
		if mkErr := os.MkdirAll(dataDir, 0o700); mkErr != nil {
			return nil, nil, nil, fmt.Errorf("create magi sandbox data dir: %w", mkErr)
		}
		var baseCfg string
		if nativeHarnessAuth {
			baseCfg = readHostMagiConfigTOML()
			stageHostMagiPluginsAndData(cfgDir, dataDir, &adjustedEnv, &allowedReadSubpaths)
		}
		cfgContent := buildMagiSandboxConfigTOML(baseCfg, outerOSSandboxActive && runtime.GOOS == "darwin", isReadOnlyConsult)
		if cfgContent != "" {
			if wErr := os.WriteFile(filepath.Join(cfgDir, "config.toml"), []byte(cfgContent), 0o600); wErr != nil {
				return nil, nil, nil, fmt.Errorf("write magi config.toml: %w", wErr)
			}
		}
		if isReadOnlyConsult {
			adjustedEnv = append(adjustedEnv, "MAGI_WORKFLOW=false")
		}
		adjustedEnv = append(adjustedEnv,
			"MAGI_CONFIG_DIR="+cfgDir,
			"MAGI_SOCKET_DIR="+cfgDir,
			"MAGI_DATA_DIR="+dataDir,
		)
	}
	if strings.TrimSpace(allowedLocalURL) != "" && (strings.TrimSpace(proxyToken) != "" || strings.TrimSpace(effectiveEP.BaseURL) != "") {
		adjustedArgv = append(adjustedArgv, "-base-url", strings.TrimSpace(allowedLocalURL))
		apiKey := "nerv-local"
		if strings.TrimSpace(proxyToken) != "" {
			apiKey = strings.TrimSpace(proxyToken)
		}
		adjustedEnv = append(adjustedEnv, "MAGI_API_KEY="+apiKey)
	}
	return adjustedArgv, adjustedEnv, allowedReadSubpaths, nil
}

func readHostMagiConfigTOML() string {
	var candidates []string
	if ucd, err := os.UserConfigDir(); err == nil && ucd != "" {
		candidates = append(candidates, filepath.Join(ucd, "magi", "config.toml"))
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		candidates = append(candidates, filepath.Join(home, ".config", "magi", "config.toml"))
	}
	for _, p := range candidates {
		if raw, err := os.ReadFile(p); err == nil && len(raw) > 0 {
			return string(raw)
		}
	}
	return ""
}

func stageHostMagiPluginsAndData(cfgDir, dataDir string, adjustedEnv, allowedReadSubpaths *[]string) {
	var roots []string
	if ucd, err := os.UserConfigDir(); err == nil && ucd != "" {
		roots = append(roots, filepath.Join(ucd, "magi"))
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		roots = append(roots,
			filepath.Join(home, ".config", "magi"),
			filepath.Join(home, ".local", "share", "magi"),
		)
	}
	for _, root := range roots {
		pd := filepath.Join(root, "plugin-data")
		if entries, err := os.ReadDir(pd); err == nil {
			for _, dst := range []string{filepath.Join(cfgDir, "plugin-data"), filepath.Join(dataDir, "plugin-data")} {
				_ = os.MkdirAll(dst, 0o700)
				for _, ent := range entries {
					if ent.IsDir() {
						continue
					}
					if b, rErr := os.ReadFile(filepath.Join(pd, ent.Name())); rErr == nil {
						_ = os.WriteFile(filepath.Join(dst, ent.Name()), b, 0o600)
					}
				}
			}
		}
		plugDir := filepath.Join(root, "plugins")
		if st, err := os.Stat(plugDir); err == nil && st.IsDir() {
			*allowedReadSubpaths = append(*allowedReadSubpaths, plugDir)
			*adjustedEnv = append(*adjustedEnv, "MAGI_PLUGINS="+plugDir)
		}
	}
}

func buildMagiSandboxConfigTOML(baseTOML string, disableNestedSandbox, disableCouncil bool) string {
	var topLines []string
	if disableNestedSandbox {
		topLines = append(topLines, `sandbox = "full"`)
	}
	var filtered []string
	inCouncil := false
	hasCouncil := false
	for _, line := range strings.Split(baseTOML, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			inCouncil = trimmed == "[council]"
			if inCouncil {
				hasCouncil = true
				filtered = append(filtered, line)
				if disableCouncil {
					filtered = append(filtered, "enabled = false")
				}
				continue
			}
		}
		if inCouncil && disableCouncil {
			key, _, hasEq := strings.Cut(trimmed, "=")
			if hasEq && strings.TrimSpace(key) == "enabled" {
				continue
			}
		}
		if disableNestedSandbox && !strings.HasPrefix(trimmed, "#") && !strings.HasPrefix(trimmed, "[") {
			key, _, hasEq := strings.Cut(trimmed, "=")
			if hasEq && strings.TrimSpace(key) == "sandbox" {
				continue
			}
		}
		filtered = append(filtered, line)
	}
	body := strings.TrimSpace(strings.Join(filtered, "\n"))
	var out strings.Builder
	for _, tl := range topLines {
		out.WriteString(tl)
		out.WriteByte('\n')
	}
	if body != "" {
		if out.Len() > 0 {
			out.WriteByte('\n')
		}
		out.WriteString(body)
		out.WriteByte('\n')
	}
	if disableCouncil && !hasCouncil {
		if out.Len() > 0 {
			out.WriteByte('\n')
		}
		out.WriteString("[council]\nenabled = false\n")
	}
	return out.String()
}

// StageNativeHarnessCredentials copies only the active harness's own local config/auth files into `sandboxHome`
// (`0600`, scrubbed on exit) when a `secure`-zone Seat runs without a NERV `endpoint_profile`, allowing the CLI
// to use its native host login/config without exposing other harnesses' or cloud/SSH secrets.
func StageNativeHarnessCredentials(harness, sandboxHome string) (allowHostKeychain bool) {
	if strings.TrimSpace(sandboxHome) == "" {
		return false
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return false
	}
	copyFile0600 := func(src, dst string) {
		raw, rErr := os.ReadFile(src)
		if rErr != nil {
			return
		}
		if os.MkdirAll(filepath.Dir(dst), 0o700) == nil {
			_ = os.WriteFile(dst, raw, 0o600)
		}
	}
	switch harness {
	case "codex":
		copyFile0600(filepath.Join(home, ".codex", "config.toml"), filepath.Join(sandboxHome, ".codex", "config.toml"))
		copyFile0600(filepath.Join(home, ".codex", "auth.json"), filepath.Join(sandboxHome, ".codex", "auth.json"))
	case "claude":
		copyFile0600(filepath.Join(home, ".claude.json"), filepath.Join(sandboxHome, ".claude.json"))
		copyFile0600(filepath.Join(home, ".claude", "settings.json"), filepath.Join(sandboxHome, ".claude", "settings.json"))
		copyFile0600(filepath.Join(home, ".claude", ".credentials.json"), filepath.Join(sandboxHome, ".claude", ".credentials.json"))
		if runtime.GOOS == "darwin" {
			return true
		}
	case "opencode":
		copyFile0600(filepath.Join(home, ".local", "share", "opencode", "auth.json"), filepath.Join(sandboxHome, ".local", "share", "opencode", "auth.json"))
		copyFile0600(filepath.Join(home, ".config", "opencode", "opencode.json"), filepath.Join(sandboxHome, ".config", "opencode", "opencode.json"))
		copyFile0600(filepath.Join(home, ".config", "opencode", "opencode.jsonc"), filepath.Join(sandboxHome, ".config", "opencode", "opencode.jsonc"))
	}
	return false
}

// NormalizeHarnessOutput extracts clean assistant text and token counts from each native CLI's
// JSON / JSONL wire output, falling back unchanged to trimmed stdout when plain text or raw schema JSON.
func NormalizeHarnessOutput(harness, raw string, stripCodeFence bool) (string, int) {
	switch harness {
	case "opencode":
		return NormalizeOpenCodeOutput(raw, stripCodeFence)
	case "codex":
		return NormalizeCodexOutput(raw, stripCodeFence)
	case "agy":
		return NormalizeAgyOutput(raw, stripCodeFence)
	case "magi":
		return NormalizeMagiOutput(raw, stripCodeFence)
	default:
		text := strings.TrimSpace(raw)
		if stripCodeFence {
			text = unwrapMarkdownFence(text)
		}
		return text, 0
	}
}

// NormalizeCodexOutput extracts `agent_message` text and `turn.completed` token usage from `codex exec --json`.
func NormalizeCodexOutput(raw string, stripCodeFence bool) (string, int) {
	var messages []string
	var totalTokens int
	sawCodexEvent := false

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
		if ev.Type == "item.completed" && ev.Item.Type == "agent_message" && strings.TrimSpace(ev.Item.Text) != "" {
			messages = append(messages, strings.TrimSpace(ev.Item.Text))
		}
		if ev.Type == "turn.completed" {
			totalTokens += ev.Usage.InputTokens + ev.Usage.OutputTokens
		}
	}
	var text string
	if len(messages) > 0 {
		text = strings.Join(messages, "\n")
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
			if json.Unmarshal(ev.Data, &pd) == nil && pd.Role == "assistant" && pd.Part.Kind == "text" && strings.TrimSpace(pd.Part.Text) != "" {
				parts = append(parts, strings.TrimSpace(pd.Part.Text))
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
		text = strings.Join(parts, "\n")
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
	switch harness {
	case "magi":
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
	case "agy":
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
	case "codex":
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
	return ""
}

// ExtractNativeSessionID extracts the underlying CLI harness's native conversation/session identifier
// from structured JSON / JSONL stdout so subsequent turns in the same NERV `(zone, seat, session)` can
// pass `--conversation` (`agy`) or `-session` (`magi`) against the isolated session home directory.
func ExtractNativeSessionID(harness, rawStdout string) string {
	switch harness {
	case "agy":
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
	case "magi":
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
	case "codex":
		sc := bufio.NewScanner(strings.NewReader(rawStdout))
		sc.Buffer(make([]byte, 64*1024), 2*1024*1024)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if !strings.HasPrefix(line, "{") {
				continue
			}
			var ev struct {
				Type     string `json:"type"`
				ThreadID string `json:"thread_id"`
			}
			if json.Unmarshal([]byte(line), &ev) == nil && ev.Type == "thread.started" && strings.TrimSpace(ev.ThreadID) != "" {
				return strings.TrimSpace(ev.ThreadID)
			}
		}
	}
	return ""
}

// InjectNativeResumeArg attaches the native resume flag (`--conversation` for `agy`, `-session` for `magi`)
// when resuming a previously persisted NERV session inside its dedicated sessionHome directory.
func InjectNativeResumeArg(harness string, argv []string, nativeSessionID string) ([]string, bool) {
	id := strings.TrimSpace(nativeSessionID)
	if id == "" || ValidateModelName(id) != nil {
		return argv, false
	}
	switch harness {
	case "agy":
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
	case "magi":
		if slices.Contains(argv, "-session") {
			return argv, false
		}
		out := make([]string, 0, len(argv)+2)
		out = append(out, "-session", id)
		out = append(out, argv...)
		return out, true
	default:
		return argv, false
	}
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
