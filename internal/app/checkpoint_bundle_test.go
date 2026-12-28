package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type interruptedBundleStore struct{ *jsonl.Store }

func (s interruptedBundleStore) AppendCaseIfSeq(ctx context.Context, id string, seq int64, events ...ledger.Event) ([]int64, error) {
	if id == "CASE-A" {
		return nil, fmt.Errorf("interrupted")
	}
	return s.Store.AppendCaseIfSeq(ctx, id, seq, events...)
}

type bundleCells struct{ checkpointProofCells }

func (bundleCells) VerifyCheckpointBundle(_ context.Context, repo string, src []port.CheckpointRange, head, merge, candidate, tip string) error {
	if repo != "repo" || len(src) != 2 || src[0].Head != strings.Repeat("b", 40) || src[1].Head != strings.Repeat("c", 40) || head != strings.Repeat("d", 40) || merge != candidate || candidate != tip {
		return fmt.Errorf("partial bundle")
	}
	return nil
}

func TestCheckpointBundleRecovery(t *testing.T) {
	ctx := t.Context()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const owner = "CASE-407"
	pr := caseflow.CasePullRequest{Number: 1089, Repo: "org/repo", HeadBranch: casePRBranchName(owner), Connector: "gh", BaseBranch: "release/v1", HeadSHA: strings.Repeat("d", 40)}
	merge := strings.Repeat("e", 40)
	live := port.GitHubPRDetail{Number: pr.Number, Merged: true, BaseRef: pr.BaseBranch, HeadRef: pr.HeadBranch, HeadSHA: pr.HeadSHA, MergeSHA: merge}
	conn := &fakeReleasePRConnector{allowPush: true, name: "gh", target: pr.Repo, initialTip: merge, prs: map[int]port.GitHubPRDetail{pr.Number: live}}
	start := func() *Service {
		s := NewService(store, nil).WithConnectors(map[string]port.ExternalConnector{"gh": conn})
		s.cells = bundleCells{}
		return s
	}
	s := start()
	rel := delivery.Release{ReleaseID: "REL-1", Version: "v1.0.0", Title: "test", Zone: zone.Secure, ReleaseBranch: pr.BaseBranch, TargetRepoID: "repo", State: delivery.ReleaseTesting, Deployment: delivery.DeploymentPlan{Connector: "gh", CandidateSHA: merge}, IncludedCases: []string{"CASE-A", "CASE-B", owner}}
	save := func() {
		raw, _ := json.Marshal(rel)
		if _, err := store.AppendGlobal(ctx, zone.Secure, ledger.Event{Zone: zone.Secure, Type: ledger.ReleasePlanned, Data: raw}); err != nil {
			t.Fatal(err)
		}
	}
	save()
	for i, id := range rel.IncludedCases {
		c, err := s.OpenCase(ctx, id, "checkpoint", zone.Secure, 30, 2)
		if err != nil {
			t.Fatal(err)
		}
		if id == owner {
			data, _ := json.Marshal(pr)
			_, err = store.AppendCase(ctx, id, ledger.Event{CaseID: id, Zone: c.Zone, Type: ledger.CasePRLinked, Actor: ledger.Actor{Kind: "coordinator", ID: "auto_pr"}, Data: data})
		} else {
			cp := caseCheckpoint{Step: "case_solve", Repo: "repo", Branch: pr.BaseBranch, Seat: "dev", Session: "s"}
			err = cp.record(ctx, s, c, port.Cell{BaseSHA: strings.Repeat("a", 40), HeadSHA: strings.Repeat([]string{"b", "c"}[i], 40)})
		}
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.AppendCase(ctx, id, hillMoveEvent(c, c.State, caseflow.CellRunning, 0, "dev", "s", "start")); err != nil {
			t.Fatal(err)
		}
		if id == "CASE-A" {
			if err := s.EscalateCaseForAgentClarify(ctx, id, "dev", "s", 0, "judge"); err != nil {
				t.Fatal(err)
			}
			fresh, err := s.LoadCase(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			for key := range fresh.Decisions {
				if err := s.ResolveDecision(ctx, id, key, "complete_without_changes"); err != nil {
					t.Fatal(err)
				}
			}
		} else if _, err := store.AppendCase(ctx, id, hillMoveEvent(c, caseflow.CellRunning, caseflow.Verified, 0, "dev", "s", "completed")); err != nil {
			t.Fatal(err)
		}
	}
	// No work branch pusher is installed. Record the attempt and failure without network writes.
	original, err := s.LoadCase(ctx, "CASE-B")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.deliverCasePR(ctx, original, archetype.Seat{SeatID: "dev", Zone: zone.Secure}, "s", "", port.Cell{HeadSHA: strings.Repeat("c", 40)}, pr.BaseBranch, "", conn, nil); err == nil {
		t.Fatal("missing pusher accepted")
	}
	outputs := s.CaseAgentOutputsForLoaded(original, zone.Secure, nil)
	if len(outputs) != 2 || outputs[0].Status != OutputStatusIncomplete || outputs[1].Status != OutputStatusFailed || !strings.Contains(outputs[1].Headline, pr.BaseBranch) {
		t.Fatalf("PR traces %+v", outputs)
	}
	before := s.InspectReleasePRs(ctx, rel)
	reasons := strings.Join(before.ScopeBlockers, " ")
	if !strings.Contains(reasons, "자동 PR 실패") || !strings.Contains(reasons, "자동 PR 기록 없음") || !strings.Contains(reasons, "운영자") || !strings.Contains(reasons, "일반 완료") || !strings.Contains(reasons, "recover-checkpoints") {
		t.Fatal(reasons)
	}
	req := CheckpointBundleRequest{Owner: owner, Number: pr.Number, Merge: merge, Sources: []string{"CASE-A", "CASE-B"}}
	recover := func(req CheckpointBundleRequest, want bool) {
		t.Helper()
		_, err := s.RecoverCheckpointBundle(ctx, rel.ReleaseID, req)
		if (err == nil) != want {
			t.Fatalf("want %v: %v", want, err)
		}
	}
	partial := req
	partial.Sources = req.Sources[:1]
	recover(partial, false)
	bad := req
	bad.Merge = strings.Repeat("f", 40)
	recover(bad, false)
	for _, change := range []func(*port.GitHubPRDetail){
		func(p *port.GitHubPRDetail) { p.BaseRef = "main" },
		func(p *port.GitHubPRDetail) { p.Merged = false },
		func(p *port.GitHubPRDetail) { p.HeadSHA = merge },
	} {
		p := live
		change(&p)
		conn.prs[pr.Number] = p
		recover(req, false)
	}
	conn.prs[pr.Number] = live
	for _, cid := range req.Sources {
		if cp, _, err := s.pendingCaseCheckpoint(ctx, cid); err != nil || cp.Head == "" {
			t.Fatal("failure cleared source")
		}
	}
	// An older scope omitted one original. Preserve both versions of the plan.
	rel.IncludedCases = []string{"CASE-A", owner}
	save()
	s.store = interruptedBundleStore{store}
	if _, err := s.RecoverCheckpointBundle(ctx, rel.ReleaseID, req); err == nil || !strings.Contains(err.Error(), "CASE-A recovery interrupted") {
		t.Fatal(err)
	}
	s = start()
	if rep := s.InspectReleasePRs(ctx, rel); rep.AllMerged || !strings.Contains(strings.Join(rep.ScopeBlockers, " "), "복구 이력 미연결") {
		t.Fatalf("incomplete recovery: %+v", rep)
	}
	recover(req, true)
	lengths := map[string]int{}
	for _, cid := range []string{"CASE-A", "CASE-B", owner} {
		events, _ := store.ReadCase(ctx, cid, 0)
		lengths[cid] = len(events)
	}
	s = start()
	recover(req, true)
	for cid, n := range lengths {
		c, events, err := s.LoadCaseWithEvents(ctx, cid)
		if err != nil || len(events) != n || len(c.PullRequests) != 1 || c.PullRequests[0].Recovery == nil || c.PullRequests[0].MergeSHA != merge {
			t.Fatalf("bad restart %s %v", cid, err)
		}
		if cp, _, err := s.pendingCaseCheckpoint(ctx, cid); err != nil || cp.Head != "" {
			t.Fatal("pending", cid)
		}
	}
	rep := s.InspectReleasePRs(ctx, rel)
	ready := delivery.ReadinessReport{Ready: true}
	delivery.ApplyPRReadinessBlockers(&ready, rep)
	if !ready.Ready || len(ready.Recoveries) != 2 || rep.MergedCount != 1 || len(conn.mergedLog) != 0 {
		t.Fatalf("%+v %+v", rep, ready)
	}
	live.MergeSHA = pr.HeadSHA
	conn.prs[pr.Number] = live
	if s.InspectReleasePRs(ctx, rel).AllMerged {
		t.Fatal("changed live merge accepted")
	}
}
