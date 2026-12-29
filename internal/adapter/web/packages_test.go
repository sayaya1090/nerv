package web

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/features"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	c "github.com/sayaya1090/nerv/internal/core/capability"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

//go:embed testdata/package-example.mjs
var exampleBundle string

// Example of one trusted declaration, including both server and UI entry points.
func examplePackage(id string) port.BuiltinPackage {
	return port.BuiltinPackage{
		Feature: c.Descriptor{ID: id, StepID: id, Version: "1.0.0", ContractVersion: 1, Group: "example", LaterPath: "/settings",
			Modes: []string{c.Workspace}, Permissions: []string{"workspace.read"}, Provides: []c.Ref{{Capability: id + ".view", Version: "1.0.0"}},
			ConfigSchema: c.Schema{Type: "object"}, ExtensionPoints: []string{"route", "menu"}, UIExtensionIDs: []string{"pkg." + id + ".view"},
			I18n: c.I18n{Title: id + ".title", Summary: id + ".summary", On: id + ".on", Off: id + ".off", Short: id + ".short", What: id + ".what", Define: id + ".define", Workflow: id + ".workflow"}},
		Route: "/plugins/" + id, Scopes: port.PackageScopes{Installation: "node", Execution: "workspace", Settings: "workspace", Data: "workspace"}, DataVersion: 1,
		BundleVersion: "1.0.0", BundleJS: exampleBundle,
		Read: func(_ context.Context, scope port.FeatureScope) (json.RawMessage, error) {
			return json.Marshal(map[string]string{"workspace_id": scope.Workspace})
		},
	}
}

func TestPackageAtomicRegistration(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*port.BuiltinPackage)
		want error
	}{
		{"duplicate id", func(p *port.BuiltinPackage) {
			p.Feature.ID = "one"
			p.Feature.UIExtensionIDs = []string{"pkg.one.second"}
		}, c.ErrDuplicate},
		{"existing feature", func(p *port.BuiltinPackage) { p.Feature.StepID = "repo" }, c.ErrDuplicate},
		{"duplicate route", func(p *port.BuiltinPackage) { p.Route = "/plugins/one" }, c.ErrDuplicate},
		{"reserved route", func(p *port.BuiltinPackage) { p.Route = "/settings" }, c.ErrInvalid},
		{"bundle version", func(p *port.BuiltinPackage) { p.BundleVersion = "2.0.0" }, c.ErrVersion},
		{"contract", func(p *port.BuiltinPackage) { p.Feature.ContractVersion = 2 }, c.ErrVersion},
		{"missing entry", func(p *port.BuiltinPackage) { p.Read = nil }, c.ErrInvalid},
		{"missing bundle", func(p *port.BuiltinPackage) { p.BundleJS = "" }, c.ErrInvalid},
		{"foreign extension", func(p *port.BuiltinPackage) { p.Feature.UIExtensionIDs = []string{"dashboard"} }, c.ErrInvalid},
		{"cross scope", func(p *port.BuiltinPackage) { p.Scopes.Data = "node" }, c.ErrInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg, err := features.Builtins()
			if err != nil {
				t.Fatal(err)
			}
			s := &Server{capabilities: reg}
			p := examplePackage("two")
			tc.edit(&p)
			if err := s.RegisterPackages(examplePackage("one"), p); err != tc.want {
				t.Fatal(err)
			}
			if len(s.packages) != 0 || len(reg.Catalog(c.Workspace, map[string]bool{"workspace.read": true})) != 4 {
				t.Fatal("partial registration")
			}
			if err := s.RegisterPackages(examplePackage("one")); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestPackageLifecycle(t *testing.T) {
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	reg := new(c.Registry)
	svc := app.NewService(st, nil)
	svc.WithWorkspaces(map[string]workspace.Workspace{"team": {ID: "team"}, "other": {ID: "other"}})
	svc.WithCapabilities(reg)
	p := examplePackage("audit")
	s, err := NewServer(svc, st, Config{SessionToken: "mgr", Capabilities: reg, Packages: []port.BuiltinPackage{p}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if s != nil {
			s.Close()
		}
	}()
	scope := port.FeatureScope{Node: "local", Zone: zone.Secure, Workspace: "team"}
	const query = "?zone=secure&workspace_id=team"
	const cat = capabilitiesPath + query
	call := func(path, body string, status int) string {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "PUT"
		}
		req := httptest.NewRequest(method, "http://localhost"+path, strings.NewReader(body))
		req.Header.Set("X-Nerv-Token", "mgr")
		req.Header.Set("Origin", "http://localhost")
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s got %d want %d: %s", path, w.Code, status, w.Body.String())
		}
		return w.Body.String()
	}
	approve := func() {
		if err := s.SetFeatureApproval(scope, "audit", "workspace.read"); err != nil {
			t.Fatal(err)
		}
	}
	approve()
	var catalog CapabilityCatalog
	if err := json.Unmarshal([]byte(call(cat, "", 200)), &catalog); err != nil || len(catalog.Features) != 1 || catalog.Features[0].Package == nil {
		t.Fatal(err, catalog)
	}
	info := catalog.Features[0].Package
	if info.FallbackTitle != "audit" || info.BundlePath != "/api/packages/audit/bundle.js" || info.APIPath != "/api/packages/audit/read" {
		t.Fatal(info)
	}
	api, bundle := info.APIPath+query, info.BundlePath+query
	denied := func() { call(api, "", 403); call(bundle, "", 403) }
	denied()
	call(cat, fmt.Sprintf(`{"contract_version":1,"expected_revision":%q,"changes":{"audit":{"enabled":true}}}`, catalog.Revision), 200)
	active := func() {
		if call(bundle, "", 200) != p.BundleJS || !strings.Contains(call(api, "", 200), `"workspace_id":"team"`) {
			t.Fatal("incorrect binding")
		}
	}
	active()
	if err := json.Unmarshal([]byte(call(cat, "", 200)), &catalog); err != nil {
		t.Fatal(err)
	}
	versioned := bundle + "&v=" + catalog.Revision
	req := httptest.NewRequest("GET", "http://localhost"+versioned, nil)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: "mgr"})
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != 200 || rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("X-Content-Type-Options") != "nosniff" || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/javascript") {
		t.Fatalf("bundle response %d %v", rec.Code, rec.Header())
	}
	call(versioned+"&v=duplicate", "", 403)
	s.Close()
	s, err = NewServer(svc, st, Config{SessionToken: "mgr", Capabilities: reg, Packages: []port.BuiltinPackage{p}})
	if err != nil {
		t.Fatal(err)
	}
	denied()
	approve()
	active()
	call(versioned, "", 409)
	call(strings.Replace(api, "team", "other", 1), "", 403)
	call(strings.Replace(bundle, "secure", "open", 1), "", 403)
	if err := s.SetFeatureApproval(scope, "audit"); err != nil {
		t.Fatal(err)
	}
	denied()
	approve()
	active()
	frames := make(chan any, 1)
	s.stream.feeds[zone.Secure] = &zoneFeed{listeners: map[chan any]struct{}{frames: {}}}
	if !s.UnregisterPackage("audit") {
		t.Fatal("remove")
	}
	delete(s.stream.feeds, zone.Secure)
	select {
	case frame := <-frames:
		hint, ok := frame.(CapabilityUpdated)
		if !ok || hint.Type != "capability.updated" || hint.WorkspaceID != "team" || hint.Zone != "secure" {
			t.Fatal(frame)
		}
	default:
		t.Fatal("missing unregister hint")
	}
	denied()
	if strings.Contains(call(cat, "", 200), "audit") {
		t.Fatal("still visible")
	}
	if err := s.RegisterPackages(p); err != nil {
		t.Fatal(err)
	}
	denied()
	approve()
	active()
	state, err := st.ReadFeatures(t.Context(), scope)
	if err != nil || state.Features["audit"].Revision != 1 {
		t.Fatal("settings not preserved", err)
	}
	s.UnregisterPackage("audit")
	p.DataVersion++
	if err := s.RegisterPackages(p); err != nil {
		t.Fatal(err)
	}
	approve()
	denied()
	if !strings.Contains(call(cat, "", 200), "migration_required") {
		t.Fatal("missing migration diagnostic")
	}
	s.UnregisterPackage("audit")
	p.DataVersion--
	p.Read = func(context.Context, port.FeatureScope) (json.RawMessage, error) {
		s.UnregisterPackage("audit")
		return json.RawMessage(`"stale"`), nil
	}
	if err := s.RegisterPackages(p); err != nil {
		t.Fatal(err)
	}
	approve()
	call(api, "", 403)
}
