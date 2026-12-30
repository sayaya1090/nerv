//go:build !nerv_minimal

package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/adapter/web"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type moduleConnector struct {
	port.ExternalConnector
	calls int
}

func (*moduleConnector) Name() string     { return "fixture" }
func (*moduleConnector) Zone() zone.Zone  { return zone.Secure }
func (*moduleConnector) Target() string   { return "secret-target" }
func (*moduleConnector) Provider() string { return "fixture" }
func (m *moduleConnector) FetchOpenItems(context.Context) ([]port.ExternalIssueEnvelope, []port.ExternalPREnvelope, error) {
	m.calls++
	return nil, nil, errors.New("fixture called")
}

func TestSoftwareModules(t *testing.T) {
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, nil)
	svc.WithRepos(map[string]string{"existing": "/private/path", "secret": "/other"})
	conn := new(moduleConnector)
	svc.WithConnectors(map[string]port.ExternalConnector{"fixture": conn})
	for _, ws := range []string{"one", "two"} {
		r := delivery.Release{ReleaseID: "REL-" + ws, Zone: zone.Secure, WorkspaceID: ws, State: delivery.ReleasePlanning, Version: "v1.0.0", ProjectID: "dev"}
		data, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.AppendGlobal(t.Context(), zone.Secure, ledger.Event{Type: ledger.ReleasePlanned, Zone: zone.Secure, Actor: ledger.Actor{Kind: "manager", ID: "local"}, Data: data}); err != nil {
			t.Fatal(err)
		}
	}
	svc.WithWorkspaces(map[string]workspace.Workspace{
		"one": {ID: "one", Connectors: []string{"fixture"}, Repositories: []string{"existing"}},
		"two": {ID: "two", Repositories: []string{"secret"}},
	})
	svc.WithProjects(map[string]delivery.Project{"dev": {ProjectID: "dev", WorkspaceID: "one", Zone: zone.Secure, RepoID: "existing"}, "other": {WorkspaceID: "two", Zone: zone.Secure, RepoID: "secret"}})
	start := func(upgrade bool) *web.Server {
		registry, err := hostCapabilities()
		if err != nil {
			t.Fatal(err)
		}
		svc.WithCapabilities(registry)
		plan, err := composePackages(svc, true, hostPackageSources(flag.NewFlagSet("test", flag.ContinueOnError)))
		if err != nil {
			t.Fatal(err)
		}
		if upgrade {
			for i := range plan.packages {
				pkg := &plan.packages[i]
				pkg.Feature.Version = "1.1.0"
				pkg.BundleVersion = pkg.Feature.Version
				pkg.DataVersion++
			}
		}
		srv, err := web.NewServer(svc, st, web.Config{Capabilities: registry, Packages: plan.packages, SessionToken: "mgr"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(srv.Close)
		return srv
	}
	scope := port.FeatureScope{Node: "local", Workspace: "one", Zone: zone.Secure}
	original, err := st.ReadFeatures(t.Context(), scope)
	if err != nil {
		t.Fatal(err)
	}
	profile := port.FeatureSettings{Version: "1.0.0", Revision: 7, Profiles: map[string]port.ProviderSettings{"saved": {Revision: 3}}}
	profile.Selection.Enabled = true
	profile.Selection.Options = map[string]string{"stage_kind": "software", "pr_automation": "disabled"}
	original.Features["stages"] = profile
	original.Generation++
	if err := st.CommitFeatures(t.Context(), original); err != nil {
		t.Fatal(err)
	}
	srv := start(false)
	badScope := port.FeatureScope{Node: "local", Workspace: "two", Zone: zone.Secure}
	bad, err := st.ReadFeatures(t.Context(), badScope)
	if err != nil {
		t.Fatal(err)
	}
	bad.Features["repo"] = port.FeatureSettings{Version: "1.0.0", DataVersion: 99}
	bad.Generation++
	if err := st.CommitFeatures(t.Context(), bad); err != nil {
		t.Fatal(err)
	}
	call := func(ws, path, z, body string, status int) string {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		if strings.Contains(path, "?") {
			path += "&zone=" + z
		} else {
			path += "?zone=" + z
		}
		if ws != "" {
			path += "&workspace_id=" + ws
		}
		req := httptest.NewRequest(method, "https://localhost"+path, strings.NewReader(body))
		req.Header.Set("X-Nerv-Token", "mgr")
		req.Header.Set("Origin", "https://localhost")
		req.Header.Set("Content-Type", "application/json")
		if ws != "" {
			req.Header.Set("X-Nerv-Workspace", ws)
		}
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s %s %s want %d got %d %s", ws, path, body, status, w.Code, w.Body)
		}
		return w.Body.String()
	}
	var setup web.CapabilityCatalog
	if err := json.Unmarshal([]byte(call("", "/api/setup/capabilities", "secure", "", 200)), &setup); err != nil {
		t.Fatal(err)
	}
	var steps []string
	for _, feature := range setup.Features {
		if feature.Package != nil {
			t.Fatal("runtime package exposed in onboarding")
		}
		steps = append(steps, feature.ID)
	}
	if strings.Join(steps, ",") != "repo,seats,connector,stages" {
		t.Fatalf("workspace setup catalog: %v", steps)
	}
	const management = "/api/package-management"
	act := func(ws, id, action string) {
		t.Helper()
		var m struct{ Revision string }
		if err := json.Unmarshal([]byte(call(ws, management, "secure", "", 200)), &m); err != nil {
			t.Fatal(err)
		}
		data, _ := json.Marshal(map[string]string{"id": id, "action": action, "expected_revision": m.Revision})
		call(ws, management, "secure", string(data), 200)
	}
	check := func(id, key string) {
		t.Helper()
		path := "/api/packages/" + id + "/"
		data := call("one", path+"read", "secure", "", 200)
		var got map[string]any
		if json.Unmarshal([]byte(data), &got) != nil || got["workspace_id"] != "one" || got[key] == nil || strings.Contains(data, "secret") || strings.Contains(data, "/private/") {
			t.Fatal(data)
		}
		if id == "releases" && (!strings.Contains(data, "REL-one") || strings.Contains(data, "REL-two")) || id == "connector" && !strings.Contains(data, "fixture") {
			t.Fatal(data)
		}
		if id == "repo" && !strings.Contains(data, "existing") || id == "stages" && !strings.Contains(data, "dev") {
			t.Fatal(data)
		}
		if !strings.Contains(call("one", path+"bundle.js", "secure", "", 200), "export function activate") {
			t.Fatal(id)
		}
		call("two", path+"read", "secure", "", 403)
		call("one", path+"read", "open", "", 403)
	}
	call("one", "/api/releases", "secure", "", 403)
	call("", "/api/releases", "secure", "", 403)
	call("one", "/api/projects", "secure", "", 403)
	call("one", "/api/connectors", "secure", "", 403)
	if _, err := svc.PlanRelease(t.Context(), delivery.Release{Zone: zone.Secure, WorkspaceID: "one"}); !errors.Is(err, app.ErrCapabilityDenied) {
		t.Fatal(err)
	}
	ids := []string{"repo", "connector", "releases", "stages"}
	keys := []string{"repositories", "connectors", "releases", "stages"}
	for i, id := range ids {
		path := "/api/packages/" + id + "/read"
		act("", id, "allow")
		act("", id, "install")
		call("one", path, "secure", "", 403)
		act("one", id, "enable")
		check(id, keys[i])
	}
	var revision struct{ Revision string }
	if err := json.Unmarshal([]byte(call("two", management, "secure", "", 200)), &revision); err != nil {
		t.Fatal(err)
	}
	incompatible, _ := json.Marshal(map[string]string{"action": "enable", "id": "repo", "expected_revision": revision.Revision})
	call("two", management, "secure", string(incompatible), 409)
	call("two", "/api/packages/repo/read", "secure", "", 403)
	unchanged, err := st.ReadFeatures(t.Context(), badScope)
	if err != nil || !reflect.DeepEqual(unchanged, bad) {
		t.Fatal("incompatible profile overwritten", err)
	}
	var cat web.CapabilityCatalog
	if err := json.Unmarshal([]byte(call("one", "/api/capabilities", "secure", "", 200)), &cat); err != nil {
		t.Fatal(err)
	}
	if cat.ContractVersion != 1 || cat.Zone != "secure" || cat.WorkspaceID != "one" || cat.Revision == "" {
		t.Fatal("invalid workspace catalog", cat)
	}
	version := "?v=" + url.QueryEscape(cat.Revision)
	enabled := map[string]bool{}
	for _, f := range cat.Features {
		if f.Package == nil {
			continue
		}
		if f.Version != "1.0.0" || f.Package.Route != "/plugins/"+f.ID || f.EffectiveState != "enabled" || len(f.UIExtensionIDs) == 0 {
			t.Fatal(f)
		}
		prefix := "/api/packages/" + f.ID + "/"
		if f.Package.APIPath != prefix+"read" || f.Package.BundlePath != prefix+"bundle.js" || f.UIExtensionIDs[0] == "" {
			t.Fatal("invalid module paths or UI extension", f)
		}
		call("one", prefix+"module-session"+version, "secure", "", 200)
		call("one", f.Package.BundlePath+version, "secure", "", 200)
		call("one", f.Package.APIPath+version, "secure", "", 200)
		enabled[f.ID] = true
	}
	for _, id := range ids {
		if !enabled[id] {
			t.Fatalf("missing %s", id)
		}
		call("one", "/packages/"+id+"/bundle.mjs", "secure", "", 404)
	}
	call("one", "/api/releases", "secure", "", 200)
	call("one", "/api/projects", "secure", "", 200)
	call("two", "/api/releases", "secure", "", 403)
	call("one", "/api/releases", "open", "", 403)
	if _, err := svc.PullWorkspaceConnector(t.Context(), "one", "fixture"); err == nil || conn.calls != 1 {
		t.Fatal("approved connector did not execute", err)
	}
	act("one", "connector", "disable")
	call("one", "/api/packages/connector/module-session"+version, "secure", "", 403)
	call("one", "/api/packages/connector/bundle.js"+version, "secure", "", 403)
	call("one", "/api/packages/repo/read"+version, "secure", "", 409)
	if _, err := svc.PullWorkspaceConnector(t.Context(), "one", "fixture"); !errors.Is(err, app.ErrCapabilityDenied) || conn.calls != 1 {
		t.Fatal("connector executed after disable", err)
	}
	act("one", "connector", "enable")
	act("one", "stages", "disable")
	call("one", "/api/projects", "secure", "", 403)
	if !errors.Is(svc.DeleteProject(t.Context(), "dev"), app.ErrCapabilityDenied) {
		t.Fatal("deleted after revocation")
	}
	act("one", "stages", "enable")
	check("stages", "stages")
	act("", "repo", "deny")
	call("one", "/api/packages/repo/read", "secure", "", 403)
	call("one", "/api/packages/stages/read", "secure", "", 403)
	act("", "repo", "allow")
	call("one", "/api/packages/repo/read", "secure", "", 403)
	act("one", "repo", "enable")
	check("repo", "repositories")
	// Removal uses the signed impact preview. Reinstallation alone must not
	// issue a replacement grant or discard an existing settings profile.
	var preview struct {
		Revision, Confirmation string
		Valid                  bool
	}
	if err := json.Unmarshal([]byte(call("", management, "secure", "", 200)), &preview); err != nil {
		t.Fatal(err)
	}
	remove := func(dry bool) string {
		data, _ := json.Marshal(map[string]any{"action": "remove", "id": "stages", "preview": dry, "expected_revision": preview.Revision, "confirmation": preview.Confirmation})
		return call("", management, "secure", string(data), 200)
	}
	if err := json.Unmarshal([]byte(remove(true)), &preview); err != nil || !preview.Valid || preview.Confirmation == "" {
		t.Fatal("invalid preview", err, preview)
	}
	remove(false)
	call("one", "/api/projects", "secure", "", 403)
	act("", "stages", "install")
	call("one", "/api/packages/stages/read", "secure", "", 403)
	act("one", "stages", "enable")
	check("stages", "stages")
	// Present incompatible replacements against the existing installation.
	// A rejected update must leave the original versions usable after restart.
	for i := len(ids) - 1; i >= 0; i-- {
		act("one", ids[i], "disable")
	}
	srv.Close()
	srv = start(true)
	for _, id := range ids {
		var result struct {
			Revision, Confirmation string
			Reason                 string `json:"reason_code"`
			Valid, Blocked         bool
		}
		if err := json.Unmarshal([]byte(call("", management, "secure", "", 200)), &result); err != nil {
			t.Fatal(err)
		}
		update := func(dry bool, status int) string {
			data, _ := json.Marshal(map[string]any{"action": "update", "id": id, "preview": dry, "expected_revision": result.Revision, "confirmation": result.Confirmation})
			return call("", management, "secure", string(data), status)
		}
		if err := json.Unmarshal([]byte(update(true, 200)), &result); err != nil || result.Valid || !result.Blocked || result.Reason != "migration_required" || result.Confirmation == "" {
			t.Fatal(id, result, err)
		}
		if !strings.Contains(update(false, 409), "migration_required") {
			t.Fatalf("%s: unexpected update rejection", id)
		}
		call("one", "/api/packages/"+id+"/read", "secure", "", 403)
	}
	srv.Close()
	srv = start(false)
	for i, id := range ids {
		call("one", "/api/packages/"+id+"/read", "secure", "", 403)
		act("one", id, "enable")
		check(id, keys[i])
	}
	if !srv.UnregisterPackage("releases") {
		t.Fatal("unregister")
	}
	call("one", "/api/releases", "secure", "", 403)
	if _, err := svc.PlanRelease(t.Context(), delivery.Release{Zone: zone.Secure, WorkspaceID: "one"}); !errors.Is(err, app.ErrCapabilityDenied) {
		t.Fatal(err)
	}
	srv.Close()
	bare := app.NewService(st, nil)
	if _, err := bare.PlanRelease(t.Context(), delivery.Release{Zone: zone.Secure, WorkspaceID: "one"}); !errors.Is(err, app.ErrCapabilityDenied) {
		t.Fatal("legacy execution restored", err)
	}
	reg, err := hostCapabilities()
	if err != nil {
		t.Fatal(err)
	}
	srv, err = web.NewServer(bare, st, web.Config{Capabilities: reg, SessionToken: "mgr"})
	if err != nil {
		t.Fatal(err)
	}
	call("", "/api/releases", "secure", "", 403)
	srv.Close()
	srv = start(false)
	for i, id := range ids {
		call("one", "/api/packages/"+id+"/read", "secure", "", 403)
		act("one", id, "enable")
		check(id, keys[i])
	}
	after, err := st.ReadFeatures(t.Context(), scope)
	if err != nil || !reflect.DeepEqual(after, original) {
		t.Fatalf("legacy profile changed: %v %v", after, err)
	}
}
