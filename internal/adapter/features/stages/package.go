package stages

import (
	"context"
	"encoding/json"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func Package(list func(zone.Zone) []delivery.Project, bundle string) port.BuiltinPackage {
	p := port.WorkspaceModule("stages", bundle, 1, "/api/projects", "/api/workspace/projects")
	Bind(&p.Feature)
	p.Operation = port.StageExecution
	p.ProjectSettings = port.ProjectSettings
	p.Read = func(ctx context.Context, scope port.FeatureScope) (json.RawMessage, error) {
		if scope.Zone != zone.Secure || scope.Workspace == "" {
			return nil, port.ErrSettingsUnavailable
		}
		rows := []map[string]string{}
		for _, p := range list(scope.Zone) {
			if p.Zone == scope.Zone && p.WorkspaceID == scope.Workspace {
				rows = append(rows, map[string]string{"id": p.ProjectID, "name": p.Name, "kind": "software", "target": p.RepoID, "policy": p.PRUsage})
			}
		}
		return json.Marshal(map[string]any{"workspace_id": scope.Workspace, "stages": rows})
	}
	return p
}
