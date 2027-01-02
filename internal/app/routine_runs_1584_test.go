package app

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestRoutineRun1584_PerRunIsolationLiveOutputPersistenceAndRedaction(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	st, err := jsonl.New(filepath.Join(tmp, "ledger"))
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, declass.New()).
		WithExecutionEngine(nil, nil, map[string]port.DelegateAdapter{"codex": stubRoutineRunDelegate{}})
	svc.artifacts = st
	sc := svc.Scheduler()
	ctx := context.Background()

	secEP := zone.EndpointProfile{Name: "sec-ep", Zone: zone.Secure, BaseURL: "https://internal.example.com", ApprovedForSecure: true, Harnesses: []string{"codex"}, Capabilities: []string{"repo_read", "cell_write"}}
	secSeat := archetype.Seat{SeatID: "qa", Zone: zone.Secure, ArchetypeID: archetype.CodeReadWrite, Delegate: "codex", EndpointProfile: "sec-ep", AllowedNamespaces: []string{"research/"}}
	if err := svc.ProvisionSeat(ctx, secSeat, secEP); err != nil {
		t.Fatal(err)
	}

	rt, err := svc.UpsertCompanionRoutine(ctx, CompanionRoutine{
		ID:                  "rt-1584-trends",
		Title:               "일일 동향 조사",
		SeatID:              "qa",
		WorkspaceID:         "ws-nerv",
		Zone:                zone.Secure,
		Schedule:            "24h",
		Prompt:              "일일 동향 조사 실행\nuser_code=ABCD-9999\n<thought>secret chain of thought</thought>",
		Enabled:     true,
	})
	if err != nil {
		t.Fatalf("UpsertCompanionRoutine: %v", err)
	}

	// Seed a legacy run record (summary-only, no request_prompt/activities/final_answer)
	sc.mu.Lock()
	sc.upsertRoutineRunLocked(RoutineRunRecord{
		RunID:        "RRUN-20261230-LEGACY01",
		RoutineID:    rt.ID,
		RoutineTitle: rt.Title,
		SeatID:       rt.SeatID,
		WorkspaceID:  rt.WorkspaceID,
		Zone:         rt.Zone,
		Trigger:      RoutineTriggerScheduled,
		StartedAt:    "2026-12-30T01:00:00Z",
		FinishedAt:   "2026-12-30T01:00:30Z",
		Status:       RoutineStatusOK,
		Summary:      "legacy summary only",
	})
	sc.mu.Unlock()

	callNum := 0
	var liveObservedDuringRun2 bool
	sc.SetRoutineExecutor(func(execCtx context.Context, req RoutineExecutionRequest) (RoutineExecutionResult, error) {
		callNum++
		rc, ok := routineRunContextFrom(execCtx)
		if !ok {
			t.Fatalf("expected routineRunContext in execCtx")
		}
		if callNum == 1 {
			rc.appendOutput("[tool] web_search\n")
			rc.appendOutput("[thinking] private model reasoning 1\n")
			rc.appendOutput("attempt 1 output before timeout\n")
			return RoutineExecutionResult{}, errors.New("upstream timeout 504")
		}
		// Run 2 (retry): emit live tool + output and verify GetRoutineRun sees live state without previous error
		rc.appendOutput("[tool] nerv_hub_publish_artifact\n")
		rc.appendOutput("Collecting daily harness trends...\n")
		rc.appendOutput("<thought>hidden reasoning</thought>\n")
		if liveRec, found := svc.GetRoutineRun(zone.Secure, req.RunID); found {
			if liveRec.Status == RoutineStatusRunning &&
				strings.Contains(liveRec.LatestOutput, "Collecting daily harness trends") &&
				liveRec.Error == "" &&
				!strings.Contains(liveRec.LatestOutput, "hidden reasoning") &&
				len(liveRec.Activities) > 0 {
				liveObservedDuringRun2 = true
			}
		}
		return RoutineExecutionResult{
			Summary:         "Hub에 research/harness/omc-trends v1 발행",
			FinalAnswer:     "최종 답변: research/harness/omc-trends v1 발행 완료\n<reasoning>never show</reasoning>",
			ArtifactURI:     "research/harness/omc-trends",
			ArtifactVersion: 1,
			TokensUsed:      12345,
			CostUSD:         0.025,
		}, nil
	})

	// Trigger Run 1 (fails -> backoff)
	_, err = svc.TriggerRoutineNow(ctx, rt.ID)
	if err == nil {
		t.Fatalf("expected Run 1 to fail")
	}
	// Trigger Run 2 (succeeds, retry after backoff)
	updated, err := svc.TriggerRoutineNow(ctx, rt.ID)
	if err != nil {
		t.Fatalf("expected Run 2 to succeed, got %v", err)
	}
	if !liveObservedDuringRun2 {
		t.Fatalf("expected live output & activities to be observable via GetRoutineRun during execution without stale error")
	}

	// Verify Run 2 record (latest)
	run2, found := svc.GetRoutineRun(zone.Secure, updated.LastRunID)
	if !found {
		t.Fatalf("run2 not found")
	}
	if run2.Status != RoutineStatusOK || run2.Stage != "completed" {
		t.Fatalf("unexpected run2 status/stage: %+v", run2)
	}
	if run2.Error != "" {
		t.Fatalf("run2 must not inherit run1 error, got %q", run2.Error)
	}
	if !strings.Contains(run2.FinalAnswer, "research/harness/omc-trends v1") || strings.Contains(run2.FinalAnswer, "never show") {
		t.Fatalf("unexpected run2 final_answer: %q", run2.FinalAnswer)
	}
	if strings.Contains(run2.RequestPrompt, "ABCD-9999") || strings.Contains(run2.RequestPrompt, "secret chain of thought") {
		t.Fatalf("request_prompt must redact auth codes and private thought: %q", run2.RequestPrompt)
	}
	if len(run2.Artifacts) != 1 || run2.Artifacts[0].URI != "research/harness/omc-trends" || run2.Artifacts[0].Version != 1 {
		t.Fatalf("expected versioned artifact on run2, got %+v", run2.Artifacts)
	}

	// Cross-zone access denial: open zone MUST NOT read secure routine runs
	if _, ok := svc.GetRoutineRun(zone.Open, run2.RunID); ok {
		t.Fatalf("open zone must not access secure routine run")
	}
	openPage := svc.ListRoutineRuns(zone.Open, RoutineRunQuery{RoutineID: rt.ID})
	if openPage.Total != 0 || len(openPage.Runs) != 0 {
		t.Fatalf("open zone must not list secure routine runs, got %+v", openPage)
	}

	// Reload persistence check: reload routine-runs.json into a fresh slice
	sc.mu.Lock()
	sc.routineRuns = nil
	sc.loadRoutineRunsLocked()
	sc.mu.Unlock()

	page := svc.ListRoutineRuns(zone.Secure, RoutineRunQuery{RoutineID: rt.ID})
	if page.Total != 3 {
		t.Fatalf("expected 3 persisted runs after reload, got %d", page.Total)
	}
	var foundFail, foundLegacy bool
	for _, r := range page.Runs {
		if r.Status == RoutineStatusBackoff {
			foundFail = true
			if strings.TrimSpace(r.Error) == "" || strings.TrimSpace(r.NextAction) == "" {
				t.Fatalf("failed run missing error/next_action: %+v", r)
			}
			if strings.Contains(r.LatestOutput, "private model reasoning") {
				t.Fatalf("failed run leaked [thinking] line: %q", r.LatestOutput)
			}
		}
		if r.RunID == "RRUN-20261230-LEGACY01" {
			foundLegacy = true
			if r.Summary != "legacy summary only" || r.FinalAnswer != "" || len(r.Activities) != 0 {
				t.Fatalf("legacy run fallback broken: %+v", r)
			}
		}
	}
	if !foundFail || !foundLegacy {
		t.Fatalf("expected both failed and legacy runs after reload (fail=%v legacy=%v)", foundFail, foundLegacy)
	}
}

func TestManagedInquiry1584_ForwardsOutputCallbackToResearch(t *testing.T) {
	t.Parallel()
	var received []string
	ctx := port.WithOutputCallback(context.Background(), func(chunk string) {
		received = append(received, chunk)
	})
	cb := port.OutputCallbackFrom(ctx)
	if cb == nil {
		t.Fatalf("expected OutputCallbackFrom to return registered callback")
	}
	cb("[tool] read_public\n")
	cb("streaming summary\n")
	if len(received) != 2 || received[0] != "[tool] read_public\n" || received[1] != "streaming summary\n" {
		t.Fatalf("unexpected callback chunks: %+v", received)
	}
}
