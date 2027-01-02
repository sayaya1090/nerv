package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

var (
	ErrConnectorNotConfigured     = errors.New("external connector is not configured")
	ErrTierForbidsExternalConnect = errors.New("external connectors are forbidden under airgapped deployment_tier")
	ErrSecurePublicPushBlocked    = errors.New("secure connector push to public external host requires allow_outbound_push = true (and is forbidden under vpc-private)")
	ErrWebhookReplayDetected      = errors.New("duplicate or stale webhook delivery rejected by replay guard")
	ErrWebhookDeliveryInFlight    = errors.New("webhook delivery is currently in flight")
	ErrWebhookReplayStoreCorrupt  = errors.New("webhook replay store is unreadable or corrupted")
	ErrWebhookLeaseUnavailable    = errors.New("webhook replay reservation unavailable")
)

type outboundPolicyInspector interface {
	EndpointOrigin() string
	AllowsPublicPush() bool
}

// ConnectorInfo summarizes a registered external connector for CLI and Web BFF inspection.
type ConnectorInfo struct {
	PullRequestHost bool      `json:"-"`
	CIStatus        bool      `json:"ci_status,omitempty"`
	CanDispatch     bool      `json:"can_dispatch,omitempty"`
	Name            string    `json:"name"`
	Provider        string    `json:"provider"`
	Target          string    `json:"target"`
	WebBaseURL      string    `json:"web_base_url,omitempty"`
	Zone            zone.Zone `json:"zone"`
}

// ConnectorRevision invalidates display caches after connector or scope changes.
func (s *Service) ConnectorRevision() uint64 {
	if s == nil {
		return 0
	}
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	return s.connectorRevision
}

// SyncSummary reports the outcome of an inbound pull or webhook sync run.
type SyncSummary struct {
	Changes       []port.PullRequestChange `json:"-"`
	Revision      uint64                   `json:"-"`
	Connector     string                   `json:"connector"`
	Zone          zone.Zone                `json:"zone"`
	IssuesOpened  int                      `json:"issues_opened"`
	IssuesUpdated int                      `json:"issues_updated"`
	PRsLinked     int                      `json:"prs_linked"`
	SyncedIssueID []string                 `json:"synced_issue_ids,omitempty"`
	CasesProposed []string                 `json:"cases_proposed,omitempty"`
}

// WithConnectors attaches operator-configured ExternalConnectors (`[integrations.*]`) onto Service.
func (s *Service) WithConnectors(conns map[string]port.ExternalConnector) *Service {
	next := make(map[string]port.ExternalConnector, len(conns))
	for k, v := range conns {
		if v != nil {
			next[k] = v
		}
	}
	s.cfgMu.Lock()
	old := s.connectors
	s.connectors = next
	s.connectorRevision++
	s.cfgMu.Unlock()
	closeRetiredConnectors(old, next)
	return s
}

func closeRetiredConnectors(old, next map[string]port.ExternalConnector) {
	for name, conn := range old {
		if worker, ok := conn.(interface{ CloseWorkers() }); ok && conn != next[name] {
			worker.CloseWorkers()
		}
	}
}

// ListConnectors returns registered ExternalConnectors visible to readerZone
// (`open` readers only see `open`-zone connectors).
func (s *Service) ListConnectors(readerZone zone.Zone) ([]ConnectorInfo, error) {
	if !readerZone.Valid() {
		return nil, zone.ErrInvalidZone
	}
	snap := s.connectorsSnapshot()
	names := make([]string, 0, len(snap))
	for name, c := range snap {
		if readerZone == zone.Open && c.Zone() != zone.Open {
			continue
		}
		names = append(names, name)
	}
	slices.Sort(names)
	out := make([]ConnectorInfo, 0, len(names))
	for _, name := range names {
		c := snap[name]
		_, ci := c.(port.CIStatusProvider)
		_, dispatch := c.(port.ReleaseWorkflowDispatcher)
		webBase := ""
		if ep, ok := c.(interface{ EndpointOrigin() string }); ok {
			orig := strings.TrimRight(strings.TrimSpace(ep.EndpointOrigin()), "/")
			lower := strings.ToLower(orig)
			switch {
			case lower == "https://api.github.com":
				webBase = "https://github.com"
			case strings.HasPrefix(lower, "https://api.") && strings.HasSuffix(lower, ".ghe.com"):
				webBase = "https://" + orig[len("https://api."):]
			case strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "http://"):
				webBase = orig
			}
		}
		ops, host := c.(port.GitHubOperations)
		out = append(out, ConnectorInfo{PullRequestHost: host && ops.AllowsPublicPush(), CIStatus: ci, CanDispatch: dispatch,
			Name:       c.Name(),
			Provider:   c.Provider(),
			Target:     c.Target(),
			WebBaseURL: webBase,
			Zone:       c.Zone(),
		})
	}
	return out, nil
}

func (s *Service) resolveConnector(name string) (port.ExternalConnector, error) {
	if s.DeploymentTier().ForbidsExternalConnectors() {
		return nil, ErrTierForbidsExternalConnect
	}
	conn, ok := s.connectorByName(name)
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrConnectorNotConfigured, name)
	}
	if err := s.checkZoneAllowedByTier(conn.Zone()); err != nil {
		return nil, err
	}
	return conn, nil
}

// SyncingConnectors returns the sorted names of connectors currently executing PullExternalConnector
// that are visible to readerZone (`open` sees only `open` connectors; `secure` sees both).
func (s *Service) SyncingConnectors(readerZone zone.Zone) []string {
	s.syncingMu.Lock()
	defer s.syncingMu.Unlock()
	if len(s.syncingConnectors) == 0 {
		return nil
	}
	out := make([]string, 0, len(s.syncingConnectors))
	for name, z := range s.syncingConnectors {
		if readerZone == zone.Open && z != zone.Open {
			continue
		}
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

// IsConnectorSyncing reports whether any of the specified connectors (or any connector visible to
// readerZone when names is empty) is currently running PullExternalConnector.
func (s *Service) IsConnectorSyncing(readerZone zone.Zone, names ...string) bool {
	s.syncingMu.Lock()
	defer s.syncingMu.Unlock()
	if len(s.syncingConnectors) == 0 {
		return false
	}
	if len(names) == 0 {
		for _, z := range s.syncingConnectors {
			if readerZone == zone.Open && z != zone.Open {
				continue
			}
			return true
		}
		return false
	}
	for _, name := range names {
		if z, ok := s.syncingConnectors[name]; ok {
			if readerZone == zone.Open && z != zone.Open {
				continue
			}
			return true
		}
	}
	return false
}

func (s *Service) beginConnectorSync(name string, z zone.Zone) (release func(), alreadyRunning bool) {
	s.syncingMu.Lock()
	if s.syncingConnectors == nil {
		s.syncingConnectors = make(map[string]zone.Zone)
	}
	if _, exists := s.syncingConnectors[name]; exists {
		s.syncingMu.Unlock()
		return func() {}, true
	}
	s.syncingConnectors[name] = z
	s.syncingMu.Unlock()
	s.notifyRuntimeChange(z)
	return func() {
		s.syncingMu.Lock()
		delete(s.syncingConnectors, name)
		s.syncingMu.Unlock()
		s.notifyRuntimeChange(z)
	}, false
}

func (s *Service) checkOutboundConnectorPolicy(conn port.ExternalConnector) error {
	if conn.Zone() != zone.Secure {
		return nil
	}
	// Fail-closed: a secure connector MUST expose a parseable http(s) EndpointOrigin.
	insp, ok := conn.(outboundPolicyInspector)
	if !ok {
		return fmt.Errorf("%w: %s does not expose endpoint origin policy", ErrSecurePublicPushBlocked, conn.Name())
	}
	origin := strings.TrimSpace(insp.EndpointOrigin())
	if origin == "" || origin == "(redacted)" {
		return fmt.Errorf("%w: %s has invalid or unverified endpoint origin", ErrSecurePublicPushBlocked, conn.Name())
	}
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" {
		return fmt.Errorf("%w: %s has malformed endpoint origin %q", ErrSecurePublicPushBlocked, conn.Name(), origin)
	}
	if isPrivateOrInternalOrigin(origin) {
		return nil
	}
	if s.DeploymentTier() == zone.TierVPCPrivate {
		return fmt.Errorf("%w: %s (%s) under vpc-private tier", ErrSecurePublicPushBlocked, conn.Name(), origin)
	}
	if !insp.AllowsPublicPush() {
		return fmt.Errorf("%w: %s (%s)", ErrSecurePublicPushBlocked, conn.Name(), origin)
	}
	return nil
}

func isPrivateOrInternalOrigin(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Hostname() == "" {
		return false
	}
	host := strings.ToLower(strings.Trim(u.Hostname(), "[]"))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") ||
		strings.HasSuffix(host, ".internal") || strings.HasSuffix(host, ".corp") || strings.HasSuffix(host, ".lan") {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback() || ip.IsPrivate()
	}
	return false
}

// ConnectorProviderOrigins returns sanitized `provider -> origin` mappings visible in readerZone
// so Web BFF responses can build clickable links for enterprise self-hosted trackers.
func (s *Service) ConnectorProviderOrigins(readerZone zone.Zone) map[string]string {
	out := make(map[string]string)
	snap := s.connectorsSnapshot()
	for _, conn := range snap {
		if readerZone == zone.Open && conn.Zone() != zone.Open {
			continue
		}
		if insp, ok := conn.(outboundPolicyInspector); ok {
			orig := insp.EndpointOrigin()
			if orig != "" && orig != "(redacted)" {
				if _, exists := out[conn.Provider()]; !exists {
					out[conn.Provider()] = orig
				}
			}
		}
	}
	return out
}

// ResolveCaseExternalLinks aggregates deduplicated external tracker/PR links from both Case fields
// and any zone-visible Issues linked to c.ID (`ActiveCaseID == c.ID`).
func (s *Service) ResolveCaseExternalLinks(c *caseflow.Case, issues map[string]delivery.Issue, origins map[string]string, readerZone zone.Zone) []delivery.ExternalLink {
	if c == nil || (readerZone == zone.Open && c.Zone != zone.Open) {
		return nil
	}
	var links []delivery.ExternalLink
	seen := make(map[string]bool)
	appendUniq := func(items []delivery.ExternalLink) {
		for _, it := range items {
			if it.Ref == "" || seen[it.Ref] {
				continue
			}
			seen[it.Ref] = true
			links = append(links, it)
		}
	}
	appendUniq(delivery.ResolveExternalLinks(c.ExternalRef, c.ExternalURL, c.ExternalPRRefs, c.ExternalPRURLs, origins))
	var issIDs []string
	for id, iss := range issues {
		if iss.ActiveCaseID == c.ID && (readerZone != zone.Open || iss.Zone == zone.Open) {
			issIDs = append(issIDs, id)
		}
	}
	for _, d := range c.Decisions {
		if d.CaseProposal != nil {
			for _, id := range d.CaseProposal.IssueIDs {
				if iss, exists := issues[id]; exists && (readerZone != zone.Open || iss.Zone == zone.Open) {
					if !slices.Contains(issIDs, id) {
						issIDs = append(issIDs, id)
					}
				}
			}
		}
	}
	slices.Sort(issIDs)
	for _, id := range issIDs {
		iss := issues[id]
		appendUniq(delivery.ResolveExternalLinks(iss.ExternalRef, iss.ExternalURL, iss.ExternalPRRefs, iss.ExternalPRURLs, origins))
	}
	return links
}

// PluginSource checks host configuration only. No connector handle is sent to a guest.
func (s *Service) PluginSource(ws, repo, name, target string) (port.ExternalConnector, bool) {
	w, ok := s.Workspace(ws)
	c := s.connectorsSnapshot()[name]
	if !ok || name == "" || target == "" || !slices.Contains(w.Repositories, repo) || !slices.Contains(w.Connectors, name) || c == nil || c.Name() != name || c.Zone() != zone.Secure || c.Target() != target || s.enforceConnectorOutboundReadPolicy(c, zone.Secure) != nil {
		return nil, false
	}
	return c, true
}

func (s *Service) PermitPluginRead(ctx context.Context, ws, repo, target string) bool {
	if !s.permits(zone.Secure, ws, port.RepositoryAccess, port.ConnectorAccess) {
		return false
	}
	p, ok := s.cells.(port.WorkBranchPusher)
	if !ok {
		return false
	}
	slug, err := p.RemoteRepoSlug(ctx, repo)
	return err == nil && slug != "" && strings.EqualFold(slug, target)
}
