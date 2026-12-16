package cell_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/cell"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestGitWorktreeProviderTreeHashDetectsMutation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repo := t.TempDir()
	for _, args := range [][]string{
		{"init", "-b", "main"},
		{"config", "user.name", "Test"},
		{"config", "user.email", "test@local.invalid"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v (%s)", args, err, string(out))
		}
	}
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("v1"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "a.txt"}, {"commit", "-m", "init"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v (%s)", args, err, string(out))
		}
	}

	prov, err := cell.NewGitWorktreeProvider(repo, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	openCell, err := prov.CreateWorkCell(ctx, "CASE-1", "t0", zone.Open, "main")
	if err != nil {
		t.Fatal(err)
	}
	defer prov.Cleanup(ctx, openCell)

	h1, err := prov.TreeHash(ctx, openCell.Path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(openCell.Path, "note.json"), []byte(`{"ok":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	h2, err := prov.TreeHash(ctx, openCell.Path)
	if err != nil || h1 == h2 {
		t.Fatalf("expected TreeHash to change after file write: h1=%s h2=%s err=%v", h1, h2, err)
	}
}

func TestRepoLocalCellsRootPlacesOpenCellsOutsideGitRepo(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repo := t.TempDir()
	for _, args := range [][]string{
		{"init", "-b", "main"},
		{"config", "user.name", "Test"},
		{"config", "user.email", "test@local.invalid"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v (%s)", args, err, string(out))
		}
	}
	if err := os.WriteFile(filepath.Join(repo, "secret.txt"), []byte("internal"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "secret.txt"}, {"commit", "-m", "init"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v (%s)", args, err, string(out))
		}
	}

	// Pass `<repo>/.nerv/cells` (the standard repo-local default!).
	prov, err := cell.NewGitWorktreeProvider(repo, filepath.Join(repo, ".nerv", "cells"))
	if err != nil {
		t.Fatal(err)
	}
	openCell, err := prov.CreateWorkCell(ctx, "CASE-OPEN", "t_open", zone.Open, "main")
	if err != nil {
		t.Fatal(err)
	}
	defer prov.Cleanup(ctx, openCell)

	verifyCell, err := prov.CreateVerifyCell(ctx, openCell)
	if err != nil {
		t.Fatal(err)
	}
	defer prov.Cleanup(ctx, verifyCell)

	for _, p := range []string{prov.OpenCellsRoot(), openCell.Path, verifyCell.Path} {
		cur := filepath.Clean(p)
		for {
			if _, statErr := os.Lstat(filepath.Join(cur, ".git")); statErr == nil {
				t.Fatalf("open cell path %q must never lie inside a git repository (found .git at %q)", p, cur)
			}
			parent := filepath.Dir(cur)
			if parent == cur {
				break
			}
			cur = parent
		}
	}
}

func TestGitWorktreeProvider_ConcurrentCreateCommitCleanup(t *testing.T) {
	ctx := context.Background()
	repo := t.TempDir()
	for _, args := range [][]string{
		{"init", "-b", "main"},
		{"config", "user.name", "Test"},
		{"config", "user.email", "test@local.invalid"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v (%s)", args, err, string(out))
		}
	}
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("init\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-m", "init"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v (%s)", args, err, string(out))
		}
	}

	prov, err := cell.NewGitWorktreeProvider(repo, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	const workers = 8
	const rounds = 2
	errCh := make(chan error, workers*rounds)
	var wg sync.WaitGroup
	wg.Add(workers)
	for w := 0; w < workers; w++ {
		go func(workerID int) {
			defer wg.Done()
			for r := 0; r < rounds; r++ {
				wc, cErr := prov.CreateWorkCell(ctx, fmt.Sprintf("CASE-CONC-%d", workerID), fmt.Sprintf("t%d", r), zone.Secure, "main")
				if cErr != nil {
					errCh <- fmt.Errorf("worker %d round %d CreateWorkCell: %w", workerID, r, cErr)
					return
				}
				if wErr := os.WriteFile(filepath.Join(wc.Path, fmt.Sprintf("w%d_r%d.txt", workerID, r)), []byte("ok\n"), 0o600); wErr != nil {
					_ = prov.Cleanup(ctx, wc)
					errCh <- fmt.Errorf("worker %d round %d write: %w", workerID, r, wErr)
					return
				}
				wc, changed, cmErr := prov.CommitWorkCell(ctx, wc, fmt.Sprintf("worker %d round %d", workerID, r))
				if cmErr != nil || !changed {
					_ = prov.Cleanup(ctx, wc)
					errCh <- fmt.Errorf("worker %d round %d CommitWorkCell: changed=%v err=%w", workerID, r, changed, cmErr)
					return
				}
				for v := 0; v < 2; v++ {
					vc, vErr := prov.CreateVerifyCell(ctx, wc)
					if vErr != nil {
						_ = prov.Cleanup(ctx, wc)
						errCh <- fmt.Errorf("worker %d round %d CreateVerifyCell #%d: %w", workerID, r, v+1, vErr)
						return
					}
					if vClErr := prov.Cleanup(ctx, vc); vClErr != nil {
						_ = prov.Cleanup(ctx, wc)
						errCh <- fmt.Errorf("worker %d round %d Cleanup verify #%d: %w", workerID, r, v+1, vClErr)
						return
					}
				}
				if clErr := prov.Cleanup(ctx, wc); clErr != nil {
					errCh <- fmt.Errorf("worker %d round %d Cleanup: %w", workerID, r, clErr)
					return
				}
			}
		}(w)
	}
	wg.Wait()
	close(errCh)
	for e := range errCh {
		t.Fatal(e)
	}
}
