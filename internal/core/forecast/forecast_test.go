package forecast_test

import (
	"testing"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/forecast"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestForecastPriorityAndMonteCarlo(t *testing.T) {
	t.Parallel()
	c, err := caseflow.New("CASE-11", "주문 지연 개선", zone.Secure, 40, 2.0)
	if err != nil {
		t.Fatal(err)
	}
	_ = c.Admit()

	p := &pact.Pact{
		SchemaVersion: 1, PactID: "p1", Revision: 1, CaseID: "CASE-11", Zone: zone.Secure,
		Tasks: []pact.Task{
			{TaskID: "t1", TaskClass: pact.TaskPatchSmall, Seat: "orders-api", Delegate: "codex"},
			{TaskID: "t2", TaskClass: pact.TaskAudit, Seat: "sec", Delegate: "claude", DependsOn: []string{"task:t1"}},
		},
	}

	richHistory := map[forecast.SampleKey][]float64{
		{Seat: "orders-api", TaskClass: pact.TaskPatchSmall, Delegate: "codex"}: {10, 12, 14, 16, 20},
		{Seat: "sec", TaskClass: pact.TaskAudit, Delegate: "claude"}:            {4, 5, 6, 7, 10},
	}
	integ := []float64{2, 3, 3, 4, 5}

	// 1. Priority 1: Even with rich history, Uphill state MUST report StageUphillExploring with no P50/P85.
	upView := forecast.Compute(c, p, nil, richHistory, integ, 42)
	if upView.ETA.Stage != forecast.StageUphillExploring || upView.ETA.P50Minutes != nil || upView.GatesTotal != 0 {
		t.Fatalf("expected uphill_exploring without ETA, got %+v", upView)
	}

	// Move to CrestReview (Pact drafted & awaiting ratification -> Downhill/Crest).
	c.State = caseflow.CrestReview

	// 2. Priority 2: Fewer than 5 samples -> StageColdStart.
	coldView := forecast.Compute(c, p, nil, nil, integ, 42)
	if coldView.ETA.Stage != forecast.StageColdStart || coldView.ETA.P50Minutes != nil || coldView.GatesTotal != 3 || coldView.ETA.RequiredMinSamples != 5 || coldView.ETA.ObservedMinSamples != 0 {
		t.Fatalf("expected cold_start with gates_total=3 and 0/5 samples, got %+v", coldView)
	}

	// 3. Priority 3: N >= 5 across critical path -> StageEmpiricalDownhill via Monte Carlo.
	empView := forecast.Compute(c, p, nil, richHistory, integ, 42)
	if empView.ETA.Stage != forecast.StageEmpiricalDownhill || empView.ETA.P50Minutes == nil || empView.ETA.P85Minutes == nil || empView.ETA.ObservedMinSamples != 5 {
		t.Fatalf("expected empirical_downhill with P50/P85 and observed_min_samples=5, got %+v", empView)
	}
	if *empView.ETA.P50Minutes > *empView.ETA.P85Minutes {
		t.Fatalf("P50 (%d) cannot exceed P85 (%d)", *empView.ETA.P50Minutes, *empView.ETA.P85Minutes)
	}
}
