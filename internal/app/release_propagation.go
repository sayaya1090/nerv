package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// ErrPredecessorReleaseNotIncluded is returned when a subsequent release attempts to deploy
// without containing commits already deployed by a preceding release on the same repository.
var ErrPredecessorReleaseNotIncluded = errors.New("predecessor released commits not included in target release")

// PredecessorReleaseGap describes missing commits from an already-released predecessor
// that have not yet been merged into a subsequent active release branch/candidate.
type PredecessorReleaseGap struct {
	PredecessorReleaseID string `json:"predecessor_release_id"`
	PredecessorVersion   string `json:"predecessor_version,omitempty"`
	PredecessorBranch    string `json:"predecessor_branch,omitempty"`
	PredecessorSHA       string `json:"predecessor_sha,omitempty"`
	TargetReleaseID      string `json:"target_release_id"`
	TargetBranch         string `json:"target_branch,omitempty"`
	TargetSHA            string `json:"target_sha,omitempty"`
	MissingCommits       int    `json:"missing_commits"`
	CompareStatus        string `json:"compare_status,omitempty"`
}

// ReleaseForwardMergeResult summarizes propagating a released branch forward into
// all subsequent active (unreleased) release branches on the same repository.
type ReleaseForwardMergeResult struct {
	SourceReleaseID string                   `json:"source_release_id"`
	SourceBranch    string                   `json:"source_branch"`
	Targets         []ReleaseBackMergeResult `json:"targets,omitempty"`
}

// SuggestedBaseBranch recommends branching a new release from the latest predecessor
// release branch when that predecessor has commits not yet back-merged into main.
type SuggestedBaseBranch struct {
	Branch               string `json:"branch"`
	DefaultBaseBranch    string `json:"default_base_branch"`
	PredecessorReleaseID string `json:"predecessor_release_id"`
	PredecessorVersion   string `json:"predecessor_version,omitempty"`
	PredecessorState     string `json:"predecessor_state,omitempty"`
	AheadCommits         int    `json:"ahead_commits"`
}

func sameReleaseRepository(a, b delivery.Release) bool {
	repoA := strings.TrimSpace(a.TargetRepoID)
	repoB := strings.TrimSpace(b.TargetRepoID)
	if repoA != "" && repoB != "" {
		return strings.EqualFold(repoA, repoB)
	}
	connA := strings.TrimSpace(a.Deployment.Connector)
	connB := strings.TrimSpace(b.Deployment.Connector)
	if connA != "" && connB != "" {
		return strings.EqualFold(connA, connB)
	}
	projA := strings.TrimSpace(a.ProjectID)
	projB := strings.TrimSpace(b.ProjectID)
	if projA != "" && projB != "" {
		return strings.EqualFold(projA, projB)
	}
	return false
}

// mergeReleaseBranchViaPR opens (or reuses) a Pull Request from headBranch into targetBranch,
// merges it automatically when clean, and delegates conflicts to AutoMergeConflictResolver.
func (s *Service) mergeReleaseBranchViaPR(
	ctx context.Context,
	rel delivery.Release,
	headBranch, targetBranch, title, body string,
) ReleaseBackMergeResult {
	res := ReleaseBackMergeResult{
		ReleaseID:     strings.TrimSpace(rel.ReleaseID),
		ReleaseBranch: strings.TrimSpace(headBranch),
		BaseBranch:    strings.TrimSpace(targetBranch),
	}
	if res.ReleaseBranch == "" || res.BaseBranch == "" || strings.EqualFold(res.ReleaseBranch, res.BaseBranch) {
		res.SkippedReason = "same_or_empty_branch"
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
	created, err := creator.CreatePullRequest(ctx, port.CreatePRRequest{
		Title:      title,
		Body:       body,
		HeadBranch: res.ReleaseBranch,
		BaseBranch: res.BaseBranch,
	})
	if err != nil {
		res.Error = fmt.Sprintf("create merge PR failed: %v", err)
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
		res.Error = fmt.Sprintf("inspect merge PR #%d failed: %v", created.Number, gErr)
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
				Kind:       delivery.ReleasePRKindForwardMerge,
				ReleaseID:  rel.ReleaseID,
				Connector:  conn.Name(),
				Repo:       conn.Target(),
				Number:     created.Number,
				Title:      title,
				URL:        res.PRURL,
				HeadBranch: res.ReleaseBranch,
				BaseBranch: res.BaseBranch,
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
		return triggerConflict("merge PR has merge conflicts")
	}

	mRes, mErr := ops.MergePullRequest(ctx, created.Number, port.GitHubPRMergeRequest{
		MergeMethod: string(delivery.PRMergeMethodMerge),
		SHA:         strings.TrimSpace(live.HeadSHA),
	})
	if mErr != nil {
		if isPRConflictError(mErr) {
			return triggerConflict(mErr.Error())
		}
		res.Error = fmt.Sprintf("merge PR #%d failed: %v", created.Number, mErr)
		return res
	}
	if !mRes.Merged {
		res.Error = fmt.Sprintf("merge PR #%d not confirmed merged: %s", created.Number, mRes.Message)
		return res
	}
	res.Merged = true
	res.MergeSHA = strings.TrimSpace(mRes.SHA)
	return res
}

// ForwardMergeReleasedBranchToActiveReleases propagates a newly released branch (release/vX)
// into every active, unreleased subsequent release branch (release/vY) on the same repository
// so that later deployments never drop or overwrite changes from earlier releases.
func (s *Service) ForwardMergeReleasedBranchToActiveReleases(ctx context.Context, released delivery.Release) ReleaseForwardMergeResult {
	srcBranch := released.EffectiveReleaseBranch()
	out := ReleaseForwardMergeResult{
		SourceReleaseID: strings.TrimSpace(released.ReleaseID),
		SourceBranch:    srcBranch,
	}
	if srcBranch == "" {
		return out
	}
	rels, err := s.ListReleases(ctx, released.Zone)
	if err != nil {
		return out
	}
	var activeTargets []delivery.Release
	for _, cand := range rels {
		if cand.ReleaseID == released.ReleaseID {
			continue
		}
		if cand.State == delivery.ReleaseReleased || cand.State == delivery.ReleaseRolledBack {
			continue
		}
		if s.GetReleaseArchive(cand.ReleaseID, released.Zone, cand.Zone).Archived {
			continue
		}
		if !sameReleaseRepository(released, cand) {
			continue
		}
		targetBranch := cand.EffectiveReleaseBranch()
		if targetBranch == "" || strings.EqualFold(targetBranch, srcBranch) {
			continue
		}
		activeTargets = append(activeTargets, cand)
	}
	slices.SortFunc(activeTargets, func(a, b delivery.Release) int {
		return strings.Compare(a.ReleaseID, b.ReleaseID)
	})

	srcRef := strings.TrimSpace(released.Deployment.CandidateSHA)
	if srcRef == "" {
		srcRef = srcBranch
	}

	for _, target := range activeTargets {
		targetBranch := target.EffectiveReleaseBranch()
		if conn, _, ok := s.resolveGitHubOpsConnector(target, target.Deployment.Connector, ""); ok && conn != nil {
			if comp, hasComp := conn.(port.BranchComparator); hasComp {
				if cmp, cErr := comp.CompareRefs(ctx, targetBranch, srcRef); cErr == nil && cmp.AheadBy == 0 {
					out.Targets = append(out.Targets, ReleaseBackMergeResult{
						ReleaseID:     target.ReleaseID,
						ReleaseBranch: srcBranch,
						BaseBranch:    targetBranch,
						SkippedReason: "already_included",
					})
					continue
				}
			}
		}
		title := fmt.Sprintf("nerv(%s): propagate released %s into %s", target.ReleaseID, srcBranch, targetBranch)
		body := fmt.Sprintf("Automatic forward-merge of released `%s` (%s) into active release branch `%s` (%s) so deployed changes are not lost in subsequent releases.",
			srcBranch, released.ReleaseID, targetBranch, target.ReleaseID)
		res := s.mergeReleaseBranchViaPR(ctx, target, srcBranch, targetBranch, title, body)
		out.Targets = append(out.Targets, res)
	}
	return out
}

// CheckPredecessorReleaseInclusion verifies whether the most recently released predecessor
// on the same repository is already an ancestor of target's candidate SHA / release branch.
// Returns (nil, nil) when included, when no predecessor exists, or when the connector does not
// implement port.BranchComparator.
func (s *Service) CheckPredecessorReleaseInclusion(ctx context.Context, target delivery.Release, stageID string) (*PredecessorReleaseGap, error) {
	return s.checkPredecessorInclusion(ctx, target, stageID, false)
}

// The planning view may follow an advanced branch. A deployment must verify
// the exact revision being deployed, even if a newer commit fixes the gap.
func (s *Service) checkPredecessorInclusion(ctx context.Context, target delivery.Release, stageID string, deploying bool) (*PredecessorReleaseGap, error) {
	conn, _, ok := s.resolveGitHubOpsConnector(target, target.Deployment.Connector, "")
	if !ok || conn == nil {
		return nil, nil
	}
	comp, hasComp := conn.(port.BranchComparator)
	if !hasComp {
		return nil, nil
	}
	rels, err := s.ListReleases(ctx, target.Zone)
	if err != nil {
		return nil, err
	}
	var preds []delivery.Release
	for _, cand := range rels {
		if cand.ReleaseID == target.ReleaseID || cand.WorkspaceID != target.WorkspaceID {
			continue
		}
		// A production deployment can be live while the overall release
		// is still testing post-production milestones. Use the stage receipt
		// binding, not a later plan revision, for that predecessor.
		stageReleased := stageID != "" && cand.StageStates[stageID] == delivery.ReleaseReleased
		if cand.State != delivery.ReleaseReleased && !(stageReleased && cand.State.CanDeploy() && compareReleaseSemVer(cand.Version, target.Version) < 0) {
			continue
		}
		if s.GetReleaseArchive(cand.ReleaseID, target.Zone, cand.Zone).Archived {
			continue
		}
		if !sameReleaseRepository(target, cand) {
			continue
		}
		if stageID != "" && len(cand.StageStates) > 0 && cand.StageStates[stageID] != delivery.ReleaseReleased {
			continue
		}
		preds = append(preds, cand)
	}
	if len(preds) == 0 {
		return nil, nil
	}
	// Choose the most recently released predecessor (latest DeployedAt, then highest SemVer, fallback to ReleaseID).
	slices.SortFunc(preds, func(a, b delivery.Release) int {
		atA := strings.TrimSpace(a.Deployment.DeployedAt)
		atB := strings.TrimSpace(b.Deployment.DeployedAt)
		if atA != atB {
			return strings.Compare(atB, atA)
		}
		if vc := compareReleaseSemVer(b.Version, a.Version); vc != 0 {
			return vc
		}
		return strings.Compare(b.ReleaseID, a.ReleaseID)
	})
	pred := preds[0]
	predBranch := pred.EffectiveReleaseBranch()
	predRef := strings.TrimSpace(pred.Deployment.CandidateSHA)
	if stageID != "" && len(pred.Deployment.Candidates) == 0 {
		if deployed := strings.TrimSpace(pred.StageDeployedSHA[stageID]); deployed != "" {
			predRef = deployed
		}
	}
	if predRef == "" {
		predRef = predBranch
	}
	targetBranch := target.EffectiveReleaseBranch()
	targetSHA := strings.TrimSpace(target.Deployment.CandidateSHA)
	targetRef := targetSHA
	if targetRef == "" {
		targetRef = targetBranch
	}
	if predRef == "" || targetRef == "" || strings.EqualFold(predRef, targetRef) {
		return nil, nil
	}
	cmp, cErr := comp.CompareRefs(ctx, targetRef, predRef)
	if cErr != nil {
		return nil, cErr
	}
	if cmp.AheadBy <= 0 {
		if deploying && cmp.Status != "behind" && cmp.Status != "identical" {
			return nil, fmt.Errorf("predecessor inclusion unconfirmed: %q", cmp.Status)
		}
		return nil, nil
	}
	// If target's stored CandidateSHA is stale compared to its own live release/v* branch,
	// re-check against targetBranch so an outdated local HEAD does not raise a false predecessor gap.
	if !deploying && targetBranch != "" && targetSHA != "" && !strings.EqualFold(targetBranch, targetSHA) {
		if adv, aErr := comp.CompareRefs(ctx, targetSHA, targetBranch); aErr == nil && adv.AheadBy > 0 {
			if branchCmp, bErr := comp.CompareRefs(ctx, targetBranch, predRef); bErr == nil {
				if branchCmp.AheadBy <= 0 {
					return nil, nil
				}
				cmp = branchCmp
			}
		}
	}
	return &PredecessorReleaseGap{
		PredecessorReleaseID: pred.ReleaseID,
		PredecessorVersion:   pred.Version,
		PredecessorBranch:    predBranch,
		PredecessorSHA:       predRef,
		TargetReleaseID:      target.ReleaseID,
		TargetBranch:         targetBranch,
		TargetSHA:            targetSHA,
		MissingCommits:       cmp.AheadBy,
		CompareStatus:        cmp.Status,
	}, nil
}

func compareReleaseSemVer(a, b string) int {
	pa := parseReleaseSemVerParts(a)
	pb := parseReleaseSemVerParts(b)
	for i := 0; i < 3; i++ {
		if pa[i] != pb[i] {
			if pa[i] < pb[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}

func parseReleaseSemVerParts(raw string) [3]int {
	s := strings.TrimPrefix(strings.TrimSpace(raw), "v")
	if idx := strings.IndexAny(s, "-+"); idx >= 0 {
		s = s[:idx]
	}
	parts := strings.Split(s, ".")
	var out [3]int
	for i := 0; i < 3 && i < len(parts); i++ {
		if n, err := strconv.Atoi(strings.TrimSpace(parts[i])); err == nil {
			out[i] = n
		}
	}
	return out
}

// MergePredecessorReleaseInto triggers an on-demand merge of a released predecessor's branch
// into targetReleaseID's release branch (e.g. from the one-click /releases banner button).
func (s *Service) MergePredecessorReleaseInto(ctx context.Context, targetReleaseID, predecessorReleaseID string) (ReleaseBackMergeResult, error) {
	rels, err := s.ListReleases(ctx, zone.Secure)
	if err != nil {
		return ReleaseBackMergeResult{}, err
	}
	target, ok := rels[strings.TrimSpace(targetReleaseID)]
	if !ok {
		return ReleaseBackMergeResult{}, fmt.Errorf("release %q not found", targetReleaseID)
	}
	var pred delivery.Release
	if pid := strings.TrimSpace(predecessorReleaseID); pid != "" {
		p, exists := rels[pid]
		if !exists {
			return ReleaseBackMergeResult{}, fmt.Errorf("predecessor release %q not found", pid)
		}
		pred = p
	} else {
		gap, gErr := s.CheckPredecessorReleaseInclusion(ctx, target, "")
		if gErr != nil {
			return ReleaseBackMergeResult{}, gErr
		}
		if gap == nil {
			return ReleaseBackMergeResult{
				ReleaseID:     target.ReleaseID,
				BaseBranch:    target.EffectiveReleaseBranch(),
				SkippedReason: "already_included",
			}, nil
		}
		pred = rels[gap.PredecessorReleaseID]
	}
	srcBranch := pred.EffectiveReleaseBranch()
	targetBranch := target.EffectiveReleaseBranch()
	title := fmt.Sprintf("nerv(%s): merge predecessor %s into %s", target.ReleaseID, srcBranch, targetBranch)
	body := fmt.Sprintf("On-demand merge of released predecessor `%s` (%s) into `%s` (%s) before deployment.",
		srcBranch, pred.ReleaseID, targetBranch, target.ReleaseID)
	return s.mergeReleaseBranchViaPR(ctx, target, srcBranch, targetBranch, title, body), nil
}

// SuggestReleaseBaseBranch inspects the latest released or active predecessor release branch
// and recommends branching a new release from it when it has commits ahead of defaultBaseBranch.
func (s *Service) SuggestReleaseBaseBranch(ctx context.Context, z zone.Zone, targetRepoID, connectorName, defaultBaseBranch string) *SuggestedBaseBranch {
	base := strings.TrimSpace(defaultBaseBranch)
	if base == "" {
		base = "main"
	}
	rels, err := s.ListReleases(ctx, z)
	if err != nil {
		return nil
	}
	probe := delivery.Release{
		Zone:         z,
		TargetRepoID: strings.TrimSpace(targetRepoID),
		Deployment:   delivery.DeploymentPlan{Connector: strings.TrimSpace(connectorName)},
	}
	var cands []delivery.Release
	for _, rel := range rels {
		if rel.State == delivery.ReleaseRolledBack {
			continue
		}
		if s.GetReleaseArchive(rel.ReleaseID, z, rel.Zone).Archived {
			continue
		}
		if !sameReleaseRepository(probe, rel) {
			continue
		}
		rb := rel.EffectiveReleaseBranch()
		if rb == "" || strings.EqualFold(rb, base) {
			continue
		}
		cands = append(cands, rel)
	}
	if len(cands) == 0 {
		return nil
	}
	slices.SortFunc(cands, func(a, b delivery.Release) int {
		return strings.Compare(b.ReleaseID, a.ReleaseID)
	})
	latest := cands[0]
	conn, _, ok := s.resolveGitHubOpsConnector(latest, latest.Deployment.Connector, "")
	if !ok || conn == nil {
		return nil
	}
	comp, hasComp := conn.(port.BranchComparator)
	if !hasComp {
		return nil
	}
	rb := latest.EffectiveReleaseBranch()
	cmp, cErr := comp.CompareRefs(ctx, base, rb)
	if cErr != nil || cmp.AheadBy <= 0 {
		return nil
	}
	return &SuggestedBaseBranch{
		Branch:               rb,
		DefaultBaseBranch:    base,
		PredecessorReleaseID: latest.ReleaseID,
		PredecessorVersion:   latest.Version,
		PredecessorState:     string(latest.State),
		AheadCommits:         cmp.AheadBy,
	}
}
