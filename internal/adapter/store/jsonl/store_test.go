package jsonl_test

import (
	"context"
	"encoding/json"
	"sync"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestMultiInstanceFlockAppendAndSparseIndexSeek(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()

	// Two independent Store instances (simulating nerv CLI + cmd/nerv-web BFF sharing .nerv/state)
	// appending concurrently MUST coordinate via OS flock and produce strictly unique Seq 1..250!
	stA, err := jsonl.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	stB, err := jsonl.New(dir)
	if err != nil {
		t.Fatal(err)
	}

	const perStore = 125
	var wg sync.WaitGroup
	wg.Add(2)
	appendWorker := func(st *jsonl.Store, actor string) {
		defer wg.Done()
		for range perStore {
			if _, err := st.AppendGlobal(ctx, zone.Secure, ledger.Event{
				Type:  ledger.SeatProvisioned,
				Actor: ledger.Actor{Kind: "coordinator", ID: actor},
				Data:  json.RawMessage(`{"seat_id":"orders-api"}`),
			}); err != nil {
				t.Errorf("AppendGlobal(%s): %v", actor, err)
			}
		}
	}
	go appendWorker(stA, "cli")
	go appendWorker(stB, "web")
	wg.Wait()

	// Fresh cold Store reading fromSeq=210 uses sparse .idx.json checkpoint seek and returns exact tail 211..250.
	stCold, err := jsonl.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	tail, err := stCold.ReadGlobal(ctx, zone.Secure, zone.Secure, 210)
	if err != nil {
		t.Fatal(err)
	}
	if len(tail) != 40 || tail[0].Seq != 211 || tail[len(tail)-1].Seq != 250 {
		t.Fatalf("expected tail seqs 211..250 (40 events), got len=%d first=%+v", len(tail), tail)
	}

	all, err := stCold.ReadGlobal(ctx, zone.Secure, zone.Secure, 0)
	if err != nil || len(all) != 250 {
		t.Fatalf("expected 250 monotonic events across independent stores, got %d err=%v", len(all), err)
	}
	for i, ev := range all {
		if ev.Seq != int64(i+1) {
			t.Fatalf("duplicate or out-of-order seq at %d: got %d", i, ev.Seq)
		}
	}
}
