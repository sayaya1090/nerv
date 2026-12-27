package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

// MonitorPeerArchives also covers historical handoffs and a crash between the
// parent archive write and the child write. Never infer ownership from a goal.
func (s *Service) MonitorPeerArchives(ctx context.Context) {
	for ctx.Err() == nil {
		if err := s.recoverPeerArchives(ctx); err != nil && ctx.Err() == nil {
			log.Printf("peer archive recovery: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Minute):
		}
	}
}

func (s *Service) recoverPeerArchives(ctx context.Context) error {
	ids, err := s.store.ListCases(ctx)
	if err != nil {
		return err
	}
	parents := map[string]bool{}
	var candidates []*caseflow.Case
	before := 0
	var errs []error
	for _, id := range ids {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !strings.HasPrefix(id, "CASE-peer-") {
			continue
		}
		child, err := s.LoadCase(ctx, id)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if child.ParentCase == "" || s.checkZoneAllowedByTier(child.Zone) != nil {
			continue
		}
		meta := s.GetCaseArchive(id, child.Zone, child.Zone)
		if !meta.Archived || meta.ArchivedByParent != "" {
			parents[child.ParentCase] = true
			candidates = append(candidates, child)
			if !meta.Archived {
				before++
			}
		}
	}
	for id := range parents {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := s.syncPeerArchives(ctx, id); err != nil {
			errs = append(errs, err)
		}
	}
	after := 0
	for _, c := range candidates {
		if !s.GetCaseArchive(c.ID, c.Zone, c.Zone).Archived {
			after++
		}
	}
	if before != after || len(errs) > 0 {
		log.Printf("peer archive recovery: unarchived before=%d after=%d errors=%d", before, after, len(errs))
	}
	return errors.Join(errs...)
}

func (s *Service) syncPeerArchives(ctx context.Context, parentID string) error {
	s.archiveMu.Lock()
	defer s.archiveMu.Unlock()
	err := s.syncPeerArchivesLocked(ctx, parentID)
	if err != nil {
		log.Printf("peer archive parent=%s: %v", parentID, err)
	}
	return err
}

// Caller holds archiveMu. Only a matching local dispatch AND the child's
// immutable parent link authorize a reversible archive. Never prune worktrees,
// rewrite verification results or acknowledge a pending delivery here.
func (s *Service) syncPeerArchivesLocked(ctx context.Context, parentID string) error {
	parent, events, err := s.LoadCaseWithEvents(ctx, parentID)
	if err != nil {
		return err
	}
	jobs := CasePeerWork(events)
	if len(jobs) == 0 {
		return nil
	}
	if err := s.checkZoneAllowedByTier(parent.Zone); err != nil {
		return err
	}
	archived := s.GetCaseArchive(parent.ID, parent.Zone, parent.Zone).Archived
	terminal := parent.Aborted || parent.State == caseflow.Closed
	var errs []error
	changed, held := 0, 0
	for i, p := range jobs {
		if p.Node != "" || p.ChildCase == "" || p.ChildCase == parentID || p.ChildCase != "CASE-"+p.ID || !strings.HasPrefix(p.ID, "peer-") {
			continue
		}
		retry := peerSuperseded(p, jobs[i+1:])
		meta := s.GetCaseArchive(p.ChildCase, parent.Zone, parent.Zone)
		inherited := meta.ArchivedByParent == parentID
		if meta.Archived && !inherited {
			continue
		}
		want := archived || terminal || retry
		if want == meta.Archived {
			continue
		}
		child, childEvents, err := s.LoadCaseWithEvents(ctx, p.ChildCase)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", p.ChildCase, err))
			continue
		}
		if child.ParentCase != parentID || child.Zone != parent.Zone || child.WorkspaceID != parent.WorkspaceID || child.RemoteHandoff != nil {
			errs = append(errs, fmt.Errorf("%s: handoff identity mismatch", p.ChildCase))
			continue
		}
		owner := ""
		if want {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			// Recheck the parent sequence after loading the child. A new attempt,
			// delivery acknowledgement or reopen invalidates this snapshot.
			delta, readErr := s.store.ReadCase(ctx, parentID, events[len(events)-1].Seq)
			if readErr != nil {
				return readErr
			}
			if len(delta) != 0 {
				log.Printf("peer archive deferred parent=%s child=%s reason=parent changed", parentID, child.ID)
				break
			}
			if reason := s.peerArchiveHold(p, child, terminal || archived, terminal); reason != "" {
				held++
				log.Printf("peer archive deferred parent=%s child=%s status=%s reason=%s", parentID, child.ID, p.Status, reason)
				continue
			}
			// A final failed handoff is discarded, never verified. A later
			// archive write failure is recoverable without another close event.
			if child.State == caseflow.AtRisk && (p.Failed || p.Status == "uncertain" || p.Status == "canceled") {
				if err := s.closeFailedPeer(ctx, child, childEvents[len(childEvents)-1].Seq, p, retry); err != nil {
					errs = append(errs, fmt.Errorf("%s: %w", child.ID, err))
					continue
				}
			}
			if !retry {
				owner = parentID
			}
		}
		if _, err = s.persistArchiveOwner(child, want, owner); err != nil {
			errs = append(errs, err)
			continue
		}
		changed++
		log.Printf("peer archive parent=%s child=%s archived=%t retry=%t delivery=%s failed=%t", parentID, child.ID, want, retry, p.Status, p.Failed)
	}
	if changed > 0 || held > 0 {
		log.Printf("peer archive parent=%s changed=%d deferred=%d", parentID, changed, held)
	}
	if changed > 0 {
		s.notifyRuntimeChange(parent.Zone)
	}
	return errors.Join(errs...)
}

func peerSuperseded(p PeerWork, remaining []PeerWork) bool {
	if !p.Failed && p.Status != "uncertain" {
		return false
	}
	base, _, _ := strings.Cut(p.ID, "-r")
	for _, later := range remaining {
		if later.Node == "" && later.From == p.From && later.FromSession == p.FromSession && later.Step == p.Step && later.ChildCase == "CASE-"+later.ID && strings.HasPrefix(later.ID, base+"-r") {
			return true
		}
	}
	return false
}

func (s *Service) peerArchiveHold(p PeerWork, child *caseflow.Case, stop, terminal bool) string {
	for _, run := range s.ListActiveRuns(zone.Secure) {
		if run.CaseID != child.ID {
			continue
		}
		if stop && run.Mode == "peer" && run.TaskID == p.ID && run.Zone == child.Zone {
			s.activeRunsMu.Lock()
			entry, ok := s.activeRuns[run.RunID]
			s.activeRunsMu.Unlock()
			if ok && entry.info.CaseID == child.ID && entry.info.TaskID == p.ID && entry.cancel != nil {
				entry.cancel()
			} else if !ok {
				// A worker in another process observes this marker in registerActiveRun.
				_, _, path := s.activeRunPaths(run.RunID)
				if path != "" {
					if err := os.WriteFile(path, []byte("interrupt\n"), 0600); err != nil {
						return fmt.Sprintf("cancel signal: %v", err)
					}
				}
			}
		}
		return "active run"
	}
	return peerDeliveryHold(p, child, terminal)
}

func peerDeliveryHold(p PeerWork, child *caseflow.Case, terminal bool) string {
	for _, d := range child.Decisions {
		if !d.Resolved {
			return "pending decision"
		}
	}
	if p.ResumePending {
		return "resume pending"
	}
	switch p.Status {
	case "delivered", "completed", "done", "canceled", "uncertain":
	case "returned", "delivering":
		// A closed parent cannot consume a late answer. Keep both durable copies
		// and the actual delivery state. A reversible archive alone can resume.
		if !terminal || child.HandoffResult == nil || child.HandoffResult.Text != p.Result || child.HandoffResult.Commit != p.SHA || child.HandoffResult.Failed != p.Failed {
			return "unconfirmed delivery"
		}
	default:
		return "unfinished handoff"
	}
	if child.HandoffResult != nil && p.Status == "delivered" && (child.HandoffResult.Text != p.Result || child.HandoffResult.Commit != p.SHA || child.HandoffResult.Failed != p.Failed) {
		return "child and delivery evidence differ"
	}
	if child.State != caseflow.Verified && child.State != caseflow.AtRisk && child.State != caseflow.Closed && !child.Aborted {
		return "unfinished child"
	}
	return ""
}

// The sequence guard preserves any concurrent late result, reassignment or decision.
// The original HandoffResult and all evidence remain on the child's ledger.
func (s *Service) closeFailedPeer(ctx context.Context, child *caseflow.Case, seq int64, p PeerWork, retry bool) error {
	reason := "handoff parent closed or archived"
	if retry {
		reason = "handoff superseded by retry"
	}
	move, err := json.Marshal(hillMovedPayload{From: child.State, To: caseflow.Closed, Reason: reason})
	if err != nil {
		return err
	}
	closure, err := json.Marshal(map[string]string{"resolution": "discarded", "reason": reason, "parent_case": child.ParentCase, "handoff_id": p.ID, "delivery_status": p.Status})
	if err != nil {
		return err
	}
	actor := ledger.Actor{Kind: "coordinator", ID: "nerv"}
	return s.appendCaseIfSeq(ctx, child.ID, seq,
		ledger.Event{CaseID: child.ID, Zone: child.Zone, Type: ledger.HillMoved, Actor: actor, Data: move},
		ledger.Event{CaseID: child.ID, Zone: child.Zone, Type: ledger.CaseClosed, Actor: actor, Data: closure})
}
