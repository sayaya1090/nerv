package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/cell"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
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

type liveChatResumeDelegate struct {
	onReader           func(port.ConsultRequest)
	svc                *Service
	turns              int
	prompts            []string
	steerCalls         int
	explicitNeedsInput bool
}

func (d *liveChatResumeDelegate) Name() string                            { return "magi" }
func (d *liveChatResumeDelegate) ModelFamily() string                     { return "test" }
func (d *liveChatResumeDelegate) Interrupt(context.Context, string) error { return nil }
func (d *liveChatResumeDelegate) Probe(context.Context) (port.ProbeResult, error) {
	return port.ProbeResult{}, nil
}
func (d *liveChatResumeDelegate) TemplateCapabilities() []archetype.Capability {
	return []archetype.Capability{archetype.CapRepoRead, archetype.CapCellWrite}
}
func (d *liveChatResumeDelegate) Consult(_ context.Context, req port.ConsultRequest) (port.RunOutput, error) {
	if req.SeatID == "reader" {
		if d.onReader != nil {
			d.onReader(req)
		}
		d.svc.markRunHadInFlightChat(req.RunID)
		return port.RunOutput{Text: "등록해 드릴까요?"}, nil
	}
	return port.RunOutput{}, nil
}
func (d *liveChatResumeDelegate) Verify(context.Context, port.VerifyRequest) (port.RunOutput, error) {
	return port.RunOutput{}, nil
}
func (d *liveChatResumeDelegate) SteerInFlight(_ context.Context, _, _ string) error {
	d.steerCalls++
	return nil
}
func (d *liveChatResumeDelegate) Execute(ctx context.Context, req port.ExecuteRequest) (port.RunOutput, error) {
	d.turns++
	d.prompts = append(d.prompts, req.DirectPrompt)
	if d.turns == 1 {
		// Simulate operator sending a live dock message while the agent is executing the case.
		inq, err := d.svc.AskSeatFromDock(ctx, zone.Secure, "magi", req.Task.SessionID, "지금 어느 단계 진행 중이야?", "req-live-resume-1")
		if err != nil {
			return port.RunOutput{}, err
		}
		if inq.Source != "in_flight_chat" {
			return port.RunOutput{}, port.ErrInFlightSteerUnsupported
		}
		if d.explicitNeedsInput {
			return port.RunOutput{
				NeedsUserInput: true,
				QuestionText:   "배포 대상을 staging으로 할까요?",
				Text:           "배포 대상 확인이 필요합니다.",
			}, nil
		}
		// Agent replies to the live chat and ends the turn without code changes yet.
		return port.RunOutput{Text: "현재 코드 분석 중입니다. 이슈도 따로 등록해 드릴까요?"}, nil
	}
	// Turn 2 (auto-resumed without inbox halt): finishes the case implementation.
	if err := os.MkdirAll(filepath.Join(req.CellPath, "services"), 0o755); err != nil {
		return port.RunOutput{}, err
	}
	if err := os.WriteFile(filepath.Join(req.CellPath, "services", "resumed.txt"), []byte("completed after live chat\n"), 0o644); err != nil {
		return port.RunOutput{}, err
	}
	return port.RunOutput{Text: "실시간 대화 후 중단된 작업을 이어서 완료하고 검증했습니다."}, nil
}

type liveChatClarifyJudge struct{ completions int }

func (j *liveChatClarifyJudge) Judge(_ context.Context, _ string, raw any) (port.Judgment, error) {
	evidence, _ := raw.(map[string]any)
	if _, isCompletion := evidence["repository_change"]; !isCompletion {
		return port.Judgment{IDs: []string{"magi"}}, nil
	}
	j.completions++
	changed, _ := evidence["repository_change"].(bool)
	result, _ := evidence["result"].(string)
	if !changed && strings.Contains(result, "등록해 드릴까요?") {
		return port.Judgment{Verdict: "needs_input", Reason: "에이전트가 사용자 확인을 기다리고 있습니다"}, nil
	}
	if !changed {
		return port.Judgment{Verdict: "incomplete", Reason: "코드 변경이 없습니다"}, nil
	}
	return port.Judgment{Verdict: "complete"}, nil
}

func setupLiveChatAutonomousTest(t *testing.T, caseID string, explicitNeedsInput bool) (*Service, *liveChatResumeDelegate) {
	t.Helper()
	ctx := context.Background()
	root := t.TempDir()
	repo := filepath.Join(root, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	gitRun := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v (%s)", args, err, string(out))
		}
	}
	gitRun("init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("init\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRun("add", "README.md")
	gitRun("commit", "-m", "initial")

	st, err := jsonl.New(filepath.Join(root, "state"))
	if err != nil {
		t.Fatal(err)
	}
	cells, err := cell.NewMultiRepoProvider(map[string]string{"default": repo}, "default", filepath.Join(root, "cells"))
	if err != nil {
		t.Fatal(err)
	}
	del := &liveChatResumeDelegate{explicitNeedsInput: explicitNeedsInput}
	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, Harnesses: []string{"magi"}, BaseURL: "http://127.0.0.1:11434/v1", FallbackModel: "m1", ApprovedForSecure: true}
	svc := NewService(st, nil).
		WithDeploymentTier("hybrid-zones").
		WithRepos(map[string]string{"default": repo}).
		WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true }).
		WithEndpoints([]zone.EndpointProfile{ep}).
		WithExecutionEngine(cells, nil, map[string]port.DelegateAdapter{"magi": del})
	svc.judges = map[zone.Zone]port.JudgmentProvider{zone.Secure: &liveChatClarifyJudge{}}
	del.svc = svc

	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID:            "magi",
		ArchetypeID:       archetype.CodeReadWrite,
		Zone:              zone.Secure,
		RepoID:            "default",
		Delegate:          "magi",
		EndpointProfile:   "local",
		Model:             "m1",
		AllowedNamespaces: []string{"services/**"},
	}, ep); err != nil {
		t.Fatalf("ProvisionSeat: %v", err)
	}
	if _, err := svc.OpenCase(ctx, caseID, "실시간 대화 후 자동 재개 검증", zone.Secure, 30, 1.0); err != nil {
		t.Fatalf("OpenCase: %v", err)
	}
	return svc, del
}

func TestSolveCaseAutonomously_AutoResumesAfterInFlightDockChatWithoutInboxClarify(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	svc, del := setupLiveChatAutonomousTest(t, "CASE-LIVE-RESUME-1", false)

	res, err := svc.SolveCaseAutonomously(ctx, AutonomousSolveRequest{
		CaseID:       "CASE-LIVE-RESUME-1",
		SeatID:       "magi",
		TargetBranch: "main",
	})
	if err != nil {
		t.Fatalf("SolveCaseAutonomously: %v", err)
	}
	if del.steerCalls != 1 {
		t.Fatalf("expected 1 in-flight dock steer call, got %d", del.steerCalls)
	}
	if del.turns != 2 {
		t.Fatalf("expected 2 turns (live-chat interrupted turn + auto-resumed turn), got %d", del.turns)
	}
	if !strings.Contains(del.prompts[1], "운영자와의 실시간 대화 응답이 완료되었습니다") {
		t.Fatalf("expected auto-resume prompt on turn 2, got:\n%s", del.prompts[1])
	}
	if res.ResultingHillState != caseflow.Verified {
		t.Fatalf("expected case to auto-resume and finish Verified, got %s", res.ResultingHillState)
	}
	if strings.TrimSpace(res.MergeCommitSHA) == "" {
		t.Fatalf("expected MergeCommitSHA after resumed completion, got empty")
	}
	loaded, err := svc.LoadCase(ctx, "CASE-LIVE-RESUME-1")
	if err != nil {
		t.Fatalf("LoadCase: %v", err)
	}
	for _, d := range loaded.Decisions {
		if d.Kind == caseflow.KindAgentClarify {
			t.Fatalf("expected NO KindAgentClarify inbox card after live dock chat, got %+v", d)
		}
	}
}

func TestSolveCaseAutonomously_ExplicitNeedsUserInputStillEscalatesAfterLiveChat(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	svc, del := setupLiveChatAutonomousTest(t, "CASE-LIVE-CLARIFY-1", true)

	res, err := svc.SolveCaseAutonomously(ctx, AutonomousSolveRequest{
		CaseID:       "CASE-LIVE-CLARIFY-1",
		SeatID:       "magi",
		TargetBranch: "main",
	})
	if err != nil {
		t.Fatalf("SolveCaseAutonomously: %v", err)
	}
	if del.turns != 1 {
		t.Fatalf("expected explicit NeedsUserInput to stop on turn 1 without auto-resume, got %d turns", del.turns)
	}
	if res.ResultingHillState != caseflow.BlockedOnDecision {
		t.Fatalf("expected BlockedOnDecision for explicit NeedsUserInput, got %s", res.ResultingHillState)
	}
	loaded, err := svc.LoadCase(ctx, "CASE-LIVE-CLARIFY-1")
	if err != nil {
		t.Fatalf("LoadCase: %v", err)
	}
	foundClarify := false
	for _, d := range loaded.Decisions {
		if d.Kind == caseflow.KindAgentClarify && !d.Resolved {
			foundClarify = true
			break
		}
	}
	if !foundClarify {
		t.Fatalf("expected pending KindAgentClarify decision for explicit NeedsUserInput, got %+v", loaded.Decisions)
	}
}

func provisionConsultReader(t *testing.T, svc *Service) {
	t.Helper()
	ctx := t.Context()
	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, Harnesses: []string{"magi"}, BaseURL: "http://127.0.0.1:11434/v1", FallbackModel: "m1", ApprovedForSecure: true}
	if err := svc.ProvisionSeat(ctx, archetype.Seat{SeatID: "reader", ArchetypeID: archetype.CodeReadOnly, Zone: zone.Secure, RepoID: "default", Delegate: "magi", EndpointProfile: "local", Model: "m1", AllowedNamespaces: []string{"services/**"}}, ep); err != nil {
		t.Fatal(err)
	}
}

func TestConsultResumeLiveChatSkipsCompletion(t *testing.T) {
	ctx := context.Background()
	svc, _ := setupLiveChatAutonomousTest(t, "CASE-DOCK", false)
	provisionConsultReader(t, svc)
	res, err := svc.SolveCaseAutonomously(ctx, AutonomousSolveRequest{CaseID: "CASE-DOCK", SeatID: "reader"})
	if err != nil || !strings.Contains(res.Output, "실시간 문의 응답") {
		t.Fatal(res, err)
	}
	if n := svc.judges[zone.Secure].(*liveChatClarifyJudge).completions; n != 0 {
		t.Fatalf("live chat judged %d times", n)
	}
	c, events, err := svc.LoadCaseWithEvents(ctx, "CASE-DOCK")
	if err != nil || len(c.Decisions) > 0 || svc.CaseProgress(ctx, c, events).State != "ready" {
		t.Fatal(c, err)
	}
	_, seq := lastResume(events)
	d := CaseDispatch{Source: "consult_resume", Request: "live", Seat: "reader", ResumeSeq: seq}
	if seq == 0 || c.AssignedSeat != d.Seat || c.AssignedSession != res.SessionID {
		t.Fatalf("resume %d: ledger=%s/%s request=reader/%s", seq, c.AssignedSeat, c.AssignedSession, res.SessionID)
	}
	if err := svc.ClaimDispatch(ctx, c, d); err != nil {
		t.Fatal(err)
	}
	if err := svc.startConsultDispatch(ctx, c, d, "resumed"); err != nil {
		t.Fatal(err)
	}
}

func TestConsultResumeClaimGuards(t *testing.T) {
	ctx := t.Context()
	s, _ := setupLiveChatAutonomousTest(t, "CASE-GUARD", false)
	provisionConsultReader(t, s)
	if _, err := s.SolveCaseAutonomously(ctx, AutonomousSolveRequest{CaseID: "CASE-GUARD", SeatID: "reader"}); err != nil {
		t.Fatal(err)
	}
	c, events, err := s.LoadCaseWithEvents(ctx, "CASE-GUARD")
	if err != nil {
		t.Fatal(err)
	}
	m, seq := lastResume(events)
	if seq == 0 {
		t.Fatal("no resume")
	}
	d := CaseDispatch{Source: "consult_resume", Request: "guard", Seat: "reader", ResumeSeq: seq}
	for _, scope := range []MCPCallerScope{{Role: zone.RoleViewer}, {Role: zone.RoleOperator, WorkspaceID: "other"}, {Role: zone.RoleOperator, CaseID: "other"}} {
		if err := s.ClaimDispatch(WithMCPCallerScope(ctx, scope), c, d); err == nil {
			t.Fatal("unauthorized claim", scope)
		}
	}
	// Even without a write-capable engine surface, a writer must not inherit QA.
	copyCase := *c
	copyCase.AssignedSeat = "magi"
	m.AssignedSeat = "magi"
	data, _ := json.Marshal(m)
	writerEvents := []ledger.Event{{Type: ledger.HillMoved, Seq: seq, Data: data}}
	cells := s.cells
	s.cells = nil
	p, got := s.consultationProgress(ctx, &copyCase, writerEvents)
	s.cells = cells
	if got != 0 || p.State != "blocked" {
		t.Fatal(p, got)
	}
	held := *c
	held.Decisions = map[string]caseflow.DecisionItem{"hold": {Kind: caseflow.KindAgentClarify, Resolved: true}}
	data, _ = json.Marshal(decisionResolvedPayload{DecisionID: "hold", Action: "hold"})
	heldEvents := append([]ledger.Event{{Type: ledger.DecisionResolved, Data: data}}, events...)
	if p, got := s.consultationProgress(ctx, &held, heldEvents); got != 0 || operatorHold(&held, heldEvents) == "" {
		t.Fatal(p, got)
	}
	if err := s.ClaimDispatch(ctx, c, d); err != nil {
		t.Fatal(err)
	}
	if err := s.ClaimDispatch(ctx, c, d); err == nil {
		t.Fatal("duplicate claim")
	}
	data, _ = json.Marshal(PeerWork{ID: "new", Status: "running", To: "ui"})
	if _, err = s.store.AppendCase(ctx, c.ID, ledger.Event{CaseID: c.ID, Zone: c.Zone, Type: ledger.PeerWorkUpdated, Actor: ledger.Actor{Kind: "coordinator", ID: "test"}, Data: data}); err != nil {
		t.Fatal(err)
	}
	if err := s.startConsultDispatch(ctx, c, d, "unexpected"); err == nil {
		t.Fatal("new dependency ignored")
	}
	_, events, err = s.LoadCaseWithEvents(ctx, c.ID)
	if err != nil || len(DispatchHistory(events)) != 1 {
		t.Fatal(events, err)
	}
	t.Log("viewer, foreign workspace/case, writer, hold, duplicate claim, new peer: starts=0")
}

func TestConsultResumeReassignment(t *testing.T) {
	ctx := t.Context()
	const id = "CASE-REASSIGN"
	s, del := setupLiveChatAutonomousTest(t, id, false)
	provisionConsultReader(t, s)
	before, err := s.LoadCase(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("initial owner=%s/%s", before.AssignedSeat, before.AssignedSession)
	del.onReader = func(req port.ConsultRequest) {
		current, err := s.LoadCase(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("request=%s/%s ledger=%s/%s", req.SeatID, req.SessionID, current.AssignedSeat, current.AssignedSession)
		if current.AssignedSeat != req.SeatID || current.AssignedSession != req.SessionID {
			t.Fatal("reader was not bound before consultation")
		}
		res, err := s.ReassignCase(ctx, ReassignCaseRequest{CaseID: id, SeatID: "magi", SessionID: "new-session", ExpectedAssignedSeat: current.AssignedSeat})
		if err != nil || !res.Changed {
			t.Fatalf("reassign: %+v %v", res, err)
		}
	}
	_, err = s.SolveCaseAutonomously(ctx, AutonomousSolveRequest{CaseID: id, SeatID: "reader", SessionID: "reader-session"})
	if !errors.Is(err, errResumeChanged) {
		t.Fatalf("late result: %v", err)
	}
	c, events, err := s.LoadCaseWithEvents(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if _, seq := lastResume(events); seq != 0 || c.AssignedSeat != "magi" || c.AssignedSession != "new-session" {
		t.Fatal(c, seq)
	}
	t.Logf("preserved owner=%s/%s", c.AssignedSeat, c.AssignedSession)
	if _, err := s.SaveCaseSteps(id, c.Zone, []CaseStep{{StepID: "new", Title: "new owner task"}}); err != nil {
		t.Fatal(err)
	}
	del.onReader = func(port.ConsultRequest) { t.Fatal("stale reader started") }
	if _, err := s.SolveCaseAutonomously(ctx, AutonomousSolveRequest{CaseID: id, SeatID: "reader", SessionID: "reader-session"}); !errors.Is(err, errResumeChanged) {
		t.Fatalf("stale direct request: %v", err)
	}
	if steps := s.ListCaseSteps(id, c.Zone, c.Zone); len(steps) != 1 || steps[0].StepID != "new" {
		t.Fatalf("stale request changed steps: %+v", steps)
	}
}

func TestConsultResumeStaleAssignment(t *testing.T) {
	ctx := t.Context()
	const id = "CASE-STALE"
	s, _ := setupLiveChatAutonomousTest(t, id, false)
	provisionConsultReader(t, s)
	if _, err := s.SolveCaseAutonomously(ctx, AutonomousSolveRequest{CaseID: id, SeatID: "reader", SessionID: "reading"}); err != nil {
		t.Fatal(err)
	}
	c, events, err := s.LoadCaseWithEvents(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	m, seq := lastResume(events)
	if seq == 0 || c.AssignedSeat != "reader" || c.AssignedSession != "reading" || m.AssignedSeat != c.AssignedSeat || m.AssignedSession != c.AssignedSession {
		t.Fatal(c, m, seq)
	}
	t.Logf("request=reader/reading ledger=%s/%s resume=%d", c.AssignedSeat, c.AssignedSession, seq)
	d := CaseDispatch{Source: "consult_resume", Request: "stale", Seat: c.AssignedSeat, ResumeSeq: seq}
	if err := s.ClaimDispatch(ctx, c, d); err != nil {
		t.Fatal(err)
	}
	for _, session := range []string{"changed", "reading"} {
		if _, err := s.ReassignCase(ctx, ReassignCaseRequest{CaseID: id, SeatID: "reader", SessionID: session}); err != nil {
			t.Fatal(err)
		}
		if err := s.startConsultDispatch(ctx, c, d, "late"); !errors.Is(err, errResumeChanged) {
			t.Fatalf("started stale claim after %s: %v", session, err)
		}
	}
}
