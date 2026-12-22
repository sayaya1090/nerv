package delegate

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/webcred"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

// NervRuntimeTempRoot returns a dedicated 0700 directory isolating all per-run HOME, TMPDIR,
// and coordinator JSON schema files away from normal directories so Seatbelt/bwrap can deny
// reading sibling runs' directories and schemas without breaking getcwd() on Workdir parents.
func NervRuntimeTempRoot() (string, error) {
	dir := filepath.Join(os.TempDir(), fmt.Sprintf("nerv-runtime-%d", os.Getuid()))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	_ = os.Chmod(dir, 0o700)
	return dir, nil
}

var baseSafeEnvKeys = map[string]bool{
	"PATH":    true,
	"USER":    true,
	"LOGNAME": true,
	"SHELL":   true,
	"LANG":    true,
	"LC_ALL":  true,
	"TERM":    true,
}

// EgressProxyHandle describes an active per-run authenticated loopback & Unix-socket reverse proxy.
type EgressProxyHandle struct {
	LocalTCPURL string // e.g. "http://127.0.0.1:54321"
	UnixSocket  string // e.g. "/var/.../nerv-proxy-xxx/egress.sock" (used inside Linux bwrap --unshare-net)
	ProxyToken  string // 256-bit per-run capability token required on every request
	Close       func()
}

// BuildSanitizedEnv constructs a clean environment slice for child Delegate processes:
//   - Strips ALL ambient host secret keys (*_KEY, *_TOKEN, *_SECRET, AWS_*, GITHUB_*, OPENAI_*, etc.).
//   - Sets isolated per-run HOME (`sandboxHome`) and isolated per-run TMPDIR (`sandboxTmp`) so CLI state/temp
//     files never touch real ~, /tmp, or sibling runs' schemas/homes.
//   - Injects NERV_ENDPOINT_URL (pointed at the local egress proxy when active).
//   - When proxyToken is set (secure zone), injects ONLY the disposable per-run proxyToken as the CLI's
//     API key env vars so the child authenticates to the local proxy without ever seeing corporate AuthEnv!
func BuildSanitizedEnv(
	parentEnv []string,
	sandboxHome string,
	sandboxTmp string,
	z zone.Zone,
	ep zone.EndpointProfile,
	effectiveEndpointURL string,
	proxyToken string,
	extraPassPrefixes []string,
) []string {
	out := make([]string, 0, 22)
	var explicitAuthKV string
	hasUser := false
	hasLogname := false
	hasShell := false
	for _, kv := range parentEnv {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		if ep.AuthEnv != "" && k == ep.AuthEnv {
			explicitAuthKV = kv
		}
		upper := strings.ToUpper(k)
		if isSecretEnvName(upper) || upper == "TMPDIR" || upper == "HOME" {
			continue
		}
		if baseSafeEnvKeys[k] || hasAnyPrefix(k, extraPassPrefixes) {
			if k == "USER" && strings.TrimSpace(v) != "" {
				hasUser = true
			}
			if k == "LOGNAME" && strings.TrimSpace(v) != "" {
				hasLogname = true
			}
			if k == "SHELL" && strings.TrimSpace(v) != "" {
				hasShell = true
			}
			out = append(out, kv)
		}
	}
	if !hasUser || !hasLogname {
		if cur, err := user.Current(); err == nil && strings.TrimSpace(cur.Username) != "" {
			if !hasUser {
				out = append(out, "USER="+cur.Username)
			}
			if !hasLogname {
				out = append(out, "LOGNAME="+cur.Username)
			}
		}
	}
	if !hasShell {
		if runtime.GOOS == "darwin" {
			if _, err := os.Stat("/bin/zsh"); err == nil {
				out = append(out, "SHELL=/bin/zsh")
			}
		} else if _, err := os.Stat("/bin/bash"); err == nil {
			out = append(out, "SHELL=/bin/bash")
		}
	}
	if sandboxHome != "" {
		out = append(out, "HOME="+sandboxHome)
	}
	if sandboxTmp != "" {
		out = append(out, "TMPDIR="+sandboxTmp)
	}
	if z != "" {
		out = append(out, "NERV_ZONE="+string(z))
	}
	if effectiveEndpointURL != "" {
		out = append(out, "NERV_ENDPOINT_URL="+effectiveEndpointURL)
	}
	if z == zone.Open && len(ep.AllowedDomains) > 0 && isLoopbackHost(effectiveEndpointURL) {
		out = append(out,
			"HTTP_PROXY="+effectiveEndpointURL,
			"HTTPS_PROXY="+effectiveEndpointURL,
			"ALL_PROXY="+effectiveEndpointURL,
			"http_proxy="+effectiveEndpointURL,
			"https_proxy="+effectiveEndpointURL,
			"all_proxy="+effectiveEndpointURL,
		)
	} else if effectiveEndpointURL == "" && ep.BaseURL != "" {
		out = append(out, "NERV_ENDPOINT_URL="+ep.BaseURL)
	}
	if proxyToken != "" {
		out = append(out,
			"NERV_PROXY_TOKEN="+proxyToken,
			"ANTHROPIC_BASE_URL="+effectiveEndpointURL,
			"ANTHROPIC_API_KEY="+proxyToken,
			"GOOGLE_GEMINI_BASE_URL="+effectiveEndpointURL,
			"GEMINI_API_KEY="+proxyToken,
			"AGY_LLM_GATEWAY_URL="+effectiveEndpointURL,
			"AGY_LLM_GATEWAY_API_KEY="+proxyToken,
		)
		if isOpenAICompatibleGateway(ep) {
			out = append(out, "AGY_LLM_GATEWAY_WIRE_PROTOCOL=openai")
		}
		if u, err := url.Parse(effectiveEndpointURL); err == nil && u.Host != "" {
			authPxy := "http://nerv:" + proxyToken + "@" + u.Host
			out = append(out,
				"HTTP_PROXY="+authPxy,
				"HTTPS_PROXY="+authPxy,
				"http_proxy="+authPxy,
				"https_proxy="+authPxy,
				"NO_PROXY=127.0.0.1,localhost",
				"no_proxy=127.0.0.1,localhost",
			)
		}
	} else if z == zone.Open && explicitAuthKV != "" {
		// In open zone (no secure proxy), forward ONLY the single operator-declared AuthEnv variable.
		out = append(out, explicitAuthKV)
		if _, authVal, ok := strings.Cut(explicitAuthKV, "="); ok && strings.TrimSpace(authVal) != "" && strings.TrimSpace(ep.BaseURL) != "" {
			out = append(out,
				"AGY_LLM_GATEWAY_URL="+strings.TrimSpace(ep.BaseURL),
				"AGY_LLM_GATEWAY_API_KEY="+strings.TrimSpace(authVal),
			)
			if isOpenAICompatibleGateway(ep) {
				out = append(out, "AGY_LLM_GATEWAY_WIRE_PROTOCOL=openai")
			}
		}
	}
	if z == zone.Open && len(ep.AllowedDomains) > 0 && isLoopbackHost(effectiveEndpointURL) {
		// Force HTTP/HTTPS outbound through the local domain-allowlist proxy when allowed_domains is configured.
		if u, err := url.Parse(effectiveEndpointURL); err == nil && u.Host != "" {
			pxyBase := "http://" + u.Host
			out = append(out, "HTTP_PROXY="+pxyBase, "HTTPS_PROXY="+pxyBase, "http_proxy="+pxyBase, "https_proxy="+pxyBase)
		}
	}
	return out
}

func isSecretEnvName(upper string) bool {
	for _, suf := range []string{"_KEY", "_TOKEN", "_SECRET", "_PASSWORD", "_CREDENTIAL", "_CREDENTIALS"} {
		if strings.HasSuffix(upper, suf) {
			return true
		}
	}
	for _, pfx := range []string{"AWS_", "GITHUB_", "OPENAI_", "ANTHROPIC_", "GEMINI_", "GOOGLE_API_", "OPENCODE_", "AGY_LLM_GATEWAY_", "JETSKI_"} {
		if strings.HasPrefix(upper, pfx) {
			return true
		}
	}
	return false
}

func isOpenAICompatibleGateway(ep zone.EndpointProfile) bool {
	if strings.EqualFold(strings.TrimSpace(ep.AuthMode), zone.AuthModeCodexOAuth) || isAntigravityOAuthEndpoint(ep) {
		return true
	}
	u, err := url.Parse(strings.TrimSpace(ep.BaseURL))
	if err != nil {
		return false
	}
	cleanPath := strings.TrimRight(strings.ToLower(u.Path), "/")
	return strings.HasSuffix(cleanPath, "/v1")
}

func hasAnyPrefix(s string, prefixes []string) bool {
	for _, p := range prefixes {
		if p != "" && strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

// StartEndpointEgressProxy launches an ephemeral authenticated HTTP reverse proxy on BOTH `127.0.0.1:0`
// AND a dedicated `0700` Unix domain socket (`egress.sock`).
//   - Every request MUST present `Authorization: Bearer <ProxyToken>` or `X-Nerv-Proxy-Token: <ProxyToken>`,
//     blocking unauthenticated local processes (such as open-zone agents) with 403 Forbidden.
//   - The proxy strips ProxyToken and injects the real `ep.AuthEnv` Bearer credential outside the sandbox.
//   - On Linux, `egress.sock` is bind-mounted into `bwrap --unshare-net` so secure-zone processes have
//     ZERO host network access while still reaching their authorized EndpointProfile!
func StartEndpointEgressProxy(ep zone.EndpointProfile) (EgressProxyHandle, error) {
	return startEndpointEgressProxy(ep, nil, defaultProxySandboxPolicy(ep))
}

func StartEndpointEgressProxyWithPolicy(ep zone.EndpointProfile, policy ProxySandboxPolicy) (EgressProxyHandle, error) {
	return startEndpointEgressProxy(ep, nil, policy)
}

func startEndpointEgressProxy(ep zone.EndpointProfile, testRT http.RoundTripper, policy ProxySandboxPolicy) (EgressProxyHandle, error) {
	if strings.TrimSpace(ep.BaseURL) == "" {
		return EgressProxyHandle{Close: func() {}}, nil
	}
	target, err := url.Parse(ep.BaseURL)
	if err != nil || target.Scheme == "" || target.Host == "" {
		return EgressProxyHandle{}, fmt.Errorf("invalid endpoint base_url %q", ep.BaseURL)
	}

	rawTok := make([]byte, 32)
	if _, err := rand.Read(rawTok); err != nil {
		return EgressProxyHandle{}, err
	}
	proxyToken := hex.EncodeToString(rawTok)

	tcpLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return EgressProxyHandle{}, err
	}
	// Allocate Unix domain socket under /tmp with a compact prefix ("nvp*") so sun_path stays ~20 bytes
	// (<104-byte macOS/Linux kernel sun_path limit) even when $TMPDIR exceeds 180 bytes!
	sockDir, err := os.MkdirTemp(shortUnixSocketBaseDir(), "nvp")
	if err != nil {
		_ = tcpLn.Close()
		return EgressProxyHandle{}, err
	}
	_ = os.Chmod(sockDir, 0o700)
	sockPath := filepath.Join(sockDir, "s")
	unixLn, err := net.Listen("unix", sockPath)
	if err != nil {
		_ = tcpLn.Close()
		_ = os.RemoveAll(sockDir)
		return EgressProxyHandle{}, err
	}
	_ = os.Chmod(sockPath, 0o600)

	rp := httputil.NewSingleHostReverseProxy(target)
	origDirector := rp.Director
	upstreamAuth := ""
	if ep.AuthEnv != "" {
		upstreamAuth = os.Getenv(ep.AuthEnv)
	}
	targetHostLower := strings.ToLower(target.Hostname())
	primaryPort := target.Port()
	if primaryPort == "" {
		if strings.EqualFold(target.Scheme, "https") {
			primaryPort = "443"
		} else {
			primaryPort = "80"
		}
	}
	capabilityPrefix := "/_nerv_pxy/" + proxyToken
	stripProxyAuthHeaders := func(req *http.Request) {
		req.Header["X-Forwarded-For"] = nil
		req.Header.Del("X-Nerv-Proxy-Token")
		req.Header.Del("Proxy-Authorization")
		stripTokenHeaderIfMatches(req.Header, "Authorization", "Bearer "+proxyToken)
		stripTokenHeaderIfMatches(req.Header, "X-Api-Key", proxyToken)
		stripTokenHeaderIfMatches(req.Header, "X-Goog-Api-Key", proxyToken)
	}
	injectPrimaryUpstreamAuth := func(req *http.Request) {
		if upstreamAuth != "" {
			req.Header.Set("Authorization", "Bearer "+upstreamAuth)
			if strings.Contains(targetHostLower, "anthropic") {
				req.Header.Set("X-Api-Key", upstreamAuth)
			}
			if strings.Contains(targetHostLower, "googleapis.com") || strings.Contains(strings.ToUpper(ep.AuthEnv), "GEMINI") {
				req.Header.Set("X-Goog-Api-Key", upstreamAuth)
			}
		} else if ep.Zone == zone.Secure {
			injectCoordinatorHostOAuth(req, ep, targetHostLower)
		}
	}
	isPrimaryOrigin := func(scheme, host, port string) bool {
		cleanHost := strings.ToLower(strings.Trim(strings.TrimSpace(host), "[]"))
		return strings.EqualFold(strings.TrimSpace(scheme), target.Scheme) &&
			cleanHost != "" && cleanHost == targetHostLower &&
			strings.TrimSpace(port) == primaryPort
	}
	rp.Director = func(req *http.Request) {
		if trimmed, ok := strings.CutPrefix(req.URL.Path, capabilityPrefix); ok {
			if trimmed == "" {
				req.URL.Path = "/"
			} else {
				req.URL.Path = trimmed
			}
			if rawTrimmed, rawOK := strings.CutPrefix(req.URL.RawPath, capabilityPrefix); rawOK {
				req.URL.RawPath = rawTrimmed
			} else {
				req.URL.RawPath = ""
			}
		}
		origDirector(req)
		req.Host = target.Host
		stripProxyAuthHeaders(req)
		injectPrimaryUpstreamAuth(req)
	}

	effectiveConnectDomains := ep.AllowedDomains
	if isAntigravityOAuthEndpoint(ep) {
		effectiveConnectDomains = antigravityImplicitConnectDomains(ep)
	}
	safeForwardDial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, dErr := net.SplitHostPort(addr)
		if dErr != nil {
			return nil, dErr
		}
		if err := validateSecureProxyDestination(host, port, targetHostLower, primaryPort, effectiveConnectDomains); err != nil {
			return nil, err
		}
		d := &net.Dialer{Timeout: 10 * time.Second}
		if !isLoopbackOrPrivateHostLiteral(targetHostLower) {
			ips, rErr := net.DefaultResolver.LookupIPAddr(ctx, host)
			if rErr != nil || len(ips) == 0 {
				return nil, fmt.Errorf("secure proxy DNS lookup failed for %q: %w", host, rErr)
			}
			for _, ipAddr := range ips {
				ip := ipAddr.IP
				if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
					return nil, fmt.Errorf("secure proxy blocked private/loopback DNS resolution %s for %q", ip.String(), host)
				}
			}
			return d.DialContext(ctx, network, net.JoinHostPort(ips[0].IP.String(), port))
		}
		return d.DialContext(ctx, network, addr)
	}
	var fwdTransport http.RoundTripper = &http.Transport{DialContext: safeForwardDial}
	if testRT != nil {
		fwdTransport = testRT
	}

	guarded := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !verifyProxyToken(r, proxyToken, capabilityPrefix) {
			http.Error(w, "forbidden: invalid or missing nerv egress proxy token", http.StatusForbidden)
			return
		}
		if r.Method == http.MethodConnect {
			conn, dErr := safeForwardDial(r.Context(), "tcp", r.Host)
			if dErr != nil {
				http.Error(w, dErr.Error(), http.StatusForbidden)
				return
			}
			hj, ok := w.(http.Hijacker)
			if !ok {
				_ = conn.Close()
				http.Error(w, "hijacking unsupported", http.StatusInternalServerError)
				return
			}
			clientConn, _, hErr := hj.Hijack()
			if hErr != nil {
				_ = conn.Close()
				return
			}
			_, _ = clientConn.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n"))
			go func() {
				defer conn.Close()
				defer clientConn.Close()
				_, _ = io.Copy(conn, clientConn)
			}()
			go func() {
				defer conn.Close()
				defer clientConn.Close()
				_, _ = io.Copy(clientConn, conn)
			}()
			return
		}
		if r.URL.IsAbs() {
			absPort := r.URL.Port()
			if absPort == "" {
				if strings.EqualFold(r.URL.Scheme, "https") {
					absPort = "443"
				} else {
					absPort = "80"
				}
			}
			if err := validateSecureProxyDestination(r.URL.Hostname(), absPort, targetHostLower, primaryPort, ep.AllowedDomains); err != nil {
				http.Error(w, err.Error(), http.StatusForbidden)
				return
			}
			primaryMatch := isPrimaryOrigin(r.URL.Scheme, r.URL.Hostname(), absPort)
			if !primaryMatch && !strings.EqualFold(r.URL.Scheme, "https") {
				http.Error(w, "secure proxy blocked non-HTTPS scheme on secondary destination", http.StatusForbidden)
				return
			}
			outReq := r.Clone(r.Context())
			outReq.RequestURI = ""
			stripProxyAuthHeaders(outReq)
			if primaryMatch {
				injectPrimaryUpstreamAuth(outReq)
			}
			resp, rtErr := fwdTransport.RoundTrip(outReq)
			if rtErr != nil {
				http.Error(w, rtErr.Error(), http.StatusBadGateway)
				return
			}
			defer resp.Body.Close()
			for k, vals := range resp.Header {
				for _, v := range vals {
					w.Header().Add(k, v)
				}
			}
			w.WriteHeader(resp.StatusCode)
			_, _ = io.Copy(w, resp.Body)
			return
		}
		if testRT == nil && isAntigravityOAuthEndpoint(ep) {
			relPath := r.URL.Path
			if trimmed, ok := strings.CutPrefix(relPath, capabilityPrefix); ok {
				if trimmed == "" {
					relPath = "/"
				} else {
					relPath = trimmed
				}
			}
			if isOpenAIShimEndpointPath(relPath) {
				serveAntigravityOpenAIShim(w, r, relPath, ep, policy)
				return
			}
		}
		rp.ServeHTTP(w, r)
	})

	srv := &http.Server{Handler: guarded}
	go func() { _ = srv.Serve(tcpLn) }()
	go func() { _ = srv.Serve(unixLn) }()

	closeFn := func() {
		_ = srv.Close()
		_ = tcpLn.Close()
		_ = unixLn.Close()
		_ = os.RemoveAll(sockDir)
	}
	return EgressProxyHandle{
		LocalTCPURL: "http://" + tcpLn.Addr().String() + capabilityPrefix,
		UnixSocket:  sockPath,
		ProxyToken:  proxyToken,
		Close:       closeFn,
	}, nil
}

func verifyProxyToken(r *http.Request, expected, capabilityPrefix string) bool {
	if capabilityPrefix != "" && (strings.HasPrefix(r.URL.Path, capabilityPrefix+"/") || r.URL.Path == capabilityPrefix) {
		return true
	}
	var candidates []string
	if v := strings.TrimSpace(r.Header.Get("X-Nerv-Proxy-Token")); v != "" {
		candidates = append(candidates, v)
	}
	if b, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok && strings.TrimSpace(b) != "" {
		candidates = append(candidates, strings.TrimSpace(b))
	}
	if v := strings.TrimSpace(r.Header.Get("X-Api-Key")); v != "" {
		candidates = append(candidates, v)
	}
	if v := strings.TrimSpace(r.Header.Get("X-Goog-Api-Key")); v != "" {
		candidates = append(candidates, v)
	}
	if basic, ok := strings.CutPrefix(r.Header.Get("Proxy-Authorization"), "Basic "); ok {
		if dec, err := base64.StdEncoding.DecodeString(strings.TrimSpace(basic)); err == nil {
			if _, pw, hasColon := strings.Cut(string(dec), ":"); hasColon && strings.TrimSpace(pw) != "" {
				candidates = append(candidates, strings.TrimSpace(pw))
			}
		}
	}
	for _, cand := range candidates {
		if len(cand) == len(expected) && subtle.ConstantTimeCompare([]byte(cand), []byte(expected)) == 1 {
			return true
		}
	}
	return false
}

func stripTokenHeaderIfMatches(h http.Header, key, expectedVal string) {
	cur := strings.TrimSpace(h.Get(key))
	if cur != "" && len(cur) == len(expectedVal) && subtle.ConstantTimeCompare([]byte(cur), []byte(expectedVal)) == 1 {
		h.Del(key)
	}
}

func validateSecureProxyDestination(rawHost, rawPort, primaryHostLower, primaryPort string, allowedDomains []string) error {
	h := strings.ToLower(strings.Trim(strings.TrimSpace(rawHost), "[]"))
	p := strings.TrimSpace(rawPort)
	if h == "" || p == "" {
		return fmt.Errorf("missing target host or port")
	}
	if primaryHostLower != "" && h == primaryHostLower {
		if primaryPort != "" && p != primaryPort {
			return fmt.Errorf("secure proxy blocked unapproved port %q on %q (expected %q)", p, h, primaryPort)
		}
		return nil
	}
	for _, dom := range allowedDomains {
		d := strings.ToLower(strings.TrimSpace(dom))
		if d != "" && (h == d || strings.HasSuffix(h, "."+d)) {
			if p != "443" {
				return fmt.Errorf("secure proxy blocked non-HTTPS port %q on allowed domain %q", p, h)
			}
			return nil
		}
	}
	return fmt.Errorf("secure proxy blocked unapproved destination %s:%s", h, p)
}

func isLoopbackOrPrivateHostLiteral(hostLower string) bool {
	if hostLower == "localhost" || strings.HasSuffix(hostLower, ".internal") || strings.HasSuffix(hostLower, ".local") {
		return true
	}
	if ip := net.ParseIP(hostLower); ip != nil {
		return ip.IsLoopback() || ip.IsPrivate()
	}
	return false
}

// injectCoordinatorHostOAuth reads host CLI OAuth access tokens strictly inside the Coordinator process
// (NEVER exposing refresh tokens or auth files inside sandboxHome) ONLY when the operator explicitly opts in
// via `ep.AuthMode` ("codex_oauth" or "gemini_oauth") on a secure endpoint with empty `ep.AuthEnv`.
func injectCoordinatorHostOAuth(req *http.Request, ep zone.EndpointProfile, targetHostLower string) {
	mode := strings.ToLower(strings.TrimSpace(ep.AuthMode))
	if mode == "" || mode == zone.AuthModeNone {
		return
	}
	hostHome, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(hostHome) == "" {
		return
	}
	switch mode {
	case zone.AuthModeCodexOAuth:
		if raw, rErr := os.ReadFile(filepath.Join(hostHome, ".codex", "auth.json")); rErr == nil {
			var doc struct {
				OpenAIKey string `json:"OPENAI_API_KEY"`
				Tokens    struct {
					AccessToken string `json:"access_token"`
					AccountID   string `json:"account_id"`
				} `json:"tokens"`
			}
			if json.Unmarshal(raw, &doc) == nil {
				tok := strings.TrimSpace(doc.Tokens.AccessToken)
				if tok == "" {
					tok = strings.TrimSpace(doc.OpenAIKey)
				}
				if tok != "" {
					req.Header.Set("Authorization", "Bearer "+tok)
					if acc := strings.TrimSpace(doc.Tokens.AccountID); acc != "" {
						req.Header.Set("ChatGPT-Account-Id", acc)
					}
				}
			}
		}
	case zone.AuthModeGeminiOAuth:
		if targetHostLower != "googleapis.com" && !strings.HasSuffix(targetHostLower, ".googleapis.com") {
			return
		}
		if raw, rErr := os.ReadFile(filepath.Join(hostHome, ".gemini", "oauth_creds.json")); rErr == nil {
			var doc struct {
				AccessToken string `json:"access_token"`
			}
			if json.Unmarshal(raw, &doc) == nil && strings.TrimSpace(doc.AccessToken) != "" {
				req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(doc.AccessToken))
			}
		}
	}
}

// ProtectedHarnessRelPaths lists agent configuration, instruction, and git hook paths inside a Work Cell
// that a coding Delegate must NEVER create, overwrite, or symlink during Execute (defending against Verify Poisoning).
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
	PeerSocket            string
	Workdir               string
	SandboxHome           string
	SandboxTmp            string   // dedicated per-run TMPDIR (replaces shared /tmp write access!)
	AllowedReadFiles        []string // explicit read-only files outside Workdir (e.g. consult/verify JSON schema)
	AllowedReadSubpaths     []string // explicit read-only directory subpaths outside Workdir (e.g. secure keychain/plugin dirs)
	ReadOnlyWorkdir         bool
	ConsultWritableRelPaths []string // optional validated non-protected relative paths inside Workdir writable during ReadOnlyWorkdir
	AllowProtectedWrites    bool     // true ONLY when task explicitly sets allow_protected_paths
	Zone                  zone.Zone
	AllowedLocalURL       string   // e.g. "http://127.0.0.1:54321"
	ExtraAllowedLocalPort string   // optional single ephemeral loopback port for password-protected sidecar IPC inside the same sandbox
	ProxyUnixSocket       string   // Unix socket path bridged inside Linux bwrap --unshare-net
	EnforceOpenProxy      bool     // when true (open zone with allowed_domains), kernel blocks ALL direct egress except AllowedLocalURL!
	IsolateSecureNetwork  bool     // when true (airgapped / vpc-private tiers), kernel blocks ALL internet egress in secure zone!
	AllowHostLoopback     bool     // when true (secure native CLI mode), allows loopback to local model servers (e.g. 127.0.0.1:11434/2455)
	AllowHostKeychainRead bool     // when true (secure native Claude CLI mode on macOS), allows read-only Keychain access
	DeniedReadPaths       []string // sensitive directories blocked at OS kernel level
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
		}
	}
	if realWork != "" {
		fmt.Fprintf(&b, "(allow file-read* (subpath %q))\n", realWork)
	}
	if realHome != "" {
		fmt.Fprintf(&b, "(allow file-read* (subpath %q))\n", realHome)
	}
	if realRunTmp != "" {
		fmt.Fprintf(&b, "(allow file-read* (subpath %q))\n", realRunTmp)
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

	return b.String()
}

func isLoopbackHost(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	h := u.Hostname()
	return h == "127.0.0.1" || h == "localhost" || h == "::1"
}

// ValidateOpenEgressTarget enforces open-zone outbound egress hygiene:
//   - Unconditionally blocks loopback (`127.0.0.0/8`, `::1`, `localhost`), RFC1918 private networks
//     (`10/8`, `172.16/12`, `192.168/16`), and link-local / cloud metadata (`169.254.0.0/16`, `fe80::/10`).
//   - When allowedDomains is non-empty, permits ONLY exact or subdomain matches of declared domains!
func ValidateOpenEgressTarget(rawURL string, allowedDomains []string) error {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return fmt.Errorf("invalid egress target URL %q", rawURL)
	}
	host := strings.ToLower(strings.Trim(u.Hostname(), "[]"))
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return fmt.Errorf("open egress blocked internal/local host %q", host)
	}
	if ip := net.ParseIP(host); ip != nil {
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
			return fmt.Errorf("open egress blocked private/loopback/metadata IP %s", ip.String())
		}
	}
	if len(allowedDomains) > 0 {
		matched := false
		for _, dom := range allowedDomains {
			d := strings.ToLower(strings.TrimSpace(dom))
			if d != "" && (host == d || strings.HasSuffix(host, "."+d)) {
				matched = true
				break
			}
		}
		if !matched {
			return fmt.Errorf("open egress domain %q is not in allowed_domains %v", host, allowedDomains)
		}
	}
	return nil
}

// StartOpenDomainAllowlistProxy launches a runtime HTTP reverse + forward/CONNECT proxy on 127.0.0.1:0
// (and a compact Unix socket for Linux bwrap --unshare-net) that enforces `ep.AllowedDomains` AND blocks
// loopback, RFC1918 private IPs, and cloud metadata (`169.254.0.0/16`) at DNS-resolution/dial time!
// Paired with `SandboxSpec.EnforceOpenProxy = true`, the OS kernel blocks ALL direct network egress except
// this local proxy, making `allowed_domains` a true runtime network enforcement boundary.
func StartOpenDomainAllowlistProxy(ep zone.EndpointProfile) (EgressProxyHandle, error) {
	var target *url.URL
	if strings.TrimSpace(ep.BaseURL) != "" {
		if err := ValidateOpenEgressTarget(ep.BaseURL, ep.AllowedDomains); err != nil {
			return EgressProxyHandle{}, err
		}
		parsed, err := url.Parse(ep.BaseURL)
		if err != nil || parsed.Scheme == "" || parsed.Host == "" {
			return EgressProxyHandle{}, fmt.Errorf("invalid open endpoint base_url %q", ep.BaseURL)
		}
		target = parsed
	}
	safeDialer := &net.Dialer{Timeout: 10 * time.Second}
	safeDialCtx := func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		if err := ValidateOpenEgressTarget("https://"+host, ep.AllowedDomains); err != nil {
			return nil, err
		}
		ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil || len(ips) == 0 {
			return nil, fmt.Errorf("open egress DNS lookup failed for %q: %w", host, err)
		}
		for _, ipAddr := range ips {
			ip := ipAddr.IP
			if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
				return nil, fmt.Errorf("open egress DNS-rebinding blocked private/loopback/metadata IP %s for %q", ip.String(), host)
			}
		}
		return safeDialer.DialContext(ctx, network, net.JoinHostPort(ips[0].IP.String(), port))
	}

	transport := &http.Transport{DialContext: safeDialCtx}
	var rp *httputil.ReverseProxy
	if target != nil {
		rp = httputil.NewSingleHostReverseProxy(target)
		rp.Transport = transport
		origDirector := rp.Director
		rp.Director = func(req *http.Request) {
			origDirector(req)
			req.Host = target.Host
		}
	}

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodConnect {
			conn, err := safeDialCtx(r.Context(), "tcp", r.Host)
			if err != nil {
				http.Error(w, err.Error(), http.StatusForbidden)
				return
			}
			hj, ok := w.(http.Hijacker)
			if !ok {
				_ = conn.Close()
				http.Error(w, "hijacking unsupported", http.StatusInternalServerError)
				return
			}
			clientConn, _, err := hj.Hijack()
			if err != nil {
				_ = conn.Close()
				return
			}
			_, _ = clientConn.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n"))
			go func() {
				defer conn.Close()
				defer clientConn.Close()
				_, _ = io.Copy(conn, clientConn)
			}()
			go func() {
				defer conn.Close()
				defer clientConn.Close()
				_, _ = io.Copy(clientConn, conn)
			}()
			return
		}
		if r.URL.IsAbs() {
			if err := ValidateOpenEgressTarget(r.URL.String(), ep.AllowedDomains); err != nil {
				http.Error(w, err.Error(), http.StatusForbidden)
				return
			}
			outReq := r.Clone(r.Context())
			outReq.RequestURI = ""
			resp, err := transport.RoundTrip(outReq)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadGateway)
				return
			}
			defer resp.Body.Close()
			for k, vals := range resp.Header {
				for _, v := range vals {
					w.Header().Add(k, v)
				}
			}
			w.WriteHeader(resp.StatusCode)
			_, _ = io.Copy(w, resp.Body)
			return
		}
		if rp == nil {
			http.Error(w, "open endpoint has no base_url; forward/CONNECT proxy requires absolute target host", http.StatusBadRequest)
			return
		}
		rp.ServeHTTP(w, r)
	})

	tcpLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return EgressProxyHandle{}, err
	}
	sockDir, err := os.MkdirTemp(shortUnixSocketBaseDir(), "nvp")
	if err != nil {
		_ = tcpLn.Close()
		return EgressProxyHandle{}, err
	}
	_ = os.Chmod(sockDir, 0o700)
	sockPath := filepath.Join(sockDir, "s")
	unixLn, err := net.Listen("unix", sockPath)
	if err != nil {
		_ = tcpLn.Close()
		_ = os.RemoveAll(sockDir)
		return EgressProxyHandle{}, err
	}
	_ = os.Chmod(sockPath, 0o600)

	srv := &http.Server{Handler: handler}
	go func() { _ = srv.Serve(tcpLn) }()
	go func() { _ = srv.Serve(unixLn) }()

	return EgressProxyHandle{
		LocalTCPURL: "http://" + tcpLn.Addr().String(),
		UnixSocket:  sockPath,
		Close: func() {
			_ = srv.Close()
			_ = tcpLn.Close()
			_ = unixLn.Close()
			_ = os.RemoveAll(sockDir)
		},
	}, nil
}

func shortUnixSocketBaseDir() string {
	if info, err := os.Stat("/tmp"); err == nil && info.IsDir() {
		return "/tmp"
	}
	return ""
}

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

func extractLoopbackPort(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Port()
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
