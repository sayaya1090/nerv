package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestWebSettingsFullEdit_NodeManagerAllowedAndNonManagerBlocked(t *testing.T) {
	t.Parallel()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	vaultDir := t.TempDir()
	cfgPath := filepath.Join(t.TempDir(), "nerv.toml")
	if err := config.SaveAtomic(cfgPath, &config.Config{
		DeploymentTier: "hybrid-zones",
	}); err != nil {
		t.Fatal(err)
	}

	svc := app.NewService(st, nil).WithDeploymentTier("hybrid-zones")
	s, err := NewServer(svc, st, Config{
		SessionToken: "mgr-tok",
		OpenToken:    "open-tok",
		ConfigPath:   cfgPath,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	postSettings := func(tok string, payload map[string]any) *httptest.ResponseRecorder {
		t.Helper()
		b, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8570/api/settings", bytes.NewReader(b))
		r.Header.Set("X-Nerv-Token", tok)
		r.Header.Set("Origin", "http://127.0.0.1:8570")
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w
	}

	fullPayload := map[string]any{
		"deployment_tier": "hybrid-zones",
		"vaults": []map[string]any{{
			"name": "team-docs",
			"zone": "secure",
			"path": vaultDir,
		}},
		"endpoints": []map[string]any{{
			"name":                "local-llm",
			"zone":                "secure",
			"base_url":            "http://127.0.0.1:11434/v1",
			"auth_mode":           "none",
			"approved_for_secure": true,
			"fallback_model":      "qwen3:32b",
			"harnesses":           []string{"codex", "magi"},
		}},
		"integrations": []map[string]any{{
			"name":                "github-main",
			"provider":            "github",
			"zone":                "secure",
			"repo":                "sayaya1090/nerv",
			"auth_env":            "GITHUB_TOKEN",
			"webhook_secret_env":  "GITHUB_WEBHOOK_SECRET",
			"sync_mode":           "envelope_only",
			"allow_outbound_push": true,
			"auto_pr":             true,
		}},
	}

	// 1. Non-manager (open-tok) must be rejected with 403 Forbidden.
	if wOpen := postSettings("open-tok", fullPayload); wOpen.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for open-tok POST /api/settings, got %d: %s", wOpen.Code, wOpen.Body.String())
	}

	// 2. Secure node manager can add vault, endpoint, and secure GitHub connector with auth_env.
	if wSave := postSettings("mgr-tok", fullPayload); wSave.Code != http.StatusOK {
		t.Fatalf("expected 200 for secure manager full settings save, got %d: %s", wSave.Code, wSave.Body.String())
	}

	loaded, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("reload nerv.toml: %v", err)
	}
	if v, ok := loaded.Vaults["team-docs"]; !ok || v.Path != vaultDir || v.Zone != zone.Secure {
		t.Fatalf("unexpected persisted vault: %+v (ok=%v)", v, ok)
	}
	if ep, ok := loaded.Endpoints["local-llm"]; !ok || ep.BaseURL != "http://127.0.0.1:11434/v1" || !ep.ApprovedForSecure {
		t.Fatalf("unexpected persisted endpoint: %+v (ok=%v)", ep, ok)
	}
	if gh, ok := loaded.Integrations["github-main"]; !ok || gh.AuthEnv != "GITHUB_TOKEN" || gh.WebhookSecretEnv != "GITHUB_WEBHOOK_SECRET" || !gh.AutoPR {
		t.Fatalf("unexpected persisted integration: %+v (ok=%v)", gh, ok)
	}

	// Subscription credentials cannot be mixed with API keys or host OAuth.
	ep := zone.EndpointProfile{Name: "omc-open", Zone: zone.Open, AuthMode: zone.AuthModeOpenCodex, Harnesses: []string{"codex"}, FallbackModel: "gpt-5", AllowedDomains: []string{"chatgpt.com"}}
	save := func(ep zone.EndpointProfile) int {
		return postSettings("mgr-tok", map[string]any{"deployment_tier": "hybrid-zones", "endpoints": []zone.EndpointProfile{ep}}).Code
	}
	bad := ep
	bad.AuthEnv = "OPENAI_API_KEY"
	if save(bad) != http.StatusBadRequest {
		t.Fatal("mixed authentication accepted")
	}
	bad = ep
	bad.AllowedDomains = []string{"other.example"}
	if save(bad) != http.StatusBadRequest {
		t.Fatal("missing ChatGPT domain accepted")
	}
	bad = ep
	bad.AuthMode = zone.AuthModeCodexOAuth
	if save(bad) != http.StatusBadRequest {
		t.Fatal("open host OAuth accepted")
	}
	if code := save(ep); code != http.StatusOK {
		t.Fatalf("subscription save status %d", code)
	}
	if names := svc.ConfiguredEndpointNames(zone.Open); len(names) != 1 || names[0] != ep.Name {
		t.Fatal("subscription not loaded")
	}

	ep.AuthMode = zone.AuthModeManagedCodex
	missingModel := ep
	missingModel.FallbackModel = "  "
	for _, models := range [][]zone.EndpointModel{nil, {{Name: " "}}} {
		missingModel.Models = models
		w := postSettings("mgr-tok", map[string]any{"deployment_tier": "hybrid-zones", "endpoints": []zone.EndpointProfile{missingModel}})
		if w.Code != http.StatusBadRequest || !bytes.Contains(w.Body.Bytes(), []byte("codex_model_unsupported")) {
			t.Fatalf("managed endpoint without a model: status %d, body %s", w.Code, w.Body.String())
		}
	}
	missingModel.Models = []zone.EndpointModel{{Name: "catalog-model"}}
	if err := missingModel.ValidateOpenCodex(); err != nil {
		t.Fatalf("named catalog default rejected: %v", err)
	}
	if code := save(ep); code != http.StatusOK {
		t.Fatalf("managed endpoint save %d", code)
	}
	saved, err := config.Load(cfgPath)
	if err != nil || saved.Endpoints[ep.Name].AuthMode != ep.AuthMode {
		t.Fatal("managed profile round trip", err)
	}
	ep.BaseURL = "https://other.example"
	if save(ep) != http.StatusBadRequest {
		t.Fatal("custom subscription service accepted")
	}

	// 3. Updating and deleting vaults & endpoints works cleanly.
	vaultDir2 := t.TempDir()
	if err := os.MkdirAll(vaultDir2, 0o755); err != nil {
		t.Fatal(err)
	}
	updatePayload := map[string]any{
		"deployment_tier": "hybrid-zones",
		"vaults": []map[string]any{{
			"name": "team-docs",
			"zone": "secure",
			"path": vaultDir2,
		}},
		"endpoints":    []map[string]any{},
		"integrations": fullPayload["integrations"],
	}
	if wUpd := postSettings("mgr-tok", updatePayload); wUpd.Code != http.StatusOK {
		t.Fatalf("expected 200 updating vault and removing endpoint, got %d: %s", wUpd.Code, wUpd.Body.String())
	}
	loaded2, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("reload nerv.toml after update: %v", err)
	}
	if loaded2.Vaults["team-docs"].Path != vaultDir2 {
		t.Fatalf("expected updated vault path %q, got %q", vaultDir2, loaded2.Vaults["team-docs"].Path)
	}
	if len(loaded2.Endpoints) != 0 {
		t.Fatalf("expected endpoints to be removed, got %+v", loaded2.Endpoints)
	}
}

func TestManagedCodexAdminBoundary(t *testing.T) {
	dir := t.TempDir()
	st, err := jsonl.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewServer(app.NewService(st, nil).WithDeploymentTier("hybrid-zones"), st, Config{SessionToken: "secure-mgr", OpenToken: "open-view", StateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, tc := range []struct {
		token, action string
		want          int
	}{{"open-view", "revoke", 403}, {"secure-mgr", "approve", 400}, {"secure-mgr", "revoke", 200}} {
		body, _ := json.Marshal(map[string]string{"action": tc.action, "workspace_id": "workspace", "seat_id": "seat", "model": "fixture", "profile": "research"})
		r := httptest.NewRequest("POST", "http://127.0.0.1:8570/api/settings/open-codex", bytes.NewReader(body))
		r.Header.Set("X-Nerv-Token", tc.token)
		r.Header.Set("Origin", "http://127.0.0.1:8570")
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != tc.want || tc.want == 200 && (!bytes.Contains(w.Body.Bytes(), []byte("revoked")) || w.Header().Get("Cache-Control") != "no-store") {
			t.Fatalf("%d %s %s", w.Code, w.Body.String(), w.Header().Get("Cache-Control"))
		}
	}
}

func TestManagedCodexDeviceHTTP(t *testing.T) {
	root := t.TempDir()
	// Scripted App Server. No provider, host home or credential files involved.
	const script = `#!/bin/sh
test "$HOME" = "$CODEX_HOME" && test -z "$OPENAI_API_KEY$CODEX_API_KEY$NERV_OPEN_CODEX_BROKER_SOCKET" || exit 1
while IFS= read -r msg; do
 case "$msg" in
 *'"method":"initialize"'*) printf '{"id":1,"result":{"codexHome":"%s"}}\n' "$CODEX_HOME";;
 *'"method":"account/login/start"'*) echo '{"id":2,"result":{"type":"chatgptDeviceCode","verificationUrl":"https://auth.openai.com/codex/device","userCode":"MOCK-TEST","loginId":"login"}}'
 echo '{"method":"account/login/completed","params":{"success":true,"loginId":"login"}}';;
 *'"method":"account/read"'*) echo '{"id":2,"result":{"userId":"private-user","account":{"type":"chatgpt","email":"private@example.invalid"}}}';;
 *'"method":"thread/start"'*) echo '{"id":4,"result":{"isolatedDynamicTools":true,"model":"fixture","modelProvider":"openai","sandbox":{"type":"readOnly","networkAccess":false},"thread":{"id":"fixture"}}}';;
 *'"method":"model/list"'*) echo '{"id":3,"result":{"data":[{"model":"fixture"}]}}';;
 esac
done
`
	if err := os.WriteFile(filepath.Join(root, "codex"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", root)
	for _, k := range []string{"OPENAI_API_KEY", "CODEX_API_KEY", "NERV_OPEN_CODEX_BROKER_SOCKET", "CODEX_HOME"} {
		t.Setenv(k, "private-host")
	}
	st, err := jsonl.New(root)
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, nil).WithDeploymentTier("hybrid-zones")
	seat := archetype.Seat{SeatID: "researcher", Zone: zone.Open, Delegate: "codex", Model: "fixture", ArchetypeID: archetype.ExternalResearch, AllowedNamespaces: []string{"research/"}, EndpointProfile: "research"}
	ep := zone.EndpointProfile{Name: "research", Zone: zone.Open, AuthMode: zone.AuthModeManagedCodex, Harnesses: []string{"codex"}, AllowedDomains: []string{"chatgpt.com"}, FallbackModel: "fixture"}
	svc.WithExecutionEngine(nil, nil, map[string]port.DelegateAdapter{"codex": webRoutineStubDelegate{}}).WithEndpoints([]zone.EndpointProfile{ep})
	if err := svc.ProvisionSeat(t.Context(), seat, ep); err != nil {
		t.Fatal(err)
	}
	svc.WithWorkspaces(map[string]workspace.Workspace{"w": {ID: "w", Seats: []string{seat.SeatID}}})
	srv, err := NewServer(svc, st, Config{SessionToken: "mgr", StateDir: root})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	post := func(action string) string {
		body, _ := json.Marshal(map[string]string{"action": action, "workspace_id": "w", "seat_id": "researcher", "model": "fixture", "profile": "research"})
		r := httptest.NewRequest("POST", "http://127.0.0.1:8570/api/settings/open-codex", bytes.NewReader(body))
		r.Header.Set("X-Nerv-Token", "mgr")
		r.Header.Set("Origin", "http://127.0.0.1:8570")
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, r)
		if bytes.Contains(w.Body.Bytes(), []byte("private")) || action != "login" && bytes.Contains(w.Body.Bytes(), []byte("MOCK-TEST")) {
			t.Fatal("sensitive response")
		}
		var obj struct{ Status, Error string }
		if json.Unmarshal(w.Body.Bytes(), &obj) != nil {
			t.Fatal(w.Code)
		}
		if obj.Error != "" {
			return obj.Error
		}
		return obj.Status
	}
	for _, step := range [][2]string{{"login", "pending"}, {"approve", "codex_scope_denied"}, {"test", "ready"}, {"approve", "approved"}, {"test", "approved"}, {"revoke", "revoked"}, {"test", "codex_auth_revoked"}} {
		deadline := time.Now().Add(3 * time.Second)
		got := post(step[0])
		for got == "codex_login_pending" && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
			got = post(step[0])
		}
		if got != step[1] {
			t.Fatalf("%s: got %s", step[0], got)
		}
	}
}
