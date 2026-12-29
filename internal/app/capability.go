package app

import (
	"context"
	"errors"
	"maps"
	"slices"

	c "github.com/sayaya1090/nerv/internal/core/capability"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/workspace"
)

var ErrCapabilityConflict = errors.New("capability revision changed")
var ErrCapabilityDenied = errors.New("capability unavailable")

// CapabilityStore is bound to an authenticated principal and scope. Update
// supplies fresh grants/resources under the write transaction and publishes
// the complete replacement only on nil error. The host uses a scope-bound compare-and-swap store.
type CapabilityStore interface {
	Update(context.Context, func(c.Snapshot) (map[string]c.Selection, error)) error
}

// ResolveCapabilities normalizes host policy for preview, save and execution.
// A declaration permits configuring Git, only a scoped resource supplies it.
func ResolveCapabilities(s c.Snapshot, changes map[string]c.Selection) c.Resolution {
	s.Features = slices.Clone(s.Features)
	for i, d := range s.Features {
		if d.ID == "repo" {
			s.Features[i].Provides = nil
		}
	}
	stage, changed := changes["stages"]
	if !changed {
		stage = s.Current["stages"]
	}
	if stage.Enabled {
		if stage.Options == nil {
			stage.Options = s.Current["stages"].Options
		}
		stage.Options = maps.Clone(stage.Options)
		if stage.Options == nil {
			stage.Options = map[string]string{}
		}
		if stage.Options["stage_kind"] != "generic" {
			stage.Options["stage_kind"] = "software"
		} else if len(stage.Options) != 1 || len(stage.Providers) > 0 || len(s.Bindings["stages"]) > 0 || (s.Current["stages"].Enabled && s.Current["stages"].Options["stage_kind"] != "generic") {
			return c.Resolution{Issues: []c.Issue{{Feature: "stages", Code: "conflict", Field: "stage_kind", Path: []string{"stages", "stage_kind"}}}, Affected: []string{"stages"}}
		}
		if changed {
			changes = maps.Clone(changes)
			changes["stages"] = stage
		} else {
			s.Current = maps.Clone(s.Current)
			s.Current["stages"] = stage
		}
	}
	return c.Resolve(s, changes)
}

func ApplyCapabilities(ctx context.Context, store CapabilityStore, expected string, changes map[string]c.Selection) error {
	return store.Update(ctx, func(now c.Snapshot) (map[string]c.Selection, error) {
		if expected == "" || now.Revision != expected {
			return nil, ErrCapabilityConflict
		}
		result := ResolveCapabilities(now, changes)
		if !result.Valid() {
			return nil, ErrCapabilityDenied
		}
		return result.Next, ctx.Err()
	})
}

// CheckStageCapabilities uses only the target already authorized by the host.
// An onboarding toggle is not evidence of access to an installed repository.
func CheckStageCapabilities(registry *c.Registry, repo string, allowed bool) error {
	// Legacy hosts do not install a registry.
	if registry == nil {
		return nil
	}
	snap := c.Snapshot{Features: registry.Catalog(c.Workspace, nil)}
	if allowed && repo != "" {
		snap.Resources = map[string][]c.Ref{"repo:" + repo: {{Capability: "repository.git", Version: "1.0.0"}}}
	}
	result := ResolveCapabilities(snap, map[string]c.Selection{"stages": {Enabled: true}})
	if !result.Valid() {
		return ErrCapabilityDenied
	}
	return nil
}

func (s *Service) WithCapabilities(r *c.Registry) {
	s.WithNodeCapabilities(r, "local")
}

func (s *Service) WithNodeCapabilities(r *c.Registry, node string) {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	s.capabilities = r
	s.featureNode = node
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
		return nil
	}
	ws, ok := s.stageScopeLocked(p.WorkspaceID)
	if err := CheckStageCapabilities(s.capabilities, p.RepoID, ok && s.repos[p.RepoID] != ""); err != nil {
		return err
	}
	if err := s.checkStageSettingsLocked(p, ws); err != nil {
		return err
	}
	return checkSoftwareGates(p, ws, s.connectors[p.CIConnector], false)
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
	if err := CheckStageCapabilities(s.capabilities, p.RepoID, s.repos[p.RepoID] != ""); err != nil {
		return err
	}
	// Existing releases own their gates. Project edits cannot replace them.
	if rel.BackMergePolicy != nil {
		p.BackMergeSettings = rel.BackMergePolicy.BackMergeSettings
		p.CIConnector = rel.BackMergePolicy.Connector
	} else {
		p.BackMergeSettings = delivery.BackMergeSettings{}
	}
	if rel.Deployment.Connector != "" {
		if (p.BackMergeMode == "case" || p.BackMergeMode == "actions") && rel.Deployment.Connector != p.CIConnector {
			return ErrCapabilityDenied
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
	if err := s.checkStageSettingsLocked(p, ws); err != nil {
		return err
	}
	return checkSoftwareGates(p, ws, s.connectors[p.CIConnector], autoMerge)
}
