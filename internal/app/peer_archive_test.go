package app

import (
	"encoding/json"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func peerArchiveFixture(t *testing.T) (*peerGroup, *jsonl.Store) {
	t.Helper()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := NewService(st, nil)
	c, err := s.OpenCase(t.Context(), "parent", "review", zone.Secure, 10, 1)
	if err != nil {
		t.Fatal(err)
	}
	return &peerGroup{svc: s, c: c}, st
}

func seedPeerAttempt(t *testing.T, g *peerGroup, id, status string, failed bool) PeerWork {
	t.Helper()
	ctx := t.Context()
	p := PeerWork{ID: "peer-" + id, ChildCase: "CASE-peer-" + id, From: "lead", To: "worker", Step: "review", Request: "verify", Status: status, Failed: failed, Result: "retained evidence"}
	if _, ok, err := g.record(ctx, p, ""); err != nil || !ok {
		t.Fatalf("record: %t %v", ok, err)
	}
	if _, err := g.ensureChild(ctx, p); err != nil {
		t.Fatal(err)
	}
	if status == "running" || status == "queued" {
		if err := g.moveChild(ctx, p, caseflow.CellRunning); err != nil {
			t.Fatal(err)
		}
	} else {
		saved := p
		saved.Status = "returned"
		state := caseflow.Verified
		if failed {
			state = caseflow.AtRisk
		}
		if err := g.moveChild(ctx, saved, state); err != nil {
			t.Fatal(err)
		}
	}
	return p
}

func finishPeerParent(t *testing.T, g *peerGroup, state caseflow.HillState) {
	t.Helper()
	b, _ := json.Marshal(hillMovedPayload{From: g.c.State, To: state})
	if _, err := g.svc.store.AppendCase(t.Context(), g.c.ID, ledger.Event{Type: ledger.HillMoved, Zone: g.c.Zone, CaseID: g.c.ID, Data: b}); err != nil {
		t.Fatal(err)
	}
}
func peerMeta(s *Service, p PeerWork) CaseArchiveMeta {
	return s.GetCaseArchive(p.ChildCase, zone.Secure, zone.Secure)
}

func TestPeerArchiveRecoveryAndRestore(t *testing.T) {
	ctx := t.Context()
	g, st := peerArchiveFixture(t)
	s := g.svc
	independent := seedPeerAttempt(t, g, "001", "delivered", false)
	if _, err := s.SetCaseArchived(ctx, independent.ChildCase, true); err != nil {
		t.Fatal(err)
	}
	var failed []PeerWork
	for _, id := range []string{"aa", "bb", "bb-r2", "cc", "dd"} {
		failed = append(failed, seedPeerAttempt(t, g, id, "delivered", true))
	}
	pending := seedPeerAttempt(t, g, "ee", "returned", false)
	success := seedPeerAttempt(t, g, "ff", "delivered", false)
	finishPeerParent(t, g, caseflow.Verified)
	// Simulate a pre-upgrade archive with no child propagation.
	if _, err := s.persistCaseArchive(g.c, true); err != nil {
		t.Fatal(err)
	}
	s = NewService(st, nil)
	for _, p := range failed {
		if peerMeta(s, p).Archived {
			t.Fatal("unexpected legacy archive")
		}
	}
	if err := s.recoverPeerArchives(ctx); err != nil {
		t.Fatal(err)
	}
	if peerMeta(s, pending).Archived || !peerMeta(s, success).Archived {
		t.Fatal("delivery state ignored")
	}
	before := peerMeta(s, success)
	s = NewService(st, nil)
	if err := s.recoverPeerArchives(ctx); err != nil {
		t.Fatal(err)
	}
	if peerMeta(s, success) != before {
		t.Fatal("repeat altered archive")
	}
	for _, p := range failed {
		child, events, err := s.LoadCaseWithEvents(ctx, p.ChildCase)
		closures := 0
		for _, ev := range events {
			if ev.Type == ledger.CaseClosed {
				var payload struct {
					Resolution string `json:"resolution"`
				}
				if json.Unmarshal(ev.Data, &payload) != nil || payload.Resolution != "discarded" {
					t.Fatal("invalid closure", string(ev.Data))
				}
				closures++
			}
		}
		if closures != 1 {
			t.Fatalf("expected one closure, got %d", closures)
		}
		if err != nil || !peerMeta(s, p).Archived || child.State != caseflow.Closed || child.HandoffResult == nil || !child.HandoffResult.Failed || child.HandoffResult.Text != p.Result {
			t.Fatalf("lost evidence or missed archive %s: %+v %v", p.ID, child, err)
		}
	}
	if _, err := s.SetCaseArchived(ctx, g.c.ID, false); err != nil {
		t.Fatal(err)
	}
	if !peerMeta(s, independent).Archived || peerMeta(s, success).Archived || peerMeta(s, failed[0]).Archived || !peerMeta(s, failed[1]).Archived {
		t.Fatal("restore lost ownership or revived superseded attempt")
	}
}

func TestPeerArchiveRetryAndPendingDelivery(t *testing.T) {
	ctx := t.Context()
	g, _ := peerArchiveFixture(t)
	s := g.svc
	old := seedPeerAttempt(t, g, "abc", "delivered", true)
	retry := seedPeerAttempt(t, g, "abc-r2", "delivering", false)
	if err := s.syncPeerArchives(ctx, g.c.ID); err != nil {
		t.Fatal(err)
	}
	if !peerMeta(s, old).Archived || peerMeta(s, retry).Archived {
		t.Fatal("retry ownership")
	}
	finishPeerParent(t, g, caseflow.Verified)
	if _, err := s.SetCaseArchived(ctx, g.c.ID, true); err != nil {
		t.Fatal(err)
	}
	if peerMeta(s, retry).Archived {
		t.Fatal("unacknowledged result hidden")
	}
	retry.Status = "delivered"
	if _, ok, err := g.record(ctx, retry, "delivering"); err != nil || !ok {
		t.Fatal(err)
	}
	if err := s.recoverPeerArchives(ctx); err != nil {
		t.Fatal(err)
	}
	if !peerMeta(s, retry).Archived {
		t.Fatal("late acknowledgement not reconciled")
	}
	if _, ok, err := g.record(ctx, retry, "delivering"); err != nil || ok {
		t.Fatal("duplicate acknowledgement")
	}
}

func TestPeerArchiveCancelAndLateResult(t *testing.T) {
	ctx := t.Context()
	g, st := peerArchiveFixture(t)
	s := g.svc
	p := seedPeerAttempt(t, g, "abc", "running", false)
	run, finish := s.registerActiveRun(ctx, ActiveRunInfo{RunID: p.ID, TaskID: p.ID, CaseID: p.ChildCase, Zone: g.c.Zone, Mode: "peer"})
	defer finish()
	finishPeerParent(t, g, caseflow.Closed)
	if _, err := st.AppendCase(ctx, g.c.ID, ledger.Event{Type: ledger.CaseClosed, CaseID: g.c.ID, Zone: g.c.Zone, Data: []byte(`{"resolution":"aborted"}`)}); err != nil {
		t.Fatal(err)
	}
	if err := s.syncPeerArchives(ctx, g.c.ID); err != nil {
		t.Fatal(err)
	}
	if run.Err() == nil || peerMeta(s, p).Archived {
		t.Fatal("must cancel and wait for live child")
	}
	finish()
	p.Status = "returned"
	if err := g.moveChild(ctx, p, caseflow.Verified); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := g.record(ctx, p, "running"); err != nil || !ok {
		t.Fatal(err)
	}
	if err := s.recoverPeerArchives(ctx); err != nil {
		t.Fatal(err)
	}
	_, events, err := s.LoadCaseWithEvents(ctx, g.c.ID)
	if err != nil {
		t.Fatal(err)
	}
	jobs := CasePeerWork(events)
	if !peerMeta(s, p).Archived || len(jobs) != 1 || jobs[0].Status != "returned" || jobs[0].Result != p.Result {
		t.Fatalf("lost or falsely delivered result: %+v", jobs)
	}
	p.Status = "delivering"
	if _, ok, err := g.record(ctx, p, "returned"); err == nil || ok {
		t.Fatal("restarted delivery on closed parent")
	}
}

func TestPeerArchiveRejectsForeignChild(t *testing.T) {
	ctx := t.Context()
	g, _ := peerArchiveFixture(t)
	p := seedPeerAttempt(t, g, "abc", "delivered", true)
	other, err := g.svc.OpenCase(ctx, "other", "unrelated", zone.Secure, 10, 1)
	if err != nil {
		t.Fatal(err)
	}
	foreign := peerGroup{svc: g.svc, c: other}
	if _, _, err := foreign.record(ctx, p, ""); err != nil {
		t.Fatal(err)
	}
	finishPeerParent(t, &foreign, caseflow.Closed)
	if err := g.svc.syncPeerArchives(ctx, other.ID); err == nil || peerMeta(g.svc, p).Archived {
		t.Fatal("unrelated case accepted as owner")
	}
}

func TestPeerArchiveConcurrentReconciliation(t *testing.T) {
	ctx := t.Context()
	g, _ := peerArchiveFixture(t)
	p := seedPeerAttempt(t, g, "ff", "delivered", false)
	finishPeerParent(t, g, caseflow.Verified)
	if _, err := g.svc.persistCaseArchive(g.c, true); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 5)
	for range 5 {
		go func() { done <- g.svc.recoverPeerArchives(ctx) }()
	}
	for range 5 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if meta := peerMeta(g.svc, p); !meta.Archived || meta.ArchivedByParent != g.c.ID {
		t.Fatal(meta)
	}
	if _, err := g.svc.SetCaseArchived(ctx, p.ChildCase, true); err != nil {
		t.Fatal(err)
	}
	if _, err := g.svc.SetCaseArchived(ctx, g.c.ID, false); err != nil {
		t.Fatal(err)
	}
	if meta := peerMeta(g.svc, p); !meta.Archived || meta.ArchivedByParent != "" {
		t.Fatal("independent archive overwritten", meta)
	}
}
