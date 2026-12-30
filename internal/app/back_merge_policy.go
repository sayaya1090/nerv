package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type backMergePolicyChecker interface {
	CheckBackMergePolicy(context.Context, delivery.BackMergePolicy) error
}

// A project is the authority. Never accept a snapshot supplied by a plan author.
func (s *Service) pinBackMerge(ctx context.Context, r *delivery.Release) error {
	if r.BackMergePolicy != nil {
		return errors.New("역병합 정책은 프로젝트에서만 지정할 수 있습니다")
	}
	if r.ProjectID == "" && len(r.TargetIDs) > 0 && len(s.ListProjects(r.Zone)) > 0 {
		r.ProjectID = r.TargetIDs[0]
	}
	if r.ProjectID == "" {
		for _, p := range s.ListProjects(r.Zone) {
			if p.Zone == r.Zone && p.WorkspaceID == r.WorkspaceID && (r.TargetRepoID == "" || p.RepoID == r.TargetRepoID) {
				return errors.New("역병합 정책을 확인할 프로젝트를 선택하세요")
			}
		}
		for _, c := range s.connectorsSnapshot() {
			if _, managed := c.(backMergePolicyChecker); managed && r.ReleaseBranch != "" && c.Zone() == r.Zone && c.Provider() == "github" && (c.Name() == r.Deployment.Connector || repoMatchesTarget(r.TargetRepoID, c.Target())) {
				return errors.New("GitHub 역병합 방식을 지정할 프로젝트를 선택하세요")
			}
		}
		return nil
	} // projectless legacy API
	p, ok := s.GetProject(r.ProjectID, r.Zone)
	if r.TargetRepoID == "" {
		r.TargetRepoID = p.RepoID
	}
	if !ok || p.Zone != r.Zone || p.WorkspaceID != r.WorkspaceID || p.RepoID != r.TargetRepoID {
		return errors.New("역병합 프로젝트와 워크스페이스·저장소 연결을 확인하세요")
	}
	if err := p.BackMergeSettings.Validate(); err != nil {
		return fmt.Errorf("%s: %w", p.ProjectID, err)
	}
	policy := &delivery.BackMergePolicy{BackMergeSettings: p.BackMergeSettings, AutoMergePRs: r.AutoMergePRs, Base: r.BaseBranch, Branch: r.ReleaseBranch, Connector: p.CIConnector}
	r.BackMergePolicy = policy
	if r.PRForbidden() {
		if len(r.PinnedPRs) > 0 {
			return errors.New("PR 금지 프로젝트에서 고정 PR을 제거하세요")
		}
		r.AutoMergePRs = false
		policy.AutoMergePRs = false
	}
	if c := s.connectorsSnapshot()[p.CIConnector]; c != nil && c.Zone() == r.Zone && repoMatchesTarget(r.TargetRepoID, c.Target()) {
		policy.Repo = c.Target()
		if auto, ok := c.(interface{ AutoPR() bool }); ok {
			policy.AutoPR = auto.AutoPR()
		}
	}
	if r.Policy != nil && r.Policy.BackMerge != nil {
		b := r.Policy.BackMerge
		if policy.BackMergeMode != "actions" || b.Repo != policy.Repo || b.Connector != policy.Connector || b.BaseBranch != policy.Base || b.Workflow != policy.BackMergeWorkflow || b.CIWorkflow != policy.BackMergeCI {
			return errors.New("역병합 정책과 릴리즈 정책의 승인 대상이 다릅니다")
		}
	}
	if p.DefaultBranch != "" && r.BaseBranch != p.DefaultBranch {
		return errors.New("프로젝트에서 승인한 기준 브랜치를 지정하세요")
	}
	if r.BackMergeDisabled() {
		policy.Reason = "프로젝트에서 역병합 사용 안 함"
		return nil
	}
	approvedBase := p.DefaultBranch
	if approvedBase == "" && len(p.UpstreamTargets) > 0 {
		approvedBase = s.repoDefaultBranch(ctx, p.RepoID, p.WorkspaceID, p.Zone)
	}
	if r.Zone != zone.Secure || !delivery.ValidBackBranch(r.BaseBranch) || !delivery.ValidBackBranch(r.ReleaseBranch) || r.ReleaseBranch == r.BaseBranch || approvedBase != r.BaseBranch {
		return errors.New("승인된 기준 브랜치와 별도 릴리즈 브랜치를 지정하세요")
	}
	if p.CIConnector == "" || p.CIConnector != r.Deployment.Connector {
		return errors.New("프로젝트와 계획의 CI 커넥터 설정을 일치시키세요")
	}
	c, ops, ok := s.resolveGitHubOpsConnector(*r, p.CIConnector, "")
	if !ok || c.Name() != p.CIConnector || !repoMatchesTarget(r.TargetRepoID, c.Target()) || c.Provider() != "github" || !ops.AllowsPublicPush() || s.enforceConnectorOutboundReadPolicy(c, r.Zone) != nil {
		return errors.New("역병합 저장소·커넥터 또는 외부 전송 권한을 확인하세요")
	}
	policy.Repo = c.Target()
	if _, ok := c.(releaseHeadReader); !ok {
		return errors.New("릴리즈 브랜치 HEAD 조회 기능이 필요합니다")
	}
	if _, ok := c.(port.BranchComparator); !ok {
		return errors.New("원격 브랜치 비교 기능이 필요합니다")
	}
	if policy.BackMergeVerification == delivery.BackMergeNervCI && policy.BackMergeMode == "case" {
		if _, ok := c.(port.BackMergeCIVerifier); !ok {
			return errors.New("케이스 역병합에 PR별 NERV CI 검증 커넥터가 필요합니다")
		}
	}
	if policy.BackMergeMode == "actions" {
		a, ok := c.(port.BackMergeActions)
		if !ok {
			return errors.New("Actions 실행 연결이 필요합니다")
		}
		if _, ok := c.(port.BackMergeReader); !ok {
			return errors.New("역병합 PR 조회 연결이 필요합니다")
		}
		if login, status := a.BackMergeActor(ctx); login == "" || status != "" {
			info := backStages[status]
			return fmt.Errorf("Actions 실행자 확인 실패 · %s %s", info[0], info[1])
		}
	} else if creator, ok := c.(port.PullRequestCreator); !ok || !creator.AllowsPublicPush() {
		return errors.New("케이스 역병합 PR 생성 권한을 확인하세요")
	}
	checker, ok := c.(backMergePolicyChecker)
	if !ok {
		return errors.New("역병합 설정 확인 불가 · 커넥터의 사전 점검 지원을 확인하세요")
	}
	if err := checker.CheckBackMergePolicy(ctx, *policy); err != nil {
		return err
	}
	policy.Reason = "프로젝트 정책과 저장소 사전 점검 통과"
	return nil
}

func gateMatches(r delivery.Release, m delivery.BackMergeMilestone) bool {
	binding := m.ActionPolicy()
	if binding.Validate() != nil || binding.Repo != m.Repo || binding.BaseBranch != r.EffectiveBaseBranch() || m.Connector != r.Deployment.Connector || m.Candidate != r.Deployment.CandidateSHA || m.Branch != r.EffectiveReleaseBranch() || !repoMatchesTarget(r.TargetRepoID, m.Repo) {
		return false
	}
	if r.Policy != nil && r.Policy.BackMerge != nil {
		if r.Policy.Repo != binding.Repo || *r.Policy.BackMerge != binding || m.BaseBranch == "" {
			return false
		}
	}
	if r.BackMergePolicy == nil {
		if r.Policy != nil {
			return m.Verification == "" && r.Policy.BackMerge != nil
		}
		return m.Verification == "" && binding == delivery.LegacyBackMergePolicy(m.Connector)
	}
	p := r.BackMergePolicy
	return p.BackMergeVerification == m.Verification && p.BackMergeMode == "actions" && p.Validate() == nil && p.Repo == m.Repo && p.Connector == m.Connector && p.Base == r.EffectiveBaseBranch() && p.Base == m.BaseBranch && p.Branch == r.EffectiveReleaseBranch() && p.Branch == m.Branch && p.BackMergeWorkflow == m.Workflow && p.BackMergeCI == m.CIWorkflow && p.BackMergeCheck == m.RequiredCheck && p.BackMergeMethod == m.MergeMethod
}
