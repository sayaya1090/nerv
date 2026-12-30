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
	"github.com/sayaya1090/nerv/internal/core/zone"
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
