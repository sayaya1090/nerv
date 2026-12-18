package delegate

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStagedSessionInstructionsDigest_TracksChangesPerHarness(t *testing.T) {
	t.Parallel()

	cases := []struct {
		harness string
		relPath string
	}{
		{harness: "claude", relPath: filepath.Join(".claude", "CLAUDE.md")},
		{harness: "agy", relPath: filepath.Join(".gemini", "GEMINI.md")},
		{harness: "codex", relPath: filepath.Join(".codex", "AGENTS.md")},
		{harness: "opencode", relPath: filepath.Join(".config", "opencode", "AGENTS.md")},
	}

	for _, tc := range cases {
		t.Run(tc.harness, func(t *testing.T) {
			home := t.TempDir()
			if d := stagedSessionInstructionsDigest(home, tc.harness); d != "" {
				t.Fatalf("expected empty digest before staging, got %q", d)
			}
			p := filepath.Join(home, tc.relPath)
			if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte("<!-- nerv-seat-instructions -->\nv1\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			d1 := stagedSessionInstructionsDigest(home, tc.harness)
			if d1 == "" {
				t.Fatal("expected non-empty digest for v1")
			}
			if err := os.WriteFile(p, []byte("<!-- nerv-seat-instructions -->\nv2\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			d2 := stagedSessionInstructionsDigest(home, tc.harness)
			if d2 == "" || d2 == d1 {
				t.Fatalf("expected digest to change on update: d1=%q d2=%q", d1, d2)
			}
			if err := os.Remove(p); err != nil {
				t.Fatal(err)
			}
			if d3 := stagedSessionInstructionsDigest(home, tc.harness); d3 != "" {
				t.Fatalf("expected empty digest after removal, got %q", d3)
			}
		})
	}

	// Unsupported fallback harness (`magi`) returns empty digest.
	if d := stagedSessionInstructionsDigest(t.TempDir(), "magi"); d != "" {
		t.Fatalf("expected empty digest for magi fallback, got %q", d)
	}
}
