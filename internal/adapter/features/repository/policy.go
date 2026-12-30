package repository

import (
	c "github.com/sayaya1090/nerv/internal/core/capability"
	"github.com/sayaya1090/nerv/internal/port"
)

type Policy struct{}

func (Policy) ValidOptions(v map[string]string) bool { return len(v) == 0 }

func (Policy) Normalize(v, _ c.Selection, _ bool) (c.Selection, string) { return v, "" }

func (Policy) Resources(in port.FeatureInventory) port.FeatureResources {
	out := port.FeatureResources{Instances: map[string][]c.Ref{}}
	for _, id := range in.Repositories {
		out.Current.Enabled = true
		out.Instances["repo:"+id] = []c.Ref{{Capability: "repository.git", Version: "1.0.0"}}
	}
	return out
}
