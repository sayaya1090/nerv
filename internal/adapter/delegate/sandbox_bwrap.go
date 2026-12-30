package delegate

import (
	"context"
	"fmt"
	"github.com/sayaya1090/nerv/internal/adapter/webcred"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const MinBubblewrapVersion = "0.5.0"

type bwrapProbeCacheEntry struct {
	modTime       time.Time
	size          int64
	version       string
	supportsPerms bool
	err           error
}

var (
	bwrapProbeMu    sync.Mutex
	bwrapProbeCache = map[string]bwrapProbeCacheEntry{}
)

// CheckBwrapSupport probes `bwrapBin` (`--version`, falling back to `--help`) and verifies
// that it supports `--perms` (bubblewrap >= 0.5.0). Results are cached per binary path+stat
// so repeated sandbox launches incur zero extra subprocess overhead.
func CheckBwrapSupport(bwrapBin string) (string, bool, error) {
	bin := strings.TrimSpace(bwrapBin)
	if bin == "" {
		return "", false, fmt.Errorf("linux bwrap sandbox unavailable: empty bwrap binary path")
	}
	var modTime time.Time
	var size int64
	hasStat := false
	if fi, err := os.Stat(bin); err == nil {
		modTime = fi.ModTime()
		size = fi.Size()
		hasStat = true
		bwrapProbeMu.Lock()
		if ent, ok := bwrapProbeCache[bin]; ok && ent.modTime.Equal(modTime) && ent.size == size {
			bwrapProbeMu.Unlock()
			return ent.version, ent.supportsPerms, ent.err
		}
		bwrapProbeMu.Unlock()
	}

	ver, supportsPerms, probeErr := probeBwrapBinary(bin)
	if hasStat {
		bwrapProbeMu.Lock()
		bwrapProbeCache[bin] = bwrapProbeCacheEntry{
			modTime:       modTime,
			size:          size,
			version:       ver,
			supportsPerms: supportsPerms,
			err:           probeErr,
		}
		bwrapProbeMu.Unlock()
	}
	return ver, supportsPerms, probeErr
}

func probeBwrapBinary(bwrapBin string) (string, bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, vErr := exec.CommandContext(ctx, bwrapBin, "--version").CombinedOutput()
	if vErr == nil {
		if maj, min, _, raw, ok := parseBwrapVersion(string(out)); ok {
			if bwrapVersionSupportsPerms(maj, min) {
				return raw, true, nil
			}
			return raw, false, fmt.Errorf(
				"linux bwrap sandbox requires bubblewrap >= %s (for --perms), found %s at %s; upgrade bubblewrap or place bwrap >= %s earlier in PATH",
				MinBubblewrapVersion, raw, bwrapBin, MinBubblewrapVersion,
			)
		}
	}
	helpCtx, helpCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer helpCancel()
	helpOut, hErr := exec.CommandContext(helpCtx, bwrapBin, "--help").CombinedOutput()
	if hErr == nil && strings.Contains(string(helpOut), "--perms") {
		return "", true, nil
	}
	if vErr != nil {
		return "", false, fmt.Errorf("linux bwrap sandbox probe failed (%s --version): %w", bwrapBin, vErr)
	}
	return "", false, fmt.Errorf(
		"linux bwrap sandbox requires bubblewrap >= %s with --perms support (%s)",
		MinBubblewrapVersion, bwrapBin,
	)
}

func parseBwrapVersion(output string) (major, minor, patch int, raw string, ok bool) {
	for _, field := range strings.Fields(output) {
		cand := strings.TrimPrefix(strings.TrimSpace(field), "v")
		cand = strings.TrimRight(cand, ",;)")
		parts := strings.Split(cand, ".")
		if len(parts) < 2 || len(parts) > 3 {
			continue
		}
		maj, err1 := strconv.Atoi(parts[0])
		min, err2 := strconv.Atoi(parts[1])
		if err1 != nil || err2 != nil || maj < 0 || min < 0 {
			continue
		}
		pat := 0
		if len(parts) == 3 {
			pStr := parts[2]
			if idx := strings.IndexAny(pStr, "-+"); idx > 0 {
				pStr = pStr[:idx]
			}
			p, err3 := strconv.Atoi(pStr)
			if err3 != nil || p < 0 {
				continue
			}
			pat = p
		}
		return maj, min, pat, cand, true
	}
	return 0, 0, 0, "", false
}

func bwrapVersionSupportsPerms(major, minor int) bool {
	return major > 0 || (major == 0 && minor >= 5)
}

// OSSandboxSupported reports whether the current OS kernel sandbox wrapper (`sandbox-exec` on macOS,
// `bwrap` >= 0.5.0 on Linux) is available on PATH.

func wrapOpenNetwork(bin string, args []string, sandboxTmp string) (string, []string, error) {
	kit, err := exec.LookPath("rootlesskit")
	if err != nil {
		return "", nil, fmt.Errorf("open Linux network sandbox requires rootlesskit and slirp4netns: %w", err)
	}
	// RootlessKit creates its private API socket below TMPDIR. Keep that path
	// short, then restore the delegate's per-run TMPDIR inside bubblewrap.
	// The delegate runs as namespace root under RootlessKit. Drop its inherited
	// capabilities so directory permissions also apply to that process.
	wrapped := []string{"TMPDIR=/tmp", kit, "--net=slirp4netns", "--disable-host-loopback", "--copy-up=/etc", "--", bin, "--cap-drop", "ALL"}
	if sandboxTmp != "" {
		wrapped = append(wrapped, "--setenv", "TMPDIR", sandboxTmp)
	} else {
		wrapped = append(wrapped, "--unsetenv", "TMPDIR")
	}
	return "/usr/bin/env", append(wrapped, args...), nil
}

func buildLinuxBwrapCommand(
	bwrapBin, binPath string,
	argv []string,
	realWork, realHome, realRunTmp string,
	realAllowedFiles, realDenied []string,
	spec SandboxSpec,
) (string, []string, error) {
	// Mount an empty private tmpfs over /tmp (and realSysTmp if distinct) so shared temp dirs,
	// verdict schemas, and sibling agent homes are completely invisible inside the container!
	wrapped := []string{"--ro-bind", "/", "/", "--dev", "/dev", "--proc", "/proc", "--tmpfs", "/tmp"}
	sysTmp := evalOrAbs(os.TempDir())
	if sysTmp != "" && sysTmp != "/tmp" {
		wrapped = append(wrapped, "--tmpfs", sysTmp)
	}
	// Declarative Home-directory default-deny in open Zone: ALWAYS mask the ENTIRE host ~ with --tmpfs
	// (even when Workdir/SandboxHome live nested under ~/IdeaProjects/nerv/..., preventing sibling
	// ~/IdeaProjects/<other-repo> leakage!), then re-mount ONLY the exact declared Workdir/Home/Tmp/Binary paths below!
	var bindHostBin string
	if spec.Zone == zone.Open {
		if hostHome, err := os.UserHomeDir(); err == nil && hostHome != "" {
			realHostHome := evalOrAbs(hostHome)
			if realHostHome != "" && realHostHome != "/" {
				// Allow traversal to explicitly mounted children without listing the host home.
				wrapped = append(wrapped, "--perms", "0111", "--tmpfs", realHostHome)
				realBin := evalOrAbs(binPath)
				if strings.HasPrefix(realBin, strings.TrimRight(realHostHome, "/")+"/") {
					bindHostBin = realBin
				}
			}
		}
	}
	for _, dp := range realDenied {
		if dp == "" || dp == realWork || dp == realHome || dp == realRunTmp {
			continue
		}
		if info, stErr := os.Stat(dp); stErr == nil {
			if info.IsDir() {
				wrapped = append(wrapped, "--perms", "0111", "--tmpfs", dp)
			} else {
				wrapped = append(wrapped, "--ro-bind", "/dev/null", dp)
			}
		}
	}
	if realHome != "" {
		wrapped = append(wrapped, "--bind", realHome, realHome)
	}
	if realRunTmp != "" {
		wrapped = append(wrapped, "--bind", realRunTmp, realRunTmp)
	}
	if spec.ReadOnlyWorkdir {
		wrapped = append(wrapped, "--ro-bind", realWork, realWork)
		if realWork != "" && len(spec.ConsultWritableRelPaths) > 0 {
			writablePaths, wErr := resolveConsultWritableAbsPaths(realWork, spec.ConsultWritableRelPaths)
			if wErr != nil {
				return "", nil, wErr
			}
			for _, wp := range writablePaths {
				if _, stErr := os.Lstat(wp); os.IsNotExist(stErr) {
					if mkErr := os.MkdirAll(wp, 0o755); mkErr != nil {
						return "", nil, fmt.Errorf("create consult writable path %q: %w", wp, mkErr)
					}
				}
			}
			// Re-verify after ensuring directories exist so symlinks cannot escape.
			writablePaths, wErr = resolveConsultWritableAbsPaths(realWork, spec.ConsultWritableRelPaths)
			if wErr != nil {
				return "", nil, wErr
			}
			for _, wp := range writablePaths {
				wrapped = append(wrapped, "--bind", wp, wp)
			}
		}
	} else {
		wrapped = append(wrapped, "--bind", realWork, realWork)
		if !spec.AllowProtectedWrites && realWork != "" {
			boundSet := make(map[string]bool)
			// Note: in bubblewrap (`bwrap`), `--ro-bind /dev/null <dest>` inside a writable `--bind realWork realWork`
			// calls `ensure_file` / `ensure_dir` (`creat`/`mkdir`) on the underlying git worktree directory, which would
			// pollute the worktree with empty `AGENTS.md`/`.claude` inodes and trigger false tamper alerts. Therefore,
			// kernel `--ro-bind` locks all existing protected files/dirs in place, while newly created protected paths
			// are unconditionally caught and discarded before any commit/artifact extraction by `diffProtectedCellPaths`.
			bindRO := func(cand string) {
				if boundSet[cand] {
					return
				}
				if _, stErr := os.Lstat(cand); stErr == nil {
					boundSet[cand] = true
					wrapped = append(wrapped, "--ro-bind", cand, cand)
				}
			}
			// Note: we cannot mount all of `.git` read-only if it is a directory where git needs index locks inside worktree?
			// Wait: in a git worktree, `<realWork>/.git` is a regular pointer file (`gitdir: ...`), so mounting `<realWork>/.git` read-only when it is a regular file protects the worktree pointer while keeping `.git/hooks` and `.git/config` read-only when `.git` is a directory!
			for _, rel := range ProtectedHarnessRelPaths {
				cand := filepath.Join(realWork, filepath.FromSlash(rel))
				if rel == ".git" {
					if fi, stErr := os.Lstat(cand); stErr == nil && !fi.IsDir() {
						bindRO(cand)
					}
					continue
				}
				bindRO(cand)
			}
			_ = filepath.WalkDir(realWork, func(p string, d os.DirEntry, wErr error) error {
				if wErr != nil || p == realWork {
					return nil
				}
				base := filepath.Base(p)
				if strings.EqualFold(base, ".git") {
					if !d.IsDir() {
						bindRO(p)
					}
					if d.IsDir() {
						return filepath.SkipDir
					}
					return nil
				}
				if IsProtectedBasename(base) {
					bindRO(p)
					if d.IsDir() {
						return filepath.SkipDir
					}
				}
				return nil
			})
		}
	}
	for _, rf := range realAllowedFiles {
		if _, stErr := os.Stat(rf); stErr == nil {
			wrapped = append(wrapped, "--ro-bind", rf, rf)
		}
	}
	if bindHostBin != "" {
		if _, stErr := os.Stat(bindHostBin); stErr == nil {
			wrapped = append(wrapped, "--ro-bind", bindHostBin, bindHostBin)
		}
	}

	// Keep the credential vault hidden even when a workdir bind exposes part of /tmp or ~.
	wrapped = append(wrapped, "--perms", "0000", "--tmpfs", webcred.Directory())

	// A network namespace does not block filesystem Unix sockets.
	if socket := os.Getenv("NERV_OPEN_CODEX_BROKER_SOCKET"); filepath.IsAbs(socket) && filepath.Dir(socket) != "/" {
		wrapped = append(wrapped, "--perms", "0000", "--tmpfs", filepath.Dir(socket))
	}

	// Linux network namespace isolation (`--unshare-net`) applies when `IsolateSecureNetwork` (airgapped / vpc-private)
	// or `EnforceOpenProxy` (open zone with `allowed_domains`) is active; in hybrid-zones default mode, public outbound
	// research/package/GitHub queries work directly while host credentials and vaults remain hidden.
	isolateNet := (spec.Zone == zone.Secure && spec.IsolateSecureNetwork) || spec.EnforceOpenProxy
	if isolateNet {
		wrapped = append(wrapped, "--unshare-net")
		port := extractLoopbackPort(spec.AllowedLocalURL)
		if port != "" && spec.ProxyUnixSocket != "" {
			realSock := evalOrAbs(spec.ProxyUnixSocket)
			sockDir := filepath.Dir(realSock)
			wrapped = append(wrapped, "--bind", sockDir, sockDir)
			relayBin, relayArgs, err := buildInNamespaceUnixRelay(port, realSock, binPath, argv)
			if err != nil {
				return "", nil, err
			}
			wrapped = append(wrapped, "--", relayBin)
			wrapped = append(wrapped, relayArgs...)
			return bwrapBin, wrapped, nil
		}
	}

	wrapped = append(wrapped, "--", binPath)
	wrapped = append(wrapped, argv...)
	return bwrapBin, wrapped, nil
}

// buildInNamespaceUnixRelay constructs the command run INSIDE `bwrap --unshare-net` that binds
// `127.0.0.1:<port>` on the isolated container loopback interface, forwards accepted streams to
// `unixSock` (the host EgressProxyHandle), and executes `binPath argv...`.
func buildInNamespaceUnixRelay(port, unixSock, binPath string, argv []string) (string, []string, error) {
	if selfExe, err := os.Executable(); err == nil && strings.HasSuffix(filepath.Base(selfExe), "nerv") {
		args := []string{"__netbridge", "-port", port, "-unix", unixSock, "--", binPath}
		args = append(args, argv...)
		return selfExe, args, nil
	}
	if pyBin, err := exec.LookPath("python3"); err == nil {
		const pyRelay = `import os, socket, sys, threading, subprocess
port, usock = int(sys.argv[1]), sys.argv[2]
cmd = sys.argv[3:]
srv = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
srv.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
srv.bind(("127.0.0.1", port))
srv.listen(32)
def pipe(a, b):
    try:
        while True:
            d = a.recv(16384)
            if not d: break
            b.sendall(d)
    except Exception: pass
    finally:
        try: a.close()
        except Exception: pass
        try: b.close()
        except Exception: pass
def accept_loop():
    while True:
        try: c, _ = srv.accept()
        except Exception: break
        u = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        u.connect(usock)
        threading.Thread(target=pipe, args=(c, u), daemon=True).start()
        threading.Thread(target=pipe, args=(u, c), daemon=True).start()
threading.Thread(target=accept_loop, daemon=True).start()
sys.exit(subprocess.call(cmd))`
		args := []string{"-c", pyRelay, port, unixSock, binPath}
		args = append(args, argv...)
		return pyBin, args, nil
	}
	if socatBin, err := exec.LookPath("socat"); err == nil {
		shBin, shErr := exec.LookPath("sh")
		if shErr == nil {
			script := fmt.Sprintf(`"%s" TCP-LISTEN:%s,bind=127.0.0.1,fork,reuseaddr UNIX-CONNECT:"%s" & exec "$@"`, socatBin, port, unixSock)
			args := []string{"-c", script, "sh", binPath}
			args = append(args, argv...)
			return shBin, args, nil
		}
	}
	return "", nil, fmt.Errorf("linux secure sandbox requires nerv binary, python3, or socat for --unshare-net unix-socket relay")
}
