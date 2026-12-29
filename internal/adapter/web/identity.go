package web

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"golang.org/x/crypto/bcrypt"
	"golang.org/x/oauth2"
)

// IdentityProvider authenticates external identities. Node grants are resolved separately.
type IdentityProvider interface {
	Issuer() string
	LoginURL(state, nonce, verifier string) string
	Identify(context.Context, string, string, string) (string, time.Time, error)
}
type oidcLogin struct {
	issuer   string
	oauth    oauth2.Config
	verifier *oidc.IDTokenVerifier
}

func NewOIDC(ctx context.Context, issuer, id, secret, callback string) (IdentityProvider, error) {
	for _, v := range []string{issuer, callback} {
		if !validOIDCURL(v) {
			return nil, errors.New("OIDC issuer and callback require absolute HTTPS URLs")
		}
	}
	if id == "" {
		return nil, errors.New("missing OIDC client ID")
	}
	provider, err := oidc.NewProvider(ctx, issuer)
	if err != nil {
		return nil, err
	}
	ep := provider.Endpoint()
	var metadata struct {
		JWKS string `json:"jwks_uri"`
	}
	if err := provider.Claims(&metadata); err != nil {
		return nil, err
	}
	for _, v := range []string{ep.AuthURL, ep.TokenURL, metadata.JWKS} {
		if !strings.HasPrefix(v, "https://") {
			return nil, errors.New("OIDC provider requires HTTPS endpoints")
		}
	}
	return &oidcLogin{issuer, oauth2.Config{ClientID: id, ClientSecret: secret, Endpoint: ep, Scopes: []string{oidc.ScopeOpenID}, RedirectURL: callback}, provider.Verifier(&oidc.Config{ClientID: id})}, nil
}
func (o *oidcLogin) Issuer() string { return o.issuer }
func (o *oidcLogin) LoginURL(state, nonce, verifier string) string {
	return o.oauth.AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier))
}
func (o *oidcLogin) Identify(ctx context.Context, code, nonce, verifier string) (string, time.Time, error) {
	tok, err := o.oauth.Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if err != nil {
		return "", time.Time{}, err
	}
	raw, _ := tok.Extra("id_token").(string)
	verified, err := o.verifier.Verify(ctx, raw)
	if err != nil {
		return "", time.Time{}, err
	}
	var claims struct {
		AuthorizedParty string `json:"azp"`
	}
	if err := verified.Claims(&claims); err != nil {
		return "", time.Time{}, err
	}
	if (len(verified.Audience) > 1 || claims.AuthorizedParty != "") && claims.AuthorizedParty != o.oauth.ClientID {
		return "", time.Time{}, errors.New("invalid authorized party")
	}
	if verified.Nonce != nonce || verified.Subject == "" {
		return "", time.Time{}, errors.New("invalid login claims")
	}
	return verified.Subject, verified.Expiry, nil
}

type userGrant struct {
	WorkspaceRoles map[string]string `json:"workspace_roles,omitempty"`
	ManagedSeats   []string          `json:"managed_seats,omitempty"`
	Issuer         string            `json:"issuer"`
	Subject        string            `json:"subject"`
	Role           zone.CallerRole   `json:"role"`
	Scope          zone.Zone         `json:"scope"`
}

func (g userGrant) valid() bool {
	if g.Role == zone.RoleMember {
		for id, role := range g.WorkspaceRoles {
			if !workspace.ValidID(id) || !validWorkspaceRole(role) {
				return false
			}
		}
	} else if len(g.WorkspaceRoles) != 0 {
		return false
	}
	return g.Issuer != "" && strings.TrimSpace(g.Subject) != "" && len(g.Subject) <= 255 && g.Scope.Valid() && (g.Role == zone.RoleMember || g.Role == zone.RoleViewer || g.Role == zone.RoleOperator || g.Role == zone.RoleAdmin && g.Scope == zone.Secure)
}

type loginSession struct {
	grant  userGrant
	life   context.Context
	cancel context.CancelFunc
}
type nodeUsers struct {
	mu       sync.Mutex
	provider IdentityProvider
	path     string
	grants   []storedUser
	dummy    string
	checks   chan struct{}
	attempts map[string]attempts
	sessions map[string]*loginSession
}

func loadNodeUsers(provider IdentityProvider, path string) (*nodeUsers, error) {
	if provider == nil && path == "" {
		return nil, nil
	}
	if path == "" {
		return nil, errors.New("missing node user store")
	}
	u := &nodeUsers{provider: provider, path: path, sessions: make(map[string]*loginSession)}
	dummy, err := bcrypt.GenerateFromPassword([]byte("dummy authentication timing"), 12)
	if err != nil {
		return nil, err
	}
	u.dummy = string(dummy)
	u.checks = make(chan struct{}, 4)
	u.attempts = make(map[string]attempts)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return u, nil
	}
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(data, &u.grants); err != nil {
		return nil, err
	}
	for i, g := range u.grants {
		if !g.valid() || grantIndex(u.grants[:i], g.userGrant) >= 0 {
			return nil, errors.New("invalid or duplicate node grant")
		}
	}
	return u, nil
}
func grantIndex(rows []storedUser, g userGrant) int {
	return slices.IndexFunc(rows, func(r storedUser) bool { return r.Issuer == g.Issuer && r.Subject == g.Subject })
}
func (u *nodeUsers) update(g userGrant, remove bool) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	record := storedUser{userGrant: g}
	if i := grantIndex(u.grants, g); i >= 0 {
		record = u.grants[i]
		record.userGrant = g
	}
	return u.replaceLocked(record, remove)
}
func (u *nodeUsers) replaceLocked(record storedUser, remove bool) error {
	g := record.userGrant
	rows := slices.Clone(u.grants)
	i := grantIndex(rows, g)
	if remove {
		if i >= 0 {
			rows = slices.Delete(rows, i, i+1)
		}
	} else if i >= 0 {
		rows[i] = record
	} else {
		rows = append(rows, record)
	}
	if err := writeUserJSON(u.path, rows); err != nil {
		return err
	}
	u.grants = rows
	u.revokeLocked(g)
	return nil
}

func writeUserJSON(path string, value any) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".users-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(value)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}
	return nil
}
func (u *nodeUsers) revokeLocked(g userGrant) {
	for key, s := range u.sessions {
		if s.grant.Subject == g.Subject && s.grant.Issuer == g.Issuer {
			s.cancel()
			delete(u.sessions, key)
		}
	}
}
func (u *nodeUsers) sessionLocked(ctx context.Context, g userGrant, until time.Time) (string, error) {
	tok, err := randomHexToken()
	if err != nil {
		return "", err
	}
	if limit := time.Now().Add(8 * time.Hour); until.After(limit) {
		until = limit
	}
	life, cancel := context.WithDeadline(ctx, until)
	u.sessions[tok] = &loginSession{g, life, cancel}
	context.AfterFunc(life, func() { u.mu.Lock(); defer u.mu.Unlock(); delete(u.sessions, tok) })
	return tok, nil
}
func (u *nodeUsers) lookup(key string) *loginSession {
	if u == nil {
		return nil
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	s := u.sessions[key]
	if s != nil && s.life.Err() == nil {
		return s
	}
	return nil
}

func (s *Server) isHTTPSRequest(r *http.Request) bool {
	if r == nil || r.TLS != nil {
		return true
	}
	if IsLoopbackListenAddr(r.RemoteAddr) {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(r.Header.Get("Origin"))), "https://") {
			return true
		}
		if strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https") {
			return true
		}
	}
	return false
}
func (s *Server) authCookie(name, value, path string, age int) *http.Cookie {
	return &http.Cookie{Name: name, Value: value, Path: s.basePath + path, HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode, MaxAge: age}
}
func (s *Server) authCookieForRequest(r *http.Request, name, value, path string, age int) *http.Cookie {
	c := s.authCookie(name, value, path, age)
	c.Secure = s.isHTTPSRequest(r)
	return c
}
func (s *Server) flowCookieName() string {
	return "__Host-nerv-flow-" + loginParam(s.basePath, "mount")[:12]
}
func loginParam(secret, purpose string) string {
	sum := sha256.Sum256([]byte(purpose + "\x00" + secret))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}
func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.users == nil || s.users.provider == nil {
		http.NotFound(w, r)
		return
	}
	secret := oauth2.GenerateVerifier()
	http.SetCookie(w, s.authCookie(s.flowCookieName(), secret, "/", 300))
	http.Redirect(w, r, s.users.provider.LoginURL(loginParam(secret, "state"), loginParam(secret, "nonce"), secret), 302)
}
func (s *Server) callback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if s.users == nil || s.users.provider == nil {
		http.NotFound(w, r)
		return
	}
	flow, err := r.Cookie(s.flowCookieName())
	http.SetCookie(w, s.authCookie(s.flowCookieName(), "", "/", -1))
	if err != nil || len(flow.Value) != 43 || loginParam(flow.Value, "state") != r.URL.Query().Get("state") {
		writeJSONError(w, 403, "invalid login state")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	subject, exp, err := s.users.provider.Identify(ctx, r.URL.Query().Get("code"), loginParam(flow.Value, "nonce"), flow.Value)
	if err != nil {
		writeJSONError(w, 401, "external authentication failed")
		return
	}
	key, err := s.users.start(s.bgCtx, subject, exp)
	if err != nil {
		writeJSONError(w, 403, "no access grant for this identity on this node")
		return
	}
	http.SetCookie(w, s.authCookieForRequest(r, "nerv_sso", key, "/api/", 0))
	http.Redirect(w, r, s.basePath+"/", 303)
}
func (s *Server) manageUsers(w http.ResponseWriter, r *http.Request) {
	if s.authenticate(r) != privSecureManager {
		writeJSONError(w, 403, "node administrator required")
		return
	}
	u := s.users
	if u == nil {
		writeJSONError(w, 404, "external login is disabled")
		return
	}
	if r.Method == "GET" {
		u.mu.Lock()
		rows := make([]userGrant, 0, len(u.grants))
		for _, rec := range u.grants {
			rows = append(rows, rec.userGrant)
		}
		u.mu.Unlock()
		connNames := []string{}
		if conns, cErr := s.svc.ListConnectors(zone.Secure); cErr == nil {
			for _, c := range conns {
				connNames = append(connNames, c.Name)
			}
			slices.Sort(connNames)
		}
		peerCounts, metaRevs := s.workspacePeerCountsAndRevisions()
		writeNoStoreJSON(w, 200, map[string]any{"issuer": u.externalIssuer(), "users": rows, "workspace_contexts": workspaceContexts(s.svc.Workspaces(), zone.Secure), "workspace_peer_counts": peerCounts, "workspace_meta_revisions": metaRevs, "workspaces": s.svc.Workspaces(), "repositories": s.svc.ConfiguredRepoIDs(zone.Secure), "connectors": connNames})
		return
	}
	var g userGrant
	if !decodeRequiredJSONBody(w, r, &g) {
		return
	}
	if !g.valid() || (r.Method == "PUT" && g.Issuer != localIssuer && g.Issuer != u.externalIssuer()) {
		writeJSONError(w, 400, "invalid user grant")
		return
	}
	if r.Method == "PUT" {
		if s.svc.HasWorkspaces() && g.Role != zone.RoleMember && g.Role != zone.RoleAdmin {
			writeJSONError(w, 400, "select workspace roles for this account")
			return
		}
		for id := range g.WorkspaceRoles {
			if _, ok := s.svc.Workspace(id); !ok {
				writeJSONError(w, 400, "unknown workspace")
				return
			}
		}
	}
	if r.Method == "PUT" && len(g.ManagedSeats) > 0 {
		seats, err := s.svc.ListSeats(r.Context(), g.Scope)
		if err != nil {
			writeJSONError(w, 500, "cannot load seats")
			return
		}
		for _, id := range g.ManagedSeats {
			if _, ok := seats[id]; !ok || g.Role == zone.RoleViewer {
				writeJSONError(w, 400, "agent manager must have work access to the selected seats")
				return
			}
		}
	}
	if r.URL.Path == "/api/users/recovery" {
		code, err := u.issueRecovery(g)
		if err != nil {
			writeJSONError(w, 400, "cannot issue recovery code")
			return
		}
		writeNoStoreJSON(w, 200, map[string]string{"code": code})
		return
	}
	if r.Method == "POST" {
		u.mu.Lock()
		u.revokeLocked(g)
		u.mu.Unlock()
		writeNoStoreJSON(w, 200, map[string]bool{"ended": true})
		return
	}
	if err := u.update(g, r.Method == "DELETE"); err != nil {
		writeJSONError(w, 500, "could not persist user grant")
		return
	}
	writeNoStoreJSON(w, 200, map[string]bool{"saved": true})
}
func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if session := requestSession(r); session != nil {
		session.cancel()
	}
	http.SetCookie(w, s.authCookieForRequest(r, "nerv_sso", "", "/api/", -1))
	writeNoStoreJSON(w, 200, map[string]bool{"ended": true})
}
func (g userGrant) actor() string {
	return fmt.Sprintf("web:user:%x", sha256.Sum256([]byte(g.Issuer+"\x00"+g.Subject)))
}

func (s *Server) externalSession(r *http.Request) *loginSession {
	if s.users == nil || s.extractRequestCredential(r) != "" || r.Header.Get("Authorization") != "" {
		return nil
	}
	cookie, err := r.Cookie("nerv_sso")
	if err != nil {
		return nil
	}
	return s.users.lookup(cookie.Value)
}

type identityKey struct{}

func requestSession(r *http.Request) *loginSession {
	session, _ := r.Context().Value(identityKey{}).(*loginSession)
	return session
}
func canOperate(r *http.Request) bool {
	s := requestSession(r)
	return s != nil && s.grant.Role == zone.RoleOperator
}
func (s *Server) allowCaseWork(w http.ResponseWriter, r *http.Request, id string) bool {
	if id := r.Header.Get("X-Nerv-Workspace"); id != "" {
		c, err := s.svc.LoadCase(r.Context(), r.PathValue("caseID"))
		z, ok := s.authorizeZoneParam(w, r)
		if !ok {
			return false
		}
		if err != nil || c == nil || c.WorkspaceID != id || z == zone.Open && c.Zone != zone.Open {
			writeJSONError(w, 404, "case unavailable")
			return false
		}
		return true
	}
	session := requestSession(r)
	if session == nil || session.grant.Scope == zone.Secure {
		return true
	}
	c, err := s.svc.LoadCase(r.Context(), id)
	if err != nil || c == nil || c.Zone != zone.Open {
		writeJSONError(w, 404, "case unavailable")
		return false
	}
	return true
}

func (u *nodeUsers) externalIssuer() string {
	if u == nil || u.provider == nil {
		return ""
	}
	return u.provider.Issuer()
}
