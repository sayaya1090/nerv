package config

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestSaveAtomicAndLoadScriptMilestoneRoundTrip(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "nerv.toml")
	orig := &Config{
		Endpoints:    map[string]zone.EndpointProfile{},
		Repos:        map[string]string{"nerv": "/tmp/nerv"},
		Delegates:    map[string]DelegateProfile{},
		Judges:       map[zone.Zone]JudgeProfile{},
		Integrations: map[string]IntegrationProfile{},
		Vaults:       map[string]VaultProfile{},
		Projects: map[string]delivery.Project{
			"nerv-post-prod": {
				ProjectID:          "nerv-post-prod",
				Name:               "nerv-post-prod",
				Zone:               zone.Secure,
				RepoID:             "nerv",
				DefaultEnvironment: delivery.EnvPostRelease,
				DefaultStrategy:    delivery.StrategyRolling,
				MilestoneSource:    delivery.MilestoneSourceProjectConfig,
				Milestones: []delivery.ProjectMilestoneSpec{
					{
						MilestoneID: "post-prod-self-deploy",
						Title:       "로컬 main pull · 빌드 · 독립 재시작",
						Mode:        "script",
						Script:      "scripts/nerv-self-deploy.sh",
						ScriptArgs:  []string{"run", "--dry-run"},
						Detached:    true,
						Labels:      []string{"인프라", "자동화"},
					},
				},
			},
		},
	}

	if err := SaveAtomic(cfgPath, orig); err != nil {
		t.Fatalf("SaveAtomic failed: %v", err)
	}
	loaded, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	pr, ok := loaded.Projects["nerv-post-prod"]
	if !ok {
		t.Fatalf("expected project nerv-post-prod in loaded config")
	}
	if len(pr.Milestones) != 1 {
		t.Fatalf("expected 1 milestone, got %d", len(pr.Milestones))
	}
	ms := pr.Milestones[0]
	if ms.Mode != "script" || ms.Script != "scripts/nerv-self-deploy.sh" || !ms.Detached {
		t.Fatalf("script milestone fields lost in round-trip: %+v", ms)
	}
	if !slices.Equal(ms.ScriptArgs, []string{"run", "--dry-run"}) {
		t.Fatalf("script_args lost in round-trip: got %v", ms.ScriptArgs)
	}
}
