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

	targetPR, err := s.selectConflictResolutionPR(ctx, c, collectCasePullRequests(c))
	if err != nil {
		return ResolveCasePRConflictResult{}, err
	}
	headBranch := strings.TrimSpace(targetPR.HeadBranch)
	if headBranch == "" {
		headBranch = casePRBranchName(c.ID)
	}
	baseBranch := strings.TrimSpace(targetPR.BaseBranch)
	if baseBranch == "" {
		baseBranch = s.ResolveDefaultBranchForRepo(repoID)
	}
	if !strings.HasPrefix(headBranch, "nerv/") {
		return ResolveCasePRConflictResult{}, fmt.Errorf("%s (%s → %s)는 NERV 관리 브랜치(nerv/*)가 아니어서 자동 충돌 해결을 지원하지 않습니다 — GitHub에서 수동으로 충돌을 해결하거나 닫아 주세요",
			formatCasePRLabel(targetPR, headBranch), headBranch, baseBranch)
	}

	token := s.resolvePRPushToken(ctx, c.WorkspaceID, repoID, targetPR.Connector)

	mergeRes, err := syncer.AttemptPRBaseMerge(ctx, repoID, c.ID, headBranch, baseBranch, token)
	if err != nil {
		return ResolveCasePRConflictResult{}, err
	}

	if mergeRes.AutoMerged {
		prLabel := fmt.Sprintf("%s (%s ← %s)", c.ID, headBranch, baseBranch)
		if targetPR.Number > 0 {
			prLabel = fmt.Sprintf("PR #%d (%s ← %s)", targetPR.Number, headBranch, baseBranch)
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
			Repo:       targetPR.Repo,
			PRNumber:   targetPR.Number,
			PRURL:      targetPR.URL,
			HeadBranch: headBranch,
			BaseBranch: baseBranch,
			HeadSHA:    mergeRes.HeadSHA,
			BaseSHA:    mergeRes.BaseSHA,
			Pushed:     mergeRes.Pushed,
			SeatID:     seatID,
			Message:    headline,
		}, nil
	}

	prompt := buildPRConflictSolvePrompt(c, targetPR, headBranch, baseBranch, mergeRes.BaseSHA, mergeRes.ConflictedFiles)
	msg := fmt.Sprintf("충돌 파일 %d건 감지 (%s) — 담당 에이전트에게 자동 해결을 위임합니다", len(mergeRes.ConflictedFiles), strings.Join(mergeRes.ConflictedFiles, ", "))
	return ResolveCasePRConflictResult{
		CaseID:          c.ID,
		Status:          "needs_agent",
		Repo:            targetPR.Repo,
		PRNumber:        targetPR.Number,
		PRURL:           targetPR.URL,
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

func (s *Service) selectConflictResolutionPR(ctx context.Context, _ *caseflow.Case, prs []caseflow.CasePullRequest) (caseflow.CasePullRequest, error) {
	if len(prs) == 0 {
		return caseflow.CasePullRequest{}, nil
	}

	var (
		conflictedOpenNerv *caseflow.CasePullRequest
		firstOpenNerv      *caseflow.CasePullRequest
		firstOpenNonNerv   *caseflow.CasePullRequest
		firstMergedNerv    *caseflow.CasePullRequest
		firstClosed        *caseflow.CasePullRequest
		firstClosedMerged  bool
	)

	for i := len(prs) - 1; i >= 0; i-- {
		pr := prs[i]
		liveKnown := false
		merged := false
		state := ""
		var mergeable *bool

		if ops, ok := s.resolveCasePRGitHubOps(pr.Connector, pr.Repo); ok && pr.Number > 0 {
			var (
				detail port.GitHubPRDetail
				err    error
			)
			if summaryOps, hasSummary := ops.(interface {
				GetPullRequestSummary(ctx context.Context, number int) (port.GitHubPRDetail, error)
			}); hasSummary {
				detail, err = summaryOps.GetPullRequestSummary(ctx, pr.Number)
			} else {
				detail, err = ops.GetPullRequestDetail(ctx, pr.Number)
			}
			if err == nil {
				liveKnown = true
				merged = detail.Merged
				state = strings.ToLower(strings.TrimSpace(detail.State))
				mergeable = detail.Mergeable
				pr.HeadBranch = firstNonEmptyString(detail.HeadRef, pr.HeadBranch)
				pr.BaseBranch = firstNonEmptyString(detail.BaseRef, pr.BaseBranch)
				pr.URL = firstNonEmptyString(detail.URL, pr.URL)
				pr.Title = firstNonEmptyString(detail.Title, pr.Title)
			}
		}

		closedOrMerged := liveKnown && (merged || state == "merged" || state == "closed")
		head := strings.TrimSpace(pr.HeadBranch)
		isNerv := head == "" || strings.HasPrefix(head, "nerv/")

		prCopy := pr
		if !closedOrMerged && isNerv {
			if conflictedOpenNerv == nil && mergeable != nil && !*mergeable {
				conflictedOpenNerv = &prCopy
			}
			if firstOpenNerv == nil {
				firstOpenNerv = &prCopy
			}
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

	if conflictedOpenNerv != nil {
		return *conflictedOpenNerv, nil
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
	return prs[len(prs)-1], nil
}

func (s *Service) resolveCasePRGitHubOps(connectorName, repo string) (port.GitHubOperations, bool) {
	conns := s.connectorsSnapshot()
	if name := strings.TrimSpace(connectorName); name != "" {
		if conn := conns[name]; conn != nil {
			if ops, ok := conn.(port.GitHubOperations); ok {
				return ops, true
			}
		}
	}
	repo = strings.TrimSpace(repo)
	if repo != "" {
		names := make([]string, 0, len(conns))
		for name := range conns {
			names = append(names, name)
		}
		slices.Sort(names)
		for _, name := range names {
			conn := conns[name]
			if conn == nil || !strings.EqualFold(strings.TrimSpace(conn.Target()), repo) {
				continue
			}
			if ops, ok := conn.(port.GitHubOperations); ok {
				return ops, true
			}
		}
	}
	return nil, false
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
	connectorName := matchCasePRConnector(collectCasePullRequests(c), headBranch, baseBranch)
	token := s.resolvePRPushToken(ctx, c.WorkspaceID, seat.RepoID, connectorName)
	cell, _, err := syncer.PrepareConflictWorkCell(ctx, seat.RepoID, c.ID, step, headBranch, baseBranch, token)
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

func matchCasePRConnector(prs []caseflow.CasePullRequest, headBranch, baseBranch string) string {
	headBranch = strings.TrimSpace(headBranch)
	baseBranch = strings.TrimSpace(baseBranch)
	var headMatch, fallback string
	for i := len(prs) - 1; i >= 0; i-- {
		conn := strings.TrimSpace(prs[i].Connector)
		if conn == "" {
			continue
		}
		if fallback == "" {
			fallback = conn
		}
		if headBranch != "" && strings.EqualFold(strings.TrimSpace(prs[i].HeadBranch), headBranch) {
			if baseBranch != "" && strings.EqualFold(strings.TrimSpace(prs[i].BaseBranch), baseBranch) {
				return conn
			}
			if headMatch == "" {
				headMatch = conn
			}
		}
	}
	if headMatch != "" {
		return headMatch
	}
	return fallback
}
