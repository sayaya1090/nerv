package delegate

import (
	"context"
	"path/filepath"
	"testing"
)

func TestCLIDelegate_CloseWorkersForHome_TargetsOnlyMatchingSeat(t *testing.T) {
	t.Parallel()

	base := t.TempDir()
	seatAHome := filepath.Join(base, "session-homes", "secure", "agy-seat-a")
	seatASub := filepath.Join(seatAHome, "ws-123")
	seatBHome := filepath.Join(base, "session-homes", "secure", "agy-seat-b")

	newFakeWorker := func() *consultWorker {
		ctx, stop := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			<-ctx.Done()
			close(done)
		}()
		return &consultWorker{ctx: ctx, stop: stop, done: done}
	}

	wA1 := newFakeWorker()
	wA2 := newFakeWorker()
	wB := newFakeWorker()
	defer wB.stop()

	d := &CLIDelegate{
		workers: map[string]*consultWorker{
			seatAHome: wA1,
			seatASub:  wA2,
			seatBHome: wB,
		},
	}

	stopped := d.CloseWorkersForHome(seatAHome)
	if stopped != 2 {
		t.Fatalf("CloseWorkersForHome(seatAHome) = %d, want 2", stopped)
	}
	select {
	case <-wA1.done:
	default:
		t.Fatal("expected wA1 to be stopped")
	}
	select {
	case <-wA2.done:
	default:
		t.Fatal("expected nested worker wA2 to be stopped")
	}
	select {
	case <-wB.done:
		t.Fatal("unrelated seat worker wB must NOT be stopped")
	default:
	}

	// consultOnlyDelegate forwards CloseWorkersForHome to inner CLIDelegate.
	wrapped := &consultOnlyDelegate{inner: d}
	if got := wrapped.CloseWorkersForHome(seatBHome); got != 1 {
		t.Fatalf("consultOnlyDelegate.CloseWorkersForHome(seatBHome) = %d, want 1", got)
	}
	select {
	case <-wB.done:
	default:
		t.Fatal("expected wB to be stopped via consultOnlyDelegate")
	}
}
