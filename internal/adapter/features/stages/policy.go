package stages

import (
	"maps"
	"slices"

	c "github.com/sayaya1090/nerv/internal/core/capability"
	"github.com/sayaya1090/nerv/internal/port"
)

type Policy struct{}

func (Policy) Normalize(next, previous c.Selection, bound bool) (c.Selection, string) {
	if next.Options == nil {
		next.Options = map[string]string{}
	}
	if next.Options["stage_kind"] != "generic" {
		next.Options["stage_kind"] = "software"
	} else if len(next.Options) != 1 || len(next.Providers) > 0 || bound || previous.Enabled && previous.Options["stage_kind"] != "generic" {
		return next, "stage_kind"
	}
	return next, ""
}

func (Policy) Resources(in port.FeatureInventory) port.FeatureResources {
	targets := map[string]bool{}
	for _, id := range in.Targets {
		targets["repo:"+id] = true
	}
	if len(targets) == 0 {
		return port.FeatureResources{}
	}
	return port.FeatureResources{
		Current:  c.Selection{Enabled: true, Options: map[string]string{"stage_kind": "software"}},
		Bindings: map[string][]string{"repository.git": slices.Sorted(maps.Keys(targets))},
	}
}

func (Policy) CheckTarget(snap c.Snapshot) bool {
	return c.Resolve(snap, map[string]c.Selection{"stages": {Enabled: true}}).Valid()
}

func (Policy) CheckGeneric(snap c.Snapshot) bool {
	return c.Resolve(snap, map[string]c.Selection{"stages": {Enabled: true, Options: map[string]string{"stage_kind": "generic"}}}).Valid()
}

func Bind(d *c.Descriptor) {
	d.Policy = Policy{}
	d.ConditionalRequires = []c.Conditional{
		{Field: "stage_kind", Equals: "software", Requires: []c.Ref{{Capability: "repository.git", Version: "^1.0.0"}}},
		{Field: "pr_automation", Equals: "enabled", Requires: []c.Ref{{Capability: "source_host.pull_request", Version: "^1.0.0"}, {Capability: "pull_request.manage", Version: "^1.0.0"}}},
		{Field: "ci_gate", Equals: "enabled", Requires: []c.Ref{{Capability: "ci.checks", Version: "^1.0.0"}}},
	}
}

func (Policy) ValidOptions(options map[string]string) bool {
	for key, val := range options {
		if !(key == "stage_kind" && (val == "software" || val == "generic") || (key == "ci_gate" || key == "pr_automation") && (val == "enabled" || val == "disabled")) {
			return false
		}
	}
	return true
}
