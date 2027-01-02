package web

import (
	"testing"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
)

func TestDecisionResolveDispatch(t *testing.T) {
	for _, tc := range []struct {
		kind        caseflow.DecisionKind
		ref, option string
		want        bool
	}{
		{caseflow.KindCaseSplit, "", "approve_split", true},
		{caseflow.KindCaseSplit, "", "reject_split", true},
		{caseflow.KindCasePropose, "", "admit_case", true},
		{caseflow.KindCasePropose, "", "defer", false},
		{caseflow.KindRetriesExhausted, "", "retry_autonomous", true},
		{caseflow.KindRetriesExhausted, "", "hold", false},
		{caseflow.KindBudgetTripped, "autonomous_time", "extend_15m", true},
		{caseflow.KindBudgetTripped, "tokens", "extend_15m", false},
		{caseflow.KindProtectedPaths, "", "approve", true},
		{caseflow.KindProtectedPaths, "", "reject_paths", false},
		{caseflow.KindAgentClarify, "", "resume_autonomous", true},
		{caseflow.KindAgentClarify, "", "answer_text", true},
		{caseflow.KindDeployApprove, "", "approve", false},
		{caseflow.KindMilestoneWaive, "", "approve", false},
	} {
		card := &caseflow.DecisionItem{Kind: tc.kind, RefID: tc.ref}
		if tc.kind == caseflow.KindAgentClarify {
			card.NativeQuestion = &caseflow.NativeQuestionRef{NextTurn: true}
		}
		dispatch := decisionResolveHandlers[tc.kind].dispatch
		if got := dispatch != nil && dispatch(nil, card, tc.option); got != tc.want {
			t.Errorf("%s/%s/%s dispatch = %v, want %v", tc.kind, tc.ref, tc.option, got, tc.want)
		}
	}
}

func TestDecisionResolveDeclassifyGuard(t *testing.T) {
	card := &caseflow.DecisionItem{Kind: caseflow.KindDeclassify, ApproveOptions: []string{"approve"}}
	h := decisionResolveHandlers[card.Kind]
	for _, option := range []string{"custom_directive", "approve"} {
		if h.validate(card, option) == nil {
			t.Fatalf("accepted %s without review hashes", option)
		}
	}
	if err := h.validate(card, "reject_export"); err != nil {
		t.Fatal(err)
	}
	card.Declassify = &caseflow.DeclassifySpec{SourceSHA256: "source", TargetPublicURI: "open://result"}
	if h.validate(card, "approve") == nil {
		t.Fatal("accepted approval without public payload hash")
	}
	card.Declassify.PublicPayloadSHA256 = "payload"
	if err := h.validate(card, "approve"); err != nil {
		t.Fatal(err)
	}
	resp := map[string]any{}
	h.afterResolve(nil, t.Context(), card, "approve", "", "", resp)
	if resp["published"] != true || resp["published_uri"] != card.Declassify.TargetPublicURI {
		t.Fatalf("publication response: %v", resp)
	}
}
