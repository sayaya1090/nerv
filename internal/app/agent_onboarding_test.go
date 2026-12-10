package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestNervOnboardingInjectedOncePerSessionRolloverAndRevisionBump(t *testing.T) {
	root := t.TempDir()
	st, err := jsonl.New(root)
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, nil)
	seat := archetype.Seat{
		SeatID:   "new-joiner",
		Zone:     zone.Secure,
		Delegate: "agy",
	}
	sessID := "ws-default"

	// 0. Before delivery, onboarding status is not recorded.
	if _, ok := svc.SeatOnboardingStatus(seat, sessID); ok {
		t.Fatalf("expected no onboarding status before first turn")
	}

	// 1. First turn for a newly joined seat MUST inject the NERV onboarding briefing.
	got1, mark1 := svc.nervOnboardingForTurn(seat, sessID, false)
	if !strings.Contains(got1, "[NERV 시스템 작업 프로토콜 온보딩 - rev 1]") {
		t.Fatalf("turn 1: expected onboarding header, got %q", got1)
	}
	for _, want := range []string{
		"nerv_system_guide",
		"seat_instructions",
		"get_assignment",
		"list_todos",
		"open_worktree",
		"update_todos",
		"submit_result",
		"close_worktree",
		"git push",
		"gh pr create",
		"ask_operator",
		"request_protected_paths",
		"nerv_ui_guide",
		"list_peers",
		"request_work",
	} {
		if !strings.Contains(got1, want) {
			t.Fatalf("turn 1: expected onboarding briefing to mention %q", want)
		}
	}

	// 2. If turn 1 failed (mark1 NOT called), retry MUST still inject onboarding.
	gotRetry, markRetry := svc.nervOnboardingForTurn(seat, sessID, false)
	if gotRetry == "" {
		t.Fatalf("retry before markDelivered: expected onboarding briefing to still be injected")
	}
	_ = mark1
	markRetry()

	// Verify receipt is recorded via SeatOnboardingStatus.
	rec, ok := svc.SeatOnboardingStatus(seat, sessID)
	if !ok || rec.ProtocolRev != nervOnboardingProtocolRevision || rec.SeatID != "new-joiner" || rec.Digest == "" {
		t.Fatalf("unexpected onboarding status after markDelivered: ok=%v rec=%+v", ok, rec)
	}

	// Simulate persisted native session binding created by the delegate on turn 1.
	home := svc.resolveSeatSessionHome(seat, sessID)
	if home == "" {
		t.Fatal("expected non-empty session home")
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".nerv-session-binding.json"), []byte(`{"harness":"agy","native_session_id":"native-1"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// 3. Subsequent turn on the same persisted session MUST skip re-injection.
	got2, _ := svc.nervOnboardingForTurn(seat, sessID, false)
	if got2 != "" {
		t.Fatalf("turn 2: expected unchanged onboarding protocol to be skipped, got %q", got2)
	}

	// 4. Protocol revision bump MUST re-inject once, then skip again on the next turn.
	nextRev := nervOnboardingProtocolRevision + 1
	got3, mark3 := svc.nervOnboardingForTurnWithRev(seat, sessID, false, nextRev)
	if !strings.Contains(got3, "[NERV 시스템 작업 프로토콜 온보딩 - rev 2]") {
		t.Fatalf("turn 3 (rev bump): expected updated onboarding briefing, got %q", got3)
	}
	mark3()

	got4, _ := svc.nervOnboardingForTurnWithRev(seat, sessID, false, nextRev)
	if got4 != "" {
		t.Fatalf("turn 4 (after rev bump delivered): expected onboarding to be skipped, got %q", got4)
	}

	// 5. Fresh session rollover (resetFresh=true) MUST re-inject onboarding even when receipt matches.
	got5, _ := svc.nervOnboardingForTurnWithRev(seat, sessID, true, nextRev)
	if !strings.Contains(got5, "[NERV 시스템 작업 프로토콜 온보딩 - rev 2]") {
		t.Fatalf("turn 5 (resetFresh): expected onboarding re-injected on session rollover, got %q", got5)
	}
}

type stubCompletionJudge struct {
	lastInstruction string
	verdict         string
}

func (j *stubCompletionJudge) Judge(_ context.Context, instruction string, _ any) (port.Judgment, error) {
	j.lastInstruction = instruction
	return port.Judgment{Verdict: j.verdict, Reason: "checked"}, nil
}

func TestEvaluateCompletionEnforcesNervWorkProtocolGuidance(t *testing.T) {
	j := &stubCompletionJudge{verdict: "incomplete"}
	out, err := evaluateCompletion(
		context.Background(),
		j,
		"fix bug",
		"fix bug",
		"edited file",
		[]CaseStep{{StepID: "t1", Title: "verify", Status: "pending"}},
		true,
		completionWorkflowContext{WorktreeClosed: false, AutoPREnabled: true},
	)
	if err != nil {
		t.Fatalf("evaluateCompletion: %v", err)
	}
	if out.Verdict != "incomplete" {
		t.Fatalf("verdict = %q, want incomplete", out.Verdict)
	}
	for _, want := range []string{"close_worktree", "ask_operator", "pending/in_progress"} {
		if !strings.Contains(j.lastInstruction, want) {
			t.Fatalf("expected judge instruction to include %q, got:\n%s", want, j.lastInstruction)
		}
	}
}
