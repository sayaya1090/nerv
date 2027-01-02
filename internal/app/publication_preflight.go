package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func (s *Service) assessForDelivery(ctx context.Context, c *caseflow.Case, seat archetype.Seat, conn port.ExternalConnector, request, report string, steps []CaseStep, changed bool, wf completionWorkflowContext, out *port.RunOutput) (*casePRTarget, bool, string, error) {
	if reason := completionTodoReason(wf.turn.step, steps); reason != "" {
		return nil, false, reason, nil
	}
	var target *casePRTarget
	if changed && wf.turn.cell.RepoBacked && wf.AutoPREnabled && c.BackMerge == nil {
		var err error
		target, err = s.preflightPublication(ctx, c, seat, wf.turn.cell, wf.branch, conn)
		if err != nil {
			return nil, false, "", err
		}
	}
	waiting, reason, err := s.assessCaseTurn(ctx, c, request, report, steps, changed, wf, out)
	return target, waiting, reason, err
}

const publicationBlocked = "PR 게시 보류: "

func publicationMismatch(field string, want, got any, action string) error {
	msg := fmt.Sprintf("%s%s 기대=%v 실제=%v. %s", publicationBlocked, field, want, got, action)
	if (field == "remote_head" || field == "candidate") && isHexCommitSHA(fmt.Sprint(got)) && action == repairHeadAction {
		return fmt.Errorf("%s: %w", msg, errReleaseMoved)
	}
	return fmt.Errorf("%s", msg)
}
func isPublicationBlock(err error) bool {
	return err != nil && strings.HasPrefix(err.Error(), publicationBlocked)
}

type leasedWorkBranch interface {
	RemoteWorkHead(context.Context, string, string, string) (string, error)
	PushWorkBranchExpected(context.Context, port.Cell, string, string, string) error
}

// Immutable across the judge and independent review. The candidate, the
// submission and the expected remote branch head play different roles.
type casePRTarget struct {
	connector, repository, release, base, head string
	number                                     int
	candidate, authorization, url              string
}

func (t *casePRTarget) compare(live *casePRTarget) error {
	for _, pair := range [][3]string{
		{"connector", t.connector, live.connector}, {"repository", t.repository, live.repository},
		{"release_id", t.release, live.release}, {"base_branch", t.base, live.base},
		{"candidate", t.candidate, live.candidate}, {"parent_pr", fmt.Sprint(t.number), fmt.Sprint(live.number)},
		{"remote_head", t.head, live.head},
	} {
		if pair[1] != pair[2] {
			action := repairLinkAction
			if pair[0] == "remote_head" || pair[0] == "candidate" {
				action = repairHeadAction
			}
			return publicationMismatch(pair[0], pair[1], pair[2], action)
		}
	}
	if t.authorization != live.authorization {
		return publicationMismatch("approval/policy", t.authorization, live.authorization, "승인과 릴리즈 정책을 다시 확인하세요.")
	}
	return nil
}

const repairLinkAction = "저장소와 부모 PR 연결을 복구한 뒤 게시를 재개하세요."
const repairHeadAction = "원격 이력을 다시 통합하고 검증하세요."

func (s *Service) publicationAccess(ctx context.Context, c *caseflow.Case, repo string, conn port.ExternalConnector) (port.PullRequestCreator, error) {
	current, creator, ok := s.findPRConnectorForRepo(ctx, c.WorkspaceID, repo)
	if !ok || c.Zone != zone.Secure || current.Zone() != c.Zone {
		if p, ok := s.cells.(port.WorkBranchPusher); ok && s.permits(c.Zone, c.WorkspaceID, port.RepositoryAccess, port.ConnectorAccess) {
			if slug, e := p.RemoteRepoSlug(ctx, repo); e == nil && !strings.EqualFold(slug, conn.Target()) {
				return nil, publicationMismatch("repository", conn.Target(), slug, repairLinkAction)
			}
		}
		return nil, publicationMismatch("auto_pr/allow_outbound_push", conn.Name()+" "+conn.Target(), "확인 불가", "워크스페이스·origin·게시 권한을 확인하세요.")
	}
	if current.Name() != conn.Name() || current.Target() != conn.Target() || current.Provider() != conn.Provider() {
		return nil, publicationMismatch("connector/repository", conn.Name()+" "+conn.Target(), current.Name()+" "+current.Target(), repairLinkAction)
	}
	return creator, nil
}

func (s *Service) preflightPublication(ctx context.Context, c *caseflow.Case, seat archetype.Seat, w port.Cell, base string, conn port.ExternalConnector) (*casePRTarget, error) {
	fresh, events, err := s.LoadCaseWithEvents(ctx, c.ID)
	if err != nil || fresh.WorkspaceID != c.WorkspaceID || fresh.Zone != c.Zone || fresh.State == caseflow.Verified || fresh.State == caseflow.Closed || fresh.Aborted || fresh.Interrupted || hasUnresolvedBlockingDecision(fresh) || operatorHold(fresh, events) != "" {
		return nil, publicationMismatch("case", c.ID, "확인 불가", "케이스 상태·승인을 확인하세요.")
	}
	if conn == nil || s.prepareWorkSeat(fresh.WorkspaceID, fresh.Zone, seat) != nil {
		return nil, publicationMismatch("seat/connector", seat.SeatID, "권한 확인 불가", "담당자와 게시 권한을 확인하세요.")
	}
	if w.RepoID != seat.RepoID {
		return nil, publicationMismatch("repo_id", seat.RepoID, w.RepoID, repairLinkAction)
	}
	creator, err := s.publicationAccess(ctx, fresh, w.RepoID, conn)
	if err != nil {
		return nil, err
	}
	rel, err := s.worktreeRelease(ctx, fresh, w.RepoID)
	if err != nil {
		return nil, publicationMismatch("release", fresh.TargetReleaseID, err, "릴리즈 귀속을 확인하세요.")
	}
	if fresh.TargetReleaseID != c.TargetReleaseID {
		return nil, publicationMismatch("release_id", c.TargetReleaseID, fresh.TargetReleaseID, repairLinkAction)
	}
	if rel.Deployment.Connector != "" && rel.Deployment.Connector != conn.Name() && len(rel.Deployment.Candidates) == 0 {
		return nil, publicationMismatch("release.connector", rel.Deployment.Connector, conn.Name(), repairLinkAction)
	}
	if rel.PRForbidden() {
		return nil, publicationMismatch("release.policy", "PR 허용", "PR 금지", "릴리즈 정책을 확인하세요.")
	}
	if rel.TargetRepoID != "" && rel.TargetRepoID != w.RepoID {
		return nil, publicationMismatch("release.repo_id", rel.TargetRepoID, w.RepoID, repairLinkAction)
	}
	if b := rel.EffectiveReleaseBranch(); b != "" && b != base {
		return nil, publicationMismatch("base_branch", b, base, repairLinkAction)
	}
	if !s.validCaseBranch(ctx, base) {
		return nil, publicationMismatch("base_branch", "유효한 대상", base, repairLinkAction)
	}
	scope, err := json.Marshal([]any{approvalScope(fresh), fresh.ProtectedPathsAllowed(), fresh.AssignedSeat, rel.Policy, rel.State, rel.Deployment.Connector, rel.Deployment.Candidates})
	if err != nil {
		return nil, publicationMismatch("approval/policy", "확인 가능", "확인 불가", repairLinkAction)
	}
	target := &casePRTarget{candidate: rel.Deployment.CandidateSHA, authorization: sha256Hex(scope), connector: conn.Name(), repository: conn.Target(), release: rel.ReleaseID, base: base}
	branch := casePRBranchName(c.ID)
	// Historical, already included peer PRs do not require an open parent.
	receipts := map[int][]*PeerPublication{}
	for _, p := range CasePeerWork(events) {
		pub := p.Publication
		if pub == nil || p.SHA == "" || p.Repo != w.RepoID {
			continue
		}
		if pub.Recovery.Candidate != "" {
			if pub.Verification != "passed" || !s.recoveredPeerIncluded(ctx, fresh, conn, p, rel, w.HeadSHA) {
				return nil, publicationMismatch("peer.recovery", "검증된 후보", pub.Verification, "현재 후보에서 독립 검증을 확인하세요.")
			}
			continue
		}
		if !rel.State.CanDeploy() || rel.ReleaseID == "" {
			return nil, publicationMismatch("release.state", "게시 가능", rel.State, "릴리즈 상태를 확인하세요.")
		}
		for _, pair := range [][3]string{{"release_id", rel.ReleaseID, pub.Release}, {"base_branch", base, pub.Branch}, {"connector", conn.Name(), pub.Connector}, {"repository", conn.Target(), pub.Repository}} {
			if pair[1] != pair[2] {
				return nil, publicationMismatch(pair[0], pair[1], pair[2], repairLinkAction)
			}
		}
		advanced := rel.Deployment.CandidateSHA != pub.Candidate || pub.OpenCandidate != ""
		if advanced && s.mergedPeerIncluded(ctx, fresh, conn, p, rel.Deployment.CandidateSHA, w.HeadSHA) {
			continue
		}
		if pub.PR <= 0 {
			if advanced {
				return nil, publicationMismatch("parent_pr", "기존 PR 번호", pub.PR, repairLinkAction)
			}
			continue
		}
		receipts[pub.PR] = append(receipts[pub.PR], pub)
	}
	for _, link := range fresh.PullRequests {
		if link.Connector != conn.Name() && !strings.EqualFold(link.Repo, conn.Target()) && len(fresh.PullRequests) > 1 {
			continue
		}
		peers := receipts[link.Number]
		if len(peers) == 0 && link.MergeSHA != "" {
			continue
		}
		if link.Connector != conn.Name() {
			return nil, publicationMismatch("connector", conn.Name(), link.Connector, repairLinkAction)
		}
		if !strings.EqualFold(link.Repo, conn.Target()) {
			return nil, publicationMismatch("repository", conn.Target(), link.Repo, repairLinkAction)
		}
		if link.HeadBranch != branch {
			return nil, publicationMismatch("head_branch", branch, link.HeadBranch, repairLinkAction)
		}
		if link.BaseBranch != base {
			return nil, publicationMismatch("base_branch", base, link.BaseBranch, repairLinkAction)
		}
		live, e := livePeerPR(ctx, conn, link.Number)
		if e != nil {
			return nil, publicationMismatch("parent_pr", link.Number, "조회 실패", repairLinkAction)
		}
		if len(peers) == 0 && live.Merged {
			continue
		}
		if live.Number != link.Number || link.Number <= 0 {
			return nil, publicationMismatch("parent_pr", link.Number, live.Number, repairLinkAction)
		}
		if live.Merged || live.State != "open" && live.State != "opened" {
			return nil, publicationMismatch("parent_pr.state", "open", live.State, repairLinkAction)
		}
		if !strings.EqualFold(live.HeadRepo, link.Repo) {
			return nil, publicationMismatch("head_repo", link.Repo, live.HeadRepo, repairLinkAction)
		}
		if live.HeadRef != branch {
			return nil, publicationMismatch("head_branch", branch, live.HeadRef, repairLinkAction)
		}
		if live.BaseRef != base {
			return nil, publicationMismatch("base_branch", base, live.BaseRef, repairLinkAction)
		}
		reviewed := false
		for _, receipt := range peers {
			if !s.peerAncestor(ctx, w.RepoID, receipt.Head, live.HeadSHA) {
				return nil, publicationMismatch("peer_head", receipt.Head, live.HeadSHA, repairHeadAction)
			}
			reviewed = reviewed || reviewedPeerTransition(receipt, link.Number, link.HeadSHA, live.HeadSHA)
		}
		// A later fast-forward is admissible only after the new assignment
		// has actually incorporated it. Peer receipts keep their own gate.
		restored := len(peers) == 0 && w.ReleaseCheckout != nil && w.ReleaseCheckout.PRHead == live.HeadSHA &&
			s.peerAncestor(ctx, w.RepoID, link.HeadSHA, live.HeadSHA) && s.peerAncestor(ctx, w.RepoID, live.HeadSHA, w.HeadSHA)
		if live.HeadSHA != link.HeadSHA && !reviewed && !restored {
			return nil, publicationMismatch("remote_head", link.HeadSHA, live.HeadSHA, repairHeadAction)
		}
		if target.number != 0 {
			return nil, publicationMismatch("parent_pr", target.number, link.Number, repairLinkAction)
		}
		target.number, target.head, target.url = link.Number, live.HeadSHA, link.URL
		delete(receipts, link.Number)
	}
	for n := range receipts {
		return nil, publicationMismatch("parent_pr", n, target.number, repairLinkAction)
	}
	provider, ok := s.cells.(leasedWorkBranch)
	if !ok {
		return nil, publicationMismatch("branch lease", "지원", "미지원", "Git 제공자를 확인하세요.")
	}
	remote, e := provider.RemoteWorkHead(ctx, w.RepoID, branch, creator.PushAuthToken())
	if e != nil {
		return nil, publicationMismatch("remote_head", branch, "조회 실패", "원격 브랜치와 조회 권한을 확인하세요.")
	}
	if target.number != 0 && (remote != target.head || remote == "") {
		return nil, publicationMismatch("remote_head", target.head, remote, repairHeadAction)
	}
	if remote != "" && !s.peerAncestor(ctx, w.RepoID, remote, w.HeadSHA) {
		return nil, publicationMismatch("remote_head", w.HeadSHA+"의 조상", remote, repairHeadAction)
	}
	target.head = remote
	return target, nil
}
