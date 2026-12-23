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
