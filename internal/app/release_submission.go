package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/port"
)

var errReleaseMoved = errors.New("release candidate moved")

func releaseInstructions(cell port.Cell) string {
	r := cell.ReleaseCheckout
	if r == nil {
		return ""
	}
	return fmt.Sprintf("\n[릴리즈 제출] 후보 %s, 체크포인트 %s, 병합 충돌 경로 %q. 할당 작업트리에서 충돌 해소와 생성물·테스트 등록을 완료하고 같은 트리에서 검증하세요. 변경 후 새 키로 submit_result를 호출하세요. 이전 후보 증빙은 재사용하지 마세요. Git 처리는 하네스가 담당합니다.", r.Tip, r.Checkpoint, r.Conflicts)
}

func (s *Service) checkReleaseTip(ctx context.Context, c *caseflow.Case, cell port.Cell, branch string) error {
	if cell.ReleaseCheckout == nil {
		return nil
	}
	tip, err := s.peerReleaseTip(ctx, c, cell.RepoID, branch)
	if err != nil {
		return err
	}
	if tip != cell.BaseSHA {
		return fmt.Errorf("%w: %s -> %s", errReleaseMoved, cell.BaseSHA, tip)
	}
	return nil
}

// The last report describes the files verified in this assignment. Compare
// its Git tree to the immutable commit before asking the completion judge.
func (s *Service) checkReleaseEvidence(ctx context.Context, c *caseflow.Case, t completionTurn, branch string) error {
	cell := t.cell
	r := cell.ReleaseCheckout
	if r == nil {
		return nil
	}
	if r.Tip == "" || cell.BaseSHA != r.Tip {
		return fmt.Errorf("제출 후보 불일치: 기대=%s 실제=%s. 후보를 다시 통합하고 검증하세요", r.Tip, cell.BaseSHA)
	}
	if err := s.checkReleaseTip(ctx, c, cell, branch); err != nil {
		return err
	}
	events, err := s.store.ReadCase(ctx, c.ID, 0)
	if err != nil {
		return err
	}
	results := turnSubmissions(c, events, t)
	if len(results) == 0 {
		return errors.New("현재 후보의 제출 작업트리에서 검증 후 submit_result가 필요합니다")
	}
	last := results[len(results)-1]
	if last.Binding == nil || last.Binding.Candidate != r.Tip || last.Binding.Revision == "" {
		return fmt.Errorf("후보 %s에서 재검증하고 새 키로 결과를 제출하세요", r.Tip)
	}
	provider, ok := s.cells.(port.ReleaseWorkspace)
	if !ok {
		return errors.New("제출 트리 검증 제공자를 확인하세요")
	}
	paths, checkErr := provider.CheckSubmission(ctx, cell, last.Binding.Revision)
	status := OutputStatusCompleted
	msg := fmt.Sprintf("candidate=%s checkpoint=%s verified_tree=%s commit=%s result=%s\n%s", r.Tip, r.Checkpoint, last.Binding.Revision, cell.HeadSHA, last.ID, paths)
	if checkErr == nil && r.PRHead != "" && !s.peerAncestor(ctx, cell.RepoID, r.PRHead, cell.HeadSHA) {
		checkErr = fmt.Errorf("%w: 체크포인트 %s 충돌 해소 후 PR HEAD %s 통합 및 새 검증 필요", errReleaseMoved, cell.HeadSHA, r.PRHead)
	}
	if checkErr != nil {
		status = OutputStatusFailed
		msg += "\n" + checkErr.Error()
	}
	if e := s.RecordCaseAgentOutput(c.Zone, CaseAgentOutputEntry{RunID: fmt.Sprintf("%s-submission-%x", c.ID, time.Now().UnixNano()), CaseID: c.ID, TaskID: t.step, SeatID: t.seat, SessionID: t.session, Delegate: "nerv", Zone: c.Zone, Mode: "execute", Status: status, Headline: "릴리즈 제출본 대조", Excerpt: msg}); e != nil {
		return e
	}
	return checkErr
}
