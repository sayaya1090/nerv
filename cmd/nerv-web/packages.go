package main

import (
	"errors"
	"fmt"
	"strings"

	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// Each legacy flag belongs to one factory. Newly linked packages must not
// inherit a different package's startup grants.
type packageSource struct {
	build            func(*app.Service) port.BuiltinPackage
	legacyWorkspaces *string
}

type packageGrant struct {
	id          string
	workspace   string
	permissions []string
}

type packagePlan struct {
	packages []port.BuiltinPackage
	grants   []packageGrant
}

func composePackages(svc *app.Service, managed bool, sources []packageSource) (packagePlan, error) {
	var plan packagePlan
	if managed && len(sources) == 0 {
		return plan, errors.New("packages unavailable in minimal build")
	}
	for _, source := range sources {
		var selected string
		if source.legacyWorkspaces != nil {
			selected = *source.legacyWorkspaces
		}
		if !managed && selected == "" {
			continue
		}
		if managed && selected != "" {
			return packagePlan{}, errors.New("conflicting package installation modes")
		}
		p := source.build(svc)
		p.Managed = managed
		plan.packages = append(plan.packages, p)
		if managed {
			continue
		}
		for _, raw := range strings.Split(selected, ",") {
			ws := strings.TrimSpace(raw)
			if ws == "" {
				return packagePlan{}, errors.New("empty package workspace")
			}
			plan.grants = append(plan.grants, packageGrant{p.Feature.ID, ws, p.Feature.Permissions})
		}
	}
	return plan, nil
}

// Apply only after the server has validated and registered the entire batch.
func (p packagePlan) approve(node string, grant func(port.FeatureScope, string, ...string) error) error {
	for _, g := range p.grants {
		scope := port.FeatureScope{Node: node, Zone: zone.Secure, Workspace: g.workspace}
		if err := grant(scope, g.id, g.permissions...); err != nil {
			return fmt.Errorf("%s: %w", g.id, err)
		}
	}
	return nil
}
