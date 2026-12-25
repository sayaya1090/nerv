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
