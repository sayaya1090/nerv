package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestWorkspaceRolesAreScopedAndRevocable(t *testing.T) {
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(store, nil)
	err = svc.ApplyRuntimeConfig(app.RuntimeConfigBundle{Workspaces: map[string]workspace.Workspace{"alpha": {ID: "alpha", Name: "Alpha"}, "beta": {ID: "beta", Name: "Beta"}, "private": {ID: "private", Name: "Private"}}})
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewServer(svc, store, Config{UserFile: filepath.Join(t.TempDir(), "users.json")})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	g := userGrant{Issuer: localIssuer, Subject: "member", Role: "member", Scope: zone.Open, WorkspaceRoles: map[string]string{"alpha": "admin", "beta": "viewer"}}
	if !g.valid() {
		t.Fatal("invalid test grant")
	}
	if err := s.users.update(g, false); err != nil {
		t.Fatal(err)
	}
	s.users.mu.Lock()
	token, err := s.users.sessionLocked(context.Background(), g, time.Now().Add(time.Hour))
	s.users.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, path, id, body string, want int) string {
		t.Helper()
		r := httptest.NewRequest(method, "https://localhost"+path, strings.NewReader(body))
		r.Header.Set("Origin", "https://localhost")
		r.Header.Set("X-Nerv-Workspace", id)
		r.AddCookie(&http.Cookie{Name: "nerv_sso", Value: token})
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s %s: %d %s", method, path, id, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	if menus := call("GET", "/api/menus", "", "", 200); strings.Contains(menus, "Private") {
		t.Fatal("inaccessible workspace in menu")
	}
	call("POST", "/api/cases", "alpha", `{"goal":"alpha-only"}`, 201)
	call("POST", "/api/cases", "beta", `{"goal":"wrong"}`, 403)
	call("GET", "/api/cases", "private", "", 403)
	call("GET", "/api/cases?zone=secure", "alpha", "", 403)
	call("GET", "/api/users", "alpha", "", 403)
	if got := call("GET", "/api/cases", "beta", "", 200); strings.Contains(got, "alpha-only") {
		t.Fatal("case leaked")
	}
	if got := call("GET", "/api/cases", "alpha", "", 200); !strings.Contains(got, "alpha-only") {
		t.Fatal("missing authorized case")
	}
	call("PUT", "/api/workspace/membership", "beta", `{"issuer":"urn:nerv:local","subject":"member","role":"admin"}`, 403)
	var ticket struct{ Ticket string }
	if err := json.Unmarshal([]byte(call("POST", "/api/stream/ticket", "alpha", "", 200)), &ticket); err != nil {
		t.Fatal(err)
	}
	call("PUT", "/api/workspace/membership", "alpha", `{"issuer":"urn:nerv:local","subject":"member","role":"viewer"}`, 200)
	call("GET", "/api/menus", "", "", 401)
	if _, ok := s.stream.consume(ticket.Ticket); ok {
		t.Fatal("ticket survived revocation")
	}
	loaded, err := loadNodeUsers(nil, s.users.path)
	if err != nil {
		t.Fatal(err)
	}
	if roles := loaded.grants[0].WorkspaceRoles; roles["alpha"] != "viewer" || roles["beta"] != "viewer" {
		t.Fatal(roles)
	}
}
