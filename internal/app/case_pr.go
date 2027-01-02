package app

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// findPRConnectorForRepo returns an outbound-push, auto_pr-enabled GitHub/GitLab connector
// whose target repository slug matches the local Git origin of repoID.
func (s *Service) findPRConnectorForRepo(ctx context.Context, workspaceID, repoID string) (port.ExternalConnector, port.PullRequestCreator, bool) {
	if !s.permits(zone.Secure, workspaceID, port.RepositoryAccess, port.ConnectorAccess) {
		return nil, nil, false
	}
	pusher, ok := s.cells.(port.WorkBranchPusher)
	if !ok {
		return nil, nil, false
	}
	slug, err := pusher.RemoteRepoSlug(ctx, repoID)
	if err != nil || strings.TrimSpace(slug) == "" {
		return nil, nil, false
	}
	snap := s.connectorsSnapshot()
	if len(snap) == 0 {
		return nil, nil, false
	}
	var allowed map[string]bool
	if wsID := strings.TrimSpace(workspaceID); wsID != "" {
		ws, ok := s.Workspace(wsID)
		if !ok {
			return nil, nil, false
		}
		allowed = map[string]bool{}
		for _, entry := range s.WorkspaceConnectors(ws, zone.Secure) {
			allowed[entry.Name] = true
		}
	}
	var chosen port.ExternalConnector
	var creator port.PullRequestCreator
	for name, conn := range snap {
		if allowed != nil && !allowed[name] {
			continue
		}
		prCreator, ok := conn.(port.PullRequestCreator)
		if !ok || !prCreator.AutoPR() || !prCreator.AllowsPublicPush() {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(conn.Target()), strings.TrimSpace(slug)) {
			if chosen != nil {
				return nil, nil, false
			}
			chosen, creator = conn, prCreator
		}
	}
	return chosen, creator, chosen != nil
}

func prWorkflowPromptNote(connName, repoSlug, baseBranch, caseID string) string {
	return fmt.Sprintf(
		"[NERV 자동 PR 워크플로우 안내]\n"+
			"이 저장소(%s, 커넥터: %s)는 NERV 자동 PR 워크플로우가 활성화되어 있습니다.\n"+
			"할당된 작업트리 경로는 `get_assignment`로 확인하고, 코드 수정과 테스트 검증이 끝나면 그대로 완료 보고하세요. "+
			"NERV 하네스가 턴 종료 후 작업트리 마감·커밋·원격 브랜치(`%s`) 푸시·`%s` 대상 PR 생성까지 자동으로 처리합니다.\n"+
			"에이전트가 직접 `git push`, `gh pr create`를 실행하거나 로컬 토큰 파일에 접근하지 마세요. "+
			"PR 생성은 턴 종료 후 NERV가 수행하므로 PR 미생성은 미완료 사유가 아닙니다.",
		repoSlug, connName, casePRBranchName(caseID), baseBranch,
	)
}

func casePRBranchName(caseID string) string {
	id := strings.ToLower(strings.TrimSpace(caseID))
	id = strings.ReplaceAll(id, " ", "-")
	if id == "" {
		id = "work"
	}
	return "nerv/" + id
}

func (s *Service) deliverCasePR(ctx context.Context, c *caseflow.Case, seat archetype.Seat, sessID, taskID string, committedCell port.Cell, baseBranch, summary string, conn port.ExternalConnector, prCreator port.PullRequestCreator, checks ...*postMergeCheck) (port.CreatedPR, error) {
	return s.publishCasePR(ctx, c, seat, sessID, taskID, committedCell, baseBranch, summary, conn, prCreator, nil, checks...)
}

func (s *Service) publishCasePR(
	ctx context.Context,
	c *caseflow.Case,
	seat archetype.Seat,
	sessID string,
	taskID string,
	committedCell port.Cell,
	baseBranch string,
	summary string,
	conn port.ExternalConnector,
	prCreator port.PullRequestCreator,
	target *casePRTarget, checks ...*postMergeCheck,
) (result port.CreatedPR, deliveryErr error) {
	if !s.permits(c.Zone, c.WorkspaceID, port.RepositoryAccess, port.ConnectorAccess) {
		return port.CreatedPR{}, ErrCapabilityDenied
	}
	var check *postMergeCheck
	if len(checks) > 0 && checks[0] != nil {
		copyCheck := *checks[0]
		check = &copyCheck
	}
	if target != nil {
		latest, e := s.preflightPublication(ctx, c, seat, committedCell, baseBranch, conn)
		if e != nil {
			return port.CreatedPR{}, e
		}
		if e = target.compare(latest); e != nil {
			return port.CreatedPR{}, e
		}
	}
	var peerHead bool
	var activePeer caseflow.CasePullRequest
	var peerSeq int64
	var guard peerPushGuard
	var repairLink bool
	var reviewRelease string
	reviewed := map[string]bool{}
	mergedPeers := make(map[int]bool)
	stage := "시작 · 대상 확인"
	if s.store != nil {
		record := func(status OutputStatus) {
			msg := fmt.Sprintf("자동 PR %s · %s → %s (%s)", status, stage, baseBranch, shortSHA(committedCell.HeadSHA))
			_ = s.RecordCaseAgentOutput(c.Zone, CaseAgentOutputEntry{RunID: fmt.Sprintf("%s-pr-%x", c.ID, time.Now().UnixNano()), CaseID: c.ID, TaskID: taskID, SeatID: seat.SeatID, SessionID: sessID, Delegate: "nerv", Zone: effectiveVisibilityZone(c.Zone, seat.Zone), Mode: "auto_pr", Status: status, Headline: msg, Excerpt: msg})
		}
		record(OutputStatusIncomplete)
		defer func() {
			if deliveryErr != nil {
				record(OutputStatusFailed)
			}
		}()
	}
	pusher, ok := s.cells.(port.WorkBranchPusher)
	if !ok {
		return port.CreatedPR{}, fmt.Errorf("cell provider does not support remote branch push")
	}
	if s.store != nil {
		current, events, err := s.LoadCaseWithEvents(ctx, c.ID)
		if err != nil {
			return port.CreatedPR{}, err
		}
		if current.ApprovedDefects != c.ApprovedDefects {
			return port.CreatedPR{}, fmt.Errorf("승인 범위 변경. 완료 판정 및 PR 검증을 다시 실행하세요")
		}
		rel, e := s.caseRelease(ctx, current)
		if e != nil {
			return port.CreatedPR{}, e
		} else if rel.PRForbidden() {
			return port.CreatedPR{}, fmt.Errorf("프로젝트 정책에서 PR 생성을 금지했습니다")
		}
		if check != nil {
			if rel.ReleaseID == "" || rel.EffectiveReleaseBranch() != baseBranch || rel.WorkspaceID != current.WorkspaceID || rel.Zone != current.Zone || s.readbackHold(ctx, current, events) {
				return port.CreatedPR{}, fmt.Errorf("병합 후 검증 대상 또는 승인 상태 확인 필요")
			}
			if check.Kind != "" && (rel.Policy == nil || rel.Policy.PostMergeVerifier != check.Kind || rel.TargetRepoID != seat.RepoID || rel.ReleaseID != check.Release) {
				return port.CreatedPR{}, fmt.Errorf("병합 후 검증 정책 또는 대상 변경")
			}
			check.Release, check.Owner, check.RepoID = rel.ReleaseID, seat.SeatID, seat.RepoID
		}
		for _, pw := range CasePeerWork(events) {
			if pw.Publication != nil && pw.SHA != "" && pw.Repo == seat.RepoID {
				peerHead = true
				pub := pw.Publication
				scope, e := s.worktreeRelease(ctx, current, pw.Repo)
				if pub.Recovery.Candidate != "" {
					if e != nil || !scope.State.CanDeploy() || pub.Scope != defectReviewScope(current) || pub.Verification != "passed" || baseBranch != scope.EffectiveReleaseBranch() || conn.Name() != pub.Connector || conn.Target() != pub.Repository || !s.recoveredPeerIncluded(ctx, current, conn, pw, scope, committedCell.HeadSHA) {
						return port.CreatedPR{}, fmt.Errorf("피어 PR 게시 범위 변경. 현재 후보에서 독립 검증이 필요합니다")
					}
					mergedPeers[pub.PR] = true
					continue
				}
				if e != nil || !scope.State.CanDeploy() || scope.ReleaseID == "" || scope.ReleaseID != pub.Release || scope.EffectiveReleaseBranch() != pub.Branch ||
					pub.Branch != baseBranch || conn.Name() != pub.Connector || conn.Target() != pub.Repository {
					return port.CreatedPR{}, fmt.Errorf("피어 PR 게시 범위 변경. %s", peerMismatch)
				}
				advanced := pub.Scope != defectReviewScope(current) || scope.Deployment.CandidateSHA != pub.Candidate || pub.OpenCandidate != ""
				if advanced && pub.Scope == defectReviewScope(current) && s.mergedPeerIncluded(ctx, current, conn, pw, scope.Deployment.CandidateSHA, committedCell.HeadSHA) {
					mergedPeers[pub.PR] = true
					continue
				}
				if advanced && pub.PR <= 0 {
					return port.CreatedPR{}, fmt.Errorf("피어 PR 게시 범위 변경. %s", peerMissing)
				}
				link, e := openPeerLink(ctx, current, conn, baseBranch, pub.PR, pub)
				if e != nil {
					return port.CreatedPR{}, fmt.Errorf("피어 PR 게시 범위 변경. %w", e)
				}
				if activePeer.Number != 0 && activePeer.Number != link.Number || link.Number != 0 && (!s.peerAncestor(ctx, pw.Repo, link.HeadSHA, committedCell.HeadSHA) || pub.PR != 0 && !s.peerAncestor(ctx, pw.Repo, pub.Head, link.HeadSHA)) {
					return port.CreatedPR{}, fmt.Errorf("피어 PR 게시 범위 변경. %s", peerMismatch)
				}
				for _, saved := range current.PullRequests {
					if saved.Number == link.Number && saved.Connector == link.Connector && strings.EqualFold(saved.Repo, link.Repo) && saved.HeadSHA != link.HeadSHA {
						repairLink = true
					}
				}
				activePeer = link
				if advanced {
					events, e = s.reviewOpenIntegration(ctx, current, events, seat, conn, pw, scope, link, committedCell, &guard)
					if e != nil {
						return port.CreatedPR{}, fmt.Errorf("피어 PR 게시 범위 변경. %w", e)
					}
					reviewed[pw.ID] = true
					reviewRelease = scope.ReleaseID
				}
			}
		}
		if check != nil {
			for _, p := range CasePeerWork(events) {
				if p.Publication != nil && p.SHA != "" && !reviewed[p.ID] && s.peerNeedsReview(ctx, current, p) {
					return port.CreatedPR{}, fmt.Errorf("병합 후 검증 대상 또는 승인 상태 확인 필요")
				}
			}
		}
		if activePeer.Number != 0 {
			peerSeq = events[len(events)-1].Seq
		}
		c = current
		if baseBranch, err = s.caseBranch(ctx, current, seat.RepoID, baseBranch); err != nil {
			return port.CreatedPR{}, err
		}
		if err = s.recheckPeerRelease(ctx, current, seat.RepoID, baseBranch, committedCell); err != nil {
			return port.CreatedPR{}, err
		}
	} else if c.TargetReleaseID != "" || check != nil {
		return port.CreatedPR{}, fmt.Errorf("release ledger unavailable")
	}
	if !s.validCaseBranch(ctx, baseBranch) {
		return port.CreatedPR{}, fmt.Errorf("PR target branch not confirmed")
	}
	remoteBranch := casePRBranchName(c.ID)
	// Review and build outside the writer lock. Re-read both refs below.
	unlock, lockErr := s.lockBranches(ctx, branchKey(conn.Target(), remoteBranch))
	if lockErr != nil {
		return port.CreatedPR{}, lockErr
	}
	defer unlock()
	if _, active := s.casePRPublishing.LoadOrStore(c.ID, struct{}{}); active {
		return port.CreatedPR{}, fmt.Errorf("케이스 %s PR 발행 진행 중", c.ID)
	}
	defer s.casePRPublishing.Delete(c.ID)

	if err := ctx.Err(); err != nil {
		return port.CreatedPR{}, err
	}
	if check != nil && s.store != nil {
		for _, pr := range c.PullRequests {
			if !mergedPeers[pr.Number] && (activePeer.Number == 0 || pr.Number == activePeer.Number) && pr.Connector == conn.Name() && strings.EqualFold(pr.Repo, conn.Target()) && pr.HeadBranch == remoteBranch && pr.BaseBranch == baseBranch && pr.HeadSHA == committedCell.HeadSHA {
				events, e := s.store.ReadCase(ctx, c.ID, 0)
				if e != nil {
					return port.CreatedPR{}, e
				}
				if old := pendingPostMerge(events); old != nil && old.HeadSHA == pr.HeadSHA && old.Number == pr.Number && old.Connector == pr.Connector && old.Repo == pr.Repo && old.Check.Release == check.Release {
					if err := verifyPeerPR(ctx, conn, pr.Number, remoteBranch, baseBranch, pr.HeadSHA); err != nil {
						return port.CreatedPR{}, err
					}
					sources, _, e := s.casePRSources(ctx, c, conn)
					if e != nil {
						return port.CreatedPR{}, e
					}
					if len(sources) > 0 {
						if e = s.linkCasePRSources(ctx, c, conn, pr, sources); e != nil {
							return port.CreatedPR{}, e
						}
					}
					return port.CreatedPR{Number: pr.Number, URL: pr.URL, HeadRef: remoteBranch, BaseRef: baseBranch, Reused: true}, nil
				}
			}
		}
	}
	stage = "브랜치 푸시"
	push := pusher.PushWorkBranch
	if peerHead {
		ff, ok := s.cells.(interface {
			PushWorkBranchFF(context.Context, port.Cell, string, string) error
		})
		if !ok {
			return port.CreatedPR{}, fmt.Errorf("피어 수정 보호를 위한 fast-forward 푸시 미지원")
		}
		push = ff.PushWorkBranchFF
	}
	if check != nil && !peerHead {
		if ff, ok := s.cells.(interface {
			PushWorkBranchFF(context.Context, port.Cell, string, string) error
		}); ok {
			push = ff.PushWorkBranchFF
		}
	}
	if err := s.checkReleaseTip(ctx, c, committedCell, baseBranch); err != nil {
		return port.CreatedPR{}, err
	}
	if activePeer.Number != 0 {
		if len(reviewed) > 0 {
			latest, e := s.worktreeRelease(ctx, c, seat.RepoID)
			if e != nil || latest.ReleaseID != reviewRelease || !latest.State.CanDeploy() || latest.PRForbidden() || latest.EffectiveReleaseBranch() != baseBranch || latest.Deployment.CandidateSHA != committedCell.BaseSHA || !peerTipMatches(ctx, conn, latest) {
				return port.CreatedPR{}, fmt.Errorf("%s", peerChanged)
			}
		}
		if err := verifyPeerPR(ctx, conn, activePeer.Number, remoteBranch, baseBranch, activePeer.HeadSHA); err != nil {
			return port.CreatedPR{}, fmt.Errorf("피어 PR 게시 범위 변경. %s: %w", peerChanged, err)
		}
		if err := guard.check(ctx, s, c); err != nil {
			return port.CreatedPR{}, err
		}
		if tail, e := s.store.ReadCase(ctx, c.ID, peerSeq); e != nil || len(tail) != 0 {
			return port.CreatedPR{}, fmt.Errorf("%s", peerChanged)
		}
	}
	if target != nil {
		latest, e := s.preflightPublication(ctx, c, seat, committedCell, baseBranch, conn)
		if e != nil {
			return port.CreatedPR{}, e
		}
		if e := target.compare(latest); e != nil {
			return port.CreatedPR{}, e
		}
		prCreator, e = s.publicationAccess(ctx, c, seat.RepoID, conn)
		if e != nil {
			return port.CreatedPR{}, e
		}
		push = func(ctx context.Context, w port.Cell, branch, token string) error {
			return s.cells.(leasedWorkBranch).PushWorkBranchExpected(ctx, w, branch, token, target.head)
		}
	}
	if s.store != nil {
		latest, e := s.LoadCase(ctx, c.ID)
		if e != nil {
			return port.CreatedPR{}, e
		}
		if latest.ExecutionGeneration != c.ExecutionGeneration || latest.Interrupted || latest.Aborted || hasUnresolvedBlockingDecision(latest) || s.checkOperatorHold(ctx, c.ID) != nil {
			return port.CreatedPR{}, errResumeChanged
		}
		if latest.ApprovedDefects != c.ApprovedDefects {
			return port.CreatedPR{}, fmt.Errorf("푸시 전 승인 범위 변경. 재검증이 필요합니다")
		}
	}
	alreadyPublished := activePeer.Number != 0 && activePeer.HeadSHA == committedCell.HeadSHA
	if !alreadyPublished && (target == nil || target.head != committedCell.HeadSHA) {
		if err := push(ctx, committedCell, remoteBranch, prCreator.PushAuthToken()); err != nil {
			if target != nil {
				actual, e := s.cells.(leasedWorkBranch).RemoteWorkHead(ctx, seat.RepoID, remoteBranch, prCreator.PushAuthToken())
				if e != nil {
					actual = "조회 실패"
				}
				if e == nil && actual == target.head {
					return port.CreatedPR{}, publicationMismatch("push", "게시 가능", err, "게시 권한과 브랜치 보호 정책을 확인하세요.")
				}
				if actual != committedCell.HeadSHA || peerHead {
					return port.CreatedPR{}, publicationMismatch("remote_head", target.head, actual, repairHeadAction)
				}
				// The server applied this exact write. Continue with live PR readback.
			} else if activePeer.Number != 0 {
				return port.CreatedPR{}, fmt.Errorf("피어 PR 게시 범위 변경. PR #%d의 원격 HEAD와 검증 커밋을 대조한 뒤 재개하세요: %w", activePeer.Number, err)
			} else {
				return port.CreatedPR{}, fmt.Errorf("원격 브랜치(%s) 푸시 실패: %w", remoteBranch, err)
			}
		}
	}
	title := fmt.Sprintf("[%s] %s", c.ID, compactOneLineTitle(c.Goal, 72))
	var body strings.Builder
	body.WriteString(fmt.Sprintf("## %s\n\n", c.ID))
	body.WriteString(strings.TrimSpace(c.Goal))
	body.WriteString("\n")
	if det := strings.TrimSpace(c.Details); det != "" {
		body.WriteString("\n### 요구사항\n")
		body.WriteString(det)
		body.WriteString("\n")
	}
	if sum := strings.TrimSpace(summary); sum != "" {
		if len(sum) > 3500 {
			sum = sum[:3500] + "\n..."
		}
		body.WriteString("\n### 작업 요약\n")
		body.WriteString(sum)
		body.WriteString("\n")
	}
	body.WriteString(fmt.Sprintf("\n---\nCreated automatically by NERV (`%s`, commit `%s`).\n", seat.SeatID, shortSHA(committedCell.HeadSHA)))

	var sources []delivery.Issue
	description := body.String()
	if conn.Provider() == "github" {
		// Copied issue text must not close issues on merge into the default branch.
		title = closingDirective.ReplaceAllString(title, "Refs $1")
		description = closingDirective.ReplaceAllString(description, "Refs $1")
		if s.store != nil {
			var refs string
			var err error
			sources, refs, err = s.casePRSources(ctx, c, conn)
			if err != nil {
				return port.CreatedPR{}, err
			}
			if refs != "" {
				description += "\nRefs " + refs + "\n"
			}
		}
	}
	stage = "PR 생성·재사용"
	var created port.CreatedPR
	// With only historical peer edits, let the connector find the current
	// open PR or create one, even after multiple follow-up merges.
	if activePeer.Number != 0 {
		created = port.CreatedPR{Number: activePeer.Number, URL: activePeer.URL, HeadRef: remoteBranch, BaseRef: baseBranch, Reused: true}
	}
	if created.Number == 0 && target != nil && target.number != 0 {
		if err := verifyPeerPR(ctx, conn, target.number, remoteBranch, baseBranch, committedCell.HeadSHA); err != nil {
			return created, publicationMismatch("parent_pr", target.number, err, repairLinkAction)
		}
		created = port.CreatedPR{Number: target.number, URL: target.url, HeadRef: remoteBranch, BaseRef: baseBranch, Reused: true}
	}
	if created.Number == 0 {
		var err error
		if target != nil {
			prCreator, err = s.publicationAccess(ctx, c, seat.RepoID, conn)
			if err != nil {
				return port.CreatedPR{}, err
			}
			if e := s.checkReleaseTip(ctx, c, committedCell, baseBranch); e != nil {
				return port.CreatedPR{}, e
			}
			live, e := s.preflightPublication(ctx, c, seat, committedCell, baseBranch, conn)
			if e != nil {
				return port.CreatedPR{}, e
			}
			expected := *target
			expected.head = committedCell.HeadSHA
			if e = expected.compare(live); e != nil {
				return port.CreatedPR{}, e
			}
		}
		if s.store != nil {
			latest, evs, e := s.LoadCaseWithEvents(ctx, c.ID)
			if e != nil {
				return port.CreatedPR{}, e
			}
			if latest.ExecutionGeneration != c.ExecutionGeneration || latest.Interrupted || latest.Aborted || operatorHold(latest, evs) != "" || hasUnresolvedBlockingDecision(latest) {
				return port.CreatedPR{}, errResumeChanged
			}
		}
		created, err = prCreator.CreatePullRequest(ctx, port.CreatePRRequest{
			HeadBranch: remoteBranch,
			BaseBranch: baseBranch,
			Title:      title,
			Body:       description,
		})
		if err != nil {
			if strings.Contains(err.Error(), "HTTP 403") {
				stage = "외부 API HTTP 403 · 커넥터 권한과 호출 제한 확인 후 기존 브랜치 재사용"
				return port.CreatedPR{}, fmt.Errorf("PR 생성 실패(%s) · %s (%s): %w", conn.Name(), stage, remoteBranch, err)
			}
			return port.CreatedPR{}, fmt.Errorf("PR 생성 실패(%s): %w", conn.Name(), err)
		}
	}
	if created.BaseRef != "" && created.BaseRef != baseBranch {
		return port.CreatedPR{}, branchMismatch(created.BaseRef, baseBranch)
	}
	if peerHead || check != nil || target != nil && target.number == 0 && committedCell.ReleaseCheckout != nil {
		if created.Number <= 0 || created.URL == "" || created.HeadRef != remoteBranch || created.BaseRef != baseBranch {
			return created, fmt.Errorf("부모 PR 대상 확인 실패")
		}
		if err := verifyPeerPR(ctx, conn, created.Number, remoteBranch, baseBranch, committedCell.HeadSHA); err != nil {
			if activePeer.Number != 0 {
				return created, fmt.Errorf("피어 PR 게시 범위 변경. %s: %w", peerChanged, err)
			}
			return created, err
		}
	}
	if target != nil {
		if e := s.checkReleaseTip(ctx, c, committedCell, baseBranch); e != nil {
			return created, e
		}
	}
	var pr caseflow.CasePullRequest
	if len(sources) > 0 {
		var ok bool
		pr, ok = s.githubCasePR(c, conn.Target(), created.Number, created.URL)
		if !ok || pr.Connector != conn.Name() || created.HeadRef != "" && created.HeadRef != remoteBranch {
			return created, fmt.Errorf("PR #%d identity mismatch", created.Number)
		}
		created.URL = pr.URL
	}
	if s.store != nil {
		if prPayload, mErr := json.Marshal(postMergeLink{CandidateSHA: committedCell.BaseSHA, Check: check, CasePullRequest: caseflow.CasePullRequest{
			Connector:  strings.TrimSpace(conn.Name()),
			Repo:       strings.TrimSpace(conn.Target()),
			Number:     created.Number,
			URL:        strings.TrimSpace(created.URL),
			HeadBranch: remoteBranch,
			BaseBranch: baseBranch,
			HeadSHA:    strings.TrimSpace(committedCell.HeadSHA),
			Title:      title,
		}}); mErr == nil && (!alreadyPublished || repairLink || check != nil) {
			stage = "PR 이력 연결"
			linkEvent := ledger.Event{
				Type:   ledger.CasePRLinked,
				CaseID: c.ID,
				Zone:   c.Zone,
				Actor:  ledger.Actor{Kind: "coordinator", ID: "auto_pr"},
				Data:   prPayload,
			}
			var linkErr error
			if peerSeq > 0 {
				if len(reviewed) > 0 {
					if e := s.checkReleaseTip(ctx, c, committedCell, baseBranch); e != nil {
						return created, e
					}
				}
				if e := guard.check(ctx, s, c); e != nil {
					return created, e
				}
				linkErr = s.appendCaseIfSeq(ctx, c.ID, peerSeq, linkEvent)
			} else {
				latest, evs, e := s.LoadCaseWithEvents(ctx, c.ID)
				if e != nil {
					return created, e
				}
				if len(evs) == 0 || latest.ExecutionGeneration != c.ExecutionGeneration || latest.Interrupted || latest.Aborted || hasUnresolvedBlockingDecision(latest) || operatorHold(latest, evs) != "" {
					return created, fmt.Errorf("PR #%d 원격 생성 후 실행 변경 · 원격 HEAD와 이력을 대조하세요: %w", created.Number, errResumeChanged)
				}
				linkErr = s.appendCaseIfSeq(ctx, c.ID, evs[len(evs)-1].Seq, linkEvent)
			}
			if linkErr != nil {
				if activePeer.Number != 0 {
					return created, fmt.Errorf("피어 PR 게시 범위 변경. PR #%d의 이력 연결 실패. 원격 HEAD와 원장을 대조한 뒤 재개하세요: %w", created.Number, linkErr)
				}
				return port.CreatedPR{}, fmt.Errorf("PR #%d 이력 연결 실패: %w", created.Number, linkErr)
			}
		}
	}
	if len(sources) > 0 {
		stage = "원본 이슈 연결"
		if err := s.linkCasePRSources(ctx, c, conn, pr, sources); err != nil {
			return created, err
		}
	}
	headline := fmt.Sprintf("PR #%d 생성 완료 (%s -> %s)", created.Number, remoteBranch, baseBranch)
	if created.Reused {
		headline = fmt.Sprintf("PR #%d 브랜치 업데이트 완료 (%s -> %s)", created.Number, remoteBranch, baseBranch)
	}
	_ = s.RecordCaseAgentOutput(c.Zone, CaseAgentOutputEntry{
		RunID:          fmt.Sprintf("%s-pr-%x", c.ID, time.Now().UTC().UnixNano()),
		CaseID:         c.ID,
		TaskID:         taskID,
		SeatID:         seat.SeatID,
		SessionID:      sessID,
		Delegate:       "nerv",
		Zone:           effectiveVisibilityZone(c.Zone, seat.Zone),
		Mode:           "auto_pr",
		Status:         "completed",
		RequestSummary: "",
		Headline:       headline,
		Excerpt:        fmt.Sprintf("%s\n제목: %s\nURL: %s\n브랜치: %s -> %s (커밋 %s)", headline, title, created.URL, remoteBranch, baseBranch, shortSHA(committedCell.HeadSHA)),
	})
	return created, nil
}

func (s *Service) casePRSources(ctx context.Context, c *caseflow.Case, conn port.ExternalConnector) ([]delivery.Issue, string, error) {
	var sources []delivery.Issue

	issues, e := s.ListIssues(ctx, c.Zone)
	if e != nil {
		return nil, "", e
	}
	var refs []string
	for _, iss := range issues {
		if iss.ActiveCaseID != c.ID || iss.Zone != c.Zone || iss.WorkspaceID != "" && iss.WorkspaceID != c.WorkspaceID || iss.SourceConnector != "" && iss.SourceConnector != conn.Name() {
			continue
		}
		repo, n, ok := strings.Cut(iss.ExternalRef, "#")
		number, e := strconv.Atoi(n)
		if !ok || !strings.EqualFold(repo, "github:"+conn.Target()) || e != nil || number <= 0 || strconv.Itoa(number) != n {
			continue
		}
		refs = append(refs, "#"+n)
		sources = append(sources, iss)
	}
	slices.Sort(refs)
	return sources, strings.Join(slices.Compact(refs), ", "), nil
}

func (s *Service) linkCasePRSources(ctx context.Context, c *caseflow.Case, conn port.ExternalConnector, pr caseflow.CasePullRequest, sources []delivery.Issue) error {
	ref := fmt.Sprintf("github:%s#%d", conn.Target(), pr.Number)
	current, e := s.ListIssues(ctx, c.Zone)
	if e != nil {
		return e
	}
	var updates []delivery.Issue
	for _, src := range sources {
		iss := current[src.IssueID]
		if iss.ActiveCaseID != c.ID || iss.Zone != src.Zone || iss.WorkspaceID != src.WorkspaceID || iss.ExternalRef != src.ExternalRef || iss.SourceConnector != src.SourceConnector {
			continue
		}
		iss.ExternalPRRefs = mergeUniqueStrings(iss.ExternalPRRefs, []string{ref})
		iss.ExternalPRURLs = mergePRURLMap(iss.ExternalPRURLs, iss.ExternalPRRefs, map[string]string{ref: pr.URL})
		updates = append(updates, iss)
	}
	if err := s.UpdateIssuesBatch(ctx, updates); err != nil {
		return fmt.Errorf("PR #%d 이슈 연결 실패: %w", pr.Number, err)
	}
	return nil
}

var closingDirective = regexp.MustCompile("(?i)\\b(?:close[sd]?|fix(?:es|ed)?|resolve[sd]?):?\\s+((?:[a-z0-9_.-]+/[a-z0-9_.-]+)?#\\d+|https?://[^\\s]+/issues/\\d+)")

func shortSHA(sha string) string {
	sha = strings.TrimSpace(sha)
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

func isHexCommitSHA(ref string) bool {
	ref = strings.TrimSpace(ref)
	if len(ref) != 40 && len(ref) != 64 {
		return false
	}
	for i := 0; i < len(ref); i++ {
		c := ref[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

// syncAutoPRBaseRef fetches `origin/<baseRef>` outside the sandbox when repoID is backed by an
// auto_pr connector, returning the latest remote commit SHA so new worktrees never branch from
// a stale local default branch. On offline/network failure it logs a warning and falls back to baseRef.
func (s *Service) syncAutoPRBaseRef(ctx context.Context, workspaceID, repoID, baseRef string) string {
	ref := strings.TrimSpace(baseRef)
	if ref == "" || ref == "HEAD" || isHexCommitSHA(ref) {
		return baseRef
	}
	syncer, ok := s.cells.(port.RemoteBranchSyncer)
	if !ok {
		return baseRef
	}
	_, prCreator, ok := s.findPRConnectorForRepo(ctx, workspaceID, repoID)
	if !ok {
		return baseRef
	}
	fetchCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	remoteSHA, err := syncer.FetchRemoteBranch(fetchCtx, repoID, ref, prCreator.PushAuthToken())
	if err != nil {
		log.Printf("warn: fetch origin/%s for repo %q failed (falling back to local %s): %v", ref, repoID, ref, err)
		return baseRef
	}
	if strings.TrimSpace(remoteSHA) == "" {
		return baseRef
	}
	return strings.TrimSpace(remoteSHA)
}

// ensureRemoteReleaseBranch ensures a dedicated release branch (e.g. "release/v0.10.80")
// exists on origin by branching from baseBranch when absent, so worktrees and case PRs can target it safely.
func (s *Service) ensureRemoteReleaseBranch(ctx context.Context, workspaceID, repoID string, r delivery.Release) (string, error) {
	if err := r.CheckBranchBinding(repoID); err != nil {
		return "", err
	}
	ctx = port.WithReleaseBranch(ctx, r, repoID)
	relBr, baseBranch := r.EffectiveReleaseBranch(), r.EffectiveBaseBranch()
	ensurer, ok := s.cells.(port.ReleaseBranchEnsurer)
	if !ok {
		return "", fmt.Errorf("cannot ensure origin/%s: unsupported provider", relBr)
	}
	conn, prCreator, ok := s.findPRConnectorForRepo(ctx, workspaceID, repoID)
	if !ok {
		return "", fmt.Errorf("cannot ensure origin/%s: PR connector unavailable", relBr)
	}
	if p := r.Policy; p != nil && p.Repo != "" && !strings.EqualFold(conn.Target(), p.Repo) {
		return "", fmt.Errorf("release repository differs from approved target")
	}
	if p := r.BackMergePolicy; p != nil && p.Repo != "" && !strings.EqualFold(conn.Target(), p.Repo) {
		return "", fmt.Errorf("release repository differs from project target")
	}
	ensureCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	sha, err := ensurer.EnsureRemoteReleaseBranch(ensureCtx, repoID, relBr, baseBranch, prCreator.PushAuthToken())
	if err != nil {
		return "", fmt.Errorf("ensure origin/%s: %w", relBr, err)
	}
	if !isHexCommitSHA(sha) {
		return "", fmt.Errorf("origin/%s: invalid SHA", relBr)
	}
	return strings.TrimSpace(sha), nil
}
