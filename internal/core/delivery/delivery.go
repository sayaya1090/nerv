package delivery

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/zone"
)

// FeedbackChannel identifies where a user or operational observation originated.
type FeedbackChannel string

const (
	ChannelCustomerPortal FeedbackChannel = "customer_portal"
	ChannelSupportTicket  FeedbackChannel = "support_ticket"
	ChannelAppReview      FeedbackChannel = "app_review"
	ChannelQATesting      FeedbackChannel = "qa_testing"
	ChannelCanarySLO      FeedbackChannel = "canary_slo"
	ChannelPostmortem     FeedbackChannel = "postmortem"
)

// IsExternal reports whether ch originates from untrusted external inputs (open zone).
func (ch FeedbackChannel) IsExternal() bool {
	switch ch {
	case ChannelCustomerPortal, ChannelSupportTicket, ChannelAppReview:
		return true
	default:
		return false
	}
}

// Feedback represents an inbound user or operational signal prior to or linked with an Issue.
// FeedbackStatus tracks an inbound Feedback signal across Issue triage, Case execution, and completion.
type FeedbackStatus string

const (
	FeedbackOpen      FeedbackStatus = "open"
	FeedbackTriaged   FeedbackStatus = "triaged"
	FeedbackInCase    FeedbackStatus = "in_case"
	FeedbackVerified  FeedbackStatus = "verified"
	FeedbackScheduled FeedbackStatus = "scheduled"
	FeedbackReleased  FeedbackStatus = "released"
	FeedbackClosed    FeedbackStatus = "closed"
	FeedbackWontFix   FeedbackStatus = "wontfix"
)

type Feedback struct {
	FeedbackID      string          `json:"feedback_id"`
	Channel         FeedbackChannel `json:"channel"`
	OriginZone      zone.Zone       `json:"origin_zone"`
	ExternalSourced bool            `json:"external_sourced"`
	ExternalRef     string          `json:"external_ref,omitempty"`
	ExternalURL     string          `json:"external_url,omitempty"`
	UntaintedVia    string          `json:"untainted_via,omitempty"`
	Reporter        string          `json:"reporter"`
	Summary         string          `json:"summary"`
	LinkedIssueID   string          `json:"linked_issue_id,omitempty"`
	Status          FeedbackStatus  `json:"status,omitempty"`
	Archived        bool            `json:"archived,omitempty"`
	ArchivedAt      string          `json:"archived_at,omitempty"`
	CreatedAt       string          `json:"created_at"`
}

// DeriveFeedbackStatus computes the live FeedbackStatus synchronized with its linked Issue (when present).
func DeriveFeedbackStatus(fb Feedback, linked *Issue) FeedbackStatus {
	if linked != nil {
		switch linked.Status {
		case IssueTriaged:
			return FeedbackTriaged
		case IssueInCase:
			return FeedbackInCase
		case IssueVerified:
			return FeedbackVerified
		case IssueScheduled:
			return FeedbackScheduled
		case IssueReleased:
			return FeedbackReleased
		case IssueClosed:
			return FeedbackClosed
		case IssueWontFix:
			return FeedbackWontFix
		case IssueOpen:
			return FeedbackOpen
		}
	}
	if fb.Status != "" {
		return fb.Status
	}
	return FeedbackOpen
}

// IsTainted evaluates whether this feedback carries untrusted external prose that must pass
// Extractor Quarantine before entering a secure cell_execute prompt.
func (f Feedback) IsTainted() bool {
	return zone.IsTainted(f.ExternalSourced || f.Channel.IsExternal(), false, f.UntaintedVia)
}

// Severity ranks operational urgency for human triage.
type Severity string

const (
	SeverityCritical Severity = "critical"
	SeverityHigh     Severity = "high"
	SeverityMedium   Severity = "medium"
	SeverityLow      Severity = "low"
)

func (s Severity) Valid() bool {
	return s == SeverityCritical || s == SeverityHigh || s == SeverityMedium || s == SeverityLow
}

// IssueStatus tracks an Issue from initial report through Case resolution and Release shipment.
type IssueStatus string

const (
	IssueOpen      IssueStatus = "open"
	IssueTriaged   IssueStatus = "triaged"
	IssueInCase    IssueStatus = "in_case"
	IssueVerified  IssueStatus = "verified"
	IssueScheduled IssueStatus = "scheduled"
	IssueReleased  IssueStatus = "released"
	IssueClosed    IssueStatus = "closed"
	IssueWontFix   IssueStatus = "wontfix"
)

// Issue connects inbound Feedback signals to problem-solving Cases and outbound Releases.
// IssueTags separates observed source metadata from optional model classifications.
type IssueTags struct {
	Labels      []string `json:"labels,omitempty"`
	ErrorCodes  []string `json:"error_codes,omitempty"`
	Attachments []string `json:"attachments,omitempty"`
	Handling    string   `json:"handling,omitempty"`
	Features    []string `json:"features,omitempty"`
	TargetRepos []string `json:"target_repos,omitempty"`
}

// IssueComment records a discussion comment synchronized from an external tracker issue
// so operators and agents can inspect symptom details added in follow-up replies.
type IssueComment struct {
	ID        string `json:"id,omitempty"`
	Author    string `json:"author,omitempty"`
	Body      string `json:"body"`
	CreatedAt string `json:"created_at,omitempty"`
	URL       string `json:"url,omitempty"`
}

type Issue struct {
	HandlingOverride   string            `json:"handling_override,omitempty"`
	SourceConnector    string            `json:"source_connector,omitempty"`
	SourceRepo         string            `json:"source_repo,omitempty"`
	SourceCreatedAt    string            `json:"source_created_at,omitempty"`
	Tags               IssueTags         `json:"tags,omitempty"`
	ClassificationKey  string            `json:"classification_key,omitempty"`
	IssueID            string            `json:"issue_id"`
	Title              string            `json:"title"`
	Body               string            `json:"body,omitempty"`
	Comments           []IssueComment    `json:"comments,omitempty"`
	Kind               string            `json:"kind"` // bug | regression | perf | security | feature | stale_artifact
	Severity           Severity          `json:"severity"`
	Status             IssueStatus       `json:"status"`
	ExternallyVerified bool              `json:"externally_verified,omitempty"`
	Zone               zone.Zone         `json:"zone"`
	WorkspaceID        string            `json:"workspace_id,omitempty"`
	OwnerSeat          string            `json:"owner_seat,omitempty"`
	FeedbackIDs        []string          `json:"feedback_ids,omitempty"`
	UntaintedVia       string            `json:"untainted_via,omitempty"`
	ActiveCaseID       string            `json:"active_case_id,omitempty"`
	ExternalRef        string            `json:"external_ref,omitempty"`
	ExternalURL        string            `json:"external_url,omitempty"`
	ExternalPRRefs     []string          `json:"external_pr_refs,omitempty"`
	ExternalPRURLs     map[string]string `json:"external_pr_urls,omitempty"`
	TargetReleaseID    string            `json:"target_release_id,omitempty"`
	ResolutionKind     string            `json:"resolution_kind,omitempty"`
	ResolutionNote     string            `json:"resolution_note,omitempty"`
	ClosedBySeat       string            `json:"closed_by_seat,omitempty"`
	Archived           bool              `json:"archived,omitempty"`
	ArchivedAt         string            `json:"archived_at,omitempty"`
	CreatedAt          string            `json:"created_at"`
}

// IsTainted propagates taint from any linked external Feedback onto this Issue unless cleared
// by a verified strict_extract or human_approval receipt (ARCHITECTURE.md §3.3).
func (iss Issue) IsTainted(feedbackByID map[string]Feedback) bool {
	hasTaintedFB := false
	for _, fid := range iss.FeedbackIDs {
		if fb, ok := feedbackByID[fid]; ok && fb.IsTainted() {
			hasTaintedFB = true
			break
		}
	}
	return zone.IsTainted(iss.Zone == zone.Open, hasTaintedFB, iss.UntaintedVia)
}

// ValidateIssue checks required human-facing fields on an Issue.
func ValidateIssue(iss Issue) error {
	if strings.TrimSpace(iss.IssueID) == "" || strings.TrimSpace(iss.Title) == "" {
		return errors.New("issue_id and title are required")
	}
	if !iss.Severity.Valid() {
		return fmt.Errorf("invalid severity %q", iss.Severity)
	}
	if !iss.Zone.Valid() {
		return zone.ErrInvalidZone
	}
	return nil
}

// StripHiddenCaseLink removes a non-visible `ActiveCaseID` from an Issue copy and downgrades
// `in_case` back to `triaged` while preserving terminal states (`verified`, `closed`, `released`, `wontfix`).
func StripHiddenCaseLink(iss Issue) Issue {
	iss.ActiveCaseID = ""
	if iss.Status == IssueInCase {
		iss.Status = IssueTriaged
	}
	return iss
}

// ProjectIssueForZone returns a zone-projected copy of `iss` for `readerZone`, enforcing a single
// canonical visibility rule across `ListIssues`, `loadConsistentDeliverySnapshot`, Release Markdowns,
// and Web BFF responses:
//   - `open` readers cannot see `secure` issues, have any non-open `ActiveCaseID` stripped (converting
//     `in_case` -> `triaged`), and have any non-open `TargetReleaseID` cleared when `openReleaseIDs != nil`.
//   - `secure` readers see `open -> secure` cross-zone Case bindings restored from `secureCrossZoneCases`.
func ProjectIssueForZone(
	iss Issue,
	readerZone zone.Zone,
	openCaseIDs map[string]bool,
	openReleaseIDs map[string]bool,
	secureCrossZoneCases map[string]string,
) (Issue, bool) {
	if !readerZone.Valid() {
		return Issue{}, false
	}
	if readerZone == zone.Open {
		if iss.Zone != zone.Open {
			return Issue{}, false
		}
		if iss.ActiveCaseID != "" && !openCaseIDs[iss.ActiveCaseID] {
			iss = StripHiddenCaseLink(iss)
		}
		if openReleaseIDs != nil && iss.TargetReleaseID != "" && !openReleaseIDs[iss.TargetReleaseID] {
			iss.TargetReleaseID = ""
		}
		return iss, true
	}
	if iss.Zone == zone.Open && iss.ActiveCaseID == "" && len(secureCrossZoneCases) > 0 {
		if secCaseID := strings.TrimSpace(secureCrossZoneCases[iss.IssueID]); secCaseID != "" {
			iss.ActiveCaseID = secCaseID
			if iss.Status == IssueOpen || iss.Status == IssueTriaged {
				iss.Status = IssueInCase
			}
		}
	}
	return iss, true
}

// ProjectIssuesForZone projects an entire Issue map for `readerZone` via `ProjectIssueForZone`.
func ProjectIssuesForZone(
	raw map[string]Issue,
	readerZone zone.Zone,
	openCaseIDs map[string]bool,
	openReleaseIDs map[string]bool,
	secureCrossZoneCases map[string]string,
) map[string]Issue {
	out := make(map[string]Issue, len(raw))
	for id, iss := range raw {
		if projected, ok := ProjectIssueForZone(iss, readerZone, openCaseIDs, openReleaseIDs, secureCrossZoneCases); ok {
			out[id] = projected
		}
	}
	return out
}

// MilestoneStatus tracks each scheduled test phase of a Release.
type MilestoneStatus string

const (
	MilestonePending MilestoneStatus = "pending"
	MilestoneRunning MilestoneStatus = "running"
	MilestonePassed  MilestoneStatus = "passed"
	MilestoneFailed  MilestoneStatus = "failed"
	MilestoneWaived  MilestoneStatus = "waived"
)

func (ms MilestoneStatus) Valid() bool {
	switch ms {
	case MilestonePending, MilestoneRunning, MilestonePassed, MilestoneFailed, MilestoneWaived:
		return true
	default:
		return false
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

type TestMilestone struct {
	Report          string                `json:"report,omitempty"`
	PublishArtifact string                `json:"publish_artifact,omitempty"`
	Required     []TestRequirement     `json:"required,omitempty"`
	Covers       []string              `json:"covers,omitempty"`
	Evidence     []TestEvidence        `json:"evidence,omitempty"`
	Checklist    []ChecklistItem       `json:"checklist,omitempty"`
	Labels       []string              `json:"labels,omitempty"`
	Comments     []MilestoneComment    `json:"comments,omitempty"`
	Attachments  []MilestoneAttachment `json:"attachments,omitempty"`
	DueDate      string                `json:"due_date,omitempty"`
	VerifyWith   string            `json:"verify_with,omitempty"`
	Trigger      string            `json:"trigger,omitempty"`
	Workflow       string            `json:"workflow,omitempty"`
	Script         string            `json:"script,omitempty"`
	ScriptArgs     []string          `json:"script_args,omitempty"`
	Detached       bool              `json:"detached,omitempty"`
	Environment    string            `json:"environment,omitempty"`
	TestKind       string            `json:"test_kind,omitempty"`
	RequiredJobs           map[string]string `json:"required_jobs,omitempty"`
	WorkflowInputs         map[string]string `json:"workflow_inputs,omitempty"`
	TargetRepo             string            `json:"target_repo,omitempty"`
	VerifiedSHA            string            `json:"verified_sha,omitempty"`
	VerifiedRepo           string            `json:"verified_repo,omitempty"`
	VerifiedEnvironment    string            `json:"verified_environment,omitempty"`
	VerifiedArtifactID     string            `json:"verified_artifact_id,omitempty"`
	VerifiedArtifactDigest string            `json:"verified_artifact_digest,omitempty"`

	MilestoneID        string          `json:"milestone_id"`
	StageID            string          `json:"stage_id,omitempty"`
	Mode               string          `json:"mode,omitempty"` // "manual" | "ci_auto" | "script" | "agent_auto"
	VerificationCaseID string          `json:"verification_case_id,omitempty"`
	Title              string          `json:"title"`
	OwnerSeat       string          `json:"owner_seat,omitempty"`
	PlannedDate     string          `json:"planned_date"`
	CompletedAt     string          `json:"completed_at,omitempty"`
	Status          MilestoneStatus `json:"status"`
	WaiveDecisionID string          `json:"waive_decision_id,omitempty"` // required when Status == waived
	ArtifactURI     string          `json:"artifact_uri,omitempty"`
	Note            string          `json:"note,omitempty"`
	FailureSummary  string          `json:"failure_summary,omitempty"`
	FailureLog      string          `json:"failure_log,omitempty"`
}

// DeployEnvironment strictly enumerates deployment targets so typos like "prod" never bypass production gates!
type DeployEnvironment string

const (
	EnvStaging     DeployEnvironment = "staging"
	EnvProduction  DeployEnvironment = "production"
	EnvPostRelease DeployEnvironment = "post_release"
)

func (e DeployEnvironment) Valid() bool {
	return e == EnvStaging || e == EnvProduction || e == EnvPostRelease
}

// DeployStrategy enumerates supported rollout patterns.
type DeployStrategy string

const (
	StrategyRolling   DeployStrategy = "rolling"
	StrategyCanary    DeployStrategy = "canary"
	StrategyBlueGreen DeployStrategy = "blue_green"
)

// DeploymentPlan defines the target window, rollout strategy, and rollback anchor of a Release.
// Production approval is derived strictly from the resolved DeployDecisionID in the Case/Global ledger,
// never from an unverified boolean field in user input.
type StageRollout struct {
	StageID      string `json:"stage_id"`
	Connector    string `json:"connector"`
	Application  string `json:"application"`
	CandidateSHA string `json:"candidate_sha"`
	RollbackSHA  string `json:"rollback_sha"`
}

type Rollout struct {
	ActorKind       string    `json:"actor_kind,omitempty"`
	ActorID         string    `json:"actor_id,omitempty"`
	ID              string    `json:"id"`
	StageID         string    `json:"stage_id,omitempty"`
	GitOpsConnector string    `json:"gitops_connector,omitempty"`
	GitOpsApp       string    `json:"gitops_app,omitempty"`
	Revision        string    `json:"revision"`
	RequestedAt     time.Time `json:"requested_at"`
	Error           string    `json:"error,omitempty"`
}
// ReleaseCandidateTarget pins a concrete repository commit and optional build artifact
// included in a multi-repo or multi-target release candidate snapshot.
type ReleaseCandidateTarget struct {
	TargetID       string `json:"target_id,omitempty"`
	Repo           string `json:"repo"`
	CommitSHA      string `json:"commit_sha"`
	ArtifactID     string `json:"artifact_id,omitempty"`
	ArtifactURI    string `json:"artifact_uri,omitempty"`
	ArtifactDigest string `json:"artifact_digest,omitempty"`
}

// NormalizeReleaseCandidates trims fields and drops blank entries.
func NormalizeReleaseCandidates(in []ReleaseCandidateTarget) []ReleaseCandidateTarget {
	if len(in) == 0 {
		return nil
	}
	out := make([]ReleaseCandidateTarget, 0, len(in))
	for _, c := range in {
		item := ReleaseCandidateTarget{
			TargetID:       strings.TrimSpace(c.TargetID),
			Repo:           strings.TrimSpace(c.Repo),
			CommitSHA:      strings.TrimSpace(c.CommitSHA),
			ArtifactID:     strings.TrimSpace(c.ArtifactID),
			ArtifactURI:    strings.TrimSpace(c.ArtifactURI),
			ArtifactDigest: strings.TrimSpace(c.ArtifactDigest),
		}
		if item.Repo == "" && item.CommitSHA == "" {
			continue
		}
		out = append(out, item)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

type DeploymentPlan struct {
	Mode              string                   `json:"mode,omitempty"`
	Rollout           *Rollout                 `json:"rollout,omitempty"`
	Environment       DeployEnvironment        `json:"environment"`
	Strategy          DeployStrategy           `json:"strategy"`
	PlannedWindow     string                   `json:"planned_window"`
	CandidateSHA      string                   `json:"candidate_sha,omitempty"`
	Candidates        []ReleaseCandidateTarget `json:"candidates,omitempty"`
	ArtifactID        string                   `json:"artifact_id,omitempty"`
	ArtifactURI       string                   `json:"artifact_uri,omitempty"`
	ArtifactDigest    string                   `json:"artifact_digest,omitempty"`
	Connector         string                   `json:"connector,omitempty"`
	RequiredWorkflows []string          `json:"required_workflows,omitempty"`
	GitOpsConnector   string            `json:"gitops_connector,omitempty"`
	GitOpsApp         string            `json:"gitops_app,omitempty"`
	CanaryConnector   string            `json:"canary_connector,omitempty"`
	CanaryWindow      string            `json:"canary_window,omitempty"`
	DeployedAt        string            `json:"deployed_at,omitempty"`
	RollbackSHA       string            `json:"rollback_sha,omitempty"`
	RollbackRef       string            `json:"rollback_ref"`
	RollbackReason    string            `json:"rollback_reason,omitempty"`
	RolledBackAt      string            `json:"rolled_back_at,omitempty"`
	DeployCaseID      string            `json:"deploy_case_id,omitempty"`
	DeployDecisionID  string            `json:"deploy_decision_id,omitempty"`
}

// CIStatusState classifies read-only CI verification status for an exact (repo, workflow, candidate_sha) tuple.
type CIStatusState string

const (
	CIStatusPassed    CIStatusState = "passed"
	CIStatusFailed    CIStatusState = "failed"
	CIStatusRunning   CIStatusState = "running"
	CIStatusCancelled CIStatusState = "cancelled"
	CIStatusMissing   CIStatusState = "missing"
	CIStatusAmbiguous CIStatusState = "ambiguous"
)

// CIWorkflowCheck captures the latest or currently-running CI execution strictly matching (Repo, Workflow, CommitSHA).
type CIWorkflowCheck struct {
	// Evidence is optional connector-supplied context for this exact run.
	Evidence       []TestEvidence            `json:"evidence,omitempty"`
	Attempt        int                       `json:"attempt,omitempty"`
	Provider       string                    `json:"provider"`
	Repo           string                    `json:"repo"`
	Workflow       string                    `json:"workflow"`
	CommitSHA      string                    `json:"commit_sha"`
	Status         CIStatusState             `json:"status"`
	Conclusion     string                    `json:"conclusion,omitempty"`
	RunID          string                    `json:"run_id,omitempty"`
	CompletedAt    string                    `json:"completed_at,omitempty"`
	RunURL         string                    `json:"run_url,omitempty"`
	ReportEvidence map[string][]TestEvidence `json:"report_evidence,omitempty"`
	Jobs           map[string]bool           `json:"jobs,omitempty"`
	FailureSummary string                    `json:"failure_summary,omitempty"`
	FailureLog     string                    `json:"failure_log,omitempty"`
}

// ReleaseCIReport aggregates required workflow checks for a Release's pinned candidate_sha.
type ReleaseCIReport struct {
	Connector         string            `json:"connector,omitempty"`
	Provider          string            `json:"provider,omitempty"`
	Repo              string            `json:"repo,omitempty"`
	CandidateSHA      string            `json:"candidate_sha"`
	RequiredWorkflows []string          `json:"required_workflows,omitempty"`
	OverallStatus     CIStatusState     `json:"overall_status"`
	Checks            []CIWorkflowCheck `json:"checks,omitempty"`
	CheckedAt         string            `json:"checked_at,omitempty"`
	Error             string            `json:"error,omitempty"`
}

// GitOpsSyncStatus classifies Argo CD synchronization state against the target Git revision.
type GitOpsSyncStatus string

const (
	GitOpsSynced      GitOpsSyncStatus = "Synced"
	GitOpsOutOfSync   GitOpsSyncStatus = "OutOfSync"
	GitOpsSyncUnknown GitOpsSyncStatus = "Unknown"
)

// GitOpsHealthStatus classifies Argo CD live cluster application health.
type GitOpsHealthStatus string

const (
	GitOpsHealthy       GitOpsHealthStatus = "Healthy"
	GitOpsProgressing   GitOpsHealthStatus = "Progressing"
	GitOpsDegraded      GitOpsHealthStatus = "Degraded"
	GitOpsMissing       GitOpsHealthStatus = "Missing"
	GitOpsHealthUnknown GitOpsHealthStatus = "Unknown"
)

// ReleaseGitOpsReport captures read-only Argo CD deployment sync and health state for a Release's candidate_sha.
type ReleaseGitOpsReport struct {
	OperationID    string             `json:"operation_id,omitempty"`
	OperationPhase string             `json:"operation_phase,omitempty"`
	Connector      string             `json:"connector,omitempty"`
	Provider       string             `json:"provider"`
	Application    string             `json:"application"`
	CandidateSHA   string             `json:"candidate_sha,omitempty"`
	SyncStatus     GitOpsSyncStatus   `json:"sync_status"`
	SyncedRevision string             `json:"synced_revision,omitempty"`
	RevisionMatch  bool               `json:"revision_match"`
	HealthStatus   GitOpsHealthStatus `json:"health_status"`
	FinishedAt     string             `json:"finished_at,omitempty"`
	AppURL         string             `json:"app_url,omitempty"`
	CheckedAt      string             `json:"checked_at,omitempty"`
	Error          string             `json:"error,omitempty"`
}

// CanaryState classifies read-only post-deploy Prometheus canary observation status.
type CanaryState string

const (
	CanaryObserving   CanaryState = "observing"
	CanaryHealthy     CanaryState = "healthy"
	CanaryBreached    CanaryState = "breached"
	CanaryMissing     CanaryState = "missing"
	CanaryAmbiguous   CanaryState = "ambiguous"
	CanaryUnavailable CanaryState = "unavailable"
)

// CanaryMetricCheck compares pre-deploy baseline vs post-deploy observed Prometheus metric values against an allowlisted threshold.
type CanaryMetricCheck struct {
	Key         string  `json:"key"`
	Unit        string  `json:"unit,omitempty"`
	Baseline    float64 `json:"baseline"`
	HasBefore   bool    `json:"has_before"`
	Current     float64 `json:"current"`
	HasAfter    bool    `json:"has_after"`
	Threshold   float64 `json:"threshold"`
	Direction   string  `json:"direction,omitempty"` // "max" (default: Current > Threshold breaches) | "min"
	Breached    bool    `json:"breached"`
	Status      string  `json:"status,omitempty"` // "ok" | "breached" | "missing" | "ambiguous"
	SeriesCount int     `json:"series_count,omitempty"`
}

// PostDeployStatus classifies the live post-deploy reconciliation verdict comparing
// actual cluster revision, health, and canary observations against the deployed candidate.
type PostDeployStatus string

const (
	PostDeployVerified PostDeployStatus = "verified"
	PostDeployDrifted  PostDeployStatus = "drifted"
	PostDeployDegraded PostDeployStatus = "degraded"
	PostDeployPending  PostDeployStatus = "pending"
)

// PostDeployVerification records the structured post-deploy comparison between the deployed
// candidate/receipt and live GitOps revision/health + Prometheus canary metrics.
type PostDeployVerification struct {
	Status              PostDeployStatus   `json:"status"`
	StageID             string             `json:"stage_id,omitempty"`
	ExpectedSHA         string             `json:"expected_sha,omitempty"`
	ObservedSHA         string             `json:"observed_sha,omitempty"`
	RevisionMatch       *bool              `json:"revision_match,omitempty"`
	SyncStatus          GitOpsSyncStatus   `json:"sync_status,omitempty"`
	HealthStatus        GitOpsHealthStatus `json:"health_status,omitempty"`
	CanaryState         CanaryState        `json:"canary_state,omitempty"`
	RollbackRecommended bool               `json:"rollback_recommended,omitempty"`
	RollbackTarget      string             `json:"rollback_target,omitempty"`
	AlertSummary        string             `json:"alert_summary,omitempty"`
	Reasons             []string           `json:"reasons,omitempty"`
	CheckedAt           string             `json:"checked_at,omitempty"`
}

// EvaluatePostDeployVerification reconciles live GitOps sync/health and Prometheus canary
// telemetry against rel's deployed candidate SHA (or stage-deployed SHA), returning a
// structured verdict with rollback guidance when drift or degradation is detected.
func EvaluatePostDeployVerification(rel Release, stageID string, gitops *ReleaseGitOpsReport, canary *ReleaseCanaryReport) *PostDeployVerification {
	if gitops == nil && canary == nil {
		return nil
	}
	stageID = strings.TrimSpace(stageID)
	expectedSHA := strings.TrimSpace(rel.Deployment.CandidateSHA)
	if stageID != "" && rel.StageDeployedSHA != nil {
		if s := strings.TrimSpace(rel.StageDeployedSHA[stageID]); s != "" {
			expectedSHA = s
		}
	}
	rollbackTarget := strings.TrimSpace(rel.Deployment.RollbackSHA)
	if rollbackTarget == "" {
		rollbackTarget = strings.TrimSpace(rel.Deployment.RollbackRef)
	}
	checkedAt := time.Now().UTC().Format(time.RFC3339)
	if gitops != nil && strings.TrimSpace(gitops.CheckedAt) != "" {
		checkedAt = strings.TrimSpace(gitops.CheckedAt)
	} else if canary != nil && strings.TrimSpace(canary.CheckedAt) != "" {
		checkedAt = strings.TrimSpace(canary.CheckedAt)
	}

	out := &PostDeployVerification{
		Status:         PostDeployVerified,
		StageID:        stageID,
		ExpectedSHA:    expectedSHA,
		RollbackTarget: rollbackTarget,
		CheckedAt:      checkedAt,
	}

	hasDegraded := false
	hasDrifted := false
	hasPending := false

	if gitops != nil {
		out.SyncStatus = gitops.SyncStatus
		out.HealthStatus = gitops.HealthStatus
		out.ObservedSHA = strings.TrimSpace(gitops.SyncedRevision)
		if strings.TrimSpace(gitops.Error) != "" {
			hasPending = true
			out.Reasons = append(out.Reasons, "GitOps 상태 조회 오류: "+strings.TrimSpace(gitops.Error))
		} else {
			if expectedSHA != "" && out.ObservedSHA != "" {
				matched := gitops.RevisionMatch || strings.EqualFold(out.ObservedSHA, expectedSHA)
				out.RevisionMatch = &matched
				if !matched {
					hasDrifted = true
					out.Reasons = append(out.Reasons, fmt.Sprintf("실제 운영 리비전(%s)이 배포 기준 SHA(%s)와 불일치합니다 (drift)", out.ObservedSHA, expectedSHA))
				}
			} else if expectedSHA != "" && gitops.SyncStatus == GitOpsSynced && !gitops.RevisionMatch {
				matched := false
				out.RevisionMatch = &matched
				hasDrifted = true
				out.Reasons = append(out.Reasons, fmt.Sprintf("실제 운영 리비전이 배포 기준 SHA(%s)와 일치하지 않습니다 (drift)", expectedSHA))
			}
			if gitops.SyncStatus == GitOpsOutOfSync {
				hasDrifted = true
				out.Reasons = append(out.Reasons, "GitOps 동기화 상태 이상 (OutOfSync)")
			} else if gitops.SyncStatus == GitOpsSyncUnknown {
				hasPending = true
			}
			switch gitops.HealthStatus {
			case GitOpsDegraded, GitOpsMissing:
				hasDegraded = true
				out.Reasons = append(out.Reasons, fmt.Sprintf("운영 헬스 상태 이상 (%s)", gitops.HealthStatus))
			case GitOpsProgressing, GitOpsHealthUnknown:
				hasPending = true
			}
		}
	}

	if canary != nil {
		out.CanaryState = canary.State
		if strings.TrimSpace(canary.Error) != "" {
			hasPending = true
			out.Reasons = append(out.Reasons, "카나리 지표 조회 오류: "+strings.TrimSpace(canary.Error))
		} else {
			switch canary.State {
			case CanaryBreached:
				hasDegraded = true
				out.Reasons = append(out.Reasons, "카나리 관측 지표 임계치 위반 (breached)")
			case CanaryObserving, CanaryMissing, CanaryAmbiguous, CanaryUnavailable:
				hasPending = true
			}
		}
	}

	switch {
	case hasDegraded:
		out.Status = PostDeployDegraded
		out.RollbackRecommended = true
	case hasDrifted:
		out.Status = PostDeployDrifted
		out.RollbackRecommended = true
	case hasPending:
		out.Status = PostDeployPending
	default:
		out.Status = PostDeployVerified
	}

	if out.RollbackRecommended {
		summary := strings.Join(out.Reasons, "; ")
		if rollbackTarget != "" {
			summary = fmt.Sprintf("%s — 롤백 기준점: %s", summary, rollbackTarget)
		}
		out.AlertSummary = summary
	}
	return out
}

// ReleaseCanaryReport summarizes read-only Prometheus observation over `[deployed_at, deployed_at + window]`.
type ReleaseCanaryReport struct {
	Connector    string              `json:"connector,omitempty"`
	Provider     string              `json:"provider"`
	ReleaseID    string              `json:"release_id"`
	DeployedAt   string              `json:"deployed_at,omitempty"`
	Window       string              `json:"window"`
	WindowEndAt  string              `json:"window_end_at,omitempty"`
	State        CanaryState         `json:"state"`
	Metrics      []CanaryMetricCheck `json:"metrics,omitempty"`
	DashboardURL string              `json:"dashboard_url,omitempty"`
	CheckedAt    string              `json:"checked_at,omitempty"`
	Error        string              `json:"error,omitempty"`
}

// DocAuthority explicitly separates unapproved external/vault reference documents and exported reports from ratified NERV knowledge.
const (
	DocAuthorityReferenceOnly      = "reference_only"
	DocAuthorityRetrospectiveDraft = "retrospective_draft"
	DocAuthorityReleaseNotesDraft  = "release_notes_draft"
)

// DocSnapshot represents a point-in-time read of an external Confluence page or local Obsidian Markdown note.
type DocSnapshot struct {
	Provider        string    `json:"provider"` // "obsidian" | "confluence"
	SourceName      string    `json:"source_name,omitempty"`
	DocID           string    `json:"doc_id"`
	Title           string    `json:"title"`
	OriginZone      zone.Zone `json:"origin_zone"`
	Version         string    `json:"version"`
	SHA256          string    `json:"sha256"`
	URL             string    `json:"url,omitempty"`
	SnapshotExcerpt string    `json:"snapshot_excerpt,omitempty"`
}

// DocReference pins the exact version and content SHA-256 of a runbook/requirement/vault document
// read when preparing or reviewing a Case or DecisionItem (`authority == "reference_only"`, never auto-approved).
type DocReference struct {
	RefID           string    `json:"ref_id"`
	CaseID          string    `json:"case_id"`
	DecisionID      string    `json:"decision_id,omitempty"`
	PostDecision    bool      `json:"post_decision,omitempty"`
	Provider        string    `json:"provider"` // "obsidian" | "confluence"
	SourceName      string    `json:"source_name,omitempty"`
	DocID           string    `json:"doc_id"`
	Title           string    `json:"title"`
	OriginZone      zone.Zone `json:"origin_zone"`
	Authority       string    `json:"authority"` // always "reference_only"
	ExternalSourced bool      `json:"external_sourced"`
	ReviewedVersion string    `json:"reviewed_version"`
	ReviewedSHA256  string    `json:"reviewed_sha256"`
	URL             string    `json:"url,omitempty"`
	SnapshotExcerpt string    `json:"snapshot_excerpt,omitempty"`
	AttachedAt      string    `json:"attached_at"`
	// Live drift fields populated at read time (never mutating the recorded ReviewedVersion/ReviewedSHA256!):
	CurrentVersion string `json:"current_version,omitempty"`
	CurrentSHA256  string `json:"current_sha256,omitempty"`
	Drifted        bool   `json:"drifted,omitempty"`
	DriftNotice    string `json:"drift_notice,omitempty"`
}

// RetroExportReceipt records an Obsidian Vault or Confluence Case report/retrospective publication for a closed Case.
type RetroExportReceipt struct {
	CaseID            string    `json:"case_id"`
	Provider          string    `json:"provider,omitempty"` // "obsidian" | "confluence"
	Vault             string    `json:"vault,omitempty"`
	Connector         string    `json:"connector,omitempty"`
	DocID             string    `json:"doc_id,omitempty"`
	Title             string    `json:"title,omitempty"`
	Version           string    `json:"version,omitempty"`
	URL               string    `json:"url,omitempty"`
	RelPath           string    `json:"rel_path,omitempty"`
	AbsPath           string    `json:"abs_path,omitempty"`
	SHA256            string    `json:"sha256"`
	Zone              zone.Zone `json:"zone"`
	Authority         string    `json:"authority"` // always "retrospective_draft"
	PreservedExisting bool      `json:"preserved_existing,omitempty"`
	ExportedAt        string    `json:"exported_at"`
}

// PublishedDocReceipt records an outbound Case report or Release Notes document published to Obsidian Vault or Confluence.
type PublishedDocReceipt struct {
	EntityKind        string    `json:"entity_kind"` // "case" | "release"
	EntityID          string    `json:"entity_id"`
	Provider          string    `json:"provider"` // "obsidian" | "confluence"
	SourceName        string    `json:"source_name,omitempty"`
	DocID             string    `json:"doc_id,omitempty"`
	Title             string    `json:"title,omitempty"`
	Version           string    `json:"version,omitempty"`
	URL               string    `json:"url,omitempty"`
	RelPath           string    `json:"rel_path,omitempty"`
	SHA256            string    `json:"sha256"`
	Zone              zone.Zone `json:"zone"`
	Authority         string    `json:"authority"`
	PreservedExisting bool      `json:"preserved_existing,omitempty"`
	PublishedAt       string    `json:"published_at"`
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
	return rs == ReleaseReleased || rs == ReleaseRollbackFailed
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

// DeploymentReceipt is an immutable audit record persisted on ReleaseDeployed capturing
// exactly what candidate and artifact were deployed to which stage/environment, under which
// approval decision, by whom, and when.
type DeploymentReceipt struct {
	ReceiptID          string            `json:"receipt_id"`
	StageID            string            `json:"stage_id,omitempty"`
	Environment        DeployEnvironment `json:"environment"`
	Version            string            `json:"version"`
	CandidateSHA       string            `json:"candidate_sha,omitempty"`
	ArtifactID         string            `json:"artifact_id,omitempty"`
	ArtifactURI        string            `json:"artifact_uri,omitempty"`
	ArtifactDigest     string            `json:"artifact_digest,omitempty"`
	DeployDecisionID   string            `json:"deploy_decision_id,omitempty"`
	DeployCaseID       string            `json:"deploy_case_id,omitempty"`
	VerifiedMilestones []string          `json:"verified_milestones,omitempty"`
	GitOpsConnector    string            `json:"gitops_connector,omitempty"`
	GitOpsApp          string            `json:"gitops_app,omitempty"`
	RolloutID          string            `json:"rollout_id,omitempty"`
	ActorKind          string            `json:"actor_kind,omitempty"`
	ActorID            string            `json:"actor_id,omitempty"`
	DeployedAt         string            `json:"deployed_at"`
}

type Release struct {
	TestPlanReview     *TestPlanReview         `json:"test_plan_review,omitempty"`
	TestDispatches     map[string]TestDispatch `json:"test_dispatches,omitempty"`
	WorkspaceID        string                  `json:"workspace_id,omitempty"`
	ProjectID          string                  `json:"project_id,omitempty"`
	TargetIDs          []string                `json:"target_ids,omitempty"`
	StageStates        map[string]ReleaseState `json:"stage_states,omitempty"`
	StageRollouts      []StageRollout          `json:"stage_rollouts,omitempty"`
	StageDeployedSHA   map[string]string       `json:"stage_deployed_sha,omitempty"`
	StageStrategies    map[string]DeployStrategy `json:"stage_strategies,omitempty"`
	StageUpstreams     map[string][]string     `json:"stage_upstreams,omitempty"`
	DeploymentReceipts []DeploymentReceipt     `json:"deployment_receipts,omitempty"`
	TargetRepoID    string                    `json:"target_repo_id,omitempty"`
	ReleaseBranch   string                    `json:"release_branch,omitempty"`
	BaseBranch      string                    `json:"base_branch,omitempty"`
	ReleaseID      string                  `json:"release_id"`
	Version        string                  `json:"version"`
	Title          string                  `json:"title"`
	Zone           zone.Zone               `json:"zone"`
	State          ReleaseState            `json:"state"`
	FreezeDate     string                  `json:"freeze_date"`
	ReleaseDate    string                  `json:"release_date"`
	IncludedCases  []string                `json:"included_cases,omitempty"`
	IncludedIssue  []string                `json:"included_issues,omitempty"`
	PinnedPRs      []PinnedReleasePR       `json:"pinned_prs,omitempty"`
	TestSchedule   []TestMilestone         `json:"test_schedule"`
	Deployment     DeploymentPlan          `json:"deployment"`
	PostDeploy     *PostDeployVerification `json:"post_deploy,omitempty"`
}

// NormalizeReleaseBranch trims and validates a git branch name for release isolation.
func NormalizeReleaseBranch(raw string) string {
	b := strings.TrimSpace(raw)
	b = strings.TrimPrefix(b, "refs/heads/")
	b = strings.Trim(b, "/")
	if b == "" || strings.Contains(b, "..") || strings.ContainsAny(b, " \t\r\n~^:?*[\\") {
		return ""
	}
	return b
}

// DefaultReleaseBranch derives a deterministic isolated release branch name (e.g. "release/v0.10.74").
func DefaultReleaseBranch(version, releaseID string) string {
	slug := strings.TrimSpace(version)
	if slug == "" {
		slug = strings.TrimSpace(releaseID)
	}
	slug = strings.ReplaceAll(slug, " ", "-")
	return NormalizeReleaseBranch("release/" + slug)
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

// ReadinessReport summarizes whether a Release is safe to deploy and lists human-readable blockers.
type ReadinessReport struct {
	Ready            bool     `json:"ready"`
	MilestonesPassed int      `json:"milestones_passed"`
	MilestonesTotal  int      `json:"milestones_total"`
	Blockers         []string `json:"blockers"`
}

// ReleasePRStatus summarizes the live GitHub/GitLab Pull Request state for an included Case.
type ReleasePRStatus struct {
	MergeSHA   string `json:"merge_sha,omitempty"`
	CaseID     string `json:"case_id"`
	Connector  string `json:"connector,omitempty"`
	Repo       string `json:"repo,omitempty"`
	Number     int    `json:"number"`
	Title      string `json:"title,omitempty"`
	URL        string `json:"url,omitempty"`
	HeadBranch     string `json:"head_branch,omitempty"`
	BaseBranch     string `json:"base_branch,omitempty"`
	HeadSHA        string `json:"head_sha,omitempty"`
	PinnedHeadSHA  string `json:"pinned_head_sha,omitempty"`
	HeadSHADrifted bool   `json:"head_sha_drifted,omitempty"`
	State          string `json:"state"` // "open" | "merged" | "closed" | "unknown"
	Draft      bool   `json:"draft,omitempty"`
	Merged     bool   `json:"merged"`
	Mergeable  *bool  `json:"mergeable,omitempty"`
	CIStatus   string `json:"ci_status,omitempty"` // "passed" | "running" | "failed" | "unknown"
	CISummary  string `json:"ci_summary,omitempty"`
	Error      string `json:"error,omitempty"`
}

// ReleasePRReport aggregates Pull Request merge-gate readiness across all included Cases of a Release.
type ReleasePRReport struct {
	ReferenceURLs []string `json:"reference_urls,omitempty"`
	PullRequests  []ReleasePRStatus `json:"pull_requests"`
	OpenCount     int               `json:"open_count"`
	MergedCount   int               `json:"merged_count"`
	ConflictCount int               `json:"conflict_count"`
	AllMerged     bool              `json:"all_merged"`
	CheckedAt     time.Time         `json:"checked_at"`
}

// ApplyPRReadinessBlockers adds human-readable blockers to rep when any included Case PR
// is not yet merged, has merge conflicts, is still a draft, closed without merge, or failed inspection.
func ApplyPRReadinessBlockers(rep *ReadinessReport, prRep *ReleasePRReport) {
	if rep == nil || prRep == nil || len(prRep.PullRequests) == 0 {
		return
	}
	var added []string
	for _, pr := range prRep.PullRequests {
		if pr.Merged {
			continue
		}
		switch {
		case pr.Error != "":
			added = append(added, fmt.Sprintf("포함된 케이스 %s의 PR #%d 상태 조회 실패: %s", pr.CaseID, pr.Number, pr.Error))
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
	ErrDeployDecisionReused    = errors.New("deploy approval decision was already consumed")
	ErrStaleRollout            = errors.New("stale rollout revision does not match current candidate")
	ErrPostDeployUnhealthy     = errors.New("post-deploy verification detected drift or degradation")
)

// ValidateRelease checks structural and typed-environment invariants of a Release plan.
func ValidateRelease(r Release) error {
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
	stageID = strings.TrimSpace(stageID)
	if stageID == "" || len(r.StageUpstreams) == 0 {
		return false
	}
	ups := r.StageUpstreams[stageID]
	if len(ups) == 0 {
		return false
	}
	for _, up := range ups {
		if len(r.TargetIDs) > 0 && !slices.Contains(r.TargetIDs, up) {
			continue
		}
		if r.StageStates == nil || r.StageStates[up] != ReleaseReleased {
			return true
		}
		if binding := r.Deployment.CandidateBindingHash(); binding != "" && r.StageDeployedSHA != nil {
			if deployedSHA := strings.TrimSpace(r.StageDeployedSHA[up]); deployedSHA != "" && !strings.EqualFold(deployedSHA, binding) && !strings.EqualFold(deployedSHA, strings.TrimSpace(r.Deployment.CandidateSHA)) {
				return true
			}
		}
	}
	return false
}

// CheckStageReadiness evaluates readiness strictly for a single stage in a
// multi-stage release: only milestones belonging to stageID (and untagged
// release-wide milestones only on the primary stage) and stageEnv's approval policy are checked.
// Release-wide TestPlanReview coverage is evaluated against the full release TestSchedule so
// downstream stages (e.g. prod/post-release) are not falsely blocked when cases are covered
// by upstream stage verification steps.
func (r Release) CheckStageReadiness(stageID string, stageEnv DeployEnvironment, issues map[string]Issue, resolvedDecisions map[string]VerifiedDecision) ReadinessReport {
	stageID = strings.TrimSpace(stageID)
	if stageID == "" {
		return r.CheckReadiness(issues, resolvedDecisions)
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
	for _, m := range r.TestSchedule {
		if m.StageID == stageID || (m.StageID == "" && (len(r.TargetIDs) <= 1 || stageID == primaryStage)) {
			filtered = append(filtered, m)
		}
	}
	scoped.TestSchedule = filtered
	if stageEnv != "" {
		scoped.Deployment.Environment = stageEnv
	}
	rep := scoped.CheckReadiness(issues, resolvedDecisions)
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

// CandidateForRepo resolves the pinned candidate snapshot entry for a repository and/or stage.
func (d DeploymentPlan) CandidateForRepo(repo, stageID string) (ReleaseCandidateTarget, bool) {
	wantRepo := strings.TrimSpace(repo)
	wantStage := strings.TrimSpace(stageID)
	if len(d.Candidates) > 0 {
		if wantRepo != "" && wantStage != "" {
			for _, c := range d.Candidates {
				if strings.EqualFold(strings.TrimSpace(c.Repo), wantRepo) && strings.TrimSpace(c.TargetID) == wantStage {
					return c, true
				}
			}
		}
		if wantRepo != "" {
			for _, c := range d.Candidates {
				if strings.EqualFold(strings.TrimSpace(c.Repo), wantRepo) {
					return c, true
				}
			}
			return ReleaseCandidateTarget{}, false
		}
		if wantStage != "" {
			for _, c := range d.Candidates {
				if strings.TrimSpace(c.TargetID) == wantStage {
					return c, true
				}
			}
		}
		if len(d.Candidates) == 1 {
			return d.Candidates[0], true
		}
		return ReleaseCandidateTarget{}, false
	}
	if sha := strings.TrimSpace(d.CandidateSHA); sha != "" {
		return ReleaseCandidateTarget{CommitSHA: sha}, true
	}
	return ReleaseCandidateTarget{}, false
}

// CandidateBindingHash returns a deterministic fingerprint representing the exact
// release candidate snapshot (all target repos, commit SHAs, and artifact identifiers).
// For legacy single-repo releases without artifact metadata, it returns CandidateSHA directly.
func (d DeploymentPlan) CandidateBindingHash() string {
	candidates := NormalizeReleaseCandidates(d.Candidates)
	if len(candidates) == 0 {
		return strings.TrimSpace(d.CandidateSHA)
	}
	if len(candidates) == 1 &&
		candidates[0].ArtifactID == "" &&
		candidates[0].ArtifactURI == "" &&
		candidates[0].ArtifactDigest == "" &&
		strings.TrimSpace(d.CandidateSHA) != "" &&
		strings.EqualFold(candidates[0].CommitSHA, strings.TrimSpace(d.CandidateSHA)) {
		return strings.TrimSpace(d.CandidateSHA)
	}
	sort.Slice(candidates, func(i, j int) bool {
		ri, rj := strings.ToLower(candidates[i].Repo), strings.ToLower(candidates[j].Repo)
		if ri != rj {
			return ri < rj
		}
		ti, tj := strings.ToLower(candidates[i].TargetID), strings.ToLower(candidates[j].TargetID)
		if ti != tj {
			return ti < tj
		}
		return candidates[i].CommitSHA < candidates[j].CommitSHA
	})
	var b strings.Builder
	for _, c := range candidates {
		fmt.Fprintf(&b, "%s|%s|%s|%s|%s|%s\n",
			strings.ToLower(c.TargetID),
			strings.ToLower(c.Repo),
			strings.ToLower(c.CommitSHA),
			c.ArtifactID,
			c.ArtifactURI,
			strings.ToLower(c.ArtifactDigest),
		)
	}
	sum := sha256.Sum256([]byte(b.String()))
	return "cand:" + hex.EncodeToString(sum[:16])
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

func (r Release) CheckReadiness(issues map[string]Issue, resolvedDecisions map[string]VerifiedDecision) ReadinessReport {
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
		if m.Status == MilestonePassed {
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
	if r.Deployment.Environment == EnvProduction {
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
func RenderReleaseMarkdown(r Release, issues map[string]Issue, resolvedDecisions map[string]VerifiedDecision) string {
	readiness := r.CheckReadiness(issues, resolvedDecisions)
	statusBadge := "승인 대기 / 점검 중"
	switch {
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

// ExternalLink represents a zone-filtered, scheme-validated external tracker/PR/incident reference for Web UI rendering.
type ExternalLink struct {
	Provider string `json:"provider"`
	Kind     string `json:"kind"` // "issue" | "pr" | "incident" | "tracker"
	Ref      string `json:"ref"`
	Label    string `json:"label"`
	URL      string `json:"url,omitempty"`
}

// SanitizeExternalHTTPURL accepts only valid absolute http/https URLs without embedded credentials.
func SanitizeExternalHTTPURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || u.User != nil {
		return ""
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return ""
	}
	return u.String()
}

// ResolveExternalLinks converts canonical external_ref and external_pr_refs (plus stored or connector-derived URLs)
// into deduplicated ExternalLink items for UI display.
func ResolveExternalLinks(extRef, extURL string, prRefs []string, prURLs map[string]string, providerOrigins map[string]string) []ExternalLink {
	var out []ExternalLink
	seen := make(map[string]bool)
	addLink := func(ref, explicitURL string, isPR bool) {
		r := strings.TrimSpace(ref)
		if r == "" || seen[r] {
			return
		}
		seen[r] = true
		link := buildExternalLink(r, explicitURL, isPR, providerOrigins)
		out = append(out, link)
	}
	if strings.TrimSpace(extRef) != "" {
		isPR := slices.Contains(prRefs, strings.TrimSpace(extRef)) || strings.Contains(extRef, "!")
		u := extURL
		if u == "" && prURLs != nil {
			u = prURLs[strings.TrimSpace(extRef)]
		}
		addLink(extRef, u, isPR)
	}
	for _, pr := range prRefs {
		u := ""
		if prURLs != nil {
			u = prURLs[strings.TrimSpace(pr)]
		}
		addLink(pr, u, true)
	}
	return out
}

func buildExternalLink(ref, explicitURL string, isPR bool, origins map[string]string) ExternalLink {
	safeURL := SanitizeExternalHTTPURL(explicitURL)
	provider, rest, hasColon := strings.Cut(ref, ":")
	if !hasColon {
		return ExternalLink{Provider: "external", Kind: "tracker", Ref: ref, Label: ref, URL: safeURL}
	}
	prov := strings.ToLower(strings.TrimSpace(provider))
	origin := ""
	if origins != nil {
		origin = strings.TrimRight(SanitizeExternalHTTPURL(origins[prov]), "/")
	}
	switch prov {
	case "github":
		repo, num, ok := strings.Cut(rest, "#")
		label := "GitHub " + rest
		if ok {
			if isPR {
				label = "GitHub PR #" + num
			} else {
				label = "GitHub #" + num
			}
			if safeURL == "" {
				webBase := "https://github.com"
				if origin != "" && origin != "https://api.github.com" {
					webBase = strings.TrimSuffix(origin, "/api/v3")
				}
				seg := "issues"
				if isPR {
					seg = "pull"
				}
				safeURL = SanitizeExternalHTTPURL(fmt.Sprintf("%s/%s/%s/%s", webBase, repo, seg, num))
			}
		}
		kind := "issue"
		if isPR {
			kind = "pr"
		}
		return ExternalLink{Provider: "github", Kind: kind, Ref: ref, Label: label, URL: safeURL}

	case "gitlab":
		if idx := strings.LastIndex(rest, "!"); idx > 0 {
			repo, iid := rest[:idx], rest[idx+1:]
			if safeURL == "" {
				webBase := "https://gitlab.com"
				if origin != "" {
					webBase = strings.TrimSuffix(origin, "/api/v4")
				}
				safeURL = SanitizeExternalHTTPURL(fmt.Sprintf("%s/%s/-/merge_requests/%s", webBase, repo, iid))
			}
			return ExternalLink{Provider: "gitlab", Kind: "pr", Ref: ref, Label: "GitLab MR !" + iid, URL: safeURL}
		}
		if idx := strings.LastIndex(rest, "#"); idx > 0 {
			repo, iid := rest[:idx], rest[idx+1:]
			if safeURL == "" {
				webBase := "https://gitlab.com"
				if origin != "" {
					webBase = strings.TrimSuffix(origin, "/api/v4")
				}
				safeURL = SanitizeExternalHTTPURL(fmt.Sprintf("%s/%s/-/issues/%s", webBase, repo, iid))
			}
			return ExternalLink{Provider: "gitlab", Kind: "issue", Ref: ref, Label: "GitLab #" + iid, URL: safeURL}
		}
		return ExternalLink{Provider: "gitlab", Kind: "issue", Ref: ref, Label: "GitLab " + rest, URL: safeURL}

	case "jira":
		if safeURL == "" && origin != "" {
			safeURL = SanitizeExternalHTTPURL(origin + "/browse/" + url.PathEscape(rest))
		}
		return ExternalLink{Provider: "jira", Kind: "issue", Ref: ref, Label: "Jira " + rest, URL: safeURL}

	case "linear":
		return ExternalLink{Provider: "linear", Kind: "issue", Ref: ref, Label: "Linear " + rest, URL: safeURL}

	case "sentry":
		short := rest
		if idx := strings.LastIndex(rest, "#"); idx >= 0 {
			short = "#" + rest[idx+1:]
		}
		return ExternalLink{Provider: "sentry", Kind: "incident", Ref: ref, Label: "Sentry " + short, URL: safeURL}

	case "alertmanager":
		short := rest
		if idx := strings.LastIndex(rest, "#"); idx >= 0 {
			short = "#" + rest[idx+1:]
		}
		return ExternalLink{Provider: "alertmanager", Kind: "incident", Ref: ref, Label: "Alert " + short, URL: safeURL}

	case "slack":
		return ExternalLink{Provider: "slack", Kind: "tracker", Ref: ref, Label: "Slack " + rest, URL: safeURL}

	case "confluence":
		return ExternalLink{Provider: "confluence", Kind: "doc", Ref: ref, Label: "Confluence " + rest, URL: safeURL}

	case "obsidian":
		return ExternalLink{Provider: "obsidian", Kind: "doc", Ref: ref, Label: "Obsidian " + rest, URL: safeURL}

	case "argocd":
		return ExternalLink{Provider: "argocd", Kind: "gitops", Ref: ref, Label: "Argo CD " + rest, URL: safeURL}

	case "prometheus":
		return ExternalLink{Provider: "prometheus", Kind: "canary", Ref: ref, Label: "Prometheus " + rest, URL: safeURL}

	default:
		return ExternalLink{Provider: prov, Kind: "tracker", Ref: ref, Label: prov + ":" + rest, URL: safeURL}
	}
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
