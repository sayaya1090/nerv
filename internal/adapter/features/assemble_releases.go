package features

import (
	bundles "github.com/sayaya1090/nerv/clients/web/ui/packages"
	"github.com/sayaya1090/nerv/internal/adapter/features/releases"
	"github.com/sayaya1090/nerv/internal/port"
)

func init() {
	linked = append(linked, module{order: 45,
		build: func(m ReadModels) port.BuiltinPackage { return releases.Package(m.ListReleases, bundles.Releases) },
	})
}
