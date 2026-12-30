package delegate

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/zone"
)

// Check the installed launcher without starting a client or reading its credentials.
func TestCodexSeatbeltInstalledProfile(t *testing.T) {
	if os.Getenv("NERV_TEST_RESIDENT_CLI") != "1" {
		t.Skip("requires installed Codex")
	}
	entry, err := exec.LookPath("codex")
	if err != nil {
		t.Fatal("Codex is not installed on PATH")
	}
	real, err := filepath.EvalSymlinks(entry)
	if err != nil {
		t.Fatal("cannot resolve installed Codex")
	}
	originalPath := os.Getenv("PATH")
	for _, target := range []string{entry, real} {
		t.Setenv("PATH", filepath.Dir(target)+":"+originalPath)
		for _, override := range []string{"", target} {
			d := NewCLIDelegate(Config{Harness: "codex", BinaryOverride: override})
			found, err := exec.LookPath(d.binaryName())
			if err != nil || found != target {
				t.Fatal("installed Codex lookup mismatch")
			}
			path, grant, err := d.sandboxExecutable(found, zone.Open)
			if err != nil || !grant || path != real {
				t.Fatalf("installed Codex executable rejected: %v", err)
			}
			_, args, err := WrapWithOSSandbox(path, []string{"--version"}, SandboxSpec{Zone: zone.Open, AllowedReadFiles: []string{path}})
			if err != nil || args[2] != real || !strings.Contains(args[1], fmt.Sprintf("(allow file-read* (literal %q))", real)) {
				t.Fatal("installed Codex argv and read grant do not match")
			}
			t.Logf("installed profile link=%t override=%t: canonical argv and literal grant match", target != real, override != "")
		}
	}
}

func TestCodexSeatbeltLaunch(t *testing.T) {
	host := evalOrAbs(t.TempDir())
	t.Setenv("HOME", host)
	root := filepath.Join(host, ".codex/packages/standalone")
	link := filepath.Join(host, ".local/bin/codex")
	current := filepath.Join(root, "current")
	if err := os.MkdirAll(filepath.Dir(link), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(current, "bin/codex"), link); err != nil {
		t.Fatal(err)
	}
	secret := []string{".codex/auth.json", ".codex/config.toml", ".codex/other", "state/session-homes/other/private", "state/ledger/secure/private"}
	spec := SandboxSpec{Zone: zone.Open, Workdir: t.TempDir(), SandboxHome: t.TempDir(), SandboxTmp: t.TempDir(),
		DeniedReadPaths: EffectiveDeniedReadPaths("", zone.Open, filepath.Join(host, "state"), "", nil, nil)}
	originalPath := os.Getenv("PATH")
	var probes []string
	for _, p := range secret {
		seedMemory(t, filepath.Join(host, p), "fixture")
		probes = append(probes, filepath.Join(host, p))
	}
	for _, version := range []string{"v1", "v2"} {
		release := filepath.Join(root, "releases", version)
		bin := filepath.Join(release, "bin/codex")
		seedMemory(t, bin, `#!/bin/sh
/bin/cat "$0" >/dev/null || exit 6
for f do
    if /bin/cat "$f" >/dev/null 2>&1; then exit 7; fi
done
echo `+version+"\n")
		if err := os.Chmod(bin, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(release, current+".next"); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(current+".next", current); err != nil {
			t.Fatal(err)
		}
		for _, entry := range []string{link, bin} {
			t.Setenv("PATH", filepath.Dir(entry)+":"+originalPath)
			for _, override := range []string{"", entry} {
				d := NewCLIDelegate(Config{Harness: "codex", BinaryOverride: override})
				found, err := exec.LookPath(d.binaryName())
				if err != nil {
					t.Fatal(err)
				}
				path, grant, err := d.sandboxExecutable(found, zone.Open)
				if err != nil || !grant || path != bin {
					t.Fatalf("entry=%s override=%q: %q %v %v", entry, override, path, grant, err)
				}
				spec.AllowedReadFiles = []string{path}
				exe, args, err := WrapWithOSSandbox(path, probes, spec)
				if err != nil {
					t.Fatal(err)
				}
				profile := args[1]
				for _, denied := range []string{".codex/auth.json", ".codex/config.toml", "state/session-homes", "state/ledger/secure"} {
					if !strings.Contains(profile, fmt.Sprintf("(deny file-read* (literal %q))", filepath.Join(host, denied))) &&
						!strings.Contains(profile, fmt.Sprintf("(deny file-read* (subpath %q))", filepath.Join(host, denied))) {
						t.Fatalf("missing deny rule for %s", denied)
					}
				}
				if filepath.Base(exe) != "sandbox-exec" || args[2] != bin ||
					!strings.Contains(profile, fmt.Sprintf("(allow file-read* (literal %q))", bin)) ||
					!strings.Contains(profile, fmt.Sprintf("(deny file-read* (subpath %q))", host)) ||
					strings.Contains(profile, "(allow file-read* (subpath \""+host) || strings.Contains(profile, link) {
					t.Fatal("expected canonical exec and literal binary grant without host subtree access")
				}
				if os.Getenv("NERV_TEST_RESIDENT_CLI") == "1" {
					cmd := exec.Command(exe, args...)
					cmd.Dir = spec.Workdir
					cmd.Env = []string{"HOME=" + spec.SandboxHome, "PATH=/usr/bin:/bin"}
					if out, err := cmd.CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != version {
						t.Fatalf("Seatbelt probe: %v %s", err, out)
					}
					t.Logf("Seatbelt %s link=%t override=%t: executable started and %d private reads blocked", version, entry == link, override != "", len(probes))
				}
				if path, grant, err := d.sandboxExecutable(found, zone.Secure); err != nil || path != found || grant != (override != "") {
					t.Fatal("secure launch policy changed")
				}
			}
		}
	}
	d := NewCLIDelegate(Config{Harness: "codex"})
	if err := os.Chmod(link, 0702); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{link, root, filepath.Join(host, ".codex/other"), filepath.Join(host, "missing")} {
		if _, grant, err := d.sandboxExecutable(invalid, zone.Open); err == nil || grant || strings.Contains(err.Error(), host) {
			t.Fatal("invalid executable was allowed or leaked")
		}
	}
}

func TestCodexSeatbeltDiagnostic(t *testing.T) {
	for _, override := range []string{"", "/private/user/secret"} {
		d := NewCLIDelegate(Config{Harness: "codex", BinaryOverride: override})
		msg := d.launchStderr("sandbox-exec: execvp() of '/Users/person/.codex/packages/standalone/releases/secret/bin/codex' failed: Operation not permitted\n")
		if strings.Contains(msg, "person") || strings.Contains(msg, "secret") || !strings.Contains(msg, "Operation not permitted") ||
			!strings.Contains(msg, "…/bin/codex") || strings.Contains(msg, "BinaryOverride") != (override != "") {
			t.Fatal(msg)
		}
	}
}

func TestCodexSeatbeltSessionAncestors(t *testing.T) {
	host := evalOrAbs(t.TempDir())
	t.Setenv("HOME", host)
	for _, base := range []string{host, evalOrAbs(t.TempDir())} {
		state := filepath.Join(base, "node", "state")
		home := filepath.Join(state, "session-homes/open/codex/current")
		sibling := filepath.Join(filepath.Dir(home), "other/private")
		secure := filepath.Join(state, "ledger/secure/private")
		secret := filepath.Join(host, "private-marker")
		for _, p := range []string{sibling, secure, secret, filepath.Join(home, "own")} {
			seedMemory(t, p, "fixture")
		}
		spec := SandboxSpec{Zone: zone.Open, SandboxHome: home, SandboxTmp: t.TempDir(), Workdir: t.TempDir(), DeniedReadPaths: EffectiveDeniedReadPaths("", zone.Open, state, "", nil, nil)}
		exe, args, err := WrapWithOSSandbox("/bin/sh", []string{"-c", `cat "$HOME/own" >/dev/null || exit 1
for path do
 if cat "$path" >/dev/null 2>&1; then exit 2; fi
done
if ls "$HOME/.." >/dev/null 2>&1; then exit 3; fi
mkdir -p "$HOME/.codex" || exit 4
/usr/bin/sqlite3 -init /dev/null "$HOME/.codex/state_fixture.sqlite" 'CREATE TABLE probe(n); INSERT INTO probe VALUES(1);' || exit 5
/usr/bin/sqlite3 -init /dev/null "$HOME/.codex/state_fixture.sqlite" 'SELECT n FROM probe;' || exit 6`, "probe", sibling, secure, secret}, spec)
		if err != nil {
			t.Fatal(err)
		}
		profile := args[1]
		for dir := filepath.Dir(home); dir != base; dir = filepath.Dir(dir) {
			if strings.Contains(profile, fmt.Sprintf("(allow file-read* (subpath %q))", dir)) {
				t.Fatalf("broad grant %s", dir)
			}
			if base == host && !strings.Contains(profile, fmt.Sprintf("(allow file-read-metadata (literal %q))", dir)) {
				t.Fatalf("missing metadata %s", dir)
			}
		}
		if os.Getenv("NERV_TEST_RESIDENT_CLI") == "1" {
			cmd := exec.Command(exe, args...)
			cmd.Dir = spec.Workdir
			cmd.Env = []string{"HOME=" + home, "PATH=/bin:/usr/bin"}
			out, err := cmd.CombinedOutput()
			if err != nil || strings.TrimSpace(string(out)) != "1" {
				t.Errorf("host layout=%t: SQLite reopen or confinement failed (%v, sandbox_apply=%t)", base == host, err, strings.Contains(string(out), "sandbox_apply"))
			} else {
				t.Logf("host layout=%t: SQLite create/reopen OK, sibling, secure, host marker and parent listing denied", base == host)
			}
		}
	}
}
