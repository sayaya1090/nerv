package gitrepo

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/port"
)

func TestRepositoryIsolationAndCandidate(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	git := func(dir string, args ...string) string {
		t.Helper()
		b, e := exec.CommandContext(ctx, "git", append([]string{"-C", dir, "-c", "user.name=test", "-c", "user.email=test@example.org", "-c", "commit.gpgsign=false"}, args...)...).CombinedOutput()
		if e != nil {
			t.Fatalf("%v: %v %s", args, e, b)
		}
		return strings.TrimSpace(string(b))
	}
	git(root, "init", "-b", "main")
	git(root, "commit", "--allow-empty", "-m", "base")
	base := git(root, "rev-parse", "HEAD")
	git(root, "branch", "rc/1.2")
	clone := filepath.Join(t.TempDir(), "clone")
	git(root, "clone", "--no-local", root, clone)
	git(clone, "branch", "rc/1.2", base)
	git(clone, "commit", "--allow-empty", "-m", "local checkpoint")
	checkpoint := git(clone, "rev-parse", "HEAD")
	git(root, "commit", "--allow-empty", "-m", "remote")
	tip := git(root, "rev-parse", "HEAD")
	git(root, "branch", "rc/2", tip)
	r := Reader{}
	c := Checkout{}
	for _, bad := range []string{"refs/heads/main", "--all", "HEAD", "rc/../main", "rc/1:refs/heads/main", "rc/*"} {
		if e := c.FetchOrigin(ctx, clone, bad); e == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
	// The host may itself be in another Git checkout.
	t.Setenv("GIT_DIR", filepath.Join(root, ".git"))
	if e := c.FetchOrigin(ctx, clone, "rc/2"); e != nil {
		t.Fatal(e)
	}
	if got, e := r.LocalTip(ctx, clone, "rc/2"); e != nil || got != "" {
		t.Fatal(got, e)
	}
	if got, e := r.LocalTip(ctx, clone, "rc/1.2"); e != nil || got != base {
		t.Fatal(got, e)
	}
	if e := r.CheckAncestor(ctx, clone, checkpoint, "refs/remotes/origin/rc/2"); !errors.Is(e, port.ErrNotAncestor) {
		t.Fatal(e)
	}
	if e := r.CheckAncestor(ctx, clone, base, tip); e != nil {
		t.Fatal(e)
	}
	if e := r.CheckAncestor(ctx, clone, base, strings.Repeat("f", 40)); e == nil || errors.Is(e, port.ErrNotAncestor) {
		t.Fatalf("missing object: %v", e)
	}
	if _, e := c.CheckoutCandidate(ctx, clone, "HEAD"); e == nil {
		t.Fatal("accepted mutable candidate")
	}
	tree, e := c.CheckoutCandidate(ctx, clone, tip)
	if e != nil {
		t.Fatal(e)
	}
	if got, e := r.Head(ctx, tree.Path()); e != nil || got != tip {
		t.Fatal(got, e)
	}
	if e := tree.Remove(ctx); e != nil {
		t.Fatal(e)
	}
	if _, e := os.Stat(tree.Path()); !os.IsNotExist(e) {
		t.Fatal(e)
	}
	if got, e := r.Head(ctx, clone); e != nil || got != checkpoint {
		t.Fatalf("checkpoint %s lost: %s %v", checkpoint, got, e)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, e := r.Head(cancelled, clone); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
}
