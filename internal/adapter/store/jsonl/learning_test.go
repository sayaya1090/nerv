package jsonl

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/dossier"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestRetryCaseLearningAfterPublicationFailure(t *testing.T) {
	ctx := context.Background()
	st, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	d := dossier.New("billing", "backend-dev", zone.Secure)
	if err := st.SaveDossier(ctx, d); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(st.Root(), "ledger", "secure", "global.jsonl.lock")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	apply := func(d *dossier.RoleDossier) ([]ledger.Event, error) {
		d.MarkCaseCompleted(nil, 1)
		receipt := ledger.Event{Type: ledger.ReflectionRecorded, Data: json.RawMessage(`{"seat_id":"billing"}`)}
		return []ledger.Event{receipt, receipt, receipt}, nil
	}
	if err := st.ApplyCaseLearning(ctx, "billing", zone.Secure, "CASE-1", apply); err == nil {
		t.Fatal("expected publication failure")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	// Simulate a crash after one of three identical receipts was appended.
	_, err = st.AppendGlobal(ctx, zone.Secure, ledger.Event{Type: ledger.ReflectionRecorded, CaseID: "CASE-1", Data: json.RawMessage(`{"seat_id":"billing"}`)})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := st.ApplyCaseLearning(ctx, "billing", zone.Secure, "CASE-1", apply); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	got, err := st.LoadDossier(ctx, "billing", zone.Secure)
	if err != nil || got.Maturity.CompletedCases != 1 {
		t.Fatal("duplicate or missing learning", err)
	}
	history, err := st.ReadGlobal(ctx, zone.Secure, zone.Secure, 0)
	if err != nil || len(history) != 3 {
		t.Fatal("duplicate or missing receipt", err)
	}
}
