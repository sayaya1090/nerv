package delegate

import (
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/zone"
)

// baseSafeEnvKeys lists the minimal OS environment variables inherited by Delegate subprocesses.
// All secret-bearing keys (*_KEY, *_TOKEN, *_SECRET, *_PASSWORD, AWS_*, GITHUB_*, etc.) are stripped.
var baseSafeEnvKeys = map[string]bool{
	"PATH":    true,
	"HOME":    true,
	"USER":    true,
	"LOGNAME": true,
	"SHELL":   true,
	"TMPDIR":  true,
	"LANG":    true,
	"LC_ALL":  true,
	"TERM":    true,
}

// BuildSanitizedEnv constructs a clean environment slice for child Delegate processes so host API keys,
// cloud credentials, and tokens never leak across security Zones (ARCHITECTURE.md §3.1).
func BuildSanitizedEnv(parentEnv []string, z zone.Zone, ep zone.EndpointProfile, extraPassPrefixes []string) []string {
	out := make([]string, 0, 16)
	for _, kv := range parentEnv {
		k, _, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		upper := strings.ToUpper(k)
		if isSecretEnvName(upper) {
			continue
		}
		if baseSafeEnvKeys[k] || hasAnyPrefix(k, extraPassPrefixes) {
			out = append(out, kv)
		}
	}
	if z != "" {
		out = append(out, "NERV_ZONE="+string(z))
	}
	if ep.BaseURL != "" {
		out = append(out, "NERV_ENDPOINT_URL="+ep.BaseURL)
	}
	return out
}

func isSecretEnvName(upper string) bool {
	for _, suf := range []string{"_KEY", "_TOKEN", "_SECRET", "_PASSWORD", "_CREDENTIAL", "_CREDENTIALS"} {
		if strings.HasSuffix(upper, suf) {
			return true
		}
	}
	for _, pfx := range []string{"AWS_", "GITHUB_", "OPENAI_", "ANTHROPIC_", "GEMINI_", "GOOGLE_API_"} {
		if strings.HasPrefix(upper, pfx) {
			return true
		}
	}
	return false
}

func hasAnyPrefix(s string, prefixes []string) bool {
	for _, p := range prefixes {
		if p != "" && strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

// WrapWithOSSandbox wraps binPath and argv in an OS-level process sandbox (`sandbox-exec` on macOS,
// `bwrap` on Linux) enforcing filesystem write confinement and secure-zone network egress isolation.
func WrapWithOSSandbox(
	binPath string,
	argv []string,
	workdir string,
	readOnly bool,
	z zone.Zone,
	ep zone.EndpointProfile,
) (string, []string, error) {
	realWork, err := filepath.EvalSymlinks(workdir)
	if err != nil {
		realWork, err = filepath.Abs(workdir)
		if err != nil {
			return "", nil, err
		}
	}
	realTmp, _ := filepath.EvalSymlinks(os.TempDir())
	if realTmp == "" {
		realTmp = "/tmp"
	}

	switch runtime.GOOS {
	case "darwin":
		sbBin, err := exec.LookPath("sandbox-exec")
		if err != nil {
			return "", nil, fmt.Errorf("darwin OS sandbox unavailable: %w", err)
		}
		profile := buildDarwinSeatbeltProfile(realWork, realTmp, readOnly, z, ep)
		wrapped := make([]string, 0, len(argv)+3)
		wrapped = append(wrapped, "-p", profile, binPath)
		wrapped = append(wrapped, argv...)
		return sbBin, wrapped, nil

	case "linux":
		bwrapBin, err := exec.LookPath("bwrap")
		if err != nil {
			return "", nil, fmt.Errorf("linux bwrap sandbox unavailable: %w", err)
		}
		wrapped := []string{"--ro-bind", "/", "/", "--dev", "/dev", "--proc", "/proc", "--tmpfs", "/tmp"}
		if !readOnly {
			wrapped = append(wrapped, "--bind", realWork, realWork)
		}
		if z == zone.Secure && isLoopbackOrEmptyEndpoint(ep.BaseURL) {
			wrapped = append(wrapped, "--unshare-net")
		}
		wrapped = append(wrapped, "--", binPath)
		wrapped = append(wrapped, argv...)
		return bwrapBin, wrapped, nil

	default:
		return "", nil, fmt.Errorf("OS sandbox unsupported on GOOS=%s", runtime.GOOS)
	}
}

func buildDarwinSeatbeltProfile(realWork, realTmp string, readOnly bool, z zone.Zone, ep zone.EndpointProfile) string {
	var b strings.Builder
	b.WriteString("(version 1)\n")
	b.WriteString("(allow default)\n")

	// Filesystem write confinement: Consult/Verify cannot write anywhere except /dev/null;
	// Execute can write ONLY inside its isolated Cell directory and temporary scratch space.
	b.WriteString("(deny file-write*)\n")
	b.WriteString("(allow file-write* (literal \"/dev/null\"))\n")
	if !readOnly {
		fmt.Fprintf(&b, "(allow file-write* (subpath %q))\n", realWork)
		fmt.Fprintf(&b, "(allow file-write* (subpath %q))\n", realTmp)
		b.WriteString("(allow file-write* (subpath \"/private/tmp\"))\n")
	}

	// Process-tree network egress confinement for secure Zone on loopback/offline endpoints.
	if z == zone.Secure && isLoopbackOrEmptyEndpoint(ep.BaseURL) {
		b.WriteString("(deny network-outbound)\n")
		b.WriteString("(allow network-outbound (remote ip \"localhost:*\"))\n")
		b.WriteString("(allow network-unix)\n")
	}
	return b.String()
}

func isLoopbackOrEmptyEndpoint(raw string) bool {
	if strings.TrimSpace(raw) == "" {
		return true
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	host := u.Hostname()
	return host == "127.0.0.1" || host == "localhost" || host == "::1"
}
