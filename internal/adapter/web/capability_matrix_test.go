package web

import (
	"encoding/json"
	"errors"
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
		// Mock providers must not inherit repository policy or ResourceOnly.
		d := reg.Catalog(c.Workspace, nil)[0].Wire()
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
	call := func(t *testing.T, method, body string) CapabilityChange {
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
	check := func(t *testing.T, name, patch, code, ability string, valid bool) {
		t.Helper()
		rev := call(t, "GET", "").Revision
		body := fmt.Sprintf(`{"contract_version":1,"expected_revision":%q,"changes":{%s}}`, rev, patch)
		for _, method := range []string{"POST", "PUT"} {
			got := call(t, method, body)
			found := code == "" && len(got.Diagnostics) == 0
			for _, d := range got.Diagnostics {
				if d.Code == code && d.Capability == ability && (d.Severity == "warning") == valid {
					found = true
				}
			}
			if got.Valid != valid || got.Applied != (method == "PUT" && valid) || !found {
				t.Fatalf("%s %s valid=%v applied=%v diagnostics=%+v", name, method, got.Valid, got.Applied, got.Diagnostics)
			}
			after := call(t, "GET", "").Revision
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
	check(t, "no repo", stage, "missing_capability", "repository.git", false)
	if _, err := svc.UpsertProject(t.Context(), project); !errors.Is(err, app.ErrCapabilityDenied) {
		t.Fatalf("expected repository access denial, got %v", err)
	}
	repos := map[string]string{"existing": t.TempDir()}
	svc.WithRepos(repos)
	check(t, "reuse", stage, "", "", true)
	if _, err := svc.UpsertProject(t.Context(), project); err != nil {
		t.Fatal(err)
	}
	check(t, "no host", pr, "missing_capability", host, false)
	register("example.github", host)
	check(t, "github without optional CI", pr+`,"example.github":{"enabled":true}`, "missing_capability", "ci.checks", true)
	register("example.gitlab", host)
	check(t, "ambiguous", `"example.gitlab":{"enabled":true}`, "provider_required", host, false)
	check(t, "replace", `"example.github":{"enabled":false},"example.gitlab":{"enabled":true},"example.pr":{"enabled":true,"providers":{"source_host.pull_request":"example.gitlab"}}`, "missing_capability", "ci.checks", true)
	var selected string
	for _, feature := range call(t, "GET", "").Features {
		if feature.ID == "example.pr" {
			selected = feature.CurrentProviders[host]
		}
	}
	if selected != "example.gitlab" {
		t.Fatalf("saved provider = %q", selected)
	}
	reg.Unregister("example.gitlab")
	check(t, "removed provider", pr, "invalid_provider", host, false)
	register("example.gitlab", host)
	check(t, "mandatory CI absent", ci, "missing_capability", "ci.checks", false)
	svc.WithConnectors(map[string]port.ExternalConnector{"ci": &stubWebCIConnector{name: "ci", repo: "org/existing", z: zone.Secure}})
	check(t, "mandatory CI present", ci, "", "", true)
	check(t, "no cascade", `"repo":{"enabled":false}`, "invalid_provider", "repository.git", false)
	// Seed an otherwise ready staging release in the temporary ledger. Change
	// only the available resources after saving the CI requirement.
	for _, tc := range []struct {
		name              string
		repos, connectors []string
		allow             bool
	}{
		{"allowed", []string{"existing"}, []string{"ci"}, true},
		{"repo-missing", []string{"existing"}, []string{"ci"}, false},
		{"repo-revoked", nil, []string{"ci"}, false},
		{"ci-revoked", []string{"existing"}, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rel := delivery.Release{
				ReleaseID: "REL-QA-1264-" + tc.name,
				ProjectID: "stage", TargetIDs: []string{"stage"},
				WorkspaceID: "team", TargetRepoID: "existing",
				Version: "v1.0.0", ReleaseDate: "2026-12-30", Title: "QA",
				Zone: zone.Secure, State: delivery.ReleaseReadyForDeploy,
				Deployment: delivery.DeploymentPlan{Environment: delivery.EnvStaging, Strategy: delivery.StrategyRolling, RollbackRef: "HEAD~1"},
			}
			raw, err := json.Marshal(rel)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = st.AppendGlobal(t.Context(), zone.Secure, ledger.Event{Type: ledger.ReleasePlanned, Zone: zone.Secure, Actor: ledger.Actor{Kind: "manager", ID: "local"}, Data: raw}); err != nil {
				t.Fatal(err)
			}

			svc.WithWorkspaces(map[string]workspace.Workspace{"team": {ID: "team", Repositories: tc.repos, Connectors: tc.connectors}})
			if tc.name == "repo-missing" {
				// Workspace membership alone must not keep a removed target usable.
				svc.WithRepos(nil)
				t.Cleanup(func() { svc.WithRepos(repos) })
			}
			if tc.name == "ci-revoked" {
				check(t, "CI access removed", ci, "missing_capability", "ci.checks", false)
			}
			stored, e := st.ReadFeatures(t.Context(), port.FeatureScope{Node: "local", Zone: zone.Secure, Workspace: "team"})
			if e != nil || stored.Features["stages"].Selection.Options["ci_gate"] != "enabled" {
				t.Fatal("mandatory CI not persisted", e)
			}
			_, deployErr := svc.DeployReleaseStage(t.Context(), rel.ReleaseID, "", "stage")
			releases, e := svc.ListReleases(t.Context(), zone.Secure)
			if e != nil {
				t.Fatal(e)
			}
			after := releases[rel.ReleaseID]
			t.Logf("ci_gate=enabled state=%s stages=%v err=%v", after.State, after.StageStates, deployErr)
			if tc.allow {
				if deployErr != nil || after.StageStates["stage"] != delivery.ReleaseReleased {
					t.Fatal("authorized promotion failed")
				}
			} else if !errors.Is(deployErr, app.ErrCapabilityDenied) || after.State != delivery.ReleaseReadyForDeploy || after.StageStates["stage"] == delivery.ReleaseReleased {
				t.Fatal("revoked access must block promotion and preserve the ready release")
			}
		})
	}
}

func TestCapabilityDocumentApproval1264(t *testing.T) {
	dir := t.TempDir()
	start := func() *Server {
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
		svc.WithWorkspaces(map[string]workspace.Workspace{"team": {ID: "team"}})
		srv, err := NewServer(svc, st, Config{Capabilities: reg, SessionToken: "isolated"})
		if err != nil {
			t.Fatal(err)
		}
		return srv
	}
	srv := start()
	defer func() { srv.Close() }()
	for _, step := range []struct {
		action, state string
		revision      int
	}{
		{"create", "review", 1},
		{"review", "awaiting_approval", 2},
		{"", "awaiting_approval", 2},
		{"approve", "approved", 3},
		{"promote", "promoted", 4},
		{"", "promoted", 4},
	} {
		method, path, body := "POST", "http://localhost/api/generic-stages?zone=secure&workspace_id=team", ""
		if step.action == "" {
			srv.Close()
			srv = start()
			method, path = "GET", path+"&id=doc-1"
		} else {
			cmd := map[string]any{"contract_version": 1, "stage_kind": "generic", "id": "doc-1", "action": step.action}
			if step.action == "create" {
				cmd["document_ref"] = "policy@v1"
			} else {
				cmd["expected_revision"] = step.revision - 1
			}
			if step.action == "review" {
				cmd["evidence"] = "review-42"
			}
			raw, err := json.Marshal(cmd)
			if err != nil {
				t.Fatal(err)
			}
			body = string(raw)
		}
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Origin", "http://localhost")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Nerv-Token", "isolated")
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		var got struct {
			ID, State string
			Document  string `json:"document_ref"`
			Revision  int
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.ID != "doc-1" || got.Document != "policy@v1" || got.Revision != step.revision || got.State != step.state {
			t.Fatalf("%s %s expected state=%s revision=%d, got HTTP %d %s", method, step.action, step.state, step.revision, w.Code, w.Body.String())
		}
	}
}
