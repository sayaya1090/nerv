package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/port"
)

func isPeerChild(c *caseflow.Case) bool {
	return c.ParentCase != "" && strings.HasPrefix(c.ID, "CASE-peer-")
}

// Resolve the parent's live scope even for children created before assignment.
// Do not add a collaboration case to the release's required PR list.
func (s *Service) worktreeRelease(ctx context.Context, c *caseflow.Case, repo string) (delivery.Release, error) {
	r, err := s.caseRelease(ctx, c)
	if err != nil || !isPeerChild(c) {
		return r, err
	}
	seen := map[string]bool{c.ID: true}
	for isPeerChild(c) {
		if seen[c.ParentCase] {
			return delivery.Release{}, fmt.Errorf("peer parent cycle: %s", c.ParentCase)
		}
		parent, err := s.LoadCase(ctx, c.ParentCase)
		if err != nil {
			return delivery.Release{}, err
		}
		if parent.Zone != c.Zone || parent.WorkspaceID != c.WorkspaceID {
			return delivery.Release{}, fmt.Errorf("peer parent scope mismatch: %s", parent.ID)
		}
		seen[parent.ID] = true
		inherited, err := s.caseRelease(ctx, parent)
		if err != nil {
			return delivery.Release{}, err
		}
		if target := parent.VerificationTarget; target != nil && repo != "" {
			releases, e := s.ListReleases(ctx, parent.Zone)
			if e != nil {
				return delivery.Release{}, e
			}
			current, ok := releases[target.ReleaseID]
			if !ok || current.Zone != parent.Zone || current.WorkspaceID != parent.WorkspaceID || !current.State.CanDeploy() ||
				!slices.ContainsFunc(current.TestSchedule, func(m delivery.TestMilestone) bool {
					return checkVerificationBinding(current, m, parent.ID, target) == nil
				}) {
				return delivery.Release{}, ErrVerificationMilestoneScopeDenied
			}
			inherited = current
		}
		if id, _, _, repair := ParseReleaseFailureExternalRef(parent.ExternalRef); repair && (inherited.ReleaseID != id || inherited.EffectiveReleaseBranch() == "") {
			return delivery.Release{}, fmt.Errorf("릴리즈 수정 케이스 %s: %s 대상 브랜치 연결을 확인한 뒤 재할당하세요", parent.ID, id)
		}
		if inherited.ReleaseID != "" {
			if r.ReleaseID != "" && inherited.ReleaseID != r.ReleaseID {
				return delivery.Release{}, fmt.Errorf("peer release mismatch: %s / %s", r.ReleaseID, inherited.ReleaseID)
			}
			r = inherited
		}
		c = parent
	}
	if r.TargetRepoID != "" && repo != r.TargetRepoID {
		return delivery.Release{}, fmt.Errorf("peer repository mismatch: %q, %s 대상 저장소 %q의 쓰기 담당자에게 재할당하세요", repo, r.ReleaseID, r.TargetRepoID)
	}
	if r.EffectiveReleaseBranch() == "" {
		return r, nil
	}
	if len(r.Deployment.Candidates) > 0 {
		slug := repo
		if conn := s.connectorsSnapshot()[r.Deployment.Connector]; conn != nil {
			slug = conn.Target()
		}
		target, ok := r.Deployment.CandidateForRepo(slug, "")
		if !ok {
			target, ok = r.Deployment.CandidateForRepo(repo, "")
		}
		if !ok || !isHexCommitSHA(target.CommitSHA) {
			return delivery.Release{}, fmt.Errorf("%s: %q 저장소의 릴리즈 후보 SHA 확인 후 재할당하세요", r.ReleaseID, repo)
		}
		r.Deployment.CandidateSHA = target.CommitSHA
	}
	return r, nil
}

// A repair must never initialize a missing release branch from main.
func (s *Service) peerReleaseTip(ctx context.Context, c *caseflow.Case, repo, branch string) (string, error) {
	syncer, ok := s.cells.(port.RemoteBranchSyncer)
	if !ok {
		return "", fmt.Errorf("origin/%s 조회 불가: Git 동기화 제공자 확인 필요", branch)
	}
	_, creator, ok := s.findPRConnectorForRepo(ctx, c.WorkspaceID, repo)
	if !ok {
		return "", fmt.Errorf("origin/%s 조회 불가: %q 워크스페이스의 %q PR 커넥터 권한을 확인하세요", branch, c.WorkspaceID, repo)
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	tip, err := syncer.FetchRemoteBranch(ctx, repo, branch, creator.PushAuthToken())
	if err != nil {
		return "", fmt.Errorf("origin/%s 조회 실패: 브랜치와 NERV Git 권한 확인 후 재할당하세요: %w", branch, err)
	}
	if !isHexCommitSHA(tip) {
		return "", fmt.Errorf("origin/%s SHA 확인 불가: 브랜치 복구 후 재할당하세요", branch)
	}
	return strings.TrimSpace(tip), nil
}

func (s *Service) recheckPeerRelease(ctx context.Context, c *caseflow.Case, repo, branch string, cell port.Cell) error {
	if !isPeerChild(c) {
		return nil
	}
	r, err := s.worktreeRelease(ctx, c, repo)
	if err != nil {
		return err
	}
	rb := r.EffectiveReleaseBranch()
	if rb == "" {
		expected := r.EffectiveBaseBranch()
		if r.ReleaseID == "" {
			expected = s.repoDefaultBranch(ctx, repo, c.WorkspaceID, c.Zone)
		}
		if branch != "" && branch != expected {
			return branchMismatch(branch, expected)
		}
		return nil
	}
	if branch != rb {
		return branchMismatch(branch, rb)
	}
	tip, err := s.peerReleaseTip(ctx, c, repo, branch)
	if err != nil {
		return err
	}
	return s.checkPeerCheckout(ctx, cell, r, tip, cell.HeadSHA)
}

func (s *Service) checkPeerCheckout(ctx context.Context, cell port.Cell, r delivery.Release, tip, expected string) error {
	branch := r.EffectiveReleaseBranch()
	candidate := r.Deployment.CandidateSHA
	fail := func(reason string) error {
		return fmt.Errorf("peer base mismatch: %s origin/%s=%s candidate=%s worktree=%q: %s. 직접 checkout/merge하지 말고 NERV에서 릴리즈 기준을 동기화한 뒤 재할당하세요", r.ReleaseID, branch, tip, candidate, cell.Path, reason)
	}
	if !cell.RepoBacked || cell.Path == "" || !isHexCommitSHA(expected) || !isHexCommitSHA(tip) {
		return fail("관리 작업트리 또는 SHA 확인 불가")
	}
	repo := s.repository.Read
	if repo == nil {
		return port.ErrRepositoryUnavailable
	}
	if cell.RepoID != "" && r.TargetRepoID != "" && cell.RepoID != r.TargetRepoID {
		return fail("저장소 불일치")
	}
	head, err := repo.Head(ctx, cell.Path)
	if err != nil {
		return fmt.Errorf("%w: %w", fail("HEAD 조회 실패"), err)
	}
	if head != expected || cell.HeadSHA != head {
		return fail(fmt.Sprintf("HEAD=%s 할당=%s 기대=%s", head, cell.HeadSHA, expected))
	}
	for _, pair := range [][2]string{{tip, head}, {candidate, tip}} {
		if pair[0] == "" || pair[0] == pair[1] {
			continue
		}
		if !isHexCommitSHA(pair[0]) {
			return fail("유효하지 않은 후보 SHA")
		}
		if err := repo.CheckAncestor(ctx, cell.Path, pair[0], pair[1]); err != nil {
			return fmt.Errorf("%w: %w", fail(fmt.Sprintf("%s에 %s 포함 확인 실패", pair[1], pair[0])), err)
		}
	}
	dir, err := repo.GitDir(ctx, cell.Path)
	if err != nil {
		return fmt.Errorf("%w: %w", fail("Git 메타데이터 경로 확인 실패"), err)
	}
	if dir == "" {
		return fail("Git 메타데이터 경로 확인 실패")
	}
	// Check the harness identity without creating locks or widening the
	// delegate sandbox. Only the harness performs Git mutations.
	if err := syscall.Access(dir, 3); err != nil { // W_OK | X_OK
		return fmt.Errorf("NERV Git 메타데이터 %q 잠금 권한 확인 실패: %w. 관리자 권한 점검 후 작업트리를 재할당하세요", dir, err)
	}
	for _, name := range []string{"index.lock", "HEAD.lock", "ORIG_HEAD.lock"} {
		path := filepath.Join(dir, name)
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			if err == nil {
				err = os.ErrExist
			}
			return fmt.Errorf("Git 잠금 경로 %q: %w. NERV 관리자가 실행 중인 Git 작업과 메타데이터 권한을 확인한 뒤 재할당하세요", path, err)
		}
	}
	return nil
}
