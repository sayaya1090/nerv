package app

import (
	"errors"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"testing"
)

func TestRunInterruptIsTargetedAndStaleTargetCannotParkCase(t *testing.T) {
	ctx := t.Context()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(store, nil)
	c, err := svc.OpenCase(ctx, "CASE-950", "parallel work", zone.Secure, 10, 2)
	if err != nil {
		t.Fatal(err)
	}
	first, cleanup := svc.registerActiveRun(ctx, ActiveRunInfo{RunID: "first", CaseID: c.ID, Zone: c.Zone, Mode: RunModeInvestigate})
	defer cleanup()
	sibling, end := svc.registerActiveRun(ctx, ActiveRunInfo{RunID: "sibling", CaseID: c.ID, Zone: c.Zone, Mode: RunModePeer})
	defer end()
	go func() { <-first.Done(); cleanup() }()
	req := SteerCaseRequest{CaseID: c.ID, Action: "interrupt", RunID: "first", OnlyTargetRun: true}
	res, err := svc.SteerCase(ctx, req)
	if err != nil || res.InterruptedCount != 1 || first.Err() == nil || sibling.Err() != nil {
		t.Fatalf("interrupt=%+v err=%v sibling=%v", res, err, sibling.Err())
	}
	if _, err := svc.SteerCase(ctx, req); !errors.Is(err, ErrInterruptUnconfirmed) {
		t.Fatalf("stale request: %v", err)
	}
	after, err := svc.LoadCase(ctx, c.ID)
	if err != nil || after.State != c.State || sibling.Err() != nil {
		t.Fatalf("case=%+v sibling=%v err=%v", after, sibling.Err(), err)
	}
}

func TestDockDirectiveScopeAndSingleConsumption(t *testing.T) {
	svc := NewService(nil, nil)
	r := ActiveRunInfo{RunID: "r", RequestID: "q", Mode: "consult", WorkspaceID: "a", Zone: zone.Secure, SeatID: "s", SessionID: "private"}
	_, finish := svc.registerActiveRun(t.Context(), r)
	defer finish()
	if !svc.QueueDockDirective(r, "first") {
		t.Fatal("queue rejected")
	}
	finish()
	if svc.QueueDockDirective(r, "late") {
		t.Fatal("stale run accepted")
	}
	if svc.takeDockDirective("b", "s", "private") != "" || svc.takeDockDirective("a", "s", "other") != "" || svc.takeDockDirective("a", "s", "private") != "first" || svc.takeDockDirective("a", "s", "private") != "" {
		t.Fatal("directive scope or consumption mismatch")
	}
}
