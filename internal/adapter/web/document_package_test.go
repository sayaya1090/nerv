package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/documentapproval"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/capability"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestDocumentPackage(t *testing.T) {
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// The package must also work with no software-stage feature installed.
	reg := new(capability.Registry)
	effects := new(documentEffects)
	svc := app.NewService(st, nil)
	svc.WithRepositoryPorts(port.RepositoryPorts{Read: effects, History: effects, Checkout: effects})
	svc.WithConnectors(map[string]port.ExternalConnector{"other": documentDeployProbe{effects: effects}})
	svc.WithCapabilities(reg)
	svc.WithWorkspaces(map[string]workspace.Workspace{"team": {ID: "team"}, "other": {ID: "other"}})
	pkg := documentapproval.Package(svc.ListGenericStages)
	s, err := NewServer(svc, st, Config{Capabilities: reg, SessionToken: "mgr", Packages: []port.BuiltinPackage{pkg}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	scope := port.FeatureScope{Node: "local", Zone: zone.Secure, Workspace: "team"}
	const query = "?zone=secure&workspace_id=team"
	const catalog = capabilitiesPath + query
	const stages = genericStagesPath + query
	const prefix = packagePrefix + documentapproval.ID + "/"
	call := func(method, path, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "http://localhost"+path, strings.NewReader(body))
		r.Header.Set("Origin", "http://localhost")
		r.Header.Set("X-Nerv-Token", "mgr")
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: got %d, want %d: %s", method, path, w.Code, want, w.Body.String())
		}
		return w
	}
	approve := func() error { return s.SetFeatureApproval(scope, documentapproval.ID, pkg.Feature.Permissions...) }
	const create = `{"contract_version":1,"stage_kind":"generic","id":"policy","action":"create","document_ref":"policy@v1"}`
	denied := func() {
		t.Helper()
		call("GET", prefix+"bundle.js"+query, "", 403)
		call("GET", prefix+"read"+query, "", 403)
		call("GET", stages+"&id=policy", "", 403)
		call("POST", stages, create, 403)
	}
	denied()
	if err := approve(); err != nil {
		t.Fatal(err)
	}
	denied()
	var cat CapabilityCatalog
	if err := json.Unmarshal(call("GET", catalog, "", 200).Body.Bytes(), &cat); err != nil {
		t.Fatal(err)
	}
	call("PUT", catalog, fmt.Sprintf(`{"contract_version":1,"expected_revision":%q,"changes":{"document-approval":{"enabled":true}}}`, cat.Revision), 200)
	call("GET", prefix+"bundle.js"+query, "", 200)
	if err := json.Unmarshal(call("GET", catalog, "", 200).Body.Bytes(), &cat); err != nil {
		t.Fatal(err)
	}
	versioned := query + "&v=" + cat.Revision
	cookies := call("GET", prefix+"module-session"+versioned, "", 200).Result().Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly || cookies[0].Path != prefix+"bundle.js" || cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatal("invalid module cookie")
	}
	moduleGET := func(path string, want int) {
		t.Helper()
		r := httptest.NewRequest("GET", "http://localhost"+path, nil)
		r.AddCookie(cookies[0])
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, r)
		if rec.Code != want {
			t.Fatalf("%s: %d, want %d", path, rec.Code, want)
		}
	}
	moduleGET(prefix+"bundle.js"+versioned, 200)
	moduleGET(prefix+"bundle.js"+query, 401)
	moduleGET(prefix+"read"+versioned, 401)
	moduleGET(stages, 401)
	call("GET", genericStagesPath+"?zone=secure&workspace_id=other", "", 403)
	call("POST", stages, create, 200)
	if !strings.Contains(call("GET", stages+"&id=policy", "", 200).Body.String(), "policy@v1") {
		t.Fatal("missing document")
	}
	const cmd = `{"contract_version":1,"stage_kind":"generic","id":"policy","action":`
	call("POST", stages, cmd+`"review","expected_revision":1}`, 400)
	call("POST", stages, cmd+`"review","expected_revision":1,"evidence":"proof-42"}`, 200)
	call("POST", stages, cmd+`"approve","expected_revision":2}`, 200)
	call("POST", stages, cmd+`"promote","expected_revision":3}`, 200)
	if !s.UnregisterPackage(documentapproval.ID) {
		t.Fatal("unregister")
	}
	denied()
	moduleGET(prefix+"bundle.js"+versioned, 403)
	invalid := pkg
	invalid.BundleVersion = "2.0.0"
	if s.RegisterPackages(invalid) == nil {
		t.Fatal("accepted mismatched module")
	}
	denied()
	if strings.Contains(call("GET", catalog, "", 200).Body.String(), documentapproval.ID) {
		t.Fatal("partial publication")
	}
	if err := s.RegisterPackages(pkg); err != nil {
		t.Fatal(err)
	}
	denied()
	if err := s.SetFeatureApproval(scope, documentapproval.ID, "workspace.read"); err != nil {
		t.Fatal(err)
	}
	denied()
	if err := approve(); err != nil {
		t.Fatal(err)
	}
	data := call("GET", prefix+"read"+query, "", 200).Body.String()
	if !strings.Contains(data, "proof-42") || !strings.Contains(data, "promoted") {
		t.Fatal(data)
	}
	// Reopening the ledger without installing the module cannot restore legacy access.
	legacy, err := NewServer(svc, st, Config{Capabilities: reg, SessionToken: "mgr"})
	if err != nil {
		t.Fatal(err)
	}
	managed := s
	s = legacy
	denied()
	legacy.Close()
	s = managed
	t.Run("Browser", func(t *testing.T) {
		if os.Getenv("NERV_DOCUMENT_BROWSER") != "1" {
			t.Skip("enable with NERV_DOCUMENT_BROWSER=1 and Playwright")
		}
		// Only the isolated test server exposes lifecycle controls.
		mux := http.NewServeMux()
		mux.HandleFunc("/fixture/", func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/fixture/remove":
				if !s.UnregisterPackage(documentapproval.ID) {
					t.Error("remove")
				}
			case "/fixture/fail":
				if s.RegisterPackages(invalid) == nil {
					t.Error("invalid registration")
				}
			case "/fixture/register":
				if err := s.RegisterPackages(pkg); err != nil {
					t.Error(err)
				}
			case "/fixture/approve":
				if err := approve(); err != nil {
					t.Error(err)
				}
			default:
				http.NotFound(w, r)
			}
		})
		mux.Handle("/", s)
		server := httptest.NewServer(mux)
		defer server.Close()
		cmd := exec.CommandContext(t.Context(), "node", "../../../clients/web/ui/test/document-package.cjs", server.URL)
		out, err := cmd.CombinedOutput()
		t.Log(string(out))
		if err != nil {
			t.Fatal(err)
		}
	})
	if effects.git.Load() != 0 || effects.deployments.Load() != 0 {
		t.Fatal("unexpected Git/deploy call")
	}
}
