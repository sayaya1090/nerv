package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/cell"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestPeerRecoveryInbox(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		pr                      int
		status, blocker, action string
	}{
		{"unlinked", 0, "pending", "", "원본 체크포인트와 부모 PR 연결을 확인"},
		{"unmerged", 1463, "pending", peerUnmerged, "기존 PR의 대상과 병합 상태를 확인"},
		{"absent", 1462, "pending", peerAbsent, "필요한 변경을 별도 이관"},
		{"failed", 1463, "failed", "", "검증 기록을 확인하고 수정한 새 후보를 준비"},
		{"mismatch", 1462, "pending", peerMismatch, "연결과 후보를 대조"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			store, err := jsonl.New(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			s := NewService(store, nil)
			c, err := s.OpenCase(ctx, "CASE-1510", "peer review", zone.Secure, 30, 1)
			if err != nil {
				t.Fatal(err)
			}
			p := PeerWork{ID: "peer-edit", From: "owner", To: "editor", Status: "delivered", SHA: strings.Repeat("a", 40), Publication: &PeerPublication{PR: tc.pr, Verification: tc.status, Blocker: tc.blocker}}
			raw, err := json.Marshal(p)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = store.AppendCase(ctx, c.ID, hillMoveEvent(c, c.State, caseflow.CellRunning, 0, "owner", "sess", "start"), ledger.Event{CaseID: c.ID, Zone: c.Zone, Type: ledger.PeerWorkUpdated, Data: raw}); err != nil {
				t.Fatal(err)
			}
			result, err := s.completeAutonomousVerified(ctx, c, "owner", "sess", 0, "done", "", "", "done")
			if err == nil || result.ResultingHillState != caseflow.BlockedOnDecision {
				t.Fatal(result, err)
			}
			_, inbox, err := s.OrderedInbox(ctx)
			if err != nil || len(inbox) != 1 {
				t.Fatal(inbox, err)
			}
			card := inbox[0]
			if !card.BlockingCase || card.Resolved || card.Recommendation != "" || len(card.Options) != 1 || card.Options[0].OptionID != "retry_autonomous" || !strings.Contains(card.Options[0].Label, "원인 해소 후") || !strings.Contains(card.BlockingImpact, tc.action) || !strings.Contains(card.BlockingImpact, p.SHA) || strings.Contains(card.BlockingImpact, "#0") {
				t.Fatal(card)
			}
			before, err := store.ReadCase(ctx, c.ID, 0)
			if err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if _, err = s.SolveCaseAutonomously(ctx, AutonomousSolveRequest{CaseID: c.ID}); err == nil || !strings.Contains(err.Error(), card.DecisionID) {
					t.Fatal("unattended retry", err)
				}
			}
			fresh, after, err := s.LoadCaseWithEvents(ctx, c.ID)
			if err != nil || fresh.State != caseflow.BlockedOnDecision || len(after) != len(before) || fresh.Decisions[card.DecisionID].Resolved {
				t.Fatal("unexpected retry or decision change", err)
			}
			t.Logf("inbox=%s option=%s automatic_attempts=2 ledger_events=%d->%d", card.BlockingImpact, card.Options[0].Label, len(before), len(after))
			if err = s.ResolveDecision(ctx, c.ID, card.DecisionID, "retry_autonomous"); err != nil {
				t.Fatal(err)
			}
			fresh, err = s.LoadCase(ctx, c.ID)
			if err != nil || !fresh.Decisions[card.DecisionID].Resolved || fresh.State != caseflow.Coordinating {
				t.Fatal("explicit resume", err)
			}
		})
	}
}

type recoveryReviewer struct {
	*repairSpy
	during      func()
	prompt, dir string
}

func (d *recoveryReviewer) Verify(ctx context.Context, r port.VerifyRequest) (port.RunOutput, error) {
	d.prompt, d.dir = r.Prompt, r.VerifyCellPath
	if d.during != nil {
		d.during()
	}
	return d.repairSpy.Verify(ctx, r)
}

func TestPeerMergedRecovery(t *testing.T) {
	for _, num := range []int{1463, 1462} {
		name := "1435-transfer"
		if num == 1462 {
			name = "1434-candidate-only"
		}
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			s, guard, r := newBranchGuardFixture(t)
			repo := initTempGitRepo(t, t.TempDir())
			git := func(args ...string) string {
				t.Helper()
				out, e := exec.CommandContext(ctx, "git", append([]string{"-C", repo, "-c", "user.name=test", "-c", "user.email=test@example.com"}, args...)...).CombinedOutput()
				if e != nil {
					t.Fatal(e, string(out))
				}
				return strings.TrimSpace(string(out))
			}
			write := func(name, value string) {
				t.Helper()
				if e := os.WriteFile(filepath.Join(repo, name), []byte(value), 0600); e != nil {
					t.Fatal(e)
				}
			}
			commit := func(msg string) string {
				git("add", "-A")
				git("commit", "--allow-empty", "-m", msg)
				return git("rev-parse", "HEAD")
			}
			write("old", "remove")
			base := commit("base")
			git("checkout", "-b", "peer")
			git("rm", "old")
			write("fix.txt", "fixed")
			edit := commit("peer edit")
			merge := edit
			if num == 1463 {
				git("checkout", "-b", "release-test", base)
				git("merge", "--squash", edit)
				merge = commit("squashed")
			}
			git("revert", "--no-edit", merge)
			reverted := git("rev-parse", "HEAD")
			git("revert", "--no-edit", reverted)
			restored := git("rev-parse", "HEAD")
			provider, e := cell.NewMultiRepoProvider(map[string]string{"repo": repo}, "repo", t.TempDir())
			if e != nil {
				t.Fatal(e)
			}
			remote := &publicationRemote{branchGuardConnector: guard}
			cells := &publicationCells{&autoPRCellProvider{MultiRepoProvider: provider, slug: "org/repo"}, remote}
			spy := &recoveryReviewer{repairSpy: &repairSpy{pass: true}}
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
			pub := &PeerPublication{Repository: "org/repo", Connector: "gh", Release: r.ReleaseID, Branch: testDedicatedBranch, Candidate: base, Head: edit, Tip: base, PR: num, Verification: "pending"}
			if num == 1463 {
				pub.Release = "REL-OLD"
				pub.Branch = "release/old"
			}
			p := PeerWork{ID: "peer-test", ChildCase: "CASE-peer-test", From: "qa", To: "ui", ToSession: "sess", Request: "check scoped edit", Expected: "file restored", Repo: "repo", Revision: base, SHA: edit, Status: "delivered", Publication: pub}
			if _, e = g.ensureChild(ctx, p); e != nil {
				t.Fatal(e)
			}
			if _, ok, e := g.record(ctx, p, ""); e != nil || !ok {
				t.Fatal(e)
			}
			link := caseflow.CasePullRequest{Number: num, Connector: "gh", Repo: pub.Repository, HeadBranch: casePRBranchName(parent.ID), BaseBranch: pub.Branch, HeadSHA: edit, MergeSHA: merge}
			data, _ := json.Marshal(link)
			event := ledger.Event{Type: ledger.CasePRLinked, CaseID: parent.ID, Zone: parent.Zone, Data: data}
			appendLink := func() {
				if _, e := s.store.AppendCase(ctx, parent.ID, event); e != nil {
					t.Fatal(e)
				}
			}
			pr := port.GitHubPRDetail{Number: num, HeadRepo: pub.Repository, HeadRef: link.HeadBranch, BaseRef: pub.Branch, HeadSHA: edit, MergeSHA: merge, State: "closed", Merged: true}
			guard.prs[num] = pr
			set := func(sha string) {
				guard.mergeSHA = sha
				if _, e := s.UpdateReleasePlan(ctx, r.ReleaseID, ReleasePlanPatch{CandidateSHA: &sha}); e != nil {
					t.Fatal(e)
				}
			}
			resume := func(reason string) {
				t.Helper()
				if err := g.resumePeerPublication(ctx, &p); err != nil || p.Publication.Blocker != reason {
					t.Fatal(err, p.Publication, reason)
				}
			}
			set(reverted)
			resume(peerMissing)
			appendLink()
			bad := pr
			bad.Merged = false
			guard.prs[num] = bad
			resume(peerUnmerged)
			bad = pr
			bad.HeadRepo = "other/fork"
			guard.prs[num] = bad
			resume(peerMismatch)
			guard.prs[num] = pr
			resume(peerAbsent)
			write("old", "restored by mistake")
			set(commit("restore deleted path"))
			resume(peerAbsent)
			git("rm", "old")
			if err := os.Chmod(filepath.Join(repo, "fix.txt"), 0755); err != nil {
				t.Fatal(err)
			}
			git("add", "fix.txt")
			git("commit", "-m", "mode only")
			set(git("rev-parse", "HEAD"))
			resume(peerAbsent)
			if spy.checks.Load() != 0 {
				t.Fatal("reviewed invalid input")
			}
			set(restored)
			for _, change := range []func(){appendLink, func() { guard.prs[num] = bad }, func() { guard.mergeSHA = reverted }, func() { set(reverted) }} {
				spy.during = change
				if e = g.resumePeerPublication(ctx, &p); e == nil || !strings.Contains(e.Error(), peerChanged) || p.Publication.Verification == "passed" {
					t.Fatal(e, p.Publication)
				}
				guard.prs[num] = pr
				set(restored)
			}
			spy.during = nil
			spy.pass = false
			resume(peerFailed)
			count := spy.checks.Load()
			resume(peerFailed)
			if spy.checks.Load() != count {
				t.Fatal("retried identical failure")
			}
			spy.pass = true
			git("checkout", "-b", "next", restored)
			next := commit("next candidate")
			set(next)
			resume("")
			if p.Publication.ReviewRun == "" || p.Publication.Verification != "passed" || p.Publication.Recovery.Candidate != next || p.Publication.Recovery.Restored != restored || p.Publication.Recovery.Merge != merge || p.Publication.Recovery.Squash != (num == 1463) || p.Publication.Candidate != base || p.Publication.Branch != link.BaseBranch || pendingPeerEdit([]PeerWork{p}) != "" {
				t.Fatal(p.Publication)
			}
			if !strings.Contains(spy.prompt, p.Request) || !strings.Contains(spy.prompt, p.Expected) || strings.Contains(spy.prompt, "목표: late") {
				t.Fatal(spy.prompt)
			}
			if _, e := os.Stat(spy.dir); !os.IsNotExist(e) {
				t.Fatal("verify cell retained")
			}
			before, _ := s.store.ReadCase(ctx, parent.ID, 0)
			if s.pendingPeerReview(ctx, parent, before) != "" {
				t.Fatal("valid receipt blocked")
			}
			current, err := s.LoadCase(ctx, parent.ID)
			if err != nil {
				t.Fatal(err)
			}
			scope, err := s.worktreeRelease(ctx, current, p.Repo)
			if err != nil {
				t.Fatal(err)
			}
			follow := commit("parent follow-up")
			if !s.recoveredPeerIncluded(ctx, current, remote, p, scope, follow) || s.recoveredPeerIncluded(ctx, current, remote, p, scope, base) {
				t.Fatal("wrong outgoing proof")
			}
			resume("")
			after, _ := s.store.ReadCase(ctx, parent.ID, 0)
			if len(after) != len(before) || remote.pushes != 0 || remote.creates != 0 || spy.checks.Load() != count+1 {
				t.Fatal("duplicate recovery")
			}
			guard.prs[num] = bad
			if s.pendingPeerReview(ctx, parent, after) == "" {
				t.Fatal("carried pass to changed PR")
			}
			guard.prs[num] = pr
			set(reverted)
			if s.pendingPeerReview(ctx, parent, after) == "" || !s.peerNeedsReview(ctx, parent, p) {
				t.Fatal("carried pass to changed candidate")
			}
			resume(peerAbsent)
		})
	}
}

type openIntegrationCells struct {
	*publicationCells
	number int
}

func (c *openIntegrationCells) EnsureRemoteReleaseBranch(context.Context, string, string, string, string) (string, error) {
	return c.remote.mergeSHA, nil
}

func (c *openIntegrationCells) PushWorkBranchFF(ctx context.Context, w port.Cell, branch, token string) error {
	if err := c.publicationCells.PushWorkBranchFF(ctx, w, branch, token); err != nil {
		return err
	}
	pr := c.remote.prs[c.number]
	pr.HeadSHA = w.HeadSHA
	c.remote.prs[c.number] = pr
	return nil
}

func TestPeerOpenIntegration(t *testing.T) {
	for _, tc := range []struct {
		name     string
		old, num int
		advanced bool
	}{
		{"1435-advanced", 1494, 1512, true}, {"1434-same", 1498, 1511, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			s, guard, r := newBranchGuardFixture(t)
			repo := initTempGitRepo(t, t.TempDir())
			git := func(args ...string) string {
				t.Helper()
				out, e := exec.CommandContext(ctx, "git", append([]string{"-C", repo, "-c", "user.name=test", "-c", "user.email=test@example.com"}, args...)...).CombinedOutput()
				if e != nil {
					t.Fatal(e, string(out))
				}
				return strings.TrimSpace(string(out))
			}
			write := func(name, value string) {
				t.Helper()
				if e := os.WriteFile(filepath.Join(repo, name), []byte(value), 0600); e != nil {
					t.Fatal(e)
				}
			}
			commit := func(msg string) string {
				git("add", "-A")
				git("commit", "--allow-empty", "-m", msg)
				return git("rev-parse", "HEAD")
			}

			base := git("rev-parse", "HEAD")
			write("fix.txt", "fixed")
			edit := commit("peer")
			git("checkout", "-b", "candidate", base)
			tip := base
			if tc.advanced {
				write("extra", "new release")
				tip = commit("release advance")
			}
			guard.mergeSHA = tip
			if _, e := s.UpdateReleasePlan(ctx, r.ReleaseID, ReleasePlanPatch{CandidateSHA: &tip}); e != nil {
				t.Fatal(e)
			}
			provider, e := cell.NewMultiRepoProvider(map[string]string{"repo": repo}, "repo", t.TempDir())
			if e != nil {
				t.Fatal(e)
			}
			remote := &publicationRemote{branchGuardConnector: guard}
			cells := &openIntegrationCells{&publicationCells{&autoPRCellProvider{MultiRepoProvider: provider, slug: "org/repo"}, remote}, tc.num}
			spy := &recoveryReviewer{repairSpy: &repairSpy{pass: true}}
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

			remote.head = edit
			p := PeerWork{ID: "peer-test", ChildCase: "CASE-peer-test", From: "qa", To: "ui", ToSession: "sess", Request: "check scoped edit", Expected: "file restored", Repo: "repo", Revision: base, SHA: edit, Status: "delivered", Publication: &PeerPublication{Repository: "org/repo", Connector: "gh", Release: r.ReleaseID, Branch: testDedicatedBranch, Candidate: base, Head: edit, PR: tc.num, Verification: "passed", Verifier: "qa"}}
			if _, e = g.ensureChild(ctx, p); e != nil {
				t.Fatal(e)
			}
			if _, ok, e := g.record(ctx, p, ""); !ok || e != nil {
				t.Fatal(e)
			}
			for _, n := range []int{tc.old, tc.num} {
				link := caseflow.CasePullRequest{Number: n, Connector: "gh", Repo: "org/repo", HeadBranch: casePRBranchName(parent.ID), BaseBranch: testDedicatedBranch, HeadSHA: edit, URL: fmt.Sprintf("https://github.com/org/repo/pull/%d", n)}
				pr := port.GitHubPRDetail{Number: n, HeadRepo: link.Repo, HeadRef: link.HeadBranch, BaseRef: link.BaseBranch, HeadSHA: edit, State: "open"}
				if n == tc.old {
					pr.State = "closed"
					pr.Merged = true
					pr.MergeSHA = base
					link.HeadSHA = base
					pr.HeadSHA = base
				}
				guard.prs[n] = pr
				raw, _ := json.Marshal(link)
				if _, e = s.store.AppendCase(ctx, parent.ID, ledger.Event{CaseID: parent.ID, Zone: parent.Zone, Type: ledger.CasePRLinked, Data: raw}); e != nil {
					t.Fatal(e)
				}
			}
			parent, e = s.LoadCase(ctx, parent.ID)
			if e != nil {
				t.Fatal(e)
			}
			w, release, _, e := s.acquireCaseWorkspace(ctx, parent, seat, "sess", "case_solve", testDedicatedBranch)
			if e != nil {
				t.Fatal(e)
			}
			defer release()
			if w.ReleaseCheckout == nil || w.ReleaseCheckout.Checkpoint != edit || w.BaseSHA != tip {
				t.Fatal(w)
			}
			tree, e := provider.SubmissionTree(ctx, w)
			if e != nil {
				t.Fatal(e)
			}
			w, changed, e := provider.CommitWorkCell(ctx, w, "integrated")
			if e != nil || !changed {
				t.Fatal(e)
			}
			if _, e = provider.CheckSubmission(ctx, w, tree); e != nil {
				t.Fatal(e)
			}
			deliver := func(w port.Cell) (port.CreatedPR, error) {
				return s.deliverCasePR(ctx, parent, seat, "sess", "case_solve", w, testDedicatedBranch, "repair", remote, remote)
			}
			reject := func(w port.Cell) {
				t.Helper()
				if _, e := deliver(w); e == nil || remote.pushes != 0 || remote.creates != 0 {
					t.Fatal(e, remote.pushes, remote.creates)
				}
			}
			original := guard.prs[tc.num]
			for _, mutate := range []func(*port.GitHubPRDetail){
				func(pr *port.GitHubPRDetail) { pr.HeadRepo = "other/fork" }, func(pr *port.GitHubPRDetail) { pr.HeadRef = "other" }, func(pr *port.GitHubPRDetail) { pr.BaseRef = "main" }, func(pr *port.GitHubPRDetail) { pr.HeadSHA = base }, func(pr *port.GitHubPRDetail) { pr.Number = tc.old },
			} {
				bad := original
				mutate(&bad)
				guard.prs[tc.num] = bad
				reject(w)
			}
			guard.prs[tc.num] = original
			detached := w
			detached.HeadSHA = git("commit-tree", tree, "-p", tip, "-m", "same tree without PR ancestry")
			reject(detached)
			if spy.checks.Load() != 0 {
				t.Fatal("unexpected review")
			}
			if tc.advanced {
				stale := w
				stale.BaseSHA = base
				reject(stale)
				spy.during = func() { bad := original; bad.HeadSHA = base; guard.prs[tc.num] = bad }
				reject(w)
				guard.prs[tc.num] = original
				spy.during = nil
				spy.pass = false
				reject(w)
				reject(w)
				if spy.checks.Load() != 2 {
					t.Fatal("verdict replay", spy.checks.Load())
				}
				spy.pass = true
				if e = os.WriteFile(filepath.Join(w.Path, "corrected"), []byte("fix"), 0600); e != nil {
					t.Fatal(e)
				}
				tree, e = provider.SubmissionTree(ctx, w)
				if e != nil {
					t.Fatal(e)
				}
				w, changed, e = provider.CommitWorkCell(ctx, w, "corrected")
				if e != nil || !changed {
					t.Fatal(e)
				}
				if _, e = provider.CheckSubmission(ctx, w, tree); e != nil {
					t.Fatal(e)
				}
			}
			created, e := deliver(w)
			if e != nil || created.Number != tc.num || !created.Reused || remote.pushes != 1 || remote.creates != 0 || guard.prs[tc.old].HeadSHA != base {
				t.Fatal(created, e, remote.pushes, remote.creates)
			}
			fresh, events, e := s.LoadCaseWithEvents(ctx, parent.ID)
			if e != nil || s.pendingPeerReview(ctx, fresh, events) != "" {
				t.Fatal(e, s.pendingPeerReview(ctx, fresh, events))
			}
			pub := CasePeerWork(events)[0].Publication
			if tc.advanced {
				if spy.checks.Load() != 3 || pub.OpenCandidate != tip || pub.OpenHead != w.HeadSHA || pub.Candidate != base || pub.ReviewRun == "" || !strings.Contains(spy.prompt, w.HeadSHA) {
					t.Fatal(pub, spy.checks.Load())
				}
				if _, e = deliver(w); e != nil || spy.checks.Load() != 3 || remote.pushes != 1 {
					t.Fatal("duplicate review", e)
				}
			} else if spy.checks.Load() != 0 {
				t.Fatal("same candidate")
			}
			t.Logf("merged=%d active=%d tip=%s prior=%s outgoing=%s checks=%d creates=%d", tc.old, created.Number, tip, edit, w.HeadSHA, spy.checks.Load(), remote.creates)
		})
	}
}
