package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/port"
)

func stepRunner(condition string) string {
	test := strings.TrimPrefix(condition, "change+")
	if test == "go-test" {
		return test
	}
	if id, ok := strings.CutPrefix(test, "test:"); ok {
		return id
	}
	return ""
}

func validStepCondition(condition string) bool {
	return slices.Contains(stepCompletionKinds, condition) || delivery.IsTestRunner(stepRunner(condition))
}

// CaseRunnerOptions returns approved IDs by executable seat for the plan editor.
func (s *Service) CaseRunnerOptions(ctx context.Context, c *caseflow.Case, seats map[string]archetype.Seat) map[string][]string {
	byRepo := map[string][]string{}
	bySeat := map[string][]string{}
	for sid, seat := range seats {
		if seat.Zone != c.Zone || seat.RepoID == "" || !s.CanSeatExecuteCaseAutonomously(seat) {
			continue
		}
		if _, ok := byRepo[seat.RepoID]; !ok {
			byRepo[seat.RepoID] = s.stepRunners(ctx, c, seat.RepoID)
		}
		if ids := byRepo[seat.RepoID]; len(ids) > 0 {
			bySeat[sid] = ids
		}
	}
	return bySeat
}

// A release pins the project. Without one, only grants common to all
// projects sharing the repository are unambiguous.
func (s *Service) stepRunners(ctx context.Context, c *caseflow.Case, repo string) []string {
	if repo == "" {
		return nil
	}
	// A workspace project and a release deployment target have different IDs.
	var targets []string
	if c.ProjectID != "" {
		ws, ok := s.Workspace(c.WorkspaceID)
		project := ws.Projects[c.ProjectID]
		if !ok || !slices.Contains(ws.Repositories, repo) || !slices.Contains(project.Repositories, repo) || len(project.Targets) == 0 {
			return nil
		}
		targets = project.Targets
	}
	projects := s.ListProjects(c.Zone)
	if len(projects) == 0 {
		return nil
	}
	rel, err := s.caseRelease(ctx, c)
	if err != nil || rel.TargetRepoID != "" && rel.TargetRepoID != repo {
		return nil
	}
	var ids []string
	found := false
	for _, p := range projects {
		if p.Zone != c.Zone || p.WorkspaceID != c.WorkspaceID || p.RepoID != repo || rel.ProjectID != "" && rel.ProjectID != p.ProjectID {
			continue
		}
		if len(targets) > 0 && !slices.Contains(targets, p.ProjectID) {
			continue
		}
		if !found {
			ids = s.allowedProjectRunners(p)
			found = true
		} else {
			ids = slices.DeleteFunc(ids, func(id string) bool { return !slices.Contains(p.VerificationRunners, id) })
		}
	}
	return ids
}

func (s *Service) authorizeStepRunner(ctx context.Context, c *caseflow.Case, repo, condition string) error {
	id := stepRunner(condition)
	if !validStepCondition(condition) || id == "" {
		return errors.New("검증 러너 미등록: 잘못된 완료 조건")
	}
	if !s.runnerAllow[id] {
		return fmt.Errorf("검증 러너 권한 부족: %s", id)
	}
	if strings.Contains(condition, ":") && !slices.Contains(s.stepRunners(ctx, c, repo), id) {
		return fmt.Errorf("프로젝트에 등록·승인되지 않은 검증 러너: %s", id)
	}
	return nil
}

func (s *Service) checkStepTests(ctx context.Context, c *caseflow.Case, seat archetype.Seat, source port.Cell, step, condition string) error {
	id := stepRunner(condition)
	if err := s.authorizeStepRunner(ctx, c, seat.RepoID, condition); err != nil {
		return err
	}
	if s.runners == nil || s.cells == nil {
		return errors.New("테스트 미실행: 검증 실행기 미연결")
	}
	if source.Zone != c.Zone || seat.Zone != c.Zone || seat.RepoID != "" && source.RepoID != seat.RepoID {
		return errors.New("검증 러너 권한 부족: 작업공간 불일치")
	}
	cell := source
	revision := source.HeadSHA
	if source.RepoBacked {
		if strings.TrimSpace(revision) == "" {
			return errors.New("테스트 미실행: 대상 SHA 누락")
		}
		verify, err := s.cells.CreateVerifyCell(ctx, source)
		if err != nil {
			return fmt.Errorf("테스트 미실행: %w", err)
		}
		defer s.cells.Cleanup(context.WithoutCancel(ctx), verify)
		if !verify.RepoBacked || verify.HeadSHA != revision || verify.Zone != source.Zone || verify.RepoID != source.RepoID {
			return errors.New("테스트 미실행: 검증 대상 불일치")
		}
		cell = verify
	} else {
		if strings.Contains(condition, ":") || seat.Folder == "" {
			return errors.New("테스트 미실행: 등록 저장소 필요")
		}
		hash, err := s.cells.TreeHash(ctx, cell.Path)
		if err != nil || hash == "" {
			return errors.New("테스트 미실행: 폴더 해시 누락")
		}
		revision = hash
	}
	if c.ID == "" || step == "" || cell.Path == "" {
		return errors.New("테스트 미실행: 검증 대상 누락")
	}
	checks, err := s.runners.RunTaskChecks(ctx, cell.Path, pact.Task{TaskID: step, Zone: cell.Zone, VerifyCmds: []pact.VerifyCmd{{RunnerID: id, Cwd: "."}}})
	status := OutputStatusIncomplete
	result := "미실행 또는 실행 증빙 누락"
	switch {
	case errors.Is(err, port.ErrRunnerNotAllowed):
		result = "권한 부족"
	case err != nil || ctx.Err() != nil:
		result = "미실행 또는 실행 중단"
	case len(checks) != 1 || checks[0].RunnerID != id || checks[0].Cwd != "" && checks[0].Cwd != ".":
	case checks[0].NotStarted:
		result = "미실행: 도구 시작 실패"
	case !checks[0].Passed || checks[0].ExitCode != 0:
		status = OutputStatusFailed
		result = fmt.Sprintf("실패 exit=%d", checks[0].ExitCode)
	default:
		status = OutputStatusCompleted
		result = "통과 exit=0"
	}
	evidence := fmt.Sprintf("runner=%s repo=%s revision=%s %s", id, source.RepoID, revision, result)
	if e := s.RecordCaseAgentOutput(c.Zone, CaseAgentOutputEntry{RunID: fmt.Sprintf("%s-test-%x", c.ID, time.Now().UnixNano()), CaseID: c.ID, TaskID: step, SeatID: seat.SeatID, Zone: c.Zone, Delegate: "nerv", Mode: "step_test", Status: status, Excerpt: evidence}); e != nil {
		return fmt.Errorf("검증 증빙 저장 실패: %w", e)
	}
	if status != OutputStatusCompleted {
		return errors.New(evidence)
	}
	return nil
}

// ApprovedStageRunners never derives permissions from an onboarding request.
func (s *Service) ApprovedStageRunners(stage delivery.Project) []string {
	p, ok := s.GetProject(stage.ProjectID, stage.Zone)
	if !ok || p.WorkspaceID != stage.WorkspaceID || p.RepoID != stage.RepoID || p.Zone != stage.Zone {
		return []string{}
	}
	return append([]string{}, s.allowedProjectRunners(p)...)
}
func (s *Service) allowedProjectRunners(p delivery.Project) []string {
	return slices.DeleteFunc(slices.Clone(p.VerificationRunners), func(id string) bool { return !delivery.IsTestRunner(id) || !s.runnerAllow[id] })
}
