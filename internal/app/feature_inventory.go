package app

import (
	"slices"
	"strings"

	c "github.com/sayaya1090/nerv/internal/core/capability"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// FeatureInventory takes one configuration snapshot before entering the
// capability registry lock. Only secure workspace members are in scope.
func (s *Service) FeatureInventory(id string) port.FeatureInventory {
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	return s.inventoryLocked(id)
}

// WithFeatureInventory holds the configuration stable through the settings CAS.
// Callers acquire the registry second and must not reenter Service.
func (s *Service) WithFeatureInventory(id string, fn func(port.FeatureInventory)) bool {
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	if _, ok := s.workspaces[id]; !ok || id == "" {
		return false
	}
	fn(s.inventoryLocked(id))
	return true
}

func (s *Service) inventoryLocked(id string) port.FeatureInventory {
	var in port.FeatureInventory
	ws, ok := s.workspaces[id]
	if !ok || id == "" {
		return in
	}
	for _, name := range ws.Repositories {
		if strings.TrimSpace(s.repos[name]) != "" {
			in.Repositories = append(in.Repositories, name)
		}
	}
	for _, name := range ws.Connectors {
		conn := s.connectors[name]
		if conn == nil || conn.Name() != name || conn.Zone() != zone.Secure {
			continue
		}
		in.Connections = append(in.Connections, port.InspectConnection(conn))
	}
	for _, p := range s.projects {
		if p.WorkspaceID == id && p.Zone == zone.Secure {
			in.Targets = append(in.Targets, p.RepoID)
		}
	}
	slices.Sort(in.Targets)
	return in
}

// BindFeatureResources runs only policies visible to this principal. Qualify
// provider names by feature so a contributor cannot overwrite another owner.
func BindFeatureResources(s *c.Snapshot, in port.FeatureInventory) {
	s.Current = map[string]c.Selection{}
	s.ResourceOwners = map[string]string{}
	s.Resources = map[string][]c.Ref{}
	s.Bindings = map[string]map[string][]string{}
	for _, d := range s.Features {
		policy, ok := d.Policy.(port.ResourcePolicy)
		if !ok {
			continue
		}
		facts := policy.Resources(in)
		if facts.Current.Enabled {
			s.Current[d.ID] = facts.Current
		}
		if len(facts.Bindings) > 0 {
			s.Bindings[d.ID] = facts.Bindings
		}
		for id, refs := range facts.Instances {
			if !strings.HasPrefix(id, d.ID+":") {
				continue
			}
			s.Resources[id] = refs
			s.ResourceOwners[id] = d.ID
		}
	}
}
