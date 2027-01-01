package delegate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"syscall"
	"time"

	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type managedCodex struct {
	root  string
	slots sync.Map
	start func(context.Context, string) (*nativeRPC, func(), error)
}
type codexSlot struct {
	use    sync.Mutex
	mu     sync.Mutex
	cancel context.CancelFunc
}

func NewManagedCodex(state string) port.ManagedCodex {
	if state != "" {
		state, _ = filepath.Abs(state)
	}
	return &managedCodex{root: state, start: startTrustedCodex}
}

var errManagedScope = errors.New("codex_scope_denied")
var errManagedModel = errors.New("codex_model_unsupported")
var errManagedPending = errors.New("codex_login_pending")
var deviceCode = regexp.MustCompile("^[A-Za-z0-9-]{4,32}$")

func managedHash(v any) string {
	data, _ := json.Marshal(v)
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

// Use a dedicated per-binding CLI home outside any session or checkout.
// NERV never parses credentials. Only the official CLI manages its login.
func privateCodexDir(path string) error {
	if err := os.Mkdir(path, 0700); err != nil && !os.IsExist(err) {
		return errLoginUnavailable
	}
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
		return errLoginUnavailable
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(st.Uid) != os.Geteuid() {
		return errLoginUnavailable
	}
	return nil
}
func (m *managedCodex) acquire(ctx context.Context, b port.ManagedBinding, revoke bool) (context.Context, string, func(), error) {
	if b.Workspace == "" || b.Seat == "" || b.Profile == "" || b.Model == "" || m.root == "" {
		return nil, "", nil, errManagedScope
	}
	key := managedHash([]any{zone.Open, b})
	v, _ := m.slots.LoadOrStore(key, &codexSlot{})
	slot := v.(*codexSlot)
	slot.mu.Lock()
	defer slot.mu.Unlock()
	if revoke {
		if slot.cancel != nil {
			slot.cancel()
		}
		slot.use.Lock()
	} else if !slot.use.TryLock() {
		return nil, "", nil, errManagedPending
	}
	root, err := filepath.EvalSymlinks(m.root)
	dir := filepath.Join(root, "open-codex-private")
	home := filepath.Join(dir, key)
	if err != nil || !filepath.IsAbs(root) || privateCodexDir(dir) != nil || privateCodexDir(home) != nil {
		slot.use.Unlock()
		return nil, "", nil, errLoginUnavailable
	}
	ctx, cancel := context.WithCancel(ctx)
	slot.cancel = cancel
	return ctx, home, func() { cancel(); slot.use.Unlock() }, nil
}

func markCodex(home, value string) error {
	f, err := os.CreateTemp(home, ".approval-")
	if err != nil {
		return errLoginUnavailable
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(value)
	if f.Close() != nil || err != nil || os.Rename(f.Name(), filepath.Join(home, "approval")) != nil {
		return errLoginUnavailable
	}
	return nil
}

func approval(home string) (string, error) {
	data, err := os.ReadFile(filepath.Join(home, "approval"))
	if os.IsNotExist(err) {
		return "", errLoginMissing
	}
	if err != nil {
		return "", errLoginUnavailable
	}
	if string(data) == "revoked" {
		return "", errLoginRevoked
	}
	return string(data), nil
}

func validManaged(b port.ManagedBinding, ep zone.EndpointProfile) bool {
	_, ok := ep.ResolveModel(b.Model)
	return ok && ep.Name == b.Profile && ep.AuthMode == zone.AuthModeManagedCodex && ep.ValidateOpenCodex() == nil
}

func (m *managedCodex) Control(ctx context.Context, b port.ManagedBinding, action string, ep zone.EndpointProfile) (port.ManagedStatus, error) {
	var empty port.ManagedStatus
	if action != "revoke" && !validManaged(b, ep) {
		return empty, errManagedScope
	}
	if action == "login" {
		return m.login(ctx, b)
	}
	if action != "revoke" && action != "test" && action != "approve" {
		return empty, errLoginUnsupported
	}
	ctx, home, release, err := m.acquire(ctx, b, action == "revoke")
	if err != nil {
		return empty, err
	}
	defer release()
	if action == "revoke" {
		if markCodex(home, "revoked") != nil || os.RemoveAll(filepath.Join(home, "cli")) != nil {
			return empty, errLoginUnavailable
		}
		return port.ManagedStatus{Status: "revoked"}, nil
	}
	state, err := approval(home)
	if err != nil {
		return empty, err
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	r, closeRPC, err := m.start(ctx, filepath.Join(home, "cli"))
	if err != nil {
		return empty, err
	}
	defer closeRPC()
	id, err := checkAccount(ctx, r, b, ep)
	if err != nil {
		return empty, err
	}
	tested := "tested:" + id
	if state != tested && state != id && !(state == "pending" && action == "test") {
		return empty, errManagedScope
	}
	if _, err := r.startManagedThread(ctx, b, ep, false); err != nil {
		return empty, err
	}
	if state == "pending" {
		if markCodex(home, tested) != nil {
			return empty, errLoginUnavailable
		}
	}
	if action == "approve" {
		if markCodex(home, id) != nil {
			return empty, errLoginUnavailable
		}
		state = id
	}
	if state == id {
		return port.ManagedStatus{Status: "approved"}, nil
	}
	return port.ManagedStatus{Status: "ready"}, nil
}

func (m *managedCodex) login(req context.Context, b port.ManagedBinding) (port.ManagedStatus, error) {
	var empty port.ManagedStatus
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	ctx, home, release, err := m.acquire(ctx, b, false)
	if err != nil {
		cancel()
		return empty, err
	}
	background := false
	finish := func() {}
	defer func() {
		if !background {
			finish()
			release()
			cancel()
		}
	}()
	if _, err := approval(home); err != errLoginMissing && err != errLoginRevoked {
		return empty, errManagedScope
	}
	dir := filepath.Join(home, "cli")
	if os.RemoveAll(dir) != nil || privateCodexDir(dir) != nil {
		return empty, errLoginUnavailable
	}
	r, stop, err := m.start(ctx, dir)
	if err != nil {
		return empty, err
	}
	finish = stop
	setup, done := context.WithTimeout(req, 45*time.Second)
	defer done()
	raw, err := r.call(setup, "account/login/start", map[string]string{"type": "chatgptDeviceCode"})
	var result struct{ Type, VerificationURL, UserCode, LoginID string }
	if err != nil || json.Unmarshal(raw, &result) != nil || result.Type != "chatgptDeviceCode" || result.LoginID == "" || result.VerificationURL != "https://auth.openai.com/codex/device" || !deviceCode.MatchString(result.UserCode) {
		return empty, errLoginUnsupported
	}
	if markCodex(home, "pending") != nil {
		return empty, errLoginUnavailable
	}
	background = true
	go func() {
		defer cancel()
		defer release()
		defer stop()
		for {
			select {
			case <-ctx.Done():
				return
			case msg, ok := <-r.frames:
				if !ok {
					return
				}
				var ev struct {
					LoginID string
					Success bool
				}
				if msg.Method == "account/login/completed" && json.Unmarshal(msg.Params, &ev) == nil && ev.LoginID == result.LoginID {
					if !ev.Success {
						_ = markCodex(home, "revoked")
					}
					return
				}
			}
		}
	}()
	return port.ManagedStatus{Status: "pending", URL: result.VerificationURL, Code: result.UserCode}, nil
}

func checkAccount(ctx context.Context, r *nativeRPC, b port.ManagedBinding, ep zone.EndpointProfile) (string, error) {
	raw, err := r.call(ctx, "account/read", map[string]bool{"refreshToken": true})
	var account struct {
		UserID  string
		Account struct{ Type, Email, WorkspaceName string }
	}
	if err != nil || json.Unmarshal(raw, &account) != nil || account.Account.Type != "chatgpt" || (account.UserID == "" && account.Account.Email == "") {
		return "", errLoginExpired
	}
	cursor := ""
	for range 16 {
		params := map[string]any{"limit": 100, "includeHidden": false}
		if cursor != "" {
			params["cursor"] = cursor
		}
		raw, err = r.call(ctx, "model/list", params)
		var page struct {
			Data []struct {
				Model  string
				Hidden bool
			}
			NextCursor string
		}
		if err != nil || json.Unmarshal(raw, &page) != nil {
			return "", errLoginUnavailable
		}
		for _, model := range page.Data {
			if model.Model == b.Model && !model.Hidden {
				return managedHash([]any{b, ep, account}), nil
			}
		}
		cursor = page.NextCursor
		if cursor == "" {
			break
		}
	}
	return "", errManagedModel
}
