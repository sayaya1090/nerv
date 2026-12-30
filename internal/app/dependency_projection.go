package app

import (
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type DependencyStatus struct {
	Sync     string `json:"dependency_sync,omitempty"`
	Unlinked int    `json:"dependency_unlinked,omitempty"`
	Block    string `json:"dependency_reason,omitempty"`
}

func (v DependencyStatus) pending() int {
	n := v.Unlinked
	if v.Sync == "unknown" {
		n++
	}
	if v.Block == "cycle" {
		n++
	}
	return n
}

type dependencyProjection struct {
	manual, external, all dependencySet
	status                map[string]DependencyStatus
}

func (p dependencyProjection) sources(child, parent string) []string {
	var out []string
	if slices.Contains(p.manual[child], parent) {
		out = append(out, "manual")
	}
	if slices.Contains(p.external[child], parent) {
		out = append(out, "github")
	}
	return out
}

func (s *Service) projectDependencies(ctx context.Context, l dependencyLog, z zone.Zone, ws string, manual dependencySet) dependencyProjection {
	p := dependencyProjection{manual, dependencySet{}, maps.Clone(manual), map[string]DependencyStatus{}}
	if len(l.links) == 0 {
		return p
	}
	bindings := map[string]issueBinding{}
	parents := dependencySet{}
	allowed := map[string]bool{}
	if ws != "" {
		if w, ok := s.Workspace(ws); ok {
			for _, c := range s.WorkspaceConnectors(w, z) {
				allowed[c.Name] = true
			}
		}
	}
	for _, b := range l.links {
		if b.Case == "" {
			continue
		}
		conn, _ := s.connectorByName(b.Connector)
		_, supported := conn.(port.IssueDependencyReader)
		snap, known := l.snapshots[b.Key]
		st := p.status[b.Case]
		if b.Workspace != "" && b.Workspace != ws || !supported || conn.Zone() != z || !strings.EqualFold(conn.Target(), b.Repo) || ws != "" && !allowed[b.Connector] {
			st.Sync = "unknown"
			st.Block = "github_unknown"
			p.status[b.Case] = st
			continue
		}
		bindings[b.Key] = b
		if st.Sync == "" {
			st.Sync = "synced"
		}
		if !known || snap.Unknown {
			st.Sync = "unknown"
			st.Block = "github_unknown"
		}
		p.status[b.Case] = st
		parents[b.Key] = append(parents[b.Key], snap.Parents...)
	}
	// Both endpoints describe the same directed edge. Retain inverse
	// observations until the connector has also refreshed that side.
	for key, snap := range l.snapshots {
		for _, child := range snap.Children {
			if _, ok := bindings[child]; ok {
				parents[child] = append(parents[child], key)
			}
		}
	}
	inScope := map[string]bool{}
	scoped := func(id string) bool {
		if _, ok := inScope[id]; !ok {
			inScope[id] = s.scopedDependency(ctx, z, ws, id) != nil
		}
		return inScope[id]
	}
	for key, keys := range parents {
		child := bindings[key]
		slices.Sort(keys)
		for _, k := range slices.Compact(keys) {
			parent := bindings[k]
			st := p.status[child.Case]
			if parent.Case == "" || !scoped(parent.Case) || !scoped(child.Case) {
				st.Unlinked++
				if st.Block == "" {
					st.Block = "github_unlinked"
				}
				p.status[child.Case] = st
				continue
			}
			p.external[child.Case] = append(p.external[child.Case], parent.Case)
		}
	}
	// Sort before applying the cycle check so replay is independent of map order.
	for _, child := range slices.Sorted(maps.Keys(p.external)) {
		ps := p.external[child]
		slices.Sort(ps)
		for _, parent := range slices.Compact(ps) {
			if slices.Contains(p.all[child], parent) {
				continue
			}
			paths := p.all.walk([]string{parent})
			if _, cycle := paths[child]; cycle {
				for id := child; id != ""; id = paths[id] {
					st := p.status[id]
					st.Block = "cycle"
					p.status[id] = st
				}
				continue
			}
			p.all[child] = append(slices.Clone(p.all[child]), parent)
		}
	}
	return p
}
