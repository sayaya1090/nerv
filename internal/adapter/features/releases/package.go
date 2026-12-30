package releases

import (
	"context"
	"encoding/json"
	"maps"
	"slices"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func Package(list func(context.Context, zone.Zone) (map[string]delivery.Release, error), bundle string) port.BuiltinPackage {
	p := port.WorkspaceModule("releases", bundle, 1, "/api/releases", "/api/cases/{caseID}/release-options")
	p.Operation = port.ReleaseExecution
	p.ProjectSettings = port.ProjectSettings
	p.Read = func(ctx context.Context, scope port.FeatureScope) (json.RawMessage, error) {
		if scope.Zone != zone.Secure || scope.Workspace == "" {
			return nil, port.ErrSettingsUnavailable
		}
		rows := []map[string]string{}
		releases, err := list(ctx, scope.Zone)
		if err != nil {
			return nil, err
		}
		for _, id := range slices.Sorted(maps.Keys(releases)) {
			r := releases[id]
			if r.Zone == scope.Zone && r.WorkspaceID == scope.Workspace {
				rows = append(rows, map[string]string{"release_id": r.ReleaseID, "version": r.Version, "state": string(r.State), "stage": r.ProjectID})
			}
		}
		return json.Marshal(map[string]any{"workspace_id": scope.Workspace, "releases": rows})
	}
	return p
}
