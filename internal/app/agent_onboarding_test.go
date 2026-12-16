package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestNervOnboardingInjectedOncePerSessionRolloverAndRevisionBump(t *testing.T) {
	root := t.TempDir()
	st, err := jsonl.New(root)
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, nil)
	seat := archetype.Seat{
		SeatID:   "new-joiner",
		Zone:     zone.Secure,
		Delegate: "agy",
	}
	sessID := "ws-default"

	// 0. Before delivery, onboarding status is not recorded.
	if _, ok := svc.SeatOnboardingStatus(seat, sessID); ok {
		t.Fatalf("expected no onboarding status before first turn")
	}

	// 1. First turn for a newly joined seat MUST inject the NERV onboarding briefing.
	got1, mark1 := svc.nervOnboardingForTurn(seat, sessID, false)
	if !strings.Contains(got1, fmt.Sprintf("[NERV 시스템 작업 프로토콜 온보딩 - rev %d]", nervOnboardingProtocolRevision)) {
		t.Fatalf("turn 1: expected onboarding header, got %q", got1)
	}
	for _, want := range []string{
		"nerv_system_guide",
		"seat_instructions",
		"get_assignment",
		"list_todos",
		"update_todos",
		"submit_result",
		"git push",
		"gh pr create",
		"ask_operator",
		"request_protected_paths",
		"nerv_ui_guide",
		"list_peers",
		"request_work",
	} {
		if !strings.Contains(got1, want) {
			t.Fatalf("turn 1: expected onboarding briefing to mention %q", want)
		}
	}

	// 2. If turn 1 failed (mark1 NOT called), retry MUST still inject onboarding.
	gotRetry, markRetry := svc.nervOnboardingForTurn(seat, sessID, false)
	if gotRetry == "" {
		t.Fatalf("retry before markDelivered: expected onboarding briefing to still be injected")
	}
	_ = mark1
	markRetry()

	// Verify receipt is recorded via SeatOnboardingStatus.
	rec, ok := svc.SeatOnboardingStatus(seat, sessID)
	if !ok || rec.ProtocolRev != nervOnboardingProtocolRevision || rec.SeatID != "new-joiner" || rec.Digest == "" {
		t.Fatalf("unexpected onboarding status after markDelivered: ok=%v rec=%+v", ok, rec)
	}

	// Simulate persisted native session binding created by the delegate on turn 1.
	home := svc.resolveSeatSessionHome(seat, sessID)
	if home == "" {
		t.Fatal("expected non-empty session home")
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".nerv-session-binding.json"), []byte(`{"harness":"agy","native_session_id":"native-1"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// 3. Subsequent turn on the same persisted session MUST skip re-injection.
	got2, _ := svc.nervOnboardingForTurn(seat, sessID, false)
	if got2 != "" {
		t.Fatalf("turn 2: expected unchanged onboarding protocol to be skipped, got %q", got2)
	}

	// 4. Protocol revision bump MUST re-inject once, then skip again on the next turn.
	nextRev := nervOnboardingProtocolRevision + 1
	got3, mark3 := svc.nervOnboardingForTurnWithRev(seat, sessID, false, nextRev)
	if !strings.Contains(got3, fmt.Sprintf("[NERV 시스템 작업 프로토콜 온보딩 - rev %d]", nextRev)) {
		t.Fatalf("turn 3 (rev bump): expected updated onboarding briefing, got %q", got3)
	}
	mark3()

	got4, _ := svc.nervOnboardingForTurnWithRev(seat, sessID, false, nextRev)
	if got4 != "" {
		t.Fatalf("turn 4 (after rev bump delivered): expected onboarding to be skipped, got %q", got4)
	}

	// 5. Fresh session rollover (resetFresh=true) MUST re-inject onboarding even when receipt matches.
	got5, _ := svc.nervOnboardingForTurnWithRev(seat, sessID, true, nextRev)
	if !strings.Contains(got5, fmt.Sprintf("[NERV 시스템 작업 프로토콜 온보딩 - rev %d]", nextRev)) {
		t.Fatalf("turn 5 (resetFresh): expected onboarding re-injected on session rollover, got %q", got5)
	}
}

type stubCompletionJudge struct {
	lastInstruction string
	verdict         string
}

func (j *stubCompletionJudge) Judge(_ context.Context, instruction string, _ any) (port.Judgment, error) {
	j.lastInstruction = instruction
	return port.Judgment{Verdict: j.verdict, Reason: "checked"}, nil
}

func TestEvaluateCompletionEnforcesNervWorkProtocolGuidance(t *testing.T) {
	j := &stubCompletionJudge{verdict: "incomplete"}
	out, err := evaluateCompletion(
		context.Background(),
		j,
		"fix bug",
		"fix bug",
		"edited file",
		[]CaseStep{{StepID: "t1", Title: "verify", Status: "pending"}},
		true,
		completionWorkflowContext{AutoPREnabled: true},
	)
	if err != nil {
		t.Fatalf("evaluateCompletion: %v", err)
	}
	if out.Verdict != "incomplete" {
		t.Fatalf("verdict = %q, want incomplete", out.Verdict)
	}
	for _, want := range []string{"automatically manages", "ask_operator", "pending/in_progress"} {
		if !strings.Contains(j.lastInstruction, want) {
			t.Fatalf("expected judge instruction to include %q, got:\n%s", want, j.lastInstruction)
		}
	}
}

type onboardingStubDelegate struct {
	name      string
	prompts   []string
	failCalls int
	onConsult func(req port.ConsultRequest)
}

func (d *onboardingStubDelegate) Name() string        { return d.name }
func (d *onboardingStubDelegate) ModelFamily() string { return "stub" }
func (d *onboardingStubDelegate) Probe(context.Context) (port.ProbeResult, error) {
	return port.ProbeResult{}, nil
}
func (d *onboardingStubDelegate) Consult(_ context.Context, req port.ConsultRequest) (port.RunOutput, error) {
	d.prompts = append(d.prompts, req.Prompt)
	if d.failCalls > 0 {
		d.failCalls--
		return port.RunOutput{}, errors.New("transient consult failure")
	}
	if d.onConsult != nil {
		d.onConsult(req)
	}
	return port.RunOutput{Text: "ack"}, nil
}
func (d *onboardingStubDelegate) Execute(_ context.Context, req port.ExecuteRequest) (port.RunOutput, error) {
	d.prompts = append(d.prompts, req.DirectPrompt)
	return port.RunOutput{Text: "ack"}, nil
}
func (d *onboardingStubDelegate) Verify(context.Context, port.VerifyRequest) (port.RunOutput, error) {
	return port.RunOutput{Text: "ok"}, nil
}
func (d *onboardingStubDelegate) Interrupt(context.Context, string) error { return nil }

func registerOnboardingTestSeat(t *testing.T, svc *Service, seat archetype.Seat) {
	t.Helper()
	ep := zone.EndpointProfile{Name: "stub-ep", Zone: seat.Zone, BaseURL: "http://127.0.0.1:1"}
	if err := svc.ProvisionSeat(context.Background(), seat, ep); err != nil {
		t.Fatalf("ProvisionSeat: %v", err)
	}
}

func writeSimulatedSessionBinding(t *testing.T, svc *Service, seat archetype.Seat, sessID string) {
	t.Helper()
	home := svc.resolveSeatSessionHome(seat, sessID)
	if home == "" {
		t.Fatal("expected non-empty session home")
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".nerv-session-binding.json"), []byte(`{"harness":"agy","native_session_id":"native-1"}`), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestNervOnboardingAskSeatDockInjectedOnceAndRetriesOnError(t *testing.T) {
	root := t.TempDir()
	st, err := jsonl.New(root)
	if err != nil {
		t.Fatal(err)
	}
	seat := archetype.Seat{
		SeatID:            "dock-new-joiner",
		ArchetypeID:       archetype.GrowthMarketer,
		Zone:              zone.Open,
		EndpointProfile:   "stub-ep",
		Delegate:          "agy",
		AllowedNamespaces: []string{"marketing/**"},
		Instructions:      "항상 간결하게 답변하세요.",
	}
	sessID := "ws-dock-1"
	var svc *Service
	del := &onboardingStubDelegate{
		name:      "agy",
		failCalls: 1,
		onConsult: func(_ port.ConsultRequest) {
			writeSimulatedSessionBinding(t, svc, seat, sessID)
		},
	}
	svc = NewService(st, nil).WithExecutionEngine(nil, nil, map[string]port.DelegateAdapter{"agy": del})
	registerOnboardingTestSeat(t, svc, seat)

	// 1. First Dock turn fails -> onboarding WAS injected, but receipt MUST NOT be recorded.
	_, err = svc.AskSeatFromDock(context.Background(), zone.Open, seat.SeatID, sessID, "네르프 지침 주입된 적 있냐", "req-1")
	if err != nil {
		t.Fatalf("AskSeatFromDock turn 1 returned unexpected error: %v", err)
	}
	if len(del.prompts) != 1 || !strings.Contains(del.prompts[0], fmt.Sprintf("[NERV 시스템 작업 프로토콜 온보딩 - rev %d]", nervOnboardingProtocolRevision)) {
		t.Fatalf("turn 1: expected onboarding briefing in dock prompt, got %v", del.prompts)
	}
	if _, ok := svc.SeatOnboardingStatus(seat, sessID); ok {
		t.Fatalf("turn 1 failed: onboarding receipt must not be recorded before success")
	}

	// 2. Retry succeeds -> onboarding MUST still be injected (and ahead of seat instructions), and receipt recorded.
	inq2, err := svc.AskSeatFromDock(context.Background(), zone.Open, seat.SeatID, sessID, "네르프 지침 주입된 적 있냐", "req-2")
	if err != nil {
		t.Fatalf("AskSeatFromDock turn 2: %v", err)
	}
	if inq2.Source != "delegate_consult" {
		t.Fatalf("turn 2 source = %q, want delegate_consult (err=%q)", inq2.Source, inq2.Error)
	}
	if len(del.prompts) != 2 || !strings.Contains(del.prompts[1], fmt.Sprintf("[NERV 시스템 작업 프로토콜 온보딩 - rev %d]", nervOnboardingProtocolRevision)) {
		t.Fatalf("turn 2: expected onboarding briefing on retry, got %q", del.prompts[1])
	}
	if strings.Index(del.prompts[1], fmt.Sprintf("[NERV 시스템 작업 프로토콜 온보딩 - rev %d]", nervOnboardingProtocolRevision)) > strings.Index(del.prompts[1], seat.Instructions) {
		t.Fatalf("turn 2: expected onboarding briefing before seat instructions")
	}
	if _, ok := svc.SeatOnboardingStatus(seat, sessID); !ok {
		t.Fatalf("turn 2 succeeded: expected onboarding receipt recorded")
	}

	// 3. Subsequent Dock turn on same persisted session MUST NOT duplicate onboarding.
	_, err = svc.AskSeatFromDock(context.Background(), zone.Open, seat.SeatID, sessID, "후속 질문", "req-3")
	if err != nil {
		t.Fatalf("AskSeatFromDock turn 3: %v", err)
	}
	if len(del.prompts) != 3 || strings.Contains(del.prompts[2], fmt.Sprintf("[NERV 시스템 작업 프로토콜 온보딩 - rev %d]", nervOnboardingProtocolRevision)) {
		t.Fatalf("turn 3: expected onboarding skipped on subsequent dock turn, got %q", del.prompts[2])
	}

	// 4. Subsequent case solve on the same session MUST ALSO skip onboarding (no cross-path duplication).
	if got, _ := svc.nervOnboardingForTurn(seat, sessID, false); got != "" {
		t.Fatalf("case solve after dock onboarding: expected no duplicate onboarding, got %q", got)
	}
}

func TestNervOnboardingAskDecisionOwnerInjectedOnce(t *testing.T) {
	root := t.TempDir()
	st, err := jsonl.New(root)
	if err != nil {
		t.Fatal(err)
	}
	seat := archetype.Seat{
		SeatID:            "dec-seat",
		ArchetypeID:       archetype.GrowthMarketer,
		Zone:              zone.Open,
		EndpointProfile:   "stub-ep",
		Delegate:          "agy",
		AllowedNamespaces: []string{"marketing/**"},
	}
	sessID := "ws-dec-1"
	var svc *Service
	del := &onboardingStubDelegate{
		name: "agy",
		onConsult: func(_ port.ConsultRequest) {
			writeSimulatedSessionBinding(t, svc, seat, sessID)
		},
	}
	svc = NewService(st, nil).WithExecutionEngine(nil, nil, map[string]port.DelegateAdapter{"agy": del})
	registerOnboardingTestSeat(t, svc, seat)

	ctx := context.Background()
	caseID := "CASE-ONB-DEC"
	if _, err := svc.OpenCase(ctx, caseID, "decision onboarding test", zone.Open, 30, 1.0); err != nil {
		t.Fatal(err)
	}
	decData, _ := json.Marshal(caseflow.DecisionItem{
		DecisionID:       "dec_onb_1",
		CaseID:           caseID,
		Kind:             caseflow.KindPactRatify,
		RiskTier:         caseflow.RiskHigh,
		Headline:         "방향 확인 필요",
		BlockingImpact:   "대기",
		TriedAndEvidence: []string{"초기 조사 완료"},
		Options: []caseflow.DecisionOption{
			{OptionID: "approve_pact", Label: "승인", ExpectedOutcome: "계속", Risk: "낮음"},
			{OptionID: "reject_pact", Label: "거절", ExpectedOutcome: "종료", Risk: "낮음"},
		},
		ApproveOptions: []string{"approve_pact"},
		SystemActions:  []string{"defer", "abort_case"},
		Recommendation: "approve_pact",
	})
	if _, err := st.AppendCase(ctx, caseID, ledger.Event{
		Type: ledger.DecisionRequested, CaseID: caseID, Zone: zone.Open,
		Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: decData,
	}); err != nil {
		t.Fatal(err)
	}

	// Turn 1: AskDecisionOwnerInSession injects onboarding and records receipt.
	inq1, err := svc.AskDecisionOwnerInSession(ctx, caseID, "dec_onb_1", seat.SeatID, sessID, "근거를 설명해 주세요")
	if err != nil {
		t.Fatalf("AskDecisionOwnerInSession turn 1: %v", err)
	}
	if inq1.Source != "delegate_consult" {
		t.Fatalf("turn 1 source = %q, want delegate_consult (err=%q)", inq1.Source, inq1.Error)
	}
	if len(del.prompts) != 1 || !strings.Contains(del.prompts[0], fmt.Sprintf("[NERV 시스템 작업 프로토콜 온보딩 - rev %d]", nervOnboardingProtocolRevision)) {
		t.Fatalf("turn 1: expected onboarding in decision inquiry prompt, got %v", del.prompts)
	}

	// Turn 2: same persisted session skips onboarding.
	_, err = svc.AskDecisionOwnerInSession(ctx, caseID, "dec_onb_1", seat.SeatID, sessID, "추가 질문")
	if err != nil {
		t.Fatalf("AskDecisionOwnerInSession turn 2: %v", err)
	}
	if len(del.prompts) != 2 || strings.Contains(del.prompts[1], fmt.Sprintf("[NERV 시스템 작업 프로토콜 온보딩 - rev %d]", nervOnboardingProtocolRevision)) {
		t.Fatalf("turn 2: expected onboarding skipped on subsequent decision inquiry, got %q", del.prompts[1])
	}
}

func TestNervOnboardingPeerWorkInjectedOnce(t *testing.T) {
	root := t.TempDir()
	st, err := jsonl.New(root)
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, nil)
	seat := archetype.Seat{
		SeatID:   "peer-seat",
		Zone:     zone.Open,
		Delegate: "agy",
	}
	sessID := "ws-peer-1"
	c := &caseflow.Case{ID: "CASE-ONB-PEER", Zone: zone.Open, Appetite: caseflow.Appetite{MaxMinutes: 10, MaxCostUSD: 1.0}}
	cell := port.Cell{Path: t.TempDir()}

	var prompts []string
	call := func(_ context.Context, prompt string) (port.RunOutput, error) {
		prompts = append(prompts, prompt)
		writeSimulatedSessionBinding(t, svc, seat, sessID)
		return port.RunOutput{Text: "peer done"}, nil
	}

	// Turn 1 via withCasePeers injects onboarding and records receipt.
	if _, err := svc.withCasePeers(context.Background(), c, seat, sessID, "step-1", "run-1", cell, "do peer work", call); err != nil {
		t.Fatalf("withCasePeers turn 1: %v", err)
	}
	if len(prompts) != 1 || !strings.Contains(prompts[0], fmt.Sprintf("[NERV 시스템 작업 프로토콜 온보딩 - rev %d]", nervOnboardingProtocolRevision)) {
		t.Fatalf("turn 1: expected onboarding in peer work prompt, got %v", prompts)
	}

	// Turn 2 via withCasePeers on same persisted session skips onboarding.
	if _, err := svc.withCasePeers(context.Background(), c, seat, sessID, "step-2", "run-2", cell, "follow-up peer work", call); err != nil {
		t.Fatalf("withCasePeers turn 2: %v", err)
	}
	if len(prompts) != 2 || strings.Contains(prompts[1], fmt.Sprintf("[NERV 시스템 작업 프로토콜 온보딩 - rev %d]", nervOnboardingProtocolRevision)) {
		t.Fatalf("turn 2: expected onboarding skipped on subsequent peer turn, got %q", prompts[1])
	}
}
