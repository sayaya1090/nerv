package app

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/port"
)

// Stored in the same event as the incomplete hill move.
type consultResume struct {
	Run       string `json:"run_id"`
	Workspace string `json:"workspace_id"`
	Candidate string `json:"candidate,omitempty"`
	Workflow  string `json:"workflow,omitempty"`
}

type CaseProgress struct {
	Stage          caseflow.HillState `json:"stage,omitempty"`
	ExecutionState string             `json:"execution_state,omitempty"`
	State          string             `json:"state"`
	Owner          string             `json:"owner,omitempty"`
	Target         string             `json:"target,omitempty"`
	Reason         string             `json:"reason,omitempty"`
	Next           string             `json:"next,omitempty"`
	History        bool               `json:"history,omitempty"`
}

type CaseDispatch struct {
	Priority      bool   `json:"priority,omitempty"`
	DefectSource  string `json:"defect_source,omitempty"`
	Authority     string `json:"authority,omitempty"`
	DependencySeq int64  `json:"dependency_seq,omitempty"`
	Request       string `json:"request_id"`
	Source        string `json:"source"`
	Seat          string `json:"seat_id"`
	Phase         string `json:"phase"`
	Position      int    `json:"position,omitempty"`
	Run           string `json:"run_id,omitempty"`
	ResumeSeq     int64  `json:"resume_seq,omitempty"`
}
type DispatchEntry struct {
	CaseDispatch
	At    time.Time `json:"at"`
	Actor string    `json:"actor"`
}

// Keep the full audit trail in the ledger, and bound the case list payload.
func DispatchHistory(events []ledger.Event) []DispatchEntry {
	var out []DispatchEntry
	for i := len(events) - 1; i >= 0 && len(out) < 12; i-- {
		e := events[i]
		if e.Type != ledger.CaseDispatch {
			continue
		}
		var d CaseDispatch
		if json.Unmarshal(e.Data, &d) == nil && d.Request != "" {
			out = append(out, DispatchEntry{CaseDispatch: d, At: e.TS, Actor: e.Actor.Kind})
		}
	}
	slices.Reverse(out)
	return out
}

type dispatchKey struct{}

func dispatchEvent(c *caseflow.Case, d CaseDispatch) ledger.Event {
	data, _ := json.Marshal(d)
	actor := "coordinator"
	if d.Source == "manual" {
		actor = "manager"
	}
	return ledger.Event{Type: ledger.CaseDispatch, CaseID: c.ID, Zone: c.Zone, Actor: ledger.Actor{Kind: actor, ID: d.Source}, Data: data}
}
func (s *Service) RecordDispatch(ctx context.Context, c *caseflow.Case, d CaseDispatch) error {
	_, err := s.store.AppendCase(ctx, c.ID, dispatchEvent(c, d))
	return err
}
func lastResume(events []ledger.Event) (hillMovedPayload, int64) {
	for i := len(events) - 1; i >= 0; i-- {
		e := events[i]
		switch e.Type {
		case ledger.CaseDispatch:
			var d CaseDispatch
			if json.Unmarshal(e.Data, &d) != nil || d.Phase == "dispatch" || d.Phase == "cancelled" {
				return hillMovedPayload{}, 0
			}
		case ledger.CaseAssigned, ledger.DecisionRequested, ledger.DecisionResolved, ledger.CaseClosed:
			return hillMovedPayload{}, 0
		case ledger.HillMoved:
			var m hillMovedPayload
			if json.Unmarshal(e.Data, &m) == nil && m.FollowUp != nil {
				return m, e.Seq
			}
			return hillMovedPayload{}, 0
		}
	}
	return hillMovedPayload{}, 0
}

func (s *Service) consultDependency(ctx context.Context, c *caseflow.Case, f *consultResume, init bool) CaseProgress {
	p := CaseProgress{State: "ready", Owner: c.AssignedSeat, Next: "유휴 시 조사 1회 재개"}
	id, mid, short, failure := ParseReleaseFailureExternalRef(c.ExternalRef)
	if !failure {
		id = c.TargetReleaseID
	}
	if id == "" && f.Candidate == "" {
		return p
	}
	p.Target = id
	blocked := func(reason string) CaseProgress {
		return CaseProgress{State: "blocked", Owner: "operator", Target: p.Target, Reason: reason, Next: "후보와 PR 귀속을 대조한 뒤 수동 재개"}
	}
	rels, err := s.ListReleases(ctx, c.Zone)
	r, ok := rels[id]
	if err != nil || !ok || r.Zone != c.Zone || r.WorkspaceID != c.WorkspaceID || r.State == delivery.ReleaseReleased || r.State == delivery.ReleaseRolledBack || r.State == delivery.ReleaseRollingBack || r.State == delivery.ReleaseRollbackFailed {
		return blocked("릴리즈 범위 또는 상태 확인 필요")
	}
	binding := releaseCandidateBinding(r)
	if binding == "" || failure && shortReleaseBinding(binding) != short || !init && f.Candidate != binding {
		return blocked("후보 변경 또는 미확인")
	}
	if init {
		f.Candidate = binding
	}
	if !failure {
		return p
	}
	p.Target += "/" + mid + " @" + short
	for _, m := range r.TestSchedule {
		if m.MilestoneID != mid {
			continue
		}
		if init {
			f.Workflow = m.Workflow
		}
		if f.Workflow != m.Workflow || m.VerificationHold != nil || m.Status == delivery.MilestoneBlocked || m.Status == delivery.MilestoneWaived {
			return blocked("관문 설정 또는 보류 확인 필요")
		}
		if m.Status == delivery.MilestoneRunning || m.Status == delivery.MilestonePending {
			p.State = "waiting"
			p.Reason = "관문 결과 대기"
			p.Next = "동일 후보 결과 확인 후 조사 재개"
			return p
		}
		if m.Status == delivery.MilestonePassed && m.Workflow != "" && m.VerifiedSHA == "" || m.Status != delivery.MilestonePassed && m.Status != delivery.MilestoneFailed || m.VerifiedSHA != "" && m.VerifiedSHA != r.Deployment.CandidateSHA {
			return blocked("관문 결과와 후보 대조 필요")
		}
		return p
	}
	return blocked("관문 없음")
}

func (s *Service) consultationProgress(ctx context.Context, c *caseflow.Case, events []ledger.Event) (CaseProgress, int64) {
	m, seq := lastResume(events)
	f := m.FollowUp
	if seq == 0 || f.Run == "" || c.State != caseflow.Coordinating || c.Interrupted || c.Aborted || c.ParentCase != "" || c.BackMerge != nil || c.RemoteHandoff != nil || c.Repair != nil || c.VerificationTarget != nil || c.WorkspaceID != f.Workspace || c.AssignedSeat == "" || c.AssignedSeat != m.AssignedSeat || c.AssignedSession != m.AssignedSession || operatorHold(c, events) != "" || hasUnresolvedBlockingDecision(c) || s.GetCaseArchive(c.ID, c.Zone, c.Zone).Archived {
		return CaseProgress{}, 0
	}
	if authorizeWork(ctx, c.WorkspaceID, c.ID) != nil {
		return CaseProgress{State: "blocked", Owner: "operator", Reason: "조사 재개 권한 없음", Next: "워크스페이스 권한 확인"}, 0
	}
	p := s.consultDependency(ctx, c, f, false)
	if p.State != "ready" {
		return p, 0
	}
	for _, pw := range CasePeerWork(events) {
		switch pw.Status {
		case "queued", "running", "delivering", "remote_pending":
			return CaseProgress{State: "waiting", Owner: pw.To, Target: pw.ID, Reason: "협업 결과 대기", Next: "전달 후 조사 재개"}, 0
		}
		if pw.ResumePending {
			return CaseProgress{State: "waiting", Owner: c.AssignedSeat, Target: pw.ID, Next: "협업 재개 요청 처리"}, 0
		}
	}
	if pending, _, err := pendingCheckpointsFromEvents(events); err != nil || len(pending) > 0 {
		return CaseProgress{State: "blocked", Owner: "operator", Reason: "미반영 작업 확인 필요", Next: "체크포인트와 통합 PR 대조"}, 0
	}
	seats, err := s.caseSeats(ctx, c)
	seat, ok := seats[c.AssignedSeat]
	if err != nil || !ok || !consultReader(seat) || s.delegates[seat.Delegate] == nil ||
		s.prepareWorkSeat(c.WorkspaceID, c.Zone, seat) != nil || s.IsSeatProvisionIncomplete(ctx, c.Zone, seat.SeatID) ||
		hasAssignedSteps(s.ListCaseSteps(c.ID, c.Zone, c.Zone)) {
		return CaseProgress{State: "blocked", Owner: "operator", Reason: "읽기 전용 조사 권한 또는 담당 변경", Next: "배정 확인"}, 0
	}
	p.Reason = m.Reason
	return p, seq
}

// Do not infer authorization from legacy coordinating states.
func (s *Service) VisitConsultResumes(ctx context.Context, visit func(*caseflow.Case, int64)) error {
	return s.VisitPendingResumes(ctx, visit, nil)
}

// VisitPendingResumes also finds rechecks without a dependency graph entry.
// Reuse the existing scan so a restart cannot lose an accepted inbox decision.
func (s *Service) VisitPendingResumes(ctx context.Context, visit, recheck func(*caseflow.Case, int64)) error {
	ids, err := s.store.ListCases(ctx)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		c, err := s.LoadCase(ctx, id)
		if err != nil {
			continue
		}
		if recheck != nil && (c.State == caseflow.Investigating || c.State == caseflow.Coordinating) && s.checkZoneAllowedByTier(c.Zone) == nil {
			for _, card := range c.Decisions {
				if !card.Resolved || !card.IsDefectRecheck(card.SelectedOption) {
					continue
				}
				current, evs, e := s.LoadCaseWithEvents(ctx, id)
				if e != nil {
					break
				}
				wait := defectWait(evs, dependencyWait(evs))
				if wait.Request != "" && current.Decisions[wait.Request].IsDefectRecheck("retry_after_fix") {
					if seq, reason := s.DefectRecheckDispatch(ctx, current, evs, wait.Request); reason == "" && s.DependencyRemaining(ctx, current) == 0 {
						recheck(current, seq)
					}
				}
				break
			}
		}
		if c.State != caseflow.Coordinating {
			continue
		}
		c, events, err := s.LoadCaseWithEvents(ctx, id)
		if err != nil || c.State != caseflow.Coordinating {
			continue
		}
		if l := pendingPostMerge(events); l != nil {
			s.finishPostMerge(ctx, c, events, l)
			continue
		}
		if turn, reason := legacyAssessmentHold(c, events); reason != "" {
			if authorizeWork(ctx, c.WorkspaceID, id) == nil && !s.GetCaseArchive(id, c.Zone, c.Zone).Archived {
				if err := s.requestAssessmentRetry(ctx, c, events, turn, 0, s.redactObservabilityText(reason)); err != nil && !errors.Is(err, port.ErrLedgerSeqConflict) {
					return err
				}
			}
			continue
		}
		if _, seq := s.consultationProgress(ctx, c, events); seq != 0 {
			visit(c, seq)
		}
	}
	return nil
}

var errResumeChanged = errors.New("조사 재개 조건이 변경되었습니다. 담당자와 후보, 대기 조건을 확인하세요")

// An unavailable execution adapter does not turn a writer into independent QA.
func consultReader(seat archetype.Seat) bool {
	spec, known := archetype.Lookup(seat.ArchetypeID)
	return known && !slices.Contains(spec.DefaultToolPresets, archetype.PresetCellWrite) &&
		!slices.Contains(seat.ToolPresets, archetype.PresetCellWrite)
}

// A direct consultation can select a reader instead of the initial recommendation.
// Bind it before the turn, so the late-result guard can still reject reassignment.
func (s *Service) bindConsultReader(ctx context.Context, c *caseflow.Case, req AutonomousSolveRequest, seat archetype.Seat, session string) error {
	if req.Dispatch.Request != "" || req.Dispatch.ResumeSeq != 0 || req.SeatID != seat.SeatID ||
		c.State != caseflow.Investigating || c.Zone != seat.Zone || c.AssignedSeat == seat.SeatID ||
		c.VerificationTarget != nil || c.RemoteHandoff != nil || c.Repair != nil || c.BackMerge != nil ||
		c.SeatRecommendation == nil || c.SeatRecommendation.Selected != c.AssignedSeat || !consultReader(seat) {
		return nil
	}
	current, events, err := s.LoadCaseWithEvents(ctx, c.ID)
	if err != nil {
		return err
	}
	if len(events) == 0 || current.State != c.State || current.Aborted || current.WorkspaceID != c.WorkspaceID ||
		current.AssignedSeat != c.AssignedSeat || current.AssignedSession != c.AssignedSession ||
		current.SeatRecommendation == nil || current.SeatRecommendation.Selected != current.AssignedSeat ||
		hasUnresolvedBlockingDecision(current) || operatorHold(current, events) != "" {
		return errResumeChanged
	}
	for _, ev := range events {
		if ev.Type == ledger.CaseAssigned {
			return errResumeChanged
		}
	}
	data, err := json.Marshal(caseAssignedPayload{
		AssignedSeat: seat.SeatID, AssignedSession: session, PreviousSeat: c.AssignedSeat,
		PreviousSession: c.AssignedSession, Reason: "direct consultation",
	})
	if err != nil {
		return err
	}
	if err := s.appendCaseIfSeq(ctx, c.ID, events[len(events)-1].Seq, ledger.Event{
		Type: ledger.CaseAssigned, CaseID: c.ID, Zone: c.Zone,
		Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: data,
	}); err != nil {
		return err
	}
	c.AssignedSeat, c.AssignedSession = seat.SeatID, session
	return nil
}

// A plain manual retry can win the race with the idle-seat watchdog. Bind
// it to the same ready follow-up so an incomplete result cannot spawn a
// second retry. Keep the manager as the initiator in the audit trail.
func (s *Service) BindManualConsultResume(ctx context.Context, c *caseflow.Case, events []ledger.Event, req *AutonomousSolveRequest) {
	if !req.OperatorResume || c.State != caseflow.Coordinating || req.ResetFresh ||
		req.Prompt != "" || req.TargetBranch != "" || (req.SeatID != "" && req.SeatID != c.AssignedSeat) ||
		(req.SessionID != "" && req.SessionID != c.AssignedSession) {
		return
	}
	if _, seq := s.consultationProgress(ctx, c, events); seq != 0 {
		req.SeatID, req.SessionID = c.AssignedSeat, c.AssignedSession
		req.Dispatch.ResumeSeq = seq
	}
}

func (s *Service) ClaimDispatch(ctx context.Context, c *caseflow.Case, d CaseDispatch) error {
	fresh, events, err := s.LoadCaseWithEvents(ctx, c.ID)
	if err != nil {
		return err
	}
	if fresh.ExecutionGeneration != c.ExecutionGeneration || d.Source != "manual" && (fresh.Interrupted || operatorHold(fresh, events) != "") {
		return errResumeChanged
	}
	if len(events) == 0 || fresh.Zone != c.Zone || fresh.WorkspaceID != c.WorkspaceID || fresh.AssignedSeat != c.AssignedSeat || fresh.AssignedSession != c.AssignedSession || fresh.State != c.State || fresh.Aborted != c.Aborted || s.GetCaseArchive(c.ID, c.Zone, c.Zone).Archived {
		return errResumeChanged
	}
	if d.DependencySeq != 0 && (dependencyWait(events) != d.DependencySeq || !s.resumableDependency(ctx, fresh, events)) {
		return errResumeChanged
	}
	if err := s.WaitForDependencies(ctx, fresh); err != nil {
		return err
	}
	if d.ResumeSeq != 0 {
		if _, seq := s.consultationProgress(ctx, fresh, events); seq != d.ResumeSeq || d.Seat != fresh.AssignedSeat {
			return errResumeChanged
		}
	}
	d.Phase = "dispatch"
	return s.appendCaseIfSeq(ctx, c.ID, events[len(events)-1].Seq, dispatchEvent(c, d))
}

// Recheck the claimed request at the delegate boundary. A later hill move,
// changed candidate or a second dispatch invalidates the claim.
func (s *Service) startConsultDispatch(ctx context.Context, c *caseflow.Case, d CaseDispatch, run string) error {
	d.Run = run
	d.Phase = "started"
	if d.ResumeSeq == 0 {
		return s.RecordDispatch(ctx, c, d)
	}
	current, events, err := s.LoadCaseWithEvents(ctx, c.ID)
	if err != nil {
		return err
	}
	for i := len(events) - 1; i >= 0; i-- {
		e := events[i]
		if e.Type == ledger.HillMoved || e.Type == ledger.DecisionRequested || e.Type == ledger.DecisionResolved {
			break
		}
		if e.Type != ledger.CaseDispatch {
			continue
		}
		var claim CaseDispatch
		if json.Unmarshal(e.Data, &claim) != nil || claim.Request != d.Request || claim.ResumeSeq != d.ResumeSeq {
			break
		}
		if claim.Phase == "started" {
			continue
		}
		if claim.Phase != "dispatch" {
			break
		}
		// Ignore only this dispatch and its started events. A peer update after
		// the claim can introduce a new dependency before the delegate runs.
		remaining := slices.Clone(events[:i])
		for _, after := range events[i+1:] {
			if after.Type != ledger.CaseDispatch {
				remaining = append(remaining, after)
			}
		}
		if _, seq := s.consultationProgress(ctx, current, remaining); seq != d.ResumeSeq || current.AssignedSeat != d.Seat {
			break
		}
		return s.appendCaseIfSeq(ctx, c.ID, events[len(events)-1].Seq, dispatchEvent(c, d))
	}
	return errResumeChanged
}

func (s *Service) CaseProgress(ctx context.Context, c *caseflow.Case, events []ledger.Event) (p CaseProgress) {
	defer func() { p.Stage = c.State; p.ExecutionState = p.State }()
	if c.Aborted || c.State == caseflow.Closed || c.State == caseflow.Verified {
		return CaseProgress{}
	}
	if c.Interrupted {
		return CaseProgress{State: "blocked", Owner: "operator", Reason: "작업 중단", Next: "케이스에서 명시적으로 재개"}
	}
	if c.ParentCase != "" && c.State == caseflow.AtRisk {
		if parent, pe, err := s.LoadCaseWithEvents(ctx, c.ParentCase); err == nil && parent.Zone == c.Zone && parent.WorkspaceID == c.WorkspaceID {
			for _, pw := range CasePeerWork(pe) {
				if pw.Node == "" && pw.ChildCase == c.ID && pw.Status == "delivered" && pw.Failed && !pw.ResumePending {
					return CaseProgress{State: "failed_handoff", Owner: parent.AssignedSeat, Target: parent.ID, Reason: "실패 결과 전달됨", Next: "부모 케이스에서 후속 조치", History: true}
				}
			}
		}
	}
	if t := c.VerificationTarget; t != nil {
		if releases, err := s.ListReleases(ctx, c.Zone); err == nil {
			if r, ok := releases[t.ReleaseID]; ok && r.Zone == c.Zone && r.WorkspaceID == c.WorkspaceID {
				for _, m := range r.TestSchedule {
					if m.MilestoneID == t.MilestoneID && (t.StageID == "" || m.StageID == "" || m.StageID == t.StageID) && m.VerificationCaseID != c.ID && m.VerificationCaseID != "" {
						return CaseProgress{State: "superseded", Owner: "operator", Target: m.VerificationCaseID, Reason: "검증 연결 만료", Next: "대체 검증 확인 · " + string(m.Status), History: true}
					}
				}
			}
		}
	}
	if reason := s.CaseRetryBlocker(ctx, c, events); reason != "" {
		return CaseProgress{State: "blocked", Owner: "operator", Reason: reason, Next: "보류 또는 검증 조건 확인"}
	}
	if hasUnresolvedBlockingDecision(c) {
		return CaseProgress{State: "decision", Owner: "operator", Next: "수신함 확인"}
	}
	if l := pendingPostMerge(events); c.State == caseflow.Coordinating && l != nil {
		p, _ := s.postMergeProgress(ctx, c, l)
		return p
	}
	if p, _ := s.consultationProgress(ctx, c, events); p.State != "" {
		return p
	}
	if c.State == caseflow.Coordinating {
		if _, _, _, ok := ParseReleaseFailureExternalRef(c.ExternalRef); ok {
			p := s.consultDependency(ctx, c, &consultResume{}, true)
			if p.State == "blocked" {
				return p
			}
		}
		for _, pw := range CasePeerWork(events) {
			if pw.Node == "" && pw.ChildCase != "" && pw.Status == "delivered" && pw.Failed && !pw.ResumePending {
				return CaseProgress{State: "review", Owner: "operator", Target: pw.ChildCase, Reason: "협업 실패 결과 전달됨", Next: "실패 원인과 기존 변경을 검토하고 부모 케이스에서 재개"}
			}
		}
		return CaseProgress{State: "review", Owner: "operator", Reason: "자동 재개 요청 없음", Next: "최근 결과와 의존성 대조 후 기존 케이스 재개"}
	}
	return CaseProgress{State: "assigned", Owner: c.AssignedSeat}
}
