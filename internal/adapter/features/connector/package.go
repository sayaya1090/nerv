package connector

import (
	"context"
	"encoding/json"

	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func Package(inventory func(string) port.FeatureInventory, bundle string) port.BuiltinPackage {
	p := port.WorkspaceModule("connector", bundle, 1, "/api/connectors", "/api/workspace/sync-issues", "/api/cases/{caseID}/sync-issues")
	p.Feature.Policy = Policy{}
	p.Operation = port.ConnectorAccess
	p.ProjectSettings = port.ProjectSettings
	p.Read = func(ctx context.Context, scope port.FeatureScope) (json.RawMessage, error) {
		if scope.Zone != zone.Secure || scope.Workspace == "" {
			return nil, port.ErrSettingsUnavailable
		}
		rows := []map[string]string{}
		for _, conn := range inventory(scope.Workspace).Connections {
			rows = append(rows, map[string]string{"name": conn.Name, "scope": scope.Workspace})
		}
		return json.Marshal(map[string]any{"workspace_id": scope.Workspace, "connectors": rows})
	}
	return p
}
