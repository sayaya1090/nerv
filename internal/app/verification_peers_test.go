package app

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func interruptedPeer(t *testing.T, s *Service, c *caseflow.Case, id, status string) PeerWork {
	t.Helper()
	ctx := t.Context()
	st := archetype.Seat{SeatID: id, ArchetypeID: archetype.BackendDev, Zone: c.Zone, EndpointProfile: "local", Delegate: "spy", AllowedNamespaces: []string{"services/**"}}
	if err := s.ProvisionSeat(ctx, st, zone.EndpointProfile{Name: "local", Zone: c.Zone, ApprovedForSecure: true}); err != nil {
		t.Fatal(err)
	}
	p := PeerWork{ID: "peer-" + id, ChildCase: "CASE-peer-" + id, Step: "uphill_consult", From: c.AssignedSeat, FromSession: c.AssignedSession, To: id, ToSession: "session-" + id, Kind: "verify", Status: "running", Request: "read only smoke"}
	g := peerGroup{svc: s, c: c}
	if _, err := g.ensureChild(ctx, p); err != nil {
		t.Fatal(err)
	}
	if err := g.moveChild(ctx, p, caseflow.CellRunning); err != nil {
		t.Fatal(err)
	}
	switch status {
	case "mismatch", "saved", "returned", "delivering", "delivered":
		p.Result = "proof-" + id
		p.Status = "returned"
		if err := g.moveChild(ctx, p, caseflow.Verified); err != nil {
			t.Fatal(err)
		}
		p.Status = status
		if status == "mismatch" {
			p.Status = "returned"
			p.Result = "wrong"
		}
		if status == "saved" {
			p.Result = ""
			p.Status = "running"
		}
	case "submitted":
		data, _ := json.Marshal(AssignmentResult{ID: "submission", Seat: p.To, Session: p.ToSession, Step: p.ID, Report: "proof-" + id})
		if _, err := s.store.AppendCase(ctx, p.ChildCase, ledger.Event{Type: ledger.AssignmentResultSubmitted, CaseID: p.ChildCase, Zone: c.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: data}); err != nil {
			t.Fatal(err)
		}
	case "write":
		p.Kind = "implement"
		p.Status = "running"
	case "remote":
		p.Node = "other"
		p.Status = "remote_pending"
	}
	if _, ok, err := g.record(ctx, p, ""); !ok || err != nil {
		t.Fatal(err)
	}
	return p
}

func TestVerificationPeerRestart(t *testing.T) {
	for _, status := range []string{"running", "cancelled-output", "submitted", "returned", "saved", "delivering", "delivered"} {
		t.Run(status, func(t *testing.T) {
			ctx := t.Context()
			s, c, r, d := restartVerification(t, func(*verificationAttempt) {})
			s.cells = &independentVerificationCells{spyCellProvider{dir: t.TempDir()}}
			d.requests = make(chan port.ConsultRequest, 12)
			design := interruptedPeer(t, s, c, "design", status)
			if status == "cancelled-output" {
				design.Revision = r.Deployment.CandidateSHA
				s.repository.Read = &checkoutProbe{head: design.Revision}
				g := peerGroup{svc: s, c: c}
				if _, ok, err := g.record(ctx, design, "running"); err != nil || !ok {
					t.Fatal(ok, err)
				}
				if err := s.RecordCaseAgentOutput(c.Zone, CaseAgentOutputEntry{CaseID: design.ChildCase, TaskID: design.ID, RunID: design.ID, SeatID: design.To, SessionID: design.ToSession, Mode: "peer", Zone: c.Zone, Status: OutputStatusFailed, RuntimeError: "context canceled", Excerpt: "context canceled"}); err != nil {
					t.Fatal(err)
				}
			}
			interruptedPeer(t, s, c, "analysis", "running")
			close(d.release)
			var wg sync.WaitGroup
			for i := range 4 {
				wg.Go(func() {
					scan := s.RecoverAgentVerifications
					if i == 0 {
						scan = s.RecoverReleaseTests
					}
					if err := scan(ctx); err != nil {
						t.Error(err)
					}
				})
			}
			wg.Wait()
			deadline := time.Now().Add(6 * time.Second)
			for {
				evs, err := s.store.ReadCase(ctx, c.ID, 0)
				if err != nil {
					t.Fatal(err)
				}
				a, err := latestVerificationAttempt(evs)
				if err != nil {
					t.Fatal(err)
				}
				peers := CasePeerWork(evs)
				if a.End != "" || time.Now().After(deadline) {
					if a.End == "" || a.Retry != 1 || len(peers) != 2 {
						rels, _ := s.ListReleases(ctx, c.Zone)
						fresh, _ := s.LoadCase(ctx, c.ID)
						release := rels[c.VerificationTarget.ReleaseID]
						plan, e := s.verificationPeers(ctx, fresh, evs, release, a)
						t.Fatalf("attempt=%+v status=%s notice=%s state=%s plan=%s wait=%v err=%v", a, release.TestSchedule[0].Status, release.TestSchedule[0].VerificationRecovery, fresh.State, plan.reason, plan.wait, e)
					}
					for _, p := range peers {
						if p.Status != "delivered" || p.A2AState != peerWorkA2AState("delivered", p.Failed) || p.Failed != (status == "submitted" && p.To == "design") {
							t.Fatalf("attempt=%+v peer=%+v", a, p)
						}
					}
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			if err := s.RecoverAgentVerifications(ctx); err != nil {
				t.Fatal(err)
			}
			counts := map[string]int{}
			proofs := 0
			for len(d.requests) > 0 {
				req := <-d.requests
				if req.DisableSandbox {
					t.Fatal("sandbox disabled")
				}
				counts[req.SessionID]++
				if req.SessionID == c.AssignedSession && strings.Contains(req.Prompt, "proof-design") {
					proofs++
				}
			}
			want, proof := 0, 1
			if status == "running" || status == "cancelled-output" {
				want, proof = 1, 0
			}
			if status == "delivered" {
				proof = 0
			}
			if counts["session-analysis"] != 1 || counts["session-design"] != want || proofs != proof || counts[c.AssignedSession] == 0 {
				t.Fatalf("calls=%v proofs=%d", counts, proofs)
			}
		})
	}
}

func TestVerificationPeerSafety(t *testing.T) {
	for _, scenario := range []string{"live", "remote", "mismatch", "write", "hold", "candidate"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := t.Context()
			s, c, r, d := restartVerification(t, func(*verificationAttempt) {})
			defer close(d.release)
			status := "running"
			if scenario == "remote" || scenario == "mismatch" || scenario == "write" {
				status = scenario
			}
			p := interruptedPeer(t, s, c, "design", status)
			switch scenario {
			case "live":
				_, finish := s.registerActiveRun(ctx, ActiveRunInfo{RunID: p.ID, TaskID: p.ID, CaseID: p.ChildCase, SeatID: p.To, SessionID: p.ToSession, Zone: c.Zone})
				defer finish()
			case "hold":
				data, _ := json.Marshal(retryUpdate{AssessmentHold: "operator hold"})
				if _, err := s.store.AppendCase(ctx, c.ID, ledger.Event{Type: ledger.CaseRetryUpdated, CaseID: c.ID, Zone: c.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "verification"}, Data: data}); err != nil {
					t.Fatal(err)
				}
			case "candidate":
				r.Deployment.CandidateSHA = strings.Repeat("b", 40)
				retryReleaseEvent(t, s, r)
			}
			for range 2 {
				if err := s.RecoverAgentVerifications(ctx); err != nil {
					t.Fatal(err)
				}
			}
			fresh, events, err := s.LoadCaseWithEvents(ctx, c.ID)
			if err != nil {
				t.Fatal(err)
			}
			a, err := latestVerificationAttempt(events)
			want := p.Status
			if scenario == "write" || scenario == "candidate" {
				want = "uncertain"
			}
			if err != nil || a.RunID != "lost" || len(d.requests) > 0 || CasePeerWork(events)[0].Status != want {
				t.Fatalf("unsafe resume %+v %v", a, err)
			}
			if (scenario == "write" || scenario == "mismatch" || scenario == "candidate") != (len(fresh.Decisions) == 1) {
				t.Fatalf("decisions %+v", fresh.Decisions)
			}
		})
	}
}
