package app

import (
	"context"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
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
// AutoMergeOnVerify enabled and an unambiguous active release assignment:
//   - Ensures the case is included in the target release and runs AutoMergeReleasePRsWithOptions
//     (merging open PRs into the release branch, resolving conflicts when a resolver is registered,
//     and advancing candidate_sha).
//   - If no release includes or is assigned to the case, auto-merge is skipped ("target_release_required") so standalone
//     cases never silently merge into main and contaminate concurrent releases.
func (s *Service) AutoMergeVerifiedCasePR(ctx context.Context, caseID string) CaseAutoMergeResult {
	return s.autoMergePublishedCase(ctx, caseID, false)
}
func (s *Service) autoMergePublishedCase(ctx context.Context, caseID string, awaitingReadback bool) CaseAutoMergeResult {
	caseID = strings.TrimSpace(caseID)
	if caseID == "" {
		return CaseAutoMergeResult{}
	}
	c, events, err := s.LoadCaseWithEvents(ctx, caseID)
	if err != nil || c == nil || c.Aborted || !c.AutoMergeOnVerify {
		return CaseAutoMergeResult{}
	}
	if c.State != caseflow.Verified && c.State != caseflow.Closed {
		l := pendingPostMerge(events)
		if !awaitingReadback || l == nil || c.State != caseflow.Coordinating || s.readbackBlocked(ctx, c, events) || !l.Check.satisfied(s.ListCaseSteps(c.ID, c.Zone, c.Zone)) {
			return CaseAutoMergeResult{}
		}
	}

	rel, rErr := s.caseRelease(ctx, c)
	if rErr != nil {
		return CaseAutoMergeResult{ReleaseID: c.TargetReleaseID, Error: rErr.Error()}
	}
	if awaitingReadback {
		l := pendingPostMerge(events)
		if l == nil || l.Check.Release != rel.ReleaseID || l.BaseBranch != rel.EffectiveReleaseBranch() {
			return CaseAutoMergeResult{SkippedReason: "release_changed"}
		}
	}
	if rel.PRForbidden() {
		return CaseAutoMergeResult{SkippedReason: "pr_forbidden"}
	}
	if rel.ReleaseID == "" {
		return CaseAutoMergeResult{SkippedReason: "target_release_required"}
	}
	if !rel.State.CanUpdateMilestones() {
		return CaseAutoMergeResult{ReleaseID: rel.ReleaseID, SkippedReason: "release_finalized"}
	}
	if err := s.ensureCaseIncludedInRelease(ctx, rel.ReleaseID, c.ID); err != nil {
		return CaseAutoMergeResult{ReleaseID: rel.ReleaseID, Error: err.Error()}
	}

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
