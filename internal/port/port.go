package port

import (
	"context"
	"errors"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"time"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/dossier"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

// ErrLedgerSeqConflict indicates that a concurrent writer appended to the target stream after expectedLastSeq.
var (
	ErrRunnerNotAllowed         = errors.New("runner_id is not in allowlist")
	ErrLedgerSeqConflict        = errors.New("ledger stream sequence changed concurrently (compare-and-swap conflict)")
	ErrNativeResumeUnsupported  = errors.New("installed harness does not support native session resume")
	ErrConsultMutatedTree       = errors.New("read-only Consult/Verify turn mutated files on disk")
	ErrOpenWorkdirInsideRepo    = errors.New("open-zone delegate Workdir cannot reside inside a git repository or RepoRoot (fail-closed)")
	ErrInvalidWebhookSignature  = errors.New("webhook HMAC-SHA256 signature verification failed or secret not configured")
	ErrSeatWorkspaceBusy        = errors.New("seat workspace is in use")
	ErrInFlightSteerUnconfirmed = errors.New("harness delivery acknowledgement unavailable")
	ErrInFlightSteerUnsupported = errors.New("installed harness does not support in-flight steering")
	ErrInFlightSteerRejected    = errors.New("active turn cannot accept in-flight steering")
)

// ProbeResult reports a native agent harness's health, version, model family, and endpoint safety.
type ProbeResult struct {
	Delegate    string `json:"delegate"`
	BinaryPath  string `json:"binary_path,omitempty"`
	Version     string `json:"version"`
	ModelFamily string `json:"model_family"`
	Healthy     bool   `json:"healthy"`
}

// ConsultRequest runs a strictly read-only investigation or strict-extract turn.
type ConsultRequest struct {
	StartDir                    string                `json:"start_dir,omitempty"`
	OnQuestion                  NativeQuestionHandler `json:"-"`
	RunID                       string                `json:"run_id"`
	SeatID                      string                `json:"seat_id,omitempty"`
	SessionID                   string                `json:"session_id,omitempty"`
	Workdir                     string                `json:"workdir"`
	Zone                        zone.Zone             `json:"zone"`
	Prompt                      string                `json:"prompt"`
	ImagePaths                  []string              `json:"image_paths,omitempty"`
	JSONSchema                  string                `json:"json_schema,omitempty"`
	Endpoint                    *zone.EndpointProfile `json:"endpoint,omitempty"`
	Model                       string                `json:"model,omitempty"`
	ConsultWritableRelPaths     []string              `json:"consult_writable_rel_paths,omitempty"`
	SkipTreeHashWhenOSSandboxed bool                  `json:"skip_tree_hash_when_os_sandboxed,omitempty"`
	DisableSandbox              bool                  `json:"disable_sandbox,omitempty"`
	OnOutput                    func(chunk string)    `json:"-"`
}

// NativeQuestionHandler publishes a live question. The adapter withdraws it when its native call ends.
type NativeQuestionHandler func(callID, question string, options []string, answer func(context.Context, string) error) (withdraw func(), err error)

// ExecuteRequest runs a scoped task inside an isolated Cell directory.
type ExecuteRequest struct {
	StartDir        string                  `json:"start_dir,omitempty"`
	OnQuestion      NativeQuestionHandler   `json:"-"`
	ResidentSession bool                    `json:"-"` // service owns a leased, isolated session Cell
	RunID           string                  `json:"run_id"`
	CellPath        string                  `json:"cell_path"`
	Zone            zone.Zone               `json:"zone"`
	DirectPrompt    string                  `json:"direct_prompt,omitempty"`
	Task            pact.Task               `json:"task"`
	ImagePaths      []string                `json:"image_paths,omitempty"`
	ProjectedSpec   *pact.ProjectedTaskSpec `json:"projected_spec,omitempty"`
	RecallContext   string                  `json:"recall_context,omitempty"`
	MaxCostUSD      float64                 `json:"max_cost_usd,omitempty"`
	Endpoint        *zone.EndpointProfile   `json:"endpoint,omitempty"`
	Model           string                  `json:"model,omitempty"`
	OnOutput        func(chunk string)      `json:"-"`
}

// VerifyRequest audits a candidate diff and runner output inside a disposable Verify Cell.
type VerifyRequest struct {
	RunID          string                `json:"run_id"`
	VerifyCellPath string                `json:"verify_cell_path"`
	Zone           zone.Zone             `json:"zone"`
	SchemaPath     string                `json:"schema_path,omitempty"`
	Prompt         string                `json:"prompt"`
	Endpoint       *zone.EndpointProfile `json:"endpoint,omitempty"`
	Model          string                `json:"model,omitempty"`
	OnOutput       func(chunk string)    `json:"-"`
}

// VerifyVerdict captures the structured audit judgement returned by an independent Verifier delegate.
type VerifyVerdict struct {
	Passed    bool     `json:"passed"`
	Summary   string   `json:"summary"`
	Citations []string `json:"citations"`
}

// CacheUsage describes measured token usage in a turn.
type CacheUsage struct {
	InputTokens     int `json:"input_tokens"`                // cumulative measured input across steps, including cached reads
	ReadTokens      int `json:"read_tokens"`                 // cumulative cached prompt read tokens across steps
	OutputTokens    int `json:"output_tokens,omitempty"`     // cumulative model output tokens in the turn
	LastInputTokens int `json:"last_input_tokens,omitempty"` // final step context/input token count (not summed across tool steps)
}

// RunOutput captures normalized output and resource consumption from a Delegate turn.
type RunOutput struct {
	QuestionText       string         `json:"question_text,omitempty"`
	CacheUsage         *CacheUsage    `json:"cache_usage,omitempty"`
	Text               string         `json:"text"`
	ModelFamily        string         `json:"model_family"`
	TokensUsed         int            `json:"tokens_used"`
	DurationMS         int64          `json:"duration_ms"`
	NeedsUserInput     bool           `json:"needs_user_input,omitempty"`
	AwaitingRemotePeer bool           `json:"awaiting_remote_peer,omitempty"`
	Verdict            *VerifyVerdict `json:"verdict,omitempty"`
}

// TemplateRuntime reports the capabilities supported by the installed CLI harness for Seat provisioning and task routing.
type TemplateRuntime interface{ TemplateCapabilities() []archetype.Capability }

// ExecutionSurface distinguishes whether the current process surface (e.g. consult-only nerv-web vs CLI engine)
// permits direct Execute/Verify runs without conflating surface restrictions with installed harness capabilities.
type ExecutionSurface interface{ SurfaceCanExecuteWrite() bool }

// InFlightSteerer is optionally implemented by harnesses that officially support injecting
// a user directive into an already-running turn (e.g. Codex app-server `turn/steer`).
// Callers must fall back to next-turn delivery in the same session and workspace when
// ErrInFlightSteerUnsupported or ErrInFlightSteerRejected is returned.
type InFlightSteerer interface {
	SteerInFlight(ctx context.Context, runID, directive string) error
}

// SpecializedSessionStat holds strictly permitted summary metadata exported by a harness
// (e.g. MAGI specialized sessions) for organization optimization observation.
// Raw transcripts, personal sessions, credentials, and KV cache must never be included.
type SpecializedSessionStat struct {
	// AreaRuns is local to diagnosis. Count each turn once even when it touched several matching directories.
	AreaRuns         []SpecializedAreaRun `json:"-"`
	Harness          string               `json:"harness,omitempty"`
	SessionKey       string               `json:"session_key,omitempty"`
	SeatID           string               `json:"seat_id,omitempty"`
	Topic            string               `json:"topic"`
	RunCount         int                  `json:"run_count"`
	CreationCount    int                  `json:"creation_count"`
	InterruptedCount int                  `json:"interrupted_count"`
	Areas            []string             `json:"areas,omitempty"`
	ReuseCount       int                  `json:"reuse_count"`
	Scope            string               `json:"scope,omitempty"`
	TokensUsed       int                  `json:"tokens_used,omitempty"`
	CostUSD          *float64             `json:"cost_usd,omitempty"`
	EvidenceRefs     []string             `json:"evidence_refs,omitempty"`
}

type SpecializedAreaRun struct {
	Areas               []string
	Reused, Interrupted bool
}

// SpecializedSessionStatsProvider is optionally implemented by harnesses (e.g. MAGI)
// that can export permitted specialized-session summary metadata without exposing raw
// transcripts, personal sessions, credentials, or KV cache.
type SpecializedSessionStatsProvider interface {
	ListSpecializedSessionStats(ctx context.Context, z zone.Zone, workspaceID string, seatIDs []string, since, until time.Time) ([]SpecializedSessionStat, error)
}

// DelegateAdapter wraps a native agent harness (magi, agy, claude, codex) behind 5 operations.
type DelegateAdapter interface {
	Name() string
	ModelFamily() string
	Probe(ctx context.Context) (ProbeResult, error)
	Consult(ctx context.Context, req ConsultRequest) (RunOutput, error)
	Execute(ctx context.Context, req ExecuteRequest) (RunOutput, error)
	Verify(ctx context.Context, req VerifyRequest) (RunOutput, error)
	Interrupt(ctx context.Context, runID string) error
}

// CellKind distinguishes task worktrees, disposable verification clones, and coordinator merge cells.
type CellKind string

const (
	CellWork        CellKind = "work"
	CellVerify      CellKind = "verify"
	CellIntegration CellKind = "integration"
)

// ReleaseWorktree identifies the checked-out release and the draft merged into it.
type ReleaseWorktree struct {
	Tip, Checkpoint string
	Conflicts       []string
}

// ReleaseWorkspace operates on coordinator-owned Git metadata only.
type ReleaseWorkspace interface {
	MergeCheckpoint(context.Context, Cell, string) ([]string, error)
	SubmissionTree(context.Context, Cell) (string, error)
	CheckSubmission(context.Context, Cell, string) (string, error)
}

// Cell represents an isolated filesystem directory managed by CellProvider.
type Cell struct {
	ReleaseCheckout *ReleaseWorktree `json:"-"`
	ID              string           `json:"id"`
	Kind            CellKind         `json:"kind"`
	Zone            zone.Zone        `json:"zone"`
	RepoID          string           `json:"repo_id,omitempty"`
	Path            string           `json:"path"`
	Branch          string           `json:"branch,omitempty"`
	BaseSHA         string           `json:"base_sha,omitempty"`
	HeadSHA         string           `json:"head_sha,omitempty"`
	RepoBacked      bool             `json:"repo_backed"`
}

// CellProvider provisions and tears down isolated Work, Verify, and Integration Cells (docs/ARCHITECTURE.md §4.2).
type CellProvider interface {
	CreateWorkCell(ctx context.Context, caseID, taskID string, z zone.Zone, baseRef string) (Cell, error)
	CommitWorkCell(ctx context.Context, cell Cell, message string) (Cell, bool, error)
	CreateVerifyCell(ctx context.Context, source Cell) (Cell, error)
	CreateIntegrationCell(ctx context.Context, caseID, targetBranch string) (Cell, error)
	MergeIntoIntegration(ctx context.Context, integ Cell, commitSHA, message string) (string, error)
	AdvanceBranch(ctx context.Context, targetBranch, commitSHA string) error
	TreeHash(ctx context.Context, dir string) (string, error)
	Cleanup(ctx context.Context, cell Cell) error
}

// RepoCellProvider optionally extends CellProvider for Polyrepo MSA workspaces where Seats/Tasks bind to distinct repo_ids.
type RepoCellProvider interface {
	CellProvider
	CreateWorkCellForRepo(ctx context.Context, repoID, caseID, taskID string, z zone.Zone, baseRef string) (Cell, error)
	CreateIntegrationCellForRepo(ctx context.Context, repoID, caseID, targetBranch string) (Cell, error)
	AdvanceBranchForRepo(ctx context.Context, repoID, targetBranch, commitSHA string) error
}

// TransactionalRepoCellProvider optionally extends RepoCellProvider with 2-phase fast-forward pre-flight
// checks and compensating branch rollback so Polyrepo integrations never leave partial branch advances.
type TransactionalRepoCellProvider interface {
	RepoCellProvider
	CheckFastForwardForRepo(ctx context.Context, repoID, targetBranch, commitSHA string) (string, error)
	ResetBranchForRepo(ctx context.Context, repoID, targetBranch, expectedCurrentSHA, restoreSHA string) error
}

// RunnerResult records the deterministic exit status and captured log of a single VerifyCmd.
type RunnerResult struct {
	NotStarted bool   `json:"not_started,omitempty"`
	RunnerID   string `json:"runner_id"`
	Cwd        string `json:"cwd"`
	Passed     bool   `json:"passed"`
	ExitCode   int    `json:"exit_code"`
	Output     string `json:"output"`
	DurationMS int64  `json:"duration_ms"`
}

// RunnerExecutor runs allowlisted verification commands inside a Verify or Integration Cell.
type RunnerExecutor interface {
	RunTaskChecks(ctx context.Context, cellPath string, task pact.Task) ([]RunnerResult, error)
}

const OperatorBootstrapReceiptID = "operator_bootstrap"

// GateReceipt records verification provenance on a canonical ArtifactRecord (docs/CONTRACTS.md §2).
type GateReceipt struct {
	ReceiptID           string   `json:"receipt_id"`
	PlaybookID          string   `json:"playbook_id,omitempty"`
	RunnersPassed       []string `json:"runners_passed"`
	ProducerDelegate    string   `json:"producer_delegate"`
	ProducerModelFamily string   `json:"producer_model_family"`
	VerifierDelegate    string   `json:"verifier_delegate"`
	VerifierModelFamily string   `json:"verifier_model_family"`
	SameModelVerified   bool     `json:"same_model_verified"`
}

// IsVerifiedGate reports whether r represents a real automated Verify Gate receipt
// rather than an empty struct or an operator-seeded `-bootstrap` reference entry.
func (r GateReceipt) IsVerifiedGate() bool {
	return r.ReceiptID != "" && r.ReceiptID != OperatorBootstrapReceiptID && r.VerifierDelegate != ""
}

// ArtifactRecord represents a canonical versioned entry in the Shared Artifact Hub (docs/CONTRACTS.md §2).
type ArtifactRecord struct {
	ArtifactURI             string      `json:"artifact_uri"`
	Version                 int         `json:"version"`
	SHA256                  string      `json:"sha256"`
	Title                   string      `json:"title"`
	Kind                    string      `json:"kind"`
	Canonical               bool        `json:"canonical"`
	Path                    string      `json:"path"`
	ProducerSeat            string      `json:"producer_seat"`
	ProducerArchetype       string      `json:"producer_archetype"`
	SourceCaseID            string      `json:"source_case_id"`
	SourceRoutineID         string      `json:"source_routine_id,omitempty"`
	SourceRoutineRunID      string      `json:"source_routine_run_id,omitempty"`
	WorkspaceID             string      `json:"workspace_id,omitempty"`
	OriginZone              zone.Zone   `json:"origin_zone"`
	ExternalSourced         bool        `json:"external_sourced"`
	UntaintedVia            string      `json:"untainted_via,omitempty"`
	DeclassifiedFromDeclass string      `json:"declassified_from_declass_id,omitempty"`
	DerivedFrom             []string    `json:"derived_from"`
	LineageReviewCommit     string      `json:"lineage_review_commit,omitempty"`
	Stale                   bool        `json:"stale"`
	Content                 string      `json:"content,omitempty"`
	PublishedAt             time.Time   `json:"published_at,omitempty"`
	GateReceipt             GateReceipt `json:"gate_receipt"`
}

// ArtifactStore manages zone-separated canonical artifacts and lineage queries.
type ArtifactStore interface {
	Publish(ctx context.Context, rec ArtifactRecord) error
	ListVisible(ctx context.Context, readerZone zone.Zone) ([]ArtifactRecord, error)
	Lookup(ctx context.Context, readerZone zone.Zone, uriWithVersion string) (ArtifactRecord, bool, error)
	ReadContent(ctx context.Context, readerZone zone.Zone, uriWithVersion string) ([]byte, ArtifactRecord, error)
}

// DossierStore persists and reconstructs per-Seat RoleDossiers within their security Zone.
type DossierStore interface {
	ApplyCaseLearning(ctx context.Context, seatID string, z zone.Zone, caseID string, apply func(*dossier.RoleDossier) ([]ledger.Event, error)) error
	LoadDossier(ctx context.Context, seatID string, z zone.Zone) (*dossier.RoleDossier, error)
	SaveDossier(ctx context.Context, d *dossier.RoleDossier) error
}

// LedgerStore persists global (zone-separated) and per-case append-only JSONL event streams.
type LedgerStore interface {
	AppendGlobal(ctx context.Context, targetZone zone.Zone, evs ...ledger.Event) ([]int64, error)
	ReadGlobal(ctx context.Context, readerZone, targetZone zone.Zone, fromSeq int64) ([]ledger.Event, error)
	AppendCase(ctx context.Context, caseID string, evs ...ledger.Event) ([]int64, error)
	ReadCase(ctx context.Context, caseID string, fromSeq int64) ([]ledger.Event, error)
	ListCases(ctx context.Context) ([]string, error)
}

// ConditionalLedgerStore extends LedgerStore with optimistic compare-and-swap appends inside the OS flock
// critical section so concurrent deployments, milestone updates, or interrupt transitions never race against
// concurrent state changes.
type ConditionalLedgerStore interface {
	LedgerStore
	AppendGlobalIfSeq(ctx context.Context, targetZone zone.Zone, expectedLastSeq int64, evs ...ledger.Event) ([]int64, error)
	AppendCaseIfSeq(ctx context.Context, caseID string, expectedLastSeq int64, evs ...ledger.Event) ([]int64, error)
}

// ScanReceipt summarizes deterministic secret/path/domain checks on a declassification draft.
type ScanReceipt struct {
	Passed       bool     `json:"passed"`
	CheckedRules []string `json:"checked_rules"`
	Findings     []string `json:"findings"`
}

// Declassifier scans secure-to-open outbound summaries before queuing manager approval.
type Declassifier interface {
	Scan(text string) ScanReceipt
}

// ExternalIssueComment represents a single discussion comment attached to an external tracker issue.
type ExternalIssueComment struct {
	ID        string `json:"id,omitempty"`
	Author    string `json:"author,omitempty"`
	Body      string `json:"body"`
	CreatedAt string `json:"created_at,omitempty"`
	URL       string `json:"url,omitempty"`
}

// ExternalIssueEnvelope is a Thin Governance Envelope for an external tracker issue (GitHub Issues, Jira, Linear).
type ExternalIssueEnvelope struct {
	CreatedAt       string                 `json:"created_at,omitempty"`
	Attachments     []string               `json:"attachments,omitempty"` // source attachment filenames
	ExternalRef     string                 `json:"external_ref"`          // e.g. "github:acme/orders#142" or "jira:ORD-42"
	Title           string                 `json:"title"`
	Body            string                 `json:"body,omitempty"`
	Kind            string                 `json:"kind,omitempty"`     // bug | regression | perf | security | feature
	Severity        string                 `json:"severity,omitempty"` // critical | high | medium | low
	State           string                 `json:"state"`              // open | closed
	Reporter        string                 `json:"reporter,omitempty"`
	URL             string                 `json:"url,omitempty"`
	Labels          []string               `json:"labels,omitempty"`
	LinkedPRRefs    []string               `json:"linked_pr_refs,omitempty"`
	Comments        []ExternalIssueComment `json:"comments,omitempty"`
	CommentsPartial bool                   `json:"comments_partial,omitempty"`
	CommentsSynced  bool                   `json:"comments_synced,omitempty"`
}

// ExternalPREnvelope is a Thin Governance Envelope for an external pull/merge request (GitHub PR, GitLab MR).
type ExternalPREnvelope struct {
	ExternalRef     string   `json:"external_ref"` // e.g. "github:acme/orders#148"
	Title           string   `json:"title"`
	State           string   `json:"state"` // open | merged | closed
	HeadRef         string   `json:"head_ref,omitempty"`
	BaseRef         string   `json:"base_ref,omitempty"`
	HeadSHA         string   `json:"head_sha,omitempty"`
	Author          string   `json:"author,omitempty"`
	URL             string   `json:"url,omitempty"`
	LinkedIssueRefs []string `json:"linked_issue_refs,omitempty"`
}

// ExternalStatusPush carries strictly zone-safe NERV governance status back to an external issue or PR.
type ExternalStatusPush struct {
	TargetRef      string    `json:"target_ref"`  // e.g. "github:acme/orders#142"
	EntityKind     string    `json:"entity_kind"` // "issue" | "case"
	EntityID       string    `json:"entity_id"`
	SourceZone     zone.Zone `json:"source_zone"`
	State          string    `json:"state"`
	Summary        string    `json:"summary"`
	CommentBody    string    `json:"comment_body,omitempty"`
	CloseIssue     bool      `json:"close_issue,omitempty"`
	GatesPassed    int       `json:"gates_passed,omitempty"`
	GatesTotal     int       `json:"gates_total,omitempty"`
	MergeCommitSHA string    `json:"merge_commit_sha,omitempty"`
}

// ExternalConnector synchronizes Thin Governance Envelopes between external systems (GitHub Issues/PRs,
// Jira, Linear, signed Webhooks) and NERV's zone-isolated ledger without ceding taint or approval ownership.
type ExternalConnector interface {
	Name() string
	Provider() string
	Target() string
	Zone() zone.Zone
	FetchOpenItems(ctx context.Context) ([]ExternalIssueEnvelope, []ExternalPREnvelope, error)
	VerifyAndParseWebhook(headers map[string]string, body []byte) ([]ExternalIssueEnvelope, []ExternalPREnvelope, error)
	PushGovernanceStatus(ctx context.Context, status ExternalStatusPush) error
}

// WebhookBodyIdentity marks connectors where the verified body identifies
// an event independently of transport headers. Timestamp-signed providers
// may legitimately deliver the same bytes as distinct events.
type WebhookBodyIdentity interface {
	WebhookBodyIdentifiesEvent() bool
}

// WebhookSignatureVerifier is optionally implemented by ExternalConnectors that support
// verifying raw HMAC-SHA256 webhook signatures (`X-Nerv-Signature-256` / `X-Hub-Signature-256`)
// against their configured `webhook_secret_env` for generic inbound trigger payloads
// such as `POST /webhooks/{name}/cases`.
type WebhookSignatureVerifier interface {
	VerifyWebhookSignature(headers map[string]string, body []byte) error
}

// CIStatusProvider is optionally implemented by read-only CI-capable ExternalConnectors (GitHub Actions, GitLab CI)
// to query workflow/pipeline execution results strictly bound to (repository, workflow, candidate_sha).
type CIStatusProvider interface {
	RequiredWorkflows() []string
	FetchCommitCIStatus(ctx context.Context, commitSHA string, requiredWorkflows []string) ([]delivery.CIWorkflowCheck, error)
}

// CIJobProvider returns job evidence from the exact run selected by CIStatusProvider.
type CIReportProvider interface {
	FetchReleaseReport(ctx context.Context, check delivery.CIWorkflowCheck, platform, job, path string) (delivery.TestRunReport, error)
}

// CIDeliverableProvider pulls a named deliverable file (e.g. release notes markdown)
// produced by a passed CI workflow run so NERV can publish it into Artifact Hub without push tokens.
type CIDeliverableProvider interface {
	FetchReleaseArtifact(ctx context.Context, check delivery.CIWorkflowCheck, artifactSpec string) (filename string, content []byte, err error)
}

type CIJobProvider interface {
	FetchReleaseJobs(context.Context, delivery.CIWorkflowCheck) (map[string]bool, error)
}

// CIFailureLogProvider optionally fetches failed job/step summaries and redacted error log excerpts
// for a failed or cancelled CI workflow run.
type CIFailureLogProvider interface {
	FetchRunFailureLog(ctx context.Context, check delivery.CIWorkflowCheck) (summary string, logExcerpt string, err error)
}

// CreatePRRequest describes a Pull Request / Merge Request opened by NERV outside the agent sandbox.
type CreatePRRequest struct {
	HeadBranch string `json:"head_branch"`
	BaseBranch string `json:"base_branch"`
	Title      string `json:"title"`
	Body       string `json:"body"`
	Draft      bool   `json:"draft,omitempty"`
}

// CreatedPR summarizes a Pull Request / Merge Request created or reused on the remote forge.
type CreatedPR struct {
	Number  int    `json:"number"`
	URL     string `json:"url"`
	HeadRef string `json:"head_ref"`
	BaseRef string `json:"base_ref"`
	Reused  bool   `json:"reused,omitempty"`
}

// PullRequestCreator is optionally implemented by GitHub/GitLab connectors that support
// NERV-managed remote branch push and Pull Request / Merge Request creation.
type PullRequestCreator interface {
	AutoPR() bool
	AllowsPublicPush() bool
	PushAuthToken() string
	CreatePullRequest(ctx context.Context, req CreatePRRequest) (CreatedPR, error)
}

// WorkBranchPusher is optionally implemented by Git-backed CellProviders to push a committed
// Work Cell SHA to a remote branch outside the agent sandbox without modifying local target branches.
type WorkBranchPusher interface {
	RemoteRepoSlug(ctx context.Context, repoID string) (string, error)
	PushWorkBranch(ctx context.Context, c Cell, remoteBranch, token string) error
}

// PRConflictMergeResult describes the outcome of attempting to merge a remote base branch
// into a remote PR head branch outside the agent sandbox.
type PRConflictMergeResult struct {
	AutoMerged      bool     `json:"auto_merged"`
	Pushed          bool     `json:"pushed"`
	HeadBranch      string   `json:"head_branch"`
	BaseBranch      string   `json:"base_branch"`
	HeadSHA         string   `json:"head_sha"`
	BaseSHA         string   `json:"base_sha"`
	ConflictedFiles []string `json:"conflicted_files,omitempty"`
}

// RemoteBranchSyncer is optionally implemented by Git-backed CellProviders to fetch remote
// branches prior to worktree creation and to execute coordinator-side PR conflict merges
// outside the agent sandbox.
type RemoteBranchSyncer interface {
	FetchRemoteBranch(ctx context.Context, repoID, branch, token string) (string, error)
	AttemptPRBaseMerge(ctx context.Context, repoID, caseID, headBranch, baseBranch, token string) (PRConflictMergeResult, error)
	PrepareConflictWorkCell(ctx context.Context, repoID, caseID, taskID, headBranch, baseBranch, token string) (Cell, []string, error)
}

// ReleaseBranchEnsurer is optionally implemented by Git-backed CellProviders to ensure
// a dedicated release branch (e.g. "release/v0.10.80") exists on origin, creating it from
// baseBranch if absent, without modifying local checked-out branches.
type ReleaseBranchEnsurer interface {
	EnsureRemoteReleaseBranch(ctx context.Context, repoID, releaseBranch, baseBranch, token string) (string, error)
}

// ReleaseWorkflowDispatcher starts a configured workflow for a candidate at a named ref.
type ReleaseWorkflowDispatcher interface {
	DispatchReleaseWorkflow(ctx context.Context, workflow, ref, sha string, inputs map[string]string) error
}

// ReleaseRunDispatcher returns the provider's immutable run ID for this dispatch.
type ReleaseRunDispatcher interface {
	DispatchReleaseRun(ctx context.Context, workflow, ref, sha string, inputs map[string]string) (string, error)
	FetchReleaseRun(ctx context.Context, workflow, sha, runID string) (delivery.CIWorkflowCheck, error)
}

// KnowledgeDocProvider is implemented by document/runbook connectors (e.g. Confluence)
// to pin page versions and content hashes onto Case/Decision references without treating them as approved canon.
type KnowledgeDocProvider interface {
	Name() string
	Provider() string
	Zone() zone.Zone
	FetchDocSnapshot(ctx context.Context, pageRef string) (delivery.DocSnapshot, error)
}

// DocPublishRequest carries a Case report or Release Notes Markdown document to be published to Confluence.
type DocPublishRequest struct {
	EntityKind      string    // "case" | "release"
	EntityID        string    // e.g. "CASE-11" or "REL-2026.12.01"
	Title           string    // page title
	MarkdownBody    string    // formatted Markdown report/release notes
	Authority       string    // "retrospective_draft" | "release_notes_draft"
	SourceZone      zone.Zone // zone of the originating Case/Release
	PreviousDocID   string    // previously published page ID (if re-publishing)
	PreviousVersion string    // previously published integer version (to detect human wiki edits!)
}

// ConfluenceSearchItem summarizes a single Confluence search hit returned to companions.
type ConfluenceSearchItem struct {
	ID           string `json:"id"`
	Title        string `json:"title"`
	SpaceKey     string `json:"space_key,omitempty"`
	Excerpt      string `json:"excerpt,omitempty"`
	LastModified string `json:"last_modified,omitempty"`
	URL          string `json:"url,omitempty"`
}

// KnowledgeDocSearcher is optionally implemented by document connectors (e.g. Confluence)
// to support read-only CQL/keyword search across workspace-scoped wiki pages.
type KnowledgeDocSearcher interface {
	KnowledgeDocProvider
	SearchPages(ctx context.Context, query, spaceKey string, limit int) ([]ConfluenceSearchItem, error)
}

// KnowledgeDocPublisher is optionally implemented by wiki/document connectors (e.g. Confluence)
// to publish Case completion reports and Release Notes safely without overwriting human-edited wiki pages.
type KnowledgeDocPublisher interface {
	KnowledgeDocProvider
	AllowsPublicPush() bool
	EndpointOrigin() string
	PublishDocPage(ctx context.Context, req DocPublishRequest) (delivery.PublishedDocReceipt, error)
}

// GitOpsStatusProvider is implemented by read-only GitOps deployment connectors (Argo CD)
// to inspect live cluster sync status, synced revision vs candidate_sha, and application health.
type GitOpsStatusProvider interface {
	Name() string
	Provider() string
	Zone() zone.Zone
	DefaultApplication() string
	FetchGitOpsStatus(ctx context.Context, appName, candidateSHA string) (delivery.ReleaseGitOpsReport, error)
}

// GitOpsDispatcher starts a revision-pinned sync identifiable in the provider operation history.
type GitOpsDispatcher interface {
	DispatchGitOpsRevision(ctx context.Context, application, revision, operationID string) error
}

// CanaryMetricsProvider is implemented by read-only observability connectors (Prometheus)
// to evaluate operator-allowlisted canary PromQL metrics over `[deployedAt, deployedAt + window]`.
type CanaryMetricsProvider interface {
	Name() string
	Provider() string
	Zone() zone.Zone
	DefaultWindow() string
	FetchCanaryMetrics(ctx context.Context, releaseID, deployedAt, windowOverride string) (delivery.ReleaseCanaryReport, error)
}

// PrometheusSeries represents a single time series returned by a Prometheus instant or range query.
type PrometheusSeries struct {
	Metric map[string]string `json:"metric,omitempty"`
	Value  []any             `json:"value,omitempty"`
	Values [][]any           `json:"values,omitempty"`
}

// PrometheusQueryResult holds bounded, structured JSON output from a read-only PromQL query.
type PrometheusQueryResult struct {
	ResultType string             `json:"result_type"`
	Series     []PrometheusSeries `json:"series,omitempty"`
	Scalar     []any              `json:"scalar,omitempty"`
	Warnings   []string           `json:"warnings,omitempty"`
	Truncated  bool               `json:"truncated,omitempty"`
}

// MetricsQuerier is optionally implemented by observability connectors (e.g. Prometheus)
// to execute bounded, read-only PromQL instant and range queries for companion diagnostics.
type MetricsQuerier interface {
	CanaryMetricsProvider
	QueryInstant(ctx context.Context, promQL, evalTime string) (PrometheusQueryResult, error)
	QueryRange(ctx context.Context, promQL, start, end, step string) (PrometheusQueryResult, error)
}

// Judgment contains the verdict or ranked IDs for the requested evaluation.
type Judgment struct {
	Verdict string   `json:"verdict"`
	Reason  string   `json:"reason"`
	IDs     []string `json:"ids,omitempty"`
}
type JudgmentProvider interface {
	Judge(context.Context, string, any) (Judgment, error)
}

type liveUsageKey struct{}

// LiveUsageFunc receives cumulative token and cache usage updates emitted mid-turn by a delegate.
type LiveUsageFunc func(tokensUsed int, cache *CacheUsage)

// WithLiveUsage attaches a live usage observer to ctx so delegates can report incremental token
// consumption (e.g., Codex thread/tokenUsage/updated) while a turn is still running.
func WithLiveUsage(ctx context.Context, fn LiveUsageFunc) context.Context {
	if ctx == nil || fn == nil {
		return ctx
	}
	return context.WithValue(ctx, liveUsageKey{}, fn)
}

// ReportLiveUsage notifies the live usage observer bound to ctx, if any.
func ReportLiveUsage(ctx context.Context, tokensUsed int, cache *CacheUsage) {
	if ctx == nil {
		return
	}
	fn, _ := ctx.Value(liveUsageKey{}).(LiveUsageFunc)
	if fn == nil {
		return
	}
	var copyCache *CacheUsage
	if cache != nil {
		c := *cache
		copyCache = &c
	}
	fn(tokensUsed, copyCache)
}

// ReleaseConflictProvider is distinct from WorkBranchPusher: the latter
// force-updates disposable nerv/* branches and must never handle a release.
type ReleaseConflictProvider interface {
	PrepareReleaseConflict(ctx context.Context, repoID, caseID, taskID, head, base, token string) (Cell, []string, error)
	PushReleaseResolution(ctx context.Context, cell Cell, head, base, expectedHead, expectedBase, token string) error
}
