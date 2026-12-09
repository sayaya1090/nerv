package connector

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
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

// IncidentConnector connects production observability & incident platforms (`sentry` and `alertmanager`)
// into NERV's Thin Governance Envelope loop (`Feedback` -> `Issue` -> `Case`).
type IncidentConnector struct {
	prof   config.IntegrationProfile
	client *http.Client
}

// NewIncidentConnector validates prof (`sentry` or `alertmanager`) and constructs an IncidentConnector.
func NewIncidentConnector(prof config.IntegrationProfile, allowLoopbackForTest bool) (*IncidentConnector, error) {
	provider := strings.ToLower(strings.TrimSpace(prof.Provider))
	if provider != "sentry" && provider != "alertmanager" {
		return nil, fmt.Errorf("unsupported incident connector provider %q", prof.Provider)
	}
	prof.Provider = provider
	baseURL := strings.TrimRight(strings.TrimSpace(prof.APIBaseURL), "/")
	if baseURL == "" && provider == "sentry" {
		baseURL = "https://sentry.io"
	}
	if baseURL != "" {
		if err := ValidateExternalTargetURL(baseURL, prof.Zone, allowLoopbackForTest); err != nil {
			return nil, err
		}
	}
	prof.APIBaseURL = baseURL
	return &IncidentConnector{
		prof:   prof,
		client: newSafeHTTPClient(prof.Zone, allowLoopbackForTest),
	}, nil
}

func (ic *IncidentConnector) Name() string           { return ic.prof.Name }
func (ic *IncidentConnector) Provider() string       { return ic.prof.Provider }
func (ic *IncidentConnector) Zone() zone.Zone        { return ic.prof.Zone }
func (ic *IncidentConnector) EndpointOrigin() string { return RedactedOrigin(ic.prof.APIBaseURL) }
func (ic *IncidentConnector) AllowsPublicPush() bool { return ic.prof.AllowOutboundPush }
func (ic *IncidentConnector) SupportsIssueClose(targetRef string) bool {
	if ic.prof.Provider != "sentry" {
		return false
	}
	s := strings.TrimPrefix(strings.TrimSpace(targetRef), "sentry:")
	if idx := strings.LastIndex(s, "#"); idx >= 0 {
		s = s[idx+1:]
	}
	return s != "" && safeSentryIssueIDRe.MatchString(s)
}
func (ic *IncidentConnector) Target() string {
	if strings.TrimSpace(ic.prof.Project) != "" {
		return ic.prof.Project
	}
	if strings.TrimSpace(ic.prof.Repo) != "" {
		return ic.prof.Repo
	}
	return RedactedOrigin(ic.prof.APIBaseURL)
}

type sentryIssueItem struct {
	FirstSeen string `json:"firstSeen"`
	ID        string `json:"id"`
	ShortID   string `json:"shortId"`
	Title     string `json:"title"`
	Level     string `json:"level"`  // "fatal" | "error" | "warning"
	Status    string `json:"status"` // "unresolved" | "resolved"
	Permalink string `json:"permalink"`
}

type alertmanagerAlert struct {
	StartsAt    string            `json:"startsAt"`
	Status      string            `json:"status"` // "firing" | "resolved"
	Labels      map[string]string `json:"labels"`
	Annotations map[string]string `json:"annotations"`
	Generator   string            `json:"generatorURL"`
	Fingerprint string            `json:"fingerprint"`
}

// FetchOpenItems pulls unresolved Sentry issues or active Alertmanager v2 alerts.
func (ic *IncidentConnector) FetchOpenItems(ctx context.Context) ([]port.ExternalIssueEnvelope, []port.ExternalPREnvelope, error) {
	if ic.prof.APIBaseURL == "" {
		return nil, nil, fmt.Errorf("%s integration %q has no api_base_url configured for polling", ic.prof.Provider, ic.prof.Name)
	}
	if ic.prof.Provider == "sentry" {
		slug := strings.Trim(strings.TrimSpace(ic.prof.Project), "/")
		if slug == "" {
			slug = strings.Trim(strings.TrimSpace(ic.prof.Repo), "/")
		}
		if !safeGitHubRepoRe.MatchString(slug) {
			return nil, nil, fmt.Errorf("sentry integration %q requires project = \"org/project\" (got %q)", ic.prof.Name, slug)
		}
		rawURL := fmt.Sprintf("%s/api/0/projects/%s/issues/?query=is:unresolved", ic.prof.APIBaseURL, slug)
		var raw []sentryIssueItem
		if err := ic.doGET(ctx, rawURL, &raw); err != nil {
			return nil, nil, err
		}
		out := make([]port.ExternalIssueEnvelope, 0, len(raw))
		for _, si := range raw {
			if env, ok := ic.mapSentryIssue(slug, si); ok {
				out = append(out, env)
			}
		}
		return out, nil, nil
	}

	// Alertmanager v2 `/api/v2/alerts?active=true`
	rawURL := ic.prof.APIBaseURL + "/api/v2/alerts?active=true"
	var raw []alertmanagerAlert
	if err := ic.doGET(ctx, rawURL, &raw); err != nil {
		return nil, nil, err
	}
	var out []port.ExternalIssueEnvelope
	for _, al := range raw {
		if env, ok := ic.mapAlert(al); ok {
			out = append(out, env)
		}
	}
	return out, nil, nil
}

// VerifyWebhookSignature verifies `X-Nerv-Signature-256` or `X-Hub-Signature-256`
// against `os.Getenv(webhook_secret_env)` (fail-closed) for generic inbound triggers.
func (ic *IncidentConnector) VerifyWebhookSignature(headers map[string]string, body []byte) error {
	return verifyConnectorHMAC(ic.prof.WebhookSecretEnv, headers, body)
}

// VerifyAndParseWebhook verifies `Sentry-Hook-Signature` or `X-Nerv-Signature-256` (constant-time HMAC-SHA256)
// fail-closed, and parses Sentry issue alerts or Alertmanager v4 webhook payloads.
func (ic *IncidentConnector) VerifyAndParseWebhook(headers map[string]string, body []byte) ([]port.ExternalIssueEnvelope, []port.ExternalPREnvelope, error) {
	secret := ""
	if strings.TrimSpace(ic.prof.WebhookSecretEnv) != "" {
		secret = os.Getenv(strings.TrimSpace(ic.prof.WebhookSecretEnv))
	}
	sig := headerValueCaseInsensitive(headers, "Sentry-Hook-Signature")
	if sig == "" {
		sig = headerValueCaseInsensitive(headers, "X-Nerv-Signature-256")
	}
	if err := VerifyHMACSHA256(secret, sig, body); err != nil {
		return nil, nil, err
	}

	if ic.prof.Provider == "sentry" {
		var payload struct {
			Action string `json:"action"`
			Data   struct {
				Issue sentryIssueItem `json:"issue"`
			} `json:"data"`
			Issue sentryIssueItem `json:"issue"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			return nil, nil, fmt.Errorf("invalid sentry webhook JSON: %w", err)
		}
		si := payload.Data.Issue
		if si.ID == "" && si.ShortID == "" {
			si = payload.Issue
		}
		if strings.EqualFold(payload.Action, "resolved") {
			si.Status = "resolved"
		}
		slug := strings.Trim(strings.TrimSpace(ic.Target()), "/")
		if slug == "" {
			slug = ic.prof.Name
		}
		if env, ok := ic.mapSentryIssue(slug, si); ok {
			return []port.ExternalIssueEnvelope{env}, nil, nil
		}
		return nil, nil, nil
	}

	// Alertmanager v4 webhook payload: `{"status":"firing"|"resolved","alerts":[...]}`
	var amPayload struct {
		Status string              `json:"status"`
		Alerts []alertmanagerAlert `json:"alerts"`
	}
	if err := json.Unmarshal(body, &amPayload); err != nil {
		return nil, nil, fmt.Errorf("invalid alertmanager webhook JSON: %w", err)
	}
	var out []port.ExternalIssueEnvelope
	for _, al := range amPayload.Alerts {
		if al.Status == "" {
			al.Status = amPayload.Status
		}
		if env, ok := ic.mapAlert(al); ok {
			out = append(out, env)
		}
	}
	return out, nil, nil
}

// PushGovernanceStatus resolves/annotates a Sentry issue or posts a signed Alertmanager/incident status callback
// while strictly enforcing No-Write-Down (`zone.CanFlowDirect`).
func (ic *IncidentConnector) PushGovernanceStatus(ctx context.Context, update port.ExternalStatusPush) error {
	if !zone.CanFlowDirect(update.SourceZone, ic.prof.Zone) {
		return fmt.Errorf("%w: cannot push %s status to %s %s connector %q",
			zone.ErrZoneWriteDownDenied, update.SourceZone, ic.prof.Zone, ic.prof.Provider, ic.prof.Name)
	}
	if ic.prof.APIBaseURL == "" {
		return fmt.Errorf("%s integration %q has no api_base_url configured", ic.prof.Provider, ic.prof.Name)
	}
	if ic.prof.Provider == "sentry" {
		// If ref is `sentry:org/proj#12345` and state is verified/closed/released, mark Sentry issue resolved.
		s := strings.TrimPrefix(strings.TrimSpace(update.TargetRef), "sentry:")
		issueID := s
		if idx := strings.LastIndex(s, "#"); idx >= 0 {
			issueID = s[idx+1:]
		}
		if issueID == "" || !safeSentryIssueIDRe.MatchString(issueID) {
			return fmt.Errorf("%w: invalid sentry issue id in %q", ErrInvalidExternalTarget, update.TargetRef)
		}
		statusVal := "unresolved"
		if update.CloseIssue || update.State == "verified" || update.State == "closed" || update.State == "released" || update.State == "wontfix" {
			statusVal = "resolved"
		}
		b, _ := json.Marshal(map[string]any{"status": statusVal})
		putURL := fmt.Sprintf("%s/api/0/issues/%s/", ic.prof.APIBaseURL, issueID)
		req, err := http.NewRequestWithContext(ctx, http.MethodPut, putURL, bytes.NewReader(b))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		if tok := ic.authToken(); tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		resp, err := ic.client.Do(req)
		if err != nil {
			return sanitizeHTTPError("sentry", http.MethodPut, putURL, err)
		}
		defer resp.Body.Close()
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxConnectorResponseBytes))
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return fmt.Errorf("sentry PUT %s failed: HTTP %d", RedactedOrigin(putURL), resp.StatusCode)
		}
		return nil
	}

	b, err := json.Marshal(update)
	if err != nil {
		return err
	}
	postURL := ic.prof.APIBaseURL + "/status"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, postURL, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if tok := ic.authToken(); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	if secEnv := strings.TrimSpace(ic.prof.WebhookSecretEnv); secEnv != "" {
		if sec := strings.TrimSpace(os.Getenv(secEnv)); sec != "" {
			req.Header.Set("X-Nerv-Signature-256", SignHMACSHA256(sec, b))
		}
	}
	resp, err := ic.client.Do(req)
	if err != nil {
		return sanitizeHTTPError("alertmanager", http.MethodPost, postURL, err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxConnectorResponseBytes))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("alertmanager POST %s failed: HTTP %d", RedactedOrigin(postURL), resp.StatusCode)
	}
	return nil
}

func (ic *IncidentConnector) mapSentryIssue(slug string, si sentryIssueItem) (port.ExternalIssueEnvelope, bool) {
	key := strings.TrimSpace(si.ShortID)
	if key == "" {
		key = strings.TrimSpace(si.ID)
	}
	if key == "" || strings.TrimSpace(si.Title) == "" {
		return port.ExternalIssueEnvelope{}, false
	}
	sev := "high"
	switch strings.ToLower(strings.TrimSpace(si.Level)) {
	case "fatal":
		sev = "critical"
	case "warning", "info":
		sev = "medium"
	}
	state := "open"
	if strings.EqualFold(si.Status, "resolved") {
		state = "closed"
	}
	refID := strings.TrimSpace(si.ID)
	if refID == "" {
		refID = key
	}
	return port.ExternalIssueEnvelope{
		CreatedAt:   si.FirstSeen,
		ExternalRef: fmt.Sprintf("sentry:%s#%s", slug, refID),
		Title:       sanitizeSingleLineTitle(si.Title, 200),
		State:       state,
		Kind:        "incident",
		Severity:    sev,
		Reporter:    "sentry",
		URL:         si.Permalink,
	}, true
}

func (ic *IncidentConnector) mapAlert(al alertmanagerAlert) (port.ExternalIssueEnvelope, bool) {
	name := strings.TrimSpace(al.Labels["alertname"])
	summary := strings.TrimSpace(al.Annotations["summary"])
	if summary == "" {
		summary = strings.TrimSpace(al.Annotations["description"])
	}
	title := summary
	if name != "" && summary != "" {
		title = name + ": " + summary
	} else if name != "" {
		title = name
	}
	if title == "" {
		return port.ExternalIssueEnvelope{}, false
	}
	fp := strings.TrimSpace(al.Fingerprint)
	if fp == "" {
		sum := sha256.Sum256([]byte(name + "|" + al.Labels["service"] + "|" + al.Labels["instance"]))
		fp = hex.EncodeToString(sum[:6])
	}
	proj := strings.TrimSpace(ic.prof.Project)
	if proj == "" {
		proj = strings.TrimSpace(al.Labels["service"])
	}
	if proj == "" {
		proj = ic.prof.Name
	}
	sev := "high"
	switch strings.ToLower(strings.TrimSpace(al.Labels["severity"])) {
	case "critical", "page", "sev0", "sev1":
		sev = "critical"
	case "warning", "medium":
		sev = "medium"
	case "low", "info":
		sev = "low"
	}
	state := "open"
	if strings.EqualFold(al.Status, "resolved") {
		state = "closed"
	}
	return port.ExternalIssueEnvelope{
		CreatedAt:   al.StartsAt,
		ExternalRef: fmt.Sprintf("alertmanager:%s#%s", proj, fp),
		Title:       sanitizeSingleLineTitle(title, 200),
		State:       state,
		Kind:        "incident",
		Severity:    sev,
		Reporter:    "alertmanager",
		URL:         al.Generator,
	}, true
}

func (ic *IncidentConnector) authToken() string {
	if strings.TrimSpace(ic.prof.AuthEnv) == "" {
		return ""
	}
	return strings.TrimSpace(os.Getenv(strings.TrimSpace(ic.prof.AuthEnv)))
}

func (ic *IncidentConnector) doGET(ctx context.Context, rawURL string, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if tok := ic.authToken(); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := ic.client.Do(req)
	if err != nil {
		return sanitizeHTTPError(ic.prof.Provider, http.MethodGet, rawURL, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxConnectorResponseBytes))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("%s GET %s failed: HTTP %d", ic.prof.Provider, RedactedOrigin(rawURL), resp.StatusCode)
	}
	return json.Unmarshal(body, dst)
}
