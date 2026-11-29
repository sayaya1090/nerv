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

func fetchHostAntigravityKeyringSecret(ctx context.Context) (string, error) {
	if runtime.GOOS != "darwin" {
		return "", fmt.Errorf("host antigravity keyring extraction requires darwin (GOOS=%s)", runtime.GOOS)
	}
	secBin, err := exec.LookPath("/usr/bin/security")
	if err != nil {
		return "", err
	}
	hostHome, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(hostHome) == "" {
		return "", errors.New("cannot resolve coordinator host home directory")
	}
	readOnce := func() (string, error) {
		qCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		cmd := exec.CommandContext(qCtx, secBin, "find-generic-password", "-s", "gemini", "-a", "antigravity", "-w")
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
		if sErr == nil && (exp.IsZero() || time.Until(exp) > 2*time.Minute) {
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
	for _, k := range []string{"USER", "LOGNAME", "LANG", "LC_ALL"} {
		if v := os.Getenv(k); v != "" {
			env = append(env, k+"="+v)
		}
	}
	return env
}

// WriteLockedDownAgySettings writes a session-local `settings.json` inside `sandboxHome` that disables
// non-workspace file access and auto-proceed tool permissions when `agy` runs inside NERV's sandbox.
func WriteLockedDownAgySettings(sandboxHome string, denyAllInnerTools bool) (string, error) {
	cfgDir := filepath.Join(sandboxHome, ".gemini", "antigravity-cli")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		return "", err
	}
	payload := map[string]any{
		"allowNonWorkspaceAccess": false,
		"permissions": map[string]any{
			"allow": []string{},
		},
	}
	if denyAllInnerTools {
		payload["agentMode"] = "plan"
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

// StageEphemeralAntigravityOAuth stages ONLY a short-lived, refresh-token-stripped `access_token` inside
// `sandboxHome` (`<sandboxHome>/Library/Keychains/login.keychain-db` on darwin) WITHOUT touching host keychain
// preferences (`default-keychain` / `list-keychains`), WITHOUT writing any plaintext token file on disk,
// and WITHOUT exposing `hostHome` or `refresh_token`.
func StageEphemeralAntigravityOAuth(
	ctx context.Context,
	sandboxHome string,
	ep zone.EndpointProfile,
	denyAllInnerTools bool,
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
	settingsPath, err = WriteLockedDownAgySettings(sandboxHome, denyAllInnerTools)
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
	var stderr bytes.Buffer
	createCmd := exec.CommandContext(ctx, secBin, "create-keychain", "-p", "nerv-ephemeral", kcPath)
	createCmd.Env = sbEnv
	createCmd.Stderr = &stderr
	if cErr := createCmd.Run(); cErr != nil {
		return "", settingsPath, fmt.Errorf("create disposable sandbox keychain: %w (%s)", cErr, strings.TrimSpace(stderr.String()))
	}
	stderr.Reset()
	addCmd := exec.CommandContext(ctx, secBin, "add-generic-password", "-U", "-s", "gemini", "-a", "antigravity", "-w", sanitizedSecret, kcPath)
	addCmd.Env = sbEnv
	addCmd.Stderr = &stderr
	if aErr := addCmd.Run(); aErr != nil {
		return "", settingsPath, fmt.Errorf("populate disposable sandbox keychain: %w (%s)", aErr, strings.TrimSpace(stderr.String()))
	}
	return accessTok, settingsPath, nil
}
