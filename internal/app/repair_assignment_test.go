package app

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type repairSpy struct {
	timeoutThenReportDelegate
	writes, checks atomic.Int32
	pass           bool
}

func (d *repairSpy) Execute(_ context.Context, r port.ExecuteRequest) (port.RunOutput, error) {
	d.writes.Add(1)
	return port.RunOutput{Text: "Fixed and tested the UI."}, os.WriteFile(filepath.Join(r.CellPath, "fix.txt"), []byte("fixed"), 0600)
}
func (d *repairSpy) Verify(_ context.Context, r port.VerifyRequest) (port.RunOutput, error) {
	d.checks.Add(1)
	b, e := os.ReadFile(filepath.Join(r.VerifyCellPath, "fix.txt"))
	return port.RunOutput{Verdict: &port.VerifyVerdict{Passed: d.pass && string(b) == "fixed", Summary: "reviewed", Citations: []string{"fix.txt"}}}, e
}
func TestRepairAssignment(t *testing.T) {
	for _, pass := range []bool{true, false} {
		t.Run(map[bool]string{true: "accepted", false: "rejected"}[pass], func(t *testing.T) {
			ctx := t.Context()
			del := &repairSpy{pass: pass}
			s, repo := setupCheckpointTestEnv(t, del, &strictWorktreeJudge{})
			seats, err := s.ListSeats(ctx, zone.Secure)
			if err != nil {
				t.Fatal(err)
			}
			qa := seats["magi"]
			qa.SeatID = "release-qa"
			ep, err := s.resolveSeatEndpoint(qa.Zone, qa.EndpointProfile)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.ProvisionSeat(ctx, qa, *ep); err != nil {
				t.Fatal(err)
			}
			set := func(ids ...string) {
				s.WithWorkspaces(map[string]workspace.Workspace{"test": {ID: "test", Seats: ids, Repositories: []string{"default"}}})
			}
			set("magi", qa.SeatID)
			c, err := s.OpenCaseWithOptions(ctx, OpenCaseOptions{ID: "CASE-426", WorkspaceID: "test", Zone: zone.Secure, Goal: "repair UI", AssignedSeat: qa.SeatID, MaxMinutes: 30, MaxCostUSD: 3})
			if err != nil {
				t.Fatal(err)
			}
			g := peerGroup{svc: s, c: c, owner: qa, step: "uphill_consult", runID: "qa"}
			if _, e := g.tool(ctx, "ask_operator", []byte(`{"question":"repair","repair_seat":"release-qa"}`)); e == nil {
				t.Fatal("self verification")
			}
			res, err := g.tool(ctx, "ask_operator", []byte(`{"question":"repair","repair_seat":"magi"}`))
			if err != nil {
				t.Fatal(err)
			}
			id := res.(map[string]string)["decision_id"]
			if err := s.ResolveDecision(ctx, c.ID, id, caseflow.AssignRepair); err == nil {
				t.Fatal("generic resolution")
			}
			foreign := WithMCPCallerScope(ctx, MCPCallerScope{WorkspaceID: "other", Role: zone.RoleOperator, CaseID: c.ID})
			if err := s.ApproveRepair(foreign, c.ID, id, "admin"); err == nil {
				t.Fatal("cross workspace approval")
			}
			set(qa.SeatID)
			if err := s.ApproveRepair(ctx, c.ID, id, "admin"); err == nil {
				t.Fatal("removed target")
			}
			set("magi", qa.SeatID)
			_, finish := s.registerActiveRun(ctx, ActiveRunInfo{CaseID: c.ID, RunID: "qa", Zone: zone.Secure, SeatID: qa.SeatID})
			if err := s.ApproveRepair(ctx, c.ID, id, "admin"); err == nil {
				t.Fatal("live QA")
			}
			finish()
			results := make(chan error, 4)
			for range cap(results) {
				go func() { results <- s.ApproveRepair(ctx, c.ID, id, "admin") }()
			}
			accepted := 0
			for range cap(results) {
				if <-results == nil {
					accepted++
				}
			}
			if accepted != 1 {
				t.Fatalf("accepted=%d", accepted)
			}
			replayed, err := NewService(s.store, nil).LoadCase(ctx, c.ID)
			if err != nil || replayed.Repair == nil || replayed.AssignedSeat != "magi" || !replayed.Decisions[id].Resolved {
				t.Fatalf("restart: %+v %v", replayed, err)
			}
			current, err := s.LoadCase(ctx, c.ID)
			if err != nil || current.Repair == nil || current.AssignedSeat != "magi" || current.State != caseflow.Coordinating {
				t.Fatalf("assignment %+v %v", current, err)
			}
			if _, err := s.SolveCaseAutonomously(ctx, AutonomousSolveRequest{CaseID: c.ID, SeatID: qa.SeatID}); err == nil {
				t.Fatal("QA fallback")
			}
			req := AutonomousSolveRequest{CaseID: c.ID, SeatID: "magi", SessionID: current.AssignedSession, RepairDecisionID: id}
			out, err := s.SolveCaseAutonomously(ctx, req)
			if err != nil || del.writes.Load() != 1 || del.checks.Load() != 1 {
				t.Fatalf("writes=%d checks=%d result=%+v err=%v", del.writes.Load(), del.checks.Load(), out, err)
			}
			_, err = os.Stat(filepath.Join(repo, "fix.txt"))
			if pass != (err == nil) || pass != (out.ResultingHillState == caseflow.Verified) {
				t.Fatalf("pass=%v stat=%v state=%s", pass, err, out.ResultingHillState)
			}
			if err := s.ApproveRepair(ctx, c.ID, id, "admin"); err == nil {
				t.Fatal("duplicate approval")
			}
			if _, err := s.SolveCaseAutonomously(ctx, req); err == nil {
				t.Fatal("duplicate dispatch")
			}
			outputs, err := s.ListCaseAgentOutputs(ctx, c.ID, c.Zone)
			if err != nil {
				t.Fatal(err)
			}
			for _, o := range outputs {
				if o.Mode == "verify" && o.SeatID == qa.SeatID {
					return
				}
			}
			t.Fatal("missing independent verification history")
		})
	}
}
