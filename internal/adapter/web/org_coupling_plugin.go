package web

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
	"github.com/sayaya1090/nerv/sdk/pluginmanifest"
)

func (p registeredPackage) providesCoupling() bool {
	return p.external != nil && slices.Contains(p.external.manifest.Permissions, pluginmanifest.CouplingRead)
}
func (s *Server) couplingProvider(r *http.Request, scope port.FeatureScope) (registeredPackage, string) {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	for id, p := range s.packages {
		if p.providesCoupling() {
			return s.packageAccessLocked(r, scope, id)
		}
	}
	return registeredPackage{}, ""
}

var errAnalysis = errors.New("coupling analysis unavailable")

type couplingProjection struct {
	V       int     `json:"v"`
	Domains [][]int `json:"domains"`
}
type couplingResult struct {
	V     int `json:"v"`
	Pairs []struct {
		A     *int     `json:"a"`
		B     *int     `json:"b"`
		Cases []*int   `json:"cases"`
		AB    *float64 `json:"ab"`
		BA    *float64 `json:"ba"`
	} `json:"pairs"`
}

// Only the host knows which case and repository each ordinal represents.
func projectCoupling(domains []app.OrgDomainSummary) (couplingProjection, []string) {
	ids := map[string]bool{}
	for _, d := range domains {
		for _, id := range d.CaseRefs {
			ids[id] = true
		}
	}
	refs := make([]string, 0, len(ids))
	for id := range ids {
		refs = append(refs, id)
	}
	slices.Sort(refs)
	p := couplingProjection{1, make([][]int, len(domains))}
	for i, d := range domains {
		for _, id := range d.CaseRefs {
			n, _ := slices.BinarySearch(refs, id)
			p.Domains[i] = append(p.Domains[i], n)
		}
	}
	return p, refs
}

// The sum of choose(degree,2) is the required number of distinct witnesses.
// This catches omitted pairs without building another co-change matrix.
func decodeCoupling(raw []byte, domains []app.OrgDomainSummary, input couplingProjection, refs []string) ([]app.OrgCouplingPair, error) {
	var out couplingResult
	if json.Unmarshal(raw, &out) != nil || out.V != 1 || out.Pairs == nil {
		return nil, errAnalysis
	}
	degrees := make([]int, len(refs))
	expected := 0
	for _, cases := range input.Domains {
		for _, id := range cases {
			expected += degrees[id]
			degrees[id]++
		}
	}
	pairs := make([]app.OrgCouplingPair, 0, len(out.Pairs))
	seen := map[[2]int]bool{}
	for _, p := range out.Pairs {
		if p.A == nil || p.B == nil || p.AB == nil || p.BA == nil || len(p.Cases) == 0 {
			return nil, errAnalysis
		}
		a, b := *p.A, *p.B
		key := [2]int{a, b}
		if a < 0 || a >= b || b >= len(domains) || seen[key] {
			return nil, errAnalysis
		}
		seen[key] = true
		na, nb, n := len(input.Domains[a]), len(input.Domains[b]), len(p.Cases)
		if n > na || n > nb || *p.AB != float64(n)/float64(na) || *p.BA != float64(n)/float64(nb) {
			return nil, errAnalysis
		}
		cases := make([]string, 0, n)
		for i, index := range p.Cases {
			if index == nil {
				return nil, errAnalysis
			}
			id := *index
			_, left := slices.BinarySearch(input.Domains[a], id)
			_, right := slices.BinarySearch(input.Domains[b], id)
			if !left || !right || i > 0 && id <= *p.Cases[i-1] {
				return nil, errAnalysis
			}
			cases = append(cases, refs[id])
		}
		expected -= n
		pairs = append(pairs, app.OrgCouplingPair{FromDomain: domains[a].DomainID, ToDomain: domains[b].DomainID, FromCount: na, ToCount: nb, CoChangeCount: n, FromToRatio: p.AB, ToFromRatio: p.BA, CaseRefs: cases})
	}
	if expected != 0 {
		return nil, errAnalysis
	}
	// Order is part of the provider contract. Reject malformed output instead of repairing it.
	if !slices.IsSortedFunc(pairs, func(a, b app.OrgCouplingPair) int {
		if a.CoChangeCount != b.CoChangeCount {
			return b.CoChangeCount - a.CoChangeCount
		}
		if n := strings.Compare(a.FromDomain, b.FromDomain); n != 0 {
			return n
		}
		return strings.Compare(a.ToDomain, b.ToDomain)
	}) {
		return nil, errAnalysis
	}
	return pairs, nil
}

func couplingError(w http.ResponseWriter, err error) bool {
	switch {
	case errors.Is(err, app.ErrCapabilityDenied):
		writeJSONError(w, 403, "coupling access denied")
	case errors.Is(err, errAnalysis):
		writeJSONError(w, 503, errAnalysis.Error())
	default:
		return false
	}
	return true
}

func (s *Server) couplingForRequest(w http.ResponseWriter, r *http.Request, z zone.Zone, ws string) (app.OrgPairAnalyzer, func() bool) {
	if z != zone.Secure || ws == "" {
		couplingError(w, app.ErrCapabilityDenied)
		return nil, nil
	}
	scope := port.FeatureScope{Node: s.settingsNode(), Zone: z, Workspace: ws}
	p, rev := s.couplingProvider(r, scope)
	if rev == "" || p.external == nil || !s.executionAllowed(z, ws, port.RepositoryAccess) {
		couplingError(w, app.ErrCapabilityDenied)
		return nil, nil
	}
	// Diagnosis can run a judge after analysis. Recheck before returning its result.
	return s.couplingAnalyzer(r, scope, p, rev), func() bool {
		current, revision := s.packageAccess(r, scope, p.descriptor.ID)
		if current.external != p.external || revision != rev || !s.executionAllowed(z, ws, port.RepositoryAccess) {
			couplingError(w, app.ErrCapabilityDenied)
			return false
		}
		return true
	}
}

func (s *Server) couplingAnalyzer(r *http.Request, scope port.FeatureScope, p registeredPackage, rev string) app.OrgPairAnalyzer {
	return func(ctx context.Context, domains []app.OrgDomainSummary) ([]app.OrgCouplingPair, error) {
		sorted := slices.Clone(domains)
		slices.SortFunc(sorted, func(a, b app.OrgDomainSummary) int { return strings.Compare(a.DomainID, b.DomainID) })
		projection, refs := projectCoupling(sorted)
		if !s.executionAllowed(scope.Zone, scope.Workspace, port.RepositoryAccess) {
			return nil, app.ErrCapabilityDenied
		}
		data, status, _ := s.runExternal(r.WithContext(ctx), scope, p, rev, "read", projection)
		defer func() {
			log.Printf("analysis plugin=%s version=%s workspace=%q status=%d", p.descriptor.ID, p.descriptor.Version, scope.Workspace, status)
		}()
		if status == 403 {
			return nil, app.ErrCapabilityDenied
		}
		if status != 200 {
			return nil, errAnalysis
		}
		pairs, err := decodeCoupling(data, sorted, projection, refs)
		if err != nil {
			status = 503
		}
		if _, current := s.packageAccess(r, scope, p.descriptor.ID); current != rev || ctx.Err() != nil || !s.executionAllowed(scope.Zone, scope.Workspace, port.RepositoryAccess) {
			status = 403
			return nil, app.ErrCapabilityDenied
		}
		return pairs, err
	}
}

func (s *Server) serveCouplingFrameData(w http.ResponseWriter, r *http.Request, scope port.FeatureScope, p registeredPackage, rev string) {
	if !s.executionAllowed(scope.Zone, scope.Workspace, port.RepositoryAccess) {
		couplingError(w, app.ErrCapabilityDenied)
		return
	}
	snap, err := s.svc.ComputeOrgCoupling(r.Context(), app.OrgCouplingQuery{Zone: scope.Zone, WorkspaceID: scope.Workspace, Analyze: s.couplingAnalyzer(r, scope, p, rev)})
	if err != nil {
		if !couplingError(w, err) {
			writeJSONError(w, 503, errAnalysis.Error())
		}
		return
	}
	domains := make([]map[string]any, 0, len(snap.Domains))
	for _, d := range snap.Domains {
		domains = append(domains, map[string]any{"domain_id": d.DomainID, "case_count": d.CaseCount})
	}
	for i := range snap.CouplingPairs {
		snap.CouplingPairs[i].CaseRefs = nil
	}
	writeNoStoreJSON(w, 200, map[string]any{"aggregation_version": snap.AggregationVersion, "confirmed_case_samples": snap.ConfirmedCaseSamples, "domains": domains, "coupling_pairs": snap.CouplingPairs})
}
