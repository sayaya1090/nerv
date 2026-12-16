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

func initTestRepoWithOrigin(t *testing.T) (repoDir string) {
	t.Helper()
	base := t.TempDir()
	origin := filepath.Join(base, "origin.git")
	repo := filepath.Join(base, "repo")
	runGit := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=NERV Test",
			"GIT_AUTHOR_EMAIL=nerv@test.invalid",
			"GIT_COMMITTER_NAME=NERV Test",
			"GIT_COMMITTER_EMAIL=nerv@test.invalid",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}
	runGit(base, "init", "--bare", origin)
	runGit(base, "clone", origin, repo)
	runGit(repo, "checkout", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(repo, "add", "README.md")
	runGit(repo, "commit", "-m", "initial")
	runGit(repo, "push", "-u", "origin", "main")
	return repo
}

func TestReleaseCaseWorktreeRemovesUntrackedBuildArtifactsAndPushedBranch(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repo := initTestRepoWithOrigin(t)
	cellsRoot := filepath.Join(t.TempDir(), "cells")
	p, err := NewGitWorktreeProvider(repo, cellsRoot)
	if err != nil {
		t.Fatal(err)
	}

	c, err := p.CreateWorkCell(ctx, "CASE-48", "case_solve", zone.Secure, "main")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(c.Path, "README.md"), []byte("updated\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Commit tracked edit via CommitCell
	committed, _, err := p.CommitWorkCell(ctx, c, "case-48 change")
	if err != nil {
		t.Fatal(err)
	}
	// Simulate untracked Gradle/GWT build artifacts left in worktree
	if err := os.MkdirAll(filepath.Join(c.Path, "build"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(c.Path, "build", "artifact.js"), []byte("built"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Push to remote auto-PR branch
	if err := p.PushWorkBranch(ctx, committed, "nerv/case-48", ""); err != nil {
		t.Fatal(err)
	}

	// ReleaseCaseWorktree must cleanly remove the worktree (even with build/) AND delete nerv/work/* branch
	if err := p.ReleaseCaseWorktree(ctx, committed); err != nil {
		t.Fatalf("ReleaseCaseWorktree failed: %v", err)
	}
	if _, err := os.Stat(c.Path); !os.IsNotExist(err) {
		t.Fatalf("expected worktree directory %s to be removed", c.Path)
	}
	out, err := p.git(ctx, repo, "branch", "--list", c.Branch)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(out) != "" {
		t.Fatalf("expected pushed work branch %s to be deleted, still exists: %q", c.Branch, out)
	}
}

func TestReleaseCaseWorktreePreservesUnpushedCommitsAndPrunesOnArchive(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repo := initTestRepoWithOrigin(t)
	cellsRoot := filepath.Join(t.TempDir(), "cells")
	p, err := NewGitWorktreeProvider(repo, cellsRoot)
	if err != nil {
		t.Fatal(err)
	}

	c, err := p.CreateWorkCell(ctx, "CASE-99", "case_solve", zone.Secure, "main")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(c.Path, "README.md"), []byte("unpushed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	committed, _, err := p.CommitWorkCell(ctx, c, "checkpoint commit")
	if err != nil {
		t.Fatal(err)
	}

	// Without push or local merge, ReleaseCaseWorktree removes worktree dir but keeps branch recoverable
	if err := p.ReleaseCaseWorktree(ctx, committed); err != nil {
		t.Fatalf("ReleaseCaseWorktree failed: %v", err)
	}
	if _, err := os.Stat(c.Path); !os.IsNotExist(err) {
		t.Fatalf("expected worktree directory %s to be removed", c.Path)
	}
	out, _ := p.git(ctx, repo, "branch", "--list", c.Branch)
	if !strings.Contains(out, c.Branch) {
		t.Fatalf("expected unpushed checkpoint branch %s to remain recoverable, got %q", c.Branch, out)
	}

	// Archiving/pruning the case cleans up the leftover nerv/work/CASE-99-* branch
	if err := p.PruneCaseWorkBranches(ctx, "CASE-99"); err != nil {
		t.Fatalf("PruneCaseWorkBranches failed: %v", err)
	}
	out2, _ := p.git(ctx, repo, "branch", "--list", c.Branch)
	if strings.TrimSpace(out2) != "" {
		t.Fatalf("expected pruned branch %s to be deleted, got %q", c.Branch, out2)
	}
}
