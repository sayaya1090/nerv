package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestPollPendingRemoteHandoffsRetriesFailedAutoResume(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, nil)
	c, err := svc.OpenCase(ctx, "CASE-RESUME-RETRY", "recover failed remote auto-resume", zone.Secure, 30, 1.0)
	if err != nil {
		t.Fatal(err)
	}

	// Simulate an auto-resume failure recorded after a remote handoff reply was persisted.
	svc.recordFailedRemoteResume(c.ID, "magi", "sess-1", errors.New("transient delegate busy"))

	resumedCh := make(chan string, 1)
	svc.peerMu.Lock()
	svc.remoteResumeFn = func(caseID, seatID, sessionID string) {
		resumedCh <- caseID + "|" + seatID + "|" + sessionID
	}
	svc.peerMu.Unlock()

	if n := svc.PollPendingRemoteHandoffs(ctx); n != 1 {
		t.Fatalf("expected PollPendingRemoteHandoffs to retry 1 failed resume, got %d", n)
	}
	select {
	case got := <-resumedCh:
		if got != "CASE-RESUME-RETRY|magi|sess-1" {
			t.Fatalf("unexpected resumed tuple: %q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("expected failed remote resume to be retried on PollPendingRemoteHandoffs")
	}
	// Subsequent poll must not re-fire once drained.
	if n := svc.PollPendingRemoteHandoffs(ctx); n != 0 {
		t.Fatalf("expected 0 pending resumes after retry, got %d", n)
	}
}
