package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/cell"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type openIntegrationCells struct {
	*publicationCells
	number     int
	loseAck    bool
	beforePush func()
}

func (c *openIntegrationCells) EnsureRemoteReleaseBranch(context.Context, string, string, string, string) (string, error) {
	return c.remote.mergeSHA, nil
}

func (c *openIntegrationCells) PushWorkBranchFF(ctx context.Context, w port.Cell, branch, token string) error {
	if c.beforePush != nil {
		c.beforePush()
	}
	if err := c.publicationCells.PushWorkBranchFF(ctx, w, branch, token); err != nil {
		return err
	}
	pr := c.remote.prs[c.number]
	pr.HeadSHA = w.HeadSHA
	c.remote.prs[c.number] = pr
	if c.loseAck {
		c.loseAck = false
		return fmt.Errorf("lost push acknowledgement")
	}
	return nil
}

func TestPeerOpenIntegration(t *testing.T) {
	for _, tc := range []struct {
		name     string
		old, num int
		advanced bool
	}{
		{"1604-first-conflict", 1494, 1607, true}, {"1435-advanced", 1494, 1512, true}, {"1434-same", 1498, 1511, false}, {"1434-conflict", 1498, 1511, true},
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
				if tc.num == 1607 {
					write("manifest.json", "release")
					if e := os.Mkdir(filepath.Join(repo, "test"), 0700); e != nil {
						t.Fatal(e)
					}
					write("test/package.json", "release")
				}
				if tc.name == "1434-conflict" {
					write("fix.txt", "conflicting release edit")
				}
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
			cells := &openIntegrationCells{publicationCells: &publicationCells{&autoPRCellProvider{MultiRepoProvider: provider, slug: "org/repo"}, remote}, number: tc.num}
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
			// The submitted snapshot may already contain the edit but have only
			// the release as its parent (the #1435 checkpoint shape).
			checkpoint := edit
			if tc.num == 1607 {
				git("checkout", "-b", "unpublished", base)
				if e := os.MkdirAll(filepath.Join(repo, "test"), 0700); e != nil {
					t.Fatal(e)
				}
				write("manifest.json", "checkpoint")
				write("test/package.json", "checkpoint")
				checkpoint = commit("unpublished")
				cp := caseCheckpoint{Step: "case_solve", Seat: seat.SeatID, Session: "sess", Repo: seat.RepoID, Branch: testDedicatedBranch}
				if e = cp.record(ctx, s, parent, port.Cell{BaseSHA: base, HeadSHA: checkpoint}); e != nil {
					t.Fatal(e)
				}
				first, cleanup, k, err := s.acquireCaseWorkspace(ctx, parent, seat, "sess", "case_solve", testDedicatedBranch)
				if err != nil {
					t.Fatal(err)
				}
				defer cleanup()
				if strings.Join(first.ReleaseCheckout.Conflicts, ",") != "manifest.json,test/package.json" || first.ReleaseCheckout.PRHead != edit {
					t.Fatal(first.ReleaseCheckout)
				}
				for _, path := range first.ReleaseCheckout.Conflicts {
					if err = os.WriteFile(filepath.Join(first.Path, path), []byte("release+checkpoint"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				resolved, _, err := provider.CommitWorkCell(ctx, first, "resolved")
				if err != nil || !s.peerAncestor(ctx, "repo", checkpoint, resolved.HeadSHA) || s.peerAncestor(ctx, "repo", edit, resolved.HeadSHA) {
					t.Fatal(err, resolved)
				}
				if err = k.record(ctx, s, parent, resolved); err != nil {
					t.Fatal(err)
				}
				checkpoint = resolved.HeadSHA
			} else if tc.advanced && tc.name != "1434-conflict" {
				write("fix.txt", "fixed")
				checkpoint = commit("submitted snapshot")
				cp := caseCheckpoint{Step: "case_solve", Seat: seat.SeatID, Session: "sess", Repo: seat.RepoID, Branch: testDedicatedBranch}
				if e = cp.record(ctx, s, parent, port.Cell{BaseSHA: tip, HeadSHA: checkpoint}); e != nil {
					t.Fatal(e)
				}
				if s.peerAncestor(ctx, "repo", edit, checkpoint) {
					t.Fatal("fixture already fast-forwardable")
				}
			}
			w, release, _, e := s.acquireCaseWorkspace(ctx, parent, seat, "sess", "case_solve", testDedicatedBranch)
			if e != nil {
				t.Fatal(e)
			}
			defer release()
			if w.ReleaseCheckout == nil || w.ReleaseCheckout.Checkpoint != checkpoint || w.BaseSHA != tip {
				t.Fatal(w)
			}
			if tc.name == "1434-conflict" {
				if len(w.ReleaseCheckout.Conflicts) != 1 || w.ReleaseCheckout.Conflicts[0] != "fix.txt" {
					t.Fatal(w.ReleaseCheckout)
				}
				unresolved, _, err := provider.CommitWorkCell(ctx, w, "unresolved")
				if err != nil {
					t.Fatal(err)
				}
				if _, err = provider.CheckSubmission(ctx, unresolved, git("rev-parse", unresolved.HeadSHA+"^{tree}")); err == nil {
					t.Fatal("conflict markers accepted")
				}
				if remote.pushes != 0 || remote.creates != 0 || guard.prs[tc.num].HeadSHA != edit || spy.checks.Load() != 0 {
					t.Fatal("conflict published")
				}
				return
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
			if !s.peerAncestor(ctx, "repo", checkpoint, w.HeadSHA) || !s.peerAncestor(ctx, "repo", edit, w.HeadSHA) || !s.peerAncestor(ctx, "repo", tip, w.HeadSHA) {
				t.Fatal("lost parent")
			}
			if tc.num == 1607 {
				if git("show", w.HeadSHA+":test/package.json") != "release+checkpoint" || git("show", w.HeadSHA+":fix.txt") != "fixed" || remote.pushes != 0 {
					t.Fatal("missing resolution or premature push")
				}
				return
			}
			if tc.advanced && git("rev-parse", checkpoint+"^{tree}") != tree {
				t.Fatal("changed submitted tree")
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
				spy.during = func() {
					raw, _ := json.Marshal(p)
					if _, err := s.store.AppendCase(ctx, parent.ID, ledger.Event{CaseID: parent.ID, Zone: parent.Zone, Type: ledger.PeerWorkUpdated, Data: raw}); err != nil {
						t.Fatal(err)
					}
				}
				reject(w)
				spy.during = func() { bad := original; bad.HeadSHA = base; guard.prs[tc.num] = bad }
				reject(w)
				guard.prs[tc.num] = original
				spy.during = nil
				spy.pass = false
				reject(w)
				reject(w)
				if spy.checks.Load() != 3 {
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
			if tc.advanced {
				// An external writer advances after the last PR read. The FF
				// transport must reject the divergent update.
				foreign := git("commit-tree", tree, "-p", edit, "-m", "external update")
				cells.beforePush = func() { remote.head = foreign }
				reject(w)
				if remote.head != foreign {
					t.Fatal("concurrent push overwritten")
				}
				cells.beforePush = nil
				remote.head = edit
				cells.loseAck = true
				if _, e = deliver(w); e == nil || remote.pushes != 1 || remote.creates != 0 {
					t.Fatal("lost acknowledgment", e)
				}
				current, history, err := s.LoadCaseWithEvents(ctx, parent.ID)
				if err != nil || s.pendingPeerReview(ctx, current, history) == "" {
					t.Fatal("unlinked push passed", err)
				}
				// A different remote SHA must never be adopted on retry.
				bad := guard.prs[tc.num]
				bad.HeadSHA = tip
				guard.prs[tc.num] = bad
				if _, e = deliver(w); e == nil || remote.pushes != 1 {
					t.Fatal("foreign head accepted", e)
				}
				bad.HeadSHA = w.HeadSHA
				guard.prs[tc.num] = bad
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
				if spy.checks.Load() != 4 || pub.OpenCandidate != tip || pub.OpenHead != w.HeadSHA || pub.Candidate != base || pub.ReviewRun == "" || !strings.Contains(spy.prompt, w.HeadSHA) {
					t.Fatal(pub, spy.checks.Load())
				}
				if _, e = deliver(w); e != nil || spy.checks.Load() != 4 || remote.pushes != 1 {
					t.Fatal("duplicate review", e)
				}
				// Move twice more. A candidate change inside verification
				// must invalidate that run and use the bounded release retry.
				git("checkout", "--detach", tip)
				advance := func() string {
					candidate := commit("release advances")
					guard.mergeSHA = candidate
					if _, err := s.UpdateReleasePlan(ctx, r.ReleaseID, ReleasePlanPatch{CandidateSHA: &candidate}); err != nil {
						t.Fatal(err)
					}
					return candidate
				}
				next := advance()
				cp := caseCheckpoint{Step: "case_solve", Seat: seat.SeatID, Session: "sess", Repo: seat.RepoID, Branch: testDedicatedBranch}
				if err := cp.record(ctx, s, parent, w); err != nil {
					t.Fatal(err)
				}
				integrate := func(candidate string) port.Cell {
					wc, cleanup, _, err := s.acquireCaseWorkspace(ctx, fresh, seat, "sess", "case_solve", testDedicatedBranch)
					if err != nil {
						t.Fatal(err)
					}
					t.Cleanup(cleanup)
					snapshot, err := provider.SubmissionTree(ctx, wc)
					if err != nil {
						t.Fatal(err)
					}
					wc, _, err = provider.CommitWorkCell(ctx, wc, "reintegrate")
					if err != nil || wc.BaseSHA != candidate || !s.peerAncestor(ctx, "repo", w.HeadSHA, wc.HeadSHA) {
						t.Fatal(wc, err)
					}
					if _, err = provider.CheckSubmission(ctx, wc, snapshot); err != nil {
						t.Fatal(err)
					}
					return wc
				}
				intermediate := integrate(next)
				spy.during = func() { next = advance() }
				if _, err := deliver(intermediate); !errors.Is(err, errReleaseMoved) || remote.pushes != 1 {
					t.Fatal("stale verification", err)
				}
				spy.during = nil
				if err := cp.record(ctx, s, parent, intermediate); err != nil {
					t.Fatal(err)
				}
				latest := integrate(next)
				if _, err := deliver(latest); err != nil || remote.pushes != 2 || remote.creates != 0 || spy.checks.Load() != 6 {
					t.Fatal(err, remote.pushes, spy.checks.Load())
				}
				current, history, err := s.LoadCaseWithEvents(ctx, parent.ID)
				proof := CasePeerWork(history)[0].Publication
				if err != nil || proof.OpenPrior != w.HeadSHA || proof.OpenHead != latest.HeadSHA || proof.OpenCandidate != next || proof.ReviewRun == pub.ReviewRun || s.pendingPeerReview(ctx, current, history) != "" {
					t.Fatal(proof, err)
				}
			} else if spy.checks.Load() != 0 {
				t.Fatal("same candidate")
			}
			t.Logf("merged=%d active=%d tip=%s prior=%s outgoing=%s checks=%d creates=%d", tc.old, created.Number, tip, edit, w.HeadSHA, spy.checks.Load(), remote.creates)
		})
	}
}
