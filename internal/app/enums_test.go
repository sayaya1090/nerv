package app

import "testing"

func TestOutputStatusValidationAndNormalization(t *testing.T) {
	t.Parallel()
	for _, valid := range []OutputStatus{
		OutputStatusCompleted,
		OutputStatusFailed,
		OutputStatusInterrupted,
		OutputStatusAwaitingInput,
		OutputStatusIncomplete,
	} {
		if !valid.Valid() {
			t.Errorf("expected %q to be valid OutputStatus", valid)
		}
	}
	if OutputStatus("").Valid() || OutputStatus("bogus").Valid() {
		t.Errorf("expected invalid OutputStatus to return false")
	}
	if OutputStatusCompleted.IsFailure() || OutputStatusAwaitingInput.IsFailure() || OutputStatusIncomplete.IsFailure() {
		t.Errorf("completed/awaiting_input/incomplete must not report IsFailure=true")
	}
	if !OutputStatusFailed.IsFailure() || !OutputStatusInterrupted.IsFailure() {
		t.Errorf("failed/interrupted must report IsFailure=true")
	}

	cases := []struct {
		raw  string
		want OutputStatus
	}{
		{"", OutputStatusCompleted},
		{"ok", OutputStatusCompleted},
		{"COMPLETED", OutputStatusCompleted},
		{"awaiting_input", OutputStatusAwaitingInput},
		{"incomplete", OutputStatusIncomplete},
		{"interrupted", OutputStatusInterrupted},
		{"cancelled", OutputStatusInterrupted},
		{"failed", OutputStatusFailed},
		{"error", OutputStatusFailed},
		{"totally_unknown", OutputStatusFailed},
	}
	for _, tc := range cases {
		if got := NormalizeOutputStatus(tc.raw); got != tc.want {
			t.Errorf("NormalizeOutputStatus(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

func TestConflictResolveStatusValidation(t *testing.T) {
	t.Parallel()
	for _, valid := range []ConflictResolveStatus{
		ConflictResolveAutoMerged,
		ConflictResolveDelegated,
		ConflictResolveLimitReached,
		ConflictResolveFailed,
	} {
		if !valid.Valid() {
			t.Errorf("expected %q to be valid ConflictResolveStatus", valid)
		}
	}
	if ConflictResolveStatus("").Valid() || ConflictResolveStatus("unknown").Valid() {
		t.Errorf("expected invalid ConflictResolveStatus to return false")
	}
}
