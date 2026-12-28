package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestAutoRequestReleaseFailureTriage_IdempotencyHintAndCandidateRefresh(t *testing.T) {
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	svc := app.NewService(st, nil)

	sha1 := "1111111111111111111111111111111111111111"
	sha2 := "2222222222222222222222222222222222222222"
	rel := delivery.Release{
		ReleaseID: "REL-TRIAGE-1",
		Version:   "v0.10.60",
		Title:     "Triage Test Release",
		Zone:      zone.Secure,
		ProjectID: "stg",
		TargetIDs: []string{"stg"},
		State:     delivery.ReleaseTesting,
		TestSchedule: []delivery.TestMilestone{
			{
				MilestoneID: "console-build",
				StageID:     "stg",
				Title:       "CI Build & Tests",
				Workflow:    "ci.yml",
				Trigger:     "dispatch",
				Status:      delivery.MilestonePending,
			},
		},
		Deployment: delivery.DeploymentPlan{
			Environment:  delivery.EnvStaging,
			CandidateSHA: sha1,
		},
	}
	raw, _ := json.Marshal(rel)
	if _, err := st.AppendGlobal(ctx, zone.Secure, ledger.Event{
		Type:  ledger.ReleasePlanned,
		Zone:  zone.Secure,
		Actor: ledger.Actor{Kind: "manager", ID: "test"},
		Data:  raw,
	}); err != nil {
		t.Fatalf("AppendGlobal: %v", err)
	}

	flakeReport := &delivery.ReleaseCIReport{
		CandidateSHA: sha1,
		Checks: []delivery.CIWorkflowCheck{
			{
				Workflow:       "ci.yml",
				CommitSHA:      sha1,
				RunID:          "999",
				Status:         delivery.CIStatusFailed,
				RunURL:         "https://github.com/sayaya1090/nerv/actions/runs/999",
				FailureSummary: "go-test-app failed",
				FailureLog:     "--- FAIL: TestNudge\n    git rev-parse: signal: segmentation fault ()\n" + strings.Repeat("Post job cleanup.\n", 300),
			},
		},
	}

	// 1. First failure creates exactly 1 triage card with flake recommendation.
	created, err := svc.AutoRequestReleaseFailureTriage(ctx, rel.ReleaseID, flakeReport)
	if err != nil {
		t.Fatalf("AutoRequestReleaseFailureTriage: %v", err)
	}
	if created != 1 {
		t.Fatalf("expected 1 triage card created, got %d", created)
	}

	globalDecs, err := svc.GlobalDecisions(ctx)
	if err != nil {
		t.Fatalf("GlobalDecisions: %v", err)
	}
	if len(globalDecs) != 1 {
		t.Fatalf("expected 1 global decision, got %d", len(globalDecs))
	}
	var firstCard caseflow.DecisionItem
	for _, d := range globalDecs {
		firstCard = d
	}
	if firstCard.Kind != caseflow.KindReleaseFailureTriage {
		t.Fatalf("expected kind release_failure_triage, got %q", firstCard.Kind)
	}
	if firstCard.CaseID != "" {
		t.Fatalf("expected empty CaseID, got %q", firstCard.CaseID)
	}
	if firstCard.RefID != "REL-TRIAGE-1:console-build" || firstCard.TargetSHA256 != sha1 {
		t.Fatalf("unexpected ref/target: ref=%q sha=%q", firstCard.RefID, firstCard.TargetSHA256)
	}
	if firstCard.Recommendation != "rerun_milestone" {
		t.Fatalf("expected rerun_milestone recommendation for SIGSEGV flake, got %q", firstCard.Recommendation)
	}
	joinedEv := strings.Join(firstCard.TriedAndEvidence, "\n")
	for _, want := range []string{"REL-TRIAGE-1", "console-build", "go-test-app failed", "signal: segmentation fault", "actions/runs/999"} {
		if !strings.Contains(joinedEv, want) {
			t.Fatalf("expected evidence to contain %q, got:\n%s", want, joinedEv)
		}
	}

	// 2. Re-calling for the same (release, milestone, sha1) is idempotent.
	createdAgain, err := svc.AutoRequestReleaseFailureTriage(ctx, rel.ReleaseID, flakeReport)
	if err != nil {
		t.Fatalf("AutoRequestReleaseFailureTriage(2nd): %v", err)
	}
	if createdAgain != 0 {
		t.Fatalf("expected 0 duplicate cards for same candidate_sha, got %d", createdAgain)
	}

	// 3. Updating candidate_sha to sha2 and failing with a code assertion issues a fresh card recommending create_fix_case.
	rel.Deployment.CandidateSHA = sha2
	raw2, _ := json.Marshal(rel)
	if _, err := st.AppendGlobal(ctx, zone.Secure, ledger.Event{
		Type:  ledger.ReleasePlanned,
		Zone:  zone.Secure,
		Actor: ledger.Actor{Kind: "manager", ID: "test"},
		Data:  raw2,
	}); err != nil {
		t.Fatalf("AppendGlobal(sha2): %v", err)
	}
	codeFailReport := &delivery.ReleaseCIReport{
		CandidateSHA: sha2,
		Checks: []delivery.CIWorkflowCheck{
			{
				Workflow:       "ci.yml",
				CommitSHA:      sha2,
				RunID:          "1000",
				Status:         delivery.CIStatusFailed,
				RunURL:         "https://github.com/sayaya1090/nerv/actions/runs/1000",
				FailureSummary: "TestLogin failed: expected 200 got 500",
				FailureLog:     "--- FAIL: TestLogin (0.01s)\n    login_test.go:42: expected 200, got 500",
			},
		},
	}
	created2, err := svc.AutoRequestReleaseFailureTriage(ctx, rel.ReleaseID, codeFailReport)
	if err != nil {
		t.Fatalf("AutoRequestReleaseFailureTriage(sha2): %v", err)
	}
	if created2 != 1 {
		t.Fatalf("expected 1 fresh triage card for sha2, got %d", created2)
	}
	globalDecs2, _ := svc.GlobalDecisions(ctx)
	if len(globalDecs2) != 2 {
		t.Fatalf("expected 2 total triage decisions, got %d", len(globalDecs2))
	}
	var secondCard caseflow.DecisionItem
	for _, d := range globalDecs2 {
		if d.TargetSHA256 == sha2 {
			secondCard = d
		}
	}
	if secondCard.Recommendation != "create_fix_case" {
		t.Fatalf("expected create_fix_case recommendation for code failure, got %q", secondCard.Recommendation)
	}
}

func TestExecuteReleaseFailureTriageAction_CreateFixCaseIdempotentAndStale(t *testing.T) {
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	svc := app.NewService(st, nil)
	svc.WithWorkspaces(map[string]workspace.Workspace{
		"ws-nerv": {ID: "ws-nerv", Name: "NERV"},
	})

	sha := "3333333333333333333333333333333333333333"
	rel := delivery.Release{
		ReleaseID:   "REL-FIX-1",
		Version:     "v0.11.0",
		Title:       "Fix Case Release",
		Zone:        zone.Secure,
		WorkspaceID: "ws-nerv",
		State:       delivery.ReleaseTesting,
		TestSchedule: []delivery.TestMilestone{
			{
				MilestoneID:    "unit-script",
				StageID:        "stg",
				Title:          "Unit Script",
				Script:         "go test ./...",
				Status:         delivery.MilestoneFailed,
				VerifiedSHA:    sha,
				ArtifactURI:    "file:///tmp/run.log",
				FailureSummary: "TestParser panicked",
				FailureLog:     "panic: runtime error: index out of range",
			},
		},
		Deployment: delivery.DeploymentPlan{
			Environment:  delivery.EnvStaging,
			CandidateSHA: sha,
			RollbackRef:  "v0.10.85",
		},
	}
	raw, _ := json.Marshal(rel)
	if _, err := st.AppendGlobal(ctx, zone.Secure, ledger.Event{
		Type:  ledger.ReleasePlanned,
		Zone:  zone.Secure,
		Actor: ledger.Actor{Kind: "manager", ID: "test"},
		Data:  raw,
	}); err != nil {
		t.Fatalf("AppendGlobal: %v", err)
	}

	created, err := svc.AutoRequestReleaseFailureTriage(ctx, rel.ReleaseID, nil)
	if err != nil || created != 1 {
		t.Fatalf("AutoRequestReleaseFailureTriage: created=%d err=%v", created, err)
	}
	globalDecs, _ := svc.GlobalDecisions(ctx)
	var card caseflow.DecisionItem
	for _, d := range globalDecs {
		card = d
	}

	// Execute create_fix_case -> opens a new case in ws-nerv with failure context.
	res1, err := svc.ExecuteReleaseFailureTriageAction(ctx, card, "create_fix_case")
	if err != nil {
		t.Fatalf("ExecuteReleaseFailureTriageAction(create_fix_case): %v", err)
	}
	if res1.CreatedCaseID == "" {
		t.Fatalf("expected CreatedCaseID to be populated")
	}
	c, err := svc.LoadCase(ctx, res1.CreatedCaseID)
	if err != nil || c == nil {
		t.Fatalf("LoadCase(%s): %v", res1.CreatedCaseID, err)
	}
	if c.WorkspaceID != "ws-nerv" {
		t.Fatalf("expected created case workspace ws-nerv, got %q", c.WorkspaceID)
	}
	if !strings.Contains(c.Details, "REL-FIX-1") || !strings.Contains(c.Details, "index out of range") {
		t.Fatalf("expected failure context in case details, got:\n%s", c.Details)
	}

	// Re-executing create_fix_case returns the exact same case ID without creating duplicates.
	res2, err := svc.ExecuteReleaseFailureTriageAction(ctx, card, "create_fix_case")
	if err != nil {
		t.Fatalf("ExecuteReleaseFailureTriageAction(2nd): %v", err)
	}
	if res2.CreatedCaseID != res1.CreatedCaseID {
		t.Fatalf("expected idempotent case ID %q, got %q", res1.CreatedCaseID, res2.CreatedCaseID)
	}

	// Dismiss is a no-op.
	resDismiss, err := svc.ExecuteReleaseFailureTriageAction(ctx, card, "dismiss")
	if err != nil || resDismiss.CreatedCaseID != "" || resDismiss.RerunDispatched {
		t.Fatalf("unexpected dismiss result: %+v err=%v", resDismiss, err)
	}

	// Stale check: active while failed, stale once milestone passes.
	rels, _ := svc.ListReleases(ctx, zone.Secure)
	if svc.IsReleaseFailureTriageStale(card, rels, nil) {
		t.Fatalf("expected card to be active while milestone is failed")
	}
	if _, _, err := svc.UpdateReleaseMilestone(ctx, rel.ReleaseID, "unit-script", delivery.MilestonePassed, "", "", "manager"); err != nil {
		t.Fatalf("UpdateReleaseMilestone(passed): %v", err)
	}
	relsAfter, _ := svc.ListReleases(ctx, zone.Secure)
	if !svc.IsReleaseFailureTriageStale(card, relsAfter, nil) {
		t.Fatalf("expected card to become stale once milestone passes")
	}
}

func TestExecuteReleaseFailureTriageAction_DeduplicatesSameSignatureAcrossMilestones(t *testing.T) {
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	svc := app.NewService(st, nil)
	svc.WithWorkspaces(map[string]workspace.Workspace{
		"ws-nerv": {ID: "ws-nerv", Name: "NERV"},
	})

	sha := "7f363ee9de09aa86b7b6bf0c0b2e712345bfad8d"
	rel := delivery.Release{
		ReleaseID:   "REL-2026.12.25-v0.10.86",
		Version:     "v0.10.86",
		Title:       "Dedup Smoke Triage Test",
		Zone:        zone.Secure,
		WorkspaceID: "ws-nerv",
		State:       delivery.ReleaseTesting,
		TestSchedule: []delivery.TestMilestone{
			{
				MilestoneID:    "console-build",
				StageID:        "nerv-staging",
				Title:          "Console Build",
				Workflow:       "ci.yml",
				Status:         delivery.MilestoneFailed,
				VerifiedSHA:    sha,
				ArtifactURI:    "https://github.com/sayaya1090/nerv/actions/runs/51676070808",
				FailureSummary: "console-smoke (Smoke test demo in Chromium)",
				FailureLog:     "5 !== 2 at demo-smoke.cjs:40",
			},
			{
				MilestoneID:    "demo-deploy",
				StageID:        "nerv-staging",
				Title:          "Demo Deploy",
				Workflow:       "console-demo-pages.yml",
				Status:         delivery.MilestoneFailed,
				VerifiedSHA:    sha,
				ArtifactURI:    "https://github.com/sayaya1090/nerv/actions/runs/51676077136",
				FailureSummary: "build (Smoke test demo in Chromium)",
				FailureLog:     "5 !== 2 at demo-smoke.cjs:40",
			},
		},
		Deployment: delivery.DeploymentPlan{
			Environment:  delivery.EnvStaging,
			CandidateSHA: sha,
			RollbackRef:  "v0.10.85",
		},
	}
	raw, _ := json.Marshal(rel)
	if _, err := st.AppendGlobal(ctx, zone.Secure, ledger.Event{
		Type:  ledger.ReleasePlanned,
		Zone:  zone.Secure,
		Actor: ledger.Actor{Kind: "manager", ID: "test"},
		Data:  raw,
	}); err != nil {
		t.Fatalf("AppendGlobal: %v", err)
	}

	created, err := svc.AutoRequestReleaseFailureTriage(ctx, rel.ReleaseID, nil)
	if err != nil || created != 2 {
		t.Fatalf("AutoRequestReleaseFailureTriage: created=%d err=%v", created, err)
	}
	globalDecs, _ := svc.GlobalDecisions(ctx)
	var cardBuild, cardDemo caseflow.DecisionItem
	for _, d := range globalDecs {
		if strings.HasSuffix(d.RefID, ":console-build") {
			cardBuild = d
		} else if strings.HasSuffix(d.RefID, ":demo-deploy") {
			cardDemo = d
		}
	}
	if cardBuild.DecisionID == "" || cardDemo.DecisionID == "" {
		t.Fatalf("expected triage cards for both console-build and demo-deploy")
	}

	// First milestone opens a new fix case.
	res1, err := svc.ExecuteReleaseFailureTriageAction(ctx, cardBuild, "create_fix_case")
	if err != nil {
		t.Fatalf("ExecuteReleaseFailureTriageAction(console-build): %v", err)
	}
	if res1.CreatedCaseID == "" || res1.Deduplicated {
		t.Fatalf("expected fresh case for console-build, got %+v", res1)
	}

	// Second milestone with identical step signature reuses the same case and links its milestone/run URL.
	res2, err := svc.ExecuteReleaseFailureTriageAction(ctx, cardDemo, "create_fix_case")
	if err != nil {
		t.Fatalf("ExecuteReleaseFailureTriageAction(demo-deploy): %v", err)
	}
	if res2.CreatedCaseID != res1.CreatedCaseID || !res2.Deduplicated {
		t.Fatalf("expected deduplicated reuse of %q, got %+v", res1.CreatedCaseID, res2)
	}

	caseIDs, err := st.ListCases(ctx)
	if err != nil {
		t.Fatalf("ListCases: %v", err)
	}
	if len(caseIDs) != 1 {
		t.Fatalf("expected exactly 1 triage case for duplicate signature, got %d (%v)", len(caseIDs), caseIDs)
	}
	loaded, err := svc.LoadCase(ctx, res1.CreatedCaseID)
	if err != nil || loaded == nil {
		t.Fatalf("LoadCase: %v", err)
	}
	for _, want := range []string{"console-build", "demo-deploy", "console-demo-pages.yml", "actions/runs/51676077136"} {
		if !strings.Contains(loaded.Details, want) {
			t.Fatalf("expected deduplicated case details to link %q, got:\n%s", want, loaded.Details)
		}
	}

	// Advancing candidate_sha cleans up unstarted waiting triage cases from the old SHA.
	newSHA := "05e01b758985aaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	if _, err := svc.UpdateReleasePlan(ctx, rel.ReleaseID, app.ReleasePlanPatch{
		CandidateSHA: &newSHA,
	}); err != nil {
		t.Fatalf("UpdateReleasePlan(newSHA): %v", err)
	}
	afterCleanup, err := svc.LoadCase(ctx, res1.CreatedCaseID)
	if err != nil || afterCleanup == nil {
		t.Fatalf("LoadCase after cleanup: %v", err)
	}
	if afterCleanup.State != caseflow.Closed {
		t.Fatalf("expected obsolete waiting triage case to be closed on SHA advance, got state=%q", afterCleanup.State)
	}
	if !svc.GetCaseArchive(res1.CreatedCaseID, zone.Secure, zone.Secure).Archived {
		t.Fatalf("expected obsolete waiting triage case to be archived on SHA advance")
	}
}

func TestPublishedTagConflictTriage(t *testing.T) {
	ctx := t.Context()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, nil)
	sha := strings.Repeat("a", 40)
	log := "Tag v2 already exists at " + strings.Repeat("b", 40) + " (expected " + sha + ")"
	if hint, _ := app.ClassifyReleaseFailureHint("", `echo "Tag ${TAG_NAME} already exists at ${existing_sha} (expected ${TARGET_SHA})"`); strings.Contains(hint, "태그") {
		t.Fatal(hint)
	}
	rel := delivery.Release{ReleaseID: "REL-tag", Version: "v2", Zone: zone.Secure, State: delivery.ReleaseTesting, Deployment: delivery.DeploymentPlan{CandidateSHA: sha}, TestSchedule: []delivery.TestMilestone{{MilestoneID: "publish", Status: delivery.MilestoneFailed, FailureLog: log}}}
	raw, _ := json.Marshal(rel)
	if _, err = st.AppendGlobal(ctx, zone.Secure, ledger.Event{Type: ledger.ReleasePlanned, Zone: zone.Secure, Actor: ledger.Actor{Kind: "manager", ID: "test"}, Data: raw}); err != nil {
		t.Fatal(err)
	}
	if n, err := svc.AutoRequestReleaseFailureTriage(ctx, rel.ReleaseID, nil); err != nil || n != 1 {
		t.Fatalf("created %d: %v", n, err)
	}
	cards, err := svc.GlobalDecisions(ctx)
	if err != nil || len(cards) != 1 {
		t.Fatal(cards, err)
	}
	for _, card := range cards {
		if len(card.Options) != 1 || card.Options[0].OptionID != "dismiss" {
			t.Fatal(card.Options)
		}
		if _, err := svc.ExecuteReleaseFailureTriageAction(ctx, card, "create_fix_case"); !errors.Is(err, app.ErrPublishedRelease) {
			t.Fatalf("stale fix action: %v", err)
		}
		if err := svc.RequestMilestoneWaive(ctx, "", "dec_tag", rel.ReleaseID, "publish", "retry"); !errors.Is(err, app.ErrPublishedRelease) {
			t.Fatalf("waive conflict: %v", err)
		}
		if card.Recommendation != "dismiss" || !strings.Contains(card.BlockingImpact, "태그") || strings.Contains(card.Options[0].Label, "권장") {
			t.Fatal(card)
		}
	}
}
