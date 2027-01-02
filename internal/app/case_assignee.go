package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

var (
	ErrCaseAssigneeConflict = errors.New("case assignee conflict")
	ErrCaseSeatNotFound     = errors.New("seat not found")
)

type caseAssignedPayload struct {
	AssignedSeat    string `json:"assigned_seat"`
	AssignedSession string `json:"assigned_session,omitempty"`
	PreviousSeat    string `json:"previous_seat,omitempty"`
	PreviousSession string `json:"previous_session,omitempty"`
	Reason          string `json:"reason,omitempty"`
}

// ReassignCaseRequest updates the assigned companion seat (and optional session)
// of a Case without implicitly starting idle work or interrupting running work.
type ReassignCaseRequest struct {
	CaseID               string
	SeatID               string
	SessionID            string
	ExpectedAssignedSeat string
	Reason               string
	AllowSpecial         bool
}

// ReassignCaseResult summarizes the persisted assignee state after ReassignCase.
type ReassignCaseResult struct {
	ExecutionGeneration int64 `json:"-"`
	CaseID              string
	AssignedSeat        string
	AssignedSession     string
	PreviousSeat        string
	State               caseflow.HillState
	Changed             bool
	ActiveRunPreserved  bool
}

func (s *Service) HasPendingReleaseRemerge(caseID string) bool {
	caseID = strings.TrimSpace(caseID)
	if caseID == "" {
		return false
	}
	s.conflictRetryMu.Lock()
	defer s.conflictRetryMu.Unlock()
	if s.pendingRemerges == nil {
		return false
	}
	_, ok := s.pendingRemerges[caseID]
	return ok
}

func (s *Service) hasActiveRunForCase(caseID string) bool {
	if strings.TrimSpace(caseID) == "" {
		return false
	}
	s.activeRunsMu.Lock()
	for _, ent := range s.activeRuns {
		if ent.info.CaseID == caseID {
			s.activeRunsMu.Unlock()
			return true
		}
	}
	s.activeRunsMu.Unlock()
	for _, rec := range s.readCrossProcessActiveRuns() {
		if rec.CaseID == caseID && rec.OwnerID != s.instanceID {
			return true
		}
	}
	return false
}

// preserveReassignedOwner ensures a late-completing run on an old seat does not
// overwrite a newer explicit CaseAssigned owner when emitting HillMoved.
func (s *Service) preserveReassignedOwner(ctx context.Context, caseID, runSeat, runSession string) (string, string) {
	if fresh, err := s.LoadCase(ctx, caseID); err == nil && fresh != nil {
		if cur := strings.TrimSpace(fresh.AssignedSeat); cur != "" && cur != strings.TrimSpace(runSeat) {
			return cur, strings.TrimSpace(fresh.AssignedSession)
		}
	}
	return runSeat, runSession
}

// ReassignCase validates zone/workspace/seat compatibility, checks optimistic CAS
// on ExpectedAssignedSeat, and records a dedicated ledger.CaseAssigned event.
func (s *Service) ReassignCase(ctx context.Context, req ReassignCaseRequest) (ReassignCaseResult, error) {
	caseID := strings.TrimSpace(req.CaseID)
	if caseID == "" {
		return ReassignCaseResult{}, errors.New("case_id is required")
	}
	seatID := strings.TrimSpace(req.SeatID)
	if seatID == "" {
		return ReassignCaseResult{}, errors.New("seat_id is required")
	}
	sessID, err := normalizeOptionalSessionID(req.SessionID)
	if err != nil {
		return ReassignCaseResult{}, err
	}
	expectedSeat := strings.TrimSpace(req.ExpectedAssignedSeat)
	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		reason = "manager assignee reassignment"
	}

	for attempt := 0; attempt < 5; attempt++ {
		c, events, err := s.LoadCaseWithEvents(ctx, caseID)
		if err != nil {
			return ReassignCaseResult{}, err
		}
		if err := s.checkZoneAllowedByTier(c.Zone); err != nil {
			return ReassignCaseResult{}, err
		}
		if c.Aborted || c.State == caseflow.Closed || c.State == caseflow.Verified {
			return ReassignCaseResult{}, fmt.Errorf("%w: %s is %s", ErrCaseFinalized, c.ID, c.State)
		}

		curSeat := strings.TrimSpace(c.AssignedSeat)
		curSess := strings.TrimSpace(c.AssignedSession)
		if expectedSeat != "" && curSeat != expectedSeat {
			return ReassignCaseResult{}, fmt.Errorf("%w: current assigned_seat is %q, expected %q", ErrCaseAssigneeConflict, curSeat, expectedSeat)
		}

		seats, sErr := s.caseSeats(ctx, c)
		if sErr != nil {
			return ReassignCaseResult{}, sErr
		}
		st, ok := seats[seatID]
		if !ok {
			return ReassignCaseResult{}, fmt.Errorf("%w: seat %q is not provisioned for case %s", ErrCaseSeatNotFound, seatID, c.ID)
		}
		if err := s.checkZoneAllowedByTier(st.Zone); err != nil {
			return ReassignCaseResult{}, err
		}
		if !zone.CanFlowDirect(c.Zone, st.Zone) {
			return ReassignCaseResult{}, fmt.Errorf("%w: cannot assign %s case %q to %s seat %q",
				zone.ErrZoneWriteDownDenied, c.Zone, c.ID, st.Zone, st.SeatID)
		}
		if st.Zone == zone.Secure && c.Zone == zone.Open {
			return ReassignCaseResult{}, fmt.Errorf("%w: cannot assign open-zone case %q to secure seat %q",
				zone.ErrZoneWriteDownDenied, c.ID, st.SeatID)
		}

		// Never carry over the previous seat's session when changing seats.
		nextSess := sessID
		if seatID == curSeat && nextSess == "" {
			nextSess = curSess
		}

		// Preserve special execution path contracts unless idempotent or explicitly allowed.
		isSpecial := c.Repair != nil || c.BackMerge != nil || c.VerificationTarget != nil || strings.TrimSpace(c.ParentCase) != ""
		if isSpecial && !req.AllowSpecial && (seatID != curSeat || nextSess != curSess) {
			return ReassignCaseResult{}, fmt.Errorf("%w: specialized execution case %s cannot change assignee", ErrCaseAssigneeConflict, c.ID)
		}

		activePreserved := s.hasActiveRunForCase(c.ID)
		if seatID == curSeat && nextSess == curSess {
			return ReassignCaseResult{
				CaseID:              c.ID,
				ExecutionGeneration: c.ExecutionGeneration,
				AssignedSeat:        curSeat,
				AssignedSession:     curSess,
				PreviousSeat:        curSeat,
				State:               c.State,
				Changed:             false,
				ActiveRunPreserved:  activePreserved,
			}, nil
		}

		var lastSeq int64
		if len(events) > 0 {
			lastSeq = events[len(events)-1].Seq
		}
		payloadBytes, err := json.Marshal(caseAssignedPayload{
			AssignedSeat:    seatID,
			AssignedSession: nextSess,
			PreviousSeat:    curSeat,
			PreviousSession: curSess,
			Reason:          reason,
		})
		if err != nil {
			return ReassignCaseResult{}, err
		}
		appErr := s.appendCaseIfSeq(ctx, c.ID, lastSeq, ledger.Event{
			Type:   ledger.CaseAssigned,
			CaseID: c.ID,
			Zone:   c.Zone,
			Actor:  ledger.Actor{Kind: "manager", ID: "assignee"},
			Data:   payloadBytes,
		})
		if appErr == nil {
			return ReassignCaseResult{
				CaseID:              c.ID,
				ExecutionGeneration: lastSeq + 1,
				AssignedSeat:        seatID,
				AssignedSession:     nextSess,
				PreviousSeat:        curSeat,
				State:               c.State,
				Changed:             true,
				ActiveRunPreserved:  activePreserved,
			}, nil
		}
		if errors.Is(appErr, port.ErrLedgerSeqConflict) && attempt < 4 {
			continue
		}
		return ReassignCaseResult{}, appErr
	}
	return ReassignCaseResult{}, port.ErrLedgerSeqConflict
}
