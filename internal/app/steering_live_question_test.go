package app

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type spyInFlightSteerDelegate struct {
	steerCalls atomic.Int32
}

func (d *spyInFlightSteerDelegate) Name() string        { return "opencode" }
func (d *spyInFlightSteerDelegate) ModelFamily() string { return "stub" }
func (d *spyInFlightSteerDelegate) Probe(context.Context) (port.ProbeResult, error) {
	return port.ProbeResult{}, nil
}
func (d *spyInFlightSteerDelegate) Interrupt(context.Context, string) error { return nil }
func (d *spyInFlightSteerDelegate) Consult(context.Context, port.ConsultRequest) (port.RunOutput, error) {
	return port.RunOutput{Text: "ok"}, nil
}
func (d *spyInFlightSteerDelegate) Execute(context.Context, port.ExecuteRequest) (port.RunOutput, error) {
	return port.RunOutput{Text: "ok"}, nil
}
func (d *spyInFlightSteerDelegate) Verify(context.Context, port.VerifyRequest) (port.RunOutput, error) {
	return port.RunOutput{Text: "ok"}, nil
}
func (d *spyInFlightSteerDelegate) SteerInFlight(context.Context, string, string) error {
	d.steerCalls.Add(1)
	return nil
}

func TestLiveQuestionGuardsInFlightSteerAndDeliversAnswerCleanly(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	del := &spyInFlightSteerDelegate{}
	ep := zone.EndpointProfile{
		Name:              "local",
		Zone:              zone.Secure,
		ApprovedForSecure: true,
		Harnesses:         []string{"opencode"},
		BaseURL:           "http://127.0.0.1:11434/v1",
		FallbackModel:     "m1",
	}
	svc := NewService(st, nil).
		WithDeploymentTier("hybrid-zones").
		WithEndpoints([]zone.EndpointProfile{ep}).
		WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true }).
		WithExecutionEngine(nil, nil, map[string]port.DelegateAdapter{"opencode": del})

	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID:            "oc-seat",
		ArchetypeID:       archetype.BackendDev,
		Zone:              zone.Secure,
		Delegate:          "opencode",
		EndpointProfile:   "local",
		Model:             "m1",
		AllowedNamespaces: []string{"services/**"},
	}, ep); err != nil {
		t.Fatalf("ProvisionSeat: %v", err)
	}

	c, err := svc.OpenCase(ctx, "CASE-LIVEQ-STEER", "라이브 질문 대기 중 스티어링 안전 폴백 검증", zone.Secure, 30, 1.0)
	if err != nil {
		t.Fatal(err)
	}

	const runID = "run-liveq-1"
	const sessID = "sess-liveq-1"
	_, finish := svc.registerActiveRun(ctx, ActiveRunInfo{
		RunID:     runID,
		CaseID:    c.ID,
		SeatID:    "oc-seat",
		SessionID: sessID,
		Delegate:  "opencode",
		Zone:      zone.Secure,
		Mode:      "execute",
	})
	defer finish()

	// Open an in-memory live question (simulating MCP ask_operator).
	answerCh := make(chan string, 1)
	withdraw, err := svc.nativeCaseQuestion(c, "oc-seat", sessID, "case_solve", runID)(
		"mcp_call_1",
		"진행 방식을 선택해 주세요",
		[]string{"방안 A", "방안 B"},
		func(_ context.Context, ans string) error {
			answerCh <- ans
			return nil
		},
	)
	if err != nil {
		t.Fatalf("nativeCaseQuestion: %v", err)
	}
	defer withdraw()

	// 1. tryInFlightSteer MUST reject while live question is open without invoking delegate.SteerInFlight.
	if _, steerErr := svc.tryInFlightSteer(ctx, c.ID, runID, "oc-seat", sessID, "테스트도 같이 추가해줘"); !errors.Is(steerErr, port.ErrInFlightSteerRejected) {
		t.Fatalf("expected ErrInFlightSteerRejected while live question open, got %v", steerErr)
	}
	if got := del.steerCalls.Load(); got != 0 {
		t.Fatalf("expected 0 delegate.SteerInFlight calls while live question open, got %d", got)
	}

	// 2. SteerCase(action="nudge") queues the directive for the turn boundary instead of colliding in-flight.
	if _, err := svc.SteerCase(ctx, SteerCaseRequest{
		CaseID:    c.ID,
		Action:    "nudge",
		SeatID:    "oc-seat",
		SessionID: sessID,
		Directive: "테스트도 같이 추가해줘",
	}); err != nil {
		t.Fatalf("SteerCase nudge: %v", err)
	}
	if got := del.steerCalls.Load(); got != 0 {
		t.Fatalf("expected 0 delegate.SteerInFlight calls after nudge during live question, got %d", got)
	}
	if !svc.hasPendingCaseSteering(c.ID, zone.Secure, "oc-seat", sessID, nil) {
		t.Fatal("expected nudge directive to be queued for turn boundary")
	}

	// 3. Operator answers the live question via inbox -> answer is delivered cleanly to the blocked agent.
	loaded, err := svc.LoadCase(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	var decID string
	for id, d := range loaded.Decisions {
		if !d.Resolved && d.NativeQuestion != nil {
			decID = id
			break
		}
	}
	if decID == "" {
		t.Fatal("expected open native question decision card")
	}
	if err := svc.AnswerNativeQuestion(ctx, c.ID, decID, "방안 A로 진행해"); err != nil {
		t.Fatalf("AnswerNativeQuestion: %v", err)
	}
	select {
	case ans := <-answerCh:
		if ans != "방안 A로 진행해" {
			t.Fatalf("unexpected delivered answer: %q", ans)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for live question answer delivery")
	}
}
