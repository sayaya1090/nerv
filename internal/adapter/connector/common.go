package connector

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

var (
	ErrWebhookRepository      = errors.New("webhook repository does not match connector")
	ErrConnectorTargetBlocked = errors.New("external connector target URL blocked by SSRF / zone policy")
	ErrInvalidExternalTarget  = errors.New("invalid external connector target reference")
)

var (
	safeGitHubRepoRe    = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	safeSentryIssueIDRe = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
	issueNumRefRe       = regexp.MustCompile(`(?:^|[\s(])#([1-9][0-9]*)\b`)
	nervIDRefRe         = regexp.MustCompile(`\b((?:CASE|ISS)-[A-Za-z0-9_-]+)\b`)
	commitSHARe         = regexp.MustCompile(`^[0-9a-fA-F]{7,40}$`)
	cgnatNet            = mustParseCIDR("100.64.0.0/10")
)

func mustParseCIDR(s string) *net.IPNet {
	_, n, err := net.ParseCIDR(s)
	if err != nil {
		panic(err)
	}
	return n
}

// RedactedOrigin returns only `scheme://host` (stripping secret webhook paths, query tokens, and userinfo).
func RedactedOrigin(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "(redacted)"
	}
	return u.Scheme + "://" + u.Host
}

func sanitizeHTTPError(provider, method, rawURL string, err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return fmt.Errorf("%s %s %s failed: %w", provider, method, RedactedOrigin(rawURL), ue.Err)
	}
	return fmt.Errorf("%s %s %s failed: %w", provider, method, RedactedOrigin(rawURL), err)
}

const maxConnectorSyncPages = 20

// parseSameOriginLinkNext extracts `rel="next"` from an RFC 5988 `Link` header and enforces same-origin
// (`scheme://host`) with expectedBaseURL so a malicious `Link` header can never redirect SSRF to another host.
func parseSameOriginLinkNext(linkHeader, expectedBaseURL string) string {
	baseU, err := url.Parse(strings.TrimSpace(expectedBaseURL))
	if err != nil || baseU.Scheme == "" || baseU.Host == "" {
		return ""
	}
	for _, part := range strings.Split(linkHeader, ",") {
		segs := strings.Split(part, ";")
		if len(segs) < 2 {
			continue
		}
		rawTarget := strings.TrimSpace(segs[0])
		if !strings.HasPrefix(rawTarget, "<") || !strings.HasSuffix(rawTarget, ">") {
			continue
		}
		rawTarget = strings.TrimSpace(rawTarget[1 : len(rawTarget)-1])
		isNext := false
		for _, param := range segs[1:] {
			p := strings.ToLower(strings.TrimSpace(param))
			if p == `rel="next"` || p == `rel=next` {
				isNext = true
				break
			}
		}
		if !isNext {
			continue
		}
		nextU, nErr := url.Parse(rawTarget)
		if nErr != nil || !strings.EqualFold(nextU.Scheme, baseU.Scheme) || !strings.EqualFold(nextU.Host, baseU.Host) {
			return ""
		}
		return nextU.String()
	}
	return ""
}

const maxConnectorResponseBytes = 2 << 20

// Optional linked adapters register only during package initialization.
// Absent providers cannot silently select a different implementation.
var optionalProviders = map[string]func(config.IntegrationProfile, bool) (port.ExternalConnector, error){}

func NewExternalConnector(prof config.IntegrationProfile, allowLoopbackForTest bool) (port.ExternalConnector, error) {
	switch prof.Provider {
	case "gitlab":
		return NewGitLabConnector(prof, allowLoopbackForTest)
	case "sentry", "alertmanager":
		return NewIncidentConnector(prof, allowLoopbackForTest)
	case "slack":
		return NewSlackConnector(prof, allowLoopbackForTest)
	case "confluence":
		return NewConfluenceConnector(prof, allowLoopbackForTest)
	case "argocd":
		return NewArgoCDConnector(prof, allowLoopbackForTest)
	case "prometheus":
		return NewPrometheusConnector(prof, allowLoopbackForTest)
	case "jira", "linear", "webhook":
		return NewWebhookConnector(prof, allowLoopbackForTest)
	default:
		if factory := optionalProviders[prof.Provider]; factory != nil {
			return factory(prof, allowLoopbackForTest)
		}
		return nil, fmt.Errorf("integration %q: unsupported provider %q or provider not installed", prof.Name, prof.Provider)
	}
}

// BuildFromConfig instantiates ExternalConnectors for all `[integrations.<name>]` entries in cfg.
func BuildFromConfig(cfg *config.Config, allowLoopbackForTest bool) (map[string]port.ExternalConnector, error) {
	out := make(map[string]port.ExternalConnector)
	if cfg == nil {
		return out, nil
	}
	for _, prof := range cfg.AllIntegrations() {
		conn, err := NewExternalConnector(prof, allowLoopbackForTest)
		if err != nil {
			return nil, err
		}
		out[prof.Name] = conn
	}
	return out, nil
}

// VerifyHMACSHA256 performs constant-time HMAC-SHA256 verification on body against secret,
// failing closed when secret or sigHeader (`sha256=<hex>`) is empty or malformed.
func VerifyHMACSHA256(secret, sigHeader string, body []byte) error {
	cleanSecret := strings.TrimSpace(secret)
	rawSig := strings.TrimSpace(sigHeader)
	rawSig = strings.TrimPrefix(rawSig, "sha256=")
	if cleanSecret == "" || len(rawSig) != 64 {
		return port.ErrInvalidWebhookSignature
	}
	gotMAC, err := hex.DecodeString(rawSig)
	if err != nil {
		return port.ErrInvalidWebhookSignature
	}
	mac := hmac.New(sha256.New, []byte(cleanSecret))
	_, _ = mac.Write(body)
	expectedMAC := mac.Sum(nil)
	if !hmac.Equal(gotMAC, expectedMAC) {
		return port.ErrInvalidWebhookSignature
	}
	return nil
}

// SignHMACSHA256 returns `sha256=<hex>` for outbound webhook payloads.
func SignHMACSHA256(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// verifyConnectorHMAC verifies `X-Nerv-Signature-256` or `X-Hub-Signature-256`
// against `os.Getenv(secretEnv)` in constant time (fail-closed if unset).
func verifyConnectorHMAC(secretEnv string, headers map[string]string, body []byte) error {
	secret := ""
	if envName := strings.TrimSpace(secretEnv); envName != "" {
		secret = os.Getenv(envName)
	}
	sig := headerValueCaseInsensitive(headers, "X-Nerv-Signature-256")
	if sig == "" {
		sig = headerValueCaseInsensitive(headers, "X-Hub-Signature-256")
	}
	return VerifyHMACSHA256(secret, sig, body)
}

// ValidateExternalTargetURL ensures connectors use http/https without embedded credentials and never target
// loopback, unspecified, or cloud metadata (`169.254.169.254`) in ANY zone, while additionally blocking
// RFC1918/CGNAT/internal hosts on `open`-zone connectors (SSRF defense).
func ValidateExternalTargetURL(rawURL string, z zone.Zone, allowLoopbackForTest bool) error {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil {
		return fmt.Errorf("%w: %q", ErrInvalidExternalTarget, RedactedOrigin(rawURL))
	}
	if !allowLoopbackForTest {
		host := strings.ToLower(strings.Trim(u.Hostname(), "[]"))
		if host == "localhost" || strings.HasSuffix(host, ".localhost") {
			return fmt.Errorf("%w: connector cannot target loopback host %q", ErrConnectorTargetBlocked, host)
		}
		if z == zone.Open && (strings.HasSuffix(host, ".internal") || strings.HasSuffix(host, ".local")) {
			return fmt.Errorf("%w: open connector cannot target internal host %q", ErrConnectorTargetBlocked, host)
		}
		if ip := net.ParseIP(host); ip != nil && isBlockedConnectorIP(ip, z) {
			return fmt.Errorf("%w: connector blocked disallowed IP for zone %s", ErrConnectorTargetBlocked, z)
		}
	}
	return nil
}

func isBlockedConnectorIP(ip net.IP, z zone.Zone) bool {
	if ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
		return true
	}
	if z == zone.Open {
		if ip.IsPrivate() || cgnatNet.Contains(ip) {
			return true
		}
	}
	return false
}

func newSafeHTTPClient(z zone.Zone, allowLoopbackForTest bool) *http.Client {
	return connectorHTTPClient(z, allowLoopbackForTest, false)
}

func connectorHTTPClient(z zone.Zone, allowLoopbackForTest, privateOnly bool) *http.Client {
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	tr := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, portStr, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, err
			}
			if len(ips) == 0 {
				return nil, fmt.Errorf("no IP addresses resolved for %q", host)
			}
			for _, ipAddr := range ips {
				if (!allowLoopbackForTest && isBlockedConnectorIP(ipAddr.IP, z)) || (privateOnly && !ipAddr.IP.IsPrivate() && !(allowLoopbackForTest && ipAddr.IP.IsLoopback())) {
					return nil, fmt.Errorf("%w: resolved host %q to disallowed IP", ErrConnectorTargetBlocked, host)
				}
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(ips[0].IP.String(), portStr))
		},
	}
	return &http.Client{
		Timeout:   15 * time.Second,
		Transport: tr,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return errors.New("stopped after 3 redirects")
			}
			if len(via) > 0 {
				if !strings.EqualFold(req.URL.Host, via[0].URL.Host) {
					// Never forward Authorization headers across host redirects!
					return http.ErrUseLastResponse
				}
				if via[0].URL.Scheme == "https" && req.URL.Scheme != "https" {
					// Block HTTPS -> HTTP downgrade redirects!
					return http.ErrUseLastResponse
				}
			}
			return nil
		},
	}
}

func headerValueCaseInsensitive(headers map[string]string, name string) string {
	for k, v := range headers {
		if strings.EqualFold(strings.TrimSpace(k), name) {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func sanitizeSingleLineTitle(raw string, maxRunes int) string {
	collapsed := strings.Join(strings.Fields(raw), " ")
	runes := []rune(collapsed)
	if maxRunes > 0 && len(runes) > maxRunes {
		return string(runes[:maxRunes]) + "…"
	}
	return collapsed
}

func emptyOrDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
	}
	return strings.TrimSpace(s)
}

func extractLinkedRefs(repo string, texts ...string) []string {
	var refs []string
	for _, txt := range texts {
		for _, m := range issueNumRefRe.FindAllStringSubmatch(txt, -1) {
			if repo != "" {
				refs = append(refs, fmt.Sprintf("github:%s#%s", repo, m[1]))
			}
		}
		for _, m := range nervIDRefRe.FindAllStringSubmatch(txt, -1) {
			refs = append(refs, m[1])
		}
	}
	slices.Sort(refs)
	return slices.Compact(refs)
}

const maxSyncedCommentsPerIssue = 100
const maxSyncedCommentBytes = 4096

func cleanCommentBody(raw string) string {
	s := strings.TrimSpace(strings.ReplaceAll(raw, "\r\n", "\n"))
	if len(s) > maxSyncedCommentBytes {
		cut := maxSyncedCommentBytes
		for cut > 0 && (s[cut]&0xC0) == 0x80 {
			cut--
		}
		s = strings.TrimSpace(s[:cut])
	}
	return s
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
