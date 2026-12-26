package caseflow

import "testing"

func TestRiskTierEnumValidationAndFallback(t *testing.T) {
	t.Parallel()
	for _, tier := range []RiskTier{RiskLow, RiskMedium, RiskHigh} {
		if !tier.Valid() {
			t.Fatalf("expected RiskTier %q to be valid", tier)
		}
	}
	for _, invalid := range []RiskTier{"", "critical", "HIGH"} {
		if invalid.Valid() {
			t.Fatalf("expected RiskTier %q to be invalid", invalid)
		}
	}
	if parsed, ok := ParseRiskTier("  High "); !ok || parsed != RiskHigh {
		t.Fatalf("ParseRiskTier failed: parsed=%q ok=%v", parsed, ok)
	}
	if _, ok := ParseRiskTier("unknown"); ok {
		t.Fatalf("expected ParseRiskTier to reject unknown tier")
	}
	// Unknown explicit RiskTier falls back to DefaultRiskTier(kind).
	d := DecisionItem{Kind: KindDeployApprove, RiskTier: RiskTier("unknown")}
	if got := d.EffectiveRiskTier(); got != RiskHigh {
		t.Fatalf("expected unknown RiskTier to fall back to %q, got %q", RiskHigh, got)
	}
	dExplicit := DecisionItem{Kind: KindCasePropose, RiskTier: RiskMedium}
	if got := dExplicit.EffectiveRiskTier(); got != RiskMedium {
		t.Fatalf("expected explicit RiskMedium to be preserved, got %q", got)
	}
}
