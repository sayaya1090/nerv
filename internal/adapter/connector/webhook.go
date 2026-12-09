package connector

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// WebhookConnector supports Jira, Linear, and generic REST/Webhook external issue & PR systems
// using HMAC-SHA256 signed envelopes.
type WebhookConnector struct {
	prof   config.IntegrationProfile
	client *http.Client
}

// NewWebhookConnector validates prof and constructs a generic/Jira/Linear connector.
func NewWebhookConnector(prof config.IntegrationProfile, allowLoopbackForTest bool) (*WebhookConnector, error) {
	baseURL := strings.TrimSpace(prof.APIBaseURL)
	if baseURL != "" {
		if err := ValidateExternalTargetURL(baseURL, prof.Zone, allowLoopbackForTest); err != nil {
			return nil, err
		}
	}
	return &WebhookConnector{
		prof:   prof,
		client: newSafeHTTPClient(prof.Zone, allowLoopbackForTest),
	}, nil
}

func (w *WebhookConnector) Name() string           { return w.prof.Name }
func (w *WebhookConnector) Provider() string       { return w.prof.Provider }
func (w *WebhookConnector) Zone() zone.Zone        { return w.prof.Zone }
func (w *WebhookConnector) EndpointOrigin() string { return RedactedOrigin(w.prof.APIBaseURL) }
func (w *WebhookConnector) AllowsPublicPush() bool { return w.prof.AllowOutboundPush }
func (w *WebhookConnector) SupportsIssueClose(_ string) bool {
	return strings.TrimSpace(w.prof.APIBaseURL) != ""
}
func (w *WebhookConnector) Target() string {
	if strings.TrimSpace(w.prof.Project) != "" {
		return w.prof.Project
	}
	return RedactedOrigin(w.prof.APIBaseURL)
}

type genericEnvelopeBatch struct {
	Issues       []port.ExternalIssueEnvelope `json:"issues"`
	PullRequests []port.ExternalPREnvelope    `json:"pull_requests"`
}

// FetchOpenItems pulls open issue/PR envelopes from `api_base_url`.
func (w *WebhookConnector) FetchOpenItems(ctx context.Context) ([]port.ExternalIssueEnvelope, []port.ExternalPREnvelope, error) {
	if strings.TrimSpace(w.prof.APIBaseURL) == "" {
		return nil, nil, fmt.Errorf("connector %q has no api_base_url configured for pull sync", w.prof.Name)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, w.prof.APIBaseURL, nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Accept", "application/json")
	if envName := strings.TrimSpace(w.prof.AuthEnv); envName != "" {
		if tok := strings.TrimSpace(os.Getenv(envName)); tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
	}
	resp, err := w.client.Do(req)
	if err != nil {
		return nil, nil, sanitizeHTTPError(w.prof.Provider, http.MethodGet, w.prof.APIBaseURL, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxConnectorResponseBytes))
	if err != nil {
		return nil, nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, nil, fmt.Errorf("connector %q GET failed: HTTP %d", w.prof.Name, resp.StatusCode)
	}
	return w.parsePayload(raw)
}

// VerifyWebhookSignature verifies `X-Nerv-Signature-256` or `X-Hub-Signature-256`
// against `os.Getenv(webhook_secret_env)` (fail-closed) for generic inbound triggers.
func (w *WebhookConnector) VerifyWebhookSignature(headers map[string]string, body []byte) error {
	return verifyConnectorHMAC(w.prof.WebhookSecretEnv, headers, body)
}

// VerifyAndParseWebhook verifies `X-Nerv-Signature-256` (or `X-Hub-Signature-256`) HMAC-SHA256
// and parses either generic NERV envelope JSON or Jira issue webhook JSON.
func (w *WebhookConnector) VerifyAndParseWebhook(headers map[string]string, body []byte) ([]port.ExternalIssueEnvelope, []port.ExternalPREnvelope, error) {
	secret := ""
	if strings.TrimSpace(w.prof.WebhookSecretEnv) != "" {
		secret = os.Getenv(strings.TrimSpace(w.prof.WebhookSecretEnv))
	}
	sig := headerValueCaseInsensitive(headers, "X-Nerv-Signature-256")
	if sig == "" {
		sig = headerValueCaseInsensitive(headers, "X-Hub-Signature-256")
	}
	if err := VerifyHMACSHA256(secret, sig, body); err != nil {
		return nil, nil, err
	}
	return w.parsePayload(body)
}

func (w *WebhookConnector) parsePayload(body []byte) ([]port.ExternalIssueEnvelope, []port.ExternalPREnvelope, error) {
	// 1. Check Jira webhook shape: `{"issue":{"key":"ORD-42","self":"...","fields":{...}}}`
	var jiraPayload struct {
		Issue struct {
			Key    string `json:"key"`
			Self   string `json:"self"`
			Fields struct {
				Description json.RawMessage `json:"description"`
				Created     string          `json:"created"`
				Labels      []string        `json:"labels"`
				Attachments []struct {
					Filename string `json:"filename"`
				} `json:"attachment"`
				Summary   string `json:"summary"`
				Issuetype struct {
					Name string `json:"name"`
				} `json:"issuetype"`
				Priority struct {
					Name string `json:"name"`
				} `json:"priority"`
				Status struct {
					Name string `json:"name"`
				} `json:"status"`
				Reporter struct {
					DisplayName string `json:"displayName"`
				} `json:"reporter"`
			} `json:"fields"`
		} `json:"issue"`
	}
	if json.Unmarshal(body, &jiraPayload) == nil && strings.TrimSpace(jiraPayload.Issue.Key) != "" {
		prefix := w.prof.Provider
		if prefix == "" {
			prefix = "jira"
		}
		state := "open"
		stLower := strings.ToLower(jiraPayload.Issue.Fields.Status.Name)
		if strings.Contains(stLower, "done") || strings.Contains(stLower, "closed") || strings.Contains(stLower, "resolved") {
			state = "closed"
		}
		sev := "medium"
		pLower := strings.ToLower(jiraPayload.Issue.Fields.Priority.Name)
		switch {
		case strings.Contains(pLower, "highest") || strings.Contains(pLower, "crit") || strings.Contains(pLower, "blocker"):
			sev = "critical"
		case strings.Contains(pLower, "high"):
			sev = "high"
		case strings.Contains(pLower, "low"):
			sev = "low"
		}
		kind := "bug"
		tLower := strings.ToLower(jiraPayload.Issue.Fields.Issuetype.Name)
		if strings.Contains(tLower, "story") || strings.Contains(tLower, "feat") || strings.Contains(tLower, "task") {
			kind = "feature"
		}
		issueKey := strings.TrimSpace(jiraPayload.Issue.Key)
		browseURL := ""
		if origin := RedactedOrigin(jiraPayload.Issue.Self); origin != "(redacted)" {
			browseURL = origin + "/browse/" + issueKey
		} else if origin := RedactedOrigin(w.prof.APIBaseURL); origin != "(redacted)" {
			browseURL = origin + "/browse/" + issueKey
		}
		var files []string
		for _, attachment := range jiraPayload.Issue.Fields.Attachments {
			files = append(files, attachment.Filename)
		}
		return []port.ExternalIssueEnvelope{{Body: jiraDescriptionText(jiraPayload.Issue.Fields.Description), CreatedAt: jiraPayload.Issue.Fields.Created, Labels: jiraPayload.Issue.Fields.Labels, Attachments: files,
			ExternalRef: fmt.Sprintf("%s:%s", prefix, issueKey),
			Title:       sanitizeSingleLineTitle(jiraPayload.Issue.Fields.Summary, 200),
			Kind:        kind,
			Severity:    sev,
			State:       state,
			Reporter:    strings.TrimSpace(jiraPayload.Issue.Fields.Reporter.DisplayName),
			URL:         browseURL,
		}}, nil, nil
	}

	// 2. Generic NERV envelope batch (`{"issues":[...], "pull_requests":[...]}`)
	var batch genericEnvelopeBatch
	if err := json.Unmarshal(body, &batch); err != nil {
		return nil, nil, fmt.Errorf("invalid connector payload: %w", err)
	}
	for i := range batch.Issues {
		batch.Issues[i].Title = sanitizeSingleLineTitle(batch.Issues[i].Title, 200)
		if batch.Issues[i].State == "" {
			batch.Issues[i].State = "open"
		}
	}
	for i := range batch.PullRequests {
		batch.PullRequests[i].Title = sanitizeSingleLineTitle(batch.PullRequests[i].Title, 200)
		if batch.PullRequests[i].State == "" {
			batch.PullRequests[i].State = "open"
		}
	}
	return batch.Issues, batch.PullRequests, nil
}

// PushGovernanceStatus sends a signed JSON status envelope to `api_base_url`, enforcing No-Write-Down.
func (w *WebhookConnector) PushGovernanceStatus(ctx context.Context, status port.ExternalStatusPush) error {
	if !zone.CanFlowDirect(status.SourceZone, w.prof.Zone) {
		return fmt.Errorf("%w: cannot push %s status to %s connector %q",
			zone.ErrZoneWriteDownDenied, status.SourceZone, w.prof.Zone, w.prof.Name)
	}
	if strings.TrimSpace(w.prof.APIBaseURL) == "" {
		return fmt.Errorf("connector %q has no api_base_url configured for status push", w.prof.Name)
	}
	b, err := json.Marshal(status)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.prof.APIBaseURL, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if envName := strings.TrimSpace(w.prof.AuthEnv); envName != "" {
		if tok := strings.TrimSpace(os.Getenv(envName)); tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
	}
	if secEnv := strings.TrimSpace(w.prof.WebhookSecretEnv); secEnv != "" {
		if sec := strings.TrimSpace(os.Getenv(secEnv)); sec != "" {
			req.Header.Set("X-Nerv-Signature-256", SignHMACSHA256(sec, b))
		}
	}
	resp, err := w.client.Do(req)
	if err != nil {
		return sanitizeHTTPError(w.prof.Provider, http.MethodPost, w.prof.APIBaseURL, err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxConnectorResponseBytes))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("connector %q POST %s failed: HTTP %d", w.prof.Name, RedactedOrigin(w.prof.APIBaseURL), resp.StatusCode)
	}
	return nil
}

// Jira Cloud descriptions can be Atlassian Document Format or plain text.
func jiraDescriptionText(raw json.RawMessage) string {
	var plain string
	if json.Unmarshal(raw, &plain) == nil {
		return plain
	}
	type node struct {
		Text    string
		Content []node
	}
	var doc node
	if json.Unmarshal(raw, &doc) != nil {
		return ""
	}
	var parts []string
	var walk func(node)
	walk = func(n node) {
		if n.Text != "" {
			parts = append(parts, n.Text)
		}
		for _, child := range n.Content {
			walk(child)
		}
	}
	walk(doc)
	return strings.Join(parts, "\n")
}
