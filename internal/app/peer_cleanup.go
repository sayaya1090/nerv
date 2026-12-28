package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

// PeerCleanupRow contains no prompt, response or verification payloads.
type PeerCleanupRow struct {
	Child, Parent, State, ParentState, Delivery       string
	Archived, ParentArchived, Failed, Retry, Eligible bool
	Reason                                            string
}

// OfflinePeerCleanup is for a stopped coordinator. The lock serializes CLI
// writers only. A dry run must not reap stale active-run files or cancel work.
func (s *Service) OfflinePeerCleanup(ctx context.Context, workspace, id, expectedParent string, apply bool) (PeerCleanupRow, error) {
	row := PeerCleanupRow{Child: id, Parent: expectedParent}
	if workspace == "" || s.stateRoot == "" || !strings.HasPrefix(id, "CASE-peer-") {
		return row, errors.New("invalid cleanup scope")
	}
	check := func() error {
		if err := s.checkCleanupLedger(id); err != nil {
			return err
		}
		child, ce, err := s.LoadCaseWithEvents(ctx, id)
		if err != nil {
			return err
		}
		if child.Zone != zone.Secure || child.WorkspaceID != workspace || child.RemoteHandoff != nil {
			row.Reason = "outside scope"
			return nil
		}
		row.State = string(child.State)
		if child.ParentCase == "" || child.ParentCase == id || expectedParent != "" && expectedParent != child.ParentCase {
			row.Reason = "parent link mismatch"
			return nil
		}
		row.Parent = child.ParentCase
		row.Archived, err = s.cleanupArchived(id)
		if err != nil {
			return err
		}
		if row.Archived {
			row.Reason = "already archived"
			return nil
		}
		if err := s.checkCleanupLedger(row.Parent); err != nil {
			return err
		}
		parent, pe, err := s.LoadCaseWithEvents(ctx, row.Parent)
		if err != nil {
			return err
		}
		if parent.Zone != child.Zone || parent.WorkspaceID != workspace {
			return errors.New("parent scope mismatch")
		}
		row.ParentState = string(parent.State)
		row.ParentArchived, err = s.cleanupArchived(parent.ID)
		if err != nil {
			return err
		}
		if !row.ParentArchived || !(parent.State == caseflow.Verified || parent.State == caseflow.Closed || parent.Aborted) {
			row.Reason = "parent not finalized and archived"
			return nil
		}
		jobs := CasePeerWork(pe)
		for i, p := range jobs {
			if p.Node != "" || p.ChildCase != id || "CASE-"+p.ID != id {
				continue
			}
			row.Delivery, row.Failed, row.Retry = p.Status, p.Failed, peerSuperseded(p, jobs[i+1:])
			if p.Status == "uncertain" || p.Status == "returned" || p.Status == "delivering" {
				row.Reason = "verify delivery before cleanup"
				return nil
			}
			if reason := peerDeliveryHold(p, child, false); reason != "" {
				row.Reason = reason
				return nil
			}
			if h := child.HandoffResult; h != nil && (h.Text != p.Result || h.Commit != p.SHA || h.Failed != p.Failed) {
				row.Reason = "child and delivery evidence differ"
				return nil
			}
			if child.State == caseflow.AtRisk && !p.Failed && p.Status != "canceled" {
				row.Reason = "no confirmed failure or cancellation"
				return nil
			}
			if err := s.checkCleanupRuns(parent.ID, id); err != nil {
				row.Reason = err.Error()
				return nil
			}
			row.Eligible = true
			if !apply {
				return nil
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			for _, snapshot := range []struct {
				id  string
				seq int64
			}{{id, ce[len(ce)-1].Seq}, {parent.ID, pe[len(pe)-1].Seq}} {
				more, err := s.store.ReadCase(ctx, snapshot.id, snapshot.seq)
				if err != nil {
					return err
				}
				if len(more) != 0 {
					return fmt.Errorf("ledger changed: %s", snapshot.id)
				}
			}
			if child.State == caseflow.AtRisk {
				if err := s.closeFailedPeer(ctx, child, ce[len(ce)-1].Seq, p, row.Retry); err != nil {
					return err
				}
			}
			owner := parent.ID
			if row.Retry {
				owner = ""
			}
			_, err = s.persistArchiveOwner(child, true, owner)
			return err
		}
		row.Reason = "no matching local handoff"
		return nil
	}
	if apply {
		err := withExclusiveFileLock(filepath.Join(s.stateRoot, ".peer-cleanup.lock"), check)
		return row, err
	}
	err := check()
	return row, err
}

// The JSONL reader ignores incomplete trailing records during normal polling.
// Never append a close event behind a partial write from an interrupted worker.
func (s *Service) checkCleanupLedger(id string) error {
	if id == "" || filepath.Base(id) != id || id == "." || id == ".." {
		return errors.New("invalid case ID")
	}
	path := filepath.Join(s.stateRoot, "cases", id, "events.jsonl")
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	var last [1]byte
	if _, err := f.ReadAt(last[:], info.Size()-1); err != nil || last[0] != '\n' {
		return fmt.Errorf("incomplete ledger for %s", id)
	}
	return nil
}

// Bypass cached metadata so a second invocation sees restores and manual archives.
func (s *Service) cleanupArchived(id string) (bool, error) {
	raw, err := os.ReadFile(s.caseArchiveFilePath(zone.Secure, id))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var m CaseArchiveMeta
	if json.Unmarshal(raw, &m) != nil || m.CaseID != id {
		return false, fmt.Errorf("invalid archive metadata for %s", id)
	}
	return m.Archived, nil
}

func (s *Service) checkCleanupRuns(parent, child string) error {
	dir := filepath.Join(s.stateRoot, "active-runs")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return err
		}
		var run persistedActiveRun
		if json.Unmarshal(b, &run) != nil || run.RunID == "" {
			return fmt.Errorf("invalid active run marker %s", e.Name())
		}
		if run.CaseID == parent || run.CaseID == child {
			return fmt.Errorf("active run marker for %s", run.CaseID)
		}
	}
	return nil
}
