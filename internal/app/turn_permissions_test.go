package app

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestFormatTurnPermissionSnapshot_AllModesAndStates(t *testing.T) {
	t.Parallel()

	gotConsult := FormatTurnPermissionSnapshot(TurnPermissionSnapshot{
		Mode:             "consult",
		CanWriteWorktree: false,
	})
	wantConsult := "[현재 권한] 모드: consult(읽기 전용) | 작업트리 쓰기: 불가 | 보호 경로 쓰기: 불가 | GitHub·GitLab 쓰기: 작업트리와 별도 판정(secure·역할·범위·allow_outbound_push). consult에서도 대상이 명확한 이슈 생성 요청은 nerv_github_issue_update 또는 nerv_gitlab_issue_update의 action=create 사용 (이 턴의 최신 기준)"
	if gotConsult != wantConsult {
		t.Fatalf("consult snapshot = %q, want %q", gotConsult, wantConsult)
	}

	gotPlan := FormatTurnPermissionSnapshot(TurnPermissionSnapshot{
		Mode:                  "plan",
		CanWriteWorktree:      false,
		CaseID:                "CASE-268",
		HillState:             caseflow.Investigating,
		PlanMode:              true,
		ProtectedPathsPending: true,
	})
	for _, want := range []string{
		"[현재 권한]",
		"모드: plan(계획/조사·읽기 전용)",
		"작업트리 쓰기: 불가",
		"보호 경로 쓰기: 승인 대기",
		"케이스: CASE-268 (investigating)",
		"플랜 모드: 활성",
		"(이 턴의 최신 기준)",
	} {
		if !strings.Contains(gotPlan, want) {
			t.Fatalf("plan snapshot missing %q: %q", want, gotPlan)
		}
	}

	gotExec := FormatTurnPermissionSnapshot(TurnPermissionSnapshot{
		Mode:                  "execute",
		CanWriteWorktree:      true,
		CaseID:                "CASE-268",
		HillState:             caseflow.CellRunning,
		ProtectedPathsAllowed: true,
	})
	for _, want := range []string{
		"[현재 권한]",
		"모드: execute(실행)",
		"작업트리 쓰기: 허용",
		"보호 경로 쓰기: 허용",
		"케이스: CASE-268 (cell_running)",
		"(이 턴의 최신 기준)",
	} {
		if !strings.Contains(gotExec, want) {
			t.Fatalf("execute snapshot missing %q: %q", want, gotExec)
		}
	}
	if strings.Contains(gotExec, "플랜 모드: 활성") {
		t.Fatalf("execute snapshot should not mark plan mode active: %q", gotExec)
	}
}

type permSnapshotCaptureDelegate struct {
	mu             sync.Mutex
	consultPrompts []string
	executePrompts []string
}

func (d *permSnapshotCaptureDelegate) Name() string        { return "magi" }
func (d *permSnapshotCaptureDelegate) ModelFamily() string { return "stub" }
func (d *permSnapshotCaptureDelegate) Probe(context.Context) (port.ProbeResult, error) {
	return port.ProbeResult{}, nil
}
func (d *permSnapshotCaptureDelegate) Interrupt(context.Context, string) error { return nil }
func (d *permSnapshotCaptureDelegate) TemplateCapabilities() []archetype.Capability {
	return []archetype.Capability{archetype.CapRepoRead, archetype.CapCellWrite}
}
func (d *permSnapshotCaptureDelegate) Verify(context.Context, port.VerifyRequest) (port.RunOutput, error) {
	return port.RunOutput{}, nil
}
func (d *permSnapshotCaptureDelegate) Consult(_ context.Context, req port.ConsultRequest) (port.RunOutput, error) {
	d.mu.Lock()
	d.consultPrompts = append(d.consultPrompts, req.Prompt)
	d.mu.Unlock()
	return port.RunOutput{Text: "플랜 조사 완료"}, nil
}
func (d *permSnapshotCaptureDelegate) Execute(_ context.Context, req port.ExecuteRequest) (port.RunOutput, error) {
	d.mu.Lock()
	d.executePrompts = append(d.executePrompts, req.DirectPrompt)
	d.mu.Unlock()
	return port.RunOutput{Text: "자율 실행 완료"}, nil
}

func TestPlanAndExecuteTurnsInjectLivePermissionSnapshots(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	del := &permSnapshotCaptureDelegate{}
	judge := &strictWorktreeJudge{}
	svc, _ := setupCheckpointTestEnv(t, del, judge)

	const caseID = "CASE-PERM-SNAP-268"
	if _, err := svc.OpenCase(ctx, caseID, "권한 스냅샷 주입 검증", zone.Secure, 30, 1.0); err != nil {
		t.Fatalf("OpenCase: %v", err)
	}

	// 1. Plan/Investigate turn (uphill.go) while protected paths are pending.
	dec, err := svc.RequestProtectedPathsApproval(ctx, caseID, "ci.yml 수정 필요")
	if err != nil {
		t.Fatalf("RequestProtectedPathsApproval: %v", err)
	}
	if _, err := svc.InvestigateCase(ctx, InvestigateRequest{
		CaseID:    caseID,
		SeatID:    "magi",
		SessionID: "sess-snap-268",
		Question:  "구현 계획을 세워줘",
	}); err != nil {
		t.Fatalf("InvestigateCase: %v", err)
	}
	if len(del.consultPrompts) != 1 {
		t.Fatalf("expected 1 consult prompt, got %d", len(del.consultPrompts))
	}
	planFirstLine := strings.SplitN(del.consultPrompts[0], "\n", 2)[0]
	for _, want := range []string{
		"[현재 권한]",
		"모드: plan(계획/조사·읽기 전용)",
		"작업트리 쓰기: 불가",
		"보호 경로 쓰기: 승인 대기",
		"케이스: " + caseID,
		"플랜 모드: 활성",
	} {
		if !strings.Contains(planFirstLine, want) {
			t.Fatalf("plan turn header missing %q: %q", want, planFirstLine)
		}
	}

	// 2. Approve protected paths, then run autonomous execute turn (case_autonomous.go).
	if err := svc.ResolveDecision(ctx, caseID, dec.DecisionID, "approve_protected_paths"); err != nil {
		t.Fatalf("ResolveDecision: %v", err)
	}
	if _, err := svc.SolveCaseAutonomously(ctx, AutonomousSolveRequest{
		CaseID:       caseID,
		SeatID:       "magi",
		SessionID:    "sess-snap-268",
		TargetBranch: "main",
	}); err != nil {
		t.Fatalf("SolveCaseAutonomously: %v", err)
	}
	if len(del.executePrompts) == 0 {
		t.Fatal("expected at least 1 execute prompt")
	}
	execFirstLine := strings.SplitN(del.executePrompts[0], "\n", 2)[0]
	for _, want := range []string{
		"[현재 권한]",
		"모드: execute(실행)",
		"작업트리 쓰기: 허용",
		"보호 경로 쓰기: 허용",
		"케이스: " + caseID + " (cell_running)",
	} {
		if !strings.Contains(execFirstLine, want) {
			t.Fatalf("execute turn header missing %q: %q", want, execFirstLine)
		}
	}
}
