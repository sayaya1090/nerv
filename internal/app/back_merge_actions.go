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

// Only old plans may use the historical Actions contract. Keep a configured
// gate even when its connector is unavailable, and recheck before dispatch.
func (s *Service) useBackMergeActions(r delivery.Release) bool {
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

func backBinding(r delivery.Release, m delivery.BackMergeMilestone) bool {
	p := m.ActionPolicy()
	if p.Validate() != nil || p.Repo != m.Repo || p.BaseBranch != r.EffectiveBaseBranch() ||
		!repoMatchesTarget(r.TargetRepoID, p.Repo) || r.EffectiveReleaseBranch() != m.Branch ||
		m.Candidate != r.Deployment.CandidateSHA || backMergeCaseID(r) == "" {
		return false
	}
	if r.Policy == nil {
		return p == delivery.LegacyBackMergePolicy(m.Connector)
	}
	return r.Policy.Repo == p.Repo && r.Policy.BackMerge != nil && *r.Policy.BackMerge == p && m.BaseBranch != "" && m.Connector == r.Deployment.Connector
}

func newBackMerge(r delivery.Release) *delivery.BackMergeMilestone {
	p := delivery.LegacyBackMergePolicy(r.Deployment.Connector)
	if r.Policy != nil {
		if r.Policy.BackMerge == nil {
			return nil
		}
		p = *r.Policy.BackMerge
	}
	var id [16]byte
	rand.Read(id[:])
	now := time.Now().Unix()
	return &delivery.BackMergeMilestone{ID: "back-merge", Intent: hex.EncodeToString(id[:]), Connector: p.Connector, Repo: p.Repo, BaseBranch: p.BaseBranch, Workflow: p.Workflow, CIWorkflow: p.CIWorkflow, Branch: r.EffectiveReleaseBranch(), Candidate: r.Deployment.CandidateSHA, Started: now, Updated: now, Status: "pending", Reason: "운영 배포 완료 · PR 생성 또는 재사용 대기", NextAction: "Actions 실행 예정"}
}

var backStages = map[string][2]string{
	"ready":             {"검사·승인 충족", "현재 head와 base에 고정해 병합 실행 예정"},
	"merging":           {"병합 실행 중", "필수 검사·승인·후보 및 최신 SHA 재확인"},
	"queued":            {"Actions 실행 대기", "러너 및 환경 승인 확인"},
	"running":           {"PR 생성·재사용 및 병합 조건 검사 중", "작업 로그 확인"},
	"checking":          {"충돌 검사 진행 중", "GitHub 판정 후 재확인"},
	"ci_running":        {"필수 CI 진행 중", "현재 head 검사 완료 대기"},
	"ci_missing":        {"현재 head의 PR CI 실행 미확인", "토큰의 PR 이벤트 발생 여부와 CI 워크플로 확인"},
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
		if r.State != delivery.ReleaseBackMerging || r.BackMerge == nil || *r.BackMerge != *old.BackMerge || r.BackMergeCaseID != old.BackMergeCaseID || r.Deployment.CandidateSHA != m.Candidate || r.EffectiveReleaseBranch() != m.Branch || r.Zone != zone.Secure || r.WorkspaceID != old.WorkspaceID || r.TargetRepoID != old.TargetRepoID || !backBinding(r, m) {
			return old, port.ErrLedgerSeqConflict
		}
		m.Updated = time.Now().Unix()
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
		err = s.appendGlobalIfSeq(ctx, r.Zone, snap.seqByZone[r.Zone], ledger.Event{Type: ledger.ReleaseTestUpdated, Zone: r.Zone, Actor: ledger.Actor{Kind: "system", ID: "back-merge"}, Data: raw})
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
		if e != nil || !pr.Merged || pr.Number != m.PRNumber || pr.HeadRef != m.Branch || pr.BaseRef != m.ActionPolicy().BaseBranch || pr.HeadSHA != m.HeadSHA || pr.MergeSHA != m.MergeSHA {
			return false
		}
	} else if m.Status != "contained" || m.PRNumber != 0 {
		return false
	}
	for _, sha := range []string{m.Candidate, m.MergeSHA} {
		if sha == "" {
			continue
		}
		result, e := cmp.CompareRefs(ctx, sha, m.ActionPolicy().BaseBranch)
		if e != nil || result.BehindBy != 0 || (result.Status != "identical" && result.Status != "ahead") {
			return false
		}
	}
	return true
}

func (s *Service) stepBackMerge(ctx context.Context, r delivery.Release, force bool) error {
	if r.State != delivery.ReleaseBackMerging || r.BackMerge == nil {
		return nil
	}
	m := *r.BackMerge
	if !backBinding(r, m) {
		return errors.New("back-merge policy mismatch")
	}
	now := time.Now().Unix()
	if !force && m.RetryAt > now {
		return nil
	}
	if _, busy := s.backMergeActive.LoadOrStore(m.Intent, true); busy {
		return nil
	}
	defer s.backMergeActive.Delete(m.Intent)
	// Never start another action while exception work is held. Still observe
	// an already dispatched run, including its independent base branch readback.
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
	if !ok || !capable || conn.Target() != m.Repo || conn.Provider() != "github" || conn.Zone() != zone.Secure || !ops.AllowsPublicPush() || s.enforceConnectorOutboundReadPolicy(conn, r.Zone) != nil || !delivery.ValidCommitRevision(m.Candidate) || !strings.HasPrefix(m.Branch, "release/") {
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
	} else if !m.Pending {
		m.Connector = conn.Name()
		m.Pending = true
		m.Attempt++
		m.RunID = 0
		m.RunURL = ""
		m.JobURL = ""
		if m.Status == "ready" {
			m.Status = "merging"
		} else {
			m.Status = "queued"
		}
		m.Reason, m.NextAction = backStages[m.Status][0], backStages[m.Status][1]
		m.RetryAt = now + 60
		reserved, err := s.storeBackGate(ctx, r, m, false)
		if err != nil {
			return err
		}
		r = reserved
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
			if m.RunID == 0 && m.Failures >= 3 && errors.Is(err, port.ErrBackMergeRunAbsent) {
				m.Pending = false
			}
		} else {
			m = observed
			if m.Status == "merged" || m.Status == "contained" {
				// Retain the merge result across a restart during independent readback.
				checking := m
				checking.Status = "verifying"
				checking.Reason, checking.NextAction = backStages["verifying"][0], backStages["verifying"][1]
				checking.RetryAt = now + 60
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
	info, known := backStages[m.Status]
	if !known {
		m.Status = "run_failed"
		info = backStages[m.Status]
	}
	m.Reason, m.NextAction = info[0], info[1]
	m.RetryAt = now + 60
	if !m.Pending && m.Status != "ready" {
		m.RetryAt = now + 300
	}
	switch m.Status {
	case "unavailable", "ci_unknown", "ci_missing", "run_failed", "verifying":
		m.Failures++
	case "queued", "running", "merging":
	default:
		m.Failures = 0
	}
	if now-m.Started >= 1800 && m.Status != "merged" {
		m.Reason = "장기 대기 · " + m.Reason
	}
	exception := m.Status == "conflict" || m.Status == "binding_error" || m.Status == "candidate_missing" || m.Status == "closed" || m.Failures >= 4 && m.Status != "running" && m.Status != "queued" && m.Status != "merging"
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
		issues, e := s.ListIssues(ctx, r.Zone)
		if e != nil {
			return e
		}
		return s.finishReleased(ctx, updated, issues)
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
	cr := resolver(ctx, r.ReleaseID, delivery.ReleasePRStatus{Kind: delivery.ReleasePRKindBackMerge, CaseID: id, ReleaseID: r.ReleaseID, Connector: m.Connector, Repo: m.Repo, Number: m.PRNumber, URL: m.PRURL, HeadBranch: m.Branch, BaseBranch: m.ActionPolicy().BaseBranch, HeadSHA: m.HeadSHA, State: "open"})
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
		Head   struct{ SHA string }
		Base   struct{ Ref string }
	}
	var payload struct {
		Action     string
		Repository struct {
			FullName string `json:"full_name"`
		}
		PR  pull `json:"pull_request"`
		Run struct {
			ID     int64
			Path   string
			SHA    string `json:"head_sha"`
			Branch string `json:"head_branch"`
			PRs    []pull `json:"pull_requests"`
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
		if m == nil || r.State != delivery.ReleaseBackMerging || m.Connector != name || m.Repo != payload.Repository.FullName || !backBinding(r, *m) {
			continue
		}
		policy := m.ActionPolicy()
		match := func(p pull) bool {
			return m.PRNumber > 0 && p.Number == m.PRNumber && p.Base.Ref == policy.BaseBranch && p.Head.SHA != "" && p.Head.SHA == m.HeadSHA
		}
		wake := false
		switch event {
		case "workflow_run":
			if payload.Action != "completed" {
				continue
			}
			if payload.Run.Path == ".github/workflows/"+policy.Workflow {
				wake = m.Pending && m.RunID > 0 && payload.Run.ID == m.RunID && payload.Run.Branch == policy.BaseBranch
			}
			if payload.Run.Path == ".github/workflows/"+policy.CIWorkflow && payload.Run.SHA == m.HeadSHA {
				for _, p := range payload.Run.PRs {
					if match(p) {
						wake = true
					}
				}
			}
		case "pull_request_review":
			wake = match(payload.PR)
		case "pull_request":
			wake = payload.Action == "synchronize" && payload.PR.Number == m.PRNumber && m.PRNumber > 0 && payload.PR.Base.Ref == policy.BaseBranch
		}
		if wake {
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
