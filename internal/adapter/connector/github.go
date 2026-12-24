package connector

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

const (
	maxConnectorResponseBytes = 2 << 20 // 2 MiB
	maxGitHubETagCacheEntries = 256
	defaultGitHubRateBackoff  = 60 * time.Second
	maxGitHubRateBackoff      = 1 * time.Hour
)

type ghETagEntry struct {
	etag     string
	body     []byte
	nextLink string
	storedAt time.Time
}

// GitHubConnector synchronizes GitHub Issues and Pull Requests as Thin Governance Envelopes.
type GitHubConnector struct {
	prof   config.IntegrationProfile
	client *http.Client

	cacheMu         sync.Mutex
	etagCache       map[string]ghETagEntry
	failureLogCache map[string]ghFailureLogEntry
	rateLimitUntil  time.Time
	nowFn           func() time.Time
	issuesSince     string
	syncStateDir    string
	sinceLoaded     bool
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

func (g *GitHubConnector) IssueFeatures() []string { return slices.Clone(g.prof.IssueFeatures) }
func (g *GitHubConnector) Name() string            { return g.prof.Name }
func (g *GitHubConnector) Provider() string        { return "github" }
func (g *GitHubConnector) Target() string          { return g.prof.Repo }
func (g *GitHubConnector) Zone() zone.Zone         { return g.prof.Zone }
func (g *GitHubConnector) EndpointOrigin() string  { return RedactedOrigin(g.prof.APIBaseURL) }
func (g *GitHubConnector) AllowsPublicPush() bool  { return g.prof.AllowOutboundPush }
func (g *GitHubConnector) AutoPR() bool            { return g.prof.AutoPR }
func (g *GitHubConnector) PushAuthToken() string {
	if envName := strings.TrimSpace(g.prof.AuthEnv); envName != "" {
		return strings.TrimSpace(os.Getenv(envName))
	}
	return ""
}
func (g *GitHubConnector) RequiredWorkflows() []string { return slices.Clone(g.prof.RequiredWorkflows) }
func (g *GitHubConnector) SupportsIssueClose(targetRef string) bool {
	_, err := g.parseRepoIssueNumber(targetRef)
	return err == nil
}

// SupportsIncrementalIssueSync reports that GitHubConnector uses `state=all&since=...` + ETag
// incremental polling so closed/modified issues are detected without periodic full backfill.
func (g *GitHubConnector) SupportsIncrementalIssueSync() bool { return true }

// SetSyncStateDir configures an optional directory where the incremental `since` cursor is persisted.
func (g *GitHubConnector) SetSyncStateDir(dir string) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return
	}
	g.cacheMu.Lock()
	if g.syncStateDir != dir {
		g.syncStateDir = dir
		g.sinceLoaded = false
	}
	g.cacheMu.Unlock()
}

type ghLabel struct {
	Name string `json:"name"`
}

type ghUser struct {
	Login string `json:"login"`
}

type ghIssue struct {
	CreatedAt   string    `json:"created_at"`
	UpdatedAt   string    `json:"updated_at"`
	Number      int       `json:"number"`
	Title       string    `json:"title"`
	Body        string    `json:"body"`
	State       string    `json:"state"`
	HTMLURL     string    `json:"html_url"`
	User        ghUser    `json:"user"`
	Labels      []ghLabel `json:"labels"`
	Comments    int       `json:"comments"`
	PullRequest *struct {
		URL string `json:"url"`
	} `json:"pull_request,omitempty"`
}

type ghIssueComment struct {
	ID        int64  `json:"id"`
	Body      string `json:"body"`
	CreatedAt string `json:"created_at"`
	HTMLURL   string `json:"html_url"`
	User      ghUser `json:"user"`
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

// FetchOpenItems fetches open GitHub Issues (on initial pull) or incremental changes since the last
// successful sync (`state=all&since=...` + ETag) and open Pull Requests (with ETag conditional GET).
func (g *GitHubConnector) FetchOpenItems(ctx context.Context) ([]port.ExternalIssueEnvelope, []port.ExternalPREnvelope, error) {
	return g.FetchOpenItemsWithSkip(ctx, nil)
}

// FetchOpenItemsWithSkip performs incremental GitHub issue/PR polling and skips comment fetches and
// envelope emission for any issue where skipIssue(externalRef, state) returns true.
func (g *GitHubConnector) FetchOpenItemsWithSkip(ctx context.Context, skipIssue func(extRef, state string) bool) ([]port.ExternalIssueEnvelope, []port.ExternalPREnvelope, error) {
	const perPage = 100
	pollStarted := g.now().UTC()
	since := g.getIssuesSince()
	incremental := since != ""

	var issuesBase string
	if incremental {
		issuesBase = fmt.Sprintf("%s/repos/%s/issues?state=all&since=%s&sort=updated&direction=asc&per_page=%d",
			g.prof.APIBaseURL, g.prof.Repo, url.QueryEscape(since), perPage)
	} else {
		issuesBase = fmt.Sprintf("%s/repos/%s/issues?state=open&per_page=%d", g.prof.APIBaseURL, g.prof.Repo, perPage)
	}
	if len(g.prof.Labels) > 0 {
		issuesBase += "&labels=" + url.QueryEscape(strings.Join(g.prof.Labels, ","))
	}
	rawIssues, issuesNotModified, err := g.fetchAllIssuesConditional(ctx, issuesBase, perPage)
	if err != nil {
		return nil, nil, err
	}

	pullsBase := fmt.Sprintf("%s/repos/%s/pulls?state=open&per_page=%d", g.prof.APIBaseURL, g.prof.Repo, perPage)
	rawPulls, pullsNotModified, err := g.fetchAllPullsConditional(ctx, pullsBase, perPage)
	if err != nil {
		return nil, nil, err
	}

	prsByIssueRef := make(map[string][]string)
	var prs []port.ExternalPREnvelope
	if !pullsNotModified {
		prs = make([]port.ExternalPREnvelope, 0, len(rawPulls))
		for _, pr := range rawPulls {
			env := g.mapPull(pr)
			for _, linked := range env.LinkedIssueRefs {
				prsByIssueRef[linked] = append(prsByIssueRef[linked], env.ExternalRef)
			}
			prs = append(prs, env)
		}
	}

	var issues []port.ExternalIssueEnvelope
	if !issuesNotModified {
		for _, gi := range rawIssues {
			if gi.PullRequest != nil || gi.Number <= 0 {
				continue
			}
			env := g.mapIssue(gi)
			if skipIssue != nil && skipIssue(env.ExternalRef, env.State) {
				continue
			}
			if gi.Comments == 0 {
				env.CommentsSynced = true
			} else if gi.Comments > 0 {
				if comments, cErr := g.fetchIssueComments(ctx, gi.Number); cErr == nil {
					env.Comments = comments
					env.CommentsSynced = true
				}
			}
			if linked := prsByIssueRef[env.ExternalRef]; len(linked) > 0 {
				slices.Sort(linked)
				env.LinkedPRRefs = slices.Compact(linked)
			}
			issues = append(issues, env)
		}
	}

	if !incremental {
		g.setIssuesSince(nextGitHubIssuesSince(rawIssues, pollStarted, ""))
	} else if !issuesNotModified && len(rawIssues) > 0 {
		if nextSince := nextGitHubIssuesSince(rawIssues, pollStarted, since); nextSince != "" && nextSince != since {
			g.setIssuesSince(nextSince)
		}
	}
	return issues, prs, nil
}

// VerifyWebhookSignature verifies `X-Nerv-Signature-256` or `X-Hub-Signature-256`
// against `os.Getenv(webhook_secret_env)` (fail-closed) for generic inbound triggers.
func (g *GitHubConnector) VerifyWebhookSignature(headers map[string]string, body []byte) error {
	return verifyConnectorHMAC(g.prof.WebhookSecretEnv, headers, body)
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

	case "issue_comment":
		var payload struct {
			Action  string         `json:"action"`
			Issue   ghIssue        `json:"issue"`
			Comment ghIssueComment `json:"comment"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			return nil, nil, fmt.Errorf("invalid github issue_comment payload: %w", err)
		}
		if payload.Issue.Number <= 0 || payload.Issue.PullRequest != nil {
			return nil, nil, nil
		}
		if payload.Action != "created" && payload.Action != "edited" {
			return nil, nil, nil
		}
		env := g.mapIssue(payload.Issue)
		if c, ok := mapGitHubComment(payload.Comment); ok {
			env.Comments = []port.ExternalIssueComment{c}
			env.CommentsPartial = true
		}
		return []port.ExternalIssueEnvelope{env}, nil, nil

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
	commentBody := strings.TrimSpace(status.CommentBody)
	if commentBody == "" {
		commentBody = fmt.Sprintf("[NERV Governance] `%s` - 상태=`%s`", status.EntityID, status.State)
		if status.GatesTotal > 0 {
			commentBody += fmt.Sprintf(" - 검증 관문=`%d/%d`", status.GatesPassed, status.GatesTotal)
		}
		if strings.TrimSpace(status.Summary) != "" {
			commentBody += "\n\n" + sanitizeSingleLineTitle(status.Summary, 240)
		}
	}
	commentURL := fmt.Sprintf("%s/repos/%s/issues/%d/comments", g.prof.APIBaseURL, g.prof.Repo, num)
	commentErr := g.doPOST(ctx, commentURL, map[string]string{"body": commentBody})
	if !status.CloseIssue {
		if commentErr != nil {
			return commentErr
		}
	} else {
		// When CloseIssue is requested, always attempt PATCH state=closed even if the comment
		// POST hit a transient secondary rate limit so closing the tracker issue is never skipped.
		stateReason := "completed"
		if status.State == "wontfix" || status.State == "not_needed" || status.State == "duplicate" {
			stateReason = "not_planned"
		}
		issueURL := fmt.Sprintf("%s/repos/%s/issues/%d", g.prof.APIBaseURL, g.prof.Repo, num)
		if err := g.doMethod(ctx, http.MethodPatch, issueURL, map[string]string{
			"state":        "closed",
			"state_reason": stateReason,
		}); err != nil {
			// GitHub Pull Requests bridged under /issues/{num} reject state_reason with HTTP 422; retry plain state=closed.
			if strings.Contains(err.Error(), "HTTP 422") {
				err = g.doMethod(ctx, http.MethodPatch, issueURL, map[string]string{"state": "closed"})
			}
			if err != nil {
				return err
			}
		}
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
		labels = append(labels, strings.TrimSpace(l.Name))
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
	cleanBody := strings.TrimSpace(strings.ReplaceAll(gi.Body, "\r\n", "\n"))
	if len(cleanBody) > 16384 {
		cut := 16384
		for cut > 0 && (cleanBody[cut]&0xC0) == 0x80 {
			cut--
		}
		cleanBody = strings.TrimSpace(cleanBody[:cut])
	}
	return port.ExternalIssueEnvelope{
		CreatedAt:   gi.CreatedAt,
		ExternalRef: fmt.Sprintf("github:%s#%d", g.prof.Repo, gi.Number),
		Title:       sanitizeSingleLineTitle(gi.Title, 200),
		Body:        cleanBody,
		Kind:        kind,
		Severity:    sev,
		State:       st,
		Reporter:    strings.TrimSpace(gi.User.Login),
		URL:         strings.TrimSpace(gi.HTMLURL),
		Labels:      labels,
	}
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

func mapGitHubComment(gc ghIssueComment) (port.ExternalIssueComment, bool) {
	body := cleanCommentBody(gc.Body)
	if body == "" || strings.HasPrefix(body, "[NERV Governance]") {
		return port.ExternalIssueComment{}, false
	}
	id := ""
	if gc.ID > 0 {
		id = strconv.FormatInt(gc.ID, 10)
	}
	return port.ExternalIssueComment{
		ID:        id,
		Author:    strings.TrimSpace(gc.User.Login),
		Body:      body,
		CreatedAt: strings.TrimSpace(gc.CreatedAt),
		URL:       strings.TrimSpace(gc.HTMLURL),
	}, true
}

func (g *GitHubConnector) fetchIssueComments(ctx context.Context, number int) ([]port.ExternalIssueComment, error) {
	nextURL := fmt.Sprintf("%s/repos/%s/issues/%d/comments?per_page=100", g.prof.APIBaseURL, g.prof.Repo, number)
	var out []port.ExternalIssueComment
	for page := 0; nextURL != "" && page < 10; page++ {
		var raw []ghIssueComment
		linkNext, err := g.doGETPage(ctx, nextURL, &raw)
		if err != nil {
			return nil, err
		}
		for _, gc := range raw {
			if c, ok := mapGitHubComment(gc); ok {
				out = append(out, c)
			}
		}
		nextURL = linkNext
	}
	if len(out) > maxSyncedCommentsPerIssue {
		out = out[len(out)-maxSyncedCommentsPerIssue:]
	}
	return out, nil
}

// FetchIssueByRef fetches a single GitHub issue (open or closed) and its comments by externalRef
// (e.g. "github:owner/repo#194") so already-tracked issues stay up to date even after closing.
func (g *GitHubConnector) FetchIssueByRef(ctx context.Context, externalRef string) (port.ExternalIssueEnvelope, bool, error) {
	num, err := g.parseRepoIssueNumber(externalRef)
	if err != nil {
		return port.ExternalIssueEnvelope{}, false, nil
	}
	u := fmt.Sprintf("%s/repos/%s/issues/%d", g.prof.APIBaseURL, g.prof.Repo, num)
	var gi ghIssue
	if _, err := g.doGETPage(ctx, u, &gi); err != nil {
		return port.ExternalIssueEnvelope{}, false, err
	}
	if gi.PullRequest != nil || gi.Number <= 0 {
		return port.ExternalIssueEnvelope{}, false, nil
	}
	env := g.mapIssue(gi)
	if gi.Comments == 0 {
		env.CommentsSynced = true
	} else if gi.Comments > 0 {
		if comments, cErr := g.fetchIssueComments(ctx, gi.Number); cErr == nil {
			env.Comments = comments
			env.CommentsSynced = true
		}
	}
	return env, true, nil
}

// FetchPRByRef fetches a single GitHub Pull Request (open, closed, or merged) by externalRef
// (e.g. "github:owner/repo#14") so already-tracked PR issues stay up to date after merge or close.
func (g *GitHubConnector) FetchPRByRef(ctx context.Context, externalRef string) (port.ExternalPREnvelope, bool, error) {
	num, err := g.parseRepoIssueNumber(externalRef)
	if err != nil {
		return port.ExternalPREnvelope{}, false, nil
	}
	u := fmt.Sprintf("%s/repos/%s/pulls/%d", g.prof.APIBaseURL, g.prof.Repo, num)
	var pr ghPull
	if _, err := g.doGETPage(ctx, u, &pr); err != nil {
		return port.ExternalPREnvelope{}, false, err
	}
	if pr.Number <= 0 {
		return port.ExternalPREnvelope{}, false, nil
	}
	return g.mapPull(pr), true, nil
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

func (g *GitHubConnector) fetchAllIssuesConditional(ctx context.Context, baseURL string, perPage int) ([]ghIssue, bool, error) {
	var all []ghIssue
	seen := make(map[int]bool)
	nextURL := baseURL + "&page=1"
	for page := 1; page <= maxConnectorSyncPages && nextURL != ""; page++ {
		var batch []ghIssue
		linkNext, notModified, err := g.doGETPageConditional(ctx, nextURL, &batch)
		if err != nil {
			return nil, false, err
		}
		if page == 1 && notModified {
			return nil, true, nil
		}
		added := 0
		for _, it := range batch {
			if it.Number > 0 && !seen[it.Number] {
				seen[it.Number] = true
				all = append(all, it)
				added++
			}
		}
		if linkNext != "" && added > 0 {
			nextURL = linkNext
			continue
		}
		if len(batch) < perPage || added == 0 {
			break
		}
		nextURL = fmt.Sprintf("%s&page=%d", baseURL, page+1)
	}
	return all, false, nil
}

func (g *GitHubConnector) fetchAllPullsConditional(ctx context.Context, baseURL string, perPage int) ([]ghPull, bool, error) {
	var all []ghPull
	seen := make(map[int]bool)
	nextURL := baseURL + "&page=1"
	for page := 1; page <= maxConnectorSyncPages && nextURL != ""; page++ {
		var batch []ghPull
		linkNext, notModified, err := g.doGETPageConditional(ctx, nextURL, &batch)
		if err != nil {
			return nil, false, err
		}
		if page == 1 && notModified {
			return nil, true, nil
		}
		added := 0
		for _, it := range batch {
			if it.Number > 0 && !seen[it.Number] {
				seen[it.Number] = true
				all = append(all, it)
				added++
			}
		}
		if linkNext != "" && added > 0 {
			nextURL = linkNext
			continue
		}
		if len(batch) < perPage || added == 0 {
			break
		}
		nextURL = fmt.Sprintf("%s&page=%d", baseURL, page+1)
	}
	return all, false, nil
}

func safeSyncCursorFileName(name string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(name) {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "github"
	}
	return b.String()
}

func (g *GitHubConnector) getIssuesSince() string {
	g.cacheMu.Lock()
	defer g.cacheMu.Unlock()
	if g.issuesSince == "" && !g.sinceLoaded && g.syncStateDir != "" {
		g.sinceLoaded = true
		p := filepath.Join(g.syncStateDir, "github-since-"+safeSyncCursorFileName(g.prof.Name)+".cursor")
		if raw, err := os.ReadFile(p); err == nil {
			if ts := strings.TrimSpace(string(raw)); ts != "" {
				if _, pErr := time.Parse(time.RFC3339, ts); pErr == nil {
					g.issuesSince = ts
				}
			}
		}
	}
	return g.issuesSince
}

func (g *GitHubConnector) setIssuesSince(ts string) {
	ts = strings.TrimSpace(ts)
	if ts == "" {
		return
	}
	g.cacheMu.Lock()
	g.issuesSince = ts
	g.sinceLoaded = true
	dir := g.syncStateDir
	g.cacheMu.Unlock()

	if dir != "" && os.MkdirAll(dir, 0700) == nil {
		p := filepath.Join(dir, "github-since-"+safeSyncCursorFileName(g.prof.Name)+".cursor")
		if f, err := os.CreateTemp(dir, ".gh-since-*"); err == nil {
			tmp := f.Name()
			_, wErr := f.WriteString(ts)
			cErr := f.Close()
			if wErr == nil && cErr == nil {
				_ = os.Rename(tmp, p)
			} else {
				_ = os.Remove(tmp)
			}
		}
	}
}

func nextGitHubIssuesSince(issues []ghIssue, fallback time.Time, prev string) string {
	var maxTime time.Time
	if prev != "" {
		if t, err := time.Parse(time.RFC3339, prev); err == nil {
			maxTime = t.UTC()
		}
	}
	for _, gi := range issues {
		if ts := strings.TrimSpace(gi.UpdatedAt); ts != "" {
			if t, err := time.Parse(time.RFC3339, ts); err == nil {
				t = t.UTC()
				if t.After(maxTime) {
					maxTime = t
				}
			}
		}
	}
	if maxTime.IsZero() {
		return fallback.UTC().Format(time.RFC3339)
	}
	return maxTime.UTC().Format(time.RFC3339)
}

func (g *GitHubConnector) now() time.Time {
	if g.nowFn != nil {
		return g.nowFn()
	}
	return time.Now()
}

func (g *GitHubConnector) rateLimitResetUntil() time.Time {
	g.cacheMu.Lock()
	defer g.cacheMu.Unlock()
	return g.rateLimitUntil
}

func (g *GitHubConnector) getCachedETag(fullURL string) (ghETagEntry, bool) {
	g.cacheMu.Lock()
	defer g.cacheMu.Unlock()
	if g.etagCache == nil {
		return ghETagEntry{}, false
	}
	ent, ok := g.etagCache[fullURL]
	return ent, ok
}

func (g *GitHubConnector) storeCachedETag(fullURL string, ent ghETagEntry) {
	g.cacheMu.Lock()
	defer g.cacheMu.Unlock()
	if g.etagCache == nil {
		g.etagCache = make(map[string]ghETagEntry, 32)
	}
	if _, exists := g.etagCache[fullURL]; !exists && len(g.etagCache) >= maxGitHubETagCacheEntries {
		var oldestKey string
		var oldestTime time.Time
		for k, v := range g.etagCache {
			if oldestKey == "" || v.storedAt.Before(oldestTime) {
				oldestKey = k
				oldestTime = v.storedAt
			}
		}
		if oldestKey != "" {
			delete(g.etagCache, oldestKey)
		}
	}
	g.etagCache[fullURL] = ent
}

func (g *GitHubConnector) recordRateLimit(resp *http.Response, now time.Time) {
	if resp == nil {
		return
	}
	remStr := strings.TrimSpace(resp.Header.Get("X-RateLimit-Remaining"))
	resetStr := strings.TrimSpace(resp.Header.Get("X-RateLimit-Reset"))
	retryAfterStr := strings.TrimSpace(resp.Header.Get("Retry-After"))

	isRateLimitedStatus := resp.StatusCode == http.StatusTooManyRequests ||
		(resp.StatusCode == http.StatusForbidden && (remStr == "0" || retryAfterStr != ""))
	isProactiveExhausted := resp.StatusCode >= 200 && resp.StatusCode < 400 && remStr == "0" && resetStr != ""

	if !isRateLimitedStatus && !isProactiveExhausted {
		return
	}

	var until time.Time
	if retryAfterStr != "" {
		if secs, err := strconv.Atoi(retryAfterStr); err == nil && secs > 0 {
			until = now.Add(time.Duration(secs) * time.Second)
		} else if t, err := http.ParseTime(retryAfterStr); err == nil && t.After(now) {
			until = t
		}
	}
	if until.IsZero() && resetStr != "" {
		if unixSec, err := strconv.ParseInt(resetStr, 10, 64); err == nil && unixSec > 0 {
			t := time.Unix(unixSec, 0)
			if t.After(now) {
				until = t
			}
		}
	}
	if until.IsZero() {
		until = now.Add(defaultGitHubRateBackoff)
	}
	if maxUntil := now.Add(maxGitHubRateBackoff); until.After(maxUntil) {
		until = maxUntil
	}
	if minUntil := now.Add(5 * time.Second); until.Before(minUntil) {
		until = minUntil
	}

	g.cacheMu.Lock()
	if until.After(g.rateLimitUntil) {
		g.rateLimitUntil = until
	}
	g.cacheMu.Unlock()
}

func (g *GitHubConnector) doGETPage(ctx context.Context, fullURL string, dst any) (string, error) {
	nextLink, _, err := g.doGETPageConditional(ctx, fullURL, dst)
	return nextLink, err
}

func (g *GitHubConnector) doGETPageConditional(ctx context.Context, fullURL string, dst any) (string, bool, error) {
	now := g.now()
	if until := g.rateLimitResetUntil(); now.Before(until) {
		return "", false, fmt.Errorf("github API GET %s skipped: rate limit exceeded until %s", RedactedOrigin(fullURL), until.UTC().Format(time.RFC3339))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fullURL, nil)
	if err != nil {
		return "", false, err
	}
	g.applyHeaders(req)
	cached, hasCached := g.getCachedETag(fullURL)
	if hasCached && cached.etag != "" {
		req.Header.Set("If-None-Match", cached.etag)
	}
	resp, err := g.client.Do(req)
	if err != nil {
		return "", false, sanitizeHTTPError("github", http.MethodGet, fullURL, err)
	}
	defer resp.Body.Close()
	g.recordRateLimit(resp, now)
	if resp.StatusCode == http.StatusNotModified && hasCached {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxConnectorResponseBytes))
		if err := json.Unmarshal(cached.body, dst); err != nil {
			return "", false, err
		}
		return cached.nextLink, true, nil
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxConnectorResponseBytes))
	if err != nil {
		return "", false, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if until := g.rateLimitResetUntil(); now.Before(until) {
			return "", false, fmt.Errorf("github API GET %s failed: HTTP %d (rate limit resets at %s)", RedactedOrigin(fullURL), resp.StatusCode, until.UTC().Format(time.RFC3339))
		}
		return "", false, fmt.Errorf("github API GET %s failed: HTTP %d", RedactedOrigin(fullURL), resp.StatusCode)
	}
	nextLink := parseSameOriginLinkNext(resp.Header.Get("Link"), g.prof.APIBaseURL)
	if etag := strings.TrimSpace(resp.Header.Get("ETag")); etag != "" {
		g.storeCachedETag(fullURL, ghETagEntry{
			etag:     etag,
			body:     slices.Clone(raw),
			nextLink: nextLink,
			storedAt: now,
		})
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return "", false, err
	}
	return nextLink, false, nil
}

func (g *GitHubConnector) doPOST(ctx context.Context, fullURL string, payload any) error {
	return g.doMethod(ctx, http.MethodPost, fullURL, payload)
}

func (g *GitHubConnector) doMethod(ctx context.Context, method, fullURL string, payload any) error {
	return g.doMethodResult(ctx, method, fullURL, payload, nil)
}

func (g *GitHubConnector) doMethodResult(ctx context.Context, method, fullURL string, payload, result any) error {
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, method, fullURL, bytes.NewReader(b))
	if err != nil {
		return err
	}
	g.applyHeaders(req)
	req.Header.Set("Content-Type", "application/json")
	resp, err := g.client.Do(req)
	if err != nil {
		return sanitizeHTTPError("github", method, fullURL, err)
	}
	defer resp.Body.Close()
	g.recordRateLimit(resp, g.now())

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("github API %s %s failed: HTTP %d", method, RedactedOrigin(fullURL), resp.StatusCode)
	}
	if result != nil {
		return json.NewDecoder(io.LimitReader(resp.Body, maxConnectorResponseBytes)).Decode(result)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxConnectorResponseBytes))
	return nil
}

type ghWorkflowRun struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Path       string `json:"path"` // e.g. ".github/workflows/ci.yml"
	HeadSHA    string `json:"head_sha"`
	Status     string `json:"status"`     // "queued" | "in_progress" | "completed" | "waiting" | "pending" | "requested"
	Conclusion string `json:"conclusion"` // "success" | "failure" | "cancelled" | "timed_out" | ...
	RunAttempt int    `json:"run_attempt"`
	HTMLURL    string `json:"html_url"`
	CreatedAt  string `json:"created_at"`
	UpdatedAt  string `json:"updated_at"`
	Repository struct {
		FullName string `json:"full_name"`
	} `json:"repository"`
}

// FetchLatestWorkflowStatus inspects the most recent GitHub Actions workflow runs on `g.prof.Repo`
// for standalone repository workflow monitoring (`nerv sync ci` and `/releases` repository workflow cards).
// Release readiness gates continue to use `FetchCommitCIStatus` bound strictly to an explicit `candidate_sha`.
func (g *GitHubConnector) FetchLatestWorkflowStatus(ctx context.Context) (string, []delivery.CIWorkflowCheck, error) {
	if authEnv := strings.TrimSpace(g.prof.AuthEnv); authEnv != "" && strings.TrimSpace(os.Getenv(authEnv)) == "" {
		return "", nil, fmt.Errorf("missing credential env %s for connector %q", authEnv, g.prof.Name)
	}
	runsURL := fmt.Sprintf("%s/repos/%s/actions/runs?per_page=25", g.prof.APIBaseURL, g.prof.Repo)
	var resp struct {
		WorkflowRuns []ghWorkflowRun `json:"workflow_runs"`
	}
	if _, err := g.doGETPage(ctx, runsURL, &resp); err != nil {
		return "", nil, err
	}
	var latestSHA string
	for _, r := range resp.WorkflowRuns {
		if r.Repository.FullName != "" && !strings.EqualFold(strings.TrimSpace(r.Repository.FullName), g.prof.Repo) {
			continue
		}
		if sha := strings.TrimSpace(r.HeadSHA); commitSHARe.MatchString(sha) {
			latestSHA = sha
			break
		}
	}
	if latestSHA == "" {
		wfs := slices.Clone(g.prof.RequiredWorkflows)
		checks := make([]delivery.CIWorkflowCheck, 0, len(wfs))
		for _, wf := range wfs {
			checks = append(checks, delivery.CIWorkflowCheck{
				Provider: "github",
				Repo:     g.prof.Repo,
				Workflow: wf,
				Status:   delivery.CIStatusMissing,
			})
		}
		return "", checks, nil
	}
	checks, err := g.FetchCommitCIStatus(ctx, latestSHA, g.prof.RequiredWorkflows)
	return latestSHA, checks, err
}

// FetchCommitCIStatus queries GitHub Actions workflow runs strictly bound to `(g.prof.Repo, workflow, commitSHA)`.
// INVARIANTS:
//  1. Never accepts branch-latest runs: every returned run must match `g.prof.Repo` AND exact `head_sha == commitSHA`.
//  2. Re-runs / active runs are never masked by an older `success`: if ANY matching run for `(repo, workflow, sha)` is
//     still queued/in_progress/waiting/pending, its status is reported as `running`.
func (g *GitHubConnector) FetchCommitCIStatus(ctx context.Context, commitSHA string, requiredWorkflows []string) ([]delivery.CIWorkflowCheck, error) {
	cleanSHA := strings.TrimSpace(commitSHA)
	if !commitSHARe.MatchString(cleanSHA) {
		return nil, fmt.Errorf("%w: invalid commit_sha %q", ErrInvalidExternalTarget, commitSHA)
	}
	workflows := slices.Clone(requiredWorkflows)
	if len(workflows) == 0 {
		workflows = slices.Clone(g.prof.RequiredWorkflows)
	}
	const perPage = 100
	baseURL := fmt.Sprintf("%s/repos/%s/actions/runs?head_sha=%s&per_page=%d",
		g.prof.APIBaseURL, g.prof.Repo, url.QueryEscape(cleanSHA), perPage)

	var allRuns []ghWorkflowRun
	seenID := make(map[int64]bool)
	nextURL := baseURL + "&page=1"
	for page := 1; page <= maxConnectorSyncPages && nextURL != ""; page++ {
		var resp struct {
			WorkflowRuns []ghWorkflowRun `json:"workflow_runs"`
		}
		linkNext, err := g.doGETPage(ctx, nextURL, &resp)
		if err != nil {
			return nil, err
		}
		added := 0
		for _, r := range resp.WorkflowRuns {
			if r.ID <= 0 || seenID[r.ID] {
				continue
			}
			seenID[r.ID] = true
			// Hard SHA & repository guard: discard any run whose head_sha or repository does not match!
			if !strings.EqualFold(strings.TrimSpace(r.HeadSHA), cleanSHA) {
				continue
			}
			if r.Repository.FullName != "" && !strings.EqualFold(strings.TrimSpace(r.Repository.FullName), g.prof.Repo) {
				continue
			}
			allRuns = append(allRuns, r)
			added++
		}
		if linkNext != "" && added > 0 {
			nextURL = linkNext
			continue
		}
		if len(resp.WorkflowRuns) < perPage || added == 0 {
			break
		}
		nextURL = fmt.Sprintf("%s&page=%d", baseURL, page+1)
	}

	if len(workflows) == 0 {
		// Discover distinct workflows executed on this exact SHA if none were explicitly listed.
		for _, r := range allRuns {
			wf := ghCanonicalWorkflowName(r)
			if wf != "" && !slices.Contains(workflows, wf) {
				workflows = append(workflows, wf)
			}
		}
	}

	return g.workflowChecks(cleanSHA, workflows, allRuns), nil
}

func (g *GitHubConnector) workflowChecks(cleanSHA string, workflows []string, allRuns []ghWorkflowRun) []delivery.CIWorkflowCheck {
	checks := make([]delivery.CIWorkflowCheck, 0, len(workflows))
	for _, wf := range workflows {
		var activeRun *ghWorkflowRun
		var latestCompleted *ghWorkflowRun
		for i := range allRuns {
			r := allRuns[i]
			if !ghRunMatchesWorkflow(r, wf) {
				continue
			}
			if ghRunIsInProgress(r.Status) {
				if activeRun == nil || ghRunNewer(r, *activeRun) {
					rCopy := r
					activeRun = &rCopy
				}
				continue
			}
			if latestCompleted == nil || ghRunNewer(r, *latestCompleted) {
				rCopy := r
				latestCompleted = &rCopy
			}
		}
		chk := delivery.CIWorkflowCheck{
			Provider:  "github",
			Repo:      g.prof.Repo,
			Workflow:  wf,
			CommitSHA: cleanSHA,
			Status:    delivery.CIStatusMissing,
		}
		switch {
		case activeRun != nil:
			chk.Status = delivery.CIStatusRunning
			chk.Conclusion = strings.ToLower(strings.TrimSpace(activeRun.Status))
			chk.RunID = strconv.FormatInt(activeRun.ID, 10)
			chk.Attempt = activeRun.RunAttempt
			chk.CompletedAt = firstNonEmpty(activeRun.UpdatedAt, activeRun.CreatedAt)
			chk.RunURL = delivery.SanitizeExternalHTTPURL(activeRun.HTMLURL)
		case latestCompleted != nil:
			concl := strings.ToLower(strings.TrimSpace(latestCompleted.Conclusion))
			chk.Conclusion = concl
			chk.RunID = strconv.FormatInt(latestCompleted.ID, 10)
			chk.Attempt = latestCompleted.RunAttempt
			chk.CompletedAt = firstNonEmpty(latestCompleted.UpdatedAt, latestCompleted.CreatedAt)
			chk.RunURL = delivery.SanitizeExternalHTTPURL(latestCompleted.HTMLURL)
			switch concl {
			case "success":
				chk.Status = delivery.CIStatusPassed
			case "cancelled", "skipped":
				chk.Status = delivery.CIStatusCancelled
			default:
				chk.Status = delivery.CIStatusFailed
			}
		}
		checks = append(checks, chk)
	}
	return checks
}

func ghCanonicalWorkflowName(r ghWorkflowRun) string {
	if clean := strings.TrimSpace(r.Name); clean != "" {
		return clean
	}
	if p := strings.TrimSpace(r.Path); p != "" {
		return path.Base(p)
	}
	return ""
}

func ghRunMatchesWorkflow(r ghWorkflowRun, target string) bool {
	want := strings.TrimSpace(target)
	if want == "" {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(r.Name), want) {
		return true
	}
	p := strings.TrimSpace(r.Path)
	if p != "" && (strings.EqualFold(p, want) || strings.EqualFold(path.Base(p), want)) {
		return true
	}
	return false
}

func ghRunIsInProgress(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "completed":
		return false
	case "in_progress", "queued", "waiting", "pending", "requested":
		return true
	default:
		return strings.TrimSpace(status) != ""
	}
}

func ghRunNewer(a, b ghWorkflowRun) bool {
	if a.ID != b.ID {
		return a.ID > b.ID
	}
	if a.RunAttempt != b.RunAttempt {
		return a.RunAttempt > b.RunAttempt
	}
	return a.UpdatedAt > b.UpdatedAt
}

func mergeWorkflowNames(a, b []string) []string {
	var out []string
	seenLower := make(map[string]bool)
	for _, list := range [][]string{b, a} {
		for _, item := range list {
			clean := strings.TrimSpace(item)
			low := strings.ToLower(clean)
			if clean != "" && !seenLower[low] {
				seenLower[low] = true
				out = append(out, clean)
			}
		}
	}
	return out
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

// FetchReleaseJobs reads the latest attempt for an exact workflow run. A skipped
// matrix job is not evidence that its platform was tested.
func (g *GitHubConnector) FetchReleaseJobs(ctx context.Context, check delivery.CIWorkflowCheck) (map[string]bool, error) {
	id, err := strconv.ParseInt(check.RunID, 10, 64)
	if err != nil || id <= 0 {
		return nil, errors.New("invalid workflow run ID")
	}
	runPath := fmt.Sprintf("%s/repos/%s/actions/runs/%d", g.prof.APIBaseURL, g.prof.Repo, id)
	if check.Attempt > 0 {
		runPath += fmt.Sprintf("/attempts/%d", check.Attempt)
	}
	jobs := map[string]bool{}
	for page := 1; page <= maxConnectorSyncPages; page++ {
		var data struct {
			Jobs []struct{ Name, Conclusion string } `json:"jobs"`
		}
		endpoint := fmt.Sprintf("%s/jobs?per_page=100&page=%d", runPath, page)
		if _, err := g.doGETPage(ctx, endpoint, &data); err != nil {
			return nil, err
		}
		for _, job := range data.Jobs {
			passed := job.Conclusion == "success"
			if prev, found := jobs[job.Name]; found {
				passed = prev && passed
			}
			jobs[job.Name] = passed
		}
		if len(data.Jobs) < 100 {
			return jobs, nil
		}
	}
	return nil, errors.New("workflow job list is incomplete")
}

// DispatchReleaseWorkflow uses the configured branch only when it still points
// to the candidate. A branch moving after dispatch cannot satisfy the SHA gate.
func (g *GitHubConnector) DispatchReleaseWorkflow(ctx context.Context, workflow, branch, sha string, inputs map[string]string) error {
	_, err := g.dispatchRelease(ctx, workflow, branch, sha, inputs, false)
	return err
}
func (g *GitHubConnector) FetchReleaseRun(ctx context.Context, workflow, sha, runID string) (delivery.CIWorkflowCheck, error) {
	id, err := strconv.ParseInt(runID, 10, 64)
	if err != nil || id <= 0 {
		return delivery.CIWorkflowCheck{}, fmt.Errorf("invalid run ID")
	}
	var run ghWorkflowRun
	_, err = g.doGETPage(ctx, fmt.Sprintf("%s/repos/%s/actions/runs/%d", g.prof.APIBaseURL, g.prof.Repo, id), &run)
	if err != nil {
		return delivery.CIWorkflowCheck{}, err
	}
	if run.ID != id || !strings.EqualFold(run.HeadSHA, sha) || !strings.EqualFold(run.Repository.FullName, g.prof.Repo) || !ghRunMatchesWorkflow(run, workflow) {
		return delivery.CIWorkflowCheck{}, fmt.Errorf("unexpected workflow run identity")
	}
	return g.workflowChecks(sha, []string{workflow}, []ghWorkflowRun{run})[0], nil
}

func (g *GitHubConnector) DispatchReleaseRun(ctx context.Context, workflow, branch, sha string, inputs map[string]string) (string, error) {
	return g.dispatchRelease(ctx, workflow, branch, sha, inputs, true)
}

func (g *GitHubConnector) ensureCandidateTag(ctx context.Context, sha string) (string, error) {
	cleanSHA := strings.TrimSpace(sha)
	if !delivery.ValidCommitRevision(cleanSHA) {
		return "", errors.New("workflow ref no longer matches candidate SHA")
	}
	tag := "nerv-candidate-" + strings.ToLower(cleanSHA[:12])
	var existing struct {
		Object struct {
			SHA string `json:"sha"`
		} `json:"object"`
	}
	if _, err := g.doGETPage(ctx, fmt.Sprintf("%s/repos/%s/git/ref/tags/%s", g.prof.APIBaseURL, g.prof.Repo, url.PathEscape(tag)), &existing); err == nil && existing.Object.SHA != "" {
		if !strings.EqualFold(existing.Object.SHA, cleanSHA) {
			return "", fmt.Errorf("candidate tag %s points to unexpected SHA", tag)
		}
		return tag, nil
	}
	if err := g.doPOST(ctx, fmt.Sprintf("%s/repos/%s/git/refs", g.prof.APIBaseURL, g.prof.Repo), map[string]string{
		"ref": "refs/tags/" + tag,
		"sha": cleanSHA,
	}); err != nil {
		return "", fmt.Errorf("pin candidate tag %s: %w", tag, err)
	}
	return tag, nil
}

func (g *GitHubConnector) dispatchRelease(ctx context.Context, workflow, branch, sha string, inputs map[string]string, details bool) (string, error) {
	if !g.prof.AllowOutboundPush {
		return "", errors.New("release workflow dispatch requires allow_outbound_push")
	}
	file := strings.TrimPrefix(workflow, ".github/workflows/")
	if file == "" || path.Base(file) != file || !(strings.HasSuffix(file, ".yml") || strings.HasSuffix(file, ".yaml")) {
		return "", errors.New("dispatch requires a workflow file name")
	}
	if strings.TrimSpace(sha) == "" {
		return "", errors.New("workflow ref no longer matches candidate SHA")
	}
	ref := branch
	var commit struct{ SHA string }
	if _, err := g.doGETPage(ctx, fmt.Sprintf("%s/repos/%s/commits/%s", g.prof.APIBaseURL, g.prof.Repo, url.PathEscape(branch)), &commit); err != nil || !strings.EqualFold(commit.SHA, sha) {
		// When the moving branch head has advanced past the release candidate SHA
		// (e.g. while promoting from staging to production), pin and dispatch an
		// immutable candidate tag pointing strictly to the inherited candidate SHA.
		tag, tagErr := g.ensureCandidateTag(ctx, sha)
		if tagErr != nil {
			if err != nil {
				return "", err
			}
			return "", tagErr
		}
		ref = tag
	}
	body := map[string]any{"ref": ref}
	if len(inputs) > 0 {
		body["inputs"] = inputs
	}
	endpoint := fmt.Sprintf("%s/repos/%s/actions/workflows/%s/dispatches", g.prof.APIBaseURL, g.prof.Repo, url.PathEscape(file))
	if !details {
		return "", g.doPOST(ctx, endpoint, body)
	}
	body["return_run_details"] = true
	var result struct {
		ID int64 `json:"workflow_run_id"`
	}
	if err := g.doMethodResult(ctx, http.MethodPost, endpoint, body, &result); err != nil {
		return "", err
	}
	if result.ID <= 0 {
		return "", errors.New("dispatch response missing run ID")
	}
	return strconv.FormatInt(result.ID, 10), nil
}

// CreatePullRequest opens a GitHub Pull Request for a NERV-managed work branch, or reuses an
// existing open PR for the same (head, base) pair idempotently.
func (g *GitHubConnector) CreatePullRequest(ctx context.Context, req port.CreatePRRequest) (port.CreatedPR, error) {
	if !g.prof.AllowOutboundPush {
		return port.CreatedPR{}, errors.New("pull request creation requires allow_outbound_push")
	}
	head := strings.TrimSpace(req.HeadBranch)
	base := strings.TrimSpace(req.BaseBranch)
	title := strings.TrimSpace(req.Title)
	if head == "" || base == "" || title == "" {
		return port.CreatedPR{}, errors.New("head_branch, base_branch, and title are required")
	}
	payload := map[string]any{
		"title": title,
		"head":  head,
		"base":  base,
		"body":  req.Body,
		"draft": req.Draft,
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return port.CreatedPR{}, err
	}
	fullURL := fmt.Sprintf("%s/repos/%s/pulls", g.prof.APIBaseURL, g.prof.Repo)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, fullURL, bytes.NewReader(b))
	if err != nil {
		return port.CreatedPR{}, err
	}
	g.applyHeaders(httpReq)
	httpReq.Header.Set("Content-Type", "application/json")
	resp, err := g.client.Do(httpReq)
	if err != nil {
		return port.CreatedPR{}, sanitizeHTTPError("github", http.MethodPost, fullURL, err)
	}
	defer resp.Body.Close()
	bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, maxConnectorResponseBytes))
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		var created ghPull
		if err := json.Unmarshal(bodyBytes, &created); err != nil {
			return port.CreatedPR{}, fmt.Errorf("decode github create PR response: %w", err)
		}
		return port.CreatedPR{
			Number:  created.Number,
			URL:     created.HTMLURL,
			HeadRef: created.Head.Ref,
			BaseRef: created.Base.Ref,
		}, nil
	}
	// HTTP 422 often means an open PR already exists for this head branch; check idempotently.
	if resp.StatusCode == http.StatusUnprocessableEntity {
		owner := g.prof.Repo
		if idx := strings.Index(owner, "/"); idx > 0 {
			owner = owner[:idx]
		}
		lookupURL := fmt.Sprintf("%s/repos/%s/pulls?state=open&head=%s&base=%s&per_page=5",
			g.prof.APIBaseURL, g.prof.Repo, url.QueryEscape(owner+":"+head), url.QueryEscape(base))
		var existing []ghPull
		if _, err := g.doGETPage(ctx, lookupURL, &existing); err == nil && len(existing) > 0 {
			return port.CreatedPR{
				Number:  existing[0].Number,
				URL:     existing[0].HTMLURL,
				HeadRef: existing[0].Head.Ref,
				BaseRef: existing[0].Base.Ref,
				Reused:  true,
			}, nil
		}
	}
	return port.CreatedPR{}, fmt.Errorf("github API POST %s failed: HTTP %d", RedactedOrigin(fullURL), resp.StatusCode)
}
