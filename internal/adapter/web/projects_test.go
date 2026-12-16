package web_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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

	// 2. Manager creates a secure project with milestones and platforms.
	projBody := `{
		"project_id": "orders",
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
