package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/work"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type stubRoutineDelegate struct{}

func (stubRoutineDelegate) Name() string        { return "agy" }
func (stubRoutineDelegate) ModelFamily() string { return "gemini" }
func (stubRoutineDelegate) Probe(context.Context) (port.ProbeResult, error) {
	return port.ProbeResult{}, nil
}
func (stubRoutineDelegate) Consult(context.Context, port.ConsultRequest) (port.RunOutput, error) {
	return port.RunOutput{}, nil
}
func (stubRoutineDelegate) Execute(context.Context, port.ExecuteRequest) (port.RunOutput, error) {
	return port.RunOutput{}, nil
}
func (stubRoutineDelegate) Verify(context.Context, port.VerifyRequest) (port.RunOutput, error) {
	return port.RunOutput{}, nil
}
func (stubRoutineDelegate) Interrupt(context.Context, string) error { return nil }
func (stubRoutineDelegate) TemplateCapabilities() []archetype.Capability {
	return []archetype.Capability{archetype.CapWebEgress, archetype.CapRepoRead, archetype.CapCellWrite}
}

func setupRoutineTestService(t *testing.T) (*app.Service, string) {
	t.Helper()
	root := t.TempDir()
	st, err := jsonl.New(root)
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, declass.New()).
		WithDeploymentTier("hybrid-zones").
		WithExecutionEngine(nil, nil, map[string]port.DelegateAdapter{"agy": stubRoutineDelegate{}})

	ctx := context.Background()
	openEP := zone.EndpointProfile{Name: "open-ep", Zone: zone.Open, BaseURL: "https://api.example.com", Harnesses: []string{"agy"}, Capabilities: []string{"web_egress"}}
	secureEP := zone.EndpointProfile{Name: "secure-ep", Zone: zone.Secure, BaseURL: "https://internal.example.com", ApprovedForSecure: true, Harnesses: []string{"agy"}, Capabilities: []string{"repo_read", "cell_write"}}
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID:            "researcher-open",
		ArchetypeID:       archetype.ExternalResearch,
		Zone:              zone.Open,
		Delegate:          "agy",
		EndpointProfile:   "open-ep",
		AllowedNamespaces: []string{"research/"},
	}, openEP); err != nil {
		t.Fatalf("provision open seat: %v", err)
	}
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID:            "architect-secure",
		ArchetypeID:       archetype.CodeReadWrite,
		Zone:              zone.Secure,
		Delegate:          "agy",
		EndpointProfile:   "secure-ep",
		AllowedNamespaces: []string{"docs/"},
	}, secureEP); err != nil {
		t.Fatalf("provision secure seat: %v", err)
	}
	return svc, root
}

func TestCompanionRoutine_ScheduleParsingAndNextRun(t *testing.T) {
	t.Parallel()
	base := time.Date(2026, 12, 23, 8, 30, 0, 0, time.UTC) // Wednesday

	// Fixed intervals including day suffix.
	next, err := app.NextRoutineRun("24h", base)
	if err != nil {
		t.Fatalf("24h parse failed: %v", err)
	}
	if !next.Equal(base.Add(24 * time.Hour)) {
		t.Fatalf("want %v, got %v", base.Add(24*time.Hour), next)
	}

	next7d, err := app.NextRoutineRun("7d", base)
	if err != nil {
		t.Fatalf("7d parse failed: %v", err)
	}
	if !next7d.Equal(base.Add(7 * 24 * time.Hour)) {
		t.Fatalf("want %v, got %v", base.Add(7*24*time.Hour), next7d)
	}

	// 5-field cron: Monday & Thursday at 09:00 UTC -> next is Thursday 2026-12-24 09:00 UTC.
	nextCron, err := app.NextRoutineRun("0 9 * * 1,4", base)
	if err != nil {
		t.Fatalf("cron parse failed: %v", err)
	}
	wantCron := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	if !nextCron.Equal(wantCron) {
		t.Fatalf("want %v, got %v", wantCron, nextCron)
	}

	// Step cron: every 15 minutes -> 08:45 UTC.
	nextStep, err := app.NextRoutineRun("*/15 * * * *", base)
	if err != nil {
		t.Fatalf("step cron parse failed: %v", err)
	}
	wantStep := time.Date(2026, 12, 23, 8, 45, 0, 0, time.UTC)
	if !nextStep.Equal(wantStep) {
		t.Fatalf("want %v, got %v", wantStep, nextStep)
	}

	// Invalid schedules rejected.
	for _, bad := range []string{"", "30s", "0 9 * *", "99 9 * * *", "abc"} {
		if _, err := app.ParseRoutineSchedule(bad); err == nil {
			t.Fatalf("expected error for invalid schedule %q", bad)
		}
	}
}

func TestCompanionRoutine_ZoneIsolationAndPriorArtifactInjection(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	svc, root := setupRoutineTestService(t)
	st, err := jsonl.New(root)
	if err != nil {
		t.Fatal(err)
	}
	// Seed a SECURE artifact and an OPEN artifact under the same URI to prove open routines never read secure content.
	if err := st.Publish(ctx, port.ArtifactRecord{
		ArtifactURI:  "research/ai-digest",
		Version:      1,
		OriginZone:   zone.Secure,
		ProducerSeat: "architect-secure",
		Content:      "TOP-SECRET-INTERNAL-ROADMAP",
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.Publish(ctx, port.ArtifactRecord{
		ArtifactURI:     "research/ai-digest",
		Version:         1,
		OriginZone:      zone.Open,
		ProducerSeat:    "researcher-open",
		ExternalSourced: true,
		Content:         "# Public AI Digest v1\n- Covered Agent X",
	}); err != nil {
		t.Fatal(err)
	}

	openRt, err := svc.UpsertCompanionRoutine(ctx, app.CompanionRoutine{
		ID:          "weekly-ai-digest",
		SeatID:      "researcher-open",
		WorkspaceID: "nerv",
		Title:       "Weekly AI Digest",
		Enabled:     true,
		Schedule:    "24h",
		Prompt:      "Explore new AI agent releases.",
		ArtifactURI: "research/ai-digest",
	})
	if err != nil {
		t.Fatalf("upsert open routine: %v", err)
	}
	if openRt.Zone != zone.Open {
		t.Fatalf("expected routine zone open, got %s", openRt.Zone)
	}

	if _, err := svc.UpsertCompanionRoutine(ctx, app.CompanionRoutine{
		ID:          "secure-arch-audit",
		SeatID:      "architect-secure",
		WorkspaceID: "nerv",
		Title:       "Secure Arch Audit",
		Enabled:     true,
		Schedule:    "7d",
		Prompt:      "Audit internal architecture.",
		ArtifactURI: "docs/arch-audit",
	}); err != nil {
		t.Fatalf("upsert secure routine: %v", err)
	}

	// Open-zone SchedulerStatus MUST hide secure routines.
	openStatus := svc.SchedulerStatus(zone.Open)
	if len(openStatus.Routines) != 1 || openStatus.Routines[0].ID != "weekly-ai-digest" {
		t.Fatalf("open zone status leaked secure routine: %+v", openStatus.Routines)
	}
	// Secure-zone SchedulerStatus sees both, and seat filter narrows to one.
	secureAll := svc.SchedulerStatus(zone.Secure)
	if len(secureAll.Routines) != 2 {
		t.Fatalf("expected 2 routines in secure status, got %d", len(secureAll.Routines))
	}
	bySeat := svc.ListCompanionRoutines(zone.Secure, "nerv", "researcher-open")
	if len(bySeat) != 1 || bySeat[0].ID != "weekly-ai-digest" {
		t.Fatalf("seat filter failed: %+v", bySeat)
	}

	// Trigger open routine and verify prompt received ONLY open-zone prior artifact excerpt.
	var captured app.RoutineExecutionRequest
	svc.Scheduler().SetRoutineExecutor(func(ctx context.Context, req app.RoutineExecutionRequest) (app.RoutineExecutionResult, error) {
		captured = req
		if err := st.Publish(ctx, port.ArtifactRecord{
			ArtifactURI:     "research/ai-digest",
			Version:         2,
			OriginZone:      zone.Open,
			ProducerSeat:    req.Seat.SeatID,
			ExternalSourced: true,
			Content:         "# Public AI Digest v2\n- Delta: Agent Y",
		}); err != nil {
			return app.RoutineExecutionResult{}, err
		}
		return app.RoutineExecutionResult{Summary: "Published v2 delta"}, nil
	})

	after, err := svc.TriggerRoutineNow(ctx, "weekly-ai-digest")
	if err != nil {
		t.Fatalf("trigger routine: %v", err)
	}
	if !captured.PriorArtifactLoaded || captured.PriorArtifactVer != 1 {
		t.Fatalf("expected prior open artifact v1 loaded, got loaded=%v ver=%d", captured.PriorArtifactLoaded, captured.PriorArtifactVer)
	}
	if strings.Contains(captured.Prompt, "TOP-SECRET-INTERNAL-ROADMAP") {
		t.Fatalf("SECURITY VIOLATION: open routine prompt leaked secure artifact content")
	}
	if !strings.Contains(captured.Prompt, "Covered Agent X") {
		t.Fatalf("expected prior open artifact content in prompt, got:\n%s", captured.Prompt)
	}
	if after.LastStatus != "ok" || after.LastArtifactVersion != 2 || after.RunsTotal != 1 {
		t.Fatalf("unexpected routine state after run: %+v", after)
	}
}

func TestCompanionRoutine_DuplicateLockAndAutoPause(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	svc, _ := setupRoutineTestService(t)

	if _, err := svc.UpsertCompanionRoutine(ctx, app.CompanionRoutine{
		ID:                   "flaky-research",
		SeatID:               "researcher-open",
		Title:                "Flaky Research",
		Enabled:              true,
		Schedule:             "1h",
		Prompt:               "Check upstream.",
		MaxConsecutiveErrors: 2,
	}); err != nil {
		t.Fatal(err)
	}

	// 1. Duplicate-run prevention: two concurrent TriggerRoutineNow calls execute the callback only once.
	started := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	svc.Scheduler().SetRoutineExecutor(func(ctx context.Context, req app.RoutineExecutionRequest) (app.RoutineExecutionResult, error) {
		calls.Add(1)
		close(started)
		<-release
		return app.RoutineExecutionResult{Summary: "ok"}, nil
	})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, _ = svc.TriggerRoutineNow(ctx, "flaky-research")
	}()
	<-started
	// Second concurrent trigger should skip immediately due to inFlight lock.
	_, err := svc.TriggerRoutineNow(ctx, "flaky-research")
	if err != nil {
		t.Fatalf("concurrent trigger returned error: %v", err)
	}
	close(release)
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("expected exactly 1 execution under concurrent trigger, got %d", calls.Load())
	}

	// 2. Consecutive failure auto-pause after 2 failures.
	svc.Scheduler().SetRoutineExecutor(func(ctx context.Context, req app.RoutineExecutionRequest) (app.RoutineExecutionResult, error) {
		return app.RoutineExecutionResult{}, errors.New("upstream 503")
	})
	rt1, err := svc.TriggerRoutineNow(ctx, "flaky-research")
	if err == nil {
		t.Fatal("expected error on 1st failure")
	}
	if rt1.LastStatus != "backoff" || !rt1.Enabled || rt1.AutoPaused {
		t.Fatalf("expected backoff after 1st failure, got %+v", rt1)
	}
	rt2, err := svc.TriggerRoutineNow(ctx, "flaky-research")
	if err == nil {
		t.Fatal("expected error on 2nd failure")
	}
	if rt2.LastStatus != "paused" || rt2.Enabled || !rt2.AutoPaused || rt2.ConsecutiveErrors != 2 {
		t.Fatalf("expected auto-paused after 2nd failure, got %+v", rt2)
	}

	// Re-enabling resets AutoPaused and ConsecutiveErrors.
	reEnabled, err := svc.ToggleCompanionRoutine("flaky-research", true)
	if err != nil {
		t.Fatal(err)
	}
	if !reEnabled.Enabled || reEnabled.AutoPaused || reEnabled.ConsecutiveErrors != 0 || reEnabled.NextRunAt == "" {
		t.Fatalf("expected clean reset on re-enable, got %+v", reEnabled)
	}
}

func TestWorkRoutineInterruptedAndRemoved(t *testing.T) {
	svc, _ := setupRoutineTestService(t)
	ctx := t.Context()
	rt, err := svc.UpsertCompanionRoutine(ctx, app.CompanionRoutine{ID: "audit", SeatID: "architect-secure", Title: "audit", Schedule: "1h", Enabled: true, Prompt: "audit"})
	if err != nil {
		t.Fatal(err)
	}
	sc := svc.Scheduler()
	sc.SetRoutineExecutor(func(context.Context, app.RoutineExecutionRequest) (app.RoutineExecutionResult, error) {
		return app.RoutineExecutionResult{}, context.Canceled
	})
	paused, err := svc.TriggerRoutineNow(ctx, rt.ID)
	if !errors.Is(err, context.Canceled) || paused.Enabled || paused.NextRunAt != "" || !paused.AutoPaused || paused.ConsecutiveErrors != 0 {
		t.Fatalf("unexpected interruption %+v %v", paused, err)
	}
	if paused.CreatedAt != rt.CreatedAt {
		t.Fatal("interruption changed creation time")
	}
	if _, err := svc.ToggleCompanionRoutine(rt.ID, true); err != nil {
		t.Fatal(err)
	}
	sc.SetRoutineExecutor(func(context.Context, app.RoutineExecutionRequest) (app.RoutineExecutionResult, error) {
		return app.RoutineExecutionResult{Summary: "finished"}, svc.DeleteCompanionRoutine(rt.ID)
	})
	finished, err := svc.TriggerRoutineNow(ctx, rt.ID)
	if err != nil {
		t.Fatal(err)
	}
	run, ok := svc.GetRoutineRun(zone.Secure, finished.LastRunID)
	if !ok || run.Attempt != work.Resume || run.PreviousRunID != paused.LastRunID || run.FinishedAt == "" || run.Summary != "finished" || run.RunID == paused.LastRunID || len(svc.ListCompanionRoutines(zone.Secure, "", "")) != 0 {
		t.Fatalf("lost final run %+v", run)
	}
}

type workReply struct{ stubRoutineDelegate }

func (workReply) Consult(context.Context, port.ConsultRequest) (port.RunOutput, error) {
	return port.RunOutput{Text: "에이전트 응답 없음 문구 검토 완료", TokensUsed: 321}, nil
}

func TestWorkRoutineRetryHistory(t *testing.T) {
	ctx := t.Context()
	svc, root := setupRoutineTestService(t)
	propose := false
	rt, err := svc.UpsertCompanionRoutine(ctx, app.CompanionRoutine{ID: "audit", SeatID: "researcher-open", Title: "audit", Schedule: "1h", Enabled: true, Prompt: "audit", ProposeCaseOnError: &propose})
	if err != nil {
		t.Fatal(err)
	}
	failed, err := svc.TriggerRoutineNow(ctx, rt.ID)
	if err == nil || failed.LastStatus != "backoff" {
		t.Fatalf("empty response: %+v %v", failed, err)
	}
	first, ok := svc.GetRoutineRun(zone.Open, failed.LastRunID)
	if !ok || first.Reason != "runtime_unavailable" || first.SessionID == "" || first.Delegate != "agy" || first.InquiryID == "" || first.Attempt != work.Start {
		t.Fatalf("empty reply snapshot: %+v", first)
	}
	svc.WithExecutionEngine(nil, nil, map[string]port.DelegateAdapter{"agy": workReply{}})
	next, err := time.Parse(time.RFC3339, failed.NextRunAt)
	if err != nil {
		t.Fatal(err)
	}
	if ids := svc.Scheduler().EvaluateDueRoutines(ctx, next); len(ids) != 1 {
		t.Fatal(ids)
	}
	st, err := jsonl.New(root)
	if err != nil {
		t.Fatal(err)
	}
	after := app.NewService(st, declass.New())
	view := after.WorkView(zone.Open, "", nil, work.Query{RoutineID: rt.ID}, "all", true)
	if view.Total != 2 || len(view.Runs) != 2 {
		t.Fatal(view)
	}
	for _, r := range view.Runs {
		if r.RunID == first.RunID {
			if r.Error == "" || r.Status == "ok" || r.Reason != first.Reason {
				t.Fatal(r)
			}
		} else if r.PreviousRunID != first.RunID || r.Attempt != work.Retry || r.Trigger != "scheduled" || r.TokensUsed != 321 || r.Status != "ok" || r.SessionID == "" {
			t.Fatal(r)
		}
	}
}

func TestWorkCreatedAtFromLedgerAndRoutineRegistration(t *testing.T) {
	svc, root := setupRoutineTestService(t)
	ctx := t.Context()
	opened, err := svc.OpenCase(ctx, "CASE-978", "work dates", zone.Secure, 10, 1)
	if err != nil {
		t.Fatal(err)
	}
	c, events, err := svc.LoadCaseWithEvents(ctx, opened.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) == 0 || c.CreatedAt == "" || c.CreatedAt != events[0].TS.UTC().Format(time.RFC3339Nano) || opened.CreatedAt != c.CreatedAt {
		t.Fatalf("open=%q replay=%q", opened.CreatedAt, c.CreatedAt)
	}
	st, err := jsonl.New(root)
	if err != nil {
		t.Fatal(err)
	}
	// Append through a second store after warming the projection cache.
	if _, err := st.AppendCase(ctx, c.ID, ledger.Event{
		Type: ledger.CaseReleaseOptionsUpdated, CaseID: c.ID, Zone: c.Zone,
		Data: json.RawMessage(`{"target_release_id":"REL-978"}`),
	}); err != nil {
		t.Fatal(err)
	}
	reloaded, err := svc.LoadCase(ctx, c.ID)
	if err != nil || reloaded.TargetReleaseID != "REL-978" || reloaded.CreatedAt != opened.CreatedAt {
		t.Fatalf("incremental replay: %+v err=%v", reloaded, err)
	}
	const forged = "2000-01-01T00:00:00Z"
	input := app.CompanionRoutine{ID: "audit", SeatID: "architect-secure", Title: "audit", Schedule: "1h", Prompt: "audit", CreatedAt: forged}
	rt, err := svc.UpsertCompanionRoutine(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := time.Parse(time.RFC3339Nano, rt.CreatedAt); err != nil || rt.CreatedAt == forged {
		t.Fatalf("created_at=%q", rt.CreatedAt)
	}
	input.Title = "edited"
	updated, err := svc.UpsertCompanionRoutine(ctx, input)
	if err != nil || updated.CreatedAt != rt.CreatedAt {
		t.Fatalf("edit=%q err=%v", updated.CreatedAt, err)
	}
	enabled, err := svc.ToggleCompanionRoutine(rt.ID, true)
	if err != nil || enabled.CreatedAt != rt.CreatedAt {
		t.Fatalf("toggle=%q err=%v", enabled.CreatedAt, err)
	}
	svc.Scheduler().SetRoutineExecutor(func(context.Context, app.RoutineExecutionRequest) (app.RoutineExecutionResult, error) {
		return app.RoutineExecutionResult{Summary: "done"}, nil
	})
	finished, err := svc.TriggerRoutineNow(ctx, rt.ID)
	if err != nil || finished.LastStatus != "ok" || finished.CreatedAt != rt.CreatedAt {
		t.Fatalf("run=%+v err=%v", finished, err)
	}
	restarted := app.NewService(st, declass.New())
	c, err = restarted.LoadCase(ctx, opened.ID)
	if err != nil || c.CreatedAt != opened.CreatedAt {
		t.Fatalf("case after restart: %+v err=%v", c, err)
	}
	view := restarted.WorkView(zone.Secure, "", []app.WorkCase{{Case: c}}, work.Query{}, "all", false)
	got := map[string]string{}
	for _, item := range view.Items {
		got[item.ID] = item.CreatedAt
	}
	if got[c.ID] != c.CreatedAt || got[rt.ID] != rt.CreatedAt {
		t.Fatalf("work dates after restart: %v", got)
	}
}

func TestLegacyRoutineDoesNotGainCreationDateOnEdit(t *testing.T) {
	svc, root := setupRoutineTestService(t)
	data := []byte(`[{"id":"legacy","zone":"secure","seat_id":"architect-secure","updated_at":"2025-01-01T00:00:00Z"}]`)
	if err := os.WriteFile(filepath.Join(root, "companion-routines.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	st, err := jsonl.New(root)
	if err != nil {
		t.Fatal(err)
	}
	svc = app.NewService(st, declass.New()).WithDeploymentTier("hybrid-zones")
	updated, err := svc.UpsertCompanionRoutine(t.Context(), app.CompanionRoutine{ID: "legacy", SeatID: "architect-secure", Title: "edited", Schedule: "1h", Prompt: "audit", CreatedAt: "2001-01-01T00:00:00Z"})
	if err != nil || updated.CreatedAt != "" {
		t.Fatalf("legacy created_at=%q err=%v", updated.CreatedAt, err)
	}
	raw, err := json.Marshal(updated)
	if err != nil || strings.Contains(string(raw), `"created_at":`) {
		t.Fatalf("legacy response: %s err=%v", raw, err)
	}
}
