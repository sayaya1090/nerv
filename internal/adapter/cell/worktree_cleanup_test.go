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

func TestExtractCaseIDFromWorkBranch(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"nerv/work/CASE-NERV-805-case_solve-9-RQJQT7BWOHJJ3RLR3DK3LM35QC": "CASE-NERV-805",
		"nerv/work/CASE-182-case_solve-4-BACWNQKZS5DWE7P53KMWO4THTC":      "CASE-182",
		"nerv/work/CASE-NERV-428-step_1-3-XQYU3PI7NTNOG6I5JY7FN6MYA4":     "CASE-NERV-428",
		"nerv/work/CASE-99-case_solve-2":                                   "CASE-99",
		"main":                                                             "",
		"nerv/case-nerv-853":                                               "",
	}
	for br, want := range cases {
		if got := ExtractCaseIDFromWorkBranch(br); got != want {
			t.Errorf("ExtractCaseIDFromWorkBranch(%q) = %q, want %q", br, got, want)
		}
	}
}

func TestPruneStaleWorkBranches_PrunesTerminatedAndPreservesActiveAndDirty(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repo := initTestRepoWithOrigin(t)
	cellsRoot := filepath.Join(t.TempDir(), "cells")
	mp, err := NewMultiRepoProvider(map[string]string{"nerv": repo}, "nerv", cellsRoot)
	if err != nil {
		t.Fatal(err)
	}
	p, _, err := mp.ForRepo("nerv")
	if err != nil {
		t.Fatal(err)
	}

	// 1. Terminated case CASE-DONE with 2 leftover checkpoint branches (released) + 1 clean orphan worktree
	c1, err := p.CreateWorkCell(ctx, "CASE-DONE", "case_solve", zone.Secure, "main")
	if err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(c1.Path, "README.md"), []byte("attempt1\n"), 0o644)
	c1, _, err = p.CommitWorkCell(ctx, c1, "attempt 1")
	if err != nil {
		t.Fatal(err)
	}
	if err := p.ReleaseCaseWorktree(ctx, c1); err != nil {
		t.Fatal(err)
	}

	c2, err := p.CreateWorkCell(ctx, "CASE-DONE", "case_solve", zone.Secure, c1.HeadSHA)
	if err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(c2.Path, "README.md"), []byte("attempt2\n"), 0o644)
	c2, _, err = p.CommitWorkCell(ctx, c2, "attempt 2")
	if err != nil {
		t.Fatal(err)
	}
	// Leave c2 as a clean orphaned worktree (not released!)

	// 2. Active case CASE-ACTIVE with live worktree (must NOT be pruned)
	cActive, err := p.CreateWorkCell(ctx, "CASE-ACTIVE", "case_solve", zone.Secure, "main")
	if err != nil {
		t.Fatal(err)
	}

	// 3. Terminated case CASE-DIRTY with uncommitted edits (must be kept recoverable)
	cDirty, err := p.CreateWorkCell(ctx, "CASE-DIRTY", "case_solve", zone.Secure, "main")
	if err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(cDirty.Path, "draft.txt"), []byte("wip"), 0o644)

	prunedBranches, prunedWorktrees, err := mp.PruneStaleWorkBranches(ctx, func(caseID string) bool {
		return caseID == "CASE-ACTIVE"
	})
	if err != nil {
		t.Fatalf("PruneStaleWorkBranches failed: %v", err)
	}
	if prunedWorktrees != 1 || prunedBranches != 2 {
		t.Fatalf("expected prunedWorktrees=1, prunedBranches=2, got worktrees=%d branches=%d", prunedWorktrees, prunedBranches)
	}

	// CASE-DONE worktree & both branches must be gone
	if _, err := os.Stat(c2.Path); !os.IsNotExist(err) {
		t.Fatalf("expected clean orphan worktree %s to be removed", c2.Path)
	}
	for _, goneBr := range []string{c1.Branch, c2.Branch} {
		out, _ := p.git(ctx, repo, "branch", "--list", goneBr)
		if strings.TrimSpace(out) != "" {
			t.Fatalf("expected stale branch %s to be deleted, still exists", goneBr)
		}
	}

	// CASE-ACTIVE and CASE-DIRTY must remain intact
	if _, err := os.Stat(cActive.Path); err != nil {
		t.Fatalf("expected active worktree %s to be preserved: %v", cActive.Path, err)
	}
	if _, err := os.Stat(cDirty.Path); err != nil {
		t.Fatalf("expected dirty worktree %s to be preserved: %v", cDirty.Path, err)
	}
}
