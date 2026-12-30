package port

import (
	"context"
	"encoding/json"

	"github.com/sayaya1090/nerv/internal/core/capability"
)

// PackageScopes keeps installation independent of execution and ownership.
// A node-only binding never receives a workspace selector.
type PackageScopes struct {
	Installation string `json:"installation"`
	Execution    string `json:"execution"`
	Settings     string `json:"settings"`
	Data         string `json:"data"`
}

// BuiltinPackage binds trusted compiled code, never paths to load from a client.
// Read receives only the authenticated scope. It must be read-only.
type BuiltinPackage struct {
	LegacyRoutes    []string
	Operation       PackageOperation
	ProjectSettings func(capability.Descriptor, int, FeatureSettings) (FeatureSettings, error)
	Provider        string // bound by the host, never taken from request parameters
	Managed         bool   // explicit lifecycle management, independent of legacy host grants
	Feature         capability.Descriptor
	CommandPath     string
	Route           string
	Scopes          PackageScopes
	DataVersion     int
	FallbackTitle   string
	BundleVersion   string
	BundleJS        string
	Read            func(context.Context, FeatureScope) (json.RawMessage, error)
}

// PackageOperation identifies a protected domain operation, independent of
// package IDs and HTTP routes.
type PackageOperation string

// OperationStore is implemented by node policy stores. Workspace-only
// settings adapters cannot read the reserved policy scope.
type OperationStore interface {
	ManagedOperations(context.Context, string) (map[PackageOperation]bool, error)
}

const PackagePolicyScope = "@package-policy"

const (
	RepositoryAccess PackageOperation = "repository.access"
	ConnectorAccess  PackageOperation = "connector.access"
	ReleaseExecution PackageOperation = "release.execute"
	StageExecution   PackageOperation = "stage.execute"
)

// WorkspaceModule binds an existing feature's storage to a managed runtime.
// Legacy routes remain owned after removal, including when no grant is live.
func WorkspaceModule(id, bundle string, schema int, routes ...string) BuiltinPackage {
	const version = "1.0.0"
	return BuiltinPackage{
		Managed: true, Provider: "builtin", LegacyRoutes: routes,
		Feature: capability.Descriptor{ID: id, StepID: id, Version: version, ContractVersion: capability.ContractVersion,
			Group: "software", LaterPath: "/settings", Modes: []string{capability.Workspace}, Permissions: []string{"workspace.read"},
			Provides: []capability.Ref{{Capability: id + ".view", Version: version}}, ConfigSchema: capability.Schema{Type: "object"},
			ExtensionPoints: []string{"route", "menu"}, UIExtensionIDs: []string{"pkg." + id + ".view"},
			I18n: capability.I18n{Title: id + ".title", Summary: id + ".summary", On: id + ".on", Off: id + ".off", Short: id + ".short", What: id + ".what", Define: id + ".define", Workflow: id + ".workflow"}},
		Scopes: PackageScopes{Installation: "node", Execution: "workspace", Settings: "workspace", Data: "workspace"},
		Route:  "/plugins/" + id, DataVersion: schema, BundleVersion: version, BundleJS: bundle,
	}
}

// ProjectSettings imports a compatible profile in memory only. Original
// revisions, dormant profiles and the domain ledger stay owned by the store.
func ProjectSettings(d capability.Descriptor, schema int, old FeatureSettings) (FeatureSettings, error) {
	if old.Version != "" && old.Version != d.Version || old.DataVersion != 0 && old.DataVersion != schema || old.CommandPath != "" || !d.ValidOptions(old.Selection.Options) {
		return FeatureSettings{}, ErrSettingsUnavailable
	}
	old.Version = d.Version
	old.DataVersion = schema
	old.Selection.Enabled = true
	return old, nil
}
