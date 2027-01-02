package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// MergeReleasePRs merges one or all open Pull Requests linked to a Release's included cases
// via NERV's governed GitHub connector, records audit events, and updates candidate_sha to the
// latest merge commit SHA on the target branch.
func (s *Service) MergeReleasePRs(ctx context.Context, releaseID string, req MergeReleasePRsRequest) (MergeReleasePRsResult, error) {
	releaseID = strings.TrimSpace(releaseID)
	if releaseID == "" {
		return MergeReleasePRsResult{}, errors.New("release_id is required")
	}
	method, err := delivery.ParsePRMergeMethod(string(req.MergeMethod))
	if err != nil {
		return MergeReleasePRsResult{}, err
	}

	rels, err := s.ListReleases(ctx, zone.Secure)
	if err != nil {
		return MergeReleasePRsResult{}, err
	}
	rel, ok := rels[releaseID]
	if !ok {
		return MergeReleasePRsResult{}, fmt.Errorf("release %q not found", releaseID)
	}
	// A merge and its candidate write are one branch transaction. Never hold
	// this lock while waiting for a build, verification or workflow dispatch.
	keys := s.mergeBranchKeys(ctx, rel, req)
	unlock, err := s.lockBranches(ctx, keys...)
	if err != nil {
		return MergeReleasePRsResult{}, err
	}
	defer func() { unlock() }()
	rels, err = s.ListReleases(ctx, zone.Secure)
	if err != nil {
		return MergeReleasePRsResult{}, err
	}
	rel, ok = rels[releaseID]
	if !ok || !slices.Equal(keys, s.mergeBranchKeys(ctx, rel, req)) {
		return MergeReleasePRsResult{}, fmt.Errorf("병합 대상 변경. 릴리즈와 PR을 다시 확인하세요")
	}
	if !s.permits(rel.Zone, rel.WorkspaceID, port.ReleaseExecution, port.RepositoryAccess, port.ConnectorAccess) {
		return MergeReleasePRsResult{}, ErrCapabilityDenied
	}
	if rel.PRForbidden() {
		return MergeReleasePRsResult{}, fmt.Errorf("프로젝트 정책에서 PR 병합을 금지했습니다")
	}
	if err := s.checkZoneAllowedByTier(rel.Zone); err != nil {
		return MergeReleasePRsResult{}, err
	}
	if !rel.State.CanDeploy() {
		return MergeReleasePRsResult{}, fmt.Errorf("%w: %s is %s", ErrReleaseFinalized, releaseID, rel.State)
	}

	prRep := s.inspectReleasePRs(ctx, rel, nil, nil, true)
	if prRep == nil || len(prRep.PullRequests) == 0 {
		return MergeReleasePRsResult{}, errors.New("이 릴리즈의 포함 케이스에 연결된 PR이 없습니다")
	}

	if err := s.requireUnusedVersion(ctx, rel); err != nil {
		return MergeReleasePRsResult{}, err
	}
	if req.PRNumber < 0 || (req.Repo != "" && req.PRNumber == 0) {
		return MergeReleasePRsResult{}, errors.New("invalid PR selector")
	}
	allowedRepos := s.releaseAllowedPRRepos(rel)
	if req.Repo != "" && len(allowedRepos) > 0 && !allowedRepos[strings.ToLower(strings.TrimSpace(req.Repo))] {
		return MergeReleasePRsResult{}, fmt.Errorf("%w: 저장소 %s는 릴리즈 %s의 대상 저장소 범위에 속하지 않습니다", delivery.ErrPROutOfScope, req.Repo, releaseID)
	}
	var targets []delivery.ReleasePRStatus
	for _, pr := range prRep.PullRequests {
		if req.PRNumber > 0 {
			if pr.Number == req.PRNumber && (req.Repo == "" || strings.EqualFold(pr.Repo, req.Repo)) {
				targets = append(targets, pr)
			}
			continue
		}
		if pr.Error != "" || pr.Merged || pr.State == "open" {
			targets = append(targets, pr)
		}
	}
	if req.PRNumber > 0 && len(targets) > 1 {
		return MergeReleasePRsResult{}, fmt.Errorf("PR #%d is ambiguous; specify its repository", req.PRNumber)
	}
	if len(targets) == 0 {
		if req.PRNumber > 0 {
			return MergeReleasePRsResult{}, fmt.Errorf("%w: PR #%d는 릴리즈 %s의 포함 케이스 또는 대상 저장소 범위에 속하지 않습니다", delivery.ErrPROutOfScope, req.PRNumber, releaseID)
		}
		return MergeReleasePRsResult{
			Release:      rel,
			CandidateSHA: rel.Deployment.CandidateSHA,
			PRReport:     prRep,
		}, nil
	}

	autoResolve := (req.AutoResolveConflicts == nil || *req.AutoResolveConflicts) && req.OnConflictResolve != nil
	preConflicted := make(map[int]bool)
	generations := map[string]int64{}

	// Pre-validate targets (scope, pinned HEAD SHA lock, mergeability, connector permissions) before mutating GitHub state.
	for i, pr := range targets {

		if rb := rel.EffectiveReleaseBranch(); rb != "" && !pr.Merged && pr.BaseBranch != rb && (pr.Error == "" || pr.BaseMismatch) {
			return MergeReleasePRsResult{}, errors.Join(branchMismatch(pr.BaseBranch, rb), s.mergeHold(ctx, rel, pr, branchMismatch(pr.BaseBranch, rb).Error()))
		}
		if pr.Error != "" {
			return MergeReleasePRsResult{}, fmt.Errorf("%s#%d: %s", pr.Repo, pr.Number, pr.Error)
		}
		if !slices.Contains(rel.IncludedCases, pr.CaseID) {
			return MergeReleasePRsResult{}, fmt.Errorf("%w: PR #%d (%s)는 릴리즈 %s의 포함 케이스 범위에 속하지 않습니다", delivery.ErrPROutOfScope, pr.Number, pr.CaseID, releaseID)
		}
		if len(allowedRepos) > 0 && !allowedRepos[strings.ToLower(strings.TrimSpace(pr.Repo))] {
			return MergeReleasePRsResult{}, fmt.Errorf("%w: %s#%d (%s)는 릴리즈 %s의 대상 저장소 범위에 속하지 않습니다", delivery.ErrPROutOfScope, pr.Repo, pr.Number, pr.CaseID, releaseID)
		}
		if pr.Merged {
			if req.readbackOnly && (pr.HeadSHA != req.ExpectedHeadSHA || pr.BaseBranch != rel.EffectiveReleaseBranch()) {
				return MergeReleasePRsResult{}, delivery.ErrPRHeadSHAMismatch
			}
			continue
		}
		if req.readbackOnly {
			return MergeReleasePRsResult{}, delivery.ErrPRHeadSHAMismatch
		}
		if len(rel.PinnedPRs) > 0 {
			pinned, hasPinned := rel.PinnedPRFor(pr.Repo, pr.Number)
			if !hasPinned {
				return MergeReleasePRsResult{}, fmt.Errorf("%w: %s#%d (%s)는 릴리즈 %s의 고정 병합 대상(pinned_prs)에 포함되어 있지 않습니다", delivery.ErrPROutOfScope, pr.Repo, pr.Number, pr.CaseID, releaseID)
			}
			if pinned.CaseID != "" && !strings.EqualFold(pinned.CaseID, pr.CaseID) {
				return MergeReleasePRsResult{}, fmt.Errorf("%w: %s#%d의 고정 케이스(%s)와 현재 케이스(%s)가 일치하지 않습니다", delivery.ErrPROutOfScope, pr.Repo, pr.Number, pinned.CaseID, pr.CaseID)
			}
			if strings.TrimSpace(pinned.HeadSHA) == "" || strings.TrimSpace(pr.HeadSHA) == "" || !strings.EqualFold(strings.TrimSpace(pr.HeadSHA), strings.TrimSpace(pinned.HeadSHA)) {
				return MergeReleasePRsResult{}, fmt.Errorf("%w: %s#%d (%s)의 현재 HEAD SHA(%s)가 고정된 SHA(%s)와 다릅니다 — 추가 커밋을 재검토한 뒤 병합 대상을 재고정하세요",
					delivery.ErrPRHeadSHAMismatch, pr.Repo, pr.Number, pr.CaseID, shortSHALabel(pr.HeadSHA), shortSHALabel(pinned.HeadSHA))
			}
		}
		if expectedSHA := lookupExpectedPRHeadSHA(req, pr, len(targets)); expectedSHA != "" && !strings.EqualFold(strings.TrimSpace(pr.HeadSHA), expectedSHA) {
			if req.automatic && len(rel.PinnedPRs) == 0 && isHexCommitSHA(pr.HeadSHA) && pr.HeadBranch == casePRBranchName(pr.CaseID) {
				return MergeReleasePRsResult{}, fmt.Errorf("%w: %w: PR #%d %s -> %s, 새 커밋 통합 및 재검증 필요", errReleaseMoved, delivery.ErrPRHeadSHAMismatch, pr.Number, expectedSHA, pr.HeadSHA)
			}
			return MergeReleasePRsResult{}, fmt.Errorf("%w: %s#%d (%s)의 현재 HEAD SHA(%s)가 기대 SHA(%s)와 다릅니다 — 추가 커밋을 재검토한 뒤 다시 시도하세요",
				delivery.ErrPRHeadSHAMismatch, pr.Repo, pr.Number, pr.CaseID, shortSHALabel(pr.HeadSHA), shortSHALabel(expectedSHA))
		}
		if req.automatic {
			owner, evs, e := s.LoadCaseWithEvents(ctx, pr.CaseID)
			if e != nil {
				return MergeReleasePRsResult{}, e
			}
			if owner.Interrupted || owner.Aborted || hasUnresolvedBlockingDecision(owner) || operatorHold(owner, evs) != "" {
				return MergeReleasePRsResult{}, errResumeChanged
			}
			generations[pr.CaseID] = owner.ExecutionGeneration
			switch delivery.NormalizeCIStatusState(string(pr.CIStatus)) {
			case delivery.CIStatusPassed:
			case delivery.CIStatusUnknown, delivery.CIStatusMissing:
				if req.requireCI {
					return MergeReleasePRsResult{}, fmt.Errorf("PR #%d CI 통과 미확인", pr.Number)
				}
			default:
				return MergeReleasePRsResult{}, fmt.Errorf("PR #%d CI 상태 변경 · %s", pr.Number, pr.CIStatus)
			}
		}
		if pr.State != "open" {
			return MergeReleasePRsResult{}, fmt.Errorf("PR #%d (%s) 상태가 open이 아닙니다 (%s)", pr.Number, pr.CaseID, pr.State)
		}
		if pr.Draft {
			return MergeReleasePRsResult{}, fmt.Errorf("PR #%d (%s)는 Draft 상태이므로 Merge할 수 없습니다", pr.Number, pr.CaseID)
		}
		if pr.Mergeable != nil && !*pr.Mergeable {
			if autoResolve {
				preConflicted[i] = true
			} else {
				return MergeReleasePRsResult{}, fmt.Errorf("PR #%d (%s)에 Merge 충돌이 있어 진행할 수 없습니다", pr.Number, pr.CaseID)
			}
		}
		_, ops, ok := s.resolveGitHubOpsConnector(rel, pr.Connector, pr.Repo)
		if !ok {
			return MergeReleasePRsResult{}, fmt.Errorf("PR #%d (%s)의 GitHub 커넥터를 찾을 수 없습니다", pr.Number, pr.CaseID)
		}
		if !ops.AllowsPublicPush() {
			if err := s.mergeHold(ctx, rel, pr, "allow_outbound_push 권한 없음"); err != nil {
				return MergeReleasePRsResult{}, err
			}
			return MergeReleasePRsResult{}, fmt.Errorf("커넥터 %q에 외부 쓰기(allow_outbound_push) 권한이 없어 PR #%d를 Merge할 수 없습니다", pr.Connector, pr.Number)
		}
	}

	actorID := strings.TrimSpace(req.ActorID)
	if actorID == "" {
		actorID = "operator"
	}

	var mergedItems []MergedPRItem
	var conflictResolving []ConflictResolvingPR
	var latestMergeSHA string
	var firstErr error
	deployConn := s.connectorsSnapshot()[rel.Deployment.Connector]
	releaseBranch := rel.EffectiveReleaseBranch()
	branch := firstNonEmptyString(releaseBranch, rel.BaseBranch)
	if branch == "" {
		branch = s.repoDefaultBranch(ctx, rel.TargetRepoID, rel.WorkspaceID, rel.Zone)
	}
	openTargets := 0
	for _, pr := range targets {
		if !pr.Merged {
			openTargets++
		}
	}
	totalSteps := openTargets + 2 // each open PR merge + candidate_sha update + CI check/dispatch
	doneSteps := 0
	reportProgress := func(cur int, label string) {
		if req.OnProgress == nil {
			return
		}
		if cur > totalSteps {
			cur = totalSteps
		}
		req.OnProgress(ReleaseProgressEvent{
			Zone:        rel.Zone,
			WorkspaceID: rel.WorkspaceID,
			ReleaseID:   rel.ReleaseID,
			Current:     cur,
			Total:       totalSteps,
			Label:       label,
		})
	}
	reportProgress(0, fmt.Sprintf("포함 PR %d건 Merge 준비 중…", openTargets))

	var reacquireErr error
	triggerConflictResolve := func(pr delivery.ReleasePRStatus) (ConflictResolvingPR, bool) {
		attempt, allowed := s.RecordAutoConflictResolveAttempt(releaseID, pr.CaseID, pr.Number)
		if !allowed {
			if e := s.mergeHold(ctx, rel, pr, "자동 재통합 한도 도달. "+pr.ReintegrationReason); e != nil {
				firstErr = errors.Join(firstErr, e)
			}
			cr := ConflictResolvingPR{
				CaseID:  pr.CaseID,
				Repo:    pr.Repo,
				Number:  pr.Number,
				URL:     pr.URL,
				Status:  ConflictResolveLimitReached,
				Attempt: attempt,
				Message: fmt.Sprintf("PR #%d (%s) 자동 충돌 해소 최대 재시도(%d회) 초과 — 운영자 수동 확인 필요", pr.Number, pr.CaseID, MaxAutoConflictResolveRetries),
			}
			conflictResolving = append(conflictResolving, cr)
			return cr, false
		}
		reportProgress(doneSteps, fmt.Sprintf("PR #%d (%s) 충돌 감지 — 자동 해소 시작…", pr.Number, pr.CaseID))
		unlock()
		cr := req.OnConflictResolve(ctx, releaseID, pr)
		next, lockErr := s.lockBranches(ctx, keys...)
		if lockErr == nil {
			unlock = next
			snap, e := s.ListReleases(ctx, zone.Secure)
			if e != nil {
				lockErr = e
			} else if current, ok := snap[releaseID]; !ok || !slices.Equal(keys, s.mergeBranchKeys(ctx, current, req)) || !samePublicationScope(rel, current) || current.State != rel.State {
				lockErr = port.ErrLedgerSeqConflict
			}
		}
		if lockErr != nil {
			reacquireErr = lockErr
			return ConflictResolvingPR{Status: ConflictResolveFailed, Message: lockErr.Error()}, false
		}
		if cr.CaseID == "" {
			cr.CaseID = pr.CaseID
		}
		if cr.Repo == "" {
			cr.Repo = pr.Repo
		}
		if cr.Number == 0 {
			cr.Number = pr.Number
		}
		if cr.URL == "" {
			cr.URL = pr.URL
		}
		cr.Attempt = attempt
		conflictResolving = append(conflictResolving, cr)
		return cr, cr.Status == ConflictResolveAutoMerged
	}

	var targetMergeSHAs []string
	for idx, pr := range targets {
		candidateTarget := deployConn != nil && deployConn.Provider() == "github" && strings.EqualFold(pr.Repo, deployConn.Target()) && (releaseBranch != "" || strings.EqualFold(strings.TrimSpace(pr.BaseBranch), branch))
		if pr.Merged {
			if candidateTarget {
				targetMergeSHAs = append(targetMergeSHAs, pr.MergeSHA)
				s.recoverReadbackMerge(ctx, releaseID, pr)
			}
			continue
		}
		conn, ops, ok := s.resolveGitHubOpsConnector(rel, pr.Connector, pr.Repo)
		if !ok {
			item := MergedPRItem{CaseID: pr.CaseID, Connector: pr.Connector, Number: pr.Number, URL: pr.URL, Error: "connector unavailable"}
			mergedItems = append(mergedItems, item)
			if firstErr == nil {
				firstErr = errors.New(item.Error)
			}
			continue
		}
		if preConflicted[idx] {
			cr, canRetryNow := triggerConflictResolve(pr)
			if reacquireErr != nil {
				return MergeReleasePRsResult{}, reacquireErr
			}
			if !canRetryNow {
				if cr.Status == ConflictResolveLimitReached || cr.Status == ConflictResolveFailed {
					if firstErr == nil && cr.Message != "" {
						firstErr = errors.New(cr.Message)
					}
				}
				doneSteps++
				continue
			}
		}
		reportProgress(doneSteps, fmt.Sprintf("PR #%d (%s) Merge 중…", pr.Number, pr.CaseID))
		merge := func() (port.GitHubPRMergeResult, error) {
			reader, hasLive := ops.(interface {
				GetLivePullRequestSummary(context.Context, int) (port.GitHubPRDetail, error)
			})
			if releaseBranch != "" || hasLive {
				get := ops.GetPullRequestDetail
				if hasLive {
					get = reader.GetLivePullRequestSummary
				}
				live, err := get(ctx, pr.Number)
				if err != nil {
					return port.GitHubPRMergeResult{}, err
				}
				if live.Draft || live.Merged || live.State != "open" || live.Mergeable != nil && !*live.Mergeable {
					return port.GitHubPRMergeResult{}, fmt.Errorf("PR #%d 병합 조건 변경", pr.Number)
				}
				if live.BaseRef != pr.BaseBranch {
					return port.GitHubPRMergeResult{}, branchMismatch(live.BaseRef, pr.BaseBranch)
				}
				if live.HeadSHA == "" || live.HeadSHA != pr.HeadSHA {
					return port.GitHubPRMergeResult{}, fmt.Errorf("%w: %w: PR #%d %s -> %s, 재통합 및 CI 재검증 필요", errReleaseMoved, delivery.ErrPRHeadSHAMismatch, pr.Number, pr.HeadSHA, live.HeadSHA)
				}
				if hasLive || live.BaseSHA != "" {
					if err := s.checkMergeRevision(ctx, rel, pr, live, conn, req); err != nil {
						return port.GitHubPRMergeResult{}, err
					}
				}
			}
			if req.automatic {
				if err := s.checkTransferredPR(ctx, releaseID, pr); err != nil {
					return port.GitHubPRMergeResult{}, err
				}
			}
			if err := s.recheckUnpublishedPlan(ctx, rel); err != nil {
				return port.GitHubPRMergeResult{}, err
			}
			if req.automatic {
				owner, evs, e := s.LoadCaseWithEvents(ctx, pr.CaseID)
				if e != nil {
					return port.GitHubPRMergeResult{}, e
				}
				if owner.ExecutionGeneration != generations[pr.CaseID] || owner.Interrupted || owner.Aborted || hasUnresolvedBlockingDecision(owner) || operatorHold(owner, evs) != "" {
					return port.GitHubPRMergeResult{}, errResumeChanged
				}
			}
			out, err := ops.MergePullRequest(ctx, pr.Number, port.GitHubPRMergeRequest{MergeMethod: string(method), SHA: pr.HeadSHA})
			if err != nil || !out.Merged || out.SHA == "" {
				if hasLive {
					actual, e := reader.GetLivePullRequestSummary(ctx, pr.Number)
					if e == nil && actual.Number == pr.Number && actual.Merged && actual.HeadSHA == pr.HeadSHA && actual.BaseRef == pr.BaseBranch && actual.HeadRef == pr.HeadBranch && strings.EqualFold(actual.HeadRepo, pr.Repo) && isHexCommitSHA(actual.MergeSHA) {
						return port.GitHubPRMergeResult{Merged: true, SHA: actual.MergeSHA}, nil
					}
				}
			}
			if err == nil && (!out.Merged || out.SHA == "") {
				err = fmt.Errorf("PR #%d: unconfirmed merge: %s", pr.Number, out.Message)
			}
			return out, err
		}
		mRes, mErr := merge()
		if errors.Is(mErr, errReleaseMoved) && len(rel.PinnedPRs) == 0 {
			pr.ReintegrationReason = mErr.Error()
		}
		if mErr != nil && autoResolve && (isPRConflictError(mErr) || pr.ReintegrationReason != "") && !preConflicted[idx] {
			cr, canRetryNow := triggerConflictResolve(pr)
			if reacquireErr != nil {
				return MergeReleasePRsResult{}, reacquireErr
			}
			if canRetryNow && pr.ReintegrationReason == "" {
				mRes, mErr = merge()
			} else {
				if cr.Status == ConflictResolveDelegated {
					doneSteps++
					continue
				}
				if cr.Message != "" {
					mErr = errors.New(cr.Message)
				}
			}
		}
		if mErr != nil && (errors.Is(mErr, ErrCapabilityDenied) || errors.Is(mErr, delivery.ErrPRHeadSHAMismatch) && !errors.Is(mErr, errReleaseMoved)) {
			mErr = errors.Join(mErr, s.mergeHold(ctx, rel, pr, mErr.Error()))
		}
		if mErr != nil {
			item := MergedPRItem{CaseID: pr.CaseID, Connector: conn.Name(), Number: pr.Number, URL: pr.URL, Error: mErr.Error()}
			mergedItems = append(mergedItems, item)
			if firstErr == nil {
				firstErr = fmt.Errorf("PR #%d Merge 실패: %w", pr.Number, mErr)
			}
			continue
		}
		mergeSHA := strings.TrimSpace(mRes.SHA)
		branchDeleted := false
		cleanupAllowed := true
		if req.automatic {
			owner, evs, e := s.LoadCaseWithEvents(ctx, pr.CaseID)
			cleanupAllowed = e == nil && owner.ExecutionGeneration == generations[pr.CaseID] && !owner.Interrupted && !owner.Aborted && !hasUnresolvedBlockingDecision(owner) && operatorHold(owner, evs) == ""
		}
		if cleanupAllowed && mRes.Merged && strings.HasPrefix(strings.TrimSpace(pr.HeadBranch), "nerv/") {
			if deleter, ok := ops.(interface {
				DeleteBranchExpected(ctx context.Context, branch, expected string) error
			}); ok {
				if dErr := deleter.DeleteBranchExpected(ctx, pr.HeadBranch, pr.HeadSHA); dErr == nil {
					branchDeleted = true
				}
			}
		}
		mergedItems = append(mergedItems, MergedPRItem{
			CaseID:        pr.CaseID,
			Connector:     conn.Name(),
			Number:        pr.Number,
			URL:           pr.URL,
			Merged:        mRes.Merged,
			MergeSHA:      mergeSHA,
			BranchDeleted: branchDeleted,
		})
		if candidateTarget {
			targetMergeSHAs = append(targetMergeSHAs, mergeSHA)
		}
		if evData, jErr := json.Marshal(map[string]any{
			"release_id":   rel.ReleaseID,
			"case_id":      pr.CaseID,
			"connector":    conn.Name(),
			"repo":         pr.Repo,
			"pr_number":    pr.Number,
			"pr_url":       pr.URL,
			"merge_method": method,
			"merge_sha":    mergeSHA,
			"merged":       mRes.Merged,
		}); jErr == nil {
			_, auditErr := s.store.AppendGlobal(ctx, rel.Zone, ledger.Event{
				Type:  ledger.ReleasePRMerged,
				Zone:  rel.Zone,
				Actor: ledger.Actor{Kind: "manager", ID: actorID},
				Data:  evData,
			})
			if auditErr != nil {
				firstErr = errors.Join(firstErr, auditErr)
			}
		}
		if mergeSHA != "" && strings.TrimSpace(pr.CaseID) != "" {
			if prPatch, mErr := json.Marshal(caseflow.CasePullRequest{
				Connector: strings.TrimSpace(conn.Name()),
				Repo:      strings.TrimSpace(pr.Repo),
				Number:    pr.Number,
				URL:       strings.TrimSpace(pr.URL),
				HeadSHA:   pr.HeadSHA,
				MergeSHA:  mergeSHA,
			}); mErr == nil {
				_, _ = s.store.AppendCase(ctx, pr.CaseID, ledger.Event{
					Type:   ledger.CasePRLinked,
					CaseID: pr.CaseID,
					Zone:   rel.Zone,
					Actor:  ledger.Actor{Kind: "manager", ID: actorID},
					Data:   prPatch,
				})
			}
		}
		doneSteps++
		reportProgress(doneSteps, fmt.Sprintf("PR #%d (%s) Merge 완료", pr.Number, pr.CaseID))
	}

	// A retry may follow a successful remote merge and a failed local write.
	// Dedicated branches may also contain verified forwards from the default branch.
	reportProgress(doneSteps, "대상 브랜치 HEAD 및 candidate_sha 갱신 중…")
	if len(targetMergeSHAs) > 0 && releaseBranch != "" {
		// A single-PR merge must not publish a candidate that omits earlier merges.
		for _, pr := range prRep.PullRequests {
			if pr.Merged && strings.EqualFold(pr.Repo, deployConn.Target()) && !slices.Contains(targetMergeSHAs, pr.MergeSHA) {
				targetMergeSHAs = append(targetMergeSHAs, pr.MergeSHA)
			}
		}
	}
	if len(targetMergeSHAs) > 0 {
		head, err := releaseTip(ctx, deployConn, branch)
		if err != nil {
			return MergeReleasePRsResult{}, errors.Join(firstErr, err)
		}
		if releaseBranch != "" {
			if verifyErr := verifyReleaseMerges(ctx, deployConn, head, targetMergeSHAs); verifyErr != nil {
				return MergeReleasePRsResult{}, errors.Join(firstErr, verifyErr)
			}
			latestMergeSHA = head
		} else if head != "" && slices.Contains(targetMergeSHAs, head) {
			latestMergeSHA = head
		} else {
			firstErr = errors.Join(firstErr, fmt.Errorf("cannot recover candidate: branch %s does not point to a selected merge", branch))
		}
	}
	updatedRel := rel
	updatedSHA := false
	if latestMergeSHA != "" && latestMergeSHA != strings.TrimSpace(rel.Deployment.CandidateSHA) {
		if patched, pErr := s.applyReleasePlan(ctx, releaseID, ReleasePlanPatch{
			CandidateSHA:       &latestMergeSHA,
			expectedDeployment: &rel.Deployment,
			expectedBranch:     &releaseBranch,
		}); pErr == nil {
			updatedRel = patched
			updatedSHA = true
		} else {
			firstErr = errors.Join(firstErr, fmt.Errorf("PR Merge는 완료되었으나 candidate_sha 갱신 실패: %w", pErr))
		}
	}

	unlock()
	doneSteps++
	var dispatchErr string
	checkTests := !req.SkipTestDispatch && latestMergeSHA != "" && latestMergeSHA == updatedRel.Deployment.CandidateSHA &&
		(strings.TrimSpace(updatedRel.ProjectID) != "" || len(updatedRel.TargetIDs) > 0)
	if checkTests {
		reportProgress(doneSteps, "스테이징 CI 검증 워크플로 트리거 중…")
		if dErr := s.StartReleaseTests(ctx, updatedRel.ReleaseID, false); dErr != nil {
			dispatchErr = dErr.Error()
		} else if rels, lErr := s.ListReleases(ctx, updatedRel.Zone); lErr == nil {
			if latest, ok := rels[updatedRel.ReleaseID]; ok {
				updatedRel = latest
			}
		}
	}
	reportProgress(totalSteps, "PR Merge 및 상태 동기화 완료")

	// Best-effort background fetch of origin/<default_branch> so subsequent managed worktree cells
	// immediately see the just-merged commit without waiting on the HTTP response.
	anyMerged := false
	for _, it := range mergedItems {
		if it.Merged {
			anyMerged = true
			break
		}
	}
	if (anyMerged || latestMergeSHA != "") && strings.TrimSpace(branch) != "" {
		deployCaseID := strings.TrimSpace(updatedRel.Deployment.DeployCaseID)
		if deployCaseID == "" && len(updatedRel.IncludedCases) > 0 {
			deployCaseID = strings.TrimSpace(updatedRel.IncludedCases[0])
		}
		go func(relZone zone.Zone, wsID, repoID, targetBranch, caseID string) {
			bgCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			fetchedRef := s.syncAutoPRBaseRef(bgCtx, wsID, repoID, targetBranch)
			// CI-only projects have no Hub document contract. The resume worker
			// checks their workflow directly, independently of local fetch success.
			if updatedRel.Policy != nil && strings.HasPrefix(updatedRel.Policy.PostMergeVerifier, "ci:") {
				return
			}
			if repoPath := s.ConfiguredRepoPath(relZone, repoID); repoPath != "" && isHexCommitSHA(latestMergeSHA) && isHexCommitSHA(fetchedRef) {
				// Keep ordinary document publication independent from the authority
				// to advance unchanged lineage. Honor already-linked legacy reviews.
				allowReview := func(id string) bool {
					if !slices.Contains(updatedRel.IncludedCases, id) {
						return false
					}
					if updatedRel.Policy != nil && updatedRel.Policy.PostMergeVerifier == "hub_lineage" {
						return true
					}
					c, events, e := s.LoadCaseWithEvents(bgCtx, id)
					if e != nil || c.Zone != relZone || c.WorkspaceID != wsID {
						return false
					}
					link := pendingPostMerge(events)
					return link != nil && link.Check.Release == releaseID && link.Check.verifier() == "hub_lineage"
				}
				_, err := s.syncRepoDocsAtRef(bgCtx, relZone, wsID, repoPath, latestMergeSHA, caseID, "nerv-pr-sync", nil, allowReview)
				if err != nil {
					log.Printf("release %s: sync docs at %s: %v", releaseID, latestMergeSHA, err)
				} else if latestMergeSHA == updatedRel.Deployment.CandidateSHA {
					for _, id := range updatedRel.IncludedCases {
						if c, events, e := s.LoadCaseWithEvents(bgCtx, id); e == nil && c.State == caseflow.Coordinating {
							if l := pendingPostMerge(events); l != nil && l.Check.Release == releaseID {
								s.finishPostMerge(bgCtx, c, events, l)
							}
						}
					}
				}
			}
		}(updatedRel.Zone, updatedRel.WorkspaceID, updatedRel.TargetRepoID, branch, deployCaseID)
	}

	// The automatic loop consumes only merged items and the candidate.
	var refreshedPRs *delivery.ReleasePRReport
	if !req.automatic {
		refreshedPRs = s.InspectReleasePRs(ctx, updatedRel)
	}
	return MergeReleasePRsResult{
		Release:           updatedRel,
		Merged:            mergedItems,
		ConflictResolving: conflictResolving,
		CandidateSHA:      updatedRel.Deployment.CandidateSHA,
		UpdatedSHA:        updatedSHA,
		PRReport:          refreshedPRs,
		TestsChecked:      checkTests,
		TestDispatchError: dispatchErr,
	}, firstErr
}

// AutoMergeReleasePRs best-effort merges all conflict-free open PRs linked to a newly planned Release's
// included cases without failing the release creation if any individual PR has merge conflicts or is draft.
func (s *Service) AutoMergeReleasePRs(ctx context.Context, releaseID string, mergeMethod delivery.PRMergeMethod, actorID string) AutoMergeReleasePRsResult {
	return s.AutoMergeReleasePRsWithOptions(ctx, releaseID, mergeMethod, actorID, AutoMergeOptions{})
}

// AutoMergeReleasePRsWithOptions merges open PRs for a release with optional live progress reporting
// and automatic conflict resolution (with MaxAutoConflictResolveRetries guard per PR).
func (s *Service) AutoMergeReleasePRsWithOptions(ctx context.Context, releaseID string, mergeMethod delivery.PRMergeMethod, actorID string, opts AutoMergeOptions) AutoMergeReleasePRsResult {
	releaseID = strings.TrimSpace(releaseID)
	if releaseID == "" {
		return AutoMergeReleasePRsResult{}
	}
	method, mErr := delivery.ParsePRMergeMethod(string(mergeMethod))
	if mErr != nil {
		method = delivery.PRMergeMethodSquash
	}
	rels, err := s.ListReleases(ctx, zone.Secure)
	if err != nil {
		return AutoMergeReleasePRsResult{}
	}
	rel, ok := rels[releaseID]
	if !ok || !s.permits(rel.Zone, rel.WorkspaceID, port.ReleaseExecution, port.RepositoryAccess, port.ConnectorAccess) {
		return AutoMergeReleasePRsResult{}
	}
	prRep := s.InspectReleasePRs(ctx, rel)
	if prRep == nil || len(prRep.PullRequests) == 0 {
		return AutoMergeReleasePRsResult{}
	}

	var res AutoMergeReleasePRsResult
	res.CandidateSHA = strings.TrimSpace(rel.Deployment.CandidateSHA)

	openCount := 0
	for _, pr := range prRep.PullRequests {
		if pr.Merged && pr.Error == "" && pr.Connector == rel.Deployment.Connector && rel.EffectiveReleaseBranch() != "" && pr.BaseBranch == rel.EffectiveReleaseBranch() && isHexCommitSHA(pr.MergeSHA) && isHexCommitSHA(pr.HeadSHA) {
			c, e := s.LoadCase(ctx, pr.CaseID)
			if e == nil && slices.ContainsFunc(c.PullRequests, func(p caseflow.CasePullRequest) bool {
				return p.Number == pr.Number && p.Repo == pr.Repo && p.HeadSHA == pr.HeadSHA && p.HeadBranch == pr.HeadBranch && p.BaseBranch == pr.BaseBranch && p.Connector == pr.Connector && (p.MergeSHA == "" || p.MergeSHA == pr.MergeSHA && prRep.BranchHeadSHA == pr.MergeSHA && prRep.BranchHeadSHA != res.CandidateSHA)
			}) {
				recovered, e := s.MergeReleasePRs(ctx, releaseID, MergeReleasePRsRequest{readbackOnly: true, automatic: true, Repo: pr.Repo, PRNumber: pr.Number, ExpectedHeadSHA: pr.HeadSHA, SkipTestDispatch: true})
				if e != nil {
					res.Summary = e.Error()
					return res
				}
				res.CandidateSHA = recovered.CandidateSHA
			}
		}
		if !pr.Merged && pr.State == "open" {
			openCount++
		}
	}
	if openCount == 0 {
		return res
	}
	if err := s.requireUnusedVersion(ctx, rel); err != nil {
		res.Summary = err.Error()
		return res
	}
	totalSteps := openCount + 2
	doneSteps := 0
	reportProgress := func(cur int, label string) {
		if opts.OnProgress == nil {
			return
		}
		if cur > totalSteps {
			cur = totalSteps
		}
		opts.OnProgress(ReleaseProgressEvent{
			Zone:        rel.Zone,
			WorkspaceID: rel.WorkspaceID,
			ReleaseID:   rel.ReleaseID,
			Current:     cur,
			Total:       totalSteps,
			Label:       label,
		})
	}
	reportProgress(0, fmt.Sprintf("포함 PR %d건 자동 Merge 준비 중…", openCount))

	autoResolve := (opts.AutoResolveConflicts == nil || *opts.AutoResolveConflicts) && opts.OnConflictResolve != nil
	handleConflict := func(pr delivery.ReleasePRStatus, detail string) (canRetryMerge bool) {
		res.ConflictPRs = append(res.ConflictPRs, AutoMergeSkippedPR{
			CaseID: pr.CaseID, Repo: pr.Repo, Number: pr.Number, URL: pr.URL,
			Reason: "conflict", Detail: detail,
		})
		if !autoResolve {
			return false
		}
		attempt, allowed := s.RecordAutoConflictResolveAttempt(releaseID, pr.CaseID, pr.Number)
		if !allowed {
			if e := s.mergeHold(ctx, rel, pr, "자동 재통합 한도 도달. "+detail); e != nil {
				res.Summary = e.Error()
			}
			res.ConflictResolving = append(res.ConflictResolving, ConflictResolvingPR{
				CaseID:  pr.CaseID,
				Repo:    pr.Repo,
				Number:  pr.Number,
				URL:     pr.URL,
				Status:  ConflictResolveLimitReached,
				Attempt: attempt,
				Message: fmt.Sprintf("PR #%d (%s) 자동 충돌 해소 최대 재시도(%d회) 초과 — 운영자 수동 확인 필요", pr.Number, pr.CaseID, MaxAutoConflictResolveRetries),
			})
			return false
		}
		reportProgress(doneSteps, fmt.Sprintf("PR #%d (%s) 충돌 감지 — 자동 해소 시작…", pr.Number, pr.CaseID))
		cr := opts.OnConflictResolve(ctx, releaseID, pr)
		if cr.CaseID == "" {
			cr.CaseID = pr.CaseID
		}
		if cr.Repo == "" {
			cr.Repo = pr.Repo
		}
		if cr.Number == 0 {
			cr.Number = pr.Number
		}
		if cr.URL == "" {
			cr.URL = pr.URL
		}
		cr.Attempt = attempt
		res.ConflictResolving = append(res.ConflictResolving, cr)
		return cr.Status == ConflictResolveAutoMerged
	}

	expectedReleaseBranch := rel.EffectiveReleaseBranch()
	for _, pr := range prRep.PullRequests {
		if pr.Merged || pr.State != "open" {
			continue
		}
		if expectedReleaseBranch != "" && strings.TrimSpace(pr.BaseBranch) != expectedReleaseBranch {
			if e := s.mergeHold(ctx, rel, pr, branchMismatch(pr.BaseBranch, expectedReleaseBranch).Error()); e != nil {
				res.Summary = e.Error()
			}
			res.SkippedPRs = append(res.SkippedPRs, AutoMergeSkippedPR{
				CaseID: pr.CaseID, Repo: pr.Repo, Number: pr.Number, URL: pr.URL,
				Reason: "branch_mismatch",
				Detail: fmt.Sprintf("PR base branch %q does not match release branch %q", pr.BaseBranch, expectedReleaseBranch),
			})
			doneSteps++
			continue
		}
		if err := s.checkTransferredPR(ctx, releaseID, pr); err != nil {
			res.SkippedPRs = append(res.SkippedPRs, AutoMergeSkippedPR{CaseID: pr.CaseID, Repo: pr.Repo, Number: pr.Number, URL: pr.URL, Reason: "release_changed", Detail: err.Error()})
			doneSteps++
			continue
		}
		res.Attempted = true
		if pr.Error != "" {
			res.SkippedPRs = append(res.SkippedPRs, AutoMergeSkippedPR{
				CaseID: pr.CaseID, Repo: pr.Repo, Number: pr.Number, URL: pr.URL,
				Reason: "error", Detail: pr.Error,
			})
			doneSteps++
			continue
		}
		if pr.Draft {
			res.SkippedPRs = append(res.SkippedPRs, AutoMergeSkippedPR{
				CaseID: pr.CaseID, Repo: pr.Repo, Number: pr.Number, URL: pr.URL,
				Reason: "draft", Detail: "Draft PR",
			})
			doneSteps++
			continue
		}
		switch ciStatus := delivery.NormalizeCIStatusState(string(pr.CIStatus)); ciStatus {
		case delivery.CIStatusFailed, delivery.CIStatusCancelled:
			res.SkippedPRs = append(res.SkippedPRs, AutoMergeSkippedPR{
				CaseID: pr.CaseID, Repo: pr.Repo, Number: pr.Number, URL: pr.URL,
				Reason: AutoMergeSkipCIFailed,
				Detail: fmt.Sprintf("PR CI 실패 (%s)", firstNonEmptyString(pr.CISummary, string(ciStatus))),
			})
			doneSteps++
			continue
		case delivery.CIStatusRunning, delivery.CIStatusPending:
			res.SkippedPRs = append(res.SkippedPRs, AutoMergeSkippedPR{
				CaseID: pr.CaseID, Repo: pr.Repo, Number: pr.Number, URL: pr.URL,
				Reason: AutoMergeSkipCIPending,
				Detail: fmt.Sprintf("PR CI 완료 대기 중 (%s)", firstNonEmptyString(pr.CISummary, string(ciStatus))),
			})
			doneSteps++
			continue
		case delivery.CIStatusMissing, delivery.CIStatusUnknown:
			if opts.RequireCIPassed {
				res.SkippedPRs = append(res.SkippedPRs, AutoMergeSkippedPR{
					CaseID: pr.CaseID, Repo: pr.Repo, Number: pr.Number, URL: pr.URL,
					Reason: AutoMergeSkipCIPending,
					Detail: fmt.Sprintf("PR CI 체크 결과 대기 중 (%s)", firstNonEmptyString(pr.CISummary, string(ciStatus))),
				})
				doneSteps++
				continue
			}
		}
		if pr.Mergeable != nil && !*pr.Mergeable {
			if !handleConflict(pr, "Merge conflict") {
				doneSteps++
				continue
			}
		}

		reportProgress(doneSteps, fmt.Sprintf("PR #%d (%s) Merge 중…", pr.Number, pr.CaseID))
		autoResolveFalse := false
		mRes, mErr := s.MergeReleasePRs(ctx, releaseID, MergeReleasePRsRequest{
			automatic: true, requireCI: opts.RequireCIPassed, ExpectedHeadSHA: pr.HeadSHA,
			Repo:                 pr.Repo,
			PRNumber:             pr.Number,
			MergeMethod:          method,
			AutoResolveConflicts: &autoResolveFalse,
			ActorID:              actorID,
			SkipTestDispatch:     true,
		})
		if mErr != nil {
			if errors.Is(mErr, errReleaseMoved) && len(rel.PinnedPRs) == 0 {
				pr.ReintegrationReason = mErr.Error()
				handleConflict(pr, mErr.Error())
				doneSteps++
				continue
			} else if isPRConflictError(mErr) {
				if handleConflict(pr, mErr.Error()) {
					mRes, mErr = s.MergeReleasePRs(ctx, releaseID, MergeReleasePRsRequest{
						automatic: true, requireCI: opts.RequireCIPassed,
						Repo:                 pr.Repo,
						PRNumber:             pr.Number,
						MergeMethod:          method,
						AutoResolveConflicts: &autoResolveFalse,
						ActorID:              actorID,
						SkipTestDispatch:     true,
					})
				}
			} else {
				res.SkippedPRs = append(res.SkippedPRs, AutoMergeSkippedPR{
					CaseID: pr.CaseID, Repo: pr.Repo, Number: pr.Number, URL: pr.URL,
					Reason: "error", Detail: mErr.Error(),
				})
				doneSteps++
				continue
			}
			if mErr != nil {
				doneSteps++
				continue
			}
		}
		for _, item := range mRes.Merged {
			if item.Merged {
				res.Merged = append(res.Merged, item)
				res.MergedCount++
			}
		}
		if strings.TrimSpace(mRes.CandidateSHA) != "" {
			res.CandidateSHA = strings.TrimSpace(mRes.CandidateSHA)
		}
		doneSteps++
	}

	if res.CandidateSHA != "" && res.MergedCount > 0 {
		reportProgress(openCount+1, "candidate_sha 갱신 및 릴리즈 상태 반영 중…")
		if strings.TrimSpace(rel.ProjectID) != "" || len(rel.TargetIDs) > 0 {
			reportProgress(openCount+1, "스테이징 CI 검증 워크플로 트리거 중…")
			res.TestsChecked = true
			if dErr := s.StartReleaseTests(ctx, releaseID, false); dErr != nil {
				res.TestDispatchError = dErr.Error()
			}
		}
	}
	reportProgress(totalSteps, "릴리즈 PR 자동 Merge 처리 완료")

	if res.Attempted {
		parts := make([]string, 0, 5)
		if res.MergedCount > 0 {
			parts = append(parts, fmt.Sprintf("PR %d건 자동 Merge 완료", res.MergedCount))
		}
		if res.TestsChecked {
			if res.TestDispatchError != "" {
				parts = append(parts, fmt.Sprintf("검증 워크플로 트리거 오류: %s", res.TestDispatchError))
			} else {
				parts = append(parts, "검증 워크플로 자동 트리거 완료")
			}
		}
		delegatedCount := 0
		limitCount := 0
		for _, cr := range res.ConflictResolving {
			if cr.Status == "delegated" {
				delegatedCount++
			} else if cr.Status == "limit_reached" {
				limitCount++
			}
		}
		if delegatedCount > 0 {
			parts = append(parts, fmt.Sprintf("충돌 PR %d건 자동 해소 시작", delegatedCount))
		} else if len(res.ConflictPRs) > 0 && res.MergedCount < openCount {
			parts = append(parts, fmt.Sprintf("충돌 PR %d건 건너뜀", len(res.ConflictPRs)))
		}
		if limitCount > 0 {
			parts = append(parts, fmt.Sprintf("재시도 한도 초과 %d건", limitCount))
		}
		if len(res.SkippedPRs) > 0 {
			ciBlocked := 0
			otherSkipped := 0
			for _, sk := range res.SkippedPRs {
				if sk.Reason == "ci_failed" || sk.Reason == "ci_pending" {
					ciBlocked++
				} else {
					otherSkipped++
				}
			}
			if ciBlocked > 0 {
				parts = append(parts, fmt.Sprintf("PR CI 미통과/대기 %d건 건너뜀", ciBlocked))
			}
			if otherSkipped > 0 {
				parts = append(parts, fmt.Sprintf("기타 %d건 건너뜀", otherSkipped))
			}
		}
		res.Summary = strings.Join(parts, " · ")
	}
	return res
}
