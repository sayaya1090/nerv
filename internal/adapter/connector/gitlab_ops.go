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
	"strconv"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/port"
)

var _ port.GitHubOperations = (*GitLabConnector)(nil)

func (g *GitLabConnector) now() time.Time {
	if g.nowFn != nil {
		return g.nowFn()
	}
	return time.Now()
}

func (g *GitLabConnector) projectURL(subpath string) string {
	return fmt.Sprintf("%s/projects/%s%s", g.prof.APIBaseURL, url.PathEscape(g.prof.Repo), subpath)
}

func (g *GitLabConnector) doJSON(ctx context.Context, method, fullURL string, payload any, dst any) error {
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
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "nerv-governance-connector/1.0")
	if tok := g.authToken(); tok != "" {
		req.Header.Set("PRIVATE-TOKEN", tok)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := g.client.Do(req)
	if err != nil {
		return sanitizeHTTPError("gitlab", method, fullURL, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxConnectorResponseBytes))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("gitlab API %s %s failed: HTTP %d", method, RedactedOrigin(fullURL), resp.StatusCode)
	}
	if dst != nil && len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, dst); err != nil {
			return fmt.Errorf("decode gitlab %s response: %w", method, err)
		}
	}
	return nil
}

type glUser struct {
	ID       int    `json:"id"`
	Username string `json:"username"`
	Name     string `json:"name"`
}

type glIssueFull struct {
	IID       int      `json:"iid"`
	Title     string   `json:"title"`
	State     string   `json:"state"` // "opened" | "closed"
	WebURL    string   `json:"web_url"`
	Labels    []string `json:"labels"`
	Assignees []glUser `json:"assignees"`
}

func mapGitLabIssueState(state string) string {
	if strings.EqualFold(strings.TrimSpace(state), "closed") {
		return "closed"
	}
	return "open"
}

func mapGitLabIssueResult(gi glIssueFull) port.GitHubIssueResult {
	res := port.GitHubIssueResult{
		Number: gi.IID,
		Title:  gi.Title,
		State:  mapGitLabIssueState(gi.State),
		URL:    gi.WebURL,
	}
	for _, l := range gi.Labels {
		if name := strings.TrimSpace(l); name != "" {
			res.Labels = append(res.Labels, name)
		}
	}
	for _, u := range gi.Assignees {
		if login := strings.TrimSpace(u.Username); login != "" {
			res.Assignees = append(res.Assignees, login)
		}
	}
	return res
}

func (g *GitLabConnector) resolveUserIDs(ctx context.Context, usernames []string) ([]int, error) {
	if len(usernames) == 0 {
		return []int{}, nil
	}
	ids := make([]int, 0, len(usernames))
	seen := make(map[int]bool, len(usernames))
	for _, raw := range usernames {
		u := strings.TrimSpace(strings.TrimPrefix(raw, "@"))
		if u == "" {
			continue
		}
		if numericID, err := strconv.Atoi(u); err == nil && numericID > 0 {
			if !seen[numericID] {
				seen[numericID] = true
				ids = append(ids, numericID)
			}
			continue
		}
		lookupURL := fmt.Sprintf("%s/users?username=%s", g.prof.APIBaseURL, url.QueryEscape(u))
		var users []glUser
		if err := g.doJSON(ctx, http.MethodGet, lookupURL, nil, &users); err != nil {
			return nil, fmt.Errorf("resolve gitlab user %q: %w", u, err)
		}
		matched := 0
		for _, cand := range users {
			if cand.ID > 0 && strings.EqualFold(strings.TrimSpace(cand.Username), u) {
				matched = cand.ID
				break
			}
		}
		if matched == 0 && len(users) > 0 && users[0].ID > 0 {
			matched = users[0].ID
		}
		if matched == 0 {
			return nil, fmt.Errorf("gitlab user %q not found", u)
		}
		if !seen[matched] {
			seen[matched] = true
			ids = append(ids, matched)
		}
	}
	return ids, nil
}

func (g *GitLabConnector) CommentOnIssue(ctx context.Context, number int, body string) (port.GitHubCommentResult, error) {
	if !g.prof.AllowOutboundPush {
		return port.GitHubCommentResult{}, errors.New("gitlab issue comment requires allow_outbound_push")
	}
	body = strings.TrimSpace(body)
	if number <= 0 || body == "" {
		return port.GitHubCommentResult{}, errors.New("positive issue number and non-empty body are required")
	}
	fullURL := g.projectURL(fmt.Sprintf("/issues/%d/notes", number))
	var out glIssueNote
	if err := g.doJSON(ctx, http.MethodPost, fullURL, map[string]string{"body": body}, &out); err != nil {
		return port.GitHubCommentResult{}, err
	}
	return port.GitHubCommentResult{
		ID:      out.ID,
		Author:  out.Author.Username,
		Body:    out.Body,
		Created: out.CreatedAt,
	}, nil
}

func (g *GitLabConnector) CreateIssue(ctx context.Context, req port.GitHubIssueCreateRequest) (port.GitHubIssueResult, error) {
	if !g.prof.AllowOutboundPush {
		return port.GitHubIssueResult{}, errors.New("gitlab issue creation requires allow_outbound_push")
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		return port.GitHubIssueResult{}, errors.New("issue title is required")
	}
	payload := map[string]any{"title": title}
	if strings.TrimSpace(req.Body) != "" {
		payload["description"] = req.Body
	}
	if len(req.Labels) > 0 {
		payload["labels"] = strings.Join(req.Labels, ",")
	}
	if len(req.Assignees) > 0 {
		ids, err := g.resolveUserIDs(ctx, req.Assignees)
		if err != nil {
			return port.GitHubIssueResult{}, err
		}
		payload["assignee_ids"] = ids
	}
	if req.Milestone != nil && *req.Milestone > 0 {
		payload["milestone_id"] = *req.Milestone
	}
	var out glIssueFull
	if err := g.doJSON(ctx, http.MethodPost, g.projectURL("/issues"), payload, &out); err != nil {
		return port.GitHubIssueResult{}, err
	}
	return mapGitLabIssueResult(out), nil
}

func (g *GitLabConnector) UpdateIssue(ctx context.Context, number int, req port.GitHubIssueUpdateRequest) (port.GitHubIssueResult, error) {
	if !g.prof.AllowOutboundPush {
		return port.GitHubIssueResult{}, errors.New("gitlab issue update requires allow_outbound_push")
	}
	if number <= 0 {
		return port.GitHubIssueResult{}, errors.New("positive issue number is required")
	}
	payload := map[string]any{}
	if req.Title != nil {
		payload["title"] = strings.TrimSpace(*req.Title)
	}
	if req.Body != nil {
		payload["description"] = *req.Body
	}
	if req.State != nil {
		st := strings.ToLower(strings.TrimSpace(*req.State))
		switch st {
		case "open", "opened", "reopen":
			payload["state_event"] = "reopen"
		case "closed", "close":
			payload["state_event"] = "close"
		default:
			return port.GitHubIssueResult{}, fmt.Errorf("invalid issue state %q (expected open or closed)", st)
		}
	}
	if req.HasLabels {
		payload["labels"] = strings.Join(req.Labels, ",")
	}
	if req.HasAssign {
		ids, err := g.resolveUserIDs(ctx, req.Assignees)
		if err != nil {
			return port.GitHubIssueResult{}, err
		}
		payload["assignee_ids"] = ids
	}
	if req.Milestone != nil {
		if *req.Milestone <= 0 {
			payload["milestone_id"] = 0
		} else {
			payload["milestone_id"] = *req.Milestone
		}
	}
	if len(payload) == 0 {
		return port.GitHubIssueResult{}, errors.New("at least one update field is required")
	}
	fullURL := g.projectURL(fmt.Sprintf("/issues/%d", number))
	var out glIssueFull
	if err := g.doJSON(ctx, http.MethodPut, fullURL, payload, &out); err != nil {
		return port.GitHubIssueResult{}, err
	}
	return mapGitLabIssueResult(out), nil
}

func (g *GitLabConnector) AddIssueLabels(ctx context.Context, number int, labels []string) ([]string, error) {
	if !g.prof.AllowOutboundPush {
		return nil, errors.New("gitlab label update requires allow_outbound_push")
	}
	if number <= 0 || len(labels) == 0 {
		return nil, errors.New("positive issue number and at least one label are required")
	}
	fullURL := g.projectURL(fmt.Sprintf("/issues/%d", number))
	var out glIssueFull
	if err := g.doJSON(ctx, http.MethodPut, fullURL, map[string]any{"add_labels": strings.Join(labels, ",")}, &out); err != nil {
		return nil, err
	}
	return out.Labels, nil
}

func (g *GitLabConnector) RemoveIssueLabel(ctx context.Context, number int, label string) error {
	if !g.prof.AllowOutboundPush {
		return errors.New("gitlab label removal requires allow_outbound_push")
	}
	label = strings.TrimSpace(label)
	if number <= 0 || label == "" {
		return errors.New("positive issue number and label name are required")
	}
	fullURL := g.projectURL(fmt.Sprintf("/issues/%d", number))
	return g.doJSON(ctx, http.MethodPut, fullURL, map[string]any{"remove_labels": label}, nil)
}

func (g *GitLabConnector) AssignIssue(ctx context.Context, number int, assignees []string) (port.GitHubIssueResult, error) {
	if !g.prof.AllowOutboundPush {
		return port.GitHubIssueResult{}, errors.New("gitlab assignee update requires allow_outbound_push")
	}
	if number <= 0 || len(assignees) == 0 {
		return port.GitHubIssueResult{}, errors.New("positive issue number and at least one assignee are required")
	}
	newIDs, err := g.resolveUserIDs(ctx, assignees)
	if err != nil {
		return port.GitHubIssueResult{}, err
	}
	fullURL := g.projectURL(fmt.Sprintf("/issues/%d", number))
	var current glIssueFull
	if err := g.doJSON(ctx, http.MethodGet, fullURL, nil, &current); err != nil {
		return port.GitHubIssueResult{}, err
	}
	seen := make(map[int]bool)
	merged := make([]int, 0, len(current.Assignees)+len(newIDs))
	for _, u := range current.Assignees {
		if u.ID > 0 && !seen[u.ID] {
			seen[u.ID] = true
			merged = append(merged, u.ID)
		}
	}
	for _, id := range newIDs {
		if id > 0 && !seen[id] {
			seen[id] = true
			merged = append(merged, id)
		}
	}
	var out glIssueFull
	if err := g.doJSON(ctx, http.MethodPut, fullURL, map[string]any{"assignee_ids": merged}, &out); err != nil {
		return port.GitHubIssueResult{}, err
	}
	return mapGitLabIssueResult(out), nil
}

func (g *GitLabConnector) UnassignIssue(ctx context.Context, number int, assignees []string) (port.GitHubIssueResult, error) {
	if !g.prof.AllowOutboundPush {
		return port.GitHubIssueResult{}, errors.New("gitlab assignee removal requires allow_outbound_push")
	}
	if number <= 0 || len(assignees) == 0 {
		return port.GitHubIssueResult{}, errors.New("positive issue number and at least one assignee are required")
	}
	fullURL := g.projectURL(fmt.Sprintf("/issues/%d", number))
	var current glIssueFull
	if err := g.doJSON(ctx, http.MethodGet, fullURL, nil, &current); err != nil {
		return port.GitHubIssueResult{}, err
	}
	dropNames := make(map[string]bool, len(assignees))
	dropIDs := make(map[int]bool, len(assignees))
	for _, raw := range assignees {
		u := strings.TrimSpace(strings.TrimPrefix(raw, "@"))
		if u == "" {
			continue
		}
		if id, err := strconv.Atoi(u); err == nil && id > 0 {
			dropIDs[id] = true
		} else {
			dropNames[strings.ToLower(u)] = true
		}
	}
	remaining := make([]int, 0, len(current.Assignees))
	for _, u := range current.Assignees {
		if u.ID <= 0 || dropIDs[u.ID] || dropNames[strings.ToLower(strings.TrimSpace(u.Username))] {
			continue
		}
		remaining = append(remaining, u.ID)
	}
	var out glIssueFull
	if err := g.doJSON(ctx, http.MethodPut, fullURL, map[string]any{"assignee_ids": remaining}, &out); err != nil {
		return port.GitHubIssueResult{}, err
	}
	return mapGitLabIssueResult(out), nil
}

func (g *GitLabConnector) SetIssuePinned(_ context.Context, number int, _ bool) (port.GitHubIssueResult, error) {
	if !g.prof.AllowOutboundPush {
		return port.GitHubIssueResult{}, errors.New("gitlab issue pin/unpin requires allow_outbound_push")
	}
	if number <= 0 {
		return port.GitHubIssueResult{}, errors.New("positive issue number is required")
	}
	return port.GitHubIssueResult{}, errors.New("gitlab does not support pinning issues via REST API")
}

type glMRDiffRefs struct {
	BaseSHA  string `json:"base_sha"`
	HeadSHA  string `json:"head_sha"`
	StartSHA string `json:"start_sha"`
}

type glMRFull struct {
	IID                 int          `json:"iid"`
	Title               string       `json:"title"`
	Description         string       `json:"description"`
	State               string       `json:"state"` // "opened" | "merged" | "closed"
	Draft               bool         `json:"draft"`
	WorkInProgress      bool         `json:"work_in_progress"`
	HasConflicts        bool         `json:"has_conflicts"`
	MergeStatus         string       `json:"merge_status"`
	DetailedMergeStatus string       `json:"detailed_merge_status"`
	MergeCommitSHA      string       `json:"merge_commit_sha"`
	SquashCommitSHA     string       `json:"squash_commit_sha"`
	SHA                 string       `json:"sha"`
	WebURL              string       `json:"web_url"`
	SourceBranch        string       `json:"source_branch"`
	TargetBranch        string       `json:"target_branch"`
	Author              glUser       `json:"author"`
	Labels              []string     `json:"labels"`
	Assignees           []glUser     `json:"assignees"`
	Reviewers           []glUser     `json:"reviewers"`
	DiffRefs            glMRDiffRefs `json:"diff_refs"`
}

func mapGitLabMRDetail(raw glMRFull) port.GitHubPRDetail {
	rawState := strings.ToLower(strings.TrimSpace(raw.State))
	merged := rawState == "merged"
	state := "open"
	if merged || rawState == "closed" {
		state = "closed"
	}
	var mergeable *bool
	if !merged && state == "open" {
		dms := strings.ToLower(strings.TrimSpace(raw.DetailedMergeStatus))
		ms := strings.ToLower(strings.TrimSpace(raw.MergeStatus))
		switch {
		case raw.HasConflicts || dms == "conflict" || ms == "cannot_be_merged":
			v := false
			mergeable = &v
		case dms == "mergeable" || ms == "can_be_merged":
			v := true
			mergeable = &v
		}
	}
	detail := port.GitHubPRDetail{
		Number:    raw.IID,
		Title:     raw.Title,
		Body:      raw.Description,
		State:     state,
		Draft:     raw.Draft || raw.WorkInProgress,
		Merged:    merged,
		MergeSHA:  strings.TrimSpace(firstNonEmpty(raw.MergeCommitSHA, raw.SquashCommitSHA)),
		Mergeable: mergeable,
		URL:       raw.WebURL,
		Author:    raw.Author.Username,
		HeadRef:   raw.SourceBranch,
		HeadSHA:   strings.TrimSpace(firstNonEmpty(raw.SHA, raw.DiffRefs.HeadSHA)),
		BaseRef:   raw.TargetBranch,
		Labels:    append([]string(nil), raw.Labels...),
	}
	for _, u := range raw.Assignees {
		if u.Username != "" {
			detail.Assignees = append(detail.Assignees, u.Username)
		}
	}
	for _, u := range raw.Reviewers {
		if u.Username != "" {
			detail.Reviewers = append(detail.Reviewers, u.Username)
		}
	}
	return detail
}

// GetPullRequestSummary fetches lightweight Merge Request metadata in a single HTTP request.
func (g *GitLabConnector) GetPullRequestSummary(ctx context.Context, number int) (port.GitHubPRDetail, error) {
	if number <= 0 {
		return port.GitHubPRDetail{}, errors.New("positive MR number is required")
	}
	var raw glMRFull
	if err := g.doJSON(ctx, http.MethodGet, g.projectURL(fmt.Sprintf("/merge_requests/%d", number)), nil, &raw); err != nil {
		return port.GitHubPRDetail{}, err
	}
	return mapGitLabMRDetail(raw), nil
}

// BranchHead returns the current commit SHA of the specified GitLab repository branch.
func (g *GitLabConnector) BranchHead(ctx context.Context, branch string) (string, error) {
	clean := strings.TrimSpace(branch)
	if clean == "" {
		return "", errors.New("branch name is required")
	}
	var ref struct {
		Commit struct {
			ID string `json:"id"`
		} `json:"commit"`
	}
	endpoint := g.projectURL("/repository/branches/" + url.PathEscape(clean))
	if err := g.doJSON(ctx, http.MethodGet, endpoint, nil, &ref); err != nil {
		return "", err
	}
	if !commitSHARe.MatchString(strings.TrimSpace(ref.Commit.ID)) {
		return "", errors.New("missing branch commit SHA")
	}
	return strings.TrimSpace(ref.Commit.ID), nil
}

func countUnifiedDiffLines(patch string) (additions, deletions int) {
	for _, line := range strings.Split(patch, "\n") {
		if strings.HasPrefix(line, "+++") || strings.HasPrefix(line, "---") {
			continue
		}
		if strings.HasPrefix(line, "+") {
			additions++
		} else if strings.HasPrefix(line, "-") {
			deletions++
		}
	}
	return additions, deletions
}

func (g *GitLabConnector) GetPullRequestDetail(ctx context.Context, number int) (port.GitHubPRDetail, error) {
	if number <= 0 {
		return port.GitHubPRDetail{}, errors.New("positive MR number is required")
	}
	mrBase := g.projectURL(fmt.Sprintf("/merge_requests/%d", number))
	var raw glMRFull
	if err := g.doJSON(ctx, http.MethodGet, mrBase, nil, &raw); err != nil {
		return port.GitHubPRDetail{}, err
	}
	detail := mapGitLabMRDetail(raw)

	var changesResp struct {
		Changes []struct {
			OldPath     string `json:"old_path"`
			NewPath     string `json:"new_path"`
			NewFile     bool   `json:"new_file"`
			RenamedFile bool   `json:"renamed_file"`
			DeletedFile bool   `json:"deleted_file"`
			Diff        string `json:"diff"`
		} `json:"changes"`
	}
	if err := g.doJSON(ctx, http.MethodGet, mrBase+"/changes", nil, &changesResp); err == nil {
		for _, ch := range changesResp.Changes {
			status := "modified"
			switch {
			case ch.NewFile:
				status = "added"
			case ch.DeletedFile:
				status = "deleted"
			case ch.RenamedFile:
				status = "renamed"
			}
			adds, dels := countUnifiedDiffLines(ch.Diff)
			patch := ch.Diff
			if len(patch) > 6000 {
				patch = patch[:6000] + "\n... (patch truncated)"
			}
			name := ch.NewPath
			if name == "" {
				name = ch.OldPath
			}
			detail.Files = append(detail.Files, port.GitHubPRFile{
				Filename:  name,
				Status:    status,
				Additions: adds,
				Deletions: dels,
				Changes:   adds + dels,
				Patch:     patch,
			})
		}
	}

	var approvals struct {
		ApprovedBy []struct {
			User glUser `json:"user"`
		} `json:"approved_by"`
	}
	if err := g.doJSON(ctx, http.MethodGet, mrBase+"/approvals", nil, &approvals); err == nil {
		for _, ap := range approvals.ApprovedBy {
			detail.Reviews = append(detail.Reviews, port.GitHubPRReviewEntry{
				ID:     int64(ap.User.ID),
				Author: ap.User.Username,
				State:  "APPROVED",
			})
		}
	}

	var notes []struct {
		ID        int64  `json:"id"`
		Body      string `json:"body"`
		CreatedAt string `json:"created_at"`
		System    bool   `json:"system"`
		Author    glUser `json:"author"`
		Position  *struct {
			NewPath string `json:"new_path"`
			OldPath string `json:"old_path"`
			NewLine int    `json:"new_line"`
			OldLine int    `json:"old_line"`
		} `json:"position"`
	}
	if err := g.doJSON(ctx, http.MethodGet, mrBase+"/notes?sort=asc&order_by=created_at&per_page=100", nil, &notes); err == nil {
		for _, n := range notes {
			if n.System {
				continue
			}
			if n.Position != nil && (n.Position.NewPath != "" || n.Position.OldPath != "") {
				path := n.Position.NewPath
				line := n.Position.NewLine
				side := "RIGHT"
				if line <= 0 && n.Position.OldLine > 0 {
					line = n.Position.OldLine
					side = "LEFT"
				}
				if path == "" {
					path = n.Position.OldPath
				}
				detail.Comments = append(detail.Comments, port.GitHubPRReviewComment{
					ID:        n.ID,
					Author:    n.Author.Username,
					Path:      path,
					Line:      line,
					Side:      side,
					Body:      n.Body,
					CreatedAt: n.CreatedAt,
				})
			} else {
				detail.Reviews = append(detail.Reviews, port.GitHubPRReviewEntry{
					ID:          n.ID,
					Author:      n.Author.Username,
					State:       "COMMENTED",
					Body:        n.Body,
					SubmittedAt: n.CreatedAt,
				})
			}
		}
	}

	return detail, nil
}

func (g *GitLabConnector) SubmitPRReview(ctx context.Context, number int, req port.GitHubPRReviewRequest) (port.GitHubPRReviewEntry, error) {
	if !g.prof.AllowOutboundPush {
		return port.GitHubPRReviewEntry{}, errors.New("gitlab MR review requires allow_outbound_push")
	}
	if number <= 0 {
		return port.GitHubPRReviewEntry{}, errors.New("positive MR number is required")
	}
	ev := strings.ToUpper(strings.TrimSpace(req.Event))
	if ev == "" {
		ev = "COMMENT"
	}
	if ev != "APPROVE" && ev != "REQUEST_CHANGES" && ev != "COMMENT" {
		return port.GitHubPRReviewEntry{}, fmt.Errorf("invalid review event %q (expected APPROVE, REQUEST_CHANGES, or COMMENT)", ev)
	}
	mrBase := g.projectURL(fmt.Sprintf("/merge_requests/%d", number))
	entry := port.GitHubPRReviewEntry{
		State: ev,
		Body:  req.Body,
	}

	if ev == "APPROVE" {
		payload := map[string]any{}
		if strings.TrimSpace(req.CommitID) != "" {
			payload["sha"] = strings.TrimSpace(req.CommitID)
		}
		if err := g.doJSON(ctx, http.MethodPost, mrBase+"/approve", payload, nil); err != nil {
			return port.GitHubPRReviewEntry{}, err
		}
		entry.State = "APPROVED"
		if strings.TrimSpace(req.Body) != "" {
			var note glIssueNote
			if err := g.doJSON(ctx, http.MethodPost, mrBase+"/notes", map[string]string{"body": req.Body}, &note); err != nil {
				return port.GitHubPRReviewEntry{}, err
			}
			entry.ID = note.ID
			entry.Author = note.Author.Username
			entry.SubmittedAt = note.CreatedAt
		}
	} else {
		body := strings.TrimSpace(req.Body)
		if body == "" && len(req.Comments) == 0 {
			if ev == "REQUEST_CHANGES" {
				body = "Changes requested."
			} else {
				return port.GitHubPRReviewEntry{}, errors.New("review body or inline comments are required")
			}
		}
		if body != "" {
			var note glIssueNote
			if err := g.doJSON(ctx, http.MethodPost, mrBase+"/notes", map[string]string{"body": body}, &note); err != nil {
				return port.GitHubPRReviewEntry{}, err
			}
			entry.ID = note.ID
			entry.Author = note.Author.Username
			entry.Body = note.Body
			entry.SubmittedAt = note.CreatedAt
		}
		if ev == "REQUEST_CHANGES" {
			entry.State = "CHANGES_REQUESTED"
		} else {
			entry.State = "COMMENTED"
		}
	}

	if len(req.Comments) > 0 {
		var mrMeta glMRFull
		_ = g.doJSON(ctx, http.MethodGet, mrBase, nil, &mrMeta)
		hasRefs := mrMeta.DiffRefs.BaseSHA != "" && mrMeta.DiffRefs.StartSHA != "" && mrMeta.DiffRefs.HeadSHA != ""
		for _, c := range req.Comments {
			if strings.TrimSpace(c.Path) == "" || c.Line <= 0 || strings.TrimSpace(c.Body) == "" {
				continue
			}
			if hasRefs {
				pos := map[string]any{
					"position_type": "text",
					"base_sha":      mrMeta.DiffRefs.BaseSHA,
					"start_sha":     mrMeta.DiffRefs.StartSHA,
					"head_sha":      mrMeta.DiffRefs.HeadSHA,
					"old_path":      c.Path,
					"new_path":      c.Path,
				}
				if strings.EqualFold(strings.TrimSpace(c.Side), "LEFT") {
					pos["old_line"] = c.Line
				} else {
					pos["new_line"] = c.Line
				}
				if err := g.doJSON(ctx, http.MethodPost, mrBase+"/discussions", map[string]any{
					"body":     c.Body,
					"position": pos,
				}, nil); err != nil {
					return port.GitHubPRReviewEntry{}, err
				}
			} else {
				noteBody := fmt.Sprintf("`%s:%d`\n%s", c.Path, c.Line, c.Body)
				if err := g.doJSON(ctx, http.MethodPost, mrBase+"/notes", map[string]string{"body": noteBody}, nil); err != nil {
					return port.GitHubPRReviewEntry{}, err
				}
			}
		}
	}
	return entry, nil
}

func (g *GitLabConnector) RequestPRReviewers(ctx context.Context, number int, reviewers, _ []string) error {
	if !g.prof.AllowOutboundPush {
		return errors.New("gitlab MR reviewer request requires allow_outbound_push")
	}
	if number <= 0 || len(reviewers) == 0 {
		return errors.New("positive MR number and at least one reviewer are required")
	}
	ids, err := g.resolveUserIDs(ctx, reviewers)
	if err != nil {
		return err
	}
	fullURL := g.projectURL(fmt.Sprintf("/merge_requests/%d", number))
	return g.doJSON(ctx, http.MethodPut, fullURL, map[string]any{"reviewer_ids": ids}, nil)
}

func (g *GitLabConnector) UpdatePullRequest(ctx context.Context, number int, req port.GitHubPRUpdateRequest) (port.GitHubPRDetail, error) {
	if !g.prof.AllowOutboundPush {
		return port.GitHubPRDetail{}, errors.New("gitlab MR update requires allow_outbound_push")
	}
	if number <= 0 {
		return port.GitHubPRDetail{}, errors.New("positive MR number is required")
	}
	payload := map[string]any{}
	if req.Title != nil {
		payload["title"] = strings.TrimSpace(*req.Title)
	}
	if req.Body != nil {
		payload["description"] = *req.Body
	}
	if req.State != nil {
		st := strings.ToLower(strings.TrimSpace(*req.State))
		switch st {
		case "open", "opened", "reopen":
			payload["state_event"] = "reopen"
		case "closed", "close":
			payload["state_event"] = "close"
		default:
			return port.GitHubPRDetail{}, fmt.Errorf("invalid MR state %q", st)
		}
	}
	if req.Base != nil {
		payload["target_branch"] = strings.TrimSpace(*req.Base)
	}
	if len(payload) == 0 {
		return port.GitHubPRDetail{}, errors.New("at least one MR update field is required")
	}
	fullURL := g.projectURL(fmt.Sprintf("/merge_requests/%d", number))
	var out glMRFull
	if err := g.doJSON(ctx, http.MethodPut, fullURL, payload, &out); err != nil {
		return port.GitHubPRDetail{}, err
	}
	return mapGitLabMRDetail(out), nil
}

func (g *GitLabConnector) MergePullRequest(ctx context.Context, number int, req port.GitHubPRMergeRequest) (port.GitHubPRMergeResult, error) {
	if !g.prof.AllowOutboundPush {
		return port.GitHubPRMergeResult{}, errors.New("gitlab MR merge requires allow_outbound_push")
	}
	if number <= 0 {
		return port.GitHubPRMergeResult{}, errors.New("positive MR number is required")
	}
	method := strings.ToLower(strings.TrimSpace(req.MergeMethod))
	if method == "" {
		method = "squash"
	}
	if method != "merge" && method != "squash" && method != "rebase" {
		return port.GitHubPRMergeResult{}, fmt.Errorf("invalid merge_method %q (expected merge, squash, or rebase)", method)
	}
	payload := map[string]any{
		"squash": method == "squash",
	}
	commitMsg := strings.TrimSpace(req.CommitTitle)
	if msg := strings.TrimSpace(req.CommitMessage); msg != "" {
		if commitMsg != "" {
			commitMsg += "\n\n" + msg
		} else {
			commitMsg = msg
		}
	}
	if commitMsg != "" {
		if method == "squash" {
			payload["squash_commit_message"] = commitMsg
		} else {
			payload["merge_commit_message"] = commitMsg
		}
	}
	if strings.TrimSpace(req.SHA) != "" {
		payload["sha"] = strings.TrimSpace(req.SHA)
	}
	fullURL := g.projectURL(fmt.Sprintf("/merge_requests/%d/merge", number))
	var out glMRFull
	if err := g.doJSON(ctx, http.MethodPut, fullURL, payload, &out); err != nil {
		return port.GitHubPRMergeResult{}, err
	}
	sha := strings.TrimSpace(firstNonEmpty(out.MergeCommitSHA, out.SquashCommitSHA))
	merged := strings.EqualFold(strings.TrimSpace(out.State), "merged") || sha != ""
	return port.GitHubPRMergeResult{
		Merged:  merged,
		SHA:     sha,
		Message: out.State,
	}, nil
}

// DeleteBranch deletes a remote NERV-owned head branch (`nerv/*`) after MR merge.
// Refuses non-nerv branches (e.g. main/master/develop) fail-closed and treats
// already-deleted branches (HTTP 404) as idempotent success.
func (g *GitLabConnector) DeleteBranch(ctx context.Context, branch string) error {
	if !g.prof.AllowOutboundPush {
		return errors.New("gitlab branch deletion requires allow_outbound_push")
	}
	clean := strings.TrimPrefix(strings.TrimSpace(branch), "refs/heads/")
	if clean == "" || !strings.HasPrefix(clean, "nerv/") || strings.Contains(clean, "..") || strings.ContainsAny(clean, " \t\n\r") {
		return fmt.Errorf("refusing to delete non-nerv or invalid remote branch %q", branch)
	}
	fullURL := g.projectURL("/repository/branches/" + url.PathEscape(clean))
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, fullURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "nerv-governance-connector/1.0")
	if tok := g.authToken(); tok != "" {
		req.Header.Set("PRIVATE-TOKEN", tok)
	}
	resp, err := g.client.Do(req)
	if err != nil {
		return sanitizeHTTPError("gitlab", http.MethodDelete, fullURL, err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if (resp.StatusCode >= 200 && resp.StatusCode < 300) || resp.StatusCode == http.StatusNotFound {
		return nil
	}
	return fmt.Errorf("gitlab API DELETE %s failed: HTTP %d", RedactedOrigin(fullURL), resp.StatusCode)
}
