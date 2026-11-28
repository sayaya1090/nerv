package delegate

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/zone"
)

var baseSafeEnvKeys = map[string]bool{
	"PATH":    true,
	"USER":    true,
	"LOGNAME": true,
	"SHELL":   true,
	"TMPDIR":  true,
	"LANG":    true,
	"LC_ALL":  true,
	"TERM":    true,
}

// BuildSanitizedEnv constructs a clean environment slice for child Delegate processes:
//   - Strips ALL ambient host secret keys (*_KEY, *_TOKEN, *_SECRET, AWS_*, GITHUB_*, OPENAI_*, etc.).
//   - Sets an isolated per-run HOME (`sandboxHome`) so CLI state files never touch real ~/.ssh or ~/.claude.
//   - Injects NERV_ENDPOINT_URL (pointed at the local egress proxy when active).
//   - Only if ep.AuthEnv is explicitly authorized on the EndpointProfile AND no proxy is used, forwards that single token.
func BuildSanitizedEnv(
	parentEnv []string,
	sandboxHome string,
	z zone.Zone,
	ep zone.EndpointProfile,
	effectiveEndpointURL string,
	extraPassPrefixes []string,
) []string {
	out := make([]string, 0, 16)
	var explicitAuthKV string
	for _, kv := range parentEnv {
		k, _, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		if ep.AuthEnv != "" && k == ep.AuthEnv {
			explicitAuthKV = kv
		}
		upper := strings.ToUpper(k)
		if isSecretEnvName(upper) {
			continue
		}
		if baseSafeEnvKeys[k] || hasAnyPrefix(k, extraPassPrefixes) {
			out = append(out, kv)
		}
	}
	if sandboxHome != "" {
		out = append(out, "HOME="+sandboxHome)
	}
	if z != "" {
		out = append(out, "NERV_ZONE="+string(z))
	}
	if effectiveEndpointURL != "" {
		out = append(out, "NERV_ENDPOINT_URL="+effectiveEndpointURL)
	} else if ep.BaseURL != "" {
		out = append(out, "NERV_ENDPOINT_URL="+ep.BaseURL)
	}
	// When running in open zone with an explicit operator-configured AuthEnv (not proxied), forward that single variable.
	if z == zone.Open && explicitAuthKV != "" {
		out = append(out, explicitAuthKV)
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

// StartEndpointEgressProxy launches an ephemeral loopback HTTP reverse proxy (`127.0.0.1:0`) that
// forwards requests EXCLUSIVELY to ep.BaseURL (injecting Bearer credentials from ep.AuthEnv outside
// the sandboxed child process). This allows the OS kernel sandbox (`sandbox-exec`) in zone.Secure
// to block ALL internet outbound traffic except `127.0.0.1:<proxyPort>` even for remote VPC endpoints!
func StartEndpointEgressProxy(ep zone.EndpointProfile) (localURL string, closeFn func(), err error) {
	if strings.TrimSpace(ep.BaseURL) == "" || (isLoopbackEndpoint(ep.BaseURL) && strings.TrimSpace(ep.AuthEnv) == "") {
		return ep.BaseURL, func() {}, nil
	}
	target, err := url.Parse(ep.BaseURL)
	if err != nil || target.Scheme == "" || target.Host == "" {
		return "", nil, fmt.Errorf("invalid endpoint base_url %q", ep.BaseURL)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	origDirector := proxy.Director
	authToken := ""
	if ep.AuthEnv != "" {
		authToken = os.Getenv(ep.AuthEnv)
	}
	proxy.Director = func(req *http.Request) {
		origDirector(req)
		req.Host = target.Host
		if authToken != "" && req.Header.Get("Authorization") == "" {
			req.Header.Set("Authorization", "Bearer "+authToken)
		}
	}
	srv := &http.Server{Handler: proxy}
	go func() { _ = srv.Serve(ln) }()
	return "http://" + ln.Addr().String(), func() { _ = srv.Close() }, nil
}

// SandboxSpec describes filesystem read/write and network rules for WrapWithOSSandbox.
type SandboxSpec struct {
	Workdir         string
	SandboxHome     string
	ReadOnlyWorkdir bool
	Zone            zone.Zone
	AllowedLocalURL string   // e.g. "http://127.0.0.1:54321" or "http://127.0.0.1:11434"
	DeniedReadPaths []string // e.g. host ~/.ssh, internal repoRoot (when open), secure ledgers (when open)
}

// WrapWithOSSandbox wraps binPath and argv in an OS-level process sandbox (`sandbox-exec` on macOS,
// `bwrap` on Linux) enforcing read/write path confinement and secure-zone network egress isolation.
func WrapWithOSSandbox(binPath string, argv []string, spec SandboxSpec) (string, []string, error) {
	realWork := evalOrAbs(spec.Workdir)
	realHome := evalOrAbs(spec.SandboxHome)
	realTmp := evalOrAbs(os.TempDir())

	var realDenied []string
	if hostHome, err := os.UserHomeDir(); err == nil && hostHome != "" {
		for _, sub := range []string{".ssh", ".aws", ".gnupg", ".kube", ".config/gcloud"} {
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
		profile := buildDarwinSeatbeltProfile(realWork, realHome, realTmp, realDenied, spec)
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
		for _, dp := range realDenied {
			if info, stErr := os.Stat(dp); stErr == nil && info.IsDir() {
				wrapped = append(wrapped, "--tmpfs", dp)
			}
		}
		if realHome != "" {
			wrapped = append(wrapped, "--bind", realHome, realHome)
		}
		if !spec.ReadOnlyWorkdir {
			wrapped = append(wrapped, "--bind", realWork, realWork)
		}
		// Only unshare network when completely offline; loopback proxy / local Ollama uses host loopback.
		if spec.Zone == zone.Secure && strings.TrimSpace(spec.AllowedLocalURL) == "" {
			wrapped = append(wrapped, "--unshare-net")
		}
		wrapped = append(wrapped, "--", binPath)
		wrapped = append(wrapped, argv...)
		return bwrapBin, wrapped, nil

	default:
		return "", nil, fmt.Errorf("OS sandbox unsupported on GOOS=%s", runtime.GOOS)
	}
}

func buildDarwinSeatbeltProfile(realWork, realHome, realTmp string, deniedReads []string, spec SandboxSpec) string {
	var b strings.Builder
	b.WriteString("(version 1)\n")
	b.WriteString("(allow default)\n")

	// 1. Kernel-enforced Read Confinement: block host credential dirs (~/.ssh, ~/.aws, ...) AND
	//    any zone-forbidden paths (e.g. internal repository & secure ledgers when running in open Zone!).
	for _, dp := range deniedReads {
		if dp != "" && dp != realWork && dp != realHome {
			fmt.Fprintf(&b, "(deny file-read* (subpath %q))\n", dp)
		}
	}

	// 2. Kernel-enforced Write Confinement:
	//    - Consult/Verify: Workdir is strictly read-only; CLI scratch state writes go ONLY to isolated realHome or /dev/null.
	//    - Execute: writes allowed ONLY inside realWork (Cell), isolated realHome, and temp dirs.
	b.WriteString("(deny file-write*)\n")
	b.WriteString("(allow file-write* (literal \"/dev/null\"))\n")
	if realHome != "" {
		fmt.Fprintf(&b, "(allow file-write* (subpath %q))\n", realHome)
	}
	if !spec.ReadOnlyWorkdir {
		fmt.Fprintf(&b, "(allow file-write* (subpath %q))\n", realWork)
		if realTmp != "" {
			fmt.Fprintf(&b, "(allow file-write* (subpath %q))\n", realTmp)
		}
		b.WriteString("(allow file-write* (subpath \"/private/tmp\"))\n")
	}

	// 3. Kernel-enforced Network Egress Confinement for ALL secure-zone runs!
	//    Remote VPC/corporate endpoints are fronted by StartEndpointEgressProxy on 127.0.0.1:<port>,
	//    so the sandboxed child process can ONLY talk to localhost:<port> and NEVER arbitrary internet hosts!
	if spec.Zone == zone.Secure {
		b.WriteString("(deny network-outbound)\n")
		b.WriteString("(allow network-unix)\n")
		if port := extractLoopbackPort(spec.AllowedLocalURL); port != "" {
			fmt.Fprintf(&b, "(allow network-outbound (remote ip \"localhost:%s\"))\n", port)
		} else if spec.AllowedLocalURL != "" {
			b.WriteString("(allow network-outbound (remote ip \"localhost:*\"))\n")
		}
	}
	return b.String()
}

func extractLoopbackPort(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Port()
}

func isLoopbackEndpoint(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	h := u.Hostname()
	return h == "127.0.0.1" || h == "localhost" || h == "::1"
}

func evalOrAbs(p string) string {
	if strings.TrimSpace(p) == "" {
		return ""
	}
	if real, err := filepath.EvalSymlinks(p); err == nil {
		return real
	}
	if abs, err := filepath.Abs(p); err == nil {
		return abs
	}
	return p
}
