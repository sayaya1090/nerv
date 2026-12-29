package app

import (
	"context"
	"errors"

	c "github.com/sayaya1090/nerv/internal/core/capability"
)

var ErrCapabilityConflict = errors.New("capability revision changed")
var ErrCapabilityDenied = errors.New("capability unavailable")

// CapabilityStore is bound to an authenticated principal and scope. Update
// supplies fresh grants/resources under the write transaction and publishes
// the complete replacement only on nil error. The host uses a scope-bound compare-and-swap store.
type CapabilityStore interface {
	Update(context.Context, func(c.Snapshot) (map[string]c.Selection, error)) error
}

func ResolveCapabilities(s c.Snapshot, changes map[string]c.Selection) c.Resolution {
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

func (s *Service) WithCapabilities(r *c.Registry) {
	s.WithNodeCapabilities(r, "local")
}

func (s *Service) WithNodeCapabilities(r *c.Registry, node string) {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	// Explicitly removing a registry must not restore the legacy bypass.
	if r == nil {
		r = new(c.Registry)
	}
	s.capabilities = r
	s.featureNode = node
}
