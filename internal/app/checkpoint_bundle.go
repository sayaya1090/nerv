package app

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

type CheckpointBundleRequest struct {
	FollowUp *FollowUpProof `json:"follow_up,omitempty"`
	Owner    string         `json:"recovery_case_id"`
	Sources  []string       `json:"source_case_ids"`
	Number   int            `json:"pr_number"`
	Merge    string         `json:"merge_sha"`
}

type bundleVerifier interface {
	RemoteRepoSlug(context.Context, string) (string, error)
	VerifyCheckpointBundle(context.Context, string, []port.CheckpointRange, string, string, string, string) error
}

// RecoverCheckpointBundle only records an existing, merged PR. The ordered
// manifest is copied to every participant so a crash between case CAS writes
// can be resumed without guessing the cleared ranges or creating another PR.
func (s *Service) RecoverCheckpointBundle(ctx context.Context, id string, req CheckpointBundleRequest) (caseflow.CasePullRequest, error) {
	var none caseflow.CasePullRequest
	if req.Number <= 0 || !isHexCommitSHA(req.Merge) || (len(req.Sources) == 0 && req.FollowUp == nil) || req.Owner == "" {
		return none, fmt.Errorf("missing recovery PR, merge SHA or source cases")
	}
	verifier, ok := s.cells.(bundleVerifier)
	if !ok {
		return none, fmt.Errorf("checkpoint verifier unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	rels, err := s.ListReleases(ctx, zone.Secure)
	if err != nil {
		return none, err
	}
	r, ok := rels[id]
	branch := r.EffectiveReleaseBranch()
	if !ok || r.Zone != zone.Secure || branch == "" || !isHexCommitSHA(r.Deployment.CandidateSHA) {
		return none, fmt.Errorf("release branch or candidate missing")
	}
	if !slices.Contains(r.IncludedCases, req.Owner) {
		return none, fmt.Errorf("recovery owner must be included")
	}
	if req.FollowUp != nil {
		return s.recoverFollowUp(ctx, r, req, verifier)
	}
	scope := map[string]bool{}
	for _, cid := range r.IncludedCases {
		scope[cid] = true
	}
	// Older operators sometimes removed the original cases to unblock a
	// release. Require a historical binding in this exact release, never a title.
	if slices.ContainsFunc(req.Sources, func(cid string) bool { return !scope[cid] }) {
		events, err := s.store.ReadGlobal(ctx, zone.Secure, zone.Secure, 0)
		if err != nil {
			return none, err
		}
		for _, ev := range events {
			if ev.Type != ledger.ReleasePlanned {
				continue
			}
			var old delivery.Release
			if json.Unmarshal(ev.Data, &old) == nil && old.ReleaseID == id && old.Zone == r.Zone && old.WorkspaceID == r.WorkspaceID && old.TargetRepoID == r.TargetRepoID && old.EffectiveReleaseBranch() == branch {
				for _, cid := range old.IncludedCases {
					scope[cid] = true
				}
			}
		}
	}
	type participant struct {
		c     *caseflow.Case
		seq   int64
		cp    caseCheckpoint
		prior *caseflow.CheckpointRecovery
	}
	var group []participant
	var ranges []port.CheckpointRange
	var pr caseflow.CasePullRequest
	var repo string
	manifest := caseflow.CheckpointRecovery{Owner: req.Owner, ReleaseID: id, Candidate: r.Deployment.CandidateSHA}
	seen := map[string]bool{}
	for _, cid := range append(slices.Clone(req.Sources), req.Owner) {
		if cid == "" || seen[cid] || !scope[cid] {
			return none, fmt.Errorf("duplicate or excluded recovery case %q", cid)
		}
		seen[cid] = true
		c, events, err := s.LoadCaseWithEvents(ctx, cid)
		if err != nil || c == nil || c.Zone != r.Zone || c.WorkspaceID != r.WorkspaceID || c.Aborted || c.Interrupted || c.ParentCase != "" || c.VerificationTarget != nil || c.BackMerge != nil || c.RemoteHandoff != nil || c.State != caseflow.Verified && c.State != caseflow.Closed || c.TargetReleaseID != "" && c.TargetReleaseID != id {
			return none, fmt.Errorf("ineligible recovery case %s", cid)
		}
		if c.TargetBranch != "" && c.TargetBranch != branch {
			return none, fmt.Errorf("target branch mismatch for %s", cid)
		}
		if hasUnresolvedBlockingDecision(c) {
			return none, fmt.Errorf("pending decision for %s", cid)
		}
		pending, seq, err := pendingCheckpointsFromEvents(events)
		if err != nil {
			return none, err
		}
		item := participant{c: c, seq: seq}
		if len(c.PullRequests) > 1 {
			return none, fmt.Errorf("ambiguous PR for %s", cid)
		}
		for _, link := range c.PullRequests {
			if link.Number != req.Number || link.BaseBranch != branch || link.HeadBranch != casePRBranchName(req.Owner) || !isHexCommitSHA(link.HeadSHA) || link.MergeSHA != "" && link.MergeSHA != req.Merge {
				return none, fmt.Errorf("PR binding mismatch for %s", cid)
			}
			if link.Recovery != nil {
				if link.MergeSHA != req.Merge || link.Recovery.Owner != req.Owner || link.Recovery.ReleaseID != id || len(link.Recovery.Sources) != len(req.Sources) {
					return none, fmt.Errorf("different prior recovery")
				}
				item.prior = link.Recovery
			}
			if cid == req.Owner {
				pr = link
			}
		}
		if cid == req.Owner {
			if len(pending) != 0 || pr.Number == 0 {
				return none, fmt.Errorf("recovery case must have a linked PR and no outstanding checkpoint")
			}
			linked := false
			for _, ev := range events {
				var link caseflow.CasePullRequest
				if ev.Type == ledger.CasePRLinked && ev.Actor == (ledger.Actor{Kind: "coordinator", ID: "auto_pr"}) && json.Unmarshal(ev.Data, &link) == nil && link.Number == pr.Number && link.HeadSHA == pr.HeadSHA && link.BaseBranch == branch && link.HeadBranch == pr.HeadBranch && link.Connector == pr.Connector && strings.EqualFold(link.Repo, pr.Repo) {
					linked = true
				}
			}
			if !linked {
				return none, fmt.Errorf("missing original automatic PR link")
			}
			if !c.ProtectedPathsAllowed() {
				for i := range ranges {
					ranges[i].AllowProtected = false
				}
			}
			group = append(group, item)
			break
		}
		if item.prior != nil && len(pending) == 0 {
			src := item.prior.Sources[len(group)]
			if src.CaseID != cid {
				return none, fmt.Errorf("source order changed")
			}
			item.cp = caseCheckpoint{Repo: item.prior.RepoID, Head: src.Head, Base: src.Base}
		} else if item.prior == nil && len(pending) == 1 && len(s.collectCasePullRequests(c)) == 0 && pending[0].Step == "case_solve" {
			item.cp = pending[0]
		} else {
			return none, fmt.Errorf("%s requires exactly one pending case_solve checkpoint and no competing PR", cid)
		}
		cp := item.cp
		if cp.Repo == "" || repo != "" && repo != cp.Repo || !isHexCommitSHA(cp.Base) || !isHexCommitSHA(cp.Head) {
			return none, fmt.Errorf("invalid checkpoint scope for %s", cid)
		}
		repo = cp.Repo
		manifest.Sources = append(manifest.Sources, caseflow.RecoverySource{CaseID: cid, Base: cp.Base, Head: cp.Head})
		ranges = append(ranges, port.CheckpointRange{Base: cp.Base, Head: cp.Head, AllowProtected: c.ProtectedPathsAllowed()})
		group = append(group, item)
	}
	manifest.RepoID = repo
	for _, item := range group {
		if item.prior != nil {
			link := item.c.PullRequests[0]
			if item.prior.Candidate != manifest.Candidate || item.prior.RepoID != repo || !slices.Equal(item.prior.Sources, manifest.Sources) || link.HeadSHA != pr.HeadSHA || link.Connector != pr.Connector || link.Repo != pr.Repo {
				return none, fmt.Errorf("prior manifest mismatch")
			}
		}
	}
	slug, err := verifier.RemoteRepoSlug(ctx, repo)
	if err != nil || slug == "" || !strings.EqualFold(slug, pr.Repo) || r.TargetRepoID != "" && r.TargetRepoID != repo && r.TargetRepoID != slug {
		return none, fmt.Errorf("recovery repository mismatch")
	}
	if pin, ok := r.PinnedPRFor(slug, pr.Number); ok && (pin.HeadSHA != pr.HeadSHA || pin.CaseID != "" && pin.CaseID != req.Owner) {
		return none, fmt.Errorf("recovery pin mismatch")
	}
	conn, ops, ok := s.resolveGitHubOpsConnector(r, pr.Connector, slug)
	if !ok || conn.Zone() != zone.Secure || conn.Provider() != "github" || !strings.EqualFold(conn.Target(), slug) || s.enforceConnectorOutboundReadPolicy(conn, r.Zone) != nil {
		return none, fmt.Errorf("recovery connector unavailable")
	}
	live, err := ops.GetPullRequestDetail(ctx, pr.Number)
	if err != nil || !live.Merged || live.Number != pr.Number || live.MergeSHA != req.Merge || live.HeadSHA != pr.HeadSHA || live.HeadRef != pr.HeadBranch || live.BaseRef != branch {
		return none, fmt.Errorf("live merged PR and refs not confirmed")
	}
	tip, err := releaseTip(ctx, conn, branch)
	if err != nil {
		return none, err
	}
	if err := verifier.VerifyCheckpointBundle(ctx, repo, ranges, pr.HeadSHA, req.Merge, manifest.Candidate, tip); err != nil {
		return none, fmt.Errorf("recovery proof failed: %w", err)
	}
	// Do not hold the release lock during GitHub or Git operations.
	s.releaseMu.Lock()
	defer s.releaseMu.Unlock()
	fresh, err := s.ListReleases(ctx, zone.Secure)
	if err != nil || ctx.Err() != nil || !reflect.DeepEqual(fresh[id], r) {
		return none, fmt.Errorf("release changed or verification timed out; retry recovery")
	}
	pr.MergeSHA = req.Merge
	pr.Recovery = &manifest
	// Anchor the manifest first. Until every original is linked readback
	// reports an incomplete recovery, even for a historical scope.
	slices.Reverse(group)
	for _, item := range group {
		if item.prior != nil {
			continue
		}
		var pending []caseCheckpoint
		if item.c.ID != req.Owner {
			pending = []caseCheckpoint{item.cp}
		}
		batch := checkpointRecoveryEvents(item.c, pr, pending)
		if err := s.appendCaseIfSeq(ctx, item.c.ID, item.seq, batch...); err != nil {
			return none, fmt.Errorf("%s recovery interrupted; retry unchanged request: %w", item.c.ID, err)
		}
	}
	s.notifyRuntimeChange(r.Zone)
	return pr, nil
}

func checkpointRecoveryEvents(c *caseflow.Case, pr caseflow.CasePullRequest, pending []caseCheckpoint) []ledger.Event {
	data, _ := json.Marshal(pr)
	ev := ledger.Event{Type: ledger.CasePRLinked, CaseID: c.ID, Zone: c.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "checkpoint_recovery"}, Data: data}
	batch := []ledger.Event{ev}
	for _, cp := range pending {
		head := cp.Head
		cp.Head = ""
		ev.Type = ledger.CellCheckpoint
		ev.Data, _ = json.Marshal(struct {
			caseCheckpoint
			Source string                   `json:"integrated_head"`
			PR     caseflow.CasePullRequest `json:"integrated_pr"`
		}{cp, head, pr})
		batch = append(batch, ev)
	}
	return batch
}
