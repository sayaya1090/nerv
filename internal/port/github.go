package port

import "context"

// GitHubCommentResult describes a newly posted comment on an issue or pull request.
type GitHubCommentResult struct {
	ID      int64  `json:"id"`
	URL     string `json:"url"`
	Author  string `json:"author,omitempty"`
	Body    string `json:"body"`
	Created string `json:"created_at,omitempty"`
}

// GitHubIssueCreateRequest defines fields for opening a new GitHub issue.
type GitHubIssueCreateRequest struct {
	Title     string   `json:"title"`
	Body      string   `json:"body,omitempty"`
	Labels    []string `json:"labels,omitempty"`
	Assignees []string `json:"assignees,omitempty"`
	Milestone *int     `json:"milestone,omitempty"`
}

// GitHubIssueUpdateRequest defines partial updates to an existing GitHub issue.
type GitHubIssueUpdateRequest struct {
	Title       *string  `json:"title,omitempty"`
	Body        *string  `json:"body,omitempty"`
	State       *string  `json:"state,omitempty"`        // "open" | "closed"
	StateReason *string  `json:"state_reason,omitempty"` // "completed" | "not_planned" | "reopened"
	Labels      []string `json:"labels,omitempty"`
	HasLabels   bool     `json:"-"`
	Assignees   []string `json:"assignees,omitempty"`
	HasAssign   bool     `json:"-"`
	Milestone   *int     `json:"milestone,omitempty"`
}

// GitHubIssueResult summarizes a GitHub issue after create/update/label/assign/pin.
type GitHubIssueResult struct {
	Number    int      `json:"number"`
	Title     string   `json:"title"`
	State     string   `json:"state"`
	URL       string   `json:"url"`
	Labels    []string `json:"labels,omitempty"`
	Assignees []string `json:"assignees,omitempty"`
	Pinned    *bool    `json:"pinned,omitempty"`
}

// GitHubPRFile summarizes a changed file inside a Pull Request.
type GitHubPRFile struct {
	Filename  string `json:"filename"`
	Status    string `json:"status"`
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
	Changes   int    `json:"changes"`
	Patch     string `json:"patch,omitempty"`
}

// GitHubPRReviewEntry summarizes an existing review on a Pull Request.
type GitHubPRReviewEntry struct {
	ID          int64  `json:"id"`
	Author      string `json:"author,omitempty"`
	State       string `json:"state"`
	Body        string `json:"body,omitempty"`
	SubmittedAt string `json:"submitted_at,omitempty"`
}

// GitHubPRReviewComment summarizes an inline diff comment on a Pull Request.
type GitHubPRReviewComment struct {
	ID        int64  `json:"id"`
	Author    string `json:"author,omitempty"`
	Path      string `json:"path"`
	Line      int    `json:"line,omitempty"`
	Side      string `json:"side,omitempty"`
	Body      string `json:"body"`
	CreatedAt string `json:"created_at,omitempty"`
}

// GitHubPRDetail provides a complete read-only view of a Pull Request for code review.
type GitHubPRDetail struct {
	HeadRepo       string                  `json:"head_repo,omitempty"`
	BaseSHA        string                  `json:"base_sha,omitempty"`
	MergeableState string                  `json:"mergeable_state,omitempty"`
	MergeSHA       string                  `json:"merge_sha,omitempty"`
	Number         int                     `json:"number"`
	Title          string                  `json:"title"`
	Body           string                  `json:"body,omitempty"`
	State          string                  `json:"state"`
	Draft          bool                    `json:"draft"`
	Merged         bool                    `json:"merged"`
	Mergeable      *bool                   `json:"mergeable,omitempty"`
	URL            string                  `json:"url"`
	Author         string                  `json:"author,omitempty"`
	HeadRef        string                  `json:"head_ref"`
	HeadSHA        string                  `json:"head_sha"`
	BaseRef        string                  `json:"base_ref"`
	Labels         []string                `json:"labels,omitempty"`
	Assignees      []string                `json:"assignees,omitempty"`
	Reviewers      []string                `json:"requested_reviewers,omitempty"`
	Files          []GitHubPRFile          `json:"files,omitempty"`
	Reviews        []GitHubPRReviewEntry   `json:"reviews,omitempty"`
	Comments       []GitHubPRReviewComment `json:"review_comments,omitempty"`
}

// GitHubInlineComment specifies a line-level review comment attached to a PR review.
type GitHubInlineComment struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Side string `json:"side,omitempty"` // "RIGHT" (default) | "LEFT"
	Body string `json:"body"`
}

// GitHubPRReviewRequest submits a formal Pull Request review (APPROVE, REQUEST_CHANGES, COMMENT).
type GitHubPRReviewRequest struct {
	Event    string                `json:"event"` // "APPROVE" | "REQUEST_CHANGES" | "COMMENT"
	Body     string                `json:"body,omitempty"`
	CommitID string                `json:"commit_id,omitempty"`
	Comments []GitHubInlineComment `json:"comments,omitempty"`
}

// GitHubPRUpdateRequest updates PR metadata (title, body, state, base branch).
type GitHubPRUpdateRequest struct {
	Title *string `json:"title,omitempty"`
	Body  *string `json:"body,omitempty"`
	State *string `json:"state,omitempty"` // "open" | "closed"
	Base  *string `json:"base,omitempty"`
}

// GitHubPRMergeRequest merges a Pull Request via the GitHub API.
type GitHubPRMergeRequest struct {
	MergeMethod   string `json:"merge_method,omitempty"` // "merge" | "squash" | "rebase"
	CommitTitle   string `json:"commit_title,omitempty"`
	CommitMessage string `json:"commit_message,omitempty"`
	SHA           string `json:"sha,omitempty"`
}

// GitHubPRMergeResult reports the outcome of a PR merge request.
type GitHubPRMergeResult struct {
	Merged  bool   `json:"merged"`
	SHA     string `json:"sha,omitempty"`
	Message string `json:"message,omitempty"`
}

// GitHubOperations is implemented by GitHubConnector to provide governed, token-isolated
// GitHub Issue and Pull Request operations for NERV agents and operators.
type GitHubOperations interface {
	AllowsPublicPush() bool
	CommentOnIssue(ctx context.Context, number int, body string) (GitHubCommentResult, error)
	CreateIssue(ctx context.Context, req GitHubIssueCreateRequest) (GitHubIssueResult, error)
	UpdateIssue(ctx context.Context, number int, req GitHubIssueUpdateRequest) (GitHubIssueResult, error)
	AddIssueLabels(ctx context.Context, number int, labels []string) ([]string, error)
	RemoveIssueLabel(ctx context.Context, number int, label string) error
	AssignIssue(ctx context.Context, number int, assignees []string) (GitHubIssueResult, error)
	UnassignIssue(ctx context.Context, number int, assignees []string) (GitHubIssueResult, error)
	SetIssuePinned(ctx context.Context, number int, pinned bool) (GitHubIssueResult, error)
	GetPullRequestDetail(ctx context.Context, number int) (GitHubPRDetail, error)
	SubmitPRReview(ctx context.Context, number int, req GitHubPRReviewRequest) (GitHubPRReviewEntry, error)
	RequestPRReviewers(ctx context.Context, number int, reviewers, teamReviewers []string) error
	UpdatePullRequest(ctx context.Context, number int, req GitHubPRUpdateRequest) (GitHubPRDetail, error)
	MergePullRequest(ctx context.Context, number int, req GitHubPRMergeRequest) (GitHubPRMergeResult, error)
}

// GitHubCompareResult summarizes the commit ancestry relationship between baseRef and headRef.
type GitHubCompareResult struct {
	Status   string `json:"status"` // "identical" | "ahead" | "behind" | "diverged"
	AheadBy  int    `json:"ahead_by"`
	BehindBy int    `json:"behind_by"`
}

// BranchComparator is an optional connector capability that compares two git refs/branches/SHAs.
// Calling CompareRefs(ctx, targetRef, predecessorRef) returns AheadBy == 0 ("identical" or "behind")
// when predecessorRef is already an ancestor of targetRef.
type BranchComparator interface {
	CompareRefs(ctx context.Context, baseRef, headRef string) (GitHubCompareResult, error)
}
