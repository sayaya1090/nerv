package app

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/port"
)

func waitingVerification(t *testing.T, ids []string, reason string) (*Service, *caseflow.Case, delivery.Release, *recoveryDelegate) {
	t.Helper()
	s, c, r, d := restartVerification(t, func(a *verificationAttempt) { a.End = "returned" })
	for _, id := range []string{"first", "second"} {
		r.TestSchedule = append(r.TestSchedule, delivery.TestMilestone{MilestoneID: id, StageID: r.TestSchedule[0].StageID, Mode: delivery.MilestoneModeManual, Status: delivery.MilestonePending})
	}
	retryReleaseEvent(t, s, r)
	ctx := WithMCPCallerScope(t.Context(), MCPCallerScope{Role: "operator", CaseID: c.ID, VerificationTarget: c.VerificationTarget})
	args, _ := json.Marshal(map[string]any{"release_id": r.ReleaseID, "milestone_id": r.TestSchedule[0].MilestoneID, "status": "blocked", "prerequisite_ids": ids, "needed_evidence": reason, "checklist": []delivery.ChecklistItem{{ID: "observe", Label: "Observe", Checked: true}}, "evidence_name": "smoke-run", "evidence_value": "run-1"})
	for range 2 {
		if _, err := s.mcpReleaseUpdateMilestone(ctx, archetype.Seat{SeatID: c.AssignedSeat, Zone: c.Zone}, args); err != nil {
			t.Fatal(err)
		}
	}
	rels, err := s.ListReleases(ctx, c.Zone)
	if err != nil {
		t.Fatal(err)
	}
	return s, c, rels[r.ReleaseID], d
}

func TestVerificationWait(t *testing.T) {
	for _, scenario := range []string{"transition", "missed", "operator", "evidence", "mixed", "candidate", "scope", "approval", "stale", "permission"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := t.Context()
			ids := []string{"first", "second"}
			reason := ""
			if scenario == "evidence" {
				ids = nil
			}
			if scenario == "mixed" || scenario == "evidence" {
				reason = "original trace"
			}
			s, c, r, d := waitingVerification(t, ids, reason)
			defer func() {
				close(d.release)
				deadline := time.Now().Add(5 * time.Second)
				for {
					events, err := s.store.ReadCase(ctx, c.ID, 0)
					if err != nil {
						t.Error(err)
						return
					}
					a, err := latestVerificationAttempt(events)
					if err != nil || time.Now().After(deadline) {
						t.Errorf("unfinished %+v %v", a, err)
						return
					}
					if a.End != "" {
						return
					}
					time.Sleep(10 * time.Millisecond)
				}
			}()
			m := r.TestSchedule[0]
			if m.Status != delivery.MilestoneBlocked || m.VerificationHold == nil || len(m.Evidence) != 1 {
				t.Fatal(m)
			}
			if scenario == "transition" {
				for _, id := range ids {
					if _, _, err := s.UpdateReleaseMilestone(ctx, r.ReleaseID, id, delivery.MilestonePassed, "", "", "operator"); err != nil {
						t.Fatal(err)
					}
					if id == "first" {
						if err := s.RecoverAgentVerifications(ctx); err != nil {
							t.Fatal(err)
						}
						events, _ := s.store.ReadCase(ctx, c.ID, 0)
						a, _ := latestVerificationAttempt(events)
						if a.Retry != 0 {
							t.Fatal("early resume")
						}
					}
				}
			} else {
				for i := 1; i <= 2; i++ {
					r.TestSchedule[i].VerifiedSHA = r.Deployment.CandidateSHA
					r.TestSchedule[i].Status = delivery.MilestonePassed
				}
				switch scenario {
				case "operator", "approval":
					data, _ := json.Marshal(retryUpdate{AssessmentHold: "operator hold"})
					typ := ledger.CaseRetryUpdated
					if scenario == "approval" {
						typ = ledger.DecisionRequested
						data, _ = json.Marshal(caseflow.DecisionItem{CaseID: c.ID, Zone: c.Zone, DecisionID: "dec_approval", BlockingCase: true, Kind: caseflow.KindAgentClarify, Headline: "confirm", TriedAndEvidence: []string{"trace"}, Options: []caseflow.DecisionOption{{OptionID: "approve", Label: "approve"}}})
					}
					if _, err := s.store.AppendCase(ctx, c.ID, ledger.Event{Type: typ, CaseID: c.ID, Zone: c.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: data}); err != nil {
						t.Fatal(err)
					}
					if scenario == "approval" {
						fresh, err := s.LoadCase(ctx, c.ID)
						if err != nil || !hasUnresolvedBlockingDecision(fresh) {
							t.Fatal("missing decision", err)
						}
					}
				case "candidate":
					r.Deployment.CandidateSHA = strings.Repeat("b", 40)
				case "scope":
					r.TestSchedule[0].Checklist[0].Label = "changed"
				case "stale":
					r.TestSchedule[1].VerifiedSHA = strings.Repeat("b", 40)
				case "permission":
					r.TestSchedule[0].OwnerSeat = "other"
				}
				retryReleaseEvent(t, s, r)
				if scenario == "missed" {
					restarted := NewService(s.store, nil)
					restarted.stateRoot = s.stateRoot
					restarted.WithExecutionEngine(&spyCellProvider{dir: t.TempDir()}, nil, map[string]port.DelegateAdapter{"spy": d})
					s = restarted
				}
				if err := s.RecoverAgentVerifications(ctx); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "transition" || scenario == "missed" {
				select {
				case req := <-d.requests:
					if req.SessionID != c.AssignedSession || req.DisableSandbox || !strings.Contains(req.Prompt, "second") {
						t.Fatal(req.Prompt)
					}
				case <-time.After(4 * time.Second):
					t.Fatal("no resume")
				}
			}
			if scenario == "transition" {
				if _, _, err := s.UpdateReleaseMilestone(ctx, r.ReleaseID, "second", delivery.MilestonePassed, "", "", "operator"); err != nil {
					t.Fatal(err)
				}
			}
			for range 2 {
				if err := s.RecoverReleaseTests(ctx); err != nil {
					t.Fatal(err)
				}
			}
			events, _ := s.store.ReadCase(ctx, c.ID, 0)
			a, _ := latestVerificationAttempt(events)
			want := 0
			if scenario == "transition" || scenario == "missed" {
				want = 1
			}
			rels, err := s.ListReleases(ctx, c.Zone)
			if err != nil {
				t.Fatal(err)
			}
			latest := rels[r.ReleaseID].TestSchedule[0]
			if a.Retry != want || len(d.requests) != 0 || latest.Status == delivery.MilestonePassed || latest.VerificationCaseID != c.ID || len(latest.Evidence) != 1 {
				t.Fatalf("unexpected resume %+v %+v", a, latest)
			}
		})
	}
}

func TestVerificationWaitFinalVerdict(t *testing.T) {
	ctx := t.Context()
	s, c, r, d := waitingVerification(t, []string{"first"}, "")
	if _, err := s.SaveCaseSteps(c.ID, c.Zone, []CaseStep{{Title: "Observe", Status: CaseStepPending}}); err != nil {
		t.Fatal(err)
	}
	bound := WithMCPCallerScope(ctx, MCPCallerScope{Role: "operator", CaseID: c.ID, VerificationTarget: c.VerificationTarget})
	submit := func() error {
		_, _, err := s.UpdateReleaseMilestoneWithMeta(bound, r.ReleaseID, r.TestSchedule[0].MilestoneID, delivery.MilestonePassed, "", "", "agent:"+c.AssignedSeat, &MilestoneMetaPatch{AddComment: "checked predecessor"}, delivery.TestEvidence{Name: "final", Value: "run-2"})
		return err
	}
	if submit() == nil {
		t.Fatal("early pass")
	}
	if _, _, err := s.UpdateReleaseMilestone(ctx, r.ReleaseID, "first", delivery.MilestonePassed, "", "", "operator"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-d.requests:
	case <-time.After(5 * time.Second):
		t.Fatal("no resume")
	}
	if _, _, err := s.UpdateReleaseMilestoneWithMeta(bound, r.ReleaseID, r.TestSchedule[0].MilestoneID, delivery.MilestonePassed, "", "", "agent:"+c.AssignedSeat, &MilestoneMetaPatch{AddComment: "looks good"}); err == nil {
		t.Fatal("report without evidence passed")
	}
	if err := submit(); err != nil {
		t.Fatal(err)
	}
	close(d.release)
	deadline := time.Now().Add(4 * time.Second)
	for {
		fresh, events, err := s.LoadCaseWithEvents(ctx, c.ID)
		if err != nil {
			t.Fatal(err)
		}
		a, err := latestVerificationAttempt(events)
		if err != nil {
			t.Fatal(err)
		}
		if a.End != "" {
			if a.Retry != 1 || fresh.State != caseflow.Verified || !s.GetCaseArchive(c.ID, c.Zone, c.Zone).Archived || remainingVerificationTodos(s.ListCaseSteps(c.ID, c.Zone, c.Zone)) != 0 {
				t.Fatalf("completion lost: %s %+v", fresh.State, a)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("not finished")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := s.RecoverAgentVerifications(ctx); err != nil {
		t.Fatal(err)
	}
	rels, err := s.ListReleases(ctx, c.Zone)
	if err != nil {
		t.Fatal(err)
	}
	m := rels[r.ReleaseID].TestSchedule[0]
	if m.Status != delivery.MilestonePassed || m.VerificationHold != nil || len(m.Evidence) != 2 || len(d.requests) != 0 {
		t.Fatal(m)
	}
}
