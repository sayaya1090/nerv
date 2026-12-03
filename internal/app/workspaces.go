package app

import (
	"context"
	"errors"
	"maps"
	"slices"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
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
}

func (s *Service) validateReleaseWorkspace(ctx context.Context, rel delivery.Release) error {
	if rel.WorkspaceID == "" {
		return nil
	}
	ws, ok := s.Workspace(rel.WorkspaceID)
	if !ok || rel.TargetRepoID != "" && !slices.Contains(ws.Repositories, rel.TargetRepoID) {
		return errors.New("release repository outside workspace")
	}
	caseIDs := append(slices.Clone(rel.IncludedCases), rel.Deployment.DeployCaseID)
	if len(rel.IncludedIssue) > 0 {
		issues, err := s.ListIssues(ctx, rel.Zone)
		if err != nil {
			return err
		}
		for _, id := range rel.IncludedIssue {
			issue, ok := issues[id]
			if !ok || issue.ActiveCaseID == "" {
				return errors.New("release issue outside workspace or zone")
			}
			caseIDs = append(caseIDs, issue.ActiveCaseID)
		}
	}
	for _, id := range caseIDs {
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

func (s *Service) HasWorkspaces() bool {
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	return len(s.workspaces) > 0
}
