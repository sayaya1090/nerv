package connector

import (
	c "github.com/sayaya1090/nerv/internal/core/capability"
	"github.com/sayaya1090/nerv/internal/port"
)

type Policy struct{}

func (Policy) ValidOptions(v map[string]string) bool { return len(v) == 0 }

func (Policy) Normalize(v, _ c.Selection, _ bool) (c.Selection, string) { return v, "" }

func (Policy) Resources(in port.FeatureInventory) port.FeatureResources {
	out := port.FeatureResources{Instances: map[string][]c.Ref{}}
	for _, conn := range in.Connections {
		id := "connector:" + conn.Name
		if conn.CI {
			out.Instances[id] = append(out.Instances[id], c.Ref{Capability: "ci.checks", Version: "1.0.0"})
		}
		if conn.PullRequests {
			out.Instances[id] = append(out.Instances[id], c.Ref{Capability: "source_host.pull_request", Version: "1.0.0"})
		}
	}
	out.Current.Enabled = len(out.Instances) > 0
	return out
}
