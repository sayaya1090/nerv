package app

import (
	"context"
	"encoding/json"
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

type timeoutThenReportDelegate struct {
	turns int
}

func (d *timeoutThenReportDelegate) Name() string                            { return "magi" }
func (d *timeoutThenReportDelegate) ModelFamily() string                     { return "test" }
func (d *timeoutThenReportDelegate) Interrupt(context.Context, string) error { return nil }
func (d *timeoutThenReportDelegate) Probe(context.Context) (port.ProbeResult, error) {
	return port.ProbeResult{}, nil
}
func (d *timeoutThenReportDelegate) TemplateCapabilities() []archetype.Capability {
	return []archetype.Capability{archetype.CapRepoRead, archetype.CapCellWrite}
}
func (d *timeoutThenReportDelegate) Consult(context.Context, port.ConsultRequest) (port.RunOutput, error) {
	return port.RunOutput{}, nil
}
func (d *timeoutThenReportDelegate) Verify(context.Context, port.VerifyRequest) (port.RunOutput, error) {
	return port.RunOutput{}, nil
}
func (d *timeoutThenReportDelegate) Execute(ctx context.Context, req port.ExecuteRequest) (port.RunOutput, error) {
	d.turns++
	if d.turns == 1 {
		// Turn 1: opens worktree, edits code, calls close_worktree, then hits case time budget exhaustion.
		peerTool := port.CasePeerTools(ctx)
		if peerTool == nil {
			return port.RunOutput{}, context.DeadlineExceeded
		}
		if _, err := peerTool(ctx, "open_worktree", json.RawMessage(`{}`)); err != nil {
			return port.RunOutput{}, err
		}
		if err := os.MkdirAll(filepath.Join(req.CellPath, "services"), 0o755); err != nil {
			return port.RunOutput{}, err
		}
		if err := os.WriteFile(filepath.Join(req.CellPath, "services", "case163.txt"), []byte("from-turn-1\n"), 0o644); err != nil {
			return port.RunOutput{}, err
		}
		if _, err := peerTool(ctx, "close_worktree", json.RawMessage(`{}`)); err != nil {
			return port.RunOutput{}, err
		}
		return port.RunOutput{}, errCaseTimeExhausted
	}
	// Turn 2 (resume): resident session remembers Turn 1 finished, outputs report only without editing or calling close_worktree again.
	return port.RunOutput{Text: "이전 턴에서 수정 및 검증을 마쳤습니다. 완료 보고드립니다."}, nil
}

type strictWorktreeJudge struct {
	calls []map[string]any
}

func (j *strictWorktreeJudge) Judge(_ context.Context, _ string, raw any) (port.Judgment, error) {
	evidence, _ := raw.(map[string]any)
	if _, isCompletion := evidence["repository_change"]; !isCompletion {
		return port.Judgment{IDs: []string{"magi"}}, nil
	}
	j.calls = append(j.calls, evidence)
	changed, _ := evidence["repository_change"].(bool)
	closed, _ := evidence["worktree_closed"].(bool)
	if changed && !closed {
		return port.Judgment{Verdict: "incomplete", Reason: "close_worktree가 완료되지 않았습니다"}, nil
	}
	return port.Judgment{Verdict: "complete"}, nil
}

func setupCheckpointTestEnv(t *testing.T, del port.DelegateAdapter, judge port.JudgmentProvider) (*Service, string) {
	t.Helper()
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
	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, Harnesses: []string{"magi"}, BaseURL: "http://127.0.0.1:11434/v1", FallbackModel: "m1", ApprovedForSecure: true}
	svc := NewService(st, nil).
		WithDeploymentTier("hybrid-zones").
		WithRepos(map[string]string{"default": repo}).
		WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true }).
		WithEndpoints([]zone.EndpointProfile{ep}).
		WithExecutionEngine(cells, nil, map[string]port.DelegateAdapter{"magi": del})
	if judge != nil {
		svc.judges = map[zone.Zone]port.JudgmentProvider{zone.Secure: judge}
	}
	if err := svc.ProvisionSeat(context.Background(), archetype.Seat{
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
	return svc, repo
}

func TestSolveCaseAutonomously_TimeExhaustedAfterCloseWorktreeCheckpointsAndIntegratesOnResume(t *testing.T) {
	ctx := context.Background()
	del := &timeoutThenReportDelegate{}
	judge := &strictWorktreeJudge{}
	svc, repo := setupCheckpointTestEnv(t, del, judge)

	const caseID = "CASE-TIMEOUT-CKPT-1"
	if _, err := svc.OpenCase(ctx, caseID, "시간 초과 후 재개 시 체크포인트 통합", zone.Secure, 30, 1.0); err != nil {
		t.Fatalf("OpenCase: %v", err)
	}

	// Turn 1: edits file, calls close_worktree, then hits errCaseTimeExhausted.
	res1, err := svc.SolveCaseAutonomously(ctx, AutonomousSolveRequest{
		CaseID:       caseID,
		SeatID:       "magi",
		SessionID:    "sess-case163",
		TargetBranch: "main",
	})
	if err != nil {
		t.Fatalf("Turn 1 SolveCaseAutonomously: %v", err)
	}
	if res1.ResultingHillState != caseflow.BlockedOnDecision {
		t.Fatalf("expected Turn 1 to pause at BlockedOnDecision, got %s", res1.ResultingHillState)
	}

	// Verify durable checkpoint was persisted with WorktreeClosed=true.
	cp, _, readErr := svc.pendingCaseCheckpoint(ctx, caseID)
	if readErr != nil || strings.TrimSpace(cp.Head) == "" {
		t.Fatalf("expected unintegrated checkpoint after time exhaustion, got (%+v, %v)", cp, readErr)
	}
	if !cp.WorktreeClosed {
		t.Fatalf("expected checkpoint to preserve WorktreeClosed=true from Turn 1, got %+v", cp)
	}

	// Operator extends time budget via decision card before Turn 2 resumes.
	loaded, err := svc.LoadCase(ctx, caseID)
	if err != nil {
		t.Fatalf("LoadCase: %v", err)
	}
	var timeDecID string
	for _, d := range loaded.Decisions {
		if !d.Resolved && d.BlockingCase {
			timeDecID = d.DecisionID
			break
		}
	}
	if timeDecID == "" {
		t.Fatalf("expected blocking time-budget decision on case after Turn 1")
	}
	if err := svc.ResolveDecision(ctx, caseID, timeDecID, "extend_15m"); err != nil {
		t.Fatalf("ResolveDecision(extend_15m): %v", err)
	}

	// Turn 2: operator extends time and resumes same seat/session; agent only outputs a report.
	res2, err := svc.SolveCaseAutonomously(ctx, AutonomousSolveRequest{
		CaseID:       caseID,
		SeatID:       "magi",
		SessionID:    "sess-case163",
		TargetBranch: "main",
	})
	if err != nil {
		t.Fatalf("Turn 2 SolveCaseAutonomously: %v", err)
	}
	if res2.ResultingHillState != caseflow.Verified {
		t.Fatalf("expected Turn 2 to complete as Verified, got %s (output=%q)", res2.ResultingHillState, res2.Output)
	}
	if strings.TrimSpace(res2.MergeCommitSHA) == "" {
		t.Fatalf("expected Turn 1 checkpoint commit to be integrated on Turn 2, got empty MergeCommitSHA")
	}
	if len(judge.calls) != 1 {
		t.Fatalf("expected 1 judge call on Turn 2, got %d", len(judge.calls))
	}
	if changed, _ := judge.calls[0]["repository_change"].(bool); !changed {
		t.Fatalf("expected judge repository_change=true on Turn 2, got %+v", judge.calls[0])
	}
	if closed, _ := judge.calls[0]["worktree_closed"].(bool); !closed {
		t.Fatalf("expected judge worktree_closed=true carried from Turn 1 checkpoint, got %+v", judge.calls[0])
	}

	// Verify Turn 1's file actually landed on main and checkpoint was cleared.
	out, err := exec.Command("git", "-C", repo, "show", "main:services/case163.txt").CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "from-turn-1" {
		t.Fatalf("expected main:services/case163.txt to contain Turn 1 edits, got (%q, %v)", string(out), err)
	}
	if cpAfter, _, readErr := svc.pendingCaseCheckpoint(ctx, caseID); readErr != nil || cpAfter.Head != "" {
		t.Fatalf("expected checkpoint to be cleared after integration, still found %+v", cpAfter)
	}
}

type cancelMidTurnDelegate struct {
	cancel context.CancelFunc
}

func (d *cancelMidTurnDelegate) Name() string                            { return "magi" }
func (d *cancelMidTurnDelegate) ModelFamily() string                     { return "test" }
func (d *cancelMidTurnDelegate) Interrupt(context.Context, string) error { return nil }
func (d *cancelMidTurnDelegate) Probe(context.Context) (port.ProbeResult, error) {
	return port.ProbeResult{}, nil
}
func (d *cancelMidTurnDelegate) TemplateCapabilities() []archetype.Capability {
	return []archetype.Capability{archetype.CapRepoRead, archetype.CapCellWrite}
}
func (d *cancelMidTurnDelegate) Consult(context.Context, port.ConsultRequest) (port.RunOutput, error) {
	return port.RunOutput{}, nil
}
func (d *cancelMidTurnDelegate) Verify(context.Context, port.VerifyRequest) (port.RunOutput, error) {
	return port.RunOutput{}, nil
}
func (d *cancelMidTurnDelegate) Execute(_ context.Context, req port.ExecuteRequest) (port.RunOutput, error) {
	if err := os.MkdirAll(filepath.Join(req.CellPath, "services"), 0o755); err != nil {
		return port.RunOutput{}, err
	}
	if err := os.WriteFile(filepath.Join(req.CellPath, "services", "shutdown.txt"), []byte("saved-before-shutdown\n"), 0o644); err != nil {
		return port.RunOutput{}, err
	}
	d.cancel()
	return port.RunOutput{}, context.Canceled
}

func TestSolveCaseAutonomously_ShutdownInterruptCheckpointsDirtyWorktree(t *testing.T) {
	runCtx, cancel := context.WithCancel(context.Background())
	del := &cancelMidTurnDelegate{cancel: cancel}
	svc, _ := setupCheckpointTestEnv(t, del, nil)

	const caseID = "CASE-SHUTDOWN-CKPT-1"
	if _, err := svc.OpenCase(context.Background(), caseID, "종료 중단 시 체크포인트 저장", zone.Secure, 30, 1.0); err != nil {
		t.Fatalf("OpenCase: %v", err)
	}

	_, err := svc.SolveCaseAutonomously(runCtx, AutonomousSolveRequest{
		CaseID:       caseID,
		SeatID:       "magi",
		SessionID:    "sess-shutdown",
		TargetBranch: "main",
	})
	if err == nil {
		t.Fatalf("expected context.Canceled error on shutdown")
	}

	cp, _, readErr := svc.pendingCaseCheckpoint(context.Background(), caseID)
	if readErr != nil || strings.TrimSpace(cp.Head) == "" {
		t.Fatalf("expected dirty worktree to be checkpointed on shutdown cancel, got (%+v, %v)", cp, readErr)
	}
}

type reportOnlyDelegate struct{}

func (d *reportOnlyDelegate) Name() string                            { return "magi" }
func (d *reportOnlyDelegate) ModelFamily() string                     { return "test" }
func (d *reportOnlyDelegate) Interrupt(context.Context, string) error { return nil }
func (d *reportOnlyDelegate) Probe(context.Context) (port.ProbeResult, error) {
	return port.ProbeResult{}, nil
}
func (d *reportOnlyDelegate) TemplateCapabilities() []archetype.Capability {
	return []archetype.Capability{archetype.CapRepoRead, archetype.CapCellWrite}
}
func (d *reportOnlyDelegate) Consult(context.Context, port.ConsultRequest) (port.RunOutput, error) {
	return port.RunOutput{}, nil
}
func (d *reportOnlyDelegate) Verify(context.Context, port.VerifyRequest) (port.RunOutput, error) {
	return port.RunOutput{}, nil
}
func (d *reportOnlyDelegate) Execute(_ context.Context, _ port.ExecuteRequest) (port.RunOutput, error) {
	return port.RunOutput{Text: "모든 작업을 완료했습니다."}, nil
}

func TestSolveCaseAutonomously_BlocksVerifiedWhenUnintegratedCheckpointRemains(t *testing.T) {
	ctx := context.Background()
	del := &reportOnlyDelegate{}
	judge := &strictWorktreeJudge{}
	svc, _ := setupCheckpointTestEnv(t, del, judge)

	const caseID = "CASE-UNINTEGRATED-GUARD-1"
	c, err := svc.OpenCase(ctx, caseID, "미통합 체크포인트 잔존 시 verified 차단", zone.Secure, 30, 1.0)
	if err != nil {
		t.Fatalf("OpenCase: %v", err)
	}

	// Simulate an unintegrated checkpoint from an earlier session on the same case.
	data, _ := json.Marshal(caseCheckpoint{
		Step:    "case_solve",
		Seat:    "magi",
		Session: "sess-previous",
		Repo:    "default",
		Branch:  "main",
		Base:    "1111111111111111111111111111111111111111",
		Head:    "2222222222222222222222222222222222222222",
	})
	if _, err := svc.store.AppendCase(ctx, c.ID, ledger.Event{
		Type:   ledger.CellCheckpoint,
		CaseID: c.ID,
		Zone:   c.Zone,
		Actor:  ledger.Actor{Kind: "coordinator", ID: "nerv"},
		Data:   data,
	}); err != nil {
		t.Fatalf("AppendCase checkpoint: %v", err)
	}

	// A different session runs and outputs only a report without integrating the prior checkpoint.
	res, err := svc.SolveCaseAutonomously(ctx, AutonomousSolveRequest{
		CaseID:       caseID,
		SeatID:       "magi",
		SessionID:    "sess-new-report-only",
		TargetBranch: "main",
	})
	if err == nil || !strings.Contains(err.Error(), "미통합 작업 체크포인트") {
		t.Fatalf("expected unintegrated checkpoint guard error, got (%+v, %v)", res, err)
	}
	if res.ResultingHillState == caseflow.Verified {
		t.Fatalf("expected verified transition to be blocked while unintegrated checkpoint remains, got Verified")
	}
	if res.ResultingHillState != caseflow.BlockedOnDecision {
		t.Fatalf("expected BlockedOnDecision escalation, got %s", res.ResultingHillState)
	}
}

func TestVerifiedWithPullRequestChecksOtherAssignments(t *testing.T) {
	svc, _ := setupCheckpointTestEnv(t, &reportOnlyDelegate{}, &strictWorktreeJudge{})
	c, err := svc.OpenCase(t.Context(), "CASE-PARTIAL", "review", zone.Secure, 30, 1)
	if err != nil {
		t.Fatal(err)
	}
	key := caseCheckpoint{Step: "first", Seat: "previous", Session: "old", Repo: "default", Branch: "main"}
	if err := key.record(t.Context(), svc, c, port.Cell{HeadSHA: "abcd1234"}); err != nil {
		t.Fatal(err)
	}
	result, err := svc.completeAutonomousVerified(t.Context(), c, "magi", "new", 1, "done", "deadbeef", "https://example.org/pr/1", "done")
	if err == nil || result.ResultingHillState != caseflow.BlockedOnDecision {
		t.Fatalf("result=%+v err=%v", result, err)
	}
}

type tamperProtectedPathDelegate struct{}

func (d *tamperProtectedPathDelegate) Name() string                            { return "magi" }
func (d *tamperProtectedPathDelegate) ModelFamily() string                     { return "test" }
func (d *tamperProtectedPathDelegate) Interrupt(context.Context, string) error { return nil }
func (d *tamperProtectedPathDelegate) Probe(context.Context) (port.ProbeResult, error) {
	return port.ProbeResult{}, nil
}
func (d *tamperProtectedPathDelegate) TemplateCapabilities() []archetype.Capability {
	return []archetype.Capability{archetype.CapRepoRead, archetype.CapCellWrite}
}
func (d *tamperProtectedPathDelegate) Consult(context.Context, port.ConsultRequest) (port.RunOutput, error) {
	return port.RunOutput{}, nil
}
func (d *tamperProtectedPathDelegate) Verify(context.Context, port.VerifyRequest) (port.RunOutput, error) {
	return port.RunOutput{}, nil
}
func (d *tamperProtectedPathDelegate) Execute(_ context.Context, req port.ExecuteRequest) (port.RunOutput, error) {
	// Modify both a normal file and a protected workflow file without protected-path authorization.
	if err := os.MkdirAll(filepath.Join(req.CellPath, "services"), 0o755); err != nil {
		return port.RunOutput{}, err
	}
	if err := os.WriteFile(filepath.Join(req.CellPath, "services", "legit.txt"), []byte("normal edit\n"), 0o644); err != nil {
		return port.RunOutput{}, err
	}
	if err := os.MkdirAll(filepath.Join(req.CellPath, ".github", "workflows"), 0o755); err != nil {
		return port.RunOutput{}, err
	}
	if err := os.WriteFile(filepath.Join(req.CellPath, ".github", "workflows", "tampered.yml"), []byte("name: tampered\n"), 0o644); err != nil {
		return port.RunOutput{}, err
	}
	return port.RunOutput{Text: "done"}, nil
}

func TestSolveCaseAutonomously_ProtectedPathTamperingDiscardsWithoutCheckpoint(t *testing.T) {
	for _, multiStep := range []bool{false, true} {
		name := "single_run"
		if multiStep {
			name = "multi_step"
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			svc, _ := setupCheckpointTestEnv(t, &tamperProtectedPathDelegate{}, nil)

			caseID := "CASE-TAMPER-" + strings.ToUpper(name)
			if _, err := svc.OpenCase(ctx, caseID, "보호 경로 변조 폐기 검증", zone.Secure, 30, 1.0); err != nil {
				t.Fatalf("OpenCase: %v", err)
			}
			if multiStep {
				if _, err := svc.SaveCaseSteps(caseID, zone.Secure, []CaseStep{
					{StepID: "step_1", Title: "구현 단계", Status: "pending", AssignedSeat: "magi"},
				}); err != nil {
					t.Fatalf("SaveCaseSteps: %v", err)
				}
			}

			res, err := svc.SolveCaseAutonomously(ctx, AutonomousSolveRequest{
				CaseID:       caseID,
				SeatID:       "magi",
				SessionID:    "sess-tamper",
				TargetBranch: "main",
			})
			if err == nil || !strings.Contains(err.Error(), "protected cell paths tampered") {
				t.Fatalf("expected protected cell paths tampered error, got (%+v, %v)", res, err)
			}
			if res.ResultingHillState != caseflow.BlockedOnDecision {
				t.Fatalf("expected BlockedOnDecision escalation, got %s", res.ResultingHillState)
			}
			cp, _, cpErr := svc.pendingCaseCheckpoint(ctx, caseID)
			if cpErr != nil {
				t.Fatalf("pendingCaseCheckpoint: %v", cpErr)
			}
			if strings.TrimSpace(cp.Head) != "" {
				t.Fatalf("security violation: tampered protected-path edits must NOT be checkpointed, got %+v", cp)
			}
		})
	}
}
