package delegate

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func makeMockAgyKeyringSecret(accessTok, refreshTok string, expiry time.Time, unified bool) string {
	payload := map[string]any{
		"unified": unified,
		"token": map[string]any{
			"access_token":  accessTok,
			"refresh_token": refreshTok,
			"expiry":        expiry.UTC().Format(time.RFC3339),
		},
	}
	raw, _ := json.Marshal(payload)
	return goKeyringBase64Prefix + base64.StdEncoding.EncodeToString(raw)
}

func makeFakeAgyOnPath(t *testing.T) string {
	t.Helper()
	binDir := t.TempDir()
	agyPath := filepath.Join(binDir, "agy")
	if err := os.WriteFile(agyPath, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return binDir
}

func TestAntigravityOAuth_ErrorClassificationAndCooldown(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 17, 6, 0, 0, 0, time.UTC)

	tests := []struct {
		name            string
		readErr         error
		rawPayload      string
		wantSentinel    error
		wantRefreshCall int32
		wantCooldown    bool
	}{
		{
			name:            "timeout_5s_user_prompt_stall",
			readErr:         fmt.Errorf("%w: exceeded 5s", ErrKeychainTimeout),
			wantSentinel:    ErrKeychainTimeout,
			wantRefreshCall: 0,
			wantCooldown:    true,
		},
		{
			name:            "denied_user_canceled",
			readErr:         classifyKeychainLookupError(context.Background(), context.Background(), errors.New("exit status 128"), "User canceled the operation"),
			wantSentinel:    ErrKeychainDenied,
			wantRefreshCall: 0,
			wantCooldown:    true,
		},
		{
			name:            "cancelled_caller_context",
			readErr:         ErrKeychainCancelled,
			wantSentinel:    ErrKeychainCancelled,
			wantRefreshCall: 0,
			wantCooldown:    false,
		},
		{
			name:            "not_found_missing_item",
			readErr:         classifyKeychainLookupError(context.Background(), context.Background(), errors.New("exit status 44"), "The specified item could not be found in the keychain."),
			wantSentinel:    ErrKeychainNotFound,
			wantRefreshCall: 1,
			wantCooldown:    false,
		},
		{
			name:            "expired_token_refresh_fails",
			rawPayload:      makeMockAgyKeyringSecret("ya29.expired-tok", "1//secret-refresh-exp", now.Add(-10*time.Minute), false),
			wantSentinel:    ErrOAuthTokenExpired,
			wantRefreshCall: 1,
			wantCooldown:    false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var readCalls atomic.Int32
			var refreshCalls atomic.Int32
			var stageCalls atomic.Int32
			curTime := now
			var timeMu sync.Mutex

			coord := newAntigravityOAuthCoordinator(agyOAuthBackend{
				nowFn: func() time.Time {
					timeMu.Lock()
					defer timeMu.Unlock()
					return curTime
				},
				userHomeDirFn: func() (string, error) { return "/mock-home/" + tc.name, nil },
				accountFn:     func(string) string { return "antigravity" },
				readHostSecretFn: func(context.Context, string, string) (string, error) {
					readCalls.Add(1)
					if tc.readErr != nil {
						return "", tc.readErr
					}
					return tc.rawPayload, nil
				},
				refreshHostFn: func(context.Context, string, string) error {
					refreshCalls.Add(1)
					return errors.New("refresh unavailable")
				},
				stageKeychainFn: func(context.Context, string, string, string, string) error {
					stageCalls.Add(1)
					return nil
				},
				denialCooldown: 30 * time.Second,
				goos:           "darwin",
			})

			binDir := makeFakeAgyOnPath(t)
			env := []string{"PATH=" + binDir}
			_, _, err := stageMagiAntigravityWrapperWithCoordinator(context.Background(), coord, t.TempDir(), false, true, env)
			if !errors.Is(err, tc.wantSentinel) {
				t.Fatalf("expected error wrapping %v, got %v", tc.wantSentinel, err)
			}
			if got := refreshCalls.Load(); got != tc.wantRefreshCall {
				t.Fatalf("refreshHostFn calls = %d, want %d", got, tc.wantRefreshCall)
			}
			if stageCalls.Load() != 0 {
				t.Fatalf("stageKeychainFn must not be called on lookup failure, got %d", stageCalls.Load())
			}
			if strings.Contains(err.Error(), "1//secret-refresh") || strings.Contains(err.Error(), "ya29.expired-tok") {
				t.Fatalf("error leaked secret: %v", err)
			}

			// Second immediate call during denial/timeout cooldown must NOT re-query host keychain.
			if tc.wantCooldown {
				before := readCalls.Load()
				_, _, err2 := stageMagiAntigravityWrapperWithCoordinator(context.Background(), coord, t.TempDir(), false, true, env)
				if !errors.Is(err2, tc.wantSentinel) {
					t.Fatalf("cooldown call: expected %v, got %v", tc.wantSentinel, err2)
				}
				if readCalls.Load() != before {
					t.Fatalf("expected 0 keychain reads during cooldown, got %d -> %d", before, readCalls.Load())
				}
			}
		})
	}
}

func TestAntigravityOAuth_SingleflightCacheAndAccountIsolation(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 17, 6, 30, 0, 0, time.UTC)
	var readCalls atomic.Int32
	var stagedSecrets sync.Map // sandboxHome -> sanitizedSecret

	started := make(chan struct{})
	release := make(chan struct{})
	var startOnce sync.Once

	var curAccount atomic.Value
	curAccount.Store("antigravity")

	coord := newAntigravityOAuthCoordinator(agyOAuthBackend{
		nowFn:         func() time.Time { return now },
		userHomeDirFn: func() (string, error) { return "/mock-host-home", nil },
		accountFn:     func(string) string { return curAccount.Load().(string) },
		readHostSecretFn: func(_ context.Context, _ string, account string) (string, error) {
			readCalls.Add(1)
			if account == "antigravity" {
				startOnce.Do(func() { close(started) })
				<-release
				return makeMockAgyKeyringSecret("ya29.access-legacy-1", "1//refresh-legacy-never-leak", now.Add(50*time.Minute), false), nil
			}
			return makeMockAgyKeyringSecret("ya29.access-unified-2", "1//refresh-unified-never-leak", now.Add(50*time.Minute), true), nil
		},
		refreshHostFn: func(context.Context, string, string) error {
			t.Error("unexpected refresh call for fresh token")
			return nil
		},
		stageKeychainFn: func(_ context.Context, sbHome, account, sanitized, accessTok string) error {
			if strings.Contains(sanitized, "1//refresh-") {
				return errors.New("refresh_token leaked into staged keychain")
			}
			stagedSecrets.Store(sbHome, account+"|"+accessTok+"|"+sanitized)
			return nil
		},
		goos: "darwin",
	})

	binDir := makeFakeAgyOnPath(t)
	const workers = 8
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	homes := make([]string, workers)
	for i := 0; i < workers; i++ {
		homes[i] = t.TempDir()
		wg.Add(1)
		go func(home string) {
			defer wg.Done()
			_, tok, err := stageMagiAntigravityWrapperWithCoordinator(context.Background(), coord, home, false, true, []string{"PATH=" + binDir})
			if err != nil {
				errs <- err
				return
			}
			if tok != "ya29.access-legacy-1" {
				errs <- fmt.Errorf("unexpected token %q", tok)
			}
		}(homes[i])
	}

	<-started
	time.Sleep(20 * time.Millisecond)
	close(release)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}

	// All 8 concurrent callers for the same scope must coalesce into 1 host keychain read.
	if got := readCalls.Load(); got != 1 {
		t.Fatalf("expected 1 coalesced host keychain read for %d concurrent callers, got %d", workers, got)
	}

	// Immediate follow-up call within valid TTL reuses cached sanitized token (0 new keychain reads).
	if _, tok, err := stageMagiAntigravityWrapperWithCoordinator(context.Background(), coord, t.TempDir(), false, true, []string{"PATH=" + binDir}); err != nil || tok != "ya29.access-legacy-1" {
		t.Fatalf("cached reuse failed: tok=%q err=%v", tok, err)
	}
	if got := readCalls.Load(); got != 1 {
		t.Fatalf("expected short-lived cache hit (still 1 read), got %d", got)
	}

	// Switching to a different account ("antigravity-unified") must NOT reuse legacy account's cache.
	curAccount.Store("antigravity-unified")
	unifiedHome := t.TempDir()
	if _, tok, err := stageMagiAntigravityWrapperWithCoordinator(context.Background(), coord, unifiedHome, false, true, []string{"PATH=" + binDir}); err != nil || tok != "ya29.access-unified-2" {
		t.Fatalf("unified account lookup failed: tok=%q err=%v", tok, err)
	}
	if got := readCalls.Load(); got != 2 {
		t.Fatalf("expected separate host read for distinct account (total 2), got %d", got)
	}
	if v, ok := stagedSecrets.Load(evalOrAbs(unifiedHome)); !ok || !strings.HasPrefix(v.(string), "antigravity-unified|ya29.access-unified-2|") {
		t.Fatalf("expected isolated unified staged secret, got %v (ok=%v)", v, ok)
	}
}

func TestSandboxHomeLease_OverlappingCleanupPreservesLiveCredentials(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	kcDir := filepath.Join(home, "Library", "Keychains")
	if err := os.MkdirAll(kcDir, 0o700); err != nil {
		t.Fatal(err)
	}
	kcFile := filepath.Join(kcDir, "login.keychain-db")
	if err := os.WriteFile(kcFile, []byte("live-ephemeral-keychain"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Run 1 starts and holds lease.
	release1 := acquireSandboxHomeLease(home)
	// Run 2 overlaps on the same home before Run 1 finishes.
	release2 := acquireSandboxHomeLease(home)

	// Run 1 exits first: its deferred scrub MUST NOT delete live credentials while Run 2 is active.
	release1(func() {
		scrubEphemeralSessionSecrets(home, false)
	})
	if _, err := os.Stat(kcFile); err != nil {
		t.Fatalf("expected live keychain to survive overlapping Run 1 exit, stat err=%v", err)
	}

	// Run 2 exits last: refs drops to 0, so scrub now removes the ephemeral keychain cleanly.
	release2(func() {
		scrubEphemeralSessionSecrets(home, false)
	})
	if _, err := os.Stat(kcDir); !os.IsNotExist(err) {
		t.Fatalf("expected ephemeral Keychains dir scrubbed after last lease holder exits, stat err=%v", err)
	}
}

func TestAntigravityOAuth_RecoversAfterCooldownAndRedactsErrors(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 17, 7, 0, 0, 0, time.UTC)
	var timeMu sync.Mutex
	var failRead atomic.Bool
	failRead.Store(true)

	coord := newAntigravityOAuthCoordinator(agyOAuthBackend{
		nowFn: func() time.Time {
			timeMu.Lock()
			defer timeMu.Unlock()
			return now
		},
		userHomeDirFn: func() (string, error) { return "/mock-recovery-home", nil },
		accountFn:     func(string) string { return "antigravity" },
		readHostSecretFn: func(context.Context, string, string) (string, error) {
			if failRead.Load() {
				return "", fmt.Errorf("%w: user denied", ErrKeychainDenied)
			}
			return makeMockAgyKeyringSecret("ya29.recovered-tok-999", "1//refresh-never-exposed", now.Add(45*time.Minute), false), nil
		},
		refreshHostFn: func(context.Context, string, string) error { return nil },
		stageKeychainFn: func(context.Context, string, string, string, string) error {
			return nil
		},
		denialCooldown: 30 * time.Second,
		goos:           "darwin",
	})

	binDir := makeFakeAgyOnPath(t)
	env := []string{"PATH=" + binDir}

	// 1. Denied initially -> fails closed and enters cooldown.
	if _, _, err := stageMagiAntigravityWrapperWithCoordinator(context.Background(), coord, t.TempDir(), false, true, env); !errors.Is(err, ErrKeychainDenied) {
		t.Fatalf("expected ErrKeychainDenied, got %v", err)
	}

	// 2. Host auth recovers, but still inside cooldown -> still returns cached denial without hammering keychain.
	failRead.Store(false)
	if _, _, err := stageMagiAntigravityWrapperWithCoordinator(context.Background(), coord, t.TempDir(), false, true, env); !errors.Is(err, ErrKeychainDenied) {
		t.Fatalf("expected cooldown ErrKeychainDenied before cooldown expires, got %v", err)
	}

	// 3. Advance clock past cooldown -> recovers cleanly and returns new short-lived access token.
	timeMu.Lock()
	now = now.Add(31 * time.Second)
	timeMu.Unlock()
	adjEnv, tok, err := stageMagiAntigravityWrapperWithCoordinator(context.Background(), coord, t.TempDir(), false, true, env)
	if err != nil {
		t.Fatalf("expected recovery after cooldown, got %v", err)
	}
	if tok != "ya29.recovered-tok-999" {
		t.Fatalf("recovered token = %q, want ya29.recovered-tok-999", tok)
	}
	for _, kv := range adjEnv {
		if strings.Contains(kv, "ya29.recovered-tok-999") || strings.Contains(kv, "1//refresh-never-exposed") {
			t.Fatalf("secret leaked into child env: %q", kv)
		}
	}
}

func TestCLIDelegateMagiAntigravity_AbortsLaunchOnOAuthStagingFailure(t *testing.T) {
	// Not parallel: temporarily overrides package-level defaultAgyOAuth to simulate keychain denial.
	orig := defaultAgyOAuth
	t.Cleanup(func() { defaultAgyOAuth = orig })

	defaultAgyOAuth = newAntigravityOAuthCoordinator(agyOAuthBackend{
		userHomeDirFn: func() (string, error) { return "/mock-abort-home", nil },
		accountFn:     func(string) string { return "antigravity" },
		readHostSecretFn: func(context.Context, string, string) (string, error) {
			return "", fmt.Errorf("%w: user denied prompt", ErrKeychainDenied)
		},
		refreshHostFn: func(context.Context, string, string) error {
			return errors.New("should not refresh on denial")
		},
		stageKeychainFn: func(context.Context, string, string, string, string) error {
			return nil
		},
		goos: "darwin",
	})

	marker := filepath.Join(t.TempDir(), "magi-was-executed")
	binDir := t.TempDir()
	fakeMagi := filepath.Join(binDir, "magi")
	script := fmt.Sprintf("#!/bin/sh\necho ran > %q\nexit 0\n", marker)
	if err := os.WriteFile(fakeMagi, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	d := NewCLIDelegate(Config{
		Harness:          "magi",
		Model:            "antigravity/gemini-4",
		Zone:             zone.Secure,
		DisableOSSandbox: true,
		InterruptGrace:   time.Second,
	})

	_, err := d.Execute(context.Background(), port.ExecuteRequest{
		RunID:        "run-magi-fail-closed-269",
		CellPath:     t.TempDir(),
		Zone:         zone.Secure,
		Model:        "antigravity/gemini-4",
		DirectPrompt: "hello",
		Task: pact.Task{
			TaskID:   "case_solve",
			Seat:     "magi-neon",
			Zone:     zone.Secure,
			Delegate: "magi",
		},
	})
	if !errors.Is(err, ErrKeychainDenied) {
		t.Fatalf("expected CLIDelegate.Execute to abort with ErrKeychainDenied, got %v", err)
	}
	if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
		t.Fatalf("MAGI process must NOT be launched when OAuth wrapper staging fails (marker stat=%v)", statErr)
	}
}
