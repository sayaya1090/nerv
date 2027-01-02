package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/adapter/features"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestOnboardingV1(t *testing.T)        { testOnboardingV1(t, false) }
func TestOnboardingV1Managed(t *testing.T) { testOnboardingV1(t, true) }

func testOnboardingV1(t *testing.T, managed bool) {
	for _, initial := range []bool{true, false} {
		path := "/api/workspaces/provision"
		if initial {
			path = "/api/setup/apply"
		}
		t.Run(path, func(t *testing.T) {
			state := t.TempDir()
			cfgPath := filepath.Join(t.TempDir(), "nerv.toml")
			repo := t.TempDir()
			st, err := jsonl.New(state)
			if err != nil {
				t.Fatal(err)
			}
			svc := app.NewService(st, nil).WithDeploymentTier("hybrid-zones")
			if !initial {
				err = config.SaveAtomic(cfgPath, &config.Config{DeploymentTier: "hybrid-zones", Repos: map[string]string{"old": repo}, RepoModuleBoundaries: map[string][]string{"old": {"src"}}, Upgrade: config.UpgradeProfile{AutoSync: true}})
				if err != nil {
					t.Fatal(err)
				}
			}
			before, _ := os.ReadFile(cfgPath)
			reg, err := features.Builtins()
			if err != nil {
				t.Fatal(err)
			}
			svc.WithCapabilities(reg)
			var packages []port.BuiltinPackage
			if managed {
				for _, factory := range features.ModuleFactories() {
					packages = append(packages, factory(svc))
				}
			}
			server, err := NewServer(svc, st, Config{Packages: packages, Capabilities: reg, SessionToken: "mgr-tok", OpenToken: "other", UserFile: filepath.Join(state, "users.json"), ConfigPath: cfgPath, StateDir: state, EnableBootstrap: initial, AllowLoopbackConnectors: true})
			if err != nil {
				t.Fatal(err)
			}
			defer server.Close()
			var revoke atomic.Bool
			var calls atomic.Int32
			var status atomic.Int32
			gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if revoke.Swap(false) {
					reg.Unregister("stages")
				}
				if r.Method != "GET" {
					t.Errorf("unexpected %s", r.Method)
				}
				if status.Load() > 0 {
					w.WriteHeader(int(status.Load()))
					w.Write([]byte(`{"message":"Resource not accessible secret-value"}`))
					return
				}
				data := map[string]string{
					"":                                 `{"full_name":"acme/catalog","private":true,"allow_merge_commit":true,"permissions":{"push":true}}`,
					"/pulls":                           `[]`,
					"/branches/main":                   `{"name":"main","protected":true,"protection":{"required_status_checks":{"contexts":["gate"]}}}`,
					"/actions/workflows":               `{"total_count":2,"workflows":[{"path":".github/workflows/back.yml","state":"active"},{"path":".github/workflows/ci.yml","state":"active"}]}`,
					"/actions/variables":               `{"total_count":1,"variables":[{"name":"NERV_BACK_MERGE_POLICY","value":"{\"repo\":\"acme/catalog\",\"base\":\"main\",\"workflow\":\"back.yml\",\"ci_workflow\":\"ci.yml\",\"required_check\":\"gate\",\"merge_method\":\"merge\",\"branch_prefix\":\"rc/\"}"}]}`,
					"/environments/back-merge/secrets": `{"total_count":1,"secrets":[{"name":"BACK_MERGE_TOKEN"}]}`,
				}
				w.Write([]byte(data[strings.TrimPrefix(r.URL.Path, "/repos/acme/catalog")]))
			}))
			defer gh.Close()
			stage := map[string]any{
				"project_id": "build", "target_repo_id": "catalog", "pr_usage": "allowed",
				"back_merge_mode": "actions", "back_merge_method": "merge",
				"back_merge_workflow": "back.yml", "back_merge_ci": "ci.yml", "back_merge_check": "gate", "ci_connector": "gh",
				"release_policy": map[string]any{"release_branch_prefix": "rc/", "post_merge_verifier": "ci:verify"},
				"milestones":     []any{map[string]any{"milestone_id": "verify", "mode": "ci_auto", "workflow": "ci.yml"}},
			}
			plan := map[string]any{
				"onboarding_version": 1, "dry_run": true,
				"workspace": map[string]string{"workspace_id": "team", "name": "Team"},
				"repos":     []any{map[string]string{"id": "catalog", "path": repo}},
				"integrations": []any{map[string]any{
					"name": "gh", "provider": "github", "repo": "acme/catalog", "zone": "secure",
					"api_base_url": gh.URL, "sync_mode": "envelope_only", "allow_outbound_push": true,
				}},
			}
			authorized := false
			post := func(code int, parts ...string) {
				t.Helper()
				b, _ := json.Marshal(plan)
				req := httptest.NewRequest("POST", "http://127.0.0.1"+path, bytes.NewReader(b))
				req.Header.Set("Origin", "http://127.0.0.1")
				req.Header.Set("Content-Type", "application/json")
				if initial {
					req.Header.Set(setupTokenHeader, server.InitialSetupToken())
				} else {
					req.Header.Set("X-Nerv-Token", "mgr-tok")
				}
				if !authorized {
					req.Header.Del(setupTokenHeader)
					req.Header.Set("X-Nerv-Token", "other")
				}
				w := httptest.NewRecorder()
				server.ServeHTTP(w, req)
				body := w.Body.String()
				if w.Code != code || strings.Contains(body, "secret-value") {
					t.Fatalf("status %d: %s", w.Code, body)
				}
				for _, part := range parts {
					if !strings.Contains(body, part) {
						t.Fatalf("missing %s in %s", part, body)
					}
				}
			}
			post(403, "error")
			authorized = true
			post(200, `"stage_results":[]`, `"readiness":"not_applicable"`, `"onboarding_version":1`)
			plan["stages"] = []any{stage}
			delete(plan, "dry_run")
			post(400, "error")
			plan["dry_run"] = true
			plan["onboarding_version"] = 2
			post(400, "error")
			plan["onboarding_version"] = 1
			stage["stage_kind"] = "generic"
			post(400, "error")
			delete(stage, "stage_kind")
			for _, key := range []string{"verification_runners", "command"} {
				stage[key] = []string{"go-test"}
				post(400, "error")
				delete(stage, key)
			}
			stage["pr_usage"] = "forbidden"
			post(200, `"valid":false`, "policy_conflict", "stages[0].back_merge_mode")
			delete(stage, "pr_usage")
			post(200, "missing_field", "stages[0].pr_usage")
			stage["pr_usage"] = "allowed"
			delete(stage, "target_repo_id")
			post(200, `"valid":false`, "missing_field", "stages[0].target_repo_id")
			plan["dry_run"] = false
			post(400, "error")
			plan["dry_run"] = true
			stage["target_repo_id"] = "elsewhere"
			post(200, "scope_mismatch")
			stage["target_repo_id"] = "catalog"
			stage["upstream_targets"] = []string{"build"}
			post(200, "scope_mismatch")
			delete(stage, "upstream_targets")
			policy := stage["release_policy"].(map[string]any)
			policy["repo"] = "other/catalog"
			post(200, "scope_mismatch", "stages[0].release_policy.repo")
			policy["repo"] = "acme/catalog"
			policy["tag"] = map[string]string{"stage_id": "prod", "milestone_id": "tag", "workflow": "publish.yml", "version_input": "version", "sha_input": "sha"}
			post(200, "scope_mismatch", "stages[0].release_policy.tag.stage_id")
			delete(policy, "tag")
			policy["observation_source"] = "nerv-process"
			post(200, "policy_conflict", "stages[0].release_policy")
			delete(policy, "observation_source")
			policy["publication"] = map[string]string{"method": "unsupported"}
			post(200, "policy_conflict", "stages[0].release_policy")
			delete(policy, "publication")
			policy["post_merge_verifier"] = "ci:absent"
			post(200, `"valid":false`, "policy_conflict")
			plan["dry_run"] = false
			post(400, "error")
			plan["dry_run"] = true
			policy["post_merge_verifier"] = "ci:verify"
			plan["join_peer"] = map[string]string{}
			post(200, `"valid":false`, "policy_conflict")
			delete(plan, "join_peer")
			if calls.Load() != 0 {
				t.Fatal("network on invalid configuration")
			}
			other := map[string]any{}
			for k, v := range stage {
				other[k] = v
			}
			other["project_id"] = "second"
			other["back_merge_mode"] = "case"
			for _, k := range []string{"back_merge_workflow", "back_merge_ci", "back_merge_check"} {
				delete(other, k)
			}
			plan["stages"] = []any{stage, other}
			post(200, `"valid":true`, `"readiness":"ready"`, `"approved_runner_ids":[]`, `"code":"ok"`)
			if calls.Load() != 6 {
				t.Fatalf("GET count %d", calls.Load())
			}
			t.Log("actions + case share 6 GETs")
			other["back_merge_verification"] = "nerv_ci"
			post(200, "missing_field", "stages[1].back_merge_ci")
			other["back_merge_ci"] = "ci.yml"
			post(200, "missing_field", "stages[1].back_merge_check")
			other["back_merge_check"] = "gate"
			post(200, "branch_protected", "stages[1].back_merge_verification")
			for _, key := range []string{"back_merge_verification", "back_merge_ci", "back_merge_check"} {
				delete(other, key)
			}
			policy["release_branch_prefix"] = "other/"
			post(200, `"valid":true`, "back_merge_policy_mismatch", `"readiness":"blocked"`)
			policy["release_branch_prefix"] = "rc/"
			ip := plan["integrations"].([]any)[0].(map[string]any)
			ip["provider"] = "gitlab"
			post(200, `"valid":true`, "unsupported_provider", `"readiness":"unknown"`)
			ip["provider"] = "github"
			for httpCode, want := range map[int32]string{403: "connector_permission", 429: "rate_limited", 503: "provider_unavailable"} {
				status.Store(httpCode)
				post(200, `"valid":true`, `"readiness":"unknown"`, want)
				t.Logf("HTTP %d => unknown/%s", httpCode, want)
			}
			status.Store(0)
			plan["stages"] = []any{stage, map[string]any{"project_id": "prod", "target_repo_id": "catalog", "default_environment": "production", "pr_usage": "forbidden", "back_merge_mode": "disabled", "upstream_targets": []string{"build"}}}
			policy["tag"] = map[string]string{"stage_id": "build", "milestone_id": "tag", "workflow": "publish.yml", "version_input": "version", "sha_input": "sha"}
			stage["milestones"] = append(stage["milestones"].([]any), map[string]any{
				"milestone_id": "tag", "mode": "ci_auto", "workflow": "publish.yml", "trigger": "dispatch",
				"workflow_inputs": map[string]string{"version": "{version}", "sha": "{candidate_sha}"},
			})
			stage["back_merge_check"] = "missing"
			post(200, `"valid":true`, `"readiness":"blocked"`, "required_check_missing", "stages[0].back_merge_check", "skipped")
			if got, _ := os.ReadFile(cfgPath); !bytes.Equal(before, got) {
				t.Fatal("dry-run or invalid apply wrote config")
			}
			plan["dry_run"] = false
			stageDescriptor := reg.Catalog("workspace", nil)[3]
			revoke.Store(true)
			post(409, "stage dependencies changed")
			if got, _ := os.ReadFile(cfgPath); !bytes.Equal(before, got) {
				t.Fatal("registration change persisted partial configuration")
			}
			if err := reg.Register(stageDescriptor); err != nil {
				t.Fatal(err)
			}
			post(200, `"provisioned":true`, `"onboarding_version":1`, `"readiness":"blocked"`, "required_check_missing")
			cfg, err := config.Load(cfgPath)
			if err != nil {
				t.Fatal(err)
			}
			p := cfg.Projects["build"]
			live, ok := svc.GetProject("build", zone.Secure)
			if !ok || live.Policy == nil || p.Policy == nil || p.Policy.PostMergeVerifier != "ci:verify" || live.Policy.ReleaseBranchPrefix != "rc/" || p.BackMergeCheck != "missing" || p.Policy.Tag == nil || p.Policy.Tag.StageID != "build" || len(p.Milestones) != 2 || cfg.Projects["prod"].PRUsage != "forbidden" {
				t.Fatalf("reload: %+v", p)
			}
			if !initial {
				if !cfg.Upgrade.AutoSync || len(cfg.RepoModuleBoundaries["old"]) != 1 {
					t.Error("existing config lost")
				}
				post(409, "error")
				plan["workspace"] = map[string]string{"workspace_id": "other"}
				delete(plan, "integrations")
				post(409, "error")
				if _, ok := svc.GetProject("prod", zone.Secure); !ok {
					t.Fatal("project overwritten")
				}
			}
		})
	}
}

func TestStageRunnersScope(t *testing.T) {
	s := app.NewService(nil, nil)
	p := delivery.Project{ProjectID: "staging", WorkspaceID: "team", RepoID: "catalog", Zone: zone.Secure, VerificationRunners: []string{"go-test", "arbitrary"}}
	s.WithProjects(map[string]delivery.Project{"staging": p})
	if ids := s.ApprovedStageRunners(p); len(ids) != 1 || ids[0] != "go-test" {
		t.Fatal(ids)
	}
	p.WorkspaceID = "other"
	if len(s.ApprovedStageRunners(p)) != 0 {
		t.Fatal("foreign runner")
	}
}

type stageProbe struct {
	port.ExternalConnector
	allowed bool
	calls   int
}

func (p *stageProbe) Target() string         { return "owner/repo" }
func (p *stageProbe) AllowsPublicPush() bool { return p.allowed }
func (p *stageProbe) EndpointOrigin() string { return "https://example.org" }
func (p *stageProbe) NewBackMergePreflight(context.Context) func(delivery.BackMergePolicy) error {
	p.calls++
	return func(policy delivery.BackMergePolicy) error {
		if policy.Repo != p.Target() || policy.Base != "main" {
			return errors.New("private")
		}
		return nil
	}
}

func TestStageProbeCapability(t *testing.T) {
	cfg := app.RuntimeConfigBundle{Projects: map[string]delivery.Project{"p": {CIConnector: "source", DefaultBranch: "main"}}, Connectors: map[string]port.ExternalConnector{}}
	check := func(want string) {
		t.Helper()
		results := []stageResult{{ProjectID: "p"}, {ProjectID: "p"}}
		probeStages(t.Context(), cfg, results)
		for _, r := range results {
			if len(r.Diagnostics) != 1 || r.Diagnostics[0].Code != want {
				t.Fatal(r)
			}
		}
	}
	check("unsupported_provider")
	p := new(stageProbe)
	cfg.Connectors["source"] = p
	check("connector_permission")
	p.allowed = true
	cfg.DeploymentTier = config.TierVPCPrivate
	check("connector_permission")
	if p.calls != 0 {
		t.Fatal("unapproved probe")
	}
	cfg.DeploymentTier = ""
	check("ok")
	if p.calls != 1 {
		t.Fatal(p.calls)
	}
}
