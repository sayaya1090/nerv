package app

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

type checkpointMergeVerifier interface {
	RemoteRepoSlug(context.Context, string) (string, error)
	VerifyCheckpointMerge(ctx context.Context, repo, base, head, pr, merge, tip string) error
}

// Explicit completion already moved the case. Only reconcile old integration
// evidence; never reopen the case or record another verification transition.
func completedWithoutChanges(c *caseflow.Case) bool {
	if c.State != caseflow.Verified {
		return false
	}
	for _, d := range c.Decisions {
		if d.Kind == caseflow.KindAgentClarify && d.Resolved && d.SelectedOption == "complete_without_changes" {
			return true
		}
	}
	return false
}

func checkpointBlock(cp caseCheckpoint) string {
	return fmt.Sprintf("미통합 작업 체크포인트(%s, %s, %s)가 남아 있어 verified 전이를 차단했습니다", cp.Step, cp.Seat, shortSHA(cp.Head))
}

// Only retry the exact transition that the checkpoint guard previously denied.
// A subsequent directive, a new checkpoint or a different blocker invalidates it.
func checkpointRetry(c *caseflow.Case, events []ledger.Event, cp caseCheckpoint) (string, bool) {
	if c.State != caseflow.Coordinating && c.State != caseflow.BlockedOnDecision {
		return "", false
	}
	for i := len(events) - 1; i >= 0; i-- {
		ev := events[i]
		switch ev.Type {
		case ledger.CellCheckpoint:
			return "", false
		case ledger.HillMoved:
			var mv hillMovedPayload
			if json.Unmarshal(ev.Data, &mv) != nil || (mv.To != caseflow.BlockedOnDecision && mv.To != caseflow.Coordinating) {
				return "", false
			}
		case ledger.DecisionRequested:
			var d caseflow.DecisionItem
			if json.Unmarshal(ev.Data, &d) != nil || d.Kind != caseflow.KindRetriesExhausted || !d.BlockingCase || !hasDecisionOption(d, "retry_autonomous") || len(d.TriedAndEvidence) != 1 || d.TriedAndEvidence[0] != checkpointBlock(cp) {
				return "", false
			}
			current, ok := c.Decisions[d.DecisionID]
			if !ok {
				return "", false
			}
			if current.Resolved {
				return "", current.SelectedOption == "retry_autonomous" && c.State == caseflow.Coordinating
			}
			return d.DecisionID, c.State == caseflow.BlockedOnDecision
		}
	}
	return "", false
}

// Bind the case's recorded PR to the configured repository and current target.
// Never use a synthetic merge SHA from an open PR as integration evidence.
func (s *Service) checkpointProof(ctx context.Context, c *caseflow.Case, pending []caseCheckpoint) (caseflow.CasePullRequest, error) {
	var none caseflow.CasePullRequest
	verifier, ok := s.cells.(checkpointMergeVerifier)
	if !ok {
		return none, fmt.Errorf("git verification unavailable")
	}
	repo := pending[0].Repo
	slug, err := verifier.RemoteRepoSlug(ctx, repo)
	if err != nil || slug == "" {
		return none, fmt.Errorf("cannot identify repository %q", repo)
	}
	rel, err := s.caseRelease(ctx, c)
	if err != nil {
		return none, err
	}
	target := rel.EffectiveReleaseBranch()
	if target == "" {
		target = c.TargetBranch
	}
	if target == "" {
		target = s.repoDefaultBranch(ctx, repo, c.WorkspaceID, c.Zone)
		if target == "" {
			return none, fmt.Errorf("checkpoint target branch not confirmed")
		}
	}
	if rel.TargetRepoID != "" && rel.TargetRepoID != repo {
		return none, fmt.Errorf("release repository mismatch")
	}
	for _, cp := range pending {
		if cp.Step != "case_solve" || cp.Repo != repo || cp.Branch == "" || cp.Branch == target || !isHexCommitSHA(cp.Base) || !isHexCommitSHA(cp.Head) {
			return none, fmt.Errorf("unproven checkpoint %s/%s/%s", cp.Step, cp.Repo, cp.Head)
		}
	}
	var pr caseflow.CasePullRequest
	for _, p := range c.PullRequests {
		if !strings.EqualFold(p.Repo, slug) || p.HeadBranch != casePRBranchName(c.ID) || p.BaseBranch != target {
			continue
		}
		if pr.Number != 0 {
			return none, fmt.Errorf("ambiguous target PR")
		}
		pr = p
	}
	if pr.Number <= 0 || !isHexCommitSHA(pr.HeadSHA) {
		return none, fmt.Errorf("no pinned case PR for %s/%s", slug, target)
	}
	if pin, exists := rel.PinnedPRFor(slug, pr.Number); exists &&
		(pin.HeadSHA != pr.HeadSHA || pin.CaseID != "" && pin.CaseID != c.ID) {
		return none, fmt.Errorf("release pin mismatch for PR #%d", pr.Number)
	}
	conn, ops, ok := s.resolveGitHubOpsConnector(delivery.Release{WorkspaceID: c.WorkspaceID, Zone: c.Zone}, pr.Connector, slug)
	if !ok {
		return none, fmt.Errorf("connector unavailable for %s", slug)
	}
	live, err := ops.GetPullRequestDetail(ctx, pr.Number)
	if err != nil {
		return none, err
	}
	if !live.Merged || live.Number != pr.Number || live.BaseRef != target || live.HeadRef != pr.HeadBranch || live.HeadSHA != pr.HeadSHA || !isHexCommitSHA(live.MergeSHA) || (pr.MergeSHA != "" && pr.MergeSHA != live.MergeSHA) {
		return none, fmt.Errorf("PR #%d merge or pinned refs unconfirmed", pr.Number)
	}
	reader, ok := conn.(releaseHeadReader)
	if !ok {
		return none, fmt.Errorf("branch head unavailable")
	}
	tip, err := reader.BranchHead(ctx, target)
	if err != nil {
		return none, err
	}
	pr.MergeSHA = live.MergeSHA
	for _, cp := range pending {
		if err := verifier.VerifyCheckpointMerge(ctx, repo, cp.Base, cp.Head, pr.HeadSHA, pr.MergeSHA, tip); err != nil {
			// A squash commit may not have been fetched by this coordinator yet.
			if s.syncAutoPRBaseRef(ctx, c.WorkspaceID, repo, target) != tip {
				return none, err
			}
			if err := verifier.VerifyCheckpointMerge(ctx, repo, cp.Base, cp.Head, pr.HeadSHA, pr.MergeSHA, tip); err != nil {
				return none, err
			}
		}
	}
	return pr, nil
}

// Reconcile only on a complete proof. Clearing, retiring the obsolete prompt
// and verifying share one sequence guard, including across coordinator restarts.
func (s *Service) reconcileCheckpoint(ctx context.Context, c *caseflow.Case, events []ledger.Event, finishing bool, spent int) (*AutonomousSolveResult, error) {
	if pendingPeerEdit(CasePeerWork(events)) != "" || c.Repair != nil || len(c.PullRequests) == 0 || len(events) == 0 || c.Aborted || c.Interrupted || c.ParentCase != "" || c.BackMerge != nil || c.VerificationTarget != nil || c.RemoteHandoff != nil {
		return nil, nil
	}
	pending, seq, err := pendingCheckpointsFromEvents(events)
	if err != nil {
		return nil, err
	}
	if len(pending) == 0 {
		return nil, nil
	}
	cp := pending[len(pending)-1]
	decision := ""
	alreadyVerified := completedWithoutChanges(c)
	if !finishing && !alreadyVerified {
		var retry bool
		decision, retry = checkpointRetry(c, events, cp)
		if !retry {
			return nil, nil
		}
	} else if finishing && c.State != caseflow.CellRunning {
		return nil, nil
	}
	hold := func(reason string) (*AutonomousSolveResult, error) {
		log.Printf("checkpoint recovery case=%s head=%s held=%s", c.ID, cp.Head, reason)
		return nil, nil
	}
	for _, d := range c.Decisions {
		if d.BlockingCase && !d.Resolved && d.DecisionID != decision {
			return hold("another decision pending")
		}
	}
	if s.GetCaseArchive(c.ID, c.Zone, c.Zone).Archived || s.CaseRetryBlocker(ctx, c, events) != "" {
		return hold("archived or retry blocked")
	}
	follow := pendingPostMerge(events)
	if !finishing {
		for _, step := range s.ListCaseSteps(c.ID, c.Zone, c.Zone) {
			if follow != nil && follow.Check.tracked(step) {
				continue
			}
			if step.Status != CaseStepDone && step.Status != CaseStepSkipped && !(step.Status == CaseStepFailed && step.Detail == checkpointBlock(cp)) {
				return hold("unfinished step")
			}
		}
	}
	pr, err := s.checkpointProof(ctx, c, pending)
	if err != nil {
		return hold(s.redactObservabilityText(err.Error()))
	}
	// Do not let an old merged PR retire a subsequent assignment, even
	// if that assignment happens to have reproduced the same tree delta.
	var linked int64
	for _, ev := range events {
		switch ev.Type {
		case ledger.CasePRLinked:
			var link caseflow.CasePullRequest
			if ev.Actor == (ledger.Actor{Kind: "coordinator", ID: "auto_pr"}) &&
				json.Unmarshal(ev.Data, &link) == nil && link.Number == pr.Number &&
				link.HeadSHA == pr.HeadSHA && link.BaseBranch == pr.BaseBranch &&
				link.HeadBranch == pr.HeadBranch && strings.EqualFold(link.Repo, pr.Repo) && linked == 0 {
				linked = ev.Seq
			}
		case ledger.CellCheckpoint:
			var newer caseCheckpoint
			if linked != 0 && json.Unmarshal(ev.Data, &newer) == nil && newer.Head != "" {
				return hold("checkpoint recorded after PR link")
			}
		}
	}
	if linked == 0 {
		return hold("missing case PR link")
	}
	actor := ledger.Actor{Kind: "coordinator", ID: "nerv"}
	var batch []ledger.Event
	add := func(kind ledger.Type, payload any) {
		data, _ := json.Marshal(payload)
		batch = append(batch, ledger.Event{Type: kind, CaseID: c.ID, Zone: c.Zone, Actor: actor, Data: data})
	}
	for _, p := range pending {
		original := p.Head
		p.Head = ""
		add(ledger.CellCheckpoint, struct {
			caseCheckpoint
			Source string                   `json:"integrated_head"`
			PR     caseflow.CasePullRequest `json:"integrated_pr"`
		}{p, original, pr})
	}
	reason := fmt.Sprintf("checkpoint %s integrated by %s#%d (%s)", cp.Head, pr.Repo, pr.Number, pr.MergeSHA)
	if decision != "" {
		add(ledger.DecisionResolved, decisionResolvedPayload{DecisionID: decision, Action: "custom_directive", CorrectionNote: reason, SourceZone: c.Zone})
	}
	if follow != nil {
		if follow.Number != pr.Number || follow.HeadSHA != pr.HeadSHA || alreadyVerified {
			return hold("post-merge target mismatch")
		}
		data, _ := json.Marshal(pr)
		batch = append(batch, ledger.Event{Type: ledger.CasePRLinked, CaseID: c.ID, Zone: c.Zone, Actor: actor, Data: data},
			hillMoveEvent(c, c.State, caseflow.Coordinating, spent, c.AssignedSeat, c.AssignedSession, "체크포인트 복구 · 병합 후 검증 대기"))
		if err := s.appendCaseIfSeq(ctx, c.ID, seq, batch...); err != nil {
			return nil, err
		}
		return &AutonomousSolveResult{CaseID: c.ID, ResultingHillState: caseflow.Coordinating, PullRequestURL: pr.URL, Output: "병합 후 검증 대기"}, nil
	}
	if !alreadyVerified {
		batch = append(batch, hillMoveEvent(c, c.State, caseflow.Verified, spent, c.AssignedSeat, c.AssignedSession, reason))
	}
	if err := s.appendCaseIfSeq(ctx, c.ID, seq, batch...); err != nil {
		return nil, err
	}
	log.Printf("checkpoint recovery case=%s cleared=%d %s", c.ID, len(pending), reason)
	syncErr := s.syncLinkedIssuesAfterCaseVerified(ctx, c, c.AssignedSeat, c.AssignedSession, pr.URL)
	s.notifyRuntimeChange(c.Zone)
	return &AutonomousSolveResult{CaseID: c.ID, SeatID: c.AssignedSeat, SessionID: c.AssignedSession, Mode: "execute", ResultingHillState: caseflow.Verified, Output: reason, MergeCommitSHA: pr.MergeSHA, PullRequestURL: pr.URL, IssueSyncError: syncErr}, nil
}

func (s *Service) recoverMergedCheckpoints(ctx context.Context) {
	ids, err := s.store.ListCases(ctx)
	if err != nil {
		log.Printf("checkpoint recovery: %v", err)
		return
	}
	active := map[string]bool{}
	for _, run := range s.ListActiveRuns(zone.Secure) {
		active[run.CaseID] = true
	}
	for _, id := range ids {
		if ctx.Err() != nil {
			return
		}
		if active[id] {
			continue
		}
		c, err := s.LoadCase(ctx, id)
		if err != nil {
			log.Printf("checkpoint recovery case=%s: %v", id, err)
			continue
		}
		if len(c.PullRequests) == 0 || (c.State != caseflow.BlockedOnDecision && c.State != caseflow.Coordinating && !completedWithoutChanges(c)) || s.checkZoneAllowedByTier(c.Zone) != nil {
			continue
		}
		attempt, cancel := context.WithTimeout(ctx, time.Minute)
		c, events, err := s.LoadCaseWithEvents(attempt, id)
		if err == nil {
			_, err = s.reconcileCheckpoint(attempt, c, events, false, 0)
		}
		cancel()
		if err != nil {
			log.Printf("checkpoint recovery case=%s: %v", id, err)
		}
	}
}

func (s *Service) MonitorMergedCheckpoints(ctx context.Context) {
	for ctx.Err() == nil {
		s.recoverMergedCheckpoints(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Minute):
		}
	}
}
