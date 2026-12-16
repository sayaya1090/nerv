package delegate

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/pelletier/go-toml/v2"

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
		if resumeIdx := slices.Index(adjustedArgv, "resume"); resumeIdx > 0 {
			withFlag := make([]string, 0, len(adjustedArgv)+1)
			withFlag = append(withFlag, adjustedArgv[:resumeIdx]...)
			withFlag = append(withFlag, "--skip-git-repo-check")
			withFlag = append(withFlag, adjustedArgv[resumeIdx:]...)
			adjustedArgv = withFlag
		} else {
			adjustedArgv = append(adjustedArgv, "--skip-git-repo-check")
		}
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

// Headless consultation has no operator available to approve a shell command.
const headlessConsultGuidance = "\n\n[Read-only consultation] Answer the question directly from the conversation and available context. Do not run commands, delegate tasks, or request interactive approval. If progress cannot be verified, state what is known and what information is missing."

func agyPlanMode(argv []string) bool {
	for i := 0; i+1 < len(argv); i++ {
		if argv[i] == "--mode" && argv[i+1] == "plan" {
			return true
		}
	}
	return false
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
	if agyPlanMode(argv) && strings.TrimSpace(prompt) != "" {
		prompt += headlessConsultGuidance
	}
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
	isPlanMode := agyPlanMode(argv)
	baseArgv, remStdin, _ := PrepareAgyRuntime(sandboxHome, effectiveZone, outerOSSandboxActive, stdinText, argv)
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
	return PrepareMagiRuntimeForMode(
		sandboxHome,
		effectiveZone,
		effectiveEP,
		outerOSSandboxActive,
		nativeHarnessAuth,
		false,
		allowedLocalURL,
		proxyToken,
		argv,
		childEnv,
	)
}

// PrepareMagiRuntimeForMode configures `magi` inside `sandboxHome` with an explicit `readOnly`
// signal (in addition to `-permission deny` detection) so read-only Consult / Agent Dock turns
// unconditionally disable council, workflow, write tools, and headless `ask_user`.
func PrepareMagiRuntimeForMode(
	sandboxHome string,
	effectiveZone zone.Zone,
	effectiveEP zone.EndpointProfile,
	outerOSSandboxActive bool,
	nativeHarnessAuth bool,
	readOnly bool,
	allowedLocalURL, proxyToken string,
	argv, childEnv []string,
) (adjustedArgv []string, adjustedEnv []string, allowedReadSubpaths []string, err error) {
	adjustedArgv = slices.Clone(argv)
	adjustedEnv = slices.Clone(childEnv)
	isReadOnlyConsult := readOnly
	for i := 0; i+1 < len(adjustedArgv); i++ {
		if adjustedArgv[i] == "-permission" && adjustedArgv[i+1] == "deny" {
			isReadOnlyConsult = true
			if outerOSSandboxActive {
				// Outer OS Seatbelt / bwrap already enforces read-only confinement on Workdir at the kernel level,
				// while config.toml `deny` blocks file-edit tools cleanly. Allow read/inspect tools (`bash`, `explore`, etc.)!
				adjustedArgv[i+1] = "allow"
			}
			break
		}
	}
	if isReadOnlyConsult && outerOSSandboxActive {
		for i := 0; i+1 < len(adjustedArgv); i++ {
			if adjustedArgv[i] == "-profile" && adjustedArgv[i+1] == "safe" {
				adjustedArgv[i+1] = "yolo"
				break
			}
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
	var providerPlugin, backendModel string
	if nativeHarnessAuth {
		adjustedArgv, providerPlugin, backendModel = extractAndRewriteMagiModelArg(adjustedArgv)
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
		cfgContent := buildMagiSandboxConfigTOMLWithOptions(
			baseCfg,
			outerOSSandboxActive && runtime.GOOS == "darwin",
			isReadOnlyConsult,
			isReadOnlyConsult && outerOSSandboxActive,
			providerPlugin,
			backendModel,
			nervMagiDisabledTools(effectiveZone, isReadOnlyConsult),
		)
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
					// Routine observations and approvals belong to this session.
					// Never seed or overwrite them from the operator's store.
					if !ent.Type().IsRegular() || strings.HasPrefix(strings.ToLower(ent.Name()), "dummy-plug.json") {
						continue
					}
					if b, rErr := os.ReadFile(filepath.Join(pd, ent.Name())); rErr == nil {
						b = sanitizeMagiShimPluginStore(ent.Name(), b)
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

func sanitizeMagiShimPluginStore(fileName string, raw []byte) []byte {
	switch fileName {
	case "claudecode.json", "codex.json", "antigravity.json":
	default:
		return raw
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil || m == nil {
		return raw
	}
	// Strip persisted shim ports and backend overrides so each isolated one-shot run binds its own
	// ephemeral loopback port and obeys the sandbox config.toml [plugins.<name>] directives.
	delete(m, "shim_port")
	delete(m, "port")
	delete(m, "enabled")
	delete(m, "defer_to_claude")
	delete(m, "model")
	cleaned, err := json.Marshal(m)
	if err != nil {
		return raw
	}
	return cleaned
}

func parseMagiModelSelection(rawModel string) (providerPlugin string, backendModel string) {
	trimmed := strings.TrimSpace(rawModel)
	if trimmed == "" {
		return "", ""
	}
	if prefix, rest, ok := strings.Cut(trimmed, "/"); ok {
		cleanRest := strings.TrimSpace(rest)
		switch strings.ToLower(strings.TrimSpace(prefix)) {
		case "claudecode", "claude":
			return "claudecode", cleanRest
		case "codex":
			return "codex", cleanRest
		case "antigravity", "agy":
			return "antigravity", cleanRest
		case "default", "ollama":
			return "default", cleanRest
		}
	}
	lower := strings.ToLower(trimmed)
	switch lower {
	case "claudecode", "claude":
		return "claudecode", ""
	case "codex", "codex-default":
		return "codex", ""
	case "antigravity", "agy":
		return "antigravity", ""
	case "default", "ollama":
		return "default", ""
	case "opus", "sonnet", "haiku":
		return "claudecode", trimmed
	}
	if strings.HasPrefix(lower, "claude-") {
		return "claudecode", trimmed
	}
	return "", trimmed
}

func extractAndRewriteMagiModelArg(argv []string) (rewritten []string, providerPlugin string, backendModel string) {
	rewritten = make([]string, 0, len(argv))
	for i := 0; i < len(argv); i++ {
		if (argv[i] == "-model" || argv[i] == "--model") && i+1 < len(argv) {
			prov, mod := parseMagiModelSelection(argv[i+1])
			if prov != "" {
				providerPlugin = prov
				backendModel = mod
				if mod != "" {
					rewritten = append(rewritten, argv[i], mod)
				}
				i++
				continue
			}
		}
		rewritten = append(rewritten, argv[i])
	}
	return rewritten, providerPlugin, backendModel
}

func nervMagiDisabledTools(effectiveZone zone.Zone, isReadOnlyConsult bool) []string {
	tools := []string{"todowrite", "schedule", "label", "mermaid"}
	if isReadOnlyConsult {
		tools = append(tools, "write", "edit", "multiedit", "coding_task", "ask_user")
	}
	if effectiveZone == zone.Secure {
		tools = append(tools, "webfetch", "websearch")
	}
	return tools
}

func mergeDisabledTools(existing, extra []string) []string {
	seen := make(map[string]struct{}, len(existing)+len(extra))
	out := make([]string, 0, len(existing)+len(extra))
	for _, list := range [][]string{existing, extra} {
		for _, item := range list {
			trimmed := strings.TrimSpace(item)
			if trimmed == "" {
				continue
			}
			key := strings.ToLower(trimmed)
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			out = append(out, trimmed)
		}
	}
	return out
}

// parseBaseTOMLDisabledTools extracts top-level `disabled_tools` from a host Magi config.toml
// using go-toml/v2 so quotes, escapes, inline comments, and multi-line arrays are handled per spec.
func parseBaseTOMLDisabledTools(baseTOML string) []string {
	if strings.TrimSpace(baseTOML) == "" {
		return nil
	}
	var doc struct {
		DisabledTools []string `toml:"disabled_tools"`
	}
	if err := toml.Unmarshal([]byte(baseTOML), &doc); err != nil {
		return nil
	}
	return doc.DisabledTools
}

func isCompleteTOMLDisabledToolsAssignment(rawVal string) bool {
	var probe struct {
		DisabledTools []string `toml:"disabled_tools"`
	}
	return toml.Unmarshal([]byte("disabled_tools = "+rawVal), &probe) == nil
}

func formatTOMLStringArray(items []string) string {
	parts := make([]string, len(items))
	for i, item := range items {
		parts[i] = fmt.Sprintf("%q", item)
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

func buildMagiSandboxConfigTOML(baseTOML string, disableNestedSandbox, disableCouncil bool) string {
	return buildMagiSandboxConfigTOMLWithProvider(baseTOML, disableNestedSandbox, disableCouncil, "", "")
}

func buildMagiSandboxConfigTOMLWithProvider(baseTOML string, disableNestedSandbox, disableCouncil bool, providerPlugin, backendModel string) string {
	return buildMagiSandboxConfigTOMLWithOptions(baseTOML, disableNestedSandbox, disableCouncil, false, providerPlugin, backendModel, nervMagiDisabledTools("", disableCouncil))
}

// parseTOMLSectionHeader normalizes a TOML table/array-of-tables header line
// (stripping trailing `# ...` comments and inner whitespace), returning "" if not a header.
func parseTOMLSectionHeader(trimmed string) string {
	if !strings.HasPrefix(trimmed, "[") {
		return ""
	}
	// Strip trailing inline comment outside quotes.
	noComment := trimmed
	inDouble, inSingle := false, false
	for i := 0; i < len(trimmed); i++ {
		ch := trimmed[i]
		if ch == '"' && !inSingle && (i == 0 || trimmed[i-1] != '\\') {
			inDouble = !inDouble
		} else if ch == '\'' && !inDouble {
			inSingle = !inSingle
		} else if ch == '#' && !inDouble && !inSingle {
			noComment = strings.TrimSpace(trimmed[:i])
			break
		}
	}
	if strings.HasPrefix(noComment, "[[") && strings.HasSuffix(noComment, "]]") {
		inner := strings.TrimSpace(noComment[2 : len(noComment)-2])
		if inner == "" {
			return ""
		}
		return "[[" + inner + "]]"
	}
	if strings.HasPrefix(noComment, "[") && strings.HasSuffix(noComment, "]") {
		inner := strings.TrimSpace(noComment[1 : len(noComment)-1])
		if inner == "" {
			return ""
		}
		return "[" + inner + "]"
	}
	return ""
}

func isCouncilTOMLSection(sec string) bool {
	if sec == "[council]" {
		return true
	}
	if strings.HasPrefix(sec, "[council.") && strings.HasSuffix(sec, "]") {
		return true
	}
	if strings.HasPrefix(sec, "[[council.") && strings.HasSuffix(sec, "]]") {
		return true
	}
	return false
}

func buildMagiSandboxConfigTOMLWithOptions(baseTOML string, disableNestedSandbox, disableCouncil, denyWriteTools bool, providerPlugin, backendModel string, disabledTools []string) string {
	var topLines []string
	if disableNestedSandbox {
		topLines = append(topLines, `sandbox = "full"`)
	}
	if denyWriteTools {
		topLines = append(topLines, `deny = ["Write(*)", "Edit(*)", "MultiEdit(*)", "CodingTask(*)"]`)
	}
	if providerPlugin != "" && backendModel != "" {
		topLines = append(topLines, fmt.Sprintf("model = %q", backendModel))
	}
	var filtered []string
	var existingDisabled []string
	if len(disabledTools) > 0 {
		existingDisabled = parseBaseTOMLDisabledTools(baseTOML)
	}
	inDisabledToolsArray := false
	var disabledToolsBuf strings.Builder
	currentSection := ""
	shouldSkipSection := func(sec string) bool {
		if disableCouncil && isCouncilTOMLSection(sec) {
			return true
		}
		if providerPlugin != "" {
			switch sec {
			case "[plugins.claudecode]", "[plugins.codex]", "[plugins.antigravity]":
				return true
			}
		} else if disableNestedSandbox && sec == "[plugins.antigravity]" {
			// `antigravity` shim invokes `agy --sandbox` which fails nested inside macOS Seatbelt.
			return true
		}
		return false
	}
	for _, line := range strings.Split(baseTOML, "\n") {
		trimmed := strings.TrimSpace(line)
		if inDisabledToolsArray {
			disabledToolsBuf.WriteByte('\n')
			disabledToolsBuf.WriteString(line)
			if isCompleteTOMLDisabledToolsAssignment(disabledToolsBuf.String()) {
				disabledToolsBuf.Reset()
				inDisabledToolsArray = false
			}
			continue
		}
		if sec := parseTOMLSectionHeader(trimmed); sec != "" {
			currentSection = sec
			if shouldSkipSection(currentSection) {
				continue
			}
		}
		if shouldSkipSection(currentSection) {
			continue
		}
		if currentSection == "" && !strings.HasPrefix(trimmed, "#") && !strings.HasPrefix(trimmed, "[") {
			key, val, hasEq := strings.Cut(trimmed, "=")
			if hasEq {
				cleanKey := strings.TrimSpace(key)
				if disableNestedSandbox && cleanKey == "sandbox" {
					continue
				}
				if denyWriteTools && cleanKey == "deny" {
					continue
				}
				if providerPlugin != "" && cleanKey == "model" {
					continue
				}
				if len(disabledTools) > 0 && cleanKey == "disabled_tools" {
					if !isCompleteTOMLDisabledToolsAssignment(val) {
						inDisabledToolsArray = true
						disabledToolsBuf.Reset()
						disabledToolsBuf.WriteString(val)
					}
					continue
				}
			}
		}
		filtered = append(filtered, line)
	}
	if len(disabledTools) > 0 {
		merged := mergeDisabledTools(existingDisabled, disabledTools)
		if len(merged) > 0 {
			topLines = append(topLines, "disabled_tools = "+formatTOMLStringArray(merged))
		}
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
	if disableCouncil {
		if out.Len() > 0 {
			out.WriteByte('\n')
		}
		out.WriteString("[council]\nenabled = false\n")
	}
	appendSection := func(block string) {
		if out.Len() > 0 {
			out.WriteByte('\n')
		}
		out.WriteString(block)
	}
	switch providerPlugin {
	case "claudecode":
		var cb strings.Builder
		cb.WriteString("[plugins.claudecode]\nenabled = true\n")
		if backendModel != "" {
			fmt.Fprintf(&cb, "model = %q\n", backendModel)
		}
		cb.WriteString("\n[plugins.codex]\nenabled = false\ndefer_to_claude = true\n\n[plugins.antigravity]\nenabled = false\ndefer_to_claude = true\n")
		appendSection(cb.String())
	case "codex":
		var cb strings.Builder
		cb.WriteString("[plugins.codex]\nenabled = true\ndefer_to_claude = false\n")
		if backendModel != "" {
			fmt.Fprintf(&cb, "model = %q\n", backendModel)
		}
		cb.WriteString("\n[plugins.claudecode]\nenabled = false\n\n[plugins.antigravity]\nenabled = false\n")
		appendSection(cb.String())
	case "antigravity":
		var cb strings.Builder
		cb.WriteString("[plugins.antigravity]\nenabled = true\ndefer_to_claude = false\n")
		if backendModel != "" {
			fmt.Fprintf(&cb, "model = %q\n", backendModel)
		}
		cb.WriteString("\n[plugins.claudecode]\nenabled = false\n\n[plugins.codex]\nenabled = false\n")
		appendSection(cb.String())
	case "default":
		appendSection("[plugins.claudecode]\nenabled = false\n\n[plugins.codex]\nenabled = false\n\n[plugins.antigravity]\nenabled = false\n")
	default:
		if disableNestedSandbox {
			appendSection("[plugins.antigravity]\nenabled = false\n")
		}
	}
	return out.String()
}

// nativeCredentialSyncState tracks SHA-256 content hashes of staged files and ephemeral keychain secrets
// so pre-turn resynchronization skips redundant writes when host credentials have not changed.
type nativeCredentialSyncState struct {
	mu              sync.Mutex
	fileHashes      map[string][32]byte
	keychainHash    [32]byte
	hasKeychainHash bool
}

func newNativeCredentialSyncState() *nativeCredentialSyncState {
	return &nativeCredentialSyncState{
		fileHashes: make(map[string][32]byte),
	}
}

var (
	userHomeDirForCredSync                = os.UserHomeDir
	readHostClaudeKeychainSecretFunc      = readHostClaudeKeychainSecret
	writeEphemeralClaudeKeychainSecretFn  = writeEphemeralClaudeKeychainSecret
	enableKeychainSyncForPlatform         = func() bool { return runtime.GOOS == "darwin" }
)

// StageNativeHarnessCredentials copies only the active harness's own local config/auth files into `sandboxHome`
// (`0600`, scrubbed on exit) when a `secure`-zone Seat runs without a NERV `endpoint_profile`, allowing the CLI
// to use its native host login/config without exposing other harnesses' or cloud/SSH secrets.
func StageNativeHarnessCredentials(harness, sandboxHome string) (allowHostKeychain bool) {
	return syncNativeHarnessCredentials(harness, sandboxHome, nil, true)
}

// syncNativeHarnessCredentials stages or refreshes only the active harness's native credentials into `sandboxHome`.
// When `state != nil` and `force == false`, unchanged files and unchanged macOS Keychain secrets are skipped via SHA-256 comparison.
func syncNativeHarnessCredentials(harness, sandboxHome string, state *nativeCredentialSyncState, force bool) (allowHostKeychain bool) {
	if strings.TrimSpace(sandboxHome) == "" {
		return false
	}
	home, err := userHomeDirForCredSync()
	if err != nil || home == "" {
		return false
	}
	copyFile0600 := func(src, dst string) {
		raw, rErr := os.ReadFile(src)
		if rErr != nil {
			return
		}
		sum := sha256.Sum256(raw)
		if state != nil && !force {
			state.mu.Lock()
			prev, seen := state.fileHashes[dst]
			state.mu.Unlock()
			if seen && prev == sum {
				if _, stErr := os.Stat(dst); stErr == nil {
					return
				}
			}
		}
		if os.MkdirAll(filepath.Dir(dst), 0o700) == nil {
			if os.WriteFile(dst, raw, 0o600) == nil && state != nil {
				state.mu.Lock()
				state.fileHashes[dst] = sum
				state.mu.Unlock()
			}
		}
	}
	stageCodex := func() {
		copyFile0600(filepath.Join(home, ".codex", "config.toml"), filepath.Join(sandboxHome, ".codex", "config.toml"))
		copyFile0600(filepath.Join(home, ".codex", "auth.json"), filepath.Join(sandboxHome, ".codex", "auth.json"))
	}
	stageClaude := func() bool {
		copyFile0600(filepath.Join(home, ".claude.json"), filepath.Join(sandboxHome, ".claude.json"))
		copyFile0600(filepath.Join(home, ".claude", "settings.json"), filepath.Join(sandboxHome, ".claude", "settings.json"))
		copyFile0600(filepath.Join(home, ".claude", ".credentials.json"), filepath.Join(sandboxHome, ".claude", ".credentials.json"))
		if enableKeychainSyncForPlatform() {
			syncEphemeralClaudeKeychainCredentials(home, sandboxHome, state, force)
		}
		return false
	}
	switch harness {
	case "codex":
		stageCodex()
	case "claude":
		return stageClaude()
	case "magi":
		// `magi`'s native CLI shim plugins (`claudecode`, `codex`) spawn `claude` / `codex` subprocesses
		// under `sandboxHome`, so both sub-CLIs require their local config/auth inside `sandboxHome`.
		stageCodex()
		return stageClaude()
	case "opencode":
		copyFile0600(filepath.Join(home, ".local", "share", "opencode", "auth.json"), filepath.Join(sandboxHome, ".local", "share", "opencode", "auth.json"))
		copyFile0600(filepath.Join(home, ".config", "opencode", "opencode.json"), filepath.Join(sandboxHome, ".config", "opencode", "opencode.json"))
		copyFile0600(filepath.Join(home, ".config", "opencode", "opencode.jsonc"), filepath.Join(sandboxHome, ".config", "opencode", "opencode.jsonc"))
	}
	return false
}

// stageEphemeralClaudeKeychainCredentials copies ONLY the `"Claude Code-credentials"` entry from the host macOS Keychain
// into a disposable `<sandboxHome>/Library/Keychains/login.keychain-db` via `/usr/bin/security -i` stdin batching (scrubbed on exit),
// so `claude` (directly or via `magi`'s `claudecode` plugin) resolves `$HOME/Library/Keychains/login.keychain-db` while keeping
// the host's `/Users/<user>/Library/Keychains` directory kernel-blocked inside Seatbelt.
func stageEphemeralClaudeKeychainCredentials(hostHome, sandboxHome string) {
	syncEphemeralClaudeKeychainCredentials(hostHome, sandboxHome, nil, true)
}

func syncEphemeralClaudeKeychainCredentials(hostHome, sandboxHome string, state *nativeCredentialSyncState, force bool) {
	secret, ok := readHostClaudeKeychainSecretFunc(hostHome, sandboxHome)
	if !ok || strings.TrimSpace(secret) == "" {
		return
	}
	sum := sha256.Sum256([]byte(secret))
	if state != nil && !force {
		state.mu.Lock()
		same := state.hasKeychainHash && state.keychainHash == sum
		state.mu.Unlock()
		if same {
			return
		}
	}
	if err := writeEphemeralClaudeKeychainSecretFn(hostHome, sandboxHome, secret); err == nil && state != nil {
		state.mu.Lock()
		state.keychainHash = sum
		state.hasKeychainHash = true
		state.mu.Unlock()
	}
}

func readHostClaudeKeychainSecret(hostHome, sandboxHome string) (string, bool) {
	secBin, err := exec.LookPath("/usr/bin/security")
	if err != nil {
		return "", false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	readCmd := exec.CommandContext(ctx, secBin, "find-generic-password", "-s", "Claude Code-credentials", "-w")
	readCmd.Env = buildMinimalCoordinatorAuthEnv(hostHome, sandboxHome, "")
	rawSecret, err := readCmd.Output()
	if err != nil {
		return "", false
	}
	secret := strings.TrimRight(string(rawSecret), "\r\n")
	if strings.TrimSpace(secret) == "" {
		return "", false
	}
	return secret, true
}

func writeEphemeralClaudeKeychainSecret(hostHome, sandboxHome, secret string) error {
	secBin, err := exec.LookPath("/usr/bin/security")
	if err != nil {
		return err
	}
	acct := strings.TrimSpace(os.Getenv("USER"))
	if cur, uErr := user.Current(); uErr == nil && strings.TrimSpace(cur.Username) != "" {
		acct = strings.TrimSpace(cur.Username)
	}
	if acct == "" {
		acct = strings.TrimSpace(os.Getenv("LOGNAME"))
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	realHome := evalOrAbs(sandboxHome)
	kcDir := filepath.Join(realHome, "Library", "Keychains")
	if err := os.MkdirAll(kcDir, 0o700); err != nil {
		return err
	}
	kcPath := filepath.Join(kcDir, "login.keychain-db")
	var batch strings.Builder
	if _, stErr := os.Stat(kcPath); os.IsNotExist(stErr) {
		fmt.Fprintf(&batch, "create-keychain -p %s %s\n",
			quoteSecurityBatchArg("nerv-ephemeral"),
			quoteSecurityBatchArg(kcPath),
		)
	}
	if acct != "" {
		fmt.Fprintf(&batch, "add-generic-password -U -s %s -a %s -w %s %s\n",
			quoteSecurityBatchArg("Claude Code-credentials"),
			quoteSecurityBatchArg(acct),
			quoteSecurityBatchArg(secret),
			quoteSecurityBatchArg(kcPath),
		)
	} else {
		fmt.Fprintf(&batch, "add-generic-password -U -s %s -w %s %s\n",
			quoteSecurityBatchArg("Claude Code-credentials"),
			quoteSecurityBatchArg(secret),
			quoteSecurityBatchArg(kcPath),
		)
	}
	stageCmd := exec.CommandContext(ctx, secBin, "-i")
	stageCmd.Env = []string{
		"HOME=" + realHome,
		"TMPDIR=" + realHome,
		"PATH=/usr/bin:/bin:/usr/sbin:/sbin",
		"USER=" + acct,
		"LOGNAME=" + acct,
	}
	stageCmd.Stdin = strings.NewReader(batch.String())
	return stageCmd.Run()
}

// NormalizeHarnessOutput extracts clean assistant text and token counts from each native CLI's
// JSON / JSONL wire output, falling back unchanged to trimmed stdout when plain text or raw schema JSON.
func NormalizeHarnessOutput(harness, raw string, stripCodeFence bool) (string, int) {
	switch harness {
	case "opencode":
		return NormalizeOpenCodeOutput(raw, stripCodeFence)
	case "codex":
		return NormalizeCodexOutput(raw, stripCodeFence)
	case "claude":
		return NormalizeClaudeOutput(raw, stripCodeFence)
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
	case "claude":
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
	case "claude":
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
	case "codex":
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
	case "opencode":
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
	return ""
}

// MagiUsesAntigravityProvider reports whether `argv` selects the `antigravity` shim plugin inside `magi`.
func MagiUsesAntigravityProvider(argv []string) bool {
	for i := 0; i+1 < len(argv); i++ {
		if argv[i] == "-model" || argv[i] == "--model" {
			prov, _ := parseMagiModelSelection(argv[i+1])
			return prov == "antigravity"
		}
	}
	return false
}

var (
	magiAntigravityOAuthRefreshInterval = 15 * time.Minute
	refreshMagiAntigravityOAuthFunc     = RefreshMagiAntigravityOAuth
)

// RefreshMagiAntigravityOAuth refreshes the ephemeral Antigravity OAuth settings file
// inside `sandboxHome` so a long-lived resident `magi` daemon's `agy` wrapper reads a fresh token.
func RefreshMagiAntigravityOAuth(ctx context.Context, sandboxHome string, readOnly bool) (string, error) {
	if strings.TrimSpace(sandboxHome) == "" {
		return "", nil
	}
	agyEP := zone.EndpointProfile{
		Name:              "native-gemini-oauth",
		Zone:              zone.Secure,
		BaseURL:           "https://daily-cloudcode-pa.googleapis.com",
		AuthMode:          zone.AuthModeGeminiOAuth,
		ApprovedForSecure: true,
	}
	accessTok, _, err := defaultAgyOAuth.stage(ctx, sandboxHome, agyEP, false, readOnly, true, nil)
	if err != nil && !isNonRetryableAntigravityOAuthError(err) {
		accessTok, _, err = defaultAgyOAuth.stage(ctx, sandboxHome, agyEP, false, readOnly, false, nil)
	}
	return accessTok, err
}

// StageMagiAntigravityWrapper stages a short-lived CloudCode OAuth token and a sandbox-friendly `agy` wrapper
// script on `PATH` inside `sandboxHome` when a `magi` Seat explicitly selects the `antigravity` provider plugin.
// It fails closed and returns an error whenever required OAuth credentials or the wrapper cannot be staged.
func StageMagiAntigravityWrapper(
	ctx context.Context,
	sandboxHome string,
	readOnly, outerOSSandboxActive bool,
	childEnv []string,
) (adjustedEnv []string, extraRedactSecret string, err error) {
	return stageMagiAntigravityWrapperWithCoordinator(ctx, defaultAgyOAuth, sandboxHome, readOnly, outerOSSandboxActive, childEnv)
}

func stageMagiAntigravityWrapperWithCoordinator(
	ctx context.Context,
	coord *antigravityOAuthCoordinator,
	sandboxHome string,
	readOnly, outerOSSandboxActive bool,
	childEnv []string,
) (adjustedEnv []string, extraRedactSecret string, err error) {
	adjustedEnv = slices.Clone(childEnv)
	if strings.TrimSpace(sandboxHome) == "" {
		return nil, "", fmt.Errorf("stage antigravity oauth for magi: sandboxHome is required")
	}
	if coord == nil {
		coord = defaultAgyOAuth
	}
	agyEP := zone.EndpointProfile{
		Name:              "native-gemini-oauth",
		Zone:              zone.Secure,
		BaseURL:           "https://daily-cloudcode-pa.googleapis.com",
		AuthMode:          zone.AuthModeGeminiOAuth,
		ApprovedForSecure: true,
	}
	accessTok, settingsPath, stErr := coord.stage(ctx, sandboxHome, agyEP, false, readOnly, false, nil)
	if stErr != nil && !isNonRetryableAntigravityOAuthError(stErr) {
		// Retry once ONLY on transient staging errors (never on denied/cancelled/timeout/not-found/expired).
		accessTok, settingsPath, stErr = coord.stage(ctx, sandboxHome, agyEP, false, readOnly, false, nil)
	}
	if stErr != nil {
		return nil, "", fmt.Errorf("stage antigravity oauth for magi: %w", stErr)
	}
	adjustedEnv = stripAgyGatewayEnvVars(adjustedEnv)
	realAgy := ""
	for _, kv := range adjustedEnv {
		if pathVal, ok := strings.CutPrefix(kv, "PATH="); ok {
			for _, dir := range filepath.SplitList(pathVal) {
				cand := filepath.Join(dir, "agy")
				if st, sErr := os.Stat(cand); sErr == nil && !st.IsDir() {
					realAgy = cand
					break
				}
			}
		}
	}
	if realAgy == "" {
		return nil, accessTok, fmt.Errorf("stage antigravity wrapper for magi: agy binary not found on PATH")
	}
	binDir := filepath.Join(sandboxHome, ".magi-bin")
	if mkErr := os.MkdirAll(binDir, 0o700); mkErr != nil {
		return nil, accessTok, fmt.Errorf("stage antigravity wrapper dir: %w", mkErr)
	}
	stripSandbox := "0"
	if outerOSSandboxActive && runtime.GOOS == "darwin" {
		stripSandbox = "1"
	}
	script := fmt.Sprintf(`#!/bin/sh
REAL_AGY=%q
SETTINGS=%q
STRIP_SB=%s
NEEDS_SETTINGS=0
set -- "$@"
OUT=""
FIRST=1
for arg in "$@"; do
  if [ "$STRIP_SB" = "1" ] && [ "$arg" = "--sandbox" ]; then
    continue
  fi
  case "$arg" in
    --print*|--input-format) NEEDS_SETTINGS=1 ;;
  esac
  if [ "$FIRST" = "1" ]; then
    set -- "$arg"
    FIRST=0
  else
    set -- "$@" "$arg"
  fi
done
if [ "$FIRST" = "1" ]; then
  set --
fi
if [ "$NEEDS_SETTINGS" = "1" ] && [ -n "$SETTINGS" ]; then
  exec "$REAL_AGY" --settings "$SETTINGS" "$@"
fi
exec "$REAL_AGY" "$@"
`, realAgy, settingsPath, stripSandbox)
	if wErr := os.WriteFile(filepath.Join(binDir, "agy"), []byte(script), 0o700); wErr != nil {
		return nil, accessTok, fmt.Errorf("write antigravity wrapper script: %w", wErr)
	}
	replacedPath := false
	for i, kv := range adjustedEnv {
		if pathVal, ok := strings.CutPrefix(kv, "PATH="); ok {
			adjustedEnv[i] = "PATH=" + binDir + string(os.PathListSeparator) + pathVal
			replacedPath = true
			break
		}
	}
	if !replacedPath {
		adjustedEnv = append(adjustedEnv, "PATH="+binDir)
	}
	return adjustedEnv, accessTok, nil
}

// InjectNativeResumeArg attaches the native resume flag (`--conversation` for `agy`, `-session` for `magi`)
// when resuming a previously persisted NERV session inside its dedicated sessionHome directory.
func InjectNativeResumeArg(harness string, argv []string, nativeSessionID string) ([]string, bool) {
	id := strings.TrimSpace(nativeSessionID)
	if id == "" || strings.HasPrefix(id, "-") || strings.ContainsAny(id, " \t\r\n()\"';|&$`") || ValidateModelName(id) != nil {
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
	case "claude":
		if slices.Contains(argv, "--resume") || slices.Contains(argv, "-r") || slices.Contains(argv, "--continue") {
			return argv, false
		}
		out := make([]string, 0, len(argv)+2)
		out = append(out, "--resume", id)
		out = append(out, argv...)
		return out, true
	case "codex":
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
	case "opencode":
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
