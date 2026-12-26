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

func TestCaseStepRunModeRoutineAndSkipReasonEnums(t *testing.T) {
	t.Parallel()
	for _, st := range []CaseStepStatus{CaseStepPending, CaseStepInProgress, CaseStepDone, CaseStepSkipped, CaseStepFailed} {
		if !st.Valid() {
			t.Errorf("expected %q to be valid CaseStepStatus", st)
		}
	}
	if CaseStepStatus("").Valid() || CaseStepStatus("other").Valid() {
		t.Errorf("expected invalid CaseStepStatus to return false")
	}
	if !CaseStepDone.IsTerminal() || !CaseStepSkipped.IsTerminal() || CaseStepPending.IsTerminal() || CaseStepInProgress.IsTerminal() || CaseStepFailed.IsTerminal() {
		t.Errorf("CaseStepStatus.IsTerminal mismatch")
	}
	if got := NormalizeCaseStepStatus("completed"); got != CaseStepDone {
		t.Errorf("NormalizeCaseStepStatus(completed) = %q, want done", got)
	}
	if got := NormalizeCaseStepStatus("unknown"); got != CaseStepPending {
		t.Errorf("NormalizeCaseStepStatus(unknown) = %q, want pending fallback", got)
	}

	for _, rm := range []RunMode{
		RunModeInvestigate, RunModeExecute, RunModeConsultExtract, RunModeVerify,
		RunModeRoutine, RunModePeer, RunModeRemoteHandoff, RunModeDispatch,
		RunModeAssessment, RunModeAutoPR,
	} {
		if !rm.Valid() {
			t.Errorf("expected %q to be valid RunMode", rm)
		}
	}
	if RunMode("").Valid() || RunMode("bogus").Valid() {
		t.Errorf("expected invalid RunMode to return false")
	}

	for _, rs := range []RoutineStatus{RoutineStatusIdle, RoutineStatusRunning, RoutineStatusOK, RoutineStatusBackoff, RoutineStatusPaused, RoutineStatusDisabled} {
		if !rs.Valid() {
			t.Errorf("expected %q to be valid RoutineStatus", rs)
		}
	}
	if RoutineStatus("").Valid() || RoutineStatus("bogus").Valid() {
		t.Errorf("expected invalid RoutineStatus to return false")
	}

	for _, sr := range []AutoMergeSkipReason{
		AutoMergeSkipConflict, AutoMergeSkipDraft, AutoMergeSkipCIFailed,
		AutoMergeSkipCIPending, AutoMergeSkipBranchMismatch, AutoMergeSkipError,
	} {
		if !sr.Valid() {
			t.Errorf("expected %q to be valid AutoMergeSkipReason", sr)
		}
	}
	if AutoMergeSkipReason("").Valid() || AutoMergeSkipReason("bogus").Valid() {
		t.Errorf("expected invalid AutoMergeSkipReason to return false")
	}
}
