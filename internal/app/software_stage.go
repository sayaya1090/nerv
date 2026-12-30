package app

import (
	c "github.com/sayaya1090/nerv/internal/core/capability"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/port"
)

func CheckStageCI(registry *c.Registry, p delivery.Project, ws workspace.Workspace, conn port.ExternalConnector) error {
	policy, ok := stagePolicy(registry.Catalog(c.Workspace, nil))
	if !ok || !policy.CheckCI(p, ws, conn) {
		return ErrCapabilityDenied
	}
	return nil
}
