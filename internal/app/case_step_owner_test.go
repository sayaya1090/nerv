package app

import (
	"context"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func provisionStepOwner(t *testing.T, s *Service, id string) {
	t.Helper()
	seats, err := s.ListSeats(t.Context(), zone.Secure)
	if err != nil {
		t.Fatal(err)
	}
	seat := seats["magi"]
	seat.SeatID = id
	// Model existing registered seats without creating file-based dossiers.
	original := s.dossiers
	defer func() { s.dossiers = original }()
	s.dossiers = nil
	ep, err := s.resolveSeatEndpoint(seat.Zone, seat.EndpointProfile)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ProvisionSeat(t.Context(), seat, *ep); err != nil {
		t.Fatal(err)
	}
}

func TestCaseStepOwnerStorage(t *testing.T) {
	s, _ := setupCheckpointTestEnv(t, &reportOnlyDelegate{}, nil)
	const id = "CASE-OWNER"
	for _, owner := range []string{"UI/UX", "코어 시스템", "Release QA", "UI-UX"} {
		provisionStepOwner(t, s, owner)
		steps := ExtractAgentTodoSteps(`{"steps":[{"title":"verify","assigned_seat":"` + owner + `","status":"pending"}]}`)
		if len(steps) != 1 || steps[0].AssignedSeat != owner {
			t.Errorf("parsed %q: %+v", owner, steps)
		}
		if _, err := s.SaveCaseSteps(id, zone.Secure, []CaseStep{{StepID: "verify", Title: "verify", AssignedSeat: owner, AssignedSession: "sess-1"}}); err != nil {
			t.Fatal(err)
		}
		got := s.ListCaseSteps(id, zone.Secure, zone.Secure)
		if len(got) != 1 || got[0].AssignedSeat != owner || got[0].AssignedSession != "sess-1" {
			t.Errorf("stored %q: %+v", owner, got)
		}
	}
	for _, tc := range []struct {
		owner, session string
		z              zone.Zone
	}{
		{"missing", "sess-1", zone.Secure}, {"../bad", "sess-1", zone.Secure}, {"UI/UX", "sess-1", zone.Open}, {"UI/UX", "bad/session", zone.Secure},
	} {
		if _, err := s.SaveCaseSteps(id, tc.z, []CaseStep{{Title: "invalid", AssignedSeat: tc.owner, AssignedSession: tc.session}}); err == nil {
			t.Errorf("accepted %+v", tc)
		}
	}
}

func TestCaseStepOwnerExecution(t *testing.T) {
	for _, tc := range []struct {
		name, owner, text string
		err               error
	}{
		{"completed", "UI/UX", "구현 완료", nil}, {"legacy", "", "구현 완료", nil}, {"auth", "UI/UX", "⚠ Authentication expired. Please log back in.", nil}, {"cancelled", "UI/UX", "partial", context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const id = "CASE-EXEC-OWNER"
			calls := 0
			del := &stoppedCaseDelegate{text: tc.text, err: tc.err, edit: true, beforeReturn: func() error {
				calls++
				if calls > 1 {
					t.Fatal("repeated execution")
				}
				return nil
			}}
			s, _ := setupCheckpointTestEnv(t, del, &strictWorktreeJudge{})
			provisionStepOwner(t, s, "UI/UX")
			if _, err := s.OpenCaseWithOptions(t.Context(), OpenCaseOptions{ID: id, Goal: "구현", AssignedSeat: "UI/UX", AssignedSession: "sess-1", Zone: zone.Secure, MaxMinutes: 30, MaxCostUSD: 1}); err != nil {
				t.Fatal(err)
			}
			if _, err := s.SaveCaseSteps(id, zone.Secure, []CaseStep{{StepID: "build", Title: "구현", Completion: "change", AssignedSeat: tc.owner, AssignedSession: "sess-1"}}); err != nil {
				t.Fatal(err)
			}
			result, err := s.SolveCaseAutonomously(t.Context(), AutonomousSolveRequest{CaseID: id, SeatID: "UI/UX", SessionID: "sess-1", TargetBranch: "main"})
			steps := s.ListCaseSteps(id, zone.Secure, zone.Secure)
			if calls != 1 || len(steps) != 1 || steps[0].AssignedSeat != "UI/UX" || steps[0].AssignedSession != "sess-1" {
				t.Fatalf("calls=%d steps=%+v err=%v", calls, steps, err)
			}
			if tc.name == "completed" || tc.name == "legacy" {
				if err != nil || result.ResultingHillState != caseflow.Verified || steps[0].Status != CaseStepDone {
					t.Fatalf("result=%+v steps=%+v err=%v", result, steps, err)
				}
			} else {
				if err == nil || result.ResultingHillState != caseflow.BlockedOnDecision {
					t.Fatalf("result=%+v err=%v", result, err)
				}
				cp, _, readErr := s.pendingCaseCheckpoint(t.Context(), id)
				if readErr != nil || cp.Head == "" {
					t.Fatalf("checkpoint=%+v err=%v", cp, readErr)
				}
			}
		})
	}
}

func TestCaseStepOwnerReassignment(t *testing.T) {
	for _, tc := range []struct{ name, seat, session string }{
		{"seat", "Release QA", "sess-1"}, {"session", "UI/UX", "sess-2"}, {"return", "UI/UX", "sess-1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const id = "CASE-REASSIGN"
			del := &stoppedCaseDelegate{text: "구현 완료", edit: true}
			s, _ := setupCheckpointTestEnv(t, del, &strictWorktreeJudge{})
			provisionStepOwner(t, s, "UI/UX")
			provisionStepOwner(t, s, "Release QA")
			if _, err := s.OpenCaseWithOptions(t.Context(), OpenCaseOptions{ID: id, Goal: "구현", AssignedSeat: "UI/UX", AssignedSession: "sess-1", Zone: zone.Secure, MaxMinutes: 30, MaxCostUSD: 1}); err != nil {
				t.Fatal(err)
			}
			if _, err := s.SaveCaseSteps(id, zone.Secure, []CaseStep{{StepID: "build", Title: "구현", Completion: "change", AssignedSeat: "UI/UX", AssignedSession: "sess-1"}}); err != nil {
				t.Fatal(err)
			}
			calls := 0
			del.beforeReturn = func() error {
				calls++
				steps := s.ListCaseSteps(id, zone.Secure, zone.Secure)
				if len(steps) != 1 || calls > 2 {
					t.Fatalf("calls=%d steps=%+v", calls, steps)
				}
				if calls == 1 {
					if tc.name == "return" {
						steps[0].AssignedSeat = "Release QA"
						if _, err := s.SaveCaseSteps(id, zone.Secure, steps); err != nil {
							return err
						}
					}
					steps[0].AssignedSeat, steps[0].AssignedSession = tc.seat, tc.session
					_, err := s.SaveCaseSteps(id, zone.Secure, steps)
					return err
				}
				if steps[0].AssignedSeat != tc.seat || steps[0].AssignedSession != tc.session {
					t.Fatalf("lost assignment: %+v", steps)
				}
				return nil
			}
			result, err := s.SolveCaseAutonomously(t.Context(), AutonomousSolveRequest{CaseID: id, SeatID: "UI/UX", SessionID: "sess-1", TargetBranch: "main"})
			if calls != 2 || err != nil || result.ResultingHillState != caseflow.Verified {
				t.Fatalf("calls=%d result=%+v err=%v", calls, result, err)
			}
		})
	}
}
