package app

import (
	"context"
	"encoding/json"

	"strings"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// PRResyncError exposes a stable reason without leaking provider or ledger details.
type PRResyncError struct {
	Reason string
	cause  error
}

func (e *PRResyncError) Error() string { return e.Reason }
func (e *PRResyncError) Unwrap() error { return e.cause }

// PRResyncRequest identifies both the observed case link and the intended remote revision.
type PRResyncRequest struct {
	CaseID       string `json:"case_id"`
	Repo         string `json:"repo"`
	Number       int    `json:"pr_number"`
	HeadBranch   string `json:"head_branch"`
	PreviousBase string `json:"previous_base_branch"`
	PreviousHead string `json:"previous_head_sha"`
	ExpectedHead string `json:"expected_head_sha"`
	Candidate    string `json:"candidate_sha"`
}

type livePRReader interface {
	GetLivePullRequestSummary(context.Context, int) (port.GitHubPRDetail, error)
}

func confirmPRRefs(ctx context.Context, conn port.ExternalConnector, pr caseflow.CasePullRequest, candidate string) error {
	reader, ok := conn.(livePRReader)
	if !ok {
		return &PRResyncError{Reason: "live_pr_unavailable"}
	}
	d, err := reader.GetLivePullRequestSummary(ctx, pr.Number)
	if err != nil {
		return &PRResyncError{Reason: "live_pr_unavailable"}
	}
	if d.Number != pr.Number || !strings.EqualFold(d.HeadRepo, pr.Repo) || d.HeadRef != pr.HeadBranch || d.BaseRef != pr.BaseBranch || d.Merged || d.State != "open" {
		return &PRResyncError{Reason: "remote_target_mismatch"}
	}
	if d.HeadSHA != pr.HeadSHA || d.BaseSHA != candidate {
		return &PRResyncError{Reason: "remote_revision_changed"}
	}
	for _, ref := range []struct{ branch, sha string }{{pr.HeadBranch, pr.HeadSHA}, {pr.BaseBranch, candidate}} {
		sha, err := releaseTip(ctx, conn, ref.branch)
		if err != nil {
			return &PRResyncError{Reason: "branch_head_unavailable"}
		}
		if sha != ref.sha {
			return &PRResyncError{Reason: "remote_refs_inconsistent"}
		}
	}
	if d.MergeableState == "dirty" {
		return &PRResyncError{Reason: "branch_conflict"}
	}
	if d.Mergeable == nil || !*d.Mergeable || d.MergeableState == "unknown" {
		return &PRResyncError{Reason: "mergeability_unconfirmed"}
	}
	return nil
}

// The projection stores branch and head only. A candidate move or a new
// assignment requires a fresh binding even when both fields stayed unchanged.
func boundPRCandidate(events []ledger.Event, link caseflow.CasePullRequest) string {
	var target, candidate string
	for _, ev := range events {
		if id, ok := assignmentEvent(ev); ok && id != target {
			target, candidate = id, ""
		}
		if ev.Type != ledger.CasePRLinked {
			continue
		}
		var prev postMergeLink
		if json.Unmarshal(ev.Data, &prev) == nil && prev.Number == link.Number && strings.EqualFold(prev.Repo, link.Repo) {
			candidate = prev.CandidateSHA
		}
	}
	return candidate
}

// ResyncReleasePR never changes GitHub, release pins, decisions or case verification.
// Both ledger sequences must still match the snapshot taken before remote I/O.
func (s *Service) ResyncReleasePR(ctx context.Context, releaseID, actor string, q PRResyncRequest) (string, error) {
	if q.CaseID == "" || q.Number <= 0 || q.Repo == "" || q.HeadBranch == "" || q.PreviousBase == "" || !isHexCommitSHA(q.ExpectedHead) || !isHexCommitSHA(q.Candidate) || (q.PreviousHead != "" && !isHexCommitSHA(q.PreviousHead)) {
		return "", &PRResyncError{Reason: "invalid_pr_identity"}
	}
	snap, err := s.loadReleaseGlobalSnapshot(ctx)
	if err != nil {
		return "", err
	}
	r, ok := snap.releases[releaseID]
	if !ok || r.Zone != zone.Secure || !r.State.CanDeploy() || r.PRForbidden() || r.EffectiveReleaseBranch() == "" || r.Deployment.CandidateSHA != q.Candidate {
		return "", &PRResyncError{Reason: "release_target_mismatch"}
	}
	if !s.permits(r.Zone, r.WorkspaceID, port.ReleaseExecution, port.RepositoryAccess, port.ConnectorAccess) || s.checkZoneAllowedByTier(r.Zone) != nil {
		return "", ErrCapabilityDenied
	}
	c, events, err := s.LoadCaseWithEvents(ctx, q.CaseID)
	if err != nil || len(events) == 0 || c.TargetReleaseID != releaseID || c.Aborted {
		return "", &PRResyncError{Reason: "case_target_mismatch"}
	}
	owner, err := s.assignmentOwner(c, snap.releases, "")
	if err != nil || owner.ReleaseID != releaseID {
		return "", &PRResyncError{Reason: "case_scope_mismatch"}
	}
	var link caseflow.CasePullRequest
	for _, p := range c.PullRequests {
		if p.Number != q.Number || !strings.EqualFold(p.Repo, q.Repo) {
			continue
		}
		if link.Number != 0 {
			return "", &PRResyncError{Reason: "ambiguous_case_link"}
		}
		link = p
	}
	if link.Number == 0 || link.HeadBranch != q.HeadBranch || link.Connector == "" || link.MergeSHA != "" || link.Recovery != nil || link.HeadBranch == r.EffectiveReleaseBranch() {
		return "", &PRResyncError{Reason: "case_link_mismatch"}
	}
	conn, _, ok := s.resolveGitHubOpsConnector(r, link.Connector, link.Repo)
	if !ok || conn.Provider() != "github" || !s.caseConnectorAllowed(c, conn) || r.Deployment.Connector != "" && r.Deployment.Connector != link.Connector {
		return "", &PRResyncError{Reason: "connector_mismatch"}
	}
	if allowed := s.releaseAllowedPRRepos(r); r.TargetRepoID != "" && !allowed[strings.ToLower(link.Repo)] {
		return "", &PRResyncError{Reason: "pr_out_of_scope", cause: delivery.ErrPROutOfScope}
	}
	if pin, ok := r.PinnedPRFor(link.Repo, q.Number); !ok && len(r.PinnedPRs) > 0 {
		return "", &PRResyncError{Reason: "pr_out_of_scope", cause: delivery.ErrPROutOfScope}
	} else if ok {
		if pin.CaseID != "" && pin.CaseID != q.CaseID || pin.Connector != "" && pin.Connector != link.Connector {
			return "", &PRResyncError{Reason: "pin_target_mismatch"}
		}
		if pin.HeadSHA != q.ExpectedHead {
			return "", &PRResyncError{Reason: "pinned_sha_drift", cause: delivery.ErrPRHeadSHAMismatch}
		}
	}
	previous := link
	link.BaseBranch, link.HeadSHA = r.EffectiveReleaseBranch(), q.ExpectedHead
	same := previous.BaseBranch == link.BaseBranch && previous.HeadSHA == link.HeadSHA && boundPRCandidate(events, link) == q.Candidate
	if !same && (previous.BaseBranch != q.PreviousBase || previous.HeadSHA != q.PreviousHead) {
		return "", &PRResyncError{Reason: "case_link_changed"}
	}
	if err := confirmPRRefs(ctx, conn, link, q.Candidate); err != nil {
		return "", err
	}
	if same {
		return "unchanged", nil
	}
	store, ok := s.store.(releaseAssignmentStore)
	if !ok {
		return "", &PRResyncError{Reason: "atomic_pr_link_unavailable"}
	}
	data, err := json.Marshal(postMergeLink{Resynced: true, CasePullRequest: link, CandidateSHA: q.Candidate})
	if err != nil {
		return "", err
	}
	if err := confirmPRRefs(ctx, conn, link, q.Candidate); err != nil {
		return "", err
	}
	ev := ledger.Event{Type: ledger.CasePRLinked, Zone: c.Zone, CaseID: c.ID, Actor: ledger.Actor{Kind: "manager", ID: actor}, Data: data}
	if err := store.AppendCaseAtReleaseSeq(ctx, c.ID, events[len(events)-1].Seq, snap.seqByZone[c.Zone], ev); err != nil {
		return "", &PRResyncError{Reason: "case_or_release_changed", cause: err}
	}
	return "updated", nil
}
