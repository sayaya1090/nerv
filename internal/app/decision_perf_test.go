package app

import (
	"context"
	"os"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
	"github.com/sayaya1090/nerv/internal/testutil/decisionfixture"
)

type measuredLedger struct {
	*jsonl.Store
	full, events, cases atomic.Int64
}

func (m *measuredLedger) ReadGlobal(ctx context.Context, r, z zone.Zone, q int64) ([]ledger.Event, error) {
	e, err := m.Store.ReadGlobal(ctx, r, z, q)
	if z == zone.Secure {
		m.events.Add(int64(len(e)))
		if q == 0 {
			m.full.Add(1)
		}
	}
	return e, err
}
func (m *measuredLedger) ReadGlobalDelta(ctx context.Context, r, z zone.Zone, q port.LedgerCursor) ([]ledger.Event, port.LedgerCursor, error) {
	e, c, err := m.Store.ReadGlobalDelta(ctx, r, z, q)
	if z == zone.Secure {
		m.events.Add(int64(len(e)))
		if q.Generation != c.Generation {
			m.full.Add(1)
		}
	}
	return e, c, err
}
func (m *measuredLedger) ReadCaseDelta(ctx context.Context, id string, q port.LedgerCursor) ([]ledger.Event, port.LedgerCursor, error) {
	e, c, err := m.Store.ReadCaseDelta(ctx, id, q)
	m.cases.Add(int64(len(e)))
	return e, c, err
}

func TestDecisionProjectionPerf(t *testing.T) {
	if os.Getenv("NERV_DECISION_PERF") != "1" {
		t.Skip("opt-in projection measurements")
	}
	for _, mode := range []string{"replay", "delta"} {
		st, err := jsonl.New(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		decisionfixture.Seed(t, st)
		m := &measuredLedger{Store: st}
		var svc *Service
		for _, scenario := range []string{"first", "repeat", "append", "concurrent"} {
			tabs := 1
			if scenario == "concurrent" {
				tabs = 4
			}
			var durations, bytes, allocs []int64
			m.full.Store(0)
			m.events.Store(0)
			for range 20 {
				if scenario == "first" {
					svc = NewService(m, nil)
				}
				if scenario == "append" || scenario == "concurrent" {
					if _, err := st.AppendGlobal(t.Context(), zone.Secure, ledger.Event{Type: ledger.ReleaseTestUpdated, Data: []byte(`{"release_id":"REL-PERF","zone":"secure","test_schedule":[{"milestone_id":"unit","status":"passed"}]}`)}); err != nil {
						t.Fatal(err)
					}
				}
				read := svc.AllResolvedDecisions
				if mode == "replay" {
					read = svc.replayAllDecisions
				}
				start := make(chan struct{})
				var wg sync.WaitGroup
				times := make([]int64, tabs)
				for i := range tabs {
					wg.Go(func() {
						<-start
						now := time.Now()
						got, err := read(t.Context())
						times[i] = time.Since(now).Nanoseconds()
						if err != nil || len(got) != 1 {
							t.Errorf("decisions=%d err=%v", len(got), err)
						}
					})
				}
				var a, b runtime.MemStats
				runtime.ReadMemStats(&a)
				close(start)
				wg.Wait()
				runtime.ReadMemStats(&b)
				durations = append(durations, times...)
				bytes = append(bytes, int64(b.TotalAlloc-a.TotalAlloc)/int64(tabs))
				allocs = append(allocs, int64(b.Mallocs-a.Mallocs)/int64(tabs))
			}
			slices.Sort(durations)
			slices.Sort(bytes)
			slices.Sort(allocs)
			t.Logf("%s %s ms %.3f/%.3f KiB %.2f/%.2f allocations %d/%d full=%d events=%d", mode, scenario, float64(durations[10*tabs-1])/1e6, float64(durations[19*tabs-1])/1e6, float64(bytes[9])/1024, float64(bytes[18])/1024, allocs[9], allocs[18], m.full.Load(), m.events.Load())
		}
	}
}
