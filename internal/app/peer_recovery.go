package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

const (
	peerMissing  = "부모 PR 연결이 없습니다. 원본 체크포인트와 부모 PR 연결을 확인하세요."
	peerUnmerged = "미병합 PR입니다. 기존 PR의 대상과 병합 상태를 확인하세요."
	peerMismatch = "저장소·부모 PR·HEAD 또는 릴리즈 대상이 다릅니다. 연결과 후보를 대조하세요."
	peerAbsent   = "현재 후보에서 피어 변경을 확인할 수 없습니다. 되돌림·파일 내용·삭제·모드를 대조하고 필요한 변경을 별도 이관하세요."
	peerFailed   = "독립 검증 실패. 검증 기록을 확인하고 수정한 새 후보를 준비하세요."
	peerChanged  = "검증 중 후보·PR 또는 원장이 변경되었습니다. 최신 상태를 확인한 뒤 재개하세요."
)

type PeerRecovery struct {
	TransferDecision string `json:"transfer_decision,omitempty"`
	TransferPR       int    `json:"transfer_pr,omitempty"`
	TransferMode     string `json:"transfer_mode,omitempty"`
	Release          string `json:"release_id"`
	Branch           string `json:"base_branch"`
	Candidate        string `json:"candidate_sha"`
	Head             string `json:"head_sha"`
	Merge            string `json:"merge_sha"`
	Base             string `json:"pr_base_sha,omitempty"`
	Restored         string `json:"last_path_change,omitempty"`
	Paths            string `json:"paths_sha256"`
	Squash           bool   `json:"non_ancestral_head"`
}

func peerBlocker(p PeerWork) string {
	reason := p.Publication.Blocker
	switch {
	case p.Publication.PR == 0 && p.Publication.Recovery.TransferDecision != "" && reason != "":
		return fmt.Sprintf("피어 이관 %s · %s", p.SHA, reason)
	case p.Publication.PR <= 0:
		return fmt.Sprintf("피어 수정 %s · %s", p.SHA, peerMissing)
	case reason == "" && p.Publication.Verification == "failed":
		reason = peerFailed
	case reason == "":
		reason = "독립 검증 미확인. 부모 PR 연결과 현재 후보를 확인한 뒤 재개하세요."
	}
	return fmt.Sprintf("피어 수정 %s (PR #%d) %s", p.SHA, p.Publication.PR, reason)
}

func peerReviewCase(c *caseflow.Case, p PeerWork) *caseflow.Case {
	copy := *c
	copy.Goal = "피어 요청 범위만 독립 검증합니다. 부모 전체 인수 및 배포 승인은 별도입니다. " + p.Request
	copy.Details = fmt.Sprintf("기대 결과 %s\n원본 수정 %s..%s, 부모 PR #%d", p.Expected, p.Revision, p.SHA, p.Publication.PR)
	copy.Details += c.ApprovedDefects
	return &copy
}

// Completion and readback must not consume a verdict for another candidate.
func (s *Service) pendingPeerReview(ctx context.Context, c *caseflow.Case, events []ledger.Event) string {
	peers := CasePeerWork(events)
	if reason := pendingPeerEdit(peers); reason != "" {
		return reason
	}
	for _, p := range peers {
		if p.Publication != nil && p.SHA != "" && s.peerNeedsReview(ctx, c, p) {
			return fmt.Sprintf("피어 수정 %s의 검증 대상 변경. 현재 릴리즈 후보에서 독립 검증을 위해 재개하세요.", p.SHA)
		}
	}
	return ""
}

func (s *Service) peerNeedsReview(ctx context.Context, c *caseflow.Case, p PeerWork) bool {
	pub := p.Publication
	if (pub.PR <= 0 && (pub.Recovery.TransferDecision == "" || pub.Recovery.Candidate == "")) || pub.Verification != "passed" {
		return true
	}
	c, events, err := s.LoadCaseWithEvents(ctx, c.ID)
	if err != nil {
		return true
	}
	if pub.Scope != defectReviewScope(c) {
		return true
	}
	r, err := s.worktreeRelease(ctx, c, p.Repo)
	if err != nil {
		return true
	}
	if proof := pub.Recovery; proof.Candidate != "" {
		if pub.ReviewRun == "" || pub.Verifier != p.From || pub.Verifier == p.To {
			return true
		}
		if pub.PR == 0 {
			latest, why := s.acceptedTransfer(ctx, c, events, p)
			return why != "" || latest != proof
		}
		conn, _, ok := s.findPRConnectorForRepo(ctx, c.WorkspaceID, p.Repo)
		if !ok || conn.Name() != pub.Connector || conn.Target() != pub.Repository || conn.Zone() != c.Zone || !peerTipMatches(ctx, conn, r) {
			return true
		}
		pr, e := livePeerPR(ctx, conn, pub.PR)
		if e != nil {
			return true
		}
		latest, why := s.peerProof(ctx, c, p, r, pr)
		return why != "" || latest != proof
	}
	if pub.OpenCandidate != "" {
		conn, _, ok := s.findPRConnectorForRepo(ctx, c.WorkspaceID, p.Repo)
		if !ok || conn.Name() != pub.Connector || conn.Target() != pub.Repository || conn.Zone() != c.Zone || pub.Verifier != p.From || p.From == p.To || pub.ReviewRun == "" || r.ReleaseID != pub.Release || r.EffectiveReleaseBranch() != pub.Branch || pub.OpenCandidate != r.Deployment.CandidateSHA || !peerTipMatches(ctx, conn, r) {
			return true
		}
		link, err := openPeerLink(ctx, c, conn, pub.Branch, pub.PR, nil)
		return err != nil || link.HeadSHA != pub.OpenHead
	}
	return r.ReleaseID != pub.Release || r.EffectiveReleaseBranch() != pub.Branch || r.Deployment.CandidateSHA != pub.Candidate
}

type peerTreeReader interface {
	IsAncestor(context.Context, string, string, string) (bool, error)
	PeerChangeDigest(context.Context, string, string, string, string, string, string) (string, string, error)
}

func livePeerPR(ctx context.Context, conn port.ExternalConnector, n int) (port.GitHubPRDetail, error) {
	if live, ok := conn.(interface {
		GetLivePullRequestSummary(context.Context, int) (port.GitHubPRDetail, error)
	}); ok {
		return live.GetLivePullRequestSummary(ctx, n)
	}
	if rd, ok := conn.(interface {
		GetPullRequestDetail(context.Context, int) (port.GitHubPRDetail, error)
	}); ok {
		return rd.GetPullRequestDetail(ctx, n)
	}
	return port.GitHubPRDetail{}, fmt.Errorf("PR 조회 불가")
}

func (s *Service) peerProof(ctx context.Context, c *caseflow.Case, p PeerWork, r delivery.Release, pr port.GitHubPRDetail) (PeerRecovery, string) {
	var none PeerRecovery
	pub := p.Publication
	branch := r.EffectiveReleaseBranch()
	candidate := r.Deployment.CandidateSHA
	if !r.State.CanDeploy() || r.PRForbidden() || branch == "" || r.ReleaseID == "" || (r.TargetRepoID != "" && r.TargetRepoID != p.Repo) || (r.Deployment.Connector != "" && r.Deployment.Connector != pub.Connector) ||
		pr.Number != pub.PR || !strings.EqualFold(pr.HeadRepo, pub.Repository) || pr.HeadRef != casePRBranchName(c.ID) || pr.BaseRef != pub.Branch || !isHexCommitSHA(pr.MergeSHA) {
		return none, peerMismatch
	}
	linked := false
	for _, link := range c.PullRequests {
		if link.Number != pub.PR || link.Connector != pub.Connector || !strings.EqualFold(link.Repo, pub.Repository) {
			continue
		}
		if linked || link.BaseBranch != pr.BaseRef || link.HeadBranch != pr.HeadRef || link.HeadSHA != pr.HeadSHA || (link.MergeSHA != "" && link.MergeSHA != pr.MergeSHA) {
			return none, peerMismatch
		}
		linked = true
	}
	if !linked {
		return none, peerMissing
	}
	git, ok := s.cells.(peerTreeReader)
	if !ok || !pr.Merged || pr.State != "closed" {
		return none, peerMismatch
	}
	ancestor := func(a, b string) bool {
		if !isHexCommitSHA(a) || !isHexCommitSHA(b) {
			return false
		}
		ok, e := git.IsAncestor(ctx, p.Repo, a, b)
		return e == nil && ok
	}
	if !ancestor(pub.Candidate, p.Revision) || !ancestor(p.Revision, p.SHA) || !ancestor(p.SHA, pub.Head) || !ancestor(pub.Head, pr.HeadSHA) || !ancestor(pub.Candidate, pr.MergeSHA) {
		return none, peerMismatch
	}
	if !ancestor(pr.MergeSHA, candidate) {
		return none, peerAbsent
	}
	direct, err := git.IsAncestor(ctx, p.Repo, pr.HeadSHA, pr.MergeSHA)
	if err != nil {
		return none, peerMismatch
	}
	digest, last, err := git.PeerChangeDigest(ctx, p.Repo, p.Revision, p.SHA, pr.HeadSHA, pr.MergeSHA, candidate)
	if err != nil || digest == "" {
		return none, peerAbsent
	}
	return PeerRecovery{Release: r.ReleaseID, Branch: branch, Candidate: candidate, Head: pr.HeadSHA, Merge: pr.MergeSHA, Paths: digest, Restored: last, Base: pr.BaseSHA, Squash: !direct}, ""
}

func peerTipMatches(ctx context.Context, conn port.ExternalConnector, r delivery.Release) bool {
	reader, ok := conn.(interface {
		BranchHead(context.Context, string) (string, error)
	})
	if !ok || r.EffectiveReleaseBranch() == "" {
		return false
	}
	head, err := reader.BranchHead(ctx, r.EffectiveReleaseBranch())
	return err == nil && head == r.Deployment.CandidateSHA
}

func (s *Service) recoveredPeerIncluded(ctx context.Context, c *caseflow.Case, conn port.ExternalConnector, p PeerWork, r delivery.Release, outgoing string) bool {
	if p.Publication.PR == 0 {
		proof := p.Publication.Recovery
		if proof.TransferDecision == "" || proof.Candidate != r.Deployment.CandidateSHA || outgoing == proof.Candidate || !isHexCommitSHA(outgoing) || s.peerNeedsReview(ctx, c, p) {
			return false
		}
		git, ok := s.cells.(peerTreeReader)
		if !ok {
			return false
		}
		yes, err := git.IsAncestor(ctx, p.Repo, proof.Candidate, outgoing)
		return err == nil && yes
	}
	pr, err := livePeerPR(ctx, conn, p.Publication.PR)
	if err != nil {
		return false
	}
	proof, reason := s.peerProof(ctx, c, p, r, pr)
	if !peerTipMatches(ctx, conn, r) || reason != "" || proof != p.Publication.Recovery || !isHexCommitSHA(outgoing) || outgoing == proof.Candidate {
		return false
	}
	ok, err := s.cells.(peerTreeReader).IsAncestor(ctx, p.Repo, proof.Candidate, outgoing)
	return err == nil && ok
}

// Reconcile a delivered edit only on explicit resume. Preserve the immutable
// publication fields and append a new result against the exact observed stream.
func (g *peerGroup) recoverMergedPeer(ctx context.Context, p *PeerWork, child *caseflow.Case) (bool, error) {
	s, qa := g.svc, g.owner
	lock := s.consultSessionLock("peer-pr\x00" + p.Repo + "\x00" + g.c.ID)
	lock.Lock()
	defer lock.Unlock()
	current, events, err := s.LoadCaseWithEvents(ctx, g.c.ID)
	if err != nil {
		return true, err
	}
	pub := p.Publication
	if !g.activePublicationParent(ctx, current, events, qa.SeatID) || qa.SeatID == p.To || qa.SeatID != p.From || qa.Zone != zone.Secure || qa.RepoID != "" && qa.RepoID != p.Repo || s.delegates[qa.Delegate] == nil || s.prepareWorkSeat(current.WorkspaceID, current.Zone, qa) != nil ||
		child.Aborted || child.Interrupted || child.ParentCase != current.ID || child.Zone != current.Zone || child.WorkspaceID != current.WorkspaceID || child.AssignedSeat != p.To || child.ID != p.ChildCase || strings.TrimSpace(p.Request) == "" {
		return true, fmt.Errorf("%s", peerMismatch)
	}
	claimed := false
	for _, saved := range CasePeerWork(events) {
		if saved.ID == p.ID && saved.Status == p.Status && saved.SHA == p.SHA && saved.Revision == p.Revision && saved.ChildCase == p.ChildCase && saved.FromSession == p.FromSession && saved.ToSession == p.ToSession && saved.Repo == p.Repo && saved.From == p.From && saved.To == p.To && saved.Publication != nil && *saved.Publication == *pub && saved.Request == p.Request && saved.Expected == p.Expected {
			*p = saved
			pub = p.Publication
			claimed = true
		}
	}
	if !claimed {
		return true, fmt.Errorf("%s", peerChanged)
	}
	freshChild, childEvents, err := s.LoadCaseWithEvents(ctx, child.ID)
	if err != nil || len(childEvents) == 0 || freshChild.Aborted || freshChild.Interrupted || freshChild.AssignedSeat != p.To || freshChild.ParentCase != current.ID {
		return true, fmt.Errorf("%s", peerMismatch)
	}
	childSeq := childEvents[len(childEvents)-1].Seq
	seq := events[len(events)-1].Seq
	snapshot, e := s.loadReleaseGlobalSnapshot(ctx)
	if e != nil {
		return true, e
	}
	global := snapshot.seqByZone[current.Zone]
	read := func() (PeerRecovery, string) {
		r, e := s.worktreeRelease(ctx, current, p.Repo)
		conn, _, ok := s.findPRConnectorForRepo(ctx, current.WorkspaceID, p.Repo)
		if e != nil || !ok || conn.Zone() != current.Zone || conn.Name() != pub.Connector || conn.Target() != pub.Repository {
			return PeerRecovery{}, peerMismatch
		}
		if pub.PR == 0 {
			return s.acceptedTransfer(ctx, current, events, *p)
		}
		pr, e := livePeerPR(ctx, conn, pub.PR)
		if e != nil {
			return PeerRecovery{}, "PR 조회 실패. 커넥터 권한과 PR 번호를 확인하세요."
		}
		if !pr.Merged {
			if pub.Recovery.Candidate == "" && (pub.OpenCandidate != "" || r.Deployment.CandidateSHA != pub.Candidate) && r.ReleaseID == pub.Release && r.EffectiveReleaseBranch() == pub.Branch && (pr.State == "open" || pr.State == "opened") {
				// Only the parent integration path can verify the new outgoing commit.
				return PeerRecovery{}, "integration"
			}
			if pub.Recovery.Candidate == "" && r.ReleaseID == pub.Release && r.EffectiveReleaseBranch() == pub.Branch && r.Deployment.CandidateSHA == pub.Candidate && (pr.State == "open" || pr.State == "opened") {
				return PeerRecovery{}, "open"
			}
			return PeerRecovery{}, peerUnmerged
		}
		if !peerTipMatches(ctx, conn, r) {
			return PeerRecovery{}, peerMismatch
		}
		return s.peerProof(ctx, current, *p, r, pr)
	}
	proof, reason := read()
	if reason == "integration" {
		return true, nil
	}
	if reason == "open" {
		return false, nil
	}
	before := *pub
	if reason == "" && before.Scope == defectReviewScope(current) && before.ReviewRun != "" && before.Recovery == proof && before.Verifier == qa.SeatID && (before.Verification == "passed" || before.Verification == "failed") {
		return true, nil
	}
	check := func() error {
		next, why := read()
		if why != reason || next != proof {
			return fmt.Errorf("%s", peerChanged)
		}
		tail, e := s.store.ReadGlobal(ctx, current.Zone, current.Zone, global)
		if e != nil || len(tail) != 0 {
			return fmt.Errorf("%s", peerChanged)
		}
		childTail, e := s.store.ReadCase(ctx, child.ID, childSeq)
		if e != nil || len(childTail) != 0 {
			return fmt.Errorf("%s", peerChanged)
		}
		more, e := s.store.ReadCase(ctx, current.ID, seq)
		if e != nil || len(more) != 0 {
			return fmt.Errorf("%s", peerChanged)
		}
		return nil
	}
	if reason != "" {
		pub.Verification = "pending"
		pub.Blocker = reason
	} else {
		pub.Scope = defectReviewScope(current)
		pub.Recovery = proof
		pub.Verifier = qa.SeatID
		source := port.Cell{ID: p.ID, RepoBacked: true, RepoID: p.Repo, BaseSHA: p.Revision, HeadSHA: proof.Candidate, Zone: current.Zone}
		pub.ReviewRun = ""
		var invalid error
		review := peerReviewCase(current, *p)
		if proof.TransferDecision != "" {
			review.Details = fmt.Sprintf("원본 요청 전 범위와 기대 결과 %s를 후보에서 독립 검증하세요. 부분 이관·미검증은 실패입니다. 승인 근거 %s", p.Expected, current.Decisions[proof.TransferDecision].TriedAndEvidence[0]) + current.ApprovedDefects
		}
		err = s.runIsolatedChange(ctx, review, source, qa, "peer_verify", func() error {
			invalid = check()
			return invalid
		}, &pub.ReviewRun)
		if invalid != nil {
			*pub = before
			return true, invalid
		}
		if pub.ReviewRun == "" {
			*pub = before
			return true, fmt.Errorf("격리 검증 환경을 확인하세요: %w", err)
		}
		pub.Verification, pub.Blocker = "passed", ""
		if err != nil {
			pub.Verification, pub.Blocker = "failed", peerFailed
		}
	}
	if *pub == before {
		return true, nil
	}
	if e := check(); e != nil {
		*pub = before
		return true, e
	}
	if e := s.savePeerVerdict(ctx, current, p, seq, global); e != nil {
		*pub = before
		return true, e
	}
	return true, nil
}

func (s *Service) savePeerVerdict(ctx context.Context, current *caseflow.Case, p *PeerWork, seq, global int64) error {
	p.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	raw, e := json.Marshal(p)
	if e != nil {
		return e
	}
	ev := ledger.Event{CaseID: current.ID, Zone: current.Zone, Type: ledger.PeerWorkUpdated, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: raw}
	store, ok := s.store.(interface {
		AppendPeerVerification(context.Context, int64, int64, ledger.Event) error
	})
	if !ok {
		return fmt.Errorf("피어 검증 원장 동시성 보호 미지원")
	}
	if e = store.AppendPeerVerification(ctx, seq, global, ev); e != nil {
		return e
	}
	s.notifyRuntimeChange(current.Zone)
	return nil
}
