package web_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/adapter/web"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestProjectsCRUDPersistenceZoneIsolationValidateAndReleaseBinding(t *testing.T) {
	t.Parallel()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repoDir := t.TempDir()
	cfgPath := filepath.Join(t.TempDir(), "nerv.toml")
	svc := app.NewService(st, declass.New()).WithRepos(map[string]string{"orders": repoDir})
	srv, err := web.NewServer(svc, st, web.Config{
		SessionToken: "mgr-tok",
		OpenToken:    "open-tok",
		ConfigPath:   cfgPath,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	doReq := func(method, path, tok, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://127.0.0.1:8570"+path, bytes.NewBufferString(body))
		r.Host = "127.0.0.1:8570"
		r.Header.Set("Authorization", "Bearer "+tok)
		if body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, r)
		return rec
	}

	// 1. Open viewer cannot create projects.
	if rec := doReq(http.MethodPost, "/api/projects", "open-tok", `{"project_id":"orders","name":"Orders","repo_id":"orders"}`); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for open viewer creating project, got %d", rec.Code)
	}

	if rec := doReq(http.MethodPost, "/api/projects", "mgr-tok", `{"project_id":"orders","repo_id":"orders","verification_runners":["gradle-test"]}`); rec.Code != http.StatusForbidden {
		t.Fatalf("stage editor granted a runner: %d %s", rec.Code, rec.Body.String())
	}
	// 2. Manager creates a secure project with milestones and platforms.
	projBody := `{
		"project_id": "orders", "back_merge_mode":"disabled","pr_usage":"allowed",
		"name": "Orders Service",
		"zone": "secure",
		"repo_id": "orders",
		"default_branch": "main",
		"ci_connector": "github-orders",
		"gitops_connector": "argocd-prod",
		"gitops_app": "orders-api",
		"canary_connector": "prom-prod",
		"canary_window": "15m",
		"default_environment": "production",
		"default_strategy": "canary",
		"milestone_source": "project_config",
		"milestones": [
			{"milestone_id":"unit_regression","title":"단위 회귀","mode":"ci_auto","workflow":".github/workflows/ci.yml","platforms":{"linux":"test-linux","macos":"test-macos"}},
			{"milestone_id":"staging_e2e","title":"E2E 검증","mode":"manual"}
		]
	}`
	if rec := doReq(http.MethodPost, "/api/projects", "mgr-tok", projBody); rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/projects failed: %d %s", rec.Code, rec.Body.String())
	}

	// 3. Verify TOML persistence round-trip.
	loadedCfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("config.Load persisted nerv.toml failed: %v", err)
	}
	persisted, ok := loadedCfg.Projects["orders"]
	if !ok || persisted.Name != "Orders Service" || len(persisted.Milestones) != 2 || persisted.Milestones[0].Platforms["macos"] != "test-macos" {
		t.Fatalf("unexpected persisted project: %+v", persisted)
	}

	// 4. Zone isolation: secure project hidden from open viewer.
	openRec := doReq(http.MethodGet, "/api/projects?zone=open", "open-tok", "")
	if openRec.Code != http.StatusOK {
		t.Fatalf("GET /api/projects?zone=open: %d %s", openRec.Code, openRec.Body.String())
	}
	var openList struct {
		Projects []delivery.Project `json:"projects"`
	}
	if err := json.Unmarshal(openRec.Body.Bytes(), &openList); err != nil {
		t.Fatal(err)
	}
	if len(openList.Projects) != 0 {
		t.Fatalf("secure project leaked to open zone: %+v", openList.Projects)
	}

	// 5. Validate endpoint reports repo OK and missing connectors as errors.
	valRec := doReq(http.MethodPost, "/api/projects/orders/validate", "mgr-tok", "")
	if valRec.Code != http.StatusOK {
		t.Fatalf("POST /api/projects/orders/validate: %d %s", valRec.Code, valRec.Body.String())
	}
	var valRep app.ProjectValidationReport
	if err := json.Unmarshal(valRec.Body.Bytes(), &valRep); err != nil {
		t.Fatal(err)
	}
	if valRep.OK || len(valRep.Checks) == 0 {
		t.Fatalf("expected validation to flag unregistered connectors, got %+v", valRep)
	}

	// 6. Creating a release with project_id automatically inherits project defaults & milestones.
	if rec := doReq(http.MethodPost, "/api/releases", "mgr-tok", `{"release_id":"first","project_id":"orders","version":"1","title":"first"}`); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "rollback_ref") {
		t.Fatalf("first target deployment requires a rollback reference: %d %s", rec.Code, rec.Body.String())
	}
	relRec := doReq(http.MethodPost, "/api/releases", "mgr-tok", `{
		"release_id": "REL-PROJ-1",
		"rollback_ref": "v0.9.0",
		"project_id": "orders",
		"version": "v1.0.0",
		"title": "Orders v1.0.0"
	}`)
	if relRec.Code != http.StatusCreated {
		t.Fatalf("POST /api/releases with project_id failed: %d %s", relRec.Code, relRec.Body.String())
	}
	rels, err := svc.ListReleases(t.Context(), zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	gotRel := rels["REL-PROJ-1"]
	if gotRel.ProjectID != "orders" || gotRel.TargetRepoID != "orders" || gotRel.Deployment.Connector != "github-orders" || gotRel.Deployment.GitOpsApp != "orders-api" || gotRel.Deployment.CanaryWindow != "15m" {
		t.Fatalf("release did not inherit project defaults: %+v", gotRel)
	}
	if len(gotRel.TestSchedule) != 2 || gotRel.TestSchedule[0].MilestoneID != "unit_regression" || gotRel.TestSchedule[1].MilestoneID != "staging_e2e" {
		t.Fatalf("release did not inherit project milestones: %+v", gotRel.TestSchedule)
	}
	if len(gotRel.Deployment.RequiredWorkflows) != 1 || gotRel.Deployment.RequiredWorkflows[0] != ".github/workflows/ci.yml" {
		t.Fatalf("release did not inherit ci_auto workflow: %+v", gotRel.Deployment.RequiredWorkflows)
	}

	// 7. Deleting a project referenced by an active release must return 409 Conflict.
	if delRec := doReq(http.MethodDelete, "/api/projects/orders", "mgr-tok", ""); delRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict deleting project in use, got %d %s", delRec.Code, delRec.Body.String())
	}

	// 8. Creating and deleting an unused project succeeds and updates nerv.toml.
	if rec := doReq(http.MethodPost, "/api/projects", "mgr-tok", `{"project_id":"scratch","name":"Scratch","repo_id":"orders"}`); rec.Code != http.StatusCreated {
		t.Fatalf("create scratch project: %d %s", rec.Code, rec.Body.String())
	}
	if rec := doReq(http.MethodDelete, "/api/projects/scratch", "mgr-tok", ""); rec.Code != http.StatusOK {
		t.Fatalf("delete scratch project: %d %s", rec.Code, rec.Body.String())
	}
}

func TestRecoveryStageRoundTrip(t *testing.T) {
	for _, tc := range []struct{ stage, title, drill, access string }{
		{"nerv-prod", "복구 훈련", "교체·재기동·복원", "백업 경로 접근"},
		{"orders-live", "Disaster recovery", "Replace, restart, restore", "Access backup"},
	} {
		t.Run(tc.stage, func(t *testing.T) {
			root, repo := t.TempDir(), t.TempDir()
			cfg := web.Config{SessionToken: "manager", ConfigPath: filepath.Join(root, "nerv.toml")}
			start := func(projects map[string]delivery.Project) *web.Server {
				st, err := jsonl.New(root)
				if err != nil {
					t.Fatal(err)
				}
				svc := app.NewService(st, declass.New()).WithRepos(map[string]string{"orders": repo}).WithProjects(projects)
				srv, err := web.NewServer(svc, st, cfg)
				if err != nil {
					t.Fatal(err)
				}
				return srv
			}
			srv := start(nil)
			defer func() { srv.Close() }()
			call := func(method, path, body string, want int) []byte {
				t.Helper()
				req := httptest.NewRequest(method, "http://127.0.0.1:8570"+path, strings.NewReader(body))
				req.Header.Set("X-Nerv-Token", "manager")
				req.Header.Set("Content-Type", "application/json")
				w := httptest.NewRecorder()
				srv.ServeHTTP(w, req)
				if w.Code != want {
					t.Fatalf("%s %s: %d %.500s", method, path, w.Code, w.Body.String())
				}
				return w.Body.Bytes()
			}
			project := delivery.Project{BackMergeSettings: delivery.BackMergeSettings{BackMergeMode: "disabled", PRUsage: "allowed"}, ProjectID: tc.stage, Zone: zone.Secure, RepoID: "orders", Name: "Orders", Description: "Recovery stage", MilestoneSource: "project_config", Milestones: []delivery.ProjectMilestoneSpec{
				{MilestoneID: delivery.IndependentDeploymentID, Mode: "agent_auto", Title: "old", TestKind: delivery.RecoveryOnly, Checklist: []string{"a", "b"}},
				{MilestoneID: "prod-smoke-rollback", Mode: "manual", Title: "Smoke"},
			}}
			path := "/api/projects/" + tc.stage
			check := func(p delivery.Project) {
				t.Helper()
				if len(p.Milestones) != 2 || p.Milestones[0].TestKind != delivery.RecoveryOnly || p.Milestones[1].MilestoneID != "prod-smoke-rollback" {
					t.Fatal(p)
				}
			}
			save := func() {
				t.Helper()
				raw, _ := json.Marshal(project)
				var saved delivery.Project
				if err := json.Unmarshal(call("PUT", path, string(raw), 200), &saved); err != nil {
					t.Fatal(err)
				}
				check(saved)
			}
			save()
			m := &project.Milestones[0]
			m.Title, m.Checklist, m.TestKind = tc.title, []string{tc.drill, tc.access}, ""
			save()
			if os.Getenv("NERV_TEST_RECOVERY_BROWSER") == "1" {
				func() {
					api := httptest.NewServer(srv)
					defer api.Close()
					cmd := exec.CommandContext(t.Context(), "node", "../../../clients/web/ui/test/recovery-stage.cjs", api.URL, tc.stage, tc.title, tc.drill, tc.access)
					out, err := cmd.CombinedOutput()
					t.Log(string(out))
					if err != nil {
						t.Fatal(err)
					}
				}()
			}
			m.Checklist = m.Checklist[:1]
			raw, _ := json.Marshal(project)
			call("PUT", path, string(raw), 400)
			for i := 0; i < 2; i++ {
				if i == 1 {
					srv.Close()
					loaded, err := config.Load(cfg.ConfigPath)
					if err != nil {
						t.Fatal(err)
					}
					check(loaded.Projects[tc.stage])
					srv = start(loaded.Projects)
				}
				var data struct{ Projects []delivery.Project }
				if err := json.Unmarshal(call("GET", "/api/projects?zone=secure", "", 200), &data); err != nil || len(data.Projects) != 1 {
					t.Fatal(err, data)
				}
				check(data.Projects[0])
			}
			var result struct{ Release delivery.Release }
			body := `{"release_id":"REL-DRILL","project_id":"` + tc.stage + `","title":"Drill","version":"v1.0.0","rollback_ref":"v0.9.0"}`
			if err := json.Unmarshal(call("POST", "/api/releases", body, 201), &result); err != nil {
				t.Fatal(err)
			}
			if p := result.Release.BackMergePolicy; p == nil || p.BackMergeMode != "disabled" || os.Getenv("NERV_TEST_RECOVERY_BROWSER") == "1" && !result.Release.PRForbidden() {
				t.Fatal(p)
			}
			schedule := result.Release.TestSchedule
			if len(schedule) != 2 || !schedule[0].RecoveryOnly || schedule[0].TestKind != delivery.RecoveryOnly || schedule[0].Title != tc.title || len(schedule[0].Checklist) != 2 || schedule[0].Checklist[1].Label != tc.access || schedule[0].Checklist[1].ID != "chk-2" {
				t.Fatal(schedule)
			}
			t.Log("PUT explicit → PUT omitted → GET → reload config → GET → POST release: recovery_only, chk-1/chk-2")
		})
	}
}
