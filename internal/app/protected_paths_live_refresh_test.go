package app

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type midTurnProtectedApprovalDelegate struct {
	mu                 sync.Mutex
	turns              int
	seenAllowProtected []bool
	seenPrompts        []string
	onTurn             func(turn int, req port.ExecuteRequest) (port.RunOutput, error)
}

func (d *midTurnProtectedApprovalDelegate) Name() string        { return "magi" }
func (d *midTurnProtectedApprovalDelegate) ModelFamily() string { return "stub" }
func (d *midTurnProtectedApprovalDelegate) Probe(context.Context) (port.ProbeResult, error) {
	return port.ProbeResult{}, nil
}
func (d *midTurnProtectedApprovalDelegate) Interrupt(context.Context, string) error { return nil }
func (d *midTurnProtectedApprovalDelegate) TemplateCapabilities() []archetype.Capability {
	return []archetype.Capability{archetype.CapRepoRead, archetype.CapCellWrite}
}
func (d *midTurnProtectedApprovalDelegate) Consult(context.Context, port.ConsultRequest) (port.RunOutput, error) {
	return port.RunOutput{}, nil
}
func (d *midTurnProtectedApprovalDelegate) Verify(context.Context, port.VerifyRequest) (port.RunOutput, error) {
	return port.RunOutput{}, nil
}
func (d *midTurnProtectedApprovalDelegate) Execute(_ context.Context, req port.ExecuteRequest) (port.RunOutput, error) {
	d.mu.Lock()
	d.turns++
	turn := d.turns
	d.seenAllowProtected = append(d.seenAllowProtected, req.Task.AllowProtectedPaths)
	d.seenPrompts = append(d.seenPrompts, req.DirectPrompt)
	d.mu.Unlock()
	return d.onTurn(turn, req)
}

func approveProtectedPathsForTest(t *testing.T, ctx context.Context, svc *Service, caseID string) {
	t.Helper()
	dec, err := svc.RequestProtectedPathsApproval(ctx, caseID, "ci.yml 수정 승인")
	if err != nil {
		t.Fatalf("RequestProtectedPathsApproval: %v", err)
	}
	if err := svc.ResolveDecision(ctx, caseID, dec.DecisionID, "approve_protected_paths"); err != nil {
		t.Fatalf("ResolveDecision(approve_protected_paths): %v", err)
	}
}

func TestSolveCaseAutonomously_MidTurnProtectedApprovalPreventsTamperFalsePositive(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var svc *Service
	const caseID = "CASE-PROT-MIDTURN-267"

	del := &midTurnProtectedApprovalDelegate{}
	del.onTurn = func(turn int, req port.ExecuteRequest) (port.RunOutput, error) {
		// Operator approves protected paths mid-turn, then agent edits .github/workflows/ci.yml.
		approveProtectedPathsForTest(t, ctx, svc, caseID)
		wfPath := filepath.Join(req.CellPath, ".github", "workflows", "ci.yml")
		if err := os.MkdirAll(filepath.Dir(wfPath), 0o755); err != nil {
			return port.RunOutput{}, err
		}
		if err := os.WriteFile(wfPath, []byte("name: ci\n# approved mid-turn\n"), 0o644); err != nil {
			return port.RunOutput{}, err
		}
		return port.RunOutput{Text: "보호 경로 승인 후 ci.yml 수정 및 검증 완료"}, nil
	}
	judge := &strictWorktreeJudge{}
	var repo string
	svc, repo = setupCheckpointTestEnv(t, del, judge)

	if _, err := svc.OpenCase(ctx, caseID, "턴 도중 보호 경로 승인 시 변조 오탐 방지", zone.Secure, 30, 1.0); err != nil {
		t.Fatalf("OpenCase: %v", err)
	}

	res, err := svc.SolveCaseAutonomously(ctx, AutonomousSolveRequest{
		CaseID:       caseID,
		SeatID:       "magi",
		SessionID:    "sess-prot-1",
		TargetBranch: "main",
	})
	if err != nil {
		t.Fatalf("SolveCaseAutonomously failed (false-positive tamper?): %v", err)
	}
	if res.ResultingHillState != caseflow.Verified {
		t.Fatalf("expected Verified, got %s (output=%q)", res.ResultingHillState, res.Output)
	}
	out, err := exec.Command("git", "-C", repo, "show", "main:.github/workflows/ci.yml").CombinedOutput()
	if err != nil || !strings.Contains(string(out), "approved mid-turn") {
		t.Fatalf("expected .github/workflows/ci.yml merged to main, got (%q, %v)", string(out), err)
	}
}

func TestSolveCaseAutonomously_MidTurnProtectedApprovalRebindsNextTurnWithNotice(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var svc *Service
	const caseID = "CASE-PROT-REBIND-267"

	del := &midTurnProtectedApprovalDelegate{}
	del.onTurn = func(turn int, req port.ExecuteRequest) (port.RunOutput, error) {
		if turn == 1 {
			// Turn 1 starts with AllowProtectedPaths=false; approval arrives mid-turn,
			// but simulated old OS sandbox blocks writing .github/workflows/ci.yml.
			approveProtectedPathsForTest(t, ctx, svc, caseID)
			return port.RunOutput{Text: "보호 경로 승인 완료, 새 샌드박스 반영 대기"}, nil
		}
		// Turn 2 must receive AllowProtectedPaths=true and [Protected Paths Approved] notice.
		wfPath := filepath.Join(req.CellPath, ".github", "workflows", "ci.yml")
		if err := os.MkdirAll(filepath.Dir(wfPath), 0o755); err != nil {
			return port.RunOutput{}, err
		}
		if err := os.WriteFile(wfPath, []byte("name: ci\n# written in rebound turn 2\n"), 0o644); err != nil {
			return port.RunOutput{}, err
		}
		return port.RunOutput{Text: "재바인딩된 2번째 턴에서 ci.yml 수정 및 검증 완료"}, nil
	}
	judge := &strictWorktreeJudge{}
	var repo string
	svc, repo = setupCheckpointTestEnv(t, del, judge)

	if _, err := svc.OpenCase(ctx, caseID, "턴 도중 승인 시 후속 턴 AllowProtectedPaths=true 재바인딩", zone.Secure, 30, 1.0); err != nil {
		t.Fatalf("OpenCase: %v", err)
	}

	res, err := svc.SolveCaseAutonomously(ctx, AutonomousSolveRequest{
		CaseID:       caseID,
		SeatID:       "magi",
		SessionID:    "sess-prot-2",
		TargetBranch: "main",
	})
	if err != nil {
		t.Fatalf("SolveCaseAutonomously: %v", err)
	}
	if res.ResultingHillState != caseflow.Verified {
		t.Fatalf("expected Verified, got %s (output=%q)", res.ResultingHillState, res.Output)
	}
	if len(del.seenAllowProtected) != 2 {
		t.Fatalf("expected 2 turns (initial + rebound), got %d (%v)", len(del.seenAllowProtected), del.seenAllowProtected)
	}
	if del.seenAllowProtected[0] != false || del.seenAllowProtected[1] != true {
		t.Fatalf("expected AllowProtectedPaths [false, true], got %v", del.seenAllowProtected)
	}
	if !strings.Contains(del.seenPrompts[1], "[Protected Paths Approved]") {
		t.Fatalf("expected follow-up turn prompt to include [Protected Paths Approved] notice, got %q", del.seenPrompts[1])
	}
	out, err := exec.Command("git", "-C", repo, "show", "main:.github/workflows/ci.yml").CombinedOutput()
	if err != nil || !strings.Contains(string(out), "written in rebound turn 2") {
		t.Fatalf("expected rebound ci.yml merged to main, got (%q, %v)", string(out), err)
	}
}

func TestGetAssignmentReflectsLiveModeHillStateAndProtectedPathsStatus(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	svc, repo := setupCheckpointTestEnv(t, &midTurnProtectedApprovalDelegate{}, &strictWorktreeJudge{})

	const caseID = "CASE-ASSIGN-LIVE-267"
	c, err := svc.OpenCase(ctx, caseID, "get_assignment 실시간 권한 상태 노출 검증", zone.Secure, 30, 1.0)
	if err != nil {
		t.Fatalf("OpenCase: %v", err)
	}
	if err := svc.appendCaseHillMove(ctx, c, c.State, caseflow.CellRunning, 0, "magi", "sess-live", "running"); err != nil {
		t.Fatalf("appendCaseHillMove: %v", err)
	}

	const runID = "run-assign-live-267"
	svc.activeRunsMu.Lock()
	svc.activeRuns[runID] = activeRunEntry{
		info: ActiveRunInfo{
			RunID:  runID,
			CaseID: caseID,
			SeatID: "magi",
			Mode:   "execute",
		},
	}
	svc.activeRunsMu.Unlock()

	g := &peerGroup{
		svc:     svc,
		c:       c,
		owner:   archetype.Seat{SeatID: "magi", Zone: zone.Secure},
		step:    "case_solve",
		session: "sess-live",
		runID:   runID,
		cell:    port.Cell{Path: repo, RepoBacked: true, Branch: "main"},
		request: "check live assignment fields",
	}

	check := func(wantAllowed, wantPending bool) {
		t.Helper()
		raw, err := g.assignment(ctx)
		if err != nil {
			t.Fatalf("assignment: %v", err)
		}
		m, ok := raw.(map[string]any)
		if !ok {
			t.Fatalf("unexpected assignment payload type %T", raw)
		}
		if m["mode"] != "execute" {
			t.Fatalf("mode = %v, want execute", m["mode"])
		}
		if m["hill_state"] != string(caseflow.CellRunning) {
			t.Fatalf("hill_state = %v, want %s", m["hill_state"], caseflow.CellRunning)
		}
		if m["protected_paths_allowed"] != wantAllowed {
			t.Fatalf("protected_paths_allowed = %v, want %v", m["protected_paths_allowed"], wantAllowed)
		}
		if m["protected_paths_pending"] != wantPending {
			t.Fatalf("protected_paths_pending = %v, want %v", m["protected_paths_pending"], wantPending)
		}
	}

	// 1. Before any request: allowed=false, pending=false.
	check(false, false)

	// 2. While approval card is pending: allowed=false, pending=true.
	dec, err := svc.RequestProtectedPathsApproval(ctx, caseID, "need ci.yml write")
	if err != nil {
		t.Fatalf("RequestProtectedPathsApproval: %v", err)
	}
	check(false, true)

	// 3. After operator approval: allowed=true, pending=false.
	if err := svc.ResolveDecision(ctx, caseID, dec.DecisionID, "approve_protected_paths"); err != nil {
		t.Fatalf("ResolveDecision: %v", err)
	}
	check(true, false)
}
