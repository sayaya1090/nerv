package app

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type ledgerRootProvider interface {
	Root() string
}

// ledgerProjectionCache maintains incremental in-memory projections for Case streams
// and per-zone Global Release streams so read-heavy endpoints avoid replaying from seq=0
// on every request while remaining safe against truncation, store replacement, and caller mutation.
type ledgerProjectionCache struct {
	decisions decisionCache
	caseMu    sync.RWMutex
	caseStore port.LedgerStore
	cases     map[string]*caseProjectionEntry

	relMu    sync.Mutex
	relStore port.LedgerStore
	releases map[zone.Zone]*zoneReleaseProjectionEntry
}

type caseProjectionEntry struct {
	cursor      port.LedgerCursor
	mu          sync.Mutex
	lastSeq     int64
	fileSize    int64
	hasFileSize bool
	rawEvents   []ledger.Event
	projected   *caseflow.Case
	passedTasks map[string]bool
}

type zoneReleaseProjectionEntry struct {
	cursor      port.LedgerCursor
	mu          sync.Mutex
	lastSeq     int64
	fileSize    int64
	hasFileSize bool
	releases    map[string]delivery.Release
}

func (c *ledgerProjectionCache) caseEntry(store port.LedgerStore, caseID string) *caseProjectionEntry {
	c.caseMu.RLock()
	if c.caseStore == store && c.cases != nil {
		if e := c.cases[caseID]; e != nil {
			c.caseMu.RUnlock()
			return e
		}
	}
	c.caseMu.RUnlock()

	c.caseMu.Lock()
	defer c.caseMu.Unlock()
	if c.caseStore != store || c.cases == nil {
		c.caseStore = store
		c.cases = make(map[string]*caseProjectionEntry)
	}
	e := c.cases[caseID]
	if e == nil {
		e = &caseProjectionEntry{passedTasks: make(map[string]bool)}
		c.cases[caseID] = e
	}
	return e
}

func (c *ledgerProjectionCache) releaseEntry(store port.LedgerStore, targetZone zone.Zone) *zoneReleaseProjectionEntry {
	c.relMu.Lock()
	defer c.relMu.Unlock()
	if c.relStore != store || c.releases == nil {
		c.relStore = store
		c.releases = make(map[zone.Zone]*zoneReleaseProjectionEntry)
	}
	e := c.releases[targetZone]
	if e == nil {
		e = &zoneReleaseProjectionEntry{releases: make(map[string]delivery.Release)}
		c.releases[targetZone] = e
	}
	return e
}

func (c *ledgerProjectionCache) reset() {
	c.caseMu.Lock()
	c.cases = nil
	c.caseStore = nil
	c.caseMu.Unlock()

	c.relMu.Lock()
	c.releases = nil
	c.relStore = nil
	c.relMu.Unlock()
}

func (s *Service) caseLedgerFileSize(caseID string) (int64, bool) {
	rp, ok := s.store.(ledgerRootProvider)
	if !ok {
		return 0, false
	}
	clean := filepath.Base(strings.TrimSpace(caseID))
	if clean == "" || clean == "." || clean == ".." || clean != caseID {
		return 0, false
	}
	info, err := os.Stat(filepath.Join(rp.Root(), "cases", clean, "events.jsonl"))
	if err != nil {
		return 0, false
	}
	return info.Size(), true
}

func (s *Service) globalLedgerFileSize(targetZone zone.Zone) (int64, bool) {
	rp, ok := s.store.(ledgerRootProvider)
	if !ok || !targetZone.Valid() {
		return 0, false
	}
	info, err := os.Stat(filepath.Join(rp.Root(), "ledger", string(targetZone), "global.jsonl"))
	if err != nil {
		return 0, false
	}
	return info.Size(), true
}

func (e *caseProjectionEntry) clearLocked() {
	e.cursor = port.LedgerCursor{}
	e.lastSeq = 0
	e.fileSize = 0
	e.hasFileSize = false
	e.rawEvents = nil
	e.projected = nil
	e.passedTasks = make(map[string]bool)
}

func (e *zoneReleaseProjectionEntry) clearLocked() {
	e.cursor = port.LedgerCursor{}
	e.lastSeq = 0
	e.fileSize = 0
	e.hasFileSize = false
	e.releases = make(map[string]delivery.Release)
}

// loadCaseProjected incrementally updates the per-case projection cache from s.store.ReadCase(ctx, caseID, lastSeq)
// and returns a mutation-safe clone of *caseflow.Case (plus a cloned event slice when withEvents is true).
func (s *Service) loadCaseProjected(ctx context.Context, caseID string, withEvents bool) (*caseflow.Case, []ledger.Event, error) {
	if s.store == nil {
		return nil, nil, fmt.Errorf("case %q not found", caseID)
	}
	entry := s.projCache.caseEntry(s.store, caseID)
	entry.mu.Lock()
	defer entry.mu.Unlock()

	if err := s.syncCaseLocked(ctx, caseID, entry); err != nil {
		return nil, nil, err
	}
	outCase := cloneCase(entry.projected)
	if !withEvents {
		return outCase, nil, nil
	}
	return outCase, slices.Clone(entry.rawEvents), nil
}

func (s *Service) syncCaseLocked(ctx context.Context, caseID string, entry *caseProjectionEntry) error {
	var delta []ledger.Event
	var err error
	var cursor port.LedgerCursor
	if store, ok := s.store.(port.DeltaLedger); ok {
		delta, cursor, err = store.ReadCaseDelta(ctx, caseID, entry.cursor)
		if err != nil {
			return err
		}
		if cursor.Generation != entry.cursor.Generation {
			entry.clearLocked()
		}
	} else {
		curSize, hasSize := s.caseLedgerFileSize(caseID)
		if entry.hasFileSize && (!hasSize || curSize < entry.fileSize) {
			entry.clearLocked()
		}

		delta, err = s.store.ReadCase(ctx, caseID, entry.lastSeq)
		if err != nil {
			return err
		}
		// Detect sequence reversal (e.g. store reset or rewritten stream) and rebuild cleanly from seq=0.
		if entry.lastSeq > 0 && len(delta) > 0 && delta[0].Seq > 0 && delta[0].Seq <= entry.lastSeq {
			entry.clearLocked()
			delta, err = s.store.ReadCase(ctx, caseID, 0)
			if err != nil {
				return err
			}
		}

		entry.fileSize, entry.hasFileSize = curSize, hasSize
	}
	if entry.projected == nil && len(delta) == 0 {
		return fmt.Errorf("case %q not found", caseID)
	}

	if len(delta) > 0 {
		c := entry.projected
		passed := entry.passedTasks
		if passed == nil {
			passed = make(map[string]bool)
		}
		// Apply delta on a working copy if we already have a cached state so a mid-delta error never corrupts cache.
		if c != nil {
			c = cloneCase(c)
			passed = maps.Clone(passed)
		}
		var maxSeq = entry.lastSeq
		for _, ev := range delta {
			if ev.Seq > 0 && ev.Seq <= entry.lastSeq {
				continue
			}
			var applyErr error
			c, applyErr = applyCaseLedgerEvent(caseID, c, passed, ev)
			if applyErr != nil {
				return applyErr
			}
			if ev.Seq > maxSeq {
				maxSeq = ev.Seq
			}
		}
		entry.projected = c
		entry.passedTasks = passed
		entry.rawEvents = append(entry.rawEvents, delta...)
		entry.lastSeq = maxSeq
	}
	entry.cursor = cursor

	if entry.projected == nil {
		return fmt.Errorf("case %q not found or missing case.opened event", caseID)
	}
	return nil
}

func applyCaseLedgerEvent(caseID string, c *caseflow.Case, passedTasks map[string]bool, ev ledger.Event) (*caseflow.Case, error) {
	switch ev.Type {
	case ledger.CaseOpened:
		var p caseOpenedPayload
		if err := json.Unmarshal(ev.Data, &p); err != nil {
			return nil, err
		}
		var err error
		c, err = caseflow.New(caseID, p.Goal, p.Zone, p.MaxMinutes, p.MaxCostUSD)
		if err != nil {
			return nil, err
		}
		if !ev.TS.IsZero() {
			c.CreatedAt = ev.TS.UTC().Format(time.RFC3339Nano)
		}
		c.WorkspaceID = p.WorkspaceID
		c.ProjectID = p.ProjectID
		c.VerificationTarget = p.VerificationTarget
		c.RemoteHandoff = p.RemoteHandoff
		c.ParentCase = p.ParentCase
		c.TargetBranch = p.TargetBranch
		c.Details = p.Details
		c.SeatRecommendation = p.SeatRecommendation
		c.AssignedSeat = p.AssignedSeat
		c.AssignedSession = p.AssignedSession
		c.TargetReleaseID = strings.TrimSpace(p.TargetReleaseID)
		c.AutoMergeOnVerify = p.AutoMergeOnVerify
		c.SourceRoutineID = strings.TrimSpace(p.SourceRoutineID)
		c.SourceRoutineRunID = strings.TrimSpace(p.SourceRoutineRunID)
		c.SourceRoutineTitle = strings.TrimSpace(p.SourceRoutineTitle)
		c.ExternalRef = p.ExternalRef
		c.ExternalURL = p.ExternalURL
		c.ExternalPRRefs = slices.Clone(p.ExternalPRRefs)
		if len(p.ExternalPRURLs) > 0 {
			c.ExternalPRURLs = make(map[string]string, len(p.ExternalPRURLs))
			for k, v := range p.ExternalPRURLs {
				c.ExternalPRURLs[k] = v
			}
		}
	case ledger.HillMoved:
		if c == nil {
			return nil, nil
		}
		var p hillMovedPayload
		if err := json.Unmarshal(ev.Data, &p); err != nil {
			return nil, err
		}
		if p.BackMerge != nil {
			c.BackMerge = p.BackMerge
		}
		if p.HandoffResult != nil {
			hr := *p.HandoffResult
			c.HandoffResult = &hr
		}
		c.State = p.To
		c.Interrupted = p.To == caseflow.Coordinating && (p.Interrupted || ev.Actor == (ledger.Actor{Kind: "manager", ID: "steer"}) || p.Reason == stalledRunRecoveryReason)
		if c.Interrupted || p.To == caseflow.Closed {
			c.ExecutionGeneration = ev.Seq
		}
		if p.To != caseflow.Closed {
			c.Aborted = false
		}
		if p.SeatRecommendation != nil {
			c.SeatRecommendation = p.SeatRecommendation
			c.AssignedSeat, c.AssignedSession = p.AssignedSeat, p.AssignedSession
		}
		if p.AssignedSeat != "" {
			c.AssignedSeat = p.AssignedSeat
		}
		if p.AssignedSession != "" {
			c.AssignedSession = p.AssignedSession
		}
		if p.ResumeTarget != "" {
			c.ResumeTarget = p.ResumeTarget
		}
		if p.SpentMinutes > 0 {
			c.Appetite.SpentMinutes += p.SpentMinutes
		}
		if p.SpentCostUSD > 0 {
			c.Appetite.SpentCostUSD += p.SpentCostUSD
		}
		if p.ExtendMinutes > 0 {
			c.Appetite.MaxMinutes += p.ExtendMinutes
		}
	case ledger.SeatRecommended:
		if c != nil {
			var a caseflow.SeatRecommendation
			if err := json.Unmarshal(ev.Data, &a); err != nil {
				return nil, err
			}
			c.SeatRecommendation = &a
		}
	case ledger.EvidenceRecorded:
		if c != nil {
			var p struct {
				Kind         string `json:"kind"`
				MilestoneID  string `json:"milestone_id"`
				Workflow     string `json:"workflow"`
				ArtifactURI  string `json:"artifact_uri"`
				CandidateSHA string `json:"candidate_sha"`
			}
			if json.Unmarshal(ev.Data, &p) == nil && p.Kind == "release_failure_linked" && strings.TrimSpace(p.MilestoneID) != "" {
				line := formatLinkedReleaseFailureLine(p.MilestoneID, p.Workflow, p.ArtifactURI, p.CandidateSHA)
				if !strings.Contains(c.Details, line) {
					if !strings.Contains(c.Details, "## 연결된 동일 실패 마일스톤") {
						c.Details = strings.TrimRight(c.Details, "\n") + "\n\n## 연결된 동일 실패 마일스톤\n"
					}
					c.Details = strings.TrimRight(c.Details, "\n") + "\n" + line + "\n"
				}
			} else {
				c.RecordEvidence()
			}
		}
	case ledger.PactDrafted, ledger.PactRevised:
		if c == nil {
			return nil, nil
		}
		var p struct {
			Pact pact.Pact `json:"pact"`
		}
		if json.Unmarshal(ev.Data, &p) == nil && len(p.Pact.Tasks) > 0 {
			c.GatesTotal = len(p.Pact.Tasks)
		}
	case ledger.CellCompleted:
		if c == nil {
			return nil, nil
		}
		var p struct {
			CostUSD    float64 `json:"cost_usd"`
			DurationMS int64   `json:"duration_ms"`
		}
		if json.Unmarshal(ev.Data, &p) == nil {
			if p.CostUSD > 0 {
				c.Appetite.SpentCostUSD += p.CostUSD
			}
			if p.DurationMS > 0 {
				c.Appetite.SpentMinutes += int((p.DurationMS + 59999) / 60000)
			}
		}
	case ledger.GateEvaluated:
		if c == nil {
			return nil, nil
		}
		var p struct {
			TaskID string `json:"task_id"`
			Passed bool   `json:"passed"`
		}
		if json.Unmarshal(ev.Data, &p) == nil && strings.TrimSpace(p.TaskID) != "" {
			if p.Passed {
				passedTasks[strings.TrimSpace(p.TaskID)] = true
			} else {
				delete(passedTasks, strings.TrimSpace(p.TaskID))
			}
			c.GatesPassed = len(passedTasks)
		}
	case ledger.CaseClosed:
		if c == nil {
			return nil, nil
		}
		var p struct {
			Resolution string `json:"resolution"`
		}
		if json.Unmarshal(ev.Data, &p) == nil && p.Resolution == "aborted" {
			c.Aborted = true
		}
	case ledger.CasePRLinked:
		if c == nil {
			return nil, nil
		}
		var pr caseflow.CasePullRequest
		if json.Unmarshal(ev.Data, &pr) == nil && pr.Number > 0 {
			updated := false
			for i := range c.PullRequests {
				previous := c.PullRequests[i]
				sameRepo := pr.Repo != "" && strings.EqualFold(previous.Repo, pr.Repo)
				sameConnector := (previous.Repo == "" || pr.Repo == "") && pr.Connector != "" && previous.Connector == pr.Connector
				if previous.Number == pr.Number && (sameRepo || sameConnector) {
					merged := pr
					if merged.Connector == "" {
						merged.Connector = previous.Connector
					}
					if merged.Repo == "" {
						merged.Repo = previous.Repo
					}
					if merged.URL == "" {
						merged.URL = previous.URL
					}
					if merged.HeadBranch == "" {
						merged.HeadBranch = previous.HeadBranch
					}
					if merged.BaseBranch == "" {
						merged.BaseBranch = previous.BaseBranch
					}
					if merged.HeadSHA == "" {
						merged.HeadSHA = previous.HeadSHA
					}
					if merged.MergeSHA == "" {
						merged.MergeSHA = previous.MergeSHA
					}
					if merged.Title == "" {
						merged.Title = previous.Title
					}
					if merged.Recovery == nil && previous.HeadSHA == merged.HeadSHA && previous.BaseBranch == merged.BaseBranch && previous.MergeSHA == merged.MergeSHA && previous.HeadBranch == merged.HeadBranch && previous.Connector == merged.Connector {
						merged.Recovery = previous.Recovery
					}
					c.PullRequests[i] = merged
					updated = true
					break
				}
			}
			if !updated {
				c.PullRequests = append(c.PullRequests, pr)
			}
			if repo := strings.TrimSpace(pr.Repo); repo != "" {
				ref := fmt.Sprintf("github:%s#%d", repo, pr.Number)
				if !slices.Contains(c.ExternalPRRefs, ref) {
					c.ExternalPRRefs = append(c.ExternalPRRefs, ref)
				}
				if strings.TrimSpace(pr.URL) != "" {
					if c.ExternalPRURLs == nil {
						c.ExternalPRURLs = make(map[string]string)
					}
					c.ExternalPRURLs[ref] = strings.TrimSpace(pr.URL)
				}
			}
		}
	case ledger.CaseDispatch:
		var d CaseDispatch
		if c != nil && json.Unmarshal(ev.Data, &d) == nil && d.Phase == "dispatch" {
			c.ExecutionGeneration = ev.Seq
		}
		if c != nil && json.Unmarshal(ev.Data, &d) == nil && d.Phase == "dependency_wait" && d.DefectSource == c.ID && c.ID != "" {
			clear(passedTasks)
			c.GatesPassed = 0
			c.EvidenceSecured = false
		}
	case ledger.CaseScopeExpanded:
		var change defectExpansion
		if err := json.Unmarshal(ev.Data, &change); err != nil {
			return nil, err
		}
		if c != nil && ev.Actor.Kind == "manager" && change.Request.Target == c.ID {
			c.ApprovedDefects += "\n" + change.details()
			if change.ProposalAudit == nil {
				c.Details = strings.TrimSpace(c.Details + "\n\n" + change.details())
			} else {
				v := change.Final
				c.Goal, c.Details, c.AssignedSeat, c.AssignedSession = v.Goal, v.Details, v.AssignedSeat, change.Session
				c.Appetite.MaxMinutes, c.ProjectID = v.MaxMinutes, v.ProjectID
				c.TargetBranch, c.TargetReleaseID, c.AutoMergeOnVerify = v.TargetBranch, v.TargetReleaseID, v.AutoMergeOnVerify
			}
			clear(passedTasks)
			c.GatesPassed = 0
			c.EvidenceSecured = false
		}
	case ledger.DecisionRequested:
		if c == nil {
			return nil, nil
		}
		var d caseflow.DecisionItem
		if err := json.Unmarshal(ev.Data, &d); err != nil {
			return nil, err
		}
		if d.Zone == "" {
			d.Zone = ev.Zone
		}
		if d.Kind == caseflow.KindCasePropose && d.CaseProposal != nil && strings.TrimSpace(d.CaseProposal.SuggestedSeat) != "" {
			if c.AssignedSeat == "" {
				c.AssignedSeat = strings.TrimSpace(d.CaseProposal.SuggestedSeat)
			}
			if c.AssignedSession == "" {
				c.AssignedSession = defaultCaseSessionID(caseID)
			}
		}
		if d.Kind == caseflow.KindCasePropose && d.CaseProposal != nil && c.SourceRoutineID != "" && d.CaseProposal.SourceRoutineID == c.SourceRoutineID && d.CaseProposal.LatestRoutineFailure != "" {
			const heading = "\n### 최신 루틴 실패\n"
			first, _, _ := strings.Cut(c.Details, heading)
			c.Details = first + heading + d.CaseProposal.LatestRoutineFailure
		}
		_ = c.RequestDecision(d)
	case ledger.DecisionResolved:
		if c == nil {
			return nil, nil
		}
		var p decisionResolvedPayload
		if err := json.Unmarshal(ev.Data, &p); err != nil {
			return nil, err
		}
		if p.Action == acceptDefect && p.ProposalAudit != nil {
			if card, ok := c.Decisions[p.DecisionID]; ok && card.Defect != nil {
				d := *card.Defect
				d.Paths, d.Criteria, d.Checks, d.Target = p.Final.Paths, p.Final.Criteria, p.Final.Checks, p.Final.TargetCaseID
				card.Defect = &d
				c.Decisions[p.DecisionID] = card
			}
		}
		if p.Action == "admit_case" && p.ProposalOverride != nil {
			if g := strings.TrimSpace(p.ProposalOverride.Goal); g != "" {
				c.Goal = g
			}
			if d := strings.TrimSpace(p.ProposalOverride.Details); d != "" {
				c.Details = d
			}
			if ws := strings.TrimSpace(p.ProposalOverride.WorkspaceID); ws != "" {
				if c.WorkspaceID != ws {
					c.SeatRecommendation = nil
				}
				c.WorkspaceID = ws
			}
			if st := strings.TrimSpace(p.ProposalOverride.AssignedSeat); st != "" {
				c.SeatRecommendation = nil
				c.AssignedSeat = st
			}
			if p.ProposalOverride.MaxMinutes > 0 {
				c.Appetite.MaxMinutes = p.ProposalOverride.MaxMinutes
			}
			if br := strings.TrimSpace(p.ProposalOverride.TargetBranch); br != "" {
				c.TargetBranch = br
			}
			if rel := strings.TrimSpace(p.ProposalOverride.TargetReleaseID); p.ProposalOverride.TargetReleaseIDSet || rel != "" {
				c.TargetReleaseID = rel
			}
			if p.ProposalOverride.AutoMergeOnVerifySet || p.ProposalOverride.AutoMergeOnVerify {
				c.AutoMergeOnVerify = p.ProposalOverride.AutoMergeOnVerify
			}
			if proj := strings.TrimSpace(p.ProposalOverride.ProjectID); proj != "" {
				c.ProjectID = proj
			}
		}
		_ = c.ResolveDecision(p.DecisionID, p.Action, p.ExtendMinutes, p.ExtendCostUSD)
	case ledger.CaseWorkspaceAssigned:
		if c == nil {
			return nil, nil
		}
		var p caseWorkspaceAssignedPayload
		if err := json.Unmarshal(ev.Data, &p); err != nil {
			return nil, err
		}
		if wsID := strings.TrimSpace(p.WorkspaceID); wsID != "" {
			if c.WorkspaceID != wsID {
				c.SeatRecommendation = nil
			}
			c.WorkspaceID = wsID
		}
		if sess := strings.TrimSpace(p.AssignedSession); sess != "" {
			c.AssignedSession = sess
		}
	case ledger.CaseAssigned:
		if c == nil {
			return nil, nil
		}
		var p caseAssignedPayload
		if err := json.Unmarshal(ev.Data, &p); err != nil {
			return nil, err
		}
		if seat := strings.TrimSpace(p.AssignedSeat); seat != "" {
			if seat != c.AssignedSeat || strings.TrimSpace(p.AssignedSession) != c.AssignedSession {
				c.ExecutionGeneration = ev.Seq
			}
			c.AssignedSeat = seat
			c.AssignedSession = strings.TrimSpace(p.AssignedSession)
		}
	case ledger.CaseReleaseOptionsUpdated:
		if c == nil {
			return nil, nil
		}
		var p caseReleaseOptionsUpdatedPayload
		if err := json.Unmarshal(ev.Data, &p); err != nil {
			return nil, err
		}
		c.TargetReleaseID = strings.TrimSpace(p.TargetReleaseID)
		c.AutoMergeOnVerify = p.AutoMergeOnVerify
	}
	return c, nil
}

// syncZoneReleaseCache incrementally updates the per-zone Release projection cache from
// s.store.ReadGlobal(ctx, readerZone, targetZone, lastSeq) and returns mutation-safe clones.
func (s *Service) syncZoneReleaseCache(ctx context.Context, readerZone, targetZone zone.Zone) (map[string]delivery.Release, error) {
	entry := s.projCache.releaseEntry(s.store, targetZone)
	entry.mu.Lock()
	defer entry.mu.Unlock()

	var delta []ledger.Event
	var cursor port.LedgerCursor
	var err error
	if store, ok := s.store.(port.DeltaLedger); ok {
		delta, cursor, err = store.ReadGlobalDelta(ctx, readerZone, targetZone, entry.cursor)
		if err != nil {
			return nil, err
		}
		if cursor.Generation != entry.cursor.Generation {
			entry.clearLocked()
		}
	} else {
		curSize, hasSize := s.globalLedgerFileSize(targetZone)
		if entry.hasFileSize && (!hasSize || curSize < entry.fileSize) {
			entry.clearLocked()
		}

		delta, err = s.store.ReadGlobal(ctx, readerZone, targetZone, entry.lastSeq)
		if err != nil {
			return nil, err
		}
		if entry.lastSeq > 0 && len(delta) > 0 && delta[0].Seq > 0 && delta[0].Seq <= entry.lastSeq {
			entry.clearLocked()
			delta, err = s.store.ReadGlobal(ctx, readerZone, targetZone, 0)
			if err != nil {
				return nil, err
			}
		}

		entry.fileSize, entry.hasFileSize = curSize, hasSize
	}

	if len(delta) > 0 {
		nextRels := maps.Clone(entry.releases)
		if nextRels == nil {
			nextRels = make(map[string]delivery.Release)
		}
		maxSeq := entry.lastSeq
		for _, ev := range delta {
			if ev.Seq > 0 && ev.Seq <= entry.lastSeq {
				continue
			}
			switch ev.Type {
			case ledger.ReleasePlanned, ledger.ReleaseTestUpdated, ledger.ReleaseDeployed, ledger.ReleaseRolledBack:
				var r delivery.Release
				if err := json.Unmarshal(ev.Data, &r); err != nil {
					return nil, err
				}
				if prev, exists := nextRels[r.ReleaseID]; exists && prev.Zone == zone.Secure && targetZone == zone.Open {
					continue
				}
				nextRels[r.ReleaseID] = r
			}
			if ev.Seq > maxSeq {
				maxSeq = ev.Seq
			}
		}
		entry.releases = nextRels
		entry.lastSeq = maxSeq
	}
	entry.cursor = cursor

	out := make(map[string]delivery.Release, len(entry.releases))
	for id, rel := range entry.releases {
		out[id] = cloneRelease(rel)
	}
	return out, nil
}

func cloneCase(src *caseflow.Case) *caseflow.Case {
	if src == nil {
		return nil
	}
	cp := *src
	if src.SeatRecommendation != nil {
		a := *src.SeatRecommendation
		a.Candidates = append([]caseflow.SeatCandidate(nil), a.Candidates...)
		cp.SeatRecommendation = &a
	}
	if src.Repair != nil {
		a := *src.Repair
		cp.Repair = &a
	}
	if src.BackMerge != nil {
		bm := *src.BackMerge
		cp.BackMerge = &bm
	}
	if src.HandoffResult != nil {
		hr := *src.HandoffResult
		cp.HandoffResult = &hr
	}
	if src.VerificationTarget != nil {
		vt := *src.VerificationTarget
		cp.VerificationTarget = &vt
	}
	if src.RemoteHandoff != nil {
		rh := *src.RemoteHandoff
		cp.RemoteHandoff = &rh
	}
	cp.ExternalPRRefs = slices.Clone(src.ExternalPRRefs)
	cp.ExternalPRURLs = maps.Clone(src.ExternalPRURLs)
	cp.PullRequests = slices.Clone(src.PullRequests)
	if src.Decisions != nil {
		cp.Decisions = make(map[string]caseflow.DecisionItem, len(src.Decisions))
		for k, d := range src.Decisions {
			cp.Decisions[k] = cloneDecisionItem(d)
		}
	}
	return &cp
}

func cloneDecisionItem(d caseflow.DecisionItem) caseflow.DecisionItem {
	if d.Defect != nil {
		copy := *d.Defect
		d.Defect = &copy
	}
	if d.Repair != nil {
		a := *d.Repair
		d.Repair = &a
	}
	d.CandidateTargets = slices.Clone(d.CandidateTargets)
	if d.NativeQuestion != nil {
		nq := *d.NativeQuestion
		d.NativeQuestion = &nq
	}
	if d.Declassify != nil {
		dc := *d.Declassify
		d.Declassify = &dc
	}
	if d.CaseProposal != nil {
		cp := *d.CaseProposal
		cp.IssueIDs = slices.Clone(cp.IssueIDs)
		d.CaseProposal = &cp
	}
	d.TriedAndEvidence = slices.Clone(d.TriedAndEvidence)
	d.Options = slices.Clone(d.Options)
	d.ApproveOptions = slices.Clone(d.ApproveOptions)
	d.SystemActions = slices.Clone(d.SystemActions)
	return d
}

func cloneRelease(r delivery.Release) delivery.Release {
	r.BackMergeRuns = slices.Clone(r.BackMergeRuns)
	if r.BackMerge != nil {
		m := *r.BackMerge
		r.BackMerge = &m
	}
	if r.TestPlanReview != nil {
		tpr := *r.TestPlanReview
		r.TestPlanReview = &tpr
	}
	r.TestDispatches = maps.Clone(r.TestDispatches)
	r.TargetIDs = slices.Clone(r.TargetIDs)
	r.StageStates = maps.Clone(r.StageStates)
	r.StageRollouts = slices.Clone(r.StageRollouts)
	r.StageDeployedSHA = maps.Clone(r.StageDeployedSHA)
	r.StageStrategies = maps.Clone(r.StageStrategies)
	if r.StageUpstreams != nil {
		up := make(map[string][]string, len(r.StageUpstreams))
		for k, v := range r.StageUpstreams {
			up[k] = slices.Clone(v)
		}
		r.StageUpstreams = up
	}
	if r.DeploymentReceipts != nil {
		rcpts := make([]delivery.DeploymentReceipt, len(r.DeploymentReceipts))
		for i, rc := range r.DeploymentReceipts {
			rc.VerifiedMilestones = slices.Clone(rc.VerifiedMilestones)
			rcpts[i] = rc
		}
		r.DeploymentReceipts = rcpts
	}
	if r.PublishedTag != nil {
		tag := *r.PublishedTag
		r.PublishedTag = &tag
	}
	r.IncludedCases = slices.Clone(r.IncludedCases)
	r.IncludedIssue = slices.Clone(r.IncludedIssue)
	r.PinnedPRs = slices.Clone(r.PinnedPRs)
	if r.TestSchedule != nil {
		sched := make([]delivery.TestMilestone, len(r.TestSchedule))
		for i, m := range r.TestSchedule {
			m.Required = slices.Clone(m.Required)
			m.Covers = slices.Clone(m.Covers)
			m.Evidence = slices.Clone(m.Evidence)
			m.Checklist = slices.Clone(m.Checklist)
			m.Labels = slices.Clone(m.Labels)
			m.Comments = slices.Clone(m.Comments)
			m.Attachments = slices.Clone(m.Attachments)
			m.ScriptArgs = slices.Clone(m.ScriptArgs)
			m.RequiredJobs = maps.Clone(m.RequiredJobs)
			m.WorkflowInputs = maps.Clone(m.WorkflowInputs)
			sched[i] = m
		}
		r.TestSchedule = sched
	}
	r.Deployment.RequiredWorkflows = slices.Clone(r.Deployment.RequiredWorkflows)
	r.Deployment.Candidates = slices.Clone(r.Deployment.Candidates)
	if r.Deployment.Rollout != nil {
		ro := *r.Deployment.Rollout
		r.Deployment.Rollout = &ro
	}
	if r.PostDeploy != nil {
		pd := *r.PostDeploy
		r.PostDeploy = &pd
	}
	return r
}
