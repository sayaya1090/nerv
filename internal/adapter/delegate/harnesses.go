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
		if isReadOnlyConsult {
			// In read-only Consult/Verify (`-permission deny`), tools are disabled and NERV owns verification;
			// disable the multi-round council gate and workflow pipeline so single-turn consults complete cleanly.
			const consultCfg = "[council]\nenabled = false\n"
			if wErr := os.WriteFile(filepath.Join(cfgDir, "config.toml"), []byte(consultCfg), 0o600); wErr != nil {
				return nil, nil, nil, fmt.Errorf("write magi consult config.toml: %w", wErr)
			}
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
	return adjustedArgv, adjustedEnv, nil, nil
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
