//go:build coupling_integration

package web

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/features"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
	"github.com/sayaya1090/nerv/sdk/pluginmanifest"
)

type residueSpec struct {
	ID, Dir, Projection, Menu, DOM, Result, Frame string
	Routes                                        []string
	Events, Jobs                                  []string
}

var residueControl = residueSpec{ID: "ext-control", Dir: "control"}
var residueShared = []string{"/api/cases", "/api/seats", "/api/telemetry/usage", "/api/org-optimization/proposals"}

func residueAbsent(registered bool, status int, shared bool) bool {
	if shared {
		return status == http.StatusForbidden
	}
	return !registered && status == http.StatusNotFound
}

func TestResidueNegative(t *testing.T) {
	if residueAbsent(true, 403, false) || residueAbsent(false, 403, false) || residueAbsent(true, 404, false) || !residueAbsent(false, 404, false) || !residueAbsent(true, 403, true) {
		t.Fatal("dedicated and shared routes confused")
	}
}

func residueLoad(t *testing.T, s *Server, p residueSpec, key ed25519.PrivateKey) {
	t.Helper()
	read := func(name string) []byte {
		b, e := os.ReadFile(filepath.Join(os.Getenv("COUPLING_RELEASES"), p.Dir, "dist", name))
		if e != nil {
			t.Fatal(e)
		}
		return b
	}
	raw, artifact := read("manifest.json"), read("artifact.bin")
	m, e := pluginmanifest.Parse(raw)
	if e != nil || m.ID != p.ID || m.Version != "1.0.0" {
		t.Fatal(p.ID, e)
	}
	pin := pluginmanifest.Pin{ID: m.ID, Projection: p.Projection, KeyID: m.KeyID, PublicKey: key.Public().(ed25519.PublicKey), Source: m.Source}
	if e = s.LoadExternal(t.Context(), pin, m.Version, raw, ed25519.Sign(key, raw), artifact); e != nil {
		t.Fatal(e)
	}
	t.Logf("loaded %s sha256=%x", p.ID, sha256.Sum256(artifact))
}

// Each binary uses a fresh ledger and one browser session across transitions.
// The loopback server exposes the same authenticated catalog and signed frames.
func TestPluginResidue(t *testing.T) {
	var residuePlugins []residueSpec
	residueContract, err := os.ReadFile(filepath.Join(filepath.Dir(os.Getenv("RESIDUE_BROWSER")), "plugin-residue.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(residueContract, &residuePlugins); err != nil || len(residuePlugins) < 2 {
		t.Fatal("invalid contract", err)
	}
	for _, p := range residuePlugins {
		if len(p.Routes) == 0 || p.Result == "" || p.Frame == "" || p.Menu == "" || p.DOM == "" || !slices.Contains(p.Jobs, "read") {
			t.Fatal("incomplete contract", p.ID)
		}
	}
	root := os.Getenv("COUPLING_RELEASES")
	if root == "" {
		t.Fatal("missing distributions")
	}
	ctx := t.Context()
	dir := t.TempDir()
	_, key, e := ed25519.GenerateKey(nil)
	if e != nil {
		t.Fatal(e)
	}
	start := func() *Server {
		st, e := jsonl.New(dir)
		if e != nil {
			t.Fatal(e)
		}
		reg, e := features.Builtins()
		if e != nil {
			t.Fatal(e)
		}
		svc := app.NewService(st, nil).WithRepositoryPorts(port.RepositoryPorts{History: couplingHistory{"both": "app/a.go\nlib/b.go"}}).WithRepos(map[string]string{"repo": "fixture"})
		svc.WithCapabilities(reg)
		svc.WithWorkspaces(map[string]workspace.Workspace{"one": {ID: "one", Name: "First", Repositories: []string{"repo"}}, "two": {ID: "two", Name: "Second", Repositories: []string{"repo"}}})
		s, e := NewServer(svc, st, Config{Capabilities: reg, SessionToken: "mgr"})
		if e != nil {
			t.Fatal(e)
		}
		return s
	}
	s := start()
	defer func() { s.Close() }()
	spaces := []string{"one", "two"}
	for _, ws := range spaces {
		if _, e := s.svc.OpenCaseWithOptions(ctx, app.OpenCaseOptions{ID: "CASE-" + ws, Goal: "work-" + ws, Zone: zone.Secure, WorkspaceID: ws, MaxMinutes: 10, MaxCostUSD: 1}); e != nil {
			t.Fatal(e)
		}
		_, e := s.svc.CreateOrReviseOrgProposal(ctx, app.CreateOrgProposalRequest{Scope: app.OrgProposalScope{Zone: zone.Secure, WorkspaceID: ws}, SnapshotID: "snapshot-" + ws, ActionKind: app.OrgActionKeep, Title: "prior-" + ws, Rationale: "history"})
		if e != nil {
			t.Fatal(e)
		}
	}
	applied := time.Now().UTC().Add(-48 * time.Hour)
	data, _ := json.Marshal(map[string]any{"provision_id": "orgprov_fixture", "proposal_id": "p", "seat_id": "dev", "workspace_ids": []string{"one"}, "repo_id": "repo", "applied_at": applied})
	if _, e := s.store.AppendGlobal(ctx, zone.Secure, ledger.Event{Type: ledger.Type("org.provision.completed"), Zone: zone.Secure, TS: applied, Actor: ledger.Actor{Kind: "manager", ID: "admin"}, Data: data}); e != nil {
		t.Fatal(e)
	}
	call, manage := pluginTestClient(t, &s)
	allow := func(p residueSpec) {
		_, policy, err := s.readPolicy(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !policy[p.ID].Allowed {
			manage(p.ID, "", "allow")
		}
	}
	install := func(p residueSpec) {
		residueLoad(t, s, p, key)
		allow(p)
		manage(p.ID, "one", "install")
		manage(p.ID, "one", "enable")
	}
	control := func() {
		residueLoad(t, s, residueControl, key)
		manage(residueControl.ID, "", "allow")
		for _, ws := range spaces {
			manage(residueControl.ID, ws, "install")
			manage(residueControl.ID, ws, "enable")
		}
	}
	c, a := residuePlugins[0], residuePlugins[1]
	// No provider, configuration or registration before the first observation.
	for _, p := range residuePlugins {
		if _, ok := s.packages[p.ID]; ok {
			t.Fatal("preloaded", p.ID)
		}
	}
	control()
	browser := residueBrowser(t, s, residuePlugins)
	check := func(state string, active ...string) {
		t.Helper()
		enabled := map[string]bool{}
		for _, id := range active {
			enabled[id] = true
		}
		for _, ws := range spaces {
			t.Run(state+"-"+ws, func(t *testing.T) {
				client, _ := pluginTestClient(t, &s)
				for _, path := range residueShared {
					b := client(ws, path, "", 200).Body.String()
					if !json.Valid([]byte(b)) || path == "/api/cases" && !strings.Contains(b, "CASE-"+ws) || strings.HasSuffix(path, "/proposals") && !strings.Contains(b, "prior-"+ws) {
						t.Errorf("missing core data %s %s", ws, path)
					}
				}
				if !strings.Contains(client(ws, "/api/packages/ext-control/read", "", 200).Body.String(), map[string]string{"one": "First", "two": "Second"}[ws]) {
					t.Error("unrelated plugin lost")
				}
				client(ws, "/api/packages/ext-control/read?zone=open", "", 403)
				var cat CapabilityCatalog
				if e := json.Unmarshal(client(ws, capabilitiesPath, "", 200).Body.Bytes(), &cat); e != nil || cat.Revision == "" {
					t.Fatal("catalog", e)
				}
				for _, p := range residuePlugins {
					on := enabled[p.ID] && ws == "one"
					count := 0
					for _, f := range cat.Features {
						if f.ID == p.ID && f.EffectiveState == "enabled" {
							count++
							if f.Package == nil || f.Package.Route != p.Menu {
								t.Error("menu", p.ID)
							}
						}
					}
					if (count == 1) != on || count > 1 {
						t.Errorf("enabled %s count=%d want=%v", p.ID, count, on)
					}
					path := "/api/packages/" + p.ID + "/read"
					if on {
						b := client(ws, path, "", 200).Body.String()
						t.Log("executed", p.ID)
						if !strings.Contains(b, p.Result) {
							t.Errorf("%s missing result %.150s", p.ID, b)
						}
					} else {
						client(ws, path, "", 403)
						client(ws, "/api/packages/"+p.ID+"/module-session?zone=secure&v="+cat.Revision, "", 403)
					}
					for _, route := range p.Routes {
						want := on
						var body string
						if strings.HasSuffix(route, "/diagnose") {
							body = `{"use_judge":false}`
							want = want && enabled[c.ID]
						}
						method := "GET"
						if body != "" {
							method = "POST"
						}
						registered := false
						for _, spec := range s.RouteSpecs() {
							if spec.Path == route {
								registered = true
							}
						}
						req := httptest.NewRequest(method, "https://localhost"+route+"?zone=secure&workspace_id="+ws, strings.NewReader(body))
						req.Header.Set("Origin", "https://localhost")
						req.Header.Set("X-Nerv-Token", "mgr")
						req.Header.Set("Content-Type", "application/json")
						_, pattern := s.mux.Handler(req)
						registered = registered || pattern == route || pattern == method+" "+route
						w := httptest.NewRecorder()
						s.ServeHTTP(w, req)
						t.Logf("route %s registered=%t status=%d", route, registered, w.Code)
						if !want && !residueAbsent(registered, w.Code, false) {
							t.Errorf("residual %s registered=%t status=%d", route, registered, w.Code)
						}
						if want && (registered && w.Code != 200 || !registered && w.Code != 404) {
							t.Errorf("active %s status=%d", route, w.Code)
						}
					}
					_, entries, err := s.readPolicy(ctx)
					if err != nil {
						t.Fatal(err)
					}
					s.settingsMu.Lock()
					scope := port.FeatureScope{Node: s.settingsNode(), Zone: zone.Secure, Workspace: ws}
					_, granted := s.featureApprovals[approvalKey{scope, p.ID}]
					if granted != on {
						t.Errorf("grant %s %v", p.ID, granted)
					}
					if !on {
						node := s.serviceGraphLocked(serviceScope{ws, "repo"}, entries)[p.ID]
						if len(node.grant.Subscribe) > 0 {
							t.Errorf("live subscriptions %s %v", p.ID, node.grant.Subscribe)
						}
						for _, v := range s.serviceMapsLocked(ws, entries)[p.ID] {
							if v.State.Active {
								t.Errorf("service still active %s %v", p.ID, p.Events)
							}
						}
					}
					if ext := s.packages[p.ID].external; ext != nil && !on {
						if state == "absent" || state == "removed" || state == "restart" {
							t.Errorf("package still registered %s", p.ID)
						}
						if len(ext.calls[ws]) != 0 {
							t.Errorf("live jobs %v", p.Jobs)
						}
						if ext.manifest.Services != nil && !slices.Equal(ext.manifest.Services.Subscribe, p.Events) {
							t.Errorf("unexpected subscriptions %v", p.Events)
						}
					}
					s.settingsMu.Unlock()
				}
			})
		}
		browser(state, active)
	}
	check("absent")
	install(c)
	check("coupling", c.ID)
	manage(c.ID, "one", "remove")
	s.UnregisterPackage(c.ID)
	install(a)
	check("analysis", a.ID)
	install(c)
	// Inject a cancellable in-flight job into the same registry used by WASI.
	stop := func(p residueSpec, ws, action string) {
		ext := s.packages[p.ID].external
		job, cancel := context.WithCancel(ctx)
		defer cancel()
		s.settingsMu.Lock()
		if ext.calls["one"] == nil {
			ext.calls["one"] = map[string]context.CancelFunc{}
		}
		ext.calls["one"]["probe"] = cancel
		s.settingsMu.Unlock()
		manage(p.ID, ws, action)
		if job.Err() == nil {
			t.Error("worker not cancelled", p.ID, action)
		}
	}
	check("both", c.ID, a.ID)
	for _, p := range residuePlugins {
		stop(p, "one", "disable")
	}
	check("disabled")
	for _, p := range residuePlugins {
		manage(p.ID, "one", "enable")
	}
	check("enabled", c.ID, a.ID)
	for _, p := range residuePlugins {
		stop(p, "", "deny")
	}
	check("revoked")
	for _, p := range residuePlugins {
		allow(p)
	}
	check("allowed")
	for _, p := range residuePlugins {
		manage(p.ID, "one", "enable")
	}
	check("approved", c.ID, a.ID)
	for _, p := range residuePlugins {
		stop(p, "one", "remove")
		if !s.UnregisterPackage(p.ID) {
			t.Fatal("unregister", p.ID)
		}
	}
	check("removed")
	browser("", nil)
	s.Close()
	s = start()
	residueLoad(t, s, residueControl, key)
	for _, ws := range spaces {
		call(ws, "/api/packages/ext-control/read", "", 403)
		manage(residueControl.ID, ws, "enable")
	}
	browser = residueBrowser(t, s, residuePlugins)
	check("restart")
	for _, p := range residuePlugins {
		residueLoad(t, s, p, key)
		allow(p)
		manage(p.ID, "one", "install")
	}
	check("reinstalled")
	for _, p := range residuePlugins {
		manage(p.ID, "one", "enable")
	}
	check("reapproved", c.ID, a.ID)
	browser("", nil)
}

func residueBrowser(t *testing.T, s *Server, residuePlugins []residueSpec) func(string, []string) {
	t.Helper()
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, "node", os.Getenv("RESIDUE_BROWSER"), srv.URL)
	in, e := cmd.StdinPipe()
	if e != nil {
		t.Fatal(e)
	}
	out, e := cmd.StdoutPipe()
	if e != nil {
		t.Fatal(e)
	}
	cmd.Stderr = os.Stderr
	if e = cmd.Start(); e != nil {
		t.Fatal(e)
	}
	enc, scan := json.NewEncoder(in), bufio.NewScanner(out)
	return func(state string, active []string) {
		t.Helper()
		if state == "" {
			in.Close()
			if e := cmd.Wait(); e != nil {
				t.Fatal("browser", e)
			}
			return
		}
		if e := enc.Encode(map[string]any{"state": state, "plugins": residuePlugins, "active": active}); e != nil {
			t.Fatal(e)
		}
		if !scan.Scan() || scan.Text() != "PASS "+state {
			t.Fatalf("browser %s: %s %v", state, scan.Text(), scan.Err())
		}
		t.Log("browser", scan.Text())
	}
}
