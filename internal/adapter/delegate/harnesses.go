package delegate

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/zone"
)

// PrepareCodexRuntime writes a disposable per-run `$HOME/.codex/config.toml` (and stages `~/.codex/auth.json`
// for secure-zone OAuth setups when `authEnvName` is unset) inside `sandboxHome`, keeping host `~/.codex` untouched.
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
	codexDir := filepath.Join(sandboxHome, ".codex")
	stagedOAuth := false
	if effectiveZone == zone.Secure && strings.TrimSpace(authEnvName) == "" {
		if hostHome, hErr := os.UserHomeDir(); hErr == nil && strings.TrimSpace(hostHome) != "" {
			if rawAuth, rErr := os.ReadFile(filepath.Join(hostHome, ".codex", "auth.json")); rErr == nil && len(rawAuth) > 0 {
				if err := os.MkdirAll(codexDir, 0o700); err == nil {
					if os.WriteFile(filepath.Join(codexDir, "auth.json"), rawAuth, 0o600) == nil {
						stagedOAuth = true
					}
				}
			}
		}
	}
	baseURL := strings.TrimSpace(allowedLocalURL)
	if baseURL == "" {
		return adjustedArgv, adjustedEnv, nil
	}
	if err := os.MkdirAll(codexDir, 0o700); err != nil {
		return nil, nil, err
	}
	if stagedOAuth && strings.TrimSpace(authEnvName) == "" {
		cfgTOML := fmt.Sprintf("model_provider = \"nerv\"\n\n[model_providers.nerv]\nname = \"openai\"\nbase_url = %q\nwire_api = \"responses\"\nrequires_openai_auth = true\n", baseURL)
		if err := os.WriteFile(filepath.Join(codexDir, "config.toml"), []byte(cfgTOML), 0o600); err != nil {
			return nil, nil, err
		}
		return adjustedArgv, adjustedEnv, nil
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
// and stages read-only Gemini/Antigravity sign-in state inside `sandboxHome` for secure-zone invocations
// so `agy` never opens an interactive OAuth browser window.
func PrepareAgyRuntime(
	sandboxHome string,
	effectiveZone zone.Zone,
	outerOSSandboxActive bool,
	stdinText string,
	argv []string,
) (adjustedArgv []string, remainingStdin string, allowedReadSubpaths []string) {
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
	}
	adjustedArgv = append(adjustedArgv, "--print="+prompt)
	if effectiveZone == zone.Secure {
		allowedReadSubpaths = stageHostGeminiAuth(sandboxHome)
	}
	return adjustedArgv, "", allowedReadSubpaths
}

// PrepareMagiRuntime wires explicit loopback OpenAI-compatible endpoints via `-base-url` when configured,
// or stages read-only Magi plugin/keychain state inside `sandboxHome` for secure-zone native backend plugins.
func PrepareMagiRuntime(
	sandboxHome string,
	effectiveZone zone.Zone,
	effectiveEP zone.EndpointProfile,
	allowedLocalURL, proxyToken string,
	argv, childEnv []string,
) (adjustedArgv []string, adjustedEnv []string, allowedReadSubpaths []string) {
	adjustedArgv = slices.Clone(argv)
	adjustedEnv = slices.Clone(childEnv)
	if strings.TrimSpace(allowedLocalURL) != "" && isLoopbackHost(effectiveEP.BaseURL) {
		adjustedArgv = append(adjustedArgv, "-base-url", strings.TrimSpace(allowedLocalURL))
		apiKey := "nerv-local"
		if strings.TrimSpace(proxyToken) != "" {
			apiKey = strings.TrimSpace(proxyToken)
		}
		adjustedEnv = append(adjustedEnv, "MAGI_API_KEY="+apiKey)
		return adjustedArgv, adjustedEnv, nil
	}
	if effectiveZone == zone.Secure {
		allowedReadSubpaths = stageHostMagiAndGeminiAuth(sandboxHome)
	}
	return adjustedArgv, adjustedEnv, allowedReadSubpaths
}

func stageHostGeminiAuth(sandboxHome string) []string {
	hostHome, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(hostHome) == "" {
		return nil
	}
	var readSubpaths []string
	copySmallFile := func(rel string) {
		src := filepath.Join(hostHome, filepath.FromSlash(rel))
		data, rErr := os.ReadFile(src)
		if rErr != nil {
			return
		}
		dst := filepath.Join(sandboxHome, filepath.FromSlash(rel))
		_ = os.MkdirAll(filepath.Dir(dst), 0o700)
		_ = os.WriteFile(dst, data, 0o600)
	}
	linkReadSubpath := func(rel string) {
		src := filepath.Join(hostHome, filepath.FromSlash(rel))
		if _, stErr := os.Stat(src); stErr != nil {
			return
		}
		dst := filepath.Join(sandboxHome, filepath.FromSlash(rel))
		_ = os.MkdirAll(filepath.Dir(dst), 0o700)
		if os.Symlink(src, dst) == nil {
			readSubpaths = append(readSubpaths, evalOrAbs(src))
		}
	}
	for _, rel := range []string{
		".gemini/oauth_creds.json",
		".gemini/google_accounts.json",
		".gemini/state.json",
		".gemini/installation_id",
		".gemini/settings.json",
		".gemini/antigravity-cli/jetski_state.pbtxt",
		".gemini/antigravity-cli/installation_id",
		".gemini/antigravity-cli/settings.json",
	} {
		copySmallFile(rel)
	}
	linkReadSubpath("Library/Keychains")
	linkReadSubpath("Library/Application Support/Antigravity")
	return readSubpaths
}

func stageHostMagiAndGeminiAuth(sandboxHome string) []string {
	subpaths := stageHostGeminiAuth(sandboxHome)
	hostHome, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(hostHome) == "" {
		return subpaths
	}
	copySmallFile := func(rel string) {
		src := filepath.Join(hostHome, filepath.FromSlash(rel))
		data, rErr := os.ReadFile(src)
		if rErr != nil {
			return
		}
		dst := filepath.Join(sandboxHome, filepath.FromSlash(rel))
		_ = os.MkdirAll(filepath.Dir(dst), 0o700)
		_ = os.WriteFile(dst, data, 0o600)
	}
	linkReadSubpath := func(rel string) {
		src := filepath.Join(hostHome, filepath.FromSlash(rel))
		if _, stErr := os.Stat(src); stErr != nil {
			return
		}
		dst := filepath.Join(sandboxHome, filepath.FromSlash(rel))
		_ = os.MkdirAll(filepath.Dir(dst), 0o700)
		if os.Symlink(src, dst) == nil {
			subpaths = append(subpaths, evalOrAbs(src))
		}
	}
	if rawCfg, rErr := os.ReadFile(filepath.Join(hostHome, "Library", "Application Support", "magi", "config.toml")); rErr == nil {
		dstCfg := filepath.Join(sandboxHome, "Library", "Application Support", "magi", "config.toml")
		_ = os.MkdirAll(filepath.Dir(dstCfg), 0o700)
		patched := string(rawCfg) + "\n[plugins.engram]\nenabled = false\n"
		_ = os.WriteFile(dstCfg, []byte(patched), 0o600)
	}
	copySmallFile(".claude.json")
	copySmallFile(".claude/settings.json")
	copySmallFile(".codex/auth.json")
	copySmallFile(".codex/config.toml")
	_ = os.MkdirAll(filepath.Join(sandboxHome, ".claude"), 0o700)
	_ = os.MkdirAll(filepath.Join(sandboxHome, ".codex"), 0o700)
	pluginDataSrc := filepath.Join(hostHome, "Library", "Application Support", "magi", "plugin-data")
	if entries, dErr := os.ReadDir(pluginDataSrc); dErr == nil {
		pluginDataDst := filepath.Join(sandboxHome, "Library", "Application Support", "magi", "plugin-data")
		_ = os.MkdirAll(pluginDataDst, 0o700)
		for _, ent := range entries {
			if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".json") {
				continue
			}
			if raw, rErr := os.ReadFile(filepath.Join(pluginDataSrc, ent.Name())); rErr == nil {
				_ = os.WriteFile(filepath.Join(pluginDataDst, ent.Name()), raw, 0o600)
			}
		}
	}
	linkReadSubpath("Library/Application Support/magi/plugins")
	linkReadSubpath("Library/Application Support/magi/plugins-embedded")
	return subpaths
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
