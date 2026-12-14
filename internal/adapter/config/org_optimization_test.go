package config

import (
	"slices"
	"strings"
	"testing"
)

func TestLoadAndRoundTripOrgOptimizationAndModuleBoundaries(t *testing.T) {
	raw := `
[repos.example]
path = "/tmp/example-repo"
module_boundaries = [
  "internal/app",
  "internal/adapter",
  "internal/adapter/web"
]

[org_optimization]
window_days = 30
min_samples = 20
defer_cooldown_days = 14
`
	cfg, err := loadReader(strings.NewReader(raw), "test.toml")
	if err != nil {
		t.Fatalf("loadReader: %v", err)
	}
	if got := cfg.Repos["example"]; got != "/tmp/example-repo" {
		t.Fatalf("Repos[example] = %q, want /tmp/example-repo", got)
	}
	wantBounds := []string{"internal/app", "internal/adapter", "internal/adapter/web"}
	if got := cfg.RepoModuleBoundaries["example"]; !slices.Equal(got, wantBounds) {
		t.Fatalf("RepoModuleBoundaries[example] = %v, want %v", got, wantBounds)
	}
	if cfg.OrgOptimization.WindowDays != 30 || cfg.OrgOptimization.MinSamples != 20 || cfg.OrgOptimization.DeferCooldownDays != 14 {
		t.Fatalf("OrgOptimization = %+v, want {30 20 14}", cfg.OrgOptimization)
	}

	rt, err := ValidateRoundTrip(cfg)
	if err != nil {
		t.Fatalf("ValidateRoundTrip: %v", err)
	}
	if got := rt.RepoModuleBoundaries["example"]; !slices.Equal(got, wantBounds) {
		t.Fatalf("round-trip RepoModuleBoundaries = %v, want %v", got, wantBounds)
	}
	if rt.OrgOptimization != cfg.OrgOptimization {
		t.Fatalf("round-trip OrgOptimization = %+v, want %+v", rt.OrgOptimization, cfg.OrgOptimization)
	}
}
