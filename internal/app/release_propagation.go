package app

import (
	"context"
	"errors"
	"fmt"
	"regexp"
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
	BlockedReason        string `json:"blocked_reason,omitempty"`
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

// Only three numeric components have an unambiguous order in both
// supported release schemes. Do not coerce missing components to zero.
var propagationVersion = regexp.MustCompile(`^v?[0-9]+[.][0-9]+[.][0-9]+$`)

func forwardScopeReason(src, dst delivery.Release) string {
	if src.PRForbidden() || dst.PRForbidden() {
		return "pr_forbidden"
	}
	if !src.Zone.Valid() || src.WorkspaceID != dst.WorkspaceID || src.Zone != dst.Zone || !sameReleaseRepository(src, dst) ||
		(strings.TrimSpace(src.TargetRepoID) == "") != (strings.TrimSpace(dst.TargetRepoID) == "") ||
		(strings.TrimSpace(src.TargetRepoID) == "" && (strings.TrimSpace(src.Deployment.Connector) == "" || src.Deployment.Connector != dst.Deployment.Connector)) {
		return "release_scope_mismatch"
	}
	for _, v := range []string{src.Version, dst.Version} {
		if !propagationVersion.MatchString(v) {
			return "version_order_unknown"
		}
		for _, part := range strings.Split(strings.TrimPrefix(v, "v"), ".") {
			if _, err := strconv.Atoi(part); err != nil {
				return "version_order_unknown"
			}
		}
	}
	if compareReleaseSemVer(src.Version, dst.Version) >= 0 {
		return "not_later_release"
	}
	return ""
}

// Recheck the actual destination branch on every attempt, including
// delayed conflict-resolution retries. The plan's candidate can be stale.
func (s *Service) forwardCheck(ctx context.Context, src, dst delivery.Release, headSHA string) ReleaseBackMergeResult {
	base, head := dst.EffectiveReleaseBranch(), src.EffectiveReleaseBranch()
	r := ReleaseBackMergeResult{ReleaseID: dst.ReleaseID, ReleaseBranch: head, BaseBranch: base}
	if reason := forwardScopeReason(src, dst); reason != "" {
		r.SkippedReason = reason
		return r
	}
	if src.State != delivery.ReleaseReleased || !isHexCommitSHA(src.Deployment.CandidateSHA) {
		r.SkippedReason = "unconfirmed_released_source"
		return r
	}
	if base == "" || head == "" || base == head || dst.State == delivery.ReleaseBackMerging || dst.State == delivery.ReleaseReleased || dst.State == delivery.ReleaseRolledBack || s.GetReleaseArchive(dst.ReleaseID, dst.Zone, dst.Zone).Archived {
		r.SkippedReason = "invalid_forward_target"
		return r
	}
	if err := s.requireUnusedVersion(ctx, dst); err != nil {
		r.SkippedReason = "publication_blocked"
		r.Error = err.Error()
		return r
	}
	conn, _, ok := s.resolveGitHubOpsConnector(dst, dst.Deployment.Connector, "")
	comp, canCompare := conn.(port.BranchComparator)
	if !ok || !canCompare {
		r.SkippedReason = "comparison_unavailable"
		return r
	}
	ref := src.Deployment.CandidateSHA
	if headSHA != "" {
		if err := releaseContains(ctx, conn, headSHA, ref); err != nil {
			r.SkippedReason = "source_not_in_head"
			r.Error = err.Error()
			return r
		}
		ref = headSHA
	}
	cmp, err := comp.CompareRefs(ctx, base, ref)
	switch {
	case err != nil:
		r.SkippedReason = "comparison_failed"
		r.Error = err.Error()
	case cmp.AheadBy == 0 && (cmp.Status == "identical" || cmp.Status == "behind"):
		r.SkippedReason = "already_included"
	case cmp.AheadBy > 0 && (cmp.Status == "ahead" || cmp.Status == "diverged"):
	default:
		r.SkippedReason = "comparison_unconfirmed"
	}
	return r
}

func (s *Service) checkForwardRetry(ctx context.Context, dst delivery.Release, head, base, connector, sha string) error {
	if dst.ReleaseID == "" || dst.EffectiveReleaseBranch() != base || head == "" || sha == "" || connector != dst.Deployment.Connector {
		return errors.New("forward_merge_binding_mismatch")
	}
	rels, err := s.ListReleases(ctx, dst.Zone)
	if err != nil {
		return err
	}
	var source delivery.Release
	for _, r := range rels {
		if r.EffectiveReleaseBranch() != head || r.Zone != dst.Zone || r.WorkspaceID != dst.WorkspaceID || !sameReleaseRepository(r, dst) {
			continue
		}
		if source.ReleaseID != "" {
			return errors.New("ambiguous_forward_source")
		}
		source = r
	}
	if source.State != delivery.ReleaseReleased {
		return errors.New("forward_source_not_released")
	}
	if check := s.forwardCheck(ctx, source, dst, sha); check.SkippedReason != "" {
		return fmt.Errorf("forward merge blocked: %s %s", check.SkippedReason, check.Error)
	}
	return nil
}

// mergeReleaseBranchViaPR opens (or reuses) a Pull Request from headBranch into targetBranch,
// merges it automatically when clean, and delegates conflicts to AutoMergeConflictResolver.
func (s *Service) mergeReleaseBranchViaPR(
	ctx context.Context,
	rel delivery.Release,
	headBranch, targetBranch, title, body, expectedSHA string,
) ReleaseBackMergeResult {
	res := ReleaseBackMergeResult{
		ReleaseID:     strings.TrimSpace(rel.ReleaseID),
		ReleaseBranch: strings.TrimSpace(headBranch),
		BaseBranch:    strings.TrimSpace(targetBranch),
	}
	if !s.permits(rel.Zone, rel.WorkspaceID, port.ReleaseExecution, port.RepositoryAccess, port.ConnectorAccess) {
		res.SkippedReason = "package unavailable"
		return res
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

	if live.HeadRef != res.ReleaseBranch || live.BaseRef != res.BaseBranch || live.HeadSHA != expectedSHA {
		res.SkippedReason = "branch_mismatch"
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

	if res.BaseBranch == rel.EffectiveReleaseBranch() {
		if err := s.recheckUnpublishedPlan(ctx, rel); err != nil {
			res.SkippedReason = "publication_blocked"
			res.Error = err.Error()
			return res
		}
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
		if cand.State == delivery.ReleaseBackMerging || cand.State == delivery.ReleaseReleased || cand.State == delivery.ReleaseRolledBack {
			continue
		}
		if s.GetReleaseArchive(cand.ReleaseID, released.Zone, cand.Zone).Archived {
			continue
		}
		if cand.WorkspaceID != released.WorkspaceID || cand.Zone != released.Zone || !sameReleaseRepository(released, cand) {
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

	for _, target := range activeTargets {
		targetBranch := target.EffectiveReleaseBranch()
		if check := s.forwardCheck(ctx, released, target, ""); check.SkippedReason != "" {
			out.Targets = append(out.Targets, check)
			continue
		}
		title := fmt.Sprintf("nerv(%s): propagate released %s into %s", target.ReleaseID, srcBranch, targetBranch)
		body := fmt.Sprintf("Automatic forward-merge of released `%s` (%s) into active release branch `%s` (%s) so deployed changes are not lost in subsequent releases.",
			srcBranch, released.ReleaseID, targetBranch, target.ReleaseID)
		res := s.mergeReleaseBranchViaPR(ctx, target, srcBranch, targetBranch, title, body, released.Deployment.CandidateSHA)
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
		if cand.ReleaseID == target.ReleaseID || cand.Zone != target.Zone || cand.WorkspaceID != target.WorkspaceID {
			continue
		}
		// A production deployment can be live while the overall release
		// is still testing post-production milestones. Use the stage receipt
		// binding, not a later plan revision, for that predecessor.
		stageReleased := stageID != "" && cand.StageStates[stageID] == delivery.ReleaseReleased
		if cand.State != delivery.ReleaseBackMerging && cand.State != delivery.ReleaseReleased && !(stageReleased && cand.State.CanDeploy() && compareReleaseSemVer(cand.Version, target.Version) < 0) {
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
	// Never advertise a reverse merge in the planning view. Deployment
	// still evaluates the pinned candidate independently of this hint.
	if !deploying && stageID == "" {
		if reason := forwardScopeReason(pred, target); reason != "" {
			return &PredecessorReleaseGap{PredecessorReleaseID: pred.ReleaseID, PredecessorVersion: pred.Version, TargetReleaseID: target.ReleaseID, BlockedReason: reason}, nil
		}
	}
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
		if gap.BlockedReason != "" {
			return ReleaseBackMergeResult{SkippedReason: gap.BlockedReason}, fmt.Errorf("forward merge blocked: %s", gap.BlockedReason)
		}
		pred = rels[gap.PredecessorReleaseID]
	}
	if check := s.forwardCheck(ctx, pred, target, ""); check.SkippedReason != "" {
		if check.SkippedReason == "already_included" {
			return check, nil
		}
		return check, fmt.Errorf("forward merge blocked: %s %s", check.SkippedReason, check.Error)
	}
	srcBranch := pred.EffectiveReleaseBranch()
	targetBranch := target.EffectiveReleaseBranch()
	title := fmt.Sprintf("nerv(%s): merge predecessor %s into %s", target.ReleaseID, srcBranch, targetBranch)
	body := fmt.Sprintf("On-demand merge of released predecessor `%s` (%s) into `%s` (%s) before deployment.",
		srcBranch, pred.ReleaseID, targetBranch, target.ReleaseID)
	return s.mergeReleaseBranchViaPR(ctx, target, srcBranch, targetBranch, title, body, pred.Deployment.CandidateSHA), nil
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
