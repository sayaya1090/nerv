package delegate

import (
	"fmt"
	"github.com/sayaya1090/nerv/internal/adapter/webcred"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
)

// Resolve once per launch so argv and the literal read grant follow the same
// release, even when a standalone update retargets "current" before exec.
func (d *CLIDelegate) sandboxExecutable(path string, z zone.Zone) (string, bool, error) {
	if runtime.GOOS != "darwin" || z != zone.Open || d.cfg.Harness != "codex" || d.cfg.DisableOSSandbox {
		return path, strings.TrimSpace(d.cfg.BinaryOverride) != "", nil
	}
	real, err := filepath.EvalSymlinks(path)
	if err == nil {
		real, err = filepath.Abs(real)
	}
	if err != nil {
		return "", false, fmt.Errorf("sandbox-exec: cannot resolve Codex executable")
	}
	info, err := os.Lstat(real)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
		return "", false, fmt.Errorf("sandbox-exec: Codex target must be a regular executable")
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || (stat.Uid != 0 && int(stat.Uid) != os.Geteuid()) || info.Mode().Perm()&0002 != 0 {
		return "", false, fmt.Errorf("sandbox-exec: unsafe Codex executable owner or permissions")
	}
	return real, true, nil
}

// Seatbelt can print the full host path before the harness answers RPC.
func (d *CLIDelegate) launchStderr(raw string) string {
	msg := strings.TrimSpace(raw)
	if d.cfg.Harness != "codex" || !strings.Contains(msg, "sandbox-exec: execvp() of ") {
		return msg
	}
	source := "PATH"
	if d.cfg.BinaryOverride != "" {
		source = "BinaryOverride"
	}
	target := "<executable>"
	if strings.Contains(msg, "/.codex/packages/standalone/releases/") {
		target = "~/.codex/packages/standalone/releases/…/bin/codex"
	}
	reason := "launch failed"
	for _, cause := range []string{"Operation not permitted", "Permission denied", "No such file or directory", "Exec format error"} {
		if strings.HasSuffix(msg, ": "+cause) {
			reason = cause
			break
		}
	}
	return fmt.Sprintf("sandbox-exec: Codex execvp (%s, %s): %s", source, target, reason)
}

// Keep the canonical path short enough for Darwin's 104-byte sockaddr_un.sun_path.
// The coordinator creates this vault before applying Seatbelt to the child.
func darwinRunTempRoot() string {
	return fmt.Sprintf("/private/tmp/nerv-tmp-%d", os.Getuid())
}

func checkPrivateTempDir(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !info.IsDir() || !ok || int(stat.Uid) != os.Getuid() || info.Mode().Perm() != 0700 {
		return fmt.Errorf("unsafe sandbox temp directory %q: expected owned 0700 directory", path)
	}
	return nil
}

func makeDarwinRunTemp(root string) (string, error) {
	// Never chmod or follow an existing entry in the shared sticky directory.
	if err := os.Mkdir(root, 0700); err != nil && !os.IsExist(err) {
		return "", fmt.Errorf("create Darwin sandbox temp root: %w", err)
	}
	if err := checkPrivateTempDir(root); err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp(root, "nw-")
	if err != nil {
		return "", fmt.Errorf("create Darwin sandbox temp: %w", err)
	}
	if err := checkPrivateTempDir(dir); err != nil {
		os.RemoveAll(dir)
		return "", err
	}
	return dir, nil
}

func buildDarwinSeatbeltProfile(
	realWork, realHome, realRunTmp, _ string,
	allowedReadFiles, deniedReads []string,
	spec SandboxSpec,
) string {
	var b strings.Builder
	b.WriteString("(version 1)\n")
	b.WriteString("(allow default)\n")

	// 1. Isolate NERV's coordinator runtime root (`nerv-runtime-<uid>`, holding all schemas and sibling runs'
	//    HOME/TMPDIR) AND (in open zone) the entire host Home directory (~) by default, then re-allow ONLY
	//    this run's declared Workdir, isolated HOME, isolated TMPDIR, and explicit schema/binary files!
	if rtRoot, err := NervRuntimeTempRoot(); err == nil {
		realRTRoot := evalOrAbs(rtRoot)
		fmt.Fprintf(&b, "(deny file-read* (subpath %q))\n", realRTRoot)
		fmt.Fprintf(&b, "(allow file-read-metadata (literal %q))\n", realRTRoot)
	}
	if spec.Zone == zone.Open {
		if hostHome, err := os.UserHomeDir(); err == nil && hostHome != "" {
			realHostHome := evalOrAbs(hostHome)
			fmt.Fprintf(&b, "(deny file-read* (subpath %q))\n", realHostHome)
			fmt.Fprintf(&b, "(allow file-read-metadata (literal %q))\n", realHostHome)
			// SQLite resolves every ancestor, including the gap above session-homes.
			// Only stat exact directories, never list them or read siblings.
			if strings.HasPrefix(realHome, realHostHome+string(filepath.Separator)) {
				for dir := filepath.Dir(realHome); dir != realHostHome && dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
					fmt.Fprintf(&b, "(allow file-read-metadata (literal %q))\n", dir)
				}
			}
		}
	}
	if realWork != "" {
		fmt.Fprintf(&b, "(allow file-read* (subpath %q))\n", realWork)
	}
	if realHome != "" {
		fmt.Fprintf(&b, "(allow file-read* (subpath %q))\n", realHome)
	}
	for _, rf := range allowedReadFiles {
		if rf != "" {
			fmt.Fprintf(&b, "(allow file-read-metadata (literal %q))\n", filepath.Dir(rf))
			fmt.Fprintf(&b, "(allow file-read* (literal %q))\n", rf)
		}
	}
	for _, sub := range spec.AllowedReadSubpaths {
		if sub != "" {
			realSub := evalOrAbs(sub)
			fmt.Fprintf(&b, "(allow file-read* (subpath %q))\n", realSub)
		}
	}

	// All workers share a UID. Deny sibling reads after broad read grants,
	// including for workers with a different temp layout (e.g. resident Magi).
	fmt.Fprintf(&b, "(deny file-read* (subpath %q))\n", darwinRunTempRoot())
	fmt.Fprintf(&b, "(allow file-read-metadata (literal %q))\n", darwinRunTempRoot())
	if realRunTmp != "" {
		fmt.Fprintf(&b, "(allow file-read* (subpath %q))\n", realRunTmp)
	}

	// 2. Kernel-enforced Read Confinement: block host credential dirs (~/.ssh, ~/.aws, ...) AND
	//    all zone-forbidden paths (internal repository, secure ledgers, nerv.toml) AFTER tmp rules so deny wins!
	for _, dp := range deniedReads {
		if dp == "" || dp == realWork || dp == realHome || dp == realRunTmp {
			continue
		}
		if info, err := os.Stat(dp); err == nil && !info.IsDir() {
			fmt.Fprintf(&b, "(deny file-read* (literal %q))\n", dp)
		} else {
			fmt.Fprintf(&b, "(deny file-read* (subpath %q))\n", dp)
		}
		if realHome != "" && strings.HasPrefix(realHome, dp+string(filepath.Separator)) {
			for anc := filepath.Dir(realHome); len(anc) >= len(dp) && strings.HasPrefix(anc, dp); anc = filepath.Dir(anc) {
				fmt.Fprintf(&b, "(allow file-read-metadata (literal %q))\n", anc)
				if anc == dp {
					break
				}
			}
			fmt.Fprintf(&b, "(allow file-read* (subpath %q))\n", realHome)
		}
	}

	// Resolve the /tmp parent even before the web credential directory exists.
	fmt.Fprintf(&b, "(deny file-read* (subpath %q))\n", filepath.Join(evalOrAbs(filepath.Dir(webcred.Directory())), filepath.Base(webcred.Directory())))

	// 3. Kernel-enforced Write Confinement:
	//    NEVER allow writes to global /tmp or os.TempDir()!
	//    Writes are restricted strictly to /dev/null, this run's isolated HOME, this run's isolated TMPDIR,
	//    and (for Execute only) realWork!
	b.WriteString("(deny file-write*)\n")
	b.WriteString("(allow file-write* (literal \"/dev/null\") (literal \"/dev/ptmx\") (literal \"/dev/tty\") (regex #\"^/dev/ttys[0-9]+$\"))\n")
	b.WriteString("(allow file-ioctl (literal \"/dev/ptmx\") (literal \"/dev/tty\") (regex #\"^/dev/ttys[0-9]+$\"))\n")
	b.WriteString("(allow pseudo-tty)\n")
	if realHome != "" {
		fmt.Fprintf(&b, "(allow file-write* (subpath %q))\n", realHome)
	}
	if realRunTmp != "" {
		fmt.Fprintf(&b, "(allow file-write* (subpath %q))\n", realRunTmp)
	}
	if !spec.ReadOnlyWorkdir && realWork != "" {
		fmt.Fprintf(&b, "(allow file-write* (subpath %q))\n", realWork)
		if !spec.AllowProtectedWrites {
			for _, rel := range ProtectedHarnessRelPaths {
				cand := filepath.Join(realWork, filepath.FromSlash(rel))
				fmt.Fprintf(&b, "(deny file-write* (literal %q))\n", cand)
				fmt.Fprintf(&b, "(deny file-write* (subpath %q))\n", cand)
			}
		}
	} else if spec.ReadOnlyWorkdir && realWork != "" && len(spec.ConsultWritableRelPaths) > 0 {
		if writablePaths, wErr := resolveConsultWritableAbsPaths(realWork, spec.ConsultWritableRelPaths); wErr == nil {
			for _, wp := range writablePaths {
				fmt.Fprintf(&b, "(allow file-write* (literal %q))\n", wp)
				fmt.Fprintf(&b, "(allow file-write* (subpath %q))\n", wp)
			}
		}
	}

	// 4. Kernel-enforced Network Egress Confinement:
	//    - airgapped / vpc-private (`IsolateSecureNetwork`) or open `EnforceOpenProxy`: block ALL internet AND host Unix-socket
	//      outbound except the single authorized local TCP proxy port (`localhost:<port>`).
	//    - hybrid-zones default (`!IsolateSecureNetwork`): allow public internet research/package/GitHub queries while
	//      blocking unauthorized host loopback ports (unless `AllowHostLoopback` is set for native local CLI model servers).
	if (spec.Zone == zone.Secure && spec.IsolateSecureNetwork) || spec.EnforceOpenProxy {
		b.WriteString("(deny network-outbound)\n")
		if port := extractLoopbackPort(spec.AllowedLocalURL); port != "" {
			fmt.Fprintf(&b, "(allow network-outbound (remote ip \"localhost:%s\"))\n", port)
		}
		if strings.TrimSpace(spec.ExtraAllowedLocalPort) != "" {
			fmt.Fprintf(&b, "(allow network-outbound (remote ip \"localhost:%s\"))\n", strings.TrimSpace(spec.ExtraAllowedLocalPort))
		}
	} else if spec.Zone == zone.Open || (spec.Zone == zone.Secure && !spec.AllowHostLoopback) {
		b.WriteString("(deny network-outbound (remote ip \"localhost:*\"))\n")
		if isLoopbackHost(spec.AllowedLocalURL) {
			if port := extractLoopbackPort(spec.AllowedLocalURL); port != "" {
				fmt.Fprintf(&b, "(allow network-outbound (remote ip \"localhost:%s\"))\n", port)
			}
		}
		if strings.TrimSpace(spec.ExtraAllowedLocalPort) != "" {
			fmt.Fprintf(&b, "(allow network-outbound (remote ip \"localhost:%s\"))\n", strings.TrimSpace(spec.ExtraAllowedLocalPort))
		}
	}
	if spec.PeerSocket != "" {
		fmt.Fprintf(&b, "(allow network-outbound (remote unix-socket (path-literal %q)))\n", spec.PeerSocket)
	}

	if socket := os.Getenv("NERV_OPEN_CODEX_BROKER_SOCKET"); filepath.IsAbs(socket) {
		fmt.Fprintf(&b, "(deny network-outbound (remote unix-socket (path-literal %q)))\n", socket)
	}
	return b.String()
}
