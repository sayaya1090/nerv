package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"

	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/port"
	org "github.com/sayaya1090/nerv/sdk/organalysis"
	"github.com/sayaya1090/nerv/sdk/pluginmanifest"
)

func (p registeredPackage) providesAnalysis() bool {
	return p.external != nil && slices.Contains(p.external.manifest.Permissions, pluginmanifest.AnalysisRead)
}

func probeAnalysis(ctx context.Context, p registeredPackage) bool {
	impact := org.Request{V: 1, Kind: "impact", Impact: &org.ImpactInput{Before: []org.Observation{}, After: []org.Observation{}, MinSamples: 3}}
	diagnosis := org.Request{V: 1, Kind: "diagnosis", Diagnosis: &org.DiagnosisInput{Domains: []org.OrgDomainSummary{}, Seats: []org.OrgSeatLoadRow{}, CouplingPairs: []org.OrgCouplingPair{}, MinSamples: 3}}
	return probeRead(ctx, p, &impact) && probeRead(ctx, p, &diagnosis)
}

func (s *Server) analysisForRequest(w http.ResponseWriter, r *http.Request, scope port.FeatureScope, p registeredPackage, rev string) (app.OrgAnalyzer, func() bool) {
	z, ws := scope.Zone, scope.Workspace
	allowed := func() bool {
		current, revision := s.packageAccess(r, scope, p.descriptor.ID)
		return current.external == p.external && revision == rev && r.Context().Err() == nil && s.executionAllowed(z, ws, port.RepositoryAccess)
	}
	return func(ctx context.Context, in org.Request) (json.RawMessage, error) {
			if ctx.Err() != nil || !allowed() {
				return nil, app.ErrCapabilityDenied
			}
			data, status, _ := s.runExternal(r.WithContext(ctx), scope, p, rev, "read", in)
			if status == 403 {
				return nil, app.ErrCapabilityDenied
			}
			if status != 200 {
				return nil, app.ErrOrgAnalysis
			}
			if ctx.Err() != nil || !allowed() {
				return nil, app.ErrCapabilityDenied
			}
			return data, nil
		}, func() bool {
			if !allowed() {
				writeJSONError(w, 403, "analysis access denied")
				return false
			}
			return true
		}
}

func analysisError(w http.ResponseWriter, err error) bool {
	if errors.Is(err, app.ErrOrgAnalysis) {
		writeJSONError(w, 503, app.ErrOrgAnalysis.Error())
		return true
	}
	return couplingError(w, err)
}

// Frames receive numeric aggregates only. Never expose evidence, session or draft data.
func (s *Server) serveAnalysisFrame(w http.ResponseWriter, r *http.Request, scope port.FeatureScope, p registeredPackage, revision, kind string) {
	r, finish := s.trackRead(r, scope, p, revision)
	if finish == nil {
		writeJSONError(w, 403, "analysis access denied")
		return
	}
	defer finish()
	fn, valid := s.analysisForRequest(w, r, scope, p, revision)
	if !valid() {
		return
	}
	var report app.OrgImpactReport
	if kind != "diagnosis" {
		var err error
		report, err = s.svc.EvaluateOrgImpact(r.Context(), app.OrgImpactRequest{Analysis: fn, Zone: scope.Zone, WorkspaceID: scope.Workspace})
		if err != nil {
			if !analysisError(w, err) {
				writeJSONError(w, 503, "impact unavailable")
			}
			return
		}
	}
	// V1 frames request the default view. With no provision, show a
	// diagnosis only when its additional dependency is available.
	if kind == "diagnosis" || kind == "" && report.Before == nil {
		dep, rev := s.couplingProvider(r, scope)
		if rev == "" || dep.external == nil {
			if kind == "diagnosis" {
				writeJSONError(w, 403, "coupling access denied")
				return
			}
		} else {
			linked, release := s.trackRead(r, scope, dep, rev)
			if release == nil {
				writeJSONError(w, 403, "coupling access denied")
				return
			}
			defer release()
			pair := s.couplingAnalyzer(linked, scope, dep, rev)
			result, err := s.svc.DiagnoseOrgOptimization(linked.Context(), app.OrgDiagnosisRequest{Analyze: pair, Analysis: fn, Zone: scope.Zone, WorkspaceID: scope.Workspace})
			if err != nil {
				if linked.Context().Err() != nil && !errors.Is(err, errAnalysis) && !errors.Is(err, app.ErrOrgAnalysis) {
					err = app.ErrCapabilityDenied
				}
				if !analysisError(w, err) {
					writeJSONError(w, 503, "diagnosis unavailable")
				}
				return
			}
			if !s.couplingValid(w, linked, scope, dep, rev) || !valid() {
				return
			}
			d := map[string]any{}
			if result.SampleCases > 0 {
				d["recommended_action"] = result.RecommendedAction
				d["alternatives"] = result.Alternatives
				d["insufficient_samples"] = result.Insufficient
			}
			writeNoStoreJSON(w, 200, map[string]any{"v": 1, "kind": "diagnosis", "diagnosis": d})
			return
		}
	}
	metrics := func(m *app.OrgImpactMetrics) any {
		return map[string]any{"completed_cases": m.CompletedCases, "avg_exec_wait_ms": m.AvgExecWaitMS, "cost_per_completed_case_usd": m.CostPerCompletedUSD, "tokens_per_completed_case": m.TokensPerCompletedCase, "rework_rate": m.ReworkRate, "handoff_round_trips": m.HandoffRoundTrips, "operator_interventions": m.OperatorInterventions}
	}
	impact := map[string]any{}
	if report.Before != nil && report.After != nil && report.Before.TotalCases+report.After.TotalCases > 0 {
		impact["before"] = metrics(report.Before)
		impact["after"] = metrics(report.After)
		impact["verdict"] = report.Verdict
		impact["recommendation"] = report.Recommendation
		impact["insufficient_samples"] = slices.ContainsFunc(report.Confounders, func(c app.OrgImpactConfounder) bool { return c.Kind == "low_sample_size" })
	}
	if valid() {
		writeNoStoreJSON(w, 200, map[string]any{"v": 1, "kind": "impact", "impact": impact})
	}
}
