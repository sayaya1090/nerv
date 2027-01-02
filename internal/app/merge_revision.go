package app

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/port"
)

func (s *Service) mergeBranchKeys(ctx context.Context, r delivery.Release, req MergeReleasePRsRequest) []string {
	keys := []string{s.candidateKey(ctx, r)}
	for _, id := range r.IncludedCases {
		c, err := s.LoadCase(ctx, id)
		if err != nil {
			continue
		}
		for _, pr := range s.collectCasePullRequests(c) {
			if req.PRNumber != 0 && req.PRNumber != pr.Number || req.Repo != "" && !strings.EqualFold(pr.Repo, req.Repo) {
				continue
			}
			keys = append(keys, branchKey(pr.Repo, firstNonEmptyString(r.EffectiveReleaseBranch(), pr.BaseBranch, r.BaseBranch)))
		}
	}
	slices.Sort(keys)
	return slices.Compact(keys)
}

// Checking the PR's current base ref alone is insufficient: providers can
// update it without running CI on the new combination. Require ancestry too.
func (s *Service) checkMergeRevision(ctx context.Context, rel delivery.Release, pr delivery.ReleasePRStatus, live port.GitHubPRDetail, conn port.ExternalConnector, req MergeReleasePRsRequest) error {
	if live.Number != pr.Number || !strings.EqualFold(live.HeadRepo, pr.Repo) || live.HeadRef != pr.HeadBranch || live.HeadSHA != pr.HeadSHA || live.BaseRef != pr.BaseBranch {
		return fmt.Errorf("PR #%d 병합 대상 변경 %s -> %s. 연결을 다시 확인하세요", pr.Number, pr.HeadSHA, live.HeadSHA)
	}
	current, ops, allowed := s.resolveGitHubOpsConnector(rel, pr.Connector, pr.Repo)
	if !allowed || current.Name() != conn.Name() || !strings.EqualFold(current.Target(), conn.Target()) || !s.permits(rel.Zone, rel.WorkspaceID, port.ReleaseExecution, port.RepositoryAccess, port.ConnectorAccess) || !ops.AllowsPublicPush() {
		return ErrCapabilityDenied
	}
	if pr.CaseID != "" {
		c, events, err := s.LoadCaseWithEvents(ctx, pr.CaseID)
		if err != nil {
			return err
		}
		for _, link := range c.PullRequests {
			if link.Number != pr.Number || !strings.EqualFold(link.Repo, pr.Repo) {
				continue
			}
			if link.Connector != "" && link.Connector != conn.Name() || link.HeadBranch != "" && link.HeadBranch != live.HeadRef || link.BaseBranch != "" && link.BaseBranch != live.BaseRef {
				return fmt.Errorf("PR #%d 연결 변경 %s -> %s, 저장소와 브랜치 재확인 필요", pr.Number, link.HeadSHA, live.HeadSHA)
			}
			if link.HeadSHA != "" && link.HeadSHA != live.HeadSHA {
				return fmt.Errorf("%w: %w: %s -> %s 재검증 필요", errReleaseMoved, delivery.ErrPRHeadSHAMismatch, link.HeadSHA, live.HeadSHA)
			}
			if candidate := boundPRCandidate(events, link); candidate != "" && candidate != live.BaseSHA {
				return fmt.Errorf("%w: %s -> %s 최신 후보 재통합 필요", errReleaseMoved, candidate, live.BaseSHA)
			}
		}
	}
	if rel.EffectiveReleaseBranch() != "" && rel.Deployment.Connector == conn.Name() && rel.Deployment.CandidateSHA != "" && rel.Deployment.CandidateSHA != live.BaseSHA {
		return fmt.Errorf("%w: %s -> %s 최신 후보 재통합 필요", errReleaseMoved, rel.Deployment.CandidateSHA, live.BaseSHA)
	}
	if err := releaseContains(ctx, conn, live.HeadSHA, live.BaseSHA); err != nil {
		return fmt.Errorf("%w: PR #%d HEAD %s 최신 대상 %s 통합 및 재검증 필요: %w", errReleaseMoved, pr.Number, live.HeadSHA, live.BaseSHA, err)
	}
	if ci, ok := conn.(port.CIStatusProvider); ok && (req.requireCI || len(ci.RequiredWorkflows()) > 0 || req.automatic && pr.CIStatus == delivery.CIStatusPassed) {
		var checks []delivery.CIWorkflowCheck
		var err error
		if fresh, ok := conn.(interface {
			FetchLiveCommitCIStatus(context.Context, string) ([]delivery.CIWorkflowCheck, error)
		}); ok {
			checks, err = fresh.FetchLiveCommitCIStatus(ctx, live.HeadSHA)
		} else {
			checks, err = ci.FetchCommitCIStatus(ctx, live.HeadSHA, nil)
		}
		status, _ := summarizePRCI(checks)
		if err != nil || status != delivery.CIStatusPassed {
			return fmt.Errorf("PR #%d %s 필수 CI 미확인", pr.Number, live.HeadSHA)
		}
		for _, check := range checks {
			if check.CommitSHA != live.HeadSHA {
				return delivery.ErrPRHeadSHAMismatch
			}
		}
	}
	tip, err := releaseTip(ctx, conn, live.BaseRef)
	if err != nil {
		return err
	}
	if tip != live.BaseSHA {
		return fmt.Errorf("%w: %s -> %s 재통합 및 CI 재검증 필요", errReleaseMoved, live.BaseSHA, tip)
	}
	return nil
}

// A merge hold never grants permission or waives CI. Deduplicate the same
// observation across polling cycles and restarts using the case ledger.
func (s *Service) mergeHold(ctx context.Context, rel delivery.Release, pr delivery.ReleasePRStatus, reason string) error {
	if pr.CaseID == "" {
		return nil
	}
	c, events, e := s.LoadCaseWithEvents(ctx, pr.CaseID)
	if e != nil {
		return e
	}
	if c.Zone != rel.Zone || c.WorkspaceID != rel.WorkspaceID || len(events) == 0 {
		return port.ErrLedgerSeqConflict
	}
	prior := ""
	for _, link := range c.PullRequests {
		if link.Number == pr.Number && strings.EqualFold(pr.Repo, link.Repo) {
			prior = link.HeadSHA
		}
	}
	note := fmt.Sprintf("%s %s#%d HEAD %s → %s, 후보 %s. %s. 저장소·대상 브랜치·게시 권한을 확인하고 최신 이력을 통합한 뒤 필수 검사를 다시 실행하세요.", rel.ReleaseID, pr.Repo, pr.Number, prior, pr.HeadSHA, rel.Deployment.CandidateSHA, s.redactObservabilityText(reason))
	id := "dec_merge_" + sha256Hex([]byte(c.ID + note))[:24]
	if _, ok := c.Decisions[id]; ok {
		return nil
	}
	item := caseflow.DecisionItem{DecisionID: id, CaseID: c.ID, Zone: c.Zone, Kind: caseflow.KindRetriesExhausted, RiskTier: caseflow.RiskLow, Headline: fmt.Sprintf("%s PR #%d 병합 보류", c.ID, pr.Number), BlockingImpact: note, TriedAndEvidence: []string{note}, Options: []caseflow.DecisionOption{{OptionID: "acknowledge", Label: "중단 사유 확인", ExpectedOutcome: "병합 보류 유지"}}, SystemActions: []string{"defer"}}
	raw, err := json.Marshal(item)
	if err != nil {
		return err
	}
	err = s.appendCaseIfSeq(ctx, c.ID, events[len(events)-1].Seq, ledger.Event{CaseID: c.ID, Zone: c.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "merge_guard"}, Type: ledger.DecisionRequested, Data: raw})
	if err == nil {
		s.notifyRuntimeChange(c.Zone)
	}
	return err
}
