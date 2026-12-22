package archetype

import (
	"errors"
	"slices"
	"testing"
)

func TestNormalizeConsultWritablePaths_ValidAndDeduplicated(t *testing.T) {
	t.Parallel()
	got, err := NormalizeConsultWritablePaths([]string{" .omc ", ".omc/", "cache/agent-notes", "cache\\agent-notes", ""})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []string{".omc", "cache/agent-notes"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestNormalizeConsultWritablePaths_RejectsUnsafeAndProtectedPaths(t *testing.T) {
	t.Parallel()
	cases := []string{
		"/etc/passwd",
		"~/.omc",
		"C:/temp",
		".",
		"..",
		"../outside",
		".omc/../../outside",
		".omc/*",
		".git",
		".git/hooks",
		".github",
		".github/workflows",
		"AGENTS.md",
		"CLAUDE.md",
		"GEMINI.md",
		"gemini.md",
		".claude",
		".claude/memory",
		".codex",
		".gemini",
		".opencode",
		".agents",
		".nerv",
		"nerv.toml",
		"opencode.json",
		"opencode.jsonc",
		"subdir/.git",
		"subdir/GEMINI.md",
		"bad\x00path",
	}
	for _, raw := range cases {
		if got, err := NormalizeConsultWritablePaths([]string{raw}); err == nil {
			t.Errorf("expected error for %q, but got %v", raw, got)
		} else if !errors.Is(err, ErrInvalidConsultWritablePath) {
			t.Errorf("expected ErrInvalidConsultWritablePath for %q, got %v", raw, err)
		}
	}
}
