package app

import (
	"regexp"
	"slices"

	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

var sourceTarget = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9_.-]{0,99}/[A-Za-z0-9_-][A-Za-z0-9_.-]{0,99}$`)

// SourceConfiguration returns configured slugs only. It never performs a
// network request or implies that an external service is active. Require an
// explicit workspace grant and project binding, not a repository name guess.
func (s *Service) SourceConfiguration(wsID, provider string) ([]string, bool) {
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	ws, ok := s.workspaces[wsID]
	tier := zone.NormalizeDeploymentTier(s.deploymentTier)
	if !ok || wsID == "" || ws.ID != wsID || provider == "" || tier.ForbidsExternalConnectors() ||
		!s.permitsLocked(zone.Secure, wsID, port.ConnectorAccess, port.RepositoryAccess) {
		return nil, false
	}
	targets := []string{}
	for _, p := range s.projects {
		if p.WorkspaceID != wsID || p.Zone != zone.Secure || p.CIConnector == "" || s.repos[p.RepoID] == "" || !slices.Contains(ws.Repositories, p.RepoID) || !slices.Contains(ws.Connectors, p.CIConnector) {
			continue
		}
		c := s.connectors[p.CIConnector]
		if c == nil || c.Name() != p.CIConnector || c.Zone() != zone.Secure || c.Provider() != provider {
			continue
		}
		if _, ok := c.(port.PullRequestCreator); !ok {
			continue
		}
		if tier == zone.TierVPCPrivate {
			inspector, ok := c.(outboundPolicyInspector)
			if !ok || !isPrivateOrInternalOrigin(inspector.EndpointOrigin()) {
				continue
			}
		}
		if target := c.Target(); sourceTarget.MatchString(target) {
			targets = append(targets, target)
		}
	}
	slices.Sort(targets)
	return slices.Compact(targets), true
}
