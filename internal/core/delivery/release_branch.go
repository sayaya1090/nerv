package delivery

import (
	"fmt"
	"strings"
)

func (p *ReleasePolicy) BranchPrefix() string {
	if p != nil && p.ReleaseBranchPrefix != "" {
		return p.ReleaseBranchPrefix
	}
	return "release/"
}

func (r Release) PlannedBranch() string {
	return defaultBranch(r.Policy.BranchPrefix(), r.Version, r.ReleaseID)
}

func validPlanRef(ref string) bool {
	return ValidBackBranch(ref) && !strings.HasPrefix(ref, "-") && !strings.HasPrefix(ref, "refs/") && ref != "HEAD"
}

func ValidReleasePair(head, base string) bool {
	return validPlanRef(head) && validPlanRef(base) && !strings.HasPrefix(head, "nerv/") && head != base
}

// CheckBranchBinding also accepts a historical exact project binding. Never
// infer approval for other names in that namespace when editing a plan.
func (r Release) CheckBranchBinding(repo string) error {
	if r.TargetRepoID != "" && repo != r.TargetRepoID {
		return fmt.Errorf("release repository mismatch: %q", repo)
	}
	if r.Policy.BranchPrefix() != "release/" && r.TargetRepoID == "" {
		return fmt.Errorf("missing release repository")
	}
	if err := r.ValidateBranch(); err != nil {
		p := r.BackMergePolicy
		if p == nil || r.TargetRepoID == "" || (r.Policy != nil && r.Policy.ReleaseBranchPrefix != "") || p.Branch != r.ReleaseBranch || p.Base != r.BaseBranch || !ValidReleasePair(p.Branch, p.Base) {
			return err
		}
	}
	return nil
}

func (r Release) ValidateBranch() error {
	head, base := r.ReleaseBranch, r.EffectiveBaseBranch()
	if r.BaseBranch != "" && base != r.BaseBranch || !validPlanRef(base) {
		return fmt.Errorf("invalid release base %q", r.BaseBranch)
	}
	if head == "" {
		return nil
	}
	prefix := r.Policy.BranchPrefix()
	if !strings.HasSuffix(prefix, "/") || !ValidReleasePair(head, base) || !strings.HasPrefix(head, prefix) {
		return fmt.Errorf("invalid release branch %q: require %s<name> distinct from base %q", head, prefix, base)
	}
	return nil
}
