package port

import (
	"github.com/sayaya1090/nerv/internal/core/capability"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/workspace"
)

// FeatureInventory contains only facts authorized for the current workspace.
// No credentials, paths, store handles or service references cross this port.
type FeatureInventory struct {
	Repositories []string
	Connections  []ConnectionFacts
	Targets      []string
}
type ConnectionFacts struct {
	Name             string
	CI, PullRequests bool
}
type FeatureResources struct {
	Current   capability.Selection
	Instances map[string][]capability.Ref
	Bindings  map[string][]string
}
type ResourcePolicy interface {
	Resources(FeatureInventory) FeatureResources
}

// StagePolicy is the optional release execution port. The host owns lookup,
// authorization and persistence. A missing binding cannot authorize a stage.
type StagePolicy interface {
	CheckTarget(capability.Snapshot) bool
	CheckGeneric(capability.Snapshot) bool
	CheckSettings(capability.Snapshot, map[string]FeatureSettings, delivery.Project, bool, bool) bool
	CheckCI(delivery.Project, workspace.Workspace, ExternalConnector) bool
	CheckGates(delivery.Project, workspace.Workspace, ExternalConnector, bool) bool
	Pinned(delivery.Release, string, delivery.Project) (delivery.Project, bool, bool)
}

func InspectConnection(conn ExternalConnector) ConnectionFacts {
	_, ci := conn.(CIStatusProvider)
	ops, host := conn.(GitHubOperations)
	return ConnectionFacts{Name: conn.Name(), CI: ci, PullRequests: host && ops.AllowsPublicPush()}
}
