package web

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/features"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestCapabilityCatalog(t *testing.T) {
	dir := t.TempDir()
	store, err := jsonl.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := features.Builtins()
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(store, nil)
	svc.WithWorkspaces(map[string]workspace.Workspace{"team": {ID: "team", Name: "Team"}})
	s, err := NewServer(svc, store, Config{Capabilities: registry, StateDir: dir, ConfigPath: filepath.Join(dir, "nerv.toml"), EnableBootstrap: true, SessionToken: "mgr", OpenToken: "reader"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	get := func(path, token string, status int, wantCode ...string) CapabilityCatalog {
		t.Helper()
		req := httptest.NewRequest("GET", "http://localhost/api/"+path, nil)
		if token == "setup" {
			req.Header.Set(setupTokenHeader, s.InitialSetupToken())
		} else if token == "bad" {
			req.Header.Set(setupTokenHeader, "bad")
		} else if token != "" {
			req.Header.Set("X-Nerv-Token", token)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		if len(wantCode) > 0 {
			var problem struct{ Code, Error string }
			if json.Unmarshal(w.Body.Bytes(), &problem) != nil || problem.Code != wantCode[0] || problem.Error == "" {
				t.Fatalf("%s: expected %s, got %s", path, wantCode[0], w.Body)
			}
		}
		var result CapabilityCatalog
		if status == 200 {
			if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || result.ContractVersion != 1 || result.Revision == "" || result.Features == nil || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
				t.Fatal(w.Body.String())
			}
		}
		return result
	}
	const setup = "setup/capabilities?mode="
	const team = "capabilities?zone=secure&workspace_id=team"
	get(setup+"initial", "bad", 403)
	get(team, "", 401)
	get(team, "reader", 403)
	get("capabilities?zone=secure&workspace_id=hidden", "mgr", 403)
	get(team+"&mode=initial", "mgr", 400, "scope_mismatch")
	get(team+"&contract_version=2", "mgr", 400, "unsupported_contract")
	get(team+"&permissions=private.read", "mgr", 400)
	get(team+"&workspace_id=other", "mgr", 400)
	all := []string{"repo", "seats", "connector", "stages", "endpoint", "vault"}
	for _, test := range []struct {
		path, token, mode string
		n                 int
	}{{setup + "initial", "setup", "initial", 6}, {setup + "join_cluster", "setup", "join_cluster", 2}, {team, "mgr", "workspace", 4}} {
		got := get(test.path, test.token, 200)
		if got.Mode != test.mode || len(got.Features) != test.n {
			t.Fatalf("%+v", got)
		}
		for i, f := range got.Features {
			if f.ID != all[i] || f.Order != (i+1)*10 || !f.Configurable || len(f.Reasons) != 1 || f.Reasons[0].Message == "" || f.EffectiveState != "unknown" || f.Requires == nil {
				t.Fatalf("%+v", f)
			}
		}
	}
	before := get(team, "mgr", 200)
	if before.WorkspaceID != "team" || before.Features[3].UIExtensionIDs[0] != "releases" || len(before.Features[3].ConditionalRequires) == 0 {
		t.Fatal(before)
	}
	hidden := before.Features[0].Descriptor
	hidden.ID = "example.secret"
	hidden.StepID = hidden.ID
	hidden.Permissions = []string{"private.read"}
	if err := registry.Register(hidden); err != nil {
		t.Fatal(err)
	}
	if got := get(team, "mgr", 200); got.Revision != before.Revision || len(got.Features) != 4 {
		t.Fatal("hidden declaration leaked")
	}
	if !registry.Unregister("stages") || get(team, "mgr", 200).Revision == before.Revision {
		t.Fatal("stale revision")
	}
}

func TestCapabilityWireExamples(t *testing.T) {
	raw, err := os.ReadFile("../../../docs/onboarding/capability-v1.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases map[string]json.RawMessage
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	registry, err := features.Builtins()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"catalog", "preview", "save", "blocked", "legacy", "updated"} {
		t.Run(name, func(t *testing.T) {
			var dst any
			switch name {
			case "updated":
				dst = &CapabilityUpdated{}
			case "legacy", "catalog":
				dst = &CapabilityCatalog{}
			default:
				dst = &CapabilityChange{}
			}
			if err := json.Unmarshal(cases[name], dst); err != nil {
				t.Fatal(err)
			}
			if name == "legacy" {
				if dst.(*CapabilityCatalog).ContractVersion != 0 {
					t.Fatal("legacy server accepted")
				}
				return
			}
			if event, ok := dst.(*CapabilityUpdated); ok {
				var save CapabilityChange
				if json.Unmarshal(cases["save"], &save) != nil || event.Type != "capability.updated" || event.ContractVersion != save.ContractVersion || event.Zone != save.Zone || event.WorkspaceID != save.WorkspaceID || event.Revision != save.Revision {
					t.Fatal("invalidation scope differs from committed save")
				}
			} else if change, ok := dst.(*CapabilityChange); ok {
				if change.Valid != (name != "blocked") || change.Applied != (name == "save") || (len(change.Diagnostics) > 0) != (name == "blocked") {
					t.Fatal(name)
				}
			} else if got := dst.(*CapabilityCatalog); !reflect.DeepEqual(got.Features[0].Descriptor, registry.Catalog("workspace", nil)[0].Wire()) {
				t.Fatal("repo example drift")
			}
			encoded, err := json.Marshal(dst)
			if err != nil {
				t.Fatal(err)
			}
			var got, want any
			if json.Unmarshal(encoded, &got) != nil || json.Unmarshal(cases[name], &want) != nil || !reflect.DeepEqual(got, want) {
				t.Fatal("contract drift", string(encoded))
			}
		})
	}
}

func TestCapabilityEmptyHost(t *testing.T) {
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(store, nil)
	s, err := NewServer(svc, store, Config{SessionToken: "manager"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	req := httptest.NewRequest("GET", "http://localhost/api/setup/capabilities?mode=workspace", nil)
	req.Header.Set("X-Nerv-Token", "manager")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"features":[]`) {
		t.Fatal(w.Code, w.Body.String())
	}
	req = httptest.NewRequest("GET", "http://localhost/api/setup/capabilities?mode=join_cluster", nil)
	req.Header.Set("X-Nerv-Token", "manager")
	w = httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"mode":"join_cluster"`) {
		t.Fatal(w.Code, w.Body.String())
	}
	c, err := svc.OpenCase(t.Context(), "CASE-EMPTY", "basic work", zone.Secure, 10, 1)
	if err != nil {
		t.Fatal(err)
	}
	if loaded, err := svc.LoadCase(t.Context(), c.ID); err != nil || loaded.ID != c.ID {
		t.Fatal(err)
	}
}
