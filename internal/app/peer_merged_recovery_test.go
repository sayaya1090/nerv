package app

import (
	"context"
	"encoding/json"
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
