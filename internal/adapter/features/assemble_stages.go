package features

import (
	bundles "github.com/sayaya1090/nerv/clients/web/ui/packages"
	"github.com/sayaya1090/nerv/internal/adapter/features/stages"
	c "github.com/sayaya1090/nerv/internal/core/capability"
	"github.com/sayaya1090/nerv/internal/port"
)

func init() {
	linked = append(linked, module{order: 40,
		build: func(m ReadModels) port.BuiltinPackage { return stages.Package(m.ListProjects, bundles.Stages) },
		setup: func() c.Descriptor {
			d := onboarding(40, "stages", "automation", "/releases/stages", "stage.manage", "releases", c.Initial, c.Workspace)
			stages.Bind(&d)
			return d
		},
	})
}
