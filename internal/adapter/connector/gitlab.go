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
	"sync"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/core/delivery"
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
	prof            config.IntegrationProfile
	client          *http.Client
	nowFn           func() time.Time
	cacheMu         sync.Mutex
	failureLogCache map[string]ghFailureLogEntry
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

func (g *GitLabConnector) IssueFeatures() []string     { return slices.Clone(g.prof.IssueFeatures) }
func (g *GitLabConnector) Name() string                { return g.prof.Name }
func (g *GitLabConnector) Provider() string            { return "gitlab" }
func (g *GitLabConnector) Target() string              { return g.prof.Repo }
func (g *GitLabConnector) Zone() zone.Zone             { return g.prof.Zone }
func (g *GitLabConnector) EndpointOrigin() string      { return RedactedOrigin(g.prof.APIBaseURL) }
func (g *GitLabConnector) AllowsPublicPush() bool      { return g.prof.AllowOutboundPush }
func (g *GitLabConnector) AutoPR() bool                { return g.prof.AutoPR }
func (g *GitLabConnector) PushAuthToken() string       { return g.authToken() }
func (g *GitLabConnector) RequiredWorkflows() []string { return slices.Clone(g.prof.RequiredWorkflows) }
func (g *GitLabConnector) SupportsIssueClose(targetRef string) bool {
	_, _, err := g.parseTargetRef(targetRef)
	return err == nil
}

type glIssue struct {
	CreatedAt      string   `json:"created_at"`
	IID            int      `json:"iid"`
	Title          string   `json:"title"`
	Desc           string   `json:"description"`
	State          string   `json:"state"` // "opened" | "closed"
	WebURL         string   `json:"web_url"`
	Labels         []string `json:"labels"`
	UserNotesCount int      `json:"user_notes_count"`
	Author         struct {
		Username string `json:"username"`
	} `json:"author"`
}

type glIssueNote struct {
	ID        int64  `json:"id"`
	Body      string `json:"body"`
	CreatedAt string `json:"created_at"`
	System    bool   `json:"system"`
	Author    struct {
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

// FetchOpenItems fetches all open GitLab Issues and open Merge Requests across paginated API responses,
// cross-linking `#N` issue references.
func (g *GitLabConnector) FetchOpenItems(ctx context.Context) ([]port.ExternalIssueEnvelope, []port.ExternalPREnvelope, error) {
	const perPage = 100
	encProj := url.PathEscape(g.prof.Repo)
	issuesBase := fmt.Sprintf("%s/projects/%s/issues?state=opened&per_page=%d", g.prof.APIBaseURL, encProj, perPage)
	if len(g.prof.Labels) > 0 {
		issuesBase += "&labels=" + url.QueryEscape(strings.Join(g.prof.Labels, ","))
	}
	rawIssues, err := g.fetchAllIssues(ctx, issuesBase, perPage)
	if err != nil {
		return nil, nil, err
	}

	mrsBase := fmt.Sprintf("%s/projects/%s/merge_requests?state=opened&per_page=%d", g.prof.APIBaseURL, encProj, perPage)
	rawMRs, err := g.fetchAllMRs(ctx, mrsBase, perPage)
	if err != nil {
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
		if gi.UserNotesCount == 0 {
			env.CommentsSynced = true
		} else if gi.UserNotesCount > 0 {
			if comments, cErr := g.fetchIssueNotes(ctx, encProj, gi.IID, gi.WebURL); cErr == nil {
				env.Comments = comments
				env.CommentsSynced = true
			}
		}
		if linked := mrsByIssueRef[env.ExternalRef]; len(linked) > 0 {
			slices.Sort(linked)
			env.LinkedPRRefs = slices.Compact(linked)
		}
		issues = append(issues, env)
	}
	return issues, prs, nil
}

// VerifyWebhookSignature verifies `X-Nerv-Signature-256` or `X-Hub-Signature-256`
// against `os.Getenv(webhook_secret_env)` (fail-closed) for generic inbound triggers.
func (g *GitLabConnector) VerifyWebhookSignature(headers map[string]string, body []byte) error {
	return verifyConnectorHMAC(g.prof.WebhookSecretEnv, headers, body)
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
			CreatedAt    string `json:"created_at"`
			ID           int64  `json:"id"`
			IID          int    `json:"iid"`
			Title        string `json:"title"`
			Description  string `json:"description"`
			Note         string `json:"note"`
			NoteableType string `json:"noteable_type"`
			System       bool   `json:"system"`
			State        string `json:"state"`
			URL          string `json:"url"`
			SourceBranch string `json:"source_branch"`
			TargetBranch string `json:"target_branch"`
			LastCommit   struct {
				ID string `json:"id"`
			} `json:"last_commit"`
		} `json:"object_attributes"`
		Issue struct {
			CreatedAt   string `json:"created_at"`
			IID         int    `json:"iid"`
			Title       string `json:"title"`
			Description string `json:"description"`
			State       string `json:"state"`
			URL         string `json:"url"`
		} `json:"issue"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, nil, fmt.Errorf("invalid gitlab webhook JSON: %w", err)
	}
	oa := envelope.ObjectAttributes
	kind := strings.ToLower(strings.TrimSpace(envelope.ObjectKind))
	if kind == "note" {
		if !strings.EqualFold(strings.TrimSpace(oa.NoteableType), "Issue") || envelope.Issue.IID <= 0 || oa.System {
			return nil, nil, nil
		}
		gi := glIssue{
			CreatedAt: envelope.Issue.CreatedAt,
			IID:       envelope.Issue.IID,
			Title:     envelope.Issue.Title,
			Desc:      envelope.Issue.Description,
			State:     envelope.Issue.State,
			WebURL:    envelope.Issue.URL,
		}
		env := g.mapIssue(gi)
		if cleanBody := cleanCommentBody(oa.Note); cleanBody != "" && !strings.HasPrefix(cleanBody, "[NERV Governance]") {
			cid := ""
			if oa.ID > 0 {
				cid = strconv.FormatInt(oa.ID, 10)
			}
			env.Comments = []port.ExternalIssueComment{{
				ID:        cid,
				Author:    strings.TrimSpace(envelope.User.Username),
				Body:      cleanBody,
				CreatedAt: strings.TrimSpace(oa.CreatedAt),
				URL:       strings.TrimSpace(oa.URL),
			}}
			env.CommentsPartial = true
		}
		return []port.ExternalIssueEnvelope{env}, nil, nil
	}
	if oa.IID <= 0 {
		return nil, nil, nil
	}
	switch kind {
	case "issue":
		var lbls []string
		for _, l := range envelope.Labels {
			lbls = append(lbls, l.Title)
		}
		gi := glIssue{CreatedAt: oa.CreatedAt,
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
	noteBody := strings.TrimSpace(update.CommentBody)
	if noteBody == "" {
		noteBody = fmt.Sprintf("**[NERV 거버넌스 상태 동기화]**\n- 단계: `%s` | 관문: `%d/%d`\n- 대상: `%s` (`%s`)\n- 요약: %s",
			update.State, update.GatesPassed, update.GatesTotal,
			emptyOrDash(update.EntityKind), emptyOrDash(update.EntityID),
			sanitizeSingleLineTitle(update.Summary, 240),
		)
	}
	var noteURL string
	if kind == "mr" {
		noteURL = fmt.Sprintf("%s/projects/%s/merge_requests/%d/notes", g.prof.APIBaseURL, encProj, iid)
	} else {
		noteURL = fmt.Sprintf("%s/projects/%s/issues/%d/notes", g.prof.APIBaseURL, encProj, iid)
	}
	if err := g.doPOST(ctx, noteURL, map[string]any{"body": noteBody}); err != nil {
		return err
	}
	if update.CloseIssue {
		var closeURL string
		if kind == "mr" {
			closeURL = fmt.Sprintf("%s/projects/%s/merge_requests/%d", g.prof.APIBaseURL, encProj, iid)
		} else {
			closeURL = fmt.Sprintf("%s/projects/%s/issues/%d", g.prof.APIBaseURL, encProj, iid)
		}
		if err := g.doMethod(ctx, http.MethodPut, closeURL, map[string]any{"state_event": "close"}); err != nil {
			return err
		}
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
		CreatedAt:    gi.CreatedAt,
		Body:         strings.TrimSpace(gi.Desc),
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

func (g *GitLabConnector) fetchIssueNotes(ctx context.Context, encProj string, iid int, issueWebURL string) ([]port.ExternalIssueComment, error) {
	baseURL := fmt.Sprintf("%s/projects/%s/issues/%d/notes?sort=asc&order_by=created_at&per_page=100",
		g.prof.APIBaseURL, encProj, iid)
	var out []port.ExternalIssueComment
	page := "1"
	for i := 0; i < 10; i++ {
		u := baseURL + "&page=" + url.QueryEscape(page)
		var raw []glIssueNote
		nextPage, _, err := g.doGETPage(ctx, u, &raw)
		if err != nil {
			return nil, err
		}
		for _, n := range raw {
			if n.System {
				continue
			}
			body := cleanCommentBody(n.Body)
			if body == "" || strings.HasPrefix(body, "[NERV Governance]") {
				continue
			}
			cid := ""
			noteURL := ""
			if n.ID > 0 {
				cid = strconv.FormatInt(n.ID, 10)
				if strings.TrimSpace(issueWebURL) != "" {
					noteURL = strings.TrimRight(strings.TrimSpace(issueWebURL), "/") + "#note_" + cid
				}
			}
			out = append(out, port.ExternalIssueComment{
				ID:        cid,
				Author:    strings.TrimSpace(n.Author.Username),
				Body:      body,
				CreatedAt: strings.TrimSpace(n.CreatedAt),
				URL:       noteURL,
			})
		}
		if nextPage == "" || nextPage == page {
			break
		}
		page = nextPage
	}
	if len(out) > maxSyncedCommentsPerIssue {
		out = out[len(out)-maxSyncedCommentsPerIssue:]
	}
	return out, nil
}

// FetchIssueByRef fetches a single GitLab issue (opened or closed) and its notes by externalRef
// (e.g. "gitlab:group/project#42") so already-tracked issues stay up to date even after closing.
func (g *GitLabConnector) FetchIssueByRef(ctx context.Context, externalRef string) (port.ExternalIssueEnvelope, bool, error) {
	kind, iid, err := g.parseTargetRef(externalRef)
	if err != nil || kind != "issue" {
		return port.ExternalIssueEnvelope{}, false, nil
	}
	encProj := url.PathEscape(g.prof.Repo)
	u := fmt.Sprintf("%s/projects/%s/issues/%d", g.prof.APIBaseURL, encProj, iid)
	var gi glIssue
	if _, _, err := g.doGETPage(ctx, u, &gi); err != nil {
		return port.ExternalIssueEnvelope{}, false, err
	}
	if gi.IID <= 0 {
		return port.ExternalIssueEnvelope{}, false, nil
	}
	env := g.mapIssue(gi)
	if gi.UserNotesCount == 0 {
		env.CommentsSynced = true
	} else if gi.UserNotesCount > 0 {
		if comments, cErr := g.fetchIssueNotes(ctx, encProj, gi.IID, gi.WebURL); cErr == nil {
			env.Comments = comments
			env.CommentsSynced = true
		}
	}
	return env, true, nil
}

// FetchPRByRef fetches a single GitLab Merge Request (opened, closed, or merged) by externalRef
// (e.g. "gitlab:group/project!14") so already-tracked MR issues stay up to date after merge or close.
func (g *GitLabConnector) FetchPRByRef(ctx context.Context, externalRef string) (port.ExternalPREnvelope, bool, error) {
	kind, iid, err := g.parseTargetRef(externalRef)
	if err != nil || kind != "mr" {
		return port.ExternalPREnvelope{}, false, nil
	}
	encProj := url.PathEscape(g.prof.Repo)
	u := fmt.Sprintf("%s/projects/%s/merge_requests/%d", g.prof.APIBaseURL, encProj, iid)
	var mr glMergeRequest
	if _, _, err := g.doGETPage(ctx, u, &mr); err != nil {
		return port.ExternalPREnvelope{}, false, err
	}
	if mr.IID <= 0 {
		return port.ExternalPREnvelope{}, false, nil
	}
	return g.mapMR(mr), true, nil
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

func (g *GitLabConnector) fetchAllIssues(ctx context.Context, baseURL string, perPage int) ([]glIssue, error) {
	var all []glIssue
	seen := make(map[int]bool)
	nextURL := baseURL + "&page=1"
	for page := 1; page <= maxConnectorSyncPages && nextURL != ""; page++ {
		var batch []glIssue
		linkNext, hdrNextPage, err := g.doGETPage(ctx, nextURL, &batch)
		if err != nil {
			return nil, err
		}
		added := 0
		for _, it := range batch {
			if it.IID > 0 && !seen[it.IID] {
				seen[it.IID] = true
				all = append(all, it)
				added++
			}
		}
		if added == 0 {
			break
		}
		if linkNext != "" {
			nextURL = linkNext
			continue
		}
		if hdrNextPage > page {
			page = hdrNextPage - 1
			nextURL = fmt.Sprintf("%s&page=%d", baseURL, hdrNextPage)
			continue
		}
		if len(batch) < perPage {
			break
		}
		nextURL = fmt.Sprintf("%s&page=%d", baseURL, page+1)
	}
	return all, nil
}

func (g *GitLabConnector) fetchAllMRs(ctx context.Context, baseURL string, perPage int) ([]glMergeRequest, error) {
	var all []glMergeRequest
	seen := make(map[int]bool)
	nextURL := baseURL + "&page=1"
	for page := 1; page <= maxConnectorSyncPages && nextURL != ""; page++ {
		var batch []glMergeRequest
		linkNext, hdrNextPage, err := g.doGETPage(ctx, nextURL, &batch)
		if err != nil {
			return nil, err
		}
		added := 0
		for _, it := range batch {
			if it.IID > 0 && !seen[it.IID] {
				seen[it.IID] = true
				all = append(all, it)
				added++
			}
		}
		if added == 0 {
			break
		}
		if linkNext != "" {
			nextURL = linkNext
			continue
		}
		if hdrNextPage > page {
			page = hdrNextPage - 1
			nextURL = fmt.Sprintf("%s&page=%d", baseURL, hdrNextPage)
			continue
		}
		if len(batch) < perPage {
			break
		}
		nextURL = fmt.Sprintf("%s&page=%d", baseURL, page+1)
	}
	return all, nil
}

func (g *GitLabConnector) doGETPage(ctx context.Context, rawURL string, dst any) (string, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("Accept", "application/json")
	if tok := g.authToken(); tok != "" {
		req.Header.Set("PRIVATE-TOKEN", tok)
	}
	resp, err := g.client.Do(req)
	if err != nil {
		return "", 0, sanitizeHTTPError("gitlab", http.MethodGet, rawURL, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxConnectorResponseBytes))
	if err != nil {
		return "", 0, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", 0, fmt.Errorf("gitlab GET %s failed: HTTP %d", RedactedOrigin(rawURL), resp.StatusCode)
	}
	if err := json.Unmarshal(body, dst); err != nil {
		return "", 0, err
	}
	nextPage, _ := strconv.Atoi(strings.TrimSpace(resp.Header.Get("X-Next-Page")))
	return parseSameOriginLinkNext(resp.Header.Get("Link"), g.prof.APIBaseURL), nextPage, nil
}

func (g *GitLabConnector) doPOST(ctx context.Context, rawURL string, payload any) error {
	return g.doMethod(ctx, http.MethodPost, rawURL, payload)
}

func (g *GitLabConnector) doMethod(ctx context.Context, method, rawURL string, payload any) error {
	return g.doMethodResult(ctx, method, rawURL, payload, nil)
}

func (g *GitLabConnector) doMethodResult(ctx context.Context, method, rawURL string, payload, result any) error {
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if tok := g.authToken(); tok != "" {
		req.Header.Set("PRIVATE-TOKEN", tok)
	}
	resp, err := g.client.Do(req)
	if err != nil {
		return sanitizeHTTPError("gitlab", method, rawURL, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("gitlab %s %s failed: HTTP %d", method, RedactedOrigin(rawURL), resp.StatusCode)
	}
	if result != nil {
		return json.NewDecoder(io.LimitReader(resp.Body, maxConnectorResponseBytes)).Decode(result)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxConnectorResponseBytes))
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

type glCommitStatus struct {
	Pipeline   bool   `json:"-"`
	ID         int64  `json:"id"`
	SHA        string `json:"sha"`
	Name       string `json:"name"`
	Status     string `json:"status"` // "running" | "pending" | "created" | "preparing" | "success" | "failed" | "canceled" | "skipped"
	TargetURL  string `json:"target_url"`
	CreatedAt  string `json:"created_at"`
	FinishedAt string `json:"finished_at"`
}

type glPipeline struct {
	ID        int64  `json:"id"`
	SHA       string `json:"sha"`
	Status    string `json:"status"`
	WebURL    string `json:"web_url"`
	UpdatedAt string `json:"updated_at"`
}

// FetchCommitCIStatus queries GitLab CI commit statuses & pipelines strictly pinned to `(g.prof.Repo, workflow, commitSHA)`.
// Never uses branch-latest pipelines, and reports `running` whenever a re-run/job for `(repo, workflow, sha)` is active.
func (g *GitLabConnector) FetchCommitCIStatus(ctx context.Context, commitSHA string, requiredWorkflows []string) ([]delivery.CIWorkflowCheck, error) {
	cleanSHA := strings.TrimSpace(commitSHA)
	if !commitSHARe.MatchString(cleanSHA) {
		return nil, fmt.Errorf("%w: invalid commit_sha %q", ErrInvalidExternalTarget, commitSHA)
	}
	workflows := slices.Clone(requiredWorkflows)
	if len(workflows) == 0 {
		workflows = slices.Clone(g.prof.RequiredWorkflows)
	}
	encProj := url.PathEscape(g.prof.Repo)
	const perPage = 100

	statusesBase := fmt.Sprintf("%s/projects/%s/repository/commits/%s/statuses?per_page=%d",
		g.prof.APIBaseURL, encProj, url.PathEscape(cleanSHA), perPage)
	var statuses []glCommitStatus
	seenID := make(map[int64]bool)
	nextURL := statusesBase + "&page=1"
	for page := 1; page <= maxConnectorSyncPages && nextURL != ""; page++ {
		var batch []glCommitStatus
		linkNext, hdrNext, err := g.doGETPage(ctx, nextURL, &batch)
		if err != nil {
			return nil, err
		}
		added := 0
		for _, st := range batch {
			if st.ID <= 0 || seenID[st.ID] {
				continue
			}
			seenID[st.ID] = true
			if !strings.EqualFold(strings.TrimSpace(st.SHA), cleanSHA) {
				continue
			}
			statuses = append(statuses, st)
			added++
		}
		if added == 0 {
			break
		}
		if linkNext != "" {
			nextURL = linkNext
			continue
		}
		if hdrNext > page {
			page = hdrNext - 1
			nextURL = fmt.Sprintf("%s&page=%d", statusesBase, hdrNext)
			continue
		}
		if len(batch) < perPage {
			break
		}
		nextURL = fmt.Sprintf("%s&page=%d", statusesBase, page+1)
	}

	// Also inspect pipelines for exact sha when workflow "pipeline" is requested or no statuses were named.
	var pipelines []glPipeline
	pipeURL := fmt.Sprintf("%s/projects/%s/pipelines?sha=%s&per_page=20&page=1",
		g.prof.APIBaseURL, encProj, url.QueryEscape(cleanSHA))
	_, _, _ = g.doGETPage(ctx, pipeURL, &pipelines)
	for _, p := range pipelines {
		if p.ID <= 0 || !strings.EqualFold(strings.TrimSpace(p.SHA), cleanSHA) {
			continue
		}
		statuses = append(statuses, glCommitStatus{Pipeline: true,
			ID:         p.ID,
			SHA:        p.SHA,
			Name:       "gitlab-ci/pipeline",
			Status:     p.Status,
			TargetURL:  p.WebURL,
			FinishedAt: p.UpdatedAt,
		})
	}

	if len(workflows) == 0 {
		for _, st := range statuses {
			if n := strings.TrimSpace(st.Name); n != "" && !slices.Contains(workflows, n) {
				workflows = append(workflows, n)
			}
		}
	}

	return g.workflowChecks(cleanSHA, workflows, statuses), nil
}

func (g *GitLabConnector) workflowChecks(cleanSHA string, workflows []string, statuses []glCommitStatus) []delivery.CIWorkflowCheck {
	checks := make([]delivery.CIWorkflowCheck, 0, len(workflows))
	for _, wf := range workflows {
		var active *glCommitStatus
		var latestDone *glCommitStatus
		for i := range statuses {
			st := statuses[i]
			if (wf == "pipeline" || wf == "gitlab-ci/pipeline") && !st.Pipeline {
				continue
			}
			if !strings.EqualFold(strings.TrimSpace(st.Name), wf) &&
				!(strings.EqualFold(wf, "pipeline") && strings.EqualFold(st.Name, "gitlab-ci/pipeline")) {
				continue
			}
			if glStatusIsInProgress(st.Status) {
				if active == nil || st.ID > active.ID {
					c := st
					active = &c
				}
				continue
			}
			if latestDone == nil || st.ID > latestDone.ID {
				c := st
				latestDone = &c
			}
		}
		chk := delivery.CIWorkflowCheck{
			Provider:  "gitlab",
			Repo:      g.prof.Repo,
			Workflow:  wf,
			CommitSHA: cleanSHA,
			Status:    delivery.CIStatusMissing,
		}
		switch {
		case active != nil:
			chk.Status = delivery.CIStatusRunning
			chk.Conclusion = strings.ToLower(strings.TrimSpace(active.Status))
			chk.RunID = strconv.FormatInt(active.ID, 10)
			chk.CompletedAt = firstNonEmpty(active.FinishedAt, active.CreatedAt)
			chk.RunURL = delivery.SanitizeExternalHTTPURL(active.TargetURL)
		case latestDone != nil:
			rawSt := strings.ToLower(strings.TrimSpace(latestDone.Status))
			chk.Conclusion = rawSt
			chk.RunID = strconv.FormatInt(latestDone.ID, 10)
			chk.CompletedAt = firstNonEmpty(latestDone.FinishedAt, latestDone.CreatedAt)
			chk.RunURL = delivery.SanitizeExternalHTTPURL(latestDone.TargetURL)
			switch rawSt {
			case "success":
				chk.Status = delivery.CIStatusPassed
			case "canceled", "skipped":
				chk.Status = delivery.CIStatusCancelled
			default:
				chk.Status = delivery.CIStatusFailed
			}
		}
		checks = append(checks, chk)
	}
	return checks
}

func glStatusIsInProgress(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "running", "pending", "created", "preparing", "waiting_for_resource", "scheduled", "manual":
		return true
	default:
		return false
	}
}

// GitLab dispatches pipelines, with environment-specific jobs selected by the
// repository CI definition. Individual status names remain observe-only.
func (g *GitLabConnector) DispatchReleaseWorkflow(ctx context.Context, workflow, branch, sha string, inputs map[string]string) error {
	_, err := g.DispatchReleaseRun(ctx, workflow, branch, sha, inputs)
	return err
}
func (g *GitLabConnector) FetchReleaseRun(ctx context.Context, workflow, sha, runID string) (delivery.CIWorkflowCheck, error) {
	id, err := strconv.ParseInt(runID, 10, 64)
	if err != nil || id <= 0 {
		return delivery.CIWorkflowCheck{}, fmt.Errorf("invalid run ID")
	}
	var run glPipeline
	_, _, err = g.doGETPage(ctx, fmt.Sprintf("%s/projects/%s/pipelines/%d", g.prof.APIBaseURL, url.PathEscape(g.prof.Repo), id), &run)
	if err != nil {
		return delivery.CIWorkflowCheck{}, err
	}
	if run.ID != id || !strings.EqualFold(run.SHA, sha) {
		return delivery.CIWorkflowCheck{}, fmt.Errorf("unexpected pipeline identity")
	}
	return g.workflowChecks(sha, []string{workflow}, []glCommitStatus{{Pipeline: true, ID: id, SHA: sha, Name: "gitlab-ci/pipeline", Status: run.Status, TargetURL: run.WebURL, FinishedAt: run.UpdatedAt}})[0], nil
}

func (g *GitLabConnector) ensureCandidateTag(ctx context.Context, base, sha string) (string, error) {
	cleanSHA := strings.TrimSpace(sha)
	if !delivery.ValidCommitRevision(cleanSHA) {
		return "", fmt.Errorf("pipeline ref no longer matches candidate SHA")
	}
	tag := "nerv-candidate-" + strings.ToLower(cleanSHA[:12])
	var existing struct {
		Commit struct {
			ID string `json:"id"`
		} `json:"commit"`
	}
	if _, _, err := g.doGETPage(ctx, base+"/repository/tags/"+url.PathEscape(tag), &existing); err == nil && existing.Commit.ID != "" {
		if !strings.EqualFold(existing.Commit.ID, cleanSHA) {
			return "", fmt.Errorf("candidate tag %s points to unexpected SHA", tag)
		}
		return tag, nil
	}
	if err := g.doPOST(ctx, base+"/repository/tags", map[string]string{
		"tag_name": tag,
		"ref":      cleanSHA,
	}); err != nil {
		return "", fmt.Errorf("pin candidate tag %s: %w", tag, err)
	}
	return tag, nil
}

func (g *GitLabConnector) DispatchReleaseRun(ctx context.Context, workflow, branch, sha string, inputs map[string]string) (string, error) {
	if !g.prof.AllowOutboundPush {
		return "", fmt.Errorf("pipeline dispatch requires allow_outbound_push")
	}
	if workflow != "pipeline" && workflow != "gitlab-ci/pipeline" {
		return "", fmt.Errorf("use pipeline for GitLab dispatch")
	}
	if strings.TrimSpace(sha) == "" {
		return "", fmt.Errorf("pipeline ref no longer matches candidate SHA")
	}
	base := fmt.Sprintf("%s/projects/%s", g.prof.APIBaseURL, url.PathEscape(g.prof.Repo))
	ref := branch
	var commit struct{ ID string }
	if _, _, err := g.doGETPage(ctx, base+"/repository/commits/"+url.PathEscape(branch), &commit); err != nil || !strings.EqualFold(commit.ID, sha) {
		tag, tagErr := g.ensureCandidateTag(ctx, base, sha)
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
		keys := make([]string, 0, len(inputs))
		for k := range inputs {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		vars := make([]map[string]string, 0, len(keys))
		for _, k := range keys {
			vars = append(vars, map[string]string{"key": k, "value": inputs[k]})
		}
		body["variables"] = vars
	}
	var result struct {
		ID int64 `json:"id"`
	}
	if err := g.doMethodResult(ctx, http.MethodPost, base+"/pipeline", body, &result); err != nil {
		return "", err
	}
	if result.ID <= 0 {
		return "", fmt.Errorf("dispatch response missing run ID")
	}
	return strconv.FormatInt(result.ID, 10), nil
}

// CreatePullRequest opens a GitLab Merge Request for a NERV-managed work branch, or reuses an
// existing open MR for the same (source_branch, target_branch) pair idempotently.
func (g *GitLabConnector) CreatePullRequest(ctx context.Context, req port.CreatePRRequest) (port.CreatedPR, error) {
	if !g.prof.AllowOutboundPush {
		return port.CreatedPR{}, fmt.Errorf("merge request creation requires allow_outbound_push")
	}
	head := strings.TrimSpace(req.HeadBranch)
	base := strings.TrimSpace(req.BaseBranch)
	title := strings.TrimSpace(req.Title)
	if head == "" || base == "" || title == "" {
		return port.CreatedPR{}, fmt.Errorf("head_branch, base_branch, and title are required")
	}
	if req.Draft && !strings.HasPrefix(strings.ToLower(title), "draft:") {
		title = "Draft: " + title
	}
	payload := map[string]any{
		"source_branch": head,
		"target_branch": base,
		"title":         title,
		"description":   req.Body,
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return port.CreatedPR{}, err
	}
	encProj := url.PathEscape(g.prof.Repo)
	fullURL := fmt.Sprintf("%s/projects/%s/merge_requests", g.prof.APIBaseURL, encProj)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, fullURL, bytes.NewReader(b))
	if err != nil {
		return port.CreatedPR{}, err
	}
	if tok := g.authToken(); tok != "" {
		httpReq.Header.Set("PRIVATE-TOKEN", tok)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("User-Agent", "nerv-governance-connector/1.0")
	resp, err := g.client.Do(httpReq)
	if err != nil {
		return port.CreatedPR{}, sanitizeHTTPError("gitlab", http.MethodPost, fullURL, err)
	}
	defer resp.Body.Close()
	bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, maxConnectorResponseBytes))
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		var created glMergeRequest
		if err := json.Unmarshal(bodyBytes, &created); err != nil {
			return port.CreatedPR{}, fmt.Errorf("decode gitlab create MR response: %w", err)
		}
		return port.CreatedPR{
			Number:  created.IID,
			URL:     created.WebURL,
			HeadRef: created.SourceBranch,
			BaseRef: created.TargetBranch,
		}, nil
	}
	if resp.StatusCode == http.StatusConflict {
		lookupURL := fmt.Sprintf("%s/projects/%s/merge_requests?state=opened&source_branch=%s&target_branch=%s&per_page=5",
			g.prof.APIBaseURL, encProj, url.QueryEscape(head), url.QueryEscape(base))
		var existing []glMergeRequest
		if _, _, err := g.doGETPage(ctx, lookupURL, &existing); err == nil && len(existing) > 0 {
			return port.CreatedPR{
				Number:  existing[0].IID,
				URL:     existing[0].WebURL,
				HeadRef: existing[0].SourceBranch,
				BaseRef: existing[0].TargetBranch,
				Reused:  true,
			}, nil
		}
	}
	return port.CreatedPR{}, fmt.Errorf("gitlab API POST %s failed: HTTP %d", RedactedOrigin(fullURL), resp.StatusCode)
}

func (g *GitLabConnector) FetchReleaseJobs(ctx context.Context, check delivery.CIWorkflowCheck) (map[string]bool, error) {
	if check.Workflow != "pipeline" && check.Workflow != "gitlab-ci/pipeline" {
		return nil, fmt.Errorf("job matrix requires a pipeline run")
	}
	id, err := strconv.ParseInt(check.RunID, 10, 64)
	if err != nil || id <= 0 {
		return nil, fmt.Errorf("invalid pipeline ID")
	}
	jobs := map[string]bool{}
	for page := 1; page <= maxConnectorSyncPages; page++ {
		var batch []struct{ Name, Status string }
		endpoint := fmt.Sprintf("%s/projects/%s/pipelines/%d/jobs?per_page=100&page=%d", g.prof.APIBaseURL, url.PathEscape(g.prof.Repo), id, page)
		if _, _, err := g.doGETPage(ctx, endpoint, &batch); err != nil {
			return nil, err
		}
		for _, job := range batch {
			passed := job.Status == "success"
			if prev, ok := jobs[job.Name]; ok {
				passed = prev && passed
			}
			jobs[job.Name] = passed
		}
		if len(batch) < 100 {
			return jobs, nil
		}
	}
	return nil, fmt.Errorf("pipeline job list is incomplete")
}
