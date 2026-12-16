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

func TestNervOnboardingSkippedForMCPHarnesses(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	st, err := jsonl.New(root)
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, nil)
	for _, harness := range []string{"magi", "claude", "agy", "codex", "opencode"} {
		seat := archetype.Seat{
			SeatID:   "seat-" + harness,
			Zone:     zone.Secure,
			Delegate: harness,
		}
		got, mark := svc.nervOnboardingForTurn(seat, "ws-default", false)
		if got != "" {
			t.Fatalf("harness %q receives onboarding via MCP initialize instructions; expected empty user prompt onboarding, got %q", harness, got)
		}
		mark()
		if gotReset, _ := svc.nervOnboardingForTurn(seat, "ws-default", true); gotReset != "" {
			t.Fatalf("harness %q with resetFresh=true: expected empty user prompt onboarding, got %q", harness, gotReset)
		}
	}
}

func TestNervOnboardingFallbackForNonMCPDelegates(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	st, err := jsonl.New(root)
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, nil)
	seat := archetype.Seat{
		SeatID:   "new-joiner",
		Zone:     zone.Secure,
		Delegate: "custom-http",
	}
	sessID := "ws-default"

	// 0. Before delivery, onboarding status is not recorded.
	if _, ok := svc.SeatOnboardingStatus(seat, sessID); ok {
		t.Fatalf("expected no onboarding status before first turn")
	}

	// 1. First turn for a non-MCP fallback delegate MUST inject the NERV onboarding briefing.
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
		"반복 호출하지 마세요",
		"온디맨드",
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
	t.Parallel()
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

func TestNervOnboardingAskSeatDockFallbackAndMCPSkip(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	st, err := jsonl.New(root)
	if err != nil {
		t.Fatal(err)
	}
	// Non-MCP fallback delegate receives onboarding in user prompt (and retries on error).
	seat := archetype.Seat{
		SeatID:            "dock-new-joiner",
		ArchetypeID:       archetype.GrowthMarketer,
		Zone:              zone.Open,
		EndpointProfile:   "stub-ep",
		Delegate:          "custom-http",
		AllowedNamespaces: []string{"marketing/**"},
		Instructions:      "항상 간결하게 답변하세요.",
	}
	mcpSeat := archetype.Seat{
		SeatID:            "dock-mcp-seat",
		ArchetypeID:       archetype.GrowthMarketer,
		Zone:              zone.Open,
		EndpointProfile:   "stub-ep",
		Delegate:          "agy",
		AllowedNamespaces: []string{"marketing/**"},
		Instructions:      "항상 간결하게 답변하세요.",
	}
	sessID := "ws-dock-1"
	del := &onboardingStubDelegate{
		name:      "custom-http",
		failCalls: 1,
	}
	mcpDel := &onboardingStubDelegate{name: "agy"}
	svc := NewService(st, nil).WithExecutionEngine(nil, nil, map[string]port.DelegateAdapter{
		"custom-http": del,
		"agy":         mcpDel,
	})
	registerOnboardingTestSeat(t, svc, seat)
	registerOnboardingTestSeat(t, svc, mcpSeat)

	// 1. First Dock turn fails on non-MCP fallback delegate -> onboarding WAS injected, receipt NOT recorded.
	_, err = svc.AskSeatFromDock(context.Background(), zone.Open, seat.SeatID, sessID, "네르프 지침 주입된 적 있냐", "req-1")
	if err != nil {
		t.Fatalf("AskSeatFromDock turn 1 returned unexpected error: %v", err)
	}
	if len(del.prompts) != 1 || !strings.Contains(del.prompts[0], fmt.Sprintf("[NERV 시스템 작업 프로토콜 온보딩 - rev %d]", nervOnboardingProtocolRevision)) {
		t.Fatalf("turn 1: expected fallback onboarding briefing in dock prompt, got %v", del.prompts)
	}
	if _, ok := svc.SeatOnboardingStatus(seat, sessID); ok {
		t.Fatalf("turn 1 failed: onboarding receipt must not be recorded before success")
	}

	// 2. Retry succeeds -> onboarding injected before seat instructions, and receipt recorded.
	inq2, err := svc.AskSeatFromDock(context.Background(), zone.Open, seat.SeatID, sessID, "네르프 지침 주입된 적 있냐", "req-2")
	if err != nil {
		t.Fatalf("AskSeatFromDock turn 2: %v", err)
	}
	if inq2.Source != "delegate_consult" {
		t.Fatalf("turn 2 source = %q, want delegate_consult (err=%q)", inq2.Source, inq2.Error)
	}
	if len(del.prompts) != 2 || !strings.Contains(del.prompts[1], fmt.Sprintf("[NERV 시스템 작업 프로토콜 온보딩 - rev %d]", nervOnboardingProtocolRevision)) {
		t.Fatalf("turn 2: expected fallback onboarding briefing on retry, got %q", del.prompts[1])
	}
	if strings.Index(del.prompts[1], fmt.Sprintf("[NERV 시스템 작업 프로토콜 온보딩 - rev %d]", nervOnboardingProtocolRevision)) > strings.Index(del.prompts[1], seat.Instructions) {
		t.Fatalf("turn 2: expected onboarding briefing before seat instructions")
	}
	if _, ok := svc.SeatOnboardingStatus(seat, sessID); !ok {
		t.Fatalf("turn 2 succeeded: expected onboarding receipt recorded")
	}

	// 3. MCP-attached harness (agy) MUST NOT inject user-prompt onboarding (it uses MCP initialize instructions).
	if _, err := svc.AskSeatFromDock(context.Background(), zone.Open, mcpSeat.SeatID, sessID, "상태 알려줘", "req-mcp-1"); err != nil {
		t.Fatalf("AskSeatFromDock mcp turn: %v", err)
	}
	if len(mcpDel.prompts) != 1 || strings.Contains(mcpDel.prompts[0], "[NERV 시스템 작업 프로토콜 온보딩") {
		t.Fatalf("MCP harness dock prompt must not duplicate user-prompt onboarding, got %q", mcpDel.prompts[0])
	}
}

func TestNervOnboardingAskDecisionOwnerFallbackAndMCPSkip(t *testing.T) {
	t.Parallel()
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
		Delegate:          "custom-http",
		AllowedNamespaces: []string{"marketing/**"},
	}
	mcpSeat := archetype.Seat{
		SeatID:            "dec-mcp-seat",
		ArchetypeID:       archetype.GrowthMarketer,
		Zone:              zone.Open,
		EndpointProfile:   "stub-ep",
		Delegate:          "agy",
		AllowedNamespaces: []string{"marketing/**"},
	}
	sessID := "ws-dec-1"
	del := &onboardingStubDelegate{name: "custom-http"}
	mcpDel := &onboardingStubDelegate{name: "agy"}
	svc := NewService(st, nil).WithExecutionEngine(nil, nil, map[string]port.DelegateAdapter{
		"custom-http": del,
		"agy":         mcpDel,
	})
	registerOnboardingTestSeat(t, svc, seat)
	registerOnboardingTestSeat(t, svc, mcpSeat)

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

	// Non-MCP delegate receives fallback onboarding.
	inq1, err := svc.AskDecisionOwnerInSession(ctx, caseID, "dec_onb_1", seat.SeatID, sessID, "근거를 설명해 주세요")
	if err != nil {
		t.Fatalf("AskDecisionOwnerInSession fallback: %v", err)
	}
	if inq1.Source != "delegate_consult" {
		t.Fatalf("fallback source = %q, want delegate_consult (err=%q)", inq1.Source, inq1.Error)
	}
	if len(del.prompts) != 1 || !strings.Contains(del.prompts[0], fmt.Sprintf("[NERV 시스템 작업 프로토콜 온보딩 - rev %d]", nervOnboardingProtocolRevision)) {
		t.Fatalf("expected fallback onboarding in decision inquiry prompt, got %v", del.prompts)
	}

	// MCP harness skips user-prompt onboarding.
	if _, err := svc.AskDecisionOwnerInSession(ctx, caseID, "dec_onb_1", mcpSeat.SeatID, sessID, "추가 질문"); err != nil {
		t.Fatalf("AskDecisionOwnerInSession mcp: %v", err)
	}
	if len(mcpDel.prompts) != 1 || strings.Contains(mcpDel.prompts[0], "[NERV 시스템 작업 프로토콜 온보딩") {
		t.Fatalf("MCP harness decision inquiry must not inject user-prompt onboarding, got %q", mcpDel.prompts[0])
	}
}

func TestNervOnboardingPeerWorkFallbackAndMCPSkip(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	st, err := jsonl.New(root)
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, nil)
	fallbackSeat := archetype.Seat{SeatID: "peer-seat", Zone: zone.Open, Delegate: "custom-http"}
	mcpSeat := archetype.Seat{SeatID: "peer-mcp-seat", Zone: zone.Open, Delegate: "agy"}
	sessID := "ws-peer-1"
	c := &caseflow.Case{ID: "CASE-ONB-PEER", Zone: zone.Open, Appetite: caseflow.Appetite{MaxMinutes: 10, MaxCostUSD: 1.0}}
	cell := port.Cell{Path: t.TempDir()}

	var fallbackPrompts, mcpPrompts []string
	if _, err := svc.withCasePeers(context.Background(), c, fallbackSeat, sessID, "step-1", "run-1", cell, "do peer work", func(_ context.Context, prompt string) (port.RunOutput, error) {
		fallbackPrompts = append(fallbackPrompts, prompt)
		return port.RunOutput{Text: "peer done"}, nil
	}); err != nil {
		t.Fatalf("withCasePeers fallback: %v", err)
	}
	if len(fallbackPrompts) != 1 || !strings.Contains(fallbackPrompts[0], fmt.Sprintf("[NERV 시스템 작업 프로토콜 온보딩 - rev %d]", nervOnboardingProtocolRevision)) {
		t.Fatalf("expected fallback onboarding in peer work prompt, got %v", fallbackPrompts)
	}

	if _, err := svc.withCasePeers(context.Background(), c, mcpSeat, sessID, "step-2", "run-2", cell, "follow-up peer work", func(_ context.Context, prompt string) (port.RunOutput, error) {
		mcpPrompts = append(mcpPrompts, prompt)
		return port.RunOutput{Text: "peer done"}, nil
	}); err != nil {
		t.Fatalf("withCasePeers mcp: %v", err)
	}
	if len(mcpPrompts) != 1 || strings.Contains(mcpPrompts[0], "[NERV 시스템 작업 프로토콜 온보딩") {
		t.Fatalf("MCP harness peer work prompt must not inject user-prompt onboarding, got %q", mcpPrompts[0])
	}
}
