package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/cell"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestPeerTransferRecovery(t *testing.T) {
	for _, mode := range []string{"identical", "replacement", "failed", "moved", "same_parent", "same_parent_failed", "same_parent_moved", "same_parent_squash", "unrelated", "concurrent"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			s, guard, r := newBranchGuardFixture(t)
			repo := initTempGitRepo(t, t.TempDir())
			git := func(args ...string) string {
				return runGitOrFail(t, repo, append([]string{"-c", "user.name=test", "-c", "user.email=test@example.com"}, args...)...)
			}
			same := strings.HasPrefix(mode, sameParent) || mode == "unrelated" || mode == "concurrent"
			commit := func(body string) string {
				for _, f := range []string{"a", "b"} {
					if err := os.WriteFile(filepath.Join(repo, f), []byte(body), 0600); err != nil {
						t.Fatal(err)
					}
				}
				fix := "fixed"
				if same && body == "original" {
					fix = "initial"
				}
				if err := os.WriteFile(filepath.Join(repo, "fix.txt"), []byte(fix), 0600); err != nil {
					t.Fatal(err)
				}
				git("add", "a", "b", "fix.txt")
				git("commit", "-m", body+git("branch", "--show-current"))
				return git("rev-parse", "HEAD")
			}
			base := git("rev-parse", "HEAD")
			edit := commit("original")
			git("checkout", "-b", "successor", base)
			body := "replacement"
			if mode == "identical" {
				body = "original"
			}

			if same && mode != "unrelated" {
				git("checkout", "-b", "parent", edit)
			}
			head := commit(body)
			if same {
				git("mv", "a", "moved")
				git("commit", "--amend", "-m", "rename")
				head = git("rev-parse", "HEAD")
			}
			provider, e := cell.NewMultiRepoProvider(map[string]string{"repo": repo}, "repo", t.TempDir())
			if e != nil {
				t.Fatal(e)
			}
			remote := &publicationRemote{branchGuardConnector: guard}
			cells := &publicationCells{&autoPRCellProvider{MultiRepoProvider: provider, slug: "org/repo"}, remote}
			spy := &recoveryReviewer{repairSpy: &repairSpy{pass: mode != "failed" && mode != "same_parent_failed"}}
			ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, Harnesses: []string{"magi"}, BaseURL: "http://127.0.0.1:11434/v1", FallbackModel: "m1", ApprovedForSecure: true}
			s.WithConnectors(map[string]port.ExternalConnector{"gh": remote}).WithDeploymentTier("hybrid-zones").WithRepos(map[string]string{"repo": repo}).WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true }).WithEndpoints([]zone.EndpointProfile{ep}).WithExecutionEngine(cells, nil, map[string]port.DelegateAdapter{"magi": spy})
			seat := archetype.Seat{Zone: zone.Secure, SeatID: "ui", RepoID: "repo", Delegate: "magi", ArchetypeID: archetype.CodeReadWrite, Model: "m1", EndpointProfile: "local", AllowedNamespaces: []string{"services/**"}}
			if e = s.ProvisionSeat(ctx, seat, ep); e != nil {
				t.Fatal(e)
			}
			seat.SeatID = "qa"
			parent, e := s.LoadCase(ctx, "CASE-TEST")
			if e != nil {
				t.Fatal(e)
			}
			g := &peerGroup{svc: s, c: parent, owner: seat, ctx: ctx}
			p := PeerWork{ID: "peer-old", ChildCase: "CASE-peer-old", From: "qa", To: "ui", ToSession: "sess", Request: "all controls", Expected: "both files", Repo: "repo", Revision: base, SHA: edit, Status: "delivered", Failed: true, Publication: &PeerPublication{Repository: "org/repo", Connector: "gh", Release: "REL-OLD", Branch: "release/old", Candidate: base}}
			if _, e = g.ensureChild(ctx, p); e != nil {
				t.Fatal(e)
			}
			if _, ok, e := g.record(ctx, p, ""); e != nil || !ok {
				t.Fatal(e)
			}
			returned := p
			returned.Status = "returned"
			if e = g.moveChild(ctx, returned, caseflow.AtRisk); e != nil {
				t.Fatal(e)
			}
			cp := transferCheckpoint(p)
			if e = cp.record(ctx, s, parent, port.Cell{BaseSHA: base, HeadSHA: edit}); e != nil {
				t.Fatal(e)
			}
			target, e := s.OpenCaseWithOptions(ctx, OpenCaseOptions{ID: "CASE-NEW", Goal: "replacement", Zone: zone.Secure, MaxMinutes: 45, MaxCostUSD: 2, AssignedSeat: "ui"})
			if e != nil {
				t.Fatal(e)
			}
			prHead := head
			if mode == "same_parent_squash" {
				head = git("commit-tree", prHead+"^{tree}", "-p", base, "-m", "squash")
			}
			guard.mergeSHA = head
			if r, e = s.UpdateReleasePlan(ctx, r.ReleaseID, ReleasePlanPatch{CandidateSHA: &head, HasCases: true, IncludedCases: []string{parent.ID, target.ID}}); e != nil {
				t.Fatal(e)
			}
			for id, owner := range map[string]string{"ISS-1": parent.ID, "ISS-2": target.ID} {
				if e = s.OpenIssue(ctx, delivery.Issue{IssueID: id, ActiveCaseID: owner, Zone: zone.Secure, Kind: "bug", Title: id, Severity: delivery.SeverityLow, Status: delivery.IssueOpen}); e != nil {
					t.Fatal(e)
				}
			}
			if same {
				target = parent
			}
			link := caseflow.CasePullRequest{Number: 1548, Connector: "gh", Repo: "org/repo", HeadBranch: casePRBranchName(target.ID), BaseBranch: r.EffectiveReleaseBranch(), HeadSHA: prHead, MergeSHA: head}
			guard.prs[1548] = port.GitHubPRDetail{Number: 1548, HeadRepo: link.Repo, HeadRef: link.HeadBranch, BaseRef: link.BaseBranch, HeadSHA: prHead, MergeSHA: head, State: "closed", Merged: true}
			appendEvent := func(c *caseflow.Case, typ ledger.Type, value any) {
				raw, _ := json.Marshal(value)
				if _, err := s.store.AppendCase(ctx, c.ID, ledger.Event{Type: typ, CaseID: c.ID, Zone: c.Zone, Data: raw}); err != nil {
					t.Fatal(err)
				}
			}
			appendEvent(target, ledger.CasePRLinked, link)
			if !same {
				appendEvent(target, ledger.HillMoved, hillMovedPayload{From: target.State, To: caseflow.Verified})
				split := caseflow.DecisionItem{DecisionID: "dec_split", Kind: caseflow.KindAgentClarify, CaseID: parent.ID, Zone: zone.Secure, Headline: "split", TriedAndEvidence: []string{"transfer controls"}, Options: []caseflow.DecisionOption{{OptionID: "split", Label: "approve split"}}}
				appendEvent(parent, ledger.DecisionRequested, split)
				if e = s.ResolveDecision(ctx, parent.ID, split.DecisionID, "split"); e != nil {
					t.Fatal(e)
				}
			}
			q := PeerTransferRequest{Release: r.ReleaseID, Peer: p.ID, Split: "dec_split", SourceIssue: "ISS-1", TargetIssue: "ISS-2", TargetCase: target.ID, TargetScope: "both controls", Mode: "replacement", Base: base, Edit: edit, PR: 1548, Candidate: head, Paths: map[string]string{"a": "a", "b": "b", "fix.txt": "fix.txt"}}
			if mode == "identical" {
				q.Mode = mode
				q.Paths = nil
			}
			if same {
				q.Mode, q.TargetIssue, q.Split = sameParent, q.SourceIssue, ""
				q.Paths["a"] = "moved"
				if mode == "unrelated" || mode == "same_parent_squash" {
					if _, e = s.RequestPeerTransfer(ctx, parent.ID, q); e == nil {
						t.Fatal("non-ancestral edit accepted")
					}
					return
				}
			}
			if mode == sameParent {
				original := guard.prs[q.PR]
				for _, change := range []func(*port.GitHubPRDetail){
					func(pr *port.GitHubPRDetail) { pr.HeadRepo = "org/other" },
					func(pr *port.GitHubPRDetail) { pr.HeadRef = casePRBranchName("CASE-other") },
				} {
					bad := original
					change(&bad)
					guard.prs[q.PR] = bad
					if _, err := s.RequestPeerTransfer(ctx, parent.ID, q); err == nil {
						t.Fatal("accepted unrelated repository or parent branch")
					}
				}
				guard.prs[q.PR] = original
			}
			for _, change := range []func(*PeerTransferRequest){
				func(x *PeerTransferRequest) { x.Split = "dec_other" },
				func(x *PeerTransferRequest) { x.Candidate = base },
				func(x *PeerTransferRequest) { x.Edit = head },
				func(x *PeerTransferRequest) { x.TargetIssue = "ISS-other" },
				func(x *PeerTransferRequest) { x.PR++ },
				func(x *PeerTransferRequest) { x.Paths = map[string]string{"a": "a"} },
				func(x *PeerTransferRequest) { x.Mode = "unknown" },
				func(x *PeerTransferRequest) { x.TargetScope = "  " },
				func(x *PeerTransferRequest) { x.TargetCase = "CASE-unrelated" },
				func(x *PeerTransferRequest) { x.Paths = map[string]string{"a": "b", "b": "b", "fix.txt": "fix.txt"} },
			} {
				bad := q
				change(&bad)
				if _, err := s.RequestPeerTransfer(ctx, parent.ID, bad); err == nil {
					t.Fatalf("accepted %+v", bad)
				}
			}
			if mode == "replacement" {
				r.State = delivery.ReleaseReleased
				if _, e = s.store.AppendGlobal(ctx, r.Zone, ledger.Event{Type: ledger.ReleaseDeployed, Zone: r.Zone, Data: mustJSONArchive(t, r)}); e != nil {
					t.Fatal(e)
				}
			}
			d, e := s.RequestPeerTransfer(ctx, parent.ID, q)
			if e != nil {
				t.Fatal(e)
			}
			if again, err := s.RequestPeerTransfer(ctx, parent.ID, q); err != nil || again.DecisionID != d.DecisionID {
				t.Fatal("non-idempotent transfer request", err)
			}
			if e = g.resumePeerPublication(ctx, &p); e != nil || spy.checks.Load() != 0 || remote.pushes != 0 || remote.creates != 0 || p.Publication.Verification == "passed" {
				t.Fatal("unapproved resume", e)
			}
			if s.ResolveDecision(ctx, parent.ID, d.DecisionID, acceptTransfer) == nil {
				t.Fatal("unverified acceptance")
			}
			receipt, e := s.InspectDecisionEvidence(ctx, parent.ID, d.DecisionID, "test")
			if e != nil {
				t.Fatal(e)
			}
			if e = s.ResolveDecisionVerified(ctx, parent.ID, d.DecisionID, acceptTransfer, receipt.EvidenceToken, "test"); e != nil {
				t.Fatal(e)
			}
			appendEvent(parent, ledger.HillMoved, hillMovedPayload{From: parent.State, To: caseflow.CellRunning})
			if mode == "concurrent" {
				spy.during = func() { appendEvent(parent, ledger.CasePRLinked, link) }
				if e = g.resumePeerPublication(ctx, &p); e == nil || p.Publication.Verification == "passed" {
					t.Fatal("concurrent change accepted")
				}
				return
			}
			if mode == "moved" || mode == "same_parent_moved" {
				spy.during = func() { guard.mergeSHA = base }
				if e = g.resumePeerPublication(ctx, &p); e == nil || !strings.Contains(e.Error(), peerChanged) || p.Publication.Verification == "passed" {
					t.Fatal("accepted stale QA", e)
				}
				return
			}
			for range 2 {
				if e = g.resumePeerPublication(ctx, &p); e != nil {
					t.Fatal(e)
				}
			}
			fresh, events, e := s.LoadCaseWithEvents(ctx, parent.ID)
			if e != nil {
				t.Fatal(e)
			}
			pending, _, e := pendingCheckpointsFromEvents(events)
			if e != nil || spy.checks.Load() != 1 || remote.pushes != 0 || remote.creates != 0 || p.Publication.PR != 0 || !p.Failed || p.SHA != edit || !strings.Contains(spy.prompt, q.TargetScope) {
				t.Fatal("history or review", e, p.Publication, spy.checks.Load(), spy.prompt)
			}
			if mode == "failed" || mode == "same_parent_failed" {
				if len(pending) != 1 || s.pendingPeerReview(ctx, fresh, events) == "" {
					t.Fatal("ignored failure")
				}
				return
			}
			if len(pending) != 0 || s.pendingPeerReview(ctx, fresh, events) != "" {
				t.Fatal("still pending", pending, p.Publication)
			}
			guard.mergeSHA = base
			if s.pendingPeerReview(ctx, fresh, events) == "" {
				t.Fatal("stale release accepted")
			}
			guard.mergeSHA = head
			result, e := s.completeAutonomousVerified(ctx, fresh, "qa", "sess", 0, "done", "", "", "done")
			if e != nil || result.ResultingHillState != caseflow.Verified {
				t.Fatal(result, e)
			}
			guard.mergeSHA = base
			if _, err := s.SetCaseArchived(ctx, parent.ID, true); err == nil || s.GetCaseArchive(parent.ID, r.Zone, r.Zone).Archived {
				t.Fatal("archived stale evidence")
			}
			guard.mergeSHA = head
			if mode == "replacement" {
				m, err := s.SetReleaseArchived(ctx, r.ReleaseID, true)
				if err != nil || !m.Archived || !s.GetCaseArchive(parent.ID, r.Zone, r.Zone).Archived || !peerMeta(s, p).Archived {
					t.Fatal("release archive", m, err)
				}
				return
			}
			if m, err := s.SetCaseArchived(ctx, parent.ID, true); err != nil || !m.Archived || !peerMeta(s, p).Archived {
				t.Fatal(m, err)
			}
		})
	}
}
