package telemetry_test

import (
	"slices"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/telemetry"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestProviderFailureClassification(t *testing.T) {
	for msg, want := range map[string]telemetry.HealthState{
		"⚠ Individual quota reached.":                   telemetry.StateQuotaExhausted,
		"⚠ 5-hour third-party usage limit reached.":     telemetry.StateQuotaExhausted,
		"⚠ Authentication expired. Please log back in.": telemetry.StateAuthExpired,
		"oauth2: token expired":                         telemetry.StateAuthExpired,
	} {
		got := telemetry.ClassifyDelegateError(msg)
		if got.State != want || got.RetryableSameDelegate {
			t.Errorf("%s: %+v", msg, got)
		}
	}
}

func TestClassifyDelegateErrorsAndFailoverCandidates(t *testing.T) {
	t.Parallel()
	// 1. Hard quota exhaustion must be classified as non-retryable on the same delegate.
	q := telemetry.ClassifyDelegateError("Error: You've hit your limit / resets 3pm (Asia/Seoul)")
	if q.State != telemetry.StateQuotaExhausted || q.RetryableSameDelegate {
		t.Fatalf("expected non-retryable StateQuotaExhausted, got %+v", q)
	}

	// 2. Auth expiry must be non-retryable StateAuthExpired.
	a := telemetry.ClassifyDelegateError("HTTP 401 Unauthorized: invalid_api_key")
	if a.State != telemetry.StateAuthExpired || a.RetryableSameDelegate {
		t.Fatalf("expected non-retryable StateAuthExpired, got %+v", a)
	}

	// 3. Transient 429 burst is StateRateLimited and retryable with backoff.
	r := telemetry.ClassifyDelegateError("HTTP 429 Too Many Requests: rate_limit_error")
	if r.State != telemetry.StateRateLimited || !r.RetryableSameDelegate {
		t.Fatalf("expected retryable StateRateLimited, got %+v", r)
	}

	// 4. Quota headroom warning at <= 15% moves healthy -> degraded, and 0% -> quota_exhausted.
	st := telemetry.DelegateStatus{Delegate: "claude", Zone: zone.Secure, State: telemetry.StateHealthy, Quota: telemetry.QuotaWindow{RemainingPct: 12}}
	st.ApplyQuotaHeadroom()
	if st.State != telemetry.StateDegraded {
		t.Fatalf("expected StateDegraded at 12%% remaining quota, got %s", st.State)
	}
	st.Quota.RemainingPct = 0
	st.ApplyQuotaHeadroom()
	if st.State != telemetry.StateQuotaExhausted || st.State.CanAcceptNewWork() {
		t.Fatalf("expected StateQuotaExhausted at 0%% remaining quota, got %s", st.State)
	}

	// 5. SuggestFailoverDelegates filters by Zone and ranks healthy ahead of degraded while skipping exhausted/auth_expired.
	fleet := []telemetry.DelegateStatus{
		{Delegate: "codex", Zone: zone.Secure, State: telemetry.StateQuotaExhausted},
		{Delegate: "magi", Zone: zone.Secure, State: telemetry.StateHealthy},
		{Delegate: "claude", Zone: zone.Secure, State: telemetry.StateDegraded},
		{Delegate: "agy", Zone: zone.Open, State: telemetry.StateHealthy}, // wrong zone!
	}
	cands := telemetry.SuggestFailoverDelegates("codex", zone.Secure, fleet)
	want := []string{"magi", "claude"}
	if !slices.Equal(cands, want) {
		t.Fatalf("expected failover candidates %v, got %v", want, cands)
	}

	// 6. 3-axis SuggestRecoveryPlan proposes model switch, zone-safe provider switch, and harness switch (blocking unapproved open endpoints).
	eps := []zone.EndpointProfile{
		{Name: "anthropic-corp", Zone: zone.Secure, ApprovedForSecure: true, FallbackModel: "claude-sonnet-4-6"},
		{Name: "vpc-bedrock", Zone: zone.Secure, ApprovedForSecure: true},
		{Name: "public-open", Zone: zone.Open, ApprovedForSecure: false},
	}
	plan := telemetry.SuggestRecoveryPlan(zone.Secure, "claude", "anthropic-corp", "claude-opus-4-6", eps, fleet)
	if len(plan) < 3 || plan[0].Axis != telemetry.AxisSwitchModel || plan[1].Axis != telemetry.AxisSwitchEndpoint || plan[1].Endpoint != "vpc-bedrock" {
		t.Fatalf("unexpected 3-axis recovery plan: %+v", plan)
	}
	for _, act := range plan {
		if act.Endpoint == "public-open" {
			t.Fatal("unapproved open endpoint leaked into secure recovery plan")
		}
	}
}
