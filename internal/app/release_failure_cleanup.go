package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

// The external reference alone can also be supplied on an ordinary case.
// Require the generated failure report and the original release scope.
func releaseFixFor(c *caseflow.Case, r delivery.Release) bool {
	if c == nil || c.WorkspaceID != r.WorkspaceID || c.Zone != r.Zone || (c.TargetReleaseID != "" && c.TargetReleaseID != r.ReleaseID) {
		return false
	}
	id, ms, _, ok := ParseReleaseFailureExternalRef(c.ExternalRef)
	return ok && id == r.ReleaseID && strings.HasPrefix(c.Details, "## 릴리즈 실패 정보\n- **Release ID**: `"+id+"`\n") && strings.Contains(c.Details, "\n- **Milestone**: `"+ms+"`\n")
}

// Only a ledger with no execution or change evidence is safe to retire.
// In particular a missing PR alone says nothing about unpushed work.
func (s *Service) idleReleaseFix(ctx context.Context, c *caseflow.Case, events []ledger.Event, r delivery.Release) bool {
	if !releaseFixFor(c, r) || len(events) == 0 || events[0].Type != ledger.CaseOpened || c.Aborted || c.Interrupted || c.HandoffResult != nil ||
		len(c.PullRequests)+len(c.ExternalPRRefs)+len(c.ExternalPRURLs) > 0 || hasUnresolvedBlockingDecision(c) {
		return false
	}
	for _, pin := range r.PinnedPRs {
		if pin.CaseID == "" || pin.CaseID == c.ID {
			return false
		}
	}
	for _, ev := range events {
		switch ev.Type {
		case ledger.CaseOpened:
			var opened caseOpenedPayload
			if json.Unmarshal(ev.Data, &opened) != nil || opened.TargetReleaseID != r.ReleaseID || !opened.AutoMergeOnVerify || opened.ExternalRef != c.ExternalRef {
				return false
			}
		case ledger.HillMoved:
			var mv hillMovedPayload
			if json.Unmarshal(ev.Data, &mv) != nil || mv.To == caseflow.CellRunning || mv.To == caseflow.Integrating || mv.To == caseflow.GateChecking {
				return false
			}
		case ledger.CellCheckpoint, ledger.CellCompleted, ledger.CasePRLinked, ledger.AssignmentResultSubmitted, ledger.PeerWorkUpdated:
			return false
		}
	}
	if slices.ContainsFunc(s.ListActiveRuns(zone.Secure), func(run ActiveRunInfo) bool { return run.CaseID == c.ID }) {
		return false
	}
	if s.cells != nil {
		inspector, ok := s.cells.(interface {
			HasCaseWork(context.Context, string, string) (bool, error)
		})
		if !ok {
			return false
		}
		if found, err := inspector.HasCaseWork(ctx, c.ID, casePRBranchName(c.ID)); err != nil || found {
			return false
		}
	}
	// A corrupt or unreadable file is not evidence of an empty work history.
	if s.stateRoot != "" {
		for _, z := range []zone.Zone{zone.Secure, zone.Open} {
			if z == zone.Open && c.Zone != z {
				continue
			}
			if _, err := os.Lstat(s.caseOutputFilePath(z, c.ID)); !errors.Is(err, os.ErrNotExist) {
				return false
			}
		}
	} else if len(s.CaseAgentOutputsForLoaded(c, zone.Secure, nil)) > 0 {
		return false
	}
	s.inquiryMu.Lock()
	rows, err := s.readStepRows(c.ID, c.Zone)
	s.inquiryMu.Unlock()
	active, _ := splitStepRows(rows)
	return err == nil && unfinishedTodoReason(active) == ""
}

// CleanupObsoleteReleaseFailureTriageCases also repairs closed cases left in
// scope by earlier versions. Never advance a plan from a stale observation.
func (s *Service) CleanupObsoleteReleaseFailureTriageCases(ctx context.Context, id, binding string) ([]string, error) {
	s.releaseMu.Lock()
	defer s.releaseMu.Unlock()
	return s.cleanupReleaseFixesLocked(ctx, id, binding, nil)
}

// A restart can happen between closure, exclusion and archival. Discover
// closed cases from their original references, including manually removed ones.
func (s *Service) recoverClosedReleaseFixes(ctx context.Context, rels map[string]delivery.Release) {
	ids, err := s.store.ListCases(ctx)
	if err != nil {
		log.Printf("release fix recovery: %v", err)
		return
	}
	byRelease := map[string][]string{}
	for _, id := range ids {
		if ctx.Err() != nil {
			return
		}
		c, err := s.LoadCase(ctx, id)
		if err != nil || c == nil || c.State != caseflow.Closed {
			continue
		}
		rid, _, _, ok := ParseReleaseFailureExternalRef(c.ExternalRef)
		r, exists := rels[rid]
		if !ok || !exists || !r.State.CanUpdateMilestones() || !releaseFixFor(c, r) {
			continue
		}
		if !slices.Contains(r.IncludedCases, id) && s.GetCaseArchive(id, zone.Secure, c.Zone).Archived {
			continue
		}
		byRelease[rid] = append(byRelease[rid], id)
	}
	for rid, ids := range byRelease {
		s.releaseMu.Lock()
		_, err := s.cleanupReleaseFixesLocked(ctx, rid, "", ids)
		s.releaseMu.Unlock()
		if err != nil {
			log.Printf("release fix recovery %s: %v", rid, err)
		}
	}
}

// Caller holds releaseMu. Only a candidate advance can close an unstarted
// case. The periodic pass operates exclusively on already closed cases.
func (s *Service) cleanupReleaseFixesLocked(ctx context.Context, id, binding string, ids []string) ([]string, error) {
	snap, err := s.loadReleaseGlobalSnapshot(ctx)
	if err != nil {
		return nil, err
	}
	r, ok := snap.releases[id]
	if !ok || !r.State.CanUpdateMilestones() || s.checkZoneAllowedByTier(r.Zone) != nil || s.GetReleaseArchive(id, zone.Secure, r.Zone).Archived {
		return nil, nil
	}
	if ids == nil {
		if binding == "" || binding != releaseCandidateBinding(r) {
			return nil, nil
		}
		ids, err = s.store.ListCases(ctx)
		if err != nil {
			return nil, err
		}
	}
	var cleaned []string
	var failures error
	for _, cid := range ids {
		c, err := s.LoadCase(ctx, cid)
		if err != nil {
			failures = errors.Join(failures, err)
			continue
		}
		if !releaseFixFor(c, r) {
			continue
		}
		c, events, err := s.LoadCaseWithEvents(ctx, cid)
		if err != nil {
			failures = errors.Join(failures, err)
			continue
		}
		if c.State != caseflow.Closed && !s.idleReleaseFix(ctx, c, events, r) {
			continue
		}
		_, _, old, _ := ParseReleaseFailureExternalRef(c.ExternalRef)
		archived := s.GetCaseArchive(cid, zone.Secure, c.Zone).Archived
		seq := events[len(events)-1].Seq
		actor := ledger.Actor{Kind: "system", ID: "release_ci"}
		if c.State != caseflow.Closed {
			if binding == "" || old == shortReleaseBinding(binding) || archived || !slices.Contains(r.IncludedCases, cid) ||
				(c.State != caseflow.Triage && (c.State != caseflow.Investigating || c.EvidenceSecured)) {
				continue
			}
			reason := fmt.Sprintf("release %s candidate_sha advanced to %s", id, shortReleaseBinding(binding))
			move, _ := json.Marshal(hillMovedPayload{From: c.State, To: caseflow.Closed, Reason: reason})
			closeData, _ := json.Marshal(map[string]string{"resolution": "superseded", "reason": reason, "superseded_candidate": shortReleaseBinding(binding)})
			if err := s.appendCaseIfSeq(ctx, cid, seq, ledger.Event{Type: ledger.HillMoved, CaseID: cid, Zone: c.Zone, Actor: actor, Data: move}, ledger.Event{Type: ledger.CaseClosed, CaseID: cid, Zone: c.Zone, Actor: actor, Data: closeData}); err != nil {
				failures = errors.Join(failures, err)
				continue
			}
		}
		if !slices.Contains(r.IncludedCases, cid) && archived {
			continue
		}
		if err := s.retireClosedReleaseFix(ctx, id, cid); err != nil {
			if errors.Is(err, errReleaseFixHeld) {
				continue
			}
			failures = errors.Join(failures, fmt.Errorf("%s: %w", cid, err))
			continue
		}
		cleaned = append(cleaned, cid)
	}
	if len(cleaned) > 0 {
		s.notifyRuntimeChange(r.Zone)
	}
	return cleaned, failures
}

type guardedCaseStore interface {
	WithCaseSeq(context.Context, string, int64, func() error) error
}

var errReleaseFixHeld = errors.New("release fix has outstanding work or uncertain status")

const releaseFixReason = "PR과 미완료 작업이 없는 종료된 릴리즈 자동 수정 케이스"

// Persist the scope change before archival. If the archive write fails,
// the next pass only needs to perform the missing archive write.
func (s *Service) retireClosedReleaseFix(ctx context.Context, rid, cid string) error {
	guard, ok := s.store.(guardedCaseStore)
	if !ok {
		return errors.New("case sequence guard unavailable")
	}
	snap, err := s.loadReleaseGlobalSnapshot(ctx)
	if err != nil {
		return err
	}
	r := snap.releases[rid]
	c, events, err := s.LoadCaseWithEvents(ctx, cid)
	if err != nil {
		return err
	}
	if !r.State.CanUpdateMilestones() || s.checkZoneAllowedByTier(r.Zone) != nil || s.GetReleaseArchive(rid, zone.Secure, r.Zone).Archived || c == nil || c.State != caseflow.Closed || !s.idleReleaseFix(ctx, c, events, r) {
		return errReleaseFixHeld
	}
	seq := events[len(events)-1].Seq
	included := slices.Contains(r.IncludedCases, cid)
	if included {
		if err := s.requireUnusedVersion(ctx, r); err != nil {
			return errReleaseFixHeld
		}
		r.IncludedCases = slices.DeleteFunc(slices.Clone(r.IncludedCases), func(id string) bool { return id == cid })
		if r.Deployment.DeployCaseID == cid {
			r.Deployment.DeployCaseID = ""
			if len(r.IncludedCases) > 0 {
				r.Deployment.DeployCaseID = r.IncludedCases[0]
			}
		}
	}
	s.archiveMu.Lock()
	archived := s.GetCaseArchive(cid, zone.Secure, c.Zone).Archived
	scopeWritten := false
	err = guard.WithCaseSeq(ctx, cid, seq, func() error {
		if included {
			raw, err := json.Marshal(struct {
				delivery.Release
				Excluded string `json:"excluded_fix_case"`
				Reason   string `json:"exclusion_reason"`
			}{r, cid, releaseFixReason})
			if err != nil {
				return err
			}
			if err := s.appendGlobalIfSeq(ctx, r.Zone, snap.seqByZone[r.Zone], ledger.Event{Type: ledger.ReleasePlanned, Zone: r.Zone, Actor: ledger.Actor{Kind: "system", ID: "release_ci"}, Data: raw}); err != nil {
				return err
			}
			scopeWritten = true
		}
		if archived {
			return nil
		}
		// Archive only this case, without pruning branches or cascading to issues.
		_, err := s.persistArchiveMeta(c, CaseArchiveMeta{CaseID: cid, Archived: true, Reason: releaseFixReason})
		return err
	})
	s.archiveMu.Unlock()
	if scopeWritten {
		_, _ = s.publishReleaseDeliverable(ctx, r)
	}
	return err
}
