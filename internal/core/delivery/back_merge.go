package delivery

import (
	"errors"
	"regexp"
	"strings"
)

const (
	BackMergeGitHub = "github"
	BackMergeNervCI = "nerv_ci"
)

type BackMergeSettings struct {
	BackMergeVerification string `json:"back_merge_verification,omitempty"`
	BackMergeMode         string `json:"back_merge_mode,omitempty"`
	PRUsage               string `json:"pr_usage,omitempty"`
	BackMergeWorkflow     string `json:"back_merge_workflow,omitempty"`
	BackMergeCI           string `json:"back_merge_ci,omitempty"`
	BackMergeCheck        string `json:"back_merge_check,omitempty"`
	BackMergeMethod       string `json:"back_merge_method,omitempty"`
}

type BackMergePolicy struct {
	BackMergeSettings
	Repo         string `json:"repo,omitempty"`
	Connector    string `json:"connector,omitempty"`
	Base         string `json:"base,omitempty"`
	Branch       string `json:"branch,omitempty"`
	AutoPR       bool   `json:"auto_pr"`
	AutoMergePRs bool   `json:"auto_merge_prs"`
	Reason       string `json:"reason"`
}

var backWorkflowFile = regexp.MustCompile(`^[a-zA-Z0-9_-][a-zA-Z0-9_.-]*\.ya?ml$`)
var backBranchName = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9_./-]*$`)

// ValidBackWorkflow checks one workflow filename for both draft and release validation.
func ValidBackWorkflow(file string) bool { return backWorkflowFile.MatchString(file) }

func ValidBackBranch(s string) bool {
	if !backBranchName.MatchString(s) || strings.Contains(s, "..") {
		return false
	}
	for _, part := range strings.Split(s, "/") {
		if part == "" || strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".") || strings.HasSuffix(part, ".lock") {
			return false
		}
	}
	return true
}
func (p BackMergeSettings) Validate() error {
	switch p.BackMergeVerification {
	case "", BackMergeGitHub:
	case BackMergeNervCI:
		if p.BackMergeMode == "disabled" || (p.BackMergeMode == "case" && p.BackMergeWorkflow != "") {
			return errors.New("NERV CI에는 케이스 또는 Actions 방식을 선택하고 케이스 방식의 실행 워크플로는 비우세요")
		}
		if !ValidBackWorkflow(p.BackMergeCI) || strings.TrimSpace(p.BackMergeCheck) == "" || strings.TrimSpace(p.BackMergeCheck) != p.BackMergeCheck || strings.ContainsAny(p.BackMergeCheck, "\r\n\x00") {
			return errors.New("NERV CI의 PR 워크플로 파일명과 필수 검사 이름을 지정하세요")
		}
	default:
		return errors.New("역병합 검증 방식은 github 또는 nerv_ci만 지원합니다")
	}
	if p.PRUsage != "allowed" && p.PRUsage != "forbidden" {
		return errors.New("프로젝트 설정에서 PR 사용 허용 또는 금지를 선택하세요")
	}
	if p.BackMergeMode == "disabled" {
		return nil
	}
	if p.BackMergeMode != "case" && p.BackMergeMode != "actions" {
		return errors.New("프로젝트에서 역병합 방식을 선택하세요 (disabled, case, actions)")
	}
	if p.PRUsage == "forbidden" {
		return errors.New("PR 사용 금지와 역병합 설정 충돌 · disabled를 선택하거나 PR 정책을 변경하세요")
	}
	if p.BackMergeMethod != "merge" {
		return errors.New("후보 커밋 이력 보존을 위해 역병합 방식에 merge를 지정하세요")
	}
	if p.BackMergeMode == "actions" && (!ValidBackWorkflow(p.BackMergeWorkflow) || !ValidBackWorkflow(p.BackMergeCI) || p.BackMergeWorkflow == p.BackMergeCI || strings.TrimSpace(p.BackMergeCheck) == "" || strings.ContainsAny(p.BackMergeCheck, "\r\n")) {
		return errors.New("역병합 실행·검증 워크플로 파일명과 필수 검사 이름을 확인하세요")
	}
	return nil
}
func (r Release) PRForbidden() bool {
	return r.BackMergePolicy != nil && r.BackMergePolicy.PRUsage == "forbidden"
}
func (r Release) BackMergeDisabled() bool {
	return r.BackMergePolicy != nil && r.BackMergePolicy.BackMergeMode == "disabled"
}
func (m BackMergeMilestone) Base() string {
	if m.BaseBranch == "" {
		return "main"
	}
	return m.BaseBranch
}
func (m BackMergeMilestone) ActionFile() string {
	if m.Workflow == "" {
		return "back-merge.yml"
	}
	return m.Workflow
}
func (m BackMergeMilestone) CIFile() string {
	if m.CIWorkflow == "" {
		return "ci.yml"
	}
	return m.CIWorkflow
}
func (m BackMergeMilestone) CheckName() string {
	if m.RequiredCheck == "" {
		return "pr-gate"
	}
	return m.RequiredCheck
}

// BackMergeMilestone is a post-deployment gate. Stage receipts remain immutable
// while the overall release waits for the approved base branch.
type BackMergeMilestone struct {
	Verification  string `json:"back_merge_verification,omitempty"`
	RequiredCheck string `json:"required_check,omitempty"`
	MergeMethod   string `json:"merge_method,omitempty"`

	ObserveAfter    int64  `json:"observe_after,omitempty"`
	PendingRetryBy  string `json:"pending_retry_by,omitempty"`
	DispatchActor   string `json:"dispatch_actor,omitempty"`
	RetryBy         string `json:"retry_by,omitempty"`
	Actor           string `json:"actor,omitempty"`
	TriggeringActor string `json:"triggering_actor,omitempty"`
	ReportSkipped   bool   `json:"report_skipped,omitempty"`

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
	Purpose    string `json:"purpose,omitempty"`
	Outcome    string `json:"action_result,omitempty"`
	Polls      int    `json:"polls,omitempty"`
	Absent     int    `json:"absent,omitempty"`
	ReadErrors int    `json:"read_errors,omitempty"`
}

type BackMergeRun struct {
	DispatchActor   string `json:"dispatch_actor,omitempty"`
	RetryBy         string `json:"retry_by,omitempty"`
	Actor           string `json:"actor,omitempty"`
	TriggeringActor string `json:"triggering_actor,omitempty"`
	ReportSkipped   bool   `json:"report_skipped,omitempty"`

	Attempt   int    `json:"attempt"`
	Purpose   string `json:"purpose"`
	Requested int64  `json:"requested_at"`
	Completed int64  `json:"completed_at,omitempty"`
	Result    string `json:"result"`
	RunURL    string `json:"run_url,omitempty"`
	JobURL    string `json:"job_url,omitempty"`
	HeadSHA   string `json:"head_sha,omitempty"`
	BaseSHA   string `json:"base_sha,omitempty"`
}

const ReleaseBackMerging ReleaseState = "back_merging"
