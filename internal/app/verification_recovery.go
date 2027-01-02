package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/work"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

const maxVerificationResumes = 2

// A case-stream CAS reserves the turn before launching the goroutine. Time
// alone never expires a live reservation, including a slow remote turn.
type verificationAttempt struct {
	WaitScope string `json:",omitempty"`
	Triage    bool   `json:",omitempty"`
	Node      string
	PID       int
	Scope     string
	Session   string
	Retry     int
	RunID     string
	End       string
}

func (a verificationAttempt) owned() (bool, error) {
	if a.End != "" || a.Node == "" {
		return false, nil
	}
	node, err := os.Hostname()
	return a.Node != node || a.PID <= 0 || isProcessAlive(a.PID), err
}

func verificationPlan(r delivery.Release, m delivery.TestMilestone) string {
	// Progress is mutable. Checklist identity, order, owner and inputs are not.
	m.DeploymentProof = nil
	m.VerificationHold = nil
	m.DefectRef = ""
	m.Comments = nil
	m.Evidence = nil
	m.Attachments = nil
	m.Checklist = append([]delivery.ChecklistItem(nil), m.Checklist...)
	for i := range m.Checklist {
		m.Checklist[i].Checked = false
		m.Checklist[i].CheckedAt = ""
		m.Checklist[i].CheckedBy = ""
	}
	return verificationScope(r, m)
}

func latestVerificationAttempt(events []ledger.Event) (verificationAttempt, error) {
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].Type != ledger.CaseRetryUpdated {
			continue
		}
		var u retryUpdate
		if err := json.Unmarshal(events[i].Data, &u); err != nil {
			return verificationAttempt{}, err
		}
		if u.Verification != nil {
			return *u.Verification, nil
		}
	}
	return verificationAttempt{}, nil
}

func (s *Service) recordVerificationAttempt(ctx context.Context, c *caseflow.Case, events []ledger.Event, a verificationAttempt, updates ...ledger.Event) error {
	if len(events) == 0 {
		return ErrInvalidReleaseState
	}
	data, err := json.Marshal(retryUpdate{Verification: &a})
	if err != nil {
		return err
	}
	return s.appendCaseIfSeq(ctx, c.ID, events[len(events)-1].Seq, append(updates, ledger.Event{Type: ledger.CaseRetryUpdated, CaseID: c.ID, Zone: c.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "verification"}, Data: data})...)
}

type verificationAttemptKey struct{}

func (s *Service) launchVerification(ctx context.Context, c *caseflow.Case, events []ledger.Event, r delivery.Release, m delivery.TestMilestone, retry int, prompt string, triage bool, updates ...ledger.Event) error {
	node, err := os.Hostname()
	if err != nil {
		return err
	}
	a := verificationAttempt{Triage: triage, Node: node, PID: os.Getpid(), Session: c.AssignedSession, Scope: verificationPlan(r, m), Retry: retry}
	if waitingOnMilestones(m) {
		a.WaitScope = m.VerificationHold.Scope
	}
	if err := s.recordVerificationAttempt(ctx, c, events, a, updates...); err != nil {
		return err
	}
	go func() {
		run, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		run = context.WithValue(run, verificationAttemptKey{}, &a)
		var err error
		if retry == 0 {
			_, err = s.SolveCaseAutonomously(run, AutonomousSolveRequest{CaseID: c.ID, SeatID: c.AssignedSeat, SessionID: c.AssignedSession})
		} else {
			err = s.resumeVerification(run, c.ID, a, prompt)
		}
		a.End = "returned"
		if err != nil {
			a.End = "failed"
		}
		if errors.Is(err, context.Canceled) {
			a.End = "cancelled"
		}
		if errors.Is(err, context.DeadlineExceeded) {
			a.End = "timeout"
		}
		for range 3 {
			evs, e := s.store.ReadCase(context.Background(), c.ID, 0)
			if e != nil {
				return
			}
			last, e := latestVerificationAttempt(evs)
			if e != nil || last.Node != a.Node || last.PID != a.PID || last.Retry != a.Retry {
				return
			}
			if e = s.recordVerificationAttempt(context.Background(), c, evs, a); !errors.Is(e, port.ErrLedgerSeqConflict) {
				if e == nil && a.Triage {
					defer s.notifyRuntimeChange(r.Zone)
					if err == nil && a.RunID == "" {
						err = errors.New("실제 검증 호출을 확인할 수 없습니다")
					}
					if blockErr := s.finishTriageVerification(context.Background(), c, r, m, err); blockErr != nil {
						log.Printf("verification recovery %s: %v", c.ID, blockErr)
					}
				}
				return
			}
		}
	}()
	return nil
}

func verificationHeld(c *caseflow.Case, events []ledger.Event) bool {
	if c.Aborted || c.Interrupted || (c.State != caseflow.Investigating && c.State != caseflow.Coordinating && c.State != caseflow.AtRisk) || hasUnresolvedBlockingDecision(c) || operatorHold(c, events) != "" || c.RemoteHandoff != nil {
		return true
	}
	return false
}

func verificationStopped(c *caseflow.Case, events []ledger.Event) bool {
	return verificationHeld(c, events) || verificationPeersPending(events)
}

func verificationPeersPending(events []ledger.Event) bool {
	for _, p := range CasePeerWork(events) {
		if (p.Status != "returned" && p.Status != "delivered") || p.ResumePending {
			return true
		}
	}
	return false
}

// Resume directly through the consult-only path. Autonomous admission may
// resolve pending decisions or reset steps and is not suitable for recovery.
func (s *Service) resumeVerification(ctx context.Context, id string, a verificationAttempt, prompt string) error {
	c, events, err := s.LoadCaseWithEvents(ctx, id)
	if err != nil {
		return err
	}
	seat, err := s.verificationResumeSeat(ctx, c, events, a)
	if err != nil {
		return err
	}
	ctx = WithMCPCallerScope(ctx, MCPCallerScope{WorkspaceID: c.WorkspaceID, Role: "operator", CaseID: id, VerificationTarget: c.VerificationTarget})
	_, err = s.solveConsultationAttempt(ctx, c, seat, c.AssignedSession, prompt, work.Resume)
	return err
}

// A seat workspace may remain busy for minutes. Revalidate the reservation,
// operator decisions and release immediately before dispatch as well.
func (s *Service) verificationResumeSeat(ctx context.Context, c *caseflow.Case, events []ledger.Event, a verificationAttempt) (archetype.Seat, error) {
	current, err := latestVerificationAttempt(events)
	if err != nil {
		return archetype.Seat{}, err
	}
	if current != a || a.End != "" {
		return archetype.Seat{}, ErrInvalidReleaseState
	}
	if verificationHeld(c, events) || c.VerificationTarget == nil || s.GetCaseArchive(c.ID, c.Zone, c.Zone).Archived {
		return archetype.Seat{}, ErrInvalidReleaseState
	}
	rels, err := s.ListReleases(ctx, c.Zone)
	if err != nil {
		return archetype.Seat{}, err
	}
	t := c.VerificationTarget
	r, ok := rels[t.ReleaseID]
	if !ok || r.Zone != c.Zone || r.WorkspaceID != c.WorkspaceID || !r.State.CanDeploy() || s.GetReleaseArchive(r.ReleaseID, r.Zone, r.Zone).Archived {
		return archetype.Seat{}, ErrInvalidReleaseState
	}
	if archived, err := s.verificationArchived(r, c.ID); err != nil {
		return archetype.Seat{}, err
	} else if archived {
		return archetype.Seat{}, ErrInvalidReleaseState
	}
	if busy, err := s.verificationBusy(c.ID); err != nil {
		return archetype.Seat{}, err
	} else if busy {
		return archetype.Seat{}, ErrInvalidReleaseState
	}
	for _, m := range r.TestSchedule {
		if m.MilestoneID != t.MilestoneID {
			continue
		}
		if m.VerificationHold != nil && a.WaitScope == "" {
			return archetype.Seat{}, errOperatorHold
		}
		if a.WaitScope != "" && (!prerequisitesReady(r, m) || a.WaitScope != m.VerificationHold.Scope) {
			return archetype.Seat{}, ErrInvalidReleaseState
		}
		if (m.Status != delivery.MilestoneRunning && a.WaitScope == "") || verificationPlan(r, m) != a.Scope || m.OwnerSeat != c.AssignedSeat || a.Session != c.AssignedSession {
			return archetype.Seat{}, ErrInvalidReleaseState
		}
		if err := checkVerificationBinding(r, m, c.ID, t); err != nil {
			return archetype.Seat{}, err
		}
		peers, err := s.verificationPeers(ctx, c, events, r, a)
		if err != nil {
			return archetype.Seat{}, err
		}
		if peers.wait || peers.reason != "" || len(peers.updates) > 0 {
			return archetype.Seat{}, ErrInvalidReleaseState
		}
		_, seat, err := s.pickVerificationSeatForRelease(ctx, r, m)
		if err != nil {
			return archetype.Seat{}, err
		}
		if err := s.checkZoneAllowedByTier(c.Zone); err != nil {
			return archetype.Seat{}, err
		}
		if c.Appetite.SpentMinutes >= c.Appetite.MaxMinutes || s.IsSeatProvisionIncomplete(ctx, c.Zone, seat.SeatID) {
			return archetype.Seat{}, ErrInvalidReleaseState
		}
		if err := s.prepareWorkSeat(c.WorkspaceID, c.Zone, seat); err != nil {
			return archetype.Seat{}, err
		}
		return seat, nil
	}
	return archetype.Seat{}, ErrInvalidReleaseState
}

// Fail closed on a partial directory read or an unreadable run record.
// The normal dashboard listing intentionally tolerates these errors.
func (s *Service) verificationBusy(id string, peerIDs ...string) (bool, error) {
	matches := func(info ActiveRunInfo) bool {
		return info.CaseID == id || slices.Contains(peerIDs, info.RunID) || slices.Contains(peerIDs, info.TaskID)
	}
	s.activeRunsMu.Lock()
	for _, entry := range s.activeRuns {
		if matches(entry.info) {
			s.activeRunsMu.Unlock()
			return true, nil
		}
	}
	s.activeRunsMu.Unlock()
	if s.stateRoot == "" {
		return false, nil
	}
	dir := filepath.Join(s.stateRoot, "active-runs")
	files, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, file := range files {
		if !strings.HasSuffix(file.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, file.Name()))
		if err != nil {
			return false, err
		}
		var rec persistedActiveRun
		if err := json.Unmarshal(data, &rec); err != nil {
			return false, err
		}
		if rec.RunID == "" {
			return false, errors.New("incomplete active run")
		}
		if matches(rec.ActiveRunInfo) && (rec.OwnerPID <= 0 || isProcessAlive(rec.OwnerPID)) {
			return true, nil
		}
	}
	return false, nil
}

// Periodic checks must never dispatch CI, scripts or deployments.
func (s *Service) RecoverAgentVerifications(ctx context.Context) error {
	rels, err := s.ListReleases(ctx, zone.Secure)
	if err != nil {
		return err
	}
	var errs []error
	for _, r := range rels {
		if !r.State.CanDeploy() || s.GetReleaseArchive(r.ReleaseID, r.Zone, r.Zone).Archived {
			continue
		}
		// The detached health check may write its receipt after startup.
		// Never rerun the deployment or require an open browser to observe it.
		for _, deploy := range r.TestSchedule {
			if !selfDeployment(r, deploy) || !deploy.Detached || deploy.Status != delivery.MilestoneRunning {
				continue
			}
			if !slices.ContainsFunc(r.TestSchedule, func(m delivery.TestMilestone) bool {
				return m.StageID == deploy.StageID && m.Mode == delivery.MilestoneModeAgentAuto && (m.Status == delivery.MilestonePending && m.VerificationCaseID == "" || (m.Status == delivery.MilestoneRunning || waitingOnMilestones(m)) && m.VerificationCaseID != "")
			}) {
				continue
			}
			updated, ok, err := s.ReconcileScriptReceipt(ctx, r.ReleaseID, deploy.MilestoneID)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			if ok {
				r = updated
				if _, err := s.AutoRequestReleaseFailureTriage(ctx, r.ReleaseID, nil); err != nil {
					errs = append(errs, err)
				}
			}
		}
		for _, m := range r.TestSchedule {
			if m.Status != delivery.MilestonePending || m.VerificationCaseID != "" || r.StageBlockedByUpstream(m.StageID) {
				continue
			}
			if required, err := verificationDeployment(r, m); required && err == nil {
				if _, _, err := s.runAgentVerification(ctx, r.ReleaseID, m.MilestoneID, false, verificationScope(r, m), ""); err != nil {
					errs = append(errs, err)
				}
			}
		}
		if err := s.recoverVerificationSchedule(ctx, r); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (s *Service) recoverVerificationSchedule(ctx context.Context, r delivery.Release) error {
	if !r.State.CanDeploy() || s.GetReleaseArchive(r.ReleaseID, r.Zone, r.Zone).Archived {
		return nil
	}
	var errs []error
	for _, m := range r.TestSchedule {
		if operatorCompleted(m) || m.Mode != delivery.MilestoneModeAgentAuto || m.VerificationCaseID == "" || r.StageBlockedByUpstream(m.StageID) {
			continue
		}
		if m.Status != delivery.MilestoneRunning && m.Status != delivery.MilestonePassed && m.Status != delivery.MilestoneBlocked && m.VerificationRecovery == "" {
			continue
		}
		if err := s.recoverVerification(ctx, r, m); err != nil && !errors.Is(err, port.ErrLedgerSeqConflict) {
			errs = append(errs, fmt.Errorf("%s/%s: %w", r.ReleaseID, m.MilestoneID, err))
		}
	}
	return errors.Join(errs...)
}

// Archive projections are cached for the console. A recovery worker also
// needs to observe another process archiving the case after cache warmup.
func (s *Service) verificationArchived(r delivery.Release, id string) (bool, error) {
	if s.GetCaseArchive(id, r.Zone, r.Zone).Archived || s.GetReleaseArchive(r.ReleaseID, r.Zone, r.Zone).Archived {
		return true, nil
	}
	if s.stateRoot == "" {
		return false, nil
	}
	for _, path := range []string{s.releaseArchiveFilePath(r.Zone, r.ReleaseID), s.caseArchiveFilePath(r.Zone, id)} {
		raw, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return false, err
		}
		var flag struct {
			Archived bool `json:"archived"`
		}
		if err := json.Unmarshal(raw, &flag); err != nil {
			return false, err
		}
		if flag.Archived {
			return true, nil
		}
	}
	return false, nil
}

func (s *Service) recoverVerification(ctx context.Context, r delivery.Release, m delivery.TestMilestone) error {
	c, events, err := s.LoadCaseWithEvents(ctx, m.VerificationCaseID)
	if err != nil {
		return err
	}
	if err := s.checkZoneAllowedByTier(r.Zone); err != nil {
		return err
	}
	if len(events) == 0 || c.VerificationTarget == nil || c.Zone != r.Zone || c.WorkspaceID != r.WorkspaceID || verificationHeld(c, events) || s.GetCaseArchive(c.ID, r.Zone, c.Zone).Archived {
		return nil
	}
	if archived, err := s.verificationArchived(r, c.ID); err != nil || archived {
		return err
	}
	if c.VerificationTarget.ReleaseID != r.ReleaseID || c.VerificationTarget.MilestoneID != m.MilestoneID {
		return nil
	}
	if err := checkMilestoneUpstream(r, m); err != nil {
		return nil
	}
	if busy, err := s.verificationBusy(c.ID); err != nil || busy {
		return err
	}
	a, err := latestVerificationAttempt(events)
	if err != nil {
		return err
	}
	if busy, err := a.owned(); err != nil || busy {
		return err
	}
	peers, err := s.verificationPeers(ctx, c, events, r, a)
	if err != nil || peers.wait {
		return err
	}
	// Retire ownerless siblings only when the parent cannot reserve a retry.
	retire := func(reason string) error {
		if len(peers.stale) == 0 {
			return nil
		}
		peers.reason = reason
		if err := s.stopVerificationPeers(ctx, c, events, peers); err != nil {
			return err
		}
		c, events, err = s.LoadCaseWithEvents(ctx, c.ID)
		if err != nil {
			return err
		}
		current, err := latestVerificationAttempt(events)
		if err != nil {
			return err
		}
		if verificationHeld(c, events) || current != a {
			return port.ErrLedgerSeqConflict
		}
		return nil
	}
	if m.VerificationRecovery != "" {
		if err := retire(m.VerificationRecovery); err != nil {
			return err
		}
		return s.verificationInbox(ctx, c, events, m.VerificationRecovery)
	}
	if peers.reason != "" && (m.Status == delivery.MilestoneBlocked || m.Status == delivery.MilestoneRunning && m.VerificationHold != nil) {
		if err := retire(peers.reason); err != nil {
			return err
		}
		return s.verificationInbox(ctx, c, events, peers.reason+" · /work/cases/"+c.ID)
	}
	last := events[len(events)-1].TS
	s.inquiryMu.Lock()
	rows, err := s.readStepRows(c.ID, c.Zone)
	s.inquiryMu.Unlock()
	if err != nil {
		return err
	}
	steps, _ := splitStepRows(rows)
	for _, step := range steps {
		if at, err := time.Parse(time.RFC3339Nano, step.UpdatedAt); err == nil && at.After(last) {
			last = at
		}
	}
	var outputs []CaseAgentOutputEntry
	if s.stateRoot == "" {
		outputs = s.readCaseOutputEntries(c.Zone, c.ID)
	} else {
		s.inquiryMu.Lock()
		outputs, err = readCaseOutputTail(s.caseOutputFilePath(c.Zone, c.ID), maxCaseOutputTailReadBytes)
		s.inquiryMu.Unlock()
		if err != nil {
			return err
		}
	}
	for _, out := range outputs {
		if out.CaseID != c.ID || !zone.CanReaderSeeCaseItem(c.Zone, c.Zone, out.Zone) {
			continue
		}
		if at, err := time.Parse(time.RFC3339Nano, out.CreatedAt); err == nil && at.After(last) {
			last = at
		}
	}
	fail := func(reason string) error {
		if err := retire(reason); err != nil {
			return err
		}
		return s.blockVerification(ctx, c, events, r, m, fmt.Sprintf("%s · 마지막 진행 %s · 결정 수신함에서 확인 후 /work/cases/%s 검증 재개", reason, last.UTC().Format(time.RFC3339), c.ID))
	}
	if peers.reason != "" && m.Status == delivery.MilestoneRunning && m.VerificationHold == nil {
		return fail(peers.reason)
	}
	if err := checkVerificationBinding(r, m, c.ID, c.VerificationTarget); err != nil {
		if m.Status == delivery.MilestoneRunning {
			return fail("후보 SHA 또는 검증 대상 변경")
		}
		return nil
	}
	seats, err := s.loadVerificationSeats(ctx, r.Zone, r.WorkspaceID)
	if err != nil {
		return err
	}
	seat, allowed := seats[c.AssignedSeat]
	if !allowed || m.OwnerSeat != "" && m.OwnerSeat != c.AssignedSeat || s.prepareWorkSeat(r.WorkspaceID, r.Zone, seat) != nil {
		if m.Status == delivery.MilestoneRunning {
			return fail("검증 담당 권한을 확인할 수 없습니다")
		}
		return nil
	}
	// A hold is not a crash. Only a scope-bound prerequisite wait may
	// schedule a new judgment. Existing journaled verdicts take priority.
	if m.Status == delivery.MilestoneBlocked {
		if waitingOnMilestones(m) && !prerequisitesReady(r, m) {
			return nil
		}
		if save := pendingVerification(events); save != nil && save.Scope == verificationScope(r, m) {
			_, err := s.savePendingVerification(ctx, c, save)
			return err
		}
		return s.resumeWaitingVerification(ctx, c, events, r, m, a, steps)
	}
	if m.Status == delivery.MilestoneRunning && m.VerificationHold != nil {
		return nil
	}
	if a.End == "cancelled" && m.Status == delivery.MilestoneRunning {
		return fail("검증 실행 취소")
	}
	if save := pendingVerification(events); save != nil && remainingVerificationTodos(steps) == 0 && !verificationStopped(c, events) {
		saved, err := s.savePendingVerification(ctx, c, save)
		if err != nil || saved || m.Status == delivery.MilestonePassed {
			return err
		}
		return fail("저장된 결과와 현재 검증 범위가 다릅니다")
	}
	if m.Status == delivery.MilestonePassed {
		if m.CompletionKind == "agent" && m.VerifiedSHA == r.Deployment.CandidateSHA {
			return s.finalizeVerificationCase(ctx, r, m)
		}
		return nil
	}
	// A dead local owner is positive evidence of interruption even at startup.
	if last.IsZero() || last.After(time.Now()) || ((a.Node == "" || a.End != "") && time.Since(last) < 2*time.Minute) {
		return nil
	}
	if a.Node == "" {
		return fail("이전 검증의 실행 소유 기록이 없어 자동 재개할 수 없습니다")
	}
	if a.Scope != verificationPlan(r, m) || a.Session == "" || a.Session != c.AssignedSession || m.OwnerSeat != c.AssignedSeat || r.Deployment.CandidateSHA == "" {
		return fail("검증 계획 또는 담당 세션 변경")
	}
	if a.Retry >= maxVerificationResumes {
		return fail("검증 자동 재시도 소진")
	}
	if (s.cells == nil && seat.Folder == "") || s.delegates[seat.Delegate] == nil {
		return fail("검증 실행기 사용 불가")
	}
	if a.End == "returned" && remainingVerificationTodos(steps) == 0 && !hasUncheckedItems(m) {
		return fail("실행 종료 후 유효한 검증 결과가 없습니다")
	}
	if _, ok := s.store.(port.ConditionalLedgerStore); !ok {
		return fail("동시 실행 방지를 위한 원장 잠금 미지원")
	}
	prompt := remainingVerificationPrompt(r, m, steps)
	return s.launchVerification(ctx, c, events, r, m, a.Retry+1, prompt, a.Triage, peers.updates...)
}

func hasUncheckedItems(m delivery.TestMilestone) bool {
	for _, item := range m.Checklist {
		if !item.Checked {
			return true
		}
	}
	return false
}

func remainingVerificationPrompt(r delivery.Release, m delivery.TestMilestone, steps []CaseStep) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s (%s)\n", m.Title, m.StageID)
	fmt.Fprintf(&b, "릴리즈 %s 후보 %s 검증을 읽기 전용으로 재개합니다. 기존 근거와 완료 항목을 보존하고 아래 미완료 항목만 수행하세요. 이미 제출한 작업은 반복하지 마세요.\n", r.ReleaseID, r.Deployment.CandidateSHA)
	var writeSteps func([]CaseStep)
	writeSteps = func(items []CaseStep) {
		for _, step := range items {
			if !step.Status.IsTerminal() {
				fmt.Fprintf(&b, "- %s %s\n", step.StepID, step.Title)
			}
			writeSteps(step.Todos)
		}
	}
	writeSteps(steps)
	for _, item := range m.Checklist {
		if !item.Checked {
			fmt.Fprintf(&b, "- %s %s\n", item.ID, verificationLabel(r.Policy, m, item))
		}
	}
	b.WriteString("승인·배포·코드 변경 금지.\n")
	writeVerificationInstructions(&b, r, m)
	return b.String()
}

// Store the release-side notice first. A subsequent scan repairs a crash
// before the inbox write, without creating another verification case.
func (s *Service) blockVerification(ctx context.Context, c *caseflow.Case, events []ledger.Event, r delivery.Release, m delivery.TestMilestone, note string) error {
	s.releaseMu.Lock()
	defer s.releaseMu.Unlock()
	snap, err := s.loadReleaseGlobalSnapshot(ctx)
	if err != nil {
		return err
	}
	current, ok := snap.releases[r.ReleaseID]
	if !ok || !current.State.CanDeploy() || s.GetReleaseArchive(r.ReleaseID, r.Zone, r.Zone).Archived {
		return nil
	}
	for i, ms := range current.TestSchedule {
		if ms.MilestoneID != m.MilestoneID || verificationScope(current, ms) != verificationScope(r, m) {
			continue
		}
		fresh, evs, err := s.LoadCaseWithEvents(ctx, c.ID)
		if err != nil {
			return err
		}
		if verificationHeld(fresh, evs) || len(events) != len(evs) || s.GetCaseArchive(c.ID, c.Zone, c.Zone).Archived {
			return nil
		}
		current.TestSchedule[i].Status = delivery.MilestoneFailed
		current.TestSchedule[i].VerificationRecovery = note
		data, err := json.Marshal(current)
		if err != nil {
			return err
		}
		if err = s.appendGlobalIfSeq(ctx, r.Zone, snap.seqByZone[r.Zone], ledger.Event{Type: ledger.ReleaseTestUpdated, Zone: r.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "verification"}, Data: data}); err != nil {
			return err
		}
		return s.verificationInboxLocked(ctx, c, events, note)
	}
	return nil
}

func (s *Service) verificationInbox(ctx context.Context, c *caseflow.Case, events []ledger.Event, note string) error {
	s.releaseMu.Lock()
	defer s.releaseMu.Unlock()
	return s.verificationInboxLocked(ctx, c, events, note)
}

func (s *Service) verificationInboxLocked(ctx context.Context, c *caseflow.Case, events []ledger.Event, note string) error {
	// Candidate drift itself requires a notice until the owner is replaced.
	releases, err := s.ListReleases(ctx, c.Zone)
	if err != nil {
		return err
	}
	target := c.VerificationTarget
	r := releases[target.ReleaseID]
	if r.WorkspaceID != c.WorkspaceID || !slices.ContainsFunc(r.TestSchedule, func(m delivery.TestMilestone) bool {
		return m.MilestoneID == target.MilestoneID && m.VerificationCaseID == c.ID && (m.VerificationRecovery == note || m.VerificationHold != nil || m.Status == delivery.MilestoneBlocked)
	}) {
		return nil
	}
	id := "dec_verification_" + sha256Hex([]byte(c.ID + note))[:24]
	if _, ok := c.Decisions[id]; ok {
		return nil
	}
	d := caseflow.DecisionItem{
		DecisionID: id, CaseID: c.ID, Zone: c.Zone,
		Kind: caseflow.KindRetriesExhausted, RiskTier: caseflow.RiskLow, BlockingCase: true,
		Headline: c.Goal + " · 검증 재개 확인", BlockingImpact: note, TriedAndEvidence: []string{note},
		Options:        []caseflow.DecisionOption{{OptionID: "retry_autonomous", Label: "기존 검증 재개", ExpectedOutcome: "검증 케이스에서 이어서 점검", Risk: "추가 토큰 소모"}},
		ApproveOptions: []string{"retry_autonomous"}, SystemActions: []string{"defer", "abort_case"},
	}
	if slices.ContainsFunc(CasePeerWork(events), func(p PeerWork) bool { return p.Status == "uncertain" }) {
		d.Options[0].Label = "기존 검증 세션 재개"
		d.Options[0].ExpectedOutcome = "부모 세션에서 기존 이슈·문서·PR과 회신을 대조합니다. 중단한 위임은 자동 재실행하지 않습니다."
		d.Options = append(d.Options, caseflow.DecisionOption{OptionID: "hold", Label: "운영자 인수", ExpectedOutcome: "자동 실행을 보류하고 운영자가 기존 기록을 확인합니다", Risk: "수동 검증 필요"})
	}
	data, err := json.Marshal(d)
	if err != nil {
		return err
	}
	err = s.appendCaseIfSeq(ctx, c.ID, events[len(events)-1].Seq, ledger.Event{CaseID: c.ID, Zone: c.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "verification"}, Type: ledger.DecisionRequested, Data: data})
	if err == nil {
		s.notifyRuntimeChange(c.Zone)
	}
	return err
}
