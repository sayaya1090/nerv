package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/port"
	org "github.com/sayaya1090/nerv/sdk/organalysis"
)

// OrgAnalyzer is scoped to one authorized request. No ledger or configuration access.
type OrgAnalyzer func(context.Context, org.Request) (json.RawMessage, error)

var ErrOrgAnalysis = errors.New("organization analysis unavailable")

func analyzeOrg(ctx context.Context, fn OrgAnalyzer, in org.Request) (org.Result, error) {
	if fn == nil {
		return org.Result{}, ErrCapabilityDenied
	}
	raw, err := fn(ctx, in)
	if err != nil {
		return org.Result{}, err
	}
	return DecodeAnalysis(in, raw)
}

// A missing count or sample flag must never become a measured zero or false.
func hasAnalysisFields(raw []byte, kind string) bool {
	type counts struct {
		Total     *int `json:"total_cases"`
		Completed *int `json:"completed_cases"`
	}
	var fields struct {
		Impact    struct{ Before, After counts }
		Diagnosis struct {
			Insufficient *bool `json:"insufficient_samples"`
		}
	}
	if json.Unmarshal(raw, &fields) != nil {
		return false
	}
	if kind == "diagnosis" {
		return fields.Diagnosis.Insufficient != nil
	}
	b, a := fields.Impact.Before, fields.Impact.After
	return b.Total != nil && b.Completed != nil && a.Total != nil && a.Completed != nil
}

// DecodeAnalysis checks the guest's response against this request before resolving any ordinals.
func DecodeAnalysis(in org.Request, raw []byte) (org.Result, error) {
	var out org.Result
	bad := func() (org.Result, error) { return org.Result{}, ErrOrgAnalysis }
	if in.V != 1 || json.Unmarshal(raw, &out) != nil || out.V != 1 || out.Kind != in.Kind || !hasAnalysisFields(raw, in.Kind) {
		return bad()
	}
	if in.Kind == "impact" && in.Impact != nil {
		x := out.Impact
		if in.Diagnosis != nil || x == nil || out.Diagnosis != nil || x.Confounders == nil || x.Summary == "" || !slices.Contains([]string{"improved", "degraded", "inconclusive"}, x.Verdict) || !slices.Contains([]string{"keep_current", "review_keep_or_reassign"}, x.Recommendation) || !slices.Contains([]string{"", "search", "keep", "multi", "review"}, x.Advice) {
			return bad()
		}
		for j, m := range []org.OrgImpactMetrics{x.Before, x.After} {
			rows := in.Impact.Before
			if j == 1 {
				rows = in.Impact.After
			}
			n := len(rows)
			models, harnesses := map[string]bool{}, map[string]bool{}
			var wait, cost, tokens, rework bool
			for _, r := range rows {
				wait = wait || r.ExecWaitMS != nil
				cost = cost || r.Completed && r.CostUSD != nil
				tokens = tokens || r.Completed && r.Tokens != nil
				rework = rework || r.Reworked != nil
				for _, id := range r.Models {
					models[id] = true
				}
				for _, id := range r.Harnesses {
					harnesses[id] = true
				}
			}
			if wait != (m.AvgExecWaitMS != nil) || cost != (m.CostPerCompletedUSD != nil) || tokens != (m.TokensPerCompletedCase != nil) || rework != (m.ReworkRate != nil) {
				return bad()
			}
			if !validOrdinals(m.ModelsObserved, models) || !validOrdinals(m.HarnessesObserved, harnesses) {
				return bad()
			}
			if m.TotalCases != n || m.CompletedCases < 0 || m.CompletedCases > n || m.ReworkRate != nil && (*m.ReworkRate < 0 || *m.ReworkRate > 1) {
				return bad()
			}
			for _, p := range []*float64{m.AvgExecWaitMS, m.CostPerCompletedUSD, m.TokensPerCompletedCase} {
				if p != nil && (*p < 0 || n == 0) {
					return bad()
				}
			}
			for _, p := range []*int{m.HandoffRoundTrips, m.OperatorInterventions} {
				if (p != nil) != (n > 0) || p != nil && *p < 0 {
					return bad()
				}
			}
		}
		seen := map[string]bool{}
		for _, c := range x.Confounders {
			if seen[c.Kind] || !slices.Contains([]string{"model_or_harness_changed", "volume_shift", "low_sample_size", "difficulty_shift"}, c.Kind) {
				return bad()
			}
			seen[c.Kind] = true
		}
		return out, nil
	}
	d := out.Diagnosis
	if in.Impact != nil || in.Kind != "diagnosis" || in.Diagnosis == nil || out.Impact != nil || d == nil || len(d.Alternatives) != 3 || d.Summary == "" {
		return bad()
	}
	domain := map[string]bool{}
	seat := map[string]bool{"": true}
	for _, x := range in.Diagnosis.Domains {
		domain[x.DomainID] = true
		for id := range x.Seats {
			seat[id] = true
		}
	}
	for _, x := range in.Diagnosis.Seats {
		seat[x.SeatID] = true
	}
	if !seat[d.Overloaded] || !slices.Contains([]string{OrgActionKeep, OrgActionMultiSession, OrgActionProvisionSeat}, d.Action) {
		return bad()
	}
	if d.Action == OrgActionProvisionSeat {
		if len(d.Factors) == 0 || !domain[d.Split] || d.Ratio == nil || *d.Ratio < 0 || *d.Ratio > 1 || d.Insufficient {
			return bad()
		}
	} else if d.Split != "" || d.Ratio != nil {
		return bad()
	}
	for i, a := range d.Alternatives {
		if a.Option != []string{"keep_current", "multi_session", "provision_seat"}[i] || a.Recommended != (d.Action == []string{OrgActionKeep, OrgActionMultiSession, OrgActionProvisionSeat}[i]) {
			return bad()
		}
	}
	seen := map[string]bool{}
	for _, f := range d.Factors {
		if !domain[f.DomainID] || !seat[f.SeatID] || seen[f.Metric] || !slices.Contains([]string{"domain_isolation", "owner_contention", "resident_overhead", "magi_area_reuse"}, f.Metric) || !slices.Contains([]string{OrgActionKeep, OrgActionMultiSession, OrgActionProvisionSeat}, f.Favors) {
			return bad()
		}
		seen[f.Metric] = true
	}
	return out, nil
}

func validOrdinals(list []string, allowed map[string]bool) bool {
	for _, id := range list {
		if !allowed[id] {
			return false
		}
		delete(allowed, id)
	}
	return len(allowed) == 0
}

type ordinals map[string]string

func (m ordinals) token(id string) string {
	if id == "" {
		return ""
	}
	if m[id] == "" {
		m[id] = fmt.Sprintf("@%08d@", len(m))
	}
	return m[id]
}

func (m ordinals) list(ids []string) []string {
	var out []string
	for _, id := range ids {
		out = append(out, m.token(id))
	}
	return out
}

func (m ordinals) sessions(rows []port.SpecializedSessionStat) []org.Session {
	var out []org.Session
	for _, r := range rows {
		if r.Harness == "magi" {
			out = append(out, org.Session{Harness: "magi", SeatID: m.token(r.SeatID), Areas: m.list(r.Areas), RunCount: r.RunCount, ReuseCount: r.ReuseCount, InterruptedCount: r.InterruptedCount, CreationCount: r.CreationCount})
		}
	}
	return out
}

func (m ordinals) restore() func(string) string {
	var pairs []string
	for id, token := range m {
		pairs = append(pairs, token, id)
	}
	return strings.NewReplacer(pairs...).Replace
}

func runImpact(ctx context.Context, fn OrgAnalyzer, b, a []caseImpactObs, min int, sessions, recent []port.SpecializedSessionStat) (*org.Impact, error) {
	ids := ordinals{}
	project := func(rows []caseImpactObs) []org.Observation {
		out := make([]org.Observation, 0, len(rows))
		for _, r := range rows {
			o := org.Observation{Completed: r.completed, HandoffRoundTrips: r.handoffRoundTrips, OperatorInterventions: r.operatorInterventions, MaxCostUSD: r.maxCostUSD, Models: ids.list(r.models), Harnesses: ids.list(r.harnesses)}
			if r.hasWait {
				o.ExecWaitMS = &r.execWaitMS
			}
			if r.hasTokens && r.completed {
				o.Tokens = &r.tokens
			}
			if r.hasCost && r.completed {
				o.CostUSD = &r.costUSD
			}
			if r.evaluated {
				o.Reworked = &r.reworked
			}
			out = append(out, o)
		}
		return out
	}
	in := org.ImpactInput{Before: project(b), After: project(a), MinSamples: min, Sessions: ids.sessions(sessions), Recent: ids.sessions(recent)}
	out, err := analyzeOrg(ctx, fn, org.Request{V: 1, Kind: "impact", Impact: &in})
	if err != nil {
		return nil, err
	}
	restore := ids.restore()
	for _, x := range []*org.OrgImpactMetrics{&out.Impact.Before, &out.Impact.After} {
		for _, list := range [][]string{x.ModelsObserved, x.HarnessesObserved} {
			for j, v := range list {
				list[j] = restore(v)
			}
			slices.Sort(list)
		}
	}
	for j, c := range out.Impact.Confounders {
		out.Impact.Confounders[j].Summary = restore(c.Summary)
		for _, v := range c.Details {
			if list, ok := v.([]any); ok {
				for i, t := range list {
					if s, ok := t.(string); ok {
						list[i] = restore(s)
					}
				}
			}
		}
	}
	return out.Impact, nil
}

func restoreMetrics(m org.OrgImpactMetrics, rows []caseImpactObs, start, end time.Time) *OrgImpactMetrics {
	x := &OrgImpactMetrics{PeriodStart: start, PeriodEnd: end, TotalCases: m.TotalCases, CompletedCases: m.CompletedCases, AvgExecWaitMS: m.AvgExecWaitMS, CostPerCompletedUSD: m.CostPerCompletedUSD, TokensPerCompletedCase: m.TokensPerCompletedCase, ReworkRate: m.ReworkRate, HandoffRoundTrips: m.HandoffRoundTrips, OperatorInterventions: m.OperatorInterventions, ModelsObserved: m.ModelsObserved, HarnessesObserved: m.HarnessesObserved}
	for _, r := range rows {
		x.CaseRefs = append(x.CaseRefs, r.caseID)
	}
	slices.Sort(x.CaseRefs)
	return x
}

func runDiagnosis(ctx context.Context, fn OrgAnalyzer, c OrgCouplingSnapshot, min int, match func(string, OrgDomainSummary) []port.SpecializedSessionStat) (*org.Diagnosis, error) {
	ids := ordinals{}
	in := org.DiagnosisInput{MinSamples: min, ConfirmedCaseSamples: c.ConfirmedCaseSamples, MissingCoverageRate: c.MissingCoverageRate, Domains: []org.OrgDomainSummary{}, Seats: []org.OrgSeatLoadRow{}, CouplingPairs: []org.OrgCouplingPair{}}
	var names []string
	for _, s := range c.Seats {
		names = append(names, s.SeatID)
	}
	for _, d := range c.Domains {
		for seat := range d.Seats {
			names = append(names, seat)
		}
	}
	slices.Sort(names)
	for _, id := range names {
		ids.token(id)
	}
	for _, s := range c.Seats {
		in.Seats = append(in.Seats, org.OrgSeatLoadRow{SeatID: ids.token(s.SeatID), CaseCount: s.CaseCount, ExecutionWaitMS: s.ExecutionWaitMS, RetryCount: s.RetryCount, ReworkCount: s.ReworkCount, CompactionCount: s.CompactionCount})
	}
	for _, d := range c.Domains {
		area := "."
		if d.Area != "." {
			area = ids.token(d.Area)
		}
		x := org.OrgDomainSummary{DomainID: ids.token(d.DomainID), Area: area, CaseCount: d.CaseCount, Seats: map[string]int{}, Sessions: map[string][]org.Session{}}
		for seat, n := range d.Seats {
			key := ids.token(seat)
			x.Seats[key] = n
			if rows := ids.sessions(match(seat, d)); len(rows) > 0 {
				x.Sessions[key] = rows
			}
		}
		in.Domains = append(in.Domains, x)
	}
	for _, p := range c.CouplingPairs {
		if p.FromToRatio == nil || p.ToFromRatio == nil {
			return nil, ErrOrgAnalysis
		}
		in.CouplingPairs = append(in.CouplingPairs, org.OrgCouplingPair{FromDomain: ids.token(p.FromDomain), ToDomain: ids.token(p.ToDomain), FromToRatio: p.FromToRatio, ToFromRatio: p.ToFromRatio})
	}
	out, err := analyzeOrg(ctx, fn, org.Request{V: 1, Kind: "diagnosis", Diagnosis: &in})
	if err != nil {
		return nil, err
	}
	d := out.Diagnosis
	restore := ids.restore()
	d.Split = restore(d.Split)
	d.Overloaded = restore(d.Overloaded)
	d.Summary = restore(d.Summary)
	for j, f := range d.Factors {
		f.DomainID = restore(f.DomainID)
		f.SeatID = restore(f.SeatID)
		f.Summary = restore(f.Summary)
		d.Factors[j] = f
	}
	for j, v := range d.Counter {
		d.Counter[j] = restore(v)
	}
	return d, nil
}
