package web

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"
)

type caseExecutionKind uint8

const (
	caseIdle caseExecutionKind = iota
	caseManualExecution
	caseAutonomousSolve
)

type queuedCaseSolve struct {
	c         *caseflow.Case
	req       app.AutonomousSolveRequest
	seatKey   string
	requestID string
}

func (s *Server) startAutoInvestigationIfIdle(caseID string) (string, bool) {
	return s.startAutoInvestigationWithTarget(caseID, "", "")
}

func (s *Server) startAutoInvestigationWithTarget(caseID, targetSeat, targetSession string) (string, bool) {
	if s.svc == nil || !s.svc.HasInvestigationEngine() || s.bgCtx == nil || s.bgCtx.Err() != nil {
		return "", false
	}
	c, events, err := s.svc.LoadCaseWithEvents(s.bgCtx, caseID)
	if err != nil || c == nil || (c.State != caseflow.Investigating && c.State != caseflow.Coordinating) || s.svc.CaseRetryBlocker(s.bgCtx, c, events) != "" {
		return "", false
	}
	if err := s.svc.WaitForDependencies(s.bgCtx, c); err != nil {
		return "", false
	}
	seatID := strings.TrimSpace(targetSeat)
	if seatID == "" {
		seatID = strings.TrimSpace(c.AssignedSeat)
	}
	sessID := strings.TrimSpace(targetSession)
	if seatID == "" {
		recSeat, recSess, rErr := s.svc.RecommendSeatForCase(s.bgCtx, c)
		if rErr != nil || recSeat == "" {
			return "", false
		}
		seatID = recSeat
		if sessID == "" {
			sessID = recSess
		}
	} else if sessID == "" && seatID == strings.TrimSpace(c.AssignedSeat) {
		sessID = strings.TrimSpace(c.AssignedSession)
	}
	_, _, _, accepted := s.enqueueOrDispatchSolve(c, app.AutonomousSolveRequest{CaseID: c.ID, SeatID: seatID, SessionID: sessID})
	return seatID, accepted
}

func (s *Server) activeSeatSet() map[string]bool {
	busy := make(map[string]bool)
	if s.svc == nil {
		return busy
	}
	for _, ar := range s.svc.ListActiveRuns(zone.Secure) {
		// Standalone dock consultations (CaseID == "") do not drain seatQueues and must not block case dispatch.
		if strings.TrimSpace(ar.CaseID) == "" {
			continue
		}
		if id := strings.TrimSpace(ar.SeatID); id != "" {
			busy[id] = true
		}
	}
	return busy
}

// ResumeShutdownPausedCases automatically re-enqueues cases that were cleanly paused by
// server shutdown (app.ShutdownPauseReason) so restarts do not strand active work.
func (s *Server) ResumeShutdownPausedCases(ctx context.Context) int {
	if s.svc == nil {
		return 0
	}
	s.ResumeConsultations(ctx)
	paused, err := s.svc.ListShutdownPausedCases(ctx)
	if err != nil || len(paused) == 0 {
		return 0
	}
	resumed := 0
	for _, c := range paused {
		if c.BackMerge != nil {
			if res, err := s.svc.ResumeBackMerge(ctx, c.ID); err == nil && res.Attempted {
				resumed++
			}
			continue
		}
		if _, _, _, ok := s.enqueueOrDispatchSolve(c, app.AutonomousSolveRequest{
			Dispatch:  app.CaseDispatch{Source: "shutdown_resume"},
			CaseID:    c.ID,
			SeatID:    c.AssignedSeat,
			SessionID: c.AssignedSession,
		}); ok {
			resumed++
		}
	}
	if resumed > 0 {
		log.Printf("auto-resumed %d shutdown-paused case(s)", resumed)
	}
	return resumed
}

func (s *Server) resolveSolveSeatKey(c *caseflow.Case, req app.AutonomousSolveRequest) string {
	if id := strings.TrimSpace(req.SeatID); id != "" {
		return id
	}
	if c != nil {
		if id := strings.TrimSpace(c.AssignedSeat); id != "" {
			return id
		}
	}
	return ""
}

func (s *Server) enqueueOrDispatchSolve(c *caseflow.Case, req app.AutonomousSolveRequest) (requestID string, queued bool, queuePos int, accepted bool) {
	if s.svc != nil && s.bgCtx != nil && s.svc.WaitForDependencies(s.bgCtx, c) != nil {
		return "", false, 0, false
	}
	seatKey := s.resolveSolveSeatKey(c, req)
	activeSeats := s.activeSeatSet()
	s.caseExecMu.Lock()
	if s.bgCtx != nil && s.bgCtx.Err() != nil {
		s.caseExecMu.Unlock()
		return "", false, 0, false
	}
	if s.caseRunning[c.ID] != caseIdle || s.caseQueued[c.ID] != "" {
		s.caseExecMu.Unlock()
		return "", false, 0, false
	}
	requestID = rand.Text()
	position := len(s.seatQueues[seatKey])
	if req.Dispatch.Priority {
		position = 0
		for _, q := range s.seatQueues[seatKey] {
			if !q.req.Dispatch.Priority {
				break
			}
			position++
		}
	}
	busy := seatKey != "" && (s.seatRunning[seatKey] != "" || activeSeats[seatKey])
	if s.svc != nil && s.bgCtx != nil && seatKey != "" && (seatKey != strings.TrimSpace(c.AssignedSeat) || (strings.TrimSpace(req.SessionID) != "" && strings.TrimSpace(req.SessionID) != strings.TrimSpace(c.AssignedSession))) {
		if reassigned, rErr := s.svc.ReassignCase(s.bgCtx, app.ReassignCaseRequest{
			CaseID:       c.ID,
			SeatID:       seatKey,
			SessionID:    strings.TrimSpace(req.SessionID),
			Reason:       "dispatch",
			AllowSpecial: true,
		}); rErr == nil {
			c.AssignedSeat = reassigned.AssignedSeat
			c.AssignedSession = reassigned.AssignedSession
			c.ExecutionGeneration = reassigned.ExecutionGeneration
		} else if !errors.Is(rErr, app.ErrCaseFinalized) {
			log.Printf("persist case assignee on dispatch %s -> %s: %v", c.ID, seatKey, rErr)
		}
	}
	if s.svc != nil && s.bgCtx != nil && c.ParentCase == "" && c.VerificationTarget == nil && c.Repair == nil && c.BackMerge == nil && (c.State == caseflow.Investigating || c.State == caseflow.Coordinating) {
		d := &req.Dispatch
		d.Request = requestID
		d.Seat = seatKey
		d.Phase = "accepted"
		if busy {
			d.Phase = "queued"
			d.Position = position + 1
		}
		if d.Source == "" {
			d.Source = "assignment"
		}
		if req.OperatorResume {
			d.Source = "manual"
		}
		if err := s.svc.RecordDispatch(s.bgCtx, c, *d); err != nil {
			s.caseExecMu.Unlock()
			log.Printf("record case dispatch %s: %v", c.ID, err)
			return "", false, 0, false
		}
	}
	if busy {
		item := &queuedCaseSolve{c: c, req: req, seatKey: seatKey, requestID: requestID}
		s.seatQueues[seatKey] = slices.Insert(s.seatQueues[seatKey], position, item)
		s.caseQueued[c.ID] = seatKey
		queuePos = position + 1
		wasSeatRunning := s.seatRunning[seatKey] != ""
		s.caseExecMu.Unlock()
		// Close the TOCTOU window where an active run on seatKey finished and ran
		// drainIdleSeatQueues() between activeSeatSet() and our append under caseExecMu.
		if !wasSeatRunning && !s.activeSeatSet()[seatKey] {
			s.drainIdleSeatQueues()
		}
		return requestID, true, queuePos, true
	}
	s.bgWG.Add(1)
	s.caseRunning[c.ID] = caseAutonomousSolve
	if seatKey != "" {
		s.seatRunning[seatKey] = c.ID
	}
	s.caseExecMu.Unlock()
	s.launchSolveGoroutine(c, req, seatKey, requestID, false)
	return requestID, false, 0, true
}

func (s *Server) launchSolveGoroutine(c *caseflow.Case, req app.AutonomousSolveRequest, seatKey, requestID string, fromQueue bool) {
	go func() {
		defer s.bgWG.Done()
		defer s.finishSeatSolveAndDrain(c.ID, seatKey)
		if s.bgCtx != nil && s.bgCtx.Err() != nil {
			return
		}
		if fromQueue {
			if fresh, lErr := s.svc.LoadCase(s.bgCtx, c.ID); lErr == nil && fresh != nil {
				if fresh.Aborted || fresh.State == caseflow.Closed || (fresh.State == caseflow.Verified && strings.TrimSpace(req.ConflictHeadBranch) == "") {
					return
				}
				if arch := s.svc.GetCaseArchive(c.ID, zone.Secure, fresh.Zone); arch.Archived {
					return
				}
			}
		}
		// Preserve the authorized case binding across the seat queue.
		ctx := app.WithMCPCallerScope(s.bgCtx, app.MCPCallerScope{WorkspaceID: c.WorkspaceID, CaseID: c.ID, Role: zone.RoleOperator, VerificationTarget: c.VerificationTarget})
		var err error
		if req.Dispatch.Request != "" {
			err = s.svc.ClaimDispatch(ctx, c, req.Dispatch)
		}
		if err == nil {
			_, err = s.svc.SolveCaseAutonomously(ctx, req)
		}
		if err != nil && s.bgCtx.Err() == nil && !errors.Is(err, app.ErrManagerInterrupted) {
			seat, session := req.SeatID, req.SessionID
			if seat == "" {
				seat = c.AssignedSeat
			}
			if session == "" && seat == c.AssignedSeat {
				session = c.AssignedSession
			}
			// Manager-supplied parameters and validation errors may describe secure resources.
			entry := app.CaseAgentOutputEntry{CaseID: c.ID, RunID: requestID, Zone: zone.Secure, TaskID: "case_solve", SeatID: seat, SessionID: session, Mode: "dispatch", Status: app.OutputStatusFailed, RequestSummary: c.Goal, Excerpt: err.Error()}
			if writeErr := s.svc.RecordCaseAgentOutput(c.Zone, entry); writeErr != nil {
				log.Printf("record solve error for %s (%s): %v", c.ID, requestID, writeErr)
			}
		}
		s.invalidateReleaseExternalCacheForCase(c.ID)
		if err == nil && strings.TrimSpace(req.ConflictHeadBranch) != "" && s.bgCtx != nil && s.bgCtx.Err() == nil {
			if pending, ok := s.svc.ConsumePendingReleaseRemerge(c.ID); ok {
				s.runPostConflictAutoRemerge(s.bgCtx, pending)
			}
		}
		s.broadcastSSE(zone.Secure)
		if c.Zone == zone.Open {
			s.broadcastSSE(zone.Open)
		}
	}()
}

func (s *Server) finishSeatSolveAndDrain(caseID, seatKey string) {
	var next *queuedCaseSolve
	s.caseExecMu.Lock()
	delete(s.caseRunning, caseID)
	if seatKey != "" && s.seatRunning[seatKey] == caseID {
		delete(s.seatRunning, seatKey)
	}
	if seatKey != "" && (s.bgCtx == nil || s.bgCtx.Err() == nil) {
		q := s.seatQueues[seatKey]
		for len(q) > 0 {
			cand := q[0]
			q = q[1:]
			delete(s.caseQueued, cand.c.ID)
			if s.caseRunning[cand.c.ID] != caseIdle {
				continue
			}
			s.bgWG.Add(1)
			s.caseRunning[cand.c.ID] = caseAutonomousSolve
			s.seatRunning[seatKey] = cand.c.ID
			next = cand
			break
		}
		if len(q) == 0 {
			delete(s.seatQueues, seatKey)
		} else {
			s.seatQueues[seatKey] = q
		}
	}
	s.caseExecMu.Unlock()
	if next != nil {
		s.launchSolveGoroutine(next.c, next.req, next.seatKey, next.requestID, true)
		s.broadcastSSE(zone.Secure)
		if next.c.Zone == zone.Open {
			s.broadcastSSE(zone.Open)
		}
	}
}

func (s *Server) drainIdleSeatQueues() {
	s.caseExecMu.Lock()
	if len(s.seatQueues) == 0 || (s.bgCtx != nil && s.bgCtx.Err() != nil) {
		s.caseExecMu.Unlock()
		return
	}
	var candidateSeats []string
	for seatKey, q := range s.seatQueues {
		if len(q) > 0 && s.seatRunning[seatKey] == "" {
			candidateSeats = append(candidateSeats, seatKey)
		}
	}
	s.caseExecMu.Unlock()
	if len(candidateSeats) == 0 {
		return
	}
	activeSeats := s.activeSeatSet()
	var toLaunch []*queuedCaseSolve
	s.caseExecMu.Lock()
	if s.bgCtx == nil || s.bgCtx.Err() == nil {
		for _, seatKey := range candidateSeats {
			if s.seatRunning[seatKey] != "" || activeSeats[seatKey] {
				continue
			}
			q := s.seatQueues[seatKey]
			for len(q) > 0 {
				cand := q[0]
				q = q[1:]
				delete(s.caseQueued, cand.c.ID)
				if s.caseRunning[cand.c.ID] != caseIdle {
					continue
				}
				s.bgWG.Add(1)
				s.caseRunning[cand.c.ID] = caseAutonomousSolve
				s.seatRunning[seatKey] = cand.c.ID
				toLaunch = append(toLaunch, cand)
				break
			}
			if len(q) == 0 {
				delete(s.seatQueues, seatKey)
			} else {
				s.seatQueues[seatKey] = q
			}
		}
	}
	s.caseExecMu.Unlock()
	for _, item := range toLaunch {
		s.launchSolveGoroutine(item.c, item.req, item.seatKey, item.requestID, true)
		s.broadcastSSE(zone.Secure)
		if item.c.Zone == zone.Open {
			s.broadcastSSE(zone.Open)
		}
	}
}

// cancelQueuedCaseSolve reports the kind of work present before the interruption.
func (s *Server) cancelQueuedCaseSolve(caseID string) caseExecutionKind {
	s.caseExecMu.Lock()
	defer s.caseExecMu.Unlock()
	seatKey, ok := s.caseQueued[caseID]
	if !ok {
		return s.caseRunning[caseID]
	}
	delete(s.caseQueued, caseID)
	q := s.seatQueues[seatKey]
	filtered := q[:0]
	for _, item := range q {
		if item.c.ID != caseID {
			filtered = append(filtered, item)
		} else if d := item.req.Dispatch; d.Request != "" {
			d.Phase = "cancelled"
			if err := s.svc.RecordDispatch(s.bgCtx, item.c, d); err != nil {
				log.Printf("cancel case dispatch %s: %v", caseID, err)
			}
		}
	}
	if len(filtered) == 0 {
		delete(s.seatQueues, seatKey)
	} else {
		s.seatQueues[seatKey] = filtered
	}
	return caseAutonomousSolve
}

func (s *Server) queuedCasePositions() map[string]int {
	s.caseExecMu.Lock()
	defer s.caseExecMu.Unlock()
	if len(s.caseQueued) == 0 {
		return nil
	}
	pos := make(map[string]int, len(s.caseQueued))
	for _, q := range s.seatQueues {
		for i, item := range q {
			pos[item.c.ID] = i + 1
		}
	}
	return pos
}

func (s *Server) persistShutdownQueuedCases(stranded []*queuedCaseSolve) {
	if s.svc == nil || len(stranded) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	for _, item := range stranded {
		if item == nil || item.c == nil || item.req.Dispatch.ResumeSeq != 0 {
			continue
		}
		seat := item.req.SeatID
		if strings.TrimSpace(seat) == "" {
			seat = item.seatKey
		}
		sess := item.req.SessionID
		if strings.TrimSpace(sess) == "" {
			sess = item.c.AssignedSession
		}
		if err := s.svc.PauseQueuedCaseForShutdown(ctx, item.c.ID, seat, sess); err != nil {
			log.Printf("persist shutdown-queued case %s: %v", item.c.ID, err)
		}
	}
}

// ResumeConsultations also recovers queued requests lost in an unclean shutdown.
// The original hill sequence is consumed only at dispatch, never while waiting.
func (s *Server) ResumeConsultations(ctx context.Context) {
	if s.svc == nil || !s.svc.HasInvestigationEngine() {
		return
	}
	seen := map[string]int64{}
	resumeDependency := func(c *caseflow.Case, seq int64) {
		if seen[c.ID] == seq {
			return
		}
		seen[c.ID] = seq
		for _, r := range s.svc.ListActiveRuns(c.Zone) {
			if r.CaseID == c.ID {
				return
			}
		}
		seat, session := c.AssignedSeat, c.AssignedSession
		if seat == "" {
			var err error
			seat, session, err = s.svc.RecommendSeatForCase(ctx, c)
			if err != nil || seat == "" {
				return
			}
		}
		priority := s.svc.DefectPriority(ctx, c, seq)
		s.enqueueOrDispatchSolve(c, app.AutonomousSolveRequest{CaseID: c.ID, SeatID: seat, SessionID: session, Dispatch: app.CaseDispatch{Source: "dependencies", Priority: priority, DependencySeq: seq}})
	}
	s.svc.VisitDependencyResumes(ctx, resumeDependency)
	if err := s.svc.VisitPendingResumes(ctx, func(c *caseflow.Case, seq int64) {
		for _, r := range s.svc.ListActiveRuns(c.Zone) {
			if r.CaseID == c.ID {
				return
			}
		}
		s.enqueueOrDispatchSolve(c, app.AutonomousSolveRequest{CaseID: c.ID, SeatID: c.AssignedSeat, SessionID: c.AssignedSession, Dispatch: app.CaseDispatch{Source: "consult_resume", ResumeSeq: seq}})
	}, resumeDependency); err != nil && ctx.Err() == nil {
		log.Printf("consultation recovery: %v", err)
	}
}

func (s *Server) startSeatQueueWatchdog() {
	if s.svc == nil || s.bgCtx == nil {
		return
	}
	s.bgWG.Add(1)
	go func() {
		defer s.bgWG.Done()
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-s.bgCtx.Done():
				return
			case <-ticker.C:
				s.drainIdleSeatQueues()
				s.ResumeConsultations(s.bgCtx)
			}
		}
	}()
}

func (s *Server) acquireCaseExecutionSlot(caseID string) bool {
	s.caseExecMu.Lock()
	defer s.caseExecMu.Unlock()
	if s.caseRunning[caseID] != caseIdle || s.caseQueued[caseID] != "" || (s.bgCtx != nil && s.bgCtx.Err() != nil) {
		return false
	}
	s.caseRunning[caseID] = caseManualExecution
	return true
}

func (s *Server) releaseCaseExecutionSlot(caseID string) {
	s.caseExecMu.Lock()
	delete(s.caseRunning, caseID)
	s.caseExecMu.Unlock()
}

func splitTrimCSV(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if clean := strings.TrimSpace(part); clean != "" {
			out = append(out, clean)
		}
	}
	return out
}

func (s *Server) handleReassignCase(w http.ResponseWriter, r *http.Request) {
	caseID := strings.TrimSpace(r.PathValue("caseID"))
	if !s.allowCaseWork(w, r, caseID) {
		return
	}
	if caseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing caseID")
		return
	}
	var req struct {
		SeatID               string `json:"seat_id"`
		SessionID            string `json:"session_id,omitempty"`
		ExpectedAssignedSeat string `json:"expected_assigned_seat,omitempty"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	seatID := strings.TrimSpace(req.SeatID)
	if seatID == "" {
		writeJSONError(w, http.StatusBadRequest, "seat_id is required")
		return
	}
	sessID := strings.TrimSpace(req.SessionID)
	if wsID := r.Header.Get("X-Nerv-Workspace"); wsID != "" {
		ws, ok := s.requireWorkspace(w, wsID, "workspace not found")
		if !ok {
			return
		}
		if !slices.Contains(ws.Seats, seatID) {
			writeJSONError(w, http.StatusNotFound, "seat not found in workspace")
			return
		}
		if sessID != "" && !s.workspaceSessionAccessible(r, wsID, seatID, sessID) {
			writeNoStoreJSON(w, http.StatusConflict, map[string]string{
				"code":  "session_unavailable",
				"error": "case session is unavailable to this user",
			})
			return
		}
		if sessID == "" {
			sessID = workspaceCaseSession(wsID, seatID, "")
		}
	}

	activeSeats := s.activeSeatSet()
	s.caseExecMu.Lock()

	// Protect pending release remerge / conflict-resolution queue contracts.
	var queuedItem *queuedCaseSolve
	oldQueueSeat, isQueued := s.caseQueued[caseID]
	if isQueued {
		for _, item := range s.seatQueues[oldQueueSeat] {
			if item != nil && item.c != nil && item.c.ID == caseID {
				queuedItem = item
				break
			}
		}
	}
	if s.svc.HasPendingReleaseRemerge(caseID) || (queuedItem != nil && strings.TrimSpace(queuedItem.req.ConflictHeadBranch) != "") {
		cCur, _ := s.svc.LoadCase(r.Context(), caseID)
		if cCur != nil && seatID != strings.TrimSpace(cCur.AssignedSeat) {
			s.caseExecMu.Unlock()
			writeNoStoreJSON(w, http.StatusConflict, map[string]string{
				"code":  "assignee_conflict",
				"error": "릴리즈 재병합 대기 중인 케이스는 담당자를 변경할 수 없습니다",
			})
			return
		}
	}

	res, err := s.svc.ReassignCase(r.Context(), app.ReassignCaseRequest{
		CaseID:               caseID,
		SeatID:               seatID,
		SessionID:            sessID,
		ExpectedAssignedSeat: strings.TrimSpace(req.ExpectedAssignedSeat),
		Reason:               "manager assignee reassignment",
	})
	if err != nil {
		s.caseExecMu.Unlock()
		switch {
		case errors.Is(err, app.ErrCaseFinalized):
			writeNoStoreJSON(w, http.StatusConflict, map[string]string{"code": "case_finalized", "error": err.Error()})
		case errors.Is(err, app.ErrCaseAssigneeConflict):
			writeNoStoreJSON(w, http.StatusConflict, map[string]string{"code": "assignee_conflict", "error": err.Error()})
		case errors.Is(err, app.ErrCaseSeatNotFound), strings.Contains(strings.ToLower(err.Error()), "not found"):
			writeJSONError(w, http.StatusNotFound, err.Error())
		case errors.Is(err, app.ErrTierForbidsOpenZone), errors.Is(err, zone.ErrZoneWriteDownDenied):
			writeJSONError(w, http.StatusForbidden, err.Error())
		default:
			writeJSONError(w, http.StatusBadRequest, err.Error())
		}
		return
	}

	queuePos := 0
	queueReplaced := false
	needDrain := false
	if isQueued && queuedItem != nil {
		if oldQueueSeat == res.AssignedSeat {
			// Idempotent seat: preserve existing queue position and update session if changed.
			queuedItem.req.SessionID = res.AssignedSession
			queuedItem.c.AssignedSeat = res.AssignedSeat
			queuedItem.c.AssignedSession = res.AssignedSession
			for i, item := range s.seatQueues[oldQueueSeat] {
				if item != nil && item.c != nil && item.c.ID == caseID {
					queuePos = i + 1
					break
				}
			}
		} else {
			// Atomically move the queued request to the new seat while preserving execution options.
			oldQ := s.seatQueues[oldQueueSeat]
			filtered := oldQ[:0]
			for _, item := range oldQ {
				if item != nil && item.c != nil && item.c.ID == caseID {
					if d := item.req.Dispatch; d.Request != "" && s.bgCtx != nil {
						d.Phase = "cancelled"
						if cErr := s.svc.RecordDispatch(s.bgCtx, item.c, d); cErr != nil {
							log.Printf("cancel case dispatch on reassign %s: %v", caseID, cErr)
						}
					}
					continue
				}
				filtered = append(filtered, item)
			}
			if len(filtered) == 0 {
				delete(s.seatQueues, oldQueueSeat)
			} else {
				s.seatQueues[oldQueueSeat] = filtered
			}

			newReqID := rand.Text()
			queuedItem.req.SeatID = res.AssignedSeat
			queuedItem.req.SessionID = res.AssignedSession
			queuedItem.seatKey = res.AssignedSeat
			queuedItem.requestID = newReqID
			queuedItem.c.AssignedSeat = res.AssignedSeat
			queuedItem.c.AssignedSession = res.AssignedSession

			newBusy := s.seatRunning[res.AssignedSeat] != "" || activeSeats[res.AssignedSeat]
			if s.bgCtx != nil && queuedItem.c.ParentCase == "" && queuedItem.c.VerificationTarget == nil && queuedItem.c.Repair == nil && queuedItem.c.BackMerge == nil {
				d := queuedItem.req.Dispatch
				d.Request = newReqID
				d.Seat = res.AssignedSeat
				d.Phase = "queued"
				d.Position = len(s.seatQueues[res.AssignedSeat]) + 1
				if d.Source == "" {
					d.Source = "manual"
				}
				queuedItem.req.Dispatch = d
				if dErr := s.svc.RecordDispatch(s.bgCtx, queuedItem.c, d); dErr != nil {
					log.Printf("record reassigned case dispatch %s: %v", caseID, dErr)
				}
			}

			s.seatQueues[res.AssignedSeat] = append(s.seatQueues[res.AssignedSeat], queuedItem)
			s.caseQueued[caseID] = res.AssignedSeat
			queuePos = len(s.seatQueues[res.AssignedSeat])
			queueReplaced = true
			if !newBusy {
				needDrain = true
			}
		}
	}
	activeRunPreserved := res.ActiveRunPreserved || s.caseRunning[caseID] != caseIdle
	cZone := zone.Secure
	if cLoaded, lErr := s.svc.LoadCase(r.Context(), caseID); lErr == nil && cLoaded != nil {
		cZone = cLoaded.Zone
	}
	s.caseExecMu.Unlock()

	if needDrain {
		s.drainIdleSeatQueues()
		// Re-check queue state after drain in case it started immediately.
		s.caseExecMu.Lock()
		if qSeat, stillQueued := s.caseQueued[caseID]; stillQueued {
			isQueued = true
			queuePos = 0
			for i, item := range s.seatQueues[qSeat] {
				if item != nil && item.c != nil && item.c.ID == caseID {
					queuePos = i + 1
					break
				}
			}
		} else {
			isQueued = false
			queuePos = 0
		}
		s.caseExecMu.Unlock()
	}

	s.broadcastSSE(zone.Secure)
	if cZone == zone.Open {
		s.broadcastSSE(zone.Open)
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"case_id":              res.CaseID,
		"assigned_seat":        res.AssignedSeat,
		"assigned_session":     res.AssignedSession,
		"previous_seat":        res.PreviousSeat,
		"state":                res.State,
		"queued":               isQueued,
		"queue_position":       queuePos,
		"queue_replaced":       queueReplaced,
		"active_run_preserved": activeRunPreserved,
	})
}

func (s *Server) handleSolveCase(w http.ResponseWriter, r *http.Request) {
	caseID := strings.TrimSpace(r.PathValue("caseID"))
	if !s.allowCaseWork(w, r, caseID) {
		return
	}
	if caseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing caseID")
		return
	}
	var req struct {
		SeatID       string `json:"seat_id,omitempty"`
		SessionID    string `json:"session_id,omitempty"`
		TargetBranch string `json:"target_branch,omitempty"`
		Prompt       string `json:"prompt,omitempty"`
		ResetFresh   bool   `json:"reset_fresh,omitempty"`
	}
	if r.ContentLength != 0 {
		if !decodeRequiredJSONBody(w, r, &req) {
			return
		}
	}
	if !s.svc.HasInvestigationEngine() {
		writeJSONError(w, http.StatusServiceUnavailable, "웹 실행 엔진이 비활성 상태입니다 (nerv-web -enable-execution 옵션으로 기동하세요)")
		return
	}
	if s.bgCtx == nil || s.bgCtx.Err() != nil {
		writeJSONError(w, http.StatusServiceUnavailable, "서버가 종료 중입니다")
		return
	}
	cLoaded, events, lErr := s.svc.LoadCaseWithEvents(r.Context(), caseID)
	if lErr != nil || cLoaded == nil {
		writeJSONError(w, http.StatusNotFound, fmt.Sprintf("케이스 %q를 찾을 수 없습니다", caseID))
		return
	}
	solveReq := app.AutonomousSolveRequest{
		OperatorResume: true,
		CaseID:         caseID,
		SeatID:         strings.TrimSpace(req.SeatID),
		SessionID:      strings.TrimSpace(req.SessionID),
		TargetBranch:   strings.TrimSpace(req.TargetBranch),
		Prompt:         strings.TrimSpace(req.Prompt),
		ResetFresh:     req.ResetFresh,
	}
	if wsID := r.Header.Get("X-Nerv-Workspace"); wsID != "" {
		seat := solveReq.SeatID
		if seat == "" {
			seat = cLoaded.AssignedSeat
		}
		if seat == cLoaded.AssignedSeat && (solveReq.SessionID == "" || solveReq.SessionID == cLoaded.AssignedSession) && cLoaded.AssignedSession != "" && !s.workspaceSessionAccessible(r, wsID, seat, cLoaded.AssignedSession) {
			writeJSONError(w, 409, "case session is unavailable to this user")
			return
		}
		if seat != cLoaded.AssignedSeat || solveReq.SessionID != "" && solveReq.SessionID != cLoaded.AssignedSession {
			solveReq.SessionID = workspaceCaseSession(wsID, seat, solveReq.SessionID)
		}
	}
	if cLoaded.BackMerge != nil {
		res, err := s.svc.ResumeBackMerge(r.Context(), cLoaded.ID)
		if err != nil {
			writeJSONError(w, http.StatusConflict, err.Error())
			return
		}
		s.broadcastSSE(zone.Secure)
		writeNoStoreJSON(w, http.StatusOK, res)
		return
	}
	// Never replay a one-off override as an ordinary automatic solve.
	custom := solveReq.ResetFresh || solveReq.Prompt != "" || solveReq.TargetBranch != "" ||
		(solveReq.SeatID != "" && solveReq.SeatID != cLoaded.AssignedSeat) ||
		(solveReq.SessionID != "" && solveReq.SessionID != cLoaded.AssignedSession)
	if custom && s.svc.DependencyRemaining(r.Context(), cLoaded) > 0 {
		writeNoStoreJSON(w, 409, map[string]string{"code": "dependencies_pending", "error": "dependencies_pending"})
		return
	}
	if err := s.svc.WaitForDependencies(r.Context(), cLoaded); err != nil {
		if errors.Is(err, app.ErrDependenciesPending) {
			s.broadcastSSE(cLoaded.Zone)
			writeNoStoreJSON(w, 202, map[string]any{"status": "dependency_wait", "case_id": caseID})
			return
		}
		writeJSONError(w, 409, "dependency check failed")
		return
	}
	s.svc.BindManualConsultResume(r.Context(), cLoaded, events, &solveReq)
	requestID, queued, queuePos, accepted := s.enqueueOrDispatchSolve(cLoaded, solveReq)
	if !accepted {
		writeJSONError(w, http.StatusConflict, "해당 케이스에서 이미 에이전트 작업이 실행 중이거나 대기열에 등록되어 있습니다")
		return
	}

	s.broadcastSSE(zone.Secure)
	if cLoaded.Zone == zone.Open {
		s.broadcastSSE(zone.Open)
	}
	status := "accepted"
	if queued {
		status = "queued"
	}
	resp := map[string]any{
		"case_id":    caseID,
		"seat_id":    solveReq.SeatID,
		"session_id": solveReq.SessionID,
		"status":     status,
		"queued":     queued,
		"request_id": requestID,
		"async":      true,
	}
	if queuePos > 0 {
		resp["queue_position"] = queuePos
	}
	writeNoStoreJSON(w, http.StatusAccepted, resp)
}

func (s *Server) handleResolveCaseConflict(w http.ResponseWriter, r *http.Request) {
	caseID := strings.TrimSpace(r.PathValue("caseID"))
	if !s.allowCaseWork(w, r, caseID) {
		return
	}
	if caseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing caseID")
		return
	}
	cLoaded, lErr := s.svc.LoadCase(r.Context(), caseID)
	if lErr != nil || cLoaded == nil {
		writeJSONError(w, http.StatusNotFound, fmt.Sprintf("케이스 %q를 찾을 수 없습니다", caseID))
		return
	}
	if cLoaded.Zone != zone.Secure {
		writeJSONError(w, http.StatusForbidden, "PR 충돌 자동 해결은 secure 구역 케이스에서만 지원됩니다")
		return
	}

	res, err := s.svc.ResolveCasePRConflict(r.Context(), caseID)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	if res.Status == "auto_merged" {
		s.invalidateReleaseExternalCacheForCase(caseID)
		s.broadcastSSE(zone.Secure)
		writeNoStoreJSON(w, http.StatusOK, res)
		return
	}

	// Real merge conflicts detected: delegate conflict resolution to the assigned seat.
	if !s.svc.HasInvestigationEngine() {
		writeJSONError(w, http.StatusServiceUnavailable, fmt.Sprintf("병합 충돌 파일 %d건(%s)이 감지되었으나 웹 실행 엔진이 비활성 상태입니다", len(res.ConflictedFiles), strings.Join(res.ConflictedFiles, ", ")))
		return
	}
	if s.bgCtx == nil || s.bgCtx.Err() != nil {
		writeJSONError(w, http.StatusServiceUnavailable, "서버가 종료 중입니다")
		return
	}
	solveReq := app.AutonomousSolveRequest{
		CaseID:             caseID,
		SeatID:             strings.TrimSpace(res.SeatID),
		TargetBranch:       strings.TrimSpace(res.BaseBranch),
		Prompt:             res.SolvePrompt,
		ConflictHeadBranch: res.HeadBranch,
		ConflictBaseBranch: res.BaseBranch,
	}
	requestID, queued, queuePos, accepted := s.enqueueOrDispatchSolve(cLoaded, solveReq)
	if !accepted {
		writeJSONError(w, http.StatusConflict, "해당 케이스에서 이미 에이전트 작업이 실행 중이거나 대기열에 등록되어 있습니다")
		return
	}
	res.Status = "delegated"
	res.RequestID = requestID
	res.Queued = queued
	res.QueuePosition = queuePos
	s.broadcastSSE(zone.Secure)
	writeNoStoreJSON(w, http.StatusAccepted, res)
}

func isBudgetExtendOption(option string) bool {
	_, ok := app.ParseExtendMinutesOption(option)
	return ok
}

func (s *Server) handleExtendCaseBudget(w http.ResponseWriter, r *http.Request) {
	caseID := strings.TrimSpace(r.PathValue("caseID"))
	if !s.allowCaseWork(w, r, caseID) {
		return
	}
	if caseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing caseID")
		return
	}
	var req struct {
		AddMinutes int `json:"add_minutes"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	updated, err := s.svc.ExtendCaseBudget(r.Context(), caseID, req.AddMinutes)
	if err != nil {
		status := http.StatusBadRequest
		if strings.Contains(err.Error(), "not found") {
			status = http.StatusNotFound
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	s.broadcastSSE(zone.Open)
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"case_id":       updated.ID,
		"max_minutes":   updated.Appetite.MaxMinutes,
		"spent_minutes": updated.Appetite.SpentMinutes,
	})
}

func (s *Server) handleArchiveCase(w http.ResponseWriter, r *http.Request) {
	caseID := strings.TrimSpace(r.PathValue("caseID"))
	if !s.allowCaseWork(w, r, caseID) {
		return
	}
	if caseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing caseID")
		return
	}
	var req struct {
		Archived *bool `json:"archived"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	target := true
	if req.Archived != nil {
		target = *req.Archived
	}
	if target {
		s.cancelQueuedCaseSolve(caseID)
	}
	meta, err := s.svc.SetCaseArchived(r.Context(), caseID, target)
	if err != nil {
		status := http.StatusBadRequest
		if strings.Contains(err.Error(), "not found") {
			status = http.StatusNotFound
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	s.broadcastSSE(zone.Open)
	writeNoStoreJSON(w, http.StatusOK, meta)
}

func (s *Server) handleRequestProtectedPaths(w http.ResponseWriter, r *http.Request) {
	caseID := strings.TrimSpace(r.PathValue("caseID"))
	if !s.allowCaseWork(w, r, caseID) {
		return
	}
	if caseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing caseID")
		return
	}
	var req struct {
		Reason string `json:"reason"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	dec, err := s.svc.RequestProtectedPathsApproval(r.Context(), caseID, req.Reason)
	if err != nil {
		status := http.StatusBadRequest
		if strings.Contains(err.Error(), "not found") {
			status = http.StatusNotFound
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	writeNoStoreJSON(w, http.StatusCreated, map[string]any{
		"case_id":     caseID,
		"decision_id": dec.DecisionID,
		"resolved":    dec.Resolved,
	})
}

func (s *Server) handleArchiveCompletedCases(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Zone string `json:"zone"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	targetZone := zone.Secure
	if strings.TrimSpace(req.Zone) == "open" {
		targetZone = zone.Open
	}
	var count int
	var err error
	if wsID := strings.TrimSpace(r.Header.Get("X-Nerv-Workspace")); wsID != "" {
		authZ, ok := s.authorizeZoneParam(w, r)
		if !ok {
			return
		}
		targetZone = authZ
		caseIDs, lErr := s.store.ListCases(r.Context())
		if lErr != nil {
			writeJSONError(w, http.StatusInternalServerError, lErr.Error())
			return
		}
		for _, cid := range caseIDs {
			c, cErr := s.svc.LoadCase(r.Context(), cid)
			if cErr != nil || c == nil || c.WorkspaceID != wsID {
				continue
			}
			if targetZone == zone.Open && c.Zone != zone.Open {
				continue
			}
			finalized := c.State == caseflow.Verified || c.State == caseflow.Closed || c.Aborted
			if !finalized || s.svc.GetCaseArchive(c.ID, targetZone, c.Zone).Archived {
				continue
			}
			if _, aErr := s.svc.SetCaseArchived(r.Context(), c.ID, true); aErr == nil {
				count++
			}
		}
	} else {
		count, err = s.svc.ArchiveCompletedCases(r.Context(), targetZone)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	s.broadcastSSE(zone.Secure)
	if targetZone == zone.Open {
		s.broadcastSSE(zone.Open)
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"zone":  targetZone,
		"count": count,
	})
}

func (s *Server) handleUpdateCaseSteps(w http.ResponseWriter, r *http.Request) {
	caseID := strings.TrimSpace(r.PathValue("caseID"))
	if !s.allowCaseWork(w, r, caseID) {
		return
	}
	if caseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing caseID")
		return
	}
	var req struct {
		Steps []app.CaseStep `json:"steps"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	c, err := s.svc.LoadCase(r.Context(), caseID)
	if err != nil || c == nil {
		writeJSONError(w, http.StatusNotFound, "case not found")
		return
	}
	saved, err := s.svc.SaveCaseSteps(c.ID, c.Zone, req.Steps)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	if c.Zone == zone.Open {
		s.broadcastSSE(zone.Open)
	}
	// Return a coherent plan including removals for an in-place editor update.
	current, removed := s.svc.CaseStepPlan(c.ID, c.Zone, c.Zone)
	if current == nil && len(saved) > 0 {
		writeNoStoreJSON(w, http.StatusOK, map[string]any{"case_id": c.ID, "steps": saved})
		return
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{"case_id": c.ID, "steps": current, "removed_steps": removed})
}

func (s *Server) handlePlanCaseSteps(w http.ResponseWriter, r *http.Request) {
	caseID := strings.TrimSpace(r.PathValue("caseID"))
	if !s.allowCaseWork(w, r, caseID) {
		return
	}
	if caseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing caseID")
		return
	}
	var req struct {
		SeatID    string `json:"seat_id,omitempty"`
		SessionID string `json:"session_id,omitempty"`
	}
	if err := decodeOptionalJSONBody(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	res, err := s.svc.PlanCaseSteps(r.Context(), app.PlanCaseStepsRequest{
		CaseID:    caseID,
		SeatID:    req.SeatID,
		SessionID: req.SessionID,
	})
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	writeNoStoreJSON(w, http.StatusOK, res)
}

func (s *Server) handleInvestigateCase(w http.ResponseWriter, r *http.Request) {
	caseID := strings.TrimSpace(r.PathValue("caseID"))
	if !s.allowCaseWork(w, r, caseID) {
		return
	}
	if caseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing caseID")
		return
	}
	var req struct {
		SeatID      string   `json:"seat_id"`
		SessionID   string   `json:"session_id,omitempty"`
		Question    string   `json:"question"`
		HubInputs   []string `json:"hub_inputs,omitempty"`
		BaseRef     string   `json:"base_ref,omitempty"`
		EvidenceRef string   `json:"evidence_ref,omitempty"`
		CostUSD     float64  `json:"cost_usd,omitempty"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.SeatID) == "" || strings.TrimSpace(req.Question) == "" {
		writeJSONError(w, http.StatusBadRequest, "seat_id and question are required")
		return
	}
	if !s.svc.HasInvestigationEngine() {
		writeJSONError(w, http.StatusServiceUnavailable, "웹 실행 엔진이 비활성 상태입니다 (nerv-web -enable-execution 옵션으로 기동하거나 nerv case investigate를 사용하세요)")
		return
	}
	if err := s.svc.CheckDependencies(r.Context(), caseID); err != nil {
		writeJSONError(w, 409, "dependencies_pending")
		return
	}
	if !s.acquireCaseExecutionSlot(caseID) {
		writeJSONError(w, http.StatusConflict, "해당 케이스에서 다른 조사 또는 실행 작업이 이미 진행 중입니다")
		return
	}
	defer s.releaseCaseExecutionSlot(caseID)

	res, err := s.svc.InvestigateCase(r.Context(), app.InvestigateRequest{
		CaseID:      caseID,
		SeatID:      strings.TrimSpace(req.SeatID),
		SessionID:   strings.TrimSpace(req.SessionID),
		Question:    strings.TrimSpace(req.Question),
		HubInputs:   req.HubInputs,
		BaseRef:     strings.TrimSpace(req.BaseRef),
		EvidenceRef: strings.TrimSpace(req.EvidenceRef),
		CostUSD:     req.CostUSD,
	})
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, app.ErrManagerInterrupted) {
			status = http.StatusConflict
		} else if errors.Is(err, app.ErrEngineNotConfigured) {
			status = http.StatusServiceUnavailable
		} else if errors.Is(err, app.ErrTierForbidsOpenZone) || errors.Is(err, zone.ErrZoneWriteDownDenied) {
			status = http.StatusForbidden
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	s.broadcastSSE(zone.Open)
	writeNoStoreJSON(w, http.StatusOK, res)
}

func (s *Server) handleSubmitCasePact(w http.ResponseWriter, r *http.Request) {
	caseID := strings.TrimSpace(r.PathValue("caseID"))
	if caseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing caseID")
		return
	}
	if !s.allowCaseWork(w, r, caseID) {
		return
	}
	var req struct {
		Pact       pact.Pact `json:"pact"`
		DecisionID string    `json:"decision_id,omitempty"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	sum, decID, err := s.svc.SubmitCasePact(r.Context(), caseID, req.Pact, req.DecisionID)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, app.ErrTierForbidsOpenZone) {
			status = http.StatusForbidden
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	s.broadcastSSE(zone.Open)
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"submitted":   true,
		"case_id":     caseID,
		"pact_id":     req.Pact.PactID,
		"pact_sha256": sum,
		"decision_id": decID,
	})
}

func (s *Server) handleRatifyCasePact(w http.ResponseWriter, r *http.Request) {
	caseID := strings.TrimSpace(r.PathValue("caseID"))
	if caseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing caseID")
		return
	}
	if !s.allowCaseWork(w, r, caseID) {
		return
	}
	var req struct {
		DecisionID string     `json:"decision_id,omitempty"`
		Pact       *pact.Pact `json:"pact,omitempty"`
	}
	if err := decodeOptionalJSONBody(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	sha, err := s.svc.RatifyCasePact(r.Context(), caseID, s.webActorID(r), req.DecisionID, req.Pact)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, app.ErrRatifyDecisionRequired) || errors.Is(err, app.ErrTierForbidsOpenZone) {
			status = http.StatusForbidden
		} else if errors.Is(err, app.ErrPactIntegrityMismatch) {
			status = http.StatusConflict
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	s.broadcastSSE(zone.Open)
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"ratified":    true,
		"case_id":     caseID,
		"pact_sha256": sha,
	})
}

func (s *Server) handleRunCase(w http.ResponseWriter, r *http.Request) {
	caseID := strings.TrimSpace(r.PathValue("caseID"))
	if !s.allowCaseWork(w, r, caseID) {
		return
	}
	if caseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing caseID")
		return
	}
	var req struct {
		TargetBranch         string `json:"target_branch,omitempty"`
		SessionID            string `json:"session_id,omitempty"`
		DefaultVerifier      string `json:"default_verifier,omitempty"`
		MaxParallelCells     int    `json:"max_parallel_cells,omitempty"`
		AllowSameModelVerify bool   `json:"allow_same_model_verify,omitempty"`
	}
	if err := decodeOptionalJSONBody(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	if !s.svc.HasExecutionEngine() {
		writeJSONError(w, http.StatusServiceUnavailable, "웹 실행 엔진이 비활성 상태입니다 (nerv-web -enable-execution 옵션으로 기동하거나 nerv case run을 사용하세요)")
		return
	}
	if err := s.svc.CheckDependencies(r.Context(), caseID); err != nil {
		writeJSONError(w, 409, "dependencies_pending")
		return
	}
	if !s.acquireCaseExecutionSlot(caseID) {
		writeJSONError(w, http.StatusConflict, "해당 케이스에서 다른 조사 또는 실행 작업이 이미 진행 중입니다")
		return
	}
	defer s.releaseCaseExecutionSlot(caseID)

	p, expectedSHA, err := s.svc.LoadRatifiedPact(r.Context(), caseID)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	branch := strings.TrimSpace(req.TargetBranch)
	defVer := strings.TrimSpace(req.DefaultVerifier)
	autoRotate := false
	if defVer == "" {
		defVer = "claude"
		autoRotate = true
	}
	sum, err := s.svc.ExecutePact(r.Context(), p, expectedSHA, app.ExecuteOptions{
		TargetBranch:         branch,
		DefaultSessionID:     strings.TrimSpace(req.SessionID),
		DefaultVerifier:      defVer,
		AutoRotateVerifier:   autoRotate,
		AllowSameModelVerify: req.AllowSameModelVerify,
		MaxParallelCells:     req.MaxParallelCells,
	})
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, app.ErrManagerInterrupted) {
			status = http.StatusConflict
		} else if errors.Is(err, app.ErrEngineNotConfigured) {
			status = http.StatusServiceUnavailable
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	s.broadcastSSE(zone.Open)
	writeNoStoreJSON(w, http.StatusOK, sum)
}

func (s *Server) handleSteerCase(w http.ResponseWriter, r *http.Request) {
	caseID := strings.TrimSpace(r.PathValue("caseID"))
	if !s.allowCaseWork(w, r, caseID) {
		return
	}
	if caseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing caseID")
		return
	}
	var req struct {
		RunID        string `json:"run_id,omitempty"`
		SeatID       string `json:"seat_id,omitempty"`
		SessionID    string `json:"session_id,omitempty"`
		Action       string `json:"action"` // "nudge" | "interrupt" | "interrupt_and_steer"
		Directive    string `json:"directive,omitempty"`
		PinToDossier bool   `json:"pin_to_dossier,omitempty"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	if ws := r.Header.Get("X-Nerv-Workspace"); ws != "" {
		c, err := s.svc.LoadCase(r.Context(), caseID)
		if err != nil || c == nil {
			writeJSONError(w, 404, "case unavailable")
			return
		}
		seat := strings.TrimSpace(req.SeatID)
		if seat == "" {
			seat = c.AssignedSeat
		}
		for _, binding := range []struct{ seat, session string }{{seat, strings.TrimSpace(req.SessionID)}, {c.AssignedSeat, c.AssignedSession}} {
			if binding.session != "" && !s.workspaceSessionAccessible(r, ws, binding.seat, binding.session) {
				writeJSONError(w, 409, "case session is unavailable to this user")
				return
			}
		}
	}
	// A dock nudge names the exact run the operator was watching. Reject a stale
	// selection before queuing a directive for its case and session.
	if req.RunID != "" {
		if req.Action != "nudge" || req.SeatID == "" || req.SessionID == "" {
			writeJSONError(w, http.StatusBadRequest, "a targeted nudge requires a seat and session")
			return
		}
		z, ok := s.authorizeZoneParam(w, r)
		if !ok {
			return
		}
		if !slices.ContainsFunc(s.svc.ListActiveRuns(z), func(run app.ActiveRunInfo) bool {
			return run.RunID == req.RunID && run.CaseID == caseID && run.SeatID == req.SeatID && run.SessionID == req.SessionID
		}) {
			writeJSONError(w, http.StatusConflict, "the selected case run is no longer active")
			return
		}
	}
	var priorExecution caseExecutionKind
	if req.Action == "interrupt" || req.Action == "interrupt_and_steer" {
		priorExecution = s.cancelQueuedCaseSolve(caseID)
	}
	res, err := s.svc.SteerCase(r.Context(), app.SteerCaseRequest{
		RequireActiveRun: req.RunID != "",
		CaseID:           caseID,
		RunID:            req.RunID,
		SeatID:           req.SeatID,
		SessionID:        req.SessionID,
		Action:           req.Action,
		Directive:        req.Directive,
		PinToDossier:     req.PinToDossier,
	})
	if err != nil {
		status := http.StatusBadRequest
		switch {
		case errors.Is(err, app.ErrTierForbidsOpenZone) || errors.Is(err, zone.ErrZoneWriteDownDenied):
			status = http.StatusForbidden
		case errors.Is(err, app.ErrCaseFinalized), errors.Is(err, app.ErrSteeringRunEnded):
			status = http.StatusConflict
		case errors.Is(err, app.ErrInterruptUnconfirmed):
			status = http.StatusGatewayTimeout
		case strings.Contains(err.Error(), "not found") || strings.Contains(err.Error(), "not provisioned"):
			status = http.StatusNotFound
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	if res.Entry.Zone == zone.Open {
		s.broadcastSSE(zone.Open)
	}
	// An explicit steer can also start an idle case. A manual investigation or Pact run
	// keeps its own execution path, including when another process owns the run.
	resumeSolve := priorExecution == caseAutonomousSolve || (priorExecution == caseIdle && res.InterruptedCount == 0)
	if req.Action == "interrupt_and_steer" && resumeSolve && res.ResultingState == caseflow.Coordinating {
		// Immediately resume execution with the newly recorded steering directive once the interrupted slot frees.
		go func(cid, seatID, sessID string) {
			bgCtx := s.bgCtx
			if bgCtx == nil {
				bgCtx = context.Background()
			}
			deadline := time.Now().Add(4 * time.Second)
			for time.Now().Before(deadline) {
				if bgCtx.Err() != nil {
					return
				}
				c, lErr := s.svc.LoadCase(bgCtx, cid)
				if lErr != nil || c == nil || c.Aborted {
					return
				}
				_, _, _, accepted := s.enqueueOrDispatchSolve(c, app.AutonomousSolveRequest{
					CaseID:    cid,
					SeatID:    seatID,
					SessionID: sessID,
				})
				if accepted {
					s.broadcastSSE(zone.Secure)
					if c.Zone == zone.Open {
						s.broadcastSSE(zone.Open)
					}
					return
				}
				time.Sleep(150 * time.Millisecond)
			}
		}(caseID, res.Entry.SeatID, res.Entry.SessionID)
	}
	writeNoStoreJSON(w, http.StatusOK, res)
}

func (s *Server) handleRequestDeclassify(w http.ResponseWriter, r *http.Request) {
	var req struct {
		CaseID     string `json:"case_id"`
		DecisionID string `json:"decision_id,omitempty"`
		SourceURI  string `json:"source_uri"`
		Summary    string `json:"summary"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	caseID := strings.TrimSpace(req.CaseID)
	srcURI := strings.TrimSpace(req.SourceURI)
	summary := strings.TrimSpace(req.Summary)
	if caseID == "" || srcURI == "" || summary == "" {
		writeJSONError(w, http.StatusBadRequest, "case_id, source_uri, and summary are required")
		return
	}
	decID := strings.TrimSpace(req.DecisionID)
	if decID == "" {
		sum := sha256.Sum256([]byte(caseID + "|" + srcURI + "|" + summary))
		decID = "dec_declass_" + hex.EncodeToString(sum[:])[:8]
	}
	rec, err := s.svc.RequestDeclassification(r.Context(), caseID, decID, srcURI, summary)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, app.ErrTierForbidsOpenZone) {
			status = http.StatusForbidden
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	if !rec.Passed {
		writeNoStoreJSON(w, http.StatusUnprocessableEntity, map[string]any{
			"passed":   false,
			"findings": rec.Findings,
			"error":    "반출 스캐너 차단: " + strings.Join(rec.Findings, "; "),
		})
		return
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"passed":        true,
		"decision_id":   decID,
		"checked_rules": rec.CheckedRules,
	})
}
