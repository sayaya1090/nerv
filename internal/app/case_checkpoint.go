package app

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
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
	s.cleanEphemeralHarnessBookkeeping(saveCtx, workCell.Path)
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
// sorted in ascending order of their latest ledger sequence number, along with the latest ledger seq inspected.
func (s *Service) listPendingCaseCheckpoints(ctx context.Context, caseID string) ([]caseCheckpoint, int64, error) {
	evs, err := s.store.ReadCase(ctx, caseID, 0)
	if err != nil {
		return nil, 0, err
	}
	return pendingCheckpointsFromEvents(evs)
}

func pendingCheckpointsFromEvents(evs []ledger.Event) ([]caseCheckpoint, int64, error) {
	type ckptKey struct {
		step, seat, session, repo, branch string
	}
	type ckptEntry struct {
		cp  caseCheckpoint
		seq int64
	}
	latest := make(map[ckptKey]ckptEntry)
	var seq int64
	for _, ev := range evs {
		seq = ev.Seq
		// A successful transfer retires only the matching earlier checkpoint.
		// The original event remains available to revalidate the receipt.
		if ev.Type == ledger.PeerWorkUpdated && ev.Actor.Kind == "coordinator" && ev.Actor.ID == "nerv" {
			var p PeerWork
			if json.Unmarshal(ev.Data, &p) == nil && p.Publication != nil && p.Publication.PR == 0 && p.Publication.Verification == "passed" && p.Publication.ReviewRun != "" && p.Publication.Verifier == p.From && p.From != p.To && strings.HasPrefix(p.Publication.Recovery.TransferDecision, transferPrefix) {
				cp := transferCheckpoint(p)
				key := ckptKey{cp.Step, cp.Seat, cp.Session, cp.Repo, cp.Branch}
				if latest[key].cp == cp {
					delete(latest, key)
				}
			}
		}
		if ev.Type != ledger.CellCheckpoint {
			continue
		}
		var cp caseCheckpoint
		if err := json.Unmarshal(ev.Data, &cp); err != nil {
			return nil, 0, err
		}
		key := ckptKey{step: cp.Step, seat: cp.Seat, session: cp.Session, repo: cp.Repo, branch: cp.Branch}
		latest[key] = ckptEntry{cp: cp, seq: ev.Seq}
	}
	entries := make([]ckptEntry, 0, len(latest))
	for _, entry := range latest {
		if strings.TrimSpace(entry.cp.Head) != "" {
			entries = append(entries, entry)
		}
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].seq < entries[j].seq
	})
	pending := make([]caseCheckpoint, 0, len(entries))
	for _, entry := range entries {
		pending = append(pending, entry.cp)
	}
	return pending, seq, nil
}

// pendingCaseCheckpoint returns the most recent outstanding checkpoint (by last ledger sequence)
// and the ledger revision inspected.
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

// clearCaseCheckpointsForScope clears only the pending checkpoints for caseID matching (step, repo, branch)
// whose commits are proven to be included in integratedSHA. Any divergent or newer checkpoint that is not
// an ancestor of integratedSHA is preserved so unintegrated edits are never silently dropped.
func (s *Service) clearCaseCheckpointsForScope(ctx context.Context, c *caseflow.Case, current caseCheckpoint, integratedSHA string) error {
	pending, _, err := s.listPendingCaseCheckpoints(ctx, c.ID)
	if err != nil {
		return err
	}
	targetSHA := strings.TrimSpace(integratedSHA)
	ancChecker, hasAncChecker := s.cells.(interface {
		IsAncestor(ctx context.Context, repoID, ancestorSHA, descendantSHA string) (bool, error)
	})
	clearedAny := false
	for _, cp := range pending {
		if cp.Step != current.Step || cp.Repo != current.Repo || cp.Branch != current.Branch {
			continue
		}
		cpHead := strings.TrimSpace(cp.Head)
		included := false
		switch {
		case targetSHA != "" && cpHead == targetSHA:
			included = true
		case hasAncChecker && targetSHA != "" && cpHead != "":
			ok, ancErr := ancChecker.IsAncestor(ctx, cp.Repo, cpHead, targetSHA)
			if ancErr != nil {
				log.Printf("warn: clearCaseCheckpointsForScope(%s): ancestry check for %s -> %s failed (%v); preserving checkpoint", c.ID, shortSHA(cpHead), shortSHA(targetSHA), ancErr)
				included = false
			} else {
				included = ok
			}
		case !hasAncChecker:
			// Non-git test stubs without ancestry support only clear the active checkpoint's own key/head.
			included = (cp.Seat == current.Seat && cp.Session == current.Session) ||
				(strings.TrimSpace(current.Head) != "" && cpHead == strings.TrimSpace(current.Head))
		}
		if !included {
			continue
		}
		cleared := cp
		if err := cleared.record(ctx, s, c, port.Cell{}); err != nil {
			return err
		}
		clearedAny = true
	}
	if clearedAny {
		s.pruneCaseWorkBranchesBestEffort(context.WithoutCancel(ctx), c.ID)
	}
	return nil
}

// pruneCaseWorkBranchesBestEffort removes leftover non-checked-out nerv/work/<caseID>-* branches
// after a case completes, pushes a PR, or integrates its checkpoints.
func (s *Service) pruneCaseWorkBranchesBestEffort(ctx context.Context, caseID string) {
	if s.cells == nil || strings.TrimSpace(caseID) == "" {
		return
	}
	pruner, ok := s.cells.(interface {
		PruneCaseWorkBranches(context.Context, string) error
	})
	if !ok {
		return
	}
	if err := pruner.PruneCaseWorkBranches(ctx, caseID); err != nil {
		log.Printf("warn: pruneCaseWorkBranches(%s): %v", caseID, err)
	}
}

// PruneStaleWorktreesAndBranches sweeps orphaned worktrees and leftover nerv/work/* branches
// belonging to already-terminated, archived, or non-existent cases while preserving active runs
// and in-progress cases.
func (s *Service) PruneStaleWorktreesAndBranches(ctx context.Context) (prunedBranches int, prunedWorktrees int) {
	if s.cells == nil {
		return 0, 0
	}
	// Accept any provider implementing PruneStaleWorkBranches returning a struct with PrunedBranches/PrunedWorktrees
	// (avoids importing internal/adapter/cell from internal/app).
	type stalePruner interface {
		PruneStaleWorkBranches(context.Context, func(caseID string) bool) (int, int, error)
	}
	pruner, ok := s.cells.(stalePruner)
	if !ok {
		return 0, 0
	}
	activeIDs := map[string]bool{}
	for _, run := range s.ListActiveRuns(zone.Secure) {
		if id := strings.TrimSpace(run.CaseID); id != "" {
			activeIDs[id] = true
		}
	}
	if ids, err := s.store.ListCases(ctx); err == nil {
		for _, id := range ids {
			c, lErr := s.LoadCase(ctx, id)
			if lErr != nil || c == nil || c.IsDismissedProposal() {
				continue
			}
			if c.Aborted || c.State == caseflow.Verified || c.State == caseflow.Closed {
				continue
			}
			if s.GetCaseArchive(c.ID, zone.Secure, c.Zone).Archived {
				continue
			}
			activeIDs[c.ID] = true
		}
	}
	b, w, err := pruner.PruneStaleWorkBranches(ctx, func(caseID string) bool {
		return activeIDs[strings.TrimSpace(caseID)]
	})
	if err != nil {
		log.Printf("warn: PruneStaleWorktreesAndBranches: %v", err)
	}
	return b, w
}

func (s *Service) acquireCaseWorkspace(ctx context.Context, c *caseflow.Case, seat archetype.Seat, session, step, branch string) (port.Cell, func(), caseCheckpoint, error) {
	k := caseCheckpoint{Step: step, Seat: seat.SeatID, Session: session, Repo: seat.RepoID, Branch: branch}
	pending, _, err := s.listPendingCaseCheckpoints(ctx, c.ID)
	if err != nil {
		return port.Cell{}, nil, k, err
	}
	sourceSeat := k.Seat
	// Select the latest pending checkpoint by ledger sequence within the same (step, repo, branch)
	// regardless of seat/session, so A -> B -> A -> C reassignments always inherit the newest state.
	for i := len(pending) - 1; i >= 0; i-- {
		cp := pending[i]
		if cp.Step == step && cp.Branch == branch && cp.Repo == k.Repo {
			k.Base = cp.Base
			k.Head = cp.Head
			sourceSeat = cp.Seat
			break
		}
	}
	base := branch
	r, lookupErr := s.worktreeRelease(ctx, c, seat.RepoID)
	if lookupErr != nil {
		return port.Cell{}, nil, k, lookupErr
	} else if rb := r.EffectiveReleaseBranch(); rb != "" {
		if branch != rb {
			return port.Cell{}, nil, k, branchMismatch(branch, rb)
		}
		if isPeerChild(c) {
			if seat.Folder != "" {
				return port.Cell{}, nil, k, fmt.Errorf("origin/%s: 직접 폴더 %q 대신 NERV 관리 작업트리에 재할당하세요", rb, seat.Folder)
			}
			base, err = s.peerReleaseTip(ctx, c, seat.RepoID, rb)
		} else {
			base, err = s.ensureRemoteReleaseBranch(ctx, c.WorkspaceID, seat.RepoID, r)
		}
		if err != nil {
			return port.Cell{}, nil, k, err
		}
	} else if k.Head == "" {
		base = s.syncAutoPRBaseRef(ctx, c.WorkspaceID, seat.RepoID, base)
	}
	projection, gateErr := s.loadDependencyProjection(ctx, c)
	if gateErr != nil {
		return port.Cell{}, nil, k, gateErr
	}
	if projection.status[c.ID].pending() > 0 {
		return port.Cell{}, nil, k, ErrDependenciesPending
	}
	git, supported := s.cells.(port.ReleaseWorkspace)
	managed := r.EffectiveReleaseBranch() != "" && !isPeerChild(c) && seat.Folder == "" && seat.Zone == zone.Secure && supported
	if !managed && k.Head != "" && r.EffectiveReleaseBranch() != "" && k.Base != base && !isPeerChild(c) {
		return port.Cell{}, nil, k, fmt.Errorf("cannot reconcile checkpoint %s with %s", k.Head, base)
	}
	if len(projection.all[c.ID]) > 0 && (seat.Folder != "" || (k.Head != "" && !managed) || !isHexCommitSHA(base)) {
		return port.Cell{}, nil, k, fmt.Errorf("dependency_base_unconfirmed: %s", branch)
	}
	tip := base
	var prHead string
	if managed && c.BackMerge == nil && r.State.CanDeploy() && !r.PRForbidden() {
		prHead, err = s.openPeerCheckpoint(ctx, c, seat, r)
		if err != nil {
			return port.Cell{}, nil, k, err
		}
	}
	if k.Head == "" {
		k.Head = prHead
	}
	if k.Head != "" && (!managed || k.Base == tip && len(projection.all[c.ID]) == 0) {
		base = k.Head
	}
	var cell port.Cell
	var release func()
	if seat.Folder != "" {
		cell, release, err = s.directSeatFolder(seat)
	} else {
		cell, err = s.createWorkCellForSeat(ctx, seat, c.ID, step, seat.Zone, base)
		if err != nil && k.Head != "" {
			return port.Cell{}, nil, k, fmt.Errorf("미통합 작업 체크포인트(%s, %s, %s) 복원에 실패해 원본을 보존하고 작업을 중단했습니다: %w", k.Step, sourceSeat, shortSHA(k.Head), err)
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
	if isPeerChild(c) && r.EffectiveReleaseBranch() != "" {
		if err != nil {
			return port.Cell{}, nil, k, fmt.Errorf("origin/%s 작업트리 생성 실패: NERV Git 메타데이터 권한 확인 후 재할당하세요: %w", branch, err)
		}
		if err = s.checkPeerCheckout(ctx, cell, r, tip, base); err != nil {
			release()
			return port.Cell{}, nil, k, err
		}
	}
	if err == nil && len(projection.all[c.ID]) > 0 && (!cell.RepoBacked || cell.HeadSHA != base) {
		release()
		return port.Cell{}, nil, k, fmt.Errorf("dependency_checkout_mismatch: %s", branch)
	}
	if managed && err == nil {
		if !cell.RepoBacked || cell.HeadSHA != base || !isHexCommitSHA(tip) {
			release()
			return port.Cell{}, nil, k, fmt.Errorf("release checkout mismatch: %s", tip)
		}
		cell.BaseSHA = tip
		cell.ReleaseCheckout = &port.ReleaseWorktree{Tip: tip, Checkpoint: k.Head, PRHead: prHead}
		// A submitted checkpoint can have the right files but lack the PR
		// parent. Preserve both histories before the next submission.
		var heads []string
		if k.Head != "" && base == tip && k.Head != tip && !s.peerAncestor(ctx, seat.RepoID, k.Head, tip) {
			heads = append(heads, k.Head)
		}
		if prHead != "" && prHead != k.Head && !s.peerAncestor(ctx, seat.RepoID, prHead, tip) && !s.peerAncestor(ctx, seat.RepoID, prHead, k.Head) {
			heads = append(heads, prHead)
		}
		for i, head := range heads {
			var before map[string]string
			if !c.ProtectedPathsAllowed() {
				before = snapshotProtectedCellPaths(cell.Path)
			}
			conflicts, e := git.MergeCheckpoint(ctx, cell, head)
			if e == nil && before != nil {
				if paths := diffProtectedCellPaths(cell.Path, before); len(paths) > 0 {
					e = fmt.Errorf("protected checkpoint changes: %q", paths)
				}
			}
			if e == nil && i+1 < len(heads) {
				if len(conflicts) != 0 {
					// Keep MERGE_HEAD intact. The next assignment starts from the resolved checkpoint.
					cell.ReleaseCheckout.Conflicts = conflicts
					break
				}
				var merged port.Cell
				merged, _, e = s.cells.CommitWorkCell(ctx, cell, "Integrate submitted checkpoint before case PR")
				if e == nil {
					cell = merged
				}
			}
			if e != nil {
				_ = s.cells.Cleanup(context.WithoutCancel(ctx), cell)
				return port.Cell{}, nil, k, fmt.Errorf("checkpoint %s on %s: %w", head, tip, e)
			}
			cell.ReleaseCheckout.Conflicts = conflicts
		}
	} else if k.Head != "" && err == nil {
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
