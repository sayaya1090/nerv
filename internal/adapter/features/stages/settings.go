package stages

import (
	"slices"

	c "github.com/sayaya1090/nerv/internal/core/capability"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/port"
)

// Saved settings can add gates but cannot replace release snapshots.
// Resolve even a manual stage: saved provider pins can lose access too.
func (policy Policy) CheckSettings(snap c.Snapshot, saved map[string]port.FeatureSettings, p delivery.Project, autoMerge, connectorAllowed bool) bool {
	active := func(id string) bool {
		f, exists := saved[id]
		return slices.ContainsFunc(snap.Features, func(d c.Descriptor) bool {
			return d.ID == id && d.Policy != nil && (!exists || f.Selection.Enabled && d.Version == f.Version && d.ValidOptions(f.Selection.Options))
		})
	}
	if !active("repo") || !active("stages") {
		return false
	}
	stage, configured := saved["stages"]
	if configured {
		if kind := stage.Selection.Options["stage_kind"]; kind != "" && kind != "software" {
			return false
		}
	} else {
		stage.Selection.Enabled = true
	}
	opts := stage.Selection.Options
	pr := opts["pr_automation"] == "enabled"
	if pr && p.PRUsage == "forbidden" {
		return false
	}
	ci := opts["ci_gate"] == "enabled" || slices.ContainsFunc(p.Milestones, func(m delivery.ProjectMilestoneSpec) bool { return m.Mode == delivery.MilestoneModeCIAuto })
	back := p.BackMergeMode == "case" || p.BackMergeMode == "actions"
	if !connectorAllowed && (p.CIConnector != "" || p.GitOpsConnector != "" || p.CanaryConnector != "") {
		return false
	}
	if (ci || pr || back || autoMerge) && (!connectorAllowed || !active("connector")) {
		return false
	}
	if pr {
		for _, d := range snap.Features {
			f, ok := saved[d.ID]
			if ok && f.Selection.Enabled && f.Version == d.Version && slices.ContainsFunc(d.Provides, func(ref c.Ref) bool { return ref.Capability == "pull_request.manage" }) {
				snap.Current[d.ID] = f.Selection
			}
		}
	}
	return c.Resolve(snap, map[string]c.Selection{"stages": stage.Selection}).Valid()
}
