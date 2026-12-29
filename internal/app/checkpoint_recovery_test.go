package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type checkpointProofCells struct{ port.CellProvider }

func (checkpointProofCells) RemoteRepoSlug(_ context.Context, repo string) (string, error) {
	return "org/" + repo, nil
}
func (checkpointProofCells) VerifyCheckpointMerge(_ context.Context, repo, base, head, pr, merge, tip string) error {
	if repo != "repo" || base != strings.Repeat("a", 40) || head != strings.Repeat("b", 40) || pr != strings.Repeat("c", 40) || merge != strings.Repeat("d", 40) || tip != strings.Repeat("e", 40) {
		return errors.New("incomplete transfer")
	}
	return nil
}

func TestMergedCheckpointRecovery(t *testing.T) {
	for _, name := range []string{"post-merge", "restart", "retry", "finish", "operator", "operator unmerged", "open", "other repo", "other case", "different head", "extra checkpoint", "partial", "other decision", "other failure", "new work"} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			store, err := jsonl.New(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			const id = "CASE-TRANSFER"
			pr := caseflow.CasePullRequest{Connector: "gh", Repo: "org/repo", Number: 1, HeadBranch: casePRBranchName(id), BaseBranch: "release/v1", HeadSHA: strings.Repeat("c", 40)}
			if name == "other case" {
				pr.HeadBranch = casePRBranchName("CASE-OTHER")
			}
			live := port.GitHubPRDetail{Number: 1, Merged: name != "open", HeadRef: pr.HeadBranch, BaseRef: pr.BaseBranch, HeadSHA: pr.HeadSHA, MergeSHA: strings.Repeat("d", 40)}
			if name == "operator unmerged" {
				live.Merged = false
			}
			if name == "different head" {
				live.HeadSHA = strings.Repeat("f", 40)
			}
			conn := &fakeReleasePRConnector{name: "gh", target: pr.Repo, initialTip: strings.Repeat("e", 40), prs: map[int]port.GitHubPRDetail{1: live}}
			start := func() *Service {
				s := NewService(store, nil).WithConnectors(map[string]port.ExternalConnector{"gh": conn})
				s.cells = checkpointProofCells{}
				return s
			}
			s := start()
			c, err := s.OpenCase(ctx, id, "transfer", zone.Secure, 30, 2)
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := json.Marshal(delivery.Release{ReleaseID: "REL-1", Version: "v1.0.0", Title: "release", ReleaseBranch: pr.BaseBranch, IncludedCases: []string{id}, State: delivery.ReleaseTesting, Zone: c.Zone})
			if _, err := store.AppendGlobal(ctx, c.Zone, ledger.Event{Zone: c.Zone, Type: ledger.ReleasePlanned, Data: raw}); err != nil {
				t.Fatal(err)
			}
			cp := caseCheckpoint{Step: "case_solve", Seat: "dev", Session: "session", Repo: "repo", Branch: "main"}
			if name == "other repo" {
				cp.Repo = "other"
			}
			cell := port.Cell{BaseSHA: strings.Repeat("a", 40), HeadSHA: strings.Repeat("b", 40)}
			if name == "partial" {
				cell.HeadSHA = strings.Repeat("f", 40)
			}
			if name == "extra checkpoint" {
				other := cp
				other.Session = "extra"
				if err := other.record(ctx, s, c, port.Cell{BaseSHA: cell.BaseSHA, HeadSHA: strings.Repeat("f", 40)}); err != nil {
					t.Fatal(err)
				}
			}
			if err := cp.record(ctx, s, c, cell); err != nil {
				t.Fatal(err)
			}
			data, _ := json.Marshal(pr)
			if name == "post-merge" {
				data, _ = json.Marshal(postMergeLink{CasePullRequest: pr, Check: &postMergeCheck{Release: "REL-1", Owner: "dev"}})
			}
			if _, err := store.AppendCase(ctx, id, ledger.Event{Type: ledger.CasePRLinked, CaseID: id, Zone: c.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "auto_pr"}, Data: data}, hillMoveEvent(c, c.State, caseflow.CellRunning, 0, "dev", "session", "start")); err != nil {
				t.Fatal(err)
			}
			if strings.HasPrefix(name, "operator") {
				issue := delivery.Issue{IssueID: "ISS-TRANSFER", Title: "Transfer", Zone: c.Zone, Kind: "bug", Severity: delivery.SeverityMedium, Status: delivery.IssueInCase, ActiveCaseID: id}
				if err := s.UpdateIssue(ctx, issue); err != nil {
					t.Fatal(err)
				}
				if err := s.EscalateCaseForAgentClarify(ctx, id, "dev", "session", 0, "Review integration"); err != nil {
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
			} else if name == "finish" {
				if _, err := s.completeAutonomousVerified(ctx, c, "dev", "session", 0, "done", "", "", "done"); err != nil {
					t.Fatal(err)
				}
			} else {
				reason := checkpointBlock(cp)
				if name == "other failure" {
					reason = "unrelated failure"
				}
				if _, err := s.escalateAutonomousSolveFailure(ctx, c, archetype.Seat{SeatID: "dev"}, "session", 0, reason); err == nil {
					t.Fatal("missing escalation")
				}
				if name == "other decision" {
					d, _ := json.Marshal(caseflow.DecisionItem{DecisionID: "hold", CaseID: id, Kind: caseflow.KindAgentClarify, BlockingCase: true, Zone: c.Zone})
					if _, err := store.AppendCase(ctx, id, ledger.Event{Type: ledger.DecisionRequested, CaseID: id, Zone: c.Zone, Data: d}); err != nil {
						t.Fatal(err)
					}
				}
				if name == "new work" {
					if err := cp.record(ctx, s, c, cell); err != nil {
						t.Fatal(err)
					}
				}
				if name == "retry" {
					fresh, _ := s.LoadCase(ctx, id)
					for key := range fresh.Decisions {
						if err := s.ResolveDecision(ctx, id, key, "retry_autonomous"); err != nil {
							t.Fatal(err)
						}
					}
					if _, err := s.SolveCaseAutonomously(ctx, AutonomousSolveRequest{CaseID: id}); err != nil {
						t.Fatal(err)
					}
				}
			}
			before, err := store.ReadCase(ctx, id, 0)
			if err != nil {
				t.Fatal(err)
			}
			s = start()
			var wg sync.WaitGroup
			for range 2 {
				wg.Go(func() { s.recoverMergedCheckpoints(ctx) })
			}
			wg.Wait()
			fresh, events, err := s.LoadCaseWithEvents(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			pending, _, err := s.listPendingCaseCheckpoints(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if name == "post-merge" {
				if len(pending) != 0 || fresh.State != caseflow.Coordinating || pendingPostMerge(events) == nil || len(fresh.PullRequests) != 1 || fresh.PullRequests[0].MergeSHA != live.MergeSHA {
					t.Fatal(fresh.State, pending, fresh.PullRequests)
				}
				return
			}
			if strings.HasPrefix(name, "operator") {
				issues, err := s.ListIssues(ctx, c.Zone)
				if err != nil {
					t.Fatal(err)
				}
				wantProof := name == "operator"
				if fresh.State != caseflow.Verified || (len(pending) == 0) != wantProof || (issues["ISS-TRANSFER"].Status == delivery.IssueVerified) != wantProof {
					t.Fatalf("state=%s pending=%v issues=%v", fresh.State, pending, issues)
				}
				added := events[len(before):]
				if wantProof && (len(added) != 1 || added[0].Type != ledger.CellCheckpoint) ||
					!wantProof && len(added) != 0 || len(fresh.Decisions) != 1 || len(fresh.PullRequests) != 1 {
					t.Fatalf("unexpected events after operator completion: %v", added)
				}
			} else if name == "restart" || name == "retry" || name == "finish" {
				if fresh.State != caseflow.Verified || hasUnresolvedBlockingDecision(fresh) || len(pending) != 0 {
					t.Fatalf("state=%s pending=%v decisions=%v", fresh.State, pending, fresh.Decisions)
				}
			} else if fresh.State != caseflow.BlockedOnDecision || len(pending) == 0 || !hasUnresolvedBlockingDecision(fresh) {
				t.Fatal("lost guard")
			}
			start().recoverMergedCheckpoints(ctx)
			after, _ := store.ReadCase(ctx, id, 0)
			if len(after) != len(events) {
				t.Fatal("duplicate recovery")
			}
		})
	}
}
