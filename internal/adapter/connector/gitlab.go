package connector

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

var (
	safeGitLabRepoRe = regexp.MustCompile(`^[A-Za-z0-9_.-]+(?:/[A-Za-z0-9_.-]+)+$`)
	glMRNumRefRe     = regexp.MustCompile(`(?:^|[\s(])!([1-9][0-9]*)\b`)
)

// GitLabConnector synchronizes GitLab Issues and Merge Requests (`!N`) for both GitLab.com and
// self-hosted enterprise (`vpc-private`) GitLab instances as Thin Governance Envelopes.
type GitLabConnector struct {
	prof   config.IntegrationProfile
	client *http.Client
}

// NewGitLabConnector validates prof (`group/project` path and URL SSRF policy) and constructs a GitLabConnector.
func NewGitLabConnector(prof config.IntegrationProfile, allowLoopbackForTest bool) (*GitLabConnector, error) {
	repo := strings.TrimSpace(prof.Repo)
	if repo == "" {
		repo = strings.TrimSpace(prof.Project)
	}
	if !safeGitLabRepoRe.MatchString(repo) {
		return nil, fmt.Errorf("gitlab integration %q requires repo = \"group/project\" (got %q)", prof.Name, repo)
	}
	prof.Repo = repo
	baseURL := strings.TrimRight(strings.TrimSpace(prof.APIBaseURL), "/")
	if baseURL == "" {
		baseURL = "https://gitlab.com/api/v4"
	} else if !strings.HasSuffix(baseURL, "/api/v4") {
		baseURL += "/api/v4"
	}
	if err := ValidateExternalTargetURL(baseURL, prof.Zone, allowLoopbackForTest); err != nil {
		return nil, err
	}
	prof.APIBaseURL = baseURL
	return &GitLabConnector{
		prof:   prof,
		client: newSafeHTTPClient(prof.Zone, allowLoopbackForTest),
	}, nil
}

func (g *GitLabConnector) Name() string           { return g.prof.Name }
func (g *GitLabConnector) Provider() string       { return "gitlab" }
func (g *GitLabConnector) Target() string         { return g.prof.Repo }
func (g *GitLabConnector) Zone() zone.Zone        { return g.prof.Zone }
func (g *GitLabConnector) EndpointOrigin() string { return RedactedOrigin(g.prof.APIBaseURL) }
func (g *GitLabConnector) AllowsPublicPush() bool { return g.prof.AllowOutboundPush }

type glIssue struct {
	IID    int      `json:"iid"`
	Title  string   `json:"title"`
	Desc   string   `json:"description"`
	State  string   `json:"state"` // "opened" | "closed"
	WebURL string   `json:"web_url"`
	Labels []string `json:"labels"`
	Author struct {
		Username string `json:"username"`
	} `json:"author"`
}

type glMergeRequest struct {
	IID          int    `json:"iid"`
	Title        string `json:"title"`
	Description  string `json:"description"`
	State        string `json:"state"` // "opened" | "merged" | "closed"
	WebURL       string `json:"web_url"`
	SHA          string `json:"sha"`
	SourceBranch string `json:"source_branch"`
	TargetBranch string `json:"target_branch"`
	Author       struct {
		Username string `json:"username"`
	} `json:"author"`
}

// FetchOpenItems fetches open GitLab Issues and open Merge Requests, cross-linking `#N` issue references.
func (g *GitLabConnector) FetchOpenItems(ctx context.Context) ([]port.ExternalIssueEnvelope, []port.ExternalPREnvelope, error) {
	encProj := url.PathEscape(g.prof.Repo)
	issuesURL := fmt.Sprintf("%s/projects/%s/issues?state=opened&per_page=50", g.prof.APIBaseURL, encProj)
	if len(g.prof.Labels) > 0 {
		issuesURL += "&labels=" + url.QueryEscape(strings.Join(g.prof.Labels, ","))
	}
	var rawIssues []glIssue
	if err := g.doGET(ctx, issuesURL, &rawIssues); err != nil {
		return nil, nil, err
	}

	mrsURL := fmt.Sprintf("%s/projects/%s/merge_requests?state=opened&per_page=50", g.prof.APIBaseURL, encProj)
	var rawMRs []glMergeRequest
	if err := g.doGET(ctx, mrsURL, &rawMRs); err != nil {
		return nil, nil, err
	}

	mrsByIssueRef := make(map[string][]string)
	prs := make([]port.ExternalPREnvelope, 0, len(rawMRs))
	for _, mr := range rawMRs {
		if mr.IID <= 0 {
			continue
		}
		env := g.mapMR(mr)
		for _, linked := range env.LinkedIssueRefs {
			mrsByIssueRef[linked] = append(mrsByIssueRef[linked], env.ExternalRef)
		}
		prs = append(prs, env)
	}

	issues := make([]port.ExternalIssueEnvelope, 0, len(rawIssues))
	for _, gi := range rawIssues {
		if gi.IID <= 0 {
			continue
		}
		env := g.mapIssue(gi)
		if linked := mrsByIssueRef[env.ExternalRef]; len(linked) > 0 {
			slices.Sort(linked)
			env.LinkedPRRefs = slices.Compact(linked)
		}
		issues = append(issues, env)
	}
	return issues, prs, nil
}

// VerifyAndParseWebhook verifies `X-Gitlab-Token` (constant-time) or `X-Nerv-Signature-256` (HMAC-SHA256)
// fail-closed, and parses GitLab `Issue Hook` and `Merge Request Hook` payloads.
func (g *GitLabConnector) VerifyAndParseWebhook(headers map[string]string, body []byte) ([]port.ExternalIssueEnvelope, []port.ExternalPREnvelope, error) {
	secret := ""
	if strings.TrimSpace(g.prof.WebhookSecretEnv) != "" {
		secret = strings.TrimSpace(os.Getenv(strings.TrimSpace(g.prof.WebhookSecretEnv)))
	}
	if secret == "" {
		return nil, nil, port.ErrInvalidWebhookSignature
	}
	glTok := headerValueCaseInsensitive(headers, "X-Gitlab-Token")
	hmacSig := headerValueCaseInsensitive(headers, "X-Nerv-Signature-256")
	if glTok != "" {
		d1 := sha256.Sum256([]byte(glTok))
		d2 := sha256.Sum256([]byte(secret))
		if subtle.ConstantTimeCompare(d1[:], d2[:]) != 1 {
			return nil, nil, port.ErrInvalidWebhookSignature
		}
	} else if err := VerifyHMACSHA256(secret, hmacSig, body); err != nil {
		return nil, nil, err
	}

	var envelope struct {
		ObjectKind string `json:"object_kind"`
		User       struct {
			Username string `json:"username"`
		} `json:"user"`
		Labels []struct {
			Title string `json:"title"`
		} `json:"labels"`
		ObjectAttributes struct {
			IID          int    `json:"iid"`
			Title        string `json:"title"`
			Description  string `json:"description"`
			State        string `json:"state"`
			URL          string `json:"url"`
			SourceBranch string `json:"source_branch"`
			TargetBranch string `json:"target_branch"`
			LastCommit   struct {
				ID string `json:"id"`
			} `json:"last_commit"`
		} `json:"object_attributes"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, nil, fmt.Errorf("invalid gitlab webhook JSON: %w", err)
	}
	oa := envelope.ObjectAttributes
	if oa.IID <= 0 {
		return nil, nil, nil
	}
	switch strings.ToLower(strings.TrimSpace(envelope.ObjectKind)) {
	case "issue":
		var lbls []string
		for _, l := range envelope.Labels {
			lbls = append(lbls, l.Title)
		}
		gi := glIssue{
			IID:    oa.IID,
			Title:  oa.Title,
			Desc:   oa.Description,
			State:  oa.State,
			WebURL: oa.URL,
			Labels: lbls,
		}
		gi.Author.Username = envelope.User.Username
		return []port.ExternalIssueEnvelope{g.mapIssue(gi)}, nil, nil

	case "merge_request":
		mr := glMergeRequest{
			IID:          oa.IID,
			Title:        oa.Title,
			Description:  oa.Description,
			State:        oa.State,
			WebURL:       oa.URL,
			SHA:          oa.LastCommit.ID,
			SourceBranch: oa.SourceBranch,
			TargetBranch: oa.TargetBranch,
		}
		mr.Author.Username = envelope.User.Username
		return nil, []port.ExternalPREnvelope{g.mapMR(mr)}, nil
	default:
		return nil, nil, nil
	}
}

// PushGovernanceStatus posts a sanitized NERV governance note onto the linked GitLab Issue or MR (`#N` / `!N`)
// and optionally updates GitLab commit status when CommitSHA is provided, enforcing No-Write-Down.
func (g *GitLabConnector) PushGovernanceStatus(ctx context.Context, update port.ExternalStatusPush) error {
	if !zone.CanFlowDirect(update.SourceZone, g.prof.Zone) {
		return fmt.Errorf("%w: cannot push %s status to %s gitlab connector %q",
			zone.ErrZoneWriteDownDenied, update.SourceZone, g.prof.Zone, g.prof.Name)
	}
	encProj := url.PathEscape(g.prof.Repo)
	kind, iid, err := g.parseTargetRef(update.TargetRef)
	if err != nil {
		return err
	}
	noteBody := fmt.Sprintf("**[NERV 거버넌스 상태 동기화]**\n- 단계: `%s` · 관문: `%d/%d`\n- 대상: `%s` (`%s`)\n- 요약: %s",
		update.State, update.GatesPassed, update.GatesTotal,
		emptyOrDash(update.EntityKind), emptyOrDash(update.EntityID),
		sanitizeSingleLineTitle(update.Summary, 240),
	)
	var noteURL string
	if kind == "mr" {
		noteURL = fmt.Sprintf("%s/projects/%s/merge_requests/%d/notes", g.prof.APIBaseURL, encProj, iid)
	} else {
		noteURL = fmt.Sprintf("%s/projects/%s/issues/%d/notes", g.prof.APIBaseURL, encProj, iid)
	}
	if err := g.doPOST(ctx, noteURL, map[string]any{"body": noteBody}); err != nil {
		return err
	}
	if commitSHARe.MatchString(strings.TrimSpace(update.MergeCommitSHA)) {
		glState := "running"
		switch update.State {
		case "verified", "closed", "released":
			glState = "success"
		case "aborted", "rolled_back", "failed":
			glState = "failed"
		}
		stURL := fmt.Sprintf("%s/projects/%s/statuses/%s", g.prof.APIBaseURL, encProj, strings.TrimSpace(update.MergeCommitSHA))
		_ = g.doPOST(ctx, stURL, map[string]any{
			"state":       glState,
			"name":        "nerv/governance",
			"description": sanitizeSingleLineTitle(update.Summary, 120),
		})
	}
	return nil
}

func (g *GitLabConnector) mapIssue(gi glIssue) port.ExternalIssueEnvelope {
	state := "open"
	if strings.EqualFold(gi.State, "closed") {
		state = "closed"
	}
	kind, sev := classifyGitHubLabelsStrings(gi.Labels)
	var mrRefs []string
	for _, m := range glMRNumRefRe.FindAllStringSubmatch(gi.Title+"\n"+gi.Desc, -1) {
		mrRefs = append(mrRefs, fmt.Sprintf("gitlab:%s!%s", g.prof.Repo, m[1]))
	}
	slices.Sort(mrRefs)
	return port.ExternalIssueEnvelope{
		ExternalRef:  fmt.Sprintf("gitlab:%s#%d", g.prof.Repo, gi.IID),
		Title:        sanitizeSingleLineTitle(gi.Title, 200),
		State:        state,
		Kind:         kind,
		Severity:     sev,
		Labels:       slices.Clone(gi.Labels),
		Reporter:     gi.Author.Username,
		URL:          gi.WebURL,
		LinkedPRRefs: slices.Compact(mrRefs),
	}
}

func (g *GitLabConnector) mapMR(mr glMergeRequest) port.ExternalPREnvelope {
	state := "open"
	switch strings.ToLower(strings.TrimSpace(mr.State)) {
	case "merged":
		state = "merged"
	case "closed":
		state = "closed"
	}
	var linked []string
	for _, m := range issueNumRefRe.FindAllStringSubmatch(mr.Title+"\n"+mr.Description, -1) {
		linked = append(linked, fmt.Sprintf("gitlab:%s#%s", g.prof.Repo, m[1]))
	}
	for _, m := range nervIDRefRe.FindAllStringSubmatch(mr.Title+"\n"+mr.Description, -1) {
		linked = append(linked, m[1])
	}
	slices.Sort(linked)
	return port.ExternalPREnvelope{
		ExternalRef:     fmt.Sprintf("gitlab:%s!%d", g.prof.Repo, mr.IID),
		Title:           sanitizeSingleLineTitle(mr.Title, 200),
		State:           state,
		HeadRef:         mr.SourceBranch,
		BaseRef:         mr.TargetBranch,
		HeadSHA:         mr.SHA,
		Author:          mr.Author.Username,
		URL:             mr.WebURL,
		LinkedIssueRefs: slices.Compact(linked),
	}
}

func (g *GitLabConnector) parseTargetRef(extRef string) (string, int, error) {
	s := strings.TrimSpace(extRef)
	s = strings.TrimPrefix(s, "gitlab:")
	if idx := strings.LastIndex(s, "!"); idx >= 0 {
		repoPart := s[:idx]
		if repoPart != "" && !strings.EqualFold(repoPart, g.prof.Repo) {
			return "", 0, fmt.Errorf("%w: ref %q does not belong to gitlab project %q", ErrInvalidExternalTarget, extRef, g.prof.Repo)
		}
		n, err := strconv.Atoi(s[idx+1:])
		if err != nil || n <= 0 {
			return "", 0, fmt.Errorf("%w: %q", ErrInvalidExternalTarget, extRef)
		}
		return "mr", n, nil
	}
	if idx := strings.LastIndex(s, "#"); idx >= 0 {
		repoPart := s[:idx]
		if repoPart != "" && !strings.EqualFold(repoPart, g.prof.Repo) {
			return "", 0, fmt.Errorf("%w: ref %q does not belong to gitlab project %q", ErrInvalidExternalTarget, extRef, g.prof.Repo)
		}
		n, err := strconv.Atoi(s[idx+1:])
		if err != nil || n <= 0 {
			return "", 0, fmt.Errorf("%w: %q", ErrInvalidExternalTarget, extRef)
		}
		return "issue", n, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n <= 0 {
		return "", 0, fmt.Errorf("%w: %q", ErrInvalidExternalTarget, extRef)
	}
	return "issue", n, nil
}

func (g *GitLabConnector) authToken() string {
	if strings.TrimSpace(g.prof.AuthEnv) == "" {
		return ""
	}
	return strings.TrimSpace(os.Getenv(strings.TrimSpace(g.prof.AuthEnv)))
}

func (g *GitLabConnector) doGET(ctx context.Context, rawURL string, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if tok := g.authToken(); tok != "" {
		req.Header.Set("PRIVATE-TOKEN", tok)
	}
	resp, err := g.client.Do(req)
	if err != nil {
		return sanitizeHTTPError("gitlab", http.MethodGet, rawURL, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxConnectorResponseBytes))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("gitlab GET %s failed: HTTP %d", RedactedOrigin(rawURL), resp.StatusCode)
	}
	return json.Unmarshal(body, dst)
}

func (g *GitLabConnector) doPOST(ctx context.Context, rawURL string, payload any) error {
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if tok := g.authToken(); tok != "" {
		req.Header.Set("PRIVATE-TOKEN", tok)
	}
	resp, err := g.client.Do(req)
	if err != nil {
		return sanitizeHTTPError("gitlab", http.MethodPost, rawURL, err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxConnectorResponseBytes))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("gitlab POST %s failed: HTTP %d", RedactedOrigin(rawURL), resp.StatusCode)
	}
	return nil
}

func classifyGitHubLabelsStrings(labels []string) (string, string) {
	kind := "bug"
	sev := "medium"
	for _, raw := range labels {
		l := strings.ToLower(strings.TrimSpace(raw))
		switch {
		case strings.Contains(l, "critical") || l == "p0" || l == "sev0" || l == "sev1":
			sev = "critical"
		case (strings.Contains(l, "high") || l == "p1" || l == "security") && sev != "critical":
			sev = "high"
		case (strings.Contains(l, "low") || l == "p3") && sev == "medium":
			sev = "low"
		}
		switch {
		case strings.Contains(l, "feat") || strings.Contains(l, "enhance"):
			kind = "feature"
		case strings.Contains(l, "perf") || strings.Contains(l, "latency"):
			kind = "perf"
		case strings.Contains(l, "incident") || strings.Contains(l, "outage"):
			kind = "incident"
		}
	}
	return kind, sev
}
