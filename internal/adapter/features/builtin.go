// Package features supplies trusted built-in declarations to the composition root.
package features

import (
	"context"
	"slices"

	c "github.com/sayaya1090/nerv/internal/core/capability"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// ReadModels supplies only scoped projections and never the store or credentials.
type ReadModels interface {
	FeatureInventory(string) port.FeatureInventory
	ListProjects(zone.Zone) []delivery.Project
	ListReleases(context.Context, zone.Zone) (map[string]delivery.Release, error)
}

// Each linked assembly unit contributes a factory and, where applicable,
// an onboarding descriptor. Keep the v1 order independent of file order.
type module struct {
	order int
	build func(ReadModels) port.BuiltinPackage
	setup func() c.Descriptor
}

var linked []module

func ModuleFactories() []func(ReadModels) port.BuiltinPackage {
	modules := slices.Clone(linked)
	slices.SortFunc(modules, func(a, b module) int { return a.order - b.order })
	var factories []func(ReadModels) port.BuiltinPackage
	for _, m := range modules {
		factories = append(factories, m.build)
	}
	return factories
}

// Builtins is the composition root shared by the CLI and web entry points.
func Builtins() (*c.Registry, error) {
	ds := []c.Descriptor{
		onboarding(20, "seats", "core_exec", "/companions", "companion.manage", "seats", c.Initial, c.Workspace, c.Join),
		onboarding(50, "endpoint", "node_ext", "/settings", "endpoint.configure", "", c.Initial),
		onboarding(60, "vault", "node_ext", "/settings", "vault.manage", "", c.Initial),
	}
	for _, m := range linked {
		if m.setup != nil {
			ds = append(ds, m.setup())
		}
	}
	slices.SortFunc(ds, func(a, b c.Descriptor) int { return a.Order - b.Order })
	r := new(c.Registry)
	_, err := r.RegisterBatch(ds)
	if err != nil {
		return nil, err
	}
	return r, nil
}

func onboarding(order int, id, group, path, provides, ui string, modes ...string) c.Descriptor {
	sec, mod := "setup.sec."+id+".", "setup.mod."+id+"."
	d := c.Descriptor{ID: id, StepID: id, ContractVersion: c.ContractVersion, Version: "1.0.0", Order: order,
		Group: group, LaterPath: path, Modes: modes, ExtensionPoints: []string{"onboarding"},
		Provides: []c.Ref{{Capability: provides, Version: "1.0.0"}}, ConfigSchema: c.Schema{Type: "object"},
		I18n: c.I18n{Title: sec + "title", Summary: mod + "summary", On: mod + "whenOn", Off: mod + "whenOff", Short: "setup.wizard.step." + id, What: sec + "what", Define: sec + "define", Workflow: sec + "workflow"}}
	if ui != "" {
		d.UIExtensionIDs = []string{ui}
	}
	return d
}
