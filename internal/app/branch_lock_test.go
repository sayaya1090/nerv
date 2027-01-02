package app

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/port"
)

func Test1604BranchProcessExit(t *testing.T) {
	key := branchKey("Org/Repo", "nerv/case-test")
	if root := os.Getenv("NERV_TEST_1604_CHILD"); root != "" {
		s := &Service{stateRoot: root}
		release, e := s.lockBranches(t.Context(), key)
		if e != nil {
			t.Fatal(e)
		}
		defer release()
		if _, e = os.Stdout.WriteString("ready\n"); e != nil {
			t.Fatal(e)
		}
		time.Sleep(20 * time.Second)
		return
	}
	root := t.TempDir()
	s := &Service{stateRoot: root}
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^Test1604BranchProcessExit$")
	cmd.Env = append(os.Environ(), "NERV_TEST_1604_CHILD="+root)
	out, e := cmd.StdoutPipe()
	if e != nil {
		t.Fatal(e)
	}
	if e = cmd.Start(); e != nil {
		t.Fatal(e)
	}
	defer func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	if line, e := bufio.NewReader(out).ReadString('\n'); e != nil || line != "ready\n" {
		t.Fatal(line, e)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if _, e = s.lockBranches(ctx, branchKey("org/repo", "nerv/case-test"), "aaa"); !errors.Is(e, context.DeadlineExceeded) {
		t.Fatal(e)
	}
	unrelated, e := s.lockBranches(t.Context(), "aaa", branchKey("org/repo", "nerv/other"))
	if e != nil {
		t.Fatal(e)
	}
	unrelated()
	if e = cmd.Process.Kill(); e != nil {
		t.Fatal(e)
	}
	_ = cmd.Wait()
	release, e := s.lockBranches(t.Context(), key, key)
	if e != nil {
		t.Fatal(e)
	}
	release()
}

type lostPush1604 struct{ *receiptCells }

func (p *lostPush1604) PushWorkBranchExpected(ctx context.Context, w port.Cell, branch, token, expected string) error {
	if e := p.receiptCells.PushWorkBranchExpected(ctx, w, branch, token, expected); e != nil {
		return e
	}
	return errors.New("reply lost")
}

func Test1604ConcurrentPublish(t *testing.T) {
	ctx := t.Context()
	s, g, _ := newBranchGuardFixture(t)
	remote := &publicationRemote{branchGuardConnector: g}
	s.WithConnectors(map[string]port.ExternalConnector{"gh": remote})
	s.cells = &lostPush1604{&receiptCells{remote: remote}}
	c, e := s.LoadCase(ctx, "CASE-TEST")
	if e != nil {
		t.Fatal(e)
	}
	seat := archetype.Seat{SeatID: "magi", RepoID: "repo", Zone: c.Zone}
	w := port.Cell{RepoID: "repo", Path: t.TempDir(), BaseSHA: g.mergeSHA, HeadSHA: strings.Repeat("c", 40), RepoBacked: true}
	target, e := s.preflightPublication(ctx, c, seat, w, testDedicatedBranch, remote)
	if e != nil {
		t.Fatal(e)
	}
	gate, e := s.lockBranches(ctx, branchKey(remote.target, casePRBranchName(c.ID)))
	if e != nil {
		t.Fatal(e)
	}
	defer gate()
	results := make(chan error, 2)
	for range 2 {
		go func() {
			_, e := s.publishCasePR(ctx, c, seat, "sess", "case_solve", w, testDedicatedBranch, "report", remote, remote, target)
			results <- e
		}()
	}
	select {
	case err := <-results:
		t.Fatal("writer bypassed lock", err)
	case <-time.After(120 * time.Millisecond):
	}
	gate()
	a, b := <-results, <-results
	if (a == nil) == (b == nil) || remote.pushes != 1 || remote.creates != 1 || remote.head != w.HeadSHA {
		t.Fatal(a, b, remote.pushes, remote.creates)
	}
}

type mergeRemote1604 struct {
	*branchGuardConnector
	loseAck bool
}

func (m *mergeRemote1604) GetLivePullRequestSummary(ctx context.Context, n int) (port.GitHubPRDetail, error) {
	return m.GetPullRequestDetail(ctx, n)
}
func (m *mergeRemote1604) CompareRefs(_ context.Context, tip, ancestor string) (port.GitHubCompareResult, error) {
	if ancestor == strings.Repeat("a", 40) {
		return port.GitHubCompareResult{Status: "behind", BehindBy: 1}, nil
	}
	return port.GitHubCompareResult{Status: "diverged", AheadBy: 1}, nil
}
func (m *mergeRemote1604) MergePullRequest(ctx context.Context, n int, r port.GitHubPRMergeRequest) (port.GitHubPRMergeResult, error) {
	if r.SHA != m.prs[n].HeadSHA {
		return port.GitHubPRMergeResult{}, errors.New("invalid expected SHA")
	}
	m.mergeSHA = strings.Repeat("e", 40)
	res, e := m.branchGuardConnector.MergePullRequest(ctx, n, r)
	if m.loseAck {
		return port.GitHubPRMergeResult{}, errors.New("connection lost")
	}
	return res, e
}

func Test1604ConcurrentMerge(t *testing.T) {
	ctx := t.Context()
	s, g, r := newBranchGuardFixture(t, 2)
	other, e := s.OpenCase(ctx, "CASE-OTHER", "second change", r.Zone, 45, 2)
	if e != nil {
		t.Fatal(e)
	}
	link := caseflow.CasePullRequest{Connector: "gh", Repo: g.target, Number: 3, HeadSHA: strings.Repeat("b", 40), HeadBranch: casePRBranchName(other.ID), BaseBranch: testDedicatedBranch}
	data, _ := json.Marshal(link)
	if _, e = s.store.AppendCase(ctx, other.ID, ledger.Event{Type: ledger.CasePRLinked, CaseID: other.ID, Zone: r.Zone, Data: data}); e != nil {
		t.Fatal(e)
	}
	if _, e = s.UpdateReleasePlan(ctx, r.ReleaseID, ReleasePlanPatch{HasCases: true, IncludedCases: []string{"CASE-TEST", other.ID}}); e != nil {
		t.Fatal(e)
	}
	g.prs[3] = port.GitHubPRDetail{Number: 3, HeadRepo: g.target, HeadRef: link.HeadBranch, BaseRef: link.BaseBranch, HeadSHA: link.HeadSHA, State: "open"}
	remote := &mergeRemote1604{g, true}
	s.WithConnectors(map[string]port.ExternalConnector{"gh": remote})
	for n, pr := range g.prs {
		pr.BaseRef = testDedicatedBranch
		pr.BaseSHA = g.mergeSHA
		g.prs[n] = pr
	}
	results := make(chan error, 2)
	for n, expected := range map[int]string{2: strings.Repeat("d", 40), 3: link.HeadSHA} {
		go func() {
			_, e := s.MergeReleasePRs(ctx, r.ReleaseID, MergeReleasePRsRequest{automatic: true, PRNumber: n, ExpectedHeadSHA: expected, SkipTestDispatch: true})
			results <- e
		}()
	}
	a, b := <-results, <-results
	if (a == nil) == (b == nil) || !errors.Is(errors.Join(a, b), errReleaseMoved) || len(g.mergedLog) != 1 {
		t.Fatal(a, b, g.mergedLog)
	}
	plans, e := s.ListReleases(ctx, r.Zone)
	if e != nil || plans[r.ReleaseID].Deployment.CandidateSHA != g.mergeSHA {
		t.Fatal(e, plans)
	}
}

func Test1604StaleCI(t *testing.T) {
	s, g, r := newBranchGuardFixture(t, 2)
	pr := g.prs[2]
	pr.BaseSHA = g.mergeSHA
	g.prs[2] = pr
	g.ciChecks = map[string][]delivery.CIWorkflowCheck{pr.HeadSHA: {{CommitSHA: strings.Repeat("f", 40), Status: delivery.CIStatusPassed}}}
	s.WithConnectors(map[string]port.ExternalConnector{"gh": &mergeRemote1604{g, false}})
	_, e := s.MergeReleasePRs(t.Context(), r.ReleaseID, MergeReleasePRsRequest{automatic: true, requireCI: true, PRNumber: 2, SkipTestDispatch: true})
	if e == nil || len(g.mergedLog) != 0 {
		t.Fatal(e, g.mergedLog)
	}
}

func Test1604RestartAfterMerge(t *testing.T) {
	ctx := t.Context()
	s, g, r := newBranchGuardFixture(t, 2)
	pr := g.prs[2]
	link := caseflow.CasePullRequest{Connector: "gh", Repo: g.target, Number: 2, HeadSHA: pr.HeadSHA, HeadBranch: pr.HeadRef, BaseBranch: pr.BaseRef}
	data, _ := json.Marshal(link)
	if _, e := s.store.AppendCase(ctx, "CASE-TEST", ledger.Event{Type: ledger.CasePRLinked, CaseID: "CASE-TEST", Zone: r.Zone, Data: data}); e != nil {
		t.Fatal(e)
	}
	g.mergeSHA = strings.Repeat("e", 40)
	pr.Merged = true
	pr.MergeSHA = g.mergeSHA
	pr.State = "closed"
	g.prs[2] = pr
	for range 2 {
		restarted := NewService(s.store, nil).WithConnectors(map[string]port.ExternalConnector{"gh": g})
		result := restarted.AutoMergeReleasePRs(ctx, r.ReleaseID, "squash", "test")
		c, e := restarted.LoadCase(ctx, "CASE-TEST")
		if e != nil || result.CandidateSHA != g.mergeSHA || len(g.mergedLog) != 0 || c.PullRequests[0].MergeSHA != g.mergeSHA {
			t.Fatal(result, e, c.PullRequests)
		}
	}
}

func Test1604RevalidationOutsideLock(t *testing.T) {
	ctx := t.Context()
	s, g, r := newBranchGuardFixture(t, 2)
	pr := g.prs[2]
	pr.BaseSHA = strings.Repeat("f", 40)
	g.prs[2] = pr
	s.WithConnectors(map[string]port.ExternalConnector{"gh": &mergeRemote1604{g, false}})
	calls := 0
	resolve := func(ctx context.Context, id string, pr delivery.ReleasePRStatus) ConflictResolvingPR {
		calls++
		if !strings.Contains(pr.ReintegrationReason, r.Deployment.CandidateSHA) || !strings.Contains(pr.ReintegrationReason, g.prs[2].BaseSHA) {
			t.Fatal(pr)
		}
		wait, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		unlock, e := s.lockBranches(wait, s.candidateKey(ctx, r))
		if e != nil {
			t.Fatal(e)
		}
		unlock()
		return ConflictResolvingPR{Status: ConflictResolveDelegated}
	}
	for range MaxAutoConflictResolveRetries + 1 {
		s.AutoMergeReleasePRsWithOptions(ctx, r.ReleaseID, "squash", "test", AutoMergeOptions{OnConflictResolve: resolve})
	}
	c, e := s.LoadCase(ctx, "CASE-TEST")
	if e != nil || len(c.Decisions) != 1 {
		t.Fatal(e, c.Decisions)
	}
	for _, d := range c.Decisions {
		if !strings.Contains(d.BlockingImpact, pr.BaseSHA) || !strings.Contains(d.BlockingImpact, r.Deployment.CandidateSHA) {
			t.Fatal(d)
		}
	}
	if calls != MaxAutoConflictResolveRetries || len(g.mergedLog) != 0 {
		t.Fatal(calls, g.mergedLog)
	}
}
