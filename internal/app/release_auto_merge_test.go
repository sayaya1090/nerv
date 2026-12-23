package app

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestAutoMergeReleasePRs_MergesCleanSkipsConflictsAndUpdatesCandidateSHA(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mergeableTrue := true
	mergeableFalse := false
	fakeGH := &fakeReleasePRConnector{
		name:      "github-nerv",
		target:    "sayaya1090/nerv",
		allowPush: true,
		mergeSHA:  "9999888877776666555544443333222211110000",
		prs: map[int]port.GitHubPRDetail{
			101: {
				Number:    101,
				State:     "open",
				Mergeable: &mergeableTrue,
				HeadRef:   "nerv/case-101",
				BaseRef:   "main",
				HeadSHA:   "aaaa1111aaaa1111aaaa1111aaaa1111aaaa1111",
				URL:       "https://github.com/sayaya1090/nerv/pull/101",
			},
			102: {
				Number:    102,
				State:     "open",
				Mergeable: &mergeableFalse,
				HeadRef:   "nerv/case-102",
				BaseRef:   "main",
				HeadSHA:   "bbbb2222bbbb2222bbbb2222bbbb2222bbbb2222",
				URL:       "https://github.com/sayaya1090/nerv/pull/102",
			},
		},
	}

	svc := NewService(st, nil).WithConnectors(map[string]port.ExternalConnector{
		"github-nerv": fakeGH,
	})

	// Open two cases and link PR #101 (clean) and PR #102 (conflicted).
	for _, tc := range []struct {
		caseID string
		prNum  int
	}{
		{"CASE-101", 101},
		{"CASE-102", 102},
	} {
		if _, err := svc.OpenCase(ctx, tc.caseID, "test "+tc.caseID, zone.Secure, 30, 5); err != nil {
			t.Fatal(err)
		}
		prBytes, _ := json.Marshal(caseflow.CasePullRequest{
			Connector: "github-nerv",
			Repo:      "sayaya1090/nerv",
			Number:    tc.prNum,
			URL:       fakeGH.prs[tc.prNum].URL,
		})
		if _, err := st.AppendCase(ctx, tc.caseID, ledger.Event{
			Type:   ledger.CasePRLinked,
			CaseID: tc.caseID,
			Zone:   zone.Secure,
			Data:   prBytes,
		}); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := svc.PlanRelease(ctx, delivery.Release{
		ReleaseID:     "REL-AUTO-1",
		Version:       "v0.10.69",
		Title:         "Auto merge test",
		Zone:          zone.Secure,
		IncludedCases: []string{"CASE-101", "CASE-102"},
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "ci-build", Title: "CI Build", Status: delivery.MilestonePending},
		},
		Deployment: delivery.DeploymentPlan{
			Environment:  delivery.EnvStaging,
			Strategy:     delivery.StrategyRolling,
			Connector:    "github-nerv",
			RollbackRef:  "HEAD~1",
			CandidateSHA: "0000111100001111000011110000111100001111",
		},
	}); err != nil {
		t.Fatalf("PlanRelease: %v", err)
	}

	res := svc.AutoMergeReleasePRs(ctx, "REL-AUTO-1", "squash", "operator")
	if !res.Attempted {
		t.Fatal("expected Attempted=true")
	}
	if res.MergedCount != 1 || len(res.Merged) != 1 || res.Merged[0].Number != 101 {
		t.Fatalf("expected PR #101 merged, got %+v", res)
	}
	if len(res.ConflictPRs) != 1 || res.ConflictPRs[0].Number != 102 || res.ConflictPRs[0].Reason != "conflict" {
		t.Fatalf("expected PR #102 recorded as conflict, got %+v", res.ConflictPRs)
	}
	if res.CandidateSHA != fakeGH.mergeSHA {
		t.Fatalf("expected candidate_sha updated to %s, got %s", fakeGH.mergeSHA, res.CandidateSHA)
	}
	// Verify intermediate test dispatch was skipped so handlePlanRelease runs it once after all merges.
	if len(fakeGH.dispatchLog) != 0 {
		t.Fatalf("expected 0 intermediate workflow dispatches, got %d", len(fakeGH.dispatchLog))
	}
	rels, err := svc.ListReleases(ctx, zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	if got := rels["REL-AUTO-1"].Deployment.CandidateSHA; got != fakeGH.mergeSHA {
		t.Fatalf("persisted release candidate_sha = %s, want %s", got, fakeGH.mergeSHA)
	}
}

func TestAutoMergeReleasePRs_AutoResolvesConflictsAndEnforcesRetryLimit(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mergeableTrue := true
	mergeableFalse := false
	fakeGH := &fakeReleasePRConnector{
		name:      "github-nerv",
		target:    "sayaya1090/nerv",
		allowPush: true,
		mergeSHA:  "1111222233334444555566667777888899990000",
		prs: map[int]port.GitHubPRDetail{
			201: {
				Number:    201,
				State:     "open",
				Mergeable: &mergeableTrue,
				HeadRef:   "nerv/case-201",
				BaseRef:   "main",
				HeadSHA:   "cccc1111cccc1111cccc1111cccc1111cccc1111",
				URL:       "https://github.com/sayaya1090/nerv/pull/201",
			},
			202: {
				Number:    202,
				State:     "open",
				Mergeable: &mergeableFalse,
				HeadRef:   "nerv/case-202",
				BaseRef:   "main",
				HeadSHA:   "dddd2222dddd2222dddd2222dddd2222dddd2222",
				URL:       "https://github.com/sayaya1090/nerv/pull/202",
			},
		},
	}

	svc := NewService(st, nil).WithConnectors(map[string]port.ExternalConnector{
		"github-nerv": fakeGH,
	})
	for _, tc := range []struct {
		caseID string
		prNum  int
	}{
		{"CASE-201", 201},
		{"CASE-202", 202},
	} {
		if _, err := svc.OpenCase(ctx, tc.caseID, "test "+tc.caseID, zone.Secure, 30, 5); err != nil {
			t.Fatal(err)
		}
		prBytes, _ := json.Marshal(caseflow.CasePullRequest{
			Connector: "github-nerv",
			Repo:      "sayaya1090/nerv",
			Number:    tc.prNum,
			URL:       fakeGH.prs[tc.prNum].URL,
		})
		if _, err := st.AppendCase(ctx, tc.caseID, ledger.Event{
			Type:   ledger.CasePRLinked,
			CaseID: tc.caseID,
			Zone:   zone.Secure,
			Data:   prBytes,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.PlanRelease(ctx, delivery.Release{
		ReleaseID:     "REL-AUTO-CONFLICT",
		Version:       "v0.10.71",
		Title:         "Auto conflict resolve test",
		Zone:          zone.Secure,
		IncludedCases: []string{"CASE-201", "CASE-202"},
		TestSchedule: []delivery.TestMilestone{
			{MilestoneID: "ci-build", Title: "CI Build", Status: delivery.MilestonePending},
		},
		Deployment: delivery.DeploymentPlan{
			Environment:  delivery.EnvStaging,
			Strategy:     delivery.StrategyRolling,
			Connector:    "github-nerv",
			RollbackRef:  "HEAD~1",
			CandidateSHA: "0000111100001111000011110000111100001111",
		},
	}); err != nil {
		t.Fatalf("PlanRelease: %v", err)
	}

	var progressLabels []string
	resolveCalls := 0
	opts := AutoMergeOptions{
		OnProgress: func(ev ReleaseProgressEvent) {
			progressLabels = append(progressLabels, ev.Label)
		},
		OnConflictResolve: func(ctx context.Context, releaseID string, pr delivery.ReleasePRStatus) ConflictResolvingPR {
			resolveCalls++
			svc.RegisterPendingReleaseRemerge(pr.CaseID, releaseID, "squash", "operator")
			return ConflictResolvingPR{
				CaseID:    pr.CaseID,
				Repo:      pr.Repo,
				Number:    pr.Number,
				Status:    "delegated",
				RequestID: "req-conflict-1",
			}
		},
	}

	// Attempt 1: PR #201 merges, PR #202 triggers conflict delegation + registers pending re-merge.
	res1 := svc.AutoMergeReleasePRsWithOptions(ctx, "REL-AUTO-CONFLICT", "squash", "operator", opts)
	if res1.MergedCount != 1 || len(res1.ConflictResolving) != 1 || res1.ConflictResolving[0].Status != "delegated" {
		t.Fatalf("unexpected attempt 1 result: %+v", res1)
	}
	if len(progressLabels) < 3 {
		t.Fatalf("expected live progress events during AutoMergeReleasePRsWithOptions, got %v", progressLabels)
	}
	pending, ok := svc.ConsumePendingReleaseRemerge("CASE-202")
	if !ok || pending.ReleaseID != "REL-AUTO-CONFLICT" {
		t.Fatalf("expected pending re-merge registered for CASE-202, got ok=%v pending=%+v", ok, pending)
	}
	if _, dup := svc.ConsumePendingReleaseRemerge("CASE-202"); dup {
		t.Fatal("expected ConsumePendingReleaseRemerge to pop entry once")
	}

	// Attempt 2 (still within MaxAutoConflictResolveRetries=2): allowed.
	res2 := svc.AutoMergeReleasePRsWithOptions(ctx, "REL-AUTO-CONFLICT", "squash", "operator", opts)
	if len(res2.ConflictResolving) != 1 || res2.ConflictResolving[0].Status != "delegated" || resolveCalls != 2 {
		t.Fatalf("expected attempt 2 delegated (calls=%d), got %+v", resolveCalls, res2.ConflictResolving)
	}

	// Attempt 3 (exceeds MaxAutoConflictResolveRetries=2): blocked with limit_reached without calling resolver!
	res3 := svc.AutoMergeReleasePRsWithOptions(ctx, "REL-AUTO-CONFLICT", "squash", "operator", opts)
	if len(res3.ConflictResolving) != 1 || res3.ConflictResolving[0].Status != "limit_reached" || resolveCalls != 2 {
		t.Fatalf("expected attempt 3 limit_reached with resolveCalls still 2 (got %d): %+v", resolveCalls, res3.ConflictResolving)
	}
}
