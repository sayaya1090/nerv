package delegate

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/port"
)

func TestSyncNativeHarnessCredentials_HashSkipAndRefresh(t *testing.T) {
	t.Parallel()
	hostHome := t.TempDir()
	sandboxHome := t.TempDir()

	// Seed host credentials for claude & codex (both staged by magi) and opencode.
	writeHost := func(rel, content string) {
		t.Helper()
		p := filepath.Join(hostHome, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeHost(".claude/.credentials.json", `{"token":"claude-v1"}`)
	writeHost(".codex/auth.json", `{"token":"codex-v1"}`)
	writeHost(".local/share/opencode/auth.json", `{"token":"opencode-v1"}`)

	origHome := userHomeDirForCredSync
	origRead := readHostClaudeKeychainSecretFunc
	origWrite := writeEphemeralClaudeKeychainSecretFn
	origPlat := enableKeychainSyncForPlatform
	t.Cleanup(func() {
		userHomeDirForCredSync = origHome
		readHostClaudeKeychainSecretFunc = origRead
		writeEphemeralClaudeKeychainSecretFn = origWrite
		enableKeychainSyncForPlatform = origPlat
	})

	var mu sync.Mutex
	hostKeychainSecret := `{"claudeAiOauth":{"accessToken":"kc-v1"}}`
	var writtenSecrets []string

	userHomeDirForCredSync = func() (string, error) { return hostHome, nil }
	enableKeychainSyncForPlatform = func() bool { return true }
	readHostClaudeKeychainSecretFunc = func(h, sb string) (string, bool) {
		mu.Lock()
		defer mu.Unlock()
		return hostKeychainSecret, true
	}
	writeEphemeralClaudeKeychainSecretFn = func(h, sb, secret string) error {
		mu.Lock()
		writtenSecrets = append(writtenSecrets, secret)
		mu.Unlock()
		return nil
	}

	state := newNativeCredentialSyncState()

	// 1. Initial sync stages files + keychain.
	syncNativeHarnessCredentials("magi", sandboxHome, state, true)
	if got, err := os.ReadFile(filepath.Join(sandboxHome, ".claude", ".credentials.json")); err != nil || string(got) != `{"token":"claude-v1"}` {
		t.Fatalf("initial claude creds = %q, err=%v", string(got), err)
	}
	if got, err := os.ReadFile(filepath.Join(sandboxHome, ".codex", "auth.json")); err != nil || string(got) != `{"token":"codex-v1"}` {
		t.Fatalf("initial codex creds = %q, err=%v", string(got), err)
	}
	if len(writtenSecrets) != 1 || writtenSecrets[0] != `{"claudeAiOauth":{"accessToken":"kc-v1"}}` {
		t.Fatalf("expected 1 keychain write, got %v", writtenSecrets)
	}

	// 2. Unchanged host credentials with force=false must skip redundant keychain write.
	syncNativeHarnessCredentials("magi", sandboxHome, state, false)
	if len(writtenSecrets) != 1 {
		t.Fatalf("expected unchanged sync to skip keychain write, got %d writes", len(writtenSecrets))
	}

	// 3. Host rotates Claude file, Codex file, and Keychain secret -> next pre-turn sync refreshes all.
	writeHost(".claude/.credentials.json", `{"token":"claude-v2"}`)
	writeHost(".codex/auth.json", `{"token":"codex-v2"}`)
	mu.Lock()
	hostKeychainSecret = `{"claudeAiOauth":{"accessToken":"kc-v2"}}`
	mu.Unlock()

	syncNativeHarnessCredentials("magi", sandboxHome, state, false)
	if got, err := os.ReadFile(filepath.Join(sandboxHome, ".claude", ".credentials.json")); err != nil || string(got) != `{"token":"claude-v2"}` {
		t.Fatalf("refreshed claude creds = %q, err=%v", string(got), err)
	}
	if got, err := os.ReadFile(filepath.Join(sandboxHome, ".codex", "auth.json")); err != nil || string(got) != `{"token":"codex-v2"}` {
		t.Fatalf("refreshed codex creds = %q, err=%v", string(got), err)
	}
	if len(writtenSecrets) != 2 || writtenSecrets[1] != `{"claudeAiOauth":{"accessToken":"kc-v2"}}` {
		t.Fatalf("expected 2nd keychain write with kc-v2, got %v", writtenSecrets)
	}

	// 4. force=true re-writes even when unchanged.
	syncNativeHarnessCredentials("magi", sandboxHome, state, true)
	if len(writtenSecrets) != 3 {
		t.Fatalf("expected force=true to trigger 3rd keychain write, got %d", len(writtenSecrets))
	}

	// 5. opencode also refreshes when host auth.json rotates.
	ocSandbox := t.TempDir()
	ocState := newNativeCredentialSyncState()
	syncNativeHarnessCredentials("opencode", ocSandbox, ocState, true)
	writeHost(".local/share/opencode/auth.json", `{"token":"opencode-v2"}`)
	syncNativeHarnessCredentials("opencode", ocSandbox, ocState, false)
	if got, err := os.ReadFile(filepath.Join(ocSandbox, ".local", "share", "opencode", "auth.json")); err != nil || string(got) != `{"token":"opencode-v2"}` {
		t.Fatalf("refreshed opencode creds = %q, err=%v", string(got), err)
	}
}

func TestNativeTurns_PreTurnCredSyncAndAuthFailureForcesNextSync(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	d := NewCLIDelegate(Config{
		Harness:        "magi",
		WorkerContext:  ctx,
		InterruptGrace: time.Second,
	})

	var syncMu sync.Mutex
	var forceCalls []bool

	w := &consultWorker{
		ctx:    ctx,
		stop:   cancel,
		retire: make(chan struct{}),
		turns:  make(chan residentTurn),
		done:   make(chan struct{}),
		syncCreds: func(force bool) {
			syncMu.Lock()
			forceCalls = append(forceCalls, force)
			syncMu.Unlock()
		},
	}

	exited := make(chan struct{})
	turnNum := 0
	go func() {
		defer close(w.done)
		_ = d.nativeTurns(w, exited, func(tctx context.Context, tr residentTurn) (port.RunOutput, error) {
			turnNum++
			if turnNum == 1 && tr.output != nil {
				// Simulate Magi council member logging auth failure in stream even when main turn succeeds.
				tr.output("council member claude failed: Not logged in · Please run /login")
			}
			return port.RunOutput{Text: "ok"}, nil
		})
	}()

	send := func(id string) {
		t.Helper()
		tr := residentTurn{
			ctx:    ctx,
			id:     id,
			prompt: "ping",
			output: func(string) {},
			reply:  make(chan turnResult, 1),
		}
		w.turns <- tr
		res := <-tr.reply
		if res.err != nil {
			t.Fatalf("turn %s failed: %v", id, res.err)
		}
	}

	send("turn-1") // normal sync (force=false), emits "Not logged in · Please run /login"
	send("turn-2") // must force resync (force=true)
	send("turn-3") // back to normal sync (force=false)

	close(w.retire)
	<-w.done

	syncMu.Lock()
	defer syncMu.Unlock()
	want := []bool{false, true, false}
	if len(forceCalls) != len(want) {
		t.Fatalf("syncCreds calls = %v, want %v", forceCalls, want)
	}
	for i := range want {
		if forceCalls[i] != want[i] {
			t.Fatalf("syncCreds[%d] force = %v, want %v (all=%v)", i, forceCalls[i], want[i], forceCalls)
		}
	}
}
