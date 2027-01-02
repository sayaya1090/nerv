package ledger

import (
	"encoding/json"
	"time"

	"github.com/sayaya1090/nerv/internal/core/zone"
)

const CurrentSchemaVersion = 1

// Type names a persisted fact event in either a Global or Case JSONL ledger.
type Type string

// Global ledger fact event vocabulary (must match docs/CONTRACTS.md §1.1).
const (
	GenericStageChanged     Type = "stage.generic_changed"
	SeatProposed            Type = "seat.proposed"
	SeatProvisioned         Type = "seat.provisioned"
	SeatDelegateSwitched    Type = "seat.delegate_switched"
	SeatRetired             Type = "seat.retired"
	DelegateStatusChanged   Type = "delegate.status_changed"
	ReflectionRecorded      Type = "reflection.recorded"
	DreamConsolidated       Type = "dream.consolidated"
	DossierPruned           Type = "dossier.pruned"
	ArtifactPublished       Type = "artifact.published"
	ArtifactDeclassified    Type = "artifact.declassified"
	ArtifactDeclassRejected Type = "artifact.declass_rejected"
	ArtifactRead            Type = "artifact.read"
	ArtifactStaleMarked     Type = "artifact.stale_marked"
	FeedbackRecorded        Type = "feedback.recorded"
	IssueOpened             Type = "issue.opened"
	IssueHandlingSet        Type = "issue.handling_set"
	IssueUpdated            Type = "issue.updated"
	ReleasePlanned          Type = "release.planned"
	ReleaseRerunClaimed     Type = "release.rerun_claimed"
	ReleaseTestUpdated      Type = "release.test_updated"
	ReleaseDeployed         Type = "release.deployed"
	ReleaseRolledBack       Type = "release.rolled_back"
	ReleaseDocPublished     Type = "release.doc_published"
	ReleasePRMerged         Type = "release.pr_merged"
	RuntimeConfigured       Type = "runtime.configured"
	OrgProposalCreated      Type = "org.proposal.created"
	OrgProposalRevised      Type = "org.proposal.revised"
	OrgProposalApproved     Type = "org.proposal.approved"
	OrgProposalDeferred     Type = "org.proposal.deferred"
	OrgProposalRejected     Type = "org.proposal.rejected"

	OrgProvisionStarted       Type = "org.provision.started"
	OrgProvisionStepStarted   Type = "org.provision.step_started"
	OrgProvisionStepCompleted Type = "org.provision.step_completed"
	OrgProvisionFailed        Type = "org.provision.failed"
	OrgProvisionCompleted     Type = "org.provision.completed"
)

// Case ledger fact event vocabulary (must match docs/CONTRACTS.md §1.2).
const (
	IssueDependenciesUpdated  Type = "issue.dependencies.updated"
	CaseDependenciesUpdated   Type = "case.dependencies.updated"
	CaseDispatch              Type = "case.dispatch"
	SeatRecommended           Type = "case.seat_recommended"
	CaseProjectSettings       Type = "case.project_settings"
	CaseRetryUpdated          Type = "case.retry_updated"
	CaseOpened                Type = "case.opened"
	EvidenceRecorded          Type = "evidence.recorded"
	HillMoved                 Type = "hill.moved"
	CaseClosed                Type = "case.closed"
	DecisionRequested         Type = "decision.requested"
	DecisionInquired          Type = "decision.inquired"
	DecisionResolved          Type = "decision.resolved"
	PactDrafted               Type = "pact.drafted"
	PactRevised               Type = "pact.revised"
	PactRatified              Type = "pact.ratified"
	CellCheckpoint            Type = "cell.checkpoint"
	CellCompleted             Type = "cell.completed"
	GateEvaluated             Type = "gate.evaluated"
	DefectObserved            Type = "defect.observed"
	CaseSplitLinked           Type = "case.split_linked"
	CaseScopeExpanded         Type = "case.scope_expanded"
	AssignmentResultSubmitted Type = "assignment.result_submitted"
	PeerWorkUpdated           Type = "peer.work_updated"
	HandoffRated              Type = "handoff.rated"
	DocReferenced             Type = "doc.referenced"
	RetroExported             Type = "retro.exported"
	CasePRLinked              Type = "case.pr_linked"
	CaseWorkspaceAssigned     Type = "case.workspace_assigned"
	CaseReleaseOptionsUpdated Type = "case.release_options_updated"
)

// GlobalFactTypes returns the canonical global ledger vocabulary.
func GlobalFactTypes() []Type {
	return []Type{
		IssueDependenciesUpdated, CaseDependenciesUpdated, GenericStageChanged, SeatProposed, SeatProvisioned, SeatDelegateSwitched, SeatRetired,
		DelegateStatusChanged,
		ReflectionRecorded, DreamConsolidated, DossierPruned,
		ArtifactPublished, ArtifactDeclassified, ArtifactDeclassRejected,
		ArtifactRead, ArtifactStaleMarked,
		FeedbackRecorded, IssueOpened, IssueUpdated, IssueHandlingSet,
		ReleasePlanned, ReleaseRerunClaimed, ReleaseTestUpdated, ReleaseDeployed, ReleaseRolledBack, ReleaseDocPublished, ReleasePRMerged,
		RuntimeConfigured,
		OrgProposalCreated, OrgProposalRevised, OrgProposalApproved, OrgProposalDeferred, OrgProposalRejected,
		OrgProvisionStarted, OrgProvisionStepStarted, OrgProvisionStepCompleted, OrgProvisionFailed, OrgProvisionCompleted,
	}
}

// CaseFactTypes returns the canonical case ledger vocabulary.
func CaseFactTypes() []Type {
	return []Type{
		CaseOpened, CaseDispatch, SeatRecommended, CaseProjectSettings, CaseRetryUpdated, EvidenceRecorded, HillMoved, CaseClosed,
		DecisionRequested, DecisionInquired, DecisionResolved,
		PactDrafted, PactRevised, PactRatified,
		CellCheckpoint, CellCompleted, GateEvaluated, HandoffRated, PeerWorkUpdated, AssignmentResultSubmitted, DefectObserved, CaseScopeExpanded, CaseSplitLinked,
		DocReferenced, RetroExported, CasePRLinked, CaseWorkspaceAssigned, CaseReleaseOptionsUpdated,
	}
}

// Actor identifies who caused an event.
type Actor struct {
	Kind string `json:"kind"` // manager | coordinator | seat
	ID   string `json:"id"`
}

// Event is the common append-only JSONL envelope across global and case ledgers.
type Event struct {
	SchemaVersion int             `json:"schema_version"`
	Stream        string          `json:"stream"`
	Seq           int64           `json:"seq"`
	CaseID        string          `json:"case_id,omitempty"`
	Type          Type            `json:"type"`
	Zone          zone.Zone       `json:"zone"`
	Actor         Actor           `json:"actor"`
	TS            time.Time       `json:"ts"`
	Data          json.RawMessage `json:"data"`
}
