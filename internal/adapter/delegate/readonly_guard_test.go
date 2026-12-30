package delegate

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestReadOnlySharedAndDetached(t *testing.T) {
	repo := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
	}
	write := func(name, data string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(name, []byte(data), mode); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q")
	if err := os.Mkdir(filepath.Join(repo, "sub"), 0700); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(repo, "sub", "input"), "stable", 0600)
	git("add", "sub/input")
	git("-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-qm", "initial")
	detached := filepath.Join(t.TempDir(), "snapshot")
	git("worktree", "add", "--detach", detached, "HEAD")
	bin := filepath.Join(t.TempDir(), "fake-opencode")
	write(bin, `#!/bin/sh
set -eu
action="$(cat)"
case "$action" in
 read) cat input >/dev/null ;;
 write) printf 'private-body' > private-file ;;
 *) touch "$action/ready"
    while [ ! -f "$action/done" ]; do sleep 0.02; done ;;
esac
printf '{"type":"text","part":{"text":"ok"}}\n'
`, 0700)
	// Exercise the fallback hash guard even where the kernel sandbox is available.
	d := NewCLIDelegate(Config{Harness: "opencode", BinaryOverride: bin, Zone: zone.Secure, DisableOSSandbox: true, RepoRoot: repo, StateRoot: t.TempDir()})
	consult := func(dir, prompt string) error {
		_, err := d.Consult(t.Context(), port.ConsultRequest{RunID: "consult-test", Workdir: dir, StartDir: "sub", Zone: zone.Secure, Prompt: prompt})
		return err
	}
	check := func(err error, want string) {
		t.Helper()
		if !errors.Is(err, ErrConsultMutatedTree) || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "writer=unknown") || !strings.Contains(err.Error(), "phase=pre..post") {
			t.Fatal(err)
		}
		for _, secret := range []string{repo, detached, "private", "unrelated", "fake-opencode"} {
			if strings.Contains(err.Error(), secret) {
				t.Fatal("leaked diagnostic", err)
			}
		}
	}
	if err := consult(repo, "read"); err != nil {
		t.Fatal(err)
	}
	_, err := d.Verify(t.Context(), port.VerifyRequest{RunID: "verify-test", VerifyCellPath: detached, Zone: zone.Secure, Prompt: "write"})
	check(err, "turn=verify target=workdir")
	if err := os.Remove(filepath.Join(detached, "private-file")); err != nil {
		t.Fatal(err)
	}
	check(consult(repo, "write"), "added=1 removed=0 modified=0 git=0 outside_start=0")

	// Handshake outside both trees. Only the test driver changes the original
	// checkout, after the CLI starts and before it is allowed to return.
	concurrent := func(dir, rel string) error {
		t.Helper()
		syncDir := t.TempDir()
		result := make(chan error, 1)
		go func() { result <- consult(dir, syncDir) }()
		deadline := time.After(10 * time.Second)
		for {
			if _, err := os.Stat(filepath.Join(syncDir, "ready")); err == nil {
				break
			}
			select {
			case err := <-result:
				t.Fatal("early exit", err)
			case <-deadline:
				t.Fatal("CLI never reached barrier")
			case <-time.After(10 * time.Millisecond):
			}
		}
		write(filepath.Join(repo, rel), "private-body", 0600)
		write(filepath.Join(syncDir, "done"), "", 0600)
		return <-result
	}
	err = concurrent(repo, "unrelated")
	check(err, "turn=consult target=configured-repo subdir=true")
	check(err, "added=1 removed=0 modified=0 git=0 outside_start=1")
	check(concurrent(repo, ".git/unrelated"), "git=1")
	if err := concurrent(detached, "unrelated-again"); err != nil {
		t.Fatal(err)
	}
	if err := consult(detached, "read"); err != nil {
		t.Fatal(err)
	}
}

func TestReadOnlyScanFailureAndLinks(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, "private-link")
	if err := os.Symlink("../private-target", link); err != nil {
		t.Fatal(err)
	}
	d := NewCLIDelegate(Config{})
	g, err := d.watchTree("verify", dir, dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../another-target", link); err != nil {
		t.Fatal(err)
	}
	if err := g.check("post"); !errors.Is(err, ErrConsultMutatedTree) || !strings.Contains(err.Error(), "modified=1") {
		t.Fatal(err)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := g.check("post"); err == nil || strings.Contains(err.Error(), dir) || !strings.Contains(err.Error(), "phase=post reason=missing") {
		t.Fatal(err)
	}
}
