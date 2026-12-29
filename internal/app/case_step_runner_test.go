package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type stepVerifyCells struct {
	port.CellProvider
	wrongSHA bool
}

func (p *stepVerifyCells) CreateVerifyCell(_ context.Context, c port.Cell) (port.Cell, error) {
	if p.wrongSHA {
		c.HeadSHA = "stale"
	}
	c.Path = "verify"
	return c, nil
}
func (*stepVerifyCells) Cleanup(context.Context, port.Cell) error { return nil }

type stepResults struct {
	checks []port.RunnerResult
	err    error
	calls  int
}

func (r *stepResults) RunTaskChecks(_ context.Context, path string, task pact.Task) ([]port.RunnerResult, error) {
	r.calls++
	if path != "verify" || task.TaskID != "step" || len(task.VerifyCmds) != 1 || task.VerifyCmds[0].RunnerID != "cargo-test" || task.VerifyCmds[0].Cwd != "." || len(task.VerifyCmds[0].Args) != 0 {
		return nil, port.ErrRunnerNotAllowed
	}
	return r.checks, r.err
}

func TestStepRunnerScopeAndEvidence(t *testing.T) {
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	p := delivery.Project{RepoID: "rust", WorkspaceID: "w", Zone: zone.Secure, VerificationRunners: []string{"cargo-test"}}
	svc := NewService(store, nil).WithProjects(map[string]delivery.Project{"rust": p})
	c := &caseflow.Case{ID: "CASE-T", WorkspaceID: "w", Zone: zone.Secure}
	seat := archetype.Seat{SeatID: "dev", RepoID: "rust", Zone: zone.Secure}
	source := port.Cell{RepoID: "rust", Zone: zone.Secure, HeadSHA: "abc", RepoBacked: true}
	cells := &stepVerifyCells{}
	runner := &stepResults{}
	svc.WithExecutionEngine(cells, runner, nil)
	run := func(want string) {
		t.Helper()
		err := svc.checkStepTests(ctx, c, seat, source, "step", "test:cargo-test")
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Fatalf("expected %q, got %v", want, err)
		}
	}
	for _, condition := range []string{"test:go-test", "test:gradle-test", "test:sh", "test:cargo-test --all", "test:", "change+test:../cargo-test"} {
		if err := svc.authorizeStepRunner(ctx, c, "rust", condition); err == nil {
			t.Errorf("allowed %q", condition)
		}
	}
	seat.RepoID = "other"
	run("등록")
	seat.RepoID = "rust"
	c.WorkspaceID = "other"
	run("등록")
	c.WorkspaceID = "w"
	c.Zone = zone.Open
	run("등록")
	c.Zone = zone.Secure
	source.RepoID = "other"
	run("권한")
	source.RepoID = "rust"
	source.HeadSHA = ""
	run("SHA")
	source.HeadSHA = "abc"
	cells.wrongSHA = true
	run("불일치")
	cells.wrongSHA = false
	other := p
	other.VerificationRunners = nil
	svc.WithProjects(map[string]delivery.Project{"rust": p, "other": other})
	run("등록")
	svc.WithProjects(map[string]delivery.Project{"rust": p})
	svc.WithWorkspaces(map[string]workspace.Workspace{"w": {Repositories: []string{"rust"}, Projects: map[string]workspace.Project{
		"alpha": {ID: "alpha", Repositories: []string{"rust"}, Targets: []string{"rust"}},
		"beta":  {ID: "beta", Repositories: []string{"rust"}, Targets: []string{"other"}},
	}}})
	c.ProjectID = "beta"
	run("등록")
	c.ProjectID = "alpha"
	if runner.calls != 0 {
		t.Fatal("unapproved command executed")
	}
	run("증빙 누락")
	runner.err = port.ErrRunnerNotAllowed
	run("권한 부족")
	runner.err = nil
	success := port.RunnerResult{RunnerID: "cargo-test", Passed: true}
	runner.checks = []port.RunnerResult{success, success}
	run("증빙 누락")
	runner.checks = []port.RunnerResult{{RunnerID: "go-test", Passed: true}}
	run("증빙 누락")
	runner.checks = []port.RunnerResult{{RunnerID: "cargo-test", NotStarted: true}}
	run("미실행")
	runner.checks = []port.RunnerResult{{RunnerID: "cargo-test", Passed: true, ExitCode: 1}}
	run("실패")
	runner.checks = []port.RunnerResult{success}
	run("")
	source.HeadSHA = "def"
	runner.checks = nil
	run("증빙 누락")
}

func TestStepRunnerPlanAndHistory(t *testing.T) {
	svc := NewService(nil, nil)
	var historical []CaseStep
	if err := json.Unmarshal([]byte(`[{"step_id":"old","title":"test","completion":"change+go-test","status":"done"}]`), &historical); err != nil {
		t.Fatal(err)
	}
	svc.memCaseSteps[string(zone.Secure)+"/CASE-OLD"] = historical
	old := svc.ListCaseSteps("CASE-OLD", zone.Secure, zone.Secure)
	if len(old) != 1 || old[0].Status != CaseStepDone || old[0].Completion != "change+go-test" {
		t.Fatalf("lost historical result: %v", old)
	}
	if _, err := svc.SaveCaseSteps("CASE-OLD", zone.Secure, old); err != nil {
		t.Fatal(err)
	}
	old[0].Completion = "change+test:gradle-test"
	if _, err := svc.SaveCaseSteps("CASE-OLD", zone.Secure, old); err == nil {
		t.Fatal("reused legacy proof after changing the runner")
	}

	for _, title := range []string{"[test:sh] run", "[test:go-test -v] run", "[change+test:] run", "[test:cargo-test", "[test:gradle-test]"} {
		if _, err := svc.SaveCaseSteps("CASE-T", zone.Secure, []CaseStep{{Title: title}}); err == nil {
			t.Errorf("accepted %q", title)
		}
	}
	for _, condition := range []string{"go-test", "change+go-test", "test:gradle-test", "change+test:cargo-test"} {
		plan := ExtractAgentTodoSteps("- [ ] @dev [" + condition + "] verify")
		if len(plan) != 1 || plan[0].Completion != condition || plan[0].Title != "verify" {
			t.Fatalf("plan=%+v", plan)
		}
		plan[0].Status = CaseStepDone
		if _, err := svc.SaveCaseSteps("CASE-T", zone.Secure, plan); err == nil {
			t.Errorf("accepted unchecked %s", condition)
		}
	}
}
