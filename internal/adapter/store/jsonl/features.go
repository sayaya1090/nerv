package jsonl

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// Settings are host state, never global ledger events or stream payloads.
func (s *Store) featurePath(scope port.FeatureScope) string {
	raw, _ := json.Marshal(scope)
	return filepath.Join(s.root, "feature-settings", fmt.Sprintf("%x.json", sha256.Sum256(raw)))
}

func (s *Store) ReadFeatures(ctx context.Context, scope port.FeatureScope) (port.SettingsSnapshot, error) {
	var state port.SettingsSnapshot
	if ctx.Err() != nil || scope.Node == "" || scope.Workspace == "" || !scope.Zone.Valid() {
		return state, port.ErrSettingsUnavailable
	}
	data, err := os.ReadFile(s.featurePath(scope))
	if os.IsNotExist(err) {
		return port.SettingsSnapshot{Scope: scope, Schema: 1, Features: map[string]port.FeatureSettings{}}, nil
	}
	if err != nil || json.Unmarshal(data, &state) != nil || state.Scope != scope || state.Schema != 1 || state.Features == nil || state.Generation == 0 {
		return port.SettingsSnapshot{}, port.ErrSettingsUnavailable
	}
	return state, nil
}

// ManagedOperations returns ownership only. Approval tokens never leave the store.
func (s *Store) ManagedOperations(ctx context.Context, node string) (map[port.PackageOperation]bool, error) {
	state, err := s.ReadFeatures(ctx, port.FeatureScope{Node: node, Zone: zone.Secure, Workspace: port.PackagePolicyScope})
	if err != nil || len(state.PackagePolicy) == 0 {
		return nil, err
	}
	var installed map[string]struct{ Operation port.PackageOperation }
	if json.Unmarshal(state.PackagePolicy, &installed) != nil || installed == nil {
		return nil, port.ErrSettingsUnavailable
	}
	owners := map[port.PackageOperation]bool{}
	for _, entry := range installed {
		if entry.Operation != "" {
			owners[entry.Operation] = true
		}
	}
	return owners, nil
}

// Compare and replace the entire scope. Never publish an intermediate migration.
func (s *Store) CommitFeatures(ctx context.Context, next port.SettingsSnapshot) error {
	path := s.featurePath(next.Scope)
	dir := filepath.Dir(path)
	if next.Schema != 1 || next.Generation == 0 || next.Features == nil || os.MkdirAll(dir, 0700) != nil {
		return port.ErrSettingsUnavailable
	}
	err := withFeatureLock(path+".lock", func() error {
		old, err := s.ReadFeatures(ctx, next.Scope)
		if err != nil {
			return err
		}
		if next.Generation != old.Generation+1 {
			return port.ErrSettingsConflict
		}
		f, err := os.CreateTemp(dir, ".pending-")
		if err != nil {
			return err
		}
		defer os.Remove(f.Name())
		err = json.NewEncoder(f).Encode(next)
		if err == nil {
			err = f.Sync()
		}
		closeErr := f.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return os.Rename(f.Name(), path)
	})
	if err != nil && err != port.ErrSettingsConflict {
		return port.ErrSettingsUnavailable
	}
	return err
}
