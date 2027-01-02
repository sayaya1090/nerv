package connector

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func init() {
	optionalProviders["github"] = func(profile config.IntegrationProfile, loopback bool) (port.ExternalConnector, error) {
		return NewGitHubConnector(profile, loopback)
	}
}

const (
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
	failureLogCache map[string]ciFailureLogEntry
	throttle        githubRequestBlock
	strikes         uint
	reads           map[string]*githubRead
	prCreates       map[[2]string]chan struct{}
	prRecheckUntil  map[[2]string]time.Time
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
		Repo struct {
			FullName string `json:"full_name"`
		} `json:"repo"`
		Ref string `json:"ref"`
		SHA string `json:"sha"`
	} `json:"head"`
	Base struct {
		Repo struct {
			FullName string `json:"full_name"`
		} `json:"repo"`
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

// GitHub authenticates the payload, not the delivery headers.
func (*GitHubConnector) WebhookBodyIdentifiesEvent() bool { return true }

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
	// A shared webhook secret does not authorize a different repository.
	// Legacy issue and pull payloads can omit the repository entirely.
	var scope struct {
		Repository json.RawMessage `json:"repository"`
	}
	if err := json.Unmarshal(body, &scope); err != nil {
		return nil, nil, err
	}
	if scope.Repository != nil {
		var repo struct {
			Name string `json:"full_name"`
		}
		if json.Unmarshal(scope.Repository, &repo) != nil || !strings.EqualFold(repo.Name, g.prof.Repo) {
			return nil, nil, fmt.Errorf("%w: %w", port.ErrInvalidWebhookSignature, ErrWebhookRepository)
		}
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
	if status.CloseIssue && status.State == "released" && status.EntityKind == "issue" {
		// A retry after a lost response must not post another comment or
		// mutate a PR (GitHub also exposes pull requests under /issues).
		url := fmt.Sprintf("%s/repos/%s/issues/%d", g.prof.APIBaseURL, g.prof.Repo, num)
		completed := func() (bool, error) {
			var issue struct {
				Number int
				State  string
				Reason string    `json:"state_reason"`
				Pull   *struct{} `json:"pull_request"`
			}
			if _, err := g.doGETPage(ctx, url, &issue); err != nil {
				return false, err
			}
			if issue.Number != num || issue.Pull != nil {
				return false, fmt.Errorf("%w: expected GitHub issue #%d", ErrInvalidExternalTarget, num)
			}
			if issue.State == "open" {
				return false, nil
			}
			if issue.State != "closed" || issue.Reason != "completed" {
				return false, fmt.Errorf("github #%d: expected closed/completed", num)
			}
			return true, nil
		}
		if done, err := completed(); err != nil || done {
			return err
		}
		if err := g.doMethod(ctx, http.MethodPatch, url, map[string]string{"state": "closed", "state_reason": "completed"}); err != nil {
			return err
		}
		if done, err := completed(); err != nil {
			return err
		} else if !done {
			return fmt.Errorf("github #%d: still open after PATCH", num)
		}
		_ = g.doPOST(ctx, commentURL, map[string]string{"body": commentBody})
	} else if !status.CloseIssue {
		commentErr := g.doPOST(ctx, commentURL, map[string]string{"body": commentBody})
		if commentErr != nil {
			return commentErr
		}
	} else {
		_ = g.doPOST(ctx, commentURL, map[string]string{"body": commentBody})
		// PATCH shares the same cooldown even if posting the comment failed.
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
