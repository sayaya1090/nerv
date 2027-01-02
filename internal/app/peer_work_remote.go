package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// ConfigureRemotePeers is called at server startup before accepting assignments.
func (s *Service) ConfigureRemotePeers(peers port.RemotePeers) { s.remotePeers = peers }

// SetRemoteResumeCallback overrides how a case is resumed after an asynchronous
// remote handoff reply arrives (defaults to launching SolveCaseAutonomously).
func (s *Service) SetRemoteResumeCallback(fn func(caseID, seatID, sessionID string)) {
	s.peerMu.Lock()
	s.remoteResumeFn = fn
	s.peerMu.Unlock()
}

func (g *peerGroup) usesAsyncRemote() bool {
	if g == nil || g.svc == nil || g.svc.remotePeers == nil {
		return false
	}
	_, hasSubmit := g.svc.remotePeers.(port.RemoteSubmitter)
	_, hasPoll := g.svc.remotePeers.(port.RemotePoller)
	return hasSubmit && hasPoll
}

// HandleRemoteHandoffReply ingests an asynchronous remote handoff reply (either from
// B->A mTLS callback push or from the non-blocking Poll fallback), updates the case
// ledger idempotently via CAS, and automatically resumes the waiting case.
func (s *Service) HandleRemoteHandoffReply(ctx context.Context, reply port.RemoteReply) (bool, error) {
	caseID := strings.TrimSpace(reply.Parent)
	if caseID == "" || strings.TrimSpace(reply.ID) == "" || strings.TrimSpace(reply.Node) == "" {
		return false, errors.New("incomplete remote reply identity")
	}
	c, err := s.LoadCase(ctx, caseID)
	if err != nil || c == nil {
		return false, fmt.Errorf("load case %s for remote reply: %w", caseID, err)
	}
	if reply.Zone != "" && c.Zone != reply.Zone {
		return false, errors.New("remote reply zone mismatch")
	}
	var updated PeerWork
	changed := false
	for {
		events, err := s.store.ReadCase(ctx, c.ID, 0)
		if err != nil {
			return false, err
		}
		var current *PeerWork
		for _, pw := range CasePeerWork(events) {
			if pw.ID == reply.ID && pw.Node == reply.Node {
				cp := pw
				current = &cp
				break
			}
		}
		if current == nil || current.Status != "remote_pending" {
			return false, nil
		}
		next := *current
		next.Status = "returned"
		next.ResumePending = !c.Aborted && c.State != caseflow.Closed && c.State != caseflow.Verified
		next.Failed = reply.Failed || reply.Status != "returned"
		resText := strings.TrimSpace(reply.Result)
		if resText == "" && next.Failed {
			resText = "Remote handoff: " + reply.Status
		}
		next.Result = s.redactObservabilityText(resText)
		if !next.Failed {
			EvaluatePeerEvidence(&next)
		}
		next.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
		raw, err := json.Marshal(next)
		if err != nil {
			return false, err
		}
		var lastSeq int64
		if len(events) > 0 {
			lastSeq = events[len(events)-1].Seq
		}
		ev := ledger.Event{
			Type:   ledger.PeerWorkUpdated,
			CaseID: c.ID,
			Zone:   c.Zone,
			Actor:  ledger.Actor{Kind: "peer", ID: reply.Node},
			Data:   raw,
		}
		if err := s.appendCaseIfSeq(ctx, c.ID, lastSeq, ev); err != nil {
			if errors.Is(err, port.ErrLedgerSeqConflict) && ctx.Err() == nil {
				continue
			}
			return false, err
		}
		updated = next
		changed = true
		break
	}
	if !changed {
		return false, nil
	}
	obsStatus := OutputStatusCompleted
	excerpt := fmt.Sprintf("원격 핸드오프 회신 수신 (%s/%s): %s", updated.Node, updated.To, updated.Result)
	if updated.Failed {
		obsStatus = OutputStatusFailed
		excerpt = fmt.Sprintf("원격 핸드오프 실패/거절 수신 (%s/%s): %s", updated.Node, updated.To, updated.Result)
	}
	_ = s.RecordCaseAgentOutput(c.Zone, CaseAgentOutputEntry{
		RunID:          updated.ID,
		CaseID:         c.ID,
		TaskID:         updated.Step,
		SeatID:         updated.From,
		SessionID:      updated.FromSession,
		Zone:           c.Zone,
		Mode:           "remote_handoff",
		Status:         obsStatus,
		RequestSummary: fmt.Sprintf("%s/%s: %s", updated.Node, updated.To, updated.Request),
		Excerpt:        excerpt,
	})
	s.notifyRuntimeChange(c.Zone)
	s.resumeCaseAfterRemoteReply(c, updated)
	return true, nil
}

const (
	remoteResumeInitialBackoff = 10 * time.Second
	remoteResumeMaxBackoff     = 5 * time.Minute
	remoteResumeMaxAttempts    = 5
)

type pendingRemoteResume struct {
	caseID      string
	seatID      string
	sessionID   string
	lastErr     string
	failedAt    time.Time
	nextRetryAt time.Time
	attempts    int
	inFlight    bool
}

func (s *Service) remoteResumeNowLocked() time.Time {
	if s.remoteResumeNowFn != nil {
		return s.remoteResumeNowFn()
	}
	return time.Now()
}

func remoteResumeBackoff(attempts int) time.Duration {
	if attempts <= 1 {
		return remoteResumeInitialBackoff
	}
	d := remoteResumeInitialBackoff
	for i := 1; i < attempts; i++ {
		if d >= remoteResumeMaxBackoff/2 {
			return remoteResumeMaxBackoff
		}
		d *= 2
	}
	if d > remoteResumeMaxBackoff {
		return remoteResumeMaxBackoff
	}
	return d
}

func isPermanentRemoteResumeError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrCaseFinalized) ||
		errors.Is(err, zone.ErrInvalidZone) ||
		errors.Is(err, zone.ErrZoneWriteDownDenied) ||
		errors.Is(err, os.ErrNotExist) ||
		errors.Is(err, os.ErrPermission) {
		return true
	}
	msg := strings.ToLower(err.Error())
	for _, needle := range []string{
		"unknown seat",
		"not registered",
		"delegate not configured",
		"no delegate",
		"invalid seat",
		"already verified",
		"already closed",
		"case aborted",
		"zone mismatch",
	} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}

func (s *Service) escalateRemoteResumeFailure(ctx context.Context, caseID, seatID, sessID string, attempts int, cause error, permanent bool) {
	if s.store == nil || strings.TrimSpace(caseID) == "" {
		return
	}
	c, err := s.LoadCase(ctx, caseID)
	if err != nil || c == nil || c.Aborted || c.State == caseflow.Closed || c.State == caseflow.Verified || hasUnresolvedBlockingDecision(c) {
		return
	}
	var reason string
	if permanent {
		reason = fmt.Sprintf("원격 핸드오프 회신 후 자동 재개가 영구 오류로 중단되었습니다 (시도 %d회): %v", attempts, cause)
	} else {
		reason = fmt.Sprintf("원격 핸드오프 회신 후 자동 재개가 최대 재시도 한도(%d회)에 도달해 중단되었습니다: %v", attempts, cause)
	}
	_, _ = s.escalateAutonomousSolveFailure(ctx, c, archetype.Seat{SeatID: seatID}, sessID, 0, reason)
	s.notifyRuntimeChange(c.Zone)
}

func (s *Service) recordFailedRemoteResume(caseID, seatID, sessID string, err error) {
	if err == nil {
		return
	}
	permanent := isPermanentRemoteResumeError(err)

	s.peerMu.Lock()
	if s.pendingRemoteResumes == nil {
		s.pendingRemoteResumes = make(map[string]pendingRemoteResume)
	}
	prev := s.pendingRemoteResumes[caseID]
	attempts := prev.attempts + 1
	if permanent || attempts >= remoteResumeMaxAttempts {
		delete(s.pendingRemoteResumes, caseID)
		s.peerMu.Unlock()
		_ = s.clearRemoteResumePendingInLedger(context.Background(), caseID)
		s.escalateRemoteResumeFailure(context.Background(), caseID, seatID, sessID, attempts, err, permanent)
		return
	}
	now := s.remoteResumeNowLocked()
	backoff := remoteResumeBackoff(attempts)
	s.pendingRemoteResumes[caseID] = pendingRemoteResume{
		caseID:      caseID,
		seatID:      seatID,
		sessionID:   sessID,
		lastErr:     err.Error(),
		failedAt:    now,
		nextRetryAt: now.Add(backoff),
		attempts:    attempts,
		inFlight:    false,
	}
	s.peerMu.Unlock()
}

func (s *Service) clearPendingRemoteResume(caseID string) {
	s.peerMu.Lock()
	defer s.peerMu.Unlock()
	delete(s.pendingRemoteResumes, caseID)
}

func (s *Service) clearRemoteResumePendingInLedger(ctx context.Context, caseID string) error {
	if s.store == nil || strings.TrimSpace(caseID) == "" {
		return nil
	}
	for {
		events, err := s.store.ReadCase(ctx, caseID, 0)
		if err != nil {
			return err
		}
		var pending []PeerWork
		for _, pw := range CasePeerWork(events) {
			if pw.Node != "" && pw.Status == "returned" && pw.ResumePending {
				pending = append(pending, pw)
			}
		}
		if len(pending) == 0 {
			return nil
		}
		var lastSeq int64
		var caseZone zone.Zone
		if len(events) > 0 {
			lastSeq = events[len(events)-1].Seq
			caseZone = events[0].Zone
		}
		pw := pending[0]
		pw.ResumePending = false
		pw.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
		raw, err := json.Marshal(pw)
		if err != nil {
			return err
		}
		ev := ledger.Event{
			Type:   ledger.PeerWorkUpdated,
			CaseID: caseID,
			Zone:   caseZone,
			Actor:  ledger.Actor{Kind: "coordinator", ID: "nerv"},
			Data:   raw,
		}
		if err := s.appendCaseIfSeq(ctx, caseID, lastSeq, ev); err != nil {
			if errors.Is(err, port.ErrLedgerSeqConflict) && ctx.Err() == nil {
				continue
			}
			return err
		}
		if len(pending) == 1 {
			return nil
		}
	}
}

func (s *Service) retryPendingRemoteResumes(ctx context.Context) int {
	if s.store == nil {
		return 0
	}
	candidates := make(map[string]pendingRemoteResume)
	skippedInMem := make(map[string]bool)
	var order []string

	s.peerMu.Lock()
	now := s.remoteResumeNowLocked()
	for cid, ent := range s.pendingRemoteResumes {
		skippedInMem[cid] = true
		if s.remoteResumeInFlight[cid] {
			continue
		}
		if !ent.nextRetryAt.IsZero() && now.Before(ent.nextRetryAt) {
			continue
		}
		candidates[cid] = ent
		order = append(order, cid)
	}
	s.peerMu.Unlock()

	// Recover durable resume_pending handoffs from the case ledger so server restarts
	// never lose post-reply auto-resume retries.
	if caseIDs, err := s.store.ListCases(ctx); err == nil {
		for _, cid := range caseIDs {
			if ctx.Err() != nil {
				break
			}
			if skippedInMem[cid] {
				continue
			}
			s.peerMu.Lock()
			inFlight := s.remoteResumeInFlight[cid]
			s.peerMu.Unlock()
			if inFlight {
				continue
			}
			events, err := s.store.ReadCase(ctx, cid, 0)
			if err != nil {
				continue
			}
			var pendingPW *PeerWork
			for _, pw := range CasePeerWork(events) {
				if pw.Node != "" && pw.Status == "returned" && pw.ResumePending {
					cp := pw
					pendingPW = &cp
				}
			}
			if pendingPW != nil {
				candidates[cid] = pendingRemoteResume{
					caseID:    cid,
					seatID:    pendingPW.From,
					sessionID: pendingPW.FromSession,
				}
				order = append(order, cid)
			}
		}
	}

	retried := 0
	for _, cid := range order {
		if ctx.Err() != nil {
			break
		}
		ent := candidates[cid]
		c, events, err := s.LoadCaseWithEvents(ctx, ent.caseID)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				s.clearPendingRemoteResume(ent.caseID)
			}
			// Transient lookup errors preserve pendingRemoteResumes and ledger resume_pending for the next poll.
			continue
		}
		if c == nil {
			continue
		}
		if c.Aborted || c.State == caseflow.Closed || c.State == caseflow.Verified || hasUnresolvedBlockingDecision(c) {
			s.clearPendingRemoteResume(ent.caseID)
			_ = s.clearRemoteResumePendingInLedger(ctx, ent.caseID)
			continue
		}
		if executionStop(c, events).State != "" {
			continue
		}
		if s.resumeCaseAfterRemoteReply(c, PeerWork{From: ent.seatID, FromSession: ent.sessionID}) {
			retried++
		}
	}
	return retried
}

func (s *Service) resumeCaseAfterRemoteReply(c *caseflow.Case, pw PeerWork) bool {
	if c == nil {
		return false
	}
	if s.store != nil {
		fresh, log, e := s.LoadCaseWithEvents(context.Background(), c.ID)
		if e != nil || fresh.ExecutionGeneration != c.ExecutionGeneration || fresh.Interrupted || operatorHold(fresh, log) != "" {
			return false
		}
	}
	// Keep the remote observation on its original case without reviving a replaced owner.
	err := s.checkConsultationTarget(context.Background(), c, false)
	if err != nil && !errors.Is(err, ErrVerificationMilestoneScopeDenied) {
		return false
	}
	if err != nil || c.Aborted || c.State == caseflow.Closed || c.State == caseflow.Verified {
		s.clearPendingRemoteResume(c.ID)
		_ = s.clearRemoteResumePendingInLedger(context.Background(), c.ID)
		return false
	}
	seatID := strings.TrimSpace(pw.From)
	if seatID == "" {
		seatID = strings.TrimSpace(c.AssignedSeat)
	}
	sessID := strings.TrimSpace(pw.FromSession)
	if sessID == "" {
		sessID = strings.TrimSpace(c.AssignedSession)
	}
	caseID := c.ID
	caseZone := c.Zone

	s.peerMu.Lock()
	if s.remoteResumeInFlight[caseID] {
		s.peerMu.Unlock()
		return false
	}
	cb := s.remoteResumeFn
	if cb == nil && (seatID == "" || len(s.delegates) == 0) {
		s.peerMu.Unlock()
		return false
	}
	if s.remoteResumeInFlight == nil {
		s.remoteResumeInFlight = make(map[string]bool)
	}
	// Keep pendingRemoteResumes[caseID] intact while in-flight so retry failures preserve prev.attempts.
	s.remoteResumeInFlight[caseID] = true
	prevAttempts := s.pendingRemoteResumes[caseID].attempts
	s.peerMu.Unlock()

	if cb != nil {
		defer func() {
			s.peerMu.Lock()
			delete(s.remoteResumeInFlight, caseID)
			s.peerMu.Unlock()
		}()
		cb(caseID, seatID, sessID)
		s.peerMu.Lock()
		cur, stillPending := s.pendingRemoteResumes[caseID]
		failedDuringCallback := stillPending && cur.attempts > prevAttempts
		if !failedDuringCallback {
			delete(s.pendingRemoteResumes, caseID)
		}
		s.peerMu.Unlock()
		if !failedDuringCallback {
			_ = s.clearRemoteResumePendingInLedger(context.Background(), caseID)
		}
		return true
	}

	go func() {
		defer func() {
			s.peerMu.Lock()
			delete(s.remoteResumeInFlight, caseID)
			s.peerMu.Unlock()
		}()
		runCtx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		if _, err := s.SolveCaseAutonomously(runCtx, AutonomousSolveRequest{
			CaseID:    caseID,
			SeatID:    seatID,
			SessionID: sessID,
		}); err != nil {
			log.Printf("warn: auto-resume case %s after remote handoff reply failed: %v", caseID, err)
			s.recordFailedRemoteResume(caseID, seatID, sessID, err)
			_ = s.RecordCaseAgentOutput(caseZone, CaseAgentOutputEntry{
				CaseID:         caseID,
				TaskID:         "remote_handoff_resume",
				SeatID:         seatID,
				SessionID:      sessID,
				Zone:           caseZone,
				Mode:           "remote_handoff",
				Status:         "failed",
				RuntimeError:   err.Error(),
				RequestSummary: "원격 핸드오프 회신 후 자동 재개 실패 (백오프 후 재시도 또는 수신함 전환)",
				Excerpt:        err.Error(),
			})
			s.notifyRuntimeChange(caseZone)
			return
		}
		s.clearPendingRemoteResume(caseID)
		_ = s.clearRemoteResumePendingInLedger(context.Background(), caseID)
	}()
	return true
}

// PollPendingRemoteHandoffs performs a lightweight, lock-free scan of cases with
// remote_pending handoffs and checks their status via RemotePoller.Poll as a
// fallback when inbound mTLS callback Push cannot reach this node (e.g. behind NAT).
// It also retries any parent cases whose previous post-reply auto-resume failed.
func (s *Service) PollPendingRemoteHandoffs(ctx context.Context) int {
	resumed := s.retryPendingRemoteResumes(ctx)
	poller, ok := s.remotePeers.(port.RemotePoller)
	if !ok || s.store == nil {
		return resumed
	}
	caseIDs, err := s.store.ListCases(ctx)
	if err != nil {
		return resumed
	}
	now := time.Now()
	for _, cid := range caseIDs {
		if ctx.Err() != nil {
			break
		}
		events, err := s.store.ReadCase(ctx, cid, 0)
		if err != nil {
			continue
		}
		var pendingRemotes []PeerWork
		for _, pw := range CasePeerWork(events) {
			if pw.Status == "remote_pending" && pw.Node != "" {
				pendingRemotes = append(pendingRemotes, pw)
			}
		}
		if len(pendingRemotes) == 0 {
			continue
		}
		c, err := s.LoadCase(ctx, cid)
		if err != nil || c == nil || c.Aborted || c.State == caseflow.Closed || c.State == caseflow.Verified {
			continue
		}
		for _, pw := range pendingRemotes {
			deadline, _ := time.Parse(time.RFC3339Nano, pw.Expires)
			if !deadline.IsZero() && now.After(deadline) {
				if applied, _ := s.HandleRemoteHandoffReply(ctx, port.RemoteReply{
					Node:    pw.Node,
					ID:      pw.ID,
					Parent:  c.ID,
					Seat:    pw.To,
					Project: pw.Repo,
					Zone:    c.Zone,
					Status:  "expired",
					Result:  "Remote handoff: expired",
					Failed:  true,
				}); applied {
					resumed++
				}
				continue
			}
			task := port.RemoteRequest{
				Fingerprint: pw.RemoteFingerprint,
				ID:          pw.ID,
				Parent:      c.ID,
				Seat:        pw.To,
				Zone:        c.Zone,
				Project:     pw.Repo,
				Request:     pw.Request,
				Expected:    pw.Expected,
				Expires:     deadline,
			}
			reply, done, pErr := poller.Poll(ctx, pw.Node, task)
			if pErr == nil && done {
				if applied, _ := s.HandleRemoteHandoffReply(ctx, reply); applied {
					resumed++
				}
			}
		}
	}
	return resumed
}

func (g *peerGroup) launchRemote(p PeerWork) {
	g.pending++
	g.wg.Add(1)
	go func() {
		defer g.wg.Done()
		deadline, err := time.Parse(time.RFC3339Nano, p.Expires)
		if err == nil && g.svc.remotePeers != nil && slices.Contains(g.remoteScopeKeys(), p.Repo) {
			task := port.RemoteRequest{Fingerprint: p.RemoteFingerprint, ID: p.ID, Parent: g.c.ID, Seat: p.To, Zone: g.c.Zone, Project: p.Repo, Request: p.Request, Expected: p.Expected, Expires: deadline}
			p.Result, p.Failed, err = g.svc.remotePeers.Collect(g.ctx, p.Node, task)
		} else {
			err = errors.New("remote route unavailable")
		}
		if g.ctx.Err() != nil {
			return
		}
		if err != nil {
			p.Result = err.Error()
			p.Failed = true
		}
		p.Status = "returned"
		p.Result = g.svc.redactObservabilityText(p.Result)
		if !p.Failed {
			EvaluatePeerEvidence(&p)
		}
		if p.Failed {
			g.recordRemoteObservability(p, "failed", fmt.Sprintf("원격 핸드오프 실패 (%s/%s): %s", p.Node, p.To, p.Result))
		} else {
			g.recordRemoteObservability(p, "completed", fmt.Sprintf("원격 핸드오프 결과 수신 (%s/%s): %s", p.Node, p.To, p.Result))
		}
		saved, _, err := g.record(g.ctx, p, "remote_pending")
		select {
		case g.results <- peerResult{saved, err}:
		case <-g.ctx.Done():
		}
	}()
}

type remotePeerWorkResponse struct {
	PeerWork
	Accepted         bool   `json:"accepted"`
	RemoteStatus     string `json:"remote_status"`
	ApprovalRequired bool   `json:"approval_required"`
	Project          string `json:"project,omitempty"`
	ResolvedFrom     string `json:"resolved_from,omitempty"`
	NextAction       string `json:"next_action"`
}

func buildRemotePeerWorkResponse(p PeerWork, remoteStatus, resolvedFrom string) remotePeerWorkResponse {
	if strings.TrimSpace(remoteStatus) == "" {
		remoteStatus = "pending"
	}
	nextAction := "원격 노드에 정상 접수되었습니다(원격 수신함 승인 대기). 이 케이스에서 지금 독립적으로 처리할 수 있는 남은 작업이 있다면 먼저 마저 수행한 뒤 턴을 종료하세요. 턴이 끝나면 케이스가 대기 상태로 전환되고 좌석 락이 반납되며, 원격 회신이 도착하면 자동으로 재개됩니다."
	if p.Status == "returned" {
		if p.Failed {
			nextAction = "원격 요청이 실패했습니다. 실패 원인을 확인하고 필요 시 같은 key로 재시도하세요."
		} else {
			nextAction = "원격 노드가 즉시 결과를 반환했습니다. 결과 내용을 반영해 작업을 마무리하세요."
		}
	}
	return remotePeerWorkResponse{
		PeerWork:         p,
		Accepted:         !p.Failed,
		RemoteStatus:     remoteStatus,
		ApprovalRequired: true,
		Project:          p.Repo,
		ResolvedFrom:     resolvedFrom,
		NextAction:       nextAction,
	}
}

func (g *peerGroup) recordRemoteObservability(p PeerWork, status OutputStatus, excerpt string) {
	if g == nil || g.svc == nil || g.c == nil {
		return
	}
	_ = g.svc.RecordCaseAgentOutput(g.c.Zone, CaseAgentOutputEntry{
		RunID:          p.ID,
		CaseID:         g.c.ID,
		TaskID:         p.Step,
		SeatID:         g.owner.SeatID,
		SessionID:      g.session,
		Zone:           g.c.Zone,
		Mode:           "remote_handoff",
		Status:         status,
		RequestSummary: fmt.Sprintf("%s/%s: %s", p.Node, p.To, p.Request),
		Excerpt:        g.svc.redactObservabilityText(excerpt),
	})
}

type remoteSeatCandidate struct {
	port.RemoteSeat
	Scope string
}

func (g *peerGroup) collectRemoteCandidates() []remoteSeatCandidate {
	remote := g.svc.remotePeers
	if remote == nil {
		return nil
	}
	var out []remoteSeatCandidate
	seen := map[string]bool{}
	for _, scopeKey := range g.remoteScopeKeys() {
		for _, st := range remote.RemoteSeats(g.c.Zone, scopeKey) {
			k := st.Node + "\x00" + st.Seat
			if seen[k] {
				continue
			}
			seen[k] = true
			out = append(out, remoteSeatCandidate{RemoteSeat: st, Scope: scopeKey})
		}
	}
	return out
}

func normalizePeerWorkKey(rawKey, node, seat, req string) string {
	clean := strings.TrimSpace(rawKey)
	if clean != "" && validSessionIDPattern.MatchString(clean) {
		return clean
	}
	var b strings.Builder
	lastDash := false
	stripped := false
	for _, r := range clean {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-':
			b.WriteRune(r)
			lastDash = false
		default:
			stripped = true
			if b.Len() > 0 && !lastDash {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	slug := strings.Trim(b.String(), "-._")
	seed := clean
	if seed == "" {
		seed = strings.Join([]string{node, seat, req}, "\x00")
	}
	sum := fmt.Sprintf("%x", sha256.Sum256([]byte(seed)))
	if slug == "" {
		return "req-" + sum[:8]
	}
	if len(slug) > 40 {
		slug = strings.TrimRight(slug[:40], "-._")
	}
	if stripped {
		slug = slug + "-" + sum[:6]
	}
	if !validSessionIDPattern.MatchString(slug) {
		return "req-" + sum[:8]
	}
	return slug
}

var peerQueryAliases = map[string][]string{
	"스테이징":       {"staging", "stage"},
	"staging":    {"스테이징", "stage"},
	"stage":      {"staging", "스테이징"},
	"검증":         {"verify", "verification", "qa", "test"},
	"verify":     {"검증", "verification", "qa"},
	"qa":         {"검증", "verify", "test", "quality"},
	"운영":         {"prod", "production"},
	"프로덕션":       {"prod", "production"},
	"prod":       {"production", "운영", "프로덕션"},
	"production": {"prod", "운영", "프로덕션"},
	"배포":         {"deploy", "deployment", "release"},
	"deploy":     {"배포", "deployment", "release"},
	"보안":         {"security", "sec"},
	"security":   {"보안", "sec"},
}

var peerQueryStopWords = map[string]bool{
	"agent": true, "에이전트": true, "seat": true, "좌석": true,
	"담당": true, "원격": true, "remote": true, "node": true, "노드": true, "peer": true,
}

func tokenizePeerQuery(q string) []string {
	raw := strings.FieldsFunc(strings.ToLower(strings.TrimSpace(q)), func(r rune) bool {
		switch r {
		case ' ', '\t', '\n', '\r', '-', '_', '/', ',', ':', '(', ')', '[', ']', '.', '·':
			return true
		default:
			return false
		}
	})
	var meaningful []string
	for _, tok := range raw {
		if tok == "" {
			continue
		}
		if !peerQueryStopWords[tok] {
			meaningful = append(meaningful, tok)
		}
	}
	if len(meaningful) > 0 {
		return meaningful
	}
	return raw
}

func scoreRemotePeerCandidate(c remoteSeatCandidate, query string) int {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return 0
	}
	seatL := strings.ToLower(c.Seat)
	envL := strings.ToLower(c.Environment)
	roleL := strings.ToLower(c.Role)
	nodeL := strings.ToLower(c.Node)

	score := 0
	if seatL == q {
		score += 30
	}
	if envL != "" && envL == q {
		score += 12
	}
	if strings.Contains(seatL, q) {
		score += 8
	}
	if envL != "" && strings.Contains(envL, q) {
		score += 7
	}
	if roleL != "" && strings.Contains(roleL, q) {
		score += 6
	}
	if strings.Contains(nodeL, q) {
		score += 4
	}
	for _, tok := range tokenizePeerQuery(q) {
		variants := append([]string{tok}, peerQueryAliases[tok]...)
		matchedTok := false
		for _, v := range variants {
			switch {
			case envL != "" && (envL == v || strings.Contains(envL, v)):
				score += 5
				matchedTok = true
			case strings.Contains(seatL, v):
				score += 5
				matchedTok = true
			case roleL != "" && strings.Contains(roleL, v):
				score += 4
				matchedTok = true
			case strings.Contains(nodeL, v):
				score += 3
				matchedTok = true
			}
			if matchedTok {
				break
			}
		}
	}
	return score
}

func resolveRemotePeerCandidate(candidates []remoteSeatCandidate, nodeHint, seatQuery string) (remoteSeatCandidate, string, []remoteSeatCandidate) {
	filtered := candidates
	if nodeHint != "" {
		filtered = nil
		for _, c := range candidates {
			if strings.EqualFold(c.Node, nodeHint) {
				filtered = append(filtered, c)
			}
		}
	}
	if len(filtered) == 0 {
		return remoteSeatCandidate{}, "", nil
	}
	// 1. Exact seat match (case-sensitive first, then case-insensitive).
	var exact []remoteSeatCandidate
	for _, c := range filtered {
		if c.Seat == seatQuery {
			exact = append(exact, c)
		}
	}
	if len(exact) == 0 {
		for _, c := range filtered {
			if strings.EqualFold(c.Seat, seatQuery) {
				exact = append(exact, c)
			}
		}
	}
	if len(exact) == 1 {
		resFrom := ""
		if nodeHint == "" {
			resFrom = "auto_node:" + exact[0].Node
		} else if exact[0].Seat != seatQuery {
			resFrom = fmt.Sprintf("case_match(%q->%s)", seatQuery, exact[0].Seat)
		}
		return exact[0], resFrom, nil
	}
	if len(exact) > 1 {
		return remoteSeatCandidate{}, "", exact
	}
	// 2. Fuzzy R&R / environment / seat / node token match.
	bestScore := 0
	var best []remoteSeatCandidate
	for _, c := range filtered {
		sc := scoreRemotePeerCandidate(c, seatQuery)
		if sc <= 0 {
			continue
		}
		if sc > bestScore {
			bestScore = sc
			best = []remoteSeatCandidate{c}
		} else if sc == bestScore {
			best = append(best, c)
		}
	}
	if len(best) == 1 {
		return best[0], fmt.Sprintf("rr_match(%q->%s/%s)", seatQuery, best[0].Node, best[0].Seat), nil
	}
	if len(best) > 1 {
		return remoteSeatCandidate{}, "", best
	}
	return remoteSeatCandidate{}, "", filtered
}

func formatPeerCandidatesHint(localPeers []string, remotes []remoteSeatCandidate) string {
	var parts []string
	if len(localPeers) > 0 {
		parts = append(parts, "로컬 에이전트: ["+strings.Join(localPeers, ", ")+"]")
	}
	if len(remotes) > 0 {
		var rList []string
		for _, r := range remotes {
			meta := fmt.Sprintf("node=%s, seat=%s", r.Node, r.Seat)
			if r.Environment != "" {
				meta += ", env=" + r.Environment
			}
			if r.Role != "" {
				meta += ", R&R=" + r.Role
			}
			rList = append(rList, "{"+meta+"}")
		}
		parts = append(parts, "원격 에이전트: ["+strings.Join(rList, "; ")+"]")
	}
	if len(parts) == 0 {
		return "현재 스코프에서 호출 가능한 동료/원격 에이전트가 없습니다. list_peers로 상태를 확인하세요."
	}
	return "가용 후보 — " + strings.Join(parts, " | ")
}

func (g *peerGroup) remoteScopeKeys() []string {
	var keys []string
	addKey := func(k string) {
		clean := strings.TrimSpace(k)
		if clean != "" && !slices.Contains(keys, clean) {
			keys = append(keys, clean)
		}
	}
	if wsID := strings.TrimSpace(g.c.WorkspaceID); wsID != "" {
		ws, ok := g.svc.Workspace(wsID)
		if !ok {
			return nil
		}
		repoAllowed := g.owner.RepoID != "" && slices.Contains(ws.Repositories, g.owner.RepoID)
		seatAllowed := slices.Contains(ws.Seats, g.owner.SeatID)
		if repoAllowed {
			addKey(g.owner.RepoID)
		}
		if seatAllowed || repoAllowed {
			addKey(ws.ID)
		}
		return keys
	}
	if g.owner.RepoID != "" {
		addKey(g.owner.RepoID)
	}
	for _, ws := range g.svc.Workspaces() {
		if slices.Contains(ws.Seats, g.owner.SeatID) {
			addKey(ws.ID)
		}
	}
	return keys
}

const (
	maxPeerObservedEvidenceBytes = 3584
	maxPeerObservedToolCalls     = 20
	maxPeerObservedToolLineBytes = 180
	maxPeerObservedDiffStatBytes = 1200
)

const standardPeerReplyTemplate = `[표준 회신 형식]
최종 답변은 아래 4개 섹션으로 작성하세요(해당 없는 항목은 '해당 없음'으로 간략 표기):
### 결론 (Conclusion)
- 최종 상태 (완료 / 부분 완료 / 차단) 및 핵심 요약
### 변경·산출물 (Changes)
- 수정 파일·커밋·산출물 경로
### 검증 증빙 (Evidence)
- 실행한 명령어 및 핵심 출력 원문 발췌 (요약이 아닌 실제 PASS/FAIL·수치·오류 줄). 한 줄 JSON {"command":"...","output":"...","exit_code":0} 형식도 지원합니다.
### 제약·미검증 사항 (Limitations)
- 미실행 검증이나 환경 제약`

// BuildPeerHandoffPrompt constructs the delegation prompt for the receiving peer agent.
// Consult-only requests remain lightweight; all other requests include the 4-section evidence template.
func BuildPeerHandoffPrompt(childCaseID, parentCaseID string, p PeerWork) string {
	header := fmt.Sprintf("케이스 %s - %s의 협업 요청 (원래 케이스 %s)\n%s\n\n기대 결과\n%s",
		childCaseID, p.From, parentCaseID, p.Request, p.Expected)
	if strings.EqualFold(strings.TrimSpace(p.Kind), "consult") && !p.EvidenceRequired {
		return header + "\n\n최종 답변에 결과를 작성하세요. NERV가 요청자의 원래 세션에 전달합니다."
	}
	return header + "\n\n" + standardPeerReplyTemplate + "\n\n최종 답변에 결과를 작성하세요. NERV가 요청자의 원래 세션에 전달합니다."
}

// BuildPeerObservedEvidence extracts a bounded, secret-redacted objective execution summary
// (tool calls, diff stat, key output lines, and child case reference) from a peer run.
func BuildPeerObservedEvidence(childCase, baseRev, commitSHA, diffStat, rawStream string, redact func(string) string) *PeerObservedEvidence {
	if redact == nil {
		redact = func(s string) string { return s }
	}
	obs := &PeerObservedEvidence{
		ChildCase:    strings.TrimSpace(childCase),
		BaseRevision: strings.TrimSpace(baseRev),
		CommitSHA:    strings.TrimSpace(commitSHA),
	}
	if ds := strings.TrimSpace(redact(diffStat)); ds != "" {
		if len(ds) > maxPeerObservedDiffStatBytes {
			ds = trimUTF8Head(ds, maxPeerObservedDiffStatBytes) + "\n...(truncated)"
			obs.Truncated = true
		}
		obs.DiffStat = ds
	}

	var toolCalls []string
	var keyLines []string
	var tailLines []string
	seenTools := make(map[string]bool)
	for _, rawLine := range strings.Split(strings.ReplaceAll(rawStream, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(redact(rawLine))
		if line == "" {
			continue
		}
		// Skip internal todo JSON snapshots from output evidence.
		if strings.HasPrefix(line, `{"todos":`) || strings.HasPrefix(line, `{"plan":`) {
			continue
		}
		if strings.HasPrefix(line, "[tool] ") || strings.HasPrefix(line, "[subagent:") {
			entry := trimUTF8Head(line, maxPeerObservedToolLineBytes)
			if len(entry) < len(line) {
				obs.Truncated = true
			}
			if !seenTools[entry] {
				if len(toolCalls) < maxPeerObservedToolCalls {
					seenTools[entry] = true
					toolCalls = append(toolCalls, entry)
				} else {
					obs.Truncated = true
				}
			}
			continue
		}
		if strings.HasPrefix(line, "[thinking] ") {
			continue
		}
		low := strings.ToLower(line)
		if strings.Contains(low, "pass") || strings.Contains(low, "fail") ||
			strings.HasPrefix(low, "ok ") || strings.HasPrefix(low, "ok\t") ||
			strings.Contains(low, "error") || strings.Contains(low, "exit ") ||
			strings.Contains(low, "assert") {
			keyLines = append(keyLines, trimUTF8Head(line, 240))
		}
		tailLines = append(tailLines, trimUTF8Head(line, 240))
		if len(tailLines) > 12 {
			tailLines = tailLines[len(tailLines)-12:]
		}
	}
	obs.ToolCalls = toolCalls

	var sampleLines []string
	if len(keyLines) > 0 {
		if len(keyLines) > 12 {
			keyLines = keyLines[len(keyLines)-12:]
			obs.Truncated = true
		}
		sampleLines = keyLines
	} else if len(tailLines) > 0 {
		sampleLines = tailLines
	}
	if len(sampleLines) > 0 {
		obs.OutputSample = strings.Join(sampleLines, "\n")
	}

	// Enforce overall serialized JSON size cap (<= maxPeerObservedEvidenceBytes).
	for {
		encoded, err := json.Marshal(obs)
		if err != nil || len(encoded) <= maxPeerObservedEvidenceBytes {
			break
		}
		obs.Truncated = true
		if len(obs.OutputSample) > 256 {
			obs.OutputSample = trimUTF8Head(obs.OutputSample, len(obs.OutputSample)/2) + "\n...(truncated)"
			continue
		}
		if obs.OutputSample != "" {
			obs.OutputSample = ""
			continue
		}
		if len(obs.DiffStat) > 256 {
			obs.DiffStat = trimUTF8Head(obs.DiffStat, len(obs.DiffStat)/2) + "\n...(truncated)"
			continue
		}
		if len(obs.ToolCalls) > 4 {
			obs.ToolCalls = obs.ToolCalls[:len(obs.ToolCalls)/2]
			continue
		}
		break
	}

	if obs.ChildCase == "" && obs.BaseRevision == "" && obs.CommitSHA == "" &&
		obs.DiffStat == "" && len(obs.ToolCalls) == 0 && obs.OutputSample == "" {
		return nil
	}
	return obs
}

func peerRequiresEvidence(p PeerWork) bool {
	if p.EvidenceRequired {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(p.Kind)) {
	case "verify", "implement":
		return true
	default:
		return false
	}
}

// Match diagnostic output independently of the translated report heading.
var peerDiagnostic = regexp.MustCompile(`(?i)(?:^|[[:space:]])(?:--- )?(?:PASS|FAIL|FAILED|PASSED|ERROR|ok)(?:[[:space:]:]|$)|(?:exit(?: code)?[ =:]+[0-9]+)|(?:[0-9]+ (?:passed|failed|tests))`)

func peerValue(s string) bool {
	s = strings.Trim(strings.TrimSpace(s), " -*#`.:")
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "none", "null", "n/a", "해당 없음", "없음", "なし", "无", "aucun", "ninguno", "[]", "{}":
		return false
	}
	return true
}

type peerExecution struct {
	Command, Output string
	ExitCode        *int `json:"exit_code"`
}

func (e peerExecution) substantive() bool {
	return peerValue(e.Command) && (peerValue(e.Output) || e.ExitCode != nil)
}
func hasPeerEvidenceSection(result string) bool {
	if strings.HasPrefix(strings.TrimSpace(result), "{") {
		var evidence struct {
			peerExecution
			Evidence []peerExecution `json:"evidence"`
		}
		if json.Unmarshal([]byte(result), &evidence) == nil {
			return evidence.substantive() || slices.ContainsFunc(evidence.Evidence, peerExecution.substantive)
		}
	}

	for _, raw := range strings.Split(result, "\n") {
		line := strings.TrimSpace(raw)
		var entry peerExecution
		if strings.HasPrefix(line, "{") {
			if json.Unmarshal([]byte(line), &entry) == nil && entry.substantive() {
				return true
			}
			continue
		}
		if strings.HasPrefix(line, "#") || strings.HasPrefix(line, "**") {
			continue
		}
		if len(strings.Fields(line)) > 1 && peerDiagnostic.MatchString(strings.ReplaceAll(line, "`", " ")) {
			return true
		}
	}
	return false
}

func hasObservedExecutionEvidence(obs *PeerObservedEvidence) bool {
	return obs != nil && (slices.ContainsFunc(obs.ToolCalls, peerValue) || peerValue(obs.DiffStat) || peerValue(obs.CommitSHA) || hasPeerEvidenceSection(obs.OutputSample))
}

// EvaluatePeerEvidence checks whether a completed handoff that requires verification evidence
// includes either a substantive Evidence section or NERV-observed execution artifacts.
func EvaluatePeerEvidence(p *PeerWork) {
	if p == nil || p.Failed || !peerRequiresEvidence(*p) {
		if p != nil {
			p.EvidenceMissing = false
			p.EvidenceWarning = ""
		}
		return
	}
	if hasPeerEvidenceSection(p.Result) || hasObservedExecutionEvidence(p.Observed) {
		p.EvidenceMissing = false
		p.EvidenceWarning = ""
		return
	}
	p.EvidenceMissing = true
	reasonKind := firstNonEmptyStr(strings.TrimSpace(p.Kind), "evidence_required")
	p.EvidenceWarning = fmt.Sprintf("요청 유형(%s)에 대한 검증 결과 및 NERV 관측 실행이력이 비어 있습니다. 필요 시 구체적 실행 증빙을 보완 요청하세요.", reasonKind)
}
