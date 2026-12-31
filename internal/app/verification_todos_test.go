package app

import (
	"testing"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
)

func TestVerificationTodoSettlement(t *testing.T) {
	for _, other := range []bool{false, true} {
		ctx := t.Context()
		s, _, c := runningSoakCase(t, true)
		steps := []CaseStep{{Title: "Observe", Status: CaseStepPending}}
		if other {
			steps = append(steps, CaseStep{Title: "독립 복구", Completion: "go-test", Status: CaseStepPending})
		}
		if _, err := s.SaveCaseSteps(c.ID, c.Zone, steps); err != nil {
			t.Fatal(err)
		}
		bound := WithMCPCallerScope(ctx, MCPCallerScope{Role: "operator", CaseID: c.ID, VerificationTarget: c.VerificationTarget})
		checks := []delivery.ChecklistItem{{ID: "observe", Label: "Observe", Checked: true}}
		r, _, err := s.UpdateReleaseMilestoneWithMeta(bound, c.VerificationTarget.ReleaseID, c.VerificationTarget.MilestoneID, delivery.MilestonePassed, "", "", "agent:"+c.AssignedSeat, &MilestoneMetaPatch{Checklist: &checks, AddComment: "검증 기록"}, delivery.TestEvidence{Name: "smoke-run", Value: "run-1"})
		if err != nil {
			t.Fatal(err)
		}
		if err = s.finalizeVerificationCase(ctx, r, r.TestSchedule[0]); err != nil {
			t.Fatal(err)
		}
		fresh, err := s.LoadCase(ctx, c.ID)
		if err != nil {
			t.Fatal(err)
		}
		saved := s.ListCaseSteps(c.ID, c.Zone, c.Zone)
		if saved[0].Status != CaseStepDone || saved[0].Detail == "" || (fresh.State == caseflow.Verified) == other || s.GetCaseArchive(c.ID, c.Zone, c.Zone).Archived == other {
			t.Fatalf("state=%s steps=%+v", fresh.State, saved)
		}
		if other && (saved[1].Status != CaseStepPending || len(s.readCaseOutputEntries(c.Zone, c.ID)) != 1) {
			t.Fatalf("independent check lost: %+v", saved)
		}
	}
}
