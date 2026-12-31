// Package organalysis defines the read-only organization analysis v1 projection.
package organalysis

type Request struct {
	V         int             `json:"v"`
	Kind      string          `json:"kind"`
	Impact    *ImpactInput    `json:"impact,omitempty"`
	Diagnosis *DiagnosisInput `json:"diagnosis,omitempty"`
}
type Result struct {
	V         int        `json:"v"`
	Kind      string     `json:"kind"`
	Impact    *Impact    `json:"impact,omitempty"`
	Diagnosis *Diagnosis `json:"diagnosis,omitempty"`
}
type Session struct {
	Harness          string   `json:"harness"`
	SeatID           string   `json:"seat"`
	Areas            []string `json:"areas,omitempty"`
	RunCount         int      `json:"runs"`
	ReuseCount       int      `json:"reuse"`
	InterruptedCount int      `json:"interrupted"`
	CreationCount    int      `json:"created"`
}
type Observation struct {
	Completed             bool     `json:"completed"`
	ExecWaitMS            *float64 `json:"wait_ms"`
	CostUSD               *float64 `json:"cost_usd"`
	Tokens                *int     `json:"tokens"`
	Reworked              *bool    `json:"reworked"`
	HandoffRoundTrips     int      `json:"handoffs"`
	OperatorInterventions int      `json:"interventions"`
	MaxCostUSD            float64  `json:"budget"`
	Models                []string `json:"models,omitempty"`
	Harnesses             []string `json:"harnesses,omitempty"`
}
type ImpactInput struct {
	Before     []Observation `json:"before"`
	After      []Observation `json:"after"`
	MinSamples int           `json:"min_samples"`
	Sessions   []Session     `json:"sessions,omitempty"`
	Recent     []Session     `json:"recent,omitempty"`
}
type Impact struct {
	Before         OrgImpactMetrics      `json:"before"`
	After          OrgImpactMetrics      `json:"after"`
	Delta          OrgImpactDelta        `json:"delta"`
	Confounders    []OrgImpactConfounder `json:"confounders"`
	Verdict        string                `json:"verdict"`
	Recommendation string                `json:"recommendation"`
	Summary        string                `json:"recommendation_summary"`
	Advice         string                `json:"reader_advice,omitempty"`
}
type DiagnosisInput struct {
	MinSamples           int                `json:"min_samples"`
	ConfirmedCaseSamples int                `json:"confirmed"`
	MissingCoverageRate  *float64           `json:"missing_rate"`
	Domains              []OrgDomainSummary `json:"domains"`
	Seats                []OrgSeatLoadRow   `json:"seats"`
	CouplingPairs        []OrgCouplingPair  `json:"pairs"`
}
type OrgDomainSummary struct {
	DomainID  string               `json:"domain"`
	Area      string               `json:"area"`
	CaseCount int                  `json:"cases"`
	Seats     map[string]int       `json:"seats"`
	Sessions  map[string][]Session `json:"sessions,omitempty"`
}
type OrgSeatLoadRow struct {
	SeatID          string `json:"seat"`
	CaseCount       int    `json:"cases"`
	ExecutionWaitMS *int64 `json:"wait_ms"`
	RetryCount      int    `json:"retries"`
	ReworkCount     int    `json:"reworks"`
	CompactionCount *int   `json:"compactions"`
}
type OrgCouplingPair struct {
	FromDomain  string   `json:"from"`
	ToDomain    string   `json:"to"`
	FromToRatio *float64 `json:"ab"`
	ToFromRatio *float64 `json:"ba"`
}
type Diagnosis struct {
	Action       string              `json:"recommended_action"`
	Summary      string              `json:"summary"`
	Factors      []OrgDecisionFactor `json:"decision_factors"`
	Alternatives []OrgAlternative    `json:"alternatives"`
	Counter      []string            `json:"counter_evidence"`
	Split        string              `json:"split,omitempty"`
	Ratio        *float64            `json:"ratio,omitempty"`
	Overloaded   string              `json:"overloaded,omitempty"`
	Insufficient bool                `json:"insufficient_samples"`
}
type OrgImpactMetrics struct {
	TotalCases             int      `json:"total_cases"`
	CompletedCases         int      `json:"completed_cases"`
	AvgExecWaitMS          *float64 `json:"avg_exec_wait_ms"`
	CostPerCompletedUSD    *float64 `json:"cost_per_completed_case_usd"`
	TokensPerCompletedCase *float64 `json:"tokens_per_completed_case"`
	ReworkRate             *float64 `json:"rework_rate"`
	HandoffRoundTrips      *int     `json:"handoff_round_trips"`
	OperatorInterventions  *int     `json:"operator_interventions"`
	ModelsObserved         []string `json:"models_observed,omitempty"`
	HarnessesObserved      []string `json:"harnesses_observed,omitempty"`
}

// OrgImpactDelta records before-to-after changes (negative means reduction/improvement).
type OrgImpactDelta struct {
	AvgExecWaitDeltaMS         *float64 `json:"avg_exec_wait_delta_ms"`
	AvgExecWaitDeltaPct        *float64 `json:"avg_exec_wait_delta_pct"`
	CostPerCompletedDeltaUSD   *float64 `json:"cost_per_completed_case_delta_usd"`
	CostPerCompletedDeltaPct   *float64 `json:"cost_per_completed_case_delta_pct"`
	TokensPerCompletedDelta    *float64 `json:"tokens_per_completed_case_delta"`
	TokensPerCompletedDeltaPct *float64 `json:"tokens_per_completed_case_delta_pct"`
	ReworkRateDelta            *float64 `json:"rework_rate_delta"`
	HandoffRoundTripsDelta     *int     `json:"handoff_round_trips_delta"`
	OperatorInterventionsDelta *int     `json:"operator_interventions_delta"`
}

// OrgImpactConfounder flags factors that affect causal interpretation of before/after changes.
type OrgImpactConfounder struct {
	Kind     string         `json:"kind"`     // model_or_harness_changed | volume_shift | low_sample_size | difficulty_shift
	Severity string         `json:"severity"` // warn | info
	Summary  string         `json:"summary"`
	Details  map[string]any `json:"details,omitempty"`
}
type OrgAlternative struct {
	Option          string `json:"option"` // "keep_current" | "multi_session" | "provision_seat"
	Summary         string `json:"summary"`
	ExpectedBenefit string `json:"expected_benefit"`
	ExpectedCost    string `json:"expected_cost"`
	Limitations     string `json:"limitations"`
	Recommended     bool   `json:"recommended,omitempty"`
}
type OrgDecisionFactor struct {
	DomainID string  `json:"domain_id,omitempty"`
	SeatID   string  `json:"seat_id,omitempty"`
	Metric   string  `json:"metric"`
	Observed string  `json:"observed"`
	Favors   string  `json:"favors"` // "provision_seat" | "multi_session" | "keep"
	Impact   float64 `json:"impact"`
	Summary  string  `json:"summary"`
}
