package app

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// FollowUpProof pins the original PR and the complete ordered list of heads
// (case_solve first, then peers in ledger order). Merge pins the candidate.
type FollowUpProof struct {
	Previous int      `json:"previous_pr_number"`
	Heads    []string `json:"checkpoint_heads"`
	DryRun   bool     `json:"dry_run,omitempty"`
}

type followUpVerifier interface {
	VerifyFollowUp(context.Context, string, []port.CheckpointRange, string, string, string) error
}

func (s *Service) recoverFollowUp(ctx context.Context, r delivery.Release, req CheckpointBundleRequest, verifier bundleVerifier) (caseflow.CasePullRequest, error) {
	var none caseflow.CasePullRequest
	f := req.FollowUp
	proof, ok := verifier.(followUpVerifier)
	if !ok || !r.State.CanDeploy() || len(req.Sources) != 0 || f.Previous <= 0 || f.Previous == req.Number || len(f.Heads) == 0 || req.Merge != r.Deployment.CandidateSHA {
		return none, fmt.Errorf("invalid follow-up scope or stale candidate")
	}
	branch := r.EffectiveReleaseBranch()
	c, events, err := s.LoadCaseWithEvents(ctx, req.Owner)
	if err != nil || c == nil || c.Zone != r.Zone || c.WorkspaceID != r.WorkspaceID || c.Aborted || c.Interrupted || c.ParentCase != "" || c.VerificationTarget != nil || c.BackMerge != nil || c.RemoteHandoff != nil || c.State != caseflow.Verified && c.State != caseflow.Closed || hasUnresolvedBlockingDecision(c) || c.TargetReleaseID != "" && c.TargetReleaseID != r.ReleaseID || c.TargetBranch != "" && c.TargetBranch != branch {
		return none, fmt.Errorf("ineligible follow-up owner")
	}
	pending, seq, err := pendingCheckpointsFromEvents(events)
	if err != nil {
		return none, err
	}
	var old, prior caseflow.CasePullRequest
	for _, link := range c.PullRequests {
		switch link.Number {
		case f.Previous:
			if old.Number != 0 {
				return none, fmt.Errorf("ambiguous original PR")
			}
			old = link
		case req.Number:
			if prior.Number != 0 {
				return none, fmt.Errorf("ambiguous follow-up PR")
			}
			prior = link
		default:
			return none, fmt.Errorf("competing PR binding")
		}
	}
	if old.Number == 0 || old.HeadBranch != casePRBranchName(c.ID) || old.BaseBranch != branch || !isHexCommitSHA(old.MergeSHA) || !isHexCommitSHA(old.HeadSHA) || old.Connector == "" || old.Recovery != nil {
		return none, fmt.Errorf("missing original merged case PR")
	}
	if prior.Number != 0 {
		rec := prior.Recovery
		if len(pending) != 0 || rec == nil || rec.Owner != c.ID || rec.ReleaseID != r.ReleaseID || rec.Candidate != req.Merge || prior.MergeSHA != req.Merge || prior.HeadSHA != f.Heads[0] || prior.Repo != old.Repo || prior.Connector != old.Connector || prior.BaseBranch != branch || len(rec.Sources) != len(f.Heads) {
			return none, fmt.Errorf("conflicting prior recovery or new work")
		}
		for i, src := range rec.Sources {
			if src.CaseID != c.ID || src.Base != old.MergeSHA || src.Head != f.Heads[i] {
				return none, fmt.Errorf("prior source mismatch")
			}
		}
		return prior, nil
	}
	if _, ok := s.store.(port.ConditionalLedgerStore); !ok {
		return none, fmt.Errorf("conditional case write unavailable")
	}
	if len(pending) != len(f.Heads) {
		return none, fmt.Errorf("checkpoint count changed")
	}
	// Move the unique primary checkpoint ahead of its equivalent peer copies.
	primary := slices.IndexFunc(pending, func(cp caseCheckpoint) bool { return cp.Step == "case_solve" })
	if primary < 0 {
		return none, fmt.Errorf("missing case_solve checkpoint")
	}
	main := pending[primary]
	copy(pending[1:primary+1], pending[:primary])
	pending[0] = main
	repo := pending[0].Repo
	rec := &caseflow.CheckpointRecovery{RepoID: repo, ReleaseID: r.ReleaseID, Owner: c.ID, Candidate: req.Merge}
	var ranges []port.CheckpointRange
	for i, cp := range pending {
		if (i > 0 && !strings.HasPrefix(cp.Step, "peer-")) || cp.Repo != repo || repo == "" || cp.Branch != branch || cp.Base != old.MergeSHA || !isHexCommitSHA(cp.Head) || cp.Head != f.Heads[i] {
			return none, fmt.Errorf("checkpoint scope changed at index %d", i)
		}
		rec.Sources = append(rec.Sources, caseflow.RecoverySource{CaseID: c.ID, Base: cp.Base, Head: cp.Head})
		ranges = append(ranges, port.CheckpointRange{Base: cp.Base, Head: cp.Head, AllowProtected: c.ProtectedPathsAllowed()})
	}
	slug, err := verifier.RemoteRepoSlug(ctx, repo)
	if err != nil || slug == "" || !strings.EqualFold(slug, old.Repo) || r.TargetRepoID != repo && r.TargetRepoID != slug {
		return none, fmt.Errorf("repository mismatch")
	}
	conn, ops, ok := s.resolveGitHubOpsConnector(r, old.Connector, slug)
	if !ok || conn.Zone() != zone.Secure || conn.Provider() != "github" || !strings.EqualFold(conn.Target(), slug) || !s.caseConnectorAllowed(c, conn) || s.enforceConnectorOutboundReadPolicy(conn, r.Zone) != nil {
		return none, fmt.Errorf("follow-up connector unavailable")
	}
	for _, cid := range r.IncludedCases {
		if cid == c.ID {
			continue
		}
		other, err := s.LoadCase(ctx, cid)
		if err != nil || other == nil || other.Zone != r.Zone || other.WorkspaceID != r.WorkspaceID {
			return none, fmt.Errorf("cannot verify PR ownership for %s", cid)
		}
		for _, link := range s.collectCasePullRequests(other) {
			if (link.Number == req.Number || link.Number == old.Number) && strings.EqualFold(link.Repo, slug) {
				return none, fmt.Errorf("PR already owned by %s", cid)
			}
		}
	}
	for number, head := range map[int]string{old.Number: old.HeadSHA, req.Number: f.Heads[0]} {
		if pin, ok := r.PinnedPRFor(slug, number); ok && (pin.HeadSHA != head || pin.CaseID != "" && pin.CaseID != c.ID) {
			return none, fmt.Errorf("PR pin mismatch")
		}
	}
	prev, err := ops.GetPullRequestDetail(ctx, old.Number)
	if err != nil || !prev.Merged || prev.Number != old.Number || prev.MergeSHA != old.MergeSHA || prev.HeadSHA != old.HeadSHA || prev.HeadRef != old.HeadBranch || prev.BaseRef != branch || !strings.EqualFold(prev.HeadRepo, slug) {
		return none, fmt.Errorf("original PR mismatch")
	}
	live, err := ops.GetPullRequestDetail(ctx, req.Number)
	if err != nil || !live.Merged || live.Number != req.Number || live.MergeSHA != req.Merge || live.HeadSHA != f.Heads[0] || live.BaseSHA != old.MergeSHA || live.BaseRef != branch || !strings.EqualFold(live.HeadRepo, slug) || !strings.HasPrefix(live.HeadRef, old.HeadBranch+"-") {
		return none, fmt.Errorf("follow-up PR mismatch")
	}
	tip, err := releaseTip(ctx, conn, branch)
	if err != nil || tip != req.Merge {
		return none, fmt.Errorf("release tip changed")
	}
	if err := proof.VerifyFollowUp(ctx, repo, ranges, live.HeadSHA, req.Merge, tip); err != nil {
		return none, fmt.Errorf("follow-up proof: %w", err)
	}
	pr := caseflow.CasePullRequest{Connector: old.Connector, Repo: old.Repo, Number: req.Number, HeadSHA: live.HeadSHA, HeadBranch: live.HeadRef, BaseBranch: branch, MergeSHA: req.Merge, URL: live.URL, Title: live.Title, Recovery: rec}
	s.releaseMu.Lock()
	defer s.releaseMu.Unlock()
	fresh, err := s.ListReleases(ctx, zone.Secure)
	if err != nil || ctx.Err() != nil || !reflect.DeepEqual(fresh[r.ReleaseID], r) {
		return none, fmt.Errorf("release changed during verification")
	}
	if f.DryRun {
		if _, current, err := s.listPendingCaseCheckpoints(ctx, c.ID); err != nil || current != seq {
			return none, fmt.Errorf("case changed during verification")
		}
		return pr, nil
	}
	batch := checkpointRecoveryEvents(c, pr, pending)
	if err := s.appendCaseIfSeq(ctx, c.ID, seq, batch...); err != nil {
		return none, err
	}
	s.notifyRuntimeChange(c.Zone)
	return pr, nil
}
