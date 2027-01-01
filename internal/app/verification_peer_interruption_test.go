package app

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/work"
)

func TestRetroPeerInterrupted(t *testing.T) {
	for _, scenario := range []string{"write", "changed", "published", "completed", "saved", "delivered", "live", "readonly-changed", "exhausted"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := t.Context()
			s, c, r, d := restartMilestone(t, "post-release-retro", func(a *verificationAttempt) {
				if scenario == "exhausted" {
					a.Retry = maxVerificationResumes
				}
			})
			defer close(d.release)
			state := "running"
			if scenario == "saved" || scenario == "delivered" {
				state = scenario
			}
			p := interruptedPeer(t, s, c, "editor", state)
			p.Kind = "implement"
			p.Revision = r.Deployment.CandidateSHA
			if scenario == "changed" || scenario == "readonly-changed" {
				p.Revision = strings.Repeat("e", 40)
			}
			if scenario == "readonly-changed" || scenario == "completed" || scenario == "published" || scenario == "exhausted" {
				p.Kind = "verify"
			}
			g := peerGroup{svc: s, c: c}
			if _, ok, err := g.record(ctx, p, p.Status); err != nil || !ok {
				t.Fatal(ok, err)
			}
			out := CaseAgentOutputEntry{CaseID: p.ChildCase, TaskID: p.ID, RunID: p.ID, SeatID: p.To, SessionID: p.ToSession, Mode: "peer", Zone: c.Zone, Status: OutputStatusFailed, RuntimeError: "context canceled", Excerpt: "do not log this"}
			why := "context canceled"
			switch scenario {
			case "changed", "readonly-changed":
				why = "후보 SHA 불일치"
			case "exhausted":
				why = "재시도 소진"
			case "completed":
				out.Status = OutputStatusCompleted
				out.RuntimeError = ""
				why = "완료 출력"
			case "published":
				out.Artifacts = []work.Artifact{{URI: "hub://retro", Version: 1}}
				why = "산출물"
			case "saved":
				why = "저장 회신"
			case "live", "delivered":
				// Preserve the actual owner or an already delivered handoff.
				owner := p.ChildCase
				if scenario == "delivered" {
					owner = c.ID
				}
				_, finish := s.registerActiveRun(ctx, ActiveRunInfo{RunID: p.ID, TaskID: p.ID, CaseID: owner, SeatID: p.To, SessionID: p.ToSession, Zone: c.Zone})
				defer finish()
			}
			if err := s.RecordCaseAgentOutput(c.Zone, out); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err := s.RecoverAgentVerifications(ctx); err != nil {
					t.Fatal(err)
				}
			}
			parent, evs, err := s.LoadCaseWithEvents(ctx, c.ID)
			if err != nil {
				t.Fatal(err)
			}
			child, err := s.LoadCase(ctx, p.ChildCase)
			if err != nil {
				t.Fatal(err)
			}
			peers := CasePeerWork(evs)
			if len(peers) != 1 {
				t.Fatal(peers)
			}
			got := peers[0]
			if scenario == "delivered" {
				if got.Status != "delivered" || child.State != caseflow.Verified {
					t.Fatal(got, child.State)
				}
				return
			}
			if len(d.requests) != 0 {
				t.Fatal("unexpected delegate invocation")
			}
			if scenario == "live" {
				if got.Status != "running" || child.State != caseflow.CellRunning || len(parent.Decisions) != 0 {
					t.Fatal(got, child.State)
				}
				return
			}
			if got.Status != "uncertain" || !got.Failed || len(parent.Decisions) != 1 {
				t.Fatal(got, parent.Decisions)
			}
			if scenario == "saved" {
				if child.State != caseflow.Verified || child.HandoffResult == nil || got.Result != child.HandoffResult.Text {
					t.Fatal("lost reply")
				}
			} else if child.State != caseflow.AtRisk || child.HandoffResult != nil {
				t.Fatal(child.State)
			}
			rels, err := s.ListReleases(ctx, c.Zone)
			if err != nil {
				t.Fatal(err)
			}
			m := rels[r.ReleaseID].TestSchedule[0]
			if m.Status != delivery.MilestoneFailed || m.VerifiedSHA != "" {
				t.Fatal(m)
			}
			for id, card := range parent.Decisions {
				if !strings.Contains(card.BlockingImpact, why) || strings.Contains(card.BlockingImpact, out.Excerpt) || !hasDecisionOption(card, "hold") || !hasDecisionOption(card, "retry_autonomous") {
					t.Fatal(card)
				}
				if err := s.ResolveDecision(ctx, c.ID, id, "hold"); err != nil {
					t.Fatal(err)
				}
			}
			if err := s.RecoverAgentVerifications(ctx); err != nil {
				t.Fatal(err)
			}
			parent, evs, err = s.LoadCaseWithEvents(ctx, c.ID)
			if err != nil || operatorHold(parent, evs) == "" || len(d.requests) > 0 || len(parent.Decisions) != 1 {
				t.Fatal("takeover did not hold", err)
			}
		})
	}
}

func TestRetroPeerRetryKey(t *testing.T) {
	ctx := t.Context()
	s, c, _, d := restartMilestone(t, "post-release-retro", func(*verificationAttempt) {})
	defer close(d.release)
	p := interruptedPeer(t, s, c, "editor", "write")
	seats, err := s.caseSeats(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	g := peerGroup{svc: s, c: c, step: p.Step, owner: seats[p.From], session: p.FromSession, ctx: ctx}
	p.ID = fmt.Sprintf("peer-%x", sha256.Sum256([]byte(strings.Join([]string{c.ID, p.Step, p.From, p.FromSession, "retro"}, "\x00"))))[:37]
	p.ChildCase = "CASE-" + p.ID
	p.Status, p.Failed = "uncertain", true
	if _, ok, err := g.record(ctx, p, ""); err != nil || !ok {
		t.Fatal(ok, err)
	}
	_, err = g.tool(ctx, "request_work", []byte(`{"seat":"editor","request":"publish retro","kind":"implement","key":"retro"}`))
	if err == nil || !strings.Contains(err.Error(), "같은 키") || g.pending != 0 || len(d.requests) != 0 {
		t.Fatal("repeat request", err)
	}
}
