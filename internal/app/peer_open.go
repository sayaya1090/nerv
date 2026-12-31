package app

import (
	"context"
	"fmt"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// Only an initial, unnumbered publication may discover another open link.
func openPeerLink(ctx context.Context, c *caseflow.Case, conn port.ExternalConnector, branch string, number int) (caseflow.CasePullRequest, error) {
	var found caseflow.CasePullRequest
	for _, link := range c.PullRequests {
		if number != 0 && link.Number != number || link.Connector != conn.Name() || !strings.EqualFold(link.Repo, conn.Target()) || link.HeadBranch != casePRBranchName(c.ID) {
			continue
		}
		pr, e := livePeerPR(ctx, conn, link.Number)
		if e != nil || pr.Number != link.Number || link.Number <= 0 || !strings.EqualFold(pr.HeadRepo, link.Repo) || pr.HeadRef != link.HeadBranch || pr.BaseRef != link.BaseBranch || pr.HeadSHA != link.HeadSHA {
			return found, fmt.Errorf("%s", peerMismatch)
		}
		if number == 0 && pr.Merged && pr.State == "closed" {
			continue
		}
		if found.Number != 0 || link.BaseBranch != branch || link.MergeSHA != "" || link.URL == "" || !isHexCommitSHA(link.HeadSHA) || pr.Merged || (pr.State != "open" && pr.State != "opened") {
			return found, fmt.Errorf("%s", peerMismatch)
		}
		found = link
	}
	if number != 0 && found.Number == 0 {
		return found, fmt.Errorf("%s", peerMissing)
	}
	return found, nil
}

func (s *Service) peerAncestor(ctx context.Context, repo, a, b string) bool {
	git, ok := s.cells.(interface {
		IsAncestor(context.Context, string, string, string) (bool, error)
	})
	if !ok || !isHexCommitSHA(a) || !isHexCommitSHA(b) {
		return false
	}
	yes, e := git.IsAncestor(ctx, repo, a, b)
	return e == nil && yes
}

// The original assignment stays intact. Only a live link to the reviewed
// commit can satisfy pendingPeerReview after the fast-forward push.
func (s *Service) reviewOpenIntegration(ctx context.Context, c *caseflow.Case, events []ledger.Event, qa archetype.Seat, conn port.ExternalConnector, p PeerWork, r delivery.Release, link caseflow.CasePullRequest, w port.Cell) ([]ledger.Event, error) {
	pub := p.Publication
	tip := r.Deployment.CandidateSHA
	g := peerGroup{svc: s, c: c, owner: qa}
	if !w.RepoBacked || w.ReleaseCheckout == nil || w.ReleaseCheckout.Tip != tip || w.BaseSHA != tip || w.RepoID != p.Repo || w.HeadSHA == tip ||
		!s.peerAncestor(ctx, p.Repo, pub.Candidate, tip) || !s.peerAncestor(ctx, p.Repo, tip, w.HeadSHA) || !s.peerAncestor(ctx, p.Repo, p.SHA, pub.Head) ||
		!g.activePublicationParent(ctx, c, events, qa.SeatID) || qa.SeatID != p.From || qa.SeatID == p.To || qa.Zone != zone.Secure || conn.Zone() != c.Zone || s.delegates[qa.Delegate] == nil || s.prepareWorkSeat(c.WorkspaceID, c.Zone, qa) != nil ||
		(p.Status != "delivered" && p.Status != "uncertain") || p.Failed || strings.TrimSpace(p.Request) == "" || (r.Deployment.Connector != "" && r.Deployment.Connector != conn.Name()) {
		return nil, fmt.Errorf("%s", peerMismatch)
	}
	child, history, e := s.LoadCaseWithEvents(ctx, p.ChildCase)
	if e != nil || len(history) == 0 || child.ParentCase != c.ID || child.WorkspaceID != c.WorkspaceID || child.Zone != c.Zone || child.Aborted || child.Interrupted || child.AssignedSeat != p.To {
		return nil, fmt.Errorf("%s", peerMismatch)
	}
	childSeq := history[len(history)-1].Seq
	seq := events[len(events)-1].Seq
	snapshot, e := s.loadReleaseGlobalSnapshot(ctx)
	if e != nil {
		return nil, e
	}
	global := snapshot.seqByZone[c.Zone]
	check := func() error {
		latest, e := s.worktreeRelease(ctx, c, p.Repo)
		if e != nil || !latest.State.CanDeploy() || latest.PRForbidden() || latest.ReleaseID != pub.Release || latest.EffectiveReleaseBranch() != pub.Branch || latest.Deployment.CandidateSHA != tip || !peerTipMatches(ctx, conn, latest) || verifyPeerPR(ctx, conn, pub.PR, link.HeadBranch, link.BaseBranch, link.HeadSHA) != nil {
			return fmt.Errorf("%s", peerChanged)
		}
		if tail, e := s.store.ReadCase(ctx, child.ID, childSeq); e != nil || len(tail) != 0 {
			return fmt.Errorf("%s", peerChanged)
		}
		if tail, e := s.store.ReadCase(ctx, c.ID, seq); e != nil || len(tail) != 0 {
			return fmt.Errorf("%s", peerChanged)
		}
		if tail, e := s.store.ReadGlobal(ctx, c.Zone, c.Zone, global); e != nil || len(tail) != 0 {
			return fmt.Errorf("%s", peerChanged)
		}
		return nil
	}
	if e = check(); e != nil {
		return nil, e
	}
	if pub.OpenCandidate == tip && pub.OpenHead == w.HeadSHA && pub.ReviewRun != "" && pub.Verifier == qa.SeatID && (pub.OpenPrior == link.HeadSHA || pub.OpenHead == link.HeadSHA) {
		if pub.Verification == "passed" {
			return events, nil
		}
		if pub.Verification == "failed" {
			return nil, fmt.Errorf("%s", peerFailed)
		}
	}
	pub.OpenCandidate, pub.OpenHead, pub.OpenPrior = tip, w.HeadSHA, link.HeadSHA
	pub.Verifier, pub.ReviewRun = qa.SeatID, ""
	verdict := s.runIsolatedChange(ctx, peerReviewCase(c, p), w, qa, "peer_verify", check, &pub.ReviewRun)
	if e = check(); e != nil {
		return nil, e
	}
	if pub.ReviewRun == "" {
		return nil, fmt.Errorf("격리 검증 환경 확인 필요: %w", verdict)
	}
	pub.Verification, pub.Blocker = "passed", ""
	if verdict != nil {
		pub.Verification, pub.Blocker = "failed", peerFailed
	}
	if e = s.savePeerVerdict(ctx, c, &p, seq, global); e != nil {
		return nil, e
	}
	if verdict != nil {
		return nil, fmt.Errorf("%s", peerFailed)
	}
	tail, e := s.store.ReadCase(ctx, c.ID, seq)
	if e != nil || len(tail) != 1 || tail[0].Type != ledger.PeerWorkUpdated {
		return nil, fmt.Errorf("%s", peerChanged)
	}
	return append(events, tail...), nil
}

// A previously published edit may already have cleared its local checkpoint.
// Restore only a confirmed parent PR, through the normal protected merge path.
func (s *Service) openPeerCheckpoint(ctx context.Context, c *caseflow.Case, seat archetype.Seat, r delivery.Release) (string, error) {
	current, events, e := s.LoadCaseWithEvents(ctx, c.ID)
	if e != nil {
		return "", e
	}
	var head string
	for _, p := range CasePeerWork(events) {
		pub := p.Publication
		if pub == nil || pub.PR <= 0 || pub.Recovery.Candidate != "" || p.SHA == "" || p.From != seat.SeatID || p.Repo != seat.RepoID || pub.Release != r.ReleaseID || pub.Branch != r.EffectiveReleaseBranch() || (p.Status != "delivered" && p.Status != "uncertain") {
			continue
		}
		conn, _, ok := s.findPRConnectorForRepo(ctx, c.WorkspaceID, p.Repo)
		if !ok || conn.Name() != pub.Connector || conn.Target() != pub.Repository || conn.Zone() != current.Zone {
			return "", fmt.Errorf("%s", peerMismatch)
		}
		pr, e := livePeerPR(ctx, conn, pub.PR)
		if e != nil {
			return "", e
		}
		if pr.Merged || pr.State == "closed" {
			continue
		}
		link, e := openPeerLink(ctx, current, conn, pub.Branch, pub.PR)
		if e != nil || head != "" && head != link.HeadSHA || !s.peerAncestor(ctx, p.Repo, p.SHA, pub.Head) || !s.peerAncestor(ctx, p.Repo, pub.Head, link.HeadSHA) {
			return "", fmt.Errorf("%s", peerMismatch)
		}
		head = link.HeadSHA
	}
	return head, nil
}
