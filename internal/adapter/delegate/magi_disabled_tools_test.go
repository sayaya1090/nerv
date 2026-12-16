package delegate

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"

	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestPrepareMagiRuntimeWithOptions_DisabledToolsByZoneAndMode(t *testing.T) {
	t.Parallel()
	ep := zone.EndpointProfile{Name: "local", Zone: zone.Open, BaseURL: "http://127.0.0.1:11434/v1"}

	// 1. Open zone write turn: base disabled tools only.
	sbOpenWrite := t.TempDir()
	_, _, _, err := PrepareMagiRuntimeWithOptions(sbOpenWrite, zone.Open, ep, true, false, "", "", []string{"-p", "-", "-permission", "allow"}, nil)
	if err != nil {
		t.Fatalf("PrepareMagiRuntimeWithOptions(open write): %v", err)
	}
	rawOpenWrite, err := os.ReadFile(filepath.Join(sbOpenWrite, ".magi-cfg", "config.toml"))
	if err != nil {
		t.Fatalf("read open write config.toml: %v", err)
	}
	cfgOpenWrite := string(rawOpenWrite)
	wantOpenWrite := `disabled_tools = ["todowrite", "schedule", "label", "mermaid"]`
	if !strings.Contains(cfgOpenWrite, wantOpenWrite) {
		t.Fatalf("expected %s in open write config.toml, got:\n%s", wantOpenWrite, cfgOpenWrite)
	}
	for _, mustKeep := range []string{`"read"`, `"write"`, `"edit"`, `"bash"`, `"ask_user"`, `"webfetch"`, `"websearch"`} {
		if strings.Contains(cfgOpenWrite, mustKeep) {
			t.Fatalf("did not expect %s to be disabled in open write turn:\n%s", mustKeep, cfgOpenWrite)
		}
	}

	// 2. Secure zone write turn: base + webfetch + websearch (keeps write/edit/multiedit/coding_task).
	sbSecWrite := t.TempDir()
	_, _, _, err = PrepareMagiRuntimeWithOptions(sbSecWrite, zone.Secure, ep, true, false, "", "", []string{"-p", "-", "-permission", "allow"}, nil)
	if err != nil {
		t.Fatalf("PrepareMagiRuntimeWithOptions(secure write): %v", err)
	}
	rawSecWrite, err := os.ReadFile(filepath.Join(sbSecWrite, ".magi-cfg", "config.toml"))
	if err != nil {
		t.Fatalf("read secure write config.toml: %v", err)
	}
	cfgSecWrite := string(rawSecWrite)
	wantSecWrite := `disabled_tools = ["todowrite", "schedule", "label", "mermaid", "webfetch", "websearch"]`
	if !strings.Contains(cfgSecWrite, wantSecWrite) {
		t.Fatalf("expected %s in secure write config.toml, got:\n%s", wantSecWrite, cfgSecWrite)
	}

	// 3. Secure zone read-only consult turn: base + write/edit/multiedit/coding_task/ask_user + webfetch/websearch.
	sbSecConsult := t.TempDir()
	_, _, _, err = PrepareMagiRuntimeWithOptions(sbSecConsult, zone.Secure, ep, true, false, "", "", []string{"-p", "-", "-permission", "deny"}, nil)
	if err != nil {
		t.Fatalf("PrepareMagiRuntimeWithOptions(secure consult): %v", err)
	}
	rawSecConsult, err := os.ReadFile(filepath.Join(sbSecConsult, ".magi-cfg", "config.toml"))
	if err != nil {
		t.Fatalf("read secure consult config.toml: %v", err)
	}
	cfgSecConsult := string(rawSecConsult)
	wantSecConsult := `disabled_tools = ["todowrite", "schedule", "label", "mermaid", "write", "edit", "multiedit", "coding_task", "ask_user", "webfetch", "websearch"]`
	if !strings.Contains(cfgSecConsult, wantSecConsult) {
		t.Fatalf("expected %s in secure consult config.toml, got:\n%s", wantSecConsult, cfgSecConsult)
	}
}

func TestBuildMagiSandboxConfigTOML_MergesExistingDisabledToolsWithoutDuplicateKeys(t *testing.T) {
	t.Parallel()
	// Single-line existing disabled_tools with case-insensitive duplicate ("TodoWrite").
	baseSingle := "model = \"m1\"\ndisabled_tools = [\"custom_tool\", \"TodoWrite\"]\nbase_url = \"http://localhost:11434/v1\"\n"
	outSingle := buildMagiSandboxConfigTOMLWithOptions(baseSingle, false, false, false, "", "", nervMagiDisabledTools(zone.Open, false))
	if strings.Count(outSingle, "disabled_tools =") != 1 {
		t.Fatalf("expected exactly one disabled_tools key, got:\n%s", outSingle)
	}
	wantSingle := `disabled_tools = ["custom_tool", "TodoWrite", "schedule", "label", "mermaid"]`
	if !strings.Contains(outSingle, wantSingle) {
		t.Fatalf("expected merged single-line %s, got:\n%s", wantSingle, outSingle)
	}

	// Multi-line existing disabled_tools with inline comment.
	baseMulti := "disabled_tools = [\n  \"custom_multi\", # user disabled\n  \"SCHEDULE\",\n]\nmodel = \"m2\"\n"
	outMulti := buildMagiSandboxConfigTOMLWithOptions(baseMulti, false, false, false, "", "", nervMagiDisabledTools(zone.Secure, false))
	if strings.Count(outMulti, "disabled_tools =") != 1 {
		t.Fatalf("expected exactly one disabled_tools key for multi-line merge, got:\n%s", outMulti)
	}
	wantMulti := `disabled_tools = ["custom_multi", "SCHEDULE", "todowrite", "label", "mermaid", "webfetch", "websearch"]`
	if !strings.Contains(outMulti, wantMulti) {
		t.Fatalf("expected merged multi-line %s, got:\n%s", wantMulti, outMulti)
	}
	if !strings.Contains(outMulti, `model = "m2"`) {
		t.Fatalf("expected remaining host config keys preserved, got:\n%s", outMulti)
	}

	// Multi-line array with literal single-quoted strings, bracket inside comment, and case-insensitive duplicate.
	baseTricky := "disabled_tools = [\n  'custom_literal', # keep ] inside comment\n  \"TodoWrite\",\n]\nmodel = \"m3\"\n"
	outTricky := buildMagiSandboxConfigTOMLWithOptions(baseTricky, false, false, false, "", "", nervMagiDisabledTools(zone.Open, false))
	var parsed struct {
		DisabledTools []string `toml:"disabled_tools"`
		Model         string   `toml:"model"`
	}
	if err := toml.Unmarshal([]byte(outTricky), &parsed); err != nil {
		t.Fatalf("merged TOML must unmarshal cleanly, err=%v\n%s", err, outTricky)
	}
	wantTricky := []string{"custom_literal", "TodoWrite", "schedule", "label", "mermaid"}
	if !slices.Equal(parsed.DisabledTools, wantTricky) {
		t.Fatalf("parsed disabled_tools = %v, want %v\n%s", parsed.DisabledTools, wantTricky, outTricky)
	}
	if parsed.Model != "m3" {
		t.Fatalf("expected model=m3 preserved, got %q", parsed.Model)
	}
}

func TestNervMagiDisabledToolsPolicyMatrix(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		zone     zone.Zone
		readOnly bool
		want     []string
	}{
		{
			name:     "open write",
			zone:     zone.Open,
			readOnly: false,
			want:     []string{"todowrite", "schedule", "label", "mermaid"},
		},
		{
			name:     "open read-only consult",
			zone:     zone.Open,
			readOnly: true,
			want:     []string{"todowrite", "schedule", "label", "mermaid", "write", "edit", "multiedit", "coding_task", "ask_user"},
		},
		{
			name:     "secure write",
			zone:     zone.Secure,
			readOnly: false,
			want:     []string{"todowrite", "schedule", "label", "mermaid", "webfetch", "websearch"},
		},
		{
			name:     "secure read-only consult",
			zone:     zone.Secure,
			readOnly: true,
			want:     []string{"todowrite", "schedule", "label", "mermaid", "write", "edit", "multiedit", "coding_task", "ask_user", "webfetch", "websearch"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := nervMagiDisabledTools(tc.zone, tc.readOnly)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("nervMagiDisabledTools(%q, %v) = %v, want %v", tc.zone, tc.readOnly, got, tc.want)
			}
		})
	}
}

func TestBuildMagiSandboxConfigTOML_DisableCouncilStripsCommentedAndSubSections(t *testing.T) {
	t.Parallel()
	base := `
model = "claude-sonnet"

[ council ] # host council enabled
enabled = true
quorum = 2

[[council.members]]
name = "melchior"
model = "claude"

[council.chair]
model = "gpt-5"

[other]
keep = true
`
	// 1. Read-only consult (disableCouncil=true): strips [council] + subsections and emits clean [council] enabled = false + ask_user disabled.
	consultOut := buildMagiSandboxConfigTOMLWithOptions(base, false, true, false, "", "", nervMagiDisabledTools(zone.Secure, true))
	var consultDoc struct {
		DisabledTools []string `toml:"disabled_tools"`
		Council       struct {
			Enabled bool `toml:"enabled"`
			Members []struct {
				Name string `toml:"name"`
			} `toml:"members"`
		} `toml:"council"`
		Other struct {
			Keep bool `toml:"keep"`
		} `toml:"other"`
	}
	if err := toml.Unmarshal([]byte(consultOut), &consultDoc); err != nil {
		t.Fatalf("consult config.toml must parse cleanly: %v\n%s", err, consultOut)
	}
	if consultDoc.Council.Enabled {
		t.Fatalf("expected council.enabled=false in consult mode, got true:\n%s", consultOut)
	}
	if len(consultDoc.Council.Members) != 0 {
		t.Fatalf("expected council subsections stripped in consult mode, got %v:\n%s", consultDoc.Council.Members, consultOut)
	}
	if !consultDoc.Other.Keep {
		t.Fatalf("expected unrelated [other] section preserved:\n%s", consultOut)
	}
	if !slices.Contains(consultDoc.DisabledTools, "ask_user") {
		t.Fatalf("expected ask_user disabled in consult mode, got %v", consultDoc.DisabledTools)
	}

	// 2. Write / Execute mode (disableCouncil=false): preserves host council & keeps ask_user enabled.
	writeOut := buildMagiSandboxConfigTOMLWithOptions(base, false, false, false, "", "", nervMagiDisabledTools(zone.Secure, false))
	var writeDoc struct {
		DisabledTools []string `toml:"disabled_tools"`
		Council       struct {
			Enabled bool `toml:"enabled"`
			Members []struct {
				Name string `toml:"name"`
			} `toml:"members"`
		} `toml:"council"`
	}
	if err := toml.Unmarshal([]byte(writeOut), &writeDoc); err != nil {
		t.Fatalf("write config.toml must parse cleanly: %v\n%s", err, writeOut)
	}
	if !writeDoc.Council.Enabled || len(writeDoc.Council.Members) != 1 {
		t.Fatalf("expected host council preserved in write mode, got enabled=%v members=%v\n%s", writeDoc.Council.Enabled, writeDoc.Council.Members, writeOut)
	}
	if slices.Contains(writeDoc.DisabledTools, "ask_user") {
		t.Fatalf("did not expect ask_user disabled in write mode, got %v", writeDoc.DisabledTools)
	}
}

func TestPrepareMagiRuntimeForMode_ExplicitReadOnlyDisablesCouncilAndAskUserWithoutPermissionDenyFlag(t *testing.T) {
	t.Parallel()
	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, BaseURL: "http://127.0.0.1:11434/v1"}
	sb := t.TempDir()
	// Even when argv does not include `-permission deny` (e.g., rewritten resident args), readOnly=true must enforce consult mode.
	_, env, _, err := PrepareMagiRuntimeForMode(sb, zone.Secure, ep, true, false, true, "", "", []string{"-daemon", "-client-owned"}, nil)
	if err != nil {
		t.Fatalf("PrepareMagiRuntimeForMode: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(sb, ".magi-cfg", "config.toml"))
	if err != nil {
		t.Fatalf("read config.toml: %v", err)
	}
	cfg := string(raw)
	if !strings.Contains(cfg, "[council]\nenabled = false") {
		t.Fatalf("expected [council] enabled = false in config.toml, got:\n%s", cfg)
	}
	if !strings.Contains(cfg, `"ask_user"`) {
		t.Fatalf("expected ask_user in disabled_tools, got:\n%s", cfg)
	}
	if !slices.Contains(env, "MAGI_WORKFLOW=false") {
		t.Fatalf("expected MAGI_WORKFLOW=false in env, got %v", env)
	}
}
