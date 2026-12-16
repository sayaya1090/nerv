package cell_test

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/cell"
)

func TestSeatWorkspaceAdoptsPreferredCheckoutAndSerializesSessions(t *testing.T) {
	t.Parallel()
	repo, cells := t.TempDir(), t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if b, e := cmd.CombinedOutput(); e != nil {
			t.Fatalf("git: %s: %v", b, e)
		}
	}
	git("init", "-b", "main")
	git("-c", "user.name=test", "-c", "user.email=test@example.com", "commit", "--allow-empty", "-m", "init")
	parent := filepath.Join(cells, "secure", "sessions")
	if err := os.MkdirAll(parent, 0700); err != nil {
		t.Fatal(err)
	}
	legacy := fmt.Sprintf("session-%x", sha256.Sum256([]byte("billing\x00dev\x00preferred")))
	git("worktree", "add", "--detach", filepath.Join(parent, legacy), "HEAD")
	provider, err := cell.NewGitWorktreeProvider(repo, cells)
	if err != nil {
		t.Fatal(err)
	}
	acquire := func(session string) (string, func()) {
		t.Helper()
		c, release, e := provider.AcquireSessionCell(t.Context(), "billing", "dev", session, "", false)
		if e != nil {
			t.Fatal(e)
		}
		return c.Path, release
	}
	path, release := acquire("preferred")
	defer release()
	if filepath.Base(path) != legacy {
		t.Fatalf("moved checkout: %s", path)
	}
	if _, _, err = provider.AcquireSessionCell(t.Context(), "billing", "dev", "another", "", false); !errors.Is(err, syscall.EWOULDBLOCK) {
		t.Fatalf("concurrent lease: %v", err)
	}
	release()
	next, done := acquire("another")
	defer done()
	if next != path {
		t.Fatalf("new session selected %s, expected %s", next, path)
	}
	other, doneOther, err := provider.AcquireSessionCell(t.Context(), "billing", "peer", "preferred", "", false)
	if err != nil {
		t.Fatal(err)
	}
	defer doneOther()
	if other.Path == path {
		t.Fatal("peer shares writable checkout")
	}
}

func TestSeatWorkspaceReleaseUnlocksUnderConcurrentForks(t *testing.T) {
	t.Parallel()
	repo, cells := t.TempDir(), t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if b, e := cmd.CombinedOutput(); e != nil {
			t.Fatalf("git: %s: %v", b, e)
		}
	}
	git("init", "-b", "main")
	git("-c", "user.name=test", "-c", "user.email=test@example.com", "commit", "--allow-empty", "-m", "init")
	provider, err := cell.NewGitWorktreeProvider(repo, cells)
	if err != nil {
		t.Fatal(err)
	}

	stop := make(chan struct{})
	doneForks := make(chan struct{})
	go func() {
		defer close(doneForks)
		for {
			select {
			case <-stop:
				return
			default:
				cmd := exec.Command("git", "rev-parse", "HEAD")
				cmd.Dir = repo
				_ = cmd.Run()
			}
		}
	}()
	defer func() {
		close(stop)
		<-doneForks
	}()

	for i := 0; i < 8; i++ {
		_, release, acqErr := provider.AcquireSessionCell(t.Context(), "billing", "dev", fmt.Sprintf("sess-%d", i), "", false)
		if acqErr != nil {
			t.Fatalf("iteration %d acquire failed: %v", i, acqErr)
		}
		// Calling release twice must be idempotent (sync.Once) and must unlock immediately via LOCK_UN.
		release()
		release()
	}
}
