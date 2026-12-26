package web

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestExternalNodeAccess(t *testing.T) {
	t.Parallel()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	var issuer string
	encode := base64.RawURLEncoding.EncodeToString
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"issuer": issuer, "authorization_endpoint": issuer + "/authorize", "token_endpoint": issuer + "/token", "jwks_uri": issuer + "/keys"})
	})
	mux.HandleFunc("/keys", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"keys": []any{map[string]string{"kty": "RSA", "kid": "one", "use": "sig", "n": encode(key.N.Bytes()), "e": "AQAB"}}})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		verifier := r.FormValue("code_verifier")
		if verifier == "" {
			http.Error(w, "missing PKCE", 400)
			return
		}
		claims := map[string]any{"iss": issuer, "sub": "user-1", "aud": "nerv", "nonce": loginParam(verifier, "nonce"), "exp": time.Now().Add(time.Hour).Unix(), "iat": time.Now().Unix()}
		if r.FormValue("code") == "bad" {
			claims["nonce"] = "wrong"
		}
		payload, _ := json.Marshal(claims)
		unsigned := encode([]byte(`{"alg":"RS256","kid":"one"}`)) + "." + encode(payload)
		digest := sha256.Sum256([]byte(unsigned))
		sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
		if err != nil {
			t.Error(err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"access_token": "test", "token_type": "Bearer", "id_token": unsigned + "." + encode(sig)})
	})
	idp := httptest.NewTLSServer(mux)
	defer idp.Close()
	issuer = idp.URL
	ctx := oidc.ClientContext(context.Background(), idp.Client())
	provider, err := NewOIDC(ctx, issuer, "nerv", "", "https://localhost/auth/callback")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "users.json")
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(store, declass.New())
	if _, err = svc.OpenCase(ctx, "CASE-PRIVATE", "private", zone.Secure, 5, 1); err != nil {
		t.Fatal(err)
	}
	if _, err = svc.OpenCase(ctx, "CASE-OPEN", "open", zone.Open, 5, 1); err != nil {
		t.Fatal(err)
	}
	srv, err := NewServer(svc, store, Config{IdentityProvider: provider, UserFile: path})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	call := func(method, path, body, key string, cookie *http.Cookie, status int) *http.Response {
		t.Helper()
		r := httptest.NewRequestWithContext(ctx, method, "https://localhost"+path, strings.NewReader(body))
		if key != "" {
			r.Header.Set("X-Nerv-Token", key)
		}
		if cookie != nil {
			r.AddCookie(cookie)
			r.Header.Set("Origin", "https://localhost")
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, r)
		if rec.Code != status {
			t.Fatalf("%s %s: got %d, wanted %d: %s", method, path, rec.Code, status, rec.Body.String())
		}
		return rec.Result()
	}
	login := func(code string, status int) *http.Cookie {
		t.Helper()
		redirect := call("GET", "/auth/login", "", "", nil, 302)
		location, _ := url.Parse(redirect.Header.Get("Location"))
		flow := redirect.Cookies()[0]
		if location.Query().Get("code_challenge_method") != "S256" || !flow.Secure || !flow.HttpOnly {
			t.Fatal("missing PKCE or cookie protection")
		}
		call("GET", "/auth/callback?code=ok&state=wrong", "", "", flow, 403)
		res := call("GET", "/auth/callback?code="+code+"&state="+location.Query().Get("state"), "", "", flow, status)
		for _, cookie := range res.Cookies() {
			if cookie.Name == "nerv_sso" {
				return cookie
			}
		}
		return nil
	}
	body := func(role zone.CallerRole) string {
		raw, _ := json.Marshal(userGrant{Issuer: issuer, Subject: "user-1", Role: role, Scope: zone.Open})
		return string(raw)
	}
	login("ok", 403)
	call("PUT", "/api/users", body("viewer"), srv.Token(), nil, 200)
	login("bad", 401)
	viewer := login("ok", 303)
	if viewer == nil || !viewer.Secure || !viewer.HttpOnly {
		t.Fatal("missing session")
	}
	call("GET", "/api/menus?zone=secure", "", "", viewer, 403)
	call("GET", "/api/cluster?zone=secure", "", "", viewer, 403)
	call("GET", "/api/cluster?zone=open", "", "", viewer, 200)
	call("POST", "/api/remote-handoffs?zone=open", "{}", "", viewer, 403)
	call("GET", "/api/users", "", "", viewer, 403)
	call("POST", "/api/cases/CASE-OPEN/solve", "{}", "", viewer, 403)
	call("PUT", "/api/users", body("operator"), srv.Token(), nil, 200)
	call("GET", "/api/menus", "", "", viewer, 401)
	operator := login("ok", 303)
	call("POST", "/api/cases/CASE-PRIVATE/solve", "{}", "", operator, 404)
	call("POST", "/api/cases/CASE-OPEN/solve", "{}", "", operator, 503) // authorized; no execution engine in this fixture
	call("POST", "/api/seats", "{}", "", operator, 403)
	ticket := call("POST", "/api/stream/ticket", "", "", operator, 200)
	var out struct{ Ticket string }
	json.NewDecoder(ticket.Body).Decode(&out)
	call("POST", "/api/users/end-sessions", body("operator"), srv.Token(), nil, 200)
	if _, ok := srv.stream.consume(out.Ticket); ok {
		t.Fatal("revoked ticket still usable")
	}
	call("GET", "/api/menus", "", "", operator, 401)
	again := login("ok", 303)
	call("POST", "/api/logout", "", "", again, 200)
	call("GET", "/api/menus", "", "", again, 401)
	saved, err := loadNodeUsers(provider, path)
	if err != nil || len(saved.grants) != 1 {
		t.Fatal("grant not persisted", err)
	}
	call("DELETE", "/api/users", body("operator"), srv.Token(), nil, 200)
	login("ok", 403)
}
