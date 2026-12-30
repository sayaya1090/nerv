package delegate

import (
	"context"
	"crypto/sha256"
	"fmt"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"net/url"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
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
	root, err := os.OpenRoot(sandboxHome)
	if err != nil {
		return nil, nil, err
	}
	defer root.Close()
	if err := root.MkdirAll(".codex", 0700); err != nil {
		return nil, nil, err
	}
	baseURL := strings.TrimSpace(allowedLocalURL)
	if baseURL == "" {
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
	if err := root.WriteFile(".codex/config.toml", []byte(cfgTOML), 0o600); err != nil {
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
		// Prevent user text starting with `/...` from triggering slash command expansion.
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
	baseArgv, remStdin, _ := PrepareAgyRuntime(sandboxHome, effectiveZone, outerOSSandboxActive, stdinText, argv)
	adjustedEnv = slices.Clone(childEnv)
	if !isAntigravityOAuthEndpoint(effectiveEP) {
		return baseArgv, adjustedEnv, remStdin, "", nil
	}
	accessTok, settingsPath, stErr := stageEphemeralAntigravityOAuthWithMode(ctx, sandboxHome, effectiveEP, false, false, nil)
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
	userHomeDirForCredSync               = os.UserHomeDir
	readHostClaudeKeychainSecretFunc     = readHostClaudeKeychainSecret
	writeEphemeralClaudeKeychainSecretFn = writeEphemeralClaudeKeychainSecret
	enableKeychainSyncForPlatform        = func() bool { return runtime.GOOS == "darwin" }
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

func checkOpenCodexEndpoint(ep zone.EndpointProfile) error {
	if ep.AuthMode == zone.AuthModeOpenCodex {
		return ep.ValidateOpenCodex()
	}
	if ep.AuthMode != "" && ep.AuthMode != zone.AuthModeNone {
		return fmt.Errorf("codex_auth_unsupported: open에서는 호스트 OAuth 대신 명시적 auth_env를 사용하세요")
	}
	name := strings.TrimSpace(ep.AuthEnv)
	if name != "" && strings.TrimSpace(os.Getenv(name)) == "" {
		return fmt.Errorf("codex_auth_missing: open 엔드포인트의 auth_env를 설정하세요")
	}
	if strings.TrimSpace(ep.BaseURL) == "" {
		if len(ep.AllowedDomains) == 0 && name == "" {
			return fmt.Errorf("codex_endpoint_missing: open용 Responses 엔드포인트와 인증을 지정하세요")
		}
		if len(ep.AllowedDomains) > 0 && ValidateOpenEgressTarget("https://api.openai.com", ep.AllowedDomains) != nil {
			return fmt.Errorf("codex_endpoint_invalid: codex_domain_denied: 기본 제공자가 허용된 도메인에 없습니다")
		}
		if name != "OPENAI_API_KEY" {
			return fmt.Errorf("codex_auth_missing: 기본 제공자 사용 시 open 엔드포인트 auth_env에 OPENAI_API_KEY를 지정하세요")
		}
	} else {
		u, err := url.Parse(ep.BaseURL)
		if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") {
			return fmt.Errorf("codex_endpoint_invalid: open용 Responses URL과 허용 도메인을 확인하세요")
		}
		if len(ep.AllowedDomains) > 0 && ValidateOpenEgressTarget(ep.BaseURL, ep.AllowedDomains) != nil {
			return fmt.Errorf("codex_endpoint_invalid: codex_domain_denied")
		}
		if strings.EqualFold(u.Hostname(), "api.openai.com") && name == "" {
			return fmt.Errorf("codex_auth_missing: open 엔드포인트의 auth_env를 설정하세요")
		}
	}
	return nil
}
