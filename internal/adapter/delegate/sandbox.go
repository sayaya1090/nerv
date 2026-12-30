package delegate

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// NervRuntimeTempRoot returns a dedicated 0700 directory isolating disposable HOME, Linux TMPDIR,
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
	if ep.AuthMode == zone.AuthModeOpenCodex {
		extraPassPrefixes = nil
	}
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
		upper := strings.ToUpper(k)
		if upper == "NERV_OPEN_CODEX_BROKER_SOCKET" || upper == "TMPDIR" || upper == "HOME" || upper == "MAC_CHROMIUM_TMPDIR" {
			continue
		}
		if ep.AuthEnv != "" && k == ep.AuthEnv {
			explicitAuthKV = kv
		}
		if isSecretEnvName(upper) {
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
		// Chromium on macOS checks this before NSTemporaryDirectory(), which
		// may resolve outside the writable sandbox even with TMPDIR set.
		if runtime.GOOS == "darwin" {
			out = append(out, "MAC_CHROMIUM_TMPDIR="+sandboxTmp)
		}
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
	sockDir, err := privateSocketDir("nvp")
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
	sockDir, err := privateSocketDir("nvp")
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

// Keep paths short for sockaddr_un, including under a restricted parent
// which permits temporary files only in its own TMPDIR.
func privateSocketDir(prefix string) (string, error) {
	dir, err := os.MkdirTemp(shortUnixSocketBaseDir(), prefix)
	if err != nil && os.IsPermission(err) && len(os.TempDir())+len(prefix)+15 < 104 {
		return os.MkdirTemp("", prefix)
	}
	return dir, err
}

func shortUnixSocketBaseDir() string {
	if info, err := os.Stat("/tmp"); err == nil && info.IsDir() {
		return "/tmp"
	}
	return ""
}

func extractLoopbackPort(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Port()
}
