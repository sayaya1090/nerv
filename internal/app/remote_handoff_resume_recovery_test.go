package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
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
	now := time.Date(2026, 12, 17, 2, 0, 0, 0, time.UTC)
	svc.peerMu.Lock()
	svc.remoteResumeNowFn = func() time.Time { return now }
	svc.peerMu.Unlock()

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

	// Before initial backoff elapses, poll must NOT immediately retry.
	if n := svc.PollPendingRemoteHandoffs(ctx); n != 0 {
		t.Fatalf("expected 0 retries before initial backoff elapses, got %d", n)
	}

	// Advance virtual clock past initial backoff -> retry fires once.
	now = now.Add(remoteResumeInitialBackoff)
	if n := svc.PollPendingRemoteHandoffs(ctx); n != 1 {
		t.Fatalf("expected PollPendingRemoteHandoffs to retry 1 failed resume after backoff, got %d", n)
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
	now = now.Add(time.Hour)
	if n := svc.PollPendingRemoteHandoffs(ctx); n != 0 {
		t.Fatalf("expected 0 pending resumes after retry, got %d", n)
	}
}

func TestRemoteResumeBackoffCapped(t *testing.T) {
	t.Parallel()
	wants := []struct {
		attempt int
		want    time.Duration
	}{
		{1, 10 * time.Second},
		{2, 20 * time.Second},
		{3, 40 * time.Second},
		{4, 80 * time.Second},
		{5, 160 * time.Second},
		{6, remoteResumeMaxBackoff},
		{20, remoteResumeMaxBackoff},
	}
	for _, tc := range wants {
		if got := remoteResumeBackoff(tc.attempt); got != tc.want {
			t.Fatalf("remoteResumeBackoff(%d) = %v, want %v", tc.attempt, got, tc.want)
		}
	}
}

func TestPollPendingRemoteHandoffsExponentialBackoffAndMaxAttemptEscalation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, nil)
	now := time.Date(2026, 12, 17, 3, 0, 0, 0, time.UTC)
	svc.peerMu.Lock()
	svc.remoteResumeNowFn = func() time.Time { return now }
	svc.peerMu.Unlock()

	c, err := svc.OpenCase(ctx, "CASE-BACKOFF-257", "지수 백오프 및 한도 도달 수신함 전환 검증", zone.Secure, 30, 1.0)
	if err != nil {
		t.Fatal(err)
	}

	transientErr := errors.New("transient delegate busy")
	retryCalls := 0
	svc.SetRemoteResumeCallback(func(caseID, seatID, sessionID string) {
		retryCalls++
		// Simulate persistent transient failure on every retry attempt.
		svc.recordFailedRemoteResume(caseID, seatID, sessionID, transientErr)
	})

	// Failure #1 (initial auto-resume failed): schedules retry after 10s.
	svc.recordFailedRemoteResume(c.ID, "magi", "sess-backoff", transientErr)

	expectedDelays := []time.Duration{
		10 * time.Second, // before attempt #2
		20 * time.Second, // before attempt #3
		40 * time.Second, // before attempt #4
		80 * time.Second, // before attempt #5 (reaches remoteResumeMaxAttempts -> escalates)
	}
	for i, delay := range expectedDelays {
		// 1 second before backoff expires -> must NOT retry.
		now = now.Add(delay - time.Second)
		if n := svc.PollPendingRemoteHandoffs(ctx); n != 0 {
			t.Fatalf("step %d: expected 0 retries before delay %v elapsed, got %d", i+1, delay, n)
		}
		// Exactly at backoff boundary -> must retry once.
		now = now.Add(time.Second)
		if n := svc.PollPendingRemoteHandoffs(ctx); n != 1 {
			t.Fatalf("step %d: expected 1 retry at delay %v, got %d", i+1, delay, n)
		}
	}
	if retryCalls != len(expectedDelays) {
		t.Fatalf("expected %d retries before exhaustion, got %d", len(expectedDelays), retryCalls)
	}

	// After max attempts reached, further polling must NEVER retry again.
	now = now.Add(24 * time.Hour)
	if n := svc.PollPendingRemoteHandoffs(ctx); n != 0 {
		t.Fatalf("expected 0 retries after max attempts exhausted, got %d", n)
	}

	// Case must be escalated to Decision Inbox with failure reason and manual retry_autonomous option.
	loaded, err := svc.LoadCase(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.State != caseflow.BlockedOnDecision {
		t.Fatalf("expected BlockedOnDecision after retry limit, got %s", loaded.State)
	}
	var decID string
	for _, d := range loaded.Decisions {
		if !d.Resolved && d.BlockingCase && strings.Contains(strings.Join(d.TriedAndEvidence, " "), "최대 재시도 한도") {
			decID = d.DecisionID
			break
		}
	}
	if decID == "" {
		t.Fatalf("expected unresolved inbox decision mentioning retry limit, got %+v", loaded.Decisions)
	}
	// Operator can manually resume from Inbox via retry_autonomous.
	if err := svc.ResolveDecision(ctx, c.ID, decID, "retry_autonomous"); err != nil {
		t.Fatalf("ResolveDecision(retry_autonomous): %v", err)
	}
	resumed, err := svc.LoadCase(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if resumed.State != caseflow.Coordinating {
		t.Fatalf("expected Coordinating after manual inbox resume, got %s", resumed.State)
	}
}

func TestRecordFailedRemoteResumePermanentErrorEscalatesImmediately(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, nil)
	now := time.Date(2026, 12, 17, 4, 0, 0, 0, time.UTC)
	svc.peerMu.Lock()
	svc.remoteResumeNowFn = func() time.Time { return now }
	svc.peerMu.Unlock()

	c, err := svc.OpenCase(ctx, "CASE-PERM-257", "영구 오류 즉시 수신함 전환 검증", zone.Secure, 30, 1.0)
	if err != nil {
		t.Fatal(err)
	}

	retryCalls := 0
	svc.SetRemoteResumeCallback(func(caseID, seatID, sessionID string) {
		retryCalls++
	})

	svc.recordFailedRemoteResume(c.ID, "ghost-seat", "sess-perm", errors.New(`unknown seat "ghost-seat"`))

	// Permanent error must NOT be queued for automatic retry.
	now = now.Add(time.Hour)
	if n := svc.PollPendingRemoteHandoffs(ctx); n != 0 || retryCalls != 0 {
		t.Fatalf("expected 0 automatic retries on permanent error, got n=%d calls=%d", n, retryCalls)
	}

	loaded, err := svc.LoadCase(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.State != caseflow.BlockedOnDecision {
		t.Fatalf("expected BlockedOnDecision on permanent error, got %s", loaded.State)
	}
	var decID string
	for _, d := range loaded.Decisions {
		if !d.Resolved && d.BlockingCase && strings.Contains(strings.Join(d.TriedAndEvidence, " "), "영구 오류") {
			decID = d.DecisionID
			break
		}
	}
	if decID == "" {
		t.Fatalf("expected unresolved inbox decision mentioning permanent error, got %+v", loaded.Decisions)
	}
	if err := svc.ResolveDecision(ctx, c.ID, decID, "retry_autonomous"); err != nil {
		t.Fatalf("ResolveDecision(retry_autonomous): %v", err)
	}
}
