package app

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// A repair proposal ends the investigation turn. It never delivers an answer
// to the verifier's live socket or gives the investigator write access.
func (g *peerGroup) requestRepair(ctx context.Context, target, question string) (any, error) {
	s := g.svc
	c, evs, err := s.LoadCaseWithEvents(ctx, g.c.ID)
	if err != nil {
		return nil, err
	}
	eligibleState := c.State == caseflow.Investigating || c.State == caseflow.Coordinating || c.State == caseflow.AtRisk
	if g.step != "uphill_consult" || c.AssignedSeat != g.owner.SeatID || c.WorkspaceID != g.c.WorkspaceID || c.Zone != g.owner.Zone || c.Repair != nil || !eligibleState || hasUnresolvedBlockingDecision(c) || operatorHold(c, evs) != "" {
		return nil, errors.New("현재 담당자의 조사 단계에서만 수정 배정을 요청할 수 있습니다. 케이스 상태를 확인하세요")
	}
	seats, err := s.caseSeats(ctx, c)
	if err != nil {
		return nil, err
	}
	id := "dec_repair_" + rand.Text()
	a := &caseflow.RepairAssignment{
		DecisionID: id, WorkspaceID: c.WorkspaceID, RepoID: seats[target].RepoID,
		TargetSeat: target, VerifierSeat: c.AssignedSeat, ExecutionType: "execute",
	}
	if err := s.checkRepair(ctx, c, a); err != nil {
		return nil, err
	}
	card := caseflow.DecisionItem{
		DecisionID: id, Kind: caseflow.KindAgentClarify, CaseID: c.ID, Zone: c.Zone,
		RefID: c.AssignedSeat, Repair: a, BlockingCase: true, RiskTier: caseflow.RiskMedium,
		Headline: fmt.Sprintf("%s 수정 배정 요청 · %s 독립 검증", target, a.VerifierSeat), TriedAndEvidence: []string{s.redactObservabilityText(question)},
		Options: []caseflow.DecisionOption{
			{OptionID: caseflow.AssignRepair, Label: target + "에 수정 배정", ExpectedOutcome: fmt.Sprintf("%s에서 %s 수정 실행 후 %s 읽기 전용 검증", c.ID, target, a.VerifierSeat)},
			{OptionID: "reject_repair", Label: "배정 거절", ExpectedOutcome: "담당 유지 · 실행하지 않음"},
		},
		ApproveOptions: []string{caseflow.AssignRepair}, SystemActions: []string{"defer", "abort_case"}}
	if err := caseflow.ValidateDecision(card); err != nil {
		return nil, err
	}
	data, _ := json.Marshal(card)
	if err := s.appendCaseIfSeq(ctx, c.ID, evs[len(evs)-1].Seq, ledger.Event{Type: ledger.DecisionRequested, CaseID: c.ID, Zone: c.Zone, Actor: ledger.Actor{Kind: "seat", ID: a.VerifierSeat}, Data: data},
		hillMoveEvent(c, c.State, caseflow.BlockedOnDecision, 0, "", "", "repair approval requested")); err != nil {
		return nil, err
	}
	s.notifyRuntimeChange(c.Zone)
	return map[string]string{"decision_id": id, "status": "pending_approval", "instruction": "End this turn now. No repair has started."}, nil
}

func (s *Service) checkRepair(ctx context.Context, c *caseflow.Case, a *caseflow.RepairAssignment) error {
	if err := authorizeWork(ctx, c.WorkspaceID, c.ID); err != nil {
		return err
	}
	if a.ExecutionType != "execute" || a.TargetSeat == a.VerifierSeat {
		return errors.New("수정 배정에는 execute 유형과 별도 검증자가 필요합니다. 배정 요청을 다시 작성하세요")
	}
	if c.Zone != zone.Secure || c.WorkspaceID == "" || c.WorkspaceID != a.WorkspaceID || c.VerificationTarget != nil || c.RemoteHandoff != nil || c.ParentCase != "" || c.BackMerge != nil || c.Aborted || s.GetCaseArchive(c.ID, c.Zone, c.Zone).Archived {
		return errors.New("수정 배정 불가. 워크스페이스와 일반 보안 케이스 여부를 확인하세요")
	}
	seats, err := s.caseSeats(ctx, c)
	if err != nil {
		return err
	}
	ws, ok := s.Workspace(c.WorkspaceID)
	target, qa := seats[a.TargetSeat], seats[a.VerifierSeat]
	if !ok || a.RepoID == "" || !slices.Contains(ws.Repositories, a.RepoID) || target.RepoID != a.RepoID || (qa.RepoID != "" && qa.RepoID != target.RepoID) || !s.CanSeatExecuteCaseAutonomously(target) {
		return errors.New("수정 담당자의 저장소 연결과 쓰기 권한을 확인한 뒤 다시 요청하세요")
	}
	for _, id := range []string{a.TargetSeat, a.VerifierSeat} {
		st, ok := seats[id]
		if !ok || s.prepareWorkSeat(c.WorkspaceID, c.Zone, st) != nil || s.delegates[st.Delegate] == nil || s.IsSeatProvisionIncomplete(ctx, c.Zone, id) {
			return errors.New("담당자와 검증자의 구역, 워크스페이스 및 런타임 설정을 확인하세요")
		}
	}
	if c.Repair == nil && hasAssignedSteps(s.ListCaseSteps(c.ID, c.Zone, c.Zone)) {
		return errors.New("기존 단계별 배정과 충돌합니다. 담당 단계를 먼저 정리하세요")
	}
	return nil
}

// ApproveRepair is called only by the admin decision endpoint. Bind the
// decision and the owner change to the same revision before enqueueing.
func (s *Service) ApproveRepair(ctx context.Context, caseID, id, actor string) error {
	c, events, err := s.LoadCaseWithEvents(ctx, caseID)
	if err != nil {
		return err
	}
	d := c.Decisions[id]
	a := d.Repair
	if a != nil && d.Zone != c.Zone {
		return errors.New("결정과 케이스의 구역이 다릅니다. 보안 구역에서 배정 요청을 다시 확인하세요")
	}
	if a == nil || a.DecisionID != id || d.RefID != a.VerifierSeat || d.EffectiveRiskTier() == caseflow.RiskHigh || d.Kind != caseflow.KindAgentClarify || d.CaseID != caseID || d.Resolved || !d.BlockingCase || c.State != caseflow.BlockedOnDecision || c.AssignedSeat != a.VerifierSeat || c.Repair != nil {
		return errors.New("이미 처리됐거나 담당자 또는 상태가 변경되었습니다. 수신함을 새로고침하세요")
	}
	if err := s.checkRepair(ctx, c, a); err != nil {
		return err
	}
	for _, run := range s.ListActiveRuns(c.Zone) {
		if run.CaseID == c.ID {
			return errors.New("기존 실행이 종료된 후 다시 승인하세요")
		}
	}
	if err := c.ResolveDecision(id, caseflow.AssignRepair, 0, 0); err != nil {
		return err
	}
	if hasUnresolvedBlockingDecision(c) || operatorHold(c, events) != "" || c.Appetite.SpentMinutes >= c.Appetite.MaxMinutes {
		return errors.New("다른 결정, 시간 한도 또는 보류를 먼저 확인하세요")
	}
	data, _ := json.Marshal(decisionResolvedPayload{DecisionID: id, Action: caseflow.AssignRepair, SourceZone: c.Zone})
	return s.appendCaseIfSeq(ctx, c.ID, events[len(events)-1].Seq,
		ledger.Event{CaseID: c.ID, Zone: c.Zone, Actor: ledger.Actor{Kind: "manager", ID: actor}, Type: ledger.DecisionResolved, Data: data},
		hillMoveEvent(c, caseflow.BlockedOnDecision, caseflow.Coordinating, 0, a.TargetSeat, workspace.SeatSessionID(c.WorkspaceID, a.TargetSeat), "repair assigned: "+id))
}

func (s *Service) verifyRepair(ctx context.Context, c *caseflow.Case, source port.Cell) error {
	a := c.Repair
	if err := s.checkRepair(ctx, c, a); err != nil {
		return err
	}
	if source.RepoID != a.RepoID {
		return errors.New("승인한 수정 저장소와 다릅니다")
	}
	seats, err := s.caseSeats(ctx, c)
	if err != nil {
		return err
	}
	qa, ok := seats[a.VerifierSeat]
	if !ok || s.delegates[qa.Delegate] == nil {
		return errors.New("독립 검증자 설정을 확인하세요")
	}
	return s.verifyIsolatedChange(ctx, c, source, qa, "repair_verify", func() error {
		fresh, events, e := s.LoadCaseWithEvents(ctx, c.ID)
		if e != nil {
			return e
		}
		if fresh.State != caseflow.CellRunning || fresh.Repair == nil || *fresh.Repair != *a || fresh.AssignedSeat != a.TargetSeat || hasUnresolvedBlockingDecision(fresh) || operatorHold(fresh, events) != "" {
			return errors.New("검증 중 배정 또는 상태가 변경되었습니다. 현재 케이스를 확인하세요")
		}
		return s.checkRepair(ctx, fresh, a)
	})
}

func (s *Service) verifyIsolatedChange(ctx context.Context, c *caseflow.Case, source port.Cell, qa archetype.Seat, task string, recheck func() error) error {
	return s.runIsolatedChange(ctx, c, source, qa, task, recheck, nil)
}

func (s *Service) runIsolatedChange(ctx context.Context, c *caseflow.Case, source port.Cell, qa archetype.Seat, task string, recheck func() error, receipt *string) error {
	ep, err := s.resolveSeatEndpoint(c.Zone, qa.EndpointProfile)
	if err != nil {
		return err
	}
	vc, err := s.cells.CreateVerifyCell(ctx, source)
	if err != nil {
		return err
	}
	defer s.cells.Cleanup(ctx, vc)
	dir, err := os.MkdirTemp("", "repair-verdict-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	schema := filepath.Join(dir, "verdict.schema.json")
	if err := os.WriteFile(schema, []byte(verdictJSONSchema), 0600); err != nil {
		return err
	}
	id := "repair-verify-" + rand.Text()
	if receipt != nil {
		*receipt = id
	}
	prompt := fmt.Sprintf("독립 검증 · 읽기 전용. 목표와 변경 사항을 대조하고 근거와 함께 JSON {passed:boolean,summary:string,citations:string[]}으로 응답하세요.\n목표: %s\n요구사항: %s\n기준: %s 후보: %s", c.Goal, c.Details, source.BaseSHA, source.HeadSHA)
	vctx, finish := s.registerWorkTurn(ctx, qa, "", ActiveRunInfo{CaseID: c.ID, WorkspaceID: c.WorkspaceID, RunID: id, TaskID: task, Mode: "verify", RequestSummary: source.HeadSHA, RequestPrompt: prompt})
	defer finish()
	out, err := s.delegates[qa.Delegate].Verify(vctx, port.VerifyRequest{RunID: id, VerifyCellPath: vc.Path, Zone: c.Zone, SchemaPath: schema, Prompt: prompt, Endpoint: ep, Model: qa.Model})
	err = s.caseTurnError(vctx, id, out, err)
	if err == nil && receipt != nil && out.Verdict != nil && out.Verdict.Passed && (strings.TrimSpace(out.Verdict.Summary) == "" || len(out.Verdict.Citations) == 0) {
		err = errors.New("독립 검증 요약 및 인용 근거 필요")
	}
	if err == nil && (out.Verdict == nil || !out.Verdict.Passed || out.NeedsUserInput || out.AwaitingRemotePeer) {
		err = errors.New("독립 검증 미통과. 검증 결과를 확인하고 수정 담당자가 재시도하세요")
	}
	if err == nil {
		err = recheck()
		if err == nil {
			fresh, e := s.LoadCase(ctx, c.ID)
			if e != nil {
				err = e
			} else if fresh.ApprovedDefects != c.ApprovedDefects {
				err = errors.New("검증 중 승인 범위 변경. 독립 검증을 다시 실행하세요")
			}
		}
	}
	s.recordVerifierTurnOutput(c.Zone, c.ID, task, qa.SeatID, qa.Delegate, c.Zone, id, source.HeadSHA, prompt, out, err, vctx.Err() != nil)
	return err
}
