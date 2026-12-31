package app

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func (s *Service) mcpWorkspaceOverview(ctx context.Context, st archetype.Seat) (any, error) {
	z := st.Zone
	seatsMap, err := s.ListSeats(ctx, z)
	if err != nil {
		return nil, err
	}
	type seatSummary struct {
		DisplayName    string `json:"display_name"`
		SeatID         string `json:"seat_id"`
		ArchetypeID    string `json:"archetype_id,omitempty"`
		Zone           string `json:"zone"`
		Delegate       string `json:"delegate,omitempty"`
		Model          string `json:"model,omitempty"`
		RepoID         string `json:"repo_id,omitempty"`
		Responsibility string `json:"responsibility,omitempty"`
	}
	wsScope, _, scoped := s.mcpScopedWorkspace(ctx)
	seats := make([]seatSummary, 0, len(seatsMap))
	for _, seat := range seatsMap {
		if scoped && !slices.Contains(wsScope.Seats, seat.SeatID) {
			continue
		}
		seats = append(seats, seatSummary{
			SeatID:         seat.SeatID,
			DisplayName:    seat.DisplayName,
			ArchetypeID:    string(seat.ArchetypeID),
			Zone:           string(seat.Zone),
			Delegate:       seat.Delegate,
			Model:          seat.Model,
			RepoID:         seat.RepoID,
			Responsibility: seat.Responsibility,
		})
	}
	slices.SortFunc(seats, func(a, b seatSummary) int { return strings.Compare(a.SeatID, b.SeatID) })

	projects := s.ListProjects(z)
	type targetSummary struct {
		ProjectID     string `json:"project_id"`
		Name          string `json:"name"`
		WorkspaceID   string `json:"workspace_id,omitempty"`
		TargetRepoID  string `json:"target_repo_id,omitempty"`
		DefaultBranch string `json:"default_branch,omitempty"`
		Environment   string `json:"default_environment,omitempty"`
		Description   string `json:"description,omitempty"`
		DefaultSeat   string `json:"default_planner_seat,omitempty"`
		CIConnector   string `json:"ci_connector,omitempty"`
	}
	targets := make([]targetSummary, 0, len(projects))
	for _, p := range projects {
		if scoped && p.WorkspaceID != wsScope.ID {
			continue
		}
		targets = append(targets, targetSummary{
			ProjectID:     p.ProjectID,
			Name:          p.Name,
			WorkspaceID:   p.WorkspaceID,
			TargetRepoID:  p.RepoID,
			DefaultBranch: p.DefaultBranch,
			Environment:   string(p.DefaultEnvironment),
			Description:   p.Description,
			DefaultSeat:   p.DefaultPlannerSeat,
			CIConnector:   p.CIConnector,
		})
	}

	connectorsRaw, _ := s.ListConnectors(z)
	if scoped {
		connectorsRaw = s.WorkspaceConnectors(wsScope, z)
	}
	type connectorSummary struct {
		Name        string `json:"name"`
		Provider    string `json:"provider"`
		Target      string `json:"target,omitempty"`
		CIStatus    bool   `json:"ci_status,omitempty"`
		CanDispatch bool   `json:"can_dispatch,omitempty"`
	}
	connectors := make([]connectorSummary, 0, len(connectorsRaw))
	for _, c := range connectorsRaw {
		connectors = append(connectors, connectorSummary{
			Name:        c.Name,
			Provider:    c.Provider,
			Target:      c.Target,
			CIStatus:    c.CIStatus,
			CanDispatch: c.CanDispatch,
		})
	}

	roles, _ := s.displayTeamRoles(z, seatsMap)
	workspaces := s.Workspaces()
	repos := s.ConfiguredRepoIDs(z)
	if scoped {
		workspaces = []workspace.Workspace{wsScope}
		repos = slices.Clone(wsScope.Repositories)
		roles = TeamRoles{}
	}

	projectCatalog := map[string]map[string]workspace.Project{}
	if z == zone.Secure {
		for _, ws := range workspaces {
			projectCatalog[ws.ID] = ws.Projects
		}
	}
	return map[string]any{
		"projects_by_workspace": projectCatalog,
		"zone":                  string(z),
		"current_seat_id":       st.SeatID,
		"deployment_tier":       s.DeploymentTier(),
		"workspaces":            workspaces,
		"repositories":          repos,
		"connectors":            connectors,
		"deployment_targets":    targets,
		"seats":                 seats,
		"team_roles":            roles,
	}, nil
}

func (s *Service) mcpRuntimeOverview(ctx context.Context, st archetype.Seat, args json.RawMessage) (any, error) {
	var a struct {
		Section string `json:"section"`
	}
	if len(args) > 0 {
		_ = json.Unmarshal(args, &a)
	}
	sec := strings.ToLower(strings.TrimSpace(a.Section))
	if sec == "" {
		sec = "all"
	}
	z := st.Zone
	wsScope, _, scoped := s.mcpScopedWorkspace(ctx)
	out := map[string]any{
		"zone":    string(z),
		"section": sec,
	}
	if scoped {
		out["workspace_id"] = wsScope.ID
	}
	want := func(name string) bool { return sec == "all" || sec == name }
	if want("runs") {
		runs := s.ListActiveRuns(z)
		if scoped {
			var filtered []ActiveRunInfo
			for _, run := range runs {
				if !slices.Contains(wsScope.Seats, run.SeatID) {
					continue
				}
				cid := strings.TrimSpace(run.CaseID)
				if cid == "" {
					continue
				}
				c, lErr := s.LoadCase(ctx, cid)
				if lErr != nil || c == nil || c.WorkspaceID != wsScope.ID {
					continue
				}
				filtered = append(filtered, run)
			}
			runs = filtered
		}
		out["active_runs"] = runs
		if !scoped {
			if fleet, err := s.ListDelegateStatuses(ctx, z); err == nil {
				out["delegates"] = fleet
			}
		}
	}
	if want("scheduler") && !scoped {
		out["scheduler"] = s.SchedulerStatus(z)
	}
	if want("cost") && !scoped {
		if usage, err := s.ComputeUsageProjection(ctx, z); err == nil {
			out["usage"] = usage
		}
	}
	if want("vaults") && !scoped {
		out["vaults"] = s.ListVaults(z)
	}
	if want("doctor") && z == zone.Secure && !scoped {
		out["doctor"] = s.RunDoctor(ctx, string(s.DeploymentTier()), "", nil, nil)
	}
	return out, nil
}
