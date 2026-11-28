package telemetry

import (
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/zone"
)

// HealthState represents the live operational availability of a native Delegate harness + Endpoint.
type HealthState string

const (
	StateHealthy        HealthState = "healthy"         // normal operation with quota headroom
	StateDegraded       HealthState = "degraded"        // elevated latency or remaining quota <= 15%
	StateQuotaExhausted HealthState = "quota_exhausted" // hard session/billing quota hit until ResetAt
	StateRateLimited    HealthState = "rate_limited"    // short-term 429 burst limit (backoff & retry)
	StateAuthExpired    HealthState = "auth_expired"    // 401 / expired login requiring operator re-auth
	StateUnreachable    HealthState = "unreachable"     // local model daemon or VPC gateway unreachable
	StateOffline        HealthState = "offline"         // CLI binary not installed
)

// Valid reports whether s is a canonical HealthState.
func (s HealthState) Valid() bool {
	switch s {
	case StateHealthy, StateDegraded, StateQuotaExhausted,
		StateRateLimited, StateAuthExpired, StateUnreachable, StateOffline:
		return true
	default:
		return false
	}
}

// CanAcceptNewWork reports whether a delegate in state s can start new tasks.
func (s HealthState) CanAcceptNewWork() bool {
	return s == StateHealthy || s == StateDegraded
}

// QuotaWindow captures token/cost allowance, remaining percentage, and next reset timestamp.
type QuotaWindow struct {
	UsedTokens   int64   `json:"used_tokens"`
	LimitTokens  int64   `json:"limit_tokens,omitempty"`
	UsedUSD      float64 `json:"used_usd"`
	LimitUSD     float64 `json:"limit_usd,omitempty"`
	RemainingPct float64 `json:"remaining_pct"`      // 0..100 (or -1 when unknown)
	ResetAt      string  `json:"reset_at,omitempty"` // RFC3339 or HH:MM reset time reported by provider
}

// DelegateStatus tracks the live operational state of a (Delegate, Endpoint, Zone) runtime binding.
type DelegateStatus struct {
	Delegate            string      `json:"delegate"`
	ModelFamily         string      `json:"model_family"`
	Zone                zone.Zone   `json:"zone"`
	Endpoint            string      `json:"endpoint"`
	State               HealthState `json:"state"`
	ActiveCaseID        string      `json:"active_case_id,omitempty"`
	ActiveTaskID        string      `json:"active_task_id,omitempty"`
	ActiveSeatID        string      `json:"active_seat_id,omitempty"`
	ConsecutiveFailures int         `json:"consecutive_failures"`
	Quota               QuotaWindow `json:"quota"`
	LastError           string      `json:"last_error,omitempty"`
	RecoveryHint        string      `json:"recovery_hint,omitempty"`
	UpdatedAt           string      `json:"updated_at"`
}

// LowQuotaWarningPct triggers StateDegraded early warning before hard exhaustion hits.
const LowQuotaWarningPct = 15.0

// ApplyQuotaHeadroom transitions a healthy delegate into StateDegraded when remaining quota <= 15%,
// or into StateQuotaExhausted when remaining quota reaches 0%.
func (ds *DelegateStatus) ApplyQuotaHeadroom() {
	if ds.Quota.RemainingPct < 0 {
		return
	}
	if ds.Quota.RemainingPct == 0 {
		ds.State = StateQuotaExhausted
		if ds.RecoveryHint == "" {
			ds.RecoveryHint = "쿼터 리셋 대기 또는 대체 하네스(Seat switch)로 페일오버 권장"
		}
		return
	}
	if ds.Quota.RemainingPct <= LowQuotaWarningPct && ds.State == StateHealthy {
		ds.State = StateDegraded
		if ds.RecoveryHint == "" {
			ds.RecoveryHint = "잔여 쿼터 15% 이하 — 장시간 태스크 배정 전 예비 대의원 확인 권장"
		}
	}
}

// FailureClassification categorizes a CLI/API failure output into a HealthState, whether retrying
// on the SAME delegate makes sense, and an operator-friendly Korean recovery hint.
type FailureClassification struct {
	State                 HealthState
	RetryableSameDelegate bool
	RecoveryHint          string
}

// ClassifyDelegateError inspects stderr/stdout failure messages from magi, agy, claude, or codex
// so NERV never wastes retries on hard quota exhaustion or expired credentials.
func ClassifyDelegateError(errText string) FailureClassification {
	lower := strings.ToLower(errText)

	// 1. Hard quota / billing / usage-cap exhaustion -> DO NOT retry on the same delegate!
	for _, kw := range []string{
		"hit your limit",
		"usage limit",
		"insufficient_quota",
		"quota exceeded",
		"quota_exceeded",
		"billing_hard_limit",
		"credit balance is too low",
		"exceeded your current quota",
	} {
		if strings.Contains(lower, kw) {
			return FailureClassification{
				State:                 StateQuotaExhausted,
				RetryableSameDelegate: false,
				RecoveryHint:          "쿼터 소진 감지 — 동일 에이전트 재시도를 중단하고 대체 하네스로 전환하거나 리셋 시각까지 대기하십시오",
			}
		}
	}

	// 2. Authentication / expired session -> DO NOT retry without operator re-login.
	for _, kw := range []string{
		"401",
		"unauthorized",
		"authentication_error",
		"invalid_api_key",
		"not logged in",
		"login required",
		"token has expired",
	} {
		if strings.Contains(lower, kw) {
			return FailureClassification{
				State:                 StateAuthExpired,
				RetryableSameDelegate: false,
				RecoveryHint:          "인증 만료 감지 — 해당 하네스 재로그인(claude auth / codex login / agy) 또는 타 대의원 전환이 필요합니다",
			}
		}
	}

	// 3. Transient burst rate limit (429 / RESOURCE_EXHAUSTED without hard quota exhaustion) -> short backoff retryable.
	for _, kw := range []string{
		"429",
		"rate_limit",
		"rate limit",
		"too many requests",
		"resource_exhausted",
		"overloaded_error",
	} {
		if strings.Contains(lower, kw) {
			return FailureClassification{
				State:                 StateRateLimited,
				RetryableSameDelegate: true,
				RecoveryHint:          "단기 호출 제한(429) — 백오프 대기 후 재시도하거나 여유 대의원으로 분산하십시오",
			}
		}
	}

	// 4. Endpoint / local model daemon unreachable -> DO NOT spin retries blindly.
	for _, kw := range []string{
		"connection refused",
		"no such host",
		"network is unreachable",
		"bad gateway",
		"service unavailable",
	} {
		if strings.Contains(lower, kw) {
			return FailureClassification{
				State:                 StateUnreachable,
				RetryableSameDelegate: false,
				RecoveryHint:          "모델 엔드포인트 연결 불가 — 로컬 서버(Ollama/vLLM) 또는 사내 게이트웨이 상태를 확인하십시오",
			}
		}
	}

	return FailureClassification{
		State:                 StateDegraded,
		RetryableSameDelegate: true,
		RecoveryHint:          "실행 오류 발생 — Verify Cell 로그를 확인하십시오",
	}
}

// SuggestFailoverDelegates returns healthy/degraded alternate delegates in the same security Zone,
// ordered with healthy (>15% quota) delegates first.
func SuggestFailoverDelegates(failedDelegate string, targetZone zone.Zone, fleet []DelegateStatus) []string {
	var healthy, degraded []string
	seen := make(map[string]bool)
	for _, st := range fleet {
		if st.Delegate == failedDelegate || st.Zone != targetZone || seen[st.Delegate] {
			continue
		}
		switch st.State {
		case StateHealthy:
			seen[st.Delegate] = true
			healthy = append(healthy, st.Delegate)
		case StateDegraded:
			seen[st.Delegate] = true
			degraded = append(degraded, st.Delegate)
		}
	}
	slices.Sort(healthy)
	slices.Sort(degraded)
	return append(healthy, degraded...)
}
