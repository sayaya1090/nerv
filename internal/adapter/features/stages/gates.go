package stages

import (
	"context"
	"slices"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/port"
)

type backMergePolicyChecker interface {
	CheckBackMergePolicy(context.Context, delivery.BackMergePolicy) error
}

// CheckCI also applies during v1 setup. Back-merge readiness has its own
// probe there so unsupported providers can be saved as unready drafts.
func (Policy) CheckCI(p delivery.Project, ws workspace.Workspace, conn port.ExternalConnector) bool {
	for _, m := range p.Milestones {
		if m.Mode != delivery.MilestoneModeCIAuto {
			continue
		}
		if !port.MatchesStage(p, ws, conn) {
			return false
		}
		if _, ok := conn.(port.CIStatusProvider); !ok {
			return false
		}
		if m.Trigger == delivery.TriggerDispatch {
			if _, ok := conn.(port.ReleaseWorkflowDispatcher); !ok {
				return false
			}
		}
	}
	return true
}

// CheckGates checks only declared automation. PR permission alone
// does not opt a manual project into PR creation or automatic merging.
func (policy Policy) CheckGates(p delivery.Project, ws workspace.Workspace, conn port.ExternalConnector, autoMerge bool) bool {
	if p.RepoID == "" || p.WorkspaceID != ws.ID || !slices.Contains(ws.Repositories, p.RepoID) {
		return false
	}
	if p.BackMergeSettings != (delivery.BackMergeSettings{}) && p.BackMergeSettings.Validate() != nil {
		return false
	}
	if p.PRUsage == "forbidden" && autoMerge {
		return false
	}
	back := p.BackMergeMode == "case" || p.BackMergeMode == "actions"
	if !policy.CheckCI(p, ws, conn) {
		return false
	}
	if (back || autoMerge) && !port.MatchesStage(p, ws, conn) {
		return false
	}
	if back || autoMerge {
		ops, ok := conn.(port.GitHubOperations)
		if !ok || !ops.AllowsPublicPush() {
			return false
		}
	}
	if back {
		if _, ok := conn.(backMergePolicyChecker); !ok {
			return false
		}
		if p.BackMergeMode == "actions" {
			if _, ok := conn.(port.BackMergeActions); !ok {
				return false
			}
			if _, ok := conn.(port.BackMergeReader); !ok {
				return false
			}
		} else if _, ok := conn.(port.PullRequestCreator); !ok {
			return false
		} else if _, ok := conn.(port.BackMergeCIVerifier); p.BackMergeVerification == delivery.BackMergeNervCI && !ok {
			return false
		}
	}
	return true
}

func (Policy) Pinned(rel delivery.Release, id string, p delivery.Project) (delivery.Project, bool, bool) {
	// Existing releases own their gates. Project edits cannot replace them.
	if rel.BackMergePolicy != nil {
		p.BackMergeSettings = rel.BackMergePolicy.BackMergeSettings
		p.CIConnector = rel.BackMergePolicy.Connector
	} else {
		// Old plans without a snapshot cannot opt a PR-forbidden project into automation.
		if p.PRUsage == "forbidden" {
			p.BackMergeSettings = delivery.BackMergeSettings{PRUsage: "forbidden", BackMergeMode: "disabled"}
		} else {
			p.BackMergeSettings = delivery.BackMergeSettings{}
		}
	}
	if rel.Deployment.Connector != "" {
		if (p.BackMergeMode == "case" || p.BackMergeMode == "actions") && rel.Deployment.Connector != p.CIConnector {
			return p, false, false
		}
		p.CIConnector = rel.Deployment.Connector
	}
	p.Milestones = nil
	for _, m := range rel.TestSchedule {
		if m.StageID == "" || m.StageID == id {
			p.Milestones = append(p.Milestones, delivery.ProjectMilestoneSpec{Mode: m.Mode, Trigger: m.Trigger})
		}
	}

	// Older clients default auto_merge_prs to true even on a plan with no PR work.
	autoMerge := rel.AutoMergePRs && (len(rel.IncludedCases) > 0 || len(rel.PinnedPRs) > 0)
	return p, autoMerge, true
}
