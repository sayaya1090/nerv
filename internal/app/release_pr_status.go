package app

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// collectCasePullRequests gathers structured PR metadata from a Case, falling back to
// external PR refs/URLs for backwards compatibility.
func (s *Service) collectCasePullRequests(c *caseflow.Case) []caseflow.CasePullRequest {
	if c == nil {
		return nil
	}
	var out []caseflow.CasePullRequest
	seen := make(map[string]bool)
	addPR := func(pr caseflow.CasePullRequest) {
		if pr.Number <= 0 {
			return
		}
		key := fmt.Sprintf("%s:%s#%d", pr.Connector, strings.ToLower(strings.TrimSpace(pr.Repo)), pr.Number)
		if pr.Repo == "" && pr.Connector != "" {
			key = fmt.Sprintf("conn:%s#%d", strings.ToLower(strings.TrimSpace(pr.Connector)), pr.Number)
		}
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, pr)
	}
	snap := s.connectorsSnapshot()
	for _, pr := range c.PullRequests {
		// A structured link already pins the connector. Rebuild its public link
		// from trusted metadata so a stale or unrelated URL cannot be displayed.
		if conn := snap[pr.Connector]; conn != nil && conn.Provider() == "github" {
			if pr.Repo == "" {
				pr.Repo = conn.Target()
			}
			if !strings.EqualFold(conn.Target(), pr.Repo) || !s.caseConnectorAllowed(c, conn) {
				continue
			}
			pr.URL = ""
			if origin := githubWebOrigin(conn); origin != "" {
				pr.URL = fmt.Sprintf("%s/%s/pull/%d", origin, conn.Target(), pr.Number)
			}
		}
		if pr.Connector == "" && pr.Repo != "" {
			if resolved, ok := s.githubCasePR(c, pr.Repo, pr.Number, pr.URL); ok {
				pr.Connector, pr.URL = resolved.Connector, resolved.URL
			} else if pr.URL != "" && !gitlabMRURLRe.MatchString(pr.URL) {
				continue
			}
		}
		addPR(pr)
	}
	for _, ref := range c.ExternalPRRefs {
		trimmedRef := strings.TrimSpace(ref)
		if m := githubPRRefRe.FindStringSubmatch(trimmedRef); len(m) == 3 {
			if num, err := strconv.Atoi(m[2]); err == nil && num > 0 {
				if pr, ok := s.githubCasePR(c, m[1], num, c.ExternalPRURLs[ref]); ok {
					addPR(pr)
				}
			}
			continue
		}
		if m := gitlabMRRefRe.FindStringSubmatch(trimmedRef); len(m) == 3 {
			if num, err := strconv.Atoi(m[2]); err == nil && num > 0 {
				url := ""
				if c.ExternalPRURLs != nil {
					url = strings.TrimSpace(c.ExternalPRURLs[ref])
				}
				addPR(caseflow.CasePullRequest{
					Repo:   m[1],
					Number: num,
					URL:    url,
				})
			}
		}
	}
	for ref, rawURL := range c.ExternalPRURLs {
		trimmedURL := strings.TrimSpace(rawURL)
		if m := githubPRRefRe.FindStringSubmatch(strings.TrimSpace(ref)); m != nil {
			n, _ := strconv.Atoi(m[2])
			if pr, ok := s.githubCasePR(c, m[1], n, trimmedURL); ok {
				addPR(pr)
			}
			continue
		}
		if pr, ok := s.githubCasePR(c, "", 0, trimmedURL); trimmedURL != "" && ok {
			pr.Title = ref
			addPR(pr)
			continue
		}
		if m := gitlabMRURLRe.FindStringSubmatch(trimmedURL); len(m) == 3 {
			if num, err := strconv.Atoi(m[2]); err == nil && num > 0 {
				addPR(caseflow.CasePullRequest{
					Repo:   m[1],
					Number: num,
					URL:    trimmedURL,
					Title:  strings.TrimSpace(ref),
				})
			}
		}
	}
	return out
}

func (s *Service) resolveGitHubOpsConnector(rel delivery.Release, preferredConn, repoSlug string) (port.ExternalConnector, port.GitHubOperations, bool) {
	snap := s.connectorsSnapshot()
	if len(snap) == 0 {
		return nil, nil, false
	}
	var allowed map[string]bool
	if wsID := strings.TrimSpace(rel.WorkspaceID); wsID != "" {
		ws, ok := s.Workspace(wsID)
		if !ok {
			return nil, nil, false
		}
		allowed = map[string]bool{}
		for _, conn := range s.WorkspaceConnectors(ws, rel.Zone) {
			allowed[conn.Name] = true
		}
	}
	tryConn := func(name string) (port.ExternalConnector, port.GitHubOperations, bool) {
		name = strings.TrimSpace(name)
		if name == "" {
			return nil, nil, false
		}
		if allowed != nil && !allowed[name] {
			return nil, nil, false
		}
		conn, ok := snap[name]
		if !ok || rel.Zone != "" && conn.Zone() != rel.Zone {
			return nil, nil, false
		}
		ops, ok := conn.(port.GitHubOperations)
		if !ok {
			return nil, nil, false
		}
		return conn, ops, true
	}
	if strings.TrimSpace(preferredConn) != "" {
		conn, ops, ok := tryConn(preferredConn)
		if !ok || (repoSlug != "" && !strings.EqualFold(conn.Target(), repoSlug)) {
			return nil, nil, false
		}
		return conn, ops, true
	}
	if slug := strings.TrimSpace(repoSlug); slug != "" {
		var found port.ExternalConnector
		var operations port.GitHubOperations
		for n := range snap {
			conn, ops, ok := tryConn(n)
			if ok && strings.EqualFold(conn.Target(), slug) {
				if found != nil {
					return nil, nil, false
				}
				found, operations = conn, ops
			}
		}
		return found, operations, found != nil
	}
	return nil, nil, false
}

func summarizePRCI(checks []delivery.CIWorkflowCheck) (delivery.CIStatusState, string) {
	if len(checks) == 0 {
		return delivery.CIStatusUnknown, ""
	}
	passed, failed, running, missing := 0, 0, 0, 0
	for _, chk := range checks {
		switch delivery.NormalizeCIStatusState(string(chk.Status)) {
		case delivery.CIStatusPassed:
			passed++
		case delivery.CIStatusFailed, delivery.CIStatusCancelled:
			failed++
		case delivery.CIStatusMissing:
			missing++
		default:
			running++
		}
	}
	total := len(checks)
	if failed > 0 {
		return delivery.CIStatusFailed, fmt.Sprintf("%d/%d 실패", failed, total)
	}
	if running > 0 {
		return delivery.CIStatusRunning, fmt.Sprintf("%d/%d 진행 중", running, total)
	}
	if missing > 0 {
		if passed > 0 {
			return delivery.CIStatusPending, fmt.Sprintf("%d/%d 대기 중", missing, total)
		}
		return delivery.CIStatusMissing, fmt.Sprintf("%d/%d 미실행", missing, total)
	}
	return delivery.CIStatusPassed, fmt.Sprintf("%d/%d 통과", passed, total)
}

// InspectReleasePRs inspects live Pull Request states (open/merged/closed, mergeable/conflict, CI status)
// for all Cases included in rel. Returns nil when no included Case has a linked PR.
func (s *Service) InspectReleasePRs(ctx context.Context, rel delivery.Release) *delivery.ReleasePRReport {
	return s.InspectReleasePRsWithCases(ctx, rel, nil)
}

// releaseAllowedPRRepos returns the lowercased set of GitHub repository slugs
// explicitly in scope when rel pins a TargetRepoID (or stage target repos).
// Returns nil when the release does not restrict target_repo_id (allowing multi-repo case PRs).
func (s *Service) releaseAllowedPRRepos(rel delivery.Release) map[string]bool {
	targetRepo := strings.TrimSpace(rel.TargetRepoID)
	if targetRepo == "" {
		return nil
	}
	snap := s.connectorsSnapshot()
	allowed := make(map[string]bool)
	if strings.Contains(targetRepo, "/") {
		allowed[strings.ToLower(targetRepo)] = true
	}
	addConn := func(name string) {
		name = strings.TrimSpace(name)
		if name == "" {
			return
		}
		if conn, ok := snap[name]; ok {
			if target := strings.ToLower(strings.TrimSpace(conn.Target())); target != "" {
				allowed[target] = true
			}
		}
	}
	if len(allowed) == 0 {
		addConn(rel.Deployment.Connector)
		if strings.TrimSpace(rel.ProjectID) != "" {
			if proj, ok := s.GetProject(rel.ProjectID, rel.Zone); ok {
				addConn(proj.CIConnector)
			}
		}
		for _, stID := range rel.TargetIDs {
			if proj, ok := s.GetProject(stID, rel.Zone); ok {
				addConn(proj.CIConnector)
			}
		}
	}
	if len(allowed) == 0 {
		return nil
	}
	return allowed
}

func shortSHALabel(sha string) string {
	sha = strings.TrimSpace(sha)
	if sha == "" {
		return "(없음)"
	}
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}

func lookupExpectedPRHeadSHA(req MergeReleasePRsRequest, pr delivery.ReleasePRStatus, targetCount int) string {
	if len(req.ExpectedHeadSHAs) > 0 {
		keys := []string{
			fmt.Sprintf("%s#%d", strings.ToLower(strings.TrimSpace(pr.Repo)), pr.Number),
			fmt.Sprintf("%s#%d", strings.TrimSpace(pr.Repo), pr.Number),
			fmt.Sprintf("#%d", pr.Number),
			strconv.Itoa(pr.Number),
		}
		for _, k := range keys {
			if v := strings.TrimSpace(req.ExpectedHeadSHAs[k]); v != "" {
				return v
			}
		}
		for k, v := range req.ExpectedHeadSHAs {
			if strings.EqualFold(strings.TrimSpace(k), keys[0]) && strings.TrimSpace(v) != "" {
				return strings.TrimSpace(v)
			}
		}
	}
	if (req.PRNumber > 0 || targetCount == 1) && strings.TrimSpace(req.ExpectedHeadSHA) != "" {
		return strings.TrimSpace(req.ExpectedHeadSHA)
	}
	return ""
}

// InspectReleasePRsWithCases inspects live PRs, optionally reusing preloaded cases.
func (s *Service) InspectReleasePRsWithCases(ctx context.Context, rel delivery.Release, preloaded map[string]*caseflow.Case) *delivery.ReleasePRReport {
	return s.inspectReleasePRs(ctx, rel, preloaded, nil)
}

// PRRefresh is only used for a display projection. Gate checks always rebuild
// their own report without these cached rows.
type PRRefresh struct {
	Connector string
	Changes   []port.PullRequestChange
	Previous  *delivery.ReleasePRReport
}

func (s *Service) RefreshReleasePRs(ctx context.Context, rel delivery.Release, refresh PRRefresh) *delivery.ReleasePRReport {
	if refresh.Connector == "" || len(refresh.Changes) == 0 {
		return nil
	}
	return s.inspectReleasePRs(ctx, rel, nil, &refresh)
}

// isReleasePRCaseCompleted reuses NERV's canonical case completion judgment:
// verified or non-aborted closed cases are completed; unknown/missing, in-progress, or aborted cases are not.
func isReleasePRCaseCompleted(c *caseflow.Case) bool {
	return c != nil && !c.Aborted && (c.State == caseflow.Verified || c.State == caseflow.Closed)
}

func (s *Service) inspectReleasePRs(ctx context.Context, rel delivery.Release, preloaded map[string]*caseflow.Case, refresh *PRRefresh) *delivery.ReleasePRReport {
	if rel.PRForbidden() || len(rel.IncludedCases) == 0 && len(rel.PinnedPRs) == 0 {
		return nil
	}
	allowedRepos := s.releaseAllowedPRRepos(rel)
	type prJob struct {
		caseID string
		pr     caseflow.CasePullRequest
		conn   port.ExternalConnector
		ops    port.GitHubOperations
		ok     bool
	}
	referenceURLs := map[string]bool{}
	var jobs []prJob
	var blockers []string
	// A case may be added before its PR exists. Never interpret that gap
	// as a successful GitHub inspection during staging or production.
	requirePR := rel.EffectiveReleaseBranch() != "" && rel.Deployment.Connector != ""
	if conn := s.connectorsSnapshot()[rel.Deployment.Connector]; conn != nil && conn.Provider() != "github" {
		requirePR = false
	}
	seenGlobal := make(map[string]bool)
	loadedCases := make(map[string]*caseflow.Case, len(rel.IncludedCases))
	for _, cid := range rel.IncludedCases {
		var c *caseflow.Case
		if preloaded != nil {
			c = preloaded[cid]
		}
		if c == nil {
			loaded, err := s.LoadCase(ctx, cid)
			if err == nil {
				c = loaded
			}
		}
		if c == nil || rel.Zone == zone.Open && c.Zone != zone.Open ||
			rel.WorkspaceID != "" && c.WorkspaceID != rel.WorkspaceID {
			if requirePR {
				blockers = append(blockers, fmt.Sprintf("포함 케이스 %s 조회 불가", cid))
			}
			continue
		}
		loadedCases[c.ID] = c
		prs := s.collectCasePullRequests(c)
		if rel.Zone == zone.Secure && (c.State == caseflow.Verified || c.State == caseflow.Closed) && s.store != nil {
			if cp, _, err := s.pendingCaseCheckpoint(ctx, cid); err != nil {
				blockers = append(blockers, fmt.Sprintf("%s 체크포인트 조회 실패", cid))
			} else if cp.Head != "" {
				path := "일반 완료"
				if completedWithoutChanges(c) {
					path = "운영자 변경 없이 완료"
				}
				status := "자동 PR 기록 없음"
				if len(prs) > 0 {
					status = "PR 연결됨 · 변경 포함 미확인"
				} else {
					for _, out := range s.CaseAgentOutputsForLoaded(c, c.Zone, nil) {
						if out.Mode == "auto_pr" {
							switch out.Status {
							case OutputStatusFailed:
								status = "자동 PR 실패"
							case OutputStatusIncomplete:
								status = "자동 PR 시작 · 결과 미확인"
							case "completed":
								status = "자동 PR 완료 · 연결 누락"
							}
						}
					}
				}
				blockers = append(blockers, fmt.Sprintf("%s %s · %s · %s@%s 미통합 → %s. 원본 범위와 대상 PR 확인 후 recover-checkpoints로 복구하세요", cid, path, status, cp.Repo, shortSHA(cp.Head), rel.EffectiveReleaseBranch()))
			}
		}
		if len(prs) == 0 {
			for _, entry := range s.CaseAgentOutputsForLoaded(c, c.Zone, nil) {
				for _, raw := range githubPRURLRe.FindAllString(entry.Excerpt, -1) {
					if pr, ok := s.githubCasePR(c, "", 0, raw); ok {
						referenceURLs[pr.URL] = true
					}
				}
			}
		}
		hasScopedPR := false
		for _, pr := range prs {
			if pr.Recovery != nil && pr.Recovery.ReleaseID != rel.ReleaseID {
				continue
			}
			conn, ops, ok := s.resolveGitHubOpsConnector(rel, pr.Connector, pr.Repo)
			if ok && pr.Repo == "" {
				pr.Repo = conn.Target()
			}
			if len(allowedRepos) > 0 {
				repoSlug := strings.ToLower(strings.TrimSpace(pr.Repo))
				if repoSlug == "" && ok {
					repoSlug = strings.ToLower(strings.TrimSpace(conn.Target()))
				}
				if repoSlug != "" && !allowedRepos[repoSlug] {
					continue
				}
			}
			hasScopedPR = true
			dedupKey := fmt.Sprintf("%s#%d", strings.ToLower(strings.TrimSpace(pr.Repo)), pr.Number)
			if pr.Repo == "" {
				dedupKey = fmt.Sprintf("conn:%s#%d", strings.ToLower(strings.TrimSpace(pr.Connector)), pr.Number)
			}
			if seenGlobal[dedupKey] {
				continue
			}
			seenGlobal[dedupKey] = true
			owner := c.ID
			if pr.Recovery != nil && pr.Recovery.ReleaseID == rel.ReleaseID {
				owner = pr.Recovery.Owner
			}
			jobs = append(jobs, prJob{caseID: owner, pr: pr, conn: conn, ops: ops, ok: ok})
		}
		if requirePR && !hasScopedPR {
			blockers = append(blockers, fmt.Sprintf("포함 케이스 %s의 배포 대상 PR 연결 필요", cid))
		}
	}
	for _, pin := range rel.PinnedPRs {
		if !slices.ContainsFunc(jobs, func(j prJob) bool {
			return j.pr.Number == pin.Number && strings.EqualFold(j.pr.Repo, pin.Repo)
		}) {
			blockers = append(blockers, fmt.Sprintf("고정 PR %s#%d 연결 미확인", pin.Repo, pin.Number))
		}
	}
	if len(jobs) == 0 && len(referenceURLs) == 0 && len(blockers) == 0 {
		return nil
	}
	items := make([]delivery.ReleasePRStatus, len(jobs))
	// Re-evaluate membership and connector permissions even for cached rows.
	reuse := make([]bool, len(jobs))
	if refresh != nil {
		type identity struct {
			connector, repo, owner string
			number                 int
		}
		previous := map[identity]delivery.ReleasePRStatus{}
		if refresh.Previous != nil {
			for _, v := range refresh.Previous.PullRequests {
				previous[identity{v.Connector, strings.ToLower(v.Repo), v.CaseID, v.Number}] = v
			}
		}
		matched := false
		for i, j := range jobs {
			if !j.ok {
				continue
			}
			old, found := previous[identity{j.conn.Name(), strings.ToLower(j.pr.Repo), j.caseID, j.pr.Number}]
			target := j.conn.Name() == refresh.Connector && slices.ContainsFunc(refresh.Changes, func(h port.PullRequestChange) bool {
				// Completed merges no longer display PR CI.
				if h.CIOnly && found && old.Merged && old.Error == "" && isHexCommitSHA(old.MergeSHA) {
					return false
				}
				if h.Number > 0 {
					return j.pr.Number == h.Number
				}
				return h.HeadSHA != "" && (strings.EqualFold(old.HeadSHA, h.HeadSHA) || strings.EqualFold(j.pr.HeadSHA, h.HeadSHA))
			})
			if target {
				if found {
					items[i] = old
				}
				matched = true
				continue
			}
			reuse[i] = true
			if found {
				items[i] = old
			} else {
				items[i] = delivery.ReleasePRStatus{CaseID: j.caseID, Connector: j.conn.Name(), Repo: j.pr.Repo, Number: j.pr.Number, State: "unknown", Error: "PR 상태 조회 대기"}
			}
		}
		if !matched {
			return nil
		}
	}
	const maxPRConcurrency = 6
	sem := make(chan struct{}, maxPRConcurrency)
	var wg sync.WaitGroup
	for idx, job := range jobs {
		if reuse[idx] {
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(i int, j prJob) {
			defer wg.Done()
			defer func() { <-sem }()
			pr := j.pr
			conn, ops, ok := j.conn, j.ops, j.ok
			st := delivery.ReleasePRStatus{
				CaseID:     j.caseID,
				Connector:  strings.TrimSpace(pr.Connector),
				Repo:       strings.TrimSpace(pr.Repo),
				Number:     pr.Number,
				Title:      strings.TrimSpace(pr.Title),
				URL:        strings.TrimSpace(pr.URL),
				HeadBranch: strings.TrimSpace(pr.HeadBranch),
				BaseBranch: strings.TrimSpace(pr.BaseBranch),
				HeadSHA:    strings.TrimSpace(pr.HeadSHA),
				State:      "unknown",
			}
			if !ok {
				st.Error = "연결된 GitHub 커넥터를 찾을 수 없습니다"
				items[i] = st
				return
			}
			st.Connector = conn.Name()
			if st.Repo == "" {
				st.Repo = strings.TrimSpace(conn.Target())
			}
			var (
				detail port.GitHubPRDetail
				err    error
			)
			if live, ok := ops.(interface {
				GetLivePullRequestSummary(context.Context, int) (port.GitHubPRDetail, error)
			}); ok && refresh != nil {
				detail, err = live.GetLivePullRequestSummary(ctx, pr.Number)
			} else if summaryOps, ok := ops.(interface {
				GetPullRequestSummary(ctx context.Context, number int) (port.GitHubPRDetail, error)
			}); ok {
				detail, err = summaryOps.GetPullRequestSummary(ctx, pr.Number)
			} else {
				detail, err = ops.GetPullRequestDetail(ctx, pr.Number)
			}
			if err != nil {
				if refresh != nil && items[i].Merged {
					st = items[i]
				}
				st.Error = s.redactObservabilityText(err.Error())
				items[i] = st
				return
			}
			if refresh != nil && items[i].Merged && !detail.Merged {
				// A confirmed merge is terminal even if a lagging read replica says open.
				return
			}
			if refresh != nil && detail.Number != pr.Number {
				st.Error = "PR 번호 확인 실패"
				items[i] = st
				return
			}
			st.Title = firstNonEmptyString(strings.TrimSpace(detail.Title), st.Title)
			st.URL = firstNonEmptyString(strings.TrimSpace(detail.URL), st.URL)
			st.HeadBranch = firstNonEmptyString(strings.TrimSpace(detail.HeadRef), st.HeadBranch)
			st.BaseBranch = strings.TrimSpace(detail.BaseRef)
			st.HeadSHA = firstNonEmptyString(strings.TrimSpace(detail.HeadSHA), st.HeadSHA)
			if pinned, hasPinned := rel.PinnedPRFor(st.Repo, st.Number); hasPinned {
				st.PinnedHeadSHA = pinned.HeadSHA
				if pinned.HeadSHA != "" && !strings.EqualFold(detail.HeadSHA, pinned.HeadSHA) {
					st.HeadSHADrifted = true
					if detail.Merged {
						st.Error = "병합된 PR의 HEAD와 고정 SHA가 일치하지 않거나 확인할 수 없습니다"
					}
				}
			}
			st.Draft = detail.Draft
			st.Merged = detail.Merged
			if rb := rel.EffectiveReleaseBranch(); rb != "" && st.BaseBranch != rb {
				st.BaseMismatch = true
				if !st.Merged {
					st.Error = branchMismatch(st.BaseBranch, rb).Error()
				}
			}
			if pr.Recovery != nil && pr.Recovery.ReleaseID == rel.ReleaseID {
				if !detail.Merged || detail.Number != pr.Number || detail.HeadSHA != pr.HeadSHA || detail.HeadRef != pr.HeadBranch || detail.BaseRef != pr.BaseBranch || detail.MergeSHA != pr.MergeSHA || pr.BaseBranch != rel.EffectiveReleaseBranch() {
					st.Error = "통합 복구 PR 대상 또는 SHA 변경"
				} else if err := releaseContains(ctx, conn, rel.Deployment.CandidateSHA, pr.MergeSHA); err != nil {
					st.Error = "통합 복구 PR 후보 포함 미확인"
				}
			}
			if detail.Merged {
				st.MergeSHA = detail.MergeSHA
			}
			st.Mergeable = detail.Mergeable
			st.State = delivery.NormalizePRState(detail.State, detail.Merged)
			if !detail.Merged && st.State == delivery.PRStateOpen && st.HeadSHA != "" {
				if ciProv, hasCI := conn.(port.CIStatusProvider); hasCI {
					var checks []delivery.CIWorkflowCheck
					var ciErr error
					if live, ok := conn.(interface {
						FetchLiveCommitCIStatus(context.Context, string) ([]delivery.CIWorkflowCheck, error)
					}); ok && refresh != nil {
						checks, ciErr = live.FetchLiveCommitCIStatus(ctx, st.HeadSHA)
					} else {
						checks, ciErr = ciProv.FetchCommitCIStatus(ctx, st.HeadSHA, nil)
					}
					if ciErr == nil {
						st.CIStatus, st.CISummary = summarizePRCI(checks)
					} else if st.Error == "" {
						st.Error = "PR CI 조회 실패 · " + s.redactObservabilityText(ciErr.Error())
					}
				}
			}
			items[i] = st
		}(idx, job)
	}
	wg.Wait()
	// Populate latest case completion state for all PRs (including reused cached rows and recovery PR owners).
	for i := range items {
		cid := strings.TrimSpace(items[i].CaseID)
		var c *caseflow.Case
		if cid != "" {
			c = loadedCases[cid]
			if c == nil && preloaded != nil {
				c = preloaded[cid]
			}
			if c == nil {
				if loaded, err := s.LoadCase(ctx, cid); err == nil {
					c = loaded
				}
			}
			if c != nil && ((rel.Zone == zone.Open && c.Zone != zone.Open) || (rel.WorkspaceID != "" && c.WorkspaceID != rel.WorkspaceID)) {
				c = nil
			}
		}
		if c != nil {
			items[i].CaseState = string(c.State)
			items[i].CaseCompleted = isReleasePRCaseCompleted(c)
		} else {
			items[i].CaseState = ""
			items[i].CaseCompleted = false
		}
	}
	var branchHead string
	if refresh != nil && refresh.Previous != nil {
		branchHead = refresh.Previous.BranchHeadSHA
	}
	if rb := rel.EffectiveReleaseBranch(); rb != "" {
		// Compare all merges in a repository to the same immutable tip.
		type snapshot struct {
			tip string
			err error
		}
		tips := make(map[string]snapshot)
		for i := range items {
			pr := &items[i]
			if !pr.Merged || reuse[i] {
				continue
			}
			conn := jobs[i].conn
			head, ok := tips[pr.Connector]
			if !ok {
				head.tip, head.err = releaseTip(ctx, conn, rb)
				tips[pr.Connector] = head
				if pr.Connector == rel.Deployment.Connector {
					branchHead = head.tip
				}
			}
			err := head.err
			if err == nil {
				err = releaseContains(ctx, conn, head.tip, pr.MergeSHA)
				if pr.BaseMismatch && err == nil {
					included := true
					pr.IncludedInRelease = &included
				}
			}
			if err != nil {
				pr.Error = fmt.Sprintf("PR #%d (%s) → %s 전파 및 포함 확인 필요: %v", pr.Number, pr.BaseBranch, rb, err)
			}
		}
	}
	var proof []delivery.RecoveryEvidence
	for i, j := range jobs {
		rec := j.pr.Recovery
		if rec == nil || rec.ReleaseID != rel.ReleaseID || items[i].Error != "" {
			continue
		}
		for _, src := range rec.Sources {
			original, err := s.LoadCase(ctx, src.CaseID)
			if err != nil || original == nil || original.WorkspaceID != rel.WorkspaceID || original.Zone != rel.Zone || !slices.ContainsFunc(original.PullRequests, func(link caseflow.CasePullRequest) bool {
				return link.Recovery != nil && link.Recovery.Owner == rec.Owner && link.Recovery.ReleaseID == rec.ReleaseID && slices.Equal(link.Recovery.Sources, rec.Sources) && link.Repo == j.pr.Repo && link.Number == j.pr.Number && link.MergeSHA == j.pr.MergeSHA && link.HeadSHA == j.pr.HeadSHA && link.BaseBranch == j.pr.BaseBranch
			}) {
				blockers = append(blockers, fmt.Sprintf("%s 복구 이력 미연결 · 동일한 recover-checkpoints 요청을 재시도하세요", src.CaseID))
				continue
			}
			proof = append(proof, delivery.RecoveryEvidence{CaseID: src.CaseID, Owner: rec.Owner, Repo: j.pr.Repo, Number: j.pr.Number, BaseBranch: j.pr.BaseBranch, Base: src.Base, Head: src.Head, Merge: j.pr.MergeSHA, Candidate: rec.Candidate})
		}
	}
	items = filterReleasePRItemsByBranch(items, rel)
	rep := &delivery.ReleasePRReport{
		BranchHeadSHA: branchHead,
		Recoveries:    proof,
		ScopeBlockers: blockers,
		ReferenceURLs: slices.Sorted(maps.Keys(referenceURLs)),
		PullRequests:  items,
		AllMerged:     len(items) > 0 && len(blockers) == 0,
		CheckedAt:     time.Now().UTC(),
	}
	for _, it := range items {
		if it.Merged && it.Error == "" {
			rep.MergedCount++
			continue
		}
		rep.AllMerged = false
		if it.State == "open" {
			rep.OpenCount++
			if it.Mergeable != nil && !*it.Mergeable {
				rep.ConflictCount++
			}
		}
	}
	return rep
}

func firstNonEmptyString(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// A linked open release-to-base back-merge is not an implementation PR.
// Keep pinned, merged, unreadable and unmatched PRs subject to all release guards.
func filterReleasePRItemsByBranch(items []delivery.ReleasePRStatus, rel delivery.Release) []delivery.ReleasePRStatus {
	releaseBranch, baseBranch := rel.EffectiveReleaseBranch(), rel.EffectiveBaseBranch()
	if releaseBranch == "" || len(items) == 0 {
		return items
	}
	hasMatchingBranch := make(map[string]bool)
	scopeKey := func(it delivery.ReleasePRStatus) string {
		return strings.ToLower(strings.TrimSpace(it.CaseID)) + "|" + strings.ToLower(strings.TrimSpace(it.Repo))
	}
	for _, it := range items {
		if it.Error == "" && strings.TrimSpace(it.BaseBranch) == releaseBranch && strings.HasPrefix(it.HeadBranch, "nerv/") {
			hasMatchingBranch[scopeKey(it)] = true
		}
	}
	if len(hasMatchingBranch) == 0 {
		return items
	}
	filtered := make([]delivery.ReleasePRStatus, 0, len(items))
	for _, it := range items {
		base := strings.TrimSpace(it.BaseBranch)
		head := strings.TrimSpace(it.HeadBranch)
		approvedHead := head == releaseBranch || strings.HasPrefix(head, rel.Policy.BranchPrefix()) && delivery.ValidReleasePair(head, base)
		onlyMismatch := it.Error == "" || it.Error == branchMismatch(base, releaseBranch).Error()
		isExternalHead := approvedHead && onlyMismatch && it.State == "open" && it.PinnedHeadSHA == "" && it.BaseMismatch && it.HeadSHA != ""
		if hasMatchingBranch[scopeKey(it)] && isExternalHead && base != "" && base == baseBranch && base != releaseBranch {
			continue
		}
		filtered = append(filtered, it)
	}
	return filtered
}
