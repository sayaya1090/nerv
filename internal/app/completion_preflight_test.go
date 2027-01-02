package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type receiptJudge struct {
	processingJudge
	policy string
}

func (j *receiptJudge) CompletionPolicy() any { return j.policy }

type receiptCells struct {
	evidenceCells
	remote *publicationRemote
}

func (p *receiptCells) RemoteRepoSlug(context.Context, string) (string, error) {
	return "org/repo", nil
}
func (p *receiptCells) RemoteWorkHead(context.Context, string, string, string) (string, error) {
	return p.remote.head, nil
}
func (p *receiptCells) PushWorkBranch(context.Context, port.Cell, string, string) error {
	panic("unconditional push")
}
func (p *receiptCells) PushWorkBranchExpected(_ context.Context, w port.Cell, _, _, head string) error {
	if head != p.remote.head {
		return fmt.Errorf("lease changed")
	}
	p.remote.head = w.HeadSHA
	for n, pr := range p.remote.prs {
		pr.HeadSHA = w.HeadSHA
		p.remote.prs[n] = pr
	}
	p.remote.pushes++
	return nil
}
func (p *receiptCells) IsAncestor(context.Context, string, string, string) (bool, error) {
	return true, nil
}

func TestCase1551CompletionAndPublication(t *testing.T) {
	ctx := t.Context()
	s, g, r := newBranchGuardFixture(t)
	s.repository.Read = &processingPaths{RepositoryReader: s.repository.Read}
	remote := &publicationRemote{branchGuardConnector: g}
	s.WithConnectors(map[string]port.ExternalConnector{"gh": remote})
	cells := &receiptCells{evidenceCells: evidenceCells{revision: strings.Repeat("e", 40)}, remote: remote}
	s.cells = cells
	c, err := s.LoadCase(ctx, "CASE-TEST")
	if err != nil {
		t.Fatal(err)
	}
	seat := archetype.Seat{SeatID: "magi", RepoID: "repo", Zone: c.Zone}
	w := port.Cell{RepoID: "repo", Path: t.TempDir(), BaseSHA: g.mergeSHA, HeadSHA: strings.Repeat("c", 40), RepoBacked: true}
	wf := completionWorkflowContext{AutoPREnabled: true, branch: testDedicatedBranch, turn: completionTurn{seat.SeatID, "sess", "case_solve", w}}
	judge := &receiptJudge{policy: "v1"}
	judge.verdict = port.Judgment{Verdict: "complete", Reason: "verified"}
	s.WithJudges(map[zone.Zone]port.JudgmentProvider{c.Zone: judge})
	group := peerGroup{svc: s, c: c, owner: seat, session: "sess", step: "case_solve", cell: w}
	submit := func(key string) {
		t.Helper()
		if _, err := group.submitResult(ctx, []byte(fmt.Sprintf(`{"key":%q,"report":%q}`, key, "verified "+key))); err != nil {
			t.Fatal(err)
		}
	}
	steps := []CaseStep{{StepID: "integration", Title: "integration", Status: CaseStepDone, Todos: []CaseStep{{StepID: "proof", Title: "isolation", Status: CaseStepPending}}}, {StepID: "excluded", Title: "excluded", Status: CaseStepSkipped}}
	assess := func() (*casePRTarget, string, error) {
		target, _, reason, e := s.assessForDelivery(ctx, c, seat, remote, c.Goal, "report", steps, true, wf, &port.RunOutput{})
		return target, reason, e
	}
	check := func(n int) *casePRTarget {
		t.Helper()
		target, reason, e := assess()
		if e != nil || reason != "" || judge.calls != n {
			t.Fatalf("want calls=%d got %d reason=%s err=%v", n, judge.calls, reason, e)
		}
		return target
	}
	if _, reason, e := assess(); e != nil || reason != "미완료 투두: isolation" || judge.calls != 0 {
		t.Fatal(reason, e, judge.calls)
	}
	steps[0].Todos[0].Status = CaseStepDone
	submit("initial")
	// A new PR needs no existing number or link.
	fresh, err := s.preflightPublication(ctx, c, seat, w, wf.branch, remote)
	if err != nil || fresh.number != 0 {
		t.Fatal(fresh, err)
	}
	link := caseflow.CasePullRequest{Connector: "gh", Repo: remote.target, Number: 1476, HeadBranch: casePRBranchName(c.ID), BaseBranch: wf.branch, HeadSHA: strings.Repeat("d", 40), URL: "https://github.com/org/repo/pull/1476"}
	data, _ := json.Marshal(link)
	if _, err = s.store.AppendCase(ctx, c.ID, ledger.Event{Type: ledger.CasePRLinked, CaseID: c.ID, Zone: c.Zone, Data: data}); err != nil {
		t.Fatal(err)
	}
	live := port.GitHubPRDetail{HeadRef: link.HeadBranch, HeadRepo: link.Repo, BaseRef: link.BaseBranch, Number: link.Number, State: "open", HeadSHA: link.HeadSHA}
	remote.head = live.HeadSHA
	for field, change := range map[string]func(*port.GitHubPRDetail){
		"remote_head": func(p *port.GitHubPRDetail) { p.HeadSHA = w.HeadSHA },
		"head_repo":   func(p *port.GitHubPRDetail) { p.HeadRepo = "fork/repo" },
		"base_branch": func(p *port.GitHubPRDetail) { p.BaseRef = "main" },
		"parent_pr":   func(p *port.GitHubPRDetail) { p.Number++ },
	} {
		bad := live
		change(&bad)
		g.prs[link.Number] = bad
		if _, _, e := assess(); !isPublicationBlock(e) || !strings.Contains(e.Error(), field) || !strings.Contains(e.Error(), "기대=") || !strings.Contains(e.Error(), "실제=") || judge.calls != 0 {
			t.Fatal(field, e, judge.calls)
		}
	}
	g.prs[link.Number] = live
	target := check(1)
	publish := func() error {
		_, e := s.publishCasePR(ctx, c, seat, "sess", "case_solve", w, wf.branch, "report", remote, remote, target)
		return e
	}
	remote.head = strings.Repeat("f", 40)
	if e := publish(); !isPublicationBlock(e) || remote.pushes != 0 || remote.creates != 0 {
		t.Fatal(e, remote.pushes, remote.creates)
	}
	remote.head = live.HeadSHA
	g.allowPush = false
	if e := publish(); !isPublicationBlock(e) || remote.pushes != 0 {
		t.Fatal(e)
	}
	g.allowPush = true
	steps[0].UpdatedAt = "display only"
	target = check(1)
	if e := publish(); e != nil || remote.creates != 0 || remote.pushes != 1 || judge.calls != 1 {
		t.Fatalf("publication retry: %v pushes=%d creates=%d calls=%d", e, remote.pushes, remote.creates, judge.calls)
	}
	events, err := s.store.ReadCase(ctx, c.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	var audits []*completionAudit
	for _, ev := range events {
		var u retryUpdate
		if ev.Actor.ID == "completion" && json.Unmarshal(ev.Data, &u) == nil && u.Completion != nil {
			audits = append(audits, u.Completion)
		}
	}
	if len(audits) != 2 || audits[0].ID == "" || audits[1].ReusedFrom != audits[0].ID || audits[1].Basis == "" {
		t.Fatal(audits)
	}
	t.Log("blocked=0 repaired=1 publication retry additional=0 original", audits[0].ID)
	judge.policy = "v2"
	check(2)
	steps[0].Todos[0].Title = "new requirement"
	check(3)
	submit("second")
	check(4)
	stale := func(n int) {
		t.Helper()
		if _, reason, e := assess(); e != nil || reason == "" || judge.calls != n {
			t.Fatal(reason, e, judge.calls)
		}
	}
	cells.revision = strings.Repeat("1", 40)
	stale(4)
	submit("newtree")
	check(5)
	next := strings.Repeat("b", 40)
	g.mergeSHA = next
	if _, err = s.UpdateReleasePlan(ctx, r.ReleaseID, ReleasePlanPatch{CandidateSHA: &next}); err != nil {
		t.Fatal(err)
	}
	wf.turn.cell.BaseSHA = next
	group.cell = wf.turn.cell
	stale(5)
	submit("candidate")
	check(6)
	answer457(t, s, c.ID, "승인 범위", "승인 철회")
	c, err = s.LoadCase(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	group.c = c
	stale(6)
	submit("revoked")
	check(7)
	wf.AutoPREnabled = false
	g.allowPush = false
	if target := check(8); target != nil {
		t.Fatal(target)
	}
	// Providers without a stable policy identity never reuse a prior verdict.
	s.WithJudges(map[zone.Zone]port.JudgmentProvider{c.Zone: &judge.processingJudge})
	check(9)
	check(10)

	// The second caller arrives while the first judge owns this fingerprint.
	s.WithJudges(map[zone.Zone]port.JudgmentProvider{c.Zone: judge})
	judge.policy = "concurrent"
	entered, release := make(chan struct{}), make(chan struct{})
	judge.onJudge = func() { judge.onJudge = nil; close(entered); <-release }
	results := make(chan error, 2)
	run := func() {
		_, reason, err := assess()
		if err == nil && reason != "" {
			err = fmt.Errorf("unexpected block: %s", reason)
		}
		results <- err
	}
	go run()
	select {
	case <-entered:
	case err := <-results:
		t.Fatalf("judge not invoked: %v", err)
	}
	go run()
	close(release)
	for range 2 {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	if judge.calls != 11 {
		t.Fatalf("concurrent judge calls: %d", judge.calls-10)
	}
}
