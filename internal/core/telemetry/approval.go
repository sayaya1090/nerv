package telemetry

import "github.com/sayaya1090/nerv/internal/core/caseflow"

// DecisionAuditSample summarizes one resolved manager decision for rubber-stamp / incident telemetry.
type DecisionAuditSample struct {
	DecisionID             string
	Kind                   string
	RiskTier               caseflow.RiskTier
	DurationMS             int64
	AcceptedRecommendation bool
	FollowedByIncident     bool // true if Pact/Release subsequently rolled back, reverted, or exhausted retries
}

// ApprovalQualityMetrics quantifies manager decision quality so high-frequency rubber-stamping
// or under-informed card types are surfaced automatically.
type ApprovalQualityMetrics struct {
	TotalResolved            int     `json:"total_resolved"`
	HighRiskFastApprovals    int     `json:"high_risk_fast_approvals"` // high-risk cards approved in < 3,000 ms
	RecommendationAcceptRate float64 `json:"recommendation_accept_rate"`
	PostApprovalIncidentRate float64 `json:"post_approval_incident_rate"`
	RubberStampWarning       bool    `json:"rubber_stamp_warning"`
}

// ComputeApprovalQuality aggregates resolved decision observations into actionable governance metrics.
func ComputeApprovalQuality(samples []DecisionAuditSample) ApprovalQualityMetrics {
	if len(samples) == 0 {
		return ApprovalQualityMetrics{}
	}
	accepted := 0
	incidents := 0
	fastHighRisk := 0
	for _, s := range samples {
		if s.AcceptedRecommendation {
			accepted++
		}
		if s.FollowedByIncident {
			incidents++
		}
		if s.RiskTier == caseflow.RiskHigh && s.DurationMS > 0 && s.DurationMS < 3000 {
			fastHighRisk++
		}
	}
	n := float64(len(samples))
	acceptRate := float64(accepted) / n
	incidentRate := float64(incidents) / n
	warning := fastHighRisk > 0 || (len(samples) >= 5 && acceptRate >= 0.98 && incidentRate > 0)
	return ApprovalQualityMetrics{
		TotalResolved:            len(samples),
		HighRiskFastApprovals:    fastHighRisk,
		RecommendationAcceptRate: acceptRate,
		PostApprovalIncidentRate: incidentRate,
		RubberStampWarning:       warning,
	}
}
