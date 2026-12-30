// Package features supplies trusted built-in declarations to the composition root.
package features

import (
	"github.com/sayaya1090/nerv/internal/adapter/features/connector"
	"github.com/sayaya1090/nerv/internal/adapter/features/repository"
	"github.com/sayaya1090/nerv/internal/adapter/features/stages"
	c "github.com/sayaya1090/nerv/internal/core/capability"
)

// Builtins is the composition root shared by the CLI and web entry points.
// Keep the v1 wire order explicit even when another provider is omitted.
func Builtins() (*c.Registry, error) {
	repo := onboarding(10, "repo", "core_exec", "/settings", "repository.git", "", c.Initial, c.Workspace, c.Join)
	repo.Policy, repo.ResourceOnly = repository.Policy{}, true
	conn := onboarding(30, "connector", "automation", "/settings", "connector.configure", "", c.Initial, c.Workspace)
	conn.Policy = connector.Policy{}
	stage := onboarding(40, "stages", "automation", "/releases/stages", "stage.manage", "releases", c.Initial, c.Workspace)
	stages.Bind(&stage)
	r := new(c.Registry)
	_, err := r.RegisterBatch([]c.Descriptor{
		repo,
		onboarding(20, "seats", "core_exec", "/companions", "companion.manage", "seats", c.Initial, c.Workspace, c.Join),
		conn, stage,
		onboarding(50, "endpoint", "node_ext", "/settings", "endpoint.configure", "", c.Initial),
		onboarding(60, "vault", "node_ext", "/settings", "vault.manage", "", c.Initial),
	})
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
