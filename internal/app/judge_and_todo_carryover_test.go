package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/cell"
	"github.com/sayaya1090/nerv/internal/adapter/gitrepo"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type judgeContextSpy struct {
	mu           sync.Mutex
	instructions []string
	evidences    []map[string]any
}

func (j *judgeContextSpy) Judge(_ context.Context, instruction string, raw any) (port.Judgment, error) {
	ev, _ := raw.(map[string]any)
	if _, isCompletion := ev["repository_change"]; !isCompletion {
		return port.Judgment{IDs: []string{"magi"}}, nil
	}
	j.mu.Lock()
	j.instructions = append(j.instructions, instruction)
	j.evidences = append(j.evidences, ev)
	j.mu.Unlock()
	return port.Judgment{Verdict: "complete"}, nil
}

type worktreeCloseAndTodoDelegate struct {
	onExecute func(ctx context.Context, req port.ExecuteRequest) (port.RunOutput, error)
}

func (d *worktreeCloseAndTodoDelegate) Name() string                            { return "magi" }
func (d *worktreeCloseAndTodoDelegate) ModelFamily() string                     { return "test" }
func (d *worktreeCloseAndTodoDelegate) Interrupt(context.Context, string) error { return nil }
func (d *worktreeCloseAndTodoDelegate) Probe(context.Context) (port.ProbeResult, error) {
	return port.ProbeResult{}, nil
}
func (d *worktreeCloseAndTodoDelegate) TemplateCapabilities() []archetype.Capability {
	return []archetype.Capability{archetype.CapRepoRead, archetype.CapCellWrite}
}
func (d *worktreeCloseAndTodoDelegate) Consult(context.Context, port.ConsultRequest) (port.RunOutput, error) {
	return port.RunOutput{}, nil
}
func (d *worktreeCloseAndTodoDelegate) Verify(context.Context, port.VerifyRequest) (port.RunOutput, error) {
	return port.RunOutput{}, nil
}
func (d *worktreeCloseAndTodoDelegate) Execute(ctx context.Context, req port.ExecuteRequest) (port.RunOutput, error) {
	return d.onExecute(ctx, req)
}

func initTempGitRepo(t *testing.T, root string) string {
	t.Helper()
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
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	gitRun("init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRun("add", "README.md")
	gitRun("commit", "-m", "initial")
	return repo
}

type autoPRCellProvider struct {
	*cell.MultiRepoProvider
	slug string
}

func (p *autoPRCellProvider) RemoteRepoSlug(context.Context, string) (string, error) {
	return p.slug, nil
}
func (p *autoPRCellProvider) PushWorkBranch(context.Context, port.Cell, string, string) error {
	return nil
}

func TestSolveCaseAutonomously_JudgeReceivesAutoPRContextAndHarnessWorktree(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	repo := initTempGitRepo(t, root)
	bareRemote := filepath.Join(root, "acme", "nerv.git")
	if err := os.MkdirAll(filepath.Dir(bareRemote), 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "init", "--bare", bareRemote).CombinedOutput(); err != nil {
		t.Fatalf("git init --bare: %v\n%s", err, out)
	}
	if out, err := exec.Command("git", "-C", repo, "remote", "add", "origin", bareRemote).CombinedOutput(); err != nil {
		t.Fatalf("git remote add: %v\n%s", err, out)
	}
	if out, err := exec.Command("git", "-C", repo, "push", "-u", "origin", "main").CombinedOutput(); err != nil {
		t.Fatalf("git push: %v\n%s", err, out)
	}

	st, err := jsonl.New(filepath.Join(root, "state"))
	if err != nil {
		t.Fatal(err)
	}
	rawCP, err := cell.NewMultiRepoProvider(map[string]string{"nerv": repo}, "nerv", filepath.Join(root, "cells"))
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "-C", repo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main").CombinedOutput(); err != nil {
		t.Fatalf("set remote HEAD: %v %s", err, out)
	}
	cp := &autoPRCellProvider{MultiRepoProvider: rawCP, slug: "acme/nerv"}
	prConn := &fakePRConnector{
		name: "github-nerv", target: "acme/nerv",
		allowPush: true, autoPR: true, token: "tok_test",
	}
	judge := &judgeContextSpy{}
	del := &worktreeCloseAndTodoDelegate{
		onExecute: func(callCtx context.Context, req port.ExecuteRequest) (port.RunOutput, error) {
			peerTool := port.CasePeerTools(callCtx)
			if peerTool == nil {
				t.Fatalf("expected peer tool dispatcher in context")
			}
			rawAssign, err := peerTool(callCtx, "get_assignment", json.RawMessage(`{}`))
			if err != nil {
				return port.RunOutput{}, err
			}
			assignMap, _ := rawAssign.(map[string]any)
			if strings.TrimSpace(fmt.Sprint(assignMap["worktree"])) == "" || strings.TrimSpace(fmt.Sprint(assignMap["branch"])) == "" {
				return port.RunOutput{}, fmt.Errorf("expected get_assignment to include worktree and branch, got %+v", assignMap)
			}
			if err := os.WriteFile(filepath.Join(req.CellPath, "README.md"), []byte("updated\n"), 0o644); err != nil {
				return port.RunOutput{}, err
			}
			return port.RunOutput{Text: "수정 및 검증 완료"}, nil
		},
	}

	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, ApprovedForSecure: true, Harnesses: []string{"magi"}, BaseURL: "https://gw.local/v1", FallbackModel: "m1"}
	svc := NewService(st, nil).WithRepositoryPorts(gitrepo.Local()).
		WithDeploymentTier("hybrid-zones").
		WithExecutionEngine(cp, nil, map[string]port.DelegateAdapter{"magi": del}).
		WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true }).
		WithConnectors(map[string]port.ExternalConnector{"github-nerv": prConn})
	svc.WithEndpoints([]zone.EndpointProfile{ep})
	svc.WithJudges(map[zone.Zone]port.JudgmentProvider{zone.Secure: judge})
	svc.WithWorkspaces(map[string]workspace.Workspace{
		"nerv": {ID: "nerv", Name: "NERV", Repositories: []string{"nerv"}, Seats: []string{"MAGI"}, Connectors: []string{"github-nerv"}},
	})

	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "MAGI", ArchetypeID: archetype.CodeReadWrite, Zone: zone.Secure, RepoID: "nerv",
		EndpointProfile: "local", Delegate: "magi", Model: "m1", AllowedNamespaces: []string{"services/**"},
	}, ep); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.OpenCaseWithOptions(ctx, OpenCaseOptions{
		ID: "CASE-JUDGE-WT", Goal: "자동 PR 워크트리 마감 판정 컨텍스트 검증", Zone: zone.Secure,
		WorkspaceID: "nerv", AssignedSeat: "MAGI", MaxMinutes: 30, MaxCostUSD: 2.0,
	}); err != nil {
		t.Fatal(err)
	}

	res, err := svc.SolveCaseAutonomously(ctx, AutonomousSolveRequest{CaseID: "CASE-JUDGE-WT", SeatID: "MAGI"})
	if err != nil {
		t.Fatalf("SolveCaseAutonomously: %v", err)
	}
	if res.ResultingHillState != caseflow.Verified {
		t.Fatalf("expected Verified, got %s", res.ResultingHillState)
	}
	if len(judge.evidences) != 1 {
		t.Fatalf("expected 1 completion judge call, got %d", len(judge.evidences))
	}
	if _, hasLegacy := judge.evidences[0]["worktree_closed"]; hasLegacy {
		t.Fatalf("did not expect legacy worktree_closed in judge evidence, got %+v", judge.evidences[0])
	}
	if autoPR, _ := judge.evidences[0]["auto_pr"].(bool); !autoPR {
		t.Fatalf("expected auto_pr=true in judge evidence, got %+v", judge.evidences[0])
	}
	if !strings.Contains(judge.instructions[0], "auto_pr") || !strings.Contains(judge.instructions[0], "automatically manages") {
		t.Fatalf("expected judge instruction to document auto_pr and harness-managed worktree, got: %s", judge.instructions[0])
	}
}

func TestSolveCaseAutonomously_VerifiedCaseRerunPreservesTodoIDs(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	repo := initTempGitRepo(t, root)
	st, err := jsonl.New(filepath.Join(root, "state"))
	if err != nil {
		t.Fatal(err)
	}
	cp, err := cell.NewMultiRepoProvider(map[string]string{"nerv": repo}, "nerv", filepath.Join(root, "cells"))
	if err != nil {
		t.Fatal(err)
	}

	var observedListCount int
	var updateErr error
	del := &worktreeCloseAndTodoDelegate{
		onExecute: func(callCtx context.Context, _ port.ExecuteRequest) (port.RunOutput, error) {
			peerTool := port.CasePeerTools(callCtx)
			if peerTool == nil {
				t.Fatalf("expected peer tool dispatcher in context")
			}
			rawList, err := peerTool(callCtx, "list_todos", json.RawMessage(`{}`))
			if err != nil {
				return port.RunOutput{}, err
			}
			b, _ := json.Marshal(rawList)
			var listed struct {
				Items    []mcpTodo `json:"items"`
				Revision string    `json:"revision"`
			}
			if err := json.Unmarshal(b, &listed); err != nil {
				return port.RunOutput{}, err
			}
			observedListCount = len(listed.Items)
			if len(listed.Items) > 0 {
				for i := range listed.Items {
					listed.Items[i].Status = "done"
				}
				updArgs, _ := json.Marshal(map[string]any{
					"revision": listed.Revision,
					"items":    listed.Items,
				})
				_, updateErr = peerTool(callCtx, "update_todos", updArgs)
				if updateErr != nil {
					return port.RunOutput{}, updateErr
				}
			}
			return port.RunOutput{Text: "투두 갱신 완료"}, nil
		},
	}

	ep := zone.EndpointProfile{Name: "local", Zone: zone.Secure, ApprovedForSecure: true, Harnesses: []string{"magi"}, BaseURL: "https://gw.local/v1", FallbackModel: "m1"}
	svc := NewService(st, nil).WithRepositoryPorts(gitrepo.Local()).
		WithExecutionEngine(cp, nil, map[string]port.DelegateAdapter{"magi": del}).
		WithEndpointAuthAvailability(func(zone.EndpointProfile) bool { return true })
	svc.WithEndpoints([]zone.EndpointProfile{ep})
	svc.WithJudges(map[zone.Zone]port.JudgmentProvider{zone.Secure: &judgeContextSpy{}})

	if err := svc.ProvisionSeat(ctx, archetype.Seat{
		SeatID: "MAGI", ArchetypeID: archetype.CodeReadWrite, Zone: zone.Secure, RepoID: "nerv",
		EndpointProfile: "local", Delegate: "magi", Model: "m1", AllowedNamespaces: []string{"services/**"},
	}, ep); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.OpenCaseWithOptions(ctx, OpenCaseOptions{
		ID: "CASE-TODO-CARRY", Goal: "재실행 투두 ID 승계 검증", Zone: zone.Secure,
		AssignedSeat: "MAGI", MaxMinutes: 30, MaxCostUSD: 2.0,
	}); err != nil {
		t.Fatal(err)
	}

	// First run transitions the case to Verified; seed existing steps with stable IDs (including one skipped).
	if _, err := svc.SolveCaseAutonomously(ctx, AutonomousSolveRequest{CaseID: "CASE-TODO-CARRY", SeatID: "MAGI"}); err != nil {
		t.Fatalf("first solve: %v", err)
	}
	if _, err := svc.SaveCaseSteps("CASE-TODO-CARRY", zone.Secure, []CaseStep{
		{StepID: "todo_ORIG_A", Title: "구현", Status: "done"},
		{StepID: "todo_ORIG_B", Title: "검증", Status: "skipped"},
		{StepID: "todo_ORIG_C", Title: "마감", Status: "done"},
	}); err != nil {
		t.Fatal(err)
	}

	// Follow-up re-run on the Verified case with the SAME seat and ResetFresh=false must preserve IDs!
	if _, err := svc.SolveCaseAutonomously(ctx, AutonomousSolveRequest{
		CaseID: "CASE-TODO-CARRY", SeatID: "MAGI",
		Prompt: "skipped 투두를 done으로 갱신해 주세요",
	}); err != nil {
		t.Fatalf("follow-up solve: %v", err)
	}
	if observedListCount != 3 {
		t.Fatalf("expected list_todos on Verified re-run to return 3 carried-over items, got %d", observedListCount)
	}
	if updateErr != nil {
		t.Fatalf("expected update_todos with original IDs to succeed, got %v", updateErr)
	}
	stepsAfter := svc.ListCaseSteps("CASE-TODO-CARRY", zone.Secure, zone.Secure)
	if len(stepsAfter) != 3 || stepsAfter[0].StepID != "todo_ORIG_A" || stepsAfter[1].StepID != "todo_ORIG_B" || stepsAfter[1].Status != "done" {
		t.Fatalf("expected original IDs preserved with todo_ORIG_B=done, got %+v", stepsAfter)
	}

	// Explicit ResetFresh=true must still reset steps as before.
	if _, err := svc.SolveCaseAutonomously(ctx, AutonomousSolveRequest{
		CaseID: "CASE-TODO-CARRY", SeatID: "MAGI", ResetFresh: true,
		Prompt: "처음부터 새로 풀기",
	}); err != nil {
		t.Fatalf("resetFresh solve: %v", err)
	}
	if observedListCount != 0 {
		t.Fatalf("expected ResetFresh=true to reset steps to 0, got %d", observedListCount)
	}
}
