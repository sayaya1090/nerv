package app

import (
	"context"
	"errors"
	"maps"
	"slices"

	c "github.com/sayaya1090/nerv/internal/core/capability"
	"github.com/sayaya1090/nerv/internal/core/delivery"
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
		stage.Options["stage_kind"] = "software"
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

// Caller holds cfgMu during final validation and the project map update.
func (s *Service) checkStageLocked(p delivery.Project) error {
	if s.capabilities == nil || p.WorkspaceID == "" {
		return nil
	}
	if err := s.checkStoredStageLocked(p); err != nil {
		return err
	}
	ws, ok := s.workspaces[p.WorkspaceID]
	return CheckStageCapabilities(s.capabilities, p.RepoID, ok && s.repos[p.RepoID] != "" && slices.Contains(ws.Repositories, p.RepoID))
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
	if s.capabilities == nil || rel.WorkspaceID == "" || id == "" {
		return nil
	}
	p, ok := s.projects[id]
	if !ok || p.WorkspaceID != rel.WorkspaceID || p.Zone != rel.Zone || rel.TargetRepoID != "" && p.RepoID != rel.TargetRepoID {
		return ErrCapabilityDenied
	}
	return s.checkStageLocked(p)
}
