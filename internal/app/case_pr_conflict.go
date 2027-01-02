package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// ResolveCasePRConflictResult reports the outcome of a coordinator-driven PR conflict resolution.
type ResolveCasePRConflictResult struct {
	CaseID          string   `json:"case_id"`
	Status          string   `json:"status"` // "auto_merged" | "needs_agent" | "delegated"
	Repo            string   `json:"repo,omitempty"`
	PRNumber        int      `json:"pr_number,omitempty"`
	PRURL           string   `json:"pr_url,omitempty"`
	HeadBranch      string   `json:"head_branch"`
	BaseBranch      string   `json:"base_branch"`
	HeadSHA         string   `json:"head_sha,omitempty"`
	BaseSHA         string   `json:"base_sha,omitempty"`
	Pushed          bool     `json:"pushed"`
	ConflictedFiles []string `json:"conflicted_files,omitempty"`
	SolvePrompt     string   `json:"-"`
	SeatID          string   `json:"seat_id,omitempty"`
	RequestID       string   `json:"request_id,omitempty"`
	Queued          bool     `json:"queued,omitempty"`
	QueuePosition   int      `json:"queue_position,omitempty"`
	Message         string   `json:"message,omitempty"`
}

// ResolveCasePRConflict fetches the latest remote base branch and the case's PR branch outside
// the sandbox, attempts a clean git merge, and pushes immediately when no conflicts occur.
// If real merge conflicts exist, it returns Status="needs_agent" with ConflictedFiles and a
// targeted SolvePrompt so the caller can dispatch autonomous conflict resolution to the seat.
func (s *Service) ResolveCasePRConflict(ctx context.Context, caseID string) (ResolveCasePRConflictResult, error) {
	return s.resolveCasePRConflict(ctx, caseID, "", nil)
}

// ResolveIncludedPRConflict prevents a release retry from pushing to a different case PR.
func (s *Service) ResolveIncludedPRConflict(ctx context.Context, releaseID string, pr delivery.ReleasePRStatus) (ResolveCasePRConflictResult, error) {
	return s.resolveCasePRConflict(ctx, pr.CaseID, releaseID, &pr)
}

func (s *Service) resolveCasePRConflict(ctx context.Context, caseID, releaseID string, selected *delivery.ReleasePRStatus) (ResolveCasePRConflictResult, error) {
	caseID = strings.TrimSpace(caseID)
	if caseID == "" {
		return ResolveCasePRConflictResult{}, errors.New("case_id is required")
	}
	c, err := s.LoadCase(ctx, caseID)
	if err != nil {
		return ResolveCasePRConflictResult{}, err
	}
	if err := s.checkZoneAllowedByTier(c.Zone); err != nil {
		return ResolveCasePRConflictResult{}, err
	}
	if c.Zone != zone.Secure {
		return ResolveCasePRConflictResult{}, errors.New("PR 충돌 자동 해결은 secure 구역 케이스에서만 지원됩니다")
	}
	syncer, ok := s.cells.(port.RemoteBranchSyncer)
	if !ok {
		return ResolveCasePRConflictResult{}, errors.New("현재 Git 작업트리 공급자가 원격 브랜치 동기화/충돌 해소를 지원하지 않습니다")
	}

	seat, hasSeat := s.resolveCaseConflictSeat(ctx, c)
	repoID := ""
	seatID := strings.TrimSpace(c.AssignedSeat)
	if hasSeat {
		repoID = seat.RepoID
		seatID = seat.SeatID
	}

	if selected != nil && !slices.ContainsFunc(c.PullRequests, func(pr caseflow.CasePullRequest) bool {
		return pr.Number == selected.Number && strings.EqualFold(pr.Repo, selected.Repo) && (selected.Connector == "" || selected.Connector == pr.Connector)
	}) {
		return ResolveCasePRConflictResult{}, errors.New("충돌 해소 대상 PR이 변경되었습니다. 다시 조회하세요")
	}
	latestPR, err := s.confirmConflictPR(ctx, c, repoID)
	if err != nil {
		return ResolveCasePRConflictResult{}, err
	}
	unlock, err := s.lockBranches(ctx, branchKey(latestPR.Repo, latestPR.HeadBranch))
	if err != nil {
		return ResolveCasePRConflictResult{}, err
	}
	defer unlock()
	c, err = s.LoadCase(ctx, caseID)
	if err != nil {
		return ResolveCasePRConflictResult{}, err
	}
	fresh, err := s.confirmConflictPR(ctx, c, repoID)
	if err != nil {
		return ResolveCasePRConflictResult{}, err
	}
	if fresh.Number != latestPR.Number || fresh.Connector != latestPR.Connector || fresh.Repo != latestPR.Repo || fresh.HeadBranch != latestPR.HeadBranch || fresh.BaseBranch != latestPR.BaseBranch || fresh.HeadSHA != latestPR.HeadSHA {
		return ResolveCasePRConflictResult{}, fmt.Errorf("PR #%d 대상 변경 %s -> %s. 재검증 필요", latestPR.Number, latestPR.HeadSHA, fresh.HeadSHA)
	}
	headBranch := latestPR.HeadBranch
	r, err := s.caseRelease(ctx, c)
	if err != nil {
		return ResolveCasePRConflictResult{}, err
	}
	if selected != nil && (releaseID != r.ReleaseID || selected.Number != latestPR.Number ||
		selected.Connector != "" && selected.Connector != latestPR.Connector ||
		selected.ReintegrationReason == "" && selected.HeadSHA != "" && selected.HeadSHA != latestPR.HeadSHA ||
		selected.BaseBranch != "" && selected.BaseBranch != latestPR.BaseBranch ||
		latestPR.Repo != "" && !strings.EqualFold(selected.Repo, latestPR.Repo) ||
		selected.HeadBranch != "" && selected.HeadBranch != headBranch) {
		return ResolveCasePRConflictResult{}, errors.New("충돌 해소 대상 릴리즈 또는 PR이 변경되었습니다. 다시 조회하세요")
	}
	baseBranch := r.EffectiveReleaseBranch()
	if baseBranch != "" {
		if latestPR.Number == 0 {
			return ResolveCasePRConflictResult{}, errors.New("릴리즈 충돌 해소 대상 PR을 확인할 수 없습니다")
		}
		if err := s.checkCasePRBase(ctx, c, r, &latestPR); err != nil {
			return ResolveCasePRConflictResult{}, err
		}
	} else {
		baseBranch = strings.TrimSpace(latestPR.BaseBranch)
	}
	if selected != nil && selected.ReintegrationReason != "" {
		if r.EffectiveReleaseBranch() == "" || headBranch != casePRBranchName(c.ID) || !isHexCommitSHA(latestPR.HeadSHA) {
			return ResolveCasePRConflictResult{}, errors.New("일반 케이스 릴리즈 PR 연결을 확인하세요")
		}
		// Empty conflict refs select the normal release workspace and evidence gate.
		return ResolveCasePRConflictResult{CaseID: c.ID, PRNumber: latestPR.Number, SeatID: seatID, BaseBranch: baseBranch, Status: "needs_agent", Message: "최신 후보와 PR 재통합 및 재검증", SolvePrompt: "기존 PR과 체크포인트를 보존하고 최신 후보에 재통합한 뒤 새 제출본에서 필수 검사를 모두 실행하세요. " + selected.ReintegrationReason}, nil
	}
	token := s.resolvePRPushToken(ctx, c.WorkspaceID, repoID, latestPR.Connector)

	mergeRes, err := syncer.AttemptPRBaseMerge(ctx, repoID, c.ID, headBranch, baseBranch, token)
	if err != nil {
		return ResolveCasePRConflictResult{}, err
	}

	if mergeRes.AutoMerged {
		prLabel := fmt.Sprintf("%s (%s ← %s)", c.ID, headBranch, baseBranch)
		if latestPR.Number > 0 {
			prLabel = fmt.Sprintf("PR #%d (%s ← %s)", latestPR.Number, headBranch, baseBranch)
		}
		headline := fmt.Sprintf("%s 충돌 없이 자동 머지 및 푸시 완료", prLabel)
		_ = s.RecordCaseAgentOutput(c.Zone, CaseAgentOutputEntry{
			RunID:          fmt.Sprintf("%s-conflict-auto-%x", c.ID, time.Now().UTC().UnixNano()),
			CaseID:         c.ID,
			TaskID:         "case_solve",
			SeatID:         seatID,
			SessionID:      c.AssignedSession,
			Delegate:       "nerv",
			Zone:           c.Zone,
			Mode:           "execute",
			Status:         "completed",
			RequestSummary: "PR 병합 충돌 자동 해결",
			Headline:       headline,
			Excerpt:        fmt.Sprintf("%s\n최신 origin/%s (%s)를 자동 병합해 %s 커밋 %s로 원격 푸시했습니다.", headline, baseBranch, shortSHA(mergeRes.BaseSHA), headBranch, shortSHA(mergeRes.HeadSHA)),
		})
		return ResolveCasePRConflictResult{
			CaseID:     c.ID,
			Status:     "auto_merged",
			Repo:       latestPR.Repo,
			PRNumber:   latestPR.Number,
			PRURL:      latestPR.URL,
			HeadBranch: headBranch,
			BaseBranch: baseBranch,
			HeadSHA:    mergeRes.HeadSHA,
			BaseSHA:    mergeRes.BaseSHA,
			Pushed:     mergeRes.Pushed,
			SeatID:     seatID,
			Message:    headline,
		}, nil
	}

	prompt := buildPRConflictSolvePrompt(c, latestPR, headBranch, baseBranch, mergeRes.BaseSHA, mergeRes.ConflictedFiles)
	msg := fmt.Sprintf("충돌 파일 %d건 감지 (%s) — 담당 에이전트에게 자동 해결을 위임합니다", len(mergeRes.ConflictedFiles), strings.Join(mergeRes.ConflictedFiles, ", "))
	return ResolveCasePRConflictResult{
		CaseID:          c.ID,
		Status:          "needs_agent",
		Repo:            latestPR.Repo,
		PRNumber:        latestPR.Number,
		PRURL:           latestPR.URL,
		HeadBranch:      headBranch,
		BaseBranch:      baseBranch,
		HeadSHA:         mergeRes.HeadSHA,
		BaseSHA:         mergeRes.BaseSHA,
		Pushed:          false,
		ConflictedFiles: mergeRes.ConflictedFiles,
		SolvePrompt:     prompt,
		SeatID:          seatID,
		Message:         msg,
	}, nil
}

func (s *Service) resolveCaseConflictSeat(ctx context.Context, c *caseflow.Case) (archetype.Seat, bool) {
	seats, err := s.caseSeats(ctx, c)
	if err != nil || len(seats) == 0 {
		return archetype.Seat{}, false
	}
	if id := strings.TrimSpace(c.AssignedSeat); id != "" {
		if st, ok := seats[id]; ok {
			return st, true
		}
	}
	keys := make([]string, 0, len(seats))
	for k := range seats {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		if seats[k].Zone == c.Zone {
			return seats[k], true
		}
	}
	return archetype.Seat{}, false
}

func (s *Service) resolvePRPushToken(ctx context.Context, workspaceID, repoID, connectorName string) string {
	if name := strings.TrimSpace(connectorName); name != "" {
		if conn := s.connectorsSnapshot()[name]; conn != nil {
			if prCreator, ok := conn.(port.PullRequestCreator); ok {
				return prCreator.PushAuthToken()
			}
		}
	}
	if _, prCreator, ok := s.findPRConnectorForRepo(ctx, workspaceID, repoID); ok {
		return prCreator.PushAuthToken()
	}
	return ""
}

func buildPRConflictSolvePrompt(c *caseflow.Case, pr caseflow.CasePullRequest, headBranch, baseBranch, baseSHA string, conflictedFiles []string) string {
	var b strings.Builder
	prRef := headBranch
	if pr.Number > 0 {
		prRef = fmt.Sprintf("PR #%d (%s)", pr.Number, headBranch)
	}
	fmt.Fprintf(&b, "[PR 병합 충돌 자동 해결 지시]\n")
	fmt.Fprintf(&b, "%s 브랜치에 최신 `origin/%s` (%s)를 병합하던 중 아래 파일에서 병합 충돌이 발생했습니다.\n", prRef, baseBranch, shortSHA(baseSHA))
	fmt.Fprintf(&b, "현재 열려 있는 작업트리는 이미 `origin/%s` 위에 `origin/%s`가 병합 시도된 상태이며, 충돌 파일에는 표준 Git 충돌 마커(`<<<<<<<`, `=======`, `>>>>>>>`)가 표시되어 있습니다.\n\n", headBranch, baseBranch)
	fmt.Fprintf(&b, "충돌 파일 목록 (%d건):\n", len(conflictedFiles))
	for _, f := range conflictedFiles {
		fmt.Fprintf(&b, "- `%s`\n", f)
	}
	fmt.Fprintf(&b, "\n수행 절차:\n")
	fmt.Fprintf(&b, "1. `get_assignment`로 현재 작업트리 경로(`workdir`·`worktree`)를 확인하고, 위 충돌 파일들의 `<<<<<<<` / `=======` / `>>>>>>>` 마커를 모두 해소하세요.\n")
	fmt.Fprintf(&b, "2. 선행 머지된 `origin/%s`의 변경 사항과 본 케이스(`%s`)의 변경 의도를 모두 보존하도록 정리하세요.\n", baseBranch, c.ID)
	fmt.Fprintf(&b, "3. 관련 빌드·테스트 및 `git diff --check`로 충돌 마커 잔존 여부를 검증하세요.\n")
	fmt.Fprintf(&b, "4. 검증이 끝나면 그대로 완료 보고하세요. NERV 하네스가 병합 커밋을 생성하고 `%s` 브랜치로 자동 푸시해 PR을 갱신합니다.\n", headBranch)
	return b.String()
}

func (s *Service) acquireConflictCaseWorkspace(ctx context.Context, c *caseflow.Case, seat archetype.Seat, session, step, headBranch, baseBranch string) (port.Cell, func(), caseCheckpoint, error) {
	k := caseCheckpoint{Step: step, Seat: seat.SeatID, Session: session, Repo: seat.RepoID, Branch: baseBranch}
	syncer, ok := s.cells.(port.RemoteBranchSyncer)
	if !ok {
		return port.Cell{}, nil, k, errors.New("cell provider does not support conflict resolution worktrees")
	}
	var connectorName string
	if c.BackMerge == nil {
		pr, err := s.confirmConflictPR(ctx, c, seat.RepoID)
		if err != nil {
			return port.Cell{}, nil, k, err
		}
		if pr.HeadBranch != headBranch || pr.BaseBranch != baseBranch {
			return port.Cell{}, nil, k, errors.New("conflict PR changed")
		}
		connectorName = pr.Connector
	}
	token := s.resolvePRPushToken(ctx, c.WorkspaceID, seat.RepoID, connectorName)
	prepare := syncer.PrepareConflictWorkCell
	if c.BackMerge != nil {
		provider, ok := s.cells.(port.ReleaseConflictProvider)
		if !ok {
			return port.Cell{}, nil, k, errors.New("release conflict worktree unavailable")
		}
		rels, e := s.ListReleases(ctx, c.Zone)
		if e != nil {
			return port.Cell{}, nil, k, e
		}
		r := rels[c.BackMerge.ReleaseID]
		if r.BackMergeCaseID != c.ID || r.WorkspaceID != c.WorkspaceID || r.TargetRepoID != seat.RepoID || r.EffectiveReleaseBranch() != headBranch || r.EffectiveBaseBranch() != baseBranch {
			return port.Cell{}, nil, k, errors.New("release conflict binding changed")
		}
		ctx = port.WithReleaseBranch(ctx, r, seat.RepoID)
		prepare = provider.PrepareReleaseConflict
	}
	cell, _, err := prepare(ctx, seat.RepoID, c.ID, step, headBranch, baseBranch, token)
	if err != nil {
		return port.Cell{}, nil, k, err
	}
	release := func() {
		cleanupCtx := context.WithoutCancel(ctx)
		if p, ok := s.cells.(interface {
			ReleaseCaseWorktree(context.Context, port.Cell) error
		}); ok && cell.RepoBacked {
			if err := p.ReleaseCaseWorktree(cleanupCtx, cell); err != nil {
				log.Printf("warn: release conflict worktree %s (%s): %v", cell.Branch, cell.Path, err)
			}
			return
		}
		_ = s.cells.Cleanup(cleanupCtx, cell)
	}
	return cell, release, k, nil
}

// ResolveReleaseBranchPRConflict handles conflict resolution for release-branch back-merge
// (release/v* -> main) and forward-merge (release/vX -> release/vY) PRs that are not backed
// by a regular feature Case. It first attempts a clean coordinator merge outside the sandbox;
// when real conflicts remain, it ensures a dedicated conflict-resolution Case (explicitly
// unbound from any target_release_id so it never routes into another release branch) and
// returns it ready for immediate autonomous dispatch without manual inbox approval.
func (s *Service) ResolveReleaseBranchPRConflict(
	ctx context.Context,
	releaseID string,
	pr delivery.ReleasePRStatus,
) (ResolveCasePRConflictResult, *caseflow.Case, error) {
	releaseID = strings.TrimSpace(releaseID)
	headBranch := strings.TrimSpace(pr.HeadBranch)
	baseBranch := strings.TrimSpace(pr.BaseBranch)
	if headBranch == "" || baseBranch == "" {
		return ResolveCasePRConflictResult{}, nil, errors.New("head_branch and base_branch are required for release-branch PR conflict resolution")
	}
	if err := s.checkZoneAllowedByTier(zone.Secure); err != nil {
		return ResolveCasePRConflictResult{}, nil, err
	}
	syncer, ok := s.cells.(port.RemoteBranchSyncer)
	if !ok {
		return ResolveCasePRConflictResult{}, nil, errors.New("현재 Git 작업트리 공급자가 원격 브랜치 동기화/충돌 해소를 지원하지 않습니다")
	}

	var rel delivery.Release
	if releaseID != "" {
		if rels, err := s.ListReleases(ctx, zone.Secure); err == nil {
			if found, exists := rels[releaseID]; exists {
				rel = found
			}
		}
	}
	if pr.Kind == delivery.ReleasePRKindForwardMerge {
		if err := s.checkForwardRetry(ctx, rel, headBranch, baseBranch, pr.Connector, pr.HeadSHA); err != nil {
			return ResolveCasePRConflictResult{}, nil, err
		}
	}
	repoID := strings.TrimSpace(rel.TargetRepoID)
	if pr.Kind == delivery.ReleasePRKindBackMerge {
		matchesRepo := repoID == "" || repoMatchesTarget(repoID, pr.Repo)
		if p := rel.BackMergePolicy; p != nil && p.Repo != "" {
			matchesRepo = strings.EqualFold(p.Repo, pr.Repo) && p.Connector == pr.Connector
		}
		if rel.ReleaseID == "" || !matchesRepo || rel.CheckBranchBinding(repoID) != nil ||
			headBranch != rel.EffectiveReleaseBranch() || baseBranch != rel.EffectiveBaseBranch() {
			return ResolveCasePRConflictResult{}, nil, errors.New("release PR binding changed")
		}
	}
	if pr.Kind == delivery.ReleasePRKindBackMerge && rel.BackMerge != nil {
		if rel.State != delivery.ReleaseBackMerging || pr.CaseID == "" || pr.CaseID != rel.BackMergeCaseID || pr.Number != rel.BackMerge.PRNumber || pr.HeadSHA != rel.BackMerge.HeadSHA || rel.BackMerge.Status != "conflict" {
			return ResolveCasePRConflictResult{}, nil, errors.New("stale back-merge conflict")
		}
		if _, ok := s.cells.(port.ReleaseConflictProvider); !ok {
			return ResolveCasePRConflictResult{}, nil, errors.New("release conflict provider unavailable")
		}
	}
	seat, hasSeat := s.resolveReleaseConflictSeat(ctx, rel)
	seatID := ""
	if hasSeat {
		seatID = seat.SeatID
		if repoID == "" {
			repoID = strings.TrimSpace(seat.RepoID)
		}
	}

	workKey := releaseBranchConflictCaseID(pr.Kind, pr.Number, releaseID)
	if pr.Kind == delivery.ReleasePRKindBackMerge && pr.CaseID != "" && pr.CaseID == backMergeCaseID(rel) {
		workKey = pr.CaseID
	}
	token := s.resolvePRPushToken(ctx, rel.WorkspaceID, repoID, pr.Connector)

	var mergeRes port.PRConflictMergeResult
	var err error
	if provider, ok := s.cells.(port.ReleaseConflictProvider); ok && pr.Kind == delivery.ReleasePRKindBackMerge && pr.CaseID != "" {
		if workKey != rel.BackMergeCaseID || workKey != pr.CaseID || (rel.State != delivery.ReleaseReleased && rel.State != delivery.ReleaseBackMerging) || headBranch != rel.EffectiveReleaseBranch() || baseBranch != rel.EffectiveBaseBranch() {
			return ResolveCasePRConflictResult{}, nil, errors.New("release PR binding changed")
		}
		c, e := s.LoadCase(ctx, workKey)
		if e != nil || c.BackMerge == nil || c.BackMerge.PRNumber != pr.Number {
			return ResolveCasePRConflictResult{}, nil, errors.New("missing back-merge case binding")
		}
		wc, files, e := provider.PrepareReleaseConflict(port.WithReleaseBranch(ctx, rel, repoID), repoID, workKey, "probe", headBranch, baseBranch, token)
		if e != nil {
			return ResolveCasePRConflictResult{}, nil, e
		}
		defer s.cells.Cleanup(context.WithoutCancel(ctx), wc)
		if wc.BaseSHA != pr.HeadSHA || len(files) == 0 {
			return ResolveCasePRConflictResult{Status: string(ConflictResolveRecheck), CaseID: workKey}, nil, nil
		}
		if !hasSeat || seat.RepoID != repoID || !s.CanSeatExecuteCaseAutonomously(seat) {
			return ResolveCasePRConflictResult{}, nil, errors.New("no writable release conflict seat")
		}
		mergeRes = port.PRConflictMergeResult{HeadSHA: wc.BaseSHA, BaseSHA: c.BackMerge.BaseSHA, ConflictedFiles: files}
	} else {
		mergeRes, err = syncer.AttemptPRBaseMerge(ctx, repoID, workKey, headBranch, baseBranch, token)
	}
	if err != nil {
		return ResolveCasePRConflictResult{}, nil, err
	}
	if mergeRes.AutoMerged {
		prLabel := fmt.Sprintf("PR #%d (%s ← %s)", pr.Number, headBranch, baseBranch)
		if pr.Number <= 0 {
			prLabel = fmt.Sprintf("%s ← %s", headBranch, baseBranch)
		}
		headline := fmt.Sprintf("%s 충돌 없이 자동 머지 및 푸시 완료", prLabel)
		return ResolveCasePRConflictResult{
			CaseID:     workKey,
			Status:     "auto_merged",
			Repo:       pr.Repo,
			PRNumber:   pr.Number,
			PRURL:      pr.URL,
			HeadBranch: headBranch,
			BaseBranch: baseBranch,
			HeadSHA:    mergeRes.HeadSHA,
			BaseSHA:    mergeRes.BaseSHA,
			Pushed:     mergeRes.Pushed,
			SeatID:     seatID,
			Message:    headline,
		}, nil, nil
	}

	c, err := s.ensureReleaseBranchConflictCase(ctx, rel, pr, workKey, seatID, headBranch, baseBranch)
	if err != nil {
		return ResolveCasePRConflictResult{}, nil, err
	}
	casePR := caseflow.CasePullRequest{
		Connector:  pr.Connector,
		Repo:       pr.Repo,
		Number:     pr.Number,
		URL:        pr.URL,
		HeadBranch: headBranch,
		BaseBranch: baseBranch,
		HeadSHA:    pr.HeadSHA,
		Title:      pr.Title,
	}
	prompt := buildPRConflictSolvePrompt(c, casePR, headBranch, baseBranch, mergeRes.BaseSHA, mergeRes.ConflictedFiles)
	msg := fmt.Sprintf("백머지/전파 PR #%d 충돌 파일 %d건 감지 (%s) — 에이전트 자동 해소를 시작합니다", pr.Number, len(mergeRes.ConflictedFiles), strings.Join(mergeRes.ConflictedFiles, ", "))
	return ResolveCasePRConflictResult{
		CaseID:          c.ID,
		Status:          "needs_agent",
		Repo:            pr.Repo,
		PRNumber:        pr.Number,
		PRURL:           pr.URL,
		HeadBranch:      headBranch,
		BaseBranch:      baseBranch,
		HeadSHA:         mergeRes.HeadSHA,
		BaseSHA:         mergeRes.BaseSHA,
		Pushed:          false,
		ConflictedFiles: mergeRes.ConflictedFiles,
		SolvePrompt:     prompt,
		SeatID:          seatID,
		Message:         msg,
	}, c, nil
}

// RetryReleaseBranchPRMerge re-attempts merging a release back-merge or forward-merge PR
// after its conflicts have been resolved and pushed to headBranch.
func (s *Service) RetryReleaseBranchPRMerge(ctx context.Context, pending PendingReleaseRemerge) ReleaseBackMergeResult {
	res := ReleaseBackMergeResult{
		Attempted:     true,
		ReleaseID:     strings.TrimSpace(pending.ReleaseID),
		ReleaseBranch: strings.TrimSpace(pending.HeadBranch),
		BaseBranch:    strings.TrimSpace(pending.BaseBranch),
		PRNumber:      pending.PRNumber,
	}
	var rel delivery.Release
	if res.ReleaseID != "" {
		if rels, err := s.ListReleases(ctx, zone.Secure); err == nil {
			if found, exists := rels[res.ReleaseID]; exists {
				rel = found
			}
		}
	}
	if rel.Zone == "" {
		rel.Zone = zone.Secure
	}
	if pending.Kind == RemergeKindBackMerge && rel.ReleaseID == "" {
		res.Error = "back-merge release unavailable"
		return res
	}
	if pending.Kind == RemergeKindBackMerge && rel.BackMerge != nil {
		if err := s.stepBackMerge(ctx, rel, true); err != nil {
			res.Error = err.Error()
		}
		res.SkippedReason = "actions_recheck"
		return res
	}
	if pending.Kind == RemergeKindBackMerge && (rel.BackMergeCaseID != "" || rel.BackMergePolicy != nil) {
		if rel.State != delivery.ReleaseReleased || rel.BackMergeCaseID != backMergeCaseID(rel) {
			res.Error = "release no longer eligible"
			return res
		}
		return s.runBackMerge(ctx, rel, true)
	}
	connName := strings.TrimSpace(pending.Connector)
	if connName == "" {
		connName = strings.TrimSpace(rel.Deployment.Connector)
	}
	conn, ops, ok := s.resolveGitHubOpsConnector(rel, connName, "")
	if !ok || conn == nil || ops == nil {
		res.SkippedReason = "connector_unavailable"
		return res
	}
	if pending.PRNumber <= 0 {
		if pending.Kind == RemergeKindBackMerge && rel.ReleaseID != "" {
			return s.BackMergeReleasedBranchToMain(ctx, rel)
		}
		res.SkippedReason = "pr_number_unavailable"
		return res
	}
	live, err := ops.GetPullRequestDetail(ctx, pending.PRNumber)
	if err != nil {
		res.Error = fmt.Sprintf("inspect PR #%d failed: %v", pending.PRNumber, err)
		return res
	}
	if live.BaseRef != "" && pending.BaseBranch != "" && live.BaseRef != pending.BaseBranch {
		res.Error = branchMismatch(live.BaseRef, pending.BaseBranch).Error()
		res.SkippedReason = "branch_mismatch"
		return res
	}
	res.PRURL = strings.TrimSpace(live.URL)
	if live.Merged {
		res.Merged = true
		res.SkippedReason = "already_merged"
		return res
	}
	if !strings.EqualFold(strings.TrimSpace(live.State), "open") {
		res.SkippedReason = "pr_not_open"
		return res
	}
	if pending.Kind == RemergeKindForwardMerge {
		if live.HeadRef != res.ReleaseBranch || live.BaseRef != res.BaseBranch {
			res.SkippedReason = "branch_mismatch"
			return res
		}
		if err := s.checkForwardRetry(ctx, rel, res.ReleaseBranch, res.BaseBranch, conn.Name(), live.HeadSHA); err != nil {
			res.Error = err.Error()
			res.SkippedReason = "forward_merge_blocked"
			return res
		}
	}
	if live.Mergeable != nil && !*live.Mergeable {
		res.ConflictTriggered = true
		res.SkippedReason = "conflict"
		res.Error = fmt.Sprintf("PR #%d still has merge conflicts", pending.PRNumber)
		return res
	}
	method := pending.MergeMethod
	if !method.Valid() {
		method = delivery.PRMergeMethodMerge
	}
	mRes, mErr := ops.MergePullRequest(ctx, pending.PRNumber, port.GitHubPRMergeRequest{
		MergeMethod: string(method),
		SHA:         strings.TrimSpace(live.HeadSHA),
	})
	if mErr != nil {
		if isPRConflictError(mErr) {
			res.ConflictTriggered = true
			res.SkippedReason = "conflict"
		}
		res.Error = fmt.Sprintf("merge PR #%d failed: %v", pending.PRNumber, mErr)
		return res
	}
	res.Merged = mRes.Merged
	res.MergeSHA = strings.TrimSpace(mRes.SHA)
	if !res.Merged {
		res.Error = strings.TrimSpace(mRes.Message)
	}
	return res
}

func releaseBranchConflictCaseID(kind delivery.ReleasePRKind, prNumber int, releaseID string) string {
	prefix := "CASE-BM"
	if kind == delivery.ReleasePRKindForwardMerge {
		prefix = "CASE-FM"
	}
	if prNumber > 0 {
		return fmt.Sprintf("%s-PR-%d", prefix, prNumber)
	}
	cleanRel := strings.Map(func(r rune) rune {
		if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			return r
		}
		return '-'
	}, strings.TrimSpace(releaseID))
	cleanRel = strings.Trim(cleanRel, "-")
	if cleanRel == "" {
		cleanRel = "SYNC"
	}
	return fmt.Sprintf("%s-%s", prefix, cleanRel)
}

func (s *Service) resolveReleaseConflictSeat(ctx context.Context, rel delivery.Release) (archetype.Seat, bool) {
	seats, err := s.ListSeats(ctx, zone.Secure)
	if err != nil || len(seats) == 0 {
		return archetype.Seat{}, false
	}
	if rel.BackMergeCaseID != "" {
		ws, found := s.Workspace(rel.WorkspaceID)
		for id, st := range seats {
			if !s.CanSeatExecuteCaseAutonomously(st) || st.RepoID != rel.TargetRepoID || (rel.WorkspaceID != "" && (!found || !slices.Contains(ws.Seats, id))) {
				delete(seats, id)
			}
		}
	}
	if strings.TrimSpace(rel.ProjectID) != "" {
		for _, p := range s.ListProjects(zone.Secure) {
			if p.ProjectID == rel.ProjectID {
				if planner := strings.TrimSpace(p.DefaultPlannerSeat); planner != "" {
					if st, ok := seats[planner]; ok && st.Zone == zone.Secure {
						return st, true
					}
				}
			}
		}
	}
	keys := make([]string, 0, len(seats))
	for k := range seats {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		st := seats[k]
		if st.Zone != zone.Secure {
			continue
		}
		if rel.TargetRepoID != "" && st.RepoID == rel.TargetRepoID {
			return st, true
		}
	}
	for _, k := range keys {
		if seats[k].Zone == zone.Secure {
			return seats[k], true
		}
	}
	return archetype.Seat{}, false
}

func (s *Service) ensureReleaseBranchConflictCase(
	ctx context.Context,
	rel delivery.Release,
	pr delivery.ReleasePRStatus,
	caseID, seatID, headBranch, baseBranch string,
) (*caseflow.Case, error) {
	if existing, err := s.LoadCase(ctx, caseID); err == nil && existing != nil && !existing.Aborted && existing.State != caseflow.Closed {
		return existing, nil
	}
	kindLabel := "백머지"
	if pr.Kind == delivery.ReleasePRKindForwardMerge {
		kindLabel = "선행 배포본 전파 병합"
	}
	goal := fmt.Sprintf("[자동 %s 충돌 해소] PR #%d (%s → %s)", kindLabel, pr.Number, headBranch, baseBranch)
	if pr.Number <= 0 {
		goal = fmt.Sprintf("[자동 %s 충돌 해소] %s → %s", kindLabel, headBranch, baseBranch)
	}
	// Explicitly leave TargetReleaseID empty and AutoMergeOnVerify false so this conflict-resolution
	// case is never attached to a newer release branch; post-solve auto-remerge merges PR #pr.Number directly.
	return s.OpenCaseWithOptions(ctx, OpenCaseOptions{
		ID:                caseID,
		Goal:              goal,
		Zone:              zone.Secure,
		WorkspaceID:       strings.TrimSpace(rel.WorkspaceID),
		AssignedSeat:      strings.TrimSpace(seatID),
		TargetReleaseID:   "",
		AutoMergeOnVerify: false,
		MaxMinutes:        45,
		MaxCostUSD:        5.0,
	})
}

func (s *Service) pushBackMergeResolution(ctx context.Context, c *caseflow.Case, seat archetype.Seat, cell port.Cell, step, condition string) error {
	p := c.BackMerge
	rels, err := s.ListReleases(ctx, c.Zone)
	if err != nil {
		return err
	}
	r := rels[p.ReleaseID]
	if (r.State != delivery.ReleaseReleased && r.State != delivery.ReleaseBackMerging) || r.BackMergeCaseID != c.ID || backMergeCaseID(r) != c.ID || seat.RepoID != r.TargetRepoID || r.WorkspaceID != c.WorkspaceID {
		return errors.New("release binding changed")
	}
	provider, ok := s.cells.(port.ReleaseConflictProvider)
	if !ok {
		return errors.New("release resolution push unavailable")
	}
	conn, creator, ok := s.findPRConnectorForRepo(ctx, c.WorkspaceID, seat.RepoID)
	if !ok || (r.Deployment.Connector != "" && conn.Name() != r.Deployment.Connector) {
		return errors.New("release push not permitted")
	}
	ops, ok := conn.(port.GitHubOperations)
	if !ok {
		return errors.New("release PR operations unavailable")
	}
	if stepRunner(condition) == "" {
		condition = "go-test"
	}
	if err = s.checkStepTests(ctx, c, seat, cell, step, condition); err != nil {
		return err
	}
	pr, err := ops.GetPullRequestDetail(ctx, p.PRNumber)
	if err != nil {
		return err
	}
	if pr.State != "open" || pr.HeadRef != r.EffectiveReleaseBranch() || pr.BaseRef != r.EffectiveBaseBranch() || pr.HeadSHA != p.HeadSHA || pr.BaseSHA != p.BaseSHA {
		return errors.New("release PR changed during verification")
	}
	return provider.PushReleaseResolution(port.WithReleaseBranch(ctx, r, seat.RepoID), cell, pr.HeadRef, pr.BaseRef, p.HeadSHA, p.BaseSHA, creator.PushAuthToken())
}

func (s *Service) confirmConflictPR(ctx context.Context, c *caseflow.Case, repoID string) (caseflow.CasePullRequest, error) {
	pr, err := s.selectConflictResolutionPR(ctx, c, s.collectCasePullRequests(c))
	if err != nil {
		return caseflow.CasePullRequest{}, err
	}
	remote, ok := s.cells.(port.WorkBranchPusher)
	if !ok {
		return caseflow.CasePullRequest{}, errors.New("cannot verify conflict repository")
	}
	slug, err := remote.RemoteRepoSlug(ctx, repoID)
	if err != nil || slug == "" || !strings.EqualFold(slug, pr.Repo) {
		return caseflow.CasePullRequest{}, errors.New("conflict repository mismatch")
	}
	r, err := s.caseRelease(ctx, c)
	if err != nil {
		return caseflow.CasePullRequest{}, err
	}
	if r.TargetRepoID != "" && r.TargetRepoID != repoID {
		return caseflow.CasePullRequest{}, errors.New("release repository mismatch")
	}
	expected := firstNonEmptyString(r.EffectiveReleaseBranch(), c.TargetBranch)
	if expected != "" && pr.BaseBranch != expected {
		return caseflow.CasePullRequest{}, branchMismatch(pr.BaseBranch, expected)
	}
	return pr, nil
}

func (s *Service) selectConflictResolutionPR(ctx context.Context, c *caseflow.Case, prs []caseflow.CasePullRequest) (caseflow.CasePullRequest, error) {
	expectedHead := casePRBranchName(c.ID)
	var (
		firstOpenNerv     *caseflow.CasePullRequest
		firstOpenNonNerv  *caseflow.CasePullRequest
		firstMergedNerv   *caseflow.CasePullRequest
		firstClosed       *caseflow.CasePullRequest
		firstClosedMerged bool
	)

	for i := len(prs) - 1; i >= 0; i-- {
		pr := prs[i]
		merged := false
		state := ""
		recordedHead, recordedBase := pr.HeadBranch, pr.BaseBranch

		if conn, ops, ok := s.resolveGitHubOpsConnector(delivery.Release{WorkspaceID: c.WorkspaceID, Zone: c.Zone}, pr.Connector, pr.Repo); ok && pr.Number > 0 {
			pr.Connector = conn.Name()
			var (
				detail port.GitHubPRDetail
				err    error
			)
			if reader, ok := ops.(interface {
				GetLivePullRequestSummary(context.Context, int) (port.GitHubPRDetail, error)
			}); ok {
				detail, err = reader.GetLivePullRequestSummary(ctx, pr.Number)
			} else if summaryOps, hasSummary := ops.(interface {
				GetPullRequestSummary(ctx context.Context, number int) (port.GitHubPRDetail, error)
			}); hasSummary {
				detail, err = summaryOps.GetPullRequestSummary(ctx, pr.Number)
			} else {
				detail, err = ops.GetPullRequestDetail(ctx, pr.Number)
			}
			if err != nil {
				return caseflow.CasePullRequest{}, err
			}
			if detail.HeadRef != "" && pr.HeadBranch != "" && detail.HeadRef != pr.HeadBranch {
				return caseflow.CasePullRequest{}, fmt.Errorf("PR #%d head branch changed", pr.Number)
			}
			merged = detail.Merged
			state = strings.ToLower(strings.TrimSpace(detail.State))
			if !merged && state != "merged" && state != "closed" {
				if !ops.AllowsPublicPush() || state != "open" || detail.Number != pr.Number || detail.HeadRef == "" || detail.BaseRef == "" || pr.Repo == "" || detail.Draft {
					return caseflow.CasePullRequest{}, fmt.Errorf("PR #%d cannot confirm open PR and branches", pr.Number)
				}
				if conn.Provider() == "github" && (detail.HeadRef == expectedHead || detail.HeadRef == expectedHead+"-retry") {
					if !strings.EqualFold(detail.HeadRepo, pr.Repo) {
						return caseflow.CasePullRequest{}, fmt.Errorf("PR #%d head repository not confirmed", pr.Number)
					}
				}
				if pr.BaseBranch != "" && detail.BaseRef != pr.BaseBranch {
					return caseflow.CasePullRequest{}, branchMismatch(detail.BaseRef, pr.BaseBranch)
				}
				if detail.HeadSHA != "" {
					pr.HeadSHA = detail.HeadSHA
				}
			}
			pr.HeadBranch = firstNonEmptyString(detail.HeadRef, pr.HeadBranch)
			pr.BaseBranch = firstNonEmptyString(detail.BaseRef, pr.BaseBranch)
			pr.URL = firstNonEmptyString(detail.URL, pr.URL)
			pr.Title = firstNonEmptyString(detail.Title, pr.Title)
		} else {
			return caseflow.CasePullRequest{}, fmt.Errorf("PR #%d 상태 조회 불가", pr.Number)
		}

		closedOrMerged := merged || state == "merged" || state == "closed"
		head := strings.TrimSpace(pr.HeadBranch)
		isNerv := head == expectedHead || (head == expectedHead+"-retry" && recordedHead == head)

		prCopy := pr
		if !closedOrMerged && isNerv {
			if firstOpenNerv != nil {
				if firstOpenNerv.BaseBranch != pr.BaseBranch {
					return caseflow.CasePullRequest{}, fmt.Errorf("branch_mismatch: multiple open case PRs target %q and %q", firstOpenNerv.BaseBranch, pr.BaseBranch)
				}
				return caseflow.CasePullRequest{}, errors.New("multiple open case PRs: conflict target ambiguous")
			}
			if recordedHead == "" || recordedBase == "" {
				return caseflow.CasePullRequest{}, errors.New("incomplete case PR link")
			}
			firstOpenNerv = &prCopy
			continue
		}
		if !closedOrMerged && !isNerv {
			if firstOpenNonNerv == nil {
				firstOpenNonNerv = &prCopy
			}
			continue
		}
		if firstClosed == nil {
			firstClosed = &prCopy
			firstClosedMerged = merged || state == "merged"
		}
		if (merged || state == "merged") && isNerv && firstMergedNerv == nil {
			firstMergedNerv = &prCopy
		}
	}

	if firstOpenNerv != nil {
		return *firstOpenNerv, nil
	}
	if firstOpenNonNerv != nil {
		baseLabel := firstNonEmptyString(firstOpenNonNerv.BaseBranch, "대상 브랜치")
		if firstMergedNerv != nil {
			return caseflow.CasePullRequest{}, fmt.Errorf(
				"%s (%s)는 이미 머지되었고, 남아 있는 %s (%s → %s)는 NERV 관리 브랜치(nerv/*)가 아니어서 자동 충돌 해결을 지원하지 않습니다 — GitHub에서 수동으로 충돌을 해결하거나 닫아 주세요",
				formatCasePRLabel(*firstMergedNerv, firstMergedNerv.HeadBranch), firstMergedNerv.HeadBranch,
				formatCasePRLabel(*firstOpenNonNerv, firstOpenNonNerv.HeadBranch), firstOpenNonNerv.HeadBranch, baseLabel,
			)
		}
		return caseflow.CasePullRequest{}, fmt.Errorf(
			"%s (%s → %s)는 NERV 관리 브랜치(nerv/*)가 아니어서 자동 충돌 해결을 지원하지 않습니다 — GitHub에서 수동으로 충돌을 해결하거나 닫아 주세요",
			formatCasePRLabel(*firstOpenNonNerv, firstOpenNonNerv.HeadBranch), firstOpenNonNerv.HeadBranch, baseLabel,
		)
	}
	if firstClosed != nil {
		if firstClosedMerged {
			return caseflow.CasePullRequest{}, fmt.Errorf(
				"%s (%s)는 이미 머지 완료된 상태라 충돌 해결이 필요하지 않습니다",
				formatCasePRLabel(*firstClosed, firstClosed.HeadBranch), firstClosed.HeadBranch,
			)
		}
		return caseflow.CasePullRequest{}, fmt.Errorf(
			"%s (%s)는 이미 닫힌(closed) 상태라 충돌 해결을 수행할 수 없습니다",
			formatCasePRLabel(*firstClosed, firstClosed.HeadBranch), firstClosed.HeadBranch,
		)
	}
	return caseflow.CasePullRequest{}, errors.New("no confirmed case PR")
}

func formatCasePRLabel(pr caseflow.CasePullRequest, fallback string) string {
	if pr.Number > 0 {
		return fmt.Sprintf("PR #%d", pr.Number)
	}
	if s := strings.TrimSpace(fallback); s != "" {
		return s
	}
	return "PR"
}
