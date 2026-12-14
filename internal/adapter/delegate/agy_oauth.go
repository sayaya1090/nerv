package delegate

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/zone"
)

const goKeyringBase64Prefix = "go-keyring-base64:"

// AntigravityOAuthFetcher retrieves the raw host Antigravity OAuth keyring payload strictly inside the Coordinator.
type AntigravityOAuthFetcher func(ctx context.Context) (string, error)

// SanitizeAntigravityKeyringSecret parses a host Antigravity keyring entry (`go-keyring-base64:<json>` or raw JSON),
// extracts the short-lived `access_token`, and unconditionally strips `refresh_token` so reusable credentials
// never enter any sandboxed directory or keychain.
func SanitizeAntigravityKeyringSecret(raw string) (sanitizedSecret string, accessToken string, expiry time.Time, err error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", "", time.Time{}, errors.New("empty antigravity OAuth keyring payload")
	}
	jsonBytes := []byte(trimmed)
	if after, ok := strings.CutPrefix(trimmed, goKeyringBase64Prefix); ok {
		dec, decErr := base64.StdEncoding.DecodeString(strings.TrimSpace(after))
		if decErr != nil {
			return "", "", time.Time{}, fmt.Errorf("decode go-keyring-base64 payload: %w", decErr)
		}
		jsonBytes = dec
	}
	var top map[string]any
	if uErr := json.Unmarshal(jsonBytes, &top); uErr != nil {
		return "", "", time.Time{}, fmt.Errorf("parse antigravity OAuth JSON: %w", uErr)
	}
	delete(top, "refresh_token")

	var tokStr string
	var expStr string
	if tokRaw, ok := top["token"].(map[string]any); ok {
		delete(tokRaw, "refresh_token")
		tokStr, _ = tokRaw["access_token"].(string)
		expStr, _ = tokRaw["expiry"].(string)
	}
	if strings.TrimSpace(tokStr) == "" {
		tokStr, _ = top["access_token"].(string)
	}
	if strings.TrimSpace(expStr) == "" {
		expStr, _ = top["expiry"].(string)
	}
	tokStr = strings.TrimSpace(tokStr)
	if tokStr == "" {
		return "", "", time.Time{}, errors.New("antigravity OAuth entry has no access_token")
	}
	var parsedExp time.Time
	if strings.TrimSpace(expStr) != "" {
		if ts, pErr := time.Parse(time.RFC3339Nano, strings.TrimSpace(expStr)); pErr == nil {
			parsedExp = ts
		} else if ts2, pErr2 := time.Parse(time.RFC3339, strings.TrimSpace(expStr)); pErr2 == nil {
			parsedExp = ts2
		}
	}
	cleanBytes, mErr := json.Marshal(top)
	if mErr != nil {
		return "", "", time.Time{}, mErr
	}
	encoded := goKeyringBase64Prefix + base64.StdEncoding.EncodeToString(cleanBytes)
	return encoded, tokStr, parsedExp, nil
}

// A unified sign-in supersedes legacy credentials, which may belong to another account.
// Only the coordinator reads this marker. The child uses its own isolated keychain.
func antigravityKeychainAccount(home string) string {
	if runtime.GOOS == "darwin" {
		if info, err := os.Lstat(filepath.Join(home, ".gemini", "antigravity-unified-session")); err == nil && info.Mode().IsRegular() {
			return "antigravity-unified"
		}
	}
	return "antigravity"
}

// Keep the sandbox marker in sync with the sanitized credential on every launch,
// including when a persistent session switches back to a legacy login.
func stageAgyAccount(home, sanitized string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(sanitized, goKeyringBase64Prefix))
	if err != nil {
		return "", err
	}
	var meta struct {
		Unified bool `json:"unified"`
	}
	if err = json.Unmarshal(raw, &meta); err != nil {
		return "", err
	}
	root, err := os.OpenRoot(home)
	if err != nil {
		return "", err
	}
	defer root.Close()
	const marker = ".gemini/antigravity-unified-session"
	if err = root.Remove(marker); err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if !meta.Unified {
		return "antigravity", nil
	}
	f, err := root.OpenFile(marker, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	return "antigravity-unified", f.Close()
}

// ACP 1.5.30 treats a missing refresh field as signed out in unified mode.
// Never delegate renewal: this constant has no authority. NERV rotates the worker.
func unifiedAccessOnly(clean string) (string, error) {
	b, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(clean, goKeyringBase64Prefix))
	if err != nil {
		return "", err
	}
	var fields map[string]any
	if err = json.Unmarshal(b, &fields); err != nil {
		return "", err
	}
	tok, ok := fields["token"].(map[string]any)
	if !ok {
		return "", errors.New("missing unified token")
	}
	tok["refresh_token"] = "unavailable"
	b, err = json.Marshal(fields)
	if err != nil {
		return "", err
	}
	return goKeyringBase64Prefix + base64.StdEncoding.EncodeToString(b), nil
}

func fetchHostAntigravityKeyringSecret(ctx context.Context) (string, error) {
	hostHome, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(hostHome) == "" {
		return "", errors.New("cannot resolve coordinator host home directory")
	}
	tokenFile := filepath.Join(hostHome, ".gemini", "antigravity-cli", "antigravity-oauth-token")
	readOnce := func() (string, error) {
		account := antigravityKeychainAccount(hostHome)
		// agy 1.5.30+ stores OAuth credentials in ~/.gemini/antigravity-cli/antigravity-oauth-token.
		if account == "antigravity" {
			if rawBytes, fErr := os.ReadFile(tokenFile); fErr == nil {
				if trimmed := strings.TrimSpace(string(rawBytes)); trimmed != "" {
					return trimmed, nil
				}
			}
		}
		if runtime.GOOS != "darwin" {
			return "", fmt.Errorf("read host antigravity OAuth token file %s: not found (GOOS=%s)", tokenFile, runtime.GOOS)
		}
		secBin, lErr := exec.LookPath("/usr/bin/security")
		if lErr != nil {
			return "", lErr
		}
		qCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		cmd := exec.CommandContext(qCtx, secBin, "find-generic-password", "-s", "gemini", "-a", account, "-w")
		cmd.Env = []string{
			"HOME=" + hostHome,
			"PATH=/usr/bin:/bin:/usr/sbin:/sbin",
			"USER=" + os.Getenv("USER"),
			"LOGNAME=" + os.Getenv("LOGNAME"),
		}
		out, cErr := cmd.Output()
		if cErr != nil {
			return "", fmt.Errorf("read host antigravity OAuth token from keychain: %w", cErr)
		}
		return strings.TrimSpace(string(out)), nil
	}

	raw, err := readOnce()
	if err == nil {
		_, _, exp, sErr := SanitizeAntigravityKeyringSecret(raw)
		if sErr == nil && (exp.IsZero() || time.Until(exp) > 20*time.Minute) {
			return raw, nil
		}
	}

	// Token missing or expiring within 2 minutes: run a strictly zero-prompt, zero-conversation `agy models`
	// refresh inside an empty neutral directory on the host so `agy` refreshes its OAuth token in Keychain
	// without ever receiving any user prompt, conversation history, or workspace path.
	if agyBin, aErr := resolveHostAgyBinary(""); aErr == nil {
		if emptyDir, dErr := os.MkdirTemp("", "nerv-oauth-refresh-*"); dErr == nil {
			rCtx, rCancel := context.WithTimeout(ctx, 15*time.Second)
			refreshCmd := exec.CommandContext(rCtx, agyBin, "models")
			refreshCmd.Dir = emptyDir
			refreshCmd.Env = buildMinimalCoordinatorAuthEnv(hostHome, emptyDir, filepath.Dir(agyBin))
			_ = refreshCmd.Run()
			rCancel()
			_ = os.RemoveAll(emptyDir)
		}
	}
	return readOnce()
}

func buildMinimalCoordinatorAuthEnv(hostHome, tmpDir, agyDir string) []string {
	pathVal := "/usr/bin:/bin:/usr/sbin:/sbin"
	if agyDir != "" {
		pathVal = agyDir + string(os.PathListSeparator) + pathVal
	}
	env := []string{
		"PATH=" + pathVal,
		"HOME=" + hostHome,
		"TMPDIR=" + tmpDir,
	}
	hasUser := false
	hasLogname := false
	for _, k := range []string{"USER", "LOGNAME", "LANG", "LC_ALL"} {
		if v := os.Getenv(k); v != "" {
			if k == "USER" {
				hasUser = true
			}
			if k == "LOGNAME" {
				hasLogname = true
			}
			env = append(env, k+"="+v)
		}
	}
	if !hasUser || !hasLogname {
		if cur, err := user.Current(); err == nil && strings.TrimSpace(cur.Username) != "" {
			if !hasUser {
				env = append(env, "USER="+cur.Username)
			}
			if !hasLogname {
				env = append(env, "LOGNAME="+cur.Username)
			}
		}
	}
	return env
}

// WriteLockedDownAgySettings writes a session-local `settings.json` inside `sandboxHome` that disables
// non-workspace file access and interactive approval prompts when `agy` runs headless inside NERV's sandbox.
func WriteLockedDownAgySettings(sandboxHome string, denyAllInnerTools bool) (string, error) {
	return writeAgySandboxSettings(sandboxHome, denyAllInnerTools, denyAllInnerTools)
}

func writeAgySandboxSettings(sandboxHome string, denyAllInnerTools bool, readOnlyConsult bool) (string, error) {
	cfgDir := filepath.Join(sandboxHome, ".gemini", "antigravity-cli")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		return "", err
	}
	denyRules := []string{}
	if denyAllInnerTools {
		denyRules = append(denyRules,
			"execute_url(*)",
			"download_url(*)",
			"mcp(*)",
			"read_file(*)",
			"write_file(*)",
			"command(*)",
			"read_url(*)",
		)
	}
	payload := map[string]any{
		"allowNonWorkspaceAccess": false,
		"artifactReviewPolicy":    "always-proceed",
		"permissions": map[string]any{
			"allow": []string{},
			"deny":  denyRules,
		},
	}
	if !denyAllInnerTools && !readOnlyConsult {
		// In Cell Execute mode (`--mode auto`), NERV's outer OS Seatbelt/bwrap sandbox enforces Cell write and
		// network boundaries while preventing nested macOS `sandbox-exec`, so prevent interactive TUI stalls.
		payload["toolPermission"] = "always-proceed"
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	settingsPath := filepath.Join(cfgDir, "settings.json")
	if err := os.WriteFile(settingsPath, raw, 0o600); err != nil {
		return "", err
	}
	return settingsPath, nil
}

// IsHostAntigravityOAuthSupported reports whether the current OS host supports extracting and staging
// Antigravity OAuth credentials via macOS Keychain (`darwin` with `/usr/bin/security`).
func IsHostAntigravityOAuthSupported() bool {
	if runtime.GOOS != "darwin" {
		return false
	}
	_, err := exec.LookPath("/usr/bin/security")
	return err == nil
}

func quoteSecurityBatchArg(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// StageEphemeralAntigravityOAuth stages ONLY a short-lived, refresh-token-stripped `access_token` inside
// `sandboxHome` (`<sandboxHome>/Library/Keychains/login.keychain-db` on darwin) via `security -i` stdin batching
// WITHOUT passing secrets in process argv, WITHOUT writing any plaintext token file on disk, WITHOUT touching
// host keychain preferences (`default-keychain` / `list-keychains`), and WITHOUT exposing `hostHome` or `refresh_token`.
func StageEphemeralAntigravityOAuth(
	ctx context.Context,
	sandboxHome string,
	ep zone.EndpointProfile,
	denyAllInnerTools bool,
	fetcher AntigravityOAuthFetcher,
) (accessToken string, settingsPath string, err error) {
	return stageEphemeralAntigravityOAuthWithMode(ctx, sandboxHome, ep, denyAllInnerTools, denyAllInnerTools, fetcher)
}

func stageEphemeralAntigravityOAuthWithMode(
	ctx context.Context,
	sandboxHome string,
	ep zone.EndpointProfile,
	denyAllInnerTools bool,
	readOnlyConsult bool,
	fetcher AntigravityOAuthFetcher,
) (accessToken string, settingsPath string, err error) {
	if !isAntigravityOAuthEndpoint(ep) {
		return "", "", nil
	}
	if runtime.GOOS != "darwin" {
		return "", "", fmt.Errorf("antigravity gemini_oauth staging requires darwin keychain (GOOS=%s)", runtime.GOOS)
	}
	secBin, err := exec.LookPath("/usr/bin/security")
	if err != nil {
		return "", "", fmt.Errorf("antigravity gemini_oauth staging requires /usr/bin/security: %w", err)
	}
	settingsPath, err = writeAgySandboxSettings(sandboxHome, denyAllInnerTools, readOnlyConsult)
	if err != nil {
		return "", "", err
	}
	activeFetcher := fetcher
	if activeFetcher == nil {
		activeFetcher = fetchHostAntigravityKeyringSecret
	}
	raw, err := activeFetcher(ctx)
	if err != nil {
		return "", settingsPath, err
	}
	sanitizedSecret, accessTok, _, err := SanitizeAntigravityKeyringSecret(raw)
	if err != nil {
		return "", settingsPath, err
	}

	realHome := evalOrAbs(sandboxHome)
	// agy 1.5.30+ stores raw JSON in ~/.gemini/antigravity-cli/antigravity-oauth-token (instead of
	// macOS Keychain go-keyring-base64). When the host credential came from that file format, stage
	// the refresh_token-stripped JSON into the same path inside sandboxHome (scrubbed on exit).
	if strings.HasPrefix(strings.TrimSpace(raw), "{") {
		if after, ok := strings.CutPrefix(sanitizedSecret, goKeyringBase64Prefix); ok {
			if cleanJSON, dErr := base64.StdEncoding.DecodeString(strings.TrimSpace(after)); dErr == nil {
				tokDir := filepath.Join(realHome, ".gemini", "antigravity-cli")
				if os.MkdirAll(tokDir, 0o700) == nil {
					_ = os.WriteFile(filepath.Join(tokDir, "antigravity-oauth-token"), cleanJSON, 0o600)
				}
			}
		}
	}

	account, err := stageAgyAccount(realHome, sanitizedSecret)
	if err != nil {
		return "", settingsPath, fmt.Errorf("stage antigravity login mode: %w", err)
	}
	if account == "antigravity-unified" {
		sanitizedSecret, err = unifiedAccessOnly(sanitizedSecret)
		if err != nil {
			return "", settingsPath, err
		}
	}
	kcDir := filepath.Join(realHome, "Library", "Keychains")
	if mkErr := os.MkdirAll(kcDir, 0o700); mkErr != nil {
		return "", settingsPath, mkErr
	}
	kcPath := filepath.Join(kcDir, "login.keychain-db")
	sbEnv := []string{
		"HOME=" + realHome,
		"TMPDIR=" + realHome,
		"PATH=/usr/bin:/bin:/usr/sbin:/sbin",
	}
	var batch strings.Builder
	if _, stErr := os.Stat(kcPath); os.IsNotExist(stErr) {
		fmt.Fprintf(&batch, "create-keychain -p %s %s\n",
			quoteSecurityBatchArg("nerv-ephemeral"),
			quoteSecurityBatchArg(kcPath),
		)
	}
	fmt.Fprintf(&batch, "add-generic-password -U -s gemini -a %s -w %s %s\n", account,
		quoteSecurityBatchArg(sanitizedSecret),
		quoteSecurityBatchArg(kcPath),
	)
	var stderr bytes.Buffer
	secCmd := exec.CommandContext(ctx, secBin, "-i")
	secCmd.Env = sbEnv
	secCmd.Stdin = strings.NewReader(batch.String())
	secCmd.Stderr = &stderr
	if sErr := secCmd.Run(); sErr != nil {
		redactedErr := zone.RedactSecrets(strings.TrimSpace(stderr.String()), sanitizedSecret, accessTok)
		return "", settingsPath, fmt.Errorf("stage disposable sandbox keychain: %w (%s)", sErr, redactedErr)
	}
	return accessTok, settingsPath, nil
}
