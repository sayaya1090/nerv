package delegate

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// Only the coordinator contacts the operator's open identity provider. Do not
// expose its socket to the sandbox or accept a socket path from a seat.
type openCodexLogin struct {
	profile, seat, account, token string
}

type subscriptionGrant struct {
	Status  string `json:"status"`
	Token   string `json:"accessToken"`
	Account string `json:"chatgptAccountId"`
	Expires int64  `json:"expiresAt"`
}

var (
	errLoginMissing     = errors.New("codex_subscription_missing")
	errLoginExpired     = errors.New("codex_auth_expired")
	errLoginRevoked     = errors.New("codex_auth_revoked")
	errLoginUnsupported = errors.New("codex_auth_unsupported")
	errLoginUnavailable = errors.New("codex_broker_unavailable")
)

func (l *openCodexLogin) grant(ctx context.Context, refresh bool) (subscriptionGrant, error) {
	var empty subscriptionGrant
	path := os.Getenv("NERV_OPEN_CODEX_BROKER_SOCKET")
	if path == "" {
		return empty, errLoginMissing
	}
	if !filepath.IsAbs(path) || l.seat == "" || l.profile == "" {
		return empty, errLoginUnsupported
	}
	dir := filepath.Dir(path)
	real, err := filepath.EvalSymlinks(dir)
	if err != nil || real != dir {
		return empty, errLoginUnavailable
	}
	for _, p := range []string{dir, path} {
		fi, err := os.Lstat(p)
		if err != nil || (p == dir && (!fi.IsDir() || fi.Mode().Perm()&0077 != 0)) || (p == path && fi.Mode()&os.ModeSocket == 0) {
			return empty, errLoginUnavailable
		}
		st, ok := fi.Sys().(*syscall.Stat_t)
		if !ok || int(st.Uid) != os.Geteuid() {
			return empty, errLoginUnavailable
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", path)
	if err != nil {
		return empty, errLoginUnavailable
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	if conn.SetDeadline(deadline) != nil {
		return empty, errLoginUnavailable
	}
	if json.NewEncoder(conn).Encode(map[string]any{"zone": "open", "profile": l.profile, "seat_id": l.seat, "refresh": refresh}) != nil {
		return empty, errLoginUnavailable
	}
	var g subscriptionGrant
	dec := json.NewDecoder(io.LimitReader(conn, 32<<10))
	dec.DisallowUnknownFields()
	if dec.Decode(&g) != nil {
		return empty, errLoginUnavailable
	}
	switch g.Status {
	case "missing":
		return empty, errLoginMissing
	case "expired":
		return empty, errLoginExpired
	case "revoked":
		return empty, errLoginRevoked
	case "chatgpt":
	default:
		return empty, errLoginUnsupported
	}
	if g.Expires <= time.Now().Unix() {
		return empty, errLoginExpired
	}
	if g.Account == "" || strings.Count(g.Token, ".") != 2 || strings.HasPrefix(g.Token, "sk-") || strings.ContainsAny(g.Token+g.Account, " \r\n\t") {
		return empty, errLoginUnsupported
	}
	if l.account != "" && l.account != g.Account {
		return empty, errLoginRevoked
	}
	l.account = g.Account
	return g, nil
}

func (r *nativeRPC) loginOpen(ctx context.Context) error {
	g, err := r.login.grant(ctx, false)
	if err != nil {
		return err
	}
	if r.login.token == g.Token {
		return nil
	}
	r.loginSecrets = []string{g.Account, r.login.token, g.Token}
	r.login.token = g.Token
	resp, err := r.call(ctx, "account/login/start", map[string]string{"type": "chatgptAuthTokens", "accessToken": g.Token, "chatgptAccountId": g.Account})
	var result struct {
		Type string `json:"type"`
	}
	if err != nil {
		r.login.token = ""
		switch err {
		case errLoginExpired, errLoginRevoked, errLoginMissing, errLoginUnavailable, context.Canceled, context.DeadlineExceeded:
			return err
		}
		return errLoginUnsupported
	}
	if json.Unmarshal(resp, &result) != nil || result.Type != "chatgptAuthTokens" {
		r.login.token = ""
		return errLoginUnsupported
	}
	return nil
}

func (r *nativeRPC) refreshOpen(ctx context.Context, m rpcMessage) error {
	var params struct {
		Previous string `json:"previousAccountId"`
		Reason   string `json:"reason"`
	}
	if json.Unmarshal(m.Params, &params) != nil || params.Reason != "unauthorized" || r.login.account == "" || (params.Previous != "" && params.Previous != r.login.account) {
		return errLoginUnsupported
	}
	g, err := r.login.grant(ctx, true)
	if err == nil && g.Token == r.login.token {
		err = errLoginExpired
	}
	if err != nil {
		_ = r.input.Encode(map[string]any{"id": m.ID, "error": map[string]any{"code": -32001, "message": err.Error()}})
		return err
	}
	r.loginSecrets = []string{g.Account, r.login.token, g.Token}
	r.login.token = g.Token
	return r.input.Encode(map[string]any{"id": m.ID, "result": map[string]string{"accessToken": g.Token, "chatgptAccountId": g.Account}})
}

// Handle subscription messages in both setup and turn loops. Never forward
// account/login/completed.error, which is supplied by the external provider.
func (r *nativeRPC) handleLoginMessage(ctx context.Context, m rpcMessage) (bool, error) {
	if r.login == nil {
		return false, nil
	}
	switch m.Method {
	case "account/chatgptAuthTokens/refresh":
		if len(m.ID) == 0 {
			return true, errLoginUnsupported
		}
		return true, r.refreshOpen(ctx, m)
	case "account/login/completed":
		var result struct{ Success bool }
		if json.Unmarshal(m.Params, &result) != nil || !result.Success {
			return true, errLoginUnsupported
		}
		return true, nil
	}
	return false, nil
}
