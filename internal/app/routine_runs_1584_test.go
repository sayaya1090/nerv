package app

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/workspace"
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

func TestManagedInquiry1584_OpenManagedCodexLiveOutputFailResumeAndArtifact(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	st, err := jsonl.New(filepath.Join(tmp, "ledger"))
	if err != nil {
		t.Fatal(err)
	}
	openEP := zone.EndpointProfile{
		Name:           "open-managed-ep",
		Zone:           zone.Open,
		AuthMode:       zone.AuthModeManagedCodex,
		FallbackModel:  "gpt-5-codex",
		AllowedDomains: []string{"chatgpt.com", "example.com"},
		Harnesses:      []string{"codex"},
		Capabilities:   []string{"web_egress"},
	}
	openSeat := archetype.Seat{
		SeatID:            "harness-researcher",
		Zone:              zone.Open,
		ArchetypeID:       archetype.ExternalResearch,
		Delegate:          "codex",
		EndpointProfile:   "open-managed-ep",
		Model:             "gpt-5-codex",
		AllowedNamespaces: []string{"research/"},
	}
	svc := NewService(st, declass.New()).
		WithDeploymentTier("hybrid-zones").
		WithExecutionEngine(nil, nil, map[string]port.DelegateAdapter{"codex": &managedTestRuntime{available: true}}).
		WithEndpoints([]zone.EndpointProfile{openEP})
	svc.artifacts = st
	ctx := context.Background()
	if err := svc.ProvisionSeat(ctx, openSeat, openEP); err != nil {
		t.Fatal(err)
	}
	svc.WithWorkspaces(map[string]workspace.Workspace{"ws-open": {ID: "ws-open", Seats: []string{openSeat.SeatID}}})

	// Verify open managed Codex Research path receives port.OutputCallbackFrom(ctx), streams tool + output,
	// handles failure -> resume, and publishes versioned Hub artifact while preserving ephemeral isolation.
	callCount := 0
	var liveSawManagedOutput bool
	mc := &managedCodex1584Stub{
		onResearch: func(rctx context.Context, b port.ManagedBinding, ep zone.EndpointProfile, prompt string) (port.RunOutput, error) {
			callCount++
			cb := port.OutputCallbackFrom(rctx)
			if cb == nil {
				t.Errorf("managed Codex Research must receive OutputCallbackFrom(ctx)")
			} else {
				cb("[tool] read_public\n")
				cb("open managed codex live stream chunk\n")
				cb("[thinking] private managed reasoning\n")
			}
			if callCount == 1 {
				return port.RunOutput{}, errors.New("managed transient failure")
			}
			if rc, ok := routineRunContextFrom(rctx); ok {
				if liveRec, found := svc.GetRoutineRun(zone.Open, rc.RunID); found {
					if liveRec.Status == RoutineStatusRunning &&
						strings.Contains(liveRec.LatestOutput, "open managed codex live stream chunk") &&
						!strings.Contains(liveRec.LatestOutput, "private managed reasoning") {
						liveSawManagedOutput = true
					}
				}
				if pub := port.CasePeerTools(rctx); pub == nil {
					t.Errorf("managed Codex Research must receive restricted publish PeerTools")
				} else {
					if _, err := pub(rctx, "nerv_github_issue_update", json.RawMessage(`{}`)); err == nil {
						t.Errorf("managed Codex Research must block non-publish MCP tool")
					}
					if _, err := pub(rctx, "nerv_hub_publish_artifact", json.RawMessage(`{"name":"research/harness/omc-trends","content":"# OMC Trends v1"}`)); err != nil {
						t.Errorf("managed Codex Research publish failed: %v", err)
					}
				}
			}
			return port.RunOutput{
				Text:       "open managed codex final answer: published research/harness/omc-trends v1",
				TokensUsed: 5432,
			}, nil
		},
	}
	svc.WithManagedCodex(mc)

	rt, err := svc.UpsertCompanionRoutine(ctx, CompanionRoutine{
		ID:          "rt-open-managed-1584",
		Title:       "개방 구역 동향 조사",
		SeatID:      openSeat.SeatID,
		WorkspaceID: "ws-open",
		Zone:        zone.Open,
		Schedule:    "24h",
		Prompt:      "공개 동향 조사 후 산출물 발행",
		ArtifactURI: "research/harness/omc-trends",
		Enabled:     true,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Run 1: fails -> backoff
	if _, err := svc.TriggerRoutineNow(ctx, rt.ID); err == nil {
		t.Fatalf("expected managed Codex run 1 to fail")
	}
	// Mark ResumePending and resume -> Run 2 succeeds with live output + artifact v1
	svc.Scheduler().mu.Lock()
	if liveRt := svc.Scheduler().routines[rt.ID]; liveRt != nil {
		liveRt.ResumePending = true
	}
	svc.Scheduler().mu.Unlock()

	resumed, err := svc.TriggerRoutineNow(ctx, rt.ID)
	if err != nil {
		t.Fatalf("expected managed Codex resumed run 2 to succeed, got %v", err)
	}
	if !liveSawManagedOutput {
		t.Fatalf("expected live output from open managed Codex Research path during execution")
	}
	rec, found := svc.GetRoutineRun(zone.Open, resumed.LastRunID)
	if !found {
		t.Fatalf("resumed managed Codex run not found")
	}
	if rec.Attempt != "resume" || rec.PreviousRunID == "" {
		t.Fatalf("expected attempt=resume with previous_run_id, got %+v", rec)
	}
	if rec.Error != "" || len(rec.Artifacts) != 1 || rec.Artifacts[0].URI != "research/harness/omc-trends" || rec.Artifacts[0].Version != 1 {
		t.Fatalf("unexpected resumed managed Codex run record: %+v", rec)
	}
}

type managedCodex1584Stub struct {
	onResearch func(ctx context.Context, b port.ManagedBinding, ep zone.EndpointProfile, prompt string) (port.RunOutput, error)
}

func (m *managedCodex1584Stub) Control(context.Context, port.ManagedBinding, string, zone.EndpointProfile) (port.ManagedStatus, error) {
	return port.ManagedStatus{Status: "approved"}, nil
}

func (m *managedCodex1584Stub) Research(ctx context.Context, b port.ManagedBinding, ep zone.EndpointProfile, prompt string, check func() error) (port.RunOutput, error) {
	return m.onResearch(ctx, b, ep, prompt)
}
