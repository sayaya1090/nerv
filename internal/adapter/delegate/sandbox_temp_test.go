package delegate

import (
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestSandboxTempEnvironment(t *testing.T) {
	tmp := t.TempDir()
	env := BuildSanitizedEnv([]string{"TMPDIR=/host", "MAC_CHROMIUM_TMPDIR=/host"},
		"", tmp, zone.Secure, zone.EndpointProfile{}, "", "", []string{"MAC_", "TMP"})
	if !slices.Contains(env, "TMPDIR="+tmp) || slices.Contains(env, "TMPDIR=/host") ||
		slices.Contains(env, "MAC_CHROMIUM_TMPDIR=/host") ||
		slices.Contains(env, "MAC_CHROMIUM_TMPDIR="+tmp) != (runtime.GOOS == "darwin") {
		t.Fatal("temporary environment must be scoped to this run")
	}
}

func TestDarwinTempVault(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "vault")
	for range 8 {
		t.Run("worker", func(t *testing.T) {
			t.Parallel()
			dir, err := makeDarwinRunTemp(root)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(filepath.Join(dir, "unique"), 0700); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestDarwinTempRejectsUnsafeRoot(t *testing.T) {
	parent := t.TempDir()
	link := filepath.Join(parent, "link")
	if err := os.Symlink(parent, link); err != nil {
		t.Fatal(err)
	}
	if _, err := makeDarwinRunTemp(link); err == nil {
		t.Fatal("accepted a symlink")
	}
	if err := os.Chmod(parent, 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := makeDarwinRunTemp(parent); err == nil {
		t.Fatal("accepted a shared directory")
	}
}

func TestDarwinTempProfile(t *testing.T) {
	root := darwinRunTempRoot()
	tmp := filepath.Join(root, "nw-4294967295")
	if n := len(filepath.Join(tmp, "com.google.chrome.for.testing.XXXXXX", "SingletonSocket")); n >= 104 {
		t.Fatalf("socket path requires %d bytes plus NUL, limit 104", n)
	}
	profile := buildDarwinSeatbeltProfile("/work", "", tmp, "", nil, nil, SandboxSpec{
		Zone: zone.Secure, ReadOnlyWorkdir: true, AllowedReadSubpaths: []string{"/private/tmp"},
	})
	deny := strings.Index(profile, `(deny file-read* (subpath "`+root+`"))`)
	own := strings.Index(profile, `(allow file-read* (subpath "`+tmp+`"))`)
	if deny < 0 || own <= deny || !strings.Contains(profile, `(allow file-write* (subpath "`+tmp+`"))`) {
		t.Fatal("missing temporary directory isolation or own access")
	}
	for _, path := range []string{"/tmp", "/private/tmp", root, "/work"} {
		if strings.Contains(profile, `(allow file-write* (subpath "`+path+`"))`) {
			t.Errorf("unexpected write access to %s", path)
		}
	}
}

func TestDarwinShortTempSeatbelt(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("requires macOS Seatbelt")
	}
	work, bin, state := t.TempDir(), filepath.Join(t.TempDir(), "probe"), t.TempDir()
	long := filepath.Join(t.TempDir(), strings.Repeat("x", 185))
	if err := os.Mkdir(long, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", long)
	sibling, err := makeDarwinRunTemp(darwinRunTempRoot())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(sibling) })
	if err := os.WriteFile(filepath.Join(sibling, "secret"), []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	if sibling != evalOrAbs(sibling) {
		t.Fatalf("noncanonical TMPDIR %q", sibling)
	}
	socketDir, err := os.MkdirTemp(sibling, "com.google.chrome.for.testing.*")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(socketDir, "SingletonSocket")
	if len(path) >= 104 {
		t.Fatalf("socket path requires %d bytes plus NUL, limit 104", len(path))
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatalf("listen (%d bytes): %v", len(path), err)
	}
	defer ln.Close()
	conn, err := net.Dial("unix", path)
	if err != nil {
		t.Fatalf("connect (%d bytes): %v", len(path), err)
	}
	conn.Close()

	script := `#!/bin/sh
		set -eu
		sibling="` + sibling + `"
		test "$TMPDIR" = "$MAC_CHROMIUM_TMPDIR"
		echo ok > "$TMPDIR/own"
		mkdir "$NERV_VERIFY_DIR/base/.github"
		echo ok > "$NERV_VERIFY_GOMODCACHE/.gitattributes"
		if cat "$sibling/secret" 2>/dev/null; then exit 11; fi
		if touch "$sibling/write" 2>/dev/null; then exit 12; fi
		if dir=$(mktemp -d /tmp/nerv-test.XXXXXX 2>/dev/null); then rmdir "$dir"; exit 13; fi
		if touch ./write 2>/dev/null; then exit 14; fi
		echo "$TMPDIR"`
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	d := NewCLIDelegate(Config{Harness: "codex", BinaryOverride: bin, StateRoot: state, Zone: zone.Secure})
	out, err := d.Consult(t.Context(), port.ConsultRequest{
		RunID: "temp-isolation", Workdir: work, Zone: zone.Secure, Prompt: "check temp isolation",
	})
	if err != nil {
		t.Fatal(err)
	}
	used := strings.TrimSpace(out.Text)
	if filepath.Dir(used) != darwinRunTempRoot() || used == sibling {
		t.Fatalf("unexpected run directory %q", used)
	}
	if _, err := os.Lstat(used); !os.IsNotExist(err) {
		t.Fatalf("run directory not cleaned up: %q (%v)", used, err)
	}
}
