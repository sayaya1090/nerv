package web

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

const (
	defaultReleaseExternalCacheTTL   = 45 * time.Second
	pendingPRMergeableCacheTTL       = 4 * time.Second
	releaseExternalRefreshTimeout    = 25 * time.Second
	releaseExternalMaxConcurrentRels = 4
)

type releaseExternalSnapshot struct {
	Revision       uint64
	Generation     uint64
	Workspace      string
	SourceZone     zone.Zone
	TagBlocker     string
	Fingerprint    string
	FetchedAt      time.Time
	IncludedCases  []string
	CIReport       *delivery.ReleaseCIReport
	PRReport       *delivery.ReleasePRReport
	GitOpsReport   *delivery.ReleaseGitOpsReport
	CanaryReport   *delivery.ReleaseCanaryReport
	PredecessorGap *app.PredecessorReleaseGap
}

type releaseExternalTarget struct {
	revision, generation uint64
	Release              delivery.Release
	Archived             bool
}

type releaseExternalCache struct {
	generations       map[string]uint64
	updates           map[string]*prUpdateQueue
	mu                sync.Mutex
	ttl               time.Duration
	entries           map[string]releaseExternalSnapshot
	inflight          map[string]bool
	backfillAttempted map[string]bool
}

func newReleaseExternalCache(ttl time.Duration) *releaseExternalCache {
	if ttl <= 0 {
		ttl = defaultReleaseExternalCacheTTL
	}
	return &releaseExternalCache{
		generations:       make(map[string]uint64),
		updates:           make(map[string]*prUpdateQueue),
		ttl:               ttl,
		entries:           make(map[string]releaseExternalSnapshot),
		inflight:          make(map[string]bool),
		backfillAttempted: make(map[string]bool),
	}
}

// markArtifactBackfillAttempted returns true only on the first attempt for a
// (releaseID, milestoneID) pair so finalized releases with unavailable CI artifacts
// do not re-query GitHub on every /api/releases request.
func (s *Server) markArtifactBackfillAttempted(releaseID, milestoneID string) bool {
	if s == nil || s.releaseExtCache == nil {
		return true
	}
	key := releaseID + ":" + milestoneID
	s.releaseExtCache.mu.Lock()
	defer s.releaseExtCache.mu.Unlock()
	if s.releaseExtCache.backfillAttempted == nil {
		s.releaseExtCache.backfillAttempted = make(map[string]bool)
	}
	if s.releaseExtCache.backfillAttempted[key] {
		return false
	}
	s.releaseExtCache.backfillAttempted[key] = true
	return true
}

func releaseExternalCacheKey(z zone.Zone, releaseID string) string {
	return string(z) + ":" + releaseID
}

func releaseExternalFingerprint(rel delivery.Release, archived bool) string {
	var b strings.Builder
	scope, _ := json.Marshal([]any{rel.Zone, rel.WorkspaceID, rel.TargetRepoID, rel.EffectiveBaseBranch(), rel.PinnedPRs})
	b.Write(scope)
	b.WriteString(string(rel.State))
	b.WriteByte('|')
	if archived {
		b.WriteString("arch")
	}
	b.WriteByte('|')
	b.WriteString(rel.Version)
	b.WriteByte('|')
	b.WriteString(rel.EffectiveReleaseBranch())
	b.WriteByte('|')
	b.WriteString(strings.TrimSpace(rel.Deployment.CandidateSHA))
	b.WriteByte('|')
	b.WriteString(strings.TrimSpace(rel.Deployment.Connector))
	b.WriteByte('|')
	b.WriteString(strings.TrimSpace(rel.Deployment.GitOpsApp))
	b.WriteByte('|')
	b.WriteString(strings.TrimSpace(rel.Deployment.CanaryConnector))
	b.WriteByte('|')
	b.WriteString(strings.Join(rel.IncludedCases, ","))
	b.WriteByte('|')
	b.WriteString(strconv.Itoa(len(rel.TestDispatches)))
	for _, k := range slices.Sorted(maps.Keys(rel.TestDispatches)) {
		d := rel.TestDispatches[k]
		b.WriteByte(',')
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(d.State)
		b.WriteByte(':')
		b.WriteString(d.RunID)
		b.WriteByte(':')
		b.WriteString(d.CandidateSHA)
	}
	b.WriteByte('|')
	for _, st := range slices.Sorted(maps.Keys(rel.StageStates)) {
		b.WriteString(st)
		b.WriteByte('=')
		b.WriteString(string(rel.StageStates[st]))
		b.WriteByte(',')
	}
	b.WriteByte('|')
	b.WriteString(strings.TrimSpace(rel.Deployment.DeployedAt))
	return b.String()
}

// releaseExternalProbes decides which external API probes are needed for a release.
// Archived releases skip all live external queries. Already finalized (released/rolled_back)
// releases skip CI and PR polling so historical releases never block /api/releases.
func releaseExternalProbes(rel delivery.Release, archived bool) (wantCI, wantPR, wantGitOps, wantCanary bool) {
	if archived {
		return false, false, false, false
	}
	if rel.State == delivery.ReleaseReleased || rel.State == delivery.ReleaseRolledBack {
		wantGitOps = strings.TrimSpace(rel.Deployment.GitOpsApp) != ""
		wantCanary = rel.State == delivery.ReleaseReleased && strings.TrimSpace(rel.Deployment.CanaryConnector) != ""
		return false, false, wantGitOps, wantCanary
	}
	wantCI = strings.TrimSpace(rel.Deployment.CandidateSHA) != ""
	wantPR = len(rel.IncludedCases) > 0
	wantGitOps = true
	wantCanary = strings.TrimSpace(rel.Deployment.DeployedAt) != ""
	return wantCI, wantPR, wantGitOps, wantCanary
}

func (s *Server) fetchReleaseExternalSnapshot(ctx context.Context, z zone.Zone, target releaseExternalTarget, preloaded map[string]*caseflow.Case) releaseExternalSnapshot {
	rel := target.Release
	snap := releaseExternalSnapshot{Revision: target.revision, Generation: target.generation, Workspace: rel.WorkspaceID, SourceZone: rel.Zone,
		Fingerprint:   releaseExternalFingerprint(rel, target.Archived),
		FetchedAt:     time.Now().UTC(),
		IncludedCases: slices.Clone(rel.IncludedCases),
	}
	wantCI, wantPR, wantGitOps, wantCanary := releaseExternalProbes(rel, target.Archived)
	if !wantCI && !wantPR && !wantGitOps && !wantCanary {
		return snap
	}

	var wg sync.WaitGroup
	if wantCI && z == zone.Secure {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := s.svc.InspectProductionTag(ctx, rel); err != nil {
				snap.TagBlocker = err.Error()
			}
		}()
	}
	if wantCI {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if rep, err := s.svc.InspectCommitCI(ctx, rel, rel.Deployment.CandidateSHA, z); err == nil && rep != nil {
				snap.CIReport = rep
			}
		}()
	}
	if wantPR {
		wg.Add(1)
		go func() {
			defer wg.Done()
			snap.PRReport = s.svc.InspectReleasePRsWithCases(ctx, rel, preloaded)
		}()
	}
	if wantGitOps {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if rep, err := s.svc.InspectAppGitOps(ctx, rel, z); err == nil && rep != nil {
				snap.GitOpsReport = rep
			}
		}()
	}
	if wantCanary {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if rep, err := s.svc.InspectPlanCanary(ctx, rel, z); err == nil && rep != nil {
				snap.CanaryReport = rep
			}
		}()
	}
	if !target.Archived && rel.State != delivery.ReleaseReleased && rel.State != delivery.ReleaseRolledBack {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if gap, err := s.svc.CheckPredecessorReleaseInclusion(ctx, rel, ""); err != nil {
				snap.PredecessorGap = &app.PredecessorReleaseGap{TargetReleaseID: rel.ReleaseID, BlockedReason: "comparison_failed"}
			} else if gap != nil {
				snap.PredecessorGap = gap
			}
		}()
	}
	wg.Wait()
	return snap
}

func releaseExternalSnapshotHasPendingPRMergeable(snap releaseExternalSnapshot) bool {
	if snap.PRReport == nil {
		return false
	}
	for _, pr := range snap.PRReport.PullRequests {
		if pr.State == delivery.PRStateOpen && !pr.Merged && pr.Mergeable == nil {
			return true
		}
	}
	return false
}

func releaseExternalSnapshotReferencesCase(snap releaseExternalSnapshot, caseID string) bool {
	if slices.Contains(snap.IncludedCases, caseID) {
		return true
	}
	if snap.PRReport != nil {
		for _, pr := range snap.PRReport.PullRequests {
			if strings.TrimSpace(pr.CaseID) == caseID {
				return true
			}
		}
	}
	return false
}

// invalidateReleaseExternalCacheForCase marks cached external snapshots stale for any
// release referencing caseID (e.g., right after PR conflict resolution or auto-PR push).
func (s *Server) invalidateReleaseExternalCacheForCase(caseID string) {
	if s == nil || s.releaseExtCache == nil {
		return
	}
	cid := strings.TrimSpace(caseID)
	if cid == "" {
		return
	}
	s.releaseExtCache.mu.Lock()
	defer s.releaseExtCache.mu.Unlock()
	for k, entry := range s.releaseExtCache.entries {
		if releaseExternalSnapshotReferencesCase(entry, cid) {
			entry.FetchedAt = time.Time{}
			s.releaseExtCache.generations[k]++
			s.releaseExtCache.entries[k] = entry
		}
	}
}

func (s *Server) invalidateReleaseExternalCache(releaseID string) {
	if s == nil || s.releaseExtCache == nil {
		return
	}
	id := strings.TrimSpace(releaseID)
	s.releaseExtCache.mu.Lock()
	defer s.releaseExtCache.mu.Unlock()
	if id == "" {
		for k, entry := range s.releaseExtCache.entries {
			entry.FetchedAt = time.Time{}
			s.releaseExtCache.generations[k]++
			s.releaseExtCache.entries[k] = entry
		}
		return
	}
	for _, z := range []zone.Zone{zone.Secure, zone.Open} {
		k := releaseExternalCacheKey(z, id)
		if entry, ok := s.releaseExtCache.entries[k]; ok {
			entry.FetchedAt = time.Time{}
			s.releaseExtCache.generations[k]++
			s.releaseExtCache.entries[k] = entry
		}
	}
}

// updateReleaseExternalCIReport updates the cached CIReport in-place while marking the entry
// stale so async=1 callers immediately observe the latest CI state without flickering through a nil snapshot.
func (s *Server) updateReleaseExternalCIReport(releaseID string, rep *delivery.ReleaseCIReport) {
	if s == nil || s.releaseExtCache == nil {
		return
	}
	id := strings.TrimSpace(releaseID)
	if id == "" {
		return
	}
	s.releaseExtCache.mu.Lock()
	defer s.releaseExtCache.mu.Unlock()
	for _, z := range []zone.Zone{zone.Secure, zone.Open} {
		k := releaseExternalCacheKey(z, id)
		entry, ok := s.releaseExtCache.entries[k]
		if !ok {
			if rep == nil {
				continue
			}
			entry = releaseExternalSnapshot{}
		}
		if rep != nil {
			entry.CIReport = rep
		}
		entry.FetchedAt = time.Time{}
		s.releaseExtCache.generations[k]++
		s.releaseExtCache.entries[k] = entry
	}
}

func (s *Server) cachedReleaseExternalCIReport(releaseID string) *delivery.ReleaseCIReport {
	if s == nil || s.releaseExtCache == nil {
		return nil
	}
	id := strings.TrimSpace(releaseID)
	if id == "" {
		return nil
	}
	s.releaseExtCache.mu.Lock()
	defer s.releaseExtCache.mu.Unlock()
	if entry, ok := s.releaseExtCache.entries[releaseExternalCacheKey(zone.Secure, id)]; ok && entry.Revision == s.svc.ConnectorRevision() && entry.CIReport != nil {
		return entry.CIReport
	}
	return nil
}

func (s *Server) resolveReleaseExternalSnapshots(
	ctx context.Context,
	z zone.Zone,
	targets []releaseExternalTarget,
	preloaded map[string]*caseflow.Case,
	asyncMode bool,
	forceRefresh bool,
) (map[string]releaseExternalSnapshot, bool) {
	result := make(map[string]releaseExternalSnapshot, len(targets))
	if len(targets) == 0 {
		return result, false
	}
	cache := s.releaseExtCache
	if cache == nil {
		cache = newReleaseExternalCache(defaultReleaseExternalCacheTTL)
	}
	now := time.Now().UTC()
	var toFetch []releaseExternalTarget

	rev := s.svc.ConnectorRevision()
	cache.mu.Lock()
	for _, t := range targets {
		wantCI, wantPR, wantGitOps, wantCanary := releaseExternalProbes(t.Release, t.Archived)
		if !wantCI && !wantPR && !wantGitOps && !wantCanary {
			continue
		}
		key := releaseExternalCacheKey(z, t.Release.ReleaseID)
		fp := releaseExternalFingerprint(t.Release, t.Archived)
		entry, ok := cache.entries[key]
		if ok && (entry.Revision != rev || entry.Workspace != t.Release.WorkspaceID || entry.SourceZone != "" && entry.SourceZone != t.Release.Zone) {
			delete(cache.entries, key)
			ok = false
		}
		t.revision = rev
		effectiveTTL := cache.ttl
		if ok && releaseExternalSnapshotHasPendingPRMergeable(entry) && pendingPRMergeableCacheTTL < effectiveTTL {
			effectiveTTL = pendingPRMergeableCacheTTL
		}
		if !forceRefresh && ok && entry.Fingerprint == fp && now.Sub(entry.FetchedAt) < effectiveTTL {
			result[t.Release.ReleaseID] = entry
			continue
		}
		if asyncMode && !forceRefresh && ok {
			// Stale-while-revalidate: serve stale snapshot immediately while refreshing in background.
			result[t.Release.ReleaseID] = entry
		}
		if !asyncMode || forceRefresh {
			cache.generations[key]++
			t.generation = cache.generations[key]
		}
		toFetch = append(toFetch, t)
	}
	cache.mu.Unlock()

	if len(toFetch) == 0 {
		return result, false
	}

	if asyncMode && !forceRefresh {
		s.triggerAsyncReleaseExternalRefresh(z, toFetch, preloaded)
		return result, true
	}

	// Synchronous parallel fetch (bounded concurrency) for default API callers and explicit force refresh.
	fetched := s.fetchReleaseExternalBatch(ctx, z, toFetch, preloaded)
	cache.mu.Lock()
	for id, snap := range fetched {
		key := releaseExternalCacheKey(z, id)
		if snap.Revision != s.svc.ConnectorRevision() {
			continue
		}
		if cache.generations[key] == snap.Generation {
			cache.entries[key] = snap
		} else if latest, ok := cache.entries[key]; ok && latest.Revision == snap.Revision && latest.Fingerprint == snap.Fingerprint {
			snap.PRReport = latest.PRReport
		}
		result[id] = snap
	}
	cache.mu.Unlock()
	return result, false
}

func (s *Server) fetchReleaseExternalBatch(
	ctx context.Context,
	z zone.Zone,
	targets []releaseExternalTarget,
	preloaded map[string]*caseflow.Case,
) map[string]releaseExternalSnapshot {
	out := make(map[string]releaseExternalSnapshot, len(targets))
	var mu sync.Mutex
	sem := make(chan struct{}, releaseExternalMaxConcurrentRels)
	var wg sync.WaitGroup
	for _, target := range targets {
		wg.Add(1)
		sem <- struct{}{}
		go func(t releaseExternalTarget) {
			defer wg.Done()
			defer func() { <-sem }()
			snap := s.fetchReleaseExternalSnapshot(ctx, z, t, preloaded)
			mu.Lock()
			out[t.Release.ReleaseID] = snap
			mu.Unlock()
		}(target)
	}
	wg.Wait()
	return out
}

func (s *Server) triggerAsyncReleaseExternalRefresh(
	z zone.Zone,
	targets []releaseExternalTarget,
	preloaded map[string]*caseflow.Case,
) {
	cache := s.releaseExtCache
	if cache == nil || len(targets) == 0 {
		return
	}
	var pending []releaseExternalTarget
	cache.mu.Lock()
	for _, t := range targets {
		key := releaseExternalCacheKey(z, t.Release.ReleaseID)
		if cache.inflight[key] {
			continue
		}
		cache.inflight[key] = true
		// Mark the cold scope before scheduling work. A verified event may
		// arrive while the first batch is waiting on unrelated external probes.
		if _, ok := cache.entries[key]; !ok {
			cache.entries[key] = releaseExternalSnapshot{Revision: t.revision, Workspace: t.Release.WorkspaceID, SourceZone: t.Release.Zone, Fingerprint: releaseExternalFingerprint(t.Release, t.Archived), IncludedCases: slices.Clone(t.Release.IncludedCases)}
		}
		cache.generations[key]++
		t.generation = cache.generations[key]
		pending = append(pending, t)
	}
	cache.mu.Unlock()
	if len(pending) == 0 {
		return
	}

	// Shallow-copy preloaded map so background goroutine doesn't share map references with request handler.
	casesCopy := make(map[string]*caseflow.Case, len(preloaded))
	for k, v := range preloaded {
		casesCopy[k] = v
	}

	parentCtx := s.bgCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	s.bgWG.Add(1)
	go func() {
		defer s.bgWG.Done()
		defer func() {
			cache.mu.Lock()
			for _, t := range pending {
				delete(cache.inflight, releaseExternalCacheKey(z, t.Release.ReleaseID))
			}
			cache.mu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(parentCtx, releaseExternalRefreshTimeout)
		defer cancel()
		fetched := s.fetchReleaseExternalBatch(ctx, z, pending, casesCopy)
		if ctx.Err() != nil && len(fetched) == 0 {
			return
		}
		cache.mu.Lock()
		for id, snap := range fetched {
			key := releaseExternalCacheKey(z, id)
			if cache.generations[key] != snap.Generation || snap.Revision != s.svc.ConnectorRevision() {
				delete(fetched, id)
				continue
			}
			cache.entries[key] = snap
		}
		cache.mu.Unlock()
		for _, t := range pending {
			snap, ok := fetched[t.Release.ReleaseID]
			if !ok || snap.CIReport == nil || !t.Release.State.CanDeploy() {
				continue
			}
			relCopy := t.Release
			relCopy.TestSchedule = slices.Clone(t.Release.TestSchedule)
			s.reconcileReleaseCIAndPromote(ctx, &relCopy, snap.CIReport, z)
		}
		if len(fetched) > 0 {
			s.notifyReleaseCI(z)
		}
	}()
}
