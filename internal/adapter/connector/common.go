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
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

var (
	ErrConnectorTargetBlocked = errors.New("external connector target URL blocked by SSRF / zone policy")
	ErrInvalidExternalTarget  = errors.New("invalid external connector target reference")
)

var (
	safeGitHubRepoRe = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	issueNumRefRe    = regexp.MustCompile(`(?:^|[\s(])#([1-9][0-9]*)\b`)
	nervIDRefRe      = regexp.MustCompile(`\b((?:CASE|ISS)-[A-Za-z0-9_-]+)\b`)
	commitSHARe      = regexp.MustCompile(`^[0-9a-fA-F]{7,40}$`)
)

// BuildFromConfig instantiates ExternalConnectors for all `[integrations.<name>]` entries in cfg.
func BuildFromConfig(cfg *config.Config, allowLoopbackForTest bool) (map[string]port.ExternalConnector, error) {
	out := make(map[string]port.ExternalConnector)
	if cfg == nil {
		return out, nil
	}
	for _, prof := range cfg.AllIntegrations() {
		var conn port.ExternalConnector
		var err error
		switch prof.Provider {
		case "github":
			conn, err = NewGitHubConnector(prof, allowLoopbackForTest)
		case "gitlab":
			conn, err = NewGitLabConnector(prof, allowLoopbackForTest)
		case "sentry", "alertmanager":
			conn, err = NewIncidentConnector(prof, allowLoopbackForTest)
		case "slack":
			conn, err = NewSlackConnector(prof, allowLoopbackForTest)
		case "jira", "linear", "webhook":
			conn, err = NewWebhookConnector(prof, allowLoopbackForTest)
		default:
			return nil, fmt.Errorf("integration %q: unsupported provider %q (want github, gitlab, jira, linear, sentry, alertmanager, slack, or webhook)", prof.Name, prof.Provider)
		}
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

// ValidateExternalTargetURL ensures open-zone connectors use http/https and never target loopback,
// link-local metadata (`169.254.169.254`), or RFC1918 private IPs (SSRF defense).
func ValidateExternalTargetURL(rawURL string, z zone.Zone, allowLoopbackForTest bool) error {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" {
		return fmt.Errorf("%w: %q", ErrInvalidExternalTarget, rawURL)
	}
	if z == zone.Open && !allowLoopbackForTest {
		host := strings.ToLower(strings.Trim(u.Hostname(), "[]"))
		if host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".internal") {
			return fmt.Errorf("%w: open connector cannot target internal/loopback host %q", ErrConnectorTargetBlocked, host)
		}
		if ip := net.ParseIP(host); ip != nil && isBlockedOpenIP(ip) {
			return fmt.Errorf("%w: open connector blocked private/loopback/metadata IP %s", ErrConnectorTargetBlocked, ip.String())
		}
	}
	return nil
}

func isBlockedOpenIP(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified()
}

func newSafeHTTPClient(z zone.Zone, allowLoopbackForTest bool) *http.Client {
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
				if z == zone.Open && !allowLoopbackForTest && isBlockedOpenIP(ipAddr.IP) {
					return nil, fmt.Errorf("%w: resolved %s -> %s", ErrConnectorTargetBlocked, host, ipAddr.IP.String())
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
			if len(via) > 0 && !strings.EqualFold(req.URL.Host, via[0].URL.Host) {
				// Never forward Authorization headers across host redirects!
				return http.ErrUseLastResponse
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
