package web

import (
	"maps"
	"slices"

	"github.com/sayaya1090/nerv/sdk/pluginmanifest"
)

// One immutable view per workspace and repository. Only the host supplies
// selections and grants. Package IDs never appear in a requirement.
type serviceNode struct {
	spec    *pluginmanifest.Services
	version string
	reason  string
	grant   ServiceGrant
	epoch   string
	pkg     registeredPackage
}

// Stable codes drive localization. Messages are safe fallbacks for unknown locales.
var serviceReasonMessages = map[string]string{
	"missing":     "No provider is installed for this interface.",
	"ambiguous":   "Select one of the approved providers.",
	"cycle":       "A required dependency would create a cycle.",
	"unsupported": "The requested version, operations or execution profile are unsupported.",
	"denied":      "Access is unavailable in this workspace or repository.",
}

type serviceCandidate struct {
	ID       string `json:"provider_id"`
	Display  string `json:"display_name"`
	Version  string `json:"version"`
	Major    int    `json:"major"`
	Approved bool   `json:"approved"`
	Reason   string `json:"reason_code,omitempty"`
	Message  string `json:"reason_message,omitempty"`
}
type serviceBinding struct {
	pluginmanifest.Requirement
	Provider     string             `json:"provider_id,omitempty"`
	Alternatives []serviceCandidate `json:"alternatives"`
	Reason       string             `json:"reason_code,omitempty"`
	Message      string             `json:"reason_message,omitempty"`
}
type serviceState struct {
	Active   bool             `json:"active"`
	Reason   string           `json:"reason_code,omitempty"`
	Message  string           `json:"reason_message,omitempty"`
	Bindings []serviceBinding `json:"bindings"`
}
type serviceImpact struct {
	Consumer    string   `json:"consumer_id"`
	Optional    bool     `json:"optional"`
	Operations  []string `json:"affected_operations"`
	Replacement string   `json:"replacement,omitempty"`
}
type serviceGraph map[string]serviceNode

func reaches(states map[string]serviceState, from, to string, seen map[string]bool) bool {
	if from == to {
		return true
	}
	if seen[from] {
		return false
	}
	seen[from] = true
	for _, b := range states[from].Bindings {
		if !b.Optional && b.Provider != "" && reaches(states, b.Provider, to, seen) {
			return true
		}
	}
	return false
}

func (g serviceGraph) bind(id string, req pluginmanifest.Requirement, ids []string, done map[string]serviceState) (serviceBinding, bool) {
	b := serviceBinding{Requirement: req, Alternatives: []serviceCandidate{}}
	var candidates []string
	pending := false
	for _, key := range ids {
		n := g[key]
		for _, o := range n.spec.Provides {
			if o.Name != req.Name {
				continue
			}
			alt := serviceCandidate{ID: key, Display: key, Version: n.version, Major: o.Major, Approved: n.reason == "", Reason: n.reason}
			switch {
			case n.reason != "":
			case o.Major < req.Min || o.Major > req.Max || slices.ContainsFunc(req.Operations, func(op string) bool { return !slices.Contains(o.Operations, op) }):
				alt.Reason = "unsupported"
			case slices.ContainsFunc(req.Operations, func(op string) bool { return !supportedOperation(req.Name, o.Major, op) }):
				alt.Reason = "unsupported"
			case n.grant.Connector == nil || slices.ContainsFunc(req.Operations, func(op string) bool {
				return !n.grant.Connector.Supports(req.Name, o.Major, op) || op == "issue.comment" && !n.grant.Connector.AllowsPublicPush()
			}):
				alt.Approved = false
				alt.Reason = "denied"
			case slices.ContainsFunc(req.Operations, func(op string) bool {
				return !slices.Contains(n.grant.Operations, req.Name+"/"+op) || !slices.Contains(g[id].grant.Operations, req.Name+"/"+op)
			}):
				alt.Approved = false
				alt.Reason = "denied"
			default:
				st, ok := done[key]
				if !ok {
					pending = true
					alt.Reason = "cycle"
				} else if !req.Optional && reaches(done, key, id, map[string]bool{}) {
					alt.Reason = "cycle"
				} else if !st.Active {
					alt.Reason = st.Reason
				} else {
					candidates = append(candidates, key)
				}
			}
			alt.Message = serviceReasonMessages[alt.Reason]
			b.Alternatives = append(b.Alternatives, alt)
		}
	}
	switch len(candidates) {
	case 0:
		b.Reason = "missing"
		for _, a := range b.Alternatives {
			b.Reason = a.Reason
			if b.Reason == "cycle" {
				break
			}
		}
	case 1:
		b.Provider = candidates[0]
	default:
		choice := g[id].grant.Select[req.Name]
		if slices.Contains(candidates, choice) {
			b.Provider = choice
		} else {
			b.Reason = "ambiguous"
		}
	}
	b.Message = serviceReasonMessages[b.Reason]
	return b, pending
}

// Resolve required edges bottom-up. A dependency cannot become eligible by
// depending on its own consumer. Optional edges never gate activation.
func (g serviceGraph) resolve() map[string]serviceState {
	ids := slices.Sorted(maps.Keys(g))
	done := map[string]serviceState{}
	for _, id := range ids {
		if reason := g[id].reason; reason != "" {
			done[id] = serviceState{Reason: reason}
		}
	}
	breakCycle := false
	for {
		before := len(done)
		for _, id := range ids {
			if _, ok := done[id]; ok {
				continue
			}
			reason := ""
			pending := false
			var bindings []serviceBinding
			for _, req := range g[id].spec.Requires {
				if req.Optional {
					continue
				}
				b, wait := g.bind(id, req, ids, done)
				bindings = append(bindings, b)
				if wait && (!breakCycle || b.Provider == "") {
					pending = true
					continue
				}
				if b.Reason != "" {
					reason = b.Reason
					break
				}
			}
			if !pending || reason != "" {
				done[id] = serviceState{Active: reason == "", Reason: reason, Bindings: bindings}
				if breakCycle {
					break
				}
			}
		}
		if len(done) == len(ids) || len(done) == before && breakCycle {
			break
		}
		breakCycle = len(done) == before
	}
	for _, id := range ids {
		if _, ok := done[id]; !ok {
			done[id] = serviceState{Reason: "cycle"}
		}
	}
	// A later eligible alternative can make an earlier automatic choice
	// ambiguous. Re-evaluate and propagate failures until stable.
	for {
		changed := false
		for _, id := range ids {
			st := done[id]
			st.Bindings = []serviceBinding{}
			for _, req := range g[id].spec.Requires {
				b, _ := g.bind(id, req, ids, done)
				st.Bindings = append(st.Bindings, b)
				if st.Active && !req.Optional && b.Reason != "" {
					st.Active = false
					st.Reason = b.Reason
					changed = true
				}
			}
			st.Message = serviceReasonMessages[st.Reason]
			done[id] = st
		}
		if !changed {
			return done
		}
	}
}

func (g serviceGraph) impact(id string, states map[string]serviceState) []serviceImpact {
	after := maps.Clone(g)
	delete(after, id)
	next := after.resolve()
	result := []serviceImpact{}
	for _, key := range slices.Sorted(maps.Keys(after)) {
		if !states[key].Active {
			continue
		}
		for i, b := range states[key].Bindings {
			replacement := next[key].Bindings[i].Provider
			if b.Provider != "" && b.Provider != replacement {
				result = append(result, serviceImpact{key, b.Optional, b.Operations, replacement})
			}
		}
	}
	return result
}
