package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestCaseProposalAutoSyncAdmitMergeAndDismiss(t *testing.T) {
	t.Parallel()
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
			Title:       "릴리즈 화면 지연 개선",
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
	if c42.AssignedSeat != "nerv-dev" || c42.AssignedSession != "default" {
		t.Fatalf("expected CASE-NERV-42 auto-assigned to nerv-dev (session default), got seat=%q sess=%q", c42.AssignedSeat, c42.AssignedSession)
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
	if err != nil || cDirect.AssignedSeat != "nerv-dev" || cDirect.AssignedSession != c42.AssignedSession {
		t.Fatalf("expected OpenCaseWithExternalRef to auto-assign nerv-dev, got %+v err=%v", cDirect, err)
	}
}

type failIssueUpdateOnceStore struct {
	port.ConditionalLedgerStore
	mu       sync.Mutex
	failNext bool
}

func (f *failIssueUpdateOnceStore) AppendGlobal(ctx context.Context, targetZone zone.Zone, evs ...ledger.Event) ([]int64, error) {
	f.mu.Lock()
	shouldFail := false
	if f.failNext {
		for _, ev := range evs {
			if ev.Type == ledger.IssueUpdated {
				shouldFail = true
				f.failNext = false
				break
			}
		}
	}
	f.mu.Unlock()
	if shouldFail {
		return nil, errors.New("simulated transient issue ledger write failure")
	}
	return f.ConditionalLedgerStore.AppendGlobal(ctx, targetZone, evs...)
}

func TestCaseProposalZoneIsolationConflictRetryAndConcurrency(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	rawStore, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	faultStore := &failIssueUpdateOnceStore{ConditionalLedgerStore: rawStore}
	svc := app.NewService(faultStore, declass.New())

	openEP := zone.EndpointProfile{
		Name:           "open-web",
		Zone:           zone.Open,
		BaseURL:        "https://api.openai.com/v1",
		AllowedDomains: []string{"api.openai.com"},
	}
	secEP := zone.EndpointProfile{
		Name:              "sec-local",
		Zone:              zone.Secure,
		BaseURL:           "http://127.0.0.1:11434/v1",
		ApprovedForSecure: true,
	}
	svc.WithEndpoints([]zone.EndpointProfile{openEP, secEP})

	// Provision ONLY an open-zone seat matching repo "pubsite" so open issues propose `open` Cases!
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID:            "pubsite-comms",
		ArchetypeID:       archetype.GrowthMarketer,
		Zone:              zone.Open,
		EndpointProfile:   "open-web",
		Delegate:          "codex",
		AllowedNamespaces: []string{"marketing/**"},
	}, openEP); err != nil {
		t.Fatalf("ProvisionSeat open: %v", err)
	}

	// Open one SECRET secure Case and one OPEN Case:
	if _, err := svc.OpenCase(ctx, "CASE-TOP-SECRET-777", "기밀 보안 사고 조사", zone.Secure, 60, 3.0); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.OpenCase(ctx, "CASE-PUBLIC-10", "공개 블로그 수정", zone.Open, 30, 1.0); err != nil {
		t.Fatal(err)
	}

	// P1-3: Propose an `open` Case for an `open` issue -> MUST NOT include `CASE-TOP-SECRET-777` in merge options!
	if _, err := svc.IngestExternalItems(ctx, "github-pubsite", zone.Open, []port.ExternalIssueEnvelope{
		{ExternalRef: "github:acme/pubsite#1", Title: "랜딩 문구 오타", State: "open", Kind: "bug", Severity: "low"},
		{ExternalRef: "github:acme/pubsite#2", Title: "배너 링크 확인", State: "open", Kind: "bug", Severity: "low"},
		{ExternalRef: "github:acme/pubsite#3", Title: "부분 실패 재시도 이슈", State: "open", Kind: "bug", Severity: "medium"},
	}, nil); err != nil {
		t.Fatalf("IngestExternalItems: %v", err)
	}

	allIngested, _ := svc.ListIssues(ctx, zone.Secure)
	findIssueID := func(extRef string) string {
		for id, iss := range allIngested {
			if iss.ExternalRef == extRef {
				return id
			}
		}
		t.Fatalf("missing issue for %s in %v", extRef, allIngested)
		return ""
	}
	id1 := findIssueID("github:acme/pubsite#1")
	id2 := findIssueID("github:acme/pubsite#2")
	id3 := findIssueID("github:acme/pubsite#3")

	prop1, dec1, err := svc.ProposeCaseForIssues(ctx, []string{id1})
	if err != nil {
		t.Fatalf("ProposeCaseForIssues #1: %v", err)
	}
	if prop1.Zone != zone.Open || dec1.Zone != zone.Open {
		t.Fatalf("expected open proposal zone, got case=%s dec=%s", prop1.Zone, dec1.Zone)
	}
	hasPublicMerge := false
	for _, opt := range dec1.Options {
		if strings.Contains(opt.OptionID, "CASE-TOP-SECRET-777") || strings.Contains(opt.Label, "CASE-TOP-SECRET-777") || strings.Contains(opt.ExpectedOutcome, "CASE-TOP-SECRET-777") {
			t.Fatalf("P1-3 regression: open case_propose card leaked secure Case ID! opt=%+v", opt)
		}
		if opt.OptionID == "merge_case:CASE-PUBLIC-10" {
			hasPublicMerge = true
		}
	}
	if !hasPublicMerge {
		t.Fatalf("expected open Case CASE-PUBLIC-10 to appear as merge option on open proposal, got %+v", dec1.Options)
	}

	// P1-4: Manually assign issue #2 to CASE-PUBLIC-10 AFTER its proposal was created, then try approving the stale proposal!
	prop2, dec2, err := svc.ProposeCaseForIssues(ctx, []string{id2})
	if err != nil {
		t.Fatalf("ProposeCaseForIssues #2: %v", err)
	}
	if _, err := svc.AssignIssuesToCase(ctx, dec2.CaseProposal.IssueIDs, "CASE-PUBLIC-10"); err != nil {
		t.Fatalf("manual AssignIssuesToCase: %v", err)
	}
	staleErr := svc.ResolveDecisionVerified(ctx, prop2.ID, dec2.DecisionID, "admit_case", "", "web")
	if !errors.Is(staleErr, app.ErrIssueAlreadyAssigned) {
		t.Fatalf("P1-4 regression: expected ErrIssueAlreadyAssigned when approving stale proposal, got %v", staleErr)
	}
	issuesAfterConflict, _ := svc.ListIssues(ctx, zone.Secure)
	if gotActive := issuesAfterConflict[dec2.CaseProposal.IssueIDs[0]].ActiveCaseID; gotActive != "CASE-PUBLIC-10" {
		t.Fatalf("P1-4 regression: stale proposal overwrote manual ActiveCaseID=%q!", gotActive)
	}

	// P2-2: Inject transient failure on IssueUpdated after DecisionResolved is written, then retry with the SAME option!
	prop3, dec3, err := svc.ProposeCaseForIssues(ctx, []string{id3})
	if err != nil {
		t.Fatalf("ProposeCaseForIssues #3: %v", err)
	}
	faultStore.mu.Lock()
	faultStore.failNext = true
	faultStore.mu.Unlock()
	if firstErr := svc.ResolveDecisionVerified(ctx, prop3.ID, dec3.DecisionID, "admit_case", "", "web"); firstErr == nil {
		t.Fatalf("expected injected IssueUpdated failure on first approval attempt")
	}
	retries, rErr := svc.IncompleteCaseProposalRetries(ctx)
	if rErr != nil || len(retries) != 1 || retries[0].CaseID != prop3.ID {
		t.Fatalf("expected IncompleteCaseProposalRetries to surface interrupted %s, got %+v (err=%v)", prop3.ID, retries, rErr)
	}
	if retryErr := svc.ResolveDecisionVerified(ctx, prop3.ID, dec3.DecisionID, "admit_case", "", "web"); retryErr != nil {
		t.Fatalf("P2-2 regression: retrying ResolveDecisionVerified with same option failed: %v", retryErr)
	}
	issuesAfterRetry, _ := svc.ListIssues(ctx, zone.Secure)
	if gotActive := issuesAfterRetry[dec3.CaseProposal.IssueIDs[0]].ActiveCaseID; gotActive != prop3.ID {
		t.Fatalf("P2-2 regression: issue ActiveCaseID not recovered on retry, got %q want %q", gotActive, prop3.ID)
	}

	// P2-3: Concurrent ProposeCaseForIssues calls on two issues yielding the same base slug MUST never write two CaseOpened events to one ledger!
	if _, err := svc.IngestExternalItems(ctx, "jira-race", zone.Open, []port.ExternalIssueEnvelope{
		{ExternalRef: "jira:RACE-100", Title: "동시 제안 A", State: "open", Kind: "bug", Severity: "medium"},
		{ExternalRef: "jira:RACE-100-DUP", Title: "동시 제안 B", State: "open", Kind: "bug", Severity: "medium"},
	}, nil); err != nil {
		t.Fatal(err)
	}
	// Create a second Service sharing the SAME underlying LedgerStore (simulating concurrent CLI + Web processes!)
	svcPeer := app.NewService(rawStore, declass.New())
	svcPeer.WithEndpoints([]zone.EndpointProfile{openEP, secEP})

	allIngested, _ = svc.ListIssues(ctx, zone.Secure)
	raceID := findIssueID("jira:RACE-100")

	var wg sync.WaitGroup
	wg.Add(2)
	var cA, cB *caseflow.Case
	var errA, errB error
	go func() {
		defer wg.Done()
		cA, _, errA = svc.ProposeCaseForIssues(ctx, []string{raceID})
	}()
	go func() {
		defer wg.Done()
		cB, _, errB = svcPeer.ProposeCaseForIssues(ctx, []string{raceID})
	}()
	wg.Wait()
	if errA != nil || errB != nil || cA == nil || cB == nil {
		t.Fatalf("P2-3 concurrent ProposeCaseForIssues failed: cA=%v errA=%v cB=%v errB=%v", cA, errA, cB, errB)
	}
	evsA, _ := rawStore.ReadCase(ctx, cA.ID, 0)
	openedCount := 0
	for _, ev := range evsA {
		if ev.Type == ledger.CaseOpened {
			openedCount++
		}
	}
	if openedCount != 1 {
		t.Fatalf("P2-3 regression: expected exactly 1 CaseOpened event in %s, got %d", cA.ID, openedCount)
	}
}

func TestCaseProposalInlineOverrideAdmitAndAudit(t *testing.T) {
	ctx := context.Background()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(store, declass.New())
	secEP := zone.EndpointProfile{Name: "sec-gw", Zone: zone.Secure, BaseURL: "https://llm.corp.internal/v1", ApprovedForSecure: true}
	svc.WithEndpoints([]zone.EndpointProfile{secEP}).WithRepos(map[string]string{"nerv": "/tmp/nerv-repo"})

	for _, sid := range []string{"seat-alpha", "seat-beta"} {
		if err := svc.ProvisionSeat(ctx, archetype.Seat{
			SeatID: sid, ArchetypeID: archetype.BackendDev, Zone: zone.Secure, Delegate: "codex",
			RepoID: "nerv", EndpointProfile: "sec-gw", AllowedNamespaces: []string{"services/nerv/**"},
		}, secEP); err != nil {
			t.Fatal(err)
		}
	}

	if err := svc.OpenIssue(ctx, delivery.Issue{
		IssueID: "ISS-EDIT-1", Title: "초안 제목", Body: "초안 상세 설명", Zone: zone.Secure, Kind: "feature", Severity: delivery.SeverityMedium, Status: delivery.IssueTriaged,
	}); err != nil {
		t.Fatal(err)
	}
	propCase, dec, err := svc.ProposeCaseForIssues(ctx, []string{"ISS-EDIT-1"})
	if err != nil {
		t.Fatalf("ProposeCaseForIssues: %v", err)
	}

	// Negative max_minutes and unknown seat must be rejected cleanly before mutating ledger.
	if err := svc.ResolveDecisionVerifiedWithOverride(ctx, propCase.ID, dec.DecisionID, "admit_case", "", "web", &app.CaseProposalOverride{
		MaxMinutes: -10,
	}); err == nil {
		t.Fatal("expected error for negative max_minutes")
	}
	if err := svc.ResolveDecisionVerifiedWithOverride(ctx, propCase.ID, dec.DecisionID, "admit_case", "", "web", &app.CaseProposalOverride{
		AssignedSeat: "nonexistent-seat",
	}); err == nil {
		t.Fatal("expected error for nonexistent assigned_seat")
	}

	// Admit with inline operator overrides.
	override := &app.CaseProposalOverride{
		Goal:         "수정된 케이스 목표",
		Details:      "1. 백엔드 오버라이드 구현\n2. UI 인라인 편집 추가",
		AssignedSeat: "seat-beta",
		MaxMinutes:   90,
		TargetBranch: "release/v2",
	}
	if err := svc.ResolveDecisionVerifiedWithOverride(ctx, propCase.ID, dec.DecisionID, "admit_case", "", "web:mgr", override); err != nil {
		t.Fatalf("ResolveDecisionVerifiedWithOverride: %v", err)
	}

	// Replayed Case must reflect all overridden fields.
	loaded, evs, err := svc.LoadCaseWithEvents(ctx, propCase.ID)
	if err != nil {
		t.Fatalf("LoadCaseWithEvents: %v", err)
	}
	if loaded.State != caseflow.Investigating {
		t.Fatalf("expected state=investigating, got %s", loaded.State)
	}
	if loaded.Goal != override.Goal {
		t.Fatalf("expected goal=%q, got %q", override.Goal, loaded.Goal)
	}
	if loaded.Details != override.Details {
		t.Fatalf("expected details=%q, got %q", override.Details, loaded.Details)
	}
	if loaded.AssignedSeat != "seat-beta" {
		t.Fatalf("expected assigned_seat=seat-beta, got %q", loaded.AssignedSeat)
	}
	if loaded.Appetite.MaxMinutes != 90 {
		t.Fatalf("expected max_minutes=90, got %d", loaded.Appetite.MaxMinutes)
	}
	if loaded.TargetBranch != "release/v2" {
		t.Fatalf("expected target_branch=release/v2, got %q", loaded.TargetBranch)
	}

	// Audit ledger `decision.resolved` event must record `proposal_override`.
	foundAudit := false
	for _, ev := range evs {
		if ev.Type != ledger.DecisionResolved {
			continue
		}
		var payload struct {
			DecisionID       string                    `json:"decision_id"`
			Action           string                    `json:"action"`
			ProposalOverride *app.CaseProposalOverride `json:"proposal_override"`
		}
		if err := json.Unmarshal(ev.Data, &payload); err != nil {
			t.Fatalf("unmarshal decision.resolved: %v", err)
		}
		if payload.DecisionID == dec.DecisionID && payload.ProposalOverride != nil {
			foundAudit = true
			if payload.ProposalOverride.Goal != override.Goal ||
				payload.ProposalOverride.AssignedSeat != "seat-beta" ||
				payload.ProposalOverride.MaxMinutes != 90 ||
				payload.ProposalOverride.TargetBranch != "release/v2" {
				t.Fatalf("unexpected audit proposal_override: %+v", payload.ProposalOverride)
			}
		}
	}
	if !foundAudit {
		t.Fatal("expected decision.resolved audit ledger event to record proposal_override")
	}
}

func TestCaseProposalOverrideReleaseAutoMergeAndProject(t *testing.T) {
	ctx := context.Background()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(store, declass.New())
	secEP := zone.EndpointProfile{Name: "sec-gw", Zone: zone.Secure, BaseURL: "https://llm.corp.internal/v1", ApprovedForSecure: true}
	ws := workspace.Workspace{
		ID:   "ws-nerv",
		Name: "NERV",
		Projects: map[string]workspace.Project{
			"proj-ui": {ID: "proj-ui", Name: "Web UI"},
		},
		Seats: []string{"seat-alpha"},
	}
	svc.WithEndpoints([]zone.EndpointProfile{secEP}).
		WithRepos(map[string]string{"nerv": "/tmp/nerv-repo"}).
		WithWorkspaces(map[string]workspace.Workspace{"ws-nerv": ws})

	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "seat-alpha", ArchetypeID: archetype.BackendDev, Zone: zone.Secure, Delegate: "codex",
		RepoID: "nerv", EndpointProfile: "sec-gw", AllowedNamespaces: []string{"services/nerv/**"},
	}, secEP); err != nil {
		t.Fatal(err)
	}

	if _, err := svc.PlanRelease(ctx, delivery.Release{
		ReleaseID:    "REL-504",
		Version:      "v0.10.74",
		Title:        "Inbox Proposal Release",
		WorkspaceID:  "ws-nerv",
		Zone:         zone.Secure,
		State:        delivery.ReleasePlanning,
		TestSchedule: []delivery.TestMilestone{{MilestoneID: "ms-1", Title: "Smoke"}},
		Deployment:   delivery.DeploymentPlan{Environment: "staging", Strategy: "rolling", RollbackRef: "v0.10.73"},
	}); err != nil {
		t.Fatalf("PlanRelease: %v", err)
	}

	if err := svc.OpenIssue(ctx, delivery.Issue{
		IssueID: "ISS-504-1", Title: "수신함 제안 릴리즈 연동", Body: "상세", Zone: zone.Secure,
		Kind: "feature", Severity: delivery.SeverityMedium, Status: delivery.IssueTriaged,
	}); err != nil {
		t.Fatal(err)
	}
	propCase, dec, err := svc.ProposeCaseForIssues(ctx, []string{"ISS-504-1"})
	if err != nil {
		t.Fatalf("ProposeCaseForIssues: %v", err)
	}

	// Unknown project and unknown target release must be rejected.
	if err := svc.ResolveDecisionVerifiedWithOverride(ctx, propCase.ID, dec.DecisionID, "admit_case", "", "web", &app.CaseProposalOverride{
		WorkspaceID: "ws-nerv",
		ProjectID:   "proj-missing",
	}); err == nil {
		t.Fatal("expected error for unknown project_id")
	}
	if err := svc.ResolveDecisionVerifiedWithOverride(ctx, propCase.ID, dec.DecisionID, "admit_case", "", "web", &app.CaseProposalOverride{
		WorkspaceID:     "ws-nerv",
		TargetReleaseID: "REL-MISSING",
	}); err == nil {
		t.Fatal("expected error for unknown target_release_id")
	}

	// Admit with target_release_id, auto_merge_on_verify, and project_id.
	override := &app.CaseProposalOverride{
		WorkspaceID:       "ws-nerv",
		TargetReleaseID:   "REL-504",
		AutoMergeOnVerify: true,
		ProjectID:         "proj-ui",
	}
	if err := svc.ResolveDecisionVerifiedWithOverride(ctx, propCase.ID, dec.DecisionID, "admit_case", "", "web:mgr", override); err != nil {
		t.Fatalf("ResolveDecisionVerifiedWithOverride: %v", err)
	}

	loaded, err := svc.LoadCase(ctx, propCase.ID)
	if err != nil {
		t.Fatalf("LoadCase: %v", err)
	}
	if loaded.TargetReleaseID != "REL-504" {
		t.Fatalf("expected target_release_id=REL-504, got %q", loaded.TargetReleaseID)
	}
	if !loaded.AutoMergeOnVerify {
		t.Fatal("expected auto_merge_on_verify=true")
	}
	if loaded.ProjectID != "proj-ui" {
		t.Fatalf("expected project_id=proj-ui, got %q", loaded.ProjectID)
	}

	rels, err := svc.ListReleases(ctx, zone.Secure)
	if err != nil {
		t.Fatalf("ListReleases: %v", err)
	}
	rel := rels["REL-504"]
	if !slices.Contains(rel.IncludedCases, propCase.ID) {
		t.Fatalf("expected REL-504 included_cases to contain %s, got %v", propCase.ID, rel.IncludedCases)
	}
}

func TestResolveCaseProposalDefaults(t *testing.T) {
	// 1. No existing release, no override -> earliest active release + auto_merge_on_verify=true
	d := app.ResolveCaseProposalDefaults("", false, []string{"REL-2026-01", "REL-2026-02"}, nil)
	if d.TargetReleaseID != "REL-2026-01" || !d.AutoMergeOnVerify {
		t.Fatalf("expected earliest active release + auto_merge=true, got %+v", d)
	}

	// 2. Explicit opt-out of release via JSON `{"target_release_id":""}`
	var optOutRel app.CaseProposalOverride
	if err := json.Unmarshal([]byte(`{"target_release_id":""}`), &optOutRel); err != nil {
		t.Fatalf("unmarshal optOutRel: %v", err)
	}
	d = app.ResolveCaseProposalDefaults("", false, []string{"REL-2026-01"}, &optOutRel)
	if d.TargetReleaseID != "" || d.AutoMergeOnVerify {
		t.Fatalf("expected explicit empty release opt-out to clear both fields, got %+v", d)
	}

	// 3. Explicit opt-out of auto_merge via JSON `{"auto_merge_on_verify":false}`
	var optOutMerge app.CaseProposalOverride
	if err := json.Unmarshal([]byte(`{"auto_merge_on_verify":false}`), &optOutMerge); err != nil {
		t.Fatalf("unmarshal optOutMerge: %v", err)
	}
	d = app.ResolveCaseProposalDefaults("", false, []string{"REL-2026-01"}, &optOutMerge)
	if d.TargetReleaseID != "REL-2026-01" || d.AutoMergeOnVerify {
		t.Fatalf("expected default release with explicit auto_merge=false, got %+v", d)
	}

	// 4. No active releases -> empty release and auto_merge=false
	d = app.ResolveCaseProposalDefaults("", false, nil, nil)
	if d.TargetReleaseID != "" || d.AutoMergeOnVerify {
		t.Fatalf("expected empty defaults without active releases, got %+v", d)
	}
}

func TestAdmitCase_AppliesDefaultReleaseAndRespectsExplicitOptOut(t *testing.T) {
	ctx := context.Background()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(store, declass.New())
	secEP := zone.EndpointProfile{Name: "sec-gw", Zone: zone.Secure, ApprovedForSecure: true}
	svc.WithEndpoints([]zone.EndpointProfile{secEP}).
		WithRepos(map[string]string{"nerv": "/tmp/nerv-repo"})
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "seat-alpha", ArchetypeID: archetype.BackendDev, Zone: zone.Secure, Delegate: "codex",
		RepoID: "nerv", EndpointProfile: "sec-gw", AllowedNamespaces: []string{"services/nerv/**"},
	}, secEP); err != nil {
		t.Fatal(err)
	}

	// Seed an active secure release.
	if _, err := svc.PlanRelease(ctx, delivery.Release{
		ReleaseID:    "REL-675-DEFAULT",
		Version:      "v0.10.90",
		Title:        "Default Target Release",
		Zone:         zone.Secure,
		State:        delivery.ReleasePlanning,
		TestSchedule: []delivery.TestMilestone{{MilestoneID: "ms-1", Title: "Smoke"}},
		Deployment:   delivery.DeploymentPlan{Environment: "staging", Strategy: "rolling", RollbackRef: "v0.10.89"},
	}); err != nil {
		t.Fatalf("PlanRelease: %v", err)
	}

	// Case 1: admit_case with nil override (e.g., 1-click approve from drawer/CLI/API) -> auto-applies default release + auto_merge_on_verify=true.
	if err := svc.OpenIssue(ctx, delivery.Issue{
		IssueID:  "ISS-675-1",
		Title:    "기본 릴리즈 자동 편입 테스트",
		Body:     "상세",
		Zone:     zone.Secure,
		Kind:     "bug",
		Severity: delivery.SeverityMedium,
		Status:   delivery.IssueTriaged,
	}); err != nil {
		t.Fatalf("OpenIssue 1: %v", err)
	}
	propCase1, dec1, err := svc.ProposeCaseForIssues(ctx, []string{"ISS-675-1"})
	if err != nil {
		t.Fatalf("ProposeCaseForIssues 1: %v", err)
	}
	if err := svc.ResolveDecisionVerified(ctx, propCase1.ID, dec1.DecisionID, "admit_case", "", "web:mgr"); err != nil {
		t.Fatalf("ResolveDecisionVerified 1: %v", err)
	}
	loaded1, err := svc.LoadCase(ctx, propCase1.ID)
	if err != nil {
		t.Fatalf("LoadCase 1: %v", err)
	}
	if loaded1.TargetReleaseID != "REL-675-DEFAULT" || !loaded1.AutoMergeOnVerify {
		t.Fatalf("expected default release REL-675-DEFAULT + auto_merge=true on nil override, got rel=%q auto_merge=%v", loaded1.TargetReleaseID, loaded1.AutoMergeOnVerify)
	}
	rels, err := svc.ListReleases(ctx, zone.Secure)
	if err != nil {
		t.Fatalf("ListReleases: %v", err)
	}
	if !slices.Contains(rels["REL-675-DEFAULT"].IncludedCases, propCase1.ID) {
		t.Fatalf("expected REL-675-DEFAULT included_cases to contain %s, got %v", propCase1.ID, rels["REL-675-DEFAULT"].IncludedCases)
	}

	// Case 2: admit_case with explicit opt-out override (`target_release_id: ""`) -> honors opt-out.
	if err := svc.OpenIssue(ctx, delivery.Issue{
		IssueID:  "ISS-675-2",
		Title:    "명시적 릴리즈 해제 존중 테스트",
		Body:     "상세",
		Zone:     zone.Secure,
		Kind:     "bug",
		Severity: delivery.SeverityMedium,
		Status:   delivery.IssueTriaged,
	}); err != nil {
		t.Fatalf("OpenIssue 2: %v", err)
	}
	propCase2, dec2, err := svc.ProposeCaseForIssues(ctx, []string{"ISS-675-2"})
	if err != nil {
		t.Fatalf("ProposeCaseForIssues 2: %v", err)
	}
	var explicitOptOut app.CaseProposalOverride
	if err := json.Unmarshal([]byte(`{"target_release_id":"","auto_merge_on_verify":false}`), &explicitOptOut); err != nil {
		t.Fatalf("unmarshal explicitOptOut: %v", err)
	}
	if err := svc.ResolveDecisionVerifiedWithOverride(ctx, propCase2.ID, dec2.DecisionID, "admit_case", "", "web:mgr", &explicitOptOut); err != nil {
		t.Fatalf("ResolveDecisionVerifiedWithOverride 2: %v", err)
	}
	loaded2, err := svc.LoadCase(ctx, propCase2.ID)
	if err != nil {
		t.Fatalf("LoadCase 2: %v", err)
	}
	if loaded2.TargetReleaseID != "" || loaded2.AutoMergeOnVerify {
		t.Fatalf("expected explicit opt-out respected, got rel=%q auto_merge=%v", loaded2.TargetReleaseID, loaded2.AutoMergeOnVerify)
	}
}
