package web

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

const localIssuer = "urn:nerv:local"

type storedUser struct {
	userGrant
	Hash     string `json:"password_hash,omitempty"`
	Recovery string `json:"recovery_hash,omitempty"`
	Deadline int64  `json:"recovery_expires,omitempty"`
}
type attempts struct {
	count   int
	expires time.Time
}

// A recovery code is shown once. Resetting a credential also invalidates all sessions.
func (u *nodeUsers) issueRecovery(g userGrant) (string, error) {
	code, err := randomHexToken()
	if err != nil {
		return "", err
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	i := grantIndex(u.grants, g)
	if i < 0 || g.Issuer != localIssuer {
		return "", errors.New("local user unavailable")
	}
	record := u.grants[i]
	sum := sha256.Sum256([]byte(code))
	delete(u.attempts, "user:"+g.Subject)
	record.Hash = ""
	record.Recovery = hex.EncodeToString(sum[:])
	record.Deadline = time.Now().Add(15 * time.Minute).Unix()
	if err = u.replaceLocked(record, false); err != nil {
		return "", err
	}
	return code, nil
}
func (u *nodeUsers) reserveAttempt(name, address string) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	now := time.Now()
	for key, v := range u.attempts {
		if !v.expires.After(now) {
			delete(u.attempts, key)
		}
	}
	// Only known accounts get a separate bucket. Unknown usernames share a bucket per IP.
	keys := []string{"ip:" + address}
	if grantIndex(u.grants, userGrant{Issuer: localIssuer, Subject: name}) >= 0 {
		keys = append(keys, "user:"+name)
	}
	for i, key := range keys {
		limit := 30
		if i > 0 {
			limit = 8
		}
		if u.attempts[key].count >= limit {
			return false
		}
	}
	if len(u.attempts) > 8192 {
		return false
	}
	for _, key := range keys {
		v := u.attempts[key]
		if v.count == 0 {
			v.expires = now.Add(10 * time.Minute)
		}
		v.count++
		u.attempts[key] = v
	}
	return true
}
func (s *Server) localPassword(w http.ResponseWriter, r *http.Request) {
	u := s.users
	if u == nil {
		http.NotFound(w, r)
		return
	}
	// Browser credentials must only be sent over TLS (or loopback development).
	if !s.checkOrigin(r) || r.Header.Get("Origin") == "" {
		writeJSONError(w, 403, "same-origin login required")
		return
	}
	loopbackProxy := IsLoopbackListenAddr(r.RemoteAddr) && strings.HasPrefix(r.Header.Get("Origin"), "https://")
	if r.TLS == nil && !loopbackProxy && !(IsLoopbackListenAddr(r.Host) && IsLoopbackListenAddr(r.RemoteAddr)) {
		writeJSONError(w, 403, "HTTPS required")
		return
	}
	var req struct{ Subject, Password, Code string }
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	if len(req.Subject) > 255 || req.Subject == "" || len(req.Password) > 72 || req.Password == "" {
		writeJSONError(w, 400, "invalid login fields")
		return
	}
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	select {
	case u.checks <- struct{}{}:
		defer func() { <-u.checks }()
	default:
		writeJSONError(w, 429, "login busy")
		return
	}
	if !u.reserveAttempt(req.Subject, ip) {
		writeJSONError(w, 429, "too many attempts; try again in 10 minutes")
		return
	}
	grant := userGrant{Issuer: localIssuer, Subject: req.Subject}
	u.mu.Lock()
	i := grantIndex(u.grants, grant)
	var snapshot storedUser
	if i >= 0 {
		snapshot = u.grants[i]
	}
	u.mu.Unlock()
	var replacement []byte
	if r.URL.Path == "/auth/recover" {
		if len(req.Password) < 8 {
			writeJSONError(w, 400, "use a password of 8 to 72 bytes")
			return
		}
		sum := sha256.Sum256([]byte(req.Code))
		if snapshot.Deadline <= time.Now().Unix() || subtle.ConstantTimeCompare([]byte(hex.EncodeToString(sum[:])), []byte(snapshot.Recovery)) != 1 {
			writeJSONError(w, 401, "invalid or expired recovery code")
			return
		}
		var err error
		replacement, err = bcrypt.GenerateFromPassword([]byte(req.Password), 12)
		if err != nil {
			writeJSONError(w, 500, "password unavailable")
			return
		}
	} else {
		hash := snapshot.Hash
		if hash == "" {
			hash = u.dummy
		}
		if bcrypt.CompareHashAndPassword([]byte(hash), []byte(req.Password)) != nil || snapshot.Hash == "" {
			writeJSONError(w, 401, "invalid credentials")
			return
		}
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	i = grantIndex(u.grants, grant)
	if i < 0 || u.grants[i].Hash != snapshot.Hash || u.grants[i].Recovery != snapshot.Recovery {
		writeJSONError(w, 401, "credentials changed")
		return
	}
	if replacement != nil {
		if snapshot.Deadline <= time.Now().Unix() {
			writeJSONError(w, 401, "expired recovery code")
			return
		}
		snapshot.userGrant = u.grants[i].userGrant
		snapshot.Hash = string(replacement)
		snapshot.Recovery = ""
		snapshot.Deadline = 0
		if err := u.replaceLocked(snapshot, false); err != nil {
			writeJSONError(w, 500, "cannot save password")
			return
		}
	}
	delete(u.attempts, "user:"+req.Subject)
	key, err := u.sessionLocked(s.bgCtx, u.grants[i].userGrant, time.Now().Add(8*time.Hour))
	if err != nil {
		writeJSONError(w, 500, "session unavailable")
		return
	}
	http.SetCookie(w, s.authCookieForRequest(r, "nerv_sso", key, "/api/", 0))
	writeNoStoreJSON(w, 200, map[string]bool{"ok": true})
}
func (u *nodeUsers) start(ctx context.Context, subject string, until time.Time) (string, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	i := grantIndex(u.grants, userGrant{Issuer: u.provider.Issuer(), Subject: subject})
	if i < 0 || !until.After(time.Now()) {
		return "", errors.New("no active node grant")
	}
	return u.sessionLocked(ctx, u.grants[i].userGrant, until)
}
