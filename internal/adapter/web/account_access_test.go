package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/nodecatalog"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestRemoteInboxAgentManager(t *testing.T) {
	t.Parallel()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	userFile := filepath.Join(t.TempDir(), "users.json")
	s, err := NewServer(app.NewService(store, declass.New()), store, Config{UserFile: userFile})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	dir := t.TempDir()
	for _, seat := range []string{"alpha", "beta"} {
		job := nodecatalog.Handoff{Node: "peer", Receipt: nodecatalog.Receipt{Status: "pending"}, RemoteRequest: port.RemoteRequest{ID: seat, Seat: seat, Zone: zone.Secure, Expires: time.Now().Add(time.Hour)}}
		b, err := json.Marshal(job)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(dir, "peer~"+seat+".json"), b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	s.nodeCatalog = &nodecatalog.Catalog{}
	if err = s.nodeCatalog.EnableHandoffs(dir, nil); err != nil {
		t.Fatal(err)
	}
	call := func(method, path, body, credential string, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "https://localhost"+path, strings.NewReader(body))
		r.Header.Set("Origin", "https://localhost")
		if credential == s.Token() {
			r.Header.Set("X-Nerv-Token", credential)
		} else if credential != "" {
			r.AddCookie(&http.Cookie{Name: "nerv_sso", Value: credential})
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: %d, expected %d", method, path, w.Code, status)
		}
		return w
	}
	grant := userGrant{Subject: "alice", Issuer: localIssuer, Role: "operator", Scope: zone.Secure, ManagedSeats: []string{"alpha"}}
	if err = s.users.update(grant, false); err != nil {
		t.Fatal(err)
	}
	code, err := s.users.issueRecovery(grant)
	if err != nil {
		t.Fatal(err)
	}
	shortRecovery := `{"subject":"alice","password":"1234567","code":"` + code + `"}`
	if got := call("POST", "/auth/recover", shortRecovery, "", 400).Body.String(); !strings.Contains(got, "8 to 72 bytes") {
		t.Fatalf("expected 8-byte minimum password error, got %s", got)
	}
	passwordBody := `{"subject":"alice","password":"pass1234"}`
	recovery := strings.TrimSuffix(passwordBody, "}") + `,"code":"` + code + `"}`
	call("POST", "/auth/recover", recovery, "", 200)
	call("POST", "/auth/recover", recovery, "", 401)
	cookie := call("POST", "/auth/password", passwordBody, "", 200).Result().Cookies()[0].Value
	inbox := "/api/inbox?zone=secure"
	snapshot := call("GET", inbox, "", cookie, 200).Body.String()
	if !strings.Contains(snapshot, `"seat":"alpha"`) || strings.Contains(snapshot, "beta") {
		t.Fatal("incorrect manager inbox")
	}
	call("POST", "/api/remote-handoffs?zone=secure", `{"node":"peer","id":"beta","action":"approve","seat":"alpha"}`, cookie, 403)
	// Node admin token (privSecureManager) sees all zone remote handoffs in /api/menus, /api/inbox, and /api/remote-handoffs.
	adminMenus := call("GET", "/api/menus?zone=secure", "", s.Token(), 200).Body.String()
	if !strings.Contains(adminMenus, `"id":"inbox"`) || !strings.Contains(adminMenus, `"badge":2`) {
		t.Fatalf("expected node admin /api/menus inbox badge to include 2 remote handoffs, got %s", adminMenus)
	}
	adminInbox := call("GET", inbox, "", s.Token(), 200).Body.String()
	if !strings.Contains(adminInbox, `"seat":"alpha"`) || !strings.Contains(adminInbox, `"seat":"beta"`) {
		t.Fatalf("expected node admin token inbox to include alpha and beta remote handoffs, got %s", adminInbox)
	}
	adminRemote := call("GET", "/api/remote-handoffs?zone=secure", "", s.Token(), 200).Body.String()
	if !strings.Contains(adminRemote, `"id":"alpha"`) || !strings.Contains(adminRemote, `"id":"beta"`) {
		t.Fatalf("expected node admin /api/remote-handoffs to include alpha and beta, got %s", adminRemote)
	}
	// Node admin session with empty ManagedSeats can also view and decide remote handoffs.
	adminGrant := userGrant{Subject: "boss", Issuer: localIssuer, Role: "admin", Scope: zone.Secure}
	if err = s.users.update(adminGrant, false); err != nil {
		t.Fatal(err)
	}
	adminCode, err := s.users.issueRecovery(adminGrant)
	if err != nil {
		t.Fatal(err)
	}
	call("POST", "/auth/recover", `{"subject":"boss","password":"adminpass1","code":"`+adminCode+`"}`, "", 200)
	adminCookie := call("POST", "/auth/password", `{"subject":"boss","password":"adminpass1"}`, "", 200).Result().Cookies()[0].Value
	bossInbox := call("GET", inbox, "", adminCookie, 200).Body.String()
	if !strings.Contains(bossInbox, `"seat":"alpha"`) || !strings.Contains(bossInbox, `"seat":"beta"`) {
		t.Fatalf("expected admin session without ManagedSeats to see all remote handoffs, got %s", bossInbox)
	}
	// Both admin session (without ManagedSeats) and local node admin token pass the handoff manager auth check
	// and reach nodeCatalog.Decide (stub catalog without peer config returns 409 "seat publication withdrawn", never 403).
	if rec := call("POST", "/api/remote-handoffs?zone=secure", `{"node":"peer","id":"alpha","action":"approve"}`, adminCookie, 409); !strings.Contains(rec.Body.String(), "seat publication withdrawn") {
		t.Fatalf("expected admin session to pass auth into catalog.Decide, got %s", rec.Body.String())
	}
	if rec := call("POST", "/api/remote-handoffs?zone=secure", `{"node":"peer","id":"beta","action":"approve"}`, s.Token(), 409); !strings.Contains(rec.Body.String(), "seat publication withdrawn") {
		t.Fatalf("expected node admin token to pass auth into catalog.Decide, got %s", rec.Body.String())
	}
	grant.ManagedSeats = nil
	if err = s.users.update(grant, false); err != nil {
		t.Fatal(err)
	}
	call("GET", inbox, "", cookie, 401)
	cookie = call("POST", "/auth/password", passwordBody, "", 200).Result().Cookies()[0].Value
	call("GET", inbox, "", cookie, 403)
	if _, err = s.users.issueRecovery(grant); err != nil {
		t.Fatal(err)
	}
	call("POST", "/auth/password", passwordBody, "", 401)
	call("GET", inbox, "", cookie, 401)
	raw, err := os.ReadFile(userFile)
	if err != nil || strings.Contains(string(raw), code) || strings.Contains(string(raw), "pass1234") {
		t.Fatal("invalid credential storage")
	}
	for i := 0; i < 8; i++ {
		s.users.reserveAttempt("alice", "test-ip")
	}
	if s.users.reserveAttempt("alice", "another-ip") {
		t.Fatal("missing account rate limit")
	}
}

func TestStoredProviderSettings(t *testing.T) {
	t.Parallel()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "provider.json")
	s, err := NewServer(app.NewService(store, declass.New()), store, Config{OIDCFile: path})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	call := func(method, token, body string, status int) string {
		t.Helper()
		req := httptest.NewRequest(method, "https://localhost/api/settings/oidc", strings.NewReader(body))
		req.Header.Set("X-Nerv-Token", token)
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, req)
		if rec.Code != status {
			t.Fatalf("%s returned %d, expected %d", method, rec.Code, status)
		}
		return rec.Body.String()
	}
	data := `{"issuer":"https://sso.example.org","client_id":"nerv","callback":"https://localhost/auth/callback","client_secret":"test-secret"}`
	call("PUT", s.OpenToken(), data, 403)
	call("PUT", s.Token(), data, 200)
	got := call("GET", s.Token(), "", 200)
	if strings.Contains(got, "test-secret") || !strings.Contains(got, `"has_secret":true`) {
		t.Fatal("invalid provider response")
	}
	keep := strings.Replace(data, `"client_secret":"test-secret"`, `"keep_secret":true`, 1)
	call("PUT", s.Token(), keep, 200)
	call("PUT", s.Token(), strings.Replace(keep, "sso.example.org", "another.example.org", 1), 400)
	call("PUT", s.Token(), strings.Replace(keep, "localhost/", "localhost:1234/", 1), 400)
	cfg, err := ReadOIDCSettings(path)
	if err != nil || cfg.Secret != "test-secret" {
		t.Fatal("saved secret missing")
	}
}

func TestLocalPasswordCookieSecureMatchesTransport(t *testing.T) {
	t.Parallel()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	userFile := filepath.Join(t.TempDir(), "users.json")
	s, err := NewServer(app.NewService(store, declass.New()), store, Config{UserFile: userFile})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	grant := userGrant{Subject: "bob", Issuer: localIssuer, Role: "operator", Scope: zone.Secure}
	if err = s.users.update(grant, false); err != nil {
		t.Fatal(err)
	}
	code, err := s.users.issueRecovery(grant)
	if err != nil {
		t.Fatal(err)
	}

	// Plain HTTP loopback login must issue HttpOnly cookie with Secure=false so browsers send it on /api/menus.
	recReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8570/auth/recover", strings.NewReader(`{"subject":"bob","password":"pass1234","code":"`+code+`"}`))
	recReq.Host = "127.0.0.1:8570"
	recReq.RemoteAddr = "127.0.0.1:54321"
	recReq.Header.Set("Origin", "http://127.0.0.1:8570")
	recW := httptest.NewRecorder()
	s.ServeHTTP(recW, recReq)
	if recW.Code != http.StatusOK {
		t.Fatalf("plain HTTP loopback recover failed: %d %s", recW.Code, recW.Body.String())
	}
	cookies := recW.Result().Cookies()
	if len(cookies) == 0 || cookies[0].Name != "nerv_sso" || !cookies[0].HttpOnly || cookies[0].Secure {
		t.Fatalf("expected plain HTTP loopback cookie Secure=false HttpOnly=true, got %+v", cookies)
	}

	// HTTPS login must preserve Secure=true HttpOnly=true.
	httpsReq := httptest.NewRequest(http.MethodPost, "https://localhost/auth/password", strings.NewReader(`{"subject":"bob","password":"pass1234"}`))
	httpsReq.Header.Set("Origin", "https://localhost")
	httpsW := httptest.NewRecorder()
	s.ServeHTTP(httpsW, httpsReq)
	if httpsW.Code != http.StatusOK {
		t.Fatalf("HTTPS password login failed: %d %s", httpsW.Code, httpsW.Body.String())
	}
	httpsCookies := httpsW.Result().Cookies()
	if len(httpsCookies) == 0 || httpsCookies[0].Name != "nerv_sso" || !httpsCookies[0].HttpOnly || !httpsCookies[0].Secure {
		t.Fatalf("expected HTTPS cookie Secure=true HttpOnly=true, got %+v", httpsCookies)
	}
}
