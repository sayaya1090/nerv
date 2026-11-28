package cell_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/cell"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestGitWorktreeProviderTreeHashDetectsMutation(t *testing.T) {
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
