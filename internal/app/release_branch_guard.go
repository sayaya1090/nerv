package app

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func branchMismatch(actual, expected string) error {
	return fmt.Errorf("branch_mismatch: 대상 %q, 릴리즈 브랜치 %q. 양쪽 커밋 범위를 비교하고 변경분만 이관한 뒤 PR과 고정 SHA를 다시 확인하세요", actual, expected)
}

// Resolve from the release ledger on every operation. IncludedCases can be
// updated after the case and its PR were created, without a case event.
func (s *Service) caseRelease(ctx context.Context, c *caseflow.Case) (delivery.Release, error) {
	rels, err := s.ListReleases(ctx, c.Zone)
	if err != nil {
		return delivery.Release{}, err
	}
	id := strings.TrimSpace(c.TargetReleaseID)
	target, ok := rels[id]
	if id != "" && !ok {
		return delivery.Release{}, fmt.Errorf("release %q not found", id)
	}
	for _, r := range rels {
		if r.ReleaseID == id || !r.State.CanDeploy() || !slices.Contains(r.IncludedCases, c.ID) {
			continue
		}
		if target.ReleaseID != "" {
			return delivery.Release{}, fmt.Errorf("case %s has conflicting release assignments: %s, %s", c.ID, target.ReleaseID, r.ReleaseID)
		}
		target = r
	}
	if target.ReleaseID != "" && (target.Zone != c.Zone || target.WorkspaceID != "" && target.WorkspaceID != c.WorkspaceID) {
		return delivery.Release{}, fmt.Errorf("case %s outside release scope", c.ID)
	}
	if err := target.CheckBranchBinding(target.TargetRepoID); err != nil {
		return delivery.Release{}, err
	}
	return target, nil
}

// Check the live base rather than trusting the branch recorded when the PR opened.
func (s *Service) checkCasePRBase(ctx context.Context, c *caseflow.Case, r delivery.Release, conflictPR *caseflow.CasePullRequest) error {
	expected := r.EffectiveReleaseBranch()
	if expected == "" {
		return nil
	}
	prs := s.collectCasePullRequests(c)
	for i := len(prs) - 1; i >= 0; i-- {
		pr := prs[i]
		if conflictPR != nil && (pr.Number != conflictPR.Number || !strings.EqualFold(pr.Repo, conflictPR.Repo)) {
			continue
		}
		_, ops, ok := s.resolveGitHubOpsConnector(r, pr.Connector, pr.Repo)
		if !ok {
			return fmt.Errorf("PR #%d 대상 브랜치 조회 불가", pr.Number)
		}
		live, err := ops.GetPullRequestDetail(ctx, pr.Number)
		if err != nil {
			return err
		}
		if live.Merged || live.State == "closed" {
			if conflictPR != nil {
				return fmt.Errorf("PR #%d is no longer open", pr.Number)
			}
			continue
		}
		if live.BaseRef != expected {
			return branchMismatch(live.BaseRef, expected)
		}
		if pr.HeadBranch != "" && live.HeadRef != pr.HeadBranch {
			return fmt.Errorf("PR #%d head branch changed", pr.Number)
		}
	}
	return nil
}

func (s *Service) caseBranch(ctx context.Context, c *caseflow.Case, repoID, requested string) (string, error) {
	r, err := s.worktreeRelease(ctx, c, repoID)
	if err != nil {
		return "", err
	}
	if err := r.CheckBranchBinding(repoID); err != nil {
		return "", err
	}
	requested = strings.TrimSpace(requested)
	rb := r.EffectiveReleaseBranch()
	if rb == "" {
		if r.ReleaseID != "" {
			if requested != "" && requested != r.EffectiveBaseBranch() {
				return "", branchMismatch(requested, r.EffectiveBaseBranch())
			}
			return r.EffectiveBaseBranch(), nil
		}
		if requested != "" {
			return requested, nil
		}
		branch := s.repoDefaultBranch(ctx, repoID, c.WorkspaceID, c.Zone)
		if branch == "" && (len(s.ConfiguredRepoIDs(zone.Secure)) > 0 || s.hasRepositoryRoot()) {
			return "", fmt.Errorf("repository %q default branch not confirmed", repoID)
		}
		return branch, nil
	}
	if requested != "" && requested != rb {
		return "", branchMismatch(requested, rb)
	}
	if err := s.checkCasePRBase(ctx, c, r, nil); err != nil {
		return "", err
	}
	return rb, nil
}

func (s *Service) hasRepositoryRoot() bool {
	_, ok := s.cells.(interface{ RepositoryRoot(string) string })
	return ok
}

type releaseHeadReader interface {
	BranchHead(context.Context, string) (string, error)
}

func releaseContains(ctx context.Context, conn port.ExternalConnector, tip, commit string) error {
	if !isHexCommitSHA(tip) || !isHexCommitSHA(commit) {
		return fmt.Errorf("유효한 커밋 SHA 필요")
	}
	if tip == commit {
		return nil
	}
	cmp, ok := conn.(port.BranchComparator)
	if !ok {
		return fmt.Errorf("커밋 포함 여부 조회 불가")
	}
	result, err := cmp.CompareRefs(ctx, tip, commit)
	if err != nil {
		return err
	}
	if result.AheadBy != 0 || (result.Status != "behind" && result.Status != "identical") {
		return fmt.Errorf("%s에 %s 미포함", shortSHA(tip), shortSHA(commit))
	}
	return nil
}

func verifyReleaseMerges(ctx context.Context, conn port.ExternalConnector, tip string, merges []string) error {
	for _, sha := range merges {
		if err := releaseContains(ctx, conn, tip, sha); err != nil {
			return fmt.Errorf("릴리즈 브랜치에 병합 커밋 전파 및 확인 필요: %w", err)
		}
	}
	return nil
}

func releaseTip(ctx context.Context, conn port.ExternalConnector, branch string) (string, error) {
	reader, ok := conn.(releaseHeadReader)
	if !ok {
		return "", fmt.Errorf("%s HEAD 조회 불가", branch)
	}
	tip, err := reader.BranchHead(ctx, branch)
	if err != nil {
		return "", err
	}
	if !isHexCommitSHA(tip) {
		return "", fmt.Errorf("%s HEAD SHA 미확인", branch)
	}
	return strings.TrimSpace(tip), nil
}

// A pinned candidate may be older than the branch tip, but must contain
// every included merge in the deployment repository.
func (s *Service) checkReleaseCandidate(ctx context.Context, r delivery.Release, report *delivery.ReleasePRReport) error {
	branch := r.EffectiveReleaseBranch()
	if branch == "" {
		return nil
	}
	conn := s.connectorsSnapshot()[r.Deployment.Connector]
	if conn == nil && report != nil && len(report.PullRequests) > 0 {
		return fmt.Errorf("%s 배포 커넥터 미확인", branch)
	}
	if conn == nil || conn.Provider() != "github" {
		return nil
	}
	tip, err := releaseTip(ctx, conn, branch)
	if err != nil {
		return err
	}
	sha := r.Deployment.CandidateSHA
	if err := releaseContains(ctx, conn, tip, sha); err != nil {
		return fmt.Errorf("%s 후보 확인 실패: %w", branch, err)
	}
	if report != nil {
		for _, pr := range report.PullRequests {
			if pr.Merged && strings.EqualFold(pr.Repo, conn.Target()) {
				if err := releaseContains(ctx, conn, sha, pr.MergeSHA); err != nil {
					return fmt.Errorf("후보에 PR #%d 포함 확인 필요: %w", pr.Number, err)
				}
			}
		}
	}
	return nil
}
