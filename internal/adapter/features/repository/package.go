package repository

import (
	"context"
	"encoding/json"

	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func Package(inventory func(string) port.FeatureInventory, bundle string) port.BuiltinPackage {
	p := port.WorkspaceModule("repo", bundle, 1, "/api/telemetry/org-coupling", "/api/telemetry/org-impact")
	p.Feature.Policy = Policy{}
	p.Operation = port.RepositoryAccess
	p.ProjectSettings = port.ProjectSettings
	p.Read = func(ctx context.Context, scope port.FeatureScope) (json.RawMessage, error) {
		if scope.Zone != zone.Secure || scope.Workspace == "" {
			return nil, port.ErrSettingsUnavailable
		}
		rows := []map[string]string{}
		for _, id := range inventory(scope.Workspace).Repositories {
			rows = append(rows, map[string]string{"id": id})
		}
		return json.Marshal(map[string]any{"workspace_id": scope.Workspace, "repositories": rows})
	}
	return p
}
