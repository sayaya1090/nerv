package app

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

var (
	githubPRPathRe = regexp.MustCompile(`^/([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+)/pull/([1-9][0-9]*)/?$`)
	githubPRURLRe  = regexp.MustCompile(`https?://[^\s/]+/[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+/pull/[0-9]+`)
	githubPRRefRe  = regexp.MustCompile(`(?i)^github:([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+)#([1-9][0-9]*)$`)
	gitlabMRURLRe  = regexp.MustCompile(`^https?://[^/@?#\s]+/([A-Za-z0-9_.-]+(?:/[A-Za-z0-9_.-]+)+)/-/merge_requests/([1-9][0-9]*)/?$`)
	gitlabMRRefRe  = regexp.MustCompile(`(?i)^gitlab:([A-Za-z0-9_.-]+(?:/[A-Za-z0-9_.-]+)+)!(\d+)$`)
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
	ConflictResolveRecheck      ConflictResolveStatus = "recheck"
	ConflictResolveAutoMerged   ConflictResolveStatus = "auto_merged"
	ConflictResolveDelegated    ConflictResolveStatus = "delegated"
	ConflictResolveLimitReached ConflictResolveStatus = "limit_reached"
	ConflictResolveFailed       ConflictResolveStatus = "failed"
)

// Valid reports whether s is a recognized ConflictResolveStatus enum value.
func (s ConflictResolveStatus) Valid() bool {
	switch s {
	case ConflictResolveRecheck, ConflictResolveAutoMerged, ConflictResolveDelegated, ConflictResolveLimitReached, ConflictResolveFailed:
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
	readbackOnly         bool
	automatic            bool
	requireCI            bool
	Repo                 string                                                                                       `json:"repo,omitempty"`
	PRNumber             int                                                                                          `json:"pr_number,omitempty"`          // 0 merges all open PRs in the release
	MergeMethod          delivery.PRMergeMethod                                                                       `json:"merge_method,omitempty"`       // "squash" (default) | "merge" | "rebase"
	ExpectedHeadSHA      string                                                                                       `json:"expected_head_sha,omitempty"`  // optional HEAD SHA guard for single-PR merge
	ExpectedHeadSHAs     map[string]string                                                                            `json:"expected_head_shas,omitempty"` // optional map["owner/repo#num" | "#num"] -> expected HEAD SHA
	AutoResolveConflicts *bool                                                                                        `json:"auto_resolve_conflicts,omitempty"`
	ActorID              string                                                                                       `json:"-"`
	SkipTestDispatch     bool                                                                                         `json:"-"`
	OnProgress           func(ReleaseProgressEvent)                                                                   `json:"-"`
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
