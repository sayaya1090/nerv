package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

var (
	githubPRURLRe = regexp.MustCompile(`https?://github\.com/([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+)/pull/(\d+)`)
	githubPRRefRe = regexp.MustCompile(`(?i)^github:([^/\s#]+/[^/\s#]+)#(\d+)$`)
	gitlabMRURLRe = regexp.MustCompile(`https?://[^/\s]+/([A-Za-z0-9_.-]+(?:/[A-Za-z0-9_.-]+)+)/-/merge_requests/(\d+)`)
	gitlabMRRefRe = regexp.MustCompile(`(?i)^gitlab:([A-Za-z0-9_.-]+(?:/[A-Za-z0-9_.-]+)+)!(\d+)$`)
)

// ReleaseProgressEvent reports real-time step progress for long-running release operations.
type ReleaseProgressEvent struct {
	Zone        zone.Zone
	WorkspaceID string
	ReleaseID   string
	Current     int
	Total       int
	Label       string
}

// MaxAutoConflictResolveRetries caps automatic conflict-resolution + re-merge attempts
// per (release, PR) pair to prevent infinite loops.
const MaxAutoConflictResolveRetries = 2

// ConflictResolveStatus declares the outcome of an automatic PR conflict-resolution attempt.
type ConflictResolveStatus string

const (
	ConflictResolveAutoMerged   ConflictResolveStatus = "auto_merged"
	ConflictResolveDelegated    ConflictResolveStatus = "delegated"
	ConflictResolveLimitReached ConflictResolveStatus = "limit_reached"
	ConflictResolveFailed       ConflictResolveStatus = "failed"
)

// Valid reports whether s is a recognized ConflictResolveStatus enum value.
func (s ConflictResolveStatus) Valid() bool {
	switch s {
	case ConflictResolveAutoMerged, ConflictResolveDelegated, ConflictResolveLimitReached, ConflictResolveFailed:
		return true
	default:
		return false
	}
}

// ConflictResolvingPR reports the automatic conflict-resolution action taken for a conflicted PR.
type ConflictResolvingPR struct {
	CaseID          string                `json:"case_id"`
	Repo            string                `json:"repo,omitempty"`
	Number          int                   `json:"number"`
	URL             string                `json:"url,omitempty"`
	Status          ConflictResolveStatus `json:"status"`
	HeadBranch      string                `json:"head_branch,omitempty"`
	BaseBranch      string                `json:"base_branch,omitempty"`
	ConflictedFiles []string              `json:"conflicted_files,omitempty"`
	SeatID          string                `json:"seat_id,omitempty"`
	RequestID       string                `json:"request_id,omitempty"`
	Queued          bool                  `json:"queued,omitempty"`
	Attempt         int                   `json:"attempt,omitempty"`
	Message         string                `json:"message,omitempty"`
}

// MergeReleasePRsRequest requests merging one or all open Pull Requests belonging to a Release's included cases.
type MergeReleasePRsRequest struct {
	Repo                 string                                                                      `json:"repo,omitempty"`
	PRNumber             int                                                                         `json:"pr_number,omitempty"`          // 0 merges all open PRs in the release
	MergeMethod          delivery.PRMergeMethod                                                      `json:"merge_method,omitempty"`       // "squash" (default) | "merge" | "rebase"
	ExpectedHeadSHA      string                                                                      `json:"expected_head_sha,omitempty"`  // optional HEAD SHA guard for single-PR merge
	ExpectedHeadSHAs     map[string]string                                                           `json:"expected_head_shas,omitempty"` // optional map["owner/repo#num" | "#num"] -> expected HEAD SHA
	AutoResolveConflicts *bool                                                                       `json:"auto_resolve_conflicts,omitempty"`
	ActorID              string                                                                      `json:"-"`
	SkipTestDispatch     bool                                                                        `json:"-"`
	OnProgress           func(ReleaseProgressEvent)                                                  `json:"-"`
	OnConflictResolve    func(ctx context.Context, releaseID string, pr delivery.ReleasePRStatus) ConflictResolvingPR `json:"-"`
}

// AutoMergeOptions customizes progress reporting and automatic conflict resolution during AutoMergeReleasePRs.
type AutoMergeOptions struct {
	AutoResolveConflicts *bool
	RequireCIPassed      bool
	OnProgress           func(ReleaseProgressEvent)
	OnConflictResolve    func(ctx context.Context, releaseID string, pr delivery.ReleasePRStatus) ConflictResolvingPR
}

// AutoMergeSkipReason declares why an open PR was skipped during automatic release PR merging.
type AutoMergeSkipReason string

const (
	AutoMergeSkipConflict       AutoMergeSkipReason = "conflict"
	AutoMergeSkipDraft          AutoMergeSkipReason = "draft"
	AutoMergeSkipCIFailed       AutoMergeSkipReason = "ci_failed"
	AutoMergeSkipCIPending      AutoMergeSkipReason = "ci_pending"
	AutoMergeSkipBranchMismatch AutoMergeSkipReason = "branch_mismatch"
	AutoMergeSkipError          AutoMergeSkipReason = "error"
)

// Valid reports whether r is a recognized AutoMergeSkipReason enum value.
func (r AutoMergeSkipReason) Valid() bool {
	switch r {
	case AutoMergeSkipConflict, AutoMergeSkipDraft, AutoMergeSkipCIFailed, AutoMergeSkipCIPending, AutoMergeSkipBranchMismatch, AutoMergeSkipError:
		return true
	default:
		return false
	}
}

// AutoMergeSkippedPR records an open PR that was skipped during automatic merge on release creation
// (e.g. merge conflict, draft PR, CI failure/pending, branch mismatch, or connector error) so the release still succeeds safely.
type AutoMergeSkippedPR struct {
	CaseID string              `json:"case_id,omitempty"`
	Repo   string              `json:"repo"`
	Number int                 `json:"number"`
	URL    string              `json:"url,omitempty"`
	Reason AutoMergeSkipReason `json:"reason"`
	Detail string              `json:"detail,omitempty"`
}

// AutoMergeReleasePRsResult summarizes automatic PR merging performed right after PlanRelease.
type AutoMergeReleasePRsResult struct {
	Attempted         bool                  `json:"attempted"`
	MergedCount       int                   `json:"merged_count"`
	Merged            []MergedPRItem        `json:"merged,omitempty"`
	ConflictPRs       []AutoMergeSkippedPR  `json:"conflict_prs,omitempty"`
	ConflictResolving []ConflictResolvingPR `json:"conflict_resolving,omitempty"`
	SkippedPRs        []AutoMergeSkippedPR  `json:"skipped_prs,omitempty"`
	CandidateSHA      string                `json:"candidate_sha,omitempty"`
	TestsChecked      bool                  `json:"tests_checked,omitempty"`
	TestDispatchError string                `json:"test_dispatch_error,omitempty"`
	Summary           string                `json:"summary,omitempty"`
}

// MergedPRItem summarizes the merge outcome of a single Pull Request.
type MergedPRItem struct {
	CaseID        string `json:"case_id"`
	Connector     string `json:"connector"`
	Number        int    `json:"number"`
	URL           string `json:"url,omitempty"`
	Merged        bool   `json:"merged"`
	MergeSHA      string `json:"merge_sha,omitempty"`
	BranchDeleted bool   `json:"branch_deleted,omitempty"`
	Error         string `json:"error,omitempty"`
}

// MergeReleasePRsResult reports the merged PRs, refreshed candidate_sha, and updated PR status report.
type MergeReleasePRsResult struct {
	Release           delivery.Release          `json:"release"`
	Merged            []MergedPRItem            `json:"merged"`
	ConflictResolving []ConflictResolvingPR     `json:"conflict_resolving,omitempty"`
	CandidateSHA      string                    `json:"candidate_sha,omitempty"`
	UpdatedSHA        bool                      `json:"updated_sha"`
	PRReport          *delivery.ReleasePRReport `json:"pr_report,omitempty"`
	TestsChecked      bool                      `json:"tests_checked,omitempty"`
	TestDispatchError string                    `json:"test_dispatch_error,omitempty"`
}

func isPRConflictError(err error) bool {
	if err == nil {
		return false
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "conflict") ||
		strings.Contains(lower, "충돌") ||
		strings.Contains(lower, "not mergeable") ||
		strings.Contains(lower, "409")
}

// RecordAutoConflictResolveAttempt increments and checks the automatic conflict-resolution
// retry counter for a (release, PR) pair against MaxAutoConflictResolveRetries.
func (s *Service) RecordAutoConflictResolveAttempt(releaseID, caseID string, prNumber int) (int, bool) {
	key := fmt.Sprintf("%s|%s#%d", strings.TrimSpace(releaseID), strings.TrimSpace(caseID), prNumber)
	s.conflictRetryMu.Lock()
	defer s.conflictRetryMu.Unlock()
	if s.conflictRetryCounts == nil {
		s.conflictRetryCounts = make(map[string]int)
	}
	next := s.conflictRetryCounts[key] + 1
	if next > MaxAutoConflictResolveRetries {
		return next, false
	}
	s.conflictRetryCounts[key] = next
	return next, true
}

// RegisterPendingReleaseRemerge records that caseID is undergoing delegated conflict resolution
// for releaseID and should trigger an automatic PR re-merge once resolved and pushed.
func (s *Service) RegisterPendingReleaseRemerge(caseID, releaseID string, mergeMethod delivery.PRMergeMethod, actorID string) {
	s.RegisterPendingReleaseRemergeSpec(caseID, PendingReleaseRemerge{
		Kind:        RemergeKindReleasePRs,
		ReleaseID:   releaseID,
		MergeMethod: mergeMethod,
		ActorID:     actorID,
	})
}

// RegisterPendingReleaseRemergeSpec records a typed pending re-merge action (case PRs, back-merge,
// or forward-merge) keyed by the conflict-resolution case ID.
func (s *Service) RegisterPendingReleaseRemergeSpec(caseID string, spec PendingReleaseRemerge) {
	caseID = strings.TrimSpace(caseID)
	spec.ReleaseID = strings.TrimSpace(spec.ReleaseID)
	if caseID == "" || spec.ReleaseID == "" {
		return
	}
	if spec.Kind == "" {
		spec.Kind = RemergeKindReleasePRs
	}
	spec.TargetReleaseID = strings.TrimSpace(spec.TargetReleaseID)
	spec.Connector = strings.TrimSpace(spec.Connector)
	spec.HeadBranch = strings.TrimSpace(spec.HeadBranch)
	spec.BaseBranch = strings.TrimSpace(spec.BaseBranch)
	if parsed, err := delivery.ParsePRMergeMethod(string(spec.MergeMethod)); err == nil {
		spec.MergeMethod = parsed
	} else {
		spec.MergeMethod = delivery.PRMergeMethodSquash
	}
	spec.ActorID = strings.TrimSpace(spec.ActorID)
	s.conflictRetryMu.Lock()
	defer s.conflictRetryMu.Unlock()
	if s.pendingRemerges == nil {
		s.pendingRemerges = make(map[string]PendingReleaseRemerge)
	}
	s.pendingRemerges[caseID] = spec
}

// ConsumePendingReleaseRemerge removes and returns any pending automatic re-merge for caseID.
func (s *Service) ConsumePendingReleaseRemerge(caseID string) (PendingReleaseRemerge, bool) {
	caseID = strings.TrimSpace(caseID)
	if caseID == "" {
		return PendingReleaseRemerge{}, false
	}
	s.conflictRetryMu.Lock()
	defer s.conflictRetryMu.Unlock()
	if s.pendingRemerges == nil {
		return PendingReleaseRemerge{}, false
	}
	p, ok := s.pendingRemerges[caseID]
	if ok {
		delete(s.pendingRemerges, caseID)
	}
	return p, ok
}

// collectCasePullRequests gathers structured PR metadata from a Case, falling back to
// external PR refs/URLs for backwards compatibility.
func collectCasePullRequests(c *caseflow.Case) []caseflow.CasePullRequest {
	if c == nil {
		return nil
	}
	var out []caseflow.CasePullRequest
	seen := make(map[string]bool)
	addPR := func(pr caseflow.CasePullRequest) {
		if pr.Number <= 0 {
			return
		}
		key := fmt.Sprintf("%s#%d", strings.ToLower(strings.TrimSpace(pr.Repo)), pr.Number)
		if pr.Repo == "" && pr.Connector != "" {
			key = fmt.Sprintf("conn:%s#%d", strings.ToLower(strings.TrimSpace(pr.Connector)), pr.Number)
		}
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, pr)
	}
	for _, pr := range c.PullRequests {
		addPR(pr)
	}
	for _, ref := range c.ExternalPRRefs {
		trimmedRef := strings.TrimSpace(ref)
		if m := githubPRRefRe.FindStringSubmatch(trimmedRef); len(m) == 3 {
			if num, err := strconv.Atoi(m[2]); err == nil && num > 0 {
				url := ""
				if c.ExternalPRURLs != nil {
					url = strings.TrimSpace(c.ExternalPRURLs[ref])
				}
				if url == "" {
					url = fmt.Sprintf("https://github.com/%s/pull/%d", m[1], num)
				}
				addPR(caseflow.CasePullRequest{
					Repo:   m[1],
					Number: num,
					URL:    url,
				})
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
		if m := githubPRURLRe.FindStringSubmatch(trimmedURL); len(m) == 3 {
			if num, err := strconv.Atoi(m[2]); err == nil && num > 0 {
				addPR(caseflow.CasePullRequest{
					Repo:   m[1],
					Number: num,
					URL:    trimmedURL,
					Title:  strings.TrimSpace(ref),
				})
			}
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
		if !ok {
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
		names := make([]string, 0, len(snap))
		for n := range snap {
			names = append(names, n)
		}
		slices.Sort(names)
		for _, n := range names {
			if allowed != nil && !allowed[n] {
				continue
			}
			conn := snap[n]
			ops, ok := conn.(port.GitHubOperations)
			if !ok {
				continue
			}
			if strings.EqualFold(strings.TrimSpace(conn.Target()), slug) {
				return conn, ops, true
			}
		}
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

// InspectReleasePRsWithCases inspects live Pull Request states in parallel using optional preloaded cases
// to avoid redundant ledger disk replays across multiple releases.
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

func (s *Service) InspectReleasePRsWithCases(ctx context.Context, rel delivery.Release, preloaded map[string]*caseflow.Case) *delivery.ReleasePRReport {
	if len(rel.IncludedCases) == 0 {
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
	seenGlobal := make(map[string]bool)
	for _, cid := range rel.IncludedCases {
		var c *caseflow.Case
		if preloaded != nil {
			c = preloaded[cid]
		}
		if c == nil {
			var err error
			c, err = s.LoadCase(ctx, cid)
			if err != nil || c == nil {
				continue
			}
		}
		if rel.Zone == zone.Open && c.Zone != zone.Open {
			continue
		}
		prs := collectCasePullRequests(c)
		if len(prs) == 0 {
			for _, entry := range s.CaseAgentOutputsForLoaded(c, c.Zone, nil) {
				for _, match := range githubPRURLRe.FindAllStringSubmatch(entry.Excerpt, -1) {
					referenceURLs["https://github.com/"+match[1]+"/pull/"+match[2]] = true
				}
			}
		}
		for _, pr := range prs {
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
			dedupKey := fmt.Sprintf("%s#%d", strings.ToLower(strings.TrimSpace(pr.Repo)), pr.Number)
			if pr.Repo == "" {
				dedupKey = fmt.Sprintf("conn:%s#%d", strings.ToLower(strings.TrimSpace(pr.Connector)), pr.Number)
			}
			if seenGlobal[dedupKey] {
				continue
			}
			seenGlobal[dedupKey] = true
			jobs = append(jobs, prJob{caseID: c.ID, pr: pr, conn: conn, ops: ops, ok: ok})
		}
	}
	if len(jobs) == 0 && len(referenceURLs) == 0 {
		return nil
	}
	items := make([]delivery.ReleasePRStatus, len(jobs))
	const maxPRConcurrency = 6
	sem := make(chan struct{}, maxPRConcurrency)
	var wg sync.WaitGroup
	for idx, job := range jobs {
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
			if summaryOps, ok := ops.(interface {
				GetPullRequestSummary(ctx context.Context, number int) (port.GitHubPRDetail, error)
			}); ok {
				detail, err = summaryOps.GetPullRequestSummary(ctx, pr.Number)
			} else {
				detail, err = ops.GetPullRequestDetail(ctx, pr.Number)
			}
			if err != nil {
				st.Error = err.Error()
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
				if !detail.Merged && st.HeadSHA != "" && pinned.HeadSHA != "" && !strings.EqualFold(st.HeadSHA, pinned.HeadSHA) {
					st.HeadSHADrifted = true
				}
			}
			st.Draft = detail.Draft
			st.Merged = detail.Merged
			if detail.Merged {
				st.MergeSHA = detail.MergeSHA
			}
			st.Mergeable = detail.Mergeable
			st.State = delivery.NormalizePRState(detail.State, detail.Merged)
			if !detail.Merged && st.State == delivery.PRStateOpen && st.HeadSHA != "" {
				if ciProv, hasCI := conn.(port.CIStatusProvider); hasCI {
					if checks, ciErr := ciProv.FetchCommitCIStatus(ctx, st.HeadSHA, nil); ciErr == nil {
						st.CIStatus, st.CISummary = summarizePRCI(checks)
					}
				}
			}
			items[i] = st
		}(idx, job)
	}
	wg.Wait()
	if len(items) == 0 && len(referenceURLs) == 0 {
		return nil
	}
	rep := &delivery.ReleasePRReport{
		ReferenceURLs: slices.Sorted(maps.Keys(referenceURLs)),
		PullRequests:  items,
		AllMerged:     len(items) > 0,
		CheckedAt:     time.Now().UTC(),
	}
	for _, it := range items {
		if it.Merged {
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
	if err := s.checkZoneAllowedByTier(rel.Zone); err != nil {
		return MergeReleasePRsResult{}, err
	}
	if !rel.State.CanDeploy() {
		return MergeReleasePRsResult{}, fmt.Errorf("%w: %s is %s", ErrReleaseFinalized, releaseID, rel.State)
	}

	prRep := s.InspectReleasePRs(ctx, rel)
	if prRep == nil || len(prRep.PullRequests) == 0 {
		return MergeReleasePRsResult{}, errors.New("이 릴리즈의 포함 케이스에 연결된 PR이 없습니다")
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
		if pr.Error != "" {
			return MergeReleasePRsResult{}, fmt.Errorf("%s#%d: %s", pr.Repo, pr.Number, pr.Error)
		}
		if pr.Merged || pr.State == "open" {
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

	// Pre-validate targets (scope, pinned HEAD SHA lock, mergeability, connector permissions) before mutating GitHub state.
	for i, pr := range targets {
		if !slices.Contains(rel.IncludedCases, pr.CaseID) {
			return MergeReleasePRsResult{}, fmt.Errorf("%w: PR #%d (%s)는 릴리즈 %s의 포함 케이스 범위에 속하지 않습니다", delivery.ErrPROutOfScope, pr.Number, pr.CaseID, releaseID)
		}
		if len(allowedRepos) > 0 && !allowedRepos[strings.ToLower(strings.TrimSpace(pr.Repo))] {
			return MergeReleasePRsResult{}, fmt.Errorf("%w: %s#%d (%s)는 릴리즈 %s의 대상 저장소 범위에 속하지 않습니다", delivery.ErrPROutOfScope, pr.Repo, pr.Number, pr.CaseID, releaseID)
		}
		if pr.Merged {
			continue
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
			return MergeReleasePRsResult{}, fmt.Errorf("%w: %s#%d (%s)의 현재 HEAD SHA(%s)가 기대 SHA(%s)와 다릅니다 — 추가 커밋을 재검토한 뒤 다시 시도하세요",
				delivery.ErrPRHeadSHAMismatch, pr.Repo, pr.Number, pr.CaseID, shortSHALabel(pr.HeadSHA), shortSHALabel(expectedSHA))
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
	defaultBranch := s.ResolveDefaultBranchForRepo(rel.TargetRepoID)
	if p, ok := s.GetProject(rel.ProjectID, rel.Zone); ok && p.DefaultBranch != "" {
		defaultBranch = p.DefaultBranch
	}
	releaseBranch := rel.EffectiveReleaseBranch()
	branch := releaseBranch
	if branch == "" {
		branch = defaultBranch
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

	triggerConflictResolve := func(pr delivery.ReleasePRStatus) (ConflictResolvingPR, bool) {
		attempt, allowed := s.RecordAutoConflictResolveAttempt(releaseID, pr.CaseID, pr.Number)
		if !allowed {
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
		cr := req.OnConflictResolve(ctx, releaseID, pr)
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
	candidateBranch := branch
	for idx, pr := range targets {
		baseBr := strings.TrimSpace(pr.BaseBranch)
		matchesReleaseBranch := releaseBranch != "" && strings.EqualFold(baseBr, releaseBranch)
		matchesDefaultBranch := defaultBranch != "" && strings.EqualFold(baseBr, defaultBranch)
		candidateTarget := deployConn != nil && deployConn.Provider() == "github" && strings.EqualFold(pr.Repo, deployConn.Target()) && (matchesReleaseBranch || matchesDefaultBranch)
		if candidateTarget {
			if matchesReleaseBranch {
				candidateBranch = releaseBranch
			} else if matchesDefaultBranch {
				candidateBranch = defaultBranch
			}
		}
		if pr.Merged {
			if candidateTarget {
				targetMergeSHAs = append(targetMergeSHAs, pr.MergeSHA)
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
		mRes, mErr := ops.MergePullRequest(ctx, pr.Number, port.GitHubPRMergeRequest{
			MergeMethod: string(method),
			SHA:         pr.HeadSHA,
		})
		if mErr == nil && (!mRes.Merged || mRes.SHA == "") {
			mErr = fmt.Errorf("PR #%d: unconfirmed merge: %s", pr.Number, mRes.Message)
		}
		if mErr != nil && autoResolve && isPRConflictError(mErr) && !preConflicted[idx] {
			cr, canRetryNow := triggerConflictResolve(pr)
			if canRetryNow {
				mRes, mErr = ops.MergePullRequest(ctx, pr.Number, port.GitHubPRMergeRequest{
					MergeMethod: string(method),
				})
				if mErr == nil && (!mRes.Merged || mRes.SHA == "") {
					mErr = fmt.Errorf("PR #%d: unconfirmed merge: %s", pr.Number, mRes.Message)
				}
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
		if mRes.Merged && strings.HasPrefix(strings.TrimSpace(pr.HeadBranch), "nerv/") {
			if deleter, ok := ops.(interface {
				DeleteBranch(ctx context.Context, branch string) error
			}); ok {
				if dErr := deleter.DeleteBranch(ctx, pr.HeadBranch); dErr == nil {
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
	// Only recover a linked merge that is still the deployment branch tip.
	reportProgress(doneSteps, "대상 브랜치 HEAD 및 candidate_sha 갱신 중…")
	if len(targetMergeSHAs) > 0 {
		reader, ok := deployConn.(interface {
			BranchHead(context.Context, string) (string, error)
		})
		if !ok {
			return MergeReleasePRsResult{}, errors.New("deployment connector cannot verify the merged branch")
		}
		head, err := reader.BranchHead(ctx, candidateBranch)
		if err != nil {
			return MergeReleasePRsResult{}, errors.Join(firstErr, err)
		}
		if head != "" && slices.Contains(targetMergeSHAs, head) {
			latestMergeSHA = head
		} else {
			firstErr = errors.Join(firstErr, fmt.Errorf("cannot recover candidate: branch %s does not point to a selected merge", candidateBranch))
		}
	}
	updatedRel := rel
	updatedSHA := false
	if latestMergeSHA != "" && latestMergeSHA != strings.TrimSpace(rel.Deployment.CandidateSHA) {
		if patched, pErr := s.UpdateReleasePlan(ctx, releaseID, ReleasePlanPatch{
			CandidateSHA:       &latestMergeSHA,
			expectedDeployment: &rel.Deployment,
		}); pErr == nil {
			updatedRel = patched
			updatedSHA = true
		} else {
			firstErr = errors.Join(firstErr, fmt.Errorf("PR Merge는 완료되었으나 candidate_sha 갱신 실패: %w", pErr))
		}
	}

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
			if repoPath := s.ConfiguredRepoPath(relZone, repoID); repoPath != "" && isHexCommitSHA(latestMergeSHA) && isHexCommitSHA(fetchedRef) {
				_, err := s.SyncRepoDocsToHubAtRef(bgCtx, relZone, wsID, repoPath, latestMergeSHA, caseID, "nerv-pr-sync", nil)
				if err != nil {
					log.Printf("release %s: sync docs at %s: %v", releaseID, latestMergeSHA, err)
				}
			}
		}(updatedRel.Zone, updatedRel.WorkspaceID, updatedRel.TargetRepoID, branch, deployCaseID)
	}

	refreshedPRs := s.InspectReleasePRs(ctx, updatedRel)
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
	if !ok {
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
		if !pr.Merged && pr.State == "open" {
			openCount++
		}
	}
	if openCount == 0 {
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
		if expectedReleaseBranch != "" && strings.TrimSpace(pr.BaseBranch) != "" && !strings.EqualFold(strings.TrimSpace(pr.BaseBranch), expectedReleaseBranch) {
			res.SkippedPRs = append(res.SkippedPRs, AutoMergeSkippedPR{
				CaseID: pr.CaseID, Repo: pr.Repo, Number: pr.Number, URL: pr.URL,
				Reason: "branch_mismatch",
				Detail: fmt.Sprintf("PR base branch %q does not match release branch %q", pr.BaseBranch, expectedReleaseBranch),
			})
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
			Repo:                 pr.Repo,
			PRNumber:             pr.Number,
			MergeMethod:          method,
			AutoResolveConflicts: &autoResolveFalse,
			ActorID:              actorID,
			SkipTestDispatch:     true,
		})
		if mErr != nil {
			if isPRConflictError(mErr) {
				if handleConflict(pr, mErr.Error()) {
					mRes, mErr = s.MergeReleasePRs(ctx, releaseID, MergeReleasePRsRequest{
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
