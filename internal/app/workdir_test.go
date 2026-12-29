package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/workdir"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestHarnessStartDirRechecksCheckout(t *testing.T) {
	root := t.TempDir()
	svc := NewService(nil, nil).WithRepos(map[string]string{"repo": root})
	seat := archetype.Seat{Zone: zone.Secure, RepoID: "repo", StartDir: "src"}
	sub := filepath.Join(root, "src")
	if err := os.Mkdir(sub, 0700); err != nil {
		t.Fatal(err)
	}
	if got := svc.seatHarnessProjectPath(seat); got != "" {
		t.Fatalf("missing filesystem accepted %q", got)
	}
	svc.WithWorkdirFS(workdir.Local{})
	want, err := filepath.EvalSymlinks(sub)
	if err != nil {
		t.Fatal(err)
	}
	if got := svc.seatHarnessProjectPath(seat); got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	if err := os.Remove(sub); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), sub); err != nil {
		t.Fatal(err)
	}
	if got := svc.seatHarnessProjectPath(seat); got != "" {
		t.Fatalf("accepted escaped path %q", got)
	}
}
