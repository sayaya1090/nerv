package app

import (
	"slices"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/port"
)

// checkSoftwareGates checks only declared automation. PR permission alone
// does not opt a manual project into PR creation or automatic merging.
func checkSoftwareGates(p delivery.Project, ws workspace.Workspace, conn port.ExternalConnector, autoMerge bool) error {
	if p.RepoID == "" || p.WorkspaceID != ws.ID || !slices.Contains(ws.Repositories, p.RepoID) {
		return ErrCapabilityDenied
	}
	if p.BackMergeSettings != (delivery.BackMergeSettings{}) && p.BackMergeSettings.Validate() != nil {
		return ErrCapabilityDenied
	}
	if p.PRUsage == "forbidden" && autoMerge {
		return ErrCapabilityDenied
	}
	back := p.BackMergeMode == "case" || p.BackMergeMode == "actions"
	if err := CheckStageCI(p, ws, conn); err != nil {
		return err
	}
	if (back || autoMerge) && !matchesStage(p, ws, conn) {
		return ErrCapabilityDenied
	}
	if back || autoMerge {
		ops, ok := conn.(port.GitHubOperations)
		if !ok || !ops.AllowsPublicPush() {
			return ErrCapabilityDenied
		}
	}
	if back {
		if _, ok := conn.(backMergePolicyChecker); !ok {
			return ErrCapabilityDenied
		}
		if p.BackMergeMode == "actions" {
			if _, ok := conn.(port.BackMergeActions); !ok {
				return ErrCapabilityDenied
			}
			if _, ok := conn.(port.BackMergeReader); !ok {
				return ErrCapabilityDenied
			}
		} else if _, ok := conn.(port.PullRequestCreator); !ok {
			return ErrCapabilityDenied
		}
	}
	return nil
}

func matchesStage(p delivery.Project, ws workspace.Workspace, conn port.ExternalConnector) bool {
	return p.CIConnector != "" && conn != nil && conn.Zone() == p.Zone && conn.Name() == p.CIConnector && repoMatchesTarget(p.RepoID, conn.Target()) && slices.Contains(ws.Connectors, p.CIConnector)
}

// CheckStageCI also applies during v1 setup. Back-merge readiness has its own
// probe there so unsupported providers can be saved as unready drafts.
func CheckStageCI(p delivery.Project, ws workspace.Workspace, conn port.ExternalConnector) error {
	for _, m := range p.Milestones {
		if m.Mode != delivery.MilestoneModeCIAuto {
			continue
		}
		if !matchesStage(p, ws, conn) {
			return ErrCapabilityDenied
		}
		if _, ok := conn.(port.CIStatusProvider); !ok {
			return ErrCapabilityDenied
		}
		if m.Trigger == delivery.TriggerDispatch {
			if _, ok := conn.(port.ReleaseWorkflowDispatcher); !ok {
				return ErrCapabilityDenied
			}
		}
	}
	return nil
}
