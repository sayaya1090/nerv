package web

import (
	"context"
	"net/http"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/capability"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func (s *Server) setupRegistry() *capability.Registry {
	if s.onboarding != nil {
		return s.onboarding
	}
	return s.capabilities
}

// Separate the onboarding catalog from workspace runtime registrations.
// Never mutate the application's stage policies or the #1202 descriptors.
func (s *Server) prepareModules(packages []port.BuiltinPackage) error {
	s.operations = map[port.PackageOperation]string{}
	s.legacyRoutes = map[string]string{}
	replaced := map[string]bool{}
	for _, p := range packages {
		if p.Operation == "" {
			continue
		}
		if !p.Managed || p.Scopes.Installation != "node" || p.ProjectSettings == nil || s.operations[p.Operation] != "" || p.Scopes.Execution != "workspace" {
			return capability.ErrInvalid
		}
		id := p.Feature.ID
		replaced[id] = true
		s.operations[p.Operation] = id
		for _, path := range p.LegacyRoutes {
			if !strings.HasPrefix(path, "/api/") || s.legacyRoutes[path] != "" {
				return capability.ErrInvalid
			}
			s.legacyRoutes[path] = id
		}
	}
	// A restart without a linked module must not revive a legacy endpoint.
	if _, ok := s.store.(port.FeatureSettingsStore); ok {
		_, saved, err := s.readPolicy(context.Background())
		if err != nil {
			return err
		}
		for id, e := range saved {
			if e.Operation == "" {
				continue
			}
			if current := s.operations[e.Operation]; current != "" && current != id {
				return capability.ErrInvalid
			}
			s.operations[e.Operation] = id
			replaced[id] = true
			for _, path := range e.LegacyRoutes {
				if !strings.HasPrefix(path, "/api/") {
					return capability.ErrInvalid
				}
				if owner := s.legacyRoutes[path]; owner != "" && owner != id {
					return capability.ErrInvalid
				}
				s.legacyRoutes[path] = id
			}
		}
	}
	if len(replaced) == 0 {
		return nil
	}
	s.onboarding = s.capabilities
	s.capabilities = new(capability.Registry)
	for _, d := range s.onboarding.Catalog(capability.Workspace, nil) {
		if !replaced[d.ID] {
			if err := s.capabilities.Register(d); err != nil {
				return err
			}
		}
	}
	return nil
}

type executionGrant struct {
	epoch, version, provider string
	schema                   int
	scopes                   port.PackageScopes
}

// Live approval IDs are separate from the policy ledger. Do not take
// settingsMu here: the caller may already hold the app configuration lock.
func (s *Server) executionAllowed(z zone.Zone, ws string, op port.PackageOperation) bool {
	id := s.operations[op]
	if id == "" {
		return true
	}
	if z != zone.Secure || ws == "" {
		return false
	}
	k := approvalKey{port.FeatureScope{Node: s.settingsNode(), Zone: z, Workspace: ws}, id}
	value, ok := s.executionGrants.Load(k)
	if !ok {
		return false
	}
	grant := value.(executionGrant)
	_, entries, err := s.readPolicy(context.Background())
	e := entries[id]
	if err != nil || e.Operation != op || !e.Allowed || e.Requests[ws] == "" || e.Requests[ws] != grant.epoch ||
		e.Versions[nodeScope] != grant.version || e.DataVersion != grant.schema || e.Provider != grant.provider || e.Scopes != grant.scopes {
		return false
	}
	current, ok := s.executionGrants.Load(k)
	return ok && current == grant
}

// Resolve against the mux pattern, not an untrusted URL or query selector.
func (s *Server) checkOwnedRoute(w http.ResponseWriter, r *http.Request, pattern string, wc *workspaceRequestContext) bool {
	_, path, _ := strings.Cut(pattern, " ")
	for prefix, id := range s.legacyRoutes {
		if path != prefix && !strings.HasPrefix(path, prefix+"/") {
			continue
		}
		if wc != nil && wc.isSecure() && wc.isAdmin() {
			scope := port.FeatureScope{Node: s.settingsNode(), Zone: wc.zone, Workspace: wc.current.ID}
			if _, rev := s.packageAccess(r, scope, id); rev != "" {
				continue
			}
		}
		writeJSONError(w, 403, "package unavailable")
		return false
	}
	return true
}
