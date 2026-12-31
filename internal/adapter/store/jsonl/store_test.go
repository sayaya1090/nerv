package jsonl_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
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

func TestPerStreamRWMutexConcurrentCaseReadWrite(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	const (
		numCases     = 12
		eventsPerSet = 25
	)
	var wg sync.WaitGroup
	for cIdx := range numCases {
		caseID := fmt.Sprintf("CASE-CONC-%02d", cIdx)
		// Concurrent writer per case
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			for i := range eventsPerSet {
				if _, err := st.AppendCase(ctx, id, ledger.Event{
					Type:   ledger.EvidenceRecorded,
					CaseID: id,
					Zone:   zone.Secure,
					Data:   json.RawMessage(fmt.Sprintf(`{"n":%d}`, i)),
				}); err != nil {
					t.Errorf("AppendCase(%s, %d): %v", id, i, err)
					return
				}
			}
		}(caseID)

		// Concurrent readers per case exercising RLock fast-path and incremental tail reads
		for range 3 {
			wg.Add(1)
			go func(id string) {
				defer wg.Done()
				var cursor int64
				for range eventsPerSet * 2 {
					evs, err := st.ReadCase(ctx, id, cursor)
					if err != nil {
						t.Errorf("ReadCase(%s, %d): %v", id, cursor, err)
						return
					}
					for _, ev := range evs {
						if ev.Seq <= cursor {
							t.Errorf("non-monotonic seq for %s: got %d <= cursor %d", id, ev.Seq, cursor)
							return
						}
						cursor = ev.Seq
					}
				}
			}(caseID)
		}
	}
	wg.Wait()

	for cIdx := range numCases {
		caseID := fmt.Sprintf("CASE-CONC-%02d", cIdx)
		all, err := st.ReadCase(ctx, caseID, 0)
		if err != nil {
			t.Fatalf("final ReadCase(%s): %v", caseID, err)
		}
		if len(all) != eventsPerSet {
			t.Fatalf("case %s: expected %d events, got %d", caseID, eventsPerSet, len(all))
		}
		// Tail read at latest seq must return empty slice without error
		tail, err := st.ReadCase(ctx, caseID, int64(eventsPerSet))
		if err != nil || len(tail) != 0 {
			t.Fatalf("case %s tail at latest seq: got len=%d err=%v", caseID, len(tail), err)
		}
		// Tail read of last 5 events must return exact seqs 21..25
		last5, err := st.ReadCase(ctx, caseID, int64(eventsPerSet-5))
		if err != nil || len(last5) != 5 || last5[0].Seq != int64(eventsPerSet-4) || last5[4].Seq != int64(eventsPerSet) {
			t.Fatalf("case %s last 5 tail mismatch: len=%d err=%v", caseID, len(last5), err)
		}
	}
}

func TestExternalStoreAppendImmediatelyDetectedByWarmCache(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()

	stReader, err := jsonl.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	stWriter, err := jsonl.New(dir)
	if err != nil {
		t.Fatal(err)
	}

	// Warm stReader cache with initial event.
	if _, err := stReader.AppendCase(ctx, "CASE-EXT-1", ledger.Event{
		Type:   ledger.CaseOpened,
		CaseID: "CASE-EXT-1",
		Zone:   zone.Secure,
		Data:   json.RawMessage(`{"goal":"initial"}`),
	}); err != nil {
		t.Fatal(err)
	}
	evs1, err := stReader.ReadCase(ctx, "CASE-EXT-1", 0)
	if err != nil || len(evs1) != 1 || evs1[0].Seq != 1 {
		t.Fatalf("expected 1 initial event, got len=%d err=%v", len(evs1), err)
	}

	// Independent store instance appends 2 more events to the same file.
	if _, err := stWriter.AppendCase(ctx, "CASE-EXT-1",
		ledger.Event{Type: ledger.EvidenceRecorded, CaseID: "CASE-EXT-1", Zone: zone.Secure, Data: json.RawMessage(`{"step":1}`)},
		ledger.Event{Type: ledger.EvidenceRecorded, CaseID: "CASE-EXT-1", Zone: zone.Secure, Data: json.RawMessage(`{"step":2}`)},
	); err != nil {
		t.Fatal(err)
	}

	// Warm stReader MUST immediately detect the size growth and return only delta seq 2..3.
	delta, err := stReader.ReadCase(ctx, "CASE-EXT-1", 1)
	if err != nil {
		t.Fatalf("ReadCase delta after external append: %v", err)
	}
	if len(delta) != 2 || delta[0].Seq != 2 || delta[1].Seq != 3 {
		t.Fatalf("expected delta seqs [2, 3], got %+v", delta)
	}
}

func TestPeerVerificationSequenceGuards(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	s, e := jsonl.New(dir)
	if e != nil {
		t.Fatal(e)
	}
	writer, e := jsonl.New(dir)
	if e != nil {
		t.Fatal(e)
	}
	ev := ledger.Event{CaseID: "CASE-test", Zone: zone.Secure, Type: ledger.PeerWorkUpdated}
	if _, e = writer.AppendCase(ctx, ev.CaseID, ev); e != nil {
		t.Fatal(e)
	}
	if _, e = writer.AppendGlobal(ctx, zone.Secure, ledger.Event{Type: ledger.ReleasePlanned}); e != nil {
		t.Fatal(e)
	}
	if e = s.AppendPeerVerification(ctx, 1, 1, ev); e != nil {
		t.Fatal(e)
	}
	if e = s.AppendPeerVerification(ctx, 1, 1, ev); !errors.Is(e, port.ErrLedgerSeqConflict) {
		t.Fatal(e)
	}
	if _, e = writer.AppendGlobal(ctx, zone.Secure, ledger.Event{Type: ledger.ReleasePlanned}); e != nil {
		t.Fatal(e)
	}
	if e = s.AppendPeerVerification(ctx, 2, 1, ev); !errors.Is(e, port.ErrLedgerSeqConflict) {
		t.Fatal(e)
	}
	if events, e := writer.ReadCase(ctx, ev.CaseID, 0); e != nil || len(events) != 2 {
		t.Fatal(len(events), e)
	}
}
