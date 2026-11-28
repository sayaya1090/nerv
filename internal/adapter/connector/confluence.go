package connector

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

var (
	safeConfluencePageIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	confluencePageURLIDRe  = regexp.MustCompile(`/pages/([0-9]+)(?:/|$|\?)`)
	htmlTagStripRe         = regexp.MustCompile(`<[^>]+>`)
)

// ConfluenceConnector provides strictly read-only runbook/ADR/requirement page snapshots (`KnowledgeDocProvider`),
// pinning page ID, integer version, and content SHA-256 so NERV can detect drift (`검토한 버전 12 · 현재 버전 13`)
// before approval while keeping external wiki prose separated from approved Role Dossier / Hub canon.
type ConfluenceConnector struct {
	prof   config.IntegrationProfile
	client *http.Client
}

// NewConfluenceConnector validates `api_base_url` against SSRF and zone policy and constructs a read-only ConfluenceConnector.
func NewConfluenceConnector(prof config.IntegrationProfile, allowLoopbackForTest bool) (*ConfluenceConnector, error) {
	baseURL := strings.TrimRight(strings.TrimSpace(prof.APIBaseURL), "/")
	if baseURL == "" {
		return nil, fmt.Errorf("confluence integration %q requires api_base_url (e.g. \"https://org.atlassian.net/wiki\")", prof.Name)
	}
	if err := ValidateExternalTargetURL(baseURL, prof.Zone, allowLoopbackForTest); err != nil {
		return nil, err
	}
	prof.APIBaseURL = baseURL
	return &ConfluenceConnector{
		prof:   prof,
		client: newSafeHTTPClient(prof.Zone, allowLoopbackForTest),
	}, nil
}

func (c *ConfluenceConnector) Name() string     { return c.prof.Name }
func (c *ConfluenceConnector) Provider() string { return "confluence" }
func (c *ConfluenceConnector) Target() string {
	return firstNonEmpty(c.prof.Project, RedactedOrigin(c.prof.APIBaseURL))
}
func (c *ConfluenceConnector) Zone() zone.Zone        { return c.prof.Zone }
func (c *ConfluenceConnector) EndpointOrigin() string { return RedactedOrigin(c.prof.APIBaseURL) }
func (c *ConfluenceConnector) AllowsPublicPush() bool { return false }

func (c *ConfluenceConnector) FetchOpenItems(context.Context) ([]port.ExternalIssueEnvelope, []port.ExternalPREnvelope, error) {
	return nil, nil, nil
}

func (c *ConfluenceConnector) VerifyAndParseWebhook(map[string]string, []byte) ([]port.ExternalIssueEnvelope, []port.ExternalPREnvelope, error) {
	return nil, nil, port.ErrInvalidWebhookSignature
}

func (c *ConfluenceConnector) PushGovernanceStatus(context.Context, port.ExternalStatusPush) error {
	return fmt.Errorf("confluence connector %q is read-only", c.prof.Name)
}

// ExtractConfluencePageID accepts either a bare page ID (`"983041"`), a `confluence:<id>` ref, or a same-origin Confluence page URL.
func (c *ConfluenceConnector) ExtractConfluencePageID(rawRef string) (string, error) {
	s := strings.TrimSpace(rawRef)
	s = strings.TrimPrefix(s, "confluence:")
	if strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "http://") {
		u, err := url.Parse(s)
		if err != nil {
			return "", fmt.Errorf("%w: %q", ErrInvalidExternalTarget, rawRef)
		}
		baseU, _ := url.Parse(c.prof.APIBaseURL)
		if baseU != nil && (!strings.EqualFold(u.Scheme, baseU.Scheme) || !strings.EqualFold(u.Host, baseU.Host)) {
			return "", fmt.Errorf("%w: confluence URL host does not match configured api_base_url", ErrConnectorTargetBlocked)
		}
		if qid := strings.TrimSpace(u.Query().Get("pageId")); safeConfluencePageIDRe.MatchString(qid) {
			return qid, nil
		}
		if m := confluencePageURLIDRe.FindStringSubmatch(u.Path); len(m) == 2 {
			return m[1], nil
		}
		return "", fmt.Errorf("%w: could not extract Confluence page ID from URL", ErrInvalidExternalTarget)
	}
	if !safeConfluencePageIDRe.MatchString(s) {
		return "", fmt.Errorf("%w: invalid confluence page ID %q", ErrInvalidExternalTarget, rawRef)
	}
	return s, nil
}

// FetchDocSnapshot reads a Confluence page via v2 (`/api/v2/pages/{id}?body-format=storage`) or v1 (`/rest/api/content/{id}?expand=version,body.storage`),
// returning its exact integer version, content SHA-256, plain-text excerpt, and canonical web URL.
func (c *ConfluenceConnector) FetchDocSnapshot(ctx context.Context, pageRef string) (delivery.DocSnapshot, error) {
	pageID, err := c.ExtractConfluencePageID(pageRef)
	if err != nil {
		return delivery.DocSnapshot{}, err
	}
	v2URL := fmt.Sprintf("%s/api/v2/pages/%s?body-format=storage", c.prof.APIBaseURL, url.PathEscape(pageID))
	raw, status, err := c.doGETRaw(ctx, v2URL)
	if err == nil && status == http.StatusNotFound {
		v1URL := fmt.Sprintf("%s/rest/api/content/%s?expand=version,body.storage", c.prof.APIBaseURL, url.PathEscape(pageID))
		raw, status, err = c.doGETRaw(ctx, v1URL)
	}
	if err != nil {
		return delivery.DocSnapshot{}, err
	}
	if status < 200 || status >= 300 {
		return delivery.DocSnapshot{}, fmt.Errorf("confluence GET %s failed: HTTP %d", RedactedOrigin(c.prof.APIBaseURL), status)
	}

	var payload struct {
		ID      string `json:"id"`
		Title   string `json:"title"`
		Version struct {
			Number int `json:"number"`
		} `json:"version"`
		Body struct {
			Storage struct {
				Value string `json:"value"`
			} `json:"storage"`
		} `json:"body"`
		Links struct {
			Base  string `json:"base"`
			WebUI string `json:"webui"`
		} `json:"_links"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return delivery.DocSnapshot{}, fmt.Errorf("invalid confluence page JSON: %w", err)
	}
	if payload.Version.Number <= 0 {
		return delivery.DocSnapshot{}, fmt.Errorf("confluence page %q missing positive version.number", pageID)
	}
	bodyVal := payload.Body.Storage.Value
	sum := sha256.Sum256([]byte(payload.Title + "\n" + bodyVal))
	webURL := ""
	if payload.Links.WebUI != "" {
		base := strings.TrimRight(firstNonEmpty(payload.Links.Base, c.prof.APIBaseURL), "/")
		if strings.HasPrefix(payload.Links.WebUI, "http://") || strings.HasPrefix(payload.Links.WebUI, "https://") {
			webURL = delivery.SanitizeExternalHTTPURL(payload.Links.WebUI)
		} else {
			webURL = delivery.SanitizeExternalHTTPURL(base + "/" + strings.TrimLeft(payload.Links.WebUI, "/"))
		}
	}
	if webURL == "" {
		webURL = delivery.SanitizeExternalHTTPURL(fmt.Sprintf("%s/pages/%s", c.prof.APIBaseURL, url.PathEscape(pageID)))
	}
	plain := stripHTMLToExcerpt(bodyVal, 600)
	title := sanitizeSingleLineTitle(payload.Title, 200)
	if title == "" {
		title = "Confluence #" + pageID
	}
	return delivery.DocSnapshot{
		Provider:        "confluence",
		SourceName:      c.prof.Name,
		DocID:           pageID,
		Title:           title,
		OriginZone:      c.prof.Zone,
		Version:         strconv.Itoa(payload.Version.Number),
		SHA256:          hex.EncodeToString(sum[:]),
		URL:             webURL,
		SnapshotExcerpt: plain,
	}, nil
}

func (c *ConfluenceConnector) doGETRaw(ctx context.Context, fullURL string) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fullURL, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "nerv-governance-connector/1.0")
	if envName := strings.TrimSpace(c.prof.AuthEnv); envName != "" {
		if tok := strings.TrimSpace(os.Getenv(envName)); tok != "" {
			if strings.Contains(tok, ":") && !strings.HasPrefix(strings.ToLower(tok), "bearer ") {
				// Support Basic base64 or raw token; default to Bearer when token has no colon.
				req.SetBasicAuth(strings.SplitN(tok, ":", 2)[0], strings.SplitN(tok, ":", 2)[1])
			} else {
				req.Header.Set("Authorization", "Bearer "+strings.TrimPrefix(tok, "Bearer "))
			}
		}
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, 0, sanitizeHTTPError("confluence", http.MethodGet, fullURL, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxConnectorResponseBytes))
	if err != nil {
		return nil, 0, err
	}
	return raw, resp.StatusCode, nil
}

func stripHTMLToExcerpt(rawHTML string, maxRunes int) string {
	clean := htmlTagStripRe.ReplaceAllString(rawHTML, " ")
	clean = strings.NewReplacer("&nbsp;", " ", "&amp;", "&", "&lt;", "<", "&gt;", ">", "&quot;", `"`).Replace(clean)
	clean = strings.Join(strings.Fields(clean), " ")
	runes := []rune(clean)
	if maxRunes > 0 && len(runes) > maxRunes {
		return string(runes[:maxRunes]) + "…"
	}
	return clean
}
