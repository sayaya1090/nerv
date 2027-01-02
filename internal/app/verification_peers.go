package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
)

// Legacy journal entries and non-repository observations may have no HEAD.
// Never infer an observed revision from the requested candidate.
func (p PeerWork) verificationInputMismatch(candidate string) bool {
	return p.CandidateSHA != "" && p.CandidateSHA != candidate ||
		p.Revision != "" && p.Revision != candidate ||
		p.Node == "" && p.Repo != "" && p.Status != "queued" && p.Revision == ""
}

// Plan the entire group before reserving a resume. Never dispatch a subset
// while another child still owns the turn or a ledger read is incomplete.
type verificationPeers struct {
	updates []ledger.Event
	stale   []staleVerificationPeer
	wait    bool
	reason  string
}

func (s *Service) verificationPeers(ctx context.Context, c *caseflow.Case, events []ledger.Event, r delivery.Release, a verificationAttempt) (verificationPeers, error) {
	var plan verificationPeers
	for _, e := range events {
		if e.Type == ledger.PeerWorkUpdated {
			var p PeerWork
			if json.Unmarshal(e.Data, &p) != nil || p.ID == "" {
				return plan, errors.New("invalid verification peer ledger")
			}
		}
	}
	for _, p := range CasePeerWork(events) {
		if p.ResumePending || p.Status == "remote_pending" {
			plan.wait = true
			continue
		}
		if p.Status == "delivered" {
			continue
		}
		stop := func(why string) {
			if plan.reason != "" {
				plan.reason += " · "
			}
			plan.reason += fmt.Sprintf("동료 작업 %s · %s. 원래 세션의 실행·결과를 확인하세요", p.ID, why)
		}
		if p.Node != "" || p.RemoteFingerprint != "" || p.ChildCase != "CASE-"+p.ID || !strings.HasPrefix(p.ID, "peer-") {
			stop("원격 또는 실행 소유권 불명")
			continue
		}
		if busy, err := s.verificationBusy(p.ChildCase, p.ID); err != nil {
			return plan, err
		} else if busy {
			plan.wait = true
			continue
		}
		child, history, err := s.LoadCaseWithEvents(ctx, p.ChildCase)
		if err != nil {
			return plan, err
		}
		if child.ParentCase != c.ID || child.WorkspaceID != c.WorkspaceID || child.Zone != c.Zone || child.AssignedSeat != p.To || child.AssignedSession != p.ToSession || p.ToSession == "" || p.From != c.AssignedSeat || p.FromSession != c.AssignedSession || p.Step != "uphill_consult" || child.RemoteHandoff != nil {
			stop("위임 범위 또는 세션 불일치")
			continue
		}
		archived, err := s.verificationArchived(r, child.ID)
		if err != nil {
			return plan, err
		}
		if archived || child.Aborted || child.Interrupted || child.State == caseflow.Closed || hasUnresolvedBlockingDecision(child) || operatorHold(child, history) != "" {
			stop("자식 검증 보류 또는 종료")
			continue
		}
		var output string
		if p.Status == "running" || p.Status == "delivering" {
			last, err := s.verificationPeerOutput(child, p)
			if err != nil {
				return plan, err
			}
			output = last
		}
		unsafe := []string{}
		if c.VerificationTarget.CandidateSHA != r.Deployment.CandidateSHA || p.verificationInputMismatch(r.Deployment.CandidateSHA) {
			unsafe = append(unsafe, "후보 SHA 불일치")
		}
		if p.Publication != nil || p.SHA != "" || p.Kind != "verify" && p.Kind != "consult" {
			unsafe = append(unsafe, "구현 또는 발행 부작용 가능성")
		}
		if result := child.HandoffResult; result != nil && p.Status == "running" && p.Result == "" {
			p.Result, p.Failed = result.Text, result.Failed
			if p.SHA == "" {
				p.SHA = result.Commit
			}
		}
		if p.Status == "running" || p.Status == "delivering" {
			plan.stale = append(plan.stale, staleVerificationPeer{peer: p, child: child, seq: history[len(history)-1].Seq})
		}
		cancelledRead := output == peerCancelled && len(unsafe) == 0 && a.End == "" && p.Kind == "verify"
		if output != "" && child.HandoffResult == nil && !cancelledRead && p.Status == "running" {
			unsafe = append(unsafe, output)
		}
		if len(unsafe) > 0 {
			if child.HandoffResult != nil {
				unsafe = append(unsafe, "저장 회신 있음")
			}
			stop(strings.Join(unsafe, " · "))
			continue
		}
		prior := p.Status
		switch prior {
		case "running", "queued", "returned", "delivering":
		default:
			stop("실행 상태 불명")
			continue
		}
		if result := child.HandoffResult; result != nil {
			if result.Commit != "" || p.Result != "" && (p.Result != result.Text || p.Failed != result.Failed) {
				stop("저장 결과 불일치")
				continue
			}
			p.Result, p.Failed = result.Text, result.Failed
			p.Status = "returned"
		} else if prior == "running" || prior == "queued" {
			if len(CasePeerWork(history)) > 0 || p.Result != "" || p.Kind != "verify" || a.End != "" || prior == "running" && child.State != caseflow.CellRunning {
				stop("읽기 전용 검증 중단을 확정할 수 없음")
				continue
			}
			// submit_result records evidence, not a successful handoff. Preserve
			// it for the owner to judge without repeating the child's work.
			var reports []string
			for _, e := range history {
				if e.Type != ledger.AssignmentResultSubmitted {
					continue
				}
				var result AssignmentResult
				if json.Unmarshal(e.Data, &result) != nil || result.Seat != p.To || result.Session != p.ToSession || result.Step != p.ID || result.Report == "" {
					return plan, errors.New("invalid verification peer submission")
				}
				reports = append(reports, result.Report)
			}
			if len(reports) > 0 {
				p.Status, p.Failed, p.Result = "returned", true, "중단 전 제출 근거 (완료 미확인)\n"+strings.Join(reports, "\n")
			} else {
				p.Status = "queued"
			}
		} else {
			p.Status = "returned"
		}
		if p.Status == "returned" && strings.TrimSpace(p.Result) == "" {
			stop("결과 누락")
			continue
		}
		if p.Status == "queued" {
			seats, err := s.loadVerificationSeats(ctx, c.Zone, c.WorkspaceID)
			if err != nil {
				return plan, err
			}
			if st, ok := seats[p.To]; !ok || st.RepoID != p.Repo || s.prepareWorkSeat(c.WorkspaceID, c.Zone, st) != nil {
				stop("검증 담당 권한 또는 저장소 변경")
				continue
			}
		}
		if prior == p.Status {
			continue
		}
		p.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
		p.A2AState = peerWorkA2AState(p.Status, p.Failed)
		if p.Status == "returned" {
			EvaluatePeerEvidence(&p)
		}
		raw, err := json.Marshal(p)
		if err != nil {
			return plan, err
		}
		plan.updates = append(plan.updates, ledger.Event{CaseID: c.ID, Zone: c.Zone, Type: ledger.PeerWorkUpdated, Actor: ledger.Actor{Kind: "coordinator", ID: "verification"}, Data: raw})
	}
	return plan, nil
}

// Child workspace acquisition may outlast an operator hold or plan reset.
// The parent itself is active here, so check the reservation, not its run list.
func (s *Service) checkVerificationPeerDispatch(ctx context.Context, parent, child *caseflow.Case, p PeerWork, a verificationAttempt) error {
	c, events, err := s.LoadCaseWithEvents(ctx, parent.ID)
	if err != nil {
		return err
	}
	current, err := latestVerificationAttempt(events)
	if err != nil {
		return err
	}
	if current != a || verificationHeld(c, events) || c.VerificationTarget == nil || *c.VerificationTarget != *parent.VerificationTarget || p.Kind != "verify" && p.Kind != "consult" {
		return ErrInvalidReleaseState
	}
	rels, err := s.ListReleases(ctx, c.Zone)
	if err != nil {
		return err
	}
	r := rels[c.VerificationTarget.ReleaseID]
	if !r.State.CanDeploy() || r.WorkspaceID != c.WorkspaceID || r.Zone != c.Zone {
		return ErrInvalidReleaseState
	}
	for _, id := range []string{c.ID, child.ID} {
		archived, err := s.verificationArchived(r, id)
		if err != nil {
			return err
		}
		if archived {
			return ErrInvalidReleaseState
		}
	}
	if busy, err := s.verificationBusy(child.ID, p.ID); err != nil {
		return err
	} else if busy {
		return ErrInvalidReleaseState
	}
	fresh, history, err := s.LoadCaseWithEvents(ctx, child.ID)
	if err != nil {
		return err
	}
	if fresh.HandoffResult != nil || fresh.Aborted || fresh.Interrupted || fresh.RemoteHandoff != nil || fresh.AssignedSession != p.ToSession || fresh.AssignedSeat != p.To || hasUnresolvedBlockingDecision(fresh) || operatorHold(fresh, history) != "" || len(AssignmentResults(history)) != 0 {
		return ErrInvalidReleaseState
	}
	for _, m := range r.TestSchedule {
		if m.MilestoneID == c.VerificationTarget.MilestoneID && m.Status == delivery.MilestoneRunning && m.VerificationHold == nil && verificationPlan(r, m) == a.Scope {
			return checkVerificationBinding(r, m, c.ID, c.VerificationTarget)
		}
	}
	return ErrInvalidReleaseState
}
