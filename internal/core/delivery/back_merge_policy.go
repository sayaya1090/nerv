package delivery

import (
	"errors"
	"regexp"
	"strings"
)

// BackMergeBinding pins the trusted Actions entry point and the PR CI wakeup.
type BackMergeBinding struct {
	Repo       string `json:"repo"`
	Connector  string `json:"connector"`
	BaseBranch string `json:"base_branch"`
	Workflow   string `json:"workflow"`
	CIWorkflow string `json:"ci_workflow"`
}

var (
	backRepoPattern     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*/[A-Za-z0-9_-][A-Za-z0-9_.-]*$`)
	backWorkflowPattern = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9_.-]*[.]ya?ml$`)
	backBranchPattern   = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*(/[A-Za-z0-9_][A-Za-z0-9_.-]*)*$`)
)

func validBackBranch(branch string) bool {
	return backBranchPattern.MatchString(branch) && !strings.Contains(branch, "..") && !strings.HasSuffix(branch, ".") &&
		!strings.HasPrefix(branch, "refs/") && !strings.Contains(branch+"/", ".lock/")
}

func (p BackMergeBinding) Validate() error {
	if !backRepoPattern.MatchString(p.Repo) || p.Connector == "" || strings.TrimSpace(p.Connector) != p.Connector ||
		!validBackBranch(p.BaseBranch) ||
		!backWorkflowPattern.MatchString(p.Workflow) || !backWorkflowPattern.MatchString(p.CIWorkflow) || p.Workflow == p.CIWorkflow {
		return errors.New("invalid back-merge repository, connector, base branch or workflow binding")
	}
	return nil
}

// LegacyBackMergePolicy is only for records created before policy snapshots.
func LegacyBackMergePolicy(connector string) BackMergeBinding {
	return BackMergeBinding{Repo: "sayaya1090/nerv", Connector: connector, BaseBranch: "main", Workflow: "back-merge.yml", CIWorkflow: "ci.yml"}
}

func (m BackMergeMilestone) ActionPolicy() BackMergeBinding {
	if m.BaseBranch == "" && m.Workflow == "" && m.CIWorkflow == "" {
		return LegacyBackMergePolicy(m.Connector)
	}
	return BackMergeBinding{Repo: m.Repo, Connector: m.Connector, BaseBranch: m.BaseBranch, Workflow: m.Workflow, CIWorkflow: m.CIWorkflow}
}
