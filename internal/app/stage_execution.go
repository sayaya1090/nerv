package app

import (
	"maps"
	"slices"

	c "github.com/sayaya1090/nerv/internal/core/capability"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/port"
)

func stagePolicy(ds []c.Descriptor) (port.StagePolicy, bool) {
	var selected port.StagePolicy
	for _, d := range ds {
		if policy, ok := d.Policy.(port.StagePolicy); ok {
			if selected != nil {
				return nil, false
			}
			selected = policy
		}
	}
	return selected, selected != nil
}

func CheckStageCapabilities(registry *c.Registry, repo string, allowed bool) error {
	ds := registry.Catalog(c.Workspace, nil)
	policy, ok := stagePolicy(ds)
	if !ok || !allowed || repo == "" {
		return ErrCapabilityDenied
	}
	snap := c.Snapshot{Features: ds}
	BindFeatureResources(&snap, port.FeatureInventory{Repositories: []string{repo}})
	if !policy.CheckTarget(snap) {
		return ErrCapabilityDenied
	}
	return nil
}

// Unscoped legacy projects use the node catalog and still need a real target.
// Never widen an unknown workspace to node scope.
func (s *Service) stageScopeLocked(id string) (workspace.Workspace, bool) {
	if id != "" {
		ws, ok := s.workspaces[id]
		return ws, ok
	}
	return workspace.Workspace{Repositories: slices.Collect(maps.Keys(s.repos)), Connectors: slices.Collect(maps.Keys(s.connectors))}, true
}

// Caller holds cfgMu during final validation and the project map update.
func (s *Service) checkStageLocked(p delivery.Project) error {
	if s.capabilities == nil {
		if !s.permitsLocked(p.Zone, p.WorkspaceID, port.StageExecution, port.RepositoryAccess) {
			return ErrCapabilityDenied
		}
		return nil
	}
	ws, ok := s.stageScopeLocked(p.WorkspaceID)
	if !ok {
		return ErrCapabilityDenied
	}
	return s.authorizeStageLocked(p, ws, nil, "")
}

func (s *Service) checkPlanStages(rel delivery.Release) error {
	if rel.ProjectID != "" || len(rel.TargetIDs) == 0 {
		if err := s.checkStageExecution(rel, rel.ProjectID); err != nil {
			return err
		}
	}
	for _, id := range rel.TargetIDs {
		if id == rel.ProjectID {
			continue
		}
		if err := s.checkStageExecution(rel, id); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) checkStageExecution(rel delivery.Release, id string) error {
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	if id == "" {
		if len(rel.TargetIDs) == 1 {
			id = rel.TargetIDs[0]
		} else {
			id = rel.ProjectID
		}
	}
	if s.capabilities == nil {
		return nil
	}
	ws, ok := s.stageScopeLocked(rel.WorkspaceID)
	if !ok {
		return ErrCapabilityDenied
	}
	p, found := s.projects[id]
	if id == "" {
		if len(rel.TargetIDs) > 0 {
			return ErrCapabilityDenied
		}
		p = delivery.Project{RepoID: rel.TargetRepoID, WorkspaceID: rel.WorkspaceID, Zone: rel.Zone}
	} else if !found || p.WorkspaceID != rel.WorkspaceID || p.Zone != rel.Zone || rel.TargetRepoID != "" && p.RepoID != rel.TargetRepoID {
		return ErrCapabilityDenied
	}
	return s.authorizeStageLocked(p, ws, &rel, id)
}
