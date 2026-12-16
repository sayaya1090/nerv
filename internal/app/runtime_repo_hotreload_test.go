package app_test

import (
	"context"
	"os/exec"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/cell"
	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
)

func initHotReloadGitRepo(t *testing.T) string {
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

func TestApplyRuntimeConfig_HotReloadsMultiRepoProvider(t *testing.T) {
	t.Parallel()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repoA := initHotReloadGitRepo(t)
	repoB := initHotReloadGitRepo(t)

	execCells, err := cell.NewMultiRepoProvider(map[string]string{"alpha": repoA}, "alpha", t.TempDir())
	if err != nil {
		t.Fatalf("NewMultiRepoProvider exec: %v", err)
	}
	consultCells, err := cell.NewMultiRepoProvider(map[string]string{"alpha": repoA}, "alpha", t.TempDir())
	if err != nil {
		t.Fatalf("NewMultiRepoProvider consult: %v", err)
	}

	svc := app.NewService(st, declass.New()).
		WithExecutionEngine(execCells, nil, nil).
		WithConsultCells(consultCells)

	if execCells.HasRepo("beta") || consultCells.HasRepo("beta") {
		t.Fatal("beta should not be registered before ApplyRuntimeConfig")
	}

	if err := svc.ApplyRuntimeConfig(app.RuntimeConfigBundle{
		Repos: map[string]string{
			"alpha": repoA,
			"beta":  repoB,
		},
	}); err != nil {
		t.Fatalf("ApplyRuntimeConfig: %v", err)
	}

	if !execCells.HasRepo("beta") {
		t.Fatal("expected exec MultiRepoProvider to hot-reload beta after ApplyRuntimeConfig")
	}
	if !consultCells.HasRepo("beta") {
		t.Fatal("expected consult MultiRepoProvider to hot-reload beta after ApplyRuntimeConfig")
	}

	// Verify worktree creation works immediately on the newly added repo.
	c, err := execCells.CreateWorkCellForRepo(context.Background(), "beta", "CASE-NERV-102", "t1", "secure", "HEAD")
	if err != nil {
		t.Fatalf("CreateWorkCellForRepo(beta): %v", err)
	}
	_ = execCells.Cleanup(context.Background(), c)
}
