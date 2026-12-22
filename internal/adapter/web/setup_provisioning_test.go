package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestSetupBootstrap_TokenLifecycleApplyAndRevoke(t *testing.T) {
	stateDir := t.TempDir()
	cfgPath := filepath.Join(t.TempDir(), "nerv.toml")
	repoDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(repoDir, "go.mod"), []byte("module example.com/demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	st, err := jsonl.New(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, nil)
	s, err := NewServer(svc, st, Config{
		SessionToken:    "mgr-tok",
		OpenToken:       "open-tok",
		UserFile:        filepath.Join(stateDir, "users.json"),
		ConfigPath:      cfgPath,
		StateDir:        stateDir,
		EnableBootstrap: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	if !s.IsSetupRequired() {
		t.Fatal("expected bootstrap mode active when nerv.toml does not exist")
	}
	tok := s.InitialSetupToken()
	if tok == "" {
		t.Fatal("expected non-empty initial setup token")
	}
	tokFile := s.SetupTokenFile()
	if tokFile == "" {
		t.Fatal("expected setup token file to be persisted")
	}
	if _, err := os.Stat(tokFile); err != nil {
		t.Fatalf("expected setup token file on disk: %v", err)
	}

	// 1. /auth/options reports setup_required=true.
	optReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/auth/options", nil)
	optW := httptest.NewRecorder()
	s.ServeHTTP(optW, optReq)
	var optResp map[string]bool
	if err := json.Unmarshal(optW.Body.Bytes(), &optResp); err != nil || !optResp["setup_required"] {
		t.Fatalf("expected setup_required=true from /auth/options, got %d %s", optW.Code, optW.Body.String())
	}

	// 2. Wrong unlock token must be rejected with 401.
	badUnlock := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/setup/unlock", bytes.NewReader([]byte(`{"token":"wrong"}`)))
	badUnlock.Header.Set("Content-Type", "application/json")
	badW := httptest.NewRecorder()
	s.ServeHTTP(badW, badUnlock)
	if badW.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for wrong unlock token, got %d", badW.Code)
	}

	// 3. Valid unlock token succeeds.
	goodUnlock := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/setup/unlock", bytes.NewReader([]byte(`{"token":"`+tok+`"}`)))
	goodUnlock.Header.Set("Content-Type", "application/json")
	goodW := httptest.NewRecorder()
	s.ServeHTTP(goodW, goodUnlock)
	if goodW.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid unlock token, got %d %s", goodW.Code, goodW.Body.String())
	}

	// 4. Discover & Chat analyze repo read-only without mutating nerv.toml.
	t.Setenv("NERV_SETUP_SKIP_AGENT_EXEC", "1")
	chatBody, _ := json.Marshal(map[string]any{"mode": "initial", "message": "연결해줘 " + repoDir})
	chatReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/setup/chat", bytes.NewReader(chatBody))
	chatReq.Header.Set(setupTokenHeader, tok)
	chatReq.Header.Set("Content-Type", "application/json")
	chatW := httptest.NewRecorder()
	s.ServeHTTP(chatW, chatReq)
	if chatW.Code != http.StatusOK {
		t.Fatalf("expected 200 from /api/setup/chat, got %d %s", chatW.Code, chatW.Body.String())
	}
	if _, err := os.Stat(cfgPath); !os.IsNotExist(err) {
		t.Fatalf("setup chat must NEVER write nerv.toml directly")
	}

	// 5. Dry-run validates without writing nerv.toml.
	plan := map[string]any{
		"dry_run":         true,
		"deployment_tier": "hybrid-zones",
		"admin_username":  "founder",
		"admin_password":  "strong-pass-123",
		"workspace":       map[string]any{"workspace_id": "demo", "name": "Demo"},
		"repos":           []map[string]any{{"id": "demo", "path": repoDir}},
		"seats": []map[string]any{{
			"seat_id":            "demo-lead",
			"archetype_id":       "code-readwrite",
			"zone":               "secure",
			"delegate":           "codex",
			"repo_id":            "demo",
			"allowed_namespaces": []string{"services/**"},
		}},
	}
	dryBytes, _ := json.Marshal(plan)
	dryReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/setup/apply", bytes.NewReader(dryBytes))
	dryReq.Header.Set(setupTokenHeader, tok)
	dryReq.Header.Set("Content-Type", "application/json")
	dryW := httptest.NewRecorder()
	s.ServeHTTP(dryW, dryReq)
	if dryW.Code != http.StatusOK {
		t.Fatalf("expected 200 from dry-run apply, got %d %s", dryW.Code, dryW.Body.String())
	}
	if _, err := os.Stat(cfgPath); !os.IsNotExist(err) {
		t.Fatalf("dry-run apply must not create nerv.toml")
	}

	// 6. Real apply creates nerv.toml, provisions workspace + seat, revokes token & removes token file.
	plan["dry_run"] = false
	applyBytes, _ := json.Marshal(plan)
	applyReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/setup/apply", bytes.NewReader(applyBytes))
	applyReq.Header.Set(setupTokenHeader, tok)
	applyReq.Header.Set("Content-Type", "application/json")
	applyW := httptest.NewRecorder()
	s.ServeHTTP(applyW, applyReq)
	if applyW.Code != http.StatusOK {
		t.Fatalf("expected 200 from /api/setup/apply, got %d %s", applyW.Code, applyW.Body.String())
	}
	if s.IsSetupRequired() || s.InitialSetupToken() != "" {
		t.Fatal("expected bootstrap mode and token to be revoked immediately after apply")
	}
	if _, err := os.Stat(tokFile); !os.IsNotExist(err) {
		t.Fatalf("expected initial-setup-token file to be deleted after apply, stat err=%v", err)
	}
	loaded, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("expected valid nerv.toml after apply: %v", err)
	}
	if _, ok := loaded.Workspaces["demo"]; !ok {
		t.Fatalf("expected workspace 'demo' persisted in nerv.toml, got %+v", loaded.Workspaces)
	}
	seats, err := svc.ListSeats(t.Context(), zone.Secure)
	if err != nil || seats["demo-lead"].SeatID != "demo-lead" {
		t.Fatalf("expected seat 'demo-lead' provisioned, got %+v (err=%v)", seats, err)
	}

	// 7. Re-invoking /api/setup/unlock or /api/setup/apply after completion must return 404.
	againReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/setup/unlock", bytes.NewReader([]byte(`{"token":"`+tok+`"}`)))
	againReq.Header.Set("Content-Type", "application/json")
	againW := httptest.NewRecorder()
	s.ServeHTTP(againW, againReq)
	if againW.Code != http.StatusNotFound {
		t.Fatalf("expected 404 on /api/setup/unlock after completion, got %d", againW.Code)
	}
}

func TestWorkspaceProvision_AtomicSuccessRollbackAndNonManagerBlocked(t *testing.T) {
	t.Parallel()
	stateDir := t.TempDir()
	cfgPath := filepath.Join(t.TempDir(), "nerv.toml")
	repoDir := t.TempDir()
	if err := config.SaveAtomic(cfgPath, &config.Config{
		DeploymentTier: "hybrid-zones",
		Workspaces: map[string]workspace.Workspace{
			"existing": {ID: "existing", Name: "Existing"},
		},
	}); err != nil {
		t.Fatal(err)
	}

	st, err := jsonl.New(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, nil).WithDeploymentTier("hybrid-zones")
	s, err := NewServer(svc, st, Config{
		SessionToken: "mgr-tok",
		OpenToken:    "open-tok",
		UserFile:     filepath.Join(stateDir, "users.json"),
		ConfigPath:   cfgPath,
		StateDir:     stateDir,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	postProv := func(tok string, body map[string]any) *httptest.ResponseRecorder {
		b, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/workspaces/provision", bytes.NewReader(b))
		req.Header.Set("X-Nerv-Token", tok)
		req.Header.Set("Origin", "http://127.0.0.1")
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		return w
	}

	validPlan := map[string]any{
		"workspace": map[string]any{"workspace_id": "payments", "name": "Payments"},
		"repos":     []map[string]any{{"id": "payments", "path": repoDir}},
		"integrations": []map[string]any{{
			"name":                "github-payments",
			"provider":            "github",
			"zone":                "secure",
			"repo":                "acme/payments",
			"auth_env":            "GITHUB_TOKEN",
			"sync_mode":           "envelope_only",
			"allow_outbound_push": true,
			"auto_pr":             true,
		}},
		"seats": []map[string]any{{
			"seat_id":            "payments-dev",
			"archetype_id":       "code-readwrite",
			"zone":               "secure",
			"delegate":           "codex",
			"repo_id":            "payments",
			"allowed_namespaces": []string{"services/**"},
		}},
		"stages": []map[string]any{{
			"project_id":          "payments-staging",
			"name":                "payments-staging",
			"target_repo_id":      "payments",
			"default_environment": "staging",
			"ci_connector":        "github-payments",
		}},
	}

	// 1. Non-manager (open-tok) must be rejected with 403.
	if wOpen := postProv("open-tok", validPlan); wOpen.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-manager workspace provision, got %d %s", wOpen.Code, wOpen.Body.String())
	}

	// 2. Failing mid-way (second seat has duplicate/invalid seat_id matching archetype id) must roll back nerv.toml & first seat.
	badPlan := map[string]any{
		"workspace": map[string]any{"workspace_id": "broken", "name": "Broken"},
		"repos":     []map[string]any{{"id": "broken", "path": repoDir}},
		"seats": []map[string]any{
			{
				"seat_id":            "broken-ok-seat",
				"archetype_id":       "code-readwrite",
				"zone":               "secure",
				"delegate":           "codex",
				"repo_id":            "broken",
				"allowed_namespaces": []string{"services/**"},
			},
			{
				"seat_id":            "code-readwrite", // forbidden: matches archetype_id
				"archetype_id":       "code-readwrite",
				"zone":               "secure",
				"delegate":           "codex",
				"repo_id":            "broken",
				"allowed_namespaces": []string{"services/**"},
			},
		},
	}
	if wFail := postProv("mgr-tok", badPlan); wFail.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid second seat, got %d %s", wFail.Code, wFail.Body.String())
	}
	afterFail, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, leaked := afterFail.Workspaces["broken"]; leaked {
		t.Fatalf("failed workspace provision must roll back nerv.toml cleanly")
	}

	// 3. Valid plan succeeds and persists workspace, connector, seat, and stage.
	if wOK := postProv("mgr-tok", validPlan); wOK.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid workspace provision, got %d %s", wOK.Code, wOK.Body.String())
	}
	afterOK, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := afterOK.Workspaces["payments"]; !ok {
		t.Fatalf("expected 'payments' workspace persisted, got %+v", afterOK.Workspaces)
	}
	if _, ok := afterOK.Projects["payments-staging"]; !ok {
		t.Fatalf("expected 'payments-staging' project persisted, got %+v", afterOK.Projects)
	}
}

func TestSetupAndWorkspaceNew_SPAFallbackServesIndexHTML(t *testing.T) {
	t.Parallel()
	staticDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(staticDir, "index.html"), []byte("<!doctype html><title>NERV</title>"), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, nil)
	s, err := NewServer(svc, st, Config{
		SessionToken: "mgr-tok",
		StaticRoot:   staticDir,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	for _, p := range []string{"/setup", "/workspaces/new"} {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1"+p, nil)
		req.Header.Set("Accept", "text/html,application/xhtml+xml")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s expected 200 SPA fallback, got %d (%s)", p, w.Code, w.Body.String())
		}
		if !bytes.Contains(w.Body.Bytes(), []byte("<title>NERV</title>")) {
			t.Fatalf("GET %s did not serve index.html: %s", p, w.Body.String())
		}
	}
}
