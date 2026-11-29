package app_test

import (
	"context"
	"slices"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestCaseProposalAutoSyncAdmitMergeAndDismiss(t *testing.T) {
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, declass.New()).WithScheduler(app.SchedulerConfig{
		Enabled:          false,
		AutoProposeCases: true,
	})

	ep := zone.EndpointProfile{
		Name:              "openai-codex",
		Zone:              zone.Secure,
		BaseURL:           "https://api.openai.com/v1",
		ApprovedForSecure: true,
	}
	svc.WithEndpoints([]zone.EndpointProfile{ep}).WithRepos(map[string]string{
		"nerv": "/tmp/nerv-repo",
	})
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID:            "nerv-dev",
		ArchetypeID:       archetype.BackendDev,
		Zone:              zone.Secure,
		EndpointProfile:   "openai-codex",
		Delegate:          "codex",
		RepoID:            "nerv",
		ToolPresets:       []archetype.ToolPreset{archetype.PresetRepoReadonly, archetype.PresetCellWrite},
		AllowedNamespaces: []string{"services/nerv/**"},
	}, ep); err != nil {
		t.Fatalf("ProvisionSeat: %v", err)
	}

	// Open an active Case so merge_case:<ID> option is also offered on proposals.
	if _, err := svc.OpenCase(ctx, "CASE-ACTIVE-1", "기존 활성 케이스", zone.Secure, 45, 2.0); err != nil {
		t.Fatalf("OpenCase: %v", err)
	}

	// Ingest 3 external issues + 1 standalone PR envelope. Only the 3 real issues should auto-propose Cases!
	sum, err := svc.IngestExternalItems(ctx, "github-nerv", zone.Open, []port.ExternalIssueEnvelope{
		{
			ExternalRef: "github:sayaya1090/nerv#42",
			Title:       "릴리스 화면 지연 개선",
			URL:         "https://github.com/sayaya1090/nerv/issues/42",
			State:       "open",
			Kind:        "bug",
			Severity:    "high",
			Reporter:    "alice",
		},
		{
			ExternalRef: "github:sayaya1090/nerv#43",
			Title:       "기존 활성 케이스와 연관된 추가 보고",
			URL:         "https://github.com/sayaya1090/nerv/issues/43",
			State:       "open",
			Kind:        "bug",
			Severity:    "medium",
			Reporter:    "bob",
		},
		{
			ExternalRef: "github:sayaya1090/nerv#44",
			Title:       "단순 질문성 이슈",
			URL:         "https://github.com/sayaya1090/nerv/issues/44",
			State:       "open",
			Kind:        "feature",
			Severity:    "low",
			Reporter:    "carol",
		},
	}, []port.ExternalPREnvelope{
		{
			ExternalRef: "github:sayaya1090/nerv#99",
			Title:       "docs: 오타 수정 PR",
			URL:         "https://github.com/sayaya1090/nerv/pull/99",
			State:       "open",
			Author:      "dave",
		},
	})
	if err != nil {
		t.Fatalf("IngestExternalItems: %v", err)
	}
	if len(sum.CasesProposed) != 3 {
		t.Fatalf("expected 3 cases proposed (excluding standalone PR #99), got %v", sum.CasesProposed)
	}

	_, inbox, err := svc.Dashboard(ctx)
	if err != nil {
		t.Fatalf("Dashboard: %v", err)
	}
	if len(inbox) != 3 {
		t.Fatalf("expected 3 case_propose cards in inbox, got %d", len(inbox))
	}

	byCase := make(map[string]caseflow.DecisionItem, len(inbox))
	for _, it := range inbox {
		if it.Kind != caseflow.KindCasePropose {
			t.Fatalf("expected kind=case_propose, got %s", it.Kind)
		}
		if it.EffectiveRiskTier() != caseflow.RiskLow {
			t.Fatalf("expected low risk tier for 1-click confirmation, got %s", it.EffectiveRiskTier())
		}
		if it.CaseProposal == nil || it.CaseProposal.SuggestedSeat != "nerv-dev" {
			t.Fatalf("expected repo-matched suggested_seat=nerv-dev, got %+v", it.CaseProposal)
		}
		byCase[it.CaseID] = it
	}

	// 1) 1-click confirm (`admit_case`) on CASE-NERV-42 without any evidence token!
	dec42, ok := byCase["CASE-NERV-42"]
	if !ok {
		t.Fatalf("expected CASE-NERV-42 proposal in %v", byCase)
	}
	if err := svc.ResolveDecisionVerified(ctx, dec42.CaseID, dec42.DecisionID, "admit_case", "", "web"); err != nil {
		t.Fatalf("ResolveDecisionVerified admit_case: %v", err)
	}
	c42, err := svc.LoadCase(ctx, "CASE-NERV-42")
	if err != nil || c42.State != caseflow.Investigating {
		t.Fatalf("expected CASE-NERV-42 to move to investigating, got state=%v err=%v", c42.State, err)
	}
	if c42.AssignedSeat != "nerv-dev" || c42.AssignedSession != "case-CASE-NERV-42" {
		t.Fatalf("expected CASE-NERV-42 auto-assigned to nerv-dev (session case-CASE-NERV-42), got seat=%q sess=%q", c42.AssignedSeat, c42.AssignedSession)
	}
	issues, _ := svc.ListIssues(ctx, zone.Secure)
	iss42 := issues[dec42.CaseProposal.IssueIDs[0]]
	if iss42.ActiveCaseID != "CASE-NERV-42" || iss42.Status != delivery.IssueInCase {
		t.Fatalf("expected issue #42 linked to CASE-NERV-42 in_case, got %+v", iss42)
	}

	// 2) Merge (`merge_case:CASE-ACTIVE-1`) on CASE-NERV-43 -> binds issue #43 to CASE-ACTIVE-1 and hides proposal shell!
	dec43 := byCase["CASE-NERV-43"]
	if err := svc.ResolveDecisionVerified(ctx, dec43.CaseID, dec43.DecisionID, "merge_case:CASE-ACTIVE-1", "", "web"); err != nil {
		t.Fatalf("ResolveDecisionVerified merge_case: %v", err)
	}
	c43, _ := svc.LoadCase(ctx, "CASE-NERV-43")
	if !c43.IsDismissedProposal() {
		t.Fatalf("expected CASE-NERV-43 shell to be marked IsDismissedProposal()")
	}
	issues, _ = svc.ListIssues(ctx, zone.Secure)
	iss43 := issues[dec43.CaseProposal.IssueIDs[0]]
	if iss43.ActiveCaseID != "CASE-ACTIVE-1" || iss43.Status != delivery.IssueInCase {
		t.Fatalf("expected issue #43 merged onto CASE-ACTIVE-1, got %+v", iss43)
	}

	// 3) Dismiss as not needed (`close_wontfix`) on CASE-NERV-44 -> closes issue #44 as wontfix and hides proposal shell!
	dec44 := byCase["CASE-NERV-44"]
	if err := svc.ResolveDecisionVerified(ctx, dec44.CaseID, dec44.DecisionID, "close_wontfix", "", "web"); err != nil {
		t.Fatalf("ResolveDecisionVerified close_wontfix: %v", err)
	}
	issues, _ = svc.ListIssues(ctx, zone.Secure)
	iss44 := issues[dec44.CaseProposal.IssueIDs[0]]
	if iss44.Status != delivery.IssueWontFix {
		t.Fatalf("expected issue #44 status=wontfix, got %+v", iss44)
	}

	// Verify Dashboard hides dismissed shells (only CASE-ACTIVE-1 and CASE-NERV-42 remain visible) and inbox is empty!
	rows, inboxAfter, err := svc.Dashboard(ctx)
	if err != nil {
		t.Fatalf("Dashboard after resolution: %v", err)
	}
	if len(inboxAfter) != 0 {
		t.Fatalf("expected empty inbox after resolving all 3 proposals, got %d", len(inboxAfter))
	}
	var visibleIDs []string
	for _, r := range rows {
		visibleIDs = append(visibleIDs, r.Case.ID)
	}
	slices.Sort(visibleIDs)
	if !slices.Equal(visibleIDs, []string{"CASE-ACTIVE-1", "CASE-NERV-42"}) {
		t.Fatalf("expected only active/confirmed cases visible in Dashboard, got %v", visibleIDs)
	}

	// Re-running ProposeCasesForUnlinkedIssues must NOT re-propose already resolved/dismissed issues or standalone PRs!
	reproposed, err := svc.ProposeCasesForUnlinkedIssues(ctx)
	if err != nil || len(reproposed) != 0 {
		t.Fatalf("expected 0 re-proposed cases, got %v (err=%v)", reproposed, err)
	}

	cDirect, err := svc.OpenCaseWithExternalRef(ctx, "CASE-DIRECT-99", "직접 개설 자동 배속 검증", "github:sayaya1090/nerv#101", zone.Secure, 30, 1.5)
	if err != nil || cDirect.AssignedSeat != "nerv-dev" || cDirect.AssignedSession != "case-CASE-DIRECT-99" {
		t.Fatalf("expected OpenCaseWithExternalRef to auto-assign nerv-dev, got %+v err=%v", cDirect, err)
	}
}
