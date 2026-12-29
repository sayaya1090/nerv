package app

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"

	c "github.com/sayaya1090/nerv/internal/core/capability"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/port"
)

// Provider combinations are canonical JSON maps, never filesystem names.
func profileKey(p map[string]string) string {
	if len(p) == 0 {
		return "{}"
	}
	b, _ := json.Marshal(p)
	return string(b)
}

// PrepareFeatureChanges restores only the target profile. In particular an
// omitted option map must not carry settings across a provider switch.
func PrepareFeatureChanges(state port.SettingsSnapshot, snap c.Snapshot, changes map[string]c.Selection) error {
	for id, v := range changes {
		i := slices.IndexFunc(snap.Features, func(d c.Descriptor) bool { return d.ID == id })
		if i < 0 {
			return ErrCapabilityDenied
		}
		stored, exists := state.Features[id]
		if exists && stored.Version != snap.Features[i].Version {
			return ErrFeatureMigration
		}
		if v.Providers != nil {
			for name, pid := range v.Providers {
				if !declaresDependency(snap.Features[i], name) || pid == "" {
					return ErrCapabilityDenied
				}
				// Active providers are checked by Resolve so preview can offer replacements.
				if !v.Enabled && !ProviderVisible(snap, name, pid) {
					return ErrCapabilityDenied
				}
			}
			if !maps.Equal(snap.Current[id].Providers, v.Providers) && v.Options == nil {
				v.Options = maps.Clone(stored.Profiles[profileKey(v.Providers)].Options)
				if v.Options == nil {
					v.Options = map[string]string{}
				}
			}
		}
		changes[id] = v
	}
	return nil
}

var ErrFeatureMigration = errors.New("feature migration required")

// Commit only explicit edits. Inferred resources, inaccessible features and
// inactive provider profiles must survive an unrelated save unchanged.
func CommitFeatureChanges(ctx context.Context, store port.FeatureSettingsStore, state port.SettingsSnapshot, snap c.Snapshot, changes map[string]c.Selection, expected string) (port.SettingsSnapshot, error) {

	for _, v := range changes {
		for name, pid := range v.Providers {
			if !ProviderVisible(snap, name, pid) {
				return state, ErrCapabilityDenied
			}
		}
	}
	if err := PrepareFeatureChanges(state, snap, changes); err != nil {
		return state, err
	}
	tx := &featureTransaction{snapshot: snap}
	if err := ApplyCapabilities(ctx, tx, expected, changes); err != nil {
		return state, err
	}
	next := state
	next.Features = maps.Clone(state.Features)
	next.Generation++
	for _, d := range snap.Features {
		if _, edited := changes[d.ID]; !edited {
			continue
		}
		f := state.Features[d.ID]
		f.Version = d.Version
		f.Revision++
		f.Selection = tx.next[d.ID]
		f.Profiles = maps.Clone(f.Profiles)
		if f.Profiles == nil {
			f.Profiles = map[string]port.ProviderSettings{}
		}
		key := profileKey(f.Selection.Providers)
		profile := f.Profiles[key]
		profile.Revision++
		profile.Options = maps.Clone(f.Selection.Options)
		f.Profiles[key] = profile
		next.Features[d.ID] = f
	}
	if err := store.CommitFeatures(ctx, next); err != nil {
		return state, err
	}
	return next, nil
}

func declaresDependency(d c.Descriptor, name string) bool {
	matches := func(ref c.Ref) bool { return ref.Capability == name }
	if slices.ContainsFunc(d.Requires, matches) || slices.ContainsFunc(d.Optional, matches) {
		return true
	}
	for _, cond := range d.ConditionalRequires {
		if slices.ContainsFunc(cond.Requires, matches) {
			return true
		}
	}
	return false
}

func ProviderVisible(snap c.Snapshot, name, pid string) bool {
	matches := func(ref c.Ref) bool { return ref.Capability == name }
	if slices.ContainsFunc(snap.Resources[pid], matches) {
		return true
	}
	return slices.ContainsFunc(snap.Features, func(d c.Descriptor) bool {
		return d.ID == pid && d.ID != "repo" && slices.ContainsFunc(d.Provides, matches)
	})
}

// The host holds its configuration and registration locks from snapshot
// assembly through CommitFeatures. The store checks the persisted generation.
type featureTransaction struct {
	snapshot c.Snapshot
	next     map[string]c.Selection
}

func (tx *featureTransaction) Update(ctx context.Context, fn func(c.Snapshot) (map[string]c.Selection, error)) error {
	next, err := fn(tx.snapshot)
	if err == nil {
		tx.next = next
	}
	return err
}

func (s *Service) checkStoredStageLocked(p delivery.Project) error {
	store, ok := s.store.(port.FeatureSettingsStore)
	if !ok {
		return nil
	}
	state, err := store.ReadFeatures(context.Background(), port.FeatureScope{Node: s.featureNode, Zone: p.Zone, Workspace: p.WorkspaceID})
	if err != nil {
		return ErrCapabilityDenied
	}
	for _, d := range s.capabilities.Catalog(c.Workspace, nil) {
		if d.ID != "stages" && d.ID != "repo" {
			continue
		}
		if saved, exists := state.Features[d.ID]; exists && (!saved.Selection.Enabled || saved.Version != d.Version) {
			return ErrCapabilityDenied
		}
	}
	return nil
}
