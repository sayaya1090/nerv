package capability

import (
	"maps"
	"slices"
	"strings"
)

// Snapshot is assembled by the host for one authorized scope. Resources are
// existing usable instances, independent of onboarding selections.
type Snapshot struct {
	Features       []Descriptor
	Grants         map[string]bool
	Resources      map[string][]Ref
	ResourceOwners map[string]string
	// Bindings preserve distinct existing targets for a feature and ability.
	Bindings map[string]map[string][]string
	Current  map[string]Selection
	Revision string
}

type Selection struct {
	Enabled   bool              `json:"enabled"`
	Options   map[string]string `json:"options,omitempty"`
	Providers map[string]string `json:"providers,omitempty"`
}

type Issue struct {
	Code, Feature, Capability, Field string
	Path, Candidates                 []string
	Warning                          bool
}
type Resolution struct {
	Next     map[string]Selection
	Issues   []Issue
	Affected []string
}

func (r Resolution) Valid() bool {
	return !slices.ContainsFunc(r.Issues, func(i Issue) bool { return !i.Warning })
}

// Compatible compares numeric components without truncation or integer overflow.
func Compatible(actual, constraint string) bool {
	floor, caret := strings.CutPrefix(constraint, "^")
	if !version.MatchString(actual) || !version.MatchString(floor) {
		return false
	}
	if !caret || actual == floor {
		return actual == floor
	}
	a, b := strings.Split(actual, "."), strings.Split(floor, ".")
	locked := true
	for i := range a {
		if a[i] != b[i] {
			return !locked && (len(a[i]) > len(b[i]) || len(a[i]) == len(b[i]) && a[i] > b[i])
		}
		if b[i] != "0" {
			locked = false
		}
	}
	return true
}

type edge struct{ to, field, ability string }

// Resolve overlays explicit changes without mutating the snapshot. Even a
// unique provider is never enabled by discovery.
func Resolve(s Snapshot, changes map[string]Selection) Resolution {
	r := Resolution{Next: map[string]Selection{}}
	affected := map[string]bool{}
	for id, v := range s.Current {
		r.Next[id] = v
	}
	for id, v := range changes {
		// Omitted maps retain saved choices. An explicit empty map clears them.
		if v.Options == nil {
			v.Options = s.Current[id].Options
		}
		if v.Providers == nil {
			v.Providers = s.Current[id].Providers
		}
		r.Next[id] = v
		affected[id] = true
	}
	for id, v := range r.Next {
		v.Options = maps.Clone(v.Options)
		v.Providers = maps.Clone(v.Providers)
		r.Next[id] = v
	}
	defs := map[string]Descriptor{}
	for _, d := range s.Features {
		defs[d.ID] = d
	}
	ids := slices.Sorted(maps.Keys(r.Next))
	blocked := map[string]Issue{}
	edges := map[string][]edge{}
	report := func(i Issue) {
		r.Issues = append(r.Issues, i)
		affected[i.Feature] = true
		if !i.Warning && blocked[i.Feature].Code == "" {
			blocked[i.Feature] = i
		}
	}
	for _, id := range ids {
		d, ok := defs[id]
		if !ok {
			report(Issue{Feature: id, Code: "unregistered", Path: []string{id}})
			continue
		}
		if slices.ContainsFunc(d.Permissions, func(p string) bool { return !s.Grants[p] }) {
			report(Issue{Feature: id, Code: "missing_permission", Path: []string{id}})
		}
	}
	// Run feature policy before resolving any edges, so every consumer
	// observes the same normalized selections.
	for _, id := range ids {
		d, ok := defs[id]
		if !ok || d.Policy == nil || blocked[id].Code != "" {
			continue
		}
		next := r.Next[id]
		if !d.ValidOptions(next.Options) {
			report(Issue{Feature: id, Code: "invalid_option", Path: []string{id}})
			continue
		}
		if !next.Enabled {
			continue
		}
		prev := s.Current[id]
		prev.Options = maps.Clone(prev.Options)
		prev.Providers = maps.Clone(prev.Providers)
		next, field := d.Policy.Normalize(next, prev, len(s.Bindings[id]) > 0)
		if field != "" {
			report(Issue{Feature: id, Code: "conflict", Field: field, Path: []string{id, field}})
			continue
		}
		r.Next[id] = next
	}
	for _, id := range ids {
		sel := r.Next[id]
		if !sel.Enabled || blocked[id].Code != "" {
			continue
		}
		d := defs[id]
		for _, dep := range d.DependsOn {
			if _, ok := defs[dep]; !ok {
				report(Issue{Feature: id, Code: "unregistered", Path: []string{id, dep}})
			} else if !r.Next[dep].Enabled {
				report(Issue{Feature: id, Code: "disabled", Path: []string{id, dep}})
			} else {
				edges[id] = append(edges[id], edge{to: dep})
			}
		}
		needed := map[string]bool{}
		check := func(want Ref, field string, optional, conflict bool) {
			name := want.Capability
			if !conflict {
				needed[name] = true
			}
			providers := map[string]bool{}
			mismatch, disabled, denied := false, false, false
			add := func(pid string, refs []Ref, active, allowed bool) {
				for _, ref := range refs {
					if ref.Capability != name {
						continue
					}
					switch {
					case !allowed:
						denied = true
					case !active:
						disabled = true
					case !Compatible(ref.Version, want.Version):
						mismatch = true
					default:
						providers[pid] = true
					}
				}
			}
			for _, p := range s.Features {
				if p.ResourceOnly {
					continue
				}
				add(p.ID, p.Provides, r.Next[p.ID].Enabled, !slices.ContainsFunc(p.Permissions, func(g string) bool { return !s.Grants[g] }))
			}
			for pid, refs := range s.Resources {
				owner := s.ResourceOwners[pid]
				provider, ok := defs[owner]
				allowed := owner == "" || ok && !slices.ContainsFunc(provider.Permissions, func(g string) bool { return !s.Grants[g] })
				add(pid, refs, owner == "" || r.Next[owner].Enabled, allowed)
			}
			choices := slices.Sorted(maps.Keys(providers))
			issue := Issue{Feature: id, Capability: name, Field: field, Path: []string{id, name}, Candidates: choices, Warning: optional}
			pins := s.Bindings[id][name]
			if pin := sel.Providers[name]; pin != "" {
				// A new default does not migrate existing project bindings.
				if !slices.Contains(pins, pin) {
					pins = append(slices.Clone(pins), pin)
				}
			}
			switch {
			case conflict:
				if len(choices) == 0 {
					return
				}
				issue.Code = "conflict"
			case slices.ContainsFunc(pins, func(pin string) bool { return !providers[pin] }):
				issue.Code = "invalid_provider"
			case len(choices) == 0:
				issue.Code = "missing_capability"
				if mismatch {
					issue.Code = "incompatible_version"
				} else if denied {
					issue.Code = "missing_permission"
				} else if disabled {
					issue.Code = "disabled"
				}
			case len(pins) == 0 && len(choices) > 1:
				issue.Code = "provider_required"
			default:
				if len(pins) == 0 {
					pins = choices
				}
				for _, pin := range pins {
					if owner := s.ResourceOwners[pin]; owner != "" {
						pin = owner
					}
					if _, ok := defs[pin]; ok && !optional {
						edges[id] = append(edges[id], edge{pin, field, name})
					}
				}
				return
			}
			report(issue)
		}
		for _, ref := range d.Requires {
			check(ref, "", false, false)
		}
		for _, cond := range d.ConditionalRequires {
			if sel.Options[cond.Field] == cond.Equals {
				for _, ref := range cond.Requires {
					check(ref, cond.Field, false, false)
				}
			}
		}
		for _, ref := range d.Optional {
			if !needed[ref.Capability] {
				check(ref, "", true, false)
			}
		}
		for _, ref := range d.Conflicts {
			check(ref, "", false, true)
		}
		for _, name := range slices.Sorted(maps.Keys(sel.Providers)) {
			if !needed[name] || sel.Providers[name] == "" {
				report(Issue{Feature: id, Capability: name, Code: "invalid_provider", Path: []string{id, name}})
			}
		}
	}
	// Propagate failures and reverse impact over required edges only.
	done := map[string]bool{}
	var visit func(string, []string)
	visit = func(id string, stack []string) {
		if done[id] {
			return
		}
		if i := slices.Index(stack, id); i >= 0 {
			report(Issue{Feature: id, Code: "cycle", Path: append(slices.Clone(stack[i:]), id)})
			return
		}
		for _, e := range edges[id] {
			visit(e.to, append(stack, id))
			if affected[e.to] {
				affected[id] = true
			}
			if cause := blocked[e.to]; cause.Code != "" && blocked[id].Code == "" {
				report(Issue{Feature: id, Code: cause.Code, Capability: e.ability, Field: e.field, Path: append([]string{id}, cause.Path...)})
			}
		}
		done[id] = true
	}
	for _, id := range ids {
		visit(id, nil)
	}
	r.Affected = slices.Sorted(maps.Keys(affected))
	return r
}
