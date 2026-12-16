package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type blockingCancelTestDelegate struct {
	started chan string
}

func (d *blockingCancelTestDelegate) Name() string        { return "claude" }
func (d *blockingCancelTestDelegate) ModelFamily() string { return "claude" }
func (d *blockingCancelTestDelegate) TemplateCapabilities() []archetype.Capability {
	return []archetype.Capability{archetype.CapRepoRead, archetype.CapCellWrite}
}
func (d *blockingCancelTestDelegate) Probe(context.Context) (port.ProbeResult, error) {
	return port.ProbeResult{Delegate: "claude", Healthy: true}, nil
}
func (d *blockingCancelTestDelegate) Consult(ctx context.Context, req port.ConsultRequest) (port.RunOutput, error) {
	select {
	case d.started <- req.RunID:
	default:
	}
	<-ctx.Done()
	return port.RunOutput{}, ctx.Err()
}
func (d *blockingCancelTestDelegate) Execute(ctx context.Context, req port.ExecuteRequest) (port.RunOutput, error) {
	select {
	case d.started <- req.RunID:
	default:
	}
	<-ctx.Done()
	return port.RunOutput{}, ctx.Err()
}
func (d *blockingCancelTestDelegate) Verify(context.Context, port.VerifyRequest) (port.RunOutput, error) {
	return port.RunOutput{}, nil
}
func (d *blockingCancelTestDelegate) Interrupt(context.Context, string) error { return nil }

func TestAskSeat_DistinguishesUserCancelVsServerRestartInterrupt(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatalf("jsonl.New: %v", err)
	}
	del := &blockingCancelTestDelegate{started: make(chan string, 4)}
	ep := zone.EndpointProfile{
		Name:              "ep-cancel-test",
		BaseURL:           "https://api.example.com",
		Zone:              zone.Secure,
		ApprovedForSecure: true,
		Harnesses:         []string{"claude"},
		Capabilities:      []string{"file_edit", "shell_exec", "test_run", "git_ops"},
	}
	svc := NewService(store, nil).
		WithExecutionEngine(nil, nil, map[string]port.DelegateAdapter{"claude": del}).
		WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true })
	svc.WithEndpoints([]zone.EndpointProfile{ep})
	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID:            "seat-cancel",
		ArchetypeID:       archetype.CodeReadWrite,
		Zone:              zone.Secure,
		Delegate:          "claude",
		EndpointProfile:   ep.Name,
		AllowedNamespaces: []string{"nerv"},
	}, ep); err != nil {
		t.Fatalf("ProvisionSeat: %v", err)
	}

	// 1. Explicit user stop via CancelSeatRun -> status=cancelled, source=cancelled
	t.Run("explicit user cancel", func(t *testing.T) {
		done := make(chan SeatInquiry, 1)
		errCh := make(chan error, 1)
		go func() {
			inq, err := svc.AskSeatDirectly(ctx, zone.Secure, "seat-cancel", "sess-user-cancel", "hello")
			if err != nil {
				errCh <- err
				return
			}
			done <- inq
		}()
		var runID string
		select {
		case runID = <-del.started:
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for consult to start")
		}
		res, err := svc.CancelSeatRun(ctx, zone.Secure, CancelSeatRunRequest{
			SeatID: "seat-cancel",
			RunID:  runID,
		})
		if err != nil {
			t.Fatalf("CancelSeatRun: %v", err)
		}
		if res.InterruptedCount == 0 || len(res.CancelledRunIDs) == 0 {
			t.Fatalf("expected cancelled run, got %+v", res)
		}
		select {
		case err := <-errCh:
			t.Fatalf("AskSeat returned unexpected error: %v", err)
		case inq := <-done:
			if inq.Status != "cancelled" || inq.Source != "cancelled" {
				t.Fatalf("expected status=cancelled, source=cancelled; got status=%q source=%q", inq.Status, inq.Source)
			}
			if !strings.Contains(inq.Answer, "사용자에 의해 실행이 중단되었습니다.") {
				t.Fatalf("unexpected user cancel answer: %q", inq.Answer)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for AskSeat to return after CancelSeatRun")
		}
	})

	// 2. Server restart / HTTP disconnect (parent ctx canceled without CancelSeatRun) -> status=interrupted, source=interrupted
	t.Run("server restart or disconnect interrupt", func(t *testing.T) {
		reqCtx, reqCancel := context.WithCancel(ctx)
		defer reqCancel()
		done := make(chan SeatInquiry, 1)
		errCh := make(chan error, 1)
		go func() {
			inq, err := svc.AskSeatDirectly(reqCtx, zone.Secure, "seat-cancel", "sess-server-restart", "hello again")
			if err != nil {
				errCh <- err
				return
			}
			done <- inq
		}()
		select {
		case <-del.started:
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for consult to start")
		}
		reqCancel()
		select {
		case err := <-errCh:
			t.Fatalf("AskSeat returned unexpected error: %v", err)
		case inq := <-done:
			if inq.Status != "interrupted" || inq.Source != "interrupted" {
				t.Fatalf("expected status=interrupted, source=interrupted; got status=%q source=%q", inq.Status, inq.Source)
			}
			if !strings.Contains(inq.Answer, "서버 재시작 또는 연결 끊김") {
				t.Fatalf("unexpected interrupt answer: %q", inq.Answer)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for AskSeat to return after parent ctx cancel")
		}
	})
}
