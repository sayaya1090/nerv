package app

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"sync"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type decisionMap = map[string]delivery.VerifiedDecision

// One writer per service. A caller arriving during a read may have observed
// a newer append. Batch such callers behind one fresh cursor check instead
// of handing them a snapshot that predates their request.
type decisionCache struct {
	mu      sync.Mutex
	running bool
	waiting *decisionBatch
	index   decisionIndex // owned exclusively by the refresh loop
}
type decisionBatch struct {
	done   chan struct{}
	result decisionMap
	err    error
}

func (cache *decisionCache) read(ctx context.Context, s *Service) (decisionMap, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cache.mu.Lock()
	if cache.waiting == nil {
		cache.waiting = &decisionBatch{done: make(chan struct{})}
	}
	b := cache.waiting
	if !cache.running {
		cache.running = true
		go cache.run(context.WithoutCancel(ctx), s)
	}
	cache.mu.Unlock()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-b.done:
		if b.err != nil {
			return nil, b.err
		}
		return maps.Clone(b.result), nil
	}
}

func (cache *decisionCache) run(ctx context.Context, s *Service) {
	cache.mu.Lock()
	for cache.waiting != nil {
		b := cache.waiting
		cache.waiting = nil
		cache.mu.Unlock()
		b.result, b.err = cache.index.refresh(ctx, s)
		if b.err != nil {
			cache.index = decisionIndex{}
		}
		close(b.done)
		cache.mu.Lock()
	}
	cache.running = false
	cache.mu.Unlock()
}

type caseDecisions struct {
	cursor    port.LedgerCursor
	decisions decisionMap
}
type stageEnvironment struct {
	zone zone.Zone
	env  delivery.DeployEnvironment
}
type decisionIndex struct {
	store        port.LedgerStore
	cases        map[string]caseDecisions
	environments map[string]stageEnvironment
	open, secure decisionStream
	active       map[string]string
	resolved     decisionMap
}
type decisionStream struct {
	cursor     port.LedgerCursor
	pending    map[string]caseflow.DecisionItem
	lastWaiver map[string]string
	changes    []decisionChange
}

// Keep only decision inputs for reordering, never reports, issues, or raw
// release history. Secure decisions overwrite earlier case resolutions.
type decisionChange struct {
	kind     ledger.Type
	decision delivery.VerifiedDecision
	release  *delivery.Release
}

func (idx *decisionIndex) refresh(ctx context.Context, s *Service) (decisionMap, error) {
	store, versioned := s.store.(port.DeltaLedger)
	if !versioned || idx.store != s.store {
		*idx = decisionIndex{store: s.store, cases: map[string]caseDecisions{}}
	}
	ids, err := s.store.ListCases(ctx)
	if err != nil {
		return nil, err
	}
	changed := idx.resolved == nil || len(ids) != len(idx.cases)
	for _, id := range ids {
		prev, exists := idx.cases[id]
		entry := s.projCache.caseEntry(s.store, id)
		entry.mu.Lock()
		if !versioned {
			entry.clearLocked()
		}
		if err := s.syncCaseLocked(ctx, id, entry); err != nil {
			entry.mu.Unlock()
			return nil, err
		}
		if !exists || entry.cursor != prev.cursor {
			decisions := decisionMap{}
			addCaseDecisions(decisions, id, entry.projected)
			if !maps.Equal(prev.decisions, decisions) {
				changed = true
			}
			idx.cases[id] = caseDecisions{entry.cursor, decisions}
		}
		entry.mu.Unlock()
	}
	if len(ids) != len(idx.cases) {
		live := make(map[string]bool, len(ids))
		for _, id := range ids {
			live[id] = true
		}
		for id := range idx.cases {
			if !live[id] {
				delete(idx.cases, id)
			}
		}
		changed = true
	}
	// A rollout's production classification can change without a ledger append.
	s.cfgMu.RLock()
	environments := make(map[string]stageEnvironment, len(s.projects))
	for k, p := range s.projects {
		environments[k] = stageEnvironment{p.Zone, p.DefaultEnvironment}
	}
	s.cfgMu.RUnlock()
	if !maps.Equal(idx.environments, environments) {
		idx.environments = environments
		changed = true
	}
	openStart, reset, err := idx.open.sync(ctx, s, store, zone.Open)
	if err != nil {
		return nil, err
	}
	changed = changed || reset || openStart != len(idx.open.changes)
	start, reset, err := idx.secure.sync(ctx, s, store, zone.Secure)
	if err != nil {
		return nil, err
	}
	if changed || reset {
		idx.resolved = decisionMap{}
		for _, id := range ids {
			maps.Copy(idx.resolved, idx.cases[id].decisions)
		}
		idx.active = map[string]string{}
		idx.apply(s, idx.open.changes)
		start = 0
	} else if start < len(idx.secure.changes) {
		// Published maps stay immutable while other goroutines clone them.
		idx.resolved = maps.Clone(idx.resolved)
	}
	idx.apply(s, idx.secure.changes[start:])
	return idx.resolved, nil
}

func (idx *decisionIndex) apply(s *Service, changes []decisionChange) {
	for _, c := range changes {
		if c.release == nil {
			idx.resolved[c.decision.DecisionID] = c.decision
			continue
		}
		r := *c.release
		// Use the same configuration snapshot as the invalidation check.
		if rollout := r.Deployment.Rollout; rollout != nil {
			id := strings.TrimSpace(rollout.StageID)
			if st, ok := idx.environments[id]; id != "" && ok && (r.Zone != zone.Open || st.zone == zone.Open) && st.env != "" {
				r.Deployment.Environment = st.env
			}
			r.Deployment.Rollout = &delivery.Rollout{}
		}
		s.applyReleaseDecisionReplay(c.kind, r, idx.resolved, idx.active)
	}
}

func (stream *decisionStream) sync(ctx context.Context, s *Service, store port.DeltaLedger, z zone.Zone) (int, bool, error) {
	var events []ledger.Event
	var cursor port.LedgerCursor
	var err error
	if store != nil {
		events, cursor, err = store.ReadGlobalDelta(ctx, zone.Secure, z, stream.cursor)
	} else {
		events, err = s.store.ReadGlobal(ctx, zone.Secure, z, 0)
	}
	if err != nil {
		return 0, false, err
	}
	reset := stream.cursor.Generation != cursor.Generation
	if reset || stream.pending == nil {
		*stream = decisionStream{pending: map[string]caseflow.DecisionItem{}, lastWaiver: map[string]string{}}
	}
	start := len(stream.changes)
	for _, ev := range events {
		switch ev.Type {
		case ledger.DecisionRequested, ledger.DecisionResolved:
			if z != zone.Secure {
				continue
			}
			resolved := decisionMap{}
			if err := applyGlobalDecisionReplay(ev, stream.pending, resolved); err != nil {
				return 0, false, err
			}
			for _, d := range resolved {
				stream.changes = append(stream.changes, decisionChange{kind: ev.Type, decision: d})
			}
		case ledger.ReleasePlanned, ledger.ReleaseTestUpdated, ledger.ReleaseDeployed, ledger.ReleaseRolledBack:
			var r delivery.Release
			if err := json.Unmarshal(ev.Data, &r); err != nil {
				return 0, false, fmt.Errorf("decision replay %s seq %d: %w", z, ev.Seq, err)
			}
			if ev.Type == ledger.ReleaseDeployed && !releaseConsumedDeployDecision(r) {
				continue
			}
			// Production receipt checks have already run for a deployment.
			slim := delivery.Release{ReleaseID: r.ReleaseID, Zone: r.Zone, State: r.State}
			slim.Deployment.DeployDecisionID = r.Deployment.DeployDecisionID
			if ev.Type == ledger.ReleasePlanned || ev.Type == ledger.ReleaseTestUpdated {
				slim.Deployment.Environment = r.Deployment.Environment
				if r.Deployment.Rollout != nil && r.State == delivery.ReleaseDeploying && r.Deployment.DeployDecisionID != "" {
					slim.Deployment.Rollout = &delivery.Rollout{StageID: r.Deployment.Rollout.StageID}
				}
				for _, m := range r.TestSchedule {
					// The first non-waiver may revoke an earlier zone's waiver.
					// Subsequent non-waivers for that target have no effect.
					target := r.ReleaseID + ":" + m.MilestoneID
					id := ""
					if m.Status == delivery.MilestoneWaived {
						id = m.WaiveDecisionID
					}
					if prev, seen := stream.lastWaiver[target]; seen && id == "" && prev == "" {
						continue
					}
					stream.lastWaiver[target] = id
					slim.TestSchedule = append(slim.TestSchedule, delivery.TestMilestone{MilestoneID: m.MilestoneID, Status: m.Status, WaiveDecisionID: id})
				}
				if slim.Deployment.Rollout == nil && len(slim.TestSchedule) == 0 {
					continue
				}
			}
			stream.changes = append(stream.changes, decisionChange{kind: ev.Type, release: &slim})
		}
	}
	stream.cursor = cursor
	return start, reset, nil
}
