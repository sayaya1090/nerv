package web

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
	"github.com/sayaya1090/nerv/internal/adapter/nodecatalog"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/delivery"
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

func TestSetupProvisioningAgent_PersistDiscoverAndReuse(t *testing.T) {
	stateDir := t.TempDir()
	cfgPath := filepath.Join(t.TempDir(), "nerv.toml")
	repoDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(repoDir, "go.mod"), []byte("module example.com/prov\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Put a stub `codex` binary first in PATH so /api/setup/chat can execute it without external API calls.
	binDir := t.TempDir()
	stubPath := filepath.Join(binDir, "codex")
	stubScript := "#!/bin/sh\necho 'PROVISION_AGENT_LIVE_REPLY'\n"
	if err := os.WriteFile(stubPath, []byte(stubScript), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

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

	tok := s.InitialSetupToken()
	plan := map[string]any{
		"dry_run":              false,
		"deployment_tier":      "hybrid-zones",
		"provisioning_harness": "codex",
		"provisioning_model":   "o4-mini",
		"workspace":            map[string]any{"workspace_id": "alpha", "name": "Alpha"},
		"repos":                []map[string]any{{"id": "alpha", "path": repoDir}},
	}
	applyBytes, _ := json.Marshal(plan)
	applyReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/setup/apply", bytes.NewReader(applyBytes))
	applyReq.Header.Set(setupTokenHeader, tok)
	applyReq.Header.Set("Content-Type", "application/json")
	applyW := httptest.NewRecorder()
	s.ServeHTTP(applyW, applyReq)
	if applyW.Code != http.StatusOK {
		t.Fatalf("expected 200 from /api/setup/apply, got %d %s", applyW.Code, applyW.Body.String())
	}

	// 1. Verify [setup] persisted in nerv.toml.
	loaded, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("config.Load after apply failed: %v", err)
	}
	if loaded.Setup.ProvisioningHarness != "codex" || loaded.Setup.ProvisioningModel != "o4-mini" {
		t.Fatalf("expected persisted [setup] codex/o4-mini, got %+v", loaded.Setup)
	}

	// 2. Verify GET /api/setup/discover returns saved provisioning_agent for /workspaces/new reuse.
	discReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/setup/discover", nil)
	discReq.Header.Set("X-Nerv-Token", "mgr-tok")
	discW := httptest.NewRecorder()
	s.ServeHTTP(discW, discReq)
	if discW.Code != http.StatusOK {
		t.Fatalf("expected 200 from /api/setup/discover, got %d %s", discW.Code, discW.Body.String())
	}
	var discResp struct {
		Mode               string              `json:"mode"`
		RecommendedHarness string              `json:"recommended_harness"`
		ProvisioningAgent  config.SetupProfile `json:"provisioning_agent"`
	}
	if err := json.Unmarshal(discW.Body.Bytes(), &discResp); err != nil {
		t.Fatal(err)
	}
	if discResp.Mode != "workspace" || discResp.ProvisioningAgent.ProvisioningHarness != "codex" || discResp.RecommendedHarness != "codex" {
		t.Fatalf("unexpected discover response: %+v", discResp)
	}

	// 3. Non-manager (open-tok) must remain blocked on /api/setup/chat.
	openChatReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/setup/chat", bytes.NewReader([]byte(`{"message":"hello"}`)))
	openChatReq.Header.Set("X-Nerv-Token", "open-tok")
	openChatReq.Header.Set("Origin", "http://127.0.0.1")
	openChatReq.Header.Set("Content-Type", "application/json")
	openChatW := httptest.NewRecorder()
	s.ServeHTTP(openChatW, openChatReq)
	if openChatW.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-manager /api/setup/chat, got %d", openChatW.Code)
	}

	// 4. POST /api/setup/chat with omitted harness and NO repo path reuses saved harness and executes unsandboxed consult.
	chatReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/setup/chat", bytes.NewReader([]byte(`{"mode":"workspace","message":"새 워크스페이스 어떻게 나누는 게 좋을까?"}`)))
	chatReq.Header.Set("X-Nerv-Token", "mgr-tok")
	chatReq.Header.Set("Origin", "http://127.0.0.1")
	chatReq.Header.Set("Content-Type", "application/json")
	chatW := httptest.NewRecorder()
	s.ServeHTTP(chatW, chatReq)
	if chatW.Code != http.StatusOK {
		t.Fatalf("expected 200 from /api/setup/chat, got %d %s", chatW.Code, chatW.Body.String())
	}
	var chatResp struct {
		Harness string `json:"harness"`
		Reply   string `json:"reply"`
	}
	if err := json.Unmarshal(chatW.Body.Bytes(), &chatResp); err != nil {
		t.Fatal(err)
	}
	if chatResp.Harness != "codex" {
		t.Fatalf("expected /api/setup/chat to default to saved harness 'codex', got %q", chatResp.Harness)
	}
	if !bytes.Contains([]byte(chatResp.Reply), []byte("PROVISION_AGENT_LIVE_REPLY")) {
		t.Fatalf("expected general chat without repo path to execute provisioning agent, got reply=%q", chatResp.Reply)
	}
}

func TestSetupInitialJoinCluster_DryRunAndPairingWithSeatPublish(t *testing.T) {
	dir := t.TempDir()
	caPath, certA, keyA, certB, keyB := makeWebPeerCerts(t, dir)

	loadCat := func(id, listen, cert, key string) *nodecatalog.Catalog {
		p := filepath.Join(dir, id+".json")
		raw, _ := json.Marshal(map[string]any{
			"id": id, "listen": listen, "ca": caPath, "cert": cert, "key": key, "peers": []any{},
		})
		if err := os.WriteFile(p, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		cat, err := nodecatalog.Load(p, nil)
		if err != nil {
			t.Fatalf("nodecatalog.Load %s: %v", id, err)
		}
		return cat
	}

	stB, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svcB := app.NewService(stB, nil)
	svcB.WithWorkspaces(map[string]workspace.Workspace{
		"ws-collab": {ID: "ws-collab", Name: "ws-collab"},
	})
	catB := loadCat("hub-node", "127.0.0.1:0", certB, keyB)
	srvB, err := NewServer(svcB, stB, Config{
		SessionToken: "sec-hub", OpenToken: "open-hub", NodeCatalog: catB,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srvB.Close)
	tsB := httptest.NewTLSServer(srvB)
	t.Cleanup(tsB.Close)

	invBody, _ := json.Marshal(map[string]any{
		"zone": "secure", "project": "ws-collab", "advertise_url": tsB.URL,
	})
	invReq := httptest.NewRequest(http.MethodPost, "https://127.0.0.1:18180/api/peers/invite", bytes.NewReader(invBody))
	invReq.Header.Set("Origin", "https://127.0.0.1:18180")
	invReq.Header.Set("X-Nerv-Token", "sec-hub")
	invReq.Header.Set("Content-Type", "application/json")
	invRec := httptest.NewRecorder()
	srvB.ServeHTTP(invRec, invReq)
	if invRec.Code != http.StatusOK {
		t.Fatalf("hub invite failed: %d (%s)", invRec.Code, invRec.Body.String())
	}
	var invResp struct {
		InviteKey string `json:"invite_key"`
	}
	if err := json.Unmarshal(invRec.Body.Bytes(), &invResp); err != nil {
		t.Fatal(err)
	}

	stateA := t.TempDir()
	cfgPathA := filepath.Join(t.TempDir(), "nerv.toml")
	stA, err := jsonl.New(stateA)
	if err != nil {
		t.Fatal(err)
	}
	svcA := app.NewService(stA, nil)
	catA := loadCat("join-node", "127.0.0.1:19443", certA, keyA)
	srvA, err := NewServer(svcA, stA, Config{
		SessionToken:    "sec-join",
		OpenToken:       "open-join",
		ConfigPath:      cfgPathA,
		StateDir:        stateA,
		EnableBootstrap: true,
		NodeCatalog:     catA,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srvA.Close)
	srvA.peerPairClient = tsB.Client()

	setupTok := srvA.InitialSetupToken()
	joinPlan := map[string]any{
		"dry_run":              true,
		"deployment_tier":      "hybrid-zones",
		"provisioning_harness": "codex",
		"join_peer": map[string]any{
			"invite_key":    invResp.InviteKey,
			"local_url":     "https://127.0.0.1:19443",
			"send_handoffs": true,
			"publish_seats": []string{"worker-lead"},
		},
		"seats": []map[string]any{{
			"seat_id":            "worker-lead",
			"archetype_id":       "code-readwrite",
			"zone":               "secure",
			"delegate":           "codex",
			"allowed_namespaces": []string{"services/**"},
		}},
	}

	postApply := func(body map[string]any) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/setup/apply", bytes.NewReader(raw))
		req.Header.Set(setupTokenHeader, setupTok)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		srvA.ServeHTTP(w, req)
		return w
	}

	dryW := postApply(joinPlan)
	if dryW.Code != http.StatusOK {
		t.Fatalf("dry-run join_peer failed: %d (%s)", dryW.Code, dryW.Body.String())
	}
	var dryResp struct {
		DryRun      bool             `json:"dry_run"`
		Valid       bool             `json:"valid"`
		WorkspaceID string           `json:"workspace_id"`
		Checks      []map[string]any `json:"checks"`
	}
	if err := json.Unmarshal(dryW.Body.Bytes(), &dryResp); err != nil {
		t.Fatal(err)
	}
	if !dryResp.DryRun || !dryResp.Valid || dryResp.WorkspaceID != "ws-collab" {
		t.Fatalf("expected valid dry-run auto-bound to ws-collab, got %+v", dryResp)
	}
	if len(catA.ListPeers()) != 0 || len(catB.ListPeers()) != 0 {
		t.Fatalf("dry-run must NOT consume invite token or pair nodes!")
	}
	if !srvA.IsSetupRequired() {
		t.Fatalf("dry-run must NOT finish bootstrap mode")
	}

	joinPlan["dry_run"] = false
	applyW := postApply(joinPlan)
	if applyW.Code != http.StatusOK {
		t.Fatalf("apply join_peer failed: %d (%s)", applyW.Code, applyW.Body.String())
	}
	if srvA.IsSetupRequired() {
		t.Fatalf("expected bootstrap mode completed after apply")
	}
	peersA := catA.ListPeers()
	if len(peersA) != 1 || peersA[0].ID != "hub-node" {
		t.Fatalf("expected join-node paired with hub-node, got %+v", peersA)
	}
	if len(peersA[0].Publish) != 1 || peersA[0].Publish[0].Seat != "worker-lead" {
		t.Fatalf("expected worker-lead published to hub-node, got %+v", peersA[0].Publish)
	}
	peersB := catB.ListPeers()
	if len(peersB) != 1 || peersB[0].ID != "join-node" {
		t.Fatalf("expected hub-node bidirectionally paired with join-node, got %+v", peersB)
	}
}

func TestWorkspaceProvisionJoinPeerDryRunAndApply(t *testing.T) {
	dir := t.TempDir()
	caPath, certA, keyA, certB, keyB := makeWebPeerCerts(t, dir)

	loadCat := func(id, listen, cert, key string) *nodecatalog.Catalog {
		p := filepath.Join(dir, id+".json")
		raw, _ := json.Marshal(map[string]any{
			"id": id, "listen": listen, "ca": caPath, "cert": cert, "key": key, "peers": []any{},
		})
		if err := os.WriteFile(p, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		cat, err := nodecatalog.Load(p, nil)
		if err != nil {
			t.Fatalf("nodecatalog.Load %s: %v", id, err)
		}
		return cat
	}

	// Remote Hub Node B issues an invite for project "ws-collab"
	stB, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svcB := app.NewService(stB, nil)
	svcB.WithWorkspaces(map[string]workspace.Workspace{
		"ws-collab": {ID: "ws-collab", Name: "ws-collab"},
	})
	catB := loadCat("hub-node", "127.0.0.1:0", certB, keyB)
	srvB, err := NewServer(svcB, stB, Config{
		SessionToken: "sec-hub", OpenToken: "open-hub", NodeCatalog: catB,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srvB.Close)
	tsB := httptest.NewTLSServer(srvB)
	t.Cleanup(tsB.Close)

	invBody, _ := json.Marshal(map[string]any{
		"zone": "secure", "project": "ws-collab", "advertise_url": tsB.URL,
	})
	invReq := httptest.NewRequest(http.MethodPost, "https://127.0.0.1:18180/api/peers/invite", bytes.NewReader(invBody))
	invReq.Header.Set("Origin", "https://127.0.0.1:18180")
	invReq.Header.Set("X-Nerv-Token", "sec-hub")
	invReq.Header.Set("Content-Type", "application/json")
	invRec := httptest.NewRecorder()
	srvB.ServeHTTP(invRec, invReq)
	if invRec.Code != http.StatusOK {
		t.Fatalf("hub invite failed: %d (%s)", invRec.Code, invRec.Body.String())
	}
	var invResp struct {
		InviteKey string `json:"invite_key"`
	}
	if err := json.Unmarshal(invRec.Body.Bytes(), &invResp); err != nil {
		t.Fatal(err)
	}

	// Already-provisioned Node A with an existing local workspace "ws-collab" and repo "existing-repo"
	stateA := t.TempDir()
	existingRepoDir := t.TempDir()
	cfgPathA := filepath.Join(t.TempDir(), "nerv.toml")
	initialTOML := "deployment_tier = \"hybrid-zones\"\n\n[repos]\nexisting-repo = \"" + existingRepoDir + "\"\n\n[workspaces.ws-collab]\nname = \"Existing Collab WS\"\ndescription = \"Keep existing metadata\"\nrepositories = [\"existing-repo\"]\n"
	if err := os.WriteFile(cfgPathA, []byte(initialTOML), 0o600); err != nil {
		t.Fatal(err)
	}
	stA, err := jsonl.New(stateA)
	if err != nil {
		t.Fatal(err)
	}
	svcA := app.NewService(stA, nil)
	catA := loadCat("existing-node", "127.0.0.1:19444", certA, keyA)
	srvA, err := NewServer(svcA, stA, Config{
		SessionToken:    "sec-existing",
		OpenToken:       "open-existing",
		ConfigPath:      cfgPathA,
		StateDir:        stateA,
		EnableBootstrap: false,
		NodeCatalog:     catA,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srvA.Close)
	srvA.peerPairClient = tsB.Client()

	if srvA.IsSetupRequired() {
		t.Fatalf("expected already-provisioned node (IsSetupRequired == false)")
	}

	joinPlan := map[string]any{
		"dry_run": true,
		"join_peer": map[string]any{
			"invite_key":    invResp.InviteKey,
			"local_url":     "https://127.0.0.1:19444",
			"send_handoffs": true,
			"publish_seats": []string{"ws-worker"},
		},
		"seats": []map[string]any{{
			"seat_id":            "ws-worker",
			"archetype_id":       "code-readwrite",
			"zone":               "secure",
			"delegate":           "codex",
			"allowed_namespaces": []string{"services/**"},
		}},
	}

	postWorkspaceProvision := func(body map[string]any) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, "https://127.0.0.1:18180/api/workspaces/provision", bytes.NewReader(raw))
		req.Header.Set("Origin", "https://127.0.0.1:18180")
		req.Header.Set("X-Nerv-Token", "sec-existing")
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		srvA.ServeHTTP(w, req)
		return w
	}

	// The versioned preview must also leave this same invite usable.
	joinPlan["onboarding_version"] = 1
	preview := postWorkspaceProvision(joinPlan)
	if preview.Code != http.StatusOK || !strings.Contains(preview.Body.String(), `"readiness":"not_applicable"`) || !strings.Contains(preview.Body.String(), `"valid":true`) || strings.Contains(preview.Body.String(), invResp.InviteKey) {
		t.Fatal("v1 join preview failed")
	}
	delete(joinPlan, "onboarding_version")

	// 1. Dry-run must validate join_peer without consuming invite or pairing
	dryW := postWorkspaceProvision(joinPlan)
	if dryW.Code != http.StatusOK {
		t.Fatalf("workspace provision join_peer dry-run failed: %d (%s)", dryW.Code, dryW.Body.String())
	}
	var dryResp struct {
		DryRun      bool   `json:"dry_run"`
		Valid       bool   `json:"valid"`
		WorkspaceID string `json:"workspace_id"`
	}
	if err := json.Unmarshal(dryW.Body.Bytes(), &dryResp); err != nil {
		t.Fatal(err)
	}
	if !dryResp.DryRun || !dryResp.Valid || dryResp.WorkspaceID != "ws-collab" {
		t.Fatalf("expected valid dry-run auto-bound to ws-collab, got %+v", dryResp)
	}
	if len(catA.ListPeers()) != 0 || len(catB.ListPeers()) != 0 {
		t.Fatalf("dry-run must NOT consume invite token or pair nodes")
	}

	// 2. Apply must pair bidirectionally, publish ws-worker, and preserve existing ws-collab repo/metadata
	joinPlan["dry_run"] = false
	applyW := postWorkspaceProvision(joinPlan)
	if applyW.Code != http.StatusOK {
		t.Fatalf("workspace provision join_peer apply failed: %d (%s)", applyW.Code, applyW.Body.String())
	}
	peersA := catA.ListPeers()
	if len(peersA) != 1 || peersA[0].ID != "hub-node" {
		t.Fatalf("expected existing-node paired with hub-node, got %+v", peersA)
	}
	if len(peersA[0].Publish) != 1 || peersA[0].Publish[0].Seat != "ws-worker" {
		t.Fatalf("expected ws-worker published to hub-node, got %+v", peersA[0].Publish)
	}
	peersB := catB.ListPeers()
	if len(peersB) != 1 || peersB[0].ID != "existing-node" {
		t.Fatalf("expected hub-node bidirectionally paired with existing-node, got %+v", peersB)
	}

	loadedCfg, err := config.Load(cfgPathA)
	if err != nil {
		t.Fatalf("reload nerv.toml: %v", err)
	}
	ws, ok := loadedCfg.Workspaces["ws-collab"]
	if !ok {
		t.Fatalf("expected ws-collab workspace preserved in nerv.toml")
	}
	if ws.Description != "Keep existing metadata" {
		t.Fatalf("expected existing workspace description preserved, got %q", ws.Description)
	}
	if len(ws.Repositories) != 1 || ws.Repositories[0] != "existing-repo" {
		t.Fatalf("expected existing-repo preserved in ws-collab, got %+v", ws.Repositories)
	}
	if len(ws.Seats) != 1 || ws.Seats[0] != "ws-worker" {
		t.Fatalf("expected ws-worker appended to ws-collab seats, got %+v", ws.Seats)
	}
}

func TestSetupInitialJoinCluster_ReplicatesWorkspaceMetaAndGossipsUpdates(t *testing.T) {
	dir := t.TempDir()
	caPath, certA, keyA, certB, keyB := makeWebPeerCerts(t, dir)

	// Verify URL sanitizer strips credentials and rejects local filesystem paths.
	if got := nodecatalog.SanitizeRemoteURL("https://alice:super-secret@github.com/acme/nerv.git?token=xyz"); got != "https://github.com/acme/nerv.git" {
		t.Fatalf("SanitizeRemoteURL leaked credentials: %q", got)
	}
	if got := nodecatalog.SanitizeRemoteURL("/Users/secret/local/repo"); got != "" {
		t.Fatalf("SanitizeRemoteURL must reject local filesystem path, got %q", got)
	}

	// Create a real local git repo on hub B with a credentialed remote URL to test sanitization.
	hubRepoDir := filepath.Join(t.TempDir(), "secret-local-hub-repo")
	if err := os.MkdirAll(hubRepoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "-C", hubRepoDir, "init").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v (%s)", err, string(out))
	}
	if out, err := exec.Command("git", "-C", hubRepoDir, "remote", "add", "origin", "https://bot:ghp_SECRETTOKEN@github.com/acme/collab.git").CombinedOutput(); err != nil {
		t.Fatalf("git remote add: %v (%s)", err, string(out))
	}

	loadCat := func(id, listen, cert, key string) *nodecatalog.Catalog {
		p := filepath.Join(dir, id+".json")
		raw, _ := json.Marshal(map[string]any{
			"id": id, "listen": listen, "ca": caPath, "cert": cert, "key": key, "peers": []any{},
		})
		if err := os.WriteFile(p, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		cat, err := nodecatalog.Load(p, nil)
		if err != nil {
			t.Fatalf("nodecatalog.Load %s: %v", id, err)
		}
		return cat
	}

	// Hub Node B with rich workspace metadata + stage + local repo path.
	stB, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svcB := app.NewService(stB, nil).
		WithRepos(map[string]string{"collab-repo": hubRepoDir})
	svcB.WithWorkspaces(map[string]workspace.Workspace{
		"ws-collab": {
			ID:           "ws-collab",
			Name:         "Collaboration Platform",
			Description:  "Shared multi-node engineering workspace",
			Repositories: []string{"collab-repo"},
		},
	})
	svcB.WithProjects(map[string]delivery.Project{
		"collab-staging": {
			ProjectID:          "collab-staging",
			Name:               "Collab Staging",
			WorkspaceID:        "ws-collab",
			RepoID:             "collab-repo",
			DefaultBranch:      "main",
			DefaultEnvironment: delivery.EnvStaging,
			Description:        "Automated staging pipeline",
			Zone:               zone.Secure,
		},
	})
	catB := loadCat("hub-node", "127.0.0.1:0", certB, keyB)
	srvB, err := NewServer(svcB, stB, Config{
		SessionToken: "sec-hub", OpenToken: "open-hub", NodeCatalog: catB,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srvB.Close)
	tsB := httptest.NewTLSServer(srvB)
	t.Cleanup(tsB.Close)

	// Mint invite on Hub B.
	invBody, _ := json.Marshal(map[string]any{
		"zone": "secure", "project": "ws-collab", "advertise_url": tsB.URL,
	})
	invReq := httptest.NewRequest(http.MethodPost, "https://127.0.0.1:18180/api/peers/invite", bytes.NewReader(invBody))
	invReq.Header.Set("Origin", "https://127.0.0.1:18180")
	invReq.Header.Set("X-Nerv-Token", "sec-hub")
	invReq.Header.Set("Content-Type", "application/json")
	invRec := httptest.NewRecorder()
	srvB.ServeHTTP(invRec, invReq)
	if invRec.Code != http.StatusOK {
		t.Fatalf("hub invite failed: %d (%s)", invRec.Code, invRec.Body.String())
	}
	var invResp struct {
		InviteKey string `json:"invite_key"`
	}
	_ = json.Unmarshal(invRec.Body.Bytes(), &invResp)

	// Joining Node A.
	stateA := t.TempDir()
	cfgPathA := filepath.Join(t.TempDir(), "nerv.toml")
	stA, err := jsonl.New(stateA)
	if err != nil {
		t.Fatal(err)
	}
	svcA := app.NewService(stA, nil)
	catA := loadCat("join-node", "127.0.0.1:0", certA, keyA)
	srvA, err := NewServer(svcA, stA, Config{
		SessionToken:    "sec-join",
		OpenToken:       "open-join",
		ConfigPath:      cfgPathA,
		StateDir:        stateA,
		EnableBootstrap: true,
		NodeCatalog:     catA,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srvA.Close)
	tsA := httptest.NewTLSServer(srvA)
	t.Cleanup(tsA.Close)

	// Wire loopback TLS clients so A and B can talk over httptest TLS servers.
	srvA.peerPairClient = tsB.Client()
	srvB.peerPairClient = tsA.Client()
	setupTok := srvA.InitialSetupToken()

	postApply := func(body map[string]any) *httptest.ResponseRecorder {
		b, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18080/api/setup/apply", bytes.NewReader(b))
		req.Header.Set(setupTokenHeader, setupTok)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		srvA.ServeHTTP(w, req)
		return w
	}

	joinPlan := map[string]any{
		"dry_run":              true,
		"deployment_tier":      "hybrid-zones",
		"provisioning_harness": "codex",
		"join_peer": map[string]any{
			"invite_key": invResp.InviteKey,
			"local_url":  tsA.URL,
		},
		"seats": []map[string]any{{
			"seat_id":            "worker-lead",
			"archetype_id":       "code-readwrite",
			"delegate":           "codex",
			"zone":               "secure",
			"allowed_namespaces": []string{"services/**"},
		}},
	}

	// 1. Dry-run previews remote workspace_meta without leaking local paths or credentials.
	dryW := postApply(joinPlan)
	if dryW.Code != http.StatusOK {
		t.Fatalf("dry-run join_peer failed: %d (%s)", dryW.Code, dryW.Body.String())
	}
	dryRaw := dryW.Body.String()
	if strings.Contains(dryRaw, "ghp_SECRETTOKEN") || strings.Contains(dryRaw, hubRepoDir) {
		t.Fatalf("dry-run workspace_meta leaked secrets or local repo path: %s", dryRaw)
	}
	var dryResp struct {
		Valid         bool                               `json:"valid"`
		WorkspaceMeta *nodecatalog.WorkspaceMetaSnapshot `json:"workspace_meta"`
	}
	if err := json.Unmarshal(dryW.Body.Bytes(), &dryResp); err != nil {
		t.Fatal(err)
	}
	if !dryResp.Valid || dryResp.WorkspaceMeta == nil {
		t.Fatalf("expected valid dry-run with workspace_meta preview, got %+v", dryResp)
	}
	if dryResp.WorkspaceMeta.Name != "Collaboration Platform" || dryResp.WorkspaceMeta.Description != "Shared multi-node engineering workspace" {
		t.Fatalf("unexpected preview workspace_meta: %+v", dryResp.WorkspaceMeta)
	}
	if len(dryResp.WorkspaceMeta.RepoHints) != 1 || dryResp.WorkspaceMeta.RepoHints[0].RemoteURL != "https://github.com/acme/collab.git" {
		t.Fatalf("unexpected sanitized repo_hints: %+v", dryResp.WorkspaceMeta.RepoHints)
	}

	// 2. Apply join_cluster -> automatically replicates Name, Description, and Stage into Node A.
	joinPlan["dry_run"] = false
	applyW := postApply(joinPlan)
	if applyW.Code != http.StatusOK {
		t.Fatalf("apply join_peer failed: %d (%s)", applyW.Code, applyW.Body.String())
	}
	if strings.Contains(applyW.Body.String(), "ghp_SECRETTOKEN") || strings.Contains(applyW.Body.String(), hubRepoDir) {
		t.Fatalf("apply response leaked secrets or local repo path")
	}
	wsA, ok := svcA.Workspace("ws-collab")
	if !ok {
		t.Fatalf("expected ws-collab replicated on Node A")
	}
	if wsA.Name != "Collaboration Platform" || wsA.Description != "Shared multi-node engineering workspace" {
		t.Fatalf("expected replicated Name/Description on Node A, got %+v", wsA)
	}
	projsA := svcA.ListProjects(zone.Secure)
	foundStage := false
	for _, p := range projsA {
		if p.ProjectID == "collab-staging" && p.Name == "Collab Staging" && p.WorkspaceID == "ws-collab" {
			foundStage = true
		}
	}
	if !foundStage {
		t.Fatalf("expected collab-staging stage replicated on Node A, got %+v", projsA)
	}

	// 3. Push gossip: Hub B updates workspace metadata and gossips -> Node A converges automatically.
	svcB.WithWorkspaces(map[string]workspace.Workspace{
		"ws-collab": {
			ID:           "ws-collab",
			Name:         "Collaboration Platform v2",
			Description:  "Updated via push gossip",
			Repositories: []string{"collab-repo"},
		},
	})
	srvB.GossipWorkspaceMeta(t.Context(), "ws-collab")
	wsA, _ = svcA.Workspace("ws-collab")
	if wsA.Name != "Collaboration Platform v2" || wsA.Description != "Updated via push gossip" {
		t.Fatalf("expected Node A updated via push gossip, got %+v", wsA)
	}

	// 4. Anti-entropy pull: Hub B updates while Node A missed push -> PullWorkspaceMetaFromPeers converges Node A.
	svcB.WithWorkspaces(map[string]workspace.Workspace{
		"ws-collab": {
			ID:           "ws-collab",
			Name:         "Collaboration Platform v3",
			Description:  "Recovered via anti-entropy pull",
			Repositories: []string{"collab-repo"},
		},
	})
	if adopted := srvA.PullWorkspaceMetaFromPeers(t.Context()); adopted != 1 {
		t.Fatalf("expected PullWorkspaceMetaFromPeers to adopt 1 update, got %d", adopted)
	}
	wsA, _ = svcA.Workspace("ws-collab")
	if wsA.Name != "Collaboration Platform v3" || wsA.Description != "Recovered via anti-entropy pull" {
		t.Fatalf("expected Node A converged via anti-entropy pull, got %+v", wsA)
	}
}
