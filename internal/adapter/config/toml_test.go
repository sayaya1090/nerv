package config_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/core/delivery"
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

	// 4. Explicit auth_mode parses known modes and rejects unknown auth_mode values.
	authCfgPath := filepath.Join(dir, "auth-mode.toml")
	_ = os.WriteFile(authCfgPath, []byte(`
deployment_tier = "hybrid-zones"
[endpoints.codex-local]
zone = "secure"
base_url = "http://127.0.0.1:2455/v1"
auth_mode = "codex_oauth"
approved_for_secure = true
`), 0o600)
	authCfg, err := config.Load(authCfgPath)
	if err != nil {
		t.Fatalf("expected auth_mode=codex_oauth to load, got %v", err)
	}
	cdxEP, _ := authCfg.ResolveEndpoint("codex-local")
	if cdxEP.AuthMode != "codex_oauth" {
		t.Fatalf("expected AuthMode=codex_oauth, got %q", cdxEP.AuthMode)
	}

	badAuthPath := filepath.Join(dir, "bad-auth-mode.toml")
	_ = os.WriteFile(badAuthPath, []byte(`
[endpoints.bad]
zone = "secure"
base_url = "http://127.0.0.1:2455/v1"
auth_mode = "magic_auto"
approved_for_secure = true
`), 0o600)
	if _, err := config.Load(badAuthPath); err == nil {
		t.Fatalf("expected unsupported auth_mode to fail loading")
	}

	// 5. Multi-model endpoint declaration and round-trip preservation via FormatTOML / ValidateRoundTrip.
	multiModelPath := filepath.Join(dir, "multi-model.toml")
	_ = os.WriteFile(multiModelPath, []byte(`
deployment_tier = "hybrid-zones"
[endpoints.corp-gateway]
zone = "secure"
base_url = "https://gateway.corp.internal/v1"
harnesses = ["codex", "opencode", "claude"]
fallback_model = "gpt-5.4"
approved_for_secure = true

[endpoints.corp-gateway.models."qwen3-coder:30b"]
modalities = ["text"]

[endpoints.corp-gateway.models."gpt-5.4"]
modalities = ["text", "multimodal"]
`), 0o600)
	mmCfg, err := config.Load(multiModelPath)
	if err != nil {
		t.Fatalf("expected multi-model endpoint config to load, got %v", err)
	}
	rtCfg, err := config.ValidateRoundTrip(mmCfg)
	if err != nil {
		t.Fatalf("expected ValidateRoundTrip on multi-model config to succeed, got %v", err)
	}
	gwEP, err := rtCfg.ResolveEndpoint("corp-gateway")
	if err != nil {
		t.Fatal(err)
	}
	declared := gwEP.DeclaredModels()
	if len(declared) != 2 || declared[0].Name != "gpt-5.4" || declared[1].Name != "qwen3-coder:30b" {
		t.Fatalf("expected fallback_model gpt-5.4 first followed by qwen3-coder:30b, got %+v", declared)
	}
	if _, ok := gwEP.ResolveModel("qwen3-coder:30b"); !ok {
		t.Fatal("expected qwen3-coder:30b to resolve on corp-gateway")
	}
}

func TestProjectReportPolicyRoundTrip(t *testing.T) {
	file := filepath.Join(t.TempDir(), "nerv.toml")
	p := delivery.Project{ProjectID: "p", RepoID: "repo", DeploymentMode: "record", Milestones: []delivery.ProjectMilestoneSpec{
		{MilestoneID: "m", Mode: "ci_auto", Workflow: "ci", Report: "tests.json", Platforms: map[string]string{"mac": "bench"},
			Required: []delivery.TestRequirement{{ID: "wake", Platforms: []string{"mac"}, PR: 32, Requirement: "AB-3"}}},
	}}
	if err := config.SaveAtomic(file, &config.Config{Projects: map[string]delivery.Project{"p": p}}); err != nil {
		t.Fatal(err)
	}
	got, err := config.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	rules := got.Projects["p"].Milestones[0].Required
	if len(rules) != 1 || rules[0].ID != "wake" || rules[0].PR != 32 || rules[0].Requirement != "AB-3" || len(rules[0].Platforms) != 1 || rules[0].Platforms[0] != "mac" {
		t.Fatal(rules)
	}
}

func TestEndpointModelTokenLimitRoundTrip(t *testing.T) {
	p := filepath.Join(t.TempDir(), "nerv.toml")
	const model = "[endpoints.gateway]\nzone = \"secure\"\nbase_url = \"http://localhost:11434\"\napproved_for_secure = true\n[endpoints.gateway.models.\"local/qwen\"]\n"
	for _, limits := range []string{"context_tokens = 32768\noutput_tokens = 4096", "context_tokens = 4096", "context_tokens = 8000\noutput_tokens = 8100"} {
		if err := os.WriteFile(p, []byte(model+limits), 0600); err != nil {
			t.Fatal(err)
		}
		cfg, err := config.Load(p)
		if limits != "context_tokens = 32768\noutput_tokens = 4096" {
			if err == nil {
				t.Fatalf("accepted invalid limits %q", limits)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		cfg, err = config.ValidateRoundTrip(cfg)
		if err != nil {
			t.Fatal(err)
		}
		got, ok := cfg.Endpoints["gateway"].ResolveModel("local/qwen")
		if !ok || got.ContextTokens != 32768 || got.OutputTokens != 4096 {
			t.Fatalf("wrong model limits %+v", got)
		}
	}
}

func TestProjectVerificationOwnerRoundTrip(t *testing.T) {
	file := filepath.Join(t.TempDir(), "nerv.toml")
	p := delivery.Project{ProjectID: "p", RepoID: "repo", VerificationInstructions: "cargo test", VerificationRunners: []string{"cargo-test"}, Milestones: []delivery.ProjectMilestoneSpec{
		{MilestoneID: "first", Mode: "agent_auto", OwnerSeat: "qa-a"},
		{MilestoneID: "second", Mode: "agent_auto", OwnerSeat: "qa-b"},
		{MilestoneID: "legacy", Mode: "agent_auto"},
		{MilestoneID: "manual", Mode: "manual", OwnerSeat: "ignored"},
	}}
	if err := config.SaveAtomic(file, &config.Config{Projects: map[string]delivery.Project{"p": p}}); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	if ids := cfg.Projects["p"].VerificationRunners; len(ids) != 1 || ids[0] != "cargo-test" {
		t.Fatalf("verification runners = %v", ids)
	}
	if cfg.Projects["p"].VerificationInstructions != "cargo test" {
		t.Fatal("lost verification instructions")
	}
	for i, want := range []string{"qa-a", "qa-b", "", ""} {
		if got := cfg.Projects["p"].Milestones[i].OwnerSeat; got != want {
			t.Errorf("%d = %q, want %q", i, got, want)
		}
	}
}

func TestReleasePolicyRoundTrip(t *testing.T) {
	file := filepath.Join(t.TempDir(), "nerv.toml")
	stage := delivery.Project{
		VerificationInstructions: "Run smoke checks",
		BackMergeSettings:        delivery.BackMergeSettings{BackMergeVerification: "nerv_ci", BackMergeMode: "actions", PRUsage: "allowed", BackMergeMethod: "merge", BackMergeWorkflow: "sync.yml", BackMergeCI: "verify.yml", BackMergeCheck: "quality-check"},
		ProjectID:                "live", RepoID: "shop", DeploymentMode: "record", Policy: &delivery.ReleasePolicy{Repo: "acme/shop", Publication: &delivery.PublicationPolicy{
			Method: "git_push", Verifier: "actions_commit", EvidenceHost: "git.example.org", Guidance: "Check origin", Target: "acme/site", SSHHost: "github.com", Branch: "www", Workflow: "pages", PublishStep: "게시", Labels: []string{"runner"}, CommitFormat: "site {sha}",
		}}, Milestones: []delivery.ProjectMilestoneSpec{{MilestoneID: delivery.IndependentDeploymentID, Mode: "agent_auto"}}}
	if err := config.SaveAtomic(file, &config.Config{Projects: map[string]delivery.Project{"live": stage}}); err != nil {
		t.Fatal(err)
	}
	got, err := config.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	saved := got.Projects["live"]
	if saved.BackMergeSettings != stage.BackMergeSettings || saved.VerificationInstructions != stage.VerificationInstructions {
		t.Fatal("lost project settings", saved)
	}
	policy := saved.Policy
	if policy == nil || policy.Publication == nil || policy.Publication.Method != "git_push" || policy.Publication.EvidenceHost != "git.example.org" || policy.Publication.Verifier != "actions_commit" || policy.Publication.Guidance != "Check origin" || policy.Publication.PublishStep != "게시" || policy.Publication.CommitFormat != "site {sha}" || policy.Repo != "acme/shop" {
		t.Fatal(policy)
	}
}

func TestOpenCodexSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.toml")
	const raw = `deployment_tier="hybrid-zones"
[endpoints.research]
zone="open"
harnesses=["codex"]
auth_mode="open_codex_chatgpt"
allowed_domains=["chatgpt.com"]
`
	for _, extra := range []string{"", "auth_env=\"OPENAI_API_KEY\"", "base_url=\"https://example.invalid\"", "approved_for_secure=true"} {
		if err := os.WriteFile(path, []byte(raw+extra), 0600); err != nil {
			t.Fatal(err)
		}
		cfg, err := config.Load(path)
		if extra != "" {
			if err == nil {
				t.Fatal("mixed credentials accepted")
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if err := config.SaveAtomic(path, cfg); err != nil {
			t.Fatal(err)
		}
		cfg, err = config.Load(path)
		if err != nil || cfg.Endpoints["research"].AuthMode != zone.AuthModeOpenCodex {
			t.Fatalf("roundtrip %v", err)
		}
	}
}
