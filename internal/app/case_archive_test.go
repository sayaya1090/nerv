package app

import (
	"encoding/json"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestArchiveUnassignedAtRiskCase(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := NewService(store, nil)
	c, err := s.OpenCase(ctx, "risk", "unassigned review", zone.Secure, 5, 1)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(hillMovedPayload{From: c.State, To: caseflow.AtRisk})
	if _, err := store.AppendCase(ctx, c.ID, ledger.Event{Type: ledger.HillMoved, Zone: c.Zone, CaseID: c.ID, Data: raw}); err != nil {
		t.Fatal(err)
	}
	_, finish := s.registerActiveRun(ctx, ActiveRunInfo{RunID: "busy", CaseID: c.ID, Zone: c.Zone})
	_, err = s.SetCaseArchived(ctx, c.ID, true)
	finish()
	if err == nil {
		t.Fatal("archived a live unassigned case")
	}
	for _, want := range []bool{true, false} {
		if _, err := s.SetCaseArchived(ctx, c.ID, want); err != nil {
			t.Fatal(err)
		}
		if meta := s.GetCaseArchive(c.ID, c.Zone, c.Zone); meta.Archived != want {
			t.Fatalf("archive flag %+v", meta)
		}
	}
	c, err = s.LoadCase(ctx, c.ID)
	if err != nil || c.State != caseflow.AtRisk {
		t.Fatalf("case after restore: %+v %v", c, err)
	}
	c.AssignedSeat = "working-seat"
	if CanArchiveCase(c, false) {
		t.Fatal("assigned at-risk case unexpectedly eligible")
	}
}
