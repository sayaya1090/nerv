package app

import (
	"context"

	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// BindPackageExecution is called at host assembly. The checker must not
// acquire cfgMu or reenter Service: stage validation already holds cfgMu.
func (s *Service) BindPackageExecution(check func(zone.Zone, string, port.PackageOperation) bool) {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	s.packageExecution = check
}

func (s *Service) permits(z zone.Zone, ws string, ops ...port.PackageOperation) bool {
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	return s.permitsLocked(z, ws, ops...)
}

func (s *Service) permitsLocked(z zone.Zone, ws string, ops ...port.PackageOperation) bool {
	// A standalone CLI has no live registration. A managed installation
	// cannot fall back to unguarded execution when the web host is absent.
	if s.packageExecution == nil {
		store, ok := s.store.(port.OperationStore)
		if !ok {
			return true
		}
		node := s.featureNode
		if node == "" {
			node = "local"
		}
		owners, err := store.ManagedOperations(context.Background(), node)
		if err != nil {
			return false
		}
		for _, op := range ops {
			if owners[op] {
				return false
			}
		}
		return true
	}
	if _, exists := s.workspaces[ws]; !exists {
		return false
	}
	for _, op := range ops {
		if !s.packageExecution(z, ws, op) {
			return false
		}
	}
	return true
}
