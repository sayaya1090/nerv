package app

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/delivery"
)

// Read the selected stages in a single configuration snapshot. Never merge
// operator defaults into a previously planned release during replay.
func (s *Service) pinReleasePolicy(r *delivery.Release) error {
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	return pinStagePolicies(r, s.projects)
}

// ValidateStagePolicies uses the planner's binding checks against an unsaved schedule.
func ValidateStagePolicies(stages []delivery.Project) error {
	if len(stages) == 0 {
		return nil
	}
	first := stages[0]
	r := delivery.Release{WorkspaceID: first.WorkspaceID, TargetRepoID: first.RepoID, Zone: first.Zone}
	projects := make(map[string]delivery.Project)
	for _, stage := range stages {
		projects[stage.ProjectID] = stage
		r.TargetIDs = append(r.TargetIDs, stage.ProjectID)
		if stage.Policy != nil && stage.Policy.Tag != nil {
			r.Deployment.Connector = stage.CIConnector
		}
		for _, m := range stage.Milestones {
			r.TestSchedule = append(r.TestSchedule, delivery.TestMilestone{
				StageID: stage.ProjectID, MilestoneID: m.MilestoneID, Mode: m.Mode, Status: delivery.MilestonePending,
				Workflow: m.Workflow, WorkflowInputs: m.WorkflowInputs, Trigger: m.Trigger, Script: m.Script, ScriptArgs: m.ScriptArgs, Detached: m.Detached,
			})
		}
	}
	if err := pinStagePolicies(&r, projects); err != nil {
		return err
	}
	if tag := r.Policy.Tag; tag != nil {
		return tag.ValidateSchedule(r.TestSchedule)
	}
	return nil
}

func pinStagePolicies(r *delivery.Release, projects map[string]delivery.Project) error {
	policy := &delivery.ReleasePolicy{}
	ids := slices.Clone(r.TargetIDs)
	if r.ProjectID != "" && !slices.Contains(ids, r.ProjectID) {
		ids = append(ids, r.ProjectID)
	}
	for _, id := range ids {
		stage, ok := projects[id]
		if !ok || stage.Policy == nil {
			continue
		}
		if r.TargetRepoID == "" || stage.ProjectID != id || stage.Zone != r.Zone || stage.WorkspaceID != r.WorkspaceID || stage.RepoID != r.TargetRepoID {
			return errors.New("release policy outside stage scope")
		}
		p := stage.Policy
		if err := p.Validate(); err != nil {
			return err
		}
		if v := p.ReleaseBranchPrefix; v != "" {
			if policy.ReleaseBranchPrefix != "" && policy.ReleaseBranchPrefix != v {
				return errors.New("conflicting release branch prefixes")
			}
			policy.ReleaseBranchPrefix = v
		}
		if v := p.PostMergeVerifier; v != "" {
			if policy.PostMergeVerifier != "" {
				return errors.New("ambiguous post-merge verifier")
			}
			policy.PostMergeVerifier = v
		}
		if p.Repo != "" {
			if !repoMatchesTarget(r.TargetRepoID, p.Repo) || policy.Repo != "" && policy.Repo != p.Repo {
				return errors.New("conflicting release repository")
			}
			policy.Repo = p.Repo
		}
		if p.BackMerge != nil {
			if policy.BackMerge != nil {
				return errors.New("ambiguous back merge policy")
			}
			policy.BackMerge = p.BackMerge
			if r.BaseBranch == "" {
				r.BaseBranch = p.BackMerge.BaseBranch
			}
		}
		if p.Tag != nil {
			if policy.Tag != nil || p.Tag.StageID != id || stage.CIConnector != "" && r.Deployment.Connector != stage.CIConnector {
				return errors.New("ambiguous tag policy")
			}
			policy.Tag = p.Tag
		}
		if p.Publication != nil {
			if policy.Publication != nil {
				return errors.New("ambiguous publication policy")
			}
			policy.Publication = p.Publication
		}
		if (p.SelfDeployID != "" && policy.SoakID != "") || (p.SoakID != "" && policy.SelfDeployID != "") {
			return errors.New("observation and self deployment must belong to the same stage")
		}
		if p.SelfDeployID != "" {
			if policy.SelfDeployID != "" {
				return errors.New("ambiguous self deployment")
			}
			policy.SelfDeployID = p.SelfDeployID
		}
		if p.SoakID != "" {
			if policy.SoakID != "" {
				return errors.New("ambiguous soak verification")
			}
			policy.SoakID = p.SoakID
			policy.ObservationSource = p.ObservationSource
		}
		if err := bindStagePolicy(stage, r.TestSchedule); err != nil {
			return err
		}
	}
	// A copied manual plan may contain an empty snapshot. Never accept
	// caller overrides or let an empty snapshot suppress a registered policy.
	if r.Policy != nil && (*r.Policy != (delivery.ReleasePolicy{}) || *policy != (delivery.ReleasePolicy{})) {
		return errors.New("release_policy is assigned by the planner")
	}
	r.Policy = policy
	return nil
}

func bindStagePolicy(stage delivery.Project, schedule []delivery.TestMilestone) error {
	p := stage.Policy
	required := []string{p.SelfDeployID, p.SoakID}
	source, external := strings.CutPrefix(p.ObservationSource, "script:")
	if external {
		required = append(required, source)
	}
	ciID, ci := strings.CutPrefix(p.PostMergeVerifier, "ci:")
	if ci {
		required = append(required, ciID)
	}
	if p.Tag != nil {
		required = append(required, p.Tag.MilestoneID)
	}
	if p.Publication != nil {
		required = append(required, delivery.IndependentDeploymentID)
	}
	seen := map[string]bool{}
	for _, id := range required {
		if id == "" {
			continue
		}
		i := slices.IndexFunc(stage.Milestones, func(m delivery.ProjectMilestoneSpec) bool { return m.MilestoneID == id })
		j := slices.IndexFunc(schedule, func(m delivery.TestMilestone) bool { return m.MilestoneID == id })
		if i < 0 || j < 0 || seen[id] {
			return fmt.Errorf("missing or ambiguous policy milestone %q", id)
		}
		seen[id] = true
		spec, m := stage.Milestones[i], schedule[j]
		if m.StageID != stage.ProjectID || m.Mode != spec.Mode || m.VerifyWith != "" || m.Workflow != spec.Workflow || m.Script != spec.Script ||
			m.Detached != spec.Detached || !slices.Equal(m.ScriptArgs, spec.ScriptArgs) || m.Trigger != spec.Trigger || !maps.Equal(m.WorkflowInputs, spec.WorkflowInputs) ||
			len(m.Evidence) != 0 || m.VerificationCaseID != "" || m.Status != delivery.MilestonePending || m.VerifiedSHA != "" || m.WaiveDecisionID != "" || m.TargetRepo != "" && m.TargetRepo != stage.RepoID {
			return fmt.Errorf("policy milestone %q must match the pending registered step", id)
		}
		if ci && id == ciID && (m.Mode != delivery.MilestoneModeCIAuto || m.Workflow == "" || m.Script != "") {
			return errors.New("post-merge verification requires a registered CI workflow")
		}
		switch id {
		case source:
			if m.Mode != delivery.MilestoneModeScript || m.Script == "" || m.Workflow != "" || m.Detached || m.CompletedAt != "" {
				return errors.New("observation source requires a registered foreground script")
			}
		case p.SelfDeployID:
			if m.Mode != delivery.MilestoneModeScript || m.Script == "" || m.Workflow != "" {
				return errors.New("self deployment requires a script milestone")
			}
		case p.SoakID, delivery.IndependentDeploymentID:
			if m.Mode != delivery.MilestoneModeAgentAuto || m.Script != "" || m.Workflow != "" {
				return errors.New("observation requires an agent verification milestone")
			}
		}
	}
	return nil
}

func checkPolicyReview(r delivery.Release, next []delivery.TestMilestone) error {
	p := r.Policy
	if p == nil {
		return nil
	}
	for _, old := range r.TestSchedule {
		if p.ObservationSource != "script:"+old.MilestoneID && old.MilestoneID != p.SelfDeployID && old.MilestoneID != p.SoakID && (p.Tag == nil || old.MilestoneID != p.Tag.MilestoneID) {
			continue
		}
		i := slices.IndexFunc(next, func(m delivery.TestMilestone) bool { return m.MilestoneID == old.MilestoneID })
		if i < 0 {
			return errors.New("cannot remove a policy milestone")
		}
		m := next[i]
		if m.StageID != old.StageID || m.Mode != old.Mode || m.Script != old.Script || !slices.Equal(m.ScriptArgs, old.ScriptArgs) || m.Detached != old.Detached || m.VerifyWith != old.VerifyWith || m.TargetRepo != old.TargetRepo || m.Environment != old.Environment || !maps.Equal(m.WorkflowInputs, old.WorkflowInputs) {
			return errors.New("cannot rebind a policy milestone")
		}
	}
	return nil
}
