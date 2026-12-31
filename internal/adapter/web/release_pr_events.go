package web

import (
	"context"
	"strconv"
	"time"

	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type prUpdate struct {
	summary  app.SyncSummary
	received time.Time
}

type prUpdateQueue struct {
	pending map[string]prUpdate
}

// One worker per connector, with a bounded trailing batch. A notification
// never carries ledger write authority. Overflow recovers through normal SWR.
func (s *Server) enqueuePRChanges(sum app.SyncSummary, received time.Time) {
	cache := s.releaseExtCache
	if cache == nil || len(sum.Changes) == 0 || s.bgCtx == nil || s.bgCtx.Err() != nil {
		return
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	q := cache.updates[sum.Connector]
	if q == nil {
		q = &prUpdateQueue{pending: make(map[string]prUpdate)}
		cache.updates[sum.Connector] = q
		s.bgWG.Add(1)
		go s.runPRUpdates(sum.Connector, q)
	}
	for _, change := range sum.Changes {
		if len(q.pending) >= 256 {
			break
		}
		key := change.HeadSHA
		if change.Number > 0 {
			key = "#" + strconv.Itoa(change.Number)
		}
		if prev, ok := q.pending[key]; ok && prev.summary.Revision == sum.Revision && !prev.summary.Changes[0].CIOnly {
			change.CIOnly = false
		}
		sum.Changes = []port.PullRequestChange{change}
		q.pending[key] = prUpdate{sum, received}
	}
}

func (s *Server) runPRUpdates(name string, q *prUpdateQueue) {
	defer s.bgWG.Done()
	cache := s.releaseExtCache
	for {
		cache.mu.Lock()
		if len(q.pending) == 0 || s.bgCtx.Err() != nil {
			delete(cache.updates, name)
			cache.mu.Unlock()
			return
		}
		var batch prUpdate
		var changes []port.PullRequestChange
		for key, u := range q.pending {
			if u.summary.Revision == s.svc.ConnectorRevision() {
				if batch.received.IsZero() || u.received.Before(batch.received) {
					batch = u
				}
				changes = append(changes, u.summary.Changes...)
			}
			delete(q.pending, key)
		}
		cache.mu.Unlock()
		if len(changes) == 0 {
			continue
		}
		batch.summary.Changes = changes
		ctx, cancel := context.WithTimeout(s.bgCtx, releaseExternalRefreshTimeout)
		rels, err := s.svc.ListReleases(ctx, batch.summary.Zone)
		if err == nil {
			for _, rel := range rels {
				if rel.Zone != batch.summary.Zone || len(rel.IncludedCases) == 0 || rel.PRForbidden() {
					continue
				}
				_, active, _, _ := releaseExternalProbes(rel, false)
				if !active || s.svc.GetReleaseArchive(rel.ReleaseID, rel.Zone, rel.Zone).Archived {
					continue
				}
				s.refreshChangedPRs(ctx, rel, batch)
			}
		}
		cancel()
	}
}

func (s *Server) refreshChangedPRs(ctx context.Context, rel delivery.Release, u prUpdate) {
	c := s.releaseExtCache
	fp := releaseExternalFingerprint(rel, false)
	rev := u.summary.Revision
	for _, z := range []zone.Zone{zone.Secure, zone.Open} {
		if z == zone.Open && rel.Zone != zone.Open {
			continue
		}
		key := releaseExternalCacheKey(z, rel.ReleaseID)
		c.mu.Lock()
		entry, ok := c.entries[key]
		c.mu.Unlock()
		if !ok || entry.Revision != rev || rev != s.svc.ConnectorRevision() || entry.Fingerprint != fp {
			continue
		}
		report := s.svc.RefreshReleasePRs(ctx, rel, app.PRRefresh{Connector: u.summary.Connector, Changes: u.summary.Changes, Previous: entry.PRReport})
		if report == nil || ctx.Err() != nil {
			continue
		}
		c.mu.Lock()
		current, exists := c.entries[key]
		if !exists || current.Revision != rev || rev != s.svc.ConnectorRevision() || current.Fingerprint != fp {
			c.mu.Unlock()
			continue
		}
		if current.PRReport != entry.PRReport {
			c.mu.Unlock()
			s.enqueuePRChanges(u.summary, u.received)
			continue
		}
		c.generations[key]++
		current.PRReport = report
		// Keep the original deadline for unrelated rows and other probes.
		c.entries[key] = current
		c.mu.Unlock()
		s.notifyPRChange(z, rel, u, time.Now().UTC())
	}
}

func (s *Server) notifyPRChange(z zone.Zone, rel delivery.Release, u prUpdate, applied time.Time) {
	if s.stream == nil {
		return
	}
	frame := map[string]any{"type": "release.pr.changed", "zone": z, "workspace_id": rel.WorkspaceID, "release_id": rel.ReleaseID, "received_at": u.received, "applied_at": applied}
	if len(u.summary.Changes) == 1 && !u.summary.Changes[0].ProviderAt.IsZero() {
		frame["provider_at"] = u.summary.Changes[0].ProviderAt
	}
	s.subMu.Lock()
	defer s.subMu.Unlock()
	if feed := s.stream.feeds[z]; feed != nil {
		for ch := range feed.listeners {
			select {
			case ch <- frame:
			default:
			}
		}
	}
}
