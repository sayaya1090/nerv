package delegate

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestVerificationWorkerCancellation(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "probe")
	script := `#!/bin/sh
set -eu
test "$NERV_VERIFY_DIR" = "$(cd "$TMPDIR" && pwd -P)/verify"
test "$NERV_VERIFY_GOMODCACHE" = "$NERV_VERIFY_DIR/mod"
mkdir "$NERV_VERIFY_DIR/base/.github"
mkdir "$NERV_VERIFY_GOMODCACHE/module"
echo fixture > "$NERV_VERIFY_GOMODCACHE/module/.gitattributes"
chmod 555 "$NERV_VERIFY_GOMODCACHE/module"
echo "$NERV_VERIFY_DIR" > ready.tmp
mv ready.tmp ready
exec sleep 30
`
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NERV_VERIFY_DIR", "/host")
	t.Setenv("NERV_VERIFY_GOMODCACHE", "/host")
	launch := func(id string) (string, func()) {
		work := t.TempDir()
		d := NewCLIDelegate(Config{Harness: "codex", BinaryOverride: bin, Zone: zone.Secure, DisableOSSandbox: true, PassEnvPrefixes: []string{"NERV_VERIFY"}})
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		t.Cleanup(cancel)
		done := make(chan error, 1)
		go func() {
			_, err := d.runProcess(ctx, id, work, zone.Secure, nil, false, false, "", nil, "probe", nil)
			done <- err
		}()
		for {
			select {
			case err := <-done:
				t.Fatalf("probe exited before ready: %v", err)
			case <-time.After(10 * time.Millisecond):
				data, err := os.ReadFile(filepath.Join(work, "ready"))
				if err != nil {
					continue
				}
				dir := strings.TrimSpace(string(data))
				return dir, func() {
					cancel()
					<-done
					if _, err := os.Lstat(filepath.Dir(dir)); !os.IsNotExist(err) {
						t.Fatalf("worker temp remains: %s (%v)", dir, err)
					}
				}
			}
		}
	}
	a, stopA := launch("a")
	b, stopB := launch("b")
	if a == b {
		t.Fatal("shared verification directory")
	}
	stopA()
	if _, err := os.Stat(filepath.Join(b, "mod/module/.gitattributes")); err != nil {
		t.Fatal(err)
	}
	stopB()
}

func TestVerificationSpace(t *testing.T) {
	work, tmp := t.TempDir(), t.TempDir()
	link := filepath.Join(tmp, "alias")
	if err := os.Symlink(work, link); err != nil {
		t.Fatal(err)
	}
	if _, err := verificationEnv(link, work, nil); err == nil {
		t.Fatal("accepted worktree alias")
	}
	for _, cache := range [][]string{nil, {"GOMODCACHE=/offline"}} {
		env, err := verificationEnv(t.TempDir(), work, cache)
		if err != nil {
			t.Fatal(err)
		}
		vars := envListToMap(mergeEnvVars(cache, env))
		want := vars["NERV_VERIFY_GOMODCACHE"]
		if cache != nil {
			want = "/offline"
		}
		if vars["GOMODCACHE"] != want {
			t.Fatal(vars)
		}
	}
}
