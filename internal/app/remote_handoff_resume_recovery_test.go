package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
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

func appendPendingRemoteHandoffForTest(t *testing.T, ctx context.Context, st port.LedgerStore, caseID string, z zone.Zone, pw PeerWork) {
	t.Helper()
	raw, err := json.Marshal(pw)
	if err != nil {
		t.Fatalf("marshal PeerWork: %v", err)
	}
	if _, err := st.AppendCase(ctx, caseID, ledger.Event{
		Type:   ledger.PeerWorkUpdated,
		CaseID: caseID,
		Zone:   z,
		Actor:  ledger.Actor{Kind: "coordinator", ID: "nerv"},
		Data:   raw,
	}); err != nil {
		t.Fatalf("AppendCase(PeerWorkUpdated): %v", err)
	}
}

func TestPollPendingRemoteHandoffsRecoversAfterRestart(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	// Process 1: persists remote reply while auto-resume cannot execute (simulates crash/restart right after reply).
	svc1 := NewService(st, nil)
	c, err := svc1.OpenCase(ctx, "CASE-RESTART-256", "회신 직후 서버 재시작 복구", zone.Secure, 30, 1.0)
	if err != nil {
		t.Fatal(err)
	}
	appendPendingRemoteHandoffForTest(t, ctx, st, c.ID, c.Zone, PeerWork{
		ID:          "rw-restart-1",
		Node:        "peer-b",
		From:        "magi",
		FromSession: "sess-restart-1",
		To:          "remote-worker",
		Status:      "remote_pending",
		UpdatedAt:   time.Now().UTC().Format(time.RFC3339Nano),
	})
	applied, err := svc1.HandleRemoteHandoffReply(ctx, port.RemoteReply{
		Node:   "peer-b",
		ID:     "rw-restart-1",
		Parent: c.ID,
		Seat:   "remote-worker",
		Zone:   c.Zone,
		Status: "returned",
		Result: "remote checks passed",
	})
	if err != nil || !applied {
		t.Fatalf("HandleRemoteHandoffReply: applied=%v err=%v", applied, err)
	}

	// Verify durable resume_pending flag was persisted in the ledger.
	evs, err := st.ReadCase(ctx, c.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	pws := CasePeerWork(evs)
	if len(pws) != 1 || pws[0].Status != "returned" || !pws[0].ResumePending {
		t.Fatalf("expected returned PeerWork with ResumePending=true, got %+v", pws)
	}

	// Process 2 (fresh Service after server restart; empty in-memory pendingRemoteResumes):
	svc2 := NewService(st, nil)
	var calls atomic.Int32
	var gotTuple string
	svc2.SetRemoteResumeCallback(func(caseID, seatID, sessionID string) {
		calls.Add(1)
		gotTuple = caseID + "|" + seatID + "|" + sessionID
	})

	if n := svc2.PollPendingRemoteHandoffs(ctx); n != 1 {
		t.Fatalf("expected restarted service to recover 1 pending remote resume, got %d", n)
	}
	if calls.Load() != 1 || gotTuple != "CASE-RESTART-256|magi|sess-restart-1" {
		t.Fatalf("unexpected resume callback after restart: calls=%d tuple=%q", calls.Load(), gotTuple)
	}

	// Subsequent poll and another restart (Process 3) must NOT re-execute once resumed.
	if n := svc2.PollPendingRemoteHandoffs(ctx); n != 0 {
		t.Fatalf("expected 0 pending resumes on second poll, got %d", n)
	}
	svc3 := NewService(st, nil)
	svc3.SetRemoteResumeCallback(func(caseID, seatID, sessionID string) {
		calls.Add(1)
	})
	if n := svc3.PollPendingRemoteHandoffs(ctx); n != 0 || calls.Load() != 1 {
		t.Fatalf("expected no re-execution after second restart, got n=%d calls=%d", n, calls.Load())
	}
}

type flakyReadLedgerStore struct {
	port.LedgerStore
	failRead atomic.Bool
}

func (f *flakyReadLedgerStore) ReadCase(ctx context.Context, caseID string, fromSeq int64) ([]ledger.Event, error) {
	if f.failRead.Load() {
		return nil, errors.New("transient disk read error")
	}
	return f.LedgerStore.ReadCase(ctx, caseID, fromSeq)
}

func TestPollPendingRemoteHandoffsPreservesRetryOnTransientLoadError(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	baseStore, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	flaky := &flakyReadLedgerStore{LedgerStore: baseStore}
	svc := NewService(flaky, nil)
	now := time.Date(2026, 12, 17, 5, 0, 0, 0, time.UTC)
	svc.peerMu.Lock()
	svc.remoteResumeNowFn = func() time.Time { return now }
	svc.peerMu.Unlock()

	c, err := svc.OpenCase(ctx, "CASE-TRANSIENT-256", "일시적 조회 실패 시 재시도 보존", zone.Secure, 30, 1.0)
	if err != nil {
		t.Fatal(err)
	}
	svc.recordFailedRemoteResume(c.ID, "magi", "sess-flaky", errors.New("delegate temporarily busy"))

	var calls atomic.Int32
	svc.SetRemoteResumeCallback(func(caseID, seatID, sessionID string) {
		calls.Add(1)
	})

	// Advance past initial backoff so the retry is due.
	now = now.Add(remoteResumeInitialBackoff)

	// Poll 1: transient LoadCase error must NOT drop the pending resume entry.
	flaky.failRead.Store(true)
	if n := svc.PollPendingRemoteHandoffs(ctx); n != 0 {
		t.Fatalf("expected 0 resumed during transient read error, got %d", n)
	}
	if calls.Load() != 0 {
		t.Fatalf("expected 0 resume calls during transient read error, got %d", calls.Load())
	}

	// Poll 2: once store recovers, the preserved entry must be retried and succeeded.
	flaky.failRead.Store(false)
	if n := svc.PollPendingRemoteHandoffs(ctx); n != 1 || calls.Load() != 1 {
		t.Fatalf("expected retry after transient error recovery (n=1, calls=1), got n=%d calls=%d", n, calls.Load())
	}

	// Poll 3: drained after success.
	now = now.Add(time.Hour)
	if n := svc.PollPendingRemoteHandoffs(ctx); n != 0 || calls.Load() != 1 {
		t.Fatalf("expected 0 after successful retry, got n=%d calls=%d", n, calls.Load())
	}
}

func TestHandleRemoteHandoffReplyDuplicateCallbackResumesOnce(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, nil)
	c, err := svc.OpenCase(ctx, "CASE-DUP-CALLBACK-256", "중복 콜백 단일 재개 검증", zone.Secure, 30, 1.0)
	if err != nil {
		t.Fatal(err)
	}
	appendPendingRemoteHandoffForTest(t, ctx, st, c.ID, c.Zone, PeerWork{
		ID:          "rw-dup-1",
		Node:        "peer-b",
		From:        "magi",
		FromSession: "sess-dup-1",
		To:          "remote-worker",
		Status:      "remote_pending",
		UpdatedAt:   time.Now().UTC().Format(time.RFC3339Nano),
	})

	var calls atomic.Int32
	svc.SetRemoteResumeCallback(func(caseID, seatID, sessionID string) {
		calls.Add(1)
	})

	reply := port.RemoteReply{
		Node:   "peer-b",
		ID:     "rw-dup-1",
		Parent: c.ID,
		Seat:   "remote-worker",
		Zone:   c.Zone,
		Status: "returned",
		Result: "done once",
	}
	applied1, err1 := svc.HandleRemoteHandoffReply(ctx, reply)
	applied2, err2 := svc.HandleRemoteHandoffReply(ctx, reply)
	if err1 != nil || !applied1 {
		t.Fatalf("first callback failed: applied=%v err=%v", applied1, err1)
	}
	if err2 != nil || applied2 {
		t.Fatalf("duplicate callback should be idempotent no-op: applied=%v err=%v", applied2, err2)
	}
	if calls.Load() != 1 {
		t.Fatalf("expected exactly 1 resume callback across duplicate replies, got %d", calls.Load())
	}
	if n := svc.PollPendingRemoteHandoffs(ctx); n != 0 || calls.Load() != 1 {
		t.Fatalf("expected no follow-up poll resume after successful callback, got n=%d calls=%d", n, calls.Load())
	}
}

func TestPollPendingRemoteHandoffsSkipsAbortedCases(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc1 := NewService(st, nil)
	c, err := svc1.OpenCase(ctx, "CASE-ABORTED-256", "중단된 케이스 재개 차단 검증", zone.Secure, 30, 1.0)
	if err != nil {
		t.Fatal(err)
	}
	appendPendingRemoteHandoffForTest(t, ctx, st, c.ID, c.Zone, PeerWork{
		ID:          "rw-abort-1",
		Node:        "peer-b",
		From:        "magi",
		FromSession: "sess-abort-1",
		To:          "remote-worker",
		Status:      "remote_pending",
		UpdatedAt:   time.Now().UTC().Format(time.RFC3339Nano),
	})
	if applied, err := svc1.HandleRemoteHandoffReply(ctx, port.RemoteReply{
		Node:   "peer-b",
		ID:     "rw-abort-1",
		Parent: c.ID,
		Seat:   "remote-worker",
		Zone:   c.Zone,
		Status: "returned",
		Result: "reply arrived before abort",
	}); err != nil || !applied {
		t.Fatalf("HandleRemoteHandoffReply: applied=%v err=%v", applied, err)
	}

	// Abort the case before restart.
	if _, err := st.AppendCase(ctx, c.ID, ledger.Event{
		Type:   ledger.CaseClosed,
		CaseID: c.ID,
		Zone:   c.Zone,
		Actor:  ledger.Actor{Kind: "operator", ID: "ops"},
		Data:   json.RawMessage(`{"resolution":"aborted","reason":"operator aborted"}`),
	}); err != nil {
		t.Fatalf("append CaseClosed(aborted): %v", err)
	}

	// Restarted service must NOT resume the aborted case and must clear durable ResumePending.
	svc2 := NewService(st, nil)
	var calls atomic.Int32
	svc2.SetRemoteResumeCallback(func(caseID, seatID, sessionID string) {
		calls.Add(1)
	})
	if n := svc2.PollPendingRemoteHandoffs(ctx); n != 0 || calls.Load() != 0 {
		t.Fatalf("expected aborted case not to resume, got n=%d calls=%d", n, calls.Load())
	}
	evs, err := st.ReadCase(ctx, c.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	pws := CasePeerWork(evs)
	if len(pws) != 1 || pws[0].ResumePending {
		t.Fatalf("expected ResumePending cleared for aborted case, got %+v", pws)
	}
}
