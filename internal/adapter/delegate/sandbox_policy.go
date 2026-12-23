package delegate

import (
	"fmt"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

var ProtectedHarnessRelPaths = []string{
	".claude",
	".codex",
	".gemini",
	".opencode",
	".agents",
	".cursor",
	".vscode",
	".git",
	".git/hooks",
	".git/config",
	".github",
	".gitmodules",
	".gitattributes",
	".gitconfig",
	".nerv",
	"AGENTS.md",
	"CLAUDE.md",
	"GEMINI.md",
	"opencode.json",
	"opencode.jsonc",
	"nerv.toml",
}

// IsProtectedBasename reports whether a file or directory basename matches a protected agent/git control name (case-insensitively).
func IsProtectedBasename(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case ".claude", ".codex", ".gemini", ".opencode", ".agents", ".cursor", ".vscode",
		".git", ".github", ".gitmodules", ".gitattributes", ".gitconfig", ".nerv",
		"agents.md", "claude.md", "gemini.md", "opencode.json", "opencode.jsonc", "nerv.toml":
		return true
	default:
		return false
	}
}

// SandboxSpec describes filesystem read/write and network rules for WrapWithOSSandbox.
type SandboxSpec struct {
	PeerSocket              string
	Workdir                 string
	SandboxHome             string
	SandboxTmp              string   // dedicated per-run TMPDIR (replaces shared /tmp write access!)
	AllowedReadFiles        []string // explicit read-only files outside Workdir (e.g. consult/verify JSON schema)
	AllowedReadSubpaths     []string // explicit read-only directory subpaths outside Workdir (e.g. secure keychain/plugin dirs)
	ReadOnlyWorkdir         bool
	ConsultWritableRelPaths []string // optional validated non-protected relative paths inside Workdir writable during ReadOnlyWorkdir
	AllowProtectedWrites    bool     // true ONLY when task explicitly sets allow_protected_paths
	Zone                    zone.Zone
	AllowedLocalURL         string   // e.g. "http://127.0.0.1:54321"
	ExtraAllowedLocalPort   string   // optional single ephemeral loopback port for password-protected sidecar IPC inside the same sandbox
	ProxyUnixSocket         string   // Unix socket path bridged inside Linux bwrap --unshare-net
	EnforceOpenProxy        bool     // when true (open zone with allowed_domains), kernel blocks ALL direct egress except AllowedLocalURL!
	IsolateSecureNetwork    bool     // when true (airgapped / vpc-private tiers), kernel blocks ALL internet egress in secure zone!
	AllowHostLoopback       bool     // when true (secure native CLI mode), allows loopback to local model servers (e.g. 127.0.0.1:11434/2455)
	AllowHostKeychainRead   bool     // when true (secure native Claude CLI mode on macOS), allows read-only Keychain access
	DeniedReadPaths         []string // sensitive directories blocked at OS kernel level
}

// resolveConsultWritableAbsPaths validates and resolves workdir-relative consult writable paths
// into real absolute paths strictly inside realWork, rejecting protected paths and symlink escapes.
func resolveConsultWritableAbsPaths(realWork string, relPaths []string) ([]string, error) {
	if realWork == "" || len(relPaths) == 0 {
		return nil, nil
	}
	norm, err := archetype.NormalizeConsultWritablePaths(relPaths)
	if err != nil {
		return nil, err
	}
	if len(norm) == 0 {
		return nil, nil
	}
	cleanWork := evalOrAbs(realWork)
	validateResolvedInsideWork := func(rawRel, resolved string) error {
		relToWork, rErr := filepath.Rel(cleanWork, resolved)
		if rErr != nil {
			return fmt.Errorf("%w: %q cannot be resolved relative to workdir", archetype.ErrInvalidConsultWritablePath, rawRel)
		}
		slashRel := filepath.ToSlash(relToWork)
		if slashRel == "." || slashRel == ".." || strings.HasPrefix(slashRel, "../") || strings.HasPrefix(slashRel, "/") {
			return fmt.Errorf("%w: %q escapes workdir via symlink", archetype.ErrInvalidConsultWritablePath, rawRel)
		}
		for _, seg := range strings.Split(slashRel, "/") {
			if IsProtectedBasename(seg) {
				return fmt.Errorf("%w: %q resolves to protected path %q", archetype.ErrInvalidConsultWritablePath, rawRel, seg)
			}
		}
		return nil
	}
	out := make([]string, 0, len(norm))
	for _, rel := range norm {
		parts := strings.Split(rel, "/")
		cur := cleanWork
		for _, seg := range parts {
			cur = filepath.Join(cur, seg)
			fi, stErr := os.Lstat(cur)
			if stErr != nil {
				if os.IsNotExist(stErr) {
					break
				}
				return nil, fmt.Errorf("%w: inspect %q: %v", archetype.ErrInvalidConsultWritablePath, rel, stErr)
			}
			if fi.Mode()&os.ModeSymlink != 0 {
				resolved, eErr := filepath.EvalSymlinks(cur)
				if eErr != nil {
					return nil, fmt.Errorf("%w: symlink %q cannot be resolved: %v", archetype.ErrInvalidConsultWritablePath, rel, eErr)
				}
				if vErr := validateResolvedInsideWork(rel, resolved); vErr != nil {
					return nil, vErr
				}
			}
		}
		cand := filepath.Join(cleanWork, filepath.FromSlash(rel))
		if _, stErr := os.Lstat(cand); stErr == nil {
			resolved, eErr := filepath.EvalSymlinks(cand)
			if eErr != nil {
				return nil, fmt.Errorf("%w: resolve %q: %v", archetype.ErrInvalidConsultWritablePath, rel, eErr)
			}
			if vErr := validateResolvedInsideWork(rel, resolved); vErr != nil {
				return nil, vErr
			}
			out = append(out, resolved)
		} else {
			out = append(out, cand)
		}
	}
	return out, nil
}

// WrapWithOSSandbox wraps binPath and argv in an OS-level process sandbox (`sandbox-exec` on macOS,
// `bwrap` on Linux) enforcing read/write path confinement, per-run TMPDIR isolation, and zone/tier
// network egress rules on both macOS and Linux.
func WrapWithOSSandbox(binPath string, argv []string, spec SandboxSpec) (string, []string, error) {
	realWork := evalOrAbs(spec.Workdir)
	if spec.ReadOnlyWorkdir && realWork != "" && len(spec.ConsultWritableRelPaths) > 0 {
		if _, err := resolveConsultWritableAbsPaths(realWork, spec.ConsultWritableRelPaths); err != nil {
			return "", nil, err
		}
	}
	realHome := evalOrAbs(spec.SandboxHome)
	realRunTmp := evalOrAbs(spec.SandboxTmp)
	realSysTmp := evalOrAbs(os.TempDir())

	var realAllowedFiles []string
	for _, af := range spec.AllowedReadFiles {
		if strings.TrimSpace(af) != "" {
			realAllowedFiles = append(realAllowedFiles, evalOrAbs(af))
		}
	}

	var realDenied []string
	if hostHome, err := os.UserHomeDir(); err == nil && hostHome != "" {
		for _, sub := range []string{
			".ssh", ".aws", ".gnupg", ".kube", ".config/gcloud",
			".gemini", ".claude", ".claude.json",
			".codex/auth.json", ".codex/config.toml",
			"Library/Keychains",
			"Library/Application Support/Antigravity",
			"Library/Application Support/magi/plugin-data",
		} {
			if sub == "Library/Keychains" && spec.Zone == zone.Secure && spec.AllowHostKeychainRead {
				continue
			}
			p := filepath.Join(hostHome, sub)
			if _, stErr := os.Stat(p); stErr == nil {
				realDenied = append(realDenied, evalOrAbs(p))
			}
		}
	}
	for _, dp := range spec.DeniedReadPaths {
		if strings.TrimSpace(dp) != "" {
			realDenied = append(realDenied, evalOrAbs(dp))
		}
	}

	switch runtime.GOOS {
	case "darwin":
		sbBin, err := exec.LookPath("sandbox-exec")
		if err != nil {
			return "", nil, fmt.Errorf("darwin OS sandbox unavailable: %w", err)
		}
		profile := buildDarwinSeatbeltProfile(realWork, realHome, realRunTmp, realSysTmp, realAllowedFiles, realDenied, spec)
		wrapped := make([]string, 0, len(argv)+3)
		wrapped = append(wrapped, "-p", profile, binPath)
		wrapped = append(wrapped, argv...)
		return sbBin, wrapped, nil

	case "linux":
		bwrapBin, err := exec.LookPath("bwrap")
		if err != nil {
			return "", nil, fmt.Errorf("linux bwrap sandbox unavailable: %w", err)
		}
		if _, _, err := CheckBwrapSupport(bwrapBin); err != nil {
			return "", nil, err
		}
		bin, args, err := buildLinuxBwrapCommand(bwrapBin, binPath, argv, realWork, realHome, realRunTmp, realAllowedFiles, realDenied, spec)
		if err != nil || spec.Zone != zone.Open || spec.EnforceOpenProxy {
			return bin, args, err
		}
		return wrapOpenNetwork(bin, args, spec.SandboxTmp)

	default:
		return "", nil, fmt.Errorf("OS sandbox unsupported on GOOS=%s", runtime.GOOS)
	}
}

// MinBubblewrapVersion is the minimum Linux bubblewrap release required for `--perms`
// mount permission enforcement (`0111` non-listable traversal masks and `0000` vault lockout).

func OSSandboxSupported() bool {
	switch runtime.GOOS {
	case "darwin":
		_, err := exec.LookPath("sandbox-exec")
		return err == nil
	case "linux":
		p, err := exec.LookPath("bwrap")
		if err != nil {
			return false
		}
		_, _, err = CheckBwrapSupport(p)
		return err == nil
	default:
		return false
	}
}

// RootlessKit configures outbound networking in a private network namespace.
// slirp4netns refuses host loopback forwarding, while its DNS remains available.

func anyInsideDir(dir string, paths []string) bool {
	if dir == "" {
		return false
	}
	prefix := strings.TrimRight(dir, "/") + "/"
	for _, p := range paths {
		if p != "" && (p == dir || strings.HasPrefix(p, prefix)) {
			return true
		}
	}
	return false
}

func isParentOrEqual(a, b string) bool {
	return a == b
}

func evalOrAbs(p string) string {
	if strings.TrimSpace(p) == "" {
		return ""
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		abs = filepath.Clean(p)
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return real
	}
	// When a denied subdirectory does not exist yet at sandbox launch (e.g. `<state>/case-outputs/secure`
	// under `/var/folders/...` -> `/private/var/folders/...`), resolve symlinks on the nearest existing ancestor
	// so kernel path rules still match files created later during execution.
	curr := abs
	var tail []string
	for {
		parent := filepath.Dir(curr)
		if parent == curr {
			return abs
		}
		tail = append(tail, filepath.Base(curr))
		curr = parent
		if realAncestor, err := filepath.EvalSymlinks(curr); err == nil {
			slices.Reverse(tail)
			parts := append([]string{realAncestor}, tail...)
			return filepath.Join(parts...)
		}
	}
}
