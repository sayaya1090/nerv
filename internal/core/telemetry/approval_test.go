package telemetry_test

import (
	"testing"

	"github.com/sayaya1090/nerv/internal/core/telemetry"
)

func TestComputeApprovalQualityDetectsRubberStamping(t *testing.T) {
	t.Parallel()
	metrics := telemetry.ComputeApprovalQuality([]telemetry.DecisionAuditSample{
		{DecisionID: "dec_1", Kind: "declassify", RiskTier: "high", DurationMS: 1200, AcceptedRecommendation: true, FollowedByIncident: true},
		{DecisionID: "dec_2", Kind: "pact_ratify", RiskTier: "medium", DurationMS: 9000, AcceptedRecommendation: true},
	})
	if !metrics.RubberStampWarning || metrics.HighRiskFastApprovals != 1 || metrics.PostApprovalIncidentRate != 0.5 {
		t.Fatalf("expected rubber-stamp warning on <3s high-risk approval, got %+v", metrics)
	}
}
