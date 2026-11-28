package config_test

import (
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
