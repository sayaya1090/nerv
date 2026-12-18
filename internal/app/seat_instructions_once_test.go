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
)

func TestSeatInstructionsInjectedOncePerPersistedSessionAndOnUpdate(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	st, err := jsonl.New(root)
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, nil)
	// Fallback harness (`magi`) uses user-prompt injection tracked by `.nerv-instructions.sha256`.
	seat := archetype.Seat{
		SeatID:       "magi-neon",
		Zone:         zone.Secure,
		Delegate:     "magi",
		Instructions: "항상 한국어 합니다체로 답하세요.",
	}
	sessID := "default"

	// 1. Before any native session binding exists -> MUST inject instructions.
	got1, mark1 := svc.seatInstructionsForTurn(seat, sessID, false)
	if got1 != seat.Instructions {
		t.Fatalf("turn 1: want instructions injected, got %q", got1)
	}
	mark1()

	// Simulate persisted native session binding created by the delegate on turn 1.
	home := svc.resolveSeatSessionHome(seat, sessID)
	if home == "" {
		t.Fatal("expected non-empty session home")
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".nerv-session-binding.json"), []byte(`{"harness":"magi","native_session_id":"native-1"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// 2. Same persisted native session, unchanged instructions -> MUST skip re-injection.
	got2, _ := svc.seatInstructionsForTurn(seat, sessID, false)
	if got2 != "" {
		t.Fatalf("turn 2: expected unchanged instructions to be skipped, got %q", got2)
	}

	// 3. Instructions updated -> MUST inject once, then skip again on turn 4.
	seat.Instructions = "항상 한국어 합니다체로 답하고 테스트를 먼저 실행하세요."
	got3, mark3 := svc.seatInstructionsForTurn(seat, sessID, false)
	if got3 != seat.Instructions {
		t.Fatalf("turn 3: expected updated instructions to be injected, got %q", got3)
	}
	mark3()

	got4, _ := svc.seatInstructionsForTurn(seat, sessID, false)
	if got4 != "" {
		t.Fatalf("turn 4: expected updated instructions to be skipped after delivery, got %q", got4)
	}

	// 4. Context compaction completes during an active run -> marker MUST be invalidated so
	//    the very next turn re-injects seat.Instructions once, and subsequent turns skip again.
	runID := "run-compact-inst-1"
	_, unregister := svc.registerActiveRun(context.Background(), ActiveRunInfo{
		RunID:     runID,
		Zone:      zone.Secure,
		SeatID:    seat.SeatID,
		Delegate:  seat.Delegate,
		SessionID: sessID,
	})
	defer unregister()

	svc.UpdateActiveRunOutput(runID, "[compaction:start] auto\n")
	if gotMid, _ := svc.seatInstructionsForTurn(seat, sessID, false); gotMid != "" {
		t.Fatalf("during compaction start: expected marker intact until compaction completes, got %q", gotMid)
	}

	svc.UpdateActiveRunOutput(runID, "[compaction:done] 120k → 30k (-75%)\n")
	gotAfterCompact, markAfterCompact := svc.seatInstructionsForTurn(seat, sessID, false)
	if gotAfterCompact != seat.Instructions {
		t.Fatalf("after compaction: expected instructions re-injected, got %q", gotAfterCompact)
	}
	markAfterCompact()

	gotFollowing, _ := svc.seatInstructionsForTurn(seat, sessID, false)
	if gotFollowing != "" {
		t.Fatalf("turn after compaction re-injection: expected skip, got %q", gotFollowing)
	}

	// 5. Explicit resetFresh=true -> MUST inject again.
	got5, _ := svc.seatInstructionsForTurn(seat, sessID, true)
	if got5 != seat.Instructions {
		t.Fatalf("resetFresh: expected instructions to be re-injected, got %q", got5)
	}
}

func TestSeatInstructionsStagedInSessionHomeForSupportedHarnesses(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	st, err := jsonl.New(root)
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, nil)

	cases := []struct {
		delegate string
		relPath  string
	}{
		{delegate: "claude", relPath: filepath.Join(".claude", "CLAUDE.md")},
		{delegate: "agy", relPath: filepath.Join(".gemini", "GEMINI.md")},
		{delegate: "codex", relPath: filepath.Join(".codex", "AGENTS.md")},
		{delegate: "opencode", relPath: filepath.Join(".config", "opencode", "AGENTS.md")},
	}

	for _, tc := range cases {
		t.Run(tc.delegate, func(t *testing.T) {
			seat := archetype.Seat{
				SeatID:       "seat-" + tc.delegate,
				Zone:         zone.Secure,
				Delegate:     tc.delegate,
				Instructions: "항상 단위 테스트를 먼저 검증하세요.",
			}
			sessID := "ws-main"

			// 1. Supported harness stages instructions into isolated sessionHome and skips user-prompt duplication.
			gotPrompt, mark := svc.seatInstructionsForTurn(seat, sessID, false)
			mark()
			if gotPrompt != "" {
				t.Fatalf("%s: expected empty user-prompt instructions when staged in sessionHome, got %q", tc.delegate, gotPrompt)
			}

			home := svc.resolveSeatSessionHome(seat, sessID)
			stagedPath := filepath.Join(home, tc.relPath)
			raw, err := os.ReadFile(stagedPath)
			if err != nil {
				t.Fatalf("%s: expected staged file at %s: %v", tc.delegate, stagedPath, err)
			}
			if !strings.HasPrefix(string(raw), nervManagedInstructionsHeader) || !strings.Contains(string(raw), seat.Instructions) {
				t.Fatalf("%s: unexpected staged content: %q", tc.delegate, string(raw))
			}

			// 2. Updating seat.Instructions updates the staged sessionHome file immediately.
			seat.Instructions = "보안 불변식을 최우선으로 검증하세요."
			if got2, _ := svc.seatInstructionsForTurn(seat, sessID, false); got2 != "" {
				t.Fatalf("%s: expected empty prompt on update, got %q", tc.delegate, got2)
			}
			raw2, err := os.ReadFile(stagedPath)
			if err != nil {
				t.Fatalf("%s: read updated file: %v", tc.delegate, err)
			}
			if !strings.Contains(string(raw2), seat.Instructions) {
				t.Fatalf("%s: expected updated instructions in %s, got %q", tc.delegate, stagedPath, string(raw2))
			}

			// 3. Clearing seat.Instructions removes the NERV-managed file cleanly.
			seat.Instructions = ""
			if got3, _ := svc.seatInstructionsForTurn(seat, sessID, false); got3 != "" {
				t.Fatalf("%s: expected empty prompt on clear, got %q", tc.delegate, got3)
			}
			if _, err := os.Stat(stagedPath); !os.IsNotExist(err) {
				t.Fatalf("%s: expected NERV-managed file removed when cleared, stat err=%v", tc.delegate, err)
			}
		})
	}
}
