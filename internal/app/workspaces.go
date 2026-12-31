package app

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func (s *Service) Workspace(id string) (workspace.Workspace, bool) {
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	ws, ok := s.workspaces[id]
	return ws, ok
}

func (s *Service) Workspaces() []workspace.Workspace {
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	out := make([]workspace.Workspace, 0, len(s.workspaces))
	for _, id := range slices.Sorted(maps.Keys(s.workspaces)) {
		out = append(out, s.workspaces[id])
	}
	return out
}

func (s *Service) caseSeats(ctx context.Context, c *caseflow.Case) (map[string]archetype.Seat, error) {
	seats, err := s.ListSeats(ctx, zone.Secure)
	if err != nil || c.WorkspaceID == "" {
		return seats, err
	}
	ws, ok := s.Workspace(c.WorkspaceID)
	if !ok {
		return nil, errors.New("workspace unavailable")
	}
	maps.DeleteFunc(seats, func(id string, seat archetype.Seat) bool {
		return seat.Zone != c.Zone || !slices.Contains(ws.Seats, id)
	})
	return seats, nil
}

// WithWorkspaces publishes a validated catalog after the node configuration was saved.
func (s *Service) WithWorkspaces(catalog map[string]workspace.Workspace) {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	s.workspaces = maps.Clone(catalog)
	s.connectorRevision++
}

var ErrReleaseIssueUnavailable = errors.New("release issue unavailable in this workspace or zone")

type UnlinkedReleaseIssues struct {
	IDs []string
}

func (e *UnlinkedReleaseIssues) Error() string {
	return "release issues require an active case: " + strings.Join(e.IDs, ", ") + ". Resolve any pending case proposal and recheck, or remove these issues."
}

// CheckReleaseIssues is advisory. Plan creation and edits repeat the check on
// the ledger snapshot used for each conditional write.
func (s *Service) CheckReleaseIssues(ctx context.Context, wsID string, z zone.Zone, ids []string) error {
	if !z.Valid() || s.checkZoneAllowedByTier(z) != nil || !s.permits(z, wsID, port.ReleaseExecution) {
		return ErrReleaseIssueUnavailable
	}
	if len(ids) == 0 {
		return nil
	}
	issues, err := s.ListIssues(ctx, z)
	if err != nil {
		return ErrReleaseIssueUnavailable
	}
	return s.checkReleaseIssues(ctx, wsID, z, ids, issues)
}

func (s *Service) checkReleaseIssues(ctx context.Context, wsID string, z zone.Zone, ids []string, issues map[string]delivery.Issue) error {
	ws, found := s.Workspace(wsID)
	if !z.Valid() || wsID != "" && !found {
		return ErrReleaseIssueUnavailable
	}
	var missing []string
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		iss, ok := issues[id]
		owner := strings.TrimSpace(iss.WorkspaceID)
		if !ok || iss.Zone != z || wsID != "" && owner != "" && owner != wsID {
			return ErrReleaseIssueUnavailable
		}
		if strings.TrimSpace(iss.ActiveCaseID) == "" {
			// Without a linked case, workspace membership must be independently visible.
			if wsID != "" && !s.IssueBelongsToWorkspace(iss, ws) {
				return ErrReleaseIssueUnavailable
			}
			missing = append(missing, id)
			continue
		}
		c, err := s.LoadCase(ctx, iss.ActiveCaseID)
		if err != nil || c == nil || c.IsDismissedProposal() || c.Zone != z || wsID != "" && c.WorkspaceID != wsID {
			return ErrReleaseIssueUnavailable
		}
	}
	// Never return a partial list if any input was inaccessible.
	if len(missing) > 0 {
		return &UnlinkedReleaseIssues{IDs: missing}
	}
	return nil
}

func (s *Service) validateReleaseWorkspace(ctx context.Context, rel delivery.Release, snap consistentDeliverySnapshot, requireLinks bool) error {
	// Legacy unscoped automation can track external issues without a case.
	// Workspace plans and interactive submissions always require a real link.
	if rel.WorkspaceID == "" {
		if !requireLinks {
			return nil
		}
		return s.checkSnapshotIssues(ctx, rel, snap)
	}
	ws, ok := s.Workspace(rel.WorkspaceID)
	if !ok || rel.TargetRepoID != "" && !slices.Contains(ws.Repositories, rel.TargetRepoID) {
		return errors.New("release repository outside workspace")
	}
	if err := s.checkSnapshotIssues(ctx, rel, snap); err != nil {
		return err
	}
	for _, id := range append(slices.Clone(rel.IncludedCases), rel.Deployment.DeployCaseID) {
		if id == "" {
			continue
		}
		c, err := s.LoadCase(ctx, id)
		if err != nil || c == nil || c.WorkspaceID != ws.ID || !zone.CanFlowDirect(c.Zone, rel.Zone) {
			return errors.New("release case outside workspace or zone")
		}
	}
	return nil
}

func (s *Service) checkSnapshotIssues(ctx context.Context, rel delivery.Release, snap consistentDeliverySnapshot) error {
	if len(rel.IncludedIssue) == 0 {
		return nil
	}
	issues := snap.allIssues
	if rel.Zone == zone.Open {
		issues = snap.openIssue
	}
	return s.checkReleaseIssues(ctx, rel.WorkspaceID, rel.Zone, rel.IncludedIssue, issues)
}

func (s *Service) HasWorkspaces() bool {
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	return len(s.workspaces) > 0
}

// RepoMatchesTarget applies the release planner's repository matching rules to drafts.
func RepoMatchesTarget(repoID, target string) bool { return repoMatchesTarget(repoID, target) }

func repoMatchesTarget(repoID, target string) bool { return port.RepoMatchesTarget(repoID, target) }

// WorkspaceConnectors returns connectors explicitly scoped to ws, or falls back to
// connectors matching repositories/deployment targets in ws when ws.Connectors is empty.
func (s *Service) WorkspaceConnectors(ws workspace.Workspace, readerZone zone.Zone) []ConnectorInfo {
	conns, err := s.ListConnectors(readerZone)
	if err != nil || len(conns) == 0 {
		return nil
	}
	if len(ws.Connectors) > 0 {
		var out []ConnectorInfo
		for _, c := range conns {
			if slices.Contains(ws.Connectors, c.Name) {
				out = append(out, c)
			}
		}
		return out
	}
	projConns := make(map[string]bool)
	for _, p := range s.ListProjects(readerZone) {
		if p.WorkspaceID == ws.ID && strings.TrimSpace(p.CIConnector) != "" {
			projConns[strings.TrimSpace(p.CIConnector)] = true
		}
	}
	var out []ConnectorInfo
	for _, c := range conns {
		if projConns[c.Name] {
			out = append(out, c)
			continue
		}
		matched := false
		for _, repoID := range ws.Repositories {
			if repoMatchesTarget(repoID, c.Target) || strings.EqualFold(strings.TrimSpace(repoID), strings.TrimSpace(c.Name)) {
				matched = true
				break
			}
		}
		if matched {
			out = append(out, c)
		}
	}
	return out
}

// IssueBelongsToWorkspace reports whether an external issue is scoped to ws via explicit workspace_id,
// target repos, source repository, owner seat, or workspace-linked connector.
func (s *Service) IssueBelongsToWorkspace(iss delivery.Issue, ws workspace.Workspace) bool {
	if explicitWS := strings.TrimSpace(iss.WorkspaceID); explicitWS != "" {
		return explicitWS == ws.ID
	}
	for _, tr := range iss.Tags.TargetRepos {
		if slices.Contains(ws.Repositories, tr) {
			return true
		}
	}
	if sr := strings.TrimSpace(iss.SourceRepo); sr != "" {
		for _, repoID := range ws.Repositories {
			if repoMatchesTarget(repoID, sr) {
				return true
			}
		}
	}
	if owner := strings.TrimSpace(iss.OwnerSeat); owner != "" && slices.Contains(ws.Seats, owner) {
		return true
	}
	if sc := strings.TrimSpace(iss.SourceConnector); sc != "" {
		for _, c := range s.WorkspaceConnectors(ws, zone.Secure) {
			if c.Name == sc {
				return true
			}
		}
	}
	return false
}

// ResolveIssueWorkspaceID returns the unique workspace ID owning iss, or "" when unowned or ambiguous.
// When an issue matches multiple workspaces (e.g. multi-repo target_repos tags like ["magi", "nerv"]),
// it falls back to matching uniquely by SourceRepo, then SourceConnector, so issues originating from
// a repository owned by a single workspace resolve deterministically to that workspace.
func (s *Service) ResolveIssueWorkspaceID(iss delivery.Issue) string {
	if explicitWS := strings.TrimSpace(iss.WorkspaceID); explicitWS != "" {
		if _, ok := s.Workspace(explicitWS); ok {
			return explicitWS
		}
	}
	allWS := s.Workspaces()
	var matched string
	ambiguous := false
	for _, ws := range allWS {
		if s.IssueBelongsToWorkspace(iss, ws) {
			if matched != "" {
				ambiguous = true
				break
			}
			matched = ws.ID
		}
	}
	if !ambiguous {
		return matched
	}
	// Only disambiguate via SourceRepo / SourceConnector when ambiguity stems from multi-repo
	// AI target_repos tags (not an explicit OwnerSeat conflict across workspaces).
	if len(iss.Tags.TargetRepos) <= 1 || strings.TrimSpace(iss.OwnerSeat) != "" {
		return ""
	}
	if sr := strings.TrimSpace(iss.SourceRepo); sr != "" {
		var byRepo string
		repoAmb := false
		for _, ws := range allWS {
			for _, repoID := range ws.Repositories {
				if repoMatchesTarget(repoID, sr) {
					if byRepo != "" && byRepo != ws.ID {
						repoAmb = true
						break
					}
					byRepo = ws.ID
					break
				}
			}
			if repoAmb {
				break
			}
		}
		if !repoAmb && byRepo != "" {
			return byRepo
		}
	}
	if sc := strings.TrimSpace(iss.SourceConnector); sc != "" {
		var byConn string
		connAmb := false
		for _, ws := range allWS {
			for _, c := range s.WorkspaceConnectors(ws, zone.Secure) {
				if c.Name == sc {
					if byConn != "" && byConn != ws.ID {
						connAmb = true
						break
					}
					byConn = ws.ID
					break
				}
			}
			if connAmb {
				break
			}
		}
		if !connAmb && byConn != "" {
			return byConn
		}
	}
	return ""
}
