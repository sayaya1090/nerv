package delegate

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestParseAntigravityModelsOutput(t *testing.T) {
	raw := "Fetching available models...\n" +
		"gemini-4-neon-high\tGemini Neon (High)\n" +
		"gemini-4-carbon-medium\tGemini Carbon (Medium)\n" +
		"claude-opus-5-5-high\tClaude Opus 5.5 (High)\n"
	got := parseAntigravityModelsOutput(raw)
	want := []string{"Gemini Neon (High)", "Gemini Carbon (Medium)", "Claude Opus 5.5 (High)"}
	if !slices.Equal(got, want) {
		t.Fatalf("parseAntigravityModelsOutput() = %v, want %v", got, want)
	}
}

func TestFallbackAntigravityModels(t *testing.T) {
	gotEmpty := fallbackAntigravityModels(magiPluginStoreSnapshot{})
	if !slices.Equal(gotEmpty, []string{"antigravity-default"}) {
		t.Fatalf("empty snapshot fallback = %v, want [antigravity-default]", gotEmpty)
	}

	gotSnap := fallbackAntigravityModels(magiPluginStoreSnapshot{
		ProviderModels: []string{"Gemini Neon (High)"},
		LearnedWindows: map[string]any{
			"Gemini Carbon (Medium)": 1000000,
			"Gemini Neon (High)":     1000000,
		},
	})
	wantSnap := []string{"Gemini Neon (High)", "Gemini Carbon (Medium)"}
	if !slices.Equal(gotSnap, wantSnap) {
		t.Fatalf("snapshot fallback = %v, want %v", gotSnap, wantSnap)
	}
}

func TestDiscoverAntigravityModelsFallsBackWhenAgyCLIFails(t *testing.T) {
	binDir := t.TempDir()
	fakeAgy := filepath.Join(binDir, "agy")
	if err := os.WriteFile(fakeAgy, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatalf("write fake agy: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	got := discoverAntigravityModels(context.Background(), magiPluginStoreSnapshot{})
	if !slices.Equal(got, []string{"antigravity-default"}) {
		t.Fatalf("discoverAntigravityModels() = %v, want [antigravity-default]", got)
	}
}

func TestParseMagiModelSelectionAntigravityAliases(t *testing.T) {
	cases := []struct {
		raw      string
		wantProv string
		wantMod  string
	}{
		{"antigravity", "antigravity", ""},
		{"agy", "antigravity", ""},
		{"antigravity-default", "antigravity", ""},
		{"antigravity/antigravity-default", "antigravity", ""},
		{"agy/antigravity-default", "antigravity", ""},
		{"agy/Gemini Neon (High)", "antigravity", "Gemini Neon (High)"},
		{"antigravity/Gemini Neon (High)", "antigravity", "Gemini Neon (High)"},
	}
	for _, tc := range cases {
		prov, mod := parseMagiModelSelection(tc.raw)
		if prov != tc.wantProv || mod != tc.wantMod {
			t.Errorf("parseMagiModelSelection(%q) = (%q, %q), want (%q, %q)", tc.raw, prov, mod, tc.wantProv, tc.wantMod)
		}
	}
}
