package features

import (
	bundles "github.com/sayaya1090/nerv/clients/web/ui/packages"
	"github.com/sayaya1090/nerv/internal/adapter/features/connector"
	c "github.com/sayaya1090/nerv/internal/core/capability"
	"github.com/sayaya1090/nerv/internal/port"
)

func init() {
	linked = append(linked, module{order: 30,
		build: func(m ReadModels) port.BuiltinPackage {
			return connector.Package(m.FeatureInventory, bundles.Connector)
		},
		setup: func() c.Descriptor {
			d := onboarding(30, "connector", "automation", "/settings", "connector.configure", "", c.Initial, c.Workspace)
			d.Policy = connector.Policy{}
			return d
		},
	})
}
