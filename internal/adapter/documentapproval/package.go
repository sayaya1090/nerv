// Package documentapproval binds the v1 generic stage ledger to its console module.
package documentapproval

import (
	"context"
	_ "embed"
	"encoding/json"

	"github.com/sayaya1090/nerv/internal/core/capability"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/port"
)

const ID = "document-approval"
const Version = "1.0.0"

//go:embed bundle.mjs
var bundle string

func Package(list func(context.Context, string) ([]delivery.GenericStage, error)) port.BuiltinPackage {
	p := port.BuiltinPackage{
		Feature: capability.Descriptor{
			ID: ID, StepID: ID, Version: Version, ContractVersion: 1, Group: "documents", LaterPath: "/settings",
			Modes: []string{capability.Workspace}, Permissions: []string{"workspace.read", "stage.write"},
			Provides:     []capability.Ref{{Capability: "document.approval", Version: Version}},
			ConfigSchema: capability.Schema{Type: "object"}, ExtensionPoints: []string{"route", "menu"}, UIExtensionIDs: []string{"pkg." + ID + ".view"},
			I18n: capability.I18n{Title: ID + ".title", Summary: ID + ".summary", On: ID + ".on", Off: ID + ".off", Short: ID + ".short", What: ID + ".what", Define: ID + ".define", Workflow: ID + ".workflow"},
		},
		Route: "/plugins/" + ID, CommandPath: "/api/generic-stages",
		Scopes:      port.PackageScopes{Installation: "node", Execution: "workspace", Settings: "workspace", Data: "workspace"},
		DataVersion: 1, FallbackTitle: "Document approval", BundleVersion: Version, BundleJS: bundle,
	}
	if list != nil {
		p.Read = func(ctx context.Context, scope port.FeatureScope) (json.RawMessage, error) {
			rows, err := list(ctx, scope.Workspace)
			if err != nil {
				return nil, err
			}
			return json.Marshal(map[string]any{"contract_version": 1, "workspace_id": scope.Workspace, "stages": rows})
		}
	}
	return p
}
