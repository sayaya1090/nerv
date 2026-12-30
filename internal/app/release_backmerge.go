package app

import (
	"context"
	"fmt"
	"time"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// ReleaseBackMergeResult summarizes syncing a released dedicated release branch
// (e.g. "release/v0.10.74") back into the repository's base branch (e.g. "main").
type ReleaseBackMergeResult struct {
	CaseID            string               `json:"case_id,omitempty"`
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

func (s *Service) attemptBackMerge(ctx context.Context, r delivery.Release, res ReleaseBackMergeResult, p *caseflow.BackMergeProgress) (result ReleaseBackMergeResult) {
	repo := ""
	if p := r.BackMergePolicy; p != nil {
		if p.BackMergeMode != "case" || p.Validate() != nil || p.Connector != r.Deployment.Connector || p.Base != r.EffectiveBaseBranch() || p.Branch != r.EffectiveReleaseBranch() {
			res.Error = "back-merge policy mismatch"
			return res
		}
		if !delivery.ValidCommitRevision(r.Deployment.CandidateSHA) {
			res.Error = "invalid back-merge candidate"
			return res
		}
		repo = p.Repo
	}
	conn, ops, ok := s.resolveGitHubOpsConnector(r, r.Deployment.Connector, repo)
	if !ok || conn == nil || ops == nil || r.BackMergePolicy != nil && (conn.Name() != r.BackMergePolicy.Connector || conn.Target() != repo || !ops.AllowsPublicPush() || s.enforceConnectorOutboundReadPolicy(conn, r.Zone) != nil) {
		res.Error = "connector_unavailable"
		return res
	}
	head, base := res.ReleaseBranch, res.BaseBranch
	var verifier port.BackMergeCIVerifier
	if policy := r.BackMergePolicy; policy != nil {
		checker, checkOK := conn.(backMergePolicyChecker)
		if policy.BackMergeVerification == delivery.BackMergeNervCI {
			verifier, ok = conn.(port.BackMergeCIVerifier)
			if !ok {
				res.Error = "NERV CI 검증 커넥터 필요"
				return res
			}
		}
		if !checkOK || r.Zone != zone.Secure || conn.Zone() != r.Zone || conn.Provider() != "github" || policy.Base != base || policy.Branch != head || !repoMatchesTarget(r.TargetRepoID, repo) || checker.CheckBackMergePolicy(ctx, *policy) != nil {
			res.Error = "역병합 사전 점검 실패 · 프로젝트에서 저장소 권한과 브랜치 보호 및 CI 설정을 확인하세요"
			return res
		}
	}
	res.Attempted = true
	if r.BackMergePolicy != nil {
		cmp, ok := conn.(port.BranchComparator)
		if !ok {
			res.Error = "remote comparison unavailable"
			return res
		}
		// A successful merge response can precede visibility on the remote branch.
		defer func() {
			if !result.Merged || result.PRNumber == 0 {
				return
			}
			for _, sha := range []string{result.MergeSHA, r.Deployment.CandidateSHA} {
				if delivery.ValidCommitRevision(sha) {
					diff, err := cmp.CompareRefs(ctx, sha, base)
					if err == nil && diff.BehindBy == 0 && (diff.Status == "identical" || diff.Status == "ahead") {
						continue
					}
				}
				result.Merged = false
				result.SkippedReason = "waiting"
				return
			}
		}()
	}
	title := fmt.Sprintf("nerv(%s): back-merge %s into %s", r.ReleaseID, head, base)
	body := fmt.Sprintf("Automatic back-merge after deployment of %s (%s).", r.ReleaseID, res.CaseID)
	if r.BackMergePolicy != nil {
		body += " Candidate: " + r.Deployment.CandidateSHA
	}
	if res.PRNumber == 0 {
		// A previous process may have merged the release before recording a PR number.
		if comp, ok := conn.(port.BranchComparator); ok && delivery.ValidCommitRevision(r.Deployment.CandidateSHA) {
			cmp, err := comp.CompareRefs(ctx, base, r.Deployment.CandidateSHA)
			if err != nil {
				res.Error = err.Error()
				return res
			}
			if cmp.AheadBy == 0 && (r.BackMergePolicy == nil || cmp.Status == "identical" || cmp.Status == "behind") {
				res.Merged = true
				res.SkippedReason = "already_merged"
				p.HeadSHA = r.Deployment.CandidateSHA
				return res
			}
		}
		creator, ok := conn.(port.PullRequestCreator)
		if !ok || !creator.AllowsPublicPush() {
			res.Error = "pr_creator_unavailable"
			return res
		}
		created, err := creator.CreatePullRequest(ctx, port.CreatePRRequest{Title: title, Body: body, HeadBranch: head, BaseBranch: base})
		if err != nil {
			res.Error = fmt.Sprintf("create back-merge PR failed: %v", err)
			return res
		}
		if created.Number <= 0 {
			res.Error = "pr_number_unavailable"
			return res
		}
		res.PRNumber, res.PRURL = created.Number, created.URL
		p.PRNumber, p.PRURL, p.Status = created.Number, created.URL, "inspecting"
		if err = s.saveBackMerge(ctx, *p); err != nil {
			res.Error = err.Error()
			return res
		}
	}
	inspect := func() (port.GitHubPRDetail, error) {
		pr, err := ops.GetPullRequestDetail(ctx, res.PRNumber)
		if err == nil && (pr.Number != res.PRNumber || pr.HeadRef != head || pr.BaseRef != base || pr.HeadSHA == "" || r.BackMergePolicy != nil && (pr.Body != body || pr.HeadRepo != repo || !delivery.ValidCommitRevision(pr.HeadSHA) || !delivery.ValidCommitRevision(pr.BaseSHA))) {
			err = fmt.Errorf("PR #%d branch or SHA mismatch", res.PRNumber)
		}
		return pr, err
	}
	live, err := inspect()
	if err != nil {
		res.Error = err.Error()
		return res
	}
	sameConflict := p.Status == "resolving" && p.HeadSHA == live.HeadSHA && p.BaseSHA == live.BaseSHA
	p.HeadSHA, p.BaseSHA = live.HeadSHA, live.BaseSHA
	res.PRURL = firstNonEmptyString(live.URL, res.PRURL)
	if comp, ok := conn.(port.BranchComparator); ok && delivery.ValidCommitRevision(r.Deployment.CandidateSHA) {
		// Never merge a reset release branch that no longer contains the deployed candidate.
		ref := live.HeadSHA
		if live.Merged {
			ref = base
		}
		if ref != r.Deployment.CandidateSHA {
			diff, e := comp.CompareRefs(ctx, ref, r.Deployment.CandidateSHA)
			if e != nil {
				res.Error = e.Error()
				return res
			}
			if diff.AheadBy != 0 || r.BackMergePolicy != nil && diff.Status != "behind" && diff.Status != "identical" {
				res.Error = "배포 후보가 병합 대상에 포함되지 않았습니다"
				return res
			}
		}
	}
	if live.Merged {
		res.Merged = true
		res.MergeSHA = live.MergeSHA
		return res
	}
	if live.State != "open" {
		res.Error = "pr_not_open"
		return res
	}
	if live.Mergeable != nil && !*live.Mergeable {
		res.ConflictTriggered = true
		if sameConflict {
			res.Error = "동일 SHA 충돌 미해결 · 기존 실행 확인 필요"
			return res
		}
		resolver := s.getAutoMergeConflictResolver()
		if resolver == nil {
			res.Error = "conflict resolver unavailable"
			return res
		}
		p.Status, p.Reason, p.NextAction = "resolving", "병합 충돌", "충돌 해소 후 같은 PR 재검증"
		p.RetryAt = time.Now().Add(5 * time.Minute).Unix()
		if err = s.saveBackMerge(ctx, *p); err != nil {
			res.Error = err.Error()
			return res
		}
		cr := resolver(ctx, r.ReleaseID, delivery.ReleasePRStatus{Kind: delivery.ReleasePRKindBackMerge, CaseID: res.CaseID, ReleaseID: r.ReleaseID, Connector: conn.Name(), Repo: conn.Target(), Number: live.Number, Title: title, URL: res.PRURL, HeadBranch: head, BaseBranch: base, HeadSHA: live.HeadSHA, State: "open"})
		res.ConflictResolve = &cr
		switch cr.Status {
		case ConflictResolveDelegated:
			res.SkippedReason = "conflict"
		case ConflictResolveRecheck, ConflictResolveAutoMerged:
			res.SkippedReason = "waiting"
		default:
			res.Error = firstNonEmptyString(cr.Message, "conflict resolution failed")
		}
		return res
	}
	res.SkippedReason = "waiting"
	if r.BackMergePolicy != nil && live.MergeableState != "clean" || live.Draft || live.Mergeable == nil || (live.MergeableState != "" && live.MergeableState != "clean" && live.MergeableState != "has_hooks") {
		return res
	}
	ci, hasCI := conn.(port.CIStatusProvider)
	required := r.Deployment.RequiredWorkflows
	if hasCI && len(required) == 0 {
		required = ci.RequiredWorkflows()
	}
	if len(required) > 0 {
		if !hasCI {
			res.SkippedReason = ""
			res.Error = "required CI unavailable"
			return res
		}
		checks, e := ci.FetchCommitCIStatus(ctx, live.HeadSHA, required)
		if e != nil {
			res.SkippedReason = ""
			res.Error = e.Error()
			return res
		}
		for _, wf := range required {
			found := false
			for _, check := range checks {
				if check.Workflow == wf && check.CommitSHA == live.HeadSHA {
					found = true
					break
				}
			}
			if !found {
				return res
			}
		}
		if status, _ := summarizePRCI(checks); status != delivery.CIStatusPassed || len(checks) < len(required) {
			if status == delivery.CIStatusFailed {
				res.SkippedReason = ""
				res.Error = "필수 CI 실패"
			}
			return res
		}
	}
	if verifier != nil {
		if e := verifier.VerifyBackMergeCI(ctx, *r.BackMergePolicy, live); e != nil {
			info, known := backStages[e.Error()]
			if !known {
				info = backStages["ci_unknown"]
			}
			res.Error = info[0] + " · " + info[1]
			return res
		}
	}
	fresh, err := inspect()
	if err != nil {
		res.SkippedReason = ""
		res.Error = err.Error()
		return res
	}
	if fresh.HeadSHA != live.HeadSHA {
		return res
	}
	if fresh.Merged {
		res.Merged = true
		res.MergeSHA = fresh.MergeSHA
		res.SkippedReason = ""
		return res
	}
	if fresh.BaseSHA != live.BaseSHA || fresh.MergeableState != live.MergeableState || fresh.State != "open" || fresh.Draft || fresh.Mergeable == nil || !*fresh.Mergeable {
		return res
	}
	if verifier != nil {
		reader, ok := conn.(releaseHeadReader)
		if !ok {
			res.Error = "기준 브랜치 조회 불가"
			return res
		}
		if tip, e := reader.BranchHead(ctx, base); e != nil || tip != fresh.BaseSHA {
			res.Error = "기준 브랜치 변경 또는 조회 실패 · CI 재확인 대기"
			return res
		}
	}
	res.SkippedReason = ""
	merged, err := ops.MergePullRequest(ctx, live.Number, port.GitHubPRMergeRequest{MergeMethod: string(delivery.PRMergeMethodMerge), SHA: live.HeadSHA})
	if err != nil {
		if isPRConflictError(err) {
			res.SkippedReason = "waiting"
			return res
		}
		res.Error = err.Error()
		return res
	}
	if !merged.Merged {
		res.Error = firstNonEmptyString(merged.Message, "merge not confirmed")
		return res
	}
	confirmed, err := inspect()
	if err != nil {
		res.Error = err.Error()
		return res
	}
	if !confirmed.Merged || confirmed.HeadSHA != live.HeadSHA {
		res.SkippedReason = "waiting"
		return res
	}
	res.Merged = true
	res.MergeSHA = firstNonEmptyString(confirmed.MergeSHA, merged.SHA)
	return res
}
