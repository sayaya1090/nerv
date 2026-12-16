package app

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/port"
)

// A paused step can own edits that have not been integrated. Only a matching assignment
// resumes that checkpoint, even when a different case uses the same resident session.
type caseCheckpoint struct {
	Step           string `json:"step"`
	Seat           string `json:"seat"`
	Session        string `json:"session"`
	Repo           string `json:"repo"`
	Branch         string `json:"branch"`
	Base    string `json:"base,omitempty"`
	Head    string `json:"head,omitempty"`
}

func (k *caseCheckpoint) record(ctx context.Context, s *Service, c *caseflow.Case, cell port.Cell) error {
	k.Head, k.Base = strings.TrimSpace(cell.HeadSHA), strings.TrimSpace(cell.BaseSHA)
	data, err := json.Marshal(k)
	if err != nil {
		return err
	}
	_, err = s.store.AppendCase(ctx, c.ID, ledger.Event{Type: ledger.CellCheckpoint, CaseID: c.ID, Zone: c.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: data})
	return err
}

// checkpointDirtyWorkCell commits any uncommitted edits in a repo-backed work cell and
// persists a durable ledger.CellCheckpoint before pausing, interrupting, or failing a turn.
// Using WithoutCancel ensures work is preserved even when the turn context timed out or was cancelled.
func (s *Service) checkpointDirtyWorkCell(
	ctx context.Context,
	c *caseflow.Case,
	workCell port.Cell,
	checkpoint *caseCheckpoint,
	commitMsg string,
) (port.Cell, bool) {
	if !workCell.RepoBacked || s.cells == nil || checkpoint == nil {
		return workCell, false
	}
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	cleanEphemeralHarnessBookkeeping(workCell.Path)
	committedCell, changed, cErr := s.cells.CommitWorkCell(saveCtx, workCell, commitMsg)
	if cErr != nil {
		log.Printf("warn: checkpoint commit work cell for %s (%s): %v", c.ID, workCell.Path, cErr)
		return workCell, false
	}
	if !cellHasCommittedChanges(committedCell, changed) || strings.TrimSpace(committedCell.HeadSHA) == "" {
		return committedCell, false
	}
	if err := checkpoint.record(saveCtx, s, c, committedCell); err != nil {
		log.Printf("warn: record cell checkpoint for %s (%s): %v", c.ID, committedCell.HeadSHA, err)
	}
	return committedCell, true
}

// listPendingCaseCheckpoints returns all outstanding (Head != "") checkpoints for caseID
// in chronological order of their key's first appearance, along with the latest ledger seq inspected.
func (s *Service) listPendingCaseCheckpoints(ctx context.Context, caseID string) ([]caseCheckpoint, int64, error) {
	evs, err := s.store.ReadCase(ctx, caseID, 0)
	if err != nil {
		return nil, 0, err
	}
	type ckptKey struct {
		step, seat, session, repo, branch string
	}
	latest := make(map[ckptKey]caseCheckpoint)
	var order []ckptKey
	var seq int64
	for _, ev := range evs {
		seq = ev.Seq
		if ev.Type != ledger.CellCheckpoint {
			continue
		}
		var cp caseCheckpoint
		if err := json.Unmarshal(ev.Data, &cp); err != nil {
			return nil, 0, err
		}
		key := ckptKey{step: cp.Step, seat: cp.Seat, session: cp.Session, repo: cp.Repo, branch: cp.Branch}
		if _, seen := latest[key]; !seen {
			order = append(order, key)
		}
		latest[key] = cp
	}
	var pending []caseCheckpoint
	for _, key := range order {
		cp := latest[key]
		if strings.TrimSpace(cp.Head) != "" {
			pending = append(pending, cp)
		}
	}
	return pending, seq, nil
}

// pendingCaseCheckpoint returns the most recent outstanding checkpoint and the ledger revision inspected.
func (s *Service) pendingCaseCheckpoint(ctx context.Context, caseID string) (caseCheckpoint, int64, error) {
	pending, seq, err := s.listPendingCaseCheckpoints(ctx, caseID)
	if err != nil {
		return caseCheckpoint{}, 0, err
	}
	if len(pending) > 0 {
		return pending[len(pending)-1], seq, nil
	}
	return caseCheckpoint{}, seq, nil
}

// clearCaseCheckpointsForScope clears all pending checkpoints for caseID matching (step, repo, branch),
// including superseded checkpoints left behind by previous seats or sessions after reassignment.
func (s *Service) clearCaseCheckpointsForScope(ctx context.Context, c *caseflow.Case, step, repo, branch string) error {
	pending, _, err := s.listPendingCaseCheckpoints(ctx, c.ID)
	if err != nil {
		return err
	}
	for _, cp := range pending {
		if cp.Step == step && cp.Repo == repo && cp.Branch == branch {
			cleared := cp
			if err := cleared.record(ctx, s, c, port.Cell{}); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Service) acquireCaseWorkspace(ctx context.Context, c *caseflow.Case, seat archetype.Seat, session, step, branch string) (port.Cell, func(), caseCheckpoint, error) {
	k := caseCheckpoint{Step: step, Seat: seat.SeatID, Session: session, Repo: seat.RepoID, Branch: branch}
	pending, _, err := s.listPendingCaseCheckpoints(ctx, c.ID)
	if err != nil {
		return port.Cell{}, nil, k, err
	}
	inheritedFromOtherSeat := false
	for i := len(pending) - 1; i >= 0; i-- {
		cp := pending[i]
		if cp.Step == step && cp.Seat == k.Seat && cp.Session == session && cp.Branch == branch && cp.Repo == k.Repo {
			k = cp
			break
		}
	}
	// If this (seat, session) has no pending checkpoint of its own, inherit the most recent
	// pending checkpoint for the same (step, repo, branch) left by a prior seat/session so
	// reassigned work seamlessly continues from uncommitted progress.
	if k.Head == "" {
		for i := len(pending) - 1; i >= 0; i-- {
			cp := pending[i]
			if cp.Step == step && cp.Branch == branch && cp.Repo == k.Repo {
				k.Base = cp.Base
				k.Head = cp.Head
				inheritedFromOtherSeat = true
				break
			}
		}
	}
	base := branch
	if k.Head != "" {
		base = k.Head
	} else {
		base = s.syncAutoPRBaseRef(ctx, c.WorkspaceID, seat.RepoID, base)
	}
	var cell port.Cell
	var release func()
	if seat.Folder != "" {
		cell, release, err = s.directSeatFolder(seat)
	} else {
		cell, err = s.createWorkCellForSeat(ctx, seat, c.ID, step, seat.Zone, base)
		if err != nil && inheritedFromOtherSeat {
			log.Printf("warn: acquireCaseWorkspace(%s): inherited checkpoint %s unavailable (%v); falling back to %s", c.ID, shortSHA(k.Head), err, branch)
			k.Base = ""
			k.Head = ""
			fallbackBase := s.syncAutoPRBaseRef(ctx, c.WorkspaceID, seat.RepoID, branch)
			cell, err = s.createWorkCellForSeat(ctx, seat, c.ID, step, seat.Zone, fallbackBase)
		}
		release = func() {
			cleanupCtx := context.WithoutCancel(ctx)
			if p, ok := s.cells.(interface {
				ReleaseCaseWorktree(context.Context, port.Cell) error
			}); ok && cell.RepoBacked {
				if err := p.ReleaseCaseWorktree(cleanupCtx, cell); err != nil {
					log.Printf("warn: release case worktree %s (%s): %v", cell.Branch, cell.Path, err)
				}
				return
			}
			_ = s.cells.Cleanup(cleanupCtx, cell)
		}
	}
	if k.Head != "" && err == nil {
		cell.BaseSHA = k.Base
		if strings.TrimSpace(cell.HeadSHA) == "" {
			cell.HeadSHA = k.Head
		}
	}
	return cell, release, k, err
}

// turnHaltReason classifies every non-happy-path exit from single-run or multi-step
// autonomous case execution so checkpoint persistence vs discard policy lives in one place.
type turnHaltReason int

const (
	turnHaltProtectedTampered    turnHaltReason = iota // Security invariant: discard worktree, NEVER checkpoint.
	turnHaltShutdown                                   // Context cancelled/shutdown: checkpoint if writable, pauseCaseForShutdown.
	turnHaltManagerInterrupt                           // Operator interrupted turn: checkpoint if writable, return ErrManagerInterrupted.
	turnHaltCaseBlockedOrAborted                       // Blocking decision (checkpoint) vs aborted case (discard).
	turnHaltTimeExhausted                              // Case time budget exhausted: checkpoint if writable, pauseForCaseTime.
	turnHaltExecFailed                                 // Generic turn execution error: checkpoint if writable, escalate failure.
)

type turnHaltRequest struct {
	Reason         turnHaltReason
	Case           *caseflow.Case
	FreshCase      *caseflow.Case
	Seat           archetype.Seat
	SessionID      string
	WorkCell       port.Cell
	Checkpoint     *caseCheckpoint
	CanWrite       bool
	CommitMessage  string
	MinutesElapsed int
	TimePauseSpent int
	LiveSnapshot   string
	OutputText     string
	ExecErr        error
	FailureMessage string
	ReturnErr      error
	BeforeReturn   func()
}

// finalizeHaltedTurn is the single decision point for all halted/failed autonomous turns
// across both single-run and multi-step execution. It enforces which halt reasons preserve
// a durable ledger.CellCheckpoint vs which MUST discard uncommitted worktree edits
// (protected path tampering and aborted cases).
func (s *Service) finalizeHaltedTurn(ctx context.Context, req turnHaltRequest) (AutonomousSolveResult, error) {
	shouldCheckpoint := req.CanWrite && req.WorkCell.RepoBacked
	switch req.Reason {
	case turnHaltProtectedTampered:
		// Security invariant: tampered protected-path edits must never be committed or checkpointed.
		shouldCheckpoint = false
	case turnHaltCaseBlockedOrAborted:
		if req.FreshCase != nil && req.FreshCase.Aborted {
			shouldCheckpoint = false
		}
	}
	if shouldCheckpoint {
		req.WorkCell, _ = s.checkpointDirtyWorkCell(ctx, req.Case, req.WorkCell, req.Checkpoint, req.CommitMessage)
	}
	if req.BeforeReturn != nil {
		req.BeforeReturn()
	}
	switch req.Reason {
	case turnHaltProtectedTampered:
		escRes, _ := s.escalateAutonomousSolveFailure(ctx, req.Case, req.Seat, req.SessionID, req.MinutesElapsed, req.FailureMessage)
		return escRes, req.ReturnErr
	case turnHaltManagerInterrupt:
		return AutonomousSolveResult{}, fmt.Errorf("%w: %v", ErrManagerInterrupted, req.ExecErr)
	case turnHaltShutdown:
		bgCtx, bgCancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer bgCancel()
		_, _ = s.pauseCaseForShutdown(bgCtx, req.Case, req.Seat.SeatID, req.SessionID, req.MinutesElapsed, ShutdownPauseReason, req.LiveSnapshot)
		return AutonomousSolveResult{}, ctx.Err()
	case turnHaltCaseBlockedOrAborted:
		state := req.Case.State
		if req.FreshCase != nil {
			state = req.FreshCase.State
		}
		return AutonomousSolveResult{
			CaseID:             req.Case.ID,
			SeatID:             req.Seat.SeatID,
			SessionID:          req.SessionID,
			Mode:               "execute",
			Output:             req.OutputText,
			ResultingHillState: state,
			Steps:              s.ListCaseSteps(req.Case.ID, req.Case.Zone, req.Case.Zone),
		}, nil
	case turnHaltTimeExhausted:
		return s.pauseForCaseTime(ctx, req.Case, req.Seat.SeatID, req.SessionID, req.TimePauseSpent)
	case turnHaltExecFailed:
		return s.escalateAutonomousSolveFailure(ctx, req.Case, req.Seat, req.SessionID, req.MinutesElapsed, req.FailureMessage)
	default:
		return AutonomousSolveResult{}, req.ExecErr
	}
}
