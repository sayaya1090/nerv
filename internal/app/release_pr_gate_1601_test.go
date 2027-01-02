package app

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func moveCaseState1601(t *testing.T, st *jsonl.Store, caseID string, from, to caseflow.HillState) {
	t.Helper()
	b, _ := json.Marshal(hillMovedPayload{From: from, To: to, Reason: "test-1601"})
	if _, err := st.AppendCase(context.Background(), caseID, ledger.Event{
		Type:  ledger.HillMoved,
		CaseID: caseID,
		Zone:  zone.Secure,
		Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"},
		Data:  b,
	}); err != nil {
		t.Fatal(err)
	}
}

func linkPR1601(t *testing.T, st *jsonl.Store, caseID string, pr caseflow.CasePullRequest) {
	t.Helper()
	b, _ := json.Marshal(pr)
	if _, err := st.AppendCase(context.Background(), caseID, ledger.Event{
		Type:   ledger.CasePRLinked,
		CaseID: caseID,
		Zone:   zone.Secure,
		Actor:  ledger.Actor{Kind: "seat", ID: "coder"},
		Data:   b,
	}); err != nil {
		t.Fatal(err)
	}
}

func TestReleasePRGate1601_InspectCaseCompletedAndCacheRefreshAndRecoveryOwner(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mergeableTrue := true
	fakeGH := &fakeReleasePRConnector{
		name:      "github-nerv",
		target:    "sayaya1090/nerv",
		allowPush: true,
		mergeSHA:  "9999888877776666555544443333222211110000",
		prs: map[int]port.GitHubPRDetail{
			101: {Number: 101, State: "open", Mergeable: &mergeableTrue, HeadRef: "nerv/c-ver", BaseRef: "main", HeadSHA: "aaaa1111aaaa1111aaaa1111aaaa1111aaaa1111", URL: "https://github.com/sayaya1090/nerv/pull/101"},
			102: {Number: 102, State: "open", Mergeable: &mergeableTrue, HeadRef: "nerv/c-closed", BaseRef: "main", HeadSHA: "bbbb2222bbbb2222bbbb2222bbbb2222bbbb2222", URL: "https://github.com/sayaya1090/nerv/pull/102"},
			103: {Number: 103, State: "open", Mergeable: &mergeableTrue, HeadRef: "nerv/c-wip", BaseRef: "main", HeadSHA: "cccc3333cccc3333cccc3333cccc3333cccc3333", URL: "https://github.com/sayaya1090/nerv/pull/103"},
			104: {Number: 104, State: "open", Mergeable: &mergeableTrue, HeadRef: "nerv/c-abort", BaseRef: "main", HeadSHA: "dddd4444dddd4444dddd4444dddd4444dddd4444", URL: "https://github.com/sayaya1090/nerv/pull/104"},
			105: {Number: 105, State: "closed", Merged: true, MergeSHA: "eeee5555eeee5555eeee5555eeee5555eeee5555", HeadRef: "nerv/c-rec", BaseRef: "main", HeadSHA: "eeee5555eeee5555eeee5555eeee5555eeee5555", URL: "https://github.com/sayaya1090/nerv/pull/105"},
		},
	}
	svc := NewService(st, nil).WithConnectors(map[string]port.ExternalConnector{"github-nerv": fakeGH})

	for _, id := range []string{"CASE-VER", "CASE-CLOSED", "CASE-WIP", "CASE-ABORT", "CASE-REC-HOST", "CASE-REC-OWNER"} {
		if _, err := svc.OpenCase(ctx, id, "goal "+id, zone.Secure, 30, 5); err != nil {
			t.Fatal(err)
		}
	}
	moveCaseState1601(t, st, "CASE-VER", caseflow.Investigating, caseflow.Verified)
	moveCaseState1601(t, st, "CASE-CLOSED", caseflow.Investigating, caseflow.Closed)
	moveCaseState1601(t, st, "CASE-REC-OWNER", caseflow.Investigating, caseflow.Verified)
	// Abort CASE-ABORT via ledger.CaseClosed with resolution="aborted"
	if _, err := st.AppendCase(ctx, "CASE-ABORT", ledger.Event{
		Type:   ledger.CaseClosed,
		CaseID: "CASE-ABORT",
		Zone:   zone.Secure,
		Actor:  ledger.Actor{Kind: "manager", ID: "operator"},
		Data:   []byte(`{"resolution":"aborted"}`),
	}); err != nil {
		t.Fatal(err)
	}

	linkPR1601(t, st, "CASE-VER", caseflow.CasePullRequest{Connector: "github-nerv", Repo: "sayaya1090/nerv", Number: 101, URL: fakeGH.prs[101].URL, HeadBranch: "nerv/c-ver", BaseBranch: "main"})
	linkPR1601(t, st, "CASE-CLOSED", caseflow.CasePullRequest{Connector: "github-nerv", Repo: "sayaya1090/nerv", Number: 102, URL: fakeGH.prs[102].URL, HeadBranch: "nerv/c-closed", BaseBranch: "main"})
	linkPR1601(t, st, "CASE-WIP", caseflow.CasePullRequest{Connector: "github-nerv", Repo: "sayaya1090/nerv", Number: 103, URL: fakeGH.prs[103].URL, HeadBranch: "nerv/c-wip", BaseBranch: "main"})
	linkPR1601(t, st, "CASE-ABORT", caseflow.CasePullRequest{Connector: "github-nerv", Repo: "sayaya1090/nerv", Number: 104, URL: fakeGH.prs[104].URL, HeadBranch: "nerv/c-abort", BaseBranch: "main"})
	// Recovery PR linked on incomplete CASE-REC-HOST but owned by completed CASE-REC-OWNER
	linkPR1601(t, st, "CASE-REC-HOST", caseflow.CasePullRequest{
		Connector: "github-nerv", Repo: "sayaya1090/nerv", Number: 105, URL: fakeGH.prs[105].URL,
		HeadBranch: "nerv/c-rec", BaseBranch: "main", HeadSHA: "eeee5555eeee5555eeee5555eeee5555eeee5555", MergeSHA: "eeee5555eeee5555eeee5555eeee5555eeee5555",
		Recovery: &caseflow.CheckpointRecovery{ReleaseID: "REL-1601-1", Owner: "CASE-REC-OWNER"},
	})

	rel := delivery.Release{
		ReleaseID:     "REL-1601-1",
		Version:       "v0.10.114",
		Zone:          zone.Secure,
		IncludedCases: []string{"CASE-VER", "CASE-CLOSED", "CASE-WIP", "CASE-ABORT", "CASE-REC-HOST"},
		Deployment:    delivery.DeploymentPlan{Connector: "github-nerv", Environment: "staging", RollbackRef: "v0.10.113"},
		TestSchedule:  []delivery.TestMilestone{{MilestoneID: "ms-1", Title: "Smoke", Status: delivery.MilestonePending}},
	}
	if _, err := svc.PlanRelease(ctx, rel); err != nil {
		t.Fatal(err)
	}

	rep := svc.InspectReleasePRs(ctx, rel)
	if rep == nil || len(rep.PullRequests) != 5 {
		t.Fatalf("expected 5 PRs, got %+v", rep)
	}
	// Existing overall OpenCount / AllMerged must remain unchanged for release readiness blockers.
	if rep.OpenCount != 4 || rep.AllMerged {
		t.Fatalf("expected overall OpenCount=4 AllMerged=false, got OpenCount=%d AllMerged=%v", rep.OpenCount, rep.AllMerged)
	}
	byNum := map[int]delivery.ReleasePRStatus{}
	for _, p := range rep.PullRequests {
		byNum[p.Number] = p
	}
	if !byNum[101].CaseCompleted || byNum[101].CaseState != "verified" {
		t.Fatalf("PR #101 (verified) expected CaseCompleted=true, got %+v", byNum[101])
	}
	if !byNum[102].CaseCompleted || byNum[102].CaseState != "closed" {
		t.Fatalf("PR #102 (clean closed) expected CaseCompleted=true, got %+v", byNum[102])
	}
	if byNum[103].CaseCompleted || byNum[103].CaseState != "investigating" {
		t.Fatalf("PR #103 (investigating) expected CaseCompleted=false, got %+v", byNum[103])
	}
	if byNum[104].CaseCompleted {
		t.Fatalf("PR #104 (aborted) expected CaseCompleted=false, got %+v", byNum[104])
	}
	if !byNum[105].CaseCompleted || byNum[105].CaseID != "CASE-REC-OWNER" {
		t.Fatalf("PR #105 (recovery owner CASE-REC-OWNER verified) expected CaseCompleted=true, got %+v", byNum[105])
	}

	// Transition CASE-WIP to Verified and trigger cached RefreshReleasePRs for another PR (#101):
	// reused cached row #103 must still get updated CaseCompleted=true!
	moveCaseState1601(t, st, "CASE-WIP", caseflow.Investigating, caseflow.Verified)
	refreshed := svc.RefreshReleasePRs(ctx, rel, PRRefresh{
		Connector: "github-nerv",
		Changes:   []port.PullRequestChange{{Number: 101}},
		Previous:  rep,
	})
	if refreshed == nil {
		t.Fatal("expected refreshed report")
	}
	for _, p := range refreshed.PullRequests {
		if p.Number == 103 && (!p.CaseCompleted || p.CaseState != "verified") {
			t.Fatalf("cached reused PR #103 must reflect latest completed state, got %+v", p)
		}
	}
}

func TestReleasePRGate1601_ManualBatchAndSingleMergeGuardsAndPreMergeStateChange(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mergeableTrue := true
	fakeGH := &fakeReleasePRConnector{
		name:       "github-nerv",
		target:     "sayaya1090/nerv",
		allowPush:  true,
		initialTip: "3333333333333333333333333333333333333333",
		mergeSHA:   "1111222233334444555566667777888899990000",
		prs: map[int]port.GitHubPRDetail{
			201: {Number: 201, State: "open", Mergeable: &mergeableTrue, HeadRef: "nerv/done-1", BaseRef: "release/v0.10.114", HeadSHA: "1111111111111111111111111111111111111111", URL: "https://github.com/sayaya1090/nerv/pull/201"},
			202: {Number: 202, State: "open", Mergeable: &mergeableTrue, HeadRef: "nerv/wip-1", BaseRef: "release/v0.10.114", HeadSHA: "2222222222222222222222222222222222222222", URL: "https://github.com/sayaya1090/nerv/pull/202"},
			203: {Number: 203, State: "closed", Merged: true, MergeSHA: "3333333333333333333333333333333333333333", HeadRef: "nerv/merged-reconcile", BaseRef: "release/v0.10.114", HeadSHA: "3333333333333333333333333333333333333333", URL: "https://github.com/sayaya1090/nerv/pull/203"},
			204: {Number: 204, State: "open", Mergeable: &mergeableTrue, HeadRef: "nerv/race-1", BaseRef: "release/v0.10.114", HeadSHA: "4444444444444444444444444444444444444444", URL: "https://github.com/sayaya1090/nerv/pull/204"},
			205: {Number: 205, State: "open", Mergeable: &mergeableTrue, HeadRef: "nerv/wip-2", BaseRef: "release/v0.10.114", HeadSHA: "5555555555555555555555555555555555555555", URL: "https://github.com/sayaya1090/nerv/pull/205"},
		},
	}
	svc := NewService(st, nil).WithConnectors(map[string]port.ExternalConnector{"github-nerv": fakeGH})

	for _, id := range []string{"CASE-DONE-1", "CASE-WIP-1", "CASE-WIP-2", "CASE-MERGED-1", "CASE-RACE-1"} {
		if _, err := svc.OpenCase(ctx, id, "goal "+id, zone.Secure, 30, 5); err != nil {
			t.Fatal(err)
		}
	}
	moveCaseState1601(t, st, "CASE-DONE-1", caseflow.Investigating, caseflow.Verified)
	moveCaseState1601(t, st, "CASE-RACE-1", caseflow.Investigating, caseflow.Verified)

	linkPR1601(t, st, "CASE-DONE-1", caseflow.CasePullRequest{Connector: "github-nerv", Repo: "sayaya1090/nerv", Number: 201, URL: fakeGH.prs[201].URL, HeadBranch: "nerv/done-1", BaseBranch: "release/v0.10.114"})
	linkPR1601(t, st, "CASE-WIP-1", caseflow.CasePullRequest{Connector: "github-nerv", Repo: "sayaya1090/nerv", Number: 202, URL: fakeGH.prs[202].URL, HeadBranch: "nerv/wip-1", BaseBranch: "release/v0.10.114"})
	linkPR1601(t, st, "CASE-WIP-2", caseflow.CasePullRequest{Connector: "github-nerv", Repo: "sayaya1090/nerv", Number: 205, URL: fakeGH.prs[205].URL, HeadBranch: "nerv/wip-2", BaseBranch: "release/v0.10.114"})
	linkPR1601(t, st, "CASE-MERGED-1", caseflow.CasePullRequest{Connector: "github-nerv", Repo: "sayaya1090/nerv", Number: 203, URL: fakeGH.prs[203].URL, HeadBranch: "nerv/merged-reconcile", BaseBranch: "release/v0.10.114"})
	linkPR1601(t, st, "CASE-RACE-1", caseflow.CasePullRequest{Connector: "github-nerv", Repo: "sayaya1090/nerv", Number: 204, URL: fakeGH.prs[204].URL, HeadBranch: "nerv/race-1", BaseBranch: "release/v0.10.114"})

	// 1. Incomplete-only release: batch merge must return 0 merged and make 0 external merge calls.
	relWipOnly := delivery.Release{
		ReleaseID:     "REL-1601-WIP-ONLY",
		Version:       "v0.10.114-wip",
		Zone:          zone.Secure,
		ReleaseBranch: "release/v0.10.114",
		IncludedCases: []string{"CASE-WIP-1"},
		Deployment:    delivery.DeploymentPlan{Connector: "github-nerv", Environment: "staging", RollbackRef: "v0.10.113"},
		TestSchedule:  []delivery.TestMilestone{{MilestoneID: "ms-1", Title: "Smoke", Status: delivery.MilestonePending}},
	}
	if _, err := svc.PlanRelease(ctx, relWipOnly); err != nil {
		t.Fatal(err)
	}
	wipRes, err := svc.MergeReleasePRs(ctx, relWipOnly.ReleaseID, MergeReleasePRsRequest{MergeMethod: "squash"})
	if err != nil {
		t.Fatalf("incomplete-only batch merge expected nil error, got %v", err)
	}
	if len(wipRes.Merged) != 0 || len(fakeGH.mergedLog) != 0 {
		t.Fatalf("incomplete-only batch merge must not merge anything: merged=%+v log=%+v", wipRes.Merged, fakeGH.mergedLog)
	}

	// 2. Single-PR manual merge on incomplete case must fail with ErrPRCaseIncomplete (409).
	_, err = svc.MergeReleasePRs(ctx, relWipOnly.ReleaseID, MergeReleasePRsRequest{PRNumber: 202, Repo: "sayaya1090/nerv", MergeMethod: "squash"})
	if !errors.Is(err, delivery.ErrPRCaseIncomplete) {
		t.Fatalf("single manual merge on incomplete case expected ErrPRCaseIncomplete, got %v", err)
	}
	if len(fakeGH.mergedLog) != 0 {
		t.Fatalf("single manual merge on incomplete case must not call GitHub merge: %+v", fakeGH.mergedLog)
	}

	// 3. Mixed release with pre-merge state change right before ops.MergePullRequest:
	//    CASE-DONE-1 (verified) merges, CASE-WIP-1 (incomplete) is skipped, CASE-MERGED-1 reconciles,
	//    CASE-RACE-1 transitions back to Investigating right before execution and is blocked from GitHub merge!
	relMixed := delivery.Release{
		ReleaseID:     "REL-1601-MIXED",
		Version:       "v0.10.114-mix",
		Zone:          zone.Secure,
		ReleaseBranch: "release/v0.10.114",
		IncludedCases: []string{"CASE-DONE-1", "CASE-WIP-2", "CASE-MERGED-1", "CASE-RACE-1"},
		Deployment:    delivery.DeploymentPlan{Connector: "github-nerv", Environment: "staging", RollbackRef: "v0.10.113"},
		TestSchedule:  []delivery.TestMilestone{{MilestoneID: "ms-1", Title: "Smoke", Status: delivery.MilestonePending}},
	}
	if _, err := svc.PlanRelease(ctx, relMixed); err != nil {
		t.Fatal(err)
	}

	// Single-PR reconcile on already-merged PR #203 must still succeed even if CASE-MERGED-1 is not verified.
	if _, err := svc.MergeReleasePRs(ctx, relMixed.ReleaseID, MergeReleasePRsRequest{PRNumber: 203, Repo: "sayaya1090/nerv", MergeMethod: "squash"}); err != nil {
		t.Fatalf("already-merged PR reconcile must remain allowed, got %v", err)
	}

	flippedRace := false
	mixRes, err := svc.MergeReleasePRs(ctx, relMixed.ReleaseID, MergeReleasePRsRequest{
		MergeMethod: "squash",
		OnProgress: func(ev ReleaseProgressEvent) {
			if !flippedRace && ev.Current == 0 {
				// Fires AFTER targets validation and BEFORE ops.MergePullRequest!
				flippedRace = true
				moveCaseState1601(t, st, "CASE-RACE-1", caseflow.Verified, caseflow.Investigating)
			}
		},
	})
	if err != nil {
		t.Fatalf("mixed batch merge expected nil error, got %v", err)
	}
	if len(mixRes.Merged) != 1 || mixRes.Merged[0].Number != 201 {
		t.Fatalf("mixed batch merge expected only PR #201 merged, got %+v", mixRes.Merged)
	}
	if len(fakeGH.mergedLog) != 1 || fakeGH.mergedLog[0].SHA != fakeGH.prs[201].HeadSHA {
		t.Fatalf("GitHub MergePullRequest must be called ONLY for #201 (not #202 or #204), got %+v", fakeGH.mergedLog)
	}
}
