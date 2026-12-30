package features

import (
	bundles "github.com/sayaya1090/nerv/clients/web/ui/packages"
	"github.com/sayaya1090/nerv/internal/adapter/features/repository"
	c "github.com/sayaya1090/nerv/internal/core/capability"
	"github.com/sayaya1090/nerv/internal/port"
)

func init() {
	linked = append(linked, module{order: 10,
		build: func(m ReadModels) port.BuiltinPackage {
			return repository.Package(m.FeatureInventory, bundles.Repository)
		},
		setup: func() c.Descriptor {
			d := onboarding(10, "repo", "core_exec", "/settings", "repository.git", "", c.Initial, c.Workspace, c.Join)
			d.Policy, d.ResourceOnly = repository.Policy{}, true
			return d
		},
	})
}
