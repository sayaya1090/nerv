package connector

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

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

var _ port.KnowledgeDocSearcher = (*ConfluenceConnector)(nil)
var _ port.KnowledgeDocPublisher = (*ConfluenceConnector)(nil)

// ConfluenceConnector provides runbook/ADR/requirement page snapshots (`KnowledgeDocProvider`, pinning page ID,
// integer version, and content SHA-256 to detect pre-approval drift) and controlled outbound publication (`KnowledgeDocPublisher`)
// of Case completion reports and Release Notes without auto-ingesting wiki prose into Role Dossier or Hub canon.
type ConfluenceConnector struct {
	prof   config.IntegrationProfile
	client *http.Client
}

// NewConfluenceConnector validates `api_base_url` against SSRF and zone policy and constructs a ConfluenceConnector.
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
func (c *ConfluenceConnector) AllowsPublicPush() bool { return c.prof.AllowOutboundPush }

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

// SearchPages searches Confluence pages via `/rest/api/content/search` using CQL, returning
// bounded metadata, plain-text excerpts, and strictly same-origin web URLs.
func (c *ConfluenceConnector) SearchPages(ctx context.Context, query, spaceKey string, limit int) ([]port.ConfluenceSearchItem, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return nil, fmt.Errorf("confluence search query is required")
	}
	if limit <= 0 {
		limit = 10
	}
	if limit > 25 {
		limit = 25
	}
	cql := buildConfluenceCQL(q, firstNonEmpty(strings.TrimSpace(spaceKey), strings.TrimSpace(c.prof.Project)))

	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	u, err := url.Parse(c.prof.APIBaseURL + "/rest/api/content/search")
	if err != nil {
		return nil, err
	}
	qv := u.Query()
	qv.Set("cql", cql)
	qv.Set("limit", strconv.Itoa(limit))
	qv.Set("expand", "space,version,history.lastUpdated")
	u.RawQuery = qv.Encode()

	raw, status, err := c.doGETRaw(reqCtx, u.String())
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, fmt.Errorf("confluence search %s failed: HTTP %d", RedactedOrigin(c.prof.APIBaseURL), status)
	}

	var resp struct {
		Results []struct {
			ID      string `json:"id"`
			Title   string `json:"title"`
			Excerpt string `json:"excerpt"`
			URL     string `json:"url"`
			Space   struct {
				Key string `json:"key"`
			} `json:"space"`
			Version struct {
				When string `json:"when"`
			} `json:"version"`
			History struct {
				LastUpdated struct {
					When string `json:"when"`
				} `json:"lastUpdated"`
			} `json:"history"`
			LastModified string `json:"lastModified"`
			Links        struct {
				Base  string `json:"base"`
				WebUI string `json:"webui"`
			} `json:"_links"`
			Content *struct {
				ID    string `json:"id"`
				Title string `json:"title"`
				Space struct {
					Key string `json:"key"`
				} `json:"space"`
				Version struct {
					When string `json:"when"`
				} `json:"version"`
				Links struct {
					Base  string `json:"base"`
					WebUI string `json:"webui"`
				} `json:"_links"`
			} `json:"content"`
		} `json:"results"`
		Links struct {
			Base string `json:"base"`
		} `json:"_links"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("invalid confluence search JSON: %w", err)
	}

	out := make([]port.ConfluenceSearchItem, 0, len(resp.Results))
	for _, r := range resp.Results {
		id := strings.TrimSpace(r.ID)
		title := r.Title
		spKey := strings.TrimSpace(r.Space.Key)
		lastMod := firstNonEmpty(r.Version.When, r.History.LastUpdated.When, r.LastModified)
		linksBase := firstNonEmpty(r.Links.Base, resp.Links.Base)
		linksWebUI := firstNonEmpty(r.Links.WebUI, r.URL)
		if r.Content != nil {
			if id == "" {
				id = strings.TrimSpace(r.Content.ID)
			}
			if title == "" {
				title = r.Content.Title
			}
			if spKey == "" {
				spKey = strings.TrimSpace(r.Content.Space.Key)
			}
			if lastMod == "" {
				lastMod = strings.TrimSpace(r.Content.Version.When)
			}
			if linksBase == "" {
				linksBase = strings.TrimSpace(r.Content.Links.Base)
			}
			if linksWebUI == "" {
				linksWebUI = strings.TrimSpace(r.Content.Links.WebUI)
			}
		}
		if id == "" {
			continue
		}
		webURL := resolveSameOriginConfluenceWebURL(c.prof.APIBaseURL, linksBase, linksWebUI)
		if webURL == "" {
			webURL = delivery.SanitizeExternalHTTPURL(fmt.Sprintf("%s/pages/%s", c.prof.APIBaseURL, url.PathEscape(id)))
		}
		cleanTitle := sanitizeSingleLineTitle(title, 200)
		if cleanTitle == "" {
			cleanTitle = "Confluence #" + id
		}
		out = append(out, port.ConfluenceSearchItem{
			ID:           id,
			Title:        cleanTitle,
			SpaceKey:     spKey,
			Excerpt:      stripHTMLToExcerpt(r.Excerpt, 300),
			LastModified: strings.TrimSpace(lastMod),
			URL:          webURL,
		})
	}
	return out, nil
}

func escapeCQLString(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	return s
}

func buildConfluenceCQL(query, spaceKey string) string {
	lower := strings.ToLower(query)
	isRawCQL := strings.Contains(query, "~") || strings.Contains(query, "=") ||
		strings.Contains(lower, " and ") || strings.Contains(lower, " or ")
	var cql string
	if isRawCQL {
		cql = query
	} else {
		cql = fmt.Sprintf(`type = "page" AND text ~ "%s"`, escapeCQLString(query))
	}
	if sp := strings.TrimSpace(spaceKey); sp != "" && !strings.Contains(lower, "space") {
		cql = fmt.Sprintf(`(%s) AND space = "%s"`, cql, escapeCQLString(sp))
	}
	return cql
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
	webURL := resolveSameOriginConfluenceWebURL(c.prof.APIBaseURL, payload.Links.Base, payload.Links.WebUI)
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

// resolveSameOriginConfluenceWebURL ensures `_links.base` / `_links.webui` from a Confluence response
// can never point operators at an untrusted cross-origin host different from configured `api_base_url`.
func resolveSameOriginConfluenceWebURL(apiBaseURL, linksBase, linksWebUI string) string {
	if strings.TrimSpace(linksWebUI) == "" {
		return ""
	}
	base := strings.TrimRight(firstNonEmpty(linksBase, apiBaseURL), "/")
	var raw string
	if strings.HasPrefix(linksWebUI, "http://") || strings.HasPrefix(linksWebUI, "https://") {
		raw = linksWebUI
	} else {
		raw = base + "/" + strings.TrimLeft(linksWebUI, "/")
	}
	clean := delivery.SanitizeExternalHTTPURL(raw)
	if clean == "" {
		return ""
	}
	baseU, bErr := url.Parse(strings.TrimSpace(apiBaseURL))
	candU, cErr := url.Parse(clean)
	if bErr != nil || cErr != nil || baseU.Host == "" || candU.Host == "" {
		return ""
	}
	if !strings.EqualFold(baseU.Scheme, candU.Scheme) || !strings.EqualFold(baseU.Host, candU.Host) {
		return ""
	}
	return clean
}

// PublishDocPage creates or safely updates a Confluence page for a closed Case report or Release Notes document.
// If `PreviousDocID` was edited on Confluence since `PreviousVersion`, the human-edited wiki page is preserved
// untouched (`PreservedExisting: true`) and a new revisioned draft page is created instead.
func (c *ConfluenceConnector) PublishDocPage(ctx context.Context, req port.DocPublishRequest) (delivery.PublishedDocReceipt, error) {
	spaceKey := strings.TrimSpace(c.prof.Project)
	if spaceKey == "" {
		return delivery.PublishedDocReceipt{}, fmt.Errorf("confluence integration %q requires project (space_key) to publish documents", c.prof.Name)
	}
	title := sanitizeSingleLineTitle(req.Title, 200)
	if title == "" {
		title = fmt.Sprintf("NERV %s %s", strings.ToUpper(req.EntityKind), req.EntityID)
	}
	storageHTML := markdownToConfluenceStorage(req.MarkdownBody)
	sum := sha256.Sum256([]byte(title + "\n" + storageHTML))
	digest := hex.EncodeToString(sum[:])

	preservedExisting := false
	updateID := ""
	nextVer := 1
	if strings.TrimSpace(req.PreviousDocID) != "" && strings.TrimSpace(req.PreviousVersion) != "" {
		if cur, err := c.FetchDocSnapshot(ctx, req.PreviousDocID); err == nil {
			if cur.Version == strings.TrimSpace(req.PreviousVersion) {
				if pv, pErr := strconv.Atoi(cur.Version); pErr == nil && pv > 0 {
					updateID = cur.DocID
					nextVer = pv + 1
				}
			} else {
				preservedExisting = true
				title = sanitizeSingleLineTitle(fmt.Sprintf("%s (초안 %s)", title, time.Now().UTC().Format("20060102-150405")), 200)
			}
		}
	}

	var reqBody map[string]any
	method := http.MethodPost
	fullURL := c.prof.APIBaseURL + "/rest/api/content"
	if updateID != "" {
		method = http.MethodPut
		fullURL = fmt.Sprintf("%s/rest/api/content/%s", c.prof.APIBaseURL, url.PathEscape(updateID))
		reqBody = map[string]any{
			"id":      updateID,
			"type":    "page",
			"title":   title,
			"space":   map[string]any{"key": spaceKey},
			"version": map[string]any{"number": nextVer},
			"body": map[string]any{
				"storage": map[string]any{"value": storageHTML, "representation": "storage"},
			},
		}
	} else {
		reqBody = map[string]any{
			"type":  "page",
			"title": title,
			"space": map[string]any{"key": spaceKey},
			"body": map[string]any{
				"storage": map[string]any{"value": storageHTML, "representation": "storage"},
			},
		}
		if parentID := strings.TrimSpace(c.prof.ParentPageID); parentID != "" && safeConfluencePageIDRe.MatchString(parentID) {
			reqBody["ancestors"] = []map[string]any{{"id": parentID}}
		}
	}

	rawReq, err := json.Marshal(reqBody)
	if err != nil {
		return delivery.PublishedDocReceipt{}, err
	}
	rawResp, status, err := c.doJSONRaw(ctx, method, fullURL, rawReq)
	if err != nil {
		return delivery.PublishedDocReceipt{}, err
	}
	if status < 200 || status >= 300 {
		return delivery.PublishedDocReceipt{}, fmt.Errorf("confluence %s %s failed: HTTP %d", method, RedactedOrigin(c.prof.APIBaseURL), status)
	}

	var respDoc struct {
		ID      string `json:"id"`
		Title   string `json:"title"`
		Version struct {
			Number int `json:"number"`
		} `json:"version"`
		Links struct {
			Base  string `json:"base"`
			WebUI string `json:"webui"`
		} `json:"_links"`
	}
	if err := json.Unmarshal(rawResp, &respDoc); err != nil {
		return delivery.PublishedDocReceipt{}, fmt.Errorf("invalid confluence publish response JSON: %w", err)
	}
	docID := strings.TrimSpace(respDoc.ID)
	if docID == "" {
		docID = updateID
	}
	verNum := respDoc.Version.Number
	if verNum <= 0 {
		verNum = nextVer
	}
	webURL := resolveSameOriginConfluenceWebURL(c.prof.APIBaseURL, respDoc.Links.Base, respDoc.Links.WebUI)
	if webURL == "" && docID != "" {
		webURL = delivery.SanitizeExternalHTTPURL(fmt.Sprintf("%s/spaces/%s/pages/%s", c.prof.APIBaseURL, url.PathEscape(spaceKey), url.PathEscape(docID)))
	}
	outTitle := sanitizeSingleLineTitle(respDoc.Title, 200)
	if outTitle == "" {
		outTitle = title
	}
	return delivery.PublishedDocReceipt{
		EntityKind:        req.EntityKind,
		EntityID:          req.EntityID,
		Provider:          "confluence",
		SourceName:        c.prof.Name,
		DocID:             docID,
		Title:             outTitle,
		Version:           strconv.Itoa(verNum),
		URL:               webURL,
		SHA256:            digest,
		Zone:              c.prof.Zone,
		Authority:         req.Authority,
		PreservedExisting: preservedExisting,
		PublishedAt:       time.Now().UTC().Format(time.RFC3339),
	}, nil
}

func (c *ConfluenceConnector) doJSONRaw(ctx context.Context, method, fullURL string, body []byte) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, method, fullURL, bytes.NewReader(body))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "nerv-governance-connector/1.0")
	if envName := strings.TrimSpace(c.prof.AuthEnv); envName != "" {
		if tok := strings.TrimSpace(os.Getenv(envName)); tok != "" {
			if strings.Contains(tok, ":") && !strings.HasPrefix(strings.ToLower(tok), "bearer ") {
				req.SetBasicAuth(strings.SplitN(tok, ":", 2)[0], strings.SplitN(tok, ":", 2)[1])
			} else {
				req.Header.Set("Authorization", "Bearer "+strings.TrimPrefix(tok, "Bearer "))
			}
		}
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, 0, sanitizeHTTPError("confluence", method, fullURL, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxConnectorResponseBytes))
	if err != nil {
		return nil, 0, err
	}
	return raw, resp.StatusCode, nil
}

func markdownToConfluenceStorage(md string) string {
	var b strings.Builder
	inList := false
	closeList := func() {
		if inList {
			b.WriteString("</ul>")
			inList = false
		}
	}
	for _, rawLine := range strings.Split(md, "\n") {
		line := strings.TrimRight(rawLine, "\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || trimmed == "---" {
			closeList()
			continue
		}
		switch {
		case strings.HasPrefix(trimmed, "### "):
			closeList()
			b.WriteString("<h3>" + html.EscapeString(strings.TrimSpace(trimmed[4:])) + "</h3>")
		case strings.HasPrefix(trimmed, "## "):
			closeList()
			b.WriteString("<h2>" + html.EscapeString(strings.TrimSpace(trimmed[3:])) + "</h2>")
		case strings.HasPrefix(trimmed, "# "):
			closeList()
			b.WriteString("<h1>" + html.EscapeString(strings.TrimSpace(trimmed[2:])) + "</h1>")
		case strings.HasPrefix(trimmed, "- "):
			if !inList {
				b.WriteString("<ul>")
				inList = true
			}
			b.WriteString("<li>" + html.EscapeString(strings.TrimSpace(trimmed[2:])) + "</li>")
		case strings.HasPrefix(trimmed, "> "):
			closeList()
			b.WriteString("<blockquote><p>" + html.EscapeString(strings.TrimSpace(trimmed[2:])) + "</p></blockquote>")
		default:
			closeList()
			b.WriteString("<p>" + html.EscapeString(trimmed) + "</p>")
		}
	}
	closeList()
	return b.String()
}
