package delivery

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/releasecontract"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

// MilestoneStatus tracks each scheduled test phase of a Release.
type MilestoneStatus string

const (
	MilestonePending MilestoneStatus = "pending"
	MilestoneRunning MilestoneStatus = "running"
	MilestonePassed  MilestoneStatus = "passed"
	MilestoneBlocked MilestoneStatus = "blocked"
	MilestoneFailed  MilestoneStatus = "failed"
	MilestoneWaived  MilestoneStatus = "waived"
)

func (ms MilestoneStatus) Valid() bool {
	switch ms {
	case MilestonePending, MilestoneRunning, MilestonePassed, MilestoneFailed, MilestoneBlocked, MilestoneWaived:
		return true
	default:
		return false
	}
}

// MilestoneMode declares how a release verification milestone is executed or satisfied.
type MilestoneMode string

const (
	MilestoneModeManual    MilestoneMode = "manual"
	MilestoneModeCIAuto    MilestoneMode = "ci_auto"
	MilestoneModeScript    MilestoneMode = "script"
	MilestoneModeAgentAuto MilestoneMode = "agent_auto"
)

// Valid reports whether m is a recognized MilestoneMode enum value.
func (m MilestoneMode) Valid() bool {
	switch m {
	case MilestoneModeManual, MilestoneModeCIAuto, MilestoneModeScript, MilestoneModeAgentAuto:
		return true
	default:
		return false
	}
}

// NormalizeMilestoneMode maps raw/empty milestone mode strings onto a canonical MilestoneMode.
func NormalizeMilestoneMode(raw string) MilestoneMode {
	switch MilestoneMode(strings.ToLower(strings.TrimSpace(raw))) {
	case MilestoneModeCIAuto:
		return MilestoneModeCIAuto
	case MilestoneModeScript:
		return MilestoneModeScript
	case MilestoneModeAgentAuto:
		return MilestoneModeAgentAuto
	default:
		return MilestoneModeManual
	}
}

// TestMilestone represents one scheduled test or audit gate on the Release calendar.
type TestEvidence struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	Unit  string `json:"unit,omitempty"`
	URL   string `json:"url,omitempty"`
}

type TestPlanReview struct {
	CandidateSHA string `json:"candidate_sha"`
	Baseline     string `json:"baseline"`
}

type ChecklistItem struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Checked   bool   `json:"checked"`
	CheckedBy string `json:"checked_by,omitempty"`
	CheckedAt string `json:"checked_at,omitempty"`
}

type MilestoneComment struct {
	ID        string `json:"id"`
	Author    string `json:"author"`
	Text      string `json:"text"`
	CreatedAt string `json:"created_at"`
}

type MilestoneAttachment struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	URL     string `json:"url"`
	AddedBy string `json:"added_by,omitempty"`
	AddedAt string `json:"added_at,omitempty"`
}

type MilestoneCompletion struct {
	CompletionKind   string `json:"completion_kind,omitempty"`
	CompletionActor  string `json:"completion_actor,omitempty"`
	CompletionReason string `json:"completion_reason,omitempty"`
	RemainingTodos   *int   `json:"remaining_todos,omitempty"`
	RemainingChecks  *int   `json:"remaining_checks,omitempty"`
}

type TestMilestone struct {
	// Pinned from the registered project at creation or explicit manager revalidation.
	RecoveryOnly     bool              `json:"recovery_only,omitempty"`
	PublicationScope *PublicationScope `json:"publication_scope,omitempty"`
	VerificationHold *VerificationHold `json:"verification_hold,omitempty"`
	DeploymentProof  *DeploymentProof  `json:"deployment_proof,omitempty"`
	DefectRef        string            `json:"defect_ref,omitempty"`

	VerificationRecovery string `json:"verification_recovery,omitempty"`
	MilestoneCompletion
	Report                 string                `json:"report,omitempty"`
	PublishArtifact        string                `json:"publish_artifact,omitempty"`
	Required               []TestRequirement     `json:"required,omitempty"`
	Covers                 []string              `json:"covers,omitempty"`
	Evidence               []TestEvidence        `json:"evidence,omitempty"`
	Checklist              []ChecklistItem       `json:"checklist,omitempty"`
	Labels                 []string              `json:"labels,omitempty"`
	Comments               []MilestoneComment    `json:"comments,omitempty"`
	Attachments            []MilestoneAttachment `json:"attachments,omitempty"`
	DueDate                string                `json:"due_date,omitempty"`
	VerifyWith             string                `json:"verify_with,omitempty"`
	Trigger                MilestoneTrigger      `json:"trigger,omitempty"`
	Workflow               string                `json:"workflow,omitempty"`
	Script                 string                `json:"script,omitempty"`
	ScriptArgs             []string              `json:"script_args,omitempty"`
	Detached               bool                  `json:"detached,omitempty"`
	Environment            string                `json:"environment,omitempty"`
	TestKind               string                `json:"test_kind,omitempty"`
	RequiredJobs           map[string]string     `json:"required_jobs,omitempty"`
	WorkflowInputs         map[string]string     `json:"workflow_inputs,omitempty"`
	TargetRepo             string                `json:"target_repo,omitempty"`
	VerifiedSHA            string                `json:"verified_sha,omitempty"`
	VerifiedRepo           string                `json:"verified_repo,omitempty"`
	VerifiedEnvironment    string                `json:"verified_environment,omitempty"`
	VerifiedArtifactID     string                `json:"verified_artifact_id,omitempty"`
	VerifiedArtifactDigest string                `json:"verified_artifact_digest,omitempty"`

	MilestoneID        string          `json:"milestone_id"`
	StageID            string          `json:"stage_id,omitempty"`
	Mode               MilestoneMode   `json:"mode,omitempty"` // MilestoneModeManual | MilestoneModeCIAuto | MilestoneModeScript | MilestoneModeAgentAuto
	VerificationCaseID string          `json:"verification_case_id,omitempty"`
	Title              string          `json:"title"`
	OwnerSeat          string          `json:"owner_seat,omitempty"`
	PlannedDate        string          `json:"planned_date"`
	CompletedAt        string          `json:"completed_at,omitempty"`
	Status             MilestoneStatus `json:"status"`
	WaiveDecisionID    string          `json:"waive_decision_id,omitempty"` // required when Status == waived
	ArtifactURI        string          `json:"artifact_uri,omitempty"`
	Note               string          `json:"note,omitempty"`
	FailureSummary     string          `json:"failure_summary,omitempty"`
	FailureLog         string          `json:"failure_log,omitempty"`
}

// ReleaseState tracks the end-to-end release train lifecycle.
type ReleaseState string

const (
	ReleasePlanning       ReleaseState = "planning"
	ReleaseCodeFreeze     ReleaseState = "code_freeze"
	ReleaseTesting        ReleaseState = "testing"
	ReleaseReadyForDeploy ReleaseState = "ready_for_deploy"
	ReleaseDeploying      ReleaseState = "deploying"
	ReleaseDeployFailed   ReleaseState = "deploy_failed"
	ReleaseRollingBack    ReleaseState = "rolling_back"
	ReleaseRollbackFailed ReleaseState = "rollback_failed"
	ReleaseReleased       ReleaseState = "released"
	ReleaseRolledBack     ReleaseState = "rolled_back"
)

// CanUpdateMilestones prevents mutating test milestones on an already finalized Release.
func (rs ReleaseState) CanUpdateMilestones() bool {
	return rs.CanDeploy()
}

// CanDeploy reports whether a Release is in a pre-deployment state eligible to transition to released.
func (rs ReleaseState) CanDeploy() bool {
	switch rs {
	case ReleasePlanning, ReleaseCodeFreeze, ReleaseTesting, ReleaseReadyForDeploy, ReleaseDeployFailed:
		return true
	default:
		return false
	}
}

// CanRollback reports whether a Release has actually been deployed and can be rolled back.
func (rs ReleaseState) CanRollback() bool {
	return rs == ReleaseBackMerging || rs == ReleaseReleased || rs == ReleaseRollbackFailed
}

// VerifiedDecision carries the authenticated Kind, target entity RefID, pinned TargetSHA, CaseID, SelectedOption,
// and single-use consumption state of a resolved DecisionItem so approvals can never be replayed
// across different Releases, CandidateSHAs, Milestones, or DecisionKinds!
type VerifiedDecision struct {
	DecisionID       string `json:"decision_id"`
	CaseID           string `json:"case_id"`
	Kind             string `json:"kind"`
	RefID            string `json:"ref_id"`
	TargetSHA        string `json:"target_sha,omitempty"`
	SelectedOption   string `json:"selected_option"`
	ConsumedByEntity string `json:"consumed_by_entity,omitempty"`
}

// Release coordinates code freeze, test schedules, included Cases/Issues, and deployment sign-off.
type TestDispatch struct {
	State        string    `json:"state,omitempty"`
	RunID        string    `json:"run_id,omitempty"`
	CandidateSHA string    `json:"candidate_sha"`
	PreviousRun  string    `json:"previous_run,omitempty"`
	RequestedAt  time.Time `json:"requested_at"`
}

// PinnedReleasePR locks a concrete Pull Request (case, repo, number, head_sha)
// approved for inclusion in a Release so unreviewed commits pushed after approval
// are blocked fail-closed at merge time.
type PinnedReleasePR struct {
	CaseID    string `json:"case_id,omitempty"`
	Connector string `json:"connector,omitempty"`
	Repo      string `json:"repo"`
	Number    int    `json:"number"`
	HeadSHA   string `json:"head_sha"`
	PinnedAt  string `json:"pinned_at,omitempty"`
}

// NormalizePinnedReleasePRs trims fields and deduplicates pinned PR entries by repo#number.
func NormalizePinnedReleasePRs(in []PinnedReleasePR) []PinnedReleasePR {
	if len(in) == 0 {
		return nil
	}
	out := make([]PinnedReleasePR, 0, len(in))
	seen := make(map[string]int, len(in))
	for _, p := range in {
		item := PinnedReleasePR{
			CaseID:    strings.TrimSpace(p.CaseID),
			Connector: strings.TrimSpace(p.Connector),
			Repo:      strings.TrimSpace(p.Repo),
			Number:    p.Number,
			HeadSHA:   strings.TrimSpace(p.HeadSHA),
			PinnedAt:  strings.TrimSpace(p.PinnedAt),
		}
		if item.Number <= 0 {
			continue
		}
		key := fmt.Sprintf("%s#%d", strings.ToLower(item.Repo), item.Number)
		if idx, exists := seen[key]; exists {
			out[idx] = item
			continue
		}
		seen[key] = len(out)
		out = append(out, item)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

type PublishedTag struct {
	Name       string    `json:"name"`
	Repository string    `json:"repository"`
	ObjectSHA  string    `json:"object_sha"`
	CommitSHA  string    `json:"commit_sha"`
	ObservedAt time.Time `json:"observed_at"`
}

type Release struct {
	Policy             *ReleasePolicy            `json:"release_policy,omitempty"`
	BackMergePolicy    *BackMergePolicy          `json:"back_merge_policy,omitempty"`
	AutoMergePRs       bool                      `json:"auto_merge_prs,omitempty"`
	BackMerge          *BackMergeMilestone       `json:"back_merge_milestone,omitempty"`
	BackMergeCaseID    string                    `json:"back_merge_case_id,omitempty"`
	TestPlanReview     *TestPlanReview           `json:"test_plan_review,omitempty"`
	TestDispatches     map[string]TestDispatch   `json:"test_dispatches,omitempty"`
	WorkspaceID        string                    `json:"workspace_id,omitempty"`
	ProjectID          string                    `json:"project_id,omitempty"`
	TargetIDs          []string                  `json:"target_ids,omitempty"`
	StageStates        map[string]ReleaseState   `json:"stage_states,omitempty"`
	StageRollouts      []StageRollout            `json:"stage_rollouts,omitempty"`
	StageDeployedSHA   map[string]string         `json:"stage_deployed_sha,omitempty"`
	StageStrategies    map[string]DeployStrategy `json:"stage_strategies,omitempty"`
	StageUpstreams     map[string][]string       `json:"stage_upstreams,omitempty"`
	BackMergeRuns      []BackMergeRun            `json:"back_merge_runs,omitempty"`
	DeploymentReceipts []DeploymentReceipt       `json:"deployment_receipts,omitempty"`
	TargetRepoID       string                    `json:"target_repo_id,omitempty"`
	ReleaseBranch      string                    `json:"release_branch,omitempty"`
	BaseBranch         string                    `json:"base_branch,omitempty"`
	ReleaseID          string                    `json:"release_id"`
	Version            string                    `json:"version"`
	Title              string                    `json:"title"`
	Zone               zone.Zone                 `json:"zone"`
	State              ReleaseState              `json:"state"`
	FreezeDate         string                    `json:"freeze_date"`
	ReleaseDate        string                    `json:"release_date"`
	IncludedCases      []string                  `json:"included_cases,omitempty"`
	IncludedIssue      []string                  `json:"included_issues,omitempty"`
	PinnedPRs          []PinnedReleasePR         `json:"pinned_prs,omitempty"`
	TestSchedule       []TestMilestone           `json:"test_schedule"`
	Deployment         DeploymentPlan            `json:"deployment"`
	PublishedTag       *PublishedTag             `json:"published_tag,omitempty"`
	PostDeploy         *PostDeployVerification   `json:"post_deploy,omitempty"`
}

// NormalizeReleaseBranch trims and validates a git branch name for release isolation.
func NormalizeReleaseBranch(raw string) string { return releasecontract.NormalizeReleaseBranch(raw) }

// DefaultReleaseBranch derives a deterministic isolated release branch name (e.g. "release/v0.10.74").
func DefaultReleaseBranch(version, releaseID string) string {
	return defaultBranch("release/", version, releaseID)
}

func defaultBranch(prefix, version, releaseID string) string {
	slug := strings.TrimSpace(version)
	if slug == "" {
		slug = strings.TrimSpace(releaseID)
	}
	slug = strings.ReplaceAll(slug, " ", "-")
	return NormalizeReleaseBranch(prefix + slug)
}

// EffectiveReleaseBranch returns the normalized dedicated branch for this release, if configured.
func (r Release) EffectiveReleaseBranch() string {
	return NormalizeReleaseBranch(r.ReleaseBranch)
}

// EffectiveBaseBranch returns the base branch this release back-merges into upon completion (defaults to "main").
func (r Release) EffectiveBaseBranch() string {
	if b := NormalizeReleaseBranch(r.BaseBranch); b != "" {
		return b
	}
	return "main"
}

// PinnedPRFor returns the pinned PR entry matching (repo, number), if any.
func (r Release) PinnedPRFor(repo string, number int) (PinnedReleasePR, bool) {
	wantRepo := strings.TrimSpace(repo)
	for _, p := range r.PinnedPRs {
		if p.Number != number {
			continue
		}
		pRepo := strings.TrimSpace(p.Repo)
		if pRepo == "" || wantRepo == "" || strings.EqualFold(pRepo, wantRepo) {
			return p, true
		}
	}
	return PinnedReleasePR{}, false
}

type RecoveryEvidence struct {
	CaseID     string `json:"case_id"`
	Owner      string `json:"recovery_case_id"`
	Repo       string `json:"repo"`
	Number     int    `json:"pr_number"`
	BaseBranch string `json:"base_branch"`
	Base       string `json:"base_sha"`
	Head       string `json:"head_sha"`
	Merge      string `json:"merge_sha"`
	Candidate  string `json:"candidate_sha"`
}

// ReadinessReport summarizes whether a Release is safe to deploy and lists human-readable blockers.
type ReadinessReport struct {
	Recoveries       []RecoveryEvidence `json:"checkpoint_recoveries,omitempty"`
	PublicationKind  string             `json:"publication_kind,omitempty"`
	Unverified       []string           `json:"publication_unverified,omitempty"`
	Ready            bool               `json:"ready"`
	MilestonesPassed int                `json:"milestones_passed"`
	MilestonesTotal  int                `json:"milestones_total"`
	Blockers         []string           `json:"blockers"`
}

// PRMergeMethod declares the allowed Pull Request merge strategies.
type PRMergeMethod string

const (
	PRMergeMethodSquash PRMergeMethod = "squash"
	PRMergeMethodMerge  PRMergeMethod = "merge"
	PRMergeMethodRebase PRMergeMethod = "rebase"
)

// Valid reports whether m is a recognized PRMergeMethod enum value.
func (m PRMergeMethod) Valid() bool {
	switch m {
	case PRMergeMethodSquash, PRMergeMethodMerge, PRMergeMethodRebase:
		return true
	default:
		return false
	}
}

// ParsePRMergeMethod normalizes and validates a raw merge method string.
// An empty value defaults to PRMergeMethodSquash.
func ParsePRMergeMethod(raw string) (PRMergeMethod, error) {
	clean := PRMergeMethod(strings.ToLower(strings.TrimSpace(raw)))
	if clean == "" {
		return PRMergeMethodSquash, nil
	}
	if !clean.Valid() {
		return "", fmt.Errorf("unsupported merge_method %q (must be squash, merge, or rebase)", clean)
	}
	return clean, nil
}

// ReleasePRKind distinguishes regular case PRs from release-branch back-merge and forward-merge PRs.
type ReleasePRKind string

const (
	ReleasePRKindCase         ReleasePRKind = ""
	ReleasePRKindBackMerge    ReleasePRKind = "back_merge"
	ReleasePRKindForwardMerge ReleasePRKind = "forward_merge"
)

// Valid reports whether k is a recognized ReleasePRKind enum value.
func (k ReleasePRKind) Valid() bool {
	switch k {
	case ReleasePRKindCase, ReleasePRKindBackMerge, ReleasePRKindForwardMerge:
		return true
	default:
		return false
	}
}

// IsReleaseBranchPR reports whether k represents a release-branch merge PR rather than a case PR.
func (k ReleasePRKind) IsReleaseBranchPR() bool {
	return k == ReleasePRKindBackMerge || k == ReleasePRKindForwardMerge
}

// PRState declares the live lifecycle state of a Pull Request.
type PRState string

const (
	PRStateOpen    PRState = "open"
	PRStateMerged  PRState = "merged"
	PRStateClosed  PRState = "closed"
	PRStateUnknown PRState = "unknown"
)

// Valid reports whether s is a recognized PRState enum value.
func (s PRState) Valid() bool {
	switch s {
	case PRStateOpen, PRStateMerged, PRStateClosed, PRStateUnknown:
		return true
	default:
		return false
	}
}

// NormalizePRState maps a raw provider PR state and merged flag onto a canonical PRState.
func NormalizePRState(raw string, merged bool) PRState {
	if merged {
		return PRStateMerged
	}
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "open", "opened":
		return PRStateOpen
	case "merged":
		return PRStateMerged
	case "closed":
		return PRStateClosed
	default:
		return PRStateUnknown
	}
}

// ReleasePRStatus summarizes the live GitHub/GitLab Pull Request state for an included Case or release branch PR.
type ReleasePRStatus struct {
	BaseMismatch      bool          `json:"base_mismatch,omitempty"`
	IncludedInRelease *bool         `json:"included_in_release,omitempty"`
	Kind              ReleasePRKind `json:"kind,omitempty"`
	ReleaseID         string        `json:"release_id,omitempty"`
	MergeSHA          string        `json:"merge_sha,omitempty"`
	CaseID            string        `json:"case_id"`
	Connector         string        `json:"connector,omitempty"`
	Repo              string        `json:"repo,omitempty"`
	Number            int           `json:"number"`
	Title             string        `json:"title,omitempty"`
	URL               string        `json:"url,omitempty"`
	HeadBranch        string        `json:"head_branch,omitempty"`
	BaseBranch        string        `json:"base_branch,omitempty"`
	HeadSHA           string        `json:"head_sha,omitempty"`
	PinnedHeadSHA     string        `json:"pinned_head_sha,omitempty"`
	HeadSHADrifted    bool          `json:"head_sha_drifted,omitempty"`
	State             PRState       `json:"state"`
	Draft             bool          `json:"draft,omitempty"`
	Merged            bool          `json:"merged"`
	Mergeable         *bool         `json:"mergeable,omitempty"`
	CIStatus          CIStatusState `json:"ci_status,omitempty"`
	CISummary         string        `json:"ci_summary,omitempty"`
	CaseState         string        `json:"case_state,omitempty"`
	CaseCompleted     bool          `json:"case_completed"`
	Error             string        `json:"error,omitempty"`
}

// ReleasePRReport aggregates Pull Request merge-gate readiness across all included Cases of a Release.
type ReleasePRReport struct {
	// Observed release branch, never an instruction to change the approved candidate.
	BranchHeadSHA string             `json:"branch_head_sha,omitempty"`
	Recoveries    []RecoveryEvidence `json:"checkpoint_recoveries,omitempty"`
	ScopeBlockers []string           `json:"scope_blockers,omitempty"`
	ReferenceURLs []string           `json:"reference_urls,omitempty"`
	PullRequests  []ReleasePRStatus  `json:"pull_requests"`
	OpenCount     int                `json:"open_count"`
	MergedCount   int                `json:"merged_count"`
	ConflictCount int                `json:"conflict_count"`
	AllMerged     bool               `json:"all_merged"`
	CheckedAt     time.Time          `json:"checked_at"`
}

// ApplyPRReadinessBlockers adds human-readable blockers to rep when any included Case PR
// is not yet merged, has merge conflicts, is still a draft, closed without merge, or failed inspection.
func ApplyPRReadinessBlockers(rep *ReadinessReport, prRep *ReleasePRReport) {
	if rep == nil || prRep == nil {
		return
	}
	rep.Recoveries = slices.Clone(prRep.Recoveries)
	added := slices.Clone(prRep.ScopeBlockers)
	for _, pr := range prRep.PullRequests {
		if pr.Merged && pr.Error == "" && (!pr.BaseMismatch || pr.IncludedInRelease != nil && *pr.IncludedInRelease) {
			continue
		}
		switch {
		case pr.Error != "":
			added = append(added, fmt.Sprintf("포함된 케이스 %s의 PR #%d 상태 조회 실패: %s", pr.CaseID, pr.Number, pr.Error))
		case pr.Merged && pr.BaseMismatch:
			added = append(added, fmt.Sprintf("PR #%d 릴리즈 브랜치 포함 미확인", pr.Number))
		case pr.HeadSHADrifted:
			added = append(added, fmt.Sprintf("포함된 케이스 %s의 PR #%d HEAD SHA가 고정 시점(%s)에서 변경(%s)되었습니다 — 재검토 및 병합 대상 재고정 필요",
				pr.CaseID, pr.Number, pr.PinnedHeadSHA, pr.HeadSHA))
		case pr.State == "open" && pr.Draft:
			added = append(added, fmt.Sprintf("포함된 케이스 %s의 PR #%d가 Draft 상태입니다 (머지 필요)", pr.CaseID, pr.Number))
		case pr.State == "open" && pr.Mergeable != nil && !*pr.Mergeable:
			added = append(added, fmt.Sprintf("포함된 케이스 %s의 PR #%d에 병합 충돌이 있습니다", pr.CaseID, pr.Number))
		case pr.State == "open":
			if pr.HeadBranch != "" && pr.BaseBranch != "" {
				added = append(added, fmt.Sprintf("포함된 케이스 %s의 PR #%d가 아직 머지되지 않았습니다 (%s -> %s)", pr.CaseID, pr.Number, pr.HeadBranch, pr.BaseBranch))
			} else {
				added = append(added, fmt.Sprintf("포함된 케이스 %s의 PR #%d가 아직 머지되지 않았습니다", pr.CaseID, pr.Number))
			}
		case pr.State == "closed":
			added = append(added, fmt.Sprintf("포함된 케이스 %s의 PR #%d가 머지 없이 닫혔습니다", pr.CaseID, pr.Number))
		default:
			added = append(added, fmt.Sprintf("포함된 케이스 %s의 PR #%d 머지 상태 미확인 (%s)", pr.CaseID, pr.Number, pr.State))
		}
	}
	if len(added) > 0 {
		rep.Blockers = append(added, rep.Blockers...)
		rep.Ready = false
	}
}

var (
	ErrReleaseNotReady         = errors.New("release readiness gate blocked deployment")
	ErrCandidateSHARequired    = errors.New("production deploy requires non-empty candidate_sha")
	ErrDeployCandidateMismatch = errors.New("candidate_sha does not match approved deploy decision target")
	ErrPRHeadSHAMismatch       = errors.New("PR HEAD SHA does not match pinned merge target")
	ErrPROutOfScope            = errors.New("PR is outside release included cases or target repository scope")
	ErrPRCaseIncomplete        = errors.New("PR case is not completed")
	ErrDeployDecisionReused    = errors.New("deploy approval decision was already consumed")
	ErrStaleRollout            = errors.New("stale rollout revision does not match current candidate")
	ErrPostDeployUnhealthy     = errors.New("post-deploy verification detected drift or degradation")
)

// ValidateRelease checks structural and typed-environment invariants of a Release plan.
func ValidateRelease(r Release) error {
	if err := r.CheckBranchBinding(r.TargetRepoID); err != nil {
		return err
	}
	if p := r.Policy; p != nil {
		if err := p.Validate(); err != nil {
			return err
		}
		if p.Tag != nil {
			if err := p.Tag.ValidateSchedule(r.TestSchedule); err != nil {
				return err
			}
		}
		if b := p.BackMerge; b != nil && (r.Zone != zone.Secure || r.BaseBranch != b.BaseBranch || r.Deployment.Connector != b.Connector ||
			!ValidBackBranch(r.ReleaseBranch) || r.ReleaseBranch == b.BaseBranch) {
			return errors.New("back merge binding differs from approved policy")
		}
	}
	if strings.TrimSpace(r.ReleaseID) == "" || strings.TrimSpace(r.Version) == "" {
		return errors.New("release_id and version are required")
	}
	if strings.Contains(r.ReleaseID, "/") || strings.Contains(r.ReleaseID, "..") {
		return fmt.Errorf("invalid release_id %q", r.ReleaseID)
	}
	if !r.Zone.Valid() {
		return zone.ErrInvalidZone
	}
	if !r.Deployment.Environment.Valid() {
		return fmt.Errorf("invalid deployment.environment %q (must be staging or production)", r.Deployment.Environment)
	}
	if len(r.TestSchedule) == 0 {
		return errors.New("release must declare at least one test_schedule milestone")
	}
	seen := make(map[string]bool, len(r.TestSchedule))
	for _, m := range r.TestSchedule {
		if strings.TrimSpace(m.MilestoneID) == "" || seen[m.MilestoneID] {
			return fmt.Errorf("missing or duplicate milestone ID %q", m.MilestoneID)
		}
		seen[m.MilestoneID] = true
		if m.VerifyWith != "" && m.Workflow == "" {
			return fmt.Errorf("unresolved automatic test binding %q", m.VerifyWith)
		}
		if strings.TrimSpace(m.Script) != "" {
			if err := ValidateScriptPath(m.Script); err != nil {
				return fmt.Errorf("milestone %s: %w", m.MilestoneID, err)
			}
		}
	}
	if strings.TrimSpace(r.Deployment.RollbackRef) == "" {
		return errors.New("deployment.rollback_ref is required before planning a release")
	}
	return nil
}

// CheckReadiness evaluates all scheduled test milestones (requiring target-bound, single-use approve_waive
// decisions for waived milestones), linked issue verification states, and target-bound, single-use
// deploy_approve -> approve_deploy decisions for production deployments.
// StageBlockedByUpstream reports whether stageID cannot run its tests or deploy
// yet because at least one in-release upstream stage has not reached released.
func (r Release) StageBlockedByUpstream(stageID string) bool {
	_, blocked := r.BlockingUpstream(stageID)
	return blocked
}

// BlockingUpstream identifies the first unmet prerequisite in the current plan.
// Receipts describe historical deployments and cannot satisfy this check.
func (r Release) BlockingUpstream(stageID string) (string, bool) {
	stageID = strings.TrimSpace(stageID)
	if stageID == "" || len(r.StageUpstreams) == 0 {
		return "", false
	}
	ups := r.StageUpstreams[stageID]
	if len(ups) == 0 {
		return "", false
	}
	for _, up := range ups {
		if len(r.TargetIDs) > 0 && !slices.Contains(r.TargetIDs, up) {
			continue
		}
		if r.StageStates == nil || r.StageStates[up] != ReleaseReleased {
			return up, true
		}
		if binding := r.Deployment.CandidateBindingHash(); binding != "" && r.StageDeployedSHA != nil {
			if deployedSHA := strings.TrimSpace(r.StageDeployedSHA[up]); deployedSHA != "" && !strings.EqualFold(deployedSHA, binding) && !strings.EqualFold(deployedSHA, strings.TrimSpace(r.Deployment.CandidateSHA)) {
				return up, true
			}
		}
	}
	return "", false
}

// CheckStageReadiness checks stage-local gates and the environment's approval policy.
// Production also requires cross-stage evidence holds and independent deployment to clear.
// Release-wide TestPlanReview coverage is evaluated against the full release TestSchedule so
// downstream stages (e.g. prod/post-release) are not falsely blocked when cases are covered
// by upstream stage verification steps.
func (r Release) CheckStageReadiness(stageID string, stageEnv DeployEnvironment, issues map[string]Issue, resolvedDecisions map[string]VerifiedDecision, at time.Time) ReadinessReport {
	return r.checkStageReadiness(stageID, stageEnv, issues, resolvedDecisions, true, at)
}

// CheckStagePrerequisites is for requesting approval only. Keep production's
// cross-stage checks and require approved waivers even before requesting deployment.
func (r Release) CheckStagePrerequisites(stageID string, stageEnv DeployEnvironment, issues map[string]Issue, resolvedDecisions map[string]VerifiedDecision, at time.Time) ReadinessReport {
	return r.checkStageReadiness(stageID, stageEnv, issues, resolvedDecisions, false, at)
}

func (r Release) checkStageReadiness(stageID string, stageEnv DeployEnvironment, issues map[string]Issue, resolvedDecisions map[string]VerifiedDecision, requireApproval bool, at time.Time) ReadinessReport {
	stageID = strings.TrimSpace(stageID)
	if stageID == "" {
		return r.checkReadiness(issues, resolvedDecisions, requireApproval, at)
	}
	var reviewBlockers []string
	if rev := r.TestPlanReview; rev != nil {
		binding := r.Deployment.CandidateBindingHash()
		if rev.CandidateSHA == "" || (rev.CandidateSHA != r.Deployment.CandidateSHA && rev.CandidateSHA != binding) || (rev.Baseline != "" && rev.Baseline != r.Deployment.RollbackRef) {
			reviewBlockers = append(reviewBlockers, "기준 리비전 또는 후보 커밋이 변경되었습니다. 테스트 계획을 다시 검토하세요.")
		}
		covered := map[string]bool{}
		for _, m := range r.TestSchedule {
			for _, id := range m.Covers {
				covered[id] = true
			}
		}
		for _, id := range append(slices.Clone(r.IncludedCases), r.IncludedIssue...) {
			if !covered[id] {
				reviewBlockers = append(reviewBlockers, "검증 단계가 없는 변경: "+id)
			}
		}
	}
	primaryStage := strings.TrimSpace(r.ProjectID)
	if primaryStage == "" && len(r.TargetIDs) > 0 {
		primaryStage = strings.TrimSpace(r.TargetIDs[len(r.TargetIDs)-1])
	}
	scoped := r
	scoped.TestPlanReview = nil
	var filtered []TestMilestone
	production := stageEnv == EnvProduction || stageEnv == "" && r.Deployment.Environment == EnvProduction
	for _, m := range r.TestSchedule {
		if (production && (m.Status == MilestoneBlocked || m.IndependentDeployment())) || m.StageID == stageID || (m.StageID == "" && (len(r.TargetIDs) <= 1 || stageID == primaryStage)) {
			filtered = append(filtered, m)
		}
	}
	scoped.TestSchedule = filtered
	if stageEnv != "" {
		scoped.Deployment.Environment = stageEnv
	}
	rep := scoped.checkReadiness(issues, resolvedDecisions, requireApproval, at)
	if r.PostDeploy != nil && (r.PostDeploy.Status == PostDeployDrifted || r.PostDeploy.Status == PostDeployDegraded) {
		if r.PostDeploy.StageID == "" || r.PostDeploy.StageID != stageID {
			msg := fmt.Sprintf("배포 후 운영 상태 이상(%s)으로 후속 스테이지 승격 차단: %s", r.PostDeploy.Status, r.PostDeploy.AlertSummary)
			rep.Blockers = append([]string{msg}, rep.Blockers...)
			rep.Ready = false
		}
	}
	if len(reviewBlockers) > 0 {
		rep.Blockers = append(reviewBlockers, rep.Blockers...)
		rep.Ready = false
	}
	return rep
}

// ExpectedCandidateForMilestone returns the candidate target that milestone m is expected
// to verify. For repo-scoped milestones it resolves that repo's candidate; for release-wide
// milestones in a multi-repo release it binds to the full release CandidateBindingHash.
func (r Release) ExpectedCandidateForMilestone(m TestMilestone) (ReleaseCandidateTarget, bool) {
	if c, ok := r.Deployment.CandidateForRepo(m.TargetRepo, m.StageID); ok {
		return c, true
	}
	if strings.TrimSpace(m.TargetRepo) != "" {
		return ReleaseCandidateTarget{}, false
	}
	if binding := r.Deployment.CandidateBindingHash(); binding != "" {
		return ReleaseCandidateTarget{CommitSHA: binding}, true
	}
	return ReleaseCandidateTarget{}, false
}

func shortCandidateRef(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "(없음)"
	}
	if len(s) > 16 {
		return s[:16]
	}
	return s
}

// MilestoneVerificationMatchesCandidate validates that a passed milestone's recorded
// candidate SHA and artifact identifiers still match the release's current candidate snapshot.
func (r Release) MilestoneVerificationMatchesCandidate(m TestMilestone) (bool, string) {
	wantRepo := strings.TrimSpace(m.TargetRepo)
	exp, hasExp := r.ExpectedCandidateForMilestone(m)
	expSHA := strings.TrimSpace(exp.CommitSHA)
	verSHA := strings.TrimSpace(m.VerifiedSHA)

	if wantRepo != "" {
		if !hasExp || expSHA == "" {
			return false, fmt.Sprintf("후보 변경으로 재검증 필요: %s (대상 저장소 %s 후보 미지정)", m.Title, wantRepo)
		}
		if verSHA == "" || !strings.EqualFold(verSHA, expSHA) {
			return false, fmt.Sprintf("후보 변경으로 재검증 필요: %s (%s 검증 SHA %s != 현재 후보 %s)",
				m.Title, exp.Repo, shortCandidateRef(verSHA), shortCandidateRef(expSHA))
		}
		if exp.ArtifactID != "" && strings.TrimSpace(m.VerifiedArtifactID) != exp.ArtifactID {
			return false, fmt.Sprintf("산출물 변경으로 재검증 필요: %s (%s 검증 산출물 %s != 현재 산출물 %s)",
				m.Title, exp.Repo, shortCandidateRef(m.VerifiedArtifactID), exp.ArtifactID)
		}
		if exp.ArtifactDigest != "" && !strings.EqualFold(strings.TrimSpace(m.VerifiedArtifactDigest), exp.ArtifactDigest) {
			return false, fmt.Sprintf("산출물 다이제스트 변경으로 재검증 필요: %s (%s)", m.Title, exp.Repo)
		}
		return true, ""
	}

	if m.Workflow != "" {
		if expSHA == "" {
			expSHA = strings.TrimSpace(r.Deployment.CandidateSHA)
		}
		if verSHA == "" || expSHA == "" || !strings.EqualFold(verSHA, expSHA) {
			return false, fmt.Sprintf("후보 변경으로 재검증 필요: %s (CI 검증 SHA %s != 현재 후보 %s)",
				m.Title, shortCandidateRef(verSHA), shortCandidateRef(expSHA))
		}
		if hasExp && exp.ArtifactID != "" && strings.TrimSpace(m.VerifiedArtifactID) != "" && strings.TrimSpace(m.VerifiedArtifactID) != exp.ArtifactID {
			return false, fmt.Sprintf("산출물 변경으로 재검증 필요: %s (검증 산출물 %s != 현재 산출물 %s)",
				m.Title, shortCandidateRef(m.VerifiedArtifactID), exp.ArtifactID)
		}
		if hasExp && exp.ArtifactDigest != "" && strings.TrimSpace(m.VerifiedArtifactDigest) != "" && !strings.EqualFold(strings.TrimSpace(m.VerifiedArtifactDigest), exp.ArtifactDigest) {
			return false, fmt.Sprintf("산출물 다이제스트 변경으로 재검증 필요: %s", m.Title)
		}
		return true, ""
	}

	// Manual milestone without explicit TargetRepo:
	// - If verified against a recorded SHA/binding, require it to still match the current candidate.
	// - If structured Candidates are configured on the release, require an explicit candidate binding.
	if verSHA != "" {
		if !hasExp || expSHA == "" || !strings.EqualFold(verSHA, expSHA) {
			return false, fmt.Sprintf("후보 변경으로 재검증 필요: %s (검증 후보 %s != 현재 후보 %s)",
				m.Title, shortCandidateRef(verSHA), shortCandidateRef(expSHA))
		}
		if exp.ArtifactID != "" && strings.TrimSpace(m.VerifiedArtifactID) != exp.ArtifactID {
			return false, fmt.Sprintf("산출물 변경으로 재검증 필요: %s (검증 산출물 %s != 현재 산출물 %s)",
				m.Title, shortCandidateRef(m.VerifiedArtifactID), exp.ArtifactID)
		}
		if exp.ArtifactDigest != "" && !strings.EqualFold(strings.TrimSpace(m.VerifiedArtifactDigest), exp.ArtifactDigest) {
			return false, fmt.Sprintf("산출물 다이제스트 변경으로 재검증 필요: %s", m.Title)
		}
		return true, ""
	}
	if len(r.Deployment.Candidates) > 0 {
		return false, fmt.Sprintf("후보 바인딩 누락으로 재검증 필요: %s (현재 배포 후보에 대한 검증 기록 없음)", m.Title)
	}
	return true, ""
}

func (r Release) CheckReadiness(issues map[string]Issue, resolvedDecisions map[string]VerifiedDecision, at time.Time) ReadinessReport {
	return r.checkReadiness(issues, resolvedDecisions, true, at)
}

func (r Release) checkReadiness(issues map[string]Issue, resolvedDecisions map[string]VerifiedDecision, requireApproval bool, at time.Time) ReadinessReport {
	rep := ReadinessReport{
		MilestonesTotal: len(r.TestSchedule),
	}
	if rev := r.TestPlanReview; rev != nil {
		binding := r.Deployment.CandidateBindingHash()
		if rev.CandidateSHA == "" || (rev.CandidateSHA != r.Deployment.CandidateSHA && rev.CandidateSHA != binding) || (rev.Baseline != "" && rev.Baseline != r.Deployment.RollbackRef) {
			rep.Blockers = append(rep.Blockers, "기준 리비전 또는 후보 커밋이 변경되었습니다. 테스트 계획을 다시 검토하세요.")
		}
		covered := map[string]bool{}
		for _, m := range r.TestSchedule {
			for _, id := range m.Covers {
				covered[id] = true
			}
		}
		for _, id := range append(slices.Clone(r.IncludedCases), r.IncludedIssue...) {
			if !covered[id] {
				rep.Blockers = append(rep.Blockers, "검증 단계가 없는 변경: "+id)
			}
		}
	}
	for _, m := range r.TestSchedule {
		if m.IndependentDeployment() {
			_, target := r.Policy.PublicationTarget()
			rep.PublicationKind = "unsupported"
			if target != nil {
				rep.PublicationKind = target.PublicationMethod()
			}
			if m.RecoveryOnly && m.PublicationScope == nil {
				rep.PublicationKind = RecoveryOnly
				rep.Unverified = []string{"publication_during_outage"}
			}
			if m.OfflinePublication() {
				rep.PublicationKind = OfflinePublication
				rep.Unverified = []string{"github_access", "github_authentication", "remote_publication", "github_pages"}
				if target != nil && target.PublicationMethod() != "pages" {
					rep.Unverified = []string{"remote_access", "authentication", "remote_publication"}
				}
			}
		}
		if m.Status == MilestonePassed {
			if m.IndependentDeployment() && !m.ValidDeploymentProof(r, at) {
				rep.Blockers = append(rep.Blockers, "독립 배포 증빙 미확인: "+m.MilestoneID+" ("+rep.PublicationKind+")")
				continue
			}
			if ok, reason := r.MilestoneVerificationMatchesCandidate(m); ok {
				rep.MilestonesPassed++
				continue
			} else {
				rep.Blockers = append(rep.Blockers, reason)
				continue
			}
		}
		if m.Status == MilestoneWaived {
			expectedRef := r.ReleaseID + ":" + m.MilestoneID
			vd, ok := resolvedDecisions[m.WaiveDecisionID]
			if ok &&
				vd.Kind == "milestone_waive" &&
				vd.RefID == expectedRef &&
				vd.SelectedOption == "approve_waive" &&
				(vd.ConsumedByEntity == "" || vd.ConsumedByEntity == expectedRef) {
				rep.MilestonesPassed++
				continue
			}
			rep.Blockers = append(rep.Blockers, fmt.Sprintf("테스트 면제(waived) 미승인 또는 대상 불일치: %s (전용 milestone_waive → approve_waive 결정 필요)", m.Title))
			continue
		}
		if owner := strings.TrimSpace(m.OwnerSeat); owner != "" {
			rep.Blockers = append(rep.Blockers, fmt.Sprintf("테스트 일정 미통과: %s (%s, 담당: %s, 예정: %s)",
				m.Title, m.Status, owner, m.PlannedDate))
		} else {
			rep.Blockers = append(rep.Blockers, fmt.Sprintf("테스트 일정 미통과: %s (%s, 예정: %s)",
				m.Title, m.Status, m.PlannedDate))
		}
	}
	for _, issID := range r.IncludedIssue {
		iss, ok := issues[issID]
		if !ok {
			rep.Blockers = append(rep.Blockers, fmt.Sprintf("포함된 이슈 %s 정보를 찾을 수 없음", issID))
			continue
		}
		if iss.Status != IssueVerified && iss.Status != IssueScheduled && iss.Status != IssueReleased && iss.Status != IssueWontFix && iss.Status != "closed" {
			rep.Blockers = append(rep.Blockers, fmt.Sprintf("포함된 이슈 미해결: %s (%s, 현재 상태: %s)",
				iss.IssueID, iss.Title, iss.Status))
		}
	}
	if requireApproval && r.Deployment.Environment == EnvProduction {
		candBinding := r.Deployment.CandidateBindingHash()
		decID := r.Deployment.DeployDecisionID
		vd, ok := resolvedDecisions[decID]
		validDeploy := ok &&
			vd.Kind == "deploy_approve" &&
			vd.RefID == r.ReleaseID &&
			(vd.CaseID == "" || r.Deployment.DeployCaseID == "" || vd.CaseID == r.Deployment.DeployCaseID) &&
			vd.SelectedOption == "approve_deploy" &&
			candBinding != "" &&
			strings.TrimSpace(vd.TargetSHA) != "" &&
			strings.TrimSpace(vd.TargetSHA) == candBinding &&
			(vd.ConsumedByEntity == "" || (vd.ConsumedByEntity == r.ReleaseID && r.State == ReleaseReleased))
		if !validDeploy {
			switch {
			case candBinding == "":
				rep.Blockers = append(rep.Blockers, "관리자 운영 배포 결정 미승인 및 배포 후보 커밋(candidate_sha) 미지정")
			case ok && vd.Kind == "deploy_approve" && vd.RefID == r.ReleaseID && vd.SelectedOption == "approve_deploy" &&
				strings.TrimSpace(vd.TargetSHA) != "" && strings.TrimSpace(vd.TargetSHA) != candBinding:
				rep.Blockers = append(rep.Blockers, fmt.Sprintf(
					"승인된 후보 SHA(%s)와 현재 배포 후보 SHA(%s) 불일치 — 새 후보에 대한 deploy_approve 재승인 필요",
					strings.TrimSpace(vd.TargetSHA), candBinding,
				))
			default:
				rep.Blockers = append(rep.Blockers, "관리자 운영 배포 결정(deploy_approve -> approve_deploy, 대상 Release 및 후보 SHA 일치/미사용) 미승인")
			}
		}
	}
	rep.Ready = len(rep.Blockers) == 0
	return rep
}

// RenderReleaseMarkdown produces a clean, human-readable Korean Markdown deliverable document.
func RenderReleaseMarkdown(r Release, issues map[string]Issue, resolvedDecisions map[string]VerifiedDecision, at time.Time) string {
	readiness := r.CheckReadiness(issues, resolvedDecisions, at)
	statusBadge := "승인 대기 / 점검 중"
	switch {
	case r.State == ReleaseBackMerging:
		statusBadge = "배포 성공 · 역병합 진행 중"
	case r.State == ReleaseRolledBack:
		statusBadge = "긴급 롤백됨 (Rolled Back)"
	case r.State == ReleaseReleased:
		statusBadge = "배포 완료 (Released)"
	case readiness.Ready:
		statusBadge = "배포 준비 완료 (Ready)"
	}

	var b strings.Builder
	fmt.Fprintf(&b, "# 릴리즈 계획 및 테스트/배포 성적표 — %s (%s)\n\n", r.Version, r.ReleaseID)
	fmt.Fprintf(&b, "- **릴리즈 제목**: %s\n", r.Title)
	fmt.Fprintf(&b, "- **현재 단계**: `%s` | **배포 판정**: **%s** (테스트 관문 `%d/%d`)\n",
		r.State, statusBadge, readiness.MilestonesPassed, readiness.MilestonesTotal)
	fmt.Fprintf(&b, "- **코드 프리즈**: `%s` | **목표 배포일**: `%s`\n", r.FreezeDate, r.ReleaseDate)
	fmt.Fprintf(&b, "- **배포 환경 / 전략**: `%s` / `%s` (`롤백 기준점: %s`)\n",
		r.Deployment.Environment, r.Deployment.Strategy, r.Deployment.RollbackRef)
	if r.State == ReleaseRolledBack && strings.TrimSpace(r.Deployment.RollbackReason) != "" {
		fmt.Fprintf(&b, "- **롤백 사유**: %s", r.Deployment.RollbackReason)
		if strings.TrimSpace(r.Deployment.RolledBackAt) != "" {
			fmt.Fprintf(&b, " (`%s`)", r.Deployment.RolledBackAt)
		}
		b.WriteString("\n")
	}
	b.WriteString("\n")

	b.WriteString("## 1. 테스트 일정 및 검증 관문 현황\n\n")
	b.WriteString("| 마일스톤 ID | 테스트 항목 | 담당 Seat | 목표 일정 | 상태 | 증적 산출물 |\n")
	b.WriteString("|---|---|---|---|---|---|\n")
	for _, m := range r.TestSchedule {
		art := "—"
		if m.ArtifactURI != "" {
			art = "`" + m.ArtifactURI + "`"
		}
		owner := "—"
		if strings.TrimSpace(m.OwnerSeat) != "" {
			owner = "`" + strings.TrimSpace(m.OwnerSeat) + "`"
		}
		fmt.Fprintf(&b, "| `%s` | %s | %s | %s | `%s` | %s |\n",
			m.MilestoneID, m.Title, owner, m.PlannedDate, m.Status, art)
	}
	b.WriteString("\n")

	for _, m := range r.TestSchedule {
		if m.CompletionKind == "" {
			continue
		}
		fmt.Fprintf(&b, "- %s (%s) %s · %s · %s · %s %s", m.MilestoneID, m.VerificationCaseID, m.CompletionKind, m.CompletionActor, m.CompletedAt, m.CompletionReason, m.WaiveDecisionID)
		if m.RemainingTodos != nil && m.RemainingChecks != nil {
			fmt.Fprintf(&b, " · 잔여 투두 %d / 체크 항목 %d", *m.RemainingTodos, *m.RemainingChecks)
		}
		b.WriteString("\n\n")
	}
	b.WriteString("## 2. 포함 이슈 및 해결 케이스 추적\n\n")
	if len(r.IncludedIssue) == 0 {
		b.WriteString("- 등록된 대상 이슈가 없습니다.\n\n")
	} else {
		b.WriteString("| 이슈 ID | 심각도 | 제목 | 연결 케이스 | 피드백 수 | 상태 |\n")
		b.WriteString("|---|---|---|---|---|---|\n")
		for _, id := range r.IncludedIssue {
			if iss, ok := issues[id]; ok {
				caseRef := "—"
				if iss.ActiveCaseID != "" {
					caseRef = "`" + iss.ActiveCaseID + "`"
				}
				fmt.Fprintf(&b, "| `%s` | `%s` | %s | %s | %d건 | `%s` |\n",
					iss.IssueID, iss.Severity, iss.Title, caseRef, len(iss.FeedbackIDs), iss.Status)
			} else {
				fmt.Fprintf(&b, "| `%s` | — | (비공개 또는 미조회) | — | 0건 | `unknown` |\n", id)
			}
		}
		b.WriteString("\n")
	}

	if r.PostDeploy != nil {
		b.WriteString("## 배포 후 운영 상태 대조 검증 (Post-Deploy Verification)\n\n")
		fmt.Fprintf(&b, "- **대조 판정**: `%s`", r.PostDeploy.Status)
		if r.PostDeploy.RollbackRecommended {
			b.WriteString(" (**롤백 권고**)")
		}
		b.WriteString("\n")
		if strings.TrimSpace(r.PostDeploy.ExpectedSHA) != "" || strings.TrimSpace(r.PostDeploy.ObservedSHA) != "" {
			fmt.Fprintf(&b, "- **리비전 대조**: 기대 `%s` / 실제 관측 `%s`\n",
				strings.TrimSpace(r.PostDeploy.ExpectedSHA), strings.TrimSpace(r.PostDeploy.ObservedSHA))
		}
		if r.PostDeploy.HealthStatus != "" || r.PostDeploy.CanaryState != "" {
			fmt.Fprintf(&b, "- **헬스 / 카나리**: `%s` / `%s`\n", r.PostDeploy.HealthStatus, r.PostDeploy.CanaryState)
		}
		if strings.TrimSpace(r.PostDeploy.RollbackTarget) != "" {
			fmt.Fprintf(&b, "- **롤백 기준점**: `%s`\n", strings.TrimSpace(r.PostDeploy.RollbackTarget))
		}
		if strings.TrimSpace(r.PostDeploy.AlertSummary) != "" {
			fmt.Fprintf(&b, "- **이상 경보**: %s\n", strings.TrimSpace(r.PostDeploy.AlertSummary))
		}
		b.WriteString("\n")
	}

	if len(r.DeploymentReceipts) > 0 {
		b.WriteString("## 3. 배포 실행 증적 (Deployment Receipts)\n\n")
		b.WriteString("| 증적 ID | 스테이지 | 환경 | 버전 | 커밋 SHA | 산출물 | 승인 결정 | 실행자 | 배포 시각 |\n")
		b.WriteString("|---|---|---|---|---|---|---|---|---|\n")
		for _, rc := range r.DeploymentReceipts {
			st := "—"
			if strings.TrimSpace(rc.StageID) != "" {
				st = "`" + strings.TrimSpace(rc.StageID) + "`"
			}
			sha := "—"
			if s := strings.TrimSpace(rc.CandidateSHA); s != "" {
				if len(s) > 12 {
					s = s[:12]
				}
				sha = "`" + s + "`"
			}
			art := "—"
			if strings.TrimSpace(rc.ArtifactID) != "" {
				art = "`" + strings.TrimSpace(rc.ArtifactID) + "`"
				if strings.TrimSpace(rc.ArtifactDigest) != "" {
					art += " (`" + strings.TrimSpace(rc.ArtifactDigest) + "`)"
				}
			}
			dec := "—"
			if strings.TrimSpace(rc.DeployDecisionID) != "" {
				dec = "`" + strings.TrimSpace(rc.DeployDecisionID) + "`"
			}
			actor := "—"
			if strings.TrimSpace(rc.ActorID) != "" {
				actor = "`" + strings.TrimSpace(rc.ActorID) + "`"
			}
			fmt.Fprintf(&b, "| `%s` | %s | `%s` | `%s` | %s | %s | %s | %s | `%s` |\n",
				rc.ReceiptID, st, rc.Environment, rc.Version, sha, art, dec, actor, rc.DeployedAt)
		}
		b.WriteString("\n")
		b.WriteString("## 4. 잔여 배포 차단 요인 (Blockers)\n\n")
	} else {
		b.WriteString("## 3. 잔여 배포 차단 요인 (Blockers)\n\n")
	}
	if len(readiness.Blockers) == 0 {
		b.WriteString("- 차단 요인 없음 — 즉시 배포 가능 상태입니다.\n")
	} else {
		for _, blk := range readiness.Blockers {
			fmt.Fprintf(&b, "- [ ] %s\n", blk)
		}
	}
	return b.String()
}

// ProjectCIMilestones derives automatic test results solely from the pinned candidate's CI runs.
// TestDispatchKey scopes CI dispatch receipts by stage and workflow so two stages
// sharing the same workflow with different inputs never overwrite each other's run state.
func TestDispatchKey(stageID, workflow string) string {
	wf := strings.TrimSpace(workflow)
	st := strings.TrimSpace(stageID)
	if st != "" && wf != "" {
		return st + ":" + wf
	}
	return wf
}

// TestDispatchFor returns the dispatch receipt for a stage+workflow, falling back to
// legacy workflow-only keys stored before per-stage scoping was introduced.
func (r *Release) TestDispatchFor(stageID, workflow string) (TestDispatch, bool) {
	if r == nil || len(r.TestDispatches) == 0 {
		return TestDispatch{}, false
	}
	if key := TestDispatchKey(stageID, workflow); key != "" {
		if d, ok := r.TestDispatches[key]; ok {
			return d, true
		}
	}
	if r.SharedWorkflow(stageID, workflow) && stageID != "" {
		return TestDispatch{}, false
	}
	if wf := strings.TrimSpace(workflow); wf != "" {
		if d, ok := r.TestDispatches[wf]; ok {
			return d, true
		}
	}
	return TestDispatch{}, false
}

// SharedWorkflow reports whether workflow evidence needs a stage-specific dispatch receipt.
func (r *Release) SharedWorkflow(stage, workflow string) bool {
	return slices.ContainsFunc(r.TestSchedule, func(m TestMilestone) bool { return m.VerifyWith == "" && m.Workflow == workflow && m.StageID != stage })
}

func (r *Release) ProjectCIMilestones(report *ReleaseCIReport) {
	for i := range r.TestSchedule {
		m := &r.TestSchedule[i]
		if m.Workflow == "" {
			continue
		}
		m.Evidence = nil
		m.VerificationRecovery = ""
		m.MilestoneCompletion = MilestoneCompletion{}
		m.Status, m.VerifiedSHA, m.VerifiedRepo, m.VerifiedEnvironment, m.VerifiedArtifactID, m.VerifiedArtifactDigest, m.CompletedAt, m.ArtifactURI, m.FailureSummary, m.FailureLog = MilestonePending, "", "", "", "", "", "", "", "", ""
		stage := m.StageID
		trigger := m.Trigger
		if m.VerifyWith != "" {
			for _, source := range r.TestSchedule {
				if source.MilestoneID == m.VerifyWith {
					stage = source.StageID
					trigger = source.Trigger
					break
				}
			}
		}
		if stage != "" && r.StageBlockedByUpstream(stage) {
			continue
		}
		if report == nil || report.Error != "" || report.CandidateSHA == "" || !strings.EqualFold(strings.TrimSpace(report.CandidateSHA), strings.TrimSpace(r.Deployment.CandidateSHA)) || report.Connector != r.Deployment.Connector {
			continue
		}
		disp, hasDisp := r.TestDispatchFor(stage, m.Workflow)
		dispMatchesSHA := hasDisp && strings.EqualFold(strings.TrimSpace(disp.CandidateSHA), strings.TrimSpace(report.CandidateSHA))
		if r.SharedWorkflow(stage, m.Workflow) && (trigger == "dispatch" || hasDisp) && (!dispMatchesSHA || disp.RunID == "") {
			continue
		}
		awaitingNewRun := dispMatchesSHA && disp.RunID == "" && disp.PreviousRun != ""
		for _, check := range report.Checks {
			if check.Workflow != m.Workflow || !strings.EqualFold(strings.TrimSpace(check.CommitSHA), strings.TrimSpace(report.CandidateSHA)) || !strings.EqualFold(strings.TrimSpace(check.Repo), strings.TrimSpace(report.Repo)) || check.RunID == "" {
				continue
			}
			if dispMatchesSHA && disp.RunID != "" && check.RunID != disp.RunID {
				continue
			}
			if awaitingNewRun && check.RunID == disp.PreviousRun {
				continue
			}
			m.ArtifactURI = check.RunURL
			m.Evidence = slices.Clone(check.Evidence)
			switch check.Status {
			case CIStatusRunning:
				m.Status = MilestoneRunning
			case CIStatusFailed, CIStatusCancelled:
				m.Status = MilestoneFailed
				m.FailureSummary = check.FailureSummary
				m.FailureLog = check.FailureLog
			case CIStatusPassed:
				m.Status = MilestonePassed
				for _, job := range m.RequiredJobs {
					if !check.Jobs[job] {
						m.Status = MilestoneFailed
						break
					}
				}
				if m.Report != "" {
					result := check.ReportEvidence[m.MilestoneID]
					m.Evidence = append(m.Evidence, result...)
					if len(result) != len(m.RequiredJobs) || len(result) == 0 {
						m.Status = MilestoneFailed
					}
					for _, e := range result {
						if e.Value != "passed" {
							m.Status = MilestoneFailed
						}
					}
				}
				if m.Status == MilestonePassed {
					m.VerifiedSHA = check.CommitSHA
					m.VerifiedRepo = strings.TrimSpace(check.Repo)
					if env := strings.TrimSpace(m.Environment); env != "" {
						m.VerifiedEnvironment = env
					} else {
						m.VerifiedEnvironment = string(r.Deployment.Environment)
					}
					if exp, ok := r.ExpectedCandidateForMilestone(*m); ok {
						if m.VerifiedRepo == "" {
							m.VerifiedRepo = exp.Repo
						}
						m.VerifiedArtifactID = exp.ArtifactID
						m.VerifiedArtifactDigest = exp.ArtifactDigest
					}
					m.CompletedAt = check.CompletedAt
				}
			}
			break
		}
	}
}
