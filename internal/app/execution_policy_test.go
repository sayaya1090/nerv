package app

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/sayaya1090/nerv/internal/adapter/gitrepo"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/port"
	"strings"
	"testing"
	"time"
)

func TestExecutionLegacyRecheck(t *testing.T) {
	for _, id := range []string{"1503", "1553", "1580"} {
		c := &caseflow.Case{ID: "CASE-NERV-" + id, State: caseflow.CellRunning}
		data, _ := json.Marshal(decisionResolvedPayload{DecisionID: "dec_recheck_" + id, Action: "retry_after_fix"})
		ev := []ledger.Event{{Type: ledger.DecisionResolved, Data: data}}
		p := new(Service).CaseProgress(t.Context(), c, ev)
		if p.State != "review" || p.Target != "dec_recheck_"+id || unclaimedRecheck(c, append(ev, ledger.Event{Type: ledger.CaseDispatch})) != "" {
			t.Fatal(id, p)
		}
		if p.ApplyRuntime(c, true, nil).ExecutionState != "queued" || p.ApplyRuntime(c, true, []ActiveRunInfo{{SeatID: "owner"}}).ExecutionState != "running" {
			t.Fatal(p)
		}
		c.Interrupted = true
		if executionStop(c, ev).ApplyRuntime(c, true, []ActiveRunInfo{{}}).ExecutionState != "blocked" {
			t.Fatal("stale run")
		}
		c.State = caseflow.Closed
		if p.ApplyRuntime(c, true, nil).ExecutionState != "finished" {
			t.Fatal("stale queue")
		}
	}
}

type identityChecks struct{ stepResults }

func (*identityChecks) CheckIdentity(string) string { return "sandbox" }

type proofCells struct{ stepVerifyCells }

func (*proofCells) TreeHash(context.Context, string) (string, error) { return "tree", nil }
func TestStepRunnerProof(t *testing.T) {
	svc, _, c := newTestPeerGroup(t, nil)
	seat := archetype.Seat{SeatID: c.AssignedSeat, RepoID: "nerv", Zone: c.Zone}
	source := port.Cell{RepoID: "nerv", Zone: c.Zone, HeadSHA: strings.Repeat("a", 40), BaseSHA: strings.Repeat("b", 40), RepoBacked: true}
	p := delivery.Project{RepoID: "nerv", WorkspaceID: c.WorkspaceID, Zone: c.Zone, VerificationRunners: []string{"cargo-test"}}
	r := &identityChecks{}
	r.checks = []port.RunnerResult{{RunnerID: "cargo-test", Passed: true}}
	svc.WithProjects(map[string]delivery.Project{"nerv": p}).WithExecutionEngine(&proofCells{}, r, nil)
	run := func() error { return svc.checkStepTests(t.Context(), c, seat, source, "step", "test:cargo-test") }
	errs := make(chan error, 2)
	for range 2 {
		go func() { errs <- run() }()
	}
	for range 2 {
		if e := <-errs; e != nil {
			t.Fatal(e)
		}
	}
	if r.calls != 1 {
		t.Fatal(r.calls, c.AssignedSession)
	}
	source.BaseSHA = strings.Repeat("c", 40)
	if e := run(); e != nil || r.calls != 2 {
		t.Fatal(e, r.calls)
	}
	svc.WithProjects(map[string]delivery.Project{})
	if run() == nil || r.calls != 2 {
		t.Fatal("revoked")
	}
}
func TestStepRunnerReceiptInvalidation(t *testing.T) {
	now := time.Now()
	r := stepReceipt{Key: "k", Run: "r", Passed: true}
	r.Digest = r.digest()
	data, _ := json.Marshal(r)
	ev := []ledger.Event{{Type: ledger.CaseRetryUpdated, Actor: ledger.Actor{Kind: "coordinator", ID: "step_check"}, TS: now, Data: data}}
	if reusableStep(ev, "k", now) != "r" || reusableStep(ev, "k", now.Add(time.Hour)) != "" || reusableStep(append(ev, ledger.Event{Type: ledger.DecisionResolved}), "k", now) != "" {
		t.Fatal("expiry")
	}
	r.Run = "changed"
	ev[0].Data, _ = json.Marshal(r)
	if reusableStep(ev, "k", now) != "" {
		t.Fatal("tamper")
	}
}

type delayedPublication struct {
	fakePRConnector
	after func()
}

func (p *delayedPublication) CreatePullRequest(ctx context.Context, req port.CreatePRRequest) (port.CreatedPR, error) {
	created, e := p.fakePRConnector.CreatePullRequest(ctx, req)
	p.after()
	return created, e
}
func TestExecutionDelayedPublication(t *testing.T) {
	s, _, c := newTestPeerGroup(t, nil)
	ctx := t.Context()
	s.repository = gitrepo.Local()
	s.cells = &fakePRCellProvider{slug: "org/repo"}
	conn := &delayedPublication{fakePRConnector: fakePRConnector{name: "gh", target: "org/repo", autoPR: true, allowPush: true, token: "fake"}}
	conn.after = func() {
		for _, seat := range []string{"other", c.AssignedSeat} {
			data, _ := json.Marshal(caseAssignedPayload{AssignedSeat: seat, AssignedSession: c.AssignedSession})
			if _, e := s.store.AppendCase(ctx, c.ID, ledger.Event{Type: ledger.CaseAssigned, CaseID: c.ID, Zone: c.Zone, Data: data}); e != nil {
				t.Fatal(e)
			}
		}
	}
	pr, err := s.deliverCasePR(ctx, c, archetype.Seat{SeatID: c.AssignedSeat, Zone: c.Zone, RepoID: "nerv"}, c.AssignedSession, "case_solve", port.Cell{RepoBacked: true, RepoID: "nerv", HeadSHA: strings.Repeat("b", 40)}, "main", "ok", conn, conn)
	if !errors.Is(err, errResumeChanged) || pr.Number != 123 {
		t.Fatalf("late result: %+v %v", pr, err)
	}
	_, events, err := s.LoadCaseWithEvents(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		if e.Type == ledger.CasePRLinked {
			t.Fatal("stale link")
		}
	}
}
