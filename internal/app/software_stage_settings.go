package app

import (
	"context"
	"slices"
	"strings"

	c "github.com/sayaya1090/nerv/internal/core/capability"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/port"
)

// Caller holds cfgMu. A single catalog snapshot supplies the policy, target
// and provider checks. Never replace a release's pinned gates with new defaults.
func (s *Service) authorizeStageLocked(p delivery.Project, ws workspace.Workspace, rel *delivery.Release, id string) error {
	if !s.permitsLocked(p.Zone, p.WorkspaceID, port.StageExecution, port.RepositoryAccess) {
		return ErrCapabilityDenied
	}
	if rel != nil && !s.permitsLocked(rel.Zone, rel.WorkspaceID, port.ReleaseExecution) {
		return ErrCapabilityDenied
	}
	catalog := s.capabilities.Catalog(c.Workspace, nil)
	policy, ok := stagePolicy(catalog)
	if !ok || !slices.Contains(ws.Repositories, p.RepoID) || strings.TrimSpace(s.repos[p.RepoID]) == "" {
		return ErrCapabilityDenied
	}
	autoMerge := false
	if rel != nil {
		p, autoMerge, ok = policy.Pinned(*rel, id, p)
		if !ok {
			return ErrCapabilityDenied
		}
	}
	// Project actions may use only current providers for this target.
	in := port.FeatureInventory{Repositories: []string{p.RepoID}}
	for _, name := range ws.Connectors {
		if p.CIConnector != "" && name != p.CIConnector {
			continue
		}
		target := p
		target.CIConnector = name
		if conn := s.connectors[name]; port.MatchesStage(target, ws, conn) {
			in.Connections = append(in.Connections, port.InspectConnection(conn))
		}
	}
	snap := c.Snapshot{Features: catalog}
	BindFeatureResources(&snap, in)
	var settings map[string]port.FeatureSettings
	if store, ok := s.store.(port.FeatureSettingsStore); ok && p.WorkspaceID != "" {
		scope := port.FeatureScope{Node: s.featureNode, Zone: p.Zone, Workspace: p.WorkspaceID}
		state, err := store.ReadFeatures(context.Background(), scope)
		if err != nil || state.Scope != scope || state.Schema != 1 || state.Features == nil {
			return ErrCapabilityDenied
		}
		settings = state.Features
	}
	if !policy.CheckSettings(snap, settings, p, autoMerge, s.permitsLocked(p.Zone, p.WorkspaceID, port.ConnectorAccess)) || !policy.CheckGates(p, ws, s.connectors[p.CIConnector], autoMerge) {
		return ErrCapabilityDenied
	}
	return nil
}
