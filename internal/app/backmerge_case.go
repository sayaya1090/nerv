package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func backMergeCaseID(r delivery.Release) string {
	if r.BackMergeDisabled() || r.Zone != zone.Secure || r.EffectiveReleaseBranch() == "" || r.EffectiveReleaseBranch() == r.EffectiveBaseBranch() {
		return ""
	}
	key := strings.Join([]string{r.WorkspaceID, r.TargetRepoID, r.ReleaseID, r.EffectiveBaseBranch()}, "\x00")
	return fmt.Sprintf("CASE-BM-%X", sha256.Sum256([]byte(key)))[:28]
}

// Persist the progress and the hill transition together. A concurrent stop or
// decision must never be overwritten by a stale remote response.
func (s *Service) saveBackMerge(ctx context.Context, p caseflow.BackMergeProgress) error {
	c, events, err := s.LoadCaseWithEvents(ctx, p.CaseID)
	if err != nil {
		return err
	}
	if c.Aborted || c.Interrupted || c.State == caseflow.Closed || c.State == caseflow.CellRunning || hasUnresolvedBlockingDecision(c) || operatorHold(c, events) != "" {
		return fmt.Errorf("back-merge case paused")
	}
	if c.State == caseflow.Verified {
		return fmt.Errorf("back-merge case already terminal")
	}
	to := caseflow.Coordinating
	if p.Status == "merged" {
		to = caseflow.Verified
	}
	if p.Status == "blocked" {
		to = caseflow.AtRisk
	}
	if c.BackMerge != nil && *c.BackMerge == p && c.State == to {
		return nil
	}
	ev := hillMoveEvent(c, c.State, to, 0, "", "", "")
	ev.Data, err = json.Marshal(hillMovedPayload{From: c.State, To: to, Reason: strings.TrimSpace("백머지 " + p.Status + " " + p.Reason + " " + p.NextAction), BackMerge: &p})
	if err != nil {
		return err
	}
	if err = s.appendCaseIfSeq(ctx, c.ID, events[len(events)-1].Seq, ev); err == nil {
		s.notifyRuntimeChange(c.Zone)
	}
	return err
}

func (s *Service) BackMergeReleasedBranchToMain(ctx context.Context, r delivery.Release) ReleaseBackMergeResult {
	return s.runBackMerge(ctx, r, false)
}

func (s *Service) runBackMerge(ctx context.Context, r delivery.Release, resume bool) (out ReleaseBackMergeResult) {
	if !s.permits(r.Zone, r.WorkspaceID, port.ReleaseExecution, port.RepositoryAccess, port.ConnectorAccess) {
		return ReleaseBackMergeResult{ReleaseID: r.ReleaseID, SkippedReason: "package unavailable"}
	}
	if r.BackMergeDisabled() {
		return ReleaseBackMergeResult{ReleaseID: r.ReleaseID, SkippedReason: "disabled"}
	}
	if r.BackMerge != nil || r.BackMergePolicy != nil && r.BackMergePolicy.BackMergeMode == "actions" {
		return ReleaseBackMergeResult{ReleaseID: r.ReleaseID, SkippedReason: "actions_owned"}
	}
	id := backMergeCaseID(r)
	out = ReleaseBackMergeResult{ReleaseID: r.ReleaseID, ReleaseBranch: r.EffectiveReleaseBranch(), BaseBranch: r.EffectiveBaseBranch(), CaseID: id}
	if id == "" {
		out.SkippedReason = "no_dedicated_release_branch"
		return
	}
	if _, busy := s.backMergeActive.LoadOrStore(id, true); busy {
		out.SkippedReason = "in_progress"
		return
	}
	defer s.backMergeActive.Delete(id)
	c, events, err := s.LoadCaseWithEvents(ctx, id)
	if err != nil {
		c, err = s.OpenCaseWithOptions(ctx, OpenCaseOptions{ID: id, Zone: zone.Secure, WorkspaceID: r.WorkspaceID, coordinatorOnly: true, ExternalRef: "back-merge:" + r.ReleaseID, Goal: fmt.Sprintf("[자동 백머지] %s (%s → %s)", r.ReleaseID, out.ReleaseBranch, out.BaseBranch), MaxMinutes: 45, MaxCostUSD: 5})
		if err != nil {
			out.Error = err.Error()
			return
		}
	}
	p := caseflow.BackMergeProgress{CaseID: id, ReleaseID: r.ReleaseID, Status: "pending"}
	if c.Zone != r.Zone || c.WorkspaceID != r.WorkspaceID || c.ExternalRef != "back-merge:"+r.ReleaseID {
		out.Error = "back-merge case identity mismatch"
		return
	}
	if c.BackMerge != nil {
		p = *c.BackMerge
	}
	out.PRNumber, out.PRURL, out.MergeSHA = p.PRNumber, p.PRURL, p.MergeSHA
	if p.Status == "merged" {
		out.Merged = true
		out.SkippedReason = "already_merged"
		return
	}
	if c.Aborted || c.Interrupted || c.State == caseflow.Closed || c.State == caseflow.CellRunning || hasUnresolvedBlockingDecision(c) || operatorHold(c, events) != "" || s.GetCaseArchive(id, zone.Secure, c.Zone).Archived {
		out.SkippedReason = "paused"
		return
	}
	if !resume && (p.Status == "blocked" || p.RetryAt > time.Now().Unix()) {
		out.SkippedReason = p.Status
		return
	}
	if resume {
		if p.Status == "blocked" || (p.Status == "resolving" && p.RetryAt == 0) {
			p.Status = "pending"
		}
		p.Attempts = 0
	}
	if err = s.saveBackMerge(ctx, p); err != nil {
		out.Error = err.Error()
		return
	}
	out = s.attemptBackMerge(ctx, r, out, &p)
	p.PRNumber, p.PRURL, p.MergeSHA = out.PRNumber, out.PRURL, out.MergeSHA
	p.RetryAt = 0
	out.Error = zone.RedactSecrets(out.Error, s.collectRuntimeSecretLiterals()...)
	p.Reason = firstNonEmptyString(out.Error, out.SkippedReason)
	switch {
	case out.Merged:
		p.Status, p.Reason, p.NextAction = "merged", "", ""
	case out.ConflictResolve != nil && out.ConflictResolve.Status == ConflictResolveDelegated:
		// Written before dispatch, since the agent may already be running.
		return
	case out.SkippedReason == "waiting":
		p.Status, p.NextAction = "waiting", "CI·승인 및 최신 SHA 확인 대기"
		p.Reason = out.Error
		p.RetryAt = time.Now().Add(time.Minute).Unix()
	default:
		p.Attempts++
		p.Status, p.NextAction = "blocked", "원인 해결 후 연결된 케이스에서 실행을 눌러 재시도하세요."
		if p.Attempts < 4 && transientMergeFailure(p.Reason) {
			p.Status, p.NextAction = "retry", "일시 오류 · 자동 재시도 예정"
			p.RetryAt = time.Now().Add(time.Minute << (p.Attempts - 1)).Unix()
		}
	}
	if err = s.saveBackMerge(context.WithoutCancel(ctx), p); err != nil {
		out.Error = err.Error()
	} else if out.Merged && r.State == delivery.ReleaseReleased {
		s.reconcileReleaseCloses(ctx, r.Zone, "", r.ReleaseID)
	}
	return
}

func transientMergeFailure(msg string) bool {
	for _, token := range []string{"HTTP 429", "HTTP 5", "timeout", "deadline exceeded", "connection reset", "unexpected EOF", "temporarily unavailable"} {
		if strings.Contains(msg, token) {
			return true
		}
	}
	return false
}

// Only deployments with a durable intent participate. Do not replay all
// historical releases on upgrade.
func (s *Service) ReconcileBackMerges(ctx context.Context) error {
	return s.reconcileBackMerges(ctx, true)
}

// PollBackMergeActions skips legacy case-based reconciliation on short ticks.
func (s *Service) PollBackMergeActions(ctx context.Context) error {
	return s.reconcileBackMerges(ctx, false)
}

func (s *Service) reconcileBackMerges(ctx context.Context, includeLegacy bool) error {
	rels, err := s.ListReleases(ctx, zone.Secure)
	if err != nil {
		return err
	}
	var failures []error
	for _, r := range rels {
		if r.BackMerge != nil {
			if r.State == delivery.ReleaseBackMerging {
				if err := s.stepBackMerge(ctx, r, false); err != nil {
					failures = append(failures, err)
				}
			}
			continue
		}
		if !includeLegacy || r.State != delivery.ReleaseReleased || r.BackMergeCaseID == "" || r.BackMergeCaseID != backMergeCaseID(r) {
			continue
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		res := s.runBackMerge(ctx, r, false)
		if res.Error != "" && !res.Attempted && res.Error != "connector_unavailable" {
			failures = append(failures, fmt.Errorf("reconcile %s: %s", r.ReleaseID, res.Error))
		}
	}
	return errors.Join(failures...)
}

func (s *Service) ResumeBackMerge(ctx context.Context, id string) (ReleaseBackMergeResult, error) {
	c, ev, err := s.LoadCaseWithEvents(ctx, id)
	if err != nil {
		return ReleaseBackMergeResult{}, err
	}
	if c.BackMerge == nil || c.Zone != zone.Secure {
		return ReleaseBackMergeResult{}, fmt.Errorf("not a back-merge case")
	}
	rels, err := s.ListReleases(ctx, c.Zone)
	if err != nil {
		return ReleaseBackMergeResult{}, err
	}
	r := rels[c.BackMerge.ReleaseID]
	if (r.State != delivery.ReleaseBackMerging && r.State != delivery.ReleaseReleased) || backMergeCaseID(r) != id || r.BackMergeCaseID != id {
		return ReleaseBackMergeResult{}, fmt.Errorf("release binding changed")
	}
	if c.Interrupted || operatorHold(c, ev) != "" {
		if err = s.resumeHeldCase(ctx, c, ev); err != nil {
			return ReleaseBackMergeResult{}, err
		}
		if c.Interrupted {
			if err = s.appendCaseHillMove(ctx, c, c.State, caseflow.Coordinating, 0, "", "", "백머지 재개"); err != nil {
				return ReleaseBackMergeResult{}, err
			}
		}
	}
	if c.BackMerge.Status == "resolving" {
		p := *c.BackMerge
		p.RetryAt = 0
		if err := s.saveBackMerge(ctx, p); err != nil {
			return ReleaseBackMergeResult{}, err
		}
	}
	if r.BackMerge != nil {
		return ReleaseBackMergeResult{ReleaseID: r.ReleaseID, CaseID: id, SkippedReason: "actions_recheck"}, s.stepBackMerge(ctx, r, true)
	}
	return s.runBackMerge(ctx, r, true), nil
}

// Fetch immutable inputs for a merge-tree probe. No integration worktree or push.
func (s *Service) ReleaseMergeHeads(ctx context.Context, r delivery.Release) (string, string, error) {
	syncer, ok := s.cells.(port.RemoteBranchSyncer)
	if !ok || backMergeCaseID(r) == "" || r.TargetRepoID == "" || s.DeploymentTier().ForbidsExternalConnectors() {
		return "", "", fmt.Errorf("branch sync unavailable")
	}
	token := s.resolvePRPushToken(ctx, r.WorkspaceID, r.TargetRepoID, r.Deployment.Connector)
	head, err := syncer.FetchRemoteBranch(ctx, r.TargetRepoID, r.EffectiveReleaseBranch(), token)
	if err != nil {
		return "", "", err
	}
	base, err := syncer.FetchRemoteBranch(ctx, r.TargetRepoID, r.EffectiveBaseBranch(), token)
	return head, base, err
}
