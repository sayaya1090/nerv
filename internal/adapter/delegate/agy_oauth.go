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
	"sync"
	"time"

	"github.com/sayaya1090/nerv/internal/core/zone"
)

const goKeyringBase64Prefix = "go-keyring-base64:"

var (
	// ErrKeychainTimeout indicates the host keychain lookup exceeded its timeout (e.g. waiting on a password dialog).
	ErrKeychainTimeout = errors.New("antigravity host keychain lookup timed out")
	// ErrKeychainCancelled indicates the caller context was cancelled while reading the host keychain.
	ErrKeychainCancelled = errors.New("antigravity host keychain lookup cancelled")
	// ErrKeychainDenied indicates macOS Keychain denied access or the user cancelled the authorization prompt.
	ErrKeychainDenied = errors.New("antigravity host keychain access denied or cancelled")
	// ErrKeychainNotFound indicates no matching Antigravity OAuth item exists in the host keychain or token file.
	ErrKeychainNotFound = errors.New("antigravity host keychain item not found")
	// ErrOAuthTokenExpired indicates the host Antigravity OAuth access token is expired and could not be refreshed.
	ErrOAuthTokenExpired = errors.New("antigravity OAuth access token expired")
)

const (
	defaultKeychainLookupTimeout = 5 * time.Second
	defaultOAuthRefreshTimeout   = 15 * time.Second
	defaultOAuthDenialCooldown   = 30 * time.Second
	defaultOAuthCacheSafetySkew  = 5 * time.Minute
	defaultOAuthNoExpiryCacheTTL = 2 * time.Minute
	defaultOAuthRefreshThreshold = 20 * time.Minute
)

// AntigravityOAuthFetcher retrieves the raw host Antigravity OAuth keyring payload strictly inside the Coordinator.
type AntigravityOAuthFetcher func(ctx context.Context) (string, error)

// isNonRetryableAntigravityOAuthError reports whether err represents a terminal/user-blocked
// keychain or OAuth error that must NOT trigger blind retries or repeated keychain prompts.
func isNonRetryableAntigravityOAuthError(err error) bool {
	return errors.Is(err, ErrKeychainDenied) ||
		errors.Is(err, ErrKeychainCancelled) ||
		errors.Is(err, ErrKeychainTimeout) ||
		errors.Is(err, ErrKeychainNotFound) ||
		errors.Is(err, ErrOAuthTokenExpired)
}

func classifyKeychainLookupError(parentCtx, queryCtx context.Context, err error, stderr string) error {
	if err == nil {
		return nil
	}
	if parentCtx != nil && errors.Is(parentCtx.Err(), context.Canceled) {
		return fmt.Errorf("%w: %v", ErrKeychainCancelled, parentCtx.Err())
	}
	if queryCtx != nil && errors.Is(queryCtx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("%w: exceeded %v waiting for keychain response", ErrKeychainTimeout, defaultKeychainLookupTimeout)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%w: %v", ErrKeychainTimeout, err)
	}
	if errors.Is(err, context.Canceled) {
		return fmt.Errorf("%w: %v", ErrKeychainCancelled, err)
	}

	lower := strings.ToLower(strings.TrimSpace(stderr + " " + err.Error()))
	var exitErr *exec.ExitError
	exitCode := -1
	if errors.As(err, &exitErr) {
		exitCode = exitErr.ExitCode()
	}

	// macOS `security` exit codes:
	//   36  = errSecInteractionNotAllowed
	//   128 = errSecUserCanceled
	//   44  = errSecItemNotFound
	if exitCode == 128 || exitCode == 36 ||
		strings.Contains(lower, "user canceled") ||
		strings.Contains(lower, "user cancelled") ||
		strings.Contains(lower, "user interaction is not allowed") ||
		strings.Contains(lower, "errsecusercanceled") ||
		strings.Contains(lower, "errsecinteractionnotallowed") ||
		strings.Contains(lower, "errsecauthfailed") {
		return fmt.Errorf("%w: keychain rejected lookup (exit=%d)", ErrKeychainDenied, exitCode)
	}
	if exitCode == 44 ||
		strings.Contains(lower, "could not be found in the keychain") ||
		strings.Contains(lower, "secitemnotfound") ||
		strings.Contains(lower, "errsecitemnotfound") {
		return fmt.Errorf("%w: no gemini entry in host keychain", ErrKeychainNotFound)
	}
	return fmt.Errorf("read host antigravity OAuth token from keychain: %w", err)
}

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

type agyAuthScope struct {
	hostHome string
	account  string
}

type cachedAgyCredential struct {
	sanitizedSecret string
	accessToken     string
	expiry          time.Time
	rawWasJSON      bool
	cachedAt        time.Time
}

type agyCooldownEntry struct {
	err   error
	until time.Time
}

type agyInFlightCall struct {
	done chan struct{}
	cred cachedAgyCredential
	err  error
}

type agyOAuthBackend struct {
	nowFn            func() time.Time
	userHomeDirFn    func() (string, error)
	accountFn        func(hostHome string) string
	readHostSecretFn func(ctx context.Context, hostHome, account string) (string, error)
	refreshHostFn    func(ctx context.Context, hostHome, account string) error
	stageKeychainFn  func(ctx context.Context, sandboxHome, account, sanitizedSecret, accessTok string) error
	denialCooldown   time.Duration
	goos             string
}

type antigravityOAuthCoordinator struct {
	mu       sync.Mutex
	cache    map[agyAuthScope]cachedAgyCredential
	cooldown map[agyAuthScope]agyCooldownEntry
	inFlight map[agyAuthScope]*agyInFlightCall
	backend  agyOAuthBackend
}

func newAntigravityOAuthCoordinator(backend agyOAuthBackend) *antigravityOAuthCoordinator {
	if backend.nowFn == nil {
		backend.nowFn = time.Now
	}
	if backend.userHomeDirFn == nil {
		backend.userHomeDirFn = os.UserHomeDir
	}
	if backend.accountFn == nil {
		backend.accountFn = antigravityKeychainAccount
	}
	if backend.readHostSecretFn == nil {
		backend.readHostSecretFn = defaultReadHostAntigravitySecret
	}
	if backend.refreshHostFn == nil {
		backend.refreshHostFn = defaultRefreshHostAntigravityOAuth
	}
	if backend.stageKeychainFn == nil {
		backend.stageKeychainFn = defaultStageDisposableKeychain
	}
	if backend.denialCooldown <= 0 {
		backend.denialCooldown = defaultOAuthDenialCooldown
	}
	if backend.goos == "" {
		backend.goos = runtime.GOOS
	}
	return &antigravityOAuthCoordinator{
		cache:    make(map[agyAuthScope]cachedAgyCredential),
		cooldown: make(map[agyAuthScope]agyCooldownEntry),
		inFlight: make(map[agyAuthScope]*agyInFlightCall),
		backend:  backend,
	}
}

var defaultAgyOAuth = newAntigravityOAuthCoordinator(agyOAuthBackend{})

// ResetAntigravityOAuthCache clears cached short-lived Antigravity access tokens and denial cooldowns.
func ResetAntigravityOAuthCache() {
	defaultAgyOAuth.reset()
}

func (c *antigravityOAuthCoordinator) reset() {
	c.mu.Lock()
	clear(c.cache)
	clear(c.cooldown)
	c.mu.Unlock()
}

func (c *antigravityOAuthCoordinator) cachedValid(ent cachedAgyCredential, now time.Time) bool {
	if ent.sanitizedSecret == "" || ent.accessToken == "" {
		return false
	}
	if !ent.expiry.IsZero() {
		return now.Before(ent.expiry.Add(-defaultOAuthCacheSafetySkew))
	}
	return now.Sub(ent.cachedAt) < defaultOAuthNoExpiryCacheTTL
}

func (c *antigravityOAuthCoordinator) acquireSanitizedCredential(ctx context.Context, forceRefresh bool) (cachedAgyCredential, error) {
	if ctx.Err() != nil {
		return cachedAgyCredential{}, classifyKeychainLookupError(ctx, ctx, ctx.Err(), "")
	}
	hostHome, err := c.backend.userHomeDirFn()
	if err != nil || strings.TrimSpace(hostHome) == "" {
		return cachedAgyCredential{}, errors.New("cannot resolve coordinator host home directory")
	}
	account := c.backend.accountFn(hostHome)
	scope := agyAuthScope{hostHome: evalOrAbs(hostHome), account: account}
	now := c.backend.nowFn()

	c.mu.Lock()
	if !forceRefresh {
		if ent, ok := c.cache[scope]; ok && c.cachedValid(ent, now) {
			c.mu.Unlock()
			return ent, nil
		}
	}
	if cd, ok := c.cooldown[scope]; ok {
		if now.Before(cd.until) {
			c.mu.Unlock()
			return cachedAgyCredential{}, cd.err
		}
		delete(c.cooldown, scope)
	}
	if call, ok := c.inFlight[scope]; ok {
		c.mu.Unlock()
		select {
		case <-call.done:
			return call.cred, call.err
		case <-ctx.Done():
			return cachedAgyCredential{}, classifyKeychainLookupError(ctx, ctx, ctx.Err(), "")
		}
	}
	call := &agyInFlightCall{done: make(chan struct{})}
	c.inFlight[scope] = call
	c.mu.Unlock()

	// Run the host lookup decoupled from a single caller's cancellation when coalesced,
	// bounded by internal timeouts in readHostSecretFn / refreshHostFn, while respecting
	// caller cancellation when waiting above.
	cred, fetchErr := c.fetchAndSanitizeForScope(ctx, hostHome, account)

	c.mu.Lock()
	call.cred = cred
	call.err = fetchErr
	delete(c.inFlight, scope)
	finishNow := c.backend.nowFn()
	if fetchErr == nil {
		cred.cachedAt = finishNow
		c.cache[scope] = cred
		delete(c.cooldown, scope)
	} else if errors.Is(fetchErr, ErrKeychainDenied) || errors.Is(fetchErr, ErrKeychainTimeout) {
		c.cooldown[scope] = agyCooldownEntry{
			err:   fetchErr,
			until: finishNow.Add(c.backend.denialCooldown),
		}
	}
	close(call.done)
	c.mu.Unlock()

	return cred, fetchErr
}

func (c *antigravityOAuthCoordinator) fetchAndSanitizeForScope(ctx context.Context, hostHome, account string) (cachedAgyCredential, error) {
	now := c.backend.nowFn()
	raw, err := c.backend.readHostSecretFn(ctx, hostHome, account)
	if err == nil {
		sanitized, accessTok, exp, sErr := SanitizeAntigravityKeyringSecret(raw)
		if sErr == nil {
			if exp.IsZero() || exp.Sub(now) > defaultOAuthRefreshThreshold {
				return cachedAgyCredential{
					sanitizedSecret: sanitized,
					accessToken:     accessTok,
					expiry:          exp,
					rawWasJSON:      strings.HasPrefix(strings.TrimSpace(raw), "{"),
				}, nil
			}
			// Token is valid-format but expiring soon or already expired; attempt host refresh.
			if rErr := c.backend.refreshHostFn(ctx, hostHome, account); rErr == nil {
				if raw2, err2 := c.backend.readHostSecretFn(ctx, hostHome, account); err2 == nil {
					if san2, tok2, exp2, sErr2 := SanitizeAntigravityKeyringSecret(raw2); sErr2 == nil {
						if exp2.IsZero() || exp2.After(c.backend.nowFn()) {
							return cachedAgyCredential{
								sanitizedSecret: san2,
								accessToken:     tok2,
								expiry:          exp2,
								rawWasJSON:      strings.HasPrefix(strings.TrimSpace(raw2), "{"),
							}, nil
						}
					}
				}
			}
			// If the original token is still unexpired (just within refresh threshold), allow using it;
			// if already expired, fail closed with ErrOAuthTokenExpired.
			if exp.After(c.backend.nowFn()) {
				return cachedAgyCredential{
					sanitizedSecret: sanitized,
					accessToken:     accessTok,
					expiry:          exp,
					rawWasJSON:      strings.HasPrefix(strings.TrimSpace(raw), "{"),
				}, nil
			}
			return cachedAgyCredential{}, fmt.Errorf("%w: host access token expired at %s", ErrOAuthTokenExpired, exp.UTC().Format(time.RFC3339))
		}
	}

	// Never run host refresh or re-prompt Keychain after user denial, cancellation, or 5s timeout.
	if errors.Is(err, ErrKeychainDenied) || errors.Is(err, ErrKeychainCancelled) || errors.Is(err, ErrKeychainTimeout) {
		return cachedAgyCredential{}, err
	}

	// Only attempt zero-prompt `agy models` refresh when the entry was missing or unreadable/malformed.
	if err != nil {
		if rErr := c.backend.refreshHostFn(ctx, hostHome, account); rErr == nil {
			raw2, err2 := c.backend.readHostSecretFn(ctx, hostHome, account)
			if err2 == nil {
				san2, tok2, exp2, sErr2 := SanitizeAntigravityKeyringSecret(raw2)
				if sErr2 != nil {
					return cachedAgyCredential{}, sErr2
				}
				if !exp2.IsZero() && !exp2.After(c.backend.nowFn()) {
					return cachedAgyCredential{}, fmt.Errorf("%w: refreshed host access token expired at %s", ErrOAuthTokenExpired, exp2.UTC().Format(time.RFC3339))
				}
				return cachedAgyCredential{
					sanitizedSecret: san2,
					accessToken:     tok2,
					expiry:          exp2,
					rawWasJSON:      strings.HasPrefix(strings.TrimSpace(raw2), "{"),
				}, nil
			}
			return cachedAgyCredential{}, err2
		}
		return cachedAgyCredential{}, err
	}

	return cachedAgyCredential{}, errors.New("failed to sanitize host antigravity OAuth payload")
}

func defaultReadHostAntigravitySecret(ctx context.Context, hostHome, account string) (string, error) {
	tokenFile := filepath.Join(hostHome, ".gemini", "antigravity-cli", "antigravity-oauth-token")
	// agy 1.5.30+ stores OAuth credentials in ~/.gemini/antigravity-cli/antigravity-oauth-token.
	if account == "antigravity" {
		if rawBytes, fErr := os.ReadFile(tokenFile); fErr == nil {
			if trimmed := strings.TrimSpace(string(rawBytes)); trimmed != "" {
				return trimmed, nil
			}
		}
	}
	if runtime.GOOS != "darwin" {
		return "", fmt.Errorf("%w: host antigravity OAuth token file %s not found (GOOS=%s)", ErrKeychainNotFound, tokenFile, runtime.GOOS)
	}
	secBin, lErr := exec.LookPath("/usr/bin/security")
	if lErr != nil {
		return "", lErr
	}
	qCtx, cancel := context.WithTimeout(ctx, defaultKeychainLookupTimeout)
	defer cancel()
	cmd := exec.CommandContext(qCtx, secBin, "find-generic-password", "-s", "gemini", "-a", account, "-w")
	cmd.Env = []string{
		"HOME=" + hostHome,
		"PATH=/usr/bin:/bin:/usr/sbin:/sbin",
		"USER=" + os.Getenv("USER"),
		"LOGNAME=" + os.Getenv("LOGNAME"),
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if cErr := cmd.Run(); cErr != nil {
		return "", classifyKeychainLookupError(ctx, qCtx, cErr, stderr.String())
	}
	trimmed := strings.TrimSpace(stdout.String())
	if trimmed == "" {
		return "", fmt.Errorf("%w: empty gemini keychain entry", ErrKeychainNotFound)
	}
	return trimmed, nil
}

func defaultRefreshHostAntigravityOAuth(ctx context.Context, hostHome, _ string) error {
	// Run a strictly zero-prompt, zero-conversation `agy models` refresh inside an empty neutral directory
	// on the host so `agy` refreshes its OAuth token in Keychain without ever receiving any user prompt,
	// conversation history, or workspace path.
	agyBin, aErr := resolveHostAgyBinary("")
	if aErr != nil {
		return aErr
	}
	emptyDir, dErr := os.MkdirTemp("", "nerv-oauth-refresh-*")
	if dErr != nil {
		return dErr
	}
	defer os.RemoveAll(emptyDir)
	rCtx, rCancel := context.WithTimeout(ctx, defaultOAuthRefreshTimeout)
	defer rCancel()
	refreshCmd := exec.CommandContext(rCtx, agyBin, "models")
	refreshCmd.Dir = emptyDir
	refreshCmd.Env = buildMinimalCoordinatorAuthEnv(hostHome, emptyDir, filepath.Dir(agyBin))
	return refreshCmd.Run()
}

func fetchHostAntigravityKeyringSecret(ctx context.Context) (string, error) {
	cred, err := defaultAgyOAuth.acquireSanitizedCredential(ctx, false)
	if err != nil {
		return "", err
	}
	if cred.rawWasJSON {
		if after, ok := strings.CutPrefix(cred.sanitizedSecret, goKeyringBase64Prefix); ok {
			if cleanJSON, dErr := base64.StdEncoding.DecodeString(strings.TrimSpace(after)); dErr == nil {
				return string(cleanJSON), nil
			}
		}
	}
	return cred.sanitizedSecret, nil
}

// sandboxHomeLease tracks active runs sharing a sandboxHome so a retiring run's deferred
// scrub never deletes live OAuth credentials while another run is staging or executing in the same home.
type sandboxHomeLeaseState struct {
	mu   sync.Mutex
	refs int
}

var (
	sandboxHomeLeasesMu sync.Mutex
	sandboxHomeLeases   = make(map[string]*sandboxHomeLeaseState)
)

func getSandboxHomeLeaseState(home string) *sandboxHomeLeaseState {
	key := evalOrAbs(home)
	sandboxHomeLeasesMu.Lock()
	defer sandboxHomeLeasesMu.Unlock()
	st, ok := sandboxHomeLeases[key]
	if !ok {
		st = &sandboxHomeLeaseState{}
		sandboxHomeLeases[key] = st
	}
	return st
}

// acquireSandboxHomeLease increments the active reference count for home and returns a release
// function that invokes scrub ONLY when the last active holder exits (refs == 0), serialized
// against concurrent staging operations on the same home.
func acquireSandboxHomeLease(home string) func(scrub func()) {
	if strings.TrimSpace(home) == "" {
		return func(scrub func()) {
			if scrub != nil {
				scrub()
			}
		}
	}
	st := getSandboxHomeLeaseState(home)
	st.mu.Lock()
	st.refs++
	st.mu.Unlock()
	var once sync.Once
	return func(scrub func()) {
		once.Do(func() {
			st.mu.Lock()
			defer st.mu.Unlock()
			if st.refs > 0 {
				st.refs--
			}
			if st.refs == 0 && scrub != nil {
				scrub()
			}
		})
	}
}

func withSandboxHomeLock(home string, fn func() error) error {
	if strings.TrimSpace(home) == "" {
		return fn()
	}
	st := getSandboxHomeLeaseState(home)
	st.mu.Lock()
	defer st.mu.Unlock()
	return fn()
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

func defaultStageDisposableKeychain(ctx context.Context, realHome, account, sanitizedSecret, accessTok string) error {
	secBin, err := exec.LookPath("/usr/bin/security")
	if err != nil {
		return fmt.Errorf("antigravity gemini_oauth staging requires /usr/bin/security: %w", err)
	}
	kcDir := filepath.Join(realHome, "Library", "Keychains")
	if mkErr := os.MkdirAll(kcDir, 0o700); mkErr != nil {
		return mkErr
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
		return fmt.Errorf("stage disposable sandbox keychain: %w (%s)", sErr, redactedErr)
	}
	return nil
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
	return defaultAgyOAuth.stage(ctx, sandboxHome, ep, denyAllInnerTools, readOnlyConsult, false, fetcher)
}

func (c *antigravityOAuthCoordinator) stage(
	ctx context.Context,
	sandboxHome string,
	ep zone.EndpointProfile,
	denyAllInnerTools bool,
	readOnlyConsult bool,
	forceRefresh bool,
	fetcher AntigravityOAuthFetcher,
) (accessToken string, settingsPath string, err error) {
	if !isAntigravityOAuthEndpoint(ep) {
		return "", "", nil
	}
	if c.backend.goos != "darwin" {
		return "", "", fmt.Errorf("antigravity gemini_oauth staging requires darwin keychain (GOOS=%s)", c.backend.goos)
	}

	var cred cachedAgyCredential
	if fetcher != nil {
		raw, fErr := fetcher(ctx)
		if fErr != nil {
			return "", "", fErr
		}
		sanitizedSecret, accessTok, exp, sErr := SanitizeAntigravityKeyringSecret(raw)
		if sErr != nil {
			return "", "", sErr
		}
		if !exp.IsZero() && !exp.After(c.backend.nowFn()) {
			return "", "", fmt.Errorf("%w: access token expired at %s", ErrOAuthTokenExpired, exp.UTC().Format(time.RFC3339))
		}
		cred = cachedAgyCredential{
			sanitizedSecret: sanitizedSecret,
			accessToken:     accessTok,
			expiry:          exp,
			rawWasJSON:      strings.HasPrefix(strings.TrimSpace(raw), "{"),
		}
	} else {
		cred, err = c.acquireSanitizedCredential(ctx, forceRefresh)
		if err != nil {
			return "", "", err
		}
	}

	realHome := evalOrAbs(sandboxHome)
	var outSettings string
	stageErr := withSandboxHomeLock(realHome, func() error {
		var wErr error
		outSettings, wErr = writeAgySandboxSettings(realHome, denyAllInnerTools, readOnlyConsult)
		if wErr != nil {
			return wErr
		}
		// agy 1.5.30+ stores raw JSON in ~/.gemini/antigravity-cli/antigravity-oauth-token (instead of
		// macOS Keychain go-keyring-base64). When the host credential came from that file format, stage
		// the refresh_token-stripped JSON into the same path inside sandboxHome (scrubbed on exit).
		if cred.rawWasJSON {
			if after, ok := strings.CutPrefix(cred.sanitizedSecret, goKeyringBase64Prefix); ok {
				if cleanJSON, dErr := base64.StdEncoding.DecodeString(strings.TrimSpace(after)); dErr == nil {
					tokDir := filepath.Join(realHome, ".gemini", "antigravity-cli")
					if os.MkdirAll(tokDir, 0o700) == nil {
						_ = os.WriteFile(filepath.Join(tokDir, "antigravity-oauth-token"), cleanJSON, 0o600)
					}
				}
			}
		}

		account, aErr := stageAgyAccount(realHome, cred.sanitizedSecret)
		if aErr != nil {
			return fmt.Errorf("stage antigravity login mode: %w", aErr)
		}
		secretToStage := cred.sanitizedSecret
		if account == "antigravity-unified" {
			secretToStage, aErr = unifiedAccessOnly(secretToStage)
			if aErr != nil {
				return aErr
			}
		}
		return c.backend.stageKeychainFn(ctx, realHome, account, secretToStage, cred.accessToken)
	})
	if stageErr != nil {
		return "", outSettings, stageErr
	}
	return cred.accessToken, outSettings, nil
}
