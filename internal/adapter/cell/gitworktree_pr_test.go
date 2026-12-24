package cell

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestNormalizeGitRemoteSlug(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"https://github.com/sayaya1090/nerv.git":          "sayaya1090/nerv",
		"https://github.com/sayaya1090/nerv":              "sayaya1090/nerv",
		"git@github.com:sayaya1090/nerv.git":              "sayaya1090/nerv",
		"ssh://git@gitlab.internal:2222/team/sub/app.git": "team/sub/app",
	}
	for raw, want := range cases {
		if got := normalizeGitRemoteSlug(raw); got != want {
			t.Errorf("normalizeGitRemoteSlug(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestPushWorkBranchPushesToBareOriginAndRejectsNonNervBranch(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tmp := t.TempDir()
	bare := filepath.Join(tmp, "origin.git")
	repo := filepath.Join(tmp, "repo")
	cells := filepath.Join(tmp, "cells")

	runGit := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	if err := os.MkdirAll(bare, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(bare, "init", "--bare")
	runGit(repo, "init", "-b", "main")
	runGit(repo, "config", "user.email", "test@local.invalid")
	runGit(repo, "config", "user.name", "Test")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(repo, "add", ".")
	runGit(repo, "commit", "-m", "init")
	runGit(repo, "remote", "add", "origin", bare)
	runGit(repo, "push", "-u", "origin", "main")

	prov, err := NewGitWorktreeProvider(repo, cells)
	if err != nil {
		t.Fatal(err)
	}
	wc, err := prov.CreateWorkCell(ctx, "CASE-99", "case_solve", zone.Secure, "main")
	if err != nil {
		t.Fatal(err)
	}
	defer prov.Cleanup(ctx, wc)

	if err := os.WriteFile(filepath.Join(wc.Path, "feature.txt"), []byte("pr workflow\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	committed, changed, err := prov.CommitWorkCell(ctx, wc, "nerv(CASE-99): feature")
	if err != nil || !changed {
		t.Fatalf("CommitWorkCell failed: changed=%v err=%v", changed, err)
	}

	if err := prov.PushWorkBranch(ctx, committed, "main", ""); err == nil {
		t.Fatalf("expected non-nerv remote branch push to be rejected")
	}
	if err := prov.PushWorkBranch(ctx, committed, "nerv/case-99", ""); err != nil {
		t.Fatalf("PushWorkBranch failed: %v", err)
	}
	gotSHA := runGit(bare, "rev-parse", "refs/heads/nerv/case-99")
	if gotSHA != committed.HeadSHA {
		t.Fatalf("remote branch SHA=%q, want %q", gotSHA, committed.HeadSHA)
	}

	// EnsureRemoteReleaseBranch rejects non-release branches and creates release/v0.10.80 from main idempotently.
	if _, err := prov.EnsureRemoteReleaseBranch(ctx, "", "main", "main", ""); err == nil {
		t.Fatalf("expected non-release branch creation to be rejected")
	}
	mainSHA := runGit(bare, "rev-parse", "refs/heads/main")
	sha1, err := prov.EnsureRemoteReleaseBranch(ctx, "", "release/v0.10.80", "main", "")
	if err != nil {
		t.Fatalf("EnsureRemoteReleaseBranch first call failed: %v", err)
	}
	if sha1 != mainSHA {
		t.Fatalf("EnsureRemoteReleaseBranch SHA=%q, want main=%q", sha1, mainSHA)
	}
	if gotRel := runGit(bare, "rev-parse", "refs/heads/release/v0.10.80"); gotRel != mainSHA {
		t.Fatalf("bare origin release/v0.10.80 SHA=%q, want %q", gotRel, mainSHA)
	}
	sha2, err := prov.EnsureRemoteReleaseBranch(ctx, "", "release/v0.10.80", "main", "")
	if err != nil || sha2 != mainSHA {
		t.Fatalf("EnsureRemoteReleaseBranch idempotent call failed: sha=%q err=%v", sha2, err)
	}
}
