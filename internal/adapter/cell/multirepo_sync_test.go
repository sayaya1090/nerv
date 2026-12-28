package cell

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/zone"
)

func initTestGitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=Test", "-c", "user.email=test@localhost", "-c", "commit.gpgsign=false"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-b", "main")
	run("commit", "--allow-empty", "-m", "initial")
	return dir
}

func TestMultiRepoProvider_SyncReposHotReloadAndPreserveFolderBindings(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repoA := initTestGitRepo(t)
	repoB := initTestGitRepo(t)
	folderRepo := initTestGitRepo(t)
	cellsRoot := t.TempDir()

	mp, err := NewMultiRepoProvider(map[string]string{"alpha": repoA}, "alpha", cellsRoot)
	if err != nil {
		t.Fatalf("NewMultiRepoProvider: %v", err)
	}
	folderID, err := mp.BindFolderRepository(folderRepo)
	if err != nil {
		t.Fatalf("BindFolderRepository: %v", err)
	}

	if _, _, err := mp.ForRepo("beta"); !errors.Is(err, ErrRepoNotRegistered) {
		t.Fatalf("expected ErrRepoNotRegistered before SyncRepos, got %v", err)
	} else if !strings.Contains(err.Error(), "Settings") {
		t.Fatalf("expected actionable hint in ErrRepoNotRegistered, got %v", err)
	}

	if err := mp.SyncRepos(map[string]string{"alpha": repoA, "beta": repoB}); err != nil {
		t.Fatalf("SyncRepos: %v", err)
	}
	if !mp.HasRepo("beta") {
		t.Fatal("expected beta to be registered after SyncRepos")
	}
	if !mp.HasRepo(folderID) {
		t.Fatalf("expected dynamic folder binding %q to be preserved after SyncRepos", folderID)
	}

	c, err := mp.CreateWorkCellForRepo(ctx, "beta", "CASE-NERV-102", "t1", zone.Secure, "HEAD")
	if err != nil {
		t.Fatalf("CreateWorkCellForRepo(beta): %v", err)
	}
	if c.RepoID != "beta" || c.Path == "" {
		t.Fatalf("unexpected work cell for beta: %+v", c)
	}
	_ = mp.Cleanup(ctx, c)
}

func TestHasCaseWork(t *testing.T) {
	repo := initTestGitRepo(t)
	p, err := NewGitWorktreeProvider(repo, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{"refs/heads/nerv/work/CASE-398-case_solve-2", "refs/nerv/checkpoints/CASE-398-step-1", "refs/remotes/origin/nerv/case-398"} {
		if _, err := p.git(t.Context(), repo, "update-ref", ref, "HEAD"); err != nil {
			t.Fatal(err)
		}
		if yes, err := p.HasCaseWork(t.Context(), "CASE-398", "nerv/case-398"); err != nil || !yes {
			t.Fatalf("missed %s: %v", ref, err)
		}
		if yes, err := p.HasCaseWork(t.Context(), "CASE-39", "nerv/case-39"); err != nil || yes {
			t.Fatalf("matched sibling: %v", err)
		}
		if _, err := p.git(t.Context(), repo, "update-ref", "-d", ref); err != nil {
			t.Fatal(err)
		}
	}
}
