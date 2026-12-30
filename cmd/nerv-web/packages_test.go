package main

import (
	"context"
	"encoding/json"
	"flag"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/adapter/web"
	"github.com/sayaya1090/nerv/internal/app"
	c "github.com/sayaya1090/nerv/internal/core/capability"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestHostPackageModes(t *testing.T) {
	flags := flag.NewFlagSet("test", flag.ContinueOnError)
	sources := hostPackageSources(flags)
	plan, err := composePackages(nil, false, sources)
	if err != nil || len(plan.packages) != 0 || len(plan.grants) != 0 {
		t.Fatal("default installation changed", err)
	}
	managed, err := composePackages(nil, true, sources)
	if len(sources) == 0 {
		if err == nil {
			t.Fatal("minimal build silently accepted package management")
		}
		return
	}
	if err != nil || len(managed.packages) != len(sources) || len(managed.grants) != 0 {
		t.Fatal("managed registration", err)
	}
	for _, p := range managed.packages {
		if !p.Managed {
			t.Fatal("unmanaged", p.Feature.ID)
		}
	}
	if err := flags.Set("document-approval-workspaces", "alpha, beta"); err != nil {
		t.Fatal(err)
	}
	if _, err := composePackages(nil, true, sources); err == nil {
		t.Fatal("accepted conflicting options")
	}
	// An unrelated factory without its own opt-in must stay dormant.
	sources = append(sources, packageSource{build: func(*app.Service) port.BuiltinPackage {
		t.Fatal("unselected")
		return port.BuiltinPackage{}
	}})
	plan, err = composePackages(nil, false, sources)
	if err != nil || len(plan.packages) != 1 || plan.packages[0].Feature.ID != "document-approval" || plan.packages[0].Managed || len(plan.grants) != 2 {
		t.Fatal("legacy selection", err)
	}
	if err := flags.Set("document-approval-workspaces", "alpha, "); err != nil {
		t.Fatal(err)
	}
	if _, err := composePackages(nil, false, sources); err == nil {
		t.Fatal("accepted empty workspace")
	}
}

func TestHostPackageMenus(t *testing.T) {
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	reg, err := hostCapabilities()
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, nil)
	svc.WithCapabilities(reg)
	svc.WithWorkspaces(map[string]workspace.Workspace{"team": {ID: "team"}})
	srv, err := web.NewServer(svc, st, web.Config{SessionToken: "mgr", Capabilities: reg})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	check := func(want bool) {
		t.Helper()
		for _, ws := range []string{"", "team"} {
			req := httptest.NewRequest("GET", "http://127.0.0.1/api/menus?zone=secure", nil)
			req.Header.Set("X-Nerv-Token", "mgr")
			req.Header.Set("X-Nerv-Workspace", ws)
			w := httptest.NewRecorder()
			srv.ServeHTTP(w, req)
			var response struct{ Menus []web.MenuEntry }
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &response) != nil {
				t.Fatalf("workspace %q: %d %s", ws, w.Code, w.Body)
			}
			paths := map[string]string{}
			for _, m := range response.Menus {
				paths[m.ID] = m.Path
			}
			if paths["cases"] != "/work" || (paths["releases"] == "/releases") != want {
				t.Fatalf("workspace %q: %v, want releases=%t", ws, paths, want)
			}
		}
	}
	linked := false
	for _, d := range reg.Catalog(c.Workspace, nil) {
		if d.ID == "stages" {
			linked = true
		}
	}
	check(linked)
	if reg.Unregister("stages") != linked {
		t.Fatal("unexpected stage registration")
	}
	check(false)
}

func TestHostPackageComposition(t *testing.T) {
	mock := func(id, ws string) packageSource {
		return packageSource{legacyWorkspaces: &ws, build: func(*app.Service) port.BuiltinPackage {
			return port.BuiltinPackage{
				Feature: c.Descriptor{
					ID: id, StepID: id, Version: "1.0.0", ContractVersion: 1,
					Group: "example", LaterPath: "/settings", Modes: []string{c.Workspace}, Permissions: []string{"workspace.read"},
					Provides: []c.Ref{{Capability: id + ".view", Version: "1.0.0"}}, ConfigSchema: c.Schema{Type: "object"},
					ExtensionPoints: []string{"menu", "route"}, UIExtensionIDs: []string{"pkg." + id + ".view"},
					I18n: c.I18n{
						Title: id + ".title", Summary: id + ".summary", On: id + ".on", Off: id + ".off",
						Short: id + ".short", What: id + ".what", Define: id + ".define", Workflow: id + ".workflow",
					},
				},
				Route:         "/plugins/" + id,
				Scopes:        port.PackageScopes{Installation: "node", Execution: "workspace", Settings: "workspace", Data: "workspace"},
				DataVersion:   1,
				BundleVersion: "1.0.0", BundleJS: "export function activate() {}",
				Read: func(context.Context, port.FeatureScope) (json.RawMessage, error) { return json.RawMessage("{}"), nil },
			}
		}}
	}
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, nil)
	svc.WithWorkspaces(map[string]workspace.Workspace{"team": {ID: "team"}, "other": {ID: "other"}})
	reg := new(c.Registry)
	svc.WithCapabilities(reg)
	plan, err := composePackages(svc, false, []packageSource{mock("audit", "team"), mock("review", " other ")})
	if err != nil {
		t.Fatal(err)
	}
	srv, err := web.NewServer(svc, st, web.Config{SessionToken: "mgr", Capabilities: reg, Packages: plan.packages})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	got := map[string]port.FeatureScope{}
	err = plan.approve("local", func(scope port.FeatureScope, id string, permissions ...string) error {
		if _, duplicate := got[id]; duplicate || !reflect.DeepEqual(permissions, []string{"workspace.read"}) {
			t.Fatalf("unexpected grant %s %v %v", id, scope, permissions)
		}
		got[id] = scope
		return srv.SetFeatureApproval(scope, id, permissions...)
	})
	want := map[string]port.FeatureScope{
		"audit":  {Node: "local", Zone: zone.Secure, Workspace: "team"},
		"review": {Node: "local", Zone: zone.Secure, Workspace: "other"},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatal(got, err)
	}
	catalog := func() []c.Descriptor { return reg.Catalog(c.Workspace, map[string]bool{"workspace.read": true}) }
	if len(catalog()) != 2 || !srv.UnregisterPackage("audit") || srv.UnregisterPackage("audit") {
		t.Fatal("package lifecycle")
	}
	if left := catalog(); len(left) != 1 || left[0].ID != "review" {
		t.Fatal(left)
	}
	if err := srv.RegisterPackages(plan.packages[0]); err != nil || len(catalog()) != 2 {
		t.Fatal("re-register", err)
	}
}
