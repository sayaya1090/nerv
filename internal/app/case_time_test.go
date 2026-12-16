package app

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestExhaustedCaseRequiresTimeExtensionBeforeAnotherTurn(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := NewService(store, nil)
	c, err := s.OpenCase(ctx, "parent", "review", zone.Secure, 45, 2)
	if err != nil {
		t.Fatal(err)
	}
	// Older retries could overspend the limit one minute at a time.
	move, _ := json.Marshal(hillMovedPayload{To: caseflow.Coordinating, SpentMinutes: 47})
	if _, err = store.AppendCase(ctx, c.ID, ledger.Event{Type: ledger.HillMoved, CaseID: c.ID, Zone: c.Zone, Data: move}); err != nil {
		t.Fatal(err)
	}
	c, err = s.LoadCase(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	owner := archetype.Seat{SeatID: "lead", Zone: c.Zone}
	run := func(call func(context.Context, string) (port.RunOutput, error)) error {
		_, err := s.withCasePeers(ctx, c, owner, "original", "review", "turn", port.Cell{}, "continue", call)
		return err
	}
	if err = run(func(context.Context, string) (port.RunOutput, error) {
		t.Fatal("dispatched without time")
		return port.RunOutput{}, nil
	}); !errors.Is(err, errCaseTimeExhausted) {
		t.Fatal(err)
	}
	for range 2 {
		if _, err = s.pauseForCaseTime(ctx, c, owner.SeatID, "original", 0); err != nil {
			t.Fatal(err)
		}
	}
	c, err = s.LoadCase(ctx, c.ID)
	if err != nil || len(c.Decisions) != 1 || c.State != caseflow.BlockedOnDecision {
		t.Fatalf("budget pause: %+v %v", c, err)
	}
	for id, d := range c.Decisions {
		if d.Kind != caseflow.KindBudgetTripped {
			t.Fatal(d.Kind)
		}
		if err = s.ResolveDecision(ctx, c.ID, id, "extend_15m"); err != nil {
			t.Fatal(err)
		}
	}
	c, err = s.LoadCase(ctx, c.ID)
	if err != nil || c.AssignedSession != "original" || c.Appetite.MaxMinutes != 60 || c.Appetite.SpentMinutes != 47 {
		t.Fatalf("after extension: %+v %v", c, err)
	}
	if err = run(func(turn context.Context, _ string) (port.RunOutput, error) {
		end, ok := turn.Deadline()
		if !ok || time.Until(end) < 12*time.Minute || time.Until(end) > 13*time.Minute {
			t.Fatal("incorrect remaining time")
		}
		return port.RunOutput{Text: "ok"}, nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestCaseTimeDeadlineIsDistinctFromHarnessTimeout(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		store, err := jsonl.New(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		s := NewService(store, nil)
		c, err := s.OpenCase(t.Context(), "deadline", "check", zone.Secure, 1, 1)
		if err != nil {
			t.Fatal(err)
		}
		seat := archetype.Seat{SeatID: "lead", Zone: c.Zone}
		for _, wait := range []bool{false, true} {
			_, err := s.withCasePeers(t.Context(), c, seat, "original", "review", "run", port.Cell{}, "check", func(turn context.Context, _ string) (port.RunOutput, error) {
				if wait {
					<-turn.Done()
				}
				return port.RunOutput{}, context.DeadlineExceeded
			})
			if errors.Is(err, errCaseTimeExhausted) != wait {
				t.Fatalf("case deadline=%t, got %v", wait, err)
			}
		}
	})
}
