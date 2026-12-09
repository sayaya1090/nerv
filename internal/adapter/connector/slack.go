package connector

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// SlackConnector delivers sanitized 4-line NERV Governance Cards to Slack / Mattermost webhooks and
// ingests signed Slack event / incident triage callbacks (`X-Slack-Signature` v0 HMAC-SHA256 + replay guard).
type SlackConnector struct {
	prof   config.IntegrationProfile
	client *http.Client
}

// NewSlackConnector validates prof and constructs a SlackConnector.
func NewSlackConnector(prof config.IntegrationProfile, allowLoopbackForTest bool) (*SlackConnector, error) {
	baseURL := strings.TrimRight(strings.TrimSpace(prof.APIBaseURL), "/")
	if baseURL != "" {
		if err := ValidateExternalTargetURL(baseURL, prof.Zone, allowLoopbackForTest); err != nil {
			return nil, err
		}
	}
	prof.APIBaseURL = baseURL
	return &SlackConnector{
		prof:   prof,
		client: newSafeHTTPClient(prof.Zone, allowLoopbackForTest),
	}, nil
}

func (sc *SlackConnector) Name() string           { return sc.prof.Name }
func (sc *SlackConnector) Provider() string       { return "slack" }
func (sc *SlackConnector) Zone() zone.Zone        { return sc.prof.Zone }
func (sc *SlackConnector) EndpointOrigin() string { return RedactedOrigin(sc.prof.APIBaseURL) }
func (sc *SlackConnector) AllowsPublicPush() bool { return sc.prof.AllowOutboundPush }
func (sc *SlackConnector) Target() string {
	if strings.TrimSpace(sc.prof.Project) != "" {
		return sc.prof.Project // channel label e.g. "#eng-governance"
	}
	return RedactedOrigin(sc.prof.APIBaseURL)
}

// FetchOpenItems returns empty slices for Slack (Slack events arrive via signed webhooks).
func (sc *SlackConnector) FetchOpenItems(context.Context) ([]port.ExternalIssueEnvelope, []port.ExternalPREnvelope, error) {
	return nil, nil, nil
}

// VerifyWebhookSignature verifies `X-Nerv-Signature-256` or `X-Hub-Signature-256`
// against `os.Getenv(webhook_secret_env)` (fail-closed) for generic inbound triggers.
func (sc *SlackConnector) VerifyWebhookSignature(headers map[string]string, body []byte) error {
	return verifyConnectorHMAC(sc.prof.WebhookSecretEnv, headers, body)
}

// VerifyAndParseWebhook verifies Slack's `X-Slack-Signature` (`v0=<hex>`) and `X-Slack-Request-Timestamp`
// (5-minute replay-attack window) against `webhook_secret_env` fail-closed.
func (sc *SlackConnector) VerifyAndParseWebhook(headers map[string]string, body []byte) ([]port.ExternalIssueEnvelope, []port.ExternalPREnvelope, error) {
	secret := ""
	if strings.TrimSpace(sc.prof.WebhookSecretEnv) != "" {
		secret = strings.TrimSpace(os.Getenv(strings.TrimSpace(sc.prof.WebhookSecretEnv)))
	}
	if secret == "" {
		return nil, nil, port.ErrInvalidWebhookSignature
	}
	slackSig := headerValueCaseInsensitive(headers, "X-Slack-Signature")
	slackTS := headerValueCaseInsensitive(headers, "X-Slack-Request-Timestamp")
	if err := VerifySlackSignature(secret, slackTS, slackSig, body, time.Now()); err != nil {
		return nil, nil, err
	}

	var payload struct {
		Type    string `json:"type"`
		EventID string `json:"event_id"`
		Event   struct {
			Type  string `json:"type"`
			Files []struct {
				Name string `json:"name"`
			} `json:"files"`
			Channel string `json:"channel"`
			User    string `json:"user"`
			Text    string `json:"text"`
			TS      string `json:"ts"`
		} `json:"event"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, nil, fmt.Errorf("invalid slack webhook JSON: %w", err)
	}
	if payload.Type == "url_verification" || strings.TrimSpace(payload.Event.Text) == "" {
		return nil, nil, nil
	}
	chanID := strings.TrimSpace(payload.Event.Channel)
	if chanID == "" {
		chanID = sc.prof.Name
	}
	evKey := strings.TrimSpace(payload.EventID)
	if evKey == "" {
		evKey = strings.ReplaceAll(strings.TrimSpace(payload.Event.TS), ".", "_")
	}
	if evKey == "" {
		return nil, nil, nil
	}
	var files []string
	for _, file := range payload.Event.Files {
		files = append(files, file.Name)
	}
	var created string
	sec, frac, _ := strings.Cut(payload.Event.TS, ".")
	if n, err := strconv.ParseInt(sec, 10, 64); err == nil {
		ns, _ := strconv.Atoi((frac + "000000000")[:9])
		created = time.Unix(n, int64(ns)).UTC().Format(time.RFC3339Nano)
	}
	return []port.ExternalIssueEnvelope{{Attachments: files, CreatedAt: created, Body: payload.Event.Text,
		ExternalRef: fmt.Sprintf("slack:%s#%s", chanID, evKey),
		Title:       sanitizeSingleLineTitle(payload.Event.Text, 200),
		State:       "open",
		Kind:        "bug",
		Severity:    "medium",
		Reporter:    payload.Event.User,
	}}, nil, nil
}

// VerifySlackSignature verifies `v0=<hex>` computed over `"v0:" + timestamp + ":" + body` and rejects
// timestamps older/newer than 5 minutes to prevent replay attacks.
func VerifySlackSignature(signingSecret, timestampHeader, sigHeader string, body []byte, now time.Time) error {
	sec := strings.TrimSpace(signingSecret)
	tsStr := strings.TrimSpace(timestampHeader)
	rawSig := strings.TrimPrefix(strings.TrimSpace(sigHeader), "v0=")
	if sec == "" || tsStr == "" || len(rawSig) != 64 {
		return port.ErrInvalidWebhookSignature
	}
	tsSec, err := strconv.ParseInt(tsStr, 10, 64)
	if err != nil {
		return port.ErrInvalidWebhookSignature
	}
	diff := now.Unix() - tsSec
	if diff < -300 || diff > 300 {
		return port.ErrInvalidWebhookSignature
	}
	gotMAC, err := hex.DecodeString(rawSig)
	if err != nil {
		return port.ErrInvalidWebhookSignature
	}
	mac := hmac.New(sha256.New, []byte(sec))
	_, _ = mac.Write([]byte("v0:" + tsStr + ":"))
	_, _ = mac.Write(body)
	if !hmac.Equal(gotMAC, mac.Sum(nil)) {
		return port.ErrInvalidWebhookSignature
	}
	return nil
}

// PushGovernanceStatus posts a concise 4-line NERV Governance Summary to the configured Slack / Mattermost
// webhook or `chat.postMessage` endpoint, enforcing `zone.CanFlowDirect` No-Write-Down.
func (sc *SlackConnector) PushGovernanceStatus(ctx context.Context, update port.ExternalStatusPush) error {
	if !zone.CanFlowDirect(update.SourceZone, sc.prof.Zone) {
		return fmt.Errorf("%w: cannot push %s status to %s slack connector %q",
			zone.ErrZoneWriteDownDenied, update.SourceZone, sc.prof.Zone, sc.prof.Name)
	}
	if sc.prof.APIBaseURL == "" {
		return fmt.Errorf("slack integration %q has no api_base_url configured", sc.prof.Name)
	}
	text := fmt.Sprintf("*[NERV 거버넌스 알림]* `%s` (%d/%d 관문)\n• 대상: `%s` (`%s`)\n• 참조: `%s`\n• 요약: %s",
		update.State, update.GatesPassed, update.GatesTotal,
		emptyOrDash(update.EntityKind), emptyOrDash(update.EntityID),
		emptyOrDash(update.TargetRef),
		sanitizeSingleLineTitle(update.Summary, 220),
	)
	msg := map[string]any{"text": text}
	if ch := strings.TrimSpace(sc.prof.Project); ch != "" {
		msg["channel"] = ch
	}
	b, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, sc.prof.APIBaseURL, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if strings.TrimSpace(sc.prof.AuthEnv) != "" {
		if tok := strings.TrimSpace(os.Getenv(strings.TrimSpace(sc.prof.AuthEnv))); tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
	}
	resp, err := sc.client.Do(req)
	if err != nil {
		return sanitizeHTTPError("slack", http.MethodPost, sc.prof.APIBaseURL, err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxConnectorResponseBytes))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("slack POST %s failed: HTTP %d", RedactedOrigin(sc.prof.APIBaseURL), resp.StatusCode)
	}
	return nil
}
