package app

import (
	"context"
	"encoding/json"
	"log"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/port"
)

// A paused step can own edits that have not been integrated. Only a matching assignment
// resumes that checkpoint, even when a different case uses the same resident session.
type caseCheckpoint struct {
	Step    string `json:"step"`
	Seat    string `json:"seat"`
	Session string `json:"session"`
	Repo    string `json:"repo"`
	Branch  string `json:"branch"`
	Base    string `json:"base,omitempty"`
	Head    string `json:"head,omitempty"`
}

func (k caseCheckpoint) record(ctx context.Context, s *Service, c *caseflow.Case, cell port.Cell) error {
	k.Head, k.Base = cell.HeadSHA, cell.BaseSHA
	data, err := json.Marshal(k)
	if err != nil {
		return err
	}
	_, err = s.store.AppendCase(ctx, c.ID, ledger.Event{Type: ledger.CellCheckpoint, CaseID: c.ID, Zone: c.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: data})
	return err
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
	}
	return cell, release, k, err
}
