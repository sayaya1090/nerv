package web

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/features"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	c "github.com/sayaya1090/nerv/internal/core/capability"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestFeatureSettings(t *testing.T) {
	dir := t.TempDir()
	reg, err := features.Builtins()
	if err != nil {
		t.Fatal(err)
	}
	mock := reg.Catalog(c.Workspace, nil)[0].Wire()
	mock.ID = "example.audit"
	mock.Order = 70
	mock.StepID = mock.ID
	mock.Permissions = []string{"case.read"}
	mock.Provides = []c.Ref{{Capability: "audit.view", Version: "1.0.0"}}
	mock.Requires = []c.Ref{{Capability: "repository.git", Version: "^1.0.0"}}
	register := func() {
		if err := reg.Register(mock); err != nil {
			t.Fatal(err)
		}
	}
	register()
	start := func() *Server {
		st, e := jsonl.New(dir)
		if e != nil {
			t.Fatal(e)
		}
		svc := app.NewService(st, nil).WithRepos(map[string]string{"a": dir, "b": dir})
		svc.WithCapabilities(reg)
		svc.WithWorkspaces(map[string]workspace.Workspace{"team": {ID: "team", Repositories: []string{"a", "b"}}, "other": {ID: "other"}})
		server, e := NewServer(svc, st, Config{SessionToken: "mgr", OpenToken: "open", Capabilities: reg})
		if e != nil {
			t.Fatal(e)
		}
		server.users = &nodeUsers{sessions: map[string]*loginSession{"viewer": {life: t.Context(), grant: userGrant{Role: zone.RoleMember, Scope: zone.Secure, WorkspaceRoles: map[string]string{"team": "viewer"}}}}}
		return server
	}
	s := start()
	defer func() { s.Close() }()
	const path = "/api/capabilities?zone=secure&workspace_id=team"
	const secret = "SENSITIVE_MARKER_1261"
	call := func(url, actor, body string, status int) CapabilityChange {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "PUT"
		}
		req := httptest.NewRequest(method, "http://localhost"+url, strings.NewReader(body))
		req.Header.Set("Origin", "http://localhost")
		req.Header.Set("Content-Type", "application/json")
		if actor == "viewer" {
			req.AddCookie(&http.Cookie{Name: "nerv_sso", Value: "viewer"})
		} else {
			req.Header.Set("X-Nerv-Token", actor)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		var out CapabilityChange
		if w.Code != status || strings.Contains(w.Body.String(), secret) || json.Unmarshal(w.Body.Bytes(), &out) != nil {
			t.Fatalf("status=%d want=%d %s", w.Code, status, w.Body.String())
		}
		return out
	}
	read := func() CapabilityChange { return call(path, "mgr", "", 200) }
	change := func(rev, patch string) string {
		return fmt.Sprintf(`{"contract_version":1,"expected_revision":%q,"changes":{%s}}`, rev, patch)
	}
	scope := port.FeatureScope{Node: "local", Zone: zone.Secure, Workspace: "team"}
	approve := func() {
		if err := s.SetFeatureApproval(scope, mock.ID, "case.read"); err != nil {
			t.Fatal(err)
		}
	}
	if len(read().Features) != 4 {
		t.Fatal("default allow")
	}
	if s.SetFeatureApproval(scope, mock.ID, "sql.execute") == nil {
		t.Fatal("unsafe grant")
	}
	approve()
	cat := read()
	if len(cat.Features) != 5 || len(cat.GrantedPermissions) != 1 {
		t.Fatal(cat)
	}
	if len(call(path, "viewer", "", 200).Features) != 4 {
		t.Fatal("grant without user access")
	}
	other := strings.Replace(path, "team", "other", 1)
	if len(call(other, "mgr", "", 200).Features) != 4 {
		t.Fatal("cross workspace")
	}
	patch := `"stages":{"enabled":true,"providers":{"repository.git":"repo:a"},"options":{"ci_gate":"disabled"}},"example.audit":{"enabled":true,"providers":{"repository.git":"repo:b"}}`
	body := change(cat.Revision, patch)
	call(path, "viewer", body, 403)
	call(other, "viewer", body, 403)
	call(path, "open", body, 403)
	call(strings.Replace(path, "secure", "open", 1), "mgr", body, 403)
	call(other, "mgr", body, 409)
	var logs bytes.Buffer
	old := log.Writer()
	log.SetOutput(&logs)
	defer log.SetOutput(old)
	call(path, "mgr", change(cat.Revision, `"stages":{"enabled":true,"options":{"command":"`+secret+`"}}`), 400)
	call(path, "mgr", change(cat.Revision, `"seats":{"enabled":true,"permissions":["`+secret+`"]}`), 400)
	if strings.Contains(logs.String(), secret) {
		t.Fatal("secret in logs")
	}
	frames := make(chan any, 4)
	s.stream.feeds[zone.Secure] = &zoneFeed{listeners: map[chan any]struct{}{frames: {}}}
	got := call(path, "mgr", body, 200)
	if !got.Applied || !got.Valid || got.Revision == cat.Revision || got.Revision != read().Revision {
		t.Fatal(got)
	}
	call(path, "mgr", body, 409)
	if len(frames) != 1 {
		t.Fatal("notification count", len(frames))
	}
	hint := (<-frames).(CapabilityUpdated)
	ticket := streamTicket{zone: zone.Secure, workspace: "team"}
	if hint.Revision != got.Revision || s.workspaceStreamFrame(t.Context(), ticket, hint) == nil {
		t.Fatal(hint)
	}
	ticket.workspace = "other"
	if s.workspaceStreamFrame(t.Context(), ticket, hint) != nil {
		t.Fatal("cross workspace event")
	}
	delete(s.stream.feeds, zone.Secure)
	switchTo := func(id string) CapabilityFeature {
		out := call(path, "mgr", change(read().Revision, `"stages":{"enabled":true,"providers":{"repository.git":"repo:`+id+`"}}`), 200)
		if !out.Applied {
			t.Fatal(out.Diagnostics)
		}
		return out.Features[3]
	}
	if switchTo("b").Options["ci_gate"] != "" || switchTo("a").Options["ci_gate"] != "disabled" {
		t.Fatal("provider settings crossed")
	}
	stored, err := s.store.(port.FeatureSettingsStore).ReadFeatures(t.Context(), scope)
	if err != nil {
		t.Fatal(err)
	}
	profiles := stored.Features["stages"].Profiles
	if profiles[`{"repository.git":"repo:a"}`].Revision != 2 || profiles[`{"repository.git":"repo:b"}`].Revision != 1 {
		t.Fatal("provider revision crossed")
	}
	before := read()
	if err := s.SetFeatureApproval(scope, mock.ID); err != nil {
		t.Fatal(err)
	}
	call(path, "mgr", change(before.Revision, patch), 409)
	if len(read().Features) != 4 {
		t.Fatal("revocation")
	}
	approve()
	call(path, "mgr", change(before.Revision, patch), 409)
	reg.Unregister(mock.ID)
	register()
	if len(read().Features) != 4 {
		t.Fatal("reused registration")
	}
	approve()
	s.Close()
	s = start()
	if restored := read(); len(restored.Features) != 4 || restored.Features[3].CurrentProviders["repository.git"] != "repo:a" || restored.Features[3].SettingsRevision != 3 {
		t.Fatal(restored)
	}
	approve()
	if f := read().Features[4]; f.DesiredState != "enabled" || f.CurrentProviders["repository.git"] != "repo:b" {
		t.Fatal(f)
	}
	off := call(path, "mgr", change(read().Revision, `"example.audit":{"enabled":false}`), 200)
	if !off.Applied || len(read().Features) != 4 {
		t.Fatal("disable retained grant")
	}
	approve()
	if read().Features[4].DesiredState != "disabled" {
		t.Fatal("lost disabled settings")
	}
	reg.Unregister(mock.ID)
	mock.Version = "2.0.0"
	register()
	approve()
	before = read()
	call(path, "mgr", change(before.Revision, `"seats":{"enabled":true},"example.audit":{"enabled":true}`), 409)
	if after := read(); after.Revision != before.Revision || after.Features[1].SettingsRevision != 0 || after.Features[4].EffectiveState != "blocked" {
		t.Fatal(after)
	}
	reg.Unregister(mock.ID)
	mock.Version = "1.0.0"
	register()
	approve()
	if read().Features[4].SettingsRevision != 2 {
		t.Fatal("migration overwrote old profile")
	}

	if !call(path, "mgr", change(read().Revision, `"stages":{"enabled":false}`), 200).Applied {
		t.Fatal("stage disable failed")
	}
	s.Close()
	s = start()
	project := delivery.Project{ProjectID: "p", Name: "Example", WorkspaceID: "team", Zone: zone.Secure, RepoID: "a", DefaultBranch: "main", DefaultEnvironment: delivery.EnvStaging}
	if _, err := s.svc.UpsertProject(t.Context(), project); err != app.ErrCapabilityDenied {
		t.Fatal("disabled stage mutation", err)
	}
	if !call(path, "mgr", change(read().Revision, `"stages":{"enabled":true}`), 200).Applied {
		t.Fatal("stage enable failed")
	}
	if _, err := s.svc.UpsertProject(t.Context(), project); err != nil {
		t.Fatal(err)
	}
	s.Close()
	reg = nil
	s = start()
	if got := read(); len(got.Features) != 0 {
		t.Fatal("empty registry", got)
	}
}
