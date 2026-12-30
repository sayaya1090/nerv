package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/documentapproval"
	"github.com/sayaya1090/nerv/internal/adapter/features"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type failingPolicyStore struct{ *jsonl.Store }

func (failingPolicyStore) CommitFeatures(context.Context, port.SettingsSnapshot) error {
	return port.ErrSettingsConflict
}

func TestPackageManagement(t *testing.T) {
	t.Run("HostScopes", func(t *testing.T) {
		allowed := map[port.PackageScopes]bool{
			{Installation: "node", Execution: "node", Settings: "node", Data: "node"}:                     true,
			{Installation: "node", Execution: "workspace", Settings: "workspace", Data: "workspace"}:      true,
			{Installation: "workspace", Execution: "workspace", Settings: "workspace", Data: "workspace"}: true,
		}
		for mask := 0; mask < 16; mask++ {
			pkg := examplePackage("scope")
			pkg.Managed = true
			sc := &pkg.Scopes
			for i, value := range []*string{&sc.Installation, &sc.Execution, &sc.Settings, &sc.Data} {
				*value = "node"
				if mask&(1<<i) != 0 {
					*value = "workspace"
				}
			}
			reg, err := features.Builtins()
			if err != nil {
				t.Fatal(err)
			}
			host := &Server{capabilities: reg}
			err = host.RegisterPackages(pkg)
			if (err == nil) != allowed[*sc] || (len(host.packages) == 1) != allowed[*sc] {
				t.Fatalf("%+v: %v", *sc, err)
			}
			if err != nil {
				continue
			}
			other := pkg
			other.Scopes = port.PackageScopes{Installation: "workspace", Execution: "workspace", Settings: "workspace", Data: "workspace"}
			if sc.Installation == "workspace" {
				other.Scopes.Installation = "node"
			}
			other.Route = "/plugins/other"
			if host.RegisterPackages(other) == nil || host.packages["scope"].info.Scopes != pkg.Scopes {
				t.Fatalf("duplicate replaced %+v", *sc)
			}
		}
		t.Log("3 scope combinations accepted, 13 rejected, same-ID replacement denied")
	})
	dir := t.TempDir()
	var s *Server
	var doc port.BuiltinPackage
	local := examplePackage("local")
	local.Managed = true
	local.Provider = "alpha"
	// Test-only records behind the same host-bound keys used by a provider.
	records := map[string]string{}
	for _, ws := range []string{"one", "two"} {
		ns := port.PackageNamespace{FeatureScope: port.FeatureScope{Node: "local", Zone: zone.Secure, Workspace: ws}, Feature: "local", Provider: "alpha"}
		records[ns.SettingsKey()] = "profile-" + ws
		records[ns.DataKey()] = "record-" + ws
		records[ns.SecretKey()] = "test-credential-" + ws
	}
	local.Read = func(ctx context.Context, scope port.FeatureScope) (json.RawMessage, error) {
		ns, ok := port.PackageNamespaceFrom(ctx)
		if !ok || ns.FeatureScope != scope || ns.Feature != "local" || ns.Provider != "alpha" {
			return nil, port.ErrSettingsUnavailable
		}
		if records[ns.SecretKey()] != "test-credential-"+scope.Workspace {
			return nil, port.ErrSettingsUnavailable
		}
		return json.Marshal([]string{records[ns.SettingsKey()], records[ns.DataKey()]})
	}
	local.Scopes.Installation = "workspace"
	global := examplePackage("singleton")
	global.Managed = true
	global.Scopes = port.PackageScopes{Installation: "node", Execution: "node", Settings: "node", Data: "node"}
	dependent := examplePackage("dependent")
	dependent.Managed = true
	dependent.Feature.DependsOn = []string{documentapproval.ID}
	start := func() {
		st, err := jsonl.New(dir)
		if err != nil {
			t.Fatal(err)
		}
		reg, err := features.Builtins()
		if err != nil {
			t.Fatal(err)
		}
		svc := app.NewService(st, nil)
		svc.WithCapabilities(reg)
		svc.WithWorkspaces(map[string]workspace.Workspace{"one": {ID: "one", Name: "First"}, "two": {ID: "two"}})
		doc = documentapproval.Package(svc.ListGenericStages)
		doc.Managed = true
		s, err = NewServer(svc, st, Config{UserFile: filepath.Join(dir, "users.json"), Capabilities: reg, SessionToken: "mgr", Packages: []port.BuiltinPackage{doc, local, global, dependent}})
		if err != nil {
			t.Fatal(err)
		}
	}
	start()
	defer func() { s.Close() }()
	g := userGrant{Issuer: localIssuer, Subject: "one-admin", Role: "member", Scope: zone.Secure, WorkspaceRoles: map[string]string{"one": "admin", "two": "viewer"}}
	if err := s.users.update(g, false); err != nil {
		t.Fatal(err)
	}
	s.users.mu.Lock()
	token, err := s.users.sessionLocked(t.Context(), g, time.Now().Add(time.Hour))
	s.users.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	member := false
	call := func(ws, path, body string, status int) string {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		if !strings.Contains(path, "?") {
			path += "?zone=secure"
		}
		if ws != "" {
			path += "&workspace_id=" + ws
		}
		req := httptest.NewRequest(method, "https://localhost"+path, strings.NewReader(body))
		req.Header.Set("Origin", "https://localhost")
		req.Header.Set("Content-Type", "application/json")
		if member {
			req.AddCookie(&http.Cookie{Name: "nerv_sso", Value: token})
		} else {
			req.Header.Set("X-Nerv-Token", "mgr")
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s %s %s: got %d want %d %s", method, path, body, w.Code, status, w.Body.String())
		}
		return w.Body.String()
	}
	manage := func(ws, id, action string, preview bool, confirmation string, status int) managementResult {
		t.Helper()
		var result managementResult
		if err := json.Unmarshal([]byte(call(ws, managementPath, "", 200)), &result); err != nil {
			t.Fatal(err)
		}
		before := result.Revision
		raw, _ := json.Marshal(packageCommand{id, action, result.Revision, preview, confirmation})
		out := call(ws, managementPath, string(raw), status)
		if status == 200 {
			result = managementResult{}
			if err := json.Unmarshal([]byte(out), &result); err != nil {
				t.Fatal(err)
			}
			if result.ContractVersion != 1 || result.Revision == "" || (before == result.Revision) != preview {
				t.Fatalf("unexpected revision for %s preview=%v: %s -> %s", action, preview, before, result.Revision)
			}
		}
		return result
	}
	act := func(ws, id, action string) { t.Helper(); manage(ws, id, action, false, "", 200) }
	const id = documentapproval.ID
	const read = "/api/packages/document-approval/read"
	const bundle = "/api/packages/document-approval/bundle.js"
	const create = `{"contract_version":1,"stage_kind":"generic","id":"same","action":"create","document_ref":"private-one"}`
	blocked := func(ws string) {
		t.Helper()
		call(ws, read, "", 403)
		call(ws, bundle, "", 403)
		call(ws, genericStagesPath, create, 403)
	}
	call("", managementPath+"?zone=open", "", 403)
	act("", id, "install")
	blocked("one")
	manage("one", id, "enable", false, "", 403)
	act("", id, "allow")
	member = true
	call("", managementPath, "", 403)
	call("two", managementPath, "", 403)
	manage("one", id, "remove", false, "", 403)
	act("one", id, "enable")
	call("one", genericStagesPath, create, 200)
	for _, path := range []string{read, bundle, managementPath} {
		call("one", path+"?zone=open", "", 403)
	}
	call("one", genericStagesPath+"?zone=open", create, 403)
	t.Log("secure grant denied in open for management, bundle, read and execution")
	call("one", bundle, "", 200)
	call("two", read, "", 403)
	member = false
	blocked("two")
	act("two", id, "enable")
	call("two", genericStagesPath, strings.ReplaceAll(create, "private-one", "private-two"), 200)
	if data := call("one", read, "", 200); !strings.Contains(data, "private-one") || strings.Contains(data, "private-two") {
		t.Fatal(data)
	}
	act("", "dependent", "install")
	act("", "dependent", "allow")
	act("one", "dependent", "enable")
	preview := manage("", id, "remove", true, "", 200)
	if preview.Valid || preview.ReasonCode != "dependent_features" || !preview.Blocked || len(preview.Impact) != 2 || preview.Impact[0].WorkspaceName != "First" || len(preview.Impact[0].Features) != 2 {
		t.Fatal(preview)
	}
	manage("", id, "remove", false, preview.Confirmation, 409)
	act("one", "dependent", "disable")
	manage("", id, "remove", false, "", 409)
	// A fresh revision must not make an earlier impact confirmation valid.
	manage("", id, "remove", false, preview.Confirmation, 409)
	call("two", read, "", 200)
	before, _, err := s.readPolicy(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	original := call("one", read, "", 200)
	real := s.store
	s.store = failingPolicyStore{real.(*jsonl.Store)}
	manage("", id, "deny", false, "", 409)
	s.store = real
	after, _, err := s.readPolicy(t.Context())
	if err != nil || !reflect.DeepEqual(before, after) || original != call("one", read, "", 200) {
		t.Fatal("partial policy or data write")
	}
	t.Log("failed policy commit returned 409, saved policy and document unchanged")
	catalogRevision := func() string {
		t.Helper()
		var cat CapabilityCatalog
		if err := json.Unmarshal([]byte(call("one", "/api/capabilities?zone=secure&mode=workspace", "", 200)), &cat); err != nil || cat.Revision == "" {
			t.Fatalf("catalog revision missing: %v", err)
		}
		return cat.Revision
	}
	activeRevision := catalogRevision()
	frames := make(chan any, 1)
	s.stream.feeds[zone.Secure] = &zoneFeed{listeners: map[chan any]struct{}{frames: {}}}
	act("", id, "deny")
	delete(s.stream.feeds, zone.Secure)
	select {
	case frame := <-frames:
		hint, ok := frame.(CapabilityUpdated)
		if !ok || hint.Type != "capability.updated" || hint.WorkspaceID != "" || hint.Revision != "" {
			t.Fatal("global denial must send a scope-free invalidation", frame)
		}
		for _, ws := range []string{"one", "two"} {
			ticket := streamTicket{zone: zone.Secure, workspace: ws}
			if s.workspaceStreamFrame(t.Context(), ticket, hint) == nil {
				t.Fatal("missing secure invalidation", ws)
			}
			ticket.zone = zone.Open
			if s.workspaceStreamFrame(t.Context(), ticket, hint) != nil {
				t.Fatal("invalidation leaked to open", ws)
			}
		}
	default:
		t.Fatal("missing global denial event")
	}
	if catalogRevision() == activeRevision {
		t.Fatal("revoked catalog still uses active revision")
	}
	blocked("one")
	blocked("two")
	s.Close()
	start()
	blocked("one")
	blocked("two")
	manage("one", id, "enable", false, "", 403)
	var denied managementResult
	if err := json.Unmarshal([]byte(call("one", managementPath, "", 200)), &denied); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, row := range denied.Packages {
		if row.ID == id {
			found = row.Reason == "node_denied" && !row.Active && len(row.Actions) == 0
		}
	}
	if !found {
		t.Fatal("global deny lost at restart")
	}
	t.Log("global deny survives restart, workspace enable denied")
	act("", id, "allow")
	blocked("one")
	act("one", id, "enable")
	if catalogRevision() == activeRevision {
		t.Fatal("reapproval reused module URL")
	}
	preview = manage("", id, "remove", true, "", 200)
	manage("", id, "remove", false, preview.Confirmation, 200)
	blocked("one")
	act("", id, "install")
	blocked("one")
	act("one", id, "enable")
	act("", "singleton", "allow")
	act("", "singleton", "install")
	act("", "singleton", "enable")
	if got := call("", "/api/packages/singleton/read", "", 200); !strings.Contains(got, `"workspace_id":""`) {
		t.Fatalf("node execution leaked workspace: %s", got)
	}
	manage("one", "singleton", "enable", false, "", 403)
	call("one", "/api/packages/singleton/read", "", 403)
	act("", "local", "allow")
	for _, ws := range []string{"one", "two"} {
		act(ws, "local", "install")
		act(ws, "local", "enable")
		if got := call(ws, "/api/packages/local/read", "", 200); strings.TrimSpace(got) != `["profile-`+ws+`","record-`+ws+`"]` {
			t.Fatalf("wrong profile or secret exposure for %s", ws)
		}
	}
	s.users.mu.Lock()
	token, err = s.users.sessionLocked(t.Context(), g, time.Now().Add(time.Hour))
	s.users.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	member = true
	call("one", "/api/packages/local/read", "", 200)
	call("two", "/api/packages/local/read", "", 403)
	call("two", "/api/packages/local/bundle.js", "", 403)
	member = false
	t.Log("two active workspaces isolated, viewer denied even with active package")
	preview = manage("one", "local", "remove", true, "", 200)
	manage("one", "local", "remove", false, preview.Confirmation, 200)
	call("one", "/api/packages/local/read", "", 403)
	call("two", "/api/packages/local/read", "", 200)
	s.Close()
	local.Feature.Version = "1.1.0"
	local.BundleVersion = "1.1.0"
	start()
	blocked("one")
	act("one", id, "enable")
	if !strings.Contains(call("one", read, "", 200), "private-one") {
		t.Fatal("lost data")
	}
	preview = manage("two", "local", "update", true, "", 200)
	manage("two", "local", "update", false, preview.Confirmation, 200)
	act("two", "local", "enable")
	call("two", "/api/packages/local/read", "", 200)
	if !s.UnregisterPackage(id) {
		t.Fatal("unregister")
	}
	conflict := doc
	conflict.Scopes.Installation = "workspace"
	if s.RegisterPackages(conflict) == nil {
		t.Fatal("persisted node installation replaced by workspace registration")
	}
	legacy := doc
	legacy.Managed = false
	if s.RegisterPackages(legacy) == nil {
		t.Fatal("legacy grant replaced managed owner")
	}
	changed := doc
	changed.Provider = "other"
	if s.RegisterPackages(changed) == nil {
		t.Fatal("provider replaced managed owner")
	}
	if err := s.RegisterPackages(doc); err != nil {
		t.Fatal(err)
	}
	blocked("one")
	act("one", id, "enable")
	savedDocument := call("one", read, "", 200)
	if !s.UnregisterPackage(id) {
		t.Fatal("unregister before migration")
	}
	upgraded := doc
	upgraded.Feature.Version = "1.1.0"
	upgraded.BundleVersion = "1.1.0"
	upgraded.DataVersion++
	if err := s.RegisterPackages(upgraded); err != nil {
		t.Fatal(err)
	}
	impact := manage("", id, "update", true, "", 200)
	if impact.Valid || !impact.Blocked || impact.ReasonCode != "migration_required" || len(impact.Impact) != 1 || impact.Impact[0].Workspace != "one" {
		t.Fatal(impact)
	}
	manage("", id, "update", false, impact.Confirmation, 409)
	if !s.UnregisterPackage(id) {
		t.Fatal("unregister after migration")
	}
	if err := s.RegisterPackages(doc); err != nil {
		t.Fatal(err)
	}
	blocked("one")
	act("one", id, "enable")
	if call("one", read, "", 200) != savedDocument {
		t.Fatal("migration failure changed document")
	}
	t.Log("global update preview scoped to one, migration rejected, original version and data restored")
	t.Log("workspace removal, restart, local update, persisted owner and fresh reauthorization verified")
	t.Run("Browser", func(t *testing.T) {
		if os.Getenv("NERV_DOCUMENT_BROWSER") != "1" {
			t.Skip("enable with NERV_DOCUMENT_BROWSER=1")
		}
		server := httptest.NewServer(s)
		defer server.Close()
		out, err := exec.CommandContext(t.Context(), "node", "../../../clients/web/ui/test/package-management.cjs", server.URL).CombinedOutput()
		t.Log(string(out))
		if err != nil {
			t.Fatal(err)
		}
	})
}
