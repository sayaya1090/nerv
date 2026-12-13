package app

import (
	"context"
	"encoding/json"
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
	Base           string `json:"base,omitempty"`
	Head           string `json:"head,omitempty"`
	WorktreeClosed bool   `json:"worktree_closed,omitempty"`
}

func (k *caseCheckpoint) record(ctx context.Context, s *Service, c *caseflow.Case, cell port.Cell) error {
	k.Head, k.Base = strings.TrimSpace(cell.HeadSHA), strings.TrimSpace(cell.BaseSHA)
	if k.Head == "" {
		k.WorktreeClosed = false
	}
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
	worktreeClosed bool,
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
	prevHead := strings.TrimSpace(checkpoint.Head)
	checkpoint.WorktreeClosed = worktreeClosed || (checkpoint.WorktreeClosed && prevHead != "" && strings.TrimSpace(committedCell.HeadSHA) == prevHead)
	if err := checkpoint.record(saveCtx, s, c, committedCell); err != nil {
		log.Printf("warn: record cell checkpoint for %s (%s): %v", c.ID, committedCell.HeadSHA, err)
	}
	return committedCell, true
}

// pendingCaseCheckpoint returns the outstanding checkpoint and the ledger revision inspected.
func (s *Service) pendingCaseCheckpoint(ctx context.Context, caseID string) (caseCheckpoint, int64, error) {
	evs, err := s.store.ReadCase(ctx, caseID, 0)
	if err != nil {
		return caseCheckpoint{}, 0, err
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
			return caseCheckpoint{}, 0, err
		}
		key := ckptKey{step: cp.Step, seat: cp.Seat, session: cp.Session, repo: cp.Repo, branch: cp.Branch}
		if _, seen := latest[key]; !seen {
			order = append(order, key)
		}
		latest[key] = cp
	}
	for i := len(order) - 1; i >= 0; i-- {
		cp := latest[order[i]]
		if strings.TrimSpace(cp.Head) != "" {
			return cp, seq, nil
		}
	}
	return caseCheckpoint{}, seq, nil
}

func (s *Service) acquireCaseWorkspace(ctx context.Context, c *caseflow.Case, seat archetype.Seat, session, step, branch string) (port.Cell, func(), caseCheckpoint, error) {
	k := caseCheckpoint{Step: step, Seat: seat.SeatID, Session: session, Repo: seat.RepoID, Branch: branch}
	evs, err := s.store.ReadCase(ctx, c.ID, 0)
	if err != nil {
		return port.Cell{}, nil, k, err
	}
	for i := len(evs) - 1; i >= 0; i-- {
		if evs[i].Type != ledger.CellCheckpoint {
			continue
		}
		var cp caseCheckpoint
		if err := json.Unmarshal(evs[i].Data, &cp); err != nil {
			return port.Cell{}, nil, k, err
		}
		if cp.Step == step && cp.Seat == k.Seat && cp.Session == session && cp.Branch == branch && cp.Repo == k.Repo {
			k = cp
			break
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
