package app

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type fakeStalePrunerCellProvider struct {
	port.CellProvider
	checked map[string]bool
	prunedB int
	prunedW int
}

func (f *fakeStalePrunerCellProvider) PruneStaleWorkBranches(_ context.Context, isCaseActive func(caseID string) bool) (int, int, error) {
	f.checked = map[string]bool{}
	for _, cid := range []string{"CASE-ACTIVE", "CASE-VERIFIED", "CASE-UNKNOWN"} {
		f.checked[cid] = isCaseActive(cid)
		if !f.checked[cid] {
			f.prunedB++
		}
	}
	return f.prunedB, f.prunedW, nil
}

func TestPruneStaleWorktreesAndBranches_ClassifiesActiveVsTerminatedCases(t *testing.T) {
	ctx := context.Background()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	pruner := &fakeStalePrunerCellProvider{prunedW: 1}
	svc := NewService(store, nil).WithExecutionEngine(pruner, nil, nil)

	// Open an active case and a verified (terminal) case
	if _, err := svc.OpenCase(ctx, "CASE-ACTIVE", "active", zone.Secure, 30, 5.0); err != nil {
		t.Fatalf("OpenCase active: %v", err)
	}
	cVer, err := svc.OpenCase(ctx, "CASE-VERIFIED", "done", zone.Secure, 30, 5.0)
	if err != nil {
		t.Fatalf("OpenCase verified: %v", err)
	}
	bMoved, _ := json.Marshal(hillMovedPayload{From: cVer.State, To: caseflow.Verified})
	if _, err := store.AppendCase(ctx, cVer.ID, ledger.Event{
		Type:   ledger.HillMoved,
		Zone:   zone.Secure,
		CaseID: cVer.ID,
		Data:   bMoved,
	}); err != nil {
		t.Fatalf("AppendCase HillMoved: %v", err)
	}

	b, w := svc.PruneStaleWorktreesAndBranches(ctx)
	if b != 2 || w != 1 {
		t.Fatalf("expected prunedBranches=2, prunedWorktrees=1, got b=%d w=%d", b, w)
	}
	if !pruner.checked["CASE-ACTIVE"] {
		t.Fatalf("expected CASE-ACTIVE to be classified as active")
	}
	if pruner.checked["CASE-VERIFIED"] {
		t.Fatalf("expected CASE-VERIFIED to be classified as inactive (prunable)")
	}
	if pruner.checked["CASE-UNKNOWN"] {
		t.Fatalf("expected CASE-UNKNOWN to be classified as inactive (prunable)")
	}
}
