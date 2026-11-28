package adapter_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/delegate"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestJSONLStoreConcurrentAppendAndZoneIsolation(t *testing.T) {
	dir := t.TempDir()
	st, err := jsonl.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	// Concurrent appends to secure global ledger must produce strictly unique monotonic sequences.
	const workers = 20
	var wg sync.WaitGroup
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			_, err := st.AppendGlobal(ctx, zone.Secure, ledger.Event{
				Type:  ledger.SeatProvisioned,
				Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"},
				Data:  json.RawMessage(`{"seat_id":"orders-api"}`),
			})
			if err != nil {
				t.Errorf("AppendGlobal: %v", err)
			}
		}()
	}
	wg.Wait()

	// Open reader MUST be rejected when attempting to read secure global ledger.
	if _, err := st.ReadGlobal(ctx, zone.Open, zone.Secure, 0); !errors.Is(err, jsonl.ErrLedgerZoneDenied) {
		t.Fatalf("expected ErrLedgerZoneDenied for open reader on secure ledger, got %v", err)
	}

	// Secure reader reads all 20 events in monotonic order and survives store reopen.
	reopened, err := jsonl.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	evs, err := reopened.ReadGlobal(ctx, zone.Secure, zone.Secure, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != workers {
		t.Fatalf("expected %d events, got %d", workers, len(evs))
	}
	for i, ev := range evs {
		if ev.Seq != int64(i+1) {
			t.Fatalf("expected seq %d, got %d", i+1, ev.Seq)
		}
	}

	// Hub Publish MUST block path-traversal ArtifactURI escapes and auto-increment versions.
	if err := st.Publish(ctx, port.ArtifactRecord{
		ArtifactURI: "../secure/escape",
		OriginZone:  zone.Open,
		Content:     "escape",
	}); !errors.Is(err, jsonl.ErrInvalidArtifactURI) {
		t.Fatalf("expected ErrInvalidArtifactURI on path traversal URI, got %v", err)
	}
	if err := st.Publish(ctx, port.ArtifactRecord{
		ArtifactURI: "specs/billing", OriginZone: zone.Secure, Content: "v1",
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.Publish(ctx, port.ArtifactRecord{
		ArtifactURI: "specs/billing", OriginZone: zone.Secure, Content: "v2",
	}); err != nil {
		t.Fatal(err)
	}
	visible, err := st.ListVisible(ctx, zone.Secure)
	if err != nil || len(visible) != 2 || visible[1].Version != 2 {
		t.Fatalf("expected monotonic version 2 on second Publish, got %+v err=%v", visible, err)
	}
}

func TestDeclassificationScannerAndDelegateGuards(t *testing.T) {
	sc := declass.New("Project-Adam")

	// Rejects secret tokens, internal hosts, absolute paths, >5 line code blocks, and custom denylist.
	dirty := "요약: /Users/dev/secret.go 및 billing.internal 서버에서 sk-1234567890abcdef1234 발견 (Project-Adam)"
	rec := sc.Scan(dirty)
	if rec.Passed || len(rec.Findings) < 4 {
		t.Fatalf("expected scanner to catch multiple leaks, got %+v", rec)
	}

	clean := "팀 요금제 공개 기능 요약: 공유 보드, 감사 로그 내보내기, 역할별 승인 설정 3종 지원."
	if okRec := sc.Scan(clean); !okRec.Passed {
		t.Fatalf("expected clean summary to pass, got %+v", okRec)
	}

	// Verify all 5 harnesses produce safe Consult & Execute argv and block forbidden flags.
	for _, h := range []string{"agy", "claude", "codex", "magi", "opencode"} {
		if _, err := delegate.BuildConsultArgs(h, "/tmp/cell", "/tmp/schema.json"); err != nil {
			t.Fatalf("BuildConsultArgs(%s): %v", h, err)
		}
		if _, err := delegate.BuildExecuteArgs(h, "/tmp/cell", 1.50, 15); err != nil {
			t.Fatalf("BuildExecuteArgs(%s): %v", h, err)
		}
	}
	if err := delegate.AssertSafeArgs([]string{"--print", "--remote-agent"}); !errors.Is(err, delegate.ErrForbiddenFlag) {
		t.Fatalf("expected ErrForbiddenFlag on --remote-agent, got %v", err)
	}
}
