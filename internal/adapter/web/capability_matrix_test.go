package web

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/features"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	c "github.com/sayaya1090/nerv/internal/core/capability"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// Exercise the same change through the real preview and apply routes. No
// checkout, live connector, external credentials or deployment is involved.
func TestCapabilityMatrix1264(t *testing.T) {
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	reg, err := features.Builtins()
	if err != nil {
		t.Fatal(err)
	}
	const host = "source_host.pull_request"
	register := func(id, ability string) {
		d := reg.Catalog(c.Workspace, nil)[0]
		d.ID = id
		d.StepID = id
		d.Order = 80
		d.Provides = []c.Ref{{Capability: ability, Version: "1.0.0"}}
		if id == "example.pr" {
			d.Requires = []c.Ref{{Capability: "repository.git", Version: "^1.0.0"}, {Capability: host, Version: "^1.0.0"}}
			d.Optional = []c.Ref{{Capability: "ci.checks", Version: "^1.0.0"}}
		}
		if err := reg.Register(d); err != nil {
			t.Fatal(err)
		}
	}
	register("example.pr", "pull_request.manage")
	svc := app.NewService(st, nil)
	svc.WithCapabilities(reg)
	svc.WithWorkspaces(map[string]workspace.Workspace{"team": {ID: "team", Repositories: []string{"existing"}, Connectors: []string{"ci"}}})
	srv, err := NewServer(svc, st, Config{Capabilities: reg, SessionToken: "isolated"})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	call := func(method, body string) CapabilityChange {
		t.Helper()
		path := capabilitiesPath
		if method == "POST" {
			path = capabilityPreviewPath
		}
		r := httptest.NewRequest(method, "http://localhost"+path+"?zone=secure&workspace_id=team", strings.NewReader(body))
		r.Header.Set("Origin", "http://localhost")
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Nerv-Token", "isolated")
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, r)
		var got CapabilityChange
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil {
			t.Fatalf("%s %d %s", method, w.Code, w.Body.String())
		}
		return got
	}
	check := func(name, patch, code, ability string, valid bool) {
		t.Helper()
		rev := call("GET", "").Revision
		body := fmt.Sprintf(`{"contract_version":1,"expected_revision":%q,"changes":{%s}}`, rev, patch)
		for _, method := range []string{"POST", "PUT"} {
			got := call(method, body)
			found := code == "" && len(got.Diagnostics) == 0
			for _, d := range got.Diagnostics {
				if d.Code == code && d.Capability == ability && (d.Severity == "warning") == valid {
					found = true
				}
			}
			if got.Valid != valid || got.Applied != (method == "PUT" && valid) || !found {
				t.Fatalf("%s %s valid=%v applied=%v diagnostics=%+v", name, method, got.Valid, got.Applied, got.Diagnostics)
			}
			after := call("GET", "").Revision
			if (after != rev) != got.Applied || after != got.Revision {
				t.Fatalf("%s %s unexpected revision", name, method)
			}
		}
		t.Logf("%s preview/apply valid=%v diagnostic=%s", name, valid, code)
	}
	const stage = `"stages":{"enabled":true}`
	const pr = `"example.pr":{"enabled":true}`
	const ci = `"stages":{"enabled":true,"options":{"ci_gate":"enabled"}}`
	project := delivery.Project{ProjectID: "stage", Name: "Test", Zone: zone.Secure, WorkspaceID: "team", RepoID: "existing", DefaultBranch: "main", DefaultEnvironment: delivery.EnvStaging}
	check("no repo", stage, "missing_capability", "repository.git", false)
	if _, err := svc.UpsertProject(t.Context(), project); err == nil {
		t.Fatal("missing repository accepted")
	}
	svc.WithRepos(map[string]string{"existing": t.TempDir()})
	check("reuse", stage, "", "", true)
	if _, err := svc.UpsertProject(t.Context(), project); err != nil {
		t.Fatal(err)
	}
	check("no host", pr, "missing_capability", host, false)
	register("example.github", host)
	check("github without optional CI", pr+`,"example.github":{"enabled":true}`, "missing_capability", "ci.checks", true)
	register("example.gitlab", host)
	check("ambiguous", `"example.gitlab":{"enabled":true}`, "provider_required", host, false)
	check("replace", `"example.github":{"enabled":false},"example.gitlab":{"enabled":true},"example.pr":{"enabled":true,"providers":{"source_host.pull_request":"example.gitlab"}}`, "missing_capability", "ci.checks", true)
	var selected string
	for _, feature := range call("GET", "").Features {
		if feature.ID == "example.pr" {
			selected = feature.CurrentProviders[host]
		}
	}
	if selected != "example.gitlab" {
		t.Fatalf("saved provider = %q", selected)
	}
	reg.Unregister("example.gitlab")
	check("removed provider", pr, "invalid_provider", host, false)
	register("example.gitlab", host)
	check("mandatory CI absent", ci, "missing_capability", "ci.checks", false)
	svc.WithConnectors(map[string]port.ExternalConnector{"ci": &stubWebCIConnector{name: "ci", repo: "org/existing", z: zone.Secure}})
	check("mandatory CI present", ci, "", "", true)
	check("no cascade", `"repo":{"enabled":false}`, "invalid_provider", "repository.git", false)
	svc.WithWorkspaces(map[string]workspace.Workspace{"team": {ID: "team", Repositories: []string{"existing"}}})
	check("CI access removed", ci, "missing_capability", "ci.checks", false)
	rel := delivery.Release{ReleaseID: "REL-QA-1264", ProjectID: "stage", TargetIDs: []string{"stage"}, WorkspaceID: "team", TargetRepoID: "existing", Version: "v1.0.0", ReleaseDate: "2026-12-30", Title: "QA", Zone: zone.Secure, State: delivery.ReleaseReadyForDeploy, Deployment: delivery.DeploymentPlan{Environment: delivery.EnvStaging, Strategy: delivery.StrategyRolling, RollbackRef: "HEAD~1"}}
	raw, err := json.Marshal(rel)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = st.AppendGlobal(t.Context(), zone.Secure, ledger.Event{Type: ledger.ReleasePlanned, Zone: zone.Secure, Actor: ledger.Actor{Kind: "manager", ID: "local"}, Data: raw}); err != nil {
		t.Fatal(err)
	}
	after, err := svc.DeployReleaseStage(t.Context(), rel.ReleaseID, "", "stage")
	t.Logf("deploy after revoke: state=%s stages=%v err=%v", after.State, after.StageStates, err)
	if err == nil {
		t.Fatal("promotion after CI revocation")
	}
}
