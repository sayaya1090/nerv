package app

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type blockingSyncConnector struct {
	port.ExternalConnector
	name    string
	z       zone.Zone
	started chan struct{}
	release chan struct{}
	calls   atomic.Int32
}

func (b *blockingSyncConnector) Name() string    { return b.name }
func (b *blockingSyncConnector) Provider() string { return "github" }
func (b *blockingSyncConnector) Target() string   { return "org/repo" }
func (b *blockingSyncConnector) Zone() zone.Zone  { return b.z }
func (b *blockingSyncConnector) FetchOpenItems(ctx context.Context) ([]port.ExternalIssueEnvelope, []port.ExternalPREnvelope, error) {
	if b.calls.Add(1) == 1 {
		close(b.started)
	}
	select {
	case <-b.release:
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	}
	return nil, nil, nil
}

func TestPullExternalConnector_TracksSyncingStateDeduplicatesAndNotifies(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	conn := &blockingSyncConnector{
		name:    "github-sec",
		z:       zone.Secure,
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	svc := NewService(st, nil).WithConnectors(map[string]port.ExternalConnector{
		"github-sec": conn,
	})

	var notifyCount atomic.Int32
	svc.AddRuntimeNotifyHook(func(z zone.Zone) {
		if z == zone.Secure {
			notifyCount.Add(1)
		}
	})

	fpBeforeSecure := svc.RuntimeHistoryFingerprint(ctx, zone.Secure)
	fpBeforeOpen := svc.RuntimeHistoryFingerprint(ctx, zone.Open)

	done := make(chan error, 1)
	go func() {
		_, err := svc.PullExternalConnector(ctx, "github-sec")
		done <- err
	}()

	select {
	case <-conn.started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for connector sync to start")
	}

	if !svc.IsConnectorSyncing(zone.Secure) || !svc.IsConnectorSyncing(zone.Secure, "github-sec") {
		t.Fatal("expected IsConnectorSyncing(secure) to be true while PullExternalConnector is running")
	}
	// Open zone must not observe secure-only connector syncing state.
	if svc.IsConnectorSyncing(zone.Open) {
		t.Fatal("expected open zone not to see secure connector syncing state")
	}
	if fpDuringSecure := svc.RuntimeHistoryFingerprint(ctx, zone.Secure); fpDuringSecure == fpBeforeSecure {
		t.Fatal("expected secure RuntimeHistoryFingerprint to change while connector is syncing")
	}
	if fpDuringOpen := svc.RuntimeHistoryFingerprint(ctx, zone.Open); fpDuringOpen != fpBeforeOpen {
		t.Fatal("expected open RuntimeHistoryFingerprint not to change for secure connector sync")
	}

	// Concurrent pull on the same connector should short-circuit without invoking FetchOpenItems a second time.
	if _, err := svc.PullExternalConnector(ctx, "github-sec"); err != nil {
		t.Fatalf("duplicate concurrent PullExternalConnector returned error: %v", err)
	}
	if got := conn.calls.Load(); got != 1 {
		t.Fatalf("expected 1 FetchOpenItems call due to in-flight deduplication, got %d", got)
	}

	close(conn.release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("PullExternalConnector failed: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for connector sync to finish")
	}

	if svc.IsConnectorSyncing(zone.Secure) {
		t.Fatal("expected IsConnectorSyncing(secure) to be false after PullExternalConnector completes")
	}
	if got := notifyCount.Load(); got < 2 {
		t.Fatalf("expected at least 2 runtime notifications (start + finish), got %d", got)
	}
}
