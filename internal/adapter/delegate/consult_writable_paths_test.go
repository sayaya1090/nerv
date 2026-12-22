package delegate

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestProtectedHarnessRelPaths_AllRejectedAsConsultWritable(t *testing.T) {
	t.Parallel()
	for _, rel := range ProtectedHarnessRelPaths {
		if _, err := archetype.NormalizeConsultWritablePaths([]string{rel}); err == nil {
			t.Fatalf("ProtectedHarnessRelPaths entry %q must be rejected by NormalizeConsultWritablePaths", rel)
		}
	}
}

func TestResolveConsultWritableAbsPaths_RejectsSymlinkEscapeAndProtectedTarget(t *testing.T) {
	t.Parallel()
	outside := t.TempDir()
	work := t.TempDir()

	// Symlink escaping workdir must be rejected.
	escapeLink := filepath.Join(work, ".omc")
	if err := os.Symlink(outside, escapeLink); err != nil {
		t.Fatal(err)
	}
	if _, err := resolveConsultWritableAbsPaths(work, []string{".omc"}); err == nil {
		t.Fatal("expected symlink escape outside workdir to be rejected")
	}

	// Symlink pointing to a protected directory inside workdir must be rejected.
	if err := os.MkdirAll(filepath.Join(work, ".gemini"), 0o755); err != nil {
		t.Fatal(err)
	}
	protLink := filepath.Join(work, "memlink")
	if err := os.Symlink(filepath.Join(work, ".gemini"), protLink); err != nil {
		t.Fatal(err)
	}
	if _, err := resolveConsultWritableAbsPaths(work, []string{"memlink"}); err == nil {
		t.Fatal("expected symlink to protected .gemini directory to be rejected")
	}
}

func TestDarwinSeatbeltProfile_AllowsConsultWritableRelPathsOnly(t *testing.T) {
	t.Parallel()
	work := t.TempDir()
	realWork := evalOrAbs(work)
	omcPath := filepath.Join(realWork, ".omc")

	profile := buildDarwinSeatbeltProfile(realWork, t.TempDir(), t.TempDir(), os.TempDir(), nil, nil, SandboxSpec{
		Workdir:                 realWork,
		ReadOnlyWorkdir:         true,
		ConsultWritableRelPaths: []string{".omc"},
		Zone:                    zone.Secure,
	})
	if strings.Contains(profile, "(allow file-write* (subpath \""+realWork+"\"))") {
		t.Fatalf("read-only consult profile must NOT grant write access to entire workdir:\n%s", profile)
	}
	wantLiteral := `(allow file-write* (literal "` + omcPath + `"))`
	wantSubpath := `(allow file-write* (subpath "` + omcPath + `"))`
	if !strings.Contains(profile, wantLiteral) || !strings.Contains(profile, wantSubpath) {
		t.Fatalf("expected seatbelt profile to allow literal and subpath writes for %q, got:\n%s", omcPath, profile)
	}
}

func TestLinuxBwrapCommand_BindsConsultWritableRelPathsAfterReadOnlyWorkdir(t *testing.T) {
	t.Parallel()
	work := t.TempDir()
	realWork := evalOrAbs(work)
	omcPath := filepath.Join(realWork, ".omc")

	_, args, err := buildLinuxBwrapCommand("/usr/bin/bwrap", "/bin/echo", []string{"ok"}, realWork, t.TempDir(), t.TempDir(), nil, nil, SandboxSpec{
		Workdir:                 realWork,
		ReadOnlyWorkdir:         true,
		ConsultWritableRelPaths: []string{".omc"},
		Zone:                    zone.Secure,
	})
	if err != nil {
		t.Fatalf("buildLinuxBwrapCommand failed: %v", err)
	}
	joined := strings.Join(args, " ")
	roPart := "--ro-bind " + realWork + " " + realWork
	rwPart := "--bind " + omcPath + " " + omcPath
	roIdx := strings.Index(joined, roPart)
	rwIdx := strings.Index(joined, rwPart)
	if roIdx < 0 || rwIdx < 0 || rwIdx < roIdx {
		t.Fatalf("expected %q followed by %q in bwrap args, got: %s", roPart, rwPart, joined)
	}
}

func TestConsult_AllowsDeclaredWritablePathAndBlocksOtherMutations(t *testing.T) {
	t.Parallel()
	work := t.TempDir()
	if err := os.WriteFile(filepath.Join(work, "main.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Fake CLI binary that reads the target relative path from stdin prompt, writes to it inside Workdir, and prints JSON.
	binDir := t.TempDir()
	fakeBin := filepath.Join(binDir, "fake-opencode")
	script := `#!/bin/sh
set -e
target="$(cat)"
mkdir -p "$(dirname "$target")"
printf 'memory-entry\n' >> "$target"
printf '{"type":"text","part":{"text":"ok"}}\n'
`
	if err := os.WriteFile(fakeBin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	del := NewCLIDelegate(Config{
		Harness:          "opencode",
		BinaryOverride:   fakeBin,
		Zone:             zone.Secure,
		DisableOSSandbox: true,
		StateRoot:        t.TempDir(),
	})

	// 1. Writing inside allowed .omc path must succeed without ErrConsultMutatedTree.
	out, err := del.Consult(t.Context(), port.ConsultRequest{
		RunID:                   "consult-allow-omc",
		Workdir:                 work,
		Zone:                    zone.Secure,
		Prompt:                  ".omc/project-memory.md",
		ConsultWritableRelPaths: []string{".omc"},
	})
	if err != nil {
		t.Fatalf("expected consult writing to allowed .omc path to succeed, got err=%v (out=%+v)", err, out)
	}
	if _, statErr := os.Stat(filepath.Join(work, ".omc", "project-memory.md")); statErr != nil {
		t.Fatalf("expected .omc/project-memory.md to be written: %v", statErr)
	}

	// 2. Writing outside allowed .omc path must still trigger ErrConsultMutatedTree.
	_, err = del.Consult(t.Context(), port.ConsultRequest{
		RunID:                   "consult-block-other",
		Workdir:                 work,
		Zone:                    zone.Secure,
		Prompt:                  "unapproved.txt",
		ConsultWritableRelPaths: []string{".omc"},
	})
	if !errors.Is(err, ErrConsultMutatedTree) {
		t.Fatalf("expected ErrConsultMutatedTree when mutating unapproved file, got %v", err)
	}
}
