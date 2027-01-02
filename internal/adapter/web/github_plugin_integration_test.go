//go:build github_integration

package web

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/adapter/connector"
	"github.com/sayaya1090/nerv/internal/adapter/features"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
	"github.com/sayaya1090/nerv/sdk/pluginmanifest"
)

type sourceFixture struct {
	port.ExternalConnector
	port.PullRequestCreator
	name, target string
}

func (f sourceFixture) Name() string   { return f.name }
func (f sourceFixture) Target() string { return f.target }
func (sourceFixture) Zone() zone.Zone  { return zone.Secure }
func (sourceFixture) Provider() string { return "github" }

// Trigger a change during the host's post-invocation projection check.
type recheckedSource struct {
	sourceFixture
	reads   int
	recheck func() string
}

func (f *recheckedSource) Target() string {
	f.reads++
	if f.reads == 1 {
		return f.target
	}
	return f.recheck()
}

func TestGitHubPluginLifecycle(t *testing.T) {
	const id = "ext-github"
	const prefix = "/api/packages/" + id + "/"
	const read = prefix + "read"
	const frame = prefix + "frame.html?zone=secure&v="
	root := os.Getenv("GITHUB_PLUGIN_RELEASES")
	if root == "" {
		t.Fatal("missing release directory")
	}
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	start := func() *Server {
		reg, err := features.Builtins()
		if err != nil {
			t.Fatal(err)
		}
		svc := app.NewService(st, nil)
		svc.WithCapabilities(reg)
		svc.WithWorkspaces(map[string]workspace.Workspace{
			"one": {ID: "one", Repositories: []string{"repo"}, Connectors: []string{"gh"}},
			"two": {ID: "two", Repositories: []string{"second"}, Connectors: []string{"other"}},
		})
		s, err := NewServer(svc, st, Config{Capabilities: reg, SessionToken: "mgr"})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := start()
	defer func() { s.Close() }()
	call, manage := pluginTestClient(t, &s)
	sha := strings.Repeat("a", 40)
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/api/v4/projects/group/project/repository/branches/main" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"commit":{"id":"` + sha + `"}}`))
	}))
	defer other.Close()
	const secret = "fixture-gitlab-webhook"
	t.Setenv("TEST_LIFECYCLE_GL_SECRET", secret)
	gl, err := connector.NewExternalConnector(config.IntegrationProfile{Name: "gl", Provider: "gitlab", Zone: zone.Secure, Repo: "group/project", APIBaseURL: other.URL, WebhookSecretEnv: "TEST_LIFECYCLE_GL_SECRET"}, true)
	if err != nil {
		t.Fatal(err)
	}
	reader, ok := gl.(interface {
		BranchHead(context.Context, string) (string, error)
	})
	if !ok {
		t.Fatal("missing branch reader")
	}
	s.svc.WithConnectors(map[string]port.ExternalConnector{"gl": gl})
	// Keep the first delivery across all transitions, including server restart.
	var first []byte
	issueNumber := 0
	checkDelivery := func(body []byte, delivery, key string, want int) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "https://localhost/webhooks/gl", strings.NewReader(string(body)))
		req.Header.Set("X-Gitlab-Event-UUID", delivery)
		req.Header.Set("X-Nerv-Signature-256", connector.SignHMACSHA256(key, body))
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("GitLab %s: got %d want %d: %s", delivery, rec.Code, want, rec.Body)
		}
		switch want {
		case http.StatusOK:
			var sum app.SyncSummary
			if err := json.Unmarshal(rec.Body.Bytes(), &sum); err != nil || sum.Connector != "gl" || sum.IssuesOpened != 1 || len(sum.SyncedIssueID) != 1 {
				t.Fatalf("GitLab %s: %+v %v", delivery, sum, err)
			}
		case http.StatusConflict:
			if !strings.Contains(rec.Body.String(), "duplicate webhook delivery rejected") {
				t.Fatal("expected committed delivery", rec.Body)
			}
		}
	}
	common := func(state string) {
		t.Helper()
		if head, err := reader.BranchHead(t.Context(), "main"); err != nil || head != sha {
			t.Fatal(state, head, err)
		}
		issueNumber++
		body := []byte(fmt.Sprintf(`{"object_kind":"issue","object_attributes":{"iid":%d,"title":"fixture %s","state":"opened"}}`, issueNumber, state))
		checkDelivery(body, state, "invalid", http.StatusUnauthorized)
		checkDelivery(body, state, secret, http.StatusOK)
		checkDelivery(body, state, secret, http.StatusConflict)
		if first == nil {
			first = body
		}
		checkDelivery(first, "retry-"+state, secret, http.StatusConflict)
		t.Log("PASS GitLab signed issue and replay", state)
		if os.Getenv("GITHUB_PLUGIN_ISOLATED") == "1" {
			gh, err := connector.NewExternalConnector(config.IntegrationProfile{Name: "gh", Provider: "github", Zone: zone.Secure, Repo: "owner/repo"}, false)
			if gh != nil || err == nil || !strings.Contains(err.Error(), "provider not installed") {
				t.Fatal("unexpected native provider", gh, err)
			}
			t.Log("PASS native provider absent, GitLab operational", state)
		}
		for _, ws := range []string{"one", "two"} {
			call(ws, read+"?zone=open", "", 403)
			call(ws, prefix+"command", `{"operation":"pr.merge"}`, 403)
			req := httptest.NewRequest("GET", "https://localhost"+read+"?zone=secure&workspace_id="+ws, nil)
			rec := httptest.NewRecorder()
			s.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized {
				t.Fatal(state, ws, "unauthenticated read", rec.Code)
			}
			call(ws, "/api/cases", "", 200)
			call(ws, "/api/menus", "", 200)
			var catalog CapabilityCatalog
			if err := json.Unmarshal(call(ws, capabilitiesPath, "", 200).Body.Bytes(), &catalog); err != nil || catalog.Revision == "" {
				t.Fatal(state, ws, "catalog", err)
			}
		}
		t.Log("PASS auth, open and command denied", state)
		t.Log("PASS common", state)
	}
	absent := func() {
		t.Helper()
		for _, ws := range []string{"one", "two"} {
			call(ws, read, "", 403)
			call(ws, frame+"unavailable", "", 403)
		}
		if _, ok := s.packages[id]; ok {
			t.Fatal("residual package")
		}
		if strings.Contains(call("one", managementPath, "", 200).Body.String(), id) {
			t.Fatal("residual management entry")
		}
	}
	absent()
	common("absent")
	if os.Getenv("GITHUB_PLUGIN_PHASE") == "absent" {
		if os.Getenv("GITHUB_PLUGIN_ISOLATED") == "1" {
			checkGitHubSettings(t, false)
		}
		return
	}
	connectors := map[string]port.ExternalConnector{
		"gl":    gl,
		"gh":    sourceFixture{name: "gh", target: "owner/repo"},
		"other": sourceFixture{name: "other", target: "another/project"},
	}
	s.svc.WithRepos(map[string]string{"repo": "fixture", "second": "fixture2"}).WithConnectors(connectors)
	projects := map[string]delivery.Project{
		"a": {WorkspaceID: "one", RepoID: "repo", CIConnector: "gh", Zone: zone.Secure},
		"b": {WorkspaceID: "two", RepoID: "second", CIConnector: "other", Zone: zone.Secure},
	}
	s.svc.WithProjects(projects)
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	publish := func(v string) {
		get := func(f string) []byte {
			b, err := os.ReadFile(filepath.Join(root, v, "dist", f))
			if err != nil {
				t.Fatal(err)
			}
			return b
		}
		raw, b := get("manifest.json"), get("artifact.bin")
		pin := pluginmanifest.Pin{ID: id, Source: "local", KeyID: "development", PublicKey: pub}
		if err := s.LoadExternal(t.Context(), pin, v, raw, ed25519.Sign(key, raw), b); err != pluginmanifest.ErrSource {
			t.Fatal("missing source pin", err)
		}
		pin.Projection = pluginmanifest.SourceConfigurationRead + ":github"
		if err := s.LoadExternal(t.Context(), pin, v, raw, make([]byte, 64), b); err == nil {
			t.Fatal("accepted invalid signature")
		}
		if err := s.LoadExternal(t.Context(), pin, v, raw, ed25519.Sign(key, raw), b); err != nil {
			t.Fatal(err)
		}
	}
	var lastRevision string
	checkShell := func(lang, width string) {
		t.Helper()
		if os.Getenv("GITHUB_PLUGIN_SHELL") != "1" {
			return
		}
		server := httptest.NewServer(s)
		defer server.Close()
		out, err := exec.CommandContext(t.Context(), "node", "../../../clients/web/ui/test/github-plugin.cjs", server.URL, lang, width).CombinedOutput()
		if err != nil || !strings.Contains(string(out), "PASS host 403 "+lang+" "+width+" ") {
			t.Fatal(err, string(out))
		}
		t.Log(string(out))
		call("one", read, "", 403)
		manage(id, "one", "enable")
	}
	checkView := func(ws, v, want, forbidden string) {
		t.Helper()
		var data struct {
			Version, Provider, Service string
			Repositories               []struct {
				Name string `json:"full_name"`
			}
			Binding  string `json:"binding_state"`
			Contract string `json:"contract_version"`
		}
		body := call(ws, read, "", 200).Body.Bytes()
		if err := json.Unmarshal(body, &data); err != nil || data.Version != v || data.Provider != "github" || data.Contract != "source_control_v1" || data.Service != "SourceControl@1" || data.Binding != "missing" || len(data.Repositories) != 1 || data.Repositories[0].Name != want || strings.Contains(string(body), forbidden) {
			t.Fatal("unexpected unbound view", v, err, data)
		}
	}
	enable := func(v string) {
		t.Helper()
		call("one", read, "", 403)
		manage(id, "one", "enable")
		var cat CapabilityCatalog
		if err := json.Unmarshal(call("one", capabilitiesPath, "", 200).Body.Bytes(), &cat); err != nil || cat.Revision == "" {
			t.Fatal("catalog", err)
		}
		if lastRevision != "" {
			call("one", frame+lastRevision, "", 409)
		}
		lastRevision = cat.Revision
		response := call("one", frame+cat.Revision, "", 200)
		if !strings.HasPrefix(response.Body.String(), "<!doctype html><!--"+id+"@"+v+"-->") ||
			!strings.Contains(response.Header().Get("Content-Security-Policy"), "sandbox allow-scripts; default-src 'none'") ||
			response.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("invalid release frame", v)
		}
		checkView("one", v, "owner/repo", "another/project")
		call("two", read, "", 403)
		call("two", frame+cat.Revision, "", 403)
		call("one", prefix+"command", `{"operation":"pr.merge"}`, 403)
		t.Log("PASS scoped read-only frame", v)
	}
	publish("1.0.0")
	manage(id, "", "allow")
	manage(id, "one", "install")
	enable("1.0.0")
	common("installed")
	checkShell("ko", "390")
	checkShell("ko", "1440")
	s.svc.WithProjects(nil)
	if body := call("one", read, "", 200).Body.String(); !strings.Contains(body, `"repositories":[]`) || strings.Contains(body, "owner/repo") {
		t.Fatal("stale repository", body)
	}
	s.svc.WithProjects(projects)
	t.Log("PASS scoped configuration removed")
	publish("1.1.0")
	manage(id, "one", "update")
	enable("1.1.0")
	common("updated")
	checkShell("en", "390")
	checkShell("en", "1440")
	manage(id, "one", "rollback")
	enable("1.0.0")
	common("rollback")
	e := s.packages[id].releases["1.0.0"].external
	saved := e.wasm
	e.wasm = nil
	call("one", read, "", 503)
	e.wasm = saved
	common("failure")
	enable("1.0.0")
	// The second workspace installs the latest version while one stays rolled back.
	manage(id, "two", "install")
	call("two", read, "", 403)
	manage(id, "two", "enable")
	checkView("one", "1.0.0", "owner/repo", "another/project")
	checkView("two", "1.1.0", "another/project", "owner/repo")
	t.Log("PASS independent workspace versions")
	changed := &recheckedSource{sourceFixture: connectors["gh"].(sourceFixture), recheck: func() string { return "changed/project" }}
	s.svc.WithConnectors(map[string]port.ExternalConnector{"gh": changed, "other": connectors["other"], "gl": gl})
	denied := call("one", read, "", 403).Body.String()
	if changed.reads < 2 || !strings.Contains(denied, "projection changed") ||
		strings.Contains(denied, "owner/repo") || strings.Contains(denied, "changed/project") {
		t.Fatal("stale configuration was not discarded", changed.reads, denied)
	}
	s.svc.WithConnectors(connectors)
	checkView("one", "1.0.0", "owner/repo", "another/project")
	t.Log("PASS changed projection denied and restored")
	// Keep both target lists identical. Only revocation can invalidate this
	// read. Use the host revocation path without reentering the service lock.
	revoked := &recheckedSource{sourceFixture: connectors["gh"].(sourceFixture)}
	scope := port.FeatureScope{Node: s.settingsNode(), Workspace: "one", Zone: zone.Secure}
	revoked.recheck = func() string {
		if err := s.SetFeatureApproval(scope, id); err != nil {
			t.Fatal(err)
		}
		return revoked.target
	}
	s.svc.WithConnectors(map[string]port.ExternalConnector{"gh": revoked, "other": connectors["other"], "gl": gl})
	denied = call("one", read, "", 403).Body.String()
	s.svc.WithConnectors(connectors)
	if revoked.reads != 2 || !strings.Contains(denied, "plugin changed") || strings.Contains(denied, "owner/repo") || strings.Contains(denied, "repositories") {
		t.Fatal("revoked response", revoked.reads, denied)
	}
	call("one", read, "", 403)
	call("one", frame+lastRevision, "", 403)
	checkView("two", "1.1.0", "another/project", "owner/repo")
	manage(id, "one", "enable")
	checkView("one", "1.0.0", "owner/repo", "another/project")
	t.Log("PASS in-flight approval revoked and restored")
	manage(id, "one", "disable")
	call("one", read, "", 403)
	call("one", frame+lastRevision, "", 403)
	common("disabled")
	checkView("two", "1.1.0", "another/project", "owner/repo")
	manage(id, "one", "remove")
	call("one", read, "", 403)
	checkView("two", "1.1.0", "another/project", "owner/repo")
	t.Log("PASS second workspace survives disable and removal")
	manage(id, "two", "disable")
	call("two", read, "", 403)
	manage(id, "two", "remove")
	call("two", read, "", 403)
	s.UnloadExternal(id, "1.1.0")
	s.UnloadExternal(id, "1.0.0")
	absent()
	common("removed")
	s.Close()
	s = start()
	s.svc.WithConnectors(map[string]port.ExternalConnector{"gl": gl})
	absent()
	common("restarted")
}
