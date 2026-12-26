package telemetry

import (
	"fmt"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/zone"
)

// HealthState represents the live operational availability of a native Delegate harness + Endpoint + Model.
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

func (s HealthState) Valid() bool {
	switch s {
	case StateHealthy, StateDegraded, StateQuotaExhausted,
		StateRateLimited, StateAuthExpired, StateUnreachable, StateOffline:
		return true
	default:
		return false
	}
}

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

// DelegateStatus tracks the live operational state of a (Zone, Delegate, Endpoint, Model) runtime binding.
type DelegateStatus struct {
	Delegate            string      `json:"delegate"`
	ModelFamily         string      `json:"model_family"`
	Model               string      `json:"model,omitempty"`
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

const LowQuotaWarningPct = 15.0

func (ds *DelegateStatus) ApplyQuotaHeadroom() {
	if ds.Quota.RemainingPct < 0 {
		return
	}
	if ds.Quota.RemainingPct == 0 {
		ds.State = StateQuotaExhausted
		if ds.RecoveryHint == "" {
			ds.RecoveryHint = "쿼터 소진 — 모델 교체(switch_model), 프로바이더 교체(switch_endpoint), 또는 대체 하네스 전환 권장"
		}
		return
	}
	if ds.Quota.RemainingPct <= LowQuotaWarningPct && ds.State == StateHealthy {
		ds.State = StateDegraded
		if ds.RecoveryHint == "" {
			ds.RecoveryHint = "잔여 쿼터 15% 이하 — 장시간 태스크 배정 전 예비 모델/프로바이더 확인 권장"
		}
	}
}

type FailureClassification struct {
	State                 HealthState
	RetryableSameDelegate bool
	RecoveryHint          string
}

// ClassifyDelegateError inspects stderr/stdout failure messages so NERV never wastes retries
// on hard quota exhaustion or expired credentials.
func ClassifyDelegateError(errText string) FailureClassification {
	lower := strings.ToLower(errText)

	for _, kw := range []string{
		"hit your limit",
		"hit your 5-hour limit",
		"usage limit",
		"insufficient_quota",
		"quota reached",
		"quota exceeded",
		"quota_exceeded",
		"quota exhausted",
		"quota_exhausted",
		"billing_hard_limit",
		"credit balance is too low",
		"exceeded your current quota",
	} {
		if strings.Contains(lower, kw) {
			return FailureClassification{
				State:                 StateQuotaExhausted,
				RetryableSameDelegate: false,
				RecoveryHint:          "쿼터 소진 감지 — 동일 구성 재시도를 중단하고 ① 모델 교체, ② 프로바이더(엔드포인트) 교체, 또는 ③ 대체 하네스 전환을 선택하십시오",
			}
		}
	}

	for _, kw := range []string{
		"401",
		"unauthorized",
		"authentication_error",
		"authentication expired",
		"session expired",
		"oauth2: token expired",
		"invalid_api_key",
		"not logged in",
		"login required",
		"token has expired",
	} {
		if strings.Contains(lower, kw) {
			return FailureClassification{
				State:                 StateAuthExpired,
				RetryableSameDelegate: false,
				RecoveryHint:          "인증 만료 감지 — 다른 인가 프로바이더(엔드포인트)로 전환하거나 하네스 재로그인이 필요합니다",
			}
		}
	}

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
				RecoveryHint:          "단기 호출 제한(429) — 백오프 대기 또는 경량 모델/타 프로바이더로 전환하십시오",
			}
		}
	}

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
				RecoveryHint:          "모델 엔드포인트 연결 불가 — 예비 프로바이더(엔드포인트)로 전환하거나 게이트웨이를 점검하십시오",
			}
		}
	}

	return FailureClassification{
		State:                 StateDegraded,
		RetryableSameDelegate: true,
		RecoveryHint:          "실행 오류 발생 — Verify Cell 로그를 확인하십시오",
	}
}

// RecoveryAxis distinguishes the 3 ways an operator can recover from quota/provider/agent issues.
type RecoveryAxis string

const (
	AxisSwitchModel    RecoveryAxis = "switch_model"    // keep harness & provider, switch model tier
	AxisSwitchEndpoint RecoveryAxis = "switch_endpoint" // keep harness, switch provider/endpoint profile
	AxisSwitchDelegate RecoveryAxis = "switch_delegate" // switch to another healthy CLI harness
)

// RecoveryAction describes one concrete, zone-safe failover choice presented to the manager.
type RecoveryAction struct {
	OptionID string       `json:"option_id"`
	Axis     RecoveryAxis `json:"axis"`
	Delegate string       `json:"delegate"`
	Endpoint string       `json:"endpoint,omitempty"`
	Model    string       `json:"model,omitempty"`
	Label    string       `json:"label"`
}

// SuggestFailoverDelegates returns healthy/degraded alternate delegates in the same security Zone.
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

// SuggestRecoveryPlan builds a 3-axis recovery menu ordered from least disruptive to broadest:
//  1. Model switch on the same harness/endpoint (when fallbackModel != "" and differs from currentModel)
//  2. Provider/Endpoint switch on the same harness (zone-approved alternate EndpointProfiles)
//  3. Alternate healthy CLI Delegate harness in the same Zone
func SuggestRecoveryPlan(
	targetZone zone.Zone,
	currentDelegate, currentEndpoint, currentModel string,
	endpoints []zone.EndpointProfile,
	fleet []DelegateStatus,
) []RecoveryAction {
	var actions []RecoveryAction

	// 1. Model switch on current endpoint if fallback_model is configured and different.
	for _, ep := range endpoints {
		if ep.Name == currentEndpoint && ep.FallbackModel != "" && ep.FallbackModel != currentModel {
			actions = append(actions, RecoveryAction{
				OptionID: "switch_model:" + ep.FallbackModel,
				Axis:     AxisSwitchModel,
				Delegate: currentDelegate,
				Endpoint: currentEndpoint,
				Model:    ep.FallbackModel,
				Label:    fmt.Sprintf("모델 교체: '%s' 유지, 모델을 '%s'로 전환", currentDelegate, ep.FallbackModel),
			})
		}
	}

	// 2. Provider/Endpoint switch on current delegate (strictly enforcing Zone seat-binding rules!).
	sortedEPs := slices.Clone(endpoints)
	slices.SortFunc(sortedEPs, func(a, b zone.EndpointProfile) int {
		return strings.Compare(a.Name, b.Name)
	})
	for _, ep := range sortedEPs {
		if ep.Name == currentEndpoint {
			continue
		}
		if zone.ValidateSeatBinding(targetZone, ep) != nil {
			continue
		}
		actions = append(actions, RecoveryAction{
			OptionID: "switch_endpoint:" + ep.Name,
			Axis:     AxisSwitchEndpoint,
			Delegate: currentDelegate,
			Endpoint: ep.Name,
			Model:    currentModel,
			Label:    fmt.Sprintf("프로바이더 교체: '%s' 유지, 엔드포인트를 '%s'로 전환", currentDelegate, ep.Name),
		})
	}

	// 3. Delegate harness switch in the same Zone.
	for _, cand := range SuggestFailoverDelegates(currentDelegate, targetZone, fleet) {
		actions = append(actions, RecoveryAction{
			OptionID: "failover_" + cand,
			Axis:     AxisSwitchDelegate,
			Delegate: cand,
			Endpoint: currentEndpoint,
			Label:    fmt.Sprintf("하네스 교체: 실행기를 '%s'로 전환", cand),
		})
	}
	return actions
}
