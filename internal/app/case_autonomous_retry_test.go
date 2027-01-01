package app

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/cell"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type retryTodoOnlyDelegate struct {
	svc     *Service
	caseID  string
	turns   int
	prompts []string
}

func (d *retryTodoOnlyDelegate) Name() string                            { return "magi" }
func (d *retryTodoOnlyDelegate) ModelFamily() string                     { return "test" }
func (d *retryTodoOnlyDelegate) Interrupt(context.Context, string) error { return nil }
func (d *retryTodoOnlyDelegate) Probe(context.Context) (port.ProbeResult, error) {
	return port.ProbeResult{}, nil
}
func (d *retryTodoOnlyDelegate) TemplateCapabilities() []archetype.Capability {
	return []archetype.Capability{archetype.CapRepoRead, archetype.CapCellWrite}
}
func (d *retryTodoOnlyDelegate) Consult(context.Context, port.ConsultRequest) (port.RunOutput, error) {
	return port.RunOutput{}, nil
}
func (d *retryTodoOnlyDelegate) Verify(context.Context, port.VerifyRequest) (port.RunOutput, error) {
	return port.RunOutput{}, nil
}
func (d *retryTodoOnlyDelegate) Execute(_ context.Context, req port.ExecuteRequest) (port.RunOutput, error) {
	d.turns++
	d.prompts = append(d.prompts, req.DirectPrompt)
	if d.turns == 1 {
		// Turn 1: edits code in worktree, saves an unfinished todo, returns full implementation report.
		if err := os.MkdirAll(filepath.Join(req.CellPath, "services"), 0o755); err != nil {
			return port.RunOutput{}, err
		}
		if err := os.WriteFile(filepath.Join(req.CellPath, "services", "feature.txt"), []byte("implemented\n"), 0o644); err != nil {
			return port.RunOutput{}, err
		}
		_, _ = d.svc.SaveCaseSteps(d.caseID, zone.Secure, []CaseStep{
			{StepID: "todo_1", Title: "기능 구현", Status: "done"},
			{StepID: "todo_2", Title: "검증 및 마감", Status: "in_progress"},
		})
		return port.RunOutput{Text: "기능 구현과 테스트 검증을 완료했습니다."}, nil
	}
	// Turn 2 (retry): no further code edits, only marks todo_2 done and wraps up.
	_, _ = d.svc.SaveCaseSteps(d.caseID, zone.Secure, []CaseStep{
		{StepID: "todo_1", Title: "기능 구현", Status: "done"},
		{StepID: "todo_2", Title: "검증 및 마감", Status: "done"},
	})
	return port.RunOutput{Text: "투두를 모두 done 처리하고 마무리했습니다."}, nil
}

type recordingCompletionJudge struct {
	calls []map[string]any
}

func (j *recordingCompletionJudge) Judge(_ context.Context, _ string, raw any) (port.Judgment, error) {
	evidence, _ := raw.(map[string]any)
	if _, isCompletion := evidence["repository_change"]; !isCompletion {
		return port.Judgment{IDs: []string{"magi"}}, nil
	}
	j.calls = append(j.calls, evidence)
	changed, _ := evidence["repository_change"].(bool)
	result, _ := evidence["result"].(string)
	if !changed || !strings.Contains(result, "기능 구현과 테스트 검증을 완료했습니다.") {
		return port.Judgment{Verdict: "incomplete", Reason: "코드 변경 또는 구현 보고가 확인되지 않습니다"}, nil
	}
	return port.Judgment{Verdict: "complete"}, nil
}

func TestSolveCaseAutonomously_RetryAfterTodoOnlyPreservesCommittedChangesAndReport(t *testing.T) {
	t.Parallel()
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
	del := &retryTodoOnlyDelegate{caseID: "CASE-RETRY-1"}
	judge := &recordingCompletionJudge{}
	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, Harnesses: []string{"magi"}, BaseURL: "http://127.0.0.1:11434/v1", FallbackModel: "m1", ApprovedForSecure: true}
	svc := NewService(st, nil).
		WithDeploymentTier("hybrid-zones").
		WithRepos(map[string]string{"default": repo}).
		WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true }).
		WithEndpoints([]zone.EndpointProfile{ep}).
		WithExecutionEngine(cells, nil, map[string]port.DelegateAdapter{"magi": del})
	svc.judges = map[zone.Zone]port.JudgmentProvider{zone.Secure: judge}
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
	if _, err := svc.OpenCase(ctx, "CASE-RETRY-1", "기능 추가 후 마감", zone.Secure, 30, 1.0); err != nil {
		t.Fatalf("OpenCase: %v", err)
	}

	res, err := svc.SolveCaseAutonomously(ctx, AutonomousSolveRequest{
		CaseID:       "CASE-RETRY-1",
		SeatID:       "magi",
		TargetBranch: "main",
	})
	if err != nil {
		t.Fatalf("SolveCaseAutonomously: %v", err)
	}
	if del.turns != 2 {
		t.Fatalf("expected exactly 2 turns (turn 1 + todo-only retry), got %d", del.turns)
	}
	if !strings.Contains(del.prompts[1], "NERV 투두 체크리스트에 미완료 항목이 남아 있습니다") {
		t.Fatalf("expected clear todo-only retry prompt on turn 2, got:\n%s", del.prompts[1])
	}
	if res.ResultingHillState != caseflow.Verified {
		t.Fatalf("expected case to complete as Verified (not escalated to inbox), got %s", res.ResultingHillState)
	}
	if strings.TrimSpace(res.MergeCommitSHA) == "" {
		t.Fatalf("expected Turn 1 committed changes to be integrated on Turn 2, got empty MergeCommitSHA")
	}
	if len(judge.calls) != 1 {
		t.Fatalf("expected only one judge call after todo completion, got %d", len(judge.calls))
	}
	if changed2, _ := judge.calls[0]["repository_change"].(bool); !changed2 {
		t.Fatalf("expected Turn 2 judge call to receive repository_change=true from checkpoint, got %+v", judge.calls[0])
	}
	// Verify Turn 1's file actually landed on main!
	show := exec.Command("git", "-C", repo, "show", "main:services/feature.txt")
	out, err := show.CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "implemented" {
		t.Fatalf("expected main:feature.txt to contain Turn 1's committed change, got (%q, %v)", string(out), err)
	}
}
