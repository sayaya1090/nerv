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

func TestWebSettingsToggleGitHubConnectorWriteAndAutoPR(t *testing.T) {
	t.Parallel()
	checkGitHubSettings(t, true)
}

func checkGitHubSettings(t *testing.T, native bool) {
	t.Helper()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(t.TempDir(), "nerv.toml")
	if err := config.SaveAtomic(cfgPath, &config.Config{
		DeploymentTier: "hybrid-zones",
		Integrations: map[string]config.IntegrationProfile{
			"github-nerv": {
				Name:     "github-nerv",
				Provider: "github",
				Zone:     zone.Secure,
				Repo:     "sayaya1090/nerv",
				AuthEnv:  "GITHUB_TOKEN",
				SyncMode: "envelope_only",
			},
		},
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

	postSettings := func(payload map[string]any) *httptest.ResponseRecorder {
		t.Helper()
		b, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8570/api/settings", bytes.NewReader(b))
		r.Header.Set("X-Nerv-Token", "mgr-tok")
		r.Header.Set("Origin", "http://127.0.0.1:8570")
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w
	}

	// 1. Enable allow_outbound_push + auto_pr on existing GitHub connector.
	before, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	w1 := postSettings(map[string]any{
		"deployment_tier": "hybrid-zones",
		"integrations": []map[string]any{{
			"name":                "github-nerv",
			"provider":            "github",
			"zone":                "secure",
			"repo":                "sayaya1090/nerv",
			"auth_env":            "GITHUB_TOKEN",
			"sync_mode":           "envelope_only",
			"allow_outbound_push": true,
			"auto_pr":             true,
		}},
	})
	if !native {
		if w1.Code != http.StatusBadRequest || !bytes.Contains(w1.Body.Bytes(), []byte("provider not installed")) {
			t.Fatalf("unexpected missing provider response %d %s", w1.Code, w1.Body)
		}
		after, err := os.ReadFile(cfgPath)
		if err != nil || !bytes.Equal(before, after) {
			t.Fatalf("settings changed after rejection: %v", err)
		}
		for _, suffix := range []string{"", "/cases"} {
			req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8570/webhooks/github-nerv"+suffix, bytes.NewBufferString(`{"goal":"unconfigured"}`))
			rec := httptest.NewRecorder()
			s.ServeHTTP(rec, req)
			if rec.Code != http.StatusNotFound {
				t.Fatalf("unconfigured webhook %q: %d %s", suffix, rec.Code, rec.Body)
			}
		}
		t.Log("PASS missing native settings unchanged and webhooks rejected")
		return
	}
	if w1.Code != http.StatusOK {
		t.Fatalf("expected 200 enabling allow_outbound_push+auto_pr, got %d: %s", w1.Code, w1.Body.String())
	}
	reloaded, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	gh := reloaded.Integrations["github-nerv"]
	if !gh.AllowOutboundPush || !gh.AutoPR {
		t.Fatalf("expected AllowOutboundPush=true & AutoPR=true persisted in nerv.toml, got %+v", gh)
	}

	// 2. Enabling auto_pr without allow_outbound_push must be forbidden (403).
	wBad := postSettings(map[string]any{
		"deployment_tier": "hybrid-zones",
		"integrations": []map[string]any{{
			"name":                "github-nerv",
			"provider":            "github",
			"zone":                "secure",
			"repo":                "sayaya1090/nerv",
			"auth_env":            "GITHUB_TOKEN",
			"sync_mode":           "envelope_only",
			"allow_outbound_push": false,
			"auto_pr":             true,
		}},
	})
	if wBad.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for auto_pr without allow_outbound_push, got %d: %s", wBad.Code, wBad.Body.String())
	}

	// 3. Secure node manager can update repo target and persist it to nerv.toml (CASE-NERV-320).
	wRetarget := postSettings(map[string]any{
		"deployment_tier": "hybrid-zones",
		"integrations": []map[string]any{{
			"name":                "github-nerv",
			"provider":            "github",
			"zone":                "secure",
			"repo":                "sayaya1090/nerv-v2",
			"auth_env":            "GITHUB_TOKEN",
			"sync_mode":           "envelope_only",
			"allow_outbound_push": true,
			"auto_pr":             true,
		}},
	})
	if wRetarget.Code != http.StatusOK {
		t.Fatalf("expected 200 updating connector repo as secure node manager, got %d: %s", wRetarget.Code, wRetarget.Body.String())
	}

	// 4. Disable allow_outbound_push + auto_pr cleanly.
	w2 := postSettings(map[string]any{
		"deployment_tier": "hybrid-zones",
		"integrations": []map[string]any{{
			"name":                "github-nerv",
			"provider":            "github",
			"zone":                "secure",
			"repo":                "sayaya1090/nerv",
			"auth_env":            "GITHUB_TOKEN",
			"sync_mode":           "envelope_only",
			"allow_outbound_push": false,
			"auto_pr":             false,
		}},
	})
	if w2.Code != http.StatusOK {
		t.Fatalf("expected 200 disabling allow_outbound_push+auto_pr, got %d: %s", w2.Code, w2.Body.String())
	}
	reloaded2, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	gh2 := reloaded2.Integrations["github-nerv"]
	if gh2.AllowOutboundPush || gh2.AutoPR {
		t.Fatalf("expected AllowOutboundPush=false & AutoPR=false persisted, got %+v", gh2)
	}
}
