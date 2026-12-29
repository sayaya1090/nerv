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
	"strings"

	"github.com/sayaya1090/nerv/internal/port"
)

var _ port.GitHubOperations = (*GitHubConnector)(nil)

type ghIssueFull struct {
	NodeID    string    `json:"node_id"`
	Number    int       `json:"number"`
	Title     string    `json:"title"`
	State     string    `json:"state"`
	HTMLURL   string    `json:"html_url"`
	Labels    []ghLabel `json:"labels"`
	Assignees []ghUser  `json:"assignees"`
}

func mapGitHubIssueResult(gi ghIssueFull) port.GitHubIssueResult {
	res := port.GitHubIssueResult{
		Number: gi.Number,
		Title:  gi.Title,
		State:  gi.State,
		URL:    gi.HTMLURL,
	}
	for _, l := range gi.Labels {
		if name := strings.TrimSpace(l.Name); name != "" {
			res.Labels = append(res.Labels, name)
		}
	}
	for _, u := range gi.Assignees {
		if login := strings.TrimSpace(u.Login); login != "" {
			res.Assignees = append(res.Assignees, login)
		}
	}
	return res
}

func (g *GitHubConnector) doJSON(ctx context.Context, method, fullURL string, payload any, dst any) error {
	var body io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, fullURL, body)
	if err != nil {
		return err
	}
	g.applyHeaders(req)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := g.doAPI(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxConnectorResponseBytes))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("github API %s %s failed: HTTP %d", method, RedactedOrigin(fullURL), resp.StatusCode)
	}
	if dst != nil && len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, dst); err != nil {
			return fmt.Errorf("decode github %s response: %w", method, err)
		}
	}
	return nil
}

func (g *GitHubConnector) CommentOnIssue(ctx context.Context, number int, body string) (port.GitHubCommentResult, error) {
	if !g.prof.AllowOutboundPush {
		return port.GitHubCommentResult{}, errors.New("github issue comment requires allow_outbound_push")
	}
	body = strings.TrimSpace(body)
	if number <= 0 || body == "" {
		return port.GitHubCommentResult{}, errors.New("positive issue/PR number and non-empty body are required")
	}
	fullURL := fmt.Sprintf("%s/repos/%s/issues/%d/comments", g.prof.APIBaseURL, g.prof.Repo, number)
	var out ghIssueComment
	if err := g.doJSON(ctx, http.MethodPost, fullURL, map[string]string{"body": body}, &out); err != nil {
		return port.GitHubCommentResult{}, err
	}
	return port.GitHubCommentResult{
		ID:      out.ID,
		URL:     out.HTMLURL,
		Author:  out.User.Login,
		Body:    out.Body,
		Created: out.CreatedAt,
	}, nil
}

func (g *GitHubConnector) CreateIssue(ctx context.Context, req port.GitHubIssueCreateRequest) (port.GitHubIssueResult, error) {
	if !g.prof.AllowOutboundPush {
		return port.GitHubIssueResult{}, errors.New("github issue creation requires allow_outbound_push")
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		return port.GitHubIssueResult{}, errors.New("issue title is required")
	}
	payload := map[string]any{"title": title}
	if strings.TrimSpace(req.Body) != "" {
		payload["body"] = req.Body
	}
	if len(req.Labels) > 0 {
		payload["labels"] = req.Labels
	}
	if len(req.Assignees) > 0 {
		payload["assignees"] = req.Assignees
	}
	if req.Milestone != nil && *req.Milestone > 0 {
		payload["milestone"] = *req.Milestone
	}
	fullURL := fmt.Sprintf("%s/repos/%s/issues", g.prof.APIBaseURL, g.prof.Repo)
	var out ghIssueFull
	if err := g.doJSON(ctx, http.MethodPost, fullURL, payload, &out); err != nil {
		return port.GitHubIssueResult{}, err
	}
	return mapGitHubIssueResult(out), nil
}

func (g *GitHubConnector) UpdateIssue(ctx context.Context, number int, req port.GitHubIssueUpdateRequest) (port.GitHubIssueResult, error) {
	if !g.prof.AllowOutboundPush {
		return port.GitHubIssueResult{}, errors.New("github issue update requires allow_outbound_push")
	}
	if number <= 0 {
		return port.GitHubIssueResult{}, errors.New("positive issue number is required")
	}
	payload := map[string]any{}
	if req.Title != nil {
		payload["title"] = strings.TrimSpace(*req.Title)
	}
	if req.Body != nil {
		payload["body"] = *req.Body
	}
	if req.State != nil {
		st := strings.ToLower(strings.TrimSpace(*req.State))
		if st != "open" && st != "closed" {
			return port.GitHubIssueResult{}, fmt.Errorf("invalid issue state %q (expected open or closed)", st)
		}
		payload["state"] = st
	}
	if req.StateReason != nil {
		payload["state_reason"] = strings.TrimSpace(*req.StateReason)
	}
	if req.HasLabels {
		if req.Labels == nil {
			payload["labels"] = []string{}
		} else {
			payload["labels"] = req.Labels
		}
	}
	if req.HasAssign {
		if req.Assignees == nil {
			payload["assignees"] = []string{}
		} else {
			payload["assignees"] = req.Assignees
		}
	}
	if req.Milestone != nil {
		if *req.Milestone <= 0 {
			payload["milestone"] = nil
		} else {
			payload["milestone"] = *req.Milestone
		}
	}
	if len(payload) == 0 {
		return port.GitHubIssueResult{}, errors.New("at least one update field is required")
	}
	fullURL := fmt.Sprintf("%s/repos/%s/issues/%d", g.prof.APIBaseURL, g.prof.Repo, number)
	var out ghIssueFull
	if err := g.doJSON(ctx, http.MethodPatch, fullURL, payload, &out); err != nil {
		return port.GitHubIssueResult{}, err
	}
	return mapGitHubIssueResult(out), nil
}

func (g *GitHubConnector) AddIssueLabels(ctx context.Context, number int, labels []string) ([]string, error) {
	if !g.prof.AllowOutboundPush {
		return nil, errors.New("github label update requires allow_outbound_push")
	}
	if number <= 0 || len(labels) == 0 {
		return nil, errors.New("positive issue number and at least one label are required")
	}
	fullURL := fmt.Sprintf("%s/repos/%s/issues/%d/labels", g.prof.APIBaseURL, g.prof.Repo, number)
	var out []ghLabel
	if err := g.doJSON(ctx, http.MethodPost, fullURL, map[string]any{"labels": labels}, &out); err != nil {
		return nil, err
	}
	names := make([]string, 0, len(out))
	for _, l := range out {
		if nm := strings.TrimSpace(l.Name); nm != "" {
			names = append(names, nm)
		}
	}
	return names, nil
}

func (g *GitHubConnector) RemoveIssueLabel(ctx context.Context, number int, label string) error {
	if !g.prof.AllowOutboundPush {
		return errors.New("github label removal requires allow_outbound_push")
	}
	label = strings.TrimSpace(label)
	if number <= 0 || label == "" {
		return errors.New("positive issue number and label name are required")
	}
	fullURL := fmt.Sprintf("%s/repos/%s/issues/%d/labels/%s", g.prof.APIBaseURL, g.prof.Repo, number, url.PathEscape(label))
	return g.doJSON(ctx, http.MethodDelete, fullURL, nil, nil)
}

func (g *GitHubConnector) AssignIssue(ctx context.Context, number int, assignees []string) (port.GitHubIssueResult, error) {
	if !g.prof.AllowOutboundPush {
		return port.GitHubIssueResult{}, errors.New("github assignee update requires allow_outbound_push")
	}
	if number <= 0 || len(assignees) == 0 {
		return port.GitHubIssueResult{}, errors.New("positive issue number and at least one assignee are required")
	}
	fullURL := fmt.Sprintf("%s/repos/%s/issues/%d/assignees", g.prof.APIBaseURL, g.prof.Repo, number)
	var out ghIssueFull
	if err := g.doJSON(ctx, http.MethodPost, fullURL, map[string]any{"assignees": assignees}, &out); err != nil {
		return port.GitHubIssueResult{}, err
	}
	return mapGitHubIssueResult(out), nil
}

func (g *GitHubConnector) UnassignIssue(ctx context.Context, number int, assignees []string) (port.GitHubIssueResult, error) {
	if !g.prof.AllowOutboundPush {
		return port.GitHubIssueResult{}, errors.New("github assignee removal requires allow_outbound_push")
	}
	if number <= 0 || len(assignees) == 0 {
		return port.GitHubIssueResult{}, errors.New("positive issue number and at least one assignee are required")
	}
	fullURL := fmt.Sprintf("%s/repos/%s/issues/%d/assignees", g.prof.APIBaseURL, g.prof.Repo, number)
	var out ghIssueFull
	if err := g.doJSON(ctx, http.MethodDelete, fullURL, map[string]any{"assignees": assignees}, &out); err != nil {
		return port.GitHubIssueResult{}, err
	}
	return mapGitHubIssueResult(out), nil
}

func (g *GitHubConnector) SetIssuePinned(ctx context.Context, number int, pinned bool) (port.GitHubIssueResult, error) {
	if !g.prof.AllowOutboundPush {
		return port.GitHubIssueResult{}, errors.New("github issue pin/unpin requires allow_outbound_push")
	}
	if number <= 0 {
		return port.GitHubIssueResult{}, errors.New("positive issue number is required")
	}
	issueURL := fmt.Sprintf("%s/repos/%s/issues/%d", g.prof.APIBaseURL, g.prof.Repo, number)
	var issue ghIssueFull
	if err := g.doJSON(ctx, http.MethodGet, issueURL, nil, &issue); err != nil {
		return port.GitHubIssueResult{}, err
	}
	if strings.TrimSpace(issue.NodeID) == "" {
		return port.GitHubIssueResult{}, errors.New("github issue node_id missing; cannot pin/unpin")
	}
	gqlURL := strings.TrimRight(g.prof.APIBaseURL, "/")
	if strings.HasSuffix(gqlURL, "/api/v3") {
		gqlURL = strings.TrimSuffix(gqlURL, "/v3") + "/graphql"
	} else {
		gqlURL += "/graphql"
	}
	mutation := `mutation($id: ID!) { pinIssue(input: {issueId: $id}) { issue { id } } }`
	if !pinned {
		mutation = `mutation($id: ID!) { unpinIssue(input: {issueId: $id}) { issue { id } } }`
	}
	var gqlResp struct {
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := g.doJSON(ctx, http.MethodPost, gqlURL, map[string]any{
		"query":     mutation,
		"variables": map[string]any{"id": issue.NodeID},
	}, &gqlResp); err != nil {
		return port.GitHubIssueResult{}, err
	}
	if len(gqlResp.Errors) > 0 {
		return port.GitHubIssueResult{}, fmt.Errorf("github graphql pin/unpin failed: %s", gqlResp.Errors[0].Message)
	}
	res := mapGitHubIssueResult(issue)
	p := pinned
	res.Pinned = &p
	return res, nil
}

// GetPullRequestSummary fetches only the lightweight PR metadata endpoint
// (1 HTTP call instead of 4), omitting diff files, reviews, and inline comments.
func (g *GitHubConnector) GetPullRequestSummary(ctx context.Context, number int) (port.GitHubPRDetail, error) {
	return g.pullSummary(ctx, number, false)
}

// GetLivePullRequestSummary bypasses both in-flight reads and cached metadata
// for the final merge guard, without requesting files, comments or reviews.
func (g *GitHubConnector) GetLivePullRequestSummary(ctx context.Context, number int) (port.GitHubPRDetail, error) {
	return g.pullSummary(ctx, number, true)
}

func (g *GitHubConnector) pullSummary(ctx context.Context, number int, live bool) (port.GitHubPRDetail, error) {
	if number <= 0 {
		return port.GitHubPRDetail{}, errors.New("positive PR number is required")
	}
	prURL := fmt.Sprintf("%s/repos/%s/pulls/%d", g.prof.APIBaseURL, g.prof.Repo, number)
	var rawPR struct {
		Number             int       `json:"number"`
		Title              string    `json:"title"`
		Body               string    `json:"body"`
		State              string    `json:"state"`
		Draft              bool      `json:"draft"`
		Merged             bool      `json:"merged"`
		MergeCommitSHA     string    `json:"merge_commit_sha"`
		MergeableState     string    `json:"mergeable_state"`
		Mergeable          *bool     `json:"mergeable"`
		HTMLURL            string    `json:"html_url"`
		User               ghUser    `json:"user"`
		Labels             []ghLabel `json:"labels"`
		Assignees          []ghUser  `json:"assignees"`
		RequestedReviewers []ghUser  `json:"requested_reviewers"`
		Head               struct {
			Repo struct {
				FullName string `json:"full_name"`
			} `json:"repo"`
			Ref string `json:"ref"`
			SHA string `json:"sha"`
		} `json:"head"`
		Base struct {
			SHA string `json:"sha"`
			Ref string `json:"ref"`
		} `json:"base"`
	}
	var err error
	if live {
		err = g.doJSON(ctx, http.MethodGet, prURL, nil, &rawPR)
	} else {
		_, err = g.sharedPage(ctx, prURL, &rawPR, true)
	}
	if err != nil {
		return port.GitHubPRDetail{}, err
	}
	detail := port.GitHubPRDetail{
		Number:         rawPR.Number,
		Title:          rawPR.Title,
		Body:           rawPR.Body,
		State:          rawPR.State,
		Draft:          rawPR.Draft,
		Merged:         rawPR.Merged,
		MergeSHA:       strings.TrimSpace(rawPR.MergeCommitSHA),
		Mergeable:      rawPR.Mergeable,
		URL:            rawPR.HTMLURL,
		Author:         rawPR.User.Login,
		HeadRef:        rawPR.Head.Ref,
		HeadRepo:       rawPR.Head.Repo.FullName,
		HeadSHA:        rawPR.Head.SHA,
		BaseRef:        rawPR.Base.Ref,
		BaseSHA:        rawPR.Base.SHA,
		MergeableState: rawPR.MergeableState,
	}
	for _, l := range rawPR.Labels {
		detail.Labels = append(detail.Labels, l.Name)
	}
	for _, a := range rawPR.Assignees {
		detail.Assignees = append(detail.Assignees, a.Login)
	}
	return detail, nil
}

func (g *GitHubConnector) BranchHead(ctx context.Context, branch string) (string, error) {
	var ref struct {
		Commit struct {
			SHA string `json:"sha"`
		} `json:"commit"`
	}
	endpoint := fmt.Sprintf("%s/repos/%s/branches/%s", g.prof.APIBaseURL, g.prof.Repo, url.PathEscape(branch))
	if err := g.doJSON(ctx, http.MethodGet, endpoint, nil, &ref); err != nil {
		return "", err
	}
	if !commitSHARe.MatchString(ref.Commit.SHA) {
		return "", errors.New("missing branch commit SHA")
	}
	return ref.Commit.SHA, nil
}

func (g *GitHubConnector) GetPullRequestDetail(ctx context.Context, number int) (port.GitHubPRDetail, error) {
	if number <= 0 {
		return port.GitHubPRDetail{}, errors.New("positive PR number is required")
	}
	prURL := fmt.Sprintf("%s/repos/%s/pulls/%d", g.prof.APIBaseURL, g.prof.Repo, number)
	var rawPR struct {
		MergeSHA           string    `json:"merge_commit_sha"`
		Number             int       `json:"number"`
		Title              string    `json:"title"`
		Body               string    `json:"body"`
		State              string    `json:"state"`
		Draft              bool      `json:"draft"`
		Merged             bool      `json:"merged"`
		MergeableState     string    `json:"mergeable_state"`
		Mergeable          *bool     `json:"mergeable"`
		HTMLURL            string    `json:"html_url"`
		User               ghUser    `json:"user"`
		Labels             []ghLabel `json:"labels"`
		Assignees          []ghUser  `json:"assignees"`
		RequestedReviewers []ghUser  `json:"requested_reviewers"`
		Head               struct {
			Repo struct {
				FullName string `json:"full_name"`
			} `json:"repo"`
			Ref string `json:"ref"`
			SHA string `json:"sha"`
		} `json:"head"`
		Base struct {
			SHA string `json:"sha"`
			Ref string `json:"ref"`
		} `json:"base"`
	}
	if err := g.doJSON(ctx, http.MethodGet, prURL, nil, &rawPR); err != nil {
		return port.GitHubPRDetail{}, err
	}
	detail := port.GitHubPRDetail{
		Number:         rawPR.Number,
		Title:          rawPR.Title,
		Body:           rawPR.Body,
		State:          rawPR.State,
		Draft:          rawPR.Draft,
		Merged:         rawPR.Merged,
		MergeSHA:       rawPR.MergeSHA,
		Mergeable:      rawPR.Mergeable,
		URL:            rawPR.HTMLURL,
		Author:         rawPR.User.Login,
		HeadRef:        rawPR.Head.Ref,
		HeadRepo:       rawPR.Head.Repo.FullName,
		HeadSHA:        rawPR.Head.SHA,
		BaseRef:        rawPR.Base.Ref,
		BaseSHA:        rawPR.Base.SHA,
		MergeableState: rawPR.MergeableState,
	}
	for _, l := range rawPR.Labels {
		detail.Labels = append(detail.Labels, l.Name)
	}
	for _, u := range rawPR.Assignees {
		detail.Assignees = append(detail.Assignees, u.Login)
	}
	for _, u := range rawPR.RequestedReviewers {
		detail.Reviewers = append(detail.Reviewers, u.Login)
	}

	var files []struct {
		Filename  string `json:"filename"`
		Status    string `json:"status"`
		Additions int    `json:"additions"`
		Deletions int    `json:"deletions"`
		Changes   int    `json:"changes"`
		Patch     string `json:"patch"`
	}
	if err := g.doJSON(ctx, http.MethodGet, fmt.Sprintf("%s/files?per_page=100", prURL), nil, &files); err == nil {
		for _, f := range files {
			patch := f.Patch
			if len(patch) > 6000 {
				patch = patch[:6000] + "\n... (patch truncated)"
			}
			detail.Files = append(detail.Files, port.GitHubPRFile{
				Filename:  f.Filename,
				Status:    f.Status,
				Additions: f.Additions,
				Deletions: f.Deletions,
				Changes:   f.Changes,
				Patch:     patch,
			})
		}
	}

	var reviews []struct {
		ID          int64  `json:"id"`
		User        ghUser `json:"user"`
		State       string `json:"state"`
		Body        string `json:"body"`
		SubmittedAt string `json:"submitted_at"`
	}
	if err := g.doJSON(ctx, http.MethodGet, fmt.Sprintf("%s/reviews?per_page=50", prURL), nil, &reviews); err == nil {
		for _, rv := range reviews {
			detail.Reviews = append(detail.Reviews, port.GitHubPRReviewEntry{
				ID:          rv.ID,
				Author:      rv.User.Login,
				State:       rv.State,
				Body:        rv.Body,
				SubmittedAt: rv.SubmittedAt,
			})
		}
	}

	var comments []struct {
		ID        int64  `json:"id"`
		User      ghUser `json:"user"`
		Path      string `json:"path"`
		Line      int    `json:"line"`
		Side      string `json:"side"`
		Body      string `json:"body"`
		CreatedAt string `json:"created_at"`
	}
	if err := g.doJSON(ctx, http.MethodGet, fmt.Sprintf("%s/comments?per_page=100", prURL), nil, &comments); err == nil {
		for _, cm := range comments {
			detail.Comments = append(detail.Comments, port.GitHubPRReviewComment{
				ID:        cm.ID,
				Author:    cm.User.Login,
				Path:      cm.Path,
				Line:      cm.Line,
				Side:      cm.Side,
				Body:      cm.Body,
				CreatedAt: cm.CreatedAt,
			})
		}
	}
	return detail, nil
}

func (g *GitHubConnector) SubmitPRReview(ctx context.Context, number int, req port.GitHubPRReviewRequest) (port.GitHubPRReviewEntry, error) {
	if !g.prof.AllowOutboundPush {
		return port.GitHubPRReviewEntry{}, errors.New("github PR review requires allow_outbound_push")
	}
	if number <= 0 {
		return port.GitHubPRReviewEntry{}, errors.New("positive PR number is required")
	}
	ev := strings.ToUpper(strings.TrimSpace(req.Event))
	if ev == "" {
		ev = "COMMENT"
	}
	if ev != "APPROVE" && ev != "REQUEST_CHANGES" && ev != "COMMENT" {
		return port.GitHubPRReviewEntry{}, fmt.Errorf("invalid review event %q (expected APPROVE, REQUEST_CHANGES, or COMMENT)", ev)
	}
	payload := map[string]any{"event": ev}
	if strings.TrimSpace(req.Body) != "" {
		payload["body"] = req.Body
	}
	if strings.TrimSpace(req.CommitID) != "" {
		payload["commit_id"] = strings.TrimSpace(req.CommitID)
	}
	if len(req.Comments) > 0 {
		inline := make([]map[string]any, 0, len(req.Comments))
		for _, c := range req.Comments {
			if strings.TrimSpace(c.Path) == "" || c.Line <= 0 || strings.TrimSpace(c.Body) == "" {
				continue
			}
			side := strings.ToUpper(strings.TrimSpace(c.Side))
			if side != "LEFT" {
				side = "RIGHT"
			}
			inline = append(inline, map[string]any{
				"path": c.Path,
				"line": c.Line,
				"side": side,
				"body": c.Body,
			})
		}
		if len(inline) > 0 {
			payload["comments"] = inline
		}
	}
	fullURL := fmt.Sprintf("%s/repos/%s/pulls/%d/reviews", g.prof.APIBaseURL, g.prof.Repo, number)
	var out struct {
		ID          int64  `json:"id"`
		User        ghUser `json:"user"`
		State       string `json:"state"`
		Body        string `json:"body"`
		SubmittedAt string `json:"submitted_at"`
	}
	if err := g.doJSON(ctx, http.MethodPost, fullURL, payload, &out); err != nil {
		return port.GitHubPRReviewEntry{}, err
	}
	return port.GitHubPRReviewEntry{
		ID:          out.ID,
		Author:      out.User.Login,
		State:       out.State,
		Body:        out.Body,
		SubmittedAt: out.SubmittedAt,
	}, nil
}

func (g *GitHubConnector) RequestPRReviewers(ctx context.Context, number int, reviewers, teamReviewers []string) error {
	if !g.prof.AllowOutboundPush {
		return errors.New("github PR reviewer request requires allow_outbound_push")
	}
	if number <= 0 || (len(reviewers) == 0 && len(teamReviewers) == 0) {
		return errors.New("positive PR number and at least one reviewer are required")
	}
	payload := map[string]any{}
	if len(reviewers) > 0 {
		payload["reviewers"] = reviewers
	}
	if len(teamReviewers) > 0 {
		payload["team_reviewers"] = teamReviewers
	}
	fullURL := fmt.Sprintf("%s/repos/%s/pulls/%d/requested_reviewers", g.prof.APIBaseURL, g.prof.Repo, number)
	return g.doJSON(ctx, http.MethodPost, fullURL, payload, nil)
}

func (g *GitHubConnector) UpdatePullRequest(ctx context.Context, number int, req port.GitHubPRUpdateRequest) (port.GitHubPRDetail, error) {
	if !g.prof.AllowOutboundPush {
		return port.GitHubPRDetail{}, errors.New("github PR update requires allow_outbound_push")
	}
	if number <= 0 {
		return port.GitHubPRDetail{}, errors.New("positive PR number is required")
	}
	payload := map[string]any{}
	if req.Title != nil {
		payload["title"] = strings.TrimSpace(*req.Title)
	}
	if req.Body != nil {
		payload["body"] = *req.Body
	}
	if req.State != nil {
		st := strings.ToLower(strings.TrimSpace(*req.State))
		if st != "open" && st != "closed" {
			return port.GitHubPRDetail{}, fmt.Errorf("invalid PR state %q", st)
		}
		payload["state"] = st
	}
	if req.Base != nil {
		payload["base"] = strings.TrimSpace(*req.Base)
	}
	if len(payload) == 0 {
		return port.GitHubPRDetail{}, errors.New("at least one PR update field is required")
	}
	fullURL := fmt.Sprintf("%s/repos/%s/pulls/%d", g.prof.APIBaseURL, g.prof.Repo, number)
	var out struct {
		Number  int    `json:"number"`
		Title   string `json:"title"`
		Body    string `json:"body"`
		State   string `json:"state"`
		Draft   bool   `json:"draft"`
		Merged  bool   `json:"merged"`
		HTMLURL string `json:"html_url"`
		Head    struct {
			Ref string `json:"ref"`
			SHA string `json:"sha"`
		} `json:"head"`
		Base struct {
			Ref string `json:"ref"`
		} `json:"base"`
	}
	if err := g.doJSON(ctx, http.MethodPatch, fullURL, payload, &out); err != nil {
		return port.GitHubPRDetail{}, err
	}
	return port.GitHubPRDetail{
		Number:  out.Number,
		Title:   out.Title,
		Body:    out.Body,
		State:   out.State,
		Draft:   out.Draft,
		Merged:  out.Merged,
		URL:     out.HTMLURL,
		HeadRef: out.Head.Ref,
		HeadSHA: out.Head.SHA,
		BaseRef: out.Base.Ref,
	}, nil
}

func (g *GitHubConnector) MergePullRequest(ctx context.Context, number int, req port.GitHubPRMergeRequest) (port.GitHubPRMergeResult, error) {
	if !g.prof.AllowOutboundPush {
		return port.GitHubPRMergeResult{}, errors.New("github PR merge requires allow_outbound_push")
	}
	if number <= 0 {
		return port.GitHubPRMergeResult{}, errors.New("positive PR number is required")
	}
	method := strings.ToLower(strings.TrimSpace(req.MergeMethod))
	if method == "" {
		method = "squash"
	}
	if method != "merge" && method != "squash" && method != "rebase" {
		return port.GitHubPRMergeResult{}, fmt.Errorf("invalid merge_method %q (expected merge, squash, or rebase)", method)
	}
	payload := map[string]any{"merge_method": method}
	if strings.TrimSpace(req.CommitTitle) != "" {
		payload["commit_title"] = req.CommitTitle
	}
	if strings.TrimSpace(req.CommitMessage) != "" {
		payload["commit_message"] = req.CommitMessage
	}
	if strings.TrimSpace(req.SHA) != "" {
		payload["sha"] = strings.TrimSpace(req.SHA)
	}
	fullURL := fmt.Sprintf("%s/repos/%s/pulls/%d/merge", g.prof.APIBaseURL, g.prof.Repo, number)
	var out port.GitHubPRMergeResult
	if err := g.doJSON(ctx, http.MethodPut, fullURL, payload, &out); err != nil {
		return port.GitHubPRMergeResult{}, err
	}
	return out, nil
}

// CompareRefs inspects the ancestry relationship between baseRef and headRef via GitHub's Compare API.
func (g *GitHubConnector) CompareRefs(ctx context.Context, baseRef, headRef string) (port.GitHubCompareResult, error) {
	base := strings.TrimSpace(baseRef)
	head := strings.TrimSpace(headRef)
	if base == "" || head == "" {
		return port.GitHubCompareResult{}, errors.New("both baseRef and headRef are required")
	}
	fullURL := fmt.Sprintf("%s/repos/%s/compare/%s...%s",
		g.prof.APIBaseURL,
		g.prof.Repo,
		url.PathEscape(base),
		url.PathEscape(head),
	)
	var out struct {
		Status   string `json:"status"`
		AheadBy  int    `json:"ahead_by"`
		BehindBy int    `json:"behind_by"`
	}
	if err := g.doJSON(ctx, http.MethodGet, fullURL, nil, &out); err != nil {
		return port.GitHubCompareResult{}, err
	}
	return port.GitHubCompareResult{
		Status:   strings.TrimSpace(out.Status),
		AheadBy:  out.AheadBy,
		BehindBy: out.BehindBy,
	}, nil
}

// DeleteBranch deletes a remote NERV-owned head branch (`nerv/*`) after PR merge.
// Refuses non-nerv branches (e.g. main/master/develop) fail-closed and treats
// already-deleted branches (HTTP 404/422) as idempotent success.
func (g *GitHubConnector) DeleteBranch(ctx context.Context, branch string) error {
	if !g.prof.AllowOutboundPush {
		return errors.New("github branch deletion requires allow_outbound_push")
	}
	clean := strings.TrimPrefix(strings.TrimSpace(branch), "refs/heads/")
	if clean == "" || !strings.HasPrefix(clean, "nerv/") || strings.Contains(clean, "..") || strings.ContainsAny(clean, " \t\n\r") {
		return fmt.Errorf("refusing to delete non-nerv or invalid remote branch %q", branch)
	}
	parts := strings.Split(clean, "/")
	for i, seg := range parts {
		parts[i] = url.PathEscape(seg)
	}
	fullURL := fmt.Sprintf("%s/repos/%s/git/refs/heads/%s", g.prof.APIBaseURL, g.prof.Repo, strings.Join(parts, "/"))
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, fullURL, nil)
	if err != nil {
		return err
	}
	g.applyHeaders(req)
	resp, err := g.doAPI(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if (resp.StatusCode >= 200 && resp.StatusCode < 300) || resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusUnprocessableEntity {
		return nil
	}
	return fmt.Errorf("github API DELETE %s failed: HTTP %d", RedactedOrigin(fullURL), resp.StatusCode)
}

// RepositoryDefaultBranch reads metadata only for the configured repository.
func (g *GitHubConnector) RepositoryDefaultBranch(ctx context.Context) (string, error) {
	var meta struct {
		FullName      string `json:"full_name"`
		DefaultBranch string `json:"default_branch"`
	}
	if err := g.doJSON(ctx, http.MethodGet, g.prof.APIBaseURL+"/repos/"+g.prof.Repo, nil, &meta); err != nil {
		return "", err
	}
	if !strings.EqualFold(meta.FullName, g.prof.Repo) || meta.DefaultBranch == "" {
		return "", errors.New("repository default branch not confirmed")
	}
	return meta.DefaultBranch, nil
}
