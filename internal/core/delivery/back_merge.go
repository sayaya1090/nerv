package delivery

// BackMergeMilestone is a post-deployment gate. Stage receipts remain immutable
// while the overall release waits for the approved base branch.
type BackMergeMilestone struct {
	ID         string `json:"milestone_id"`
	Intent     string `json:"intent"`
	Connector  string `json:"connector"`
	Repo       string `json:"repo"`
	Branch     string `json:"branch"`
	BaseBranch string `json:"base_branch,omitempty"`
	Workflow   string `json:"workflow,omitempty"`
	CIWorkflow string `json:"ci_workflow,omitempty"`
	Candidate  string `json:"candidate_sha"`
	Started    int64  `json:"started_at"`
	Updated    int64  `json:"updated_at"`
	RetryAt    int64  `json:"retry_at"`
	Attempt    int    `json:"attempt"`
	Failures   int    `json:"failures"`
	Pending    bool   `json:"pending"`
	RunID      int64  `json:"run_id,omitempty"`
	RunURL     string `json:"run_url,omitempty"`
	JobURL     string `json:"job_url,omitempty"`
	CIURL      string `json:"ci_url,omitempty"`
	Status     string `json:"status"`
	Reason     string `json:"reason"`
	NextAction string `json:"next_action"`
	PRNumber   int    `json:"pr_number,omitempty"`
	PRURL      string `json:"pr_url,omitempty"`
	Origin     string `json:"origin,omitempty"`
	HeadSHA    string `json:"head_sha,omitempty"`
	BaseSHA    string `json:"base_sha,omitempty"`
	MergeSHA   string `json:"merge_sha,omitempty"`
}

const ReleaseBackMerging ReleaseState = "back_merging"
