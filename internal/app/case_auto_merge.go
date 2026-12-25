package app

import (
	"context"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

// CaseAutoMergeResult summarizes automatic PR merging performed after a Case with
// auto_merge_on_verify=true reaches Verified.
type CaseAutoMergeResult struct {
	Attempted        bool                       `json:"attempted,omitempty"`
	Merged           bool                       `json:"merged,omitempty"`
	ReleaseID        string                     `json:"release_id,omitempty"`
	CandidateSHA     string                     `json:"candidate_sha,omitempty"`
	MergedCount      int                        `json:"merged_count,omitempty"`
	MergeSHA         string                     `json:"merge_sha,omitempty"`
	PRNumber         int                        `json:"pr_number,omitempty"`
	PRURL            string                     `json:"pr_url,omitempty"`
	SkippedReason    string                     `json:"skipped_reason,omitempty"`
	Error            string                     `json:"error,omitempty"`
	ReleaseAutoMerge *AutoMergeReleasePRsResult `json:"release_auto_merge,omitempty"`
}

// SetAutoMergeConflictResolver registers an optional callback (typically wired by web.Server)
// so case-triggered auto-merge can delegate conflicted PRs to the conflict-resolution pipeline.
func (s *Service) SetAutoMergeConflictResolver(fn func(ctx context.Context, releaseID string, pr delivery.ReleasePRStatus) ConflictResolvingPR) {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	s.autoMergeConflictResolver = fn
}

func (s *Service) getAutoMergeConflictResolver() func(ctx context.Context, releaseID string, pr delivery.ReleasePRStatus) ConflictResolvingPR {
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	return s.autoMergeConflictResolver
}

// AutoMergeVerifiedCasePR executes idempotent post-verify PR auto-merge when a Case has
// AutoMergeOnVerify enabled AND is linked to an unfinalized TargetReleaseID:
//   - Ensures the case is included in the target release and runs AutoMergeReleasePRsWithOptions
//     (merging open PRs into the release branch, resolving conflicts when a resolver is registered,
//     and advancing candidate_sha).
//   - If TargetReleaseID is empty, auto-merge is skipped ("target_release_required") so standalone
//     cases never silently merge into main and contaminate concurrent releases.
func (s *Service) AutoMergeVerifiedCasePR(ctx context.Context, caseID string) CaseAutoMergeResult {
	caseID = strings.TrimSpace(caseID)
	if caseID == "" {
		return CaseAutoMergeResult{}
	}
	c, err := s.LoadCase(ctx, caseID)
	if err != nil || c == nil || c.Aborted || !c.AutoMergeOnVerify {
		return CaseAutoMergeResult{}
	}
	if c.State != caseflow.Verified && c.State != caseflow.Closed {
		return CaseAutoMergeResult{}
	}

	targetRelID := strings.TrimSpace(c.TargetReleaseID)
	if targetRelID == "" {
		return CaseAutoMergeResult{SkippedReason: "target_release_required"}
	}
	rels, rErr := s.ListReleases(ctx, zone.Secure)
	if rErr != nil {
		return CaseAutoMergeResult{ReleaseID: targetRelID, Error: rErr.Error()}
	}
	rel, ok := rels[targetRelID]
	if !ok {
		return CaseAutoMergeResult{ReleaseID: targetRelID, SkippedReason: "release_not_found"}
	}
	if !rel.State.CanUpdateMilestones() {
		return CaseAutoMergeResult{ReleaseID: targetRelID, SkippedReason: "release_finalized"}
	}
	_ = s.ensureCaseIncludedInRelease(ctx, rel.ReleaseID, c.ID)

	autoResolve := true
	am := s.AutoMergeReleasePRsWithOptions(ctx, rel.ReleaseID, delivery.PRMergeMethodSquash, "auto-merge", AutoMergeOptions{
		AutoResolveConflicts: &autoResolve,
		OnConflictResolve:    s.getAutoMergeConflictResolver(),
	})
	res := CaseAutoMergeResult{
		Attempted:        am.Attempted,
		Merged:           am.MergedCount > 0,
		ReleaseID:        rel.ReleaseID,
		CandidateSHA:     am.CandidateSHA,
		MergedCount:      am.MergedCount,
		ReleaseAutoMerge: &am,
	}
	if len(am.Merged) > 0 {
		res.MergeSHA = am.Merged[len(am.Merged)-1].MergeSHA
		res.PRNumber = am.Merged[len(am.Merged)-1].Number
		res.PRURL = am.Merged[len(am.Merged)-1].URL
	} else if !am.Attempted {
		res.SkippedReason = "already_merged_or_no_open_pr"
	}
	return res
}
