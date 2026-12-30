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
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type followUpConnector struct {
	*fakeReleasePRConnector
	dir string
}

func (f followUpConnector) CompareRefs(ctx context.Context, base, head string) (port.GitHubCompareResult, error) {
	err := exec.CommandContext(ctx, "git", "-C", f.dir, "merge-base", "--is-ancestor", head, base).Run()
	return port.GitHubCompareResult{Status: "behind"}, err
}

func TestCheckpointFollowUp(t *testing.T) {
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=test", "-c", "user.email=test@example.org", "-c", "commit.gpgsign=false"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", args, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	git("remote", "add", "origin", "https://github.com/org/repo.git")
	git("commit", "--allow-empty", "-m", "original")
	base := git("rev-parse", "HEAD")
	if err := os.WriteFile(filepath.Join(dir, "change"), []byte("reviewed\n"), 0600); err != nil {
		t.Fatal(err)
	}
	git("add", "change")
	tree := git("write-tree")
	head := git("commit-tree", tree, "-p", base, "-m", "solve")
	peer := git("commit-tree", tree, "-p", base, "-m", "peer")
	merge := git("commit-tree", tree, "-p", base, "-p", head, "-m", "merge")
	t.Run("equivalent", func(t *testing.T) { exerciseFollowUp(t, dir, base, head, peer, merge, true) })
	t.Run("missing edit", func(t *testing.T) { exerciseFollowUp(t, dir, base, head, base, merge, false) })
	t.Run("wrong parent same tree", func(t *testing.T) {
		exerciseFollowUp(t, dir, base, head, git("commit-tree", tree, "-p", head, "-m", "later"), merge, false)
	})
	t.Run("wrong merge", func(t *testing.T) {
		exerciseFollowUp(t, dir, base, head, peer, git("commit-tree", tree, "-p", base, "-p", peer, "-m", "other"), false)
	})
}

func exerciseFollowUp(t *testing.T, dir, base, head, peer, merge string, valid bool) {
	ctx := t.Context()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cells, err := cell.NewGitWorktreeProvider(dir, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const id = "CASE-454"
	const branch = "release/v0.10.108"
	slug, err := cells.RemoteRepoSlug(ctx, "repo")
	if err != nil || slug == "" {
		t.Fatal("missing repo")
	}
	old := caseflow.CasePullRequest{Number: 1325, Repo: slug, HeadBranch: casePRBranchName(id), BaseBranch: branch, HeadSHA: strings.Repeat("a", 40), MergeSHA: base, Connector: "gh"}
	next := port.GitHubPRDetail{Number: 1328, HeadRepo: slug, BaseRef: branch, BaseSHA: base, HeadRef: old.HeadBranch + "-wrapper-file", HeadSHA: head, Merged: true, MergeSHA: merge}
	conn := &fakeReleasePRConnector{name: "gh", target: slug, allowPush: true, initialTip: merge, prs: map[int]port.GitHubPRDetail{
		old.Number: {Number: old.Number, HeadRepo: slug, BaseRef: branch, HeadRef: old.HeadBranch, HeadSHA: old.HeadSHA, Merged: true, MergeSHA: base}, next.Number: next}}
	start := func() *Service {
		s := NewService(st, nil).WithConnectors(map[string]port.ExternalConnector{"gh": followUpConnector{conn, dir}})
		s.cells = cells
		return s
	}
	s := start()
	rel := delivery.Release{ReleaseID: "REL-1", Version: "v1.0.0", Title: "test", Zone: zone.Secure, ReleaseBranch: branch, TargetRepoID: "repo", State: delivery.ReleasePlanning, Deployment: delivery.DeploymentPlan{Connector: "gh", CandidateSHA: merge}, IncludedCases: []string{id}}
	raw, _ := json.Marshal(rel)
	if _, err := st.AppendGlobal(ctx, zone.Secure, ledger.Event{Zone: zone.Secure, Type: ledger.ReleasePlanned, Data: raw}); err != nil {
		t.Fatal(err)
	}
	c, err := s.OpenCase(ctx, id, "checkpoint", zone.Secure, 30, 2)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ = json.Marshal(old)
	if _, err := st.AppendCase(ctx, id, ledger.Event{CaseID: id, Zone: c.Zone, Type: ledger.CasePRLinked, Actor: ledger.Actor{Kind: "coordinator", ID: "auto_pr"}, Data: raw}); err != nil {
		t.Fatal(err)
	}
	for i, h := range []string{peer, head} {
		cp := caseCheckpoint{Step: []string{"peer-first", "case_solve"}[i], Repo: "repo", Branch: branch, Seat: "dev", Session: "s"}
		if err := cp.record(ctx, s, c, port.Cell{BaseSHA: base, HeadSHA: h}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.AppendCase(ctx, id, hillMoveEvent(c, c.State, caseflow.CellRunning, 0, "dev", "s", "start"), hillMoveEvent(c, caseflow.CellRunning, caseflow.Verified, 0, "dev", "s", "completed")); err != nil {
		t.Fatal(err)
	}
	req := CheckpointBundleRequest{Owner: id, Number: next.Number, Merge: merge, FollowUp: &FollowUpProof{Previous: old.Number, Heads: []string{head, peer}}}
	before := s.InspectReleasePRs(ctx, rel)
	if len(before.ScopeBlockers) != 1 {
		t.Fatal(before.ScopeBlockers)
	}
	count := func() int {
		ev, err := st.ReadCase(ctx, id, 0)
		if err != nil {
			t.Fatal(err)
		}
		return len(ev)
	}
	n := count()
	check := func(want bool) {
		t.Helper()
		_, err := s.RecoverCheckpointBundle(ctx, rel.ReleaseID, req)
		if (err == nil) != want {
			t.Fatalf("want success=%v, got %v", want, err)
		}
		if !want && count() != n {
			t.Fatal("rejection changed case")
		}
	}
	if !valid {
		check(false)
		return
	}
	for _, mutate := range []func(*port.GitHubPRDetail){
		func(p *port.GitHubPRDetail) { p.Merged = false },
		func(p *port.GitHubPRDetail) { p.HeadRepo = "fork/repo" },
		func(p *port.GitHubPRDetail) { p.BaseRef = "main" },
		func(p *port.GitHubPRDetail) { p.HeadRef = "nerv/case-9" },
		func(p *port.GitHubPRDetail) { p.BaseSHA = peer },
	} {
		bad := next
		mutate(&bad)
		conn.prs[next.Number] = bad
		check(false)
	}
	conn.prs[next.Number] = next
	req.Merge = base
	check(false)
	req.Merge = merge
	req.FollowUp.Heads = []string{head}
	check(false)
	req.FollowUp.Heads = []string{head, peer}
	req.FollowUp.DryRun = true
	check(true)
	if count() != n {
		t.Fatal("preview wrote events")
	}
	req.FollowUp.DryRun = false
	check(true)
	s = start()
	check(true)
	if count() != n+3 {
		t.Fatal("retry duplicated recovery")
	}
	got, err := s.LoadCase(ctx, id)
	if err != nil || len(got.PullRequests) != 2 || got.PullRequests[0] != old || got.PullRequests[1].Number != 1328 {
		t.Fatal("PR history mismatch", err)
	}
	after := s.InspectReleasePRs(ctx, rel)
	if len(after.ScopeBlockers) != 0 || len(after.Recoveries) != 2 || len(after.PullRequests) != 2 || !after.AllMerged {
		t.Fatalf("readback: %+v", after)
	}
	n = count()
	cp := caseCheckpoint{Step: "case_solve", Repo: "repo", Branch: branch, Seat: "dev", Session: "new"}
	if err := cp.record(ctx, s, c, port.Cell{BaseSHA: merge, HeadSHA: head}); err != nil {
		t.Fatal(err)
	}
	n++
	check(false)
	t.Logf("isolated candidate=%s PRs=[1325] -> [1325 1328], blockers=%v -> %v, recovered=%d", merge, before.ScopeBlockers, after.ScopeBlockers, len(after.Recoveries))
}
