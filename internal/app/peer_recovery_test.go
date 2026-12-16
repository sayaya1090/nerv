package app

import (
	"context"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestRecoverChildOutcomeBeforeParentReceipt(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := NewService(store, nil)
	c, err := s.OpenCase(ctx, "parent", "review", zone.Secure, 5, 1)
	if err != nil {
		t.Fatal(err)
	}
	owner := archetype.Seat{SeatID: "lead", Zone: c.Zone}
	g := peerGroup{svc: s, c: c}
	p := PeerWork{ID: "job", ChildCase: "child", From: "lead", FromSession: "original", Step: "review", To: "helper", Request: "check", Status: "running"}
	if _, _, err := g.record(ctx, p, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := g.ensureChild(ctx, p); err != nil {
		t.Fatal(err)
	}
	p.Status = "returned"
	p.Result = "already verified"
	if err := g.moveChild(ctx, p, caseflow.Verified); err != nil {
		t.Fatal(err)
	}
	// The child finished, but the parent process died before updating its running record.
	s = NewService(store, nil)
	calls := 0
	_, err = s.withCasePeers(ctx, c, owner, "original", "review", "resume", port.Cell{}, "continue", func(_ context.Context, msg string) (port.RunOutput, error) {
		calls++
		if !strings.Contains(msg, p.Result) {
			t.Fatalf("missing child outcome: %s", msg)
		}
		return port.RunOutput{Text: "incorporated"}, nil
	})
	if err != nil || calls != 1 {
		t.Fatalf("turns=%d err=%v", calls, err)
	}
	evs, err := store.ReadCase(ctx, c.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	jobs := CasePeerWork(evs)
	if len(jobs) != 1 || jobs[0].Status != "delivered" {
		t.Fatalf("%+v", jobs)
	}
}
