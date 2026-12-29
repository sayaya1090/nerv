package delivery

import (
	"fmt"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"strings"
	"time"
)

// CIStatusState classifies read-only CI verification status for an exact (repo, workflow, candidate_sha) tuple.
type CIStatusState string

const (
	CIStatusPassed    CIStatusState = "passed"
	CIStatusFailed    CIStatusState = "failed"
	CIStatusRunning   CIStatusState = "running"
	CIStatusPending   CIStatusState = "pending"
	CIStatusCancelled CIStatusState = "cancelled"
	CIStatusMissing   CIStatusState = "missing"
	CIStatusAmbiguous CIStatusState = "ambiguous"
	CIStatusUnknown   CIStatusState = "unknown"
)

// Valid reports whether s is a recognized CIStatusState enum value.
func (s CIStatusState) Valid() bool {
	switch s {
	case CIStatusPassed, CIStatusFailed, CIStatusRunning, CIStatusPending, CIStatusCancelled, CIStatusMissing, CIStatusAmbiguous, CIStatusUnknown:
		return true
	default:
		return false
	}
}

// NormalizeCIStatusState maps raw CI status strings onto a canonical CIStatusState.
func NormalizeCIStatusState(raw string) CIStatusState {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "passed", "success", "completed", "skipped", "neutral":
		return CIStatusPassed
	case "failed", "failure", "error", "timed_out":
		return CIStatusFailed
	case "running", "in_progress", "queued":
		return CIStatusRunning
	case "pending":
		return CIStatusPending
	case "cancelled", "canceled":
		return CIStatusCancelled
	case "missing":
		return CIStatusMissing
	case "ambiguous":
		return CIStatusAmbiguous
	default:
		return CIStatusUnknown
	}
}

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
func EvaluatePostDeployVerification(rel Release, stageID string, gitops *ReleaseGitOpsReport, canary *ReleaseCanaryReport, at time.Time) *PostDeployVerification {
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
	checkedAt := at.UTC().Format(time.RFC3339)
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
