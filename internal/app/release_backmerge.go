package app

import (
	"context"
	"fmt"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/port"
)

// ReleaseBackMergeResult summarizes syncing a released dedicated release branch
// (e.g. "release/v0.10.74") back into the repository's base branch (e.g. "main").
type ReleaseBackMergeResult struct {
	Attempted         bool                 `json:"attempted,omitempty"`
	Merged            bool                 `json:"merged,omitempty"`
	ReleaseID         string               `json:"release_id,omitempty"`
	ReleaseBranch     string               `json:"release_branch,omitempty"`
	BaseBranch        string               `json:"base_branch,omitempty"`
	PRNumber          int                  `json:"pr_number,omitempty"`
	PRURL             string               `json:"pr_url,omitempty"`
	MergeSHA          string               `json:"merge_sha,omitempty"`
	ConflictTriggered bool                 `json:"conflict_triggered,omitempty"`
	ConflictResolve   *ConflictResolvingPR `json:"conflict_resolve,omitempty"`
	SkippedReason     string               `json:"skipped_reason,omitempty"`
	Error             string               `json:"error,omitempty"`
}

// BackMergeReleasedBranchToMain opens (or reuses) a back-merge Pull Request from rel.EffectiveReleaseBranch()
// into rel.EffectiveBaseBranch() after a release reaches ReleaseReleased, merges it automatically when clean,
// and delegates merge conflicts to the registered AutoMergeConflictResolver pipeline.
func (s *Service) BackMergeReleasedBranchToMain(ctx context.Context, rel delivery.Release) ReleaseBackMergeResult {
	relBranch := rel.EffectiveReleaseBranch()
	baseBranch := rel.EffectiveBaseBranch()
	res := ReleaseBackMergeResult{
		ReleaseID:     strings.TrimSpace(rel.ReleaseID),
		ReleaseBranch: relBranch,
		BaseBranch:    baseBranch,
	}
	if relBranch == "" || strings.EqualFold(relBranch, baseBranch) {
		res.SkippedReason = "no_dedicated_release_branch"
		return res
	}
	conn, ops, ok := s.resolveGitHubOpsConnector(rel, rel.Deployment.Connector, "")
	if !ok || conn == nil || ops == nil {
		res.SkippedReason = "connector_unavailable"
		return res
	}
	creator, ok := conn.(port.PullRequestCreator)
	if !ok {
		res.SkippedReason = "pr_creator_unavailable"
		return res
	}

	res.Attempted = true
	title := fmt.Sprintf("nerv(%s): back-merge %s into %s", rel.ReleaseID, relBranch, baseBranch)
	body := fmt.Sprintf("Automatic back-merge of released branch `%s` into `%s` after `%s` (%s) completed deployment.", relBranch, baseBranch, rel.ReleaseID, rel.Version)
	created, err := creator.CreatePullRequest(ctx, port.CreatePRRequest{
		Title:      title,
		Body:       body,
		HeadBranch: relBranch,
		BaseBranch: baseBranch,
	})
	if err != nil {
		res.Error = fmt.Sprintf("create back-merge PR failed: %v", err)
		return res
	}
	res.PRNumber = created.Number
	res.PRURL = strings.TrimSpace(created.URL)
	if created.Number <= 0 {
		res.SkippedReason = "pr_number_unavailable"
		return res
	}

	live, gErr := ops.GetPullRequestDetail(ctx, created.Number)
	if gErr != nil {
		res.Error = fmt.Sprintf("inspect back-merge PR #%d failed: %v", created.Number, gErr)
		return res
	}
	if live.URL != "" {
		res.PRURL = strings.TrimSpace(live.URL)
	}
	if live.Merged {
		res.Merged = true
		res.SkippedReason = "already_merged"
		return res
	}
	if !strings.EqualFold(strings.TrimSpace(live.State), "open") {
		res.SkippedReason = "pr_not_open"
		return res
	}

	triggerConflict := func(detail string) ReleaseBackMergeResult {
		res.ConflictTriggered = true
		res.SkippedReason = "conflict"
		if resolver := s.getAutoMergeConflictResolver(); resolver != nil {
			prStatus := delivery.ReleasePRStatus{
				Kind:       delivery.ReleasePRKindBackMerge,
				ReleaseID:  rel.ReleaseID,
				Connector:  conn.Name(),
				Repo:       conn.Target(),
				Number:     created.Number,
				Title:      title,
				URL:        res.PRURL,
				HeadBranch: relBranch,
				BaseBranch: baseBranch,
				HeadSHA:    strings.TrimSpace(live.HeadSHA),
				State:      "open",
			}
			cr := resolver(ctx, rel.ReleaseID, prStatus)
			if cr.Number == 0 {
				cr.Number = created.Number
			}
			if cr.URL == "" {
				cr.URL = res.PRURL
			}
			res.ConflictResolve = &cr
			if cr.Status == ConflictResolveAutoMerged {
				res.Merged = true
				res.SkippedReason = ""
			}
		} else {
			res.Error = detail
		}
		return res
	}

	if live.Mergeable != nil && !*live.Mergeable {
		return triggerConflict("back-merge PR has merge conflicts")
	}

	mRes, mErr := ops.MergePullRequest(ctx, created.Number, port.GitHubPRMergeRequest{
		MergeMethod: string(delivery.PRMergeMethodMerge),
		SHA:         strings.TrimSpace(live.HeadSHA),
	})
	if mErr != nil {
		if isPRConflictError(mErr) {
			return triggerConflict(mErr.Error())
		}
		res.Error = fmt.Sprintf("merge back-merge PR #%d failed: %v", created.Number, mErr)
		return res
	}
	if !mRes.Merged {
		res.Error = fmt.Sprintf("back-merge PR #%d not confirmed merged: %s", created.Number, mRes.Message)
		return res
	}
	res.Merged = true
	res.MergeSHA = strings.TrimSpace(mRes.SHA)
	return res
}
