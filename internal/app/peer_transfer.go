package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

const (
	transferPrefix = "dec_peer_transfer_"
	sameParent     = "same_parent"
	acceptTransfer = "accept_peer_transfer"
)

var errTransfer = errors.New("피어 이관 승인·전체 범위·원본 체크포인트·후속 PR 및 현재 후보를 확인하세요")

type PeerTransferRequest struct {
	Release     string            `json:"release_id"`
	Peer        string            `json:"peer_id"`
	Split       string            `json:"split_decision_id"`
	SourceIssue string            `json:"source_issue"`
	TargetIssue string            `json:"target_issue"`
	TargetCase  string            `json:"target_case"`
	TargetScope string            `json:"target_scope"`
	Mode        string            `json:"mode"`
	Base        string            `json:"base_sha"`
	Edit        string            `json:"edit_sha"`
	PR          int               `json:"pr_number"`
	Candidate   string            `json:"candidate_sha"`
	Paths       map[string]string `json:"replacement_paths,omitempty"`
}

type replacementReader interface {
	VerifyPeerReplacement(context.Context, string, string, string, string, string, string, map[string]string) error
}

func transferCheckpoint(p PeerWork) caseCheckpoint {
	return caseCheckpoint{Step: p.ID, Seat: p.To, Session: p.ToSession, Repo: p.Repo, Branch: p.Publication.Branch, Base: p.Revision, Head: p.SHA}
}

// Bind the request to the actual issue owners, live merge and immutable edit.
// Recompute this evidence on explicit resume and each completion/readback.
func (s *Service) transferEvidence(ctx context.Context, c *caseflow.Case, events []ledger.Event, p PeerWork, q PeerTransferRequest) (caseflow.DecisionItem, PeerRecovery, error) {
	var card caseflow.DecisionItem
	var proof PeerRecovery
	pub := p.Publication
	var split caseflow.DecisionItem
	if q.Mode == sameParent {
		// This is not a delegation to another case. The new high-risk
		// decision itself authorizes review of the remapped parent edit.
		if q.Split != "" || q.TargetCase != c.ID || q.SourceIssue != q.TargetIssue {
			return card, proof, errTransfer
		}
	} else {
		var ok bool
		split, ok = c.Decisions[q.Split]
		if !ok || split.DecisionID != q.Split || split.Zone != c.Zone || split.CaseID != c.ID ||
			split.SelectedOption == "retry_autonomous" || split.SelectedOption == "resume_autonomous" || split.SelectedOption == "complete_without_changes" ||
			!split.Resolved || split.Kind != caseflow.KindAgentClarify || !split.IsApprovalOption(split.SelectedOption) || !hasDecisionOption(split, split.SelectedOption) ||
			strings.HasPrefix(q.Split, transferPrefix) || q.TargetCase == c.ID || q.SourceIssue == q.TargetIssue {
			return card, proof, errTransfer
		}
	}
	if c.Zone != zone.Secure || c.ParentCase != "" || c.Aborted || p.Node != "" || p.ID != q.Peer || p.ChildCase != "CASE-"+p.ID || p.ToSession == "" || p.From == p.To || p.From == "" || p.To == "" || p.Status != "delivered" && p.Status != "uncertain" ||
		pub == nil || pub.PR != 0 || pub.Release == "" || pub.Branch == "" || p.SHA != q.Edit || p.Revision != q.Base || q.PR <= 0 || q.TargetCase == "" || q.SourceIssue == "" || q.TargetIssue == "" || p.Repo == "" || strings.TrimSpace(q.TargetScope) == "" || strings.TrimSpace(p.Request) == "" ||
		authorizeWork(ctx, c.WorkspaceID, c.ID) != nil {
		return card, proof, errTransfer
	}
	var cpSeq int64
	for _, ev := range events {
		if ev.Type != ledger.CellCheckpoint {
			continue
		}
		var cp caseCheckpoint
		if json.Unmarshal(ev.Data, &cp) != nil {
			return card, proof, errTransfer
		}
		if cp.Step == p.ID {
			if ev.Actor.Kind != "coordinator" || ev.Actor.ID != "nerv" || cp != transferCheckpoint(p) {
				return card, proof, errTransfer
			}
			cpSeq = ev.Seq
		}
	}
	if cpSeq == 0 {
		return card, proof, errTransfer
	}
	target := c
	if q.Mode != sameParent {
		var err error
		target, err = s.LoadCase(ctx, q.TargetCase)
		if err != nil || target == nil || target.ID != q.TargetCase || target.Zone != c.Zone || target.WorkspaceID != c.WorkspaceID || target.ParentCase != "" || target.Aborted || target.Interrupted || target.State != caseflow.Verified && target.State != caseflow.Closed || target.AssignedSeat == "" || target.AssignedSeat == p.From || hasUnresolvedBlockingDecision(target) {
			return card, proof, errTransfer
		}
	}
	issues, err := s.ListIssues(ctx, c.Zone)
	if err != nil {
		return card, proof, err
	}
	for id, owner := range map[string]string{q.SourceIssue: c.ID, q.TargetIssue: target.ID} {
		issue, found := issues[id]
		if !found || issue.IssueID != id || issue.ActiveCaseID != owner || issue.Zone != c.Zone || issue.WorkspaceID != c.WorkspaceID {
			return card, proof, errTransfer
		}
	}
	r, err := s.worktreeRelease(ctx, c, p.Repo)
	if err != nil || q.Release == "" {
		return card, proof, errTransfer
	}
	// A finalized release no longer participates in active assignment lookup.
	// Only the explicitly named, still-pinned release may supply the proof.
	if r.ReleaseID == "" {
		releases, e := s.ListReleases(ctx, c.Zone)
		if e != nil {
			return card, proof, e
		}
		r = releases[q.Release]
		if r.State != delivery.ReleaseReleased {
			return card, proof, errTransfer
		}
	}
	if r.ReleaseID != q.Release || r.Zone != c.Zone || r.WorkspaceID != c.WorkspaceID || !slices.Contains(r.IncludedCases, c.ID) || (!r.State.CanDeploy() && r.State != delivery.ReleaseReleased) || r.PRForbidden() || r.ReleaseID == "" || r.Deployment.CandidateSHA != q.Candidate || r.TargetRepoID != "" && r.TargetRepoID != p.Repo || r.Deployment.Connector != "" && r.Deployment.Connector != pub.Connector || !slices.Contains(r.IncludedCases, target.ID) {
		return card, proof, errTransfer
	}
	conn, _, ok := s.findPRConnectorForRepo(ctx, c.WorkspaceID, p.Repo)
	if !ok || conn.Name() != pub.Connector || conn.Target() != pub.Repository || conn.Zone() != c.Zone || !peerTipMatches(ctx, conn, r) {
		return card, proof, errTransfer
	}
	pr, err := livePeerPR(ctx, conn, q.PR)
	if err != nil || pr.Number != q.PR || !pr.Merged || pr.State != "closed" || pr.HeadRepo != pub.Repository || pr.HeadRef != casePRBranchName(target.ID) || pr.BaseRef != r.EffectiveReleaseBranch() || !isHexCommitSHA(pr.HeadSHA) {
		return card, proof, errTransfer
	}
	links := 0
	for _, l := range target.PullRequests {
		if l.Number == q.PR && l.Repo == pub.Repository && l.Connector == pub.Connector {
			if l.BaseBranch != pr.BaseRef || l.HeadBranch != pr.HeadRef || l.HeadSHA != pr.HeadSHA || l.MergeSHA != "" && l.MergeSHA != pr.MergeSHA {
				return card, proof, errTransfer
			}
			links++
		}
	}
	git, ok := s.cells.(peerTreeReader)
	if !ok || links != 1 {
		return card, proof, errTransfer
	}
	if pin, exists := r.PinnedPRFor(pub.Repository, q.PR); exists && (pin.HeadSHA != pr.HeadSHA || pin.CaseID != "" && pin.CaseID != target.ID) {
		return card, proof, errTransfer
	}
	for _, pair := range [][2]string{{pub.Candidate, q.Base}, {q.Base, q.Edit}, {pr.MergeSHA, q.Candidate}} {
		if !isHexCommitSHA(pair[0]) || !isHexCommitSHA(pair[1]) {
			return card, proof, errTransfer
		}
		if yes, e := git.IsAncestor(ctx, p.Repo, pair[0], pair[1]); e != nil || !yes {
			return card, proof, errTransfer
		}
	}
	digest, last, matchErr := git.PeerChangeDigest(ctx, p.Repo, q.Base, q.Edit, pr.HeadSHA, pr.MergeSHA, q.Candidate)
	switch q.Mode {
	case "identical":
		if matchErr != nil || digest == "" || len(q.Paths) != 0 {
			return card, proof, errTransfer
		}
	case "replacement", sameParent:
		if q.Mode == sameParent {
			// A squash can retain every mapped blob but drop the edit's ancestry.
			for _, rev := range []string{pr.HeadSHA, pr.MergeSHA} {
				if yes, e := git.IsAncestor(ctx, p.Repo, q.Edit, rev); e != nil || !yes {
					return card, proof, errTransfer
				}
			}
		}
		reader, ok := s.cells.(replacementReader)
		if !ok || matchErr == nil || len(q.Paths) == 0 || reader.VerifyPeerReplacement(ctx, p.Repo, q.Base, q.Edit, pr.HeadSHA, pr.MergeSHA, q.Candidate, q.Paths) != nil {
			return card, proof, errTransfer
		}
		b, _ := json.Marshal(q.Paths)
		digest = sha256Hex(b)
	default:
		return card, proof, errTransfer
	}
	proof = PeerRecovery{Release: r.ReleaseID, Branch: pr.BaseRef, Candidate: q.Candidate, Head: pr.HeadSHA, Merge: pr.MergeSHA, Paths: digest, Restored: last, TransferPR: q.PR, TransferMode: q.Mode}
	raw, err := json.Marshal(q)
	if err != nil {
		return card, proof, err
	}
	owner := target.AssignedSeat
	if q.Mode == sameParent {
		// Completion records the verifying seat on a previously unassigned parent.
		if owner != "" && owner != p.From {
			return card, proof, errTransfer
		}
		owner = p.From
	}
	binding, err := json.Marshal(map[string]any{
		"case_id": c.ID, "workspace_id": c.WorkspaceID, "source_goal": c.Goal, "source_details": c.Details, "source_defects": c.ApprovedDefects,
		"peer_case": p.ChildCase, "verifier": p.From, "session": p.FromSession, "checkpoint": transferCheckpoint(p), "checkpoint_seq": cpSeq,
		"old_release": pub.Release, "old_candidate": pub.Candidate, "repository": pub.Repository, "connector": pub.Connector,
		"request": p.Request, "expected": p.Expected, "split_question": split.Headline, "split_choice": split.SelectedOption, "split_options": split.Options, "split_digest": split.EvidenceDigest(),
		"target_goal": target.Goal, "target_details": target.Details, "target_defects": target.ApprovedDefects, "target_owner": owner, "proof": proof,
	})
	if err != nil {
		return card, proof, err
	}
	hash := sha256Hex(append(raw, binding...))
	proof.TransferDecision = transferPrefix + hash
	action := "피어 편집 전체 이관 인수"
	if q.Mode == sameParent {
		action = "동일 부모 피어 편집 전체 경로 변경 인수"
	}
	card = caseflow.DecisionItem{DecisionID: proof.TransferDecision, CaseID: c.ID, Zone: c.Zone, RefID: p.ID, Kind: caseflow.KindAgentClarify, RiskTier: caseflow.RiskHigh, TargetSHA256: hash,
		Headline:         fmt.Sprintf("%s · %s → %s PR #%d (%s)", action, q.SourceIssue, q.TargetIssue, q.PR, q.Mode),
		BlockingImpact:   "승인 후 명시적 재개와 현재 후보 독립 검증이 필요합니다.",
		TriedAndEvidence: []string{string(raw), string(binding)},
		Options:          []caseflow.DecisionOption{{OptionID: acceptTransfer, Label: action + " 승인"}, {OptionID: "reject_peer_transfer", Label: "거절"}}, ApproveOptions: []string{acceptTransfer}, SystemActions: []string{"defer"}}
	return card, proof, nil
}

// RequestPeerTransfer never publishes code, resolves a decision or starts work.
func (s *Service) RequestPeerTransfer(ctx context.Context, id string, q PeerTransferRequest) (caseflow.DecisionItem, error) {
	c, events, err := s.LoadCaseWithEvents(ctx, id)
	if err != nil {
		return caseflow.DecisionItem{}, err
	}
	if c.State == caseflow.Closed || c.State == caseflow.Verified || s.GetCaseArchive(id, c.Zone, c.Zone).Archived {
		return caseflow.DecisionItem{}, errTransfer
	}
	for _, p := range CasePeerWork(events) {
		if p.ID != q.Peer {
			continue
		}
		card, _, err := s.transferEvidence(ctx, c, events, p, q)
		if err != nil {
			return caseflow.DecisionItem{}, err
		}
		if old, ok := c.Decisions[card.DecisionID]; ok {
			return old, nil
		}
		if err := caseflow.ValidateDecision(card); err != nil {
			return caseflow.DecisionItem{}, err
		}
		data, _ := json.Marshal(card)
		err = s.appendCaseIfSeq(ctx, id, events[len(events)-1].Seq, ledger.Event{Type: ledger.DecisionRequested, CaseID: id, Zone: c.Zone, Actor: ledger.Actor{Kind: "manager", ID: "local"}, Data: data})
		return card, err
	}
	return caseflow.DecisionItem{}, errTransfer
}

func (s *Service) acceptedTransfer(ctx context.Context, c *caseflow.Case, events []ledger.Event, p PeerWork) (PeerRecovery, string) {
	var found PeerRecovery
	for id, d := range c.Decisions {
		if !strings.HasPrefix(id, transferPrefix) || d.RiskTier != caseflow.RiskHigh || !d.IsApprovalOption(acceptTransfer) || d.RefID != p.ID || !d.Resolved || d.SelectedOption != acceptTransfer || len(d.TriedAndEvidence) != 2 {
			continue
		}
		var q PeerTransferRequest
		if json.Unmarshal([]byte(d.TriedAndEvidence[0]), &q) != nil {
			continue
		}
		card, proof, err := s.transferEvidence(ctx, c, events, p, q)
		if err != nil || card.DecisionID != id || d.EvidenceDigest() != card.EvidenceDigest() {
			continue
		}
		if found.TransferDecision != "" {
			return PeerRecovery{}, peerMismatch
		}
		found = proof
	}
	if found.TransferDecision == "" {
		return PeerRecovery{}, peerMissing
	}
	return found, ""
}
