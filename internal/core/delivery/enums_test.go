package delivery

import "testing"

func TestPRMergeMethodValidationAndParsing(t *testing.T) {
	t.Parallel()
	for _, valid := range []PRMergeMethod{PRMergeMethodSquash, PRMergeMethodMerge, PRMergeMethodRebase} {
		if !valid.Valid() {
			t.Errorf("expected %q to be valid PRMergeMethod", valid)
		}
	}
	if PRMergeMethod("").Valid() || PRMergeMethod("fast-forward").Valid() {
		t.Errorf("expected invalid PRMergeMethod to return false")
	}

	got, err := ParsePRMergeMethod("")
	if err != nil || got != PRMergeMethodSquash {
		t.Fatalf("ParsePRMergeMethod(\"\") = (%q, %v), want (%q, nil)", got, err, PRMergeMethodSquash)
	}
	got, err = ParsePRMergeMethod("  MERGE ")
	if err != nil || got != PRMergeMethodMerge {
		t.Fatalf("ParsePRMergeMethod(\"  MERGE \") = (%q, %v), want (%q, nil)", got, err, PRMergeMethodMerge)
	}
	if _, err := ParsePRMergeMethod("ff-only"); err == nil {
		t.Fatalf("expected error for unsupported merge method")
	}
}

func TestReleasePRKindValidation(t *testing.T) {
	t.Parallel()
	if !ReleasePRKindCase.Valid() || ReleasePRKindCase.IsReleaseBranchPR() {
		t.Errorf("ReleasePRKindCase should be valid and not a release-branch PR")
	}
	if !ReleasePRKindBackMerge.Valid() || !ReleasePRKindBackMerge.IsReleaseBranchPR() {
		t.Errorf("ReleasePRKindBackMerge should be valid and a release-branch PR")
	}
	if !ReleasePRKindForwardMerge.Valid() || !ReleasePRKindForwardMerge.IsReleaseBranchPR() {
		t.Errorf("ReleasePRKindForwardMerge should be valid and a release-branch PR")
	}
	if ReleasePRKind("unknown").Valid() || ReleasePRKind("unknown").IsReleaseBranchPR() {
		t.Errorf("unknown ReleasePRKind should be invalid")
	}
}

func TestPRStateCIStatusAndMilestoneModeEnums(t *testing.T) {
	t.Parallel()
	for _, st := range []PRState{PRStateOpen, PRStateMerged, PRStateClosed, PRStateUnknown} {
		if !st.Valid() {
			t.Errorf("expected %q to be valid PRState", st)
		}
	}
	if PRState("").Valid() || PRState("draft").Valid() {
		t.Errorf("expected invalid PRState to return false")
	}
	if got := NormalizePRState("open", true); got != PRStateMerged {
		t.Errorf("NormalizePRState(open, merged=true) = %q, want merged", got)
	}
	if got := NormalizePRState("OPENED", false); got != PRStateOpen {
		t.Errorf("NormalizePRState(OPENED, false) = %q, want open", got)
	}
	if got := NormalizePRState("bogus", false); got != PRStateUnknown {
		t.Errorf("NormalizePRState(bogus, false) = %q, want unknown", got)
	}

	for _, ci := range []CIStatusState{CIStatusPassed, CIStatusFailed, CIStatusRunning, CIStatusPending, CIStatusCancelled, CIStatusMissing, CIStatusAmbiguous, CIStatusUnknown} {
		if !ci.Valid() {
			t.Errorf("expected %q to be valid CIStatusState", ci)
		}
	}
	if CIStatusState("bogus").Valid() {
		t.Errorf("expected bogus CIStatusState to be invalid")
	}
	if got := NormalizeCIStatusState("success"); got != CIStatusPassed {
		t.Errorf("NormalizeCIStatusState(success) = %q, want passed", got)
	}
	if got := NormalizeCIStatusState("bogus"); got != CIStatusUnknown {
		t.Errorf("NormalizeCIStatusState(bogus) = %q, want unknown", got)
	}

	for _, mm := range []MilestoneMode{MilestoneModeManual, MilestoneModeCIAuto, MilestoneModeScript, MilestoneModeAgentAuto} {
		if !mm.Valid() {
			t.Errorf("expected %q to be valid MilestoneMode", mm)
		}
	}
	if MilestoneMode("").Valid() || MilestoneMode("bogus").Valid() {
		t.Errorf("expected invalid MilestoneMode to return false")
	}
	if got := NormalizeMilestoneMode("  CI_AUTO "); got != MilestoneModeCIAuto {
		t.Errorf("NormalizeMilestoneMode(CI_AUTO) = %q, want ci_auto", got)
	}
	if got := NormalizeMilestoneMode("unknown"); got != MilestoneModeManual {
		t.Errorf("NormalizeMilestoneMode(unknown) = %q, want manual fallback", got)
	}
}
