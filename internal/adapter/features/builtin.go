// Package features supplies trusted built-in declarations to the composition root.
package features

import (
	"github.com/sayaya1090/nerv/internal/adapter/features/connector"
	"github.com/sayaya1090/nerv/internal/adapter/features/repository"
	"github.com/sayaya1090/nerv/internal/adapter/features/stages"
	c "github.com/sayaya1090/nerv/internal/core/capability"
)

func Builtins() (*c.Registry, error) {
	r := new(c.Registry)
	for i, b := range []struct {
		id, group, path, provides, ui string
		modes                         []string
	}{
		{"repo", "core_exec", "/settings", "repository.git", "", []string{c.Initial, c.Workspace, c.Join}},
		{"seats", "core_exec", "/companions", "companion.manage", "seats", []string{c.Initial, c.Workspace, c.Join}},
		{"connector", "automation", "/settings", "connector.configure", "", []string{c.Initial, c.Workspace}},
		{"stages", "automation", "/releases/stages", "stage.manage", "releases", []string{c.Initial, c.Workspace}},
		{"endpoint", "node_ext", "/settings", "endpoint.configure", "", []string{c.Initial}},
		{"vault", "node_ext", "/settings", "vault.manage", "", []string{c.Initial}},
	} {
		id := b.id
		sec, mod := "setup.sec."+id+".", "setup.mod."+id+"."
		d := c.Descriptor{ID: id, StepID: id, ContractVersion: c.ContractVersion, Version: "1.0.0", Order: (i + 1) * 10,
			Group: b.group, LaterPath: b.path, Modes: b.modes, ExtensionPoints: []string{"onboarding"},
			Provides: []c.Ref{{Capability: b.provides, Version: "1.0.0"}}, ConfigSchema: c.Schema{Type: "object"},
			I18n: c.I18n{Title: sec + "title", Summary: mod + "summary", On: mod + "whenOn", Off: mod + "whenOff", Short: "setup.wizard.step." + id, What: sec + "what", Define: sec + "define", Workflow: sec + "workflow"}}
		if b.ui != "" {
			d.UIExtensionIDs = []string{b.ui}
		}
		switch id {
		case "repo":
			d.Policy = repository.Policy{}
			d.ResourceOnly = true
		case "connector":
			d.Policy = connector.Policy{}
		case "stages":
			stages.Bind(&d)
		}
		if err := r.Register(d); err != nil {
			return nil, err
		}
	}
	return r, nil
}
