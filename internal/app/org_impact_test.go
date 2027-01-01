package app

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type stubSpecializedSessionStatsProvider struct {
	rows []port.SpecializedSessionStat
	err  error
}

func (p *stubSpecializedSessionStatsProvider) ListSpecializedSessionStats(_ context.Context, _ zone.Zone, _ string, _ []string, _, _ time.Time) ([]port.SpecializedSessionStat, error) {
	if p.err != nil {
		return nil, p.err
	}
	return p.rows, nil
}

func appendImpactTestCase(t *testing.T, store *jsonl.Store, cid string, z zone.Zone, wsID, repoID, seatID string, openedAt time.Time, waitMS float64, tokens int, costUSD *float64, model, harness string, reworked bool, handoffs int, interventions int, completed bool) {
	t.Helper()
	ctx := context.Background()
	openData, _ := json.Marshal(map[string]any{
		"case_id":       cid,
		"goal":          "impact test " + cid,
		"zone":          z,
		"max_minutes":   60,
		"max_cost_usd":  5.0,
		"assigned_seat": seatID,
		"repo_id":       repoID,
		"workspace_id":  wsID,
	})
	if _, err := store.AppendCase(ctx, cid, ledger.Event{
		Type: ledger.CaseOpened, Zone: z, TS: openedAt,
		Actor: ledger.Actor{Kind: "manager", ID: "op"}, Data: openData,
	}); err != nil {
		t.Fatalf("append case.opened %s: %v", cid, err)
	}
	cellPayload := map[string]any{
		"run_id":       "run-" + cid,
		"task_id":      "task-1",
		"seat_id":      seatID,
		"delegate":     harness,
		"model_family": model,
		"tokens_used":  tokens,
		"duration_ms":  int64(2000),
		"exec_wait_ms": waitMS,
	}
	if costUSD != nil {
		cellPayload["cost_usd"] = *costUSD
	}
	cellData, _ := json.Marshal(cellPayload)
	if _, err := store.AppendCase(ctx, cid, ledger.Event{
		Type: ledger.CellCompleted, Zone: z, TS: openedAt.Add(time.Minute),
		Actor: ledger.Actor{Kind: "seat", ID: seatID}, Data: cellData,
	}); err != nil {
		t.Fatalf("append cell.completed %s: %v", cid, err)
	}
	if reworked {
		gateData, _ := json.Marshal(map[string]any{"passed": false, "runner": "go-test"})
		_, _ = store.AppendCase(ctx, cid, ledger.Event{
			Type: ledger.GateEvaluated, Zone: z, TS: openedAt.Add(2 * time.Minute),
			Actor: ledger.Actor{Kind: "coordinator", ID: "coord"}, Data: gateData,
		})
	}
	for i := 0; i < handoffs; i++ {
		_, _ = store.AppendCase(ctx, cid, ledger.Event{
			Type: ledger.HandoffRated, Zone: z, TS: openedAt.Add(3 * time.Minute),
			Actor: ledger.Actor{Kind: "seat", ID: seatID}, Data: json.RawMessage(`{"rating":4}`),
		})
	}
	for i := 0; i < interventions; i++ {
		_, _ = store.AppendCase(ctx, cid, ledger.Event{
			Type: ledger.DecisionResolved, Zone: z, TS: openedAt.Add(4 * time.Minute),
			Actor: ledger.Actor{Kind: "manager", ID: "op"}, Data: json.RawMessage(`{"decision_id":"d1","option":"approve"}`),
		})
	}
	if completed {
		_, _ = store.AppendCase(ctx, cid, ledger.Event{
			Type: ledger.CaseClosed, Zone: z, TS: openedAt.Add(5 * time.Minute),
			Actor: ledger.Actor{Kind: "coordinator", ID: "coord"}, Data: json.RawMessage(`{"state":"verified"}`),
		})
	}
}

func appendProvisionCompleted(t *testing.T, store *jsonl.Store, z zone.Zone, provID, seatID, wsID, repoID string, appliedAt time.Time) {
	t.Helper()
	data, _ := json.Marshal(map[string]any{
		"provision_id":  provID,
		"proposal_id":   "prop-" + provID,
		"seat_id":       seatID,
		"workspace_ids": []string{wsID},
		"repo_id":       repoID,
		"applied_at":    appliedAt,
	})
	if _, err := store.AppendGlobal(context.Background(), z, ledger.Event{
		Type:  ledger.Type(orgProvisionCompletedEventType),
		Zone:  z,
		TS:    appliedAt,
		Actor: ledger.Actor{Kind: "manager", ID: "admin"},
		Data:  data,
	}); err != nil {
		t.Fatalf("append org.provision.completed: %v", err)
	}
}

func floatPtr(v float64) *float64 { return &v }

func TestEvaluateOrgImpact_BeforeAfterImprovementAndSpecializedStats(t *testing.T) {
	t.Parallel()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	svc := NewService(store, nil)
	svc.WithWorkspaces(map[string]workspace.Workspace{
		"ws-nerv": {ID: "ws-nerv", Repositories: []string{"nerv"}, Seats: []string{"seat-core", "seat-ide"}},
	})

	appliedAt := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	now := appliedAt.Add(15 * 24 * time.Hour)
	appendProvisionCompleted(t, store, zone.Secure, "orgprov_001", "seat-ide", "ws-nerv", "nerv", appliedAt)

	// Shared seats and repositories do not grant access to unscoped or foreign cases.
	for i, space := range []string{"", "other"} {
		appendImpactTestCase(t, store, "CASE-foreign-"+string(rune('0'+i)), zone.Secure, space, "nerv", "seat-core", appliedAt.Add(-time.Hour), 99999, 4000, floatPtr(20), "foreign", "foreign", false, 0, 0, true)
	}
	// Before: 3 completed cases with higher wait, cost, rework, handoffs, interventions.
	for i := 1; i <= 3; i++ {
		appendImpactTestCase(t, store, "CASE-B"+string(rune('0'+i)), zone.Secure, "ws-nerv", "nerv", "seat-core",
			appliedAt.Add(-time.Duration(i*3)*24*time.Hour), 12000, 4000, floatPtr(2.0), "gemini-2.5", "magi",
			i <= 2, 2, 2, true)
	}
	// After: 3 completed cases with lower wait, cost, rework, handoffs, interventions (same model/harness).
	for i := 1; i <= 3; i++ {
		appendImpactTestCase(t, store, "CASE-A"+string(rune('0'+i)), zone.Secure, "ws-nerv", "nerv", "seat-ide",
			appliedAt.Add(time.Duration(i*3)*24*time.Hour), 4000, 2000, floatPtr(0.8), "gemini-2.5", "magi",
			false, 0, 1, true)
	}

	// 1. Without specialized session provider: works cleanly with supported=false.
	repNoStats, err := svc.EvaluateOrgImpact(context.Background(), OrgImpactRequest{Analysis: analysisFixture(t, "improved"),
		Zone: zone.Secure, WorkspaceID: "ws-nerv", WindowDays: 30, Now: now,
	})
	if err != nil {
		t.Fatalf("EvaluateOrgImpact without provider: %v", err)
	}
	if repNoStats.LLMCalls != 0 {
		t.Fatalf("expected 0 LLM calls, got %d", repNoStats.LLMCalls)
	}
	if repNoStats.SpecializedStatsSupported {
		t.Fatalf("expected specialized_session_stats_supported=false without provider")
	}
	if repNoStats.Verdict != "improved" || repNoStats.Recommendation != "keep_current" {
		t.Fatalf("expected improved/keep_current, got %s/%s", repNoStats.Verdict, repNoStats.Recommendation)
	}
	if repNoStats.Delta == nil || repNoStats.Delta.AvgExecWaitDeltaMS == nil || *repNoStats.Delta.AvgExecWaitDeltaMS >= 0 {
		t.Fatalf("expected negative wait delta, got %+v", repNoStats.Delta)
	}
	if repNoStats.Delta.CostPerCompletedDeltaUSD == nil || *repNoStats.Delta.CostPerCompletedDeltaUSD >= 0 {
		t.Fatalf("expected negative cost delta, got %+v", repNoStats.Delta)
	}
	if repNoStats.Delta.ReworkRateDelta == nil || *repNoStats.Delta.ReworkRateDelta >= 0 {
		t.Fatalf("expected negative rework delta, got %+v", repNoStats.Delta)
	}
	if repNoStats.Delta.HandoffRoundTripsDelta == nil || *repNoStats.Delta.HandoffRoundTripsDelta >= 0 {
		t.Fatalf("expected negative handoff delta, got %+v", repNoStats.Delta)
	}
	if repNoStats.Delta.OperatorInterventionsDelta == nil || *repNoStats.Delta.OperatorInterventionsDelta >= 0 {
		t.Fatalf("expected negative intervention delta, got %+v", repNoStats.Delta)
	}

	// 2. With optional MAGI specialized session provider: includes permitted summary metadata only.
	svc.WithSpecializedSessionStatsProvider(&stubSpecializedSessionStatsProvider{
		rows: []port.SpecializedSessionStat{
			{
				Harness:      "magi",
				SessionKey:   "spec-ide-1",
				SeatID:       "seat-ide",
				Topic:        "IDE protocol integration",
				ReuseCount:   11,
				Scope:        "internal/ide",
				TokensUsed:   18500,
				CostUSD:      floatPtr(0.42),
				EvidenceRefs: []string{"CASE-A1", "hub://docs/ide-spec"},
			},
		},
	})
	repWithStats, err := svc.EvaluateOrgImpact(context.Background(), OrgImpactRequest{Analysis: analysisFixture(t, "sessions"),
		Zone: zone.Secure, WorkspaceID: "ws-nerv", WindowDays: 30, Now: now,
	})
	if err != nil {
		t.Fatalf("EvaluateOrgImpact with provider: %v", err)
	}
	if !repWithStats.SpecializedStatsSupported || len(repWithStats.SpecializedSessions) != 1 {
		t.Fatalf("expected 1 specialized session stat, got supported=%v len=%d", repWithStats.SpecializedStatsSupported, len(repWithStats.SpecializedSessions))
	}
	if repWithStats.SpecializedSessions[0].Topic != "IDE protocol integration" || repWithStats.SpecializedSessions[0].ReuseCount != 11 {
		t.Fatalf("unexpected specialized session stat: %+v", repWithStats.SpecializedSessions[0])
	}
}

func TestEvaluateOrgImpact_ConfoundersDegradedAndNilPreserving(t *testing.T) {
	t.Parallel()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	svc := NewService(store, nil)
	svc.WithWorkspaces(map[string]workspace.Workspace{
		"ws-nerv": {ID: "ws-nerv", Repositories: []string{"nerv"}, Seats: []string{"seat-core", "seat-new"}},
	})

	appliedAt := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	now := appliedAt.Add(15 * 24 * time.Hour)
	appendProvisionCompleted(t, store, zone.Secure, "orgprov_002", "seat-new", "ws-nerv", "nerv", appliedAt)

	// Before: 2 cases (no cost recorded -> cost must stay nil!), model A.
	appendImpactTestCase(t, store, "CASE-C1", zone.Secure, "ws-nerv", "nerv", "seat-core",
		appliedAt.Add(-5*24*time.Hour), 3000, 1500, nil, "model-v1", "claude", false, 0, 0, true)
	appendImpactTestCase(t, store, "CASE-C2", zone.Secure, "ws-nerv", "nerv", "seat-core",
		appliedAt.Add(-2*24*time.Hour), 3500, 1600, nil, "model-v1", "claude", false, 0, 0, true)

	// After: 4 cases (+100% volume shift), model changed to model-v2, degraded wait/rework/handoffs.
	for i := 1; i <= 4; i++ {
		appendImpactTestCase(t, store, "CASE-D"+string(rune('0'+i)), zone.Secure, "ws-nerv", "nerv", "seat-new",
			appliedAt.Add(time.Duration(i*2)*24*time.Hour), 9000, 3200, nil, "model-v2", "claude", true, 3, 2, true)
	}

	rep, err := svc.EvaluateOrgImpact(context.Background(), OrgImpactRequest{Analysis: analysisFixture(t, "confounded"),
		Zone: zone.Secure, WorkspaceID: "ws-nerv", WindowDays: 30, Now: now,
	})
	if err != nil {
		t.Fatalf("EvaluateOrgImpact: %v", err)
	}
	if rep.Before == nil || rep.Before.CostPerCompletedUSD != nil {
		t.Fatalf("missing cost metric must stay nil, never 0: %+v", rep.Before)
	}
	if rep.Recommendation != "review_keep_or_reassign" {
		t.Fatalf("expected recommendation review_keep_or_reassign, got %q (verdict=%q)", rep.Recommendation, rep.Verdict)
	}
	kinds := map[string]bool{}
	for _, c := range rep.Confounders {
		kinds[c.Kind] = true
	}
	for _, want := range []string{"model_or_harness_changed", "volume_shift", "low_sample_size"} {
		if !kinds[want] {
			t.Fatalf("expected confounder %q, got %+v", want, rep.Confounders)
		}
	}
}

func TestOrgImpactNoFallback(t *testing.T) {
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(store, nil)
	svc.WithWorkspaces(map[string]workspace.Workspace{"one": {ID: "one"}})
	fn := analysisFixture(t, "unexpected")
	for _, req := range []OrgImpactRequest{
		{Zone: zone.Secure, WorkspaceID: "one"},
		{Zone: zone.Secure, WorkspaceID: "other", Analysis: fn},
		{Zone: zone.Secure, Analysis: fn},
		{Zone: zone.Open, WorkspaceID: "one", Analysis: fn},
	} {
		if _, err := svc.EvaluateOrgImpact(t.Context(), req); err != ErrCapabilityDenied {
			t.Fatalf("expected denial: %v", err)
		}
	}
	rep, err := svc.EvaluateOrgImpact(t.Context(), OrgImpactRequest{Zone: zone.Secure, WorkspaceID: "one", Analysis: fn})
	if err != nil || rep.Verdict != "" || rep.Recommendation != "" || rep.Before != nil || rep.After != nil {
		t.Fatalf("empty report: %+v %v", rep, err)
	}
}
