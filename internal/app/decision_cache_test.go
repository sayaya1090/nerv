package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func decisionStore(t *testing.T, root string) *jsonl.Store {
	t.Helper()
	st, err := jsonl.New(root)
	if err != nil {
		t.Fatal(err)
	}
	return st
}
func decisionEvent(t *testing.T, k ledger.Type, v any) ledger.Event {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return ledger.Event{Type: k, Data: b, Zone: zone.Secure}
}
func decisionPair(t *testing.T, id, cid string, kind caseflow.DecisionKind) []ledger.Event {
	d := caseflow.DecisionItem{DecisionID: id, CaseID: cid, Kind: kind, RefID: "REL", Zone: zone.Secure, Headline: "request", TriedAndEvidence: []string{"test"}, Options: []caseflow.DecisionOption{{OptionID: "approve"}}}
	events := []ledger.Event{decisionEvent(t, ledger.DecisionRequested, d), decisionEvent(t, ledger.DecisionResolved, decisionResolvedPayload{DecisionID: id, Action: "approve"})}
	for i := range events {
		events[i].CaseID = cid
	}
	return events
}
func appendSecureEvents(t *testing.T, st *jsonl.Store, events ...ledger.Event) {
	t.Helper()
	if _, err := st.AppendGlobal(t.Context(), zone.Secure, events...); err != nil {
		t.Fatal(err)
	}
}
func TestDecisionCacheFullReplay(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	st := decisionStore(t, root)
	outside := decisionStore(t, root)
	svc := NewService(st, nil)
	check := func() decisionMap {
		t.Helper()
		fresh := NewService(decisionStore(t, root), nil)
		want, err := fresh.replayAllDecisions(ctx)
		if err != nil {
			t.Fatal(err)
		}
		got, err := svc.AllResolvedDecisions(ctx)
		if err != nil || !maps.Equal(got, want) {
			t.Fatalf("got %+v (%v), want %+v", got, err, want)
		}
		return got
	}
	check()
	appendSecureEvents(t, st, decisionPair(t, "waive", "", caseflow.KindMilestoneWaive)...)
	appendSecureEvents(t, st, decisionPair(t, "deploy", "", caseflow.KindDeployApprove)...)
	if len(check()) != 2 {
		t.Fatal("missing approvals")
	}
	r := delivery.Release{ReleaseID: "REL", Zone: zone.Secure, TestSchedule: []delivery.TestMilestone{{MilestoneID: "ms", Status: delivery.MilestoneWaived, WaiveDecisionID: "waive"}}}
	apply := func(k ledger.Type, key, want string) {
		t.Helper()
		appendSecureEvents(t, outside, decisionEvent(t, k, r))
		if got := check()[key].ConsumedByEntity; got != want {
			t.Fatalf("%s consumed by %q want %q", key, got, want)
		}
	}
	apply(ledger.ReleasePlanned, "waive", "REL:ms")
	r.TestSchedule[0].Status = delivery.MilestoneFailed
	apply(ledger.ReleaseTestUpdated, "waive", "revoked:REL:ms")
	r.TestSchedule[0].Status = delivery.MilestoneWaived
	apply(ledger.ReleaseTestUpdated, "waive", "revoked:REL:ms")
	r.Deployment.DeployDecisionID = "deploy"
	r.DeploymentReceipts = []delivery.DeploymentReceipt{{Environment: delivery.EnvStaging}}
	apply(ledger.ReleaseDeployed, "deploy", "")
	r.DeploymentReceipts[0].Environment = delivery.EnvProduction
	apply(ledger.ReleaseDeployed, "deploy", "REL")
	apply(ledger.ReleaseRolledBack, "deploy", "rolled_back:REL")
	r.Deployment.DeployDecisionID = "dec_late"
	apply(ledger.ReleaseDeployed, "dec_late", "")
	const cid = "CASE-1"
	if _, err := svc.OpenCase(ctx, cid, "demo", zone.Secure, 30, 5); err != nil {
		t.Fatal(err)
	}
	check()
	path := filepath.Join(root, "cases", cid, "events.jsonl")
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := outside.AppendCase(ctx, cid, decisionPair(t, "dec_late", cid, caseflow.KindDeployApprove)...); err != nil {
		t.Fatal(err)
	}
	if check()["dec_late"].ConsumedByEntity != "REL" {
		t.Fatal("consumption lost after case change")
	}
	if _, err := outside.AppendGlobal(ctx, zone.Open, ledger.Event{Zone: zone.Open, Type: ledger.ReleaseRolledBack, Data: decisionEvent(t, ledger.ReleaseRolledBack, r).Data}); err != nil {
		t.Fatal(err)
	}
	check()
	svc = NewService(decisionStore(t, root), nil)
	check()
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	if _, ok := check()["dec_late"]; ok {
		t.Fatal("stale decision after shrink")
	}
	if err := os.RemoveAll(filepath.Dir(path)); err != nil {
		t.Fatal(err)
	}
	check()
}

func TestDecisionCacheRewriteAndRecovery(t *testing.T) {
	root := t.TempDir()
	st := decisionStore(t, root)
	svc := NewService(st, nil)
	appendSecureEvents(t, st, decisionPair(t, "deploy", "", caseflow.KindDeployApprove)...)
	path := filepath.Join(root, "ledger", "secure", "global.jsonl")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	check := func(action string) {
		t.Helper()
		got, err := svc.AllResolvedDecisions(t.Context())
		if action == "error" {
			if err == nil || got != nil {
				t.Fatalf("unsafe result %v %v", got, err)
			}
			return
		}
		want, e := NewService(decisionStore(t, root), nil).replayAllDecisions(t.Context())
		if err != nil || e != nil || !maps.Equal(got, want) || got["deploy"].SelectedOption != action {
			t.Fatalf("got %v want %v errors %v %v", got, want, err, e)
		}
	}
	write := func(name string, data []byte) {
		t.Helper()
		if err := os.WriteFile(name, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	check("approve")
	after := bytes.ReplaceAll(before, []byte("approve"), []byte("decline"))
	write(path+".new", after)
	if err := os.Rename(path+".new", path); err != nil {
		t.Fatal(err)
	}
	check("decline")
	write(path, before)
	check("approve")
	write(path, append(bytes.Clone(after), '\n'))
	check("decline")
	write(path, bytes.Replace(before, []byte(`"seq":2`), []byte(`"seq":4`), 1))
	check("error")
	write(path, before)
	check("approve")
	write(path, append(bytes.Clone(before), '{'))
	check("error")
	write(path, before)
	check("approve")
	appendSecureEvents(t, st, decisionEvent(t, ledger.ReleaseTestUpdated, "invalid"))
	check("error")
	write(path, before)
	check("approve")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	check("")
	if _, _, err := st.ReadGlobalDelta(t.Context(), zone.Open, zone.Secure, port.LedgerCursor{}); !errors.Is(err, jsonl.ErrLedgerZoneDenied) {
		t.Fatal("secure ledger readable from open")
	}
}

type blockedDecisionStore struct {
	*measuredLedger
	once            sync.Once
	entered, resume chan struct{}
	fail            atomic.Bool
}

func (b *blockedDecisionStore) ReadGlobalDelta(ctx context.Context, r, z zone.Zone, q port.LedgerCursor) ([]ledger.Event, port.LedgerCursor, error) {
	if z == zone.Secure && b.fail.Swap(false) {
		return nil, q, errors.New("read failed")
	}
	e, c, err := b.measuredLedger.ReadGlobalDelta(ctx, r, z, q)
	if z == zone.Secure {
		b.once.Do(func() { close(b.entered); <-b.resume })
	}
	return e, c, err
}
func TestDecisionCacheConcurrent(t *testing.T) {
	st := &blockedDecisionStore{measuredLedger: &measuredLedger{Store: decisionStore(t, t.TempDir())}, entered: make(chan struct{}), resume: make(chan struct{})}
	svc := NewService(st, nil)
	appendSecureEvents(t, st.Store, decisionPair(t, "deploy", "", caseflow.KindDeployApprove)...)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := svc.AllResolvedDecisions(ctx); done <- err }()
	<-st.entered
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	r := delivery.Release{ReleaseID: "REL"}
	r.Deployment.DeployDecisionID = "deploy"
	appendSecureEvents(t, st.Store, decisionEvent(t, ledger.ReleaseRolledBack, r))
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			got, err := svc.AllResolvedDecisions(t.Context())
			if err != nil || got["deploy"].ConsumedByEntity != "rolled_back:REL" {
				t.Errorf("stale: %v %v", got, err)
			}
			delete(got, "deploy")
		})
	}
	close(st.resume)
	wg.Wait()
	got, err := svc.AllResolvedDecisions(t.Context())
	if err != nil || len(got) != 1 || st.full.Load() != 1 || st.events.Load() != 3 {
		t.Fatalf("got %v err %v full %d events %d", got, err, st.full.Load(), st.events.Load())
	}
	st.fail.Store(true)
	if got, err := svc.AllResolvedDecisions(t.Context()); err == nil || got != nil {
		t.Fatal("returned stale result on error")
	}
	if got, err := svc.AllResolvedDecisions(t.Context()); err != nil || len(got) != 1 || st.full.Load() != 2 {
		t.Fatal("failed to recover")
	}
}

func TestDecisionCacheCaseDeltaAndEnvironment(t *testing.T) {
	ctx := t.Context()
	m := &measuredLedger{Store: decisionStore(t, t.TempDir())}
	svc := NewService(m, nil)
	for _, id := range []string{"CASE-1", "CASE-2"} {
		if _, err := svc.OpenCase(ctx, id, "test", zone.Secure, 30, 5); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.AllResolvedDecisions(ctx); err != nil {
		t.Fatal(err)
	}
	m.cases.Store(0)
	if _, err := svc.AllResolvedDecisions(ctx); err != nil || m.cases.Load() != 0 {
		t.Fatal("unchanged cases replayed", err)
	}
	external := decisionStore(t, m.Root())
	if _, err := external.AppendCase(ctx, "CASE-2", decisionPair(t, "dec_rollout", "CASE-2", caseflow.KindDeployApprove)...); err != nil {
		t.Fatal(err)
	}
	r := delivery.Release{ReleaseID: "REL", State: delivery.ReleaseDeploying, Zone: zone.Secure}
	r.Deployment.DeployDecisionID = "dec_rollout"
	r.Deployment.Rollout = &delivery.Rollout{StageID: "stage"}
	appendSecureEvents(t, external, decisionEvent(t, ledger.ReleaseTestUpdated, r))
	for _, env := range []delivery.DeployEnvironment{delivery.EnvStaging, delivery.EnvProduction, delivery.EnvStaging} {
		projects := map[string]delivery.Project{"stage": {Zone: zone.Secure, DefaultEnvironment: env}}
		got, err := svc.WithProjects(projects).AllResolvedDecisions(ctx)
		want, e := NewService(decisionStore(t, m.Root()), nil).WithProjects(projects).replayAllDecisions(ctx)
		if err != nil || e != nil || !maps.Equal(got, want) || len(got) != 1 || (got["dec_rollout"].ConsumedByEntity == "REL") != (env == delivery.EnvProduction) {
			t.Fatalf("environment %s got %v want %v errors %v %v", env, got, want, err, e)
		}
	}
	if m.cases.Load() != 2 || m.events.Load() != 1 {
		t.Fatalf("unexpected replay cases=%d global=%d", m.cases.Load(), m.events.Load())
	}
}
