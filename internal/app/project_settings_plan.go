package app

import (
	"maps"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func stageView(p delivery.Project) StageSetting {
	st := StageSetting{ID: p.ProjectID, Name: p.Name, Repo: p.RepoID, Back: p.BackMergeMode, Upstream: append([]string{}, p.UpstreamTargets...), Checks: []StageCheck{}}
	if p.Policy != nil {
		st.Prefix = p.Policy.ReleaseBranchPrefix
	}
	for _, m := range p.Milestones {
		st.Checks = append(st.Checks, StageCheck{m.MilestoneID, m.Title, m.Mode, m.Script, m.Workflow})
	}
	return st
}

func safeStageText(stages []StageSetting, secrets []string) bool {
	safe := func(v string) bool {
		return len(v) <= 256 && strings.TrimSpace(v) == v && !strings.ContainsAny(v, "\r\n\x00") && zone.RedactSecrets(v, secrets...) == v
	}
	for _, st := range stages {
		if !safe(st.ID) || !safe(st.Name) || !safe(st.Repo) || !safe(st.Prefix) || !safe(st.Back) {
			return false
		}
		for _, id := range st.Upstream {
			if !safe(id) {
				return false
			}
		}
		for _, m := range st.Checks {
			if !safe(m.ID) || !safe(m.Title) || !safe(m.Script) || !safe(m.Workflow) {
				return false
			}
		}
	}
	return true
}

// Only add checks. Existing checks retain their mode, arguments, requirement
// list, trigger and evidence bindings. A restore can undo additions only
// against the exact catalog produced by the original apply.
func extendChecks(p *delivery.Project, checks []StageCheck, fields []string, restore bool) (bool, error) {
	if !slices.Contains(fields, "milestones") {
		return false, ErrSettingsDenied
	}
	if p.MilestoneSource != delivery.MilestoneSourceProjectConfig {
		return false, ErrSettingsInvalid
	}
	n := len(p.Milestones)
	if len(checks) < n && !restore {
		return false, ErrSettingsInvalid
	}
	old := stageView(*p).Checks
	out := slices.Clone(p.Milestones[:min(n, len(checks))])
	approval := false
	for i, m := range checks {
		if m.Title == "" || m.ID == "" {
			return false, ErrSettingsInvalid
		}
		if i < n {
			prev := old[i]
			prev.Title = m.Title
			if prev != m {
				return false, ErrSettingsInvalid
			}
			out[i].Title = m.Title
			continue
		}
		spec := delivery.ProjectMilestoneSpec{MilestoneID: m.ID, Title: m.Title, Mode: m.Mode}
		switch m.Mode {
		case delivery.MilestoneModeManual:
			if m.Script != "" || m.Workflow != "" {
				return false, ErrSettingsInvalid
			}
		case delivery.MilestoneModeCIAuto:
			if !slices.Contains(fields, "workflows") || m.Script != "" || m.Workflow == "" || p.CIConnector == "" {
				return false, ErrSettingsDenied
			}
			spec.Workflow = m.Workflow
			spec.Trigger = delivery.TriggerObserve
		case delivery.MilestoneModeScript:
			// Do not turn a delegated edit into arbitrary command execution. Only
			// reuse a synchronous, argument-free verification already on this stage.
			if !slices.Contains(fields, "scripts") || m.Workflow != "" || !slices.ContainsFunc(p.Milestones, func(x delivery.ProjectMilestoneSpec) bool {
				return x.Mode == m.Mode && x.Script == m.Script && len(x.ScriptArgs) == 0 && !x.Detached
			}) {
				return false, ErrSettingsDenied
			}
			spec.Script = m.Script
			approval = true
		default:
			return false, ErrSettingsDenied
		}
		out = append(out, spec)
	}
	for _, m := range p.Milestones[min(n, len(checks)):] {
		if m.Mode == delivery.MilestoneModeScript {
			if !slices.Contains(fields, "scripts") {
				return false, ErrSettingsDenied
			}
			approval = true
		}
		if m.Mode == delivery.MilestoneModeCIAuto && !slices.Contains(fields, "workflows") {
			return false, ErrSettingsDenied
		}
	}
	p.Milestones = out
	return approval, nil
}

func (s *Service) planSettings(prev SettingsCatalog, project workspace.Project, stages []StageSetting, fields []string, restore bool, active []string) (SettingsCatalog, bool, error) {
	var empty SettingsCatalog
	if stages == nil || len(stages) > 256 {
		return empty, false, ErrSettingsInvalid
	}
	has := func(f string) bool { return slices.Contains(fields, f) }
	next := SettingsCatalog{Workspace: prev.Workspace, Targets: maps.Clone(prev.Targets)}
	next.Workspace.Projects = maps.Clone(prev.Workspace.Projects)
	if next.Targets == nil {
		next.Targets = make(map[string]delivery.Project)
	}
	var order, existing []string
	approval := false
	for _, st := range stages {
		if st.Name == "" || st.ID == "" || slices.Contains(order, st.ID) || !slices.Contains(project.Repositories, st.Repo) || !slices.Contains(prev.Workspace.Repositories, st.Repo) {
			return empty, false, ErrSettingsInvalid
		}
		order = append(order, st.ID)
		p, exists := prev.Targets[st.ID]
		if exists {
			if !slices.Contains(project.Targets, st.ID) || p.RepoID != st.Repo {
				return empty, false, ErrSettingsDenied
			}
			existing = append(existing, st.ID)
		} else {
			if !has("stages") || len(st.Checks) == 0 {
				return empty, false, ErrSettingsDenied
			}
			p = delivery.NormalizeProject(delivery.Project{ProjectID: st.ID, WorkspaceID: prev.Workspace.ID, Zone: zone.Secure, Name: st.Name, RepoID: st.Repo, MilestoneSource: delivery.MilestoneSourceProjectConfig, DefaultEnvironment: delivery.EnvStaging})
		}
		before := stageView(p)
		if exists && settingsHash(before) == settingsHash(st) {
			continue
		}
		for _, other := range prev.Workspace.Projects {
			if other.ID != project.ID && slices.Contains(other.Targets, st.ID) {
				return empty, false, ErrSettingsDenied
			}
		}
		if p.Name != st.Name {
			if !has("stages") {
				return empty, false, ErrSettingsDenied
			}
			p.Name = st.Name
		}
		if !slices.Equal(p.UpstreamTargets, st.Upstream) {
			if !has("dependencies") {
				return empty, false, ErrSettingsDenied
			}
			p.UpstreamTargets = slices.Clone(st.Upstream)
		}
		if st.Prefix != before.Prefix {
			if !has("release_policy") {
				return empty, false, ErrSettingsDenied
			}
			var policy delivery.ReleasePolicy
			if p.Policy != nil {
				policy = *p.Policy
			}
			policy.ReleaseBranchPrefix = st.Prefix
			p.Policy = &policy
			if settingsHash(policy) == settingsHash(delivery.ReleasePolicy{}) {
				p.Policy = nil
			}
			approval = true
		}
		if st.Back != before.Back {
			if !has("back_merge") {
				return empty, false, ErrSettingsDenied
			}
			p.BackMergeMode = st.Back
			approval = true
		}
		if !slices.Equal(before.Checks, st.Checks) {
			required, err := extendChecks(&p, st.Checks, fields, restore)
			if err != nil {
				return empty, false, err
			}
			approval = approval || required
		}
		p = delivery.NormalizeProject(p)
		if delivery.ValidateProject(p) != nil || s.checkStageLocked(p) != nil || settingsHash(stageView(p)) != settingsHash(st) {
			return empty, false, ErrSettingsInvalid
		}
		next.Targets[st.ID] = p
	}
	var retained []string
	for _, id := range project.Targets {
		if slices.Contains(order, id) {
			retained = append(retained, id)
			continue
		}
		if !restore || !has("stages") || !has("milestones") || len(active) > 0 {
			return empty, false, ErrSettingsDenied
		}
		removed := prev.Targets[id]
		if len(removed.UpstreamTargets) > 0 && !has("dependencies") {
			return empty, false, ErrSettingsDenied
		}
		if removed.BackMergeMode != "" {
			if !has("back_merge") {
				return empty, false, ErrSettingsDenied
			}
			approval = true
		}
		if removed.Policy != nil {
			if !has("release_policy") {
				return empty, false, ErrSettingsDenied
			}
			approval = true
		}
		for _, p := range next.Targets {
			if !slices.Contains(project.Targets, p.ProjectID) && slices.Contains(p.UpstreamTargets, id) {
				return empty, false, ErrSettingsDenied
			}
		}
		delete(next.Targets, id)
	}
	if !slices.Equal(retained, existing) && !has("order") {
		return empty, false, ErrSettingsDenied
	}
	// A dependency must precede its consumer in the requested order. This
	// catches missing targets, self references and indirect cycles together.
	for i, st := range stages {
		for j, up := range st.Upstream {
			if !slices.Contains(order[:i], up) || slices.Contains(st.Upstream[:j], up) {
				return empty, false, ErrSettingsInvalid
			}
		}
	}
	project.Targets = order
	next.Workspace.Projects[project.ID] = project
	if next.Revision() == prev.Revision() {
		return empty, false, ErrSettingsInvalid
	}
	return next, approval, nil
}
