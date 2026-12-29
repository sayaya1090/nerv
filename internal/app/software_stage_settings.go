package app

import (
	"context"
	"slices"

	c "github.com/sayaya1090/nerv/internal/core/capability"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/port"
)

// Caller holds cfgMu. Saved requirements can add gates, never replace a
// release's pinned milestones, connector or back-merge policy.
func (s *Service) checkStageSettingsLocked(p delivery.Project, ws workspace.Workspace) error {
	store, ok := s.store.(port.FeatureSettingsStore)
	if !ok || p.WorkspaceID == "" {
		return nil
	}
	scope := port.FeatureScope{Node: s.featureNode, Zone: p.Zone, Workspace: p.WorkspaceID}
	state, err := store.ReadFeatures(context.Background(), scope)
	if err != nil || state.Scope != scope || state.Schema != 1 || state.Features == nil {
		return ErrCapabilityDenied
	}
	catalog := s.capabilities.Catalog(c.Workspace, nil)
	active := func(id string) bool {
		f, exists := state.Features[id]
		if !exists {
			return true
		}
		return f.Selection.Enabled && slices.ContainsFunc(catalog, func(d c.Descriptor) bool { return d.ID == id && d.Version == f.Version })
	}
	if !active("repo") || !active("stages") {
		return ErrCapabilityDenied
	}
	stage := state.Features["stages"].Selection
	if kind := stage.Options["stage_kind"]; kind != "" && kind != "software" {
		return ErrCapabilityDenied
	}
	for _, key := range []string{"ci_gate", "pr_automation"} {
		if value, ok := stage.Options[key]; ok && value != "enabled" && value != "disabled" {
			return ErrCapabilityDenied
		}
	}
	ci, pr := stage.Options["ci_gate"] == "enabled", stage.Options["pr_automation"] == "enabled"
	if !ci && !pr {
		return nil
	}
	if !active("connector") || pr && p.PRUsage == "forbidden" {
		return ErrCapabilityDenied
	}

	// Only target-matched, currently accessible connections can satisfy a gate.
	// Retain explicit choices and require disambiguation for multiple providers.
	snap := c.Snapshot{Features: catalog, Current: map[string]c.Selection{"repo": {Enabled: true}, "connector": {Enabled: true}}, Resources: map[string][]c.Ref{
		"repo:" + p.RepoID: {{Capability: "repository.git", Version: "1.0.0"}},
	}}
	for _, name := range ws.Connectors {
		if p.CIConnector != "" && name != p.CIConnector {
			continue
		}
		target := p
		target.CIConnector = name
		conn := s.connectors[name]
		if !matchesStage(target, ws, conn) {
			continue
		}
		id := "connector:" + name
		if _, ok := conn.(port.CIStatusProvider); ok {
			snap.Resources[id] = append(snap.Resources[id], c.Ref{Capability: "ci.checks", Version: "1.0.0"})
		}
		if ops, ok := conn.(port.GitHubOperations); ok && ops.AllowsPublicPush() {
			snap.Resources[id] = append(snap.Resources[id], c.Ref{Capability: "source_host.pull_request", Version: "1.0.0"})
		}
	}
	if pr {
		for _, d := range catalog {
			if f, ok := state.Features[d.ID]; ok && active(d.ID) && slices.ContainsFunc(d.Provides, func(ref c.Ref) bool { return ref.Capability == "pull_request.manage" }) {
				snap.Current[d.ID] = f.Selection
			}
		}
	}
	if !ResolveCapabilities(snap, map[string]c.Selection{"stages": stage}).Valid() {
		return ErrCapabilityDenied
	}
	return nil
}
