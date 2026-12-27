package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// CancelSeatRunRequest identifies active direct/dock consultation run(s) on a Seat to interrupt.
type CancelSeatRunRequest struct {
	SeatID                string
	RunID                 string
	RequestID             string
	SessionID             string
	WorkspaceID           string
	AllowedPrivateSession string
}

// CancelSeatRunResult reports which direct/dock runs were interrupted on a Seat.
type CancelSeatRunResult struct {
	SeatID           string   `json:"seat_id"`
	CancelledRunIDs  []string `json:"cancelled_run_ids"`
	InterruptedCount int      `json:"interrupted_count"`
}

// CancelSeatRun interrupts active non-case consultation run(s) on a Seat, respecting zone, workspace,
// and per-user private dock session boundaries, and waits briefly for cleanup confirmation.
func (s *Service) CancelSeatRun(ctx context.Context, readerZone zone.Zone, req CancelSeatRunRequest) (CancelSeatRunResult, error) {
	if !readerZone.Valid() {
		return CancelSeatRunResult{}, zone.ErrInvalidZone
	}
	cleanSeatID := strings.TrimSpace(req.SeatID)
	if cleanSeatID == "" {
		return CancelSeatRunResult{}, errors.New("seat_id is required")
	}
	seats, err := s.ListSeats(ctx, readerZone)
	if err != nil {
		return CancelSeatRunResult{}, err
	}
	st, exists := seats[cleanSeatID]
	if !exists || (readerZone == zone.Open && st.Zone != zone.Open) {
		return CancelSeatRunResult{}, fmt.Errorf("seat %q is not provisioned", cleanSeatID)
	}
	if err := s.checkZoneAllowedByTier(st.Zone); err != nil {
		return CancelSeatRunResult{}, err
	}

	targetRunID := strings.TrimSpace(req.RunID)
	targetReqID := strings.TrimSpace(req.RequestID)
	targetSessID := strings.TrimSpace(req.SessionID)
	wsID := strings.TrimSpace(req.WorkspaceID)
	allowedPrivate := strings.TrimSpace(req.AllowedPrivateSession)

	matches := func(info ActiveRunInfo) bool {
		if info.SeatID != st.SeatID || info.CaseID != "" || info.Zone != st.Zone {
			return false
		}
		if wsID != "" && info.WorkspaceID != wsID {
			return false
		}
		if strings.HasPrefix(info.SessionID, "dock-u-") && allowedPrivate != "" && info.SessionID != allowedPrivate {
			return false
		}
		if targetRunID != "" {
			return info.RunID == targetRunID
		}
		if targetReqID != "" {
			return info.RequestID == targetReqID
		}
		if targetSessID != "" {
			return info.SessionID == targetSessID
		}
		return true
	}

	var toStopLocal []activeRunEntry
	cancelledSet := make(map[string]struct{})
	var cancelledIDs []string

	s.activeRunsMu.Lock()
	for runKey, ent := range s.activeRuns {
		if matches(ent.info) {
			ent.userCancelled = true
			key := dockDirectiveKey{ent.info.WorkspaceID, ent.info.SeatID, ent.info.SessionID}
			if s.dockDirectives[key].runID == ent.info.RunID {
				delete(s.dockDirectives, key)
			}
			s.activeRuns[runKey] = ent
			toStopLocal = append(toStopLocal, ent)
			if _, seen := cancelledSet[ent.info.RunID]; !seen {
				cancelledSet[ent.info.RunID] = struct{}{}
				cancelledIDs = append(cancelledIDs, ent.info.RunID)
			}
		}
	}
	s.activeRunsMu.Unlock()

	var directInterruptErr error
	var confirmLocalIDs []string
	for _, ent := range toStopLocal {
		confirmLocalIDs = append(confirmLocalIDs, ent.info.RunID)
		ent.cancel()
		if len(s.delegates) > 0 && ent.info.Delegate != "" && ent.info.Delegate != "coordinator" {
			if del, ok := s.delegates[ent.info.Delegate]; ok && del != nil {
				intCtx, intCancel := context.WithTimeout(ctx, delegateInterruptCallTimeout)
				iErr := del.Interrupt(intCtx, ent.info.RunID)
				intCancel()
				if iErr != nil && !strings.Contains(strings.ToLower(iErr.Error()), "not found") {
					directInterruptErr = iErr
				}
			}
		}
	}

	var confirmFiles []string
	for _, rec := range s.readCrossProcessActiveRuns() {
		if rec.OwnerID == s.instanceID || !matches(rec.ActiveRunInfo) {
			continue
		}
		_, runFile, cancelFile := s.activeRunPaths(rec.RunID)
		if cancelFile == "" {
			continue
		}
		if err := os.WriteFile(cancelFile, []byte("interrupt\n"), 0o600); err != nil {
			return CancelSeatRunResult{}, fmt.Errorf("signal active run %s: %w", rec.RunID, err)
		}
		if _, seen := cancelledSet[rec.RunID]; !seen {
			cancelledSet[rec.RunID] = struct{}{}
			cancelledIDs = append(cancelledIDs, rec.RunID)
		}
		if runFile != "" {
			confirmFiles = append(confirmFiles, runFile)
		}
	}

	if len(confirmLocalIDs) > 0 || len(confirmFiles) > 0 {
		deadline := time.Now().Add(5 * time.Second)
		for {
			allCleared := true
			if len(confirmLocalIDs) > 0 {
				s.activeRunsMu.Lock()
				for _, lid := range confirmLocalIDs {
					if _, still := s.activeRuns[lid]; still {
						allCleared = false
						break
					}
				}
				s.activeRunsMu.Unlock()
			}
			if allCleared {
				for _, rf := range confirmFiles {
					if _, statErr := os.Stat(rf); !errors.Is(statErr, os.ErrNotExist) {
						allCleared = false
						break
					}
				}
			}
			if allCleared {
				break
			}
			if time.Now().After(deadline) {
				if directInterruptErr != nil {
					return CancelSeatRunResult{}, fmt.Errorf("%w: seat %s still has running consultation (%v)", ErrInterruptUnconfirmed, st.SeatID, directInterruptErr)
				}
				return CancelSeatRunResult{}, fmt.Errorf("%w: seat %s still has running consultation", ErrInterruptUnconfirmed, st.SeatID)
			}
			select {
			case <-ctx.Done():
				return CancelSeatRunResult{}, ctx.Err()
			case <-time.After(20 * time.Millisecond):
			}
		}
	}

	slices.Sort(cancelledIDs)
	return CancelSeatRunResult{
		SeatID:           st.SeatID,
		CancelledRunIDs:  cancelledIDs,
		InterruptedCount: len(cancelledIDs),
	}, nil
}

// RestartSeatRequest identifies a Seat whose resident worker process(es) should be restarted
// without deleting conversation transcripts, memory/dossier, seat instructions, or role knowledge.
type RestartSeatRequest struct {
	SeatID string    `json:"seat_id"`
	Zone   zone.Zone `json:"zone,omitempty"`
}

// RestartSeatResult reports the outcome of restarting a Seat's resident worker process(es).
type RestartSeatResult struct {
	Restarted      bool      `json:"restarted"`
	SeatID         string    `json:"seat_id"`
	Zone           zone.Zone `json:"zone"`
	Delegate       string    `json:"delegate"`
	CancelledRuns  []string  `json:"cancelled_runs,omitempty"`
	StoppedWorkers int       `json:"stopped_workers"`
}

// RestartSeat cancels any active runs on the target Seat, terminates its resident worker process(es)
// bound to the seat's session home so the next turn starts a fresh worker, and clears cached
// short-lived OAuth tokens so fresh host credentials are re-staged immediately on the next turn.
// Conversation history, dossier memory, instructions, and role knowledge are preserved.
func (s *Service) RestartSeat(ctx context.Context, readerZone zone.Zone, req RestartSeatRequest) (RestartSeatResult, error) {
	if !readerZone.Valid() {
		return RestartSeatResult{}, zone.ErrInvalidZone
	}
	cleanSeatID := strings.TrimSpace(req.SeatID)
	if cleanSeatID == "" {
		return RestartSeatResult{}, errors.New("seat_id is required")
	}
	lookupZone := readerZone
	if req.Zone != "" {
		if !req.Zone.Valid() {
			return RestartSeatResult{}, zone.ErrInvalidZone
		}
		if readerZone == zone.Open && req.Zone == zone.Secure {
			return RestartSeatResult{}, zone.ErrZoneWriteDownDenied
		}
		lookupZone = req.Zone
	}
	seats, err := s.ListSeats(ctx, lookupZone)
	if err != nil {
		return RestartSeatResult{}, err
	}
	st, exists := seats[cleanSeatID]
	if !exists || (readerZone == zone.Open && st.Zone != zone.Open) {
		return RestartSeatResult{}, fmt.Errorf("seat %q is not provisioned", cleanSeatID)
	}
	if err := s.checkZoneAllowedByTier(st.Zone); err != nil {
		return RestartSeatResult{}, err
	}

	// 1. Cancel any active runs (consultations, cases, peer handoffs) currently executing on this seat.
	var toStopLocal []activeRunEntry
	cancelledSet := make(map[string]struct{})
	var cancelledIDs []string

	s.activeRunsMu.Lock()
	for runKey, ent := range s.activeRuns {
		if ent.info.SeatID == st.SeatID && ent.info.Zone == st.Zone {
			ent.userCancelled = true
			s.activeRuns[runKey] = ent
			toStopLocal = append(toStopLocal, ent)
			if _, seen := cancelledSet[ent.info.RunID]; !seen {
				cancelledSet[ent.info.RunID] = struct{}{}
				cancelledIDs = append(cancelledIDs, ent.info.RunID)
			}
		}
	}
	s.activeRunsMu.Unlock()

	var confirmLocalIDs []string
	for _, ent := range toStopLocal {
		confirmLocalIDs = append(confirmLocalIDs, ent.info.RunID)
		ent.cancel()
		if len(s.delegates) > 0 && ent.info.Delegate != "" && ent.info.Delegate != "coordinator" {
			if del, ok := s.delegates[ent.info.Delegate]; ok && del != nil {
				intCtx, intCancel := context.WithTimeout(ctx, delegateInterruptCallTimeout)
				_ = del.Interrupt(intCtx, ent.info.RunID)
				intCancel()
			}
		}
	}

	var confirmFiles []string
	for _, rec := range s.readCrossProcessActiveRuns() {
		if rec.OwnerID == s.instanceID || rec.SeatID != st.SeatID || rec.Zone != st.Zone {
			continue
		}
		_, runFile, cancelFile := s.activeRunPaths(rec.RunID)
		if cancelFile == "" {
			continue
		}
		if err := os.WriteFile(cancelFile, []byte("interrupt\n"), 0o600); err == nil {
			if _, seen := cancelledSet[rec.RunID]; !seen {
				cancelledSet[rec.RunID] = struct{}{}
				cancelledIDs = append(cancelledIDs, rec.RunID)
			}
			if runFile != "" {
				confirmFiles = append(confirmFiles, runFile)
			}
		}
	}

	if len(confirmLocalIDs) > 0 || len(confirmFiles) > 0 {
		deadline := time.Now().Add(3 * time.Second)
		for {
			allCleared := true
			s.activeRunsMu.Lock()
			for _, id := range confirmLocalIDs {
				if _, still := s.activeRuns[id]; still {
					allCleared = false
					break
				}
			}
			s.activeRunsMu.Unlock()
			if allCleared {
				for _, rf := range confirmFiles {
					if _, statErr := os.Stat(rf); statErr == nil {
						allCleared = false
						break
					}
				}
			}
			if allCleared || time.Now().After(deadline) {
				break
			}
			select {
			case <-ctx.Done():
				return RestartSeatResult{}, ctx.Err()
			case <-time.After(20 * time.Millisecond):
			}
		}
	}

	// 2. Stop resident worker process(es) bound to this seat's session home directory,
	// and clear cached short-lived OAuth credentials so the next turn re-stages fresh tokens.
	seatHomeDir := s.resolveSeatSessionHomeDir(st)
	stoppedWorkers := 0
	seenDelegates := make(map[port.DelegateAdapter]bool, len(s.delegates))
	for name, d := range s.delegates {
		if d == nil || seenDelegates[d] {
			continue
		}
		seenDelegates[d] = true
		if seatHomeDir != "" {
			if closer, ok := d.(interface{ CloseWorkersForHome(string) int }); ok {
				stoppedWorkers += closer.CloseWorkersForHome(seatHomeDir)
			}
		}
		if strings.EqualFold(name, st.Delegate) {
			if resetter, ok := d.(interface{ ResetOAuthCache() }); ok {
				resetter.ResetOAuthCache()
			}
		}
	}

	slices.Sort(cancelledIDs)
	return RestartSeatResult{
		Restarted:      true,
		SeatID:         st.SeatID,
		Zone:           st.Zone,
		Delegate:       st.Delegate,
		CancelledRuns:  cancelledIDs,
		StoppedWorkers: stoppedWorkers,
	}, nil
}
