package app

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// PeerWork.SHA is the immutable edit. Head includes any subsequent integration
// commits. Neither an open PR nor handoff delivery proves release inclusion.
type PeerPublication struct {
	Scope         string       `json:"defect_scope,omitempty"`
	OpenCandidate string       `json:"open_candidate_sha,omitempty"`
	OpenHead      string       `json:"open_verified_head,omitempty"`
	OpenPrior     string       `json:"open_prior_head,omitempty"`
	ReviewRun     string       `json:"review_run,omitempty"`
	Recovery      PeerRecovery `json:"recovery,omitzero"`
	Blocker       string       `json:"blocker,omitempty"`
	Verifier      string       `json:"verifier,omitempty"`
	Verification  string       `json:"verification,omitempty"`
	Release       string       `json:"release_id"`
	Branch        string       `json:"base_branch"`
	Candidate     string       `json:"candidate_sha"`
	Connector     string       `json:"connector"`
	Repository    string       `json:"repository"`
	Tip           string       `json:"base_sha,omitempty"`
	Head          string       `json:"head_sha,omitempty"`
	PR            int          `json:"pr_number,omitempty"`
	URL           string       `json:"pr_url,omitempty"`
}

// A candidate may advance after a peer PR merges. Match the case link to the
// provider's final PR head (which later peers may have extended), and prove the
// merge is in the new candidate and the candidate in the outgoing work.
func (s *Service) mergedPeerIncluded(ctx context.Context, c *caseflow.Case, conn port.ExternalConnector, p PeerWork, candidate, outgoing string) bool {
	pub := p.Publication
	if pub.PR <= 0 || candidate == outgoing {
		return false
	}
	head := casePRBranchName(c.ID)
	var linkedHead, linkedMerge string
	for _, link := range c.PullRequests {
		if link.Number == pub.PR && link.Connector == pub.Connector && strings.EqualFold(link.Repo, pub.Repository) && link.HeadBranch == head && link.BaseBranch == pub.Branch {
			linkedHead, linkedMerge = link.HeadSHA, link.MergeSHA
			break
		}
	}
	reader, ok := conn.(interface {
		GetPullRequestDetail(context.Context, int) (port.GitHubPRDetail, error)
	})
	if !ok || !isHexCommitSHA(linkedHead) {
		return false
	}
	get := reader.GetPullRequestDetail
	if live, ok := conn.(interface {
		GetLivePullRequestSummary(context.Context, int) (port.GitHubPRDetail, error)
	}); ok {
		get = live.GetLivePullRequestSummary
	}
	pr, err := get(ctx, pub.PR)
	if err != nil || !pr.Merged || pr.Number != pub.PR || !strings.EqualFold(pr.HeadRepo, pub.Repository) ||
		pr.HeadRef != head || pr.BaseRef != pub.Branch || pr.HeadSHA != linkedHead || (linkedMerge != "" && linkedMerge != pr.MergeSHA) {
		return false
	}
	git, ok := s.cells.(interface {
		IsAncestor(context.Context, string, string, string) (bool, error)
	})
	if !ok {
		return false
	}
	// Squash merges preserve the merge SHA but need not retain the PR commits.
	for _, pair := range [][2]string{
		{p.SHA, pub.Head}, {pub.Head, linkedHead},
		{pub.Candidate, pr.MergeSHA}, {pr.MergeSHA, candidate}, {candidate, outgoing},
	} {
		if !isHexCommitSHA(pair[0]) || !isHexCommitSHA(pair[1]) {
			return false
		}
		if pair[0] == pair[1] {
			continue
		}
		if included, err := git.IsAncestor(ctx, p.Repo, pair[0], pair[1]); err != nil || !included {
			return false
		}
	}
	return true
}

func verifyPeerPR(ctx context.Context, conn port.ExternalConnector, n int, head, base, sha string) error {
	pr, err := livePeerPR(ctx, conn, n)
	if err != nil {
		return err
	}
	if pr.Number != n || pr.Merged || (pr.State != "open" && pr.State != "opened") || !strings.EqualFold(pr.HeadRepo, conn.Target()) || pr.HeadRef != head || pr.BaseRef != base || pr.HeadSHA != sha || !isHexCommitSHA(sha) {
		return fmt.Errorf("PR #%d 저장소·브랜치·상태·SHA 불일치", n)
	}
	return nil
}

func (g *peerGroup) activePublicationParent(ctx context.Context, parent *caseflow.Case, events []ledger.Event, owner string) bool {
	return parent.ID == g.c.ID && parent.Zone == zone.Secure && parent.WorkspaceID == g.c.WorkspaceID &&
		(parent.AssignedSeat == "" || parent.AssignedSeat == owner) &&
		parent.ParentCase == "" && parent.RemoteHandoff == nil && parent.Repair == nil &&
		parent.BackMerge == nil && parent.VerificationTarget == nil && !parent.Aborted && !parent.Interrupted &&
		parent.State != caseflow.Closed && parent.State != caseflow.Verified && !hasUnresolvedBlockingDecision(parent) &&
		g.svc.CaseRetryBlocker(ctx, parent, events) == "" && !g.svc.GetCaseArchive(parent.ID, parent.Zone, parent.Zone).Archived
}

// Reconstruct from the pinned SHA, never the local release ref or a delegate's
// working directory. Serialize writers of the same parent PR across seats.
func (g *peerGroup) publishPeer(ctx context.Context, child *caseflow.Case, seat archetype.Seat, p *PeerWork) error {
	s := g.svc
	lock := s.consultSessionLock("peer-pr\x00" + p.Repo + "\x00" + g.c.ID)
	lock.Lock()
	defer lock.Unlock()
	parent, events, err := s.LoadCaseWithEvents(ctx, g.c.ID)
	if err != nil {
		return err
	}
	pub := p.Publication
	if pub == nil || !g.activePublicationParent(ctx, parent, events, p.From) ||
		child.Zone != parent.Zone || child.WorkspaceID != parent.WorkspaceID || child.ParentCase != parent.ID ||
		child.ID != p.ChildCase || child.Aborted || child.Interrupted || child.State == caseflow.Closed ||
		seat.Zone != parent.Zone || seat.RepoID != p.Repo || seat.SeatID != p.To || child.AssignedSeat != p.To ||
		p.To == p.From || !isHexCommitSHA(p.SHA) || !isHexCommitSHA(p.Revision) {
		return fmt.Errorf("부모·피어 배정 또는 실행 범위 변경")
	}
	claimed := false
	for _, saved := range CasePeerWork(events) {
		if saved.ID == p.ID && saved.ChildCase == child.ID && saved.SHA == p.SHA && saved.ToSession == p.ToSession && saved.FromSession == p.FromSession &&
			saved.Revision == p.Revision && saved.Repo == p.Repo && saved.Publication != nil && *saved.Publication == *pub && saved.Status == p.Status && saved.To == seat.SeatID && saved.From == p.From {
			claimed = true
		}
	}
	if !claimed {
		return fmt.Errorf("저장된 수정 인계 요청 불일치")
	}
	r, err := s.worktreeRelease(ctx, child, p.Repo)
	if err != nil {
		return err
	}
	if !r.State.CanDeploy() || r.PRForbidden() || r.ReleaseID != pub.Release || r.EffectiveReleaseBranch() != pub.Branch || r.Deployment.CandidateSHA != pub.Candidate || !isHexCommitSHA(pub.Candidate) {
		return fmt.Errorf("릴리즈 정책·대상·후보 변경")
	}
	conn, creator, ok := s.findPRConnectorForRepo(ctx, parent.WorkspaceID, p.Repo)
	if !ok || (r.Deployment.Connector != "" && r.Deployment.Connector != conn.Name()) || conn.Name() != pub.Connector || conn.Target() != pub.Repository || conn.Zone() != parent.Zone {
		return fmt.Errorf("승인된 PR 커넥터 확인 필요")
	}
	branch, err := s.caseBranch(ctx, parent, p.Repo, pub.Branch)
	if err != nil {
		return err
	}
	tip, err := s.peerReleaseTip(ctx, child, p.Repo, branch)
	if err != nil {
		return err
	}
	head := casePRBranchName(parent.ID)
	// After a lost push response reuse only the exact proposed head recorded
	// before I/O. Never adopt an arbitrary commit from the remote branch.
	start := p.SHA
	if isHexCommitSHA(pub.Head) {
		if live, e := s.peerReleaseTip(ctx, child, p.Repo, head); e == nil && live == pub.Head {
			start = live
		}
	}
	pub.Tip = tip
	pub.Verification = "pending"
	wc, err := s.createWorkCellForSeat(ctx, seat, parent.ID, p.ID+"-publish", parent.Zone, start)
	if err != nil {
		return err
	}
	defer s.cells.Cleanup(context.WithoutCancel(ctx), wc)
	repo := s.repository.Read
	if err = s.checkPeerCheckout(ctx, wc, r, p.Revision, start); err != nil {
		return err
	}
	if err = repo.CheckAncestor(ctx, wc.Path, p.SHA, start); err != nil {
		return fmt.Errorf("게시 예정 HEAD에 수정 누락: %w", err)
	}
	if err = repo.CheckAncestor(ctx, wc.Path, p.Revision, tip); err != nil {
		return fmt.Errorf("원격 이력 변경 %s → %s: %w", p.Revision, tip, err)
	}
	// A missing local release branch is normal. Divergent local work remains
	// protected, even though no publication ever writes to it.
	local, err := repo.LocalTip(ctx, wc.Path, branch)
	if err != nil {
		return err
	}
	if local != "" {
		if err = repo.CheckAncestor(ctx, wc.Path, local, tip); err != nil {
			if !errors.Is(err, port.ErrNotAncestor) {
				return err
			}
			if err = repo.CheckAncestor(ctx, wc.Path, tip, local); err != nil {
				if !errors.Is(err, port.ErrNotAncestor) {
					return err
				}
				return fmt.Errorf("refs/heads/%s (%s) diverged from origin/%s (%s); reconcile local work before retry", branch, local, branch, tip)
			}
		}
	}
	var prior string
	for _, pr := range parent.PullRequests {
		if pr.HeadBranch != head || !strings.EqualFold(pr.Repo, conn.Target()) {
			continue
		}
		if pr.Connector == conn.Name() {
			live, e := livePeerPR(ctx, conn, pr.Number)
			if e == nil && live.Number == pr.Number && live.Merged && live.State == "closed" && live.HeadSHA == pr.HeadSHA && live.HeadRef == head && live.BaseRef == pr.BaseBranch && strings.EqualFold(live.HeadRepo, conn.Target()) {
				continue
			}
		}
		if prior != "" || pr.Connector != conn.Name() || pr.BaseBranch != branch {
			return fmt.Errorf("부모 PR 귀속 중복 또는 불일치")
		}
		prior, err = s.peerReleaseTip(ctx, child, p.Repo, head)
		if err != nil || (prior != pr.HeadSHA && prior != pub.Head) {
			return fmt.Errorf("부모 PR 원격 HEAD 변경")
		}
		if err := verifyPeerPR(ctx, conn, pr.Number, head, branch, prior); err != nil {
			return err
		}
		if prior != pr.HeadSHA {
			if e := repo.CheckAncestor(ctx, wc.Path, pr.HeadSHA, prior); e != nil {
				return fmt.Errorf("부모 PR 이력 변경: %w", e)
			}
			prior = pr.HeadSHA
		}
		if e := repo.CheckAncestor(ctx, wc.Path, p.SHA, prior); e != nil && !errors.Is(e, port.ErrNotAncestor) {
			return e
		} else if e == nil {
			pub.Head, pub.PR, pub.URL = prior, pr.Number, pr.URL
			return nil
		}
	}
	for _, base := range []string{tip, prior} {
		if base == "" || base == p.Revision {
			continue
		}
		delta, e := repo.Cherry(ctx, wc.Path, base, p.SHA, p.Revision)
		if e != nil {
			return e
		}
		if !strings.HasPrefix(delta, "+ ") || strings.Contains(delta, "\n- ") {
			return fmt.Errorf("이미 반영된 수정 또는 중복 확인 필요: %s", base)
		}
		if e = repo.CheckAncestor(ctx, wc.Path, base, wc.HeadSHA); e == nil {
			continue
		}
		if !errors.Is(e, port.ErrNotAncestor) {
			return e
		}
		wc.HeadSHA, err = s.cells.MergeIntoIntegration(ctx, wc, base, "nerv: reconcile "+parent.ID+" "+p.ID)
		if err != nil {
			return err
		}
	}
	if err = s.recheckPeerRelease(ctx, child, p.Repo, branch, wc); err != nil {
		return err
	}
	if latest, e := s.worktreeRelease(ctx, child, p.Repo); e != nil || latest.EffectiveReleaseBranch() != branch || latest.PRForbidden() || latest.ReleaseID != pub.Release || latest.Deployment.CandidateSHA != pub.Candidate || !latest.State.CanDeploy() {
		return fmt.Errorf("게시 직전 후보 변경")
	}
	current, history, err := s.LoadCaseWithEvents(ctx, parent.ID)
	if err != nil || current.AssignedSeat != parent.AssignedSeat || !g.activePublicationParent(ctx, current, history, p.From) {
		return fmt.Errorf("게시 직전 부모 상태 변경")
	}
	pub.Head = wc.HeadSHA
	if _, ok, e := g.record(ctx, *p, p.Status); e != nil || !ok {
		return fmt.Errorf("게시 예정 HEAD 기록 실패")
	}
	created, err := s.deliverCasePR(ctx, parent, seat, p.ToSession, p.ID, wc, branch, fmt.Sprintf("Peer edit %s · %s @ %s", p.SHA, pub.Release, pub.Candidate), conn, creator)
	if err != nil {
		return err
	}
	pub.PR, pub.URL = created.Number, created.URL
	return nil
}

func pendingPeerEdit(peers []PeerWork) string {
	for _, peer := range peers {
		if peer.Publication != nil && peer.SHA != "" && (peer.Publication.PR == 0 && peer.Publication.Recovery.TransferDecision == "" || peer.Publication.Verification != "passed") {
			return peerBlocker(peer)
		}
	}
	return ""
}

type peerResumeKey struct{}

// An explicit operator resume may finish publication after reconciliation.
// Never run the delegate again or rewrite the old child's result.
func (g *peerGroup) resumePeerPublication(ctx context.Context, p *PeerWork) error {
	s := g.svc
	if err := authorizeWork(ctx, g.c.WorkspaceID, g.c.ID); err != nil {
		return err
	}
	seats, err := s.caseSeats(ctx, g.c)
	if err != nil {
		return err
	}
	seat, ok := seats[p.To]
	if !ok || !s.CanSeatExecuteCaseAutonomously(seat) || s.prepareWorkSeat(g.c.WorkspaceID, g.c.Zone, seat) != nil || seat.RepoID != p.Repo || s.IsSeatProvisionIncomplete(ctx, g.c.Zone, p.To) {
		return fmt.Errorf("피어 쓰기 권한 및 저장소 재확인 필요")
	}
	child, err := s.LoadCase(ctx, p.ChildCase)
	if err != nil {
		return err
	}
	current, err := s.LoadCase(ctx, g.c.ID)
	if err != nil {
		return err
	}
	transfer := p.Publication.Recovery.TransferDecision != ""
	for id, d := range current.Decisions {
		if strings.HasPrefix(id, transferPrefix) && d.RefID == p.ID {
			transfer = true
		}
	}
	if p.Publication.PR > 0 || transfer {
		if handled, err := g.recoverMergedPeer(ctx, p, child); handled {
			return err
		}
	}
	if child.Aborted || child.State == caseflow.Closed || s.GetCaseArchive(child.ID, child.Zone, child.Zone).Archived {
		return fmt.Errorf("종료된 피어 수정")
	}
	pending, _, err := s.listPendingCaseCheckpoints(ctx, g.c.ID)
	if err != nil {
		return err
	}
	var saved caseCheckpoint
	for _, cp := range pending {
		if cp.Step == p.ID && cp.Head == p.SHA && cp.Base == p.Revision && cp.Repo == p.Repo && cp.Branch == p.Publication.Branch && cp.Seat == p.To && cp.Session == p.ToSession {
			saved = cp
		}
	}
	if p.Publication.PR == 0 {
		if saved.Head == "" {
			return fmt.Errorf("%s 원본 피어 체크포인트 불일치", peerMissing)
		}
		// Never recreate an unlinked PR for a historical assignment.
		r, e := s.worktreeRelease(ctx, g.c, p.Repo)
		if e != nil || r.ReleaseID != p.Publication.Release || r.EffectiveReleaseBranch() != p.Publication.Branch || r.Deployment.CandidateSHA != p.Publication.Candidate {
			return fmt.Errorf("%s %s", peerMissing, peerMismatch)
		}
		if err := g.publishPeer(ctx, child, seat, p); err != nil {
			return err
		}
		if _, ok, e := g.record(ctx, *p, p.Status); e != nil || !ok {
			return fmt.Errorf("부모 PR 복구 기록 실패")
		}
	}
	if saved.Head != "" {
		if err := saved.record(ctx, s, g.c, port.Cell{}); err != nil {
			return err
		}
	}
	g.verifyPeerPublication(ctx, p)
	if _, ok, e := g.record(ctx, *p, p.Status); e != nil || !ok {
		return fmt.Errorf("피어 검증 복구 기록 실패")
	}
	return nil
}

// Run only between owner turns. The requesting seat reviews the exact PR head
// in a separate verify cell. Never derive a pass from the child's hill state.
func (g *peerGroup) verifyPeerPublication(ctx context.Context, p *PeerWork) {
	s := g.svc
	pub := p.Publication
	pub.Verification = "pending"
	pub.Blocker = peerMismatch
	pub.Verifier = ""
	qa := g.owner
	if qa.SeatID == p.To || qa.SeatID != p.From || qa.Zone != zone.Secure || qa.RepoID != "" && qa.RepoID != p.Repo || s.delegates[qa.Delegate] == nil || s.prepareWorkSeat(g.c.WorkspaceID, g.c.Zone, qa) != nil {
		return
	}
	check := func() error {
		current, events, e := s.LoadCaseWithEvents(ctx, g.c.ID)
		if e != nil {
			return e
		}
		if !g.activePublicationParent(ctx, current, events, qa.SeatID) {
			return fmt.Errorf("검증 대상 변경")
		}
		r, e := s.worktreeRelease(ctx, current, p.Repo)
		if e != nil || !r.State.CanDeploy() || r.Deployment.CandidateSHA != pub.Candidate || r.ReleaseID != pub.Release || r.EffectiveReleaseBranch() != pub.Branch {
			return fmt.Errorf("검증 대상 릴리즈 변경")
		}
		conn, _, ok := s.findPRConnectorForRepo(ctx, current.WorkspaceID, p.Repo)
		if !ok || conn.Name() != pub.Connector || conn.Target() != pub.Repository {
			return fmt.Errorf("검증 커넥터 변경")
		}
		return verifyPeerPR(ctx, conn, pub.PR, casePRBranchName(current.ID), pub.Branch, pub.Head)
	}
	// Another peer may have advanced this same PR before delivery.
	current, err := s.LoadCase(ctx, g.c.ID)
	if err != nil {
		return
	}
	for _, pr := range current.PullRequests {
		if pr.Number == pub.PR && pr.Connector == pub.Connector && pr.Repo == pub.Repository && pr.HeadSHA != pub.Head {
			checker, ok := s.cells.(interface {
				IsAncestor(context.Context, string, string, string) (bool, error)
			})
			if !ok {
				return
			}
			if included, e := checker.IsAncestor(ctx, p.Repo, pub.Head, pr.HeadSHA); e != nil || !included {
				return
			}
			pub.Head = pr.HeadSHA
		}
	}
	if check() != nil {
		return
	}
	pub.Verifier = qa.SeatID
	source := port.Cell{ID: p.ID, RepoBacked: true, RepoID: p.Repo, BaseSHA: pub.Tip, HeadSHA: pub.Head, Zone: zone.Secure}
	pub.Scope = defectReviewScope(g.c)
	if err := s.verifyIsolatedChange(ctx, peerReviewCase(g.c, *p), source, qa, "peer_verify", check); err != nil {
		pub.Verification = "failed"
		pub.Blocker = peerFailed
		return
	}
	pub.Verification = "passed"
	pub.Blocker = ""
}
