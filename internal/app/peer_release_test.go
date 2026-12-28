package app

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/cell"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type peerReleaseCells struct {
	*autoPRCellProvider
	tip    string
	pushed bool
}

func (p *peerReleaseCells) FetchRemoteBranch(_ context.Context, repo, branch, token string) (string, error) {
	if repo != "repo" || branch != testDedicatedBranch || p.tip == "" {
		return "", errors.New("remote unavailable")
	}
	return p.tip, nil
}
func (p *peerReleaseCells) PushWorkBranch(context.Context, port.Cell, string, string) error {
	p.pushed = true
	return nil
}

func TestPeerReleaseWorkspace(t *testing.T) {
	ctx := t.Context()
	s, guard, r := newBranchGuardFixture(t)
	parent, err := s.LoadCase(ctx, "CASE-TEST")
	if err != nil {
		t.Fatal(err)
	}
	g := peerGroup{svc: s, c: parent}
	child, err := g.ensureChild(ctx, PeerWork{ChildCase: "CASE-peer-1070", To: "ui", Request: "repair"})
	if err != nil {
		t.Fatal(err)
	}
	if child.TargetReleaseID != "" {
		t.Fatal("peer must not create another required PR")
	}
	branch, err := s.caseBranch(ctx, child, "repo", "")
	if err != nil || branch != testDedicatedBranch {
		t.Fatal(branch, err)
	}
	if _, err = s.caseBranch(ctx, child, "repo", "main"); err == nil {
		t.Fatal("accepted main")
	}
	repo := initTempGitRepo(t, t.TempDir())
	git := func(dir string, args ...string) string {
		t.Helper()
		out, err := exec.CommandContext(ctx, "git", append([]string{"-C", dir, "-c", "user.name=test", "-c", "user.email=test@example.com"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatal(err, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	main := git(repo, "rev-parse", "HEAD")
	git(repo, "switch", "-c", branch)
	git(repo, "commit", "--allow-empty", "-m", "release candidate")
	candidate := git(repo, "rev-parse", "HEAD")
	git(repo, "commit", "--allow-empty", "-m", "newer release head")
	tip := git(repo, "rev-parse", "HEAD")
	git(repo, "switch", "main")
	guard.mergeSHA = candidate
	if _, err = s.UpdateReleasePlan(ctx, r.ReleaseID, ReleasePlanPatch{CandidateSHA: &candidate}); err != nil {
		t.Fatal(err)
	}
	provider, err := cell.NewMultiRepoProvider(map[string]string{"repo": repo}, "repo", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cells := &peerReleaseCells{autoPRCellProvider: &autoPRCellProvider{MultiRepoProvider: provider, slug: "org/repo"}, tip: tip}
	conn := &fakePRConnector{name: "gh", target: "org/repo", allowPush: true, autoPR: true}
	s.cells = cells
	s.WithConnectors(map[string]port.ExternalConnector{"gh": conn})
	seat := archetype.Seat{Zone: zone.Secure, SeatID: "ui", RepoID: "repo"}
	retry, err := g.ensureChild(ctx, PeerWork{ChildCase: "CASE-peer-1070-r2", To: "ui", Request: "retry"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.createTaskWorkCell(ctx, "repo", retry.ID, "retry", zone.Secure, "main"); err == nil {
		t.Fatal("pipeline accepted main")
	}
	reassigned, err := s.createTaskWorkCell(ctx, "repo", retry.ID, "retry", zone.Secure, branch)
	if err != nil {
		t.Fatal(err)
	}
	defer provider.Cleanup(ctx, reassigned)
	if reassigned.HeadSHA != tip {
		t.Fatal(reassigned)
	}
	acquire := func() (port.Cell, func(), error) {
		wc, release, _, err := s.acquireCaseWorkspace(ctx, child, seat, "session", "peer-1070", branch)
		return wc, release, err
	}
	wc, release, err := acquire()
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if wc.HeadSHA != tip || git(wc.Path, "rev-parse", "HEAD") != tip {
		t.Fatal(wc)
	}
	// A fresh host can have only the remote-tracking ref. Integration must
	// neither fall back to main nor replace unpublished local work.
	git(repo, "update-ref", "refs/remotes/origin/"+branch, tip)
	git(repo, "branch", "-D", branch)
	if err = cells.PreparePeerIntegration(ctx, "repo", branch, main); err == nil {
		t.Fatal("accepted stale worktree")
	}
	if err = cells.PreparePeerIntegration(ctx, "repo", branch, tip); err != nil {
		t.Fatal(err)
	}
	ic, err := s.createRepoIntegrationCell(ctx, "repo", "peer-1070", branch)
	if err != nil {
		t.Fatal(err)
	}
	defer provider.Cleanup(ctx, ic)
	if ic.HeadSHA != tip || git(repo, "rev-parse", "main") != main {
		t.Fatal(ic)
	}
	git(ic.Path, "commit", "--allow-empty", "-m", "other peer")
	local := git(ic.Path, "rev-parse", "HEAD")
	git(repo, "update-ref", "refs/heads/"+branch, local, tip)
	if err = cells.PreparePeerIntegration(ctx, "repo", branch, tip); err != nil || git(repo, "rev-parse", branch) != local {
		t.Fatal("overwrote local work", err)
	}
	lock := filepath.Join(git(wc.Path, "rev-parse", "--absolute-git-dir"), "ORIG_HEAD.lock")
	if err = os.WriteFile(lock, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err = s.recheckPeerRelease(ctx, child, "repo", branch, wc); err == nil || !strings.Contains(err.Error(), lock) {
		t.Fatal(err)
	}
	if err = os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	if err = s.recheckPeerRelease(ctx, child, "repo", branch, wc); err != nil {
		t.Fatal(err)
	}
	cells.tip = main
	if err = s.recheckPeerRelease(ctx, child, "repo", branch, wc); err == nil {
		t.Fatal("release lost candidate during work")
	}
	if _, done, err := acquire(); err == nil {
		done()
		t.Fatal("accepted main missing candidate")
	} else if !strings.Contains(err.Error(), candidate) {
		t.Fatal(err)
	}
	cells.tip = ""
	if _, done, err := acquire(); err == nil {
		done()
		t.Fatal("fell back to main")
	}
	cells.tip = tip
	bad, err := provider.CreateWorkCellForRepo(ctx, "repo", child.ID, "bad", zone.Secure, main)
	if err != nil {
		t.Fatal(err)
	}
	defer provider.Cleanup(ctx, bad)
	if _, err = s.deliverCasePR(ctx, child, seat, "session", "bad", bad, branch, "", conn, conn); err == nil || cells.pushed || conn.lastReq.HeadBranch != "" {
		t.Fatal("wrong-base PR", err)
	}
	if _, err = s.deliverCasePR(ctx, child, seat, "session", "good", wc, branch, "", conn, conn); err != nil || !cells.pushed || conn.lastReq.BaseBranch != branch {
		t.Fatal("correct PR", err)
	}
}

func TestPeerProtectedInspection(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "removed")
	if err := peerProtectedReadError(snapshotProtectedCellPaths(missing)); err == nil || !strings.Contains(err.Error(), "작업트리 경로 없음") || strings.Contains(err.Error(), missing) {
		t.Fatalf("missing root must block without leaking path: %v", err)
	}
	dir := t.TempDir()
	before := snapshotProtectedCellPaths(dir)
	if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	after := snapshotProtectedCellPaths(dir)
	if err := peerProtectedReadError(after); err != nil {
		t.Fatal(err)
	}
	if changed := compareProtectedCellPaths(dir, before, after); len(changed) != 1 || changed[0] != "AGENTS.md" {
		t.Fatal(changed)
	}
	after[".github"] = "error:permission denied:private details"
	if err := peerProtectedReadError(after); err == nil || !strings.Contains(err.Error(), ".github") || strings.Contains(err.Error(), "private details") {
		t.Fatal(err)
	}
}
