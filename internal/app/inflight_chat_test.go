package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type inflightChatDelegate struct {
	onboardingStubDelegate
	steerCalls int
	steerErr   error
	steerRunID string
	steerDir   string
}

func (d *inflightChatDelegate) SteerInFlight(_ context.Context, runID, directive string) error {
	d.steerCalls++
	d.steerRunID = runID
	d.steerDir = directive
	return d.steerErr
}

func TestAskSeatFromDockRoutesToActiveCaseViaSteerInFlight(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	st, err := jsonl.New(root)
	if err != nil {
		t.Fatal(err)
	}
	del := &inflightChatDelegate{onboardingStubDelegate: onboardingStubDelegate{name: "agy"}}
	svc := NewService(st, nil).WithExecutionEngine(nil, nil, map[string]port.DelegateAdapter{"agy": del})
	seat := archetype.Seat{
		SeatID:            "live-worker",
		ArchetypeID:       archetype.GrowthMarketer,
		Zone:              zone.Open,
		EndpointProfile:   "stub-ep",
		Delegate:          "agy",
		AllowedNamespaces: []string{"marketing/**"},
	}
	registerOnboardingTestSeat(t, svc, seat)
	if _, err := svc.OpenCase(context.Background(), "CASE-CHAT-1", "실시간 대화 검증", zone.Open, 30, 1.0); err != nil {
		t.Fatal(err)
	}

	svc.activeRunsMu.Lock()
	svc.activeRuns["run-live-1"] = activeRunEntry{
		info: ActiveRunInfo{
			RunID:     "run-live-1",
			CaseID:    "CASE-CHAT-1",
			SeatID:    seat.SeatID,
			SessionID: "ws-same-1",
			Delegate:  "agy",
			Zone:      zone.Open,
			Mode:      "execute",
		},
	}
	svc.activeRunsMu.Unlock()

	inq, err := svc.AskSeatFromDock(context.Background(), zone.Open, seat.SeatID, "ws-same-1", "지금 어느 단계야?", "req-chat-1")
	if err != nil {
		t.Fatalf("AskSeatFromDock: %v", err)
	}
	if inq.Source != "in_flight_chat" {
		t.Fatalf("source = %q, want in_flight_chat", inq.Source)
	}
	if del.steerRunID != "run-live-1" || !strings.Contains(del.steerDir, "reply_operator") || !strings.Contains(del.steerDir, "지금 어느 단계야?") {
		t.Fatalf("unexpected SteerInFlight call: run=%q dir=%q", del.steerRunID, del.steerDir)
	}
	del.steerErr = port.ErrInFlightSteerUnconfirmed
	inq, err = svc.AskSeatFromDock(t.Context(), zone.Open, seat.SeatID, "ws-same-1", "다시 확인해", "req-chat-late")
	entries, listErr := svc.ListCaseSteering(t.Context(), "CASE-CHAT-1", zone.Open)
	if err != nil || listErr != nil || inq.Status != "unconfirmed" || len(entries) != 0 || del.steerCalls != 2 {
		t.Fatalf("unconfirmed delivery: inquiry=%+v calls=%d entries=%+v errors=%v/%v", inq, del.steerCalls, entries, err, listErr)
	}

}

func TestAskSeatFromDockFallsBackToSteeringQueueWhenUnsupported(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	st, err := jsonl.New(root)
	if err != nil {
		t.Fatal(err)
	}
	del := &inflightChatDelegate{
		onboardingStubDelegate: onboardingStubDelegate{name: "claude"},
		steerErr:               port.ErrInFlightSteerUnsupported,
	}
	svc := NewService(st, nil).WithExecutionEngine(nil, nil, map[string]port.DelegateAdapter{"claude": del})
	seat := archetype.Seat{
		SeatID:            "fallback-worker",
		ArchetypeID:       archetype.GrowthMarketer,
		Zone:              zone.Open,
		EndpointProfile:   "stub-ep",
		Delegate:          "claude",
		AllowedNamespaces: []string{"marketing/**"},
	}
	registerOnboardingTestSeat(t, svc, seat)
	if _, err := svc.OpenCase(context.Background(), "CASE-CHAT-2", "폴백 검증", zone.Open, 30, 1.0); err != nil {
		t.Fatal(err)
	}

	svc.activeRunsMu.Lock()
	svc.activeRuns["run-live-2"] = activeRunEntry{
		info: ActiveRunInfo{
			RunID:     "run-live-2",
			CaseID:    "CASE-CHAT-2",
			SeatID:    seat.SeatID,
			SessionID: "ws-same-2",
			Delegate:  "claude",
			Zone:      zone.Open,
			Mode:      "execute",
		},
	}
	svc.activeRunsMu.Unlock()

	inq, err := svc.AskSeatFromDock(context.Background(), zone.Open, seat.SeatID, "ws-same-2", "테스트도 꼭 돌려줘", "req-chat-2")
	if err != nil {
		t.Fatalf("AskSeatFromDock fallback: %v", err)
	}
	if del.steerCalls != 1 {
		t.Fatalf("attempted in-flight delivery %d times", del.steerCalls)
	}
	if inq.Source != "steering_queued" {
		t.Fatalf("source = %q, want steering_queued", inq.Source)
	}
	entries, err := svc.ListCaseSteering(context.Background(), "CASE-CHAT-2", zone.Open)
	if err != nil || len(entries) == 0 || !strings.Contains(entries[len(entries)-1].Directive, "테스트도 꼭 돌려줘") {
		t.Fatalf("expected queued steering entry, got entries=%+v err=%v", entries, err)
	}
}

func TestReplyOperatorMCPNonBlockingAndRecordsDockInquiry(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	st, err := jsonl.New(root)
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, nil)
	g := &peerGroup{
		svc:     svc,
		c:       &caseflow.Case{ID: "CASE-REPLY-1", WorkspaceID: "nerv", Zone: zone.Open},
		owner:   archetype.Seat{SeatID: "live-worker", Zone: zone.Open, Delegate: "agy"},
		session: "ws-same-1",
		runID:   "run-live-1",
	}

	if _, err := g.tool(context.Background(), "reply_operator", json.RawMessage(`{"message":"   "}`)); err == nil {
		t.Fatalf("expected error on empty reply_operator message")
	}

	res, err := g.tool(context.Background(), "reply_operator", json.RawMessage(`{"message":"현재 2단계 테스트 작성 중입니다."}`))
	if err != nil {
		t.Fatalf("reply_operator failed: %v", err)
	}
	resMap, _ := res.(map[string]any)
	if delivered, _ := resMap["delivered"].(bool); !delivered {
		t.Fatalf("expected delivered=true, got %+v", res)
	}

	inqs := svc.readSeatInquiriesForSeat(zone.Open, "live-worker")
	if len(inqs) != 1 || inqs[0].Source != "reply_operator" || inqs[0].Question != "" || inqs[0].Answer != "현재 2단계 테스트 작성 중입니다." || inqs[0].SessionID != "ws-same-1" {
		t.Fatalf("unexpected recorded reply_operator inquiry: %+v", inqs)
	}
}

func TestSteerCaseAndDock_UnconfirmedDoesNotDuplicateWhileRejectedAndUnsupportedQueueNextTurn(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	st, err := jsonl.New(root)
	if err != nil {
		t.Fatal(err)
	}
	del := &inflightChatDelegate{onboardingStubDelegate: onboardingStubDelegate{name: "opencode"}}
	svc := NewService(st, nil).WithExecutionEngine(nil, nil, map[string]port.DelegateAdapter{"opencode": del})
	seat := archetype.Seat{
		SeatID:            "oc-worker",
		ArchetypeID:       archetype.GrowthMarketer,
		Zone:              zone.Open,
		EndpointProfile:   "stub-ep",
		Delegate:          "opencode",
		AllowedNamespaces: []string{"marketing/**"},
	}
	registerOnboardingTestSeat(t, svc, seat)
	if _, err := svc.OpenCase(ctx, "CASE-OC-255", "OpenCode 스티어링 상태 분기 검증", zone.Open, 30, 1.0); err != nil {
		t.Fatal(err)
	}

	svc.activeRunsMu.Lock()
	svc.activeRuns["run-oc-255"] = activeRunEntry{
		info: ActiveRunInfo{
			RunID:     "run-oc-255",
			CaseID:    "CASE-OC-255",
			SeatID:    seat.SeatID,
			SessionID: "sess-oc-255",
			Delegate:  "opencode",
			Zone:      zone.Open,
			Mode:      "execute",
		},
	}
	svc.activeRunsMu.Unlock()

	// 1. Unconfirmed (e.g. null / empty / malformed _session/steering result):
	//    - SteerCase marks delivery_status="unconfirmed" and does NOT queue for next turn.
	//    - AskSeatFromDock marks status="unconfirmed" and does NOT enqueue a duplicate steering entry.
	del.steerErr = port.ErrInFlightSteerUnconfirmed
	steerRes, err := svc.SteerCase(ctx, SteerCaseRequest{
		CaseID:    "CASE-OC-255",
		RunID:     "run-oc-255",
		SeatID:    seat.SeatID,
		SessionID: "sess-oc-255",
		Action:    "nudge",
		Directive: "null 응답 테스트",
	})
	if err != nil {
		t.Fatalf("SteerCase(unconfirmed): %v", err)
	}
	if steerRes.DeliveryStatus != "unconfirmed" || steerRes.DeliveryMode != SteeringModeInFlight {
		t.Fatalf("expected unconfirmed/in_flight, got status=%q mode=%q", steerRes.DeliveryStatus, steerRes.DeliveryMode)
	}
	owned := map[string]struct{}{"run-oc-255": {}}
	if svc.hasPendingCaseSteering("CASE-OC-255", zone.Open, seat.SeatID, "sess-oc-255", owned) {
		t.Fatal("unconfirmed steering must NOT be re-sent as pending on next turn")
	}

	inq, err := svc.AskSeatFromDock(ctx, zone.Open, seat.SeatID, "sess-oc-255", "도크 미확인 메시지", "req-oc-unconfirmed")
	if err != nil {
		t.Fatalf("AskSeatFromDock(unconfirmed): %v", err)
	}
	if inq.Status != "unconfirmed" || inq.Source != "in_flight_chat" {
		t.Fatalf("expected unconfirmed in_flight_chat, got %+v", inq)
	}
	entries, err := svc.ListCaseSteering(ctx, "CASE-OC-255", zone.Open)
	if err != nil || len(entries) != 1 {
		t.Fatalf("expected no duplicate steering entry queued on unconfirmed dock send, got %d (%+v, err=%v)", len(entries), entries, err)
	}

	// 2. Explicit rejection (e.g. promptRequired / RPC error): falls back to next turn.
	del.steerErr = port.ErrInFlightSteerRejected
	rejRes, err := svc.SteerCase(ctx, SteerCaseRequest{
		CaseID:    "CASE-OC-255",
		RunID:     "run-oc-255",
		SeatID:    seat.SeatID,
		SessionID: "sess-oc-255",
		Action:    "nudge",
		Directive: "명시적 거절 후 다음 턴 반영",
	})
	if err != nil {
		t.Fatalf("SteerCase(rejected): %v", err)
	}
	if rejRes.DeliveryStatus != SteeringStatusRegistered || rejRes.DeliveryMode != SteeringModeNextTurn {
		t.Fatalf("expected registered/next_turn on explicit rejection, got status=%q mode=%q", rejRes.DeliveryStatus, rejRes.DeliveryMode)
	}
	if !svc.hasPendingCaseSteering("CASE-OC-255", zone.Open, seat.SeatID, "sess-oc-255", owned) {
		t.Fatal("explicitly rejected steering must be queued for next turn")
	}

	inqRej, err := svc.AskSeatFromDock(ctx, zone.Open, seat.SeatID, "sess-oc-255", "도크 거절 폴백", "req-oc-rejected")
	if err != nil || inqRej.Source != "steering_queued" {
		t.Fatalf("expected steering_queued on rejected dock send, got %+v (err=%v)", inqRej, err)
	}

	// 3. Unsupported: falls back to next turn.
	del.steerErr = port.ErrInFlightSteerUnsupported
	unsupRes, err := svc.SteerCase(ctx, SteerCaseRequest{
		CaseID:    "CASE-OC-255",
		RunID:     "run-oc-255",
		SeatID:    seat.SeatID,
		SessionID: "sess-oc-255",
		Action:    "nudge",
		Directive: "미지원 시 다음 턴 반영",
	})
	if err != nil {
		t.Fatalf("SteerCase(unsupported): %v", err)
	}
	if unsupRes.DeliveryStatus != SteeringStatusRegistered || unsupRes.DeliveryMode != SteeringModeNextTurn {
		t.Fatalf("expected registered/next_turn on unsupported, got status=%q mode=%q", unsupRes.DeliveryStatus, unsupRes.DeliveryMode)
	}
}
