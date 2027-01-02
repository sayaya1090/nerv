package app

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestVerificationRetryRestart(t *testing.T) {
	ctx := t.Context()
	s, c, r, d := restartVerification(t, func(*verificationAttempt) {})
	defer close(d.release)
	g := peerGroup{svc: s, c: c}
	p := interruptedPeer(t, s, c, "design", "running")
	p.CandidateSHA = r.Deployment.CandidateSHA
	p.Revision = strings.Repeat("b", 40)
	if _, ok, err := g.record(ctx, p, p.Status); err != nil || !ok {
		t.Fatal(ok, err)
	}
	for range 2 {
		if err := s.RecoverAgentVerifications(ctx); err != nil {
			t.Fatal(err)
		}
	}
	retry := func() {
		var wg sync.WaitGroup
		for range 4 {
			wg.Go(func() {
				var id string
				err := s.StartReleaseTestsWithOptions(ctx, r.ReleaseID, ReleaseTestStartOptions{MilestoneID: c.VerificationTarget.MilestoneID, Retry: true, verificationCaseID: &id})
				if err != nil || id != c.ID {
					t.Errorf("retry %q want %s: %v", id, c.ID, err)
				}
			})
		}
		wg.Wait()
	}
	retry()
	parent, _, err := s.LoadCaseWithEvents(ctx, c.ID)
	if err != nil || len(parent.Decisions) != 1 {
		t.Fatal(err, parent)
	}
	for id := range parent.Decisions {
		if err := s.ResolveDecision(ctx, c.ID, id, "retry_autonomous"); err != nil {
			t.Fatal(err)
		}
	}
	retry()
	parent, events, err := s.LoadCaseWithEvents(ctx, c.ID)
	if err != nil || len(parent.Decisions) != 1 || len(d.requests) != 0 || CasePeerWork(events)[0].Status != "uncertain" {
		t.Fatal(parent, err)
	}
}

func TestVerificationRetryActiveFailure(t *testing.T) {
	ctx := t.Context()
	s, c, r, d := restartVerification(t, func(*verificationAttempt) {})
	defer close(d.release)
	r.TestSchedule[0].Status = delivery.MilestoneFailed
	retryReleaseEvent(t, s, r)
	_, finish := s.registerActiveRun(ctx, ActiveRunInfo{RunID: "resumed", CaseID: c.ID, SeatID: c.AssignedSeat, SessionID: c.AssignedSession, Zone: c.Zone})
	defer finish()
	var id string
	err := s.StartReleaseTestsWithOptions(ctx, r.ReleaseID, ReleaseTestStartOptions{MilestoneID: c.VerificationTarget.MilestoneID, Retry: true, verificationCaseID: &id})
	if err != nil || id != c.ID || len(d.requests) != 0 {
		t.Fatal(id, err)
	}
}

func TestVerificationRetryLateReply(t *testing.T) {
	ctx := t.Context()
	s, c, r, d := restartVerification(t, func(*verificationAttempt) {})
	close(d.release)
	s.delegates = nil
	p := interruptedPeer(t, s, c, "design", "remote")
	if _, id, err := s.RunReleaseAgentVerificationMilestone(ctx, r.ReleaseID, c.VerificationTarget.MilestoneID, true); err != nil || id == c.ID {
		t.Fatal(id, err)
	}
	reply := port.RemoteReply{Parent: c.ID, ID: p.ID, Node: p.Node, Zone: c.Zone, Status: "returned", Result: "old observation"}
	for i := range 2 {
		applied, err := s.HandleRemoteHandoffReply(ctx, reply)
		if err != nil || applied != (i == 0) {
			t.Fatal(applied, err)
		}
	}
	parent, events, err := s.LoadCaseWithEvents(ctx, c.ID)
	got := CasePeerWork(events)[0]
	if err != nil || got.ResumePending || got.Result != reply.Result || len(parent.Decisions) != 0 || s.PollPendingRemoteHandoffs(ctx) != 0 {
		t.Fatal(got, err)
	}
}

func TestVerificationRetryReplacement(t *testing.T) {
	for _, mode := range []string{"force", "candidate", "failed"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			s, c, r, d := restartVerification(t, func(*verificationAttempt) {})
			close(d.release)
			s.delegates = nil
			m := r.TestSchedule[0]
			p := interruptedPeer(t, s, c, "design", "delivered")
			if mode == "candidate" {
				r.Deployment.CandidateSHA = strings.Repeat("b", 40)
				retryReleaseEvent(t, s, r)
			}
			if mode == "failed" {
				if _, _, err := s.UpdateReleaseMilestone(ctx, r.ReleaseID, m.MilestoneID, delivery.MilestoneFailed, c.AssignedSeat, "failed", ""); err != nil {
					t.Fatal(err)
				}
			}
			var id string
			opts := ReleaseTestStartOptions{MilestoneID: m.MilestoneID, Retry: true, Force: mode == "force", verificationCaseID: &id}
			if err := s.StartReleaseTestsWithOptions(ctx, r.ReleaseID, opts); err != nil {
				t.Fatal(err)
			}
			fresh, err := s.LoadCase(ctx, id)
			if err != nil || id == c.ID || fresh.AssignedSession == c.AssignedSession || fresh.VerificationTarget.CandidateSHA != r.Deployment.CandidateSHA {
				t.Fatal(id, err)
			}
			opts.Force = false
			if err := s.StartReleaseTestsWithOptions(ctx, r.ReleaseID, opts); err != nil || id != fresh.ID {
				t.Fatal(id, err)
			}
			caller := WithMCPCallerScope(ctx, MCPCallerScope{CaseID: c.ID, VerificationTarget: c.VerificationTarget})
			if _, _, err := s.UpdateReleaseMilestone(caller, r.ReleaseID, m.MilestoneID, delivery.MilestonePassed, "", "", "qa"); !errors.Is(err, ErrVerificationMilestoneScopeDenied) {
				t.Fatal(err)
			}
			g := peerGroup{svc: s, c: c}
			if _, err := g.submitResult(ctx, []byte(`{"key":"late","report":"late report"}`)); !errors.Is(err, ErrVerificationMilestoneScopeDenied) {
				t.Fatal(err)
			}
			if _, err := s.nativeCaseQuestion(c, c.AssignedSeat, c.AssignedSession, "uphill_consult", "late")("late", "which case?", nil, nil); !errors.Is(err, ErrVerificationMilestoneScopeDenied) {
				t.Fatal(err)
			}
			if _, err := s.requestTurnClarification(ctx, c.ID, c.AssignedSeat, c.AssignedSession, 0, "late clarification"); !errors.Is(err, ErrVerificationMilestoneScopeDenied) {
				t.Fatal(err)
			}
			old, events, err := s.LoadCaseWithEvents(ctx, c.ID)
			if err != nil || len(old.Decisions) != 0 || len(AssignmentResults(events)) != 0 || CasePeerWork(events)[0].Result != p.Result {
				t.Fatal(err, old)
			}
		})
	}
}

type pinnedPeerCells struct {
	spyCellProvider
	input port.Cell
}

func (p *pinnedPeerCells) CreateVerifyCell(_ context.Context, cell port.Cell) (port.Cell, error) {
	p.input = cell
	cell.Path = p.dir
	return cell, nil
}

type driftingCheckout struct {
	*checkoutProbe
	reads int
}

func (p *driftingCheckout) Head(ctx context.Context, dir string) (string, error) {
	p.reads++
	if p.reads > 1 {
		return strings.Repeat("c", 40), nil
	}
	return p.checkoutProbe.Head(ctx, dir)
}

func TestVerificationPeerPinned(t *testing.T) {
	for _, kind := range []string{"verify", "consult", "mismatch", "drift"} {
		t.Run(kind, func(t *testing.T) {
			ctx := t.Context()
			s, c, r, d := restartVerification(t, func(*verificationAttempt) {})
			close(d.release)
			cells := &pinnedPeerCells{spyCellProvider: spyCellProvider{dir: t.TempDir()}}
			s.cells = cells
			sha := r.Deployment.CandidateSHA
			probe := &checkoutProbe{head: sha}
			s.repository.Read = probe
			p := interruptedPeer(t, s, c, "design", "running")
			p.Status = "queued"
			p.Kind = kind
			if kind == "drift" {
				s.repository.Read = &driftingCheckout{checkoutProbe: probe}
				p.Kind = "verify"
			}
			if kind == "mismatch" {
				probe.head = strings.Repeat("c", 40)
				p.Kind = "verify"
			}
			p.Repo = r.TargetRepoID
			p.CandidateSHA = sha
			seats, err := s.ListSeats(ctx, c.Zone)
			if err != nil {
				t.Fatal(err)
			}
			st := seats[p.To]
			st.RepoID = p.Repo
			g := peerGroup{svc: s, c: c, ctx: ctx, owner: seats[c.AssignedSeat], session: c.AssignedSession, step: p.Step}
			if _, ok, err := g.record(ctx, p, "running"); err != nil || !ok {
				t.Fatal(ok, err)
			}
			res := g.runPeer(st, p)
			if cells.input.HeadSHA != sha || cells.input.BaseSHA != sha {
				t.Fatal(cells.input, res)
			}
			if kind == "mismatch" {
				_, events, err := s.LoadCaseWithEvents(ctx, c.ID)
				if err != nil || !CasePeerWork(events)[0].Failed || len(d.requests) != 0 {
					t.Fatal("dispatched mismatched checkout")
				}
				return
			}
			_, evs, err := s.LoadCaseWithEvents(ctx, c.ID)
			got := CasePeerWork(evs)[0]
			if kind == "drift" {
				if err != nil || !got.Failed || len(d.requests) != 1 || got.Revision != sha {
					t.Fatal("checkout changed during verification", got, res, err)
				}
				return
			}
			if err != nil || got.Failed || got.Revision != sha || got.CandidateSHA != sha || len(d.requests) != 1 {
				t.Fatal(got, res, err)
			}
			if prompt := (<-d.requests).Prompt; !strings.Contains(prompt, "검증 후보 SHA "+sha+" · 실제 입력 HEAD "+sha) {
				t.Fatal(prompt)
			}
		})
	}
}
