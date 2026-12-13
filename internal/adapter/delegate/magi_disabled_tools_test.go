package delegate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestPrepareMagiRuntimeWithOptions_DisabledToolsByZoneAndMode(t *testing.T) {
	ep := zone.EndpointProfile{Name: "local", Zone: zone.Open, BaseURL: "http://127.0.0.1:11434/v1"}

	// Open write turns clear any restrictions left in a previously generated config.
	sbOpenWrite := t.TempDir()
	configDir := filepath.Join(sbOpenWrite, ".magi-cfg")
	if err := os.Mkdir(configDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(configDir, "config.toml"), []byte(`disabled_tools = ["todowrite"]`), 0600); err != nil {
		t.Fatal(err)
	}
	_, _, _, err := PrepareMagiRuntimeWithOptions(sbOpenWrite, zone.Open, ep, true, false, "", "", []string{"-p", "-", "-permission", "allow"}, nil)
	if err != nil {
		t.Fatalf("PrepareMagiRuntimeWithOptions(open write): %v", err)
	}
	rawOpenWrite, err := os.ReadFile(filepath.Join(sbOpenWrite, ".magi-cfg", "config.toml"))
	if err != nil {
		t.Fatalf("read open write config.toml: %v", err)
	}
	cfgOpenWrite := string(rawOpenWrite)
	if strings.Contains(cfgOpenWrite, "disabled_tools") {
		t.Fatalf("unexpected tool restrictions in open write config: %s", cfgOpenWrite)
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
	wantSecWrite := `disabled_tools = ["webfetch", "websearch"]`
	if !strings.Contains(cfgSecWrite, wantSecWrite) {
		t.Fatalf("expected %s in secure write config.toml, got:\n%s", wantSecWrite, cfgSecWrite)
	}

	// 3. Secure zone read-only consult turn: base + write/edit/multiedit/coding_task + webfetch/websearch.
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
	wantSecConsult := `disabled_tools = ["write", "edit", "multiedit", "coding_task", "webfetch", "websearch"]`
	if !strings.Contains(cfgSecConsult, wantSecConsult) {
		t.Fatalf("expected %s in secure consult config.toml, got:\n%s", wantSecConsult, cfgSecConsult)
	}
}

func TestBuildMagiSandboxConfigTOML_MergesExistingDisabledToolsWithoutDuplicateKeys(t *testing.T) {
	// Single-line existing disabled_tools with case-insensitive duplicate ("TodoWrite").
	baseSingle := "model = \"m1\"\ndisabled_tools = [\"custom_tool\", \"TodoWrite\"]\nbase_url = \"http://localhost:11434/v1\"\n"
	outSingle := buildMagiSandboxConfigTOMLWithOptions(baseSingle, false, false, false, "", "", nervMagiDisabledTools(zone.Open, false))
	if strings.Count(outSingle, "disabled_tools =") != 1 {
		t.Fatalf("expected exactly one disabled_tools key, got:\n%s", outSingle)
	}
	wantSingle := `disabled_tools = ["custom_tool", "TodoWrite"]`
	if !strings.Contains(outSingle, wantSingle) {
		t.Fatalf("expected merged single-line %s, got:\n%s", wantSingle, outSingle)
	}

	// Multi-line existing disabled_tools with inline comment.
	baseMulti := "disabled_tools = [\n  \"custom_multi\", # user disabled\n  \"SCHEDULE\",\n]\nmodel = \"m2\"\n"
	outMulti := buildMagiSandboxConfigTOMLWithOptions(baseMulti, false, false, false, "", "", nervMagiDisabledTools(zone.Secure, false))
	if strings.Count(outMulti, "disabled_tools =") != 1 {
		t.Fatalf("expected exactly one disabled_tools key for multi-line merge, got:\n%s", outMulti)
	}
	wantMulti := `disabled_tools = ["custom_multi", "SCHEDULE", "webfetch", "websearch"]`
	if !strings.Contains(outMulti, wantMulti) {
		t.Fatalf("expected merged multi-line %s, got:\n%s", wantMulti, outMulti)
	}
	if !strings.Contains(outMulti, `model = "m2"`) {
		t.Fatalf("expected remaining host config keys preserved, got:\n%s", outMulti)
	}
}
