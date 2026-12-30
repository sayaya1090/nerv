package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// Only repositories with the dedicated workflow participate. Never downgrade
// an Actions-owned release to the old merger on connector failure.
func (s *Service) useBackMergeActions(r delivery.Release) bool {
	if r.BackMergePolicy != nil {
		return r.BackMergePolicy.BackMergeMode == "actions"
	}
	if backMergeCaseID(r) == "" {
		return false
	}
	if r.Policy != nil {
		return r.Policy.BackMerge != nil
	}
	legacy := delivery.LegacyBackMergePolicy(r.Deployment.Connector)
	if r.EffectiveBaseBranch() != legacy.BaseBranch || !repoMatchesTarget(r.TargetRepoID, legacy.Repo) {
		return false
	}
	c := s.connectorsSnapshot()[legacy.Connector]
	return c == nil || (c.Target() == legacy.Repo && c.Provider() == "github")
}

func newBackMerge(r delivery.Release) *delivery.BackMergeMilestone {
	var id [16]byte
	rand.Read(id[:])
	now := time.Now().Unix()
	m := &delivery.BackMergeMilestone{ID: "back-merge", Intent: hex.EncodeToString(id[:]), Connector: r.Deployment.Connector, Repo: delivery.LegacyBackMergePolicy(r.Deployment.Connector).Repo, Branch: r.EffectiveReleaseBranch(), Candidate: r.Deployment.CandidateSHA, Started: now, Updated: now, Status: "pending", Reason: "운영 배포 완료 · PR 생성 또는 재사용 대기", NextAction: "Actions 실행 예정"}
	if p := r.BackMergePolicy; p != nil {
		m.Verification = p.BackMergeVerification
		m.Repo = p.Repo
		m.BaseBranch = p.Base
		m.Workflow = p.BackMergeWorkflow
		m.CIWorkflow = p.BackMergeCI
		m.RequiredCheck = p.BackMergeCheck
		m.MergeMethod = p.BackMergeMethod
	} else if r.Policy != nil && r.Policy.BackMerge != nil {
		b := r.Policy.BackMerge
		m.Repo, m.BaseBranch, m.Workflow, m.CIWorkflow = b.Repo, b.BaseBranch, b.Workflow, b.CIWorkflow
	}
	return m
}

var backStages = map[string][2]string{
	"policy_unavailable": {"역병합 사전 점검 실패", "저장소 권한·브랜치 보호·CI 및 Actions 환경 확인"},
	"pending":            {"운영 배포 완료 · PR 생성 또는 재사용 대기", "Actions 실행 예정"},
	"waiting":            {"역병합 대기", "GitHub 상태 재확인"},
	"actor_expired":      {"실행 요청 만료", "러너와 환경 승인 대기 확인 후 관리자 재시도"},
	"actor_missing":      {"저장소 실행자 설정 누락", "NERV_DISPATCH_ACTOR 등록 후 관리자 재시도"},
	"actor_invalid":      {"실행자 목록 형식 오류", "전용 로그인만 쉼표로 구분한 뒤 관리자 재시도"},
	"actor_unknown":      {"실행자 또는 설정 확인 불가", "커넥터 인증 및 Variables 읽기 권한 확인 후 관리자 재시도"},
	"actor_mismatch":     {"커넥터와 허용 실행자 불일치", "전용 로그인과 저장소 정책 확인 후 관리자 재시도"},
	"actor_denied":       {"GitHub 직접 재실행 또는 실행자 변경 거부", "NERV 관리자 재시도로 새 시도 요청"},
	"sync_skipped":       {"sync 조건 불충족으로 건너뜀", "기준 브랜치 워크플로 및 실행자 정책 확인 후 관리자 재시도"},
	"report_skipped":     {"sync 성공 후 report 건너뜀", "결과를 확인할 수 없어 중단 · 작업 로그 확인 후 관리자 재시도"},
	"dispatch_absent":    {"실행 요청 미발견", "실행 이력을 대조한 뒤 재시도"},

	"ready":             {"검사·승인 충족", "현재 head와 base에 고정해 병합 실행 예정"},
	"merging":           {"병합 실행 중", "필수 검사·승인·후보 및 최신 SHA 재확인"},
	"queued":            {"Actions 실행 대기", "러너 및 환경 승인 확인"},
	"running":           {"Actions 실행 중", "작업 로그 확인"},
	"checking":          {"충돌 검사 진행 중", "GitHub 판정 후 재확인"},
	"ci_running":        {"필수 CI 진행 중", "현재 head 검사 완료 대기"},
	"ci_missing":        {"현재 head의 PR CI 실행 미확인", "토큰의 PR 이벤트 발생 여부와 검증 워크플로 확인"},
	"ci_failed":         {"PR 검사 실패", "실패 로그 확인 후 같은 PR에서 검사 재실행"},
	"ci_unknown":        {"검사 결과 조회 불가", "Actions·검사·리뷰 읽기 권한 확인"},
	"approval":          {"승인 대기 또는 변경 요청", "독립 리뷰 및 QA 승인 필요"},
	"protected":         {"브랜치 보호 조건 또는 초안 해제 대기", "PR의 필수 검사·승인·병합 정책 확인"},
	"behind":            {"기준 브랜치 변경으로 최신화 필요", "같은 PR의 릴리즈 브랜치에 기준 브랜치 반영"},
	"changed":           {"head 또는 base 변경", "최신 SHA로 재검사 예정"},
	"conflict":          {"병합 충돌", "쓰기 가능한 담당자가 같은 PR에서 해소 후 독립 QA 검증"},
	"binding_error":     {"PR 연결 불일치", "릴리즈·저장소·브랜치 연결 확인"},
	"candidate_missing": {"배포 후보 미포함", "릴리즈 브랜치 이력 복구 필요"},
	"closed":            {"미병합 PR 닫힘", "같은 PR 다시 열기"},
	"run_failed":        {"Actions 실행 실패", "작업 로그 및 환경 설정 확인"},
	"unavailable":       {"Actions 조회 또는 실행 불가", "커넥터·워크플로 권한 확인"},
	"verifying":         {"병합 후 기준 브랜치 반영 확인 중", "후보와 병합 커밋 포함 여부 재검증"},
	"merged":            {"기준 브랜치 반영 확인 완료", ""},
}

func (s *Service) storeBackGate(ctx context.Context, old delivery.Release, m delivery.BackMergeMilestone, exception bool) (delivery.Release, error) {
	for range 3 {
		snap, err := s.loadReleaseGlobalSnapshot(ctx)
		if err != nil {
			return old, err
		}
		r := snap.releases[old.ReleaseID]
		if r.State != delivery.ReleaseBackMerging || r.BackMerge == nil || *r.BackMerge != *old.BackMerge || r.BackMergeCaseID != old.BackMergeCaseID || r.Deployment.CandidateSHA != m.Candidate || r.EffectiveReleaseBranch() != m.Branch || r.Zone != zone.Secure || r.WorkspaceID != old.WorkspaceID || r.TargetRepoID != old.TargetRepoID || !gateMatches(r, m) {
			return old, port.ErrLedgerSeqConflict
		}
		if r.Deployment.Connector != m.Connector {
			return old, port.ErrLedgerSeqConflict
		}
		m.Updated = time.Now().Unix()
		recordBackRun(&r, m)
		r.BackMerge = &m
		if exception {
			r.BackMergeCaseID = backMergeCaseID(r)
		}
		if m.Status == "merged" {
			r.State = delivery.ReleaseReleased
		}
		raw, err := json.Marshal(r)
		if err != nil {
			return old, err
		}
		actor := ledger.Actor{Kind: "system", ID: "back-merge"}
		if m.PendingRetryBy != "" && m.PendingRetryBy != old.BackMerge.PendingRetryBy {
			actor = ledger.Actor{Kind: "manager", ID: m.PendingRetryBy}
		} else if m.RetryBy != "" && (m.Attempt > old.BackMerge.Attempt || actorBlocked(m.Status) && !old.BackMerge.Pending) {
			actor = ledger.Actor{Kind: "manager", ID: m.RetryBy}
		}
		var issues map[string]delivery.Issue
		if r.State == delivery.ReleaseReleased {
			issues, err = s.ListIssues(ctx, r.Zone)
			if err != nil {
				return old, err
			}
		}
		err = s.appendReleaseAndIssues(ctx, r, snap.seqByZone[r.Zone], ledger.Event{Type: ledger.ReleaseTestUpdated, Zone: r.Zone, Actor: actor, Data: raw}, issues)
		if errors.Is(err, port.ErrLedgerSeqConflict) {
			continue
		}
		if err == nil {
			s.notifyRuntimeChange(r.Zone)
		}
		return r, err
	}
	return old, port.ErrLedgerSeqConflict
}

func backConfirmed(ctx context.Context, c port.ExternalConnector, m delivery.BackMergeMilestone) bool {
	cmp, ok := c.(port.BranchComparator)
	if !ok {
		return false
	}
	if m.Status == "merged" {
		if m.PRNumber <= 0 || !delivery.ValidCommitRevision(m.MergeSHA) {
			return false
		}
		ops, ok := c.(port.GitHubOperations)
		if !ok {
			return false
		}
		pr, e := ops.GetPullRequestDetail(ctx, m.PRNumber)
		if e != nil || !pr.Merged || pr.Number != m.PRNumber || m.MergeMethod != "" && pr.HeadRepo != m.Repo || pr.HeadRef != m.Branch || pr.BaseRef != m.Base() || pr.HeadSHA != m.HeadSHA || pr.MergeSHA != m.MergeSHA {
			return false
		}
	} else if m.Status != "contained" || m.PRNumber != 0 {
		return false
	}
	for _, sha := range []string{m.Candidate, m.MergeSHA} {
		if sha == "" {
			continue
		}
		result, e := cmp.CompareRefs(ctx, sha, m.Base())
		if e != nil || result.BehindBy != 0 || (result.Status != "identical" && result.Status != "ahead") {
			return false
		}
	}
	return true
}

func actorBlocked(status string) bool {
	return strings.HasPrefix(status, "actor_") || status == "sync_skipped" || status == "report_skipped"
}

// RetryBackMerge is called only after the secure manager and workspace checks.
// The caller supplies the last observed identity, never a replacement target.
func (s *Service) RetryBackMerge(ctx context.Context, id, workspace, intent, candidate string, attempt int, requester string) (delivery.BackMergeMilestone, error) {
	return s.manualBackMerge(ctx, id, workspace, intent, candidate, attempt, requester, false)
}

const backMergeObserveCooldown = 8 * time.Second

var ErrBackMergeCooldown = errors.New("역병합 상태 확인 대기 중")

// ObserveBackMerge bypasses the poll timer but cannot dispatch a workflow.
func (s *Service) ObserveBackMerge(ctx context.Context, id, workspace, intent, candidate string, attempt int, requester string) (delivery.BackMergeMilestone, error) {
	return s.manualBackMerge(ctx, id, workspace, intent, candidate, attempt, requester, true)
}

func (s *Service) manualBackMerge(ctx context.Context, id, workspace, intent, candidate string, attempt int, requester string, observeOnly bool) (delivery.BackMergeMilestone, error) {
	rels, err := s.ListReleases(ctx, zone.Secure)
	if err != nil {
		return delivery.BackMergeMilestone{}, err
	}
	r := rels[id]
	m := r.BackMerge
	if requester == "" || r.Zone != zone.Secure || r.State != delivery.ReleaseBackMerging || r.WorkspaceID != workspace ||
		m == nil || m.Intent != intent || intent == "" || candidate != m.Candidate || attempt != m.Attempt ||
		s.GetReleaseArchive(id, zone.Secure, zone.Secure).Archived {
		return delivery.BackMergeMilestone{}, ErrInvalidReleaseState
	}
	// Only one action is valid for a given snapshot.
	retryable := !m.Pending && (actorBlocked(m.Status) || m.Status == "run_failed" || m.Status == "dispatch_absent")
	if retryable == observeOnly || m.Status == "merged" || m.Status == "contained" || m.Status == "paused" {
		return delivery.BackMergeMilestone{}, ErrInvalidReleaseState
	}
	if err := s.stepBackMergeBy(ctx, r, true, requester, observeOnly); err != nil {
		return *m, err
	}
	rels, err = s.ListReleases(ctx, zone.Secure)
	if err != nil {
		return *m, err
	}
	if latest := rels[id].BackMerge; latest != nil && latest.Intent == intent && latest.Candidate == candidate {
		return *latest, nil
	}
	return *m, ErrInvalidReleaseState
}

func (s *Service) stepBackMerge(ctx context.Context, r delivery.Release, force bool) error {
	return s.stepBackMergeBy(ctx, r, force, "", false)
}

func (s *Service) stepBackMergeBy(ctx context.Context, r delivery.Release, force bool, requester string, observeOnly bool) error {
	if !s.permits(r.Zone, r.WorkspaceID, port.ReleaseExecution, port.RepositoryAccess, port.ConnectorAccess) {
		return ErrCapabilityDenied
	}
	if r.State != delivery.ReleaseBackMerging || r.BackMerge == nil {
		return nil
	}
	m := *r.BackMerge
	if !m.Pending && actorBlocked(m.Status) && requester == "" {
		return nil
	}
	now := time.Now().Unix()
	if !force && m.RetryAt > now {
		return nil
	}
	if !gateMatches(r, m) || m.Connector != r.Deployment.Connector || m.Candidate != r.Deployment.CandidateSHA ||
		m.Branch != r.EffectiveReleaseBranch() || !repoMatchesTarget(r.TargetRepoID, m.Repo) ||
		(m.BaseBranch != "" && m.BaseBranch != r.EffectiveBaseBranch()) {
		return errors.New("back-merge target changed")
	}
	if _, busy := s.backMergeActive.LoadOrStore(m.Intent, true); busy {
		if requester != "" {
			return port.ErrLedgerSeqConflict
		}
		return nil
	}
	defer s.backMergeActive.Delete(m.Intent)
	if observeOnly {
		if m.ObserveAfter > now {
			return ErrBackMergeCooldown
		}
		m.ObserveAfter = now + int64(backMergeObserveCooldown/time.Second)
	}
	// Never start another action while exception work is held. Still observe
	// an already dispatched run, including its independent main readback.
	if id := r.BackMergeCaseID; id != "" && !m.Pending {
		if id != backMergeCaseID(r) {
			return errors.New("back-merge exception identity changed")
		}
		c, events, err := s.LoadCaseWithEvents(ctx, id)
		if err != nil {
			// Recover a crash between reserving the exception and opening it.
			if existing, checkErr := s.store.ReadCase(ctx, id, 0); checkErr == nil && len(existing) == 0 {
				return s.backException(ctx, r)
			}
			return err
		}
		if c.Zone != r.Zone || c.WorkspaceID != r.WorkspaceID || c.ExternalRef != "back-merge:"+r.ReleaseID {
			return errors.New("back-merge exception binding mismatch")
		}
		if c.Aborted || c.Interrupted || c.State == caseflow.Closed || c.State == caseflow.CellRunning || hasUnresolvedBlockingDecision(c) || operatorHold(c, events) != "" || s.GetCaseArchive(id, zone.Secure, c.Zone).Archived {
			if requester != "" {
				return errors.New("역병합 예외 케이스 보류 중")
			}
			if m.Status == "paused" {
				return nil
			}
			m.Status, m.Reason, m.NextAction = "paused", "예외 케이스 작업 중 또는 보류", "케이스 작업 완료 및 보류 해제 후 재검사"
			m.RetryAt = now + 60
			_, err = s.storeBackGate(ctx, r, m, false)
			return err
		}
	}
	conn, ops, ok := s.resolveGitHubOpsConnector(r, m.Connector, m.Repo)
	actions, capable := conn.(port.BackMergeActions)
	if !ok || !capable || conn.Name() != m.Connector || conn.Target() != m.Repo || conn.Provider() != "github" || conn.Zone() != zone.Secure || !ops.AllowsPublicPush() || s.enforceConnectorOutboundReadPolicy(conn, r.Zone) != nil || !delivery.ValidCommitRevision(m.Candidate) || !delivery.ValidBackBranch(m.Branch) || r.BackMergePolicy == nil && !strings.HasPrefix(m.Branch, "release/") {
		if requester != "" {
			return errors.New("역병합 커넥터를 확인할 수 없습니다")
		}
		// Preserve the independent readback phase through a connector outage.
		if !m.Pending || m.Status != "verifying" {
			m.Status = "unavailable"
		}
	} else if m.Pending && m.Status == "verifying" {
		// The completed workflow was already validated and persisted. Read
		// GitHub directly even if its Actions run has since expired.
		proof := m
		proof.Status = "merged"
		if m.PRNumber == 0 {
			proof.Status = "contained"
		}
		if backConfirmed(ctx, conn, proof) {
			m.Status, m.Pending = "merged", false
		}
	} else if observeOnly && !m.Pending {
		// Even before dispatch, inspect for a reusable PR. Do not assign a retry
		// actor or turn a ready result into a new Actions request.
		observeBackPR(ctx, conn, r.ReleaseID, &m)
		if m.Status == "pr_absent" {
			m.Status = "pending"
		}
	} else if !m.Pending {
		// A completed preparation or merge attempt never authorizes another
		// workflow by itself. Re-read the bound PR even for a persisted ready.
		if conn.Name() != m.Connector {
			return errors.New("back-merge connector mismatch")
		}
		// Keep the requester's identity across CI or review waits. Only
		// preflight the connector when a dispatch is actually possible.
		if requester != "" {
			m.PendingRetryBy = requester
		}
		m.ReportSkipped = false
		if m.PRNumber > 0 || m.Attempt > 0 {
			observeBackPR(ctx, conn, r.ReleaseID, &m)
			if m.Status != "ready" && m.Status != "pr_absent" {
				return s.finishBackStep(ctx, r, m, now)
			}
		}
		if r.BackMergePolicy != nil {
			checker, ok := conn.(backMergePolicyChecker)
			if !ok || checker.CheckBackMergePolicy(ctx, *r.BackMergePolicy) != nil {
				m.Status = "policy_unavailable"
				return s.finishBackStep(ctx, r, m, now)
			}
		}
		login, blocked := actions.BackMergeActor(ctx)
		if blocked != "" || login == "" {
			if !actorBlocked(blocked) {
				blocked = "actor_unknown"
			}
			m.Status = blocked
			m.RetryBy, m.PendingRetryBy = m.PendingRetryBy, ""
			return s.finishBackStep(ctx, r, m, now)
		}
		m.DispatchActor, m.RetryBy, m.PendingRetryBy = login, m.PendingRetryBy, ""
		m.Actor, m.TriggeringActor, m.ReportSkipped = "", "", false
		m.MergeSHA = ""
		m.Connector = conn.Name()
		m.Pending = true
		m.Attempt++
		m.Absent, m.Polls, m.ReadErrors = 0, 0, 0
		m.Outcome = ""
		m.Purpose = "prepare"
		m.RunID = 0
		m.RunURL = ""
		m.JobURL = ""
		if m.PRNumber > 0 {
			m.Purpose = "merge"
			m.Status = "merging"
		} else {
			m.Status = "queued"
		}
		m.Reason, m.NextAction = backStages[m.Status][0], backStages[m.Status][1]
		m.RetryAt = now + 15
		reserved, err := s.storeBackGate(ctx, r, m, false)
		if err != nil {
			return err
		}
		r = reserved
		m = *reserved.BackMerge
		run, err := actions.DispatchBackMerge(ctx, r.ReleaseID, m)
		if err != nil || run <= 0 {
			m.Status = "unavailable"
		} else {
			m.RunID = run
			m.RunURL = fmt.Sprintf("https://github.com/%s/actions/runs/%d", m.Repo, run)
		}
	} else {
		observed, err := actions.ObserveBackMerge(ctx, m)
		if err != nil {
			m.Status = "unavailable"
			// A lost dispatch response may still have started a workflow. Search by
			// the durable run-name first, then allow a serialized idempotent retry.
			if m.RunID == 0 && errors.Is(err, port.ErrBackMergeRunAbsent) {
				m.Absent++
				// Polling updates the gate timestamp. Measure the grace period
				// from the durable dispatch reservation instead.
				requested := r.BackMerge.Updated
				if n := len(r.BackMergeRuns); n > 0 {
					last := r.BackMergeRuns[n-1]
					if last.Attempt == m.Attempt && last.Requested > 0 {
						requested = last.Requested
					}
				}
				if m.Absent >= 4 && now-requested >= 60 {
					m.Pending = false
					m.Status = "dispatch_absent"
				}
			} else {
				m.Absent = 0
			}
		} else {
			observed.ObserveAfter = m.ObserveAfter // Only the coordinator sets the manual cooldown.
			m = observed
			m.Absent = 0
			if !m.Pending && m.Status == "verifying" && m.PRNumber > 0 && delivery.ValidCommitRevision(m.MergeSHA) {
				m.Pending = true
			}
			if m.Status == "merged" || m.Status == "contained" {
				m.Outcome = m.Status
				// Retain the merge result across a restart during independent readback.
				checking := m
				checking.Status = "verifying"
				checking.Reason, checking.NextAction = backStages["verifying"][0], backStages["verifying"][1]
				checking.RetryAt = now + 15
				checking.Pending = true
				r, err = s.storeBackGate(ctx, r, checking, false)
				if err != nil {
					return err
				}
				if backConfirmed(ctx, conn, m) {
					m.Status = "merged"
				} else {
					m.Status = "verifying"
					m.Pending = true
				}
			}
		}
	}
	return s.finishBackStep(ctx, r, m, now)
}

func (s *Service) finishBackStep(ctx context.Context, r delivery.Release, m delivery.BackMergeMilestone, now int64) error {
	info, known := backStages[m.Status]
	if !known {
		m.Status = "run_failed"
		info = backStages[m.Status]
	}
	m.Reason, m.NextAction = info[0], info[1]
	if m.ReportSkipped && (m.Status == "run_failed" || actorBlocked(m.Status) && m.Status != "report_skipped") {
		m.Reason += " · report 연쇄 스킵"
	}
	if actorBlocked(m.Status) {
		m.RetryAt = 0
		_, err := s.storeBackGate(ctx, r, m, false)
		return err
	}
	if m.PRNumber > 0 && !m.Pending && m.Status != "merged" && m.Status != "run_failed" && m.Status != "dispatch_absent" {
		m.NextAction += " · NERV 자동 재조회"
	}
	m.RetryAt = now + 15
	if m.Status == "run_failed" || m.Status == "dispatch_absent" {
		m.Failures++
		m.RetryAt = now + 300
	} else if !m.Pending && m.Status != "unavailable" && m.Status != "ci_unknown" {
		m.Failures = 0
	}
	if m.Status == "ci_unknown" || m.Status == "unavailable" || m.Status == "verifying" {
		m.ReadErrors++
	} else {
		m.ReadErrors = 0
	}
	waiting := m.Pending || m.Status == "waiting" || m.Status == "pending" ||
		(m.PRNumber > 0 && m.Status != "merged" && m.Status != "ready" && m.Status != "run_failed" && m.Status != "dispatch_absent")
	if waiting || m.ReadErrors > 0 {
		if m.Status == r.BackMerge.Status && m.RunID == r.BackMerge.RunID {
			m.Polls = min(m.Polls+1, 2)
		} else {
			m.Polls = 0
		}
		m.RetryAt = now + (15 << m.Polls)
	} else {
		m.Polls = 0
	}
	if m.Status == "merged" {
		m.RetryAt = 0
	} else if m.ObserveAfter != r.BackMerge.ObserveAfter && (m.Status == "ready" || m.Status == "pending") {
		// Repeated checks must not postpone a due scheduler dispatch.
		m.RetryAt = min(m.RetryAt, r.BackMerge.RetryAt)
	}
	if now-m.Started >= 1800 && m.Status != "merged" {
		m.Reason = "장기 대기 · " + m.Reason
	}
	exception := m.Status == "conflict" || m.Status == "binding_error" || m.Status == "candidate_missing" || m.Status == "closed" || (m.ReadErrors >= 4 || m.Failures >= 4) && m.Status != "running" && m.Status != "queued" && m.Status != "merging"
	if exception {
		m.RetryAt = now + 900
	}
	updated, err := s.storeBackGate(ctx, r, m, exception)
	if err != nil {
		return err
	}
	if exception {
		return s.backException(ctx, updated)
	}
	if m.Status == "merged" {
		if updated.BackMergeCaseID != "" {
			_ = s.saveBackMerge(ctx, caseflow.BackMergeProgress{CaseID: updated.BackMergeCaseID, ReleaseID: r.ReleaseID, Status: "merged", PRNumber: m.PRNumber, PRURL: m.PRURL, MergeSHA: m.MergeSHA, HeadSHA: m.HeadSHA, BaseSHA: m.BaseSHA})
		}
		return s.finishReleased(ctx, updated)
	}
	return nil
}

func (s *Service) backException(ctx context.Context, r delivery.Release) error {
	m, id := r.BackMerge, r.BackMergeCaseID
	seat, hasSeat := s.resolveReleaseConflictSeat(ctx, r)
	events, err := s.store.ReadCase(ctx, id, 0)
	if err != nil {
		return err
	}
	var c *caseflow.Case
	if len(events) != 0 {
		c, err = s.LoadCase(ctx, id)
		if err != nil {
			return err
		}
	} else {
		c, err = s.OpenCaseWithOptions(ctx, OpenCaseOptions{ID: id, Zone: r.Zone, WorkspaceID: r.WorkspaceID, AssignedSeat: seat.SeatID, coordinatorOnly: true, ExternalRef: "back-merge:" + r.ReleaseID, Goal: "[역병합 예외] " + r.ReleaseID + " " + m.Reason, MaxMinutes: 45, MaxCostUSD: 5})
		if err != nil {
			return err
		}
	}
	if c.Zone != r.Zone || c.WorkspaceID != r.WorkspaceID || c.ExternalRef != "back-merge:"+r.ReleaseID {
		return errors.New("back-merge exception binding mismatch")
	}
	p := caseflow.BackMergeProgress{CaseID: id, ReleaseID: r.ReleaseID, Status: "blocked", Reason: m.Reason, NextAction: m.NextAction, PRNumber: m.PRNumber, PRURL: m.PRURL, HeadSHA: m.HeadSHA, BaseSHA: m.BaseSHA}
	resolver := s.getAutoMergeConflictResolver()
	if m.Status != "conflict" || !hasSeat || resolver == nil {
		return s.saveBackMerge(ctx, p)
	}
	if c.BackMerge != nil && c.BackMerge.Status == "resolving" && c.BackMerge.HeadSHA == m.HeadSHA && c.BackMerge.BaseSHA == m.BaseSHA {
		return nil
	}
	p.Status = "resolving"
	if err = s.saveBackMerge(ctx, p); err != nil {
		return err
	}
	cr := resolver(ctx, r.ReleaseID, delivery.ReleasePRStatus{Kind: delivery.ReleasePRKindBackMerge, CaseID: id, ReleaseID: r.ReleaseID, Connector: m.Connector, Repo: m.Repo, Number: m.PRNumber, URL: m.PRURL, HeadBranch: m.Branch, BaseBranch: m.Base(), HeadSHA: m.HeadSHA, State: "open"})
	if cr.Status != ConflictResolveDelegated {
		p.Status = "blocked"
		return s.saveBackMerge(ctx, p)
	}
	return nil
}

// Authenticated events are wakeups only. Never accept a verdict from a webhook.
func (s *Service) wakeBackMerge(ctx context.Context, name, event string, body []byte) {
	type pull struct {
		Number int
		Merged bool
		Head   struct{ SHA, Ref string }
		Base   struct{ Ref string }
	}
	var payload struct {
		Action     string
		Repository struct {
			FullName string `json:"full_name"`
		}
		PR  pull `json:"pull_request"`
		Run struct {
			ID   int64
			Path string
			SHA  string `json:"head_sha"`
			PRs  []pull `json:"pull_requests"`
		} `json:"workflow_run"`
	}
	if event != "workflow_run" && event != "pull_request_review" && event != "pull_request" {
		return
	}
	if json.Unmarshal(body, &payload) != nil || payload.Repository.FullName == "" {
		return
	}
	rels, err := s.ListReleases(ctx, zone.Secure)
	if err != nil {
		return
	}
	for _, r := range rels {
		m := r.BackMerge
		if m == nil || r.State != delivery.ReleaseBackMerging || !gateMatches(r, *m) || m.Connector != name || m.Repo != payload.Repository.FullName {
			continue
		}
		bound := func(p pull) bool {
			return m.PRNumber > 0 && p.Number == m.PRNumber && p.Base.Ref == m.Base() && (p.Head.Ref == "" || p.Head.Ref == m.Branch)
		}
		match := func(p pull) bool {
			return bound(p) && p.Head.SHA != "" && p.Head.SHA == m.HeadSHA
		}
		wake := false
		switch event {
		case "workflow_run":
			if payload.Action != "completed" {
				continue
			}
			if payload.Run.Path == ".github/workflows/"+m.ActionFile() {
				wake = m.Pending && m.RunID > 0 && payload.Run.ID == m.RunID
			}
			if payload.Run.Path == ".github/workflows/"+m.CIFile() && delivery.ValidCommitRevision(payload.Run.SHA) {
				for _, p := range payload.Run.PRs {
					// The payload is only a wake hint. Re-read the bound PR even
					// when the release branch moved since our last observation.
					if bound(p) && p.Head.SHA == payload.Run.SHA {
						wake = true
					}
				}
			}
		case "pull_request_review":
			wake = match(payload.PR)
		case "pull_request":
			wake = bound(payload.PR) && (payload.Action == "synchronize" || payload.Action == "closed" && payload.PR.Merged)
		}
		if wake && !((m.Status == "run_failed" || m.Status == "dispatch_absent") && m.RetryAt > time.Now().Unix()) {
			_ = s.stepBackMerge(ctx, r, true)
		}
	}
}

// A deployment node can monitor Actions without a local investigation agent.
func (s *Service) HasBackMergeActions() bool {
	for _, c := range s.connectorsSnapshot() {
		if _, ok := c.(port.BackMergeActions); ok && c.Zone() == zone.Secure && c.Provider() == "github" {
			return true
		}
	}
	return false
}
