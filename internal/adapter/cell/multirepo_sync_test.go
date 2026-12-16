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
