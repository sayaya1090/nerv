package app

import (
	"encoding/json"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"os"
	"strings"
	"testing"
)

func bannerFinding(target string, blocking bool) defectReport {
	return defectReport{Key: "companion-order-banner-layout-browser.cjs", Class: "existing", Target: target, Reproduction: "desktop en light", Expected: "row delta <= 2px", Actual: "441.588 vs 443.740", Comparison: "fc7c326d and 93f4c59f each fail 5/6", Paths: "clients/web/ui/test/companion-order-banner-layout-browser.cjs", Reason: "same failure on baseline", Criteria: "wait for animation", Checks: "8 combinations", Impact: "no release or privilege change", Blocking: &blocking}
}
func sendFinding(t *testing.T, g *peerGroup, f defectReport) map[string]any {
	t.Helper()
	b, _ := json.Marshal(f)
	v, e := g.tool(t.Context(), "report_defect", b)
	if e != nil {
		t.Fatal(e)
	}
	return v.(map[string]any)
}
func TestDefectRoutes(t *testing.T) {
	for _, route := range []string{"current", "new", "other"} {
		t.Run(route, func(t *testing.T) {
			s, g, c := newTestPeerGroup(t, nil)
			ctx := t.Context()
			target := c.ID
			if route == "new" {
				target = "new"
			}
			if route == "other" {
				other, e := s.OpenCaseWithOptions(ctx, OpenCaseOptions{ID: "CASE-1563", WorkspaceID: c.WorkspaceID, Zone: c.Zone, Goal: "plugin-runtime.cjs", AssignedSeat: c.AssignedSeat, MaxMinutes: 10, MaxCostUSD: 1})
				if e != nil {
					t.Fatal(e)
				}
				target = other.ID
			}
			f := bannerFinding(target, route == "current")
			if route == "other" {
				f.Key = "plugin-runtime.cjs"
				f.Reproduction = "ko failure then en"
				f.Expected = "remount"
				f.Actual = "missing menu or route"
				f.Comparison = "both fc7c326d and 186532ee fail"
				f.Paths = "01d-workspace-packages.js console.js"
				f.Criteria = "invalidate lastSyncedKey"
				f.Checks = "TestExternalPlugin"
			}
			before := s.completionBinding(ctx, c, completionTurn{}, nil)
			r := sendFinding(t, g, f)
			id := r["decision_id"].(string)
			target = r["target"].(string)
			if sendFinding(t, g, f)["decision_id"] != id {
				t.Fatal("duplicate")
			}
			if e := s.ResolveDecision(ctx, c.ID, id, "defer"); e != nil {
				t.Fatal(e)
			}
			src, history, err := s.LoadCaseWithEvents(ctx, c.ID)
			if err != nil || operatorHold(src, history) != "" {
				t.Fatal("deferral leaked into operator hold", err)
			}
			if src.Decisions[id].Resolved || src.Details != c.Details || len(s.ListCaseSteps(target, c.Zone, c.Zone)) != 0 || (src.State == caseflow.BlockedOnDecision) != *f.Blocking {
				t.Fatal("premature mutation")
			}
			errors := make(chan error, 2)
			for range 2 {
				go func() { errors <- s.ResolveDecision(ctx, c.ID, id, acceptDefect) }()
			}
			for range 2 {
				if e := <-errors; e != nil {
					t.Fatal(e)
				}
			}
			dst, e := s.LoadCase(ctx, target)
			if e != nil {
				t.Fatal(e)
			}
			src, _ = s.LoadCase(ctx, c.ID)
			if src.Decisions[id].SelectedOption != acceptDefect || strings.Count(dst.Details, id) != 1 || !strings.Contains(dst.Details, f.Criteria) || !strings.Contains(dst.Details, f.Checks) || dst.ProtectedPathsAllowed() || dst.ParentCase != "" || dst.TargetReleaseID != "" {
				t.Fatalf("unexpected scope %s", dst.Details)
			}
			if route != "current" && src.Details != c.Details {
				t.Fatal("source changed")
			}
			if route == "current" && before.Scope == s.completionBinding(ctx, src, completionTurn{}, nil).Scope {
				t.Fatal("stale approval")
			}
			steps := s.ListCaseSteps(target, c.Zone, c.Zone)
			if len(steps) != 1 || steps[0].Status != CaseStepPending || steps[0].StepID != "todo_"+id {
				t.Fatal(steps)
			}
			if sendFinding(t, g, f)["decision_id"] != id {
				t.Fatal("reopened")
			}
		})
	}
}
func TestDefectRejectAndTriage(t *testing.T) {
	s, g, c := newTestPeerGroup(t, nil)
	ctx := t.Context()
	f := bannerFinding("new", true)
	id := sendFinding(t, g, f)["decision_id"].(string)
	if e := s.ResolveDecision(ctx, c.ID, id, "custom_directive"); e == nil {
		t.Fatal("bypassed")
	}
	if e := s.ResolveDecision(ctx, c.ID, id, rejectDefect); e != nil {
		t.Fatal(e)
	}
	src, _ := s.LoadCase(ctx, c.ID)
	if src.State != caseflow.BlockedOnDecision || src.Details != c.Details || !src.Decisions[id].Resolved {
		t.Fatal("unblocked failure")
	}
	for class, status := range map[string]string{"regression": "fix_original_regression", "unknown": "collect_evidence"} {
		s, g, c := newTestPeerGroup(t, nil)
		f := bannerFinding("", false)
		f.Class = class
		r := sendFinding(t, g, f)
		src, _ := s.LoadCase(ctx, c.ID)
		if r["status"] != status || len(src.Decisions) != 0 || sendFinding(t, g, f)["finding_id"] != r["finding_id"] {
			t.Fatal(r)
		}
	}
}
func TestDefectTargetGuard(t *testing.T) {
	s, g, c := newTestPeerGroup(t, nil)
	ctx := t.Context()
	outside, e := s.OpenCase(ctx, "CASE-X", "other", zone.Secure, 10, 2)
	if e != nil {
		t.Fatal(e)
	}
	b, _ := json.Marshal(bannerFinding(outside.ID, false))
	if _, e = g.tool(ctx, "report_defect", b); e == nil {
		t.Fatal("cross workspace")
	}
	id := sendFinding(t, g, bannerFinding(c.ID, false))["decision_id"].(string)
	f := bannerFinding(c.ID, false)
	f.Key = "other failure"
	second := sendFinding(t, g, f)["decision_id"].(string)
	if e = s.ResolveDecision(ctx, c.ID, second, acceptDefect); e != nil {
		t.Fatal(e)
	}
	if e = s.ResolveDecision(ctx, c.ID, id, acceptDefect); e == nil {
		t.Fatal("stale target")
	}
}

func TestDefectScopeEvidence(t *testing.T) {
	s, g, c := newTestPeerGroup(t, nil)
	ctx := t.Context()
	g.cell.HeadSHA = strings.Repeat("a", 40)
	submit := func(key string) error {
		_, e := g.tool(ctx, "submit_result", []byte(`{"key":"`+key+`","report":"isolated test"}`))
		return e
	}
	if e := submit("before"); e != nil {
		t.Fatal(e)
	}
	f := bannerFinding(c.ID, false)
	id := sendFinding(t, g, f)["decision_id"].(string)
	turn := completionTurn{g.owner.SeatID, g.session, g.step, g.cell}
	current, events, e := s.LoadCaseWithEvents(ctx, c.ID)
	if e != nil {
		t.Fatal(e)
	}
	h := s.completionHistory(ctx, current, turn, events)
	if h == nil || len(h.ExcludedDefects) != 1 || !strings.Contains(h.prompt(), f.Key) {
		t.Fatal(h)
	}
	if e = s.ResolveDecisionVerified(ctx, c.ID, id, acceptDefect, "", "test"); e != nil {
		t.Fatal(e)
	}
	if submit("before") == nil {
		t.Fatal("reused stale key")
	}
	if e = submit("after"); e != nil {
		t.Fatal(e)
	}
	current, events, e = s.LoadCaseWithEvents(ctx, c.ID)
	if e != nil {
		t.Fatal(e)
	}
	h = s.completionHistory(ctx, current, turn, events)
	if h == nil || len(h.ExcludedDefects) != 0 || len(h.Evidence) != 2 || h.Evidence[0].Recheck != "scope" || h.Evidence[1].Recheck != "" {
		t.Fatalf("history %+v", h)
	}
	if !strings.Contains(peerReviewCase(current, PeerWork{Publication: &PeerPublication{}}).Details, id) || defectReviewScope(current) == defectReviewScope(c) {
		t.Fatal("stale peer review")
	}
	if completionTodoReason("case_solve", s.ListCaseSteps(c.ID, c.Zone, c.Zone)) == "" {
		t.Fatal("pending criterion ignored")
	}
}
func TestDefectConcurrentResume(t *testing.T) {
	s, g, c := newTestPeerGroup(t, nil)
	ctx := t.Context()
	b, _ := json.Marshal(bannerFinding("new", false))
	replies := make(chan string, 6)
	for range cap(replies) {
		go func() {
			v, e := g.reportDefect(ctx, b)
			if e != nil {
				t.Error(e)
				replies <- ""
				return
			}
			replies <- v.(map[string]any)["decision_id"].(string)
		}()
	}
	id := <-replies
	for range cap(replies) - 1 {
		if other := <-replies; other != id {
			t.Fatalf("duplicate %s vs %s", id, other)
		}
	}
	fresh := NewService(s.store, nil)
	current, e := fresh.LoadCase(ctx, c.ID)
	if e != nil || len(current.Decisions) != 1 || current.Decisions[id].Resolved {
		t.Fatal(e)
	}
}

func TestDefectInterruptedApproval(t *testing.T) {
	s, g, c := newTestPeerGroup(t, nil)
	ctx := t.Context()
	id := sendFinding(t, g, bannerFinding(c.ID, false))["decision_id"].(string)
	// Simulate a failed Todo write after the target ledger has been appended.
	path := s.caseStepsFilePath(c.Zone, c.ID)
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := s.ResolveDecision(ctx, c.ID, id, acceptDefect); err == nil {
		t.Fatal("ignored failed write")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	resumed := NewService(s.store, nil)
	if err := resumed.ResolveDecision(ctx, c.ID, id, rejectDefect); err == nil {
		t.Fatal("contradictory resolution")
	}
	if err := resumed.ResolveDecision(ctx, c.ID, id, acceptDefect); err != nil {
		t.Fatal(err)
	}
	fresh, err := resumed.LoadCase(ctx, c.ID)
	if err != nil || strings.Count(fresh.Details, id) != 1 || !fresh.Decisions[id].Resolved || len(resumed.ListCaseSteps(c.ID, c.Zone, c.Zone)) != 1 {
		t.Fatal("missing or duplicated scope", err)
	}
}

func TestDefectRecheckDurableClaim(t *testing.T) {
	s, g, c := newTestPeerGroup(t, nil)
	ctx := t.Context()
	id := sendFinding(t, g, bannerFinding("new", true))["decision_id"].(string)
	if err := s.ResolveDecision(ctx, c.ID, id, rejectDefect); err != nil {
		t.Fatal(err)
	}
	recheck := "dec_recheck_" + id
	if err := s.ResolveDecision(ctx, c.ID, recheck, "retry_after_fix"); err != nil {
		t.Fatal(err)
	}
	current, events, err := s.LoadCaseWithEvents(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if current.AssignedSeat != c.AssignedSeat || current.AssignedSession != c.AssignedSession || current.State == caseflow.CellRunning {
		t.Fatalf("invalid resume %s %s %s", current.State, current.AssignedSeat, current.AssignedSession)
	}
	seq, reason := s.DefectRecheckDispatch(ctx, current, events, recheck)
	if reason != "" || seq == 0 {
		t.Fatalf("%s, state=%s seat=%s wait=%d", reason, current.State, current.AssignedSeat, dependencyWait(events))
	}
	recovered := 0
	recoverPending := func() {
		if err := s.VisitPendingResumes(ctx, func(*caseflow.Case, int64) { t.Fatal("unexpected consultation") }, func(found *caseflow.Case, n int64) {
			if found.ID == c.ID && n == seq {
				recovered++
			}
		}); err != nil {
			t.Fatal(err)
		}
	}
	recoverPending()
	if recovered != 1 {
		t.Fatal("missing durable recheck")
	}
	d := CaseDispatch{Source: "dependencies", Request: "run-1", Seat: current.AssignedSeat, DependencySeq: seq}
	if err := s.ClaimDispatch(ctx, current, d); err != nil {
		t.Fatal(err)
	}
	if err := s.ClaimDispatch(ctx, current, d); err == nil {
		t.Fatal("duplicate claim")
	}
	recoverPending()
	if recovered != 1 {
		t.Fatal("consumed recheck repeated")
	}
	if err := s.ResolveDecision(ctx, c.ID, recheck, "retry_after_fix"); err == nil {
		t.Fatal("duplicate resolution")
	}
}
