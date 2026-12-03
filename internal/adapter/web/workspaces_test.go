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
	"github.com/sayaya1090/nerv/internal/core/delivery"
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

func TestWorkspaceReleaseApprovalLifecycle(t *testing.T) {
	ctx := t.Context()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, nil)
	svc.WithWorkspaces(map[string]workspace.Workspace{"alpha": {ID: "alpha", Name: "Alpha"}, "beta": {ID: "beta", Name: "Beta"}})
	s, err := NewServer(svc, st, Config{SessionToken: "test-token", UserFile: filepath.Join(t.TempDir(), "users.json")})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c, err := svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{WorkspaceID: "alpha", Goal: "approve release", MaxMinutes: 10, MaxCostUSD: 1, Zone: zone.Secure, AutoGenerateID: true})
	if err != nil {
		t.Fatal(err)
	}
	r := delivery.Release{WorkspaceID: "alpha", Zone: zone.Secure, ReleaseID: "release", Version: "1", TestSchedule: []delivery.TestMilestone{{MilestoneID: "check", Status: delivery.MilestonePending}}, Deployment: delivery.DeploymentPlan{RollbackRef: "base", CandidateSHA: "abcdef1234", Environment: delivery.EnvProduction}}
	if _, err := svc.PlanRelease(ctx, r); err != nil {
		t.Fatal(err)
	}
	g := userGrant{Issuer: localIssuer, Subject: "release-admin", Role: "member", Scope: zone.Secure, WorkspaceRoles: map[string]string{"alpha": "admin", "beta": "admin"}}
	if err := s.users.update(g, false); err != nil {
		t.Fatal(err)
	}
	s.users.mu.Lock()
	token, err := s.users.sessionLocked(ctx, g, time.Now().Add(time.Hour))
	s.users.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	call := func(ws, path, body string, status int) map[string]any {
		t.Helper()
		method := "POST"
		if body == "" {
			method = "GET"
		}
		req := httptest.NewRequest(method, "https://localhost"+path, strings.NewReader(body))
		req.Header.Set("Origin", "https://localhost")
		req.AddCookie(&http.Cookie{Name: "nerv_sso", Value: token})
		req.Header.Set("X-Nerv-Workspace", ws)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s %s: %d %s", ws, path, w.Code, w.Body.String())
		}
		var v map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	call("beta", "/api/releases/release/milestones/check", `{"status":"passed"}`, 404)
	call("alpha", "/api/releases/release/milestones/check", `{"status":"pending","evidence":[{"name":"probe","value":"3","unit":"ms"}]}`, 200)
	call("alpha", "/api/releases/release/milestones/check", `{"status":"passed"}`, 200)
	call("alpha", "/api/releases/release/request-deploy", `{"case_id":"`+c.ID+`"}`, 200)
	inbox := call("alpha", "/api/inbox", "", 200)
	ids := `"case_id":"` + c.ID + `","decision_id":"dec_deploy_release"`
	call("beta", "/api/decisions/evidence", "{"+ids+"}", 403)
	ev := call("alpha", "/api/decisions/evidence", "{"+ids+"}", 200)
	body := "{" + ids + `,"snapshot_token":"` + inbox["snapshot_token"].(string) + `","evidence_token":"` + ev["evidence_token"].(string) + `","option":"approve_deploy"}`
	call("beta", "/api/decisions/resolve", body, 403)
	call("alpha", "/api/decisions/resolve", body, 200)
	call("alpha", "/api/releases/release/deploy", "{}", 200)
}
