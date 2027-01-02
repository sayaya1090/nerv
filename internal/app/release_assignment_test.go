package app

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func assignmentRelease(id, version string, ids ...string) delivery.Release {
	return delivery.Release{ReleaseID: id, Version: version, Title: id, Zone: zone.Secure, State: delivery.ReleasePlanning, IncludedCases: ids, BaseBranch: "main", ReleaseBranch: "release/" + version, TestSchedule: []delivery.TestMilestone{{MilestoneID: "qa", Title: "QA", Status: delivery.MilestonePending}}, Deployment: delivery.DeploymentPlan{Environment: delivery.EnvStaging, Strategy: delivery.StrategyRolling, RollbackRef: "previous"}}
}
func assignmentCase(t *testing.T, s *Service, id string, target string) {
	t.Helper()
	if _, err := s.OpenCaseWithOptions(t.Context(), OpenCaseOptions{ID: id, Goal: "transfer", Zone: zone.Secure, MaxMinutes: 30, MaxCostUSD: 2, TargetReleaseID: target, AutoMergeOnVerify: target != ""}); err != nil {
		t.Fatal(err)
	}
}
func assignmentService(t *testing.T) *Service {
	t.Helper()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return NewService(st, nil)
}
func TestReleaseAssignmentPlan(t *testing.T) {
	s := assignmentService(t)
	ctx := t.Context()
	const id = "CASE-NERV-1483"
	a, b := assignmentRelease("REL-A", "v0.10.111"), assignmentRelease("REL-B", "v0.10.112", id)
	if _, err := s.PlanRelease(ctx, a); err != nil {
		t.Fatal(err)
	}
	assignmentCase(t, s, id, a.ReleaseID)
	if _, err := s.PlanRelease(ctx, b); err == nil {
		t.Fatal("duplicate accepted")
	}
	if _, err := s.UpdateReleasePlan(ctx, a.ReleaseID, ReleasePlanPatch{HasCases: true}); err != nil {
		t.Fatal(err)
	}
	c, err := s.LoadCase(ctx, id)
	if err != nil || c.TargetReleaseID != "" || !c.AutoMergeOnVerify {
		t.Fatal(c, err)
	}
	wrong := b
	wrong.TargetRepoID = "other"
	if _, err := s.PlanRelease(ctx, wrong); err == nil || !strings.Contains(err.Error(), "scope mismatch") {
		t.Fatal(err)
	}
	a.State = delivery.ReleaseReleased
	retryReleaseEvent(t, s, a)
	if _, err := s.PlanRelease(ctx, b); err != nil {
		t.Fatal(err)
	}
	c, err = s.LoadCase(ctx, id)
	if err != nil || c.TargetReleaseID != b.ReleaseID || !c.AutoMergeOnVerify {
		t.Fatal(c, err)
	}
	if br, err := s.caseBranch(ctx, c, "", ""); err != nil || br != b.ReleaseBranch {
		t.Fatal(br, err)
	}
	if _, err = s.UpdateCaseReleaseOptions(ctx, id, "", false); err != nil {
		t.Fatal(err)
	}
	rels, _ := s.ListReleases(ctx, zone.Secure)
	if slices.Contains(rels[b.ReleaseID].IncludedCases, id) {
		t.Fatal("clear left membership")
	}
	if _, err = s.UpdateCaseReleaseOptions(ctx, id, b.ReleaseID, true); err != nil {
		t.Fatal(err)
	}
	c, err = s.LoadCase(ctx, id)
	if err != nil || c.TargetReleaseID != b.ReleaseID || !c.AutoMergeOnVerify {
		t.Fatal(c, err)
	}
}

type failAssignmentStore struct {
	*jsonl.Store
	failID string
}

func (f *failAssignmentStore) AppendCaseAtReleaseSeq(ctx context.Context, id string, seq, globalSeq int64, ev ledger.Event) error {
	if id == f.failID {
		return port.ErrLedgerSeqConflict
	}
	return f.Store.AppendCaseAtReleaseSeq(ctx, id, seq, globalSeq, ev)
}

func TestReleaseAssignmentRepairSix(t *testing.T) {
	ctx := t.Context()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store := &failAssignmentStore{Store: st}
	s := NewService(store, nil)
	ids := []string{"CASE-NERV-1481", "CASE-NERV-1483", "CASE-NERV-1485", "CASE-NERV-1434", "CASE-NERV-1435", "CASE-NERV-1493"}
	a, b := assignmentRelease("REL-A", "v0.10.111"), assignmentRelease("REL-B", "v0.10.112", ids...)
	retryReleaseEvent(t, s, a)
	for _, id := range ids {
		assignmentCase(t, s, id, a.ReleaseID)
	}
	assignmentCase(t, s, "CASE-UNRELATED", "")
	a.State = delivery.ReleaseReleased
	retryReleaseEvent(t, s, a)
	retryReleaseEvent(t, s, b)
	global, _ := st.ReadGlobal(ctx, zone.Secure, zone.Secure, 0)
	other, _ := st.ReadCase(ctx, "CASE-UNRELATED", 0)
	snapshot := func(target string) ReleaseAssignmentSnapshot {
		t.Helper()
		got, err := s.SnapshotReleaseAssignments(ctx, zone.Secure, ids)
		if err != nil || len(got.Targets) != 6 || got.OtherCases != 1 || len(got.OtherSHA256) != 64 {
			t.Fatal(got, err)
		}
		for _, id := range ids {
			if got.Targets[id] != target {
				t.Fatal(id, got)
			}
		}
		return got
	}
	before := snapshot(a.ReleaseID)
	preview := func() ReleaseAssignmentReport {
		p, err := s.RepairReleaseAssignments(ctx, zone.Secure, "")
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	p := preview()
	if len(p.Rows) != 6 || p.Scanned != 7 {
		t.Fatal(p)
	}
	for _, row := range p.Rows {
		if row.Before != a.ReleaseID || row.After != b.ReleaseID || row.Blocked != "" || row.Applied {
			t.Fatal(row)
		}
	}
	if _, err := s.RepairReleaseAssignments(ctx, zone.Secure, "wrong"); !errors.Is(err, port.ErrLedgerSeqConflict) {
		t.Fatal(err)
	}
	store.failID = p.Rows[2].ID
	if _, err := s.RepairReleaseAssignments(ctx, zone.Secure, p.Preview); !errors.Is(err, port.ErrLedgerSeqConflict) {
		t.Fatal(err)
	}
	store.failID = ""
	if len(preview().Rows) != 4 {
		t.Fatal("partial write not detected")
	}
	if _, err := s.RepairReleaseAssignments(ctx, zone.Secure, p.Preview); !errors.Is(err, port.ErrLedgerSeqConflict) {
		t.Fatal("stale preview")
	}
	if _, err := s.RepairReleaseAssignments(ctx, zone.Secure, preview().Preview); err != nil {
		t.Fatal(err)
	}
	if len(preview().Rows) != 0 {
		t.Fatal("repair not idempotent")
	}
	for _, id := range ids {
		c, evs, err := s.LoadCaseWithEvents(ctx, id)
		if err != nil || !c.AutoMergeOnVerify || c.TargetReleaseID != b.ReleaseID {
			t.Fatal(c, err)
		}
		count := 0
		for _, e := range evs {
			if e.Type == ledger.CaseReleaseOptionsUpdated {
				count++
			}
		}
		if count != 1 {
			t.Fatal(id, count)
		}
	}
	now, _ := st.ReadGlobal(ctx, zone.Secure, zone.Secure, 0)
	untouched, _ := st.ReadCase(ctx, "CASE-UNRELATED", 0)
	if !reflect.DeepEqual(global, now) || !reflect.DeepEqual(other, untouched) {
		t.Fatal("unrelated or global stream changed")
	}
	if snapshot(b.ReleaseID).OtherSHA256 != before.OtherSHA256 {
		t.Fatal("other streams changed")
	}
	if _, err := s.UpdateCaseReleaseOptions(ctx, "CASE-UNRELATED", b.ReleaseID, true); err != nil {
		t.Fatal(err)
	}
	if snapshot(b.ReleaseID).OtherSHA256 == before.OtherSHA256 {
		t.Fatal("missed unrelated edit")
	}
}

func TestReleaseAssignmentAmbiguity(t *testing.T) {
	for _, kind := range []string{"double", "explicit", "repo", "workspace", "zone", "later"} {
		t.Run(kind, func(t *testing.T) {
			s := assignmentService(t)
			ctx := t.Context()
			const id = "CASE-TRANSFER"
			a, b := assignmentRelease("REL-A", "v1.0.0"), assignmentRelease("REL-B", "v1.0.1", id)
			retryReleaseEvent(t, s, a)
			assignmentCase(t, s, id, a.ReleaseID)
			switch kind {
			case "double":
				a.IncludedCases = []string{id}
			case "repo":
				b.TargetRepoID = "another"
			case "workspace":
				b.WorkspaceID = "other"
			case "zone":
				b.Zone = zone.Open
			}
			retryReleaseEvent(t, s, a)
			retryReleaseEvent(t, s, b)
			if kind == "explicit" || kind == "later" {
				data, _ := json.Marshal(caseReleaseOptionsUpdatedPayload{TargetReleaseID: a.ReleaseID})
				if kind == "later" {
					data, _ = json.Marshal(decisionResolvedPayload{Action: "admit_case", ProposalOverride: &CaseProposalOverride{TargetReleaseID: a.ReleaseID, TargetReleaseIDSet: true}})
				}
				typ := ledger.CaseReleaseOptionsUpdated
				if kind == "later" {
					typ = ledger.DecisionResolved
				}
				if _, err := s.store.AppendCase(ctx, id, ledger.Event{Type: typ, CaseID: id, Zone: zone.Secure, Data: data}); err != nil {
					t.Fatal(err)
				}
			}
			p, err := s.RepairReleaseAssignments(ctx, zone.Secure, "")
			if err != nil || len(p.Rows) != 1 || p.Rows[0].Blocked == "" {
				t.Fatal(p, err)
			}
			c, _ := s.LoadCase(ctx, id)
			if _, err := s.caseRelease(ctx, c); err == nil {
				t.Fatal("ambiguous target accepted")
			}
		})
	}
}

func TestReleaseAssignmentPR(t *testing.T) {
	s, conn, r := newBranchGuardFixture(t, 1498, 1494)
	ctx := t.Context()
	c, _ := s.LoadCase(ctx, "CASE-TEST")
	for _, n := range []int{1498, 1494} {
		pr := conn.prs[n]
		pr.Files = []port.GitHubPRFile{{Filename: "changed.go"}}
		conn.prs[n] = pr
	}
	prs := s.assignmentPRs(ctx, c, r)
	if len(prs) != 2 {
		t.Fatal(prs)
	}
	for _, p := range prs {
		if p.Comparison == nil || p.Comparison.AheadBy != 1 || !strings.Contains(p.Advice, "이관") || len(p.Files) != 1 || p.HeadSHA == "" || p.Base != "main" {
			t.Fatal(p)
		}
	}
	if err := s.checkCasePRBase(ctx, c, r, nil); err == nil {
		t.Fatal("old base allowed")
	}
}

func TestReleaseAssignmentConcurrentPlans(t *testing.T) {
	s := assignmentService(t)
	ctx := t.Context()
	const id = "CASE-RACE"
	assignmentCase(t, s, id, "")
	done := make(chan error, 2)
	for _, r := range []delivery.Release{assignmentRelease("REL-A", "v1.0.1", id), assignmentRelease("REL-B", "v1.0.2", id)} {
		go func() { _, err := s.PlanRelease(ctx, r); done <- err }()
	}
	first, second := <-done, <-done
	if (first == nil) == (second == nil) {
		t.Fatal(first, second)
	}
	c, _ := s.LoadCase(ctx, id)
	r, err := s.caseRelease(ctx, c)
	if err != nil || r.ReleaseID == "" || r.ReleaseID != c.TargetReleaseID {
		t.Fatal(r, err)
	}
}

func TestReleaseAssignmentPreservesOther(t *testing.T) {
	s := assignmentService(t)
	ctx := t.Context()
	const id = "CASE-OTHER"
	a, b := assignmentRelease("REL-A", "v1.0.1", id), assignmentRelease("REL-B", "v1.0.2", id)
	retryReleaseEvent(t, s, b)
	assignmentCase(t, s, id, b.ReleaseID)
	retryReleaseEvent(t, s, a)
	_, before, _ := s.LoadCaseWithEvents(ctx, id)
	if _, err := s.UpdateReleasePlan(ctx, a.ReleaseID, ReleasePlanPatch{HasCases: true}); err != nil {
		t.Fatal(err)
	}
	c, after, err := s.LoadCaseWithEvents(ctx, id)
	if err != nil || c.TargetReleaseID != b.ReleaseID || !reflect.DeepEqual(before, after) {
		t.Fatal(c, err)
	}
	view, err := s.mcpCaseOverview(ctx, archetype.Seat{Zone: zone.Secure}, json.RawMessage(`{"case_id":"CASE-OTHER"}`))
	if err != nil || view.(map[string]any)["target_release_id"] != b.ReleaseID {
		t.Fatal(view, err)
	}
}

func TestReleaseAssignmentRejectsStalePR(t *testing.T) {
	s, conn, r := newBranchGuardFixture(t, 1)
	ctx := t.Context()
	const id = "CASE-TEST"
	if _, err := s.UpdateReleasePlan(ctx, r.ReleaseID, ReleasePlanPatch{HasCases: true}); err != nil {
		t.Fatal(err)
	}
	b := assignmentRelease("REL-B", "v1.0.2", id)
	if _, err := s.PlanRelease(ctx, b); err != nil {
		t.Fatal(err)
	}
	if err := s.checkTransferredPR(ctx, b.ReleaseID, delivery.ReleasePRStatus{CaseID: id, Repo: conn.target, Number: 1, HeadSHA: conn.prs[1].HeadSHA, BaseBranch: b.ReleaseBranch}); err == nil {
		t.Fatal("old verification reused")
	}
	if len(conn.mergedLog) != 0 {
		t.Fatal("unexpected merge")
	}
}

func TestReleaseAssignmentCAS(t *testing.T) {
	s := assignmentService(t)
	ctx := t.Context()
	const id = "CASE-CAS"
	assignmentCase(t, s, id, "")
	c, evs, _ := s.LoadCaseWithEvents(ctx, id)
	a := assignmentChange{c, evs[len(evs)-1].Seq, "REL-A", true, nil}
	retryReleaseEvent(t, s, assignmentRelease("REL-A", "v1.0.1", id))
	if err := s.writeAssignment(ctx, 0, a); !errors.Is(err, port.ErrLedgerSeqConflict) {
		t.Fatal(err)
	}
	if err := s.writeAssignment(ctx, 1, a); err != nil {
		t.Fatal(err)
	}
	a.target = "REL-B"
	if err := s.writeAssignment(ctx, 1, a); !errors.Is(err, port.ErrLedgerSeqConflict) {
		t.Fatal(err)
	}
}

func TestReleaseAssignmentInterruptedRemoval(t *testing.T) {
	ctx := t.Context()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store := &failAssignmentStore{Store: st}
	s := NewService(store, nil)
	const id = "CASE-REMOVE"
	a := assignmentRelease("REL-A", "v1.0.1")
	retryReleaseEvent(t, s, a)
	assignmentCase(t, s, id, a.ReleaseID)
	store.failID = id
	if _, err := s.UpdateReleasePlan(ctx, a.ReleaseID, ReleasePlanPatch{HasCases: true}); !errors.Is(err, port.ErrLedgerSeqConflict) {
		t.Fatal(err)
	}
	store.failID = ""
	p, err := s.RepairReleaseAssignments(ctx, zone.Secure, "")
	if err != nil || len(p.Rows) != 1 || p.Rows[0].Blocked != "" || p.Rows[0].After != "" {
		t.Fatal(p, err)
	}
	if _, err = s.RepairReleaseAssignments(ctx, zone.Secure, p.Preview); err != nil {
		t.Fatal(err)
	}
	c, err := s.LoadCase(ctx, id)
	if err != nil || c.TargetReleaseID != "" || !c.AutoMergeOnVerify {
		t.Fatal(c, err)
	}
}
