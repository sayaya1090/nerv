package app

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/cell"
	"github.com/sayaya1090/nerv/internal/adapter/gitrepo"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type publicationReview struct {
	*repairSpy
	dir, head    string
	duringReview func() error
}

func (d *publicationReview) Consult(ctx context.Context, req port.ConsultRequest) (port.RunOutput, error) {
	d.dir = req.Workdir
	b, e := exec.CommandContext(ctx, "git", "-C", req.Workdir, "rev-parse", "HEAD").Output()
	d.head = strings.TrimSpace(string(b))
	if e == nil && d.duringReview != nil {
		e = d.duringReview()
	}
	return port.RunOutput{Text: "Reviewed the release snapshot."}, e
}

type publicationRemote struct {
	*branchGuardConnector
	head            string
	creates, pushes int
}

func (*publicationRemote) AutoPR() bool          { return true }
func (*publicationRemote) PushAuthToken() string { return "" }
func (r *publicationRemote) CreatePullRequest(_ context.Context, q port.CreatePRRequest) (port.CreatedPR, error) {
	r.creates++
	r.prs[123] = port.GitHubPRDetail{Number: 123, HeadRepo: r.target, HeadRef: q.HeadBranch, BaseRef: q.BaseBranch, HeadSHA: r.head, State: "open"}
	return port.CreatedPR{Number: 123, URL: "https://github.com/org/repo/pull/123", HeadRef: q.HeadBranch, BaseRef: q.BaseBranch}, nil
}

type publicationCells struct {
	*autoPRCellProvider
	remote *publicationRemote
}

func (c *publicationCells) FetchRemoteBranch(_ context.Context, repo, branch, token string) (string, error) {
	switch branch {
	case testDedicatedBranch:
		return c.remote.mergeSHA, nil
	case "nerv/case-test":
		return c.remote.head, nil
	}
	return "", fmt.Errorf("unexpected branch %s", branch)
}
func (*publicationCells) PushWorkBranch(context.Context, port.Cell, string, string) error {
	panic("unsafe push")
}
func (c *publicationCells) PushWorkBranchFF(ctx context.Context, w port.Cell, branch, token string) error {
	r := c.remote
	if branch != "nerv/case-test" {
		return fmt.Errorf("wrong parent")
	}
	if r.head != "" {
		if ok, e := c.IsAncestor(ctx, "repo", r.head, w.HeadSHA); e != nil || !ok {
			return fmt.Errorf("not fast forward")
		}
		pr := r.prs[123]
		pr.HeadSHA = w.HeadSHA
		r.prs[123] = pr
	}
	r.head = w.HeadSHA
	r.pushes++
	return nil
}

func TestPeerPublicationRestart(t *testing.T) {
	ctx := t.Context()
	s, guard, r := newBranchGuardFixture(t)
	repo := initTempGitRepo(t, t.TempDir())
	git := func(args ...string) string {
		t.Helper()
		b, e := exec.CommandContext(ctx, "git", append([]string{"-C", repo}, args...)...).CombinedOutput()
		if e != nil {
			t.Fatal(e, string(b))
		}
		return strings.TrimSpace(string(b))
	}
	candidate := git("rev-parse", "HEAD")
	git("branch", testDedicatedBranch, candidate)
	// The shared checkout is deliberately not the assigned release candidate.
	git("-c", "user.name=test", "-c", "user.email=test@example.com", "commit", "--allow-empty", "-m", "unrelated checkout")
	guard.mergeSHA = candidate
	if _, e := s.UpdateReleasePlan(ctx, r.ReleaseID, ReleasePlanPatch{CandidateSHA: &candidate}); e != nil {
		t.Fatal(e)
	}
	provider, e := cell.NewMultiRepoProvider(map[string]string{"repo": repo}, "repo", t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	remote := &publicationRemote{branchGuardConnector: guard}
	cells := &publicationCells{&autoPRCellProvider{MultiRepoProvider: provider, slug: "org/repo"}, remote}
	restart := func() *peerGroup {
		svc := NewService(s.store, nil).WithRepositoryPorts(gitrepo.Local()).WithConnectors(map[string]port.ExternalConnector{"gh": remote})
		svc.cells = cells
		parent, e := svc.LoadCase(ctx, "CASE-TEST")
		if e != nil {
			t.Fatal(e)
		}
		return &peerGroup{svc: svc, c: parent}
	}
	g := restart()
	seat := archetype.Seat{Zone: zone.Secure, SeatID: "ui", RepoID: "repo"}
	commit := func(name, value string) port.Cell {
		t.Helper()
		wc, e := provider.CreateWorkCellForRepo(ctx, "repo", "CASE-peer-"+name, name, zone.Secure, candidate)
		if e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(filepath.Join(wc.Path, name), []byte(value), 0600); e != nil {
			t.Fatal(e)
		}
		wc, changed, e := provider.CommitWorkCell(ctx, wc, name)
		if !changed || e != nil {
			t.Fatal(e)
		}
		if e = provider.Cleanup(ctx, wc); e != nil {
			t.Fatal(e)
		}
		return wc
	}
	makePeer := func(name string) PeerWork {
		p := PeerWork{ID: "peer-" + name, ChildCase: "CASE-peer-" + name, From: "qa", To: "ui", ToSession: "sess", Request: "repair", Repo: "repo", Revision: candidate, Status: "running", Publication: &PeerPublication{Repository: "org/repo", Connector: "gh", Release: r.ReleaseID, Branch: testDedicatedBranch, Candidate: candidate}}
		if _, e := g.ensureChild(ctx, p); e != nil {
			t.Fatal(e)
		}
		wc := commit(name, name)
		p.SHA = wc.HeadSHA
		cp := caseCheckpoint{Step: p.ID, Seat: p.To, Session: p.ToSession, Repo: p.Repo, Branch: testDedicatedBranch}
		if e := cp.record(ctx, g.svc, g.c, wc); e != nil {
			t.Fatal(e)
		}
		if _, ok, e := g.record(ctx, p, ""); !ok || e != nil {
			t.Fatal(e)
		}
		return p
	}
	first, second := makePeer("one"), makePeer("two")
	publish := func(p *PeerWork) error {
		child, e := g.svc.LoadCase(ctx, p.ChildCase)
		if e != nil {
			t.Fatal(e)
		}
		return g.publishPeer(ctx, child, seat, p)
	}
	if e = publish(&first); e != nil {
		t.Fatal(e)
	}
	other := commit("external", "other PR").HeadSHA
	remote.mergeSHA = other
	git("update-ref", "refs/heads/"+testDedicatedBranch, first.SHA, candidate)
	if e = publish(&second); e == nil || !strings.Contains(e.Error(), "diverged") {
		t.Fatal(e)
	}
	if git("rev-parse", testDedicatedBranch) != first.SHA || remote.pushes != 1 {
		t.Fatal("overwrote divergence")
	}
	pending, _, e := g.svc.listPendingCaseCheckpoints(ctx, g.c.ID)
	if e != nil || len(pending) != 2 {
		t.Fatal(pending, e)
	}
	// Simulate administrator reconciliation in the disposable repository.
	git("update-ref", "refs/heads/"+testDedicatedBranch, other, first.SHA)
	g = restart()
	load := func() PeerWork {
		events, e := g.svc.store.ReadCase(ctx, g.c.ID, 0)
		if e != nil {
			t.Fatal(e)
		}
		for _, p := range CasePeerWork(events) {
			if p.ID == second.ID {
				return p
			}
		}
		t.Fatal("lost edit")
		return PeerWork{}
	}
	second = load()
	if e = publish(&second); e != nil {
		t.Fatal(e)
	}
	g = restart()
	duplicate := load()
	if e = publish(&duplicate); e != nil {
		t.Fatal(e)
	}
	if remote.pushes != 2 || remote.creates != 1 || len(g.c.PullRequests) != 1 || duplicate.Publication.PR != 123 || git("rev-parse", testDedicatedBranch) != other {
		t.Fatal(remote, g.c.PullRequests)
	}
	for _, sha := range []string{first.SHA, second.SHA, other} {
		if ok, e := cells.IsAncestor(ctx, "repo", sha, remote.head); !ok || e != nil {
			t.Fatal(sha, e)
		}
	}

	// Exercise the real writable worker, then the separate owner's verify cell.
	spy := &repairSpy{pass: true}
	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, Harnesses: []string{"magi"}, BaseURL: "http://127.0.0.1:11434/v1", FallbackModel: "m1", ApprovedForSecure: true}
	g.svc.WithDeploymentTier("hybrid-zones").WithRepos(map[string]string{"repo": repo}).WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true }).WithEndpoints([]zone.EndpointProfile{ep}).WithExecutionEngine(cells, nil, map[string]port.DelegateAdapter{"magi": spy})
	seat.Delegate = "magi"
	seat.ArchetypeID = archetype.CodeReadWrite
	seat.Model = "m1"
	seat.EndpointProfile = "local"
	seat.AllowedNamespaces = []string{"services/**"}
	if e = g.svc.ProvisionSeat(ctx, seat, ep); e != nil {
		t.Fatal(e)
	}
	g.ctx = ctx
	g.owner = seat
	g.owner.SeatID = "qa"
	p := PeerWork{ID: "peer-three", ChildCase: "CASE-peer-three", From: "qa", To: "ui", ToSession: "sess", Request: "repair", Repo: "repo", Kind: "implement", Status: "queued"}
	if _, ok, e := g.record(ctx, p, ""); !ok || e != nil {
		t.Fatal(e)
	}
	result := g.runPeer(seat, p)
	p = result.work
	if result.err != nil || p.Failed || p.Publication == nil || p.Publication.PR != 123 || remote.creates != 1 || remote.pushes != 3 || git("rev-parse", testDedicatedBranch) != other {
		t.Fatal(result.err, p.Result, p.Publication)
	}
	g.verifyPeerPublication(ctx, &p)
	if p.Publication.Verification != "passed" || p.Publication.Verifier != "qa" || spy.checks.Load() != 1 || spy.writes.Load() != 1 {
		t.Fatal(p.Publication, spy.checks.Load())
	}
	g.verifyPeerPublication(ctx, &first)
	if first.Publication.Verification != "passed" || first.Publication.Head != remote.head {
		t.Fatal(first.Publication)
	}
	g.owner = seat
	g.verifyPeerPublication(ctx, &p)
	if p.Publication.Verification == "passed" || spy.checks.Load() != 2 {
		t.Fatal("self verification")
	}
	tampered := load()
	tampered.Publication.Candidate = other
	if e = publish(&tampered); e == nil || remote.pushes != 3 {
		t.Fatal("scope changed")
	}
	g.owner.SeatID = "qa"
	fourth := makePeer("four")
	fourth.Status = "delivered"
	fourth.Failed = true
	if _, ok, e := g.record(ctx, fourth, "running"); e != nil || !ok {
		t.Fatal(e)
	}
	if e = g.resumePeerPublication(ctx, &fourth); e != nil {
		t.Fatal(e)
	}
	if !fourth.Failed || fourth.Publication.Verification != "passed" || remote.pushes != 4 || remote.creates != 1 || spy.writes.Load() != 1 {
		t.Fatal(fourth.Publication)
	}
	pending, _, e = g.svc.listPendingCaseCheckpoints(ctx, g.c.ID)
	if e != nil || len(pending) != 2 {
		t.Fatal(pending, e)
	}
	review := &publicationReview{repairSpy: spy}
	g.svc.WithExecutionEngine(cells, nil, map[string]port.DelegateAdapter{"magi": review})
	request := PeerWork{ID: "peer-review", ChildCase: "CASE-peer-review", From: "qa", To: "ui", ToSession: "sess", Request: "review", Repo: "repo", Kind: "verify", Status: "queued"}
	if _, ok, e := g.record(ctx, request, ""); !ok || e != nil {
		t.Fatal(e)
	}
	result = g.runPeer(seat, request)
	if result.err != nil || result.work.Failed || review.dir == repo || review.head != candidate || result.work.Revision != candidate || spy.writes.Load() != 1 || remote.pushes != 4 {
		t.Fatal(result.err, result.work.Result, review.dir, review.head)
	}
	if _, e = os.Stat(review.dir); !os.IsNotExist(e) {
		t.Fatal("review worktree not released")
	}
	t.Run("shared checkout changes during read-only review", func(t *testing.T) {
		// Simulate another case writing to the shared fixture while the
		// delegate's read-only guard is watching its assigned directory.
		before, err := cells.TreeHash(ctx, repo)
		if err != nil {
			t.Fatal(err)
		}
		review.duringReview = func() error {
			snapshot, err := cells.TreeHash(ctx, review.dir)
			if err != nil {
				return err
			}
			if err := os.WriteFile(filepath.Join(repo, "other-case.txt"), []byte("unrelated edit"), 0600); err != nil {
				return err
			}
			after, err := cells.TreeHash(ctx, review.dir)
			if err != nil {
				return err
			}
			if after != snapshot {
				return port.ErrConsultMutatedTree
			}
			return nil
		}
		defer func() { review.duringReview = nil }()
		isolated := request
		isolated.ID, isolated.ChildCase = "peer-isolated", "CASE-peer-isolated"
		if _, ok, err := g.record(ctx, isolated, ""); !ok || err != nil {
			t.Fatal(err)
		}
		got := g.runPeer(seat, isolated)
		after, err := cells.TreeHash(ctx, repo)
		if err != nil || before == after || got.err != nil || got.work.Failed || got.work.Revision != candidate ||
			review.head != candidate || remote.pushes != 4 || remote.creates != 1 {
			t.Fatal(err, got.err, got.work, review.head, remote.pushes, remote.creates)
		}
		if _, err := os.Stat(review.dir); !os.IsNotExist(err) {
			t.Fatal("isolated review retained")
		}
	})
	t.Run("read-only guard failure overrides review output", func(t *testing.T) {
		// Consult can return both a completed report and a post-run hash error.
		review.duringReview = func() error { return port.ErrConsultMutatedTree }
		defer func() { review.duringReview = nil }()
		rejected := request
		rejected.ID, rejected.ChildCase = "peer-rejected", "CASE-peer-rejected"
		if _, ok, err := g.record(ctx, rejected, ""); !ok || err != nil {
			t.Fatal(err)
		}
		got := g.runPeer(seat, rejected)
		if got.err != nil || !got.work.Failed || got.work.Revision != candidate ||
			!strings.Contains(got.work.Result, port.ErrConsultMutatedTree.Error()) ||
			got.work.SHA != "" || got.work.Publication != nil || remote.pushes != 4 || remote.creates != 1 {
			t.Fatal(got.err, got.work, remote.pushes, remote.creates)
		}
		child, err := restart().svc.LoadCase(ctx, rejected.ChildCase)
		if err != nil || child.HandoffResult == nil || !child.HandoffResult.Failed {
			t.Fatal(err, child)
		}
		if _, err := os.Stat(review.dir); !os.IsNotExist(err) {
			t.Fatal("rejected review retained")
		}
	})
	// An equivalent patch on the updated release branch needs manual review.
	fifth := makePeer("five")
	remote.mergeSHA = fifth.SHA
	git("update-ref", "refs/heads/"+testDedicatedBranch, fifth.SHA, other)
	if e = publish(&fifth); e == nil || !strings.Contains(e.Error(), "중복") || remote.pushes != 4 {
		t.Fatal(e)
	}
	conflict := makePeer("six")
	different := commit("six", "remote value").HeadSHA
	remote.mergeSHA = different
	git("update-ref", "refs/heads/"+testDedicatedBranch, different, fifth.SHA)
	if e = publish(&conflict); e == nil || remote.pushes != 4 || git("rev-parse", testDedicatedBranch) != different {
		t.Fatal(e)
	}
	t.Run("candidate changes during read-only review", func(t *testing.T) {
		review.duringReview = func() error {
			_, err := g.svc.UpdateReleasePlan(ctx, r.ReleaseID, ReleasePlanPatch{CandidateSHA: &different})
			return err
		}
		stale := request
		stale.ID, stale.ChildCase = "peer-stale", "CASE-peer-stale"
		if _, ok, err := g.record(ctx, stale, ""); err != nil || !ok {
			t.Fatal(err)
		}
		got := g.runPeer(seat, stale)
		if got.err != nil || !got.work.Failed || got.work.Revision != candidate || !strings.Contains(got.work.Result, "후보 변경") ||
			got.work.SHA != "" || remote.pushes != 4 || remote.creates != 1 || spy.writes.Load() != 1 {
			t.Fatal(got.err, got.work)
		}
		child, err := g.svc.LoadCase(ctx, stale.ChildCase)
		if err != nil || child.HandoffResult == nil || !child.HandoffResult.Failed {
			t.Fatal(err, child)
		}
		if _, err = os.Stat(review.dir); !os.IsNotExist(err) {
			t.Fatal("stale review retained")
		}
	})
}

// followupRemote allocates a new PR number after the first PR is merged.
type followupRemote struct{ *publicationRemote }

func (r *followupRemote) GetLivePullRequestSummary(ctx context.Context, number int) (port.GitHubPRDetail, error) {
	return r.GetPullRequestDetail(ctx, number)
}

func (r *followupRemote) CreatePullRequest(_ context.Context, q port.CreatePRRequest) (port.CreatedPR, error) {
	r.creates++
	n := 1324 + r.creates
	r.prs[n] = port.GitHubPRDetail{Number: n, HeadRepo: r.target, HeadRef: q.HeadBranch, BaseRef: q.BaseBranch, HeadSHA: r.head, State: "open"}
	return port.CreatedPR{Number: n, URL: fmt.Sprintf("https://github.com/org/repo/pull/%d", n), HeadRef: q.HeadBranch, BaseRef: q.BaseBranch}, nil
}

func TestPeerPublicationFollowupAfterMerge(t *testing.T) {
	ctx := t.Context()
	s, guard, r := newBranchGuardFixture(t)
	repo := initTempGitRepo(t, t.TempDir())
	git := func(args ...string) string {
		t.Helper()
		b, err := exec.CommandContext(ctx, "git", append([]string{"-C", repo, "-c", "user.name=test", "-c", "user.email=test@example.com"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatal(err, string(b))
		}
		return strings.TrimSpace(string(b))
	}
	commit := func(msg string) string {
		git("commit", "--allow-empty", "-m", msg)
		return git("rev-parse", "HEAD")
	}
	setCandidate := func(sha string) {
		guard.mergeSHA = sha
		if _, err := s.UpdateReleasePlan(ctx, r.ReleaseID, ReleasePlanPatch{CandidateSHA: &sha}); err != nil {
			t.Fatal(err)
		}
	}
	candidate := git("rev-parse", "HEAD")
	setCandidate(candidate)
	provider, err := cell.NewMultiRepoProvider(map[string]string{"repo": repo}, "repo", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	remote := &followupRemote{&publicationRemote{branchGuardConnector: guard}}
	s.cells = &publicationCells{&autoPRCellProvider{MultiRepoProvider: provider, slug: "org/repo"}, remote.publicationRemote}
	s.WithConnectors(map[string]port.ExternalConnector{"gh": remote})
	parent, err := s.LoadCase(ctx, "CASE-TEST")
	if err != nil {
		t.Fatal(err)
	}
	g := &peerGroup{svc: s, c: parent}
	seat := archetype.Seat{Zone: zone.Secure, SeatID: "ui", RepoID: "repo"}
	deliver := func(sha string) (port.CreatedPR, error) {
		return s.deliverCasePR(ctx, parent, seat, "sess", "case_solve", port.Cell{RepoID: "repo", RepoBacked: true, Path: repo, HeadSHA: sha}, testDedicatedBranch, "repair", remote, remote)
	}
	edit := commit("peer")
	pub := PeerPublication{Connector: "gh", Repository: "org/repo", Release: r.ReleaseID, Branch: testDedicatedBranch, Candidate: candidate, Head: edit}
	p := PeerWork{ID: "peer-first", Repo: "repo", SHA: edit, Revision: candidate, From: "qa", To: "ui", Status: "running", Publication: &pub}
	record := func(prior string) {
		if _, ok, err := g.record(ctx, p, prior); err != nil || !ok {
			t.Fatal(ok, err)
		}
	}
	record("")
	first, err := deliver(edit)
	if err != nil || first.Number != 1325 {
		t.Fatal(first, err)
	}
	pub.PR, pub.URL, pub.Verification = first.Number, first.URL, "passed"
	p.Status = "delivered"
	record("running")
	git("checkout", "-b", testDedicatedBranch, candidate)
	git("merge", "--no-ff", "-m", "merge peer", edit)
	merged := git("rev-parse", "HEAD")
	setCandidate(merged)
	followup := commit("review fixes")
	pr := guard.prs[first.Number]
	blocked := func(t *testing.T, sha string) {
		t.Helper()
		if _, err := deliver(sha); err == nil || !strings.Contains(err.Error(), "피어 PR 게시 범위 변경") || remote.pushes != 1 || remote.creates != 1 {
			t.Fatalf("expected refusal before push, got %v (%d/%d)", err, remote.pushes, remote.creates)
		}
	}
	blocked(t, followup) // The commit is present, but the PR is still open.
	pr.State = "closed"
	guard.prs[first.Number] = pr
	blocked(t, followup)
	delete(guard.prs, first.Number)
	blocked(t, followup)
	pr.Merged, pr.MergeSHA = true, merged
	guard.prs[first.Number] = pr
	blocked(t, edit)
	for name, mutate := range map[string]func(*port.GitHubPRDetail){
		"wrong repository":       func(v *port.GitHubPRDetail) { v.HeadRepo = "org/fork" },
		"wrong base":             func(v *port.GitHubPRDetail) { v.BaseRef = "main" },
		"wrong head":             func(v *port.GitHubPRDetail) { v.HeadSHA = candidate },
		"merge beyond candidate": func(v *port.GitHubPRDetail) { v.MergeSHA = followup },
	} {
		t.Run(name, func(t *testing.T) {
			bad := pr
			mutate(&bad)
			guard.prs[first.Number] = bad
			blocked(t, followup)
		})
	}
	guard.prs[first.Number] = pr
	pub.PR = 0
	record(p.Status)
	blocked(t, followup)
	pub.PR = first.Number
	pub.Release = "REL-OTHER"
	record(p.Status)
	blocked(t, followup)
	pub.Release = r.ReleaseID
	record(p.Status)
	// A second peer without a published PR must still block a stale candidate.
	p.ID = "peer-second"
	pub.PR = 0
	record("")
	blocked(t, followup)
	pub.PR = first.Number
	record(p.Status)
	next, err := deliver(followup)
	if err != nil || next.Number != 1326 || remote.creates != 2 || remote.pushes != 2 || guard.prs[next.Number].HeadSHA != followup {
		t.Fatal(next, err, remote.creates, remote.pushes)
	}
	// Batch merges may advance the candidate beyond this peer's merge.
	git("checkout", "-b", "batch", merged)
	setCandidate(commit("another merge"))
	followup = commit("final review")
	current, err := s.LoadCase(ctx, parent.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !s.mergedPeerIncluded(ctx, current, remote, p, guard.mergeSHA, followup) {
		t.Fatal("merged peer missing from advanced candidate")
	}
}
