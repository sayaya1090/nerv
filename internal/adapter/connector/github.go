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
	"slices"
	"strconv"
	"strings"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

const maxConnectorResponseBytes = 2 << 20 // 2 MiB

// GitHubConnector synchronizes GitHub Issues and Pull Requests as Thin Governance Envelopes.
type GitHubConnector struct {
	prof   config.IntegrationProfile
	client *http.Client
}

// NewGitHubConnector validates prof (`owner/repo`, URL SSRF policy) and constructs a GitHubConnector.
func NewGitHubConnector(prof config.IntegrationProfile, allowLoopbackForTest bool) (*GitHubConnector, error) {
	if !safeGitHubRepoRe.MatchString(strings.TrimSpace(prof.Repo)) {
		return nil, fmt.Errorf("github integration %q requires repo = \"owner/repo\" (got %q)", prof.Name, prof.Repo)
	}
	baseURL := strings.TrimRight(strings.TrimSpace(prof.APIBaseURL), "/")
	if baseURL == "" {
		baseURL = "https://api.github.com"
	}
	if err := ValidateExternalTargetURL(baseURL, prof.Zone, allowLoopbackForTest); err != nil {
		return nil, err
	}
	prof.APIBaseURL = baseURL
	return &GitHubConnector{
		prof:   prof,
		client: newSafeHTTPClient(prof.Zone, allowLoopbackForTest),
	}, nil
}

func (g *GitHubConnector) Name() string           { return g.prof.Name }
func (g *GitHubConnector) Provider() string       { return "github" }
func (g *GitHubConnector) Target() string         { return g.prof.Repo }
func (g *GitHubConnector) Zone() zone.Zone        { return g.prof.Zone }
func (g *GitHubConnector) EndpointOrigin() string { return RedactedOrigin(g.prof.APIBaseURL) }
func (g *GitHubConnector) AllowsPublicPush() bool { return g.prof.AllowOutboundPush }

type ghLabel struct {
	Name string `json:"name"`
}

type ghUser struct {
	Login string `json:"login"`
}

type ghIssue struct {
	Number      int       `json:"number"`
	Title       string    `json:"title"`
	Body        string    `json:"body"`
	State       string    `json:"state"`
	HTMLURL     string    `json:"html_url"`
	User        ghUser    `json:"user"`
	Labels      []ghLabel `json:"labels"`
	PullRequest *struct {
		URL string `json:"url"`
	} `json:"pull_request,omitempty"`
}

type ghPull struct {
	Number  int    `json:"number"`
	Title   string `json:"title"`
	Body    string `json:"body"`
	State   string `json:"state"`
	Merged  bool   `json:"merged"`
	HTMLURL string `json:"html_url"`
	User    ghUser `json:"user"`
	Head    struct {
		Ref string `json:"ref"`
		SHA string `json:"sha"`
	} `json:"head"`
	Base struct {
		Ref string `json:"ref"`
	} `json:"base"`
}

// FetchOpenItems fetches open GitHub Issues (excluding PR entries on `/issues`) and open Pull Requests,
// automatically cross-linking `#N` issue references in PR titles/bodies.
func (g *GitHubConnector) FetchOpenItems(ctx context.Context) ([]port.ExternalIssueEnvelope, []port.ExternalPREnvelope, error) {
	issuesURL := fmt.Sprintf("%s/repos/%s/issues?state=open&per_page=50", g.prof.APIBaseURL, g.prof.Repo)
	if len(g.prof.Labels) > 0 {
		issuesURL += "&labels=" + url.QueryEscape(strings.Join(g.prof.Labels, ","))
	}
	var rawIssues []ghIssue
	if err := g.doGET(ctx, issuesURL, &rawIssues); err != nil {
		return nil, nil, err
	}

	pullsURL := fmt.Sprintf("%s/repos/%s/pulls?state=open&per_page=50", g.prof.APIBaseURL, g.prof.Repo)
	var rawPulls []ghPull
	if err := g.doGET(ctx, pullsURL, &rawPulls); err != nil {
		return nil, nil, err
	}

	prsByIssueRef := make(map[string][]string)
	prs := make([]port.ExternalPREnvelope, 0, len(rawPulls))
	for _, pr := range rawPulls {
		env := g.mapPull(pr)
		for _, linked := range env.LinkedIssueRefs {
			prsByIssueRef[linked] = append(prsByIssueRef[linked], env.ExternalRef)
		}
		prs = append(prs, env)
	}

	var issues []port.ExternalIssueEnvelope
	for _, gi := range rawIssues {
		if gi.PullRequest != nil || gi.Number <= 0 {
			continue
		}
		env := g.mapIssue(gi)
		if linked := prsByIssueRef[env.ExternalRef]; len(linked) > 0 {
			slices.Sort(linked)
			env.LinkedPRRefs = slices.Compact(linked)
		}
		issues = append(issues, env)
	}
	return issues, prs, nil
}

// VerifyAndParseWebhook verifies `X-Hub-Signature-256` against `os.Getenv(webhook_secret_env)` (fail-closed)
// and parses GitHub `issues`, `pull_request`, and `ping` events.
func (g *GitHubConnector) VerifyAndParseWebhook(headers map[string]string, body []byte) ([]port.ExternalIssueEnvelope, []port.ExternalPREnvelope, error) {
	secret := ""
	if strings.TrimSpace(g.prof.WebhookSecretEnv) != "" {
		secret = os.Getenv(strings.TrimSpace(g.prof.WebhookSecretEnv))
	}
	sig := headerValueCaseInsensitive(headers, "X-Hub-Signature-256")
	if err := VerifyHMACSHA256(secret, sig, body); err != nil {
		return nil, nil, err
	}

	event := strings.ToLower(headerValueCaseInsensitive(headers, "X-GitHub-Event"))
	switch event {
	case "ping":
		return nil, nil, nil
	case "issues":
		var payload struct {
			Action string  `json:"action"`
			Issue  ghIssue `json:"issue"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			return nil, nil, fmt.Errorf("invalid github issues payload: %w", err)
		}
		if payload.Issue.Number <= 0 || payload.Issue.PullRequest != nil {
			return nil, nil, nil
		}
		return []port.ExternalIssueEnvelope{g.mapIssue(payload.Issue)}, nil, nil

	case "pull_request":
		var payload struct {
			Action      string `json:"action"`
			PullRequest ghPull `json:"pull_request"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			return nil, nil, fmt.Errorf("invalid github pull_request payload: %w", err)
		}
		if payload.PullRequest.Number <= 0 {
			return nil, nil, nil
		}
		return nil, []port.ExternalPREnvelope{g.mapPull(payload.PullRequest)}, nil

	default:
		return nil, nil, nil
	}
}

// PushGovernanceStatus posts a Thin Governance Envelope status update back to the target GitHub Issue/PR
// (and commit status when MergeCommitSHA is present), enforcing strict No-Write-Down (`secure -> open` forbidden!).
func (g *GitHubConnector) PushGovernanceStatus(ctx context.Context, status port.ExternalStatusPush) error {
	if !zone.CanFlowDirect(status.SourceZone, g.prof.Zone) {
		return fmt.Errorf("%w: cannot push %s status to %s github connector %q",
			zone.ErrZoneWriteDownDenied, status.SourceZone, g.prof.Zone, g.prof.Name)
	}
	num, err := g.parseRepoIssueNumber(status.TargetRef)
	if err != nil {
		return err
	}
	commentBody := fmt.Sprintf("[NERV Governance] `%s` · 상태=`%s`", status.EntityID, status.State)
	if status.GatesTotal > 0 {
		commentBody += fmt.Sprintf(" · 검증 관문=`%d/%d`", status.GatesPassed, status.GatesTotal)
	}
	if strings.TrimSpace(status.Summary) != "" {
		commentBody += "\n\n" + sanitizeSingleLineTitle(status.Summary, 240)
	}
	commentURL := fmt.Sprintf("%s/repos/%s/issues/%d/comments", g.prof.APIBaseURL, g.prof.Repo, num)
	if err := g.doPOST(ctx, commentURL, map[string]string{"body": commentBody}); err != nil {
		return err
	}
	if sha := strings.TrimSpace(status.MergeCommitSHA); sha != "" && commitSHARe.MatchString(sha) {
		ghState := "pending"
		switch status.State {
		case "verified", "closed", "released":
			ghState = "success"
		case "aborted", "rolled_back", "failed":
			ghState = "failure"
		}
		statusURL := fmt.Sprintf("%s/repos/%s/statuses/%s", g.prof.APIBaseURL, g.prof.Repo, sha)
		_ = g.doPOST(ctx, statusURL, map[string]string{
			"state":       ghState,
			"context":     "nerv/governance",
			"description": sanitizeSingleLineTitle(status.Summary, 120),
		})
	}
	return nil
}

func (g *GitHubConnector) parseRepoIssueNumber(ref string) (int, error) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(ref), "github:")
	if !ok {
		return 0, fmt.Errorf("%w: %q is not a github:<owner>/<repo>#<num> reference", ErrInvalidExternalTarget, ref)
	}
	repoPart, numPart, ok := strings.Cut(rest, "#")
	if !ok || !strings.EqualFold(repoPart, g.prof.Repo) {
		return 0, fmt.Errorf("%w: %q does not belong to configured repo %q", ErrInvalidExternalTarget, ref, g.prof.Repo)
	}
	n, err := strconv.Atoi(numPart)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("%w: invalid issue/PR number in %q", ErrInvalidExternalTarget, ref)
	}
	return n, nil
}

func (g *GitHubConnector) mapIssue(gi ghIssue) port.ExternalIssueEnvelope {
	var labels []string
	kind := "bug"
	sev := "medium"
	for _, l := range gi.Labels {
		clean := strings.ToLower(strings.TrimSpace(l.Name))
		if clean == "" {
			continue
		}
		labels = append(labels, clean)
		switch {
		case strings.Contains(clean, "sec") || strings.Contains(clean, "cve"):
			kind = "security"
		case strings.Contains(clean, "perf") || strings.Contains(clean, "latency"):
			kind = "perf"
		case strings.Contains(clean, "regress"):
			kind = "regression"
		case strings.Contains(clean, "feat") || strings.Contains(clean, "enhance"):
			kind = "feature"
		}
		switch {
		case strings.Contains(clean, "crit") || clean == "p0" || clean == "sev0":
			sev = "critical"
		case strings.Contains(clean, "high") || clean == "p1" || clean == "sev1":
			if sev != "critical" {
				sev = "high"
			}
		case strings.Contains(clean, "low") || clean == "p3":
			if sev == "medium" {
				sev = "low"
			}
		}
	}
	st := "open"
	if strings.EqualFold(gi.State, "closed") {
		st = "closed"
	}
	return port.ExternalIssueEnvelope{
		ExternalRef: fmt.Sprintf("github:%s#%d", g.prof.Repo, gi.Number),
		Title:       sanitizeSingleLineTitle(gi.Title, 200),
		Kind:        kind,
		Severity:    sev,
		State:       st,
		Reporter:    strings.TrimSpace(gi.User.Login),
		URL:         strings.TrimSpace(gi.HTMLURL),
		Labels:      labels,
	}
}

func (g *GitHubConnector) mapPull(pr ghPull) port.ExternalPREnvelope {
	st := "open"
	if pr.Merged {
		st = "merged"
	} else if strings.EqualFold(pr.State, "closed") {
		st = "closed"
	}
	return port.ExternalPREnvelope{
		ExternalRef:     fmt.Sprintf("github:%s#%d", g.prof.Repo, pr.Number),
		Title:           sanitizeSingleLineTitle(pr.Title, 200),
		State:           st,
		HeadRef:         strings.TrimSpace(pr.Head.Ref),
		BaseRef:         strings.TrimSpace(pr.Base.Ref),
		HeadSHA:         strings.TrimSpace(pr.Head.SHA),
		Author:          strings.TrimSpace(pr.User.Login),
		URL:             strings.TrimSpace(pr.HTMLURL),
		LinkedIssueRefs: extractLinkedRefs(g.prof.Repo, pr.Title, pr.Body, pr.Head.Ref),
	}
}

func (g *GitHubConnector) applyHeaders(req *http.Request) {
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "nerv-governance-connector/1.0")
	if envName := strings.TrimSpace(g.prof.AuthEnv); envName != "" {
		if tok := strings.TrimSpace(os.Getenv(envName)); tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
	}
}

func (g *GitHubConnector) doGET(ctx context.Context, fullURL string, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fullURL, nil)
	if err != nil {
		return err
	}
	g.applyHeaders(req)
	resp, err := g.client.Do(req)
	if err != nil {
		return sanitizeHTTPError("github", http.MethodGet, fullURL, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxConnectorResponseBytes))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("github API GET %s failed: HTTP %d", RedactedOrigin(fullURL), resp.StatusCode)
	}
	return json.Unmarshal(raw, dst)
}

func (g *GitHubConnector) doPOST(ctx context.Context, fullURL string, payload any) error {
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, fullURL, bytes.NewReader(b))
	if err != nil {
		return err
	}
	g.applyHeaders(req)
	req.Header.Set("Content-Type", "application/json")
	resp, err := g.client.Do(req)
	if err != nil {
		return sanitizeHTTPError("github", http.MethodPost, fullURL, err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxConnectorResponseBytes))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("github API POST %s failed: HTTP %d", RedactedOrigin(fullURL), resp.StatusCode)
	}
	return nil
}
