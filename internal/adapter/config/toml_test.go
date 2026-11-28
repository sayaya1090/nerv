package config_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestLoadTOMLPreservesQuotedFragmentsAndAuthEnv(t *testing.T) {
	p := filepath.Join(t.TempDir(), "nerv.toml")
	raw := `# comment line
[endpoints.vpc-vertex]
zone = "secure"
base_url = "https://gateway.internal/v1#route-a" # trailing comment
approved_for_secure = true
auth_env = "NERV_VERTEX_TOKEN"
fallback_model = "gemini-3-flash"
`
	if err := os.WriteFile(p, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(p)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	ep, err := cfg.ResolveEndpoint("vpc-vertex")
	if err != nil {
		t.Fatal(err)
	}
	if ep.Zone != zone.Secure || !ep.ApprovedForSecure || ep.BaseURL != "https://gateway.internal/v1#route-a" || ep.AuthEnv != "NERV_VERTEX_TOKEN" || ep.FallbackModel != "gemini-3-flash" {
		t.Fatalf("unexpected parsed EndpointProfile: %+v", ep)
	}
}

func TestDeploymentTierValidationRejectsViolationsFailClosed(t *testing.T) {
	dir := t.TempDir()

	// 1. airgapped tier MUST reject any open endpoint or public domain!
	badAirgap := filepath.Join(dir, "bad-airgap.toml")
	_ = os.WriteFile(badAirgap, []byte(`
deployment_tier = "airgapped"
[endpoints.local-ollama]
zone = "secure"
base_url = "http://127.0.0.1:11434/v1"
approved_for_secure = true

[endpoints.public-cloud]
zone = "open"
base_url = "https://api.example.invalid"
approved_for_secure = false
`), 0o600)
	if _, err := config.Load(badAirgap); !errors.Is(err, config.ErrDeploymentTierViolation) {
		t.Fatalf("expected ErrDeploymentTierViolation for open endpoint under airgapped tier, got %v", err)
	}

	// 2. Valid airgapped tier passes cleanly.
	goodAirgap := filepath.Join(dir, "good-airgap.toml")
	_ = os.WriteFile(goodAirgap, []byte(`
deployment_tier = "airgapped"
[endpoints.local-ollama]
zone = "secure"
base_url = "http://127.0.0.1:11434/v1"
approved_for_secure = true
`), 0o600)
	cfg, err := config.Load(goodAirgap)
	if err != nil || cfg.DeploymentTier != config.TierAirgapped {
		t.Fatalf("expected valid airgapped config to load, got cfg=%+v err=%v", cfg, err)
	}

	// 3. Explicit hybrid-zones tier supports TOML array syntax for allowed_domains and rejects missing allowed_domains!
	badHybrid := filepath.Join(dir, "bad-hybrid.toml")
	_ = os.WriteFile(badHybrid, []byte(`
deployment_tier = "hybrid-zones"
[endpoints.public-cloud]
zone = "open"
base_url = "https://generativelanguage.googleapis.com"
approved_for_secure = false
`), 0o600)
	if _, err := config.Load(badHybrid); !errors.Is(err, config.ErrDeploymentTierViolation) {
		t.Fatalf("expected ErrDeploymentTierViolation when open endpoint omits allowed_domains under hybrid-zones, got %v", err)
	}

	goodHybrid := filepath.Join(dir, "good-hybrid.toml")
	_ = os.WriteFile(goodHybrid, []byte(`
deployment_tier = "hybrid-zones"
[endpoints.local-ollama]
zone = "secure"
base_url = "http://127.0.0.1:11434/v1"
approved_for_secure = true

[endpoints.public-cloud]
zone = "open"
base_url = "https://generativelanguage.googleapis.com"
allowed_domains = ["generativelanguage.googleapis.com", "docs.vendor.example"]
approved_for_secure = false
`), 0o600)
	hCfg, err := config.Load(goodHybrid)
	if err != nil {
		t.Fatalf("expected valid hybrid-zones config with array allowed_domains to load, got %v", err)
	}
	pubEP, _ := hCfg.ResolveEndpoint("public-cloud")
	if len(pubEP.AllowedDomains) != 2 || pubEP.AllowedDomains[0] != "generativelanguage.googleapis.com" {
		t.Fatalf("expected parsed array AllowedDomains, got %+v", pubEP.AllowedDomains)
	}
}
