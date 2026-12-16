package web

import (
	"context"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestInvalidateReleaseExternalCacheForCase_SelectiveInvalidation(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	srv := &Server{
		releaseExtCache: newReleaseExternalCache(45 * time.Second),
	}

	kRel1 := releaseExternalCacheKey(zone.Secure, "REL-1")
	kRel2 := releaseExternalCacheKey(zone.Secure, "REL-2")
	kRel3 := releaseExternalCacheKey(zone.Secure, "REL-3")

	srv.releaseExtCache.entries[kRel1] = releaseExternalSnapshot{
		FetchedAt:     now,
		IncludedCases: []string{"CASE-240", "CASE-241"},
	}
	srv.releaseExtCache.entries[kRel2] = releaseExternalSnapshot{
		FetchedAt: now,
		PRReport: &delivery.ReleasePRReport{
			PullRequests: []delivery.ReleasePRStatus{{CaseID: "CASE-240", State: "open"}},
		},
	}
	srv.releaseExtCache.entries[kRel3] = releaseExternalSnapshot{
		FetchedAt:     now,
		IncludedCases: []string{"CASE-999"},
	}

	srv.invalidateReleaseExternalCacheForCase("CASE-240")

	if !srv.releaseExtCache.entries[kRel1].FetchedAt.IsZero() {
		t.Fatalf("expected REL-1 (IncludedCases match) to be invalidated")
	}
	if !srv.releaseExtCache.entries[kRel2].FetchedAt.IsZero() {
		t.Fatalf("expected REL-2 (PRReport CaseID match) to be invalidated")
	}
	if srv.releaseExtCache.entries[kRel3].FetchedAt.IsZero() {
		t.Fatalf("expected unrelated REL-3 to remain fresh")
	}
}

func TestResolveReleaseExternalSnapshots_ShortTTLWhenOpenPRMergeableIsNil(t *testing.T) {
	t.Parallel()
	relPending := delivery.Release{
		ReleaseID:     "REL-PENDING",
		State:         delivery.ReleasePlanning,
		IncludedCases: []string{"CASE-1"},
	}
	relResolved := delivery.Release{
		ReleaseID:     "REL-RESOLVED",
		State:         delivery.ReleasePlanning,
		IncludedCases: []string{"CASE-2"},
	}

	mergeableTrue := true
	age := 10 * time.Second // older than 4s pendingPRMergeableCacheTTL, younger than 45s default TTL

	srv := &Server{
		releaseExtCache: newReleaseExternalCache(45 * time.Second),
	}
	// Mark inflight so asyncMode=true does not spawn background fetch against nil svc.
	kPending := releaseExternalCacheKey(zone.Secure, relPending.ReleaseID)
	kResolved := releaseExternalCacheKey(zone.Secure, relResolved.ReleaseID)
	srv.releaseExtCache.inflight[kPending] = true
	srv.releaseExtCache.inflight[kResolved] = true

	srv.releaseExtCache.entries[kPending] = releaseExternalSnapshot{
		Fingerprint:   releaseExternalFingerprint(relPending, false),
		FetchedAt:     time.Now().UTC().Add(-age),
		IncludedCases: relPending.IncludedCases,
		PRReport: &delivery.ReleasePRReport{
			PullRequests: []delivery.ReleasePRStatus{{CaseID: "CASE-1", State: "open", Mergeable: nil}},
		},
	}
	srv.releaseExtCache.entries[kResolved] = releaseExternalSnapshot{
		Fingerprint:   releaseExternalFingerprint(relResolved, false),
		FetchedAt:     time.Now().UTC().Add(-age),
		IncludedCases: relResolved.IncludedCases,
		PRReport: &delivery.ReleasePRReport{
			PullRequests: []delivery.ReleasePRStatus{{CaseID: "CASE-2", State: "open", Mergeable: &mergeableTrue}},
		},
	}

	// Open PR with Mergeable == nil must be treated as stale after 4s (pendingRefresh == true).
	_, pendingRefresh := srv.resolveReleaseExternalSnapshots(
		context.Background(),
		zone.Secure,
		[]releaseExternalTarget{{Release: relPending}},
		nil,
		true,
		false,
	)
	if !pendingRefresh {
		t.Fatalf("expected stale/refresh=true for open PR with mergeable=nil at age %v", age)
	}

	// Open PR with Mergeable != nil must remain fresh under 45s TTL (pendingRefresh == false).
	_, resolvedRefresh := srv.resolveReleaseExternalSnapshots(
		context.Background(),
		zone.Secure,
		[]releaseExternalTarget{{Release: relResolved}},
		nil,
		true,
		false,
	)
	if resolvedRefresh {
		t.Fatalf("expected fresh/refresh=false for open PR with mergeable!=nil at age %v", age)
	}
}
