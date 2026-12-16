package app

import (
	"os"
	"path/filepath"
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
	seat := archetype.Seat{
		SeatID:       "agy",
		Zone:         zone.Secure,
		Delegate:     "agy",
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
	if err := os.WriteFile(filepath.Join(home, ".nerv-session-binding.json"), []byte(`{"harness":"agy","native_session_id":"native-1"}`), 0o600); err != nil {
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
		t.Fatalf("turn 4: expected newly-delivered instructions to be skipped, got %q", got4)
	}

	// 4. Fresh session reset -> MUST inject even though digest matched.
	got5, _ := svc.seatInstructionsForTurn(seat, sessID, true)
	if got5 != seat.Instructions {
		t.Fatalf("turn 5 (resetFresh): expected instructions injected, got %q", got5)
	}
}
