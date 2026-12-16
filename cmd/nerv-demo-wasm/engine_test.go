package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/telemetry"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestEvaluateReleaseReadinessJSON(t *testing.T) {
	rel := delivery.Release{
		ReleaseID: "REL-WASM-1",
		Version:   "v1.0.0",
		Zone:      zone.Secure,
		State:     delivery.ReleaseTesting,
		Deployment: delivery.DeploymentPlan{
			Environment:  delivery.EnvStaging,
			CandidateSHA: "abc1234",
		},
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "m1", Title: "Go Race Tests", Status: delivery.MilestonePassed, VerifiedSHA: "abc1234"},
			{MilestoneID: "m2", Title: "Playwright E2E", Status: delivery.MilestonePending},
		},
	}
	raw, err := json.Marshal(releaseReadinessInput{Release: rel})
	if err != nil {
		t.Fatal(err)
	}
	var out releaseReadinessOutput
	if err := json.Unmarshal([]byte(EvaluateReleaseReadinessJSON(string(raw))), &out); err != nil {
		t.Fatal(err)
	}
	if out.Ready || out.MilestonesPassed != 1 || out.MilestonesTotal != 2 || len(out.Blockers) == 0 {
		t.Fatalf("unexpected readiness output for pending milestone: %+v", out)
	}

	// Mark m2 passed with matching candidate SHA -> ready=true, 0 blockers.
	rel.TestSchedule[1].Status = delivery.MilestonePassed
	rel.TestSchedule[1].VerifiedSHA = "abc1234"
	rawReady, _ := json.Marshal(releaseReadinessInput{Release: rel})
	var outReady releaseReadinessOutput
	if err := json.Unmarshal([]byte(EvaluateReleaseReadinessJSON(string(rawReady))), &outReady); err != nil {
		t.Fatal(err)
	}
	if !outReady.Ready || outReady.MilestonesPassed != 2 || len(outReady.Blockers) != 0 {
		t.Fatalf("expected ready=true with 0 blockers, got %+v", outReady)
	}
}

func TestCheckZoneFlowJSONAndRedactSecrets(t *testing.T) {
	// secure -> open direct flow must be denied; token must be redacted.
	raw, _ := json.Marshal(zoneFlowInput{
		Src:  zone.Secure,
		Dst:  zone.Open,
		Text: "Authorization: Bearer sk-1234567890abcdef1234567890",
	})
	var out zoneFlowOutput
	if err := json.Unmarshal([]byte(CheckZoneFlowJSON(string(raw))), &out); err != nil {
		t.Fatal(err)
	}
	if out.Allowed || !out.SrcValid || !out.DstValid {
		t.Fatalf("expected secure->open denied, got %+v", out)
	}
	if strings.Contains(out.Redacted, "sk-1234567890") {
		t.Fatalf("expected secret token redacted, got %q", out.Redacted)
	}

	// open -> secure direct flow must be allowed.
	rawAllow, _ := json.Marshal(zoneFlowInput{Src: zone.Open, Dst: zone.Secure})
	var outAllow zoneFlowOutput
	if err := json.Unmarshal([]byte(CheckZoneFlowJSON(string(rawAllow))), &outAllow); err != nil {
		t.Fatal(err)
	}
	if !outAllow.Allowed {
		t.Fatalf("expected open->secure allowed, got %+v", outAllow)
	}
}

func TestComputeApprovalQualityJSON(t *testing.T) {
	samples := []telemetry.DecisionAuditSample{
		{DecisionID: "d1", Kind: "deploy_approve", RiskTier: "high", DurationMS: 12000, AcceptedRecommendation: true, FollowedByIncident: false},
		{DecisionID: "d2", Kind: "deploy_approve", RiskTier: "high", DurationMS: 2000, AcceptedRecommendation: true, FollowedByIncident: true},
	}
	raw, _ := json.Marshal(samples)
	var metrics telemetry.ApprovalQualityMetrics
	if err := json.Unmarshal([]byte(ComputeApprovalQualityJSON(string(raw))), &metrics); err != nil {
		t.Fatal(err)
	}
	if metrics.TotalResolved != 2 || metrics.HighRiskFastApprovals != 1 || !metrics.RubberStampWarning {
		t.Fatalf("unexpected approval quality metrics: %+v", metrics)
	}
}

func TestValidateCaseTransitionJSON(t *testing.T) {
	rawAdmit, _ := json.Marshal(caseTransitionInput{From: caseflow.Triage, Action: "admit"})
	var outAdmit caseTransitionOutput
	if err := json.Unmarshal([]byte(ValidateCaseTransitionJSON(string(rawAdmit))), &outAdmit); err != nil {
		t.Fatal(err)
	}
	if !outAdmit.Valid || !outAdmit.FromUphill {
		t.Fatalf("expected triage admit valid, got %+v", outAdmit)
	}

	rawClosed, _ := json.Marshal(caseTransitionInput{From: caseflow.Closed, To: caseflow.CellRunning})
	var outClosed caseTransitionOutput
	if err := json.Unmarshal([]byte(ValidateCaseTransitionJSON(string(rawClosed))), &outClosed); err != nil {
		t.Fatal(err)
	}
	if outClosed.Valid {
		t.Fatalf("expected closed->cell_running invalid, got %+v", outClosed)
	}
}
