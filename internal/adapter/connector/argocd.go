package connector

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

var safeArgoAppNameRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

// ArgoCDConnector provides GitOps revision sync and cluster health verification,
// comparing `status.sync.revision` against NERV's approved `candidate_sha` and distinguishing `Synced + Degraded` from `Synced + Healthy`.
type ArgoCDConnector struct {
	prof   config.IntegrationProfile
	client *http.Client
}

// NewArgoCDConnector validates `api_base_url` against SSRF and zone rules and constructs an ArgoCDConnector.
func NewArgoCDConnector(prof config.IntegrationProfile, allowLoopbackForTest bool) (*ArgoCDConnector, error) {
	baseURL := strings.TrimRight(strings.TrimSpace(prof.APIBaseURL), "/")
	if baseURL == "" {
		return nil, fmt.Errorf("argocd integration %q requires api_base_url (e.g. \"https://argocd.corp.internal\")", prof.Name)
	}
	if err := ValidateExternalTargetURL(baseURL, prof.Zone, allowLoopbackForTest); err != nil {
		return nil, err
	}
	prof.APIBaseURL = baseURL
	return &ArgoCDConnector{
		prof:   prof,
		client: newSafeHTTPClient(prof.Zone, allowLoopbackForTest),
	}, nil
}

func (a *ArgoCDConnector) Name() string     { return a.prof.Name }
func (a *ArgoCDConnector) Provider() string { return "argocd" }
func (a *ArgoCDConnector) Target() string {
	return firstNonEmpty(a.prof.App, RedactedOrigin(a.prof.APIBaseURL))
}
func (a *ArgoCDConnector) Zone() zone.Zone            { return a.prof.Zone }
func (a *ArgoCDConnector) EndpointOrigin() string     { return RedactedOrigin(a.prof.APIBaseURL) }
func (a *ArgoCDConnector) AllowsPublicPush() bool     { return a.prof.AllowOutboundPush }
func (a *ArgoCDConnector) DefaultApplication() string { return strings.TrimSpace(a.prof.App) }

func (a *ArgoCDConnector) FetchOpenItems(context.Context) ([]port.ExternalIssueEnvelope, []port.ExternalPREnvelope, error) {
	return nil, nil, nil
}

func (a *ArgoCDConnector) VerifyAndParseWebhook(map[string]string, []byte) ([]port.ExternalIssueEnvelope, []port.ExternalPREnvelope, error) {
	return nil, nil, port.ErrInvalidWebhookSignature
}

func (a *ArgoCDConnector) PushGovernanceStatus(context.Context, port.ExternalStatusPush) error {
	return fmt.Errorf("argocd connector %q is read-only", a.prof.Name)
}

// FetchGitOpsStatus queries Argo CD `/api/v1/applications/{app}` and verifies both sync revision alignment with candidateSHA and live health.
func (a *ArgoCDConnector) FetchGitOpsStatus(ctx context.Context, appName, candidateSHA string) (delivery.ReleaseGitOpsReport, error) {
	app := strings.TrimSpace(firstNonEmpty(appName, a.prof.App))
	if !safeArgoAppNameRe.MatchString(app) {
		return delivery.ReleaseGitOpsReport{}, fmt.Errorf("%w: invalid argocd application name %q", ErrInvalidExternalTarget, app)
	}
	endpoint := fmt.Sprintf("%s/api/v1/applications/%s", a.prof.APIBaseURL, url.PathEscape(app))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return delivery.ReleaseGitOpsReport{}, err
	}
	a.setHeaders(req)
	resp, err := a.client.Do(req)
	if err != nil {
		return delivery.ReleaseGitOpsReport{}, sanitizeHTTPError("argocd", http.MethodGet, endpoint, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxConnectorResponseBytes))
	if err != nil {
		return delivery.ReleaseGitOpsReport{}, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return delivery.ReleaseGitOpsReport{}, fmt.Errorf("argocd GET %s failed: HTTP %d", RedactedOrigin(a.prof.APIBaseURL), resp.StatusCode)
	}

	var payload struct {
		Status struct {
			Sync struct {
				Status   string `json:"status"`
				Revision string `json:"revision"`
			} `json:"sync"`
			Health struct {
				Status string `json:"status"`
			} `json:"health"`
			OperationState struct {
				FinishedAt string `json:"finishedAt"`
				Phase      string `json:"phase"`
				Operation  struct {
					Info []struct {
						Name  string
						Value string
					} `json:"info"`
				} `json:"operation"`
			} `json:"operationState"`
		} `json:"status"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return delivery.ReleaseGitOpsReport{}, fmt.Errorf("invalid argocd application JSON: %w", err)
	}

	syncSt := normalizeArgoSyncStatus(payload.Status.Sync.Status)
	healthSt := normalizeArgoHealthStatus(payload.Status.Health.Status)
	syncedRev := strings.ToLower(strings.TrimSpace(payload.Status.Sync.Revision))
	candRev := strings.ToLower(strings.TrimSpace(candidateSHA))
	revMatch := gitRevisionsMatch(candRev, syncedRev)
	appURL := delivery.SanitizeExternalHTTPURL(fmt.Sprintf("%s/applications/%s", a.prof.APIBaseURL, url.PathEscape(app)))

	operationID := ""
	for _, info := range payload.Status.OperationState.Operation.Info {
		if info.Name == "nerv-rollout" {
			operationID = info.Value
		}
	}
	return delivery.ReleaseGitOpsReport{
		OperationID: operationID, OperationPhase: payload.Status.OperationState.Phase,
		Connector:      a.prof.Name,
		Provider:       "argocd",
		Application:    app,
		CandidateSHA:   strings.TrimSpace(candidateSHA),
		SyncStatus:     syncSt,
		SyncedRevision: syncedRev,
		RevisionMatch:  revMatch,
		HealthStatus:   healthSt,
		FinishedAt:     strings.TrimSpace(payload.Status.OperationState.FinishedAt),
		AppURL:         appURL,
		CheckedAt:      time.Now().UTC().Format(time.RFC3339),
	}, nil
}

func normalizeArgoSyncStatus(raw string) delivery.GitOpsSyncStatus {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "synced":
		return delivery.GitOpsSynced
	case "outofsync":
		return delivery.GitOpsOutOfSync
	default:
		return delivery.GitOpsSyncUnknown
	}
}

func normalizeArgoHealthStatus(raw string) delivery.GitOpsHealthStatus {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "healthy":
		return delivery.GitOpsHealthy
	case "progressing":
		return delivery.GitOpsProgressing
	case "degraded", "suspended":
		return delivery.GitOpsDegraded
	case "missing":
		return delivery.GitOpsMissing
	default:
		return delivery.GitOpsHealthUnknown
	}
}

func gitRevisionsMatch(cand, synced string) bool {
	if cand == "" || synced == "" {
		return false
	}
	if cand == synced {
		return true
	}
	shorter, longer := cand, synced
	if len(shorter) > len(longer) {
		shorter, longer = longer, shorter
	}
	if len(shorter) < 7 {
		return false
	}
	return strings.HasPrefix(longer, shorter)
}

func (a *ArgoCDConnector) setHeaders(req *http.Request) {
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "nerv-governance-connector/1.0")
	if envName := strings.TrimSpace(a.prof.AuthEnv); envName != "" {
		if tok := strings.TrimSpace(os.Getenv(envName)); tok != "" {
			req.Header.Set("Authorization", "Bearer "+strings.TrimPrefix(tok, "Bearer "))
		}
	}
}

func (a *ArgoCDConnector) DispatchGitOpsRevision(ctx context.Context, application, revision, operationID string) error {
	if !a.prof.AllowOutboundPush {
		return fmt.Errorf("Argo CD sync disabled on connector %s", a.prof.Name)
	}
	if !safeArgoAppNameRe.MatchString(application) || operationID == "" || !delivery.ValidCommitRevision(revision) {
		return fmt.Errorf("invalid application, revision or operation ID")
	}
	endpoint := a.prof.APIBaseURL + "/api/v1/applications/" + url.PathEscape(application) + "/sync"
	body, err := json.Marshal(map[string]any{"revision": revision, "infos": []map[string]string{{"name": "nerv-rollout", "value": operationID}}})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	a.setHeaders(req)
	req.Header.Set("Content-Type", "application/json")
	resp, err := a.client.Do(req)
	if err != nil {
		return sanitizeHTTPError("argocd", http.MethodPost, endpoint, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("Argo CD sync returned HTTP %d", resp.StatusCode)
	}
	return nil
}
