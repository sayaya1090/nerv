package app

import (
	"context"
	"fmt"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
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
// AutoMergeOnVerify enabled:
//   - If TargetReleaseID is set and the release is still unfinalized, ensures the case is included
//     in the release and runs AutoMergeReleasePRsWithOptions (merging open PRs, resolving conflicts
//     when a resolver is registered, and advancing candidate_sha).
//   - If TargetReleaseID is empty, merges the case's open PR(s) directly into their base branch
//     using squash merge and deletes temporary nerv/* branches on success.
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
	if targetRelID != "" {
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
		am := s.AutoMergeReleasePRsWithOptions(ctx, rel.ReleaseID, "squash", "auto-merge", AutoMergeOptions{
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

	// Standalone general case auto-merge (no target release).
	if len(c.PullRequests) == 0 {
		return CaseAutoMergeResult{SkippedReason: "no_pr"}
	}
	scopeRel := delivery.Release{WorkspaceID: c.WorkspaceID, Zone: c.Zone}
	var res CaseAutoMergeResult
	alreadyMerged := 0
	for i := len(c.PullRequests) - 1; i >= 0; i-- {
		pr := c.PullRequests[i]
		if pr.Number <= 0 {
			continue
		}
		_, ops, ok := s.resolveGitHubOpsConnector(scopeRel, pr.Connector, pr.Repo)
		if !ok {
			if res.Error == "" {
				res.Error = fmt.Sprintf("PR #%d connector unavailable", pr.Number)
			}
			continue
		}
		live, gErr := ops.GetPullRequestDetail(ctx, pr.Number)
		if gErr != nil {
			if res.Error == "" {
				res.Error = gErr.Error()
			}
			continue
		}
		if live.Merged || !strings.EqualFold(strings.TrimSpace(live.State), "open") {
			alreadyMerged++
			continue
		}
		res.Attempted = true
		if live.Draft {
			res.SkippedReason = "draft"
			continue
		}
		if live.Mergeable != nil && !*live.Mergeable {
			res.SkippedReason = "conflict"
			continue
		}
		mRes, mErr := ops.MergePullRequest(ctx, pr.Number, port.GitHubPRMergeRequest{
			MergeMethod: "squash",
			SHA:         strings.TrimSpace(live.HeadSHA),
		})
		if mErr != nil {
			if isPRConflictError(mErr) {
				res.SkippedReason = "conflict"
			} else {
				res.Error = mErr.Error()
			}
			continue
		}
		if !mRes.Merged {
			res.Error = fmt.Sprintf("PR #%d: unconfirmed merge: %s", pr.Number, mRes.Message)
			continue
		}
		headBranch := strings.TrimSpace(live.HeadRef)
		if headBranch == "" {
			headBranch = strings.TrimSpace(pr.HeadBranch)
		}
		if strings.HasPrefix(headBranch, "nerv/") {
			if deleter, ok := ops.(interface {
				DeleteBranch(ctx context.Context, branch string) error
			}); ok {
				_ = deleter.DeleteBranch(ctx, headBranch)
			}
		}
		res.Merged = true
		res.MergedCount++
		res.MergeSHA = strings.TrimSpace(mRes.SHA)
		res.PRNumber = pr.Number
		res.PRURL = pr.URL
		if res.PRURL == "" {
			res.PRURL = live.URL
		}
	}
	if !res.Attempted && alreadyMerged > 0 {
		res.SkippedReason = "already_merged"
	}
	return res
}
