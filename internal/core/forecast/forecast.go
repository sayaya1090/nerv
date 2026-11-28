package forecast

import (
	"math"
	"math/rand/v2"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/pact"
)

// Stage identifies the forecasting maturity tier in strict priority order:
// StageUphillExploring (1st) > StageColdStart (2nd) > StageEmpiricalDownhill (3rd).
type Stage string

const (
	StageUphillExploring   Stage = "uphill_exploring"
	StageColdStart         Stage = "cold_start"
	StageEmpiricalDownhill Stage = "empirical_downhill"
)

const (
	MinEmpiricalSamples   = 5
	DefaultSimTrials      = 1000
	MinCalibrationSamples = 5
	MinAcceptableP85Hit   = 0.65
)

// CalibrationSample records one past forecast's P85 prediction vs actual elapsed minutes.
type CalibrationSample struct {
	PredictedP85Minutes int     `json:"predicted_p85_minutes"`
	ActualMinutes       float64 `json:"actual_minutes"`
}

// ETA holds the discriminated forecast details (docs/CONTRACTS.md §5.3).
// P50/P85 are populated ONLY in StageEmpiricalDownhill.
type ETA struct {
	Stage               Stage    `json:"stage"`
	Method              string   `json:"method,omitempty"`
	RequiredMinSamples  int      `json:"required_min_samples,omitempty"`
	ObservedMinSamples  int      `json:"observed_min_samples,omitempty"`
	P50Minutes          *int     `json:"p50_minutes,omitempty"`
	P85Minutes          *int     `json:"p85_minutes,omitempty"`
	EvidenceSecured     *bool    `json:"evidence_secured,omitempty"`
	CalibrationHitRate  *float64 `json:"calibration_hit_rate,omitempty"`
	CalibrationDegraded bool     `json:"calibration_degraded,omitempty"`
	Note                string   `json:"note"`
}

// View is the complete ForecastView returned to CLI and Web Console.
// AtRisk is represented directly by HillPosition == caseflow.AtRisk without duplicate boolean fields.
type View struct {
	CaseID       string             `json:"case_id"`
	HillPosition caseflow.HillState `json:"hill_position"`
	GatesPassed  int                `json:"gates_passed"`
	GatesTotal   int                `json:"gates_total"`
	Appetite     caseflow.Appetite  `json:"appetite"`
	ETA          ETA                `json:"eta"`
}

// SampleKey indexes historical duration samples in minutes by (Seat, TaskClass, Delegate).
type SampleKey struct {
	Seat      string
	TaskClass pact.TaskClass
	Delegate  string
}

// Compute evaluates the strict 3-stage forecast priority and runs a 1,000-trial Monte Carlo
// critical-path convolution when empirical samples (N >= 5) exist for all remaining tasks.
func Compute(
	c *caseflow.Case,
	ratifiedPact *pact.Pact,
	completedTasks map[string]bool,
	historyMinutes map[SampleKey][]float64,
	integrationSamples []float64,
	seed uint64,
) View {
	v := View{
		CaseID:       c.ID,
		HillPosition: c.State,
		Appetite:     c.Appetite,
	}

	// Priority 1: Uphill (before Pact ratification) never fabricates a clock ETA or gate count.
	if c.State.IsUphill() || ratifiedPact == nil {
		ev := c.EvidenceSecured
		v.GatesPassed = 0
		v.GatesTotal = 0
		v.ETA = ETA{
			Stage:           StageUphillExploring,
			EvidenceSecured: &ev,
			Note:            "헌장 확정 전 오르막 탐색 구간 — 완료 시각 대신 서킷 브레이커 잔여 예산만 표시",
		}
		return v
	}

	// GatesTotal = Pact task count + 1 coordinator Integration Gate.
	v.GatesTotal = len(ratifiedPact.Tasks) + 1
	passed := 0
	for _, t := range ratifiedPact.Tasks {
		if completedTasks[t.TaskID] {
			passed++
		}
	}
	if c.State == caseflow.Verified || c.State == caseflow.Closed {
		passed = v.GatesTotal
	}
	v.GatesPassed = passed

	// Check sample counts across all incomplete tasks (Priority 2: Cold Start if any N < 5).
	minSamples := math.MaxInt
	incompleteCount := 0
	for _, t := range ratifiedPact.Tasks {
		if completedTasks[t.TaskID] {
			continue
		}
		incompleteCount++
		samples := historyMinutes[SampleKey{Seat: t.Seat, TaskClass: t.TaskClass, Delegate: t.Delegate}]
		if len(samples) < minSamples {
			minSamples = len(samples)
		}
	}
	if incompleteCount == 0 {
		minSamples = len(integrationSamples)
	}
	if minSamples < MinEmpiricalSamples {
		if minSamples == math.MaxInt {
			minSamples = 0
		}
		v.ETA = ETA{
			Stage:              StageColdStart,
			RequiredMinSamples: MinEmpiricalSamples,
			ObservedMinSamples: minSamples,
			Note:               "유사 태스크 완료 표본 5건 미만(콜드 스타트) — 예산 타이머 및 관문 진행도만 표시",
		}
		return v
	}

	// Priority 3: Monte Carlo critical-path simulation (1,000 trials).
	rng := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
	totals := make([]float64, DefaultSimTrials)
	for trial := range DefaultSimTrials {
		finishTime := make(map[string]float64, len(ratifiedPact.Tasks))
		var criticalMax float64
		for len(finishTime) < len(ratifiedPact.Tasks) {
			for _, t := range ratifiedPact.Tasks {
				if _, done := finishTime[t.TaskID]; done {
					continue
				}
				var depFinish float64
				ready := true
				for _, dep := range t.DependsOn {
					if strings.HasPrefix(dep, "decision:") {
						continue
					}
					depID := strings.TrimPrefix(dep, "task:")
					f, ok := finishTime[depID]
					if !ok {
						ready = false
						break
					}
					if f > depFinish {
						depFinish = f
					}
				}
				if !ready {
					continue
				}
				var dur float64
				if !completedTasks[t.TaskID] {
					samples := historyMinutes[SampleKey{Seat: t.Seat, TaskClass: t.TaskClass, Delegate: t.Delegate}]
					dur = samples[rng.IntN(len(samples))]
				}
				tf := depFinish + dur
				finishTime[t.TaskID] = tf
				if tf > criticalMax {
					criticalMax = tf
				}
			}
		}
		var integDur float64
		if c.State != caseflow.Verified && c.State != caseflow.Closed && len(integrationSamples) > 0 {
			integDur = integrationSamples[rng.IntN(len(integrationSamples))]
		}
		totals[trial] = criticalMax + integDur
	}

	slices.Sort(totals)
	p50 := int(math.Ceil(totals[int(float64(DefaultSimTrials)*0.50)-1]))
	p85 := int(math.Ceil(totals[int(float64(DefaultSimTrials)*0.85)-1]))

	v.ETA = ETA{
		Stage:              StageEmpiricalDownhill,
		Method:             "monte_carlo_1000",
		RequiredMinSamples: MinEmpiricalSamples,
		ObservedMinSamples: minSamples,
		P50Minutes:         &p50,
		P85Minutes:         &p85,
		Note:               "미완료 임계 경로 몬테카를로 1,000회 합성 시뮬레이션 기준",
	}
	return v
}

// ComputeCalibrated wraps Compute with empirical P85 hit-rate calibration: if >= 5 historical
// forecasts exist and actual completions fell within P85 less than 65% of the time, it automatically
// demotes Stage 2 back to Stage 0 (cold_start) rather than displaying uncalibrated numbers.
func ComputeCalibrated(
	c *caseflow.Case,
	ratifiedPact *pact.Pact,
	completedTasks map[string]bool,
	historyMinutes map[SampleKey][]float64,
	integrationSamples []float64,
	calibration []CalibrationSample,
	seed uint64,
) View {
	v := Compute(c, ratifiedPact, completedTasks, historyMinutes, integrationSamples, seed)
	if v.ETA.Stage != StageEmpiricalDownhill || len(calibration) < MinCalibrationSamples {
		return v
	}
	hits := 0
	for _, cs := range calibration {
		if cs.ActualMinutes <= float64(cs.PredictedP85Minutes) {
			hits++
		}
	}
	rate := float64(hits) / float64(len(calibration))
	if rate < MinAcceptableP85Hit {
		v.ETA = ETA{
			Stage:               StageColdStart,
			RequiredMinSamples:  MinEmpiricalSamples,
			ObservedMinSamples:  v.ETA.ObservedMinSamples,
			CalibrationHitRate:  &rate,
			CalibrationDegraded: true,
			Note:                "과거 P85 적중률 미달(보정 이탈) — 신뢰 회복 전까지 예산 타이머 및 관문 모드로 자동 강등",
		}
		return v
	}
	v.ETA.CalibrationHitRate = &rate
	return v
}
