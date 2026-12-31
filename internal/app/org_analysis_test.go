package app

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"testing"

	org "github.com/sayaya1090/nerv/sdk/organalysis"
)

// Fixed responses keep host tests independent from the optional provider.
func analysisFixture(t *testing.T, name string) OrgAnalyzer {
	t.Helper()
	return func(ctx context.Context, in org.Request) (json.RawMessage, error) {
		raw, err := json.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		for _, secret := range []string{"CASE-", "nerv", "core-dev", "ide/integration", "clients/web", "seat-ide", "gemini", "internal/backend"} {
			if bytes.Contains(raw, []byte(secret)) {
				t.Fatalf("identifier leaked: %s", secret)
			}
		}
		data, err := os.ReadFile("testdata/analysis/" + name + ".json")
		if err != nil {
			t.Fatal(err)
		}
		return data, nil
	}
}
func TestOrgDiagnosisMissingProvider(t *testing.T) {
	if _, err := analyzeOrg(t.Context(), nil, org.Request{}); err != ErrCapabilityDenied {
		t.Fatal(err)
	}
	for _, raw := range []string{`{}`, `{"v":1,"kind":"diagnosis","diagnosis":{"recommended_action":"execute"}}`} {
		if _, err := DecodeAnalysis(org.Request{V: 1, Kind: "diagnosis", Diagnosis: &org.DiagnosisInput{}}, []byte(raw)); err == nil {
			t.Fatal(raw)
		}
	}
}

func TestAnalysisResponseBoundary(t *testing.T) {
	in := org.Request{V: 1, Kind: "diagnosis", Diagnosis: &org.DiagnosisInput{
		Domains: []org.OrgDomainSummary{{DomainID: "d", CaseCount: 3}},
		Seats:   []org.OrgSeatLoadRow{{SeatID: "s", CaseCount: 3}},
	}}
	decision := org.Diagnosis{Action: OrgActionProvisionSeat, Summary: "split", Split: "d", Ratio: floatPtr(.25), Overloaded: "s",
		Alternatives: []org.OrgAlternative{{Option: "keep_current"}, {Option: "multi_session"}, {Option: "provision_seat", Recommended: true}},
		Factors:      []org.OrgDecisionFactor{{DomainID: "d", SeatID: "s", Metric: "domain_isolation", Favors: OrgActionProvisionSeat}}}
	for name, mutate := range map[string]func(*org.Diagnosis){
		"valid":          func(*org.Diagnosis) {},
		"foreign seat":   func(d *org.Diagnosis) { d.Overloaded = "other" },
		"foreign domain": func(d *org.Diagnosis) { d.Split = "other" },
		"unknown action": func(d *org.Diagnosis) { d.Action = "execute" },
		"duplicate":      func(d *org.Diagnosis) { d.Factors = append(d.Factors, d.Factors[0]) },
		"invalid ratio":  func(d *org.Diagnosis) { d.Ratio = floatPtr(1.01) },
		"no ratio":       func(d *org.Diagnosis) { d.Ratio = nil },
		"insufficient":   func(d *org.Diagnosis) { d.Insufficient = true },
	} {
		t.Run(name, func(t *testing.T) {
			d := decision
			mutate(&d)
			b, err := json.Marshal(org.Result{V: 1, Kind: "diagnosis", Diagnosis: &d})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := DecodeAnalysis(in, b); (err == nil) != (name == "valid") {
				t.Fatal(err)
			}
		})
	}
}

func TestAnalysisRejectsInventedMetrics(t *testing.T) {
	x := org.Impact{Verdict: "inconclusive", Recommendation: "review_keep_or_reassign", Summary: "low sample", Confounders: []org.OrgImpactConfounder{}}
	in := org.Request{V: 1, Kind: "impact", Impact: &org.ImpactInput{Before: []org.Observation{}, After: []org.Observation{}, MinSamples: 3}}
	for _, invent := range []bool{false, true} {
		if invent {
			x.Before.CostPerCompletedUSD = floatPtr(0)
		}
		data, err := json.Marshal(org.Result{V: 1, Kind: "impact", Impact: &x})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := DecodeAnalysis(in, data); (err != nil) != invent {
			t.Fatal(err)
		}
	}
}

func TestAnalysisRequiredResponseFields(t *testing.T) {
	impact := org.Request{V: 1, Kind: "impact", Impact: &org.ImpactInput{Before: []org.Observation{}, After: []org.Observation{}, MinSamples: 3}}
	diagnosis := org.Request{V: 1, Kind: "diagnosis", Diagnosis: &org.DiagnosisInput{Seats: []org.OrgSeatLoadRow{{SeatID: "@00000000@"}}}}
	x := org.Impact{Verdict: "inconclusive", Recommendation: "review_keep_or_reassign", Summary: "low sample", Confounders: []org.OrgImpactConfounder{}}
	data, err := json.Marshal(org.Result{V: 1, Kind: "impact", Impact: &x})
	if err != nil {
		t.Fatal(err)
	}
	check := func(in org.Request, raw []byte, path ...string) {
		t.Helper()
		if _, err := DecodeAnalysis(in, raw); err != nil {
			t.Fatal(err)
		}
		var root map[string]any
		if err := json.Unmarshal(raw, &root); err != nil {
			t.Fatal(err)
		}
		parent := root[in.Kind].(map[string]any)
		for _, key := range path[:len(path)-1] {
			parent = parent[key].(map[string]any)
		}
		key := path[len(path)-1]
		delete(parent, key)
		for _, mode := range []string{"omitted", "null"} {
			if mode == "null" {
				parent[key] = nil
			}
			b, err := json.Marshal(root)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := DecodeAnalysis(in, b); err != ErrOrgAnalysis {
				t.Fatalf("%v %s: %v", path, mode, err)
			}
		}
	}
	for _, period := range []string{"before", "after"} {
		for _, field := range []string{"total_cases", "completed_cases"} {
			check(impact, data, period, field)
		}
	}
	raw, err := os.ReadFile("testdata/analysis/empty.json")
	if err != nil {
		t.Fatal(err)
	}
	check(diagnosis, raw, "insufficient_samples")
}
