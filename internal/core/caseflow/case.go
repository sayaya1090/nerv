package caseflow

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/zone"
)

// HillState enumerates the 12 canonical case lifecycle states (docs/CONTRACTS.md §1.2).
type HillState string

const (
	Triage            HillState = "triage"
	Investigating     HillState = "investigating"
	AtRisk            HillState = "at_risk"
	Coordinating      HillState = "coordinating"
	PactDrafted       HillState = "pact_drafted"
	CrestReview       HillState = "crest_review"
	CellRunning       HillState = "cell_running"
	GateChecking      HillState = "gate_checking"
	Integrating       HillState = "integrating"
	BlockedOnDecision HillState = "blocked_on_decision"
	Verified          HillState = "verified"
	Closed            HillState = "closed"
)

// IsUphill reports whether the case has not yet ratified a Pact.
func (s HillState) IsUphill() bool {
	switch s {
	case Triage, Investigating, AtRisk, Coordinating, PactDrafted:
		return true
	default:
		return false
	}
}

// DecisionKind enumerates canonical manager decision categories (docs/CONTRACTS.md §1.2).
type DecisionKind string

const (
	KindCasePropose          DecisionKind = "case_propose"
	KindPactRatify           DecisionKind = "pact_ratify"
	KindDeclassify           DecisionKind = "declassify"
	KindProvisionSeat        DecisionKind = "provision_seat"
	KindBudgetTripped        DecisionKind = "budget_tripped"
	KindRetriesExhausted     DecisionKind = "retries_exhausted"
	KindContest              DecisionKind = "contest"
	KindContractRetire       DecisionKind = "contract_retire"
	KindUntaintApprove       DecisionKind = "untaint_approve"
	KindTaintedMergeApprove  DecisionKind = "tainted_merge_approve"
	KindDeployApprove        DecisionKind = "deploy_approve"
	KindMilestoneWaive       DecisionKind = "milestone_waive"
	KindDelegateFailover     DecisionKind = "delegate_failover"
	KindAgentClarify         DecisionKind = "agent_clarify"
	KindProtectedPaths       DecisionKind = "protected_paths"
	KindReleaseFailureTriage DecisionKind = "release_failure_triage"
	KindClusterUpgrade       DecisionKind = "cluster_upgrade"
)

// Valid reports whether k is one of the canonical DecisionKind values.
func (k DecisionKind) Valid() bool {
	switch k {
	case KindCasePropose, KindPactRatify, KindDeclassify, KindProvisionSeat,
		KindBudgetTripped, KindRetriesExhausted, KindContest,
		KindContractRetire, KindUntaintApprove, KindTaintedMergeApprove,
		KindDeployApprove, KindMilestoneWaive, KindDelegateFailover,
		KindAgentClarify, KindProtectedPaths, KindReleaseFailureTriage,
		KindClusterUpgrade:
		return true
	default:
		return false
	}
}

// Appetite bounds time and cost before the circuit breaker stops autonomous work.
type Appetite struct {
	MaxMinutes   int     `json:"max_minutes"`
	SpentMinutes int     `json:"spent_minutes"`
	MaxCostUSD   float64 `json:"max_cost_usd"`
	SpentCostUSD float64 `json:"spent_cost_usd"`
}

// RiskTier (aliased as DecisionRiskTier) classifies manager decision cards to prevent rubber-stamp approval fatigue.
type RiskTier string

// DecisionRiskTier is an explicit alias for RiskTier.
type DecisionRiskTier = RiskTier

const (
	RiskLow    RiskTier = "low"
	RiskMedium RiskTier = "medium"
	RiskHigh   RiskTier = "high"
)

// Valid reports whether r is a recognized non-empty RiskTier enum value.
func (r RiskTier) Valid() bool {
	switch r {
	case RiskLow, RiskMedium, RiskHigh:
		return true
	default:
		return false
	}
}

// ParseRiskTier normalizes raw and returns the matching RiskTier if valid.
func ParseRiskTier(raw string) (RiskTier, bool) {
	t := RiskTier(strings.ToLower(strings.TrimSpace(raw)))
	return t, t.Valid()
}

// DefaultRiskTier assigns canonical risk tiers based on blast radius and security boundary impact.
func DefaultRiskTier(kind DecisionKind) RiskTier {
	switch kind {
	case KindDeclassify, KindTaintedMergeApprove, KindContractRetire, KindDeployApprove, KindMilestoneWaive, KindContest, KindProtectedPaths:
		return RiskHigh
	case KindPactRatify, KindUntaintApprove, KindReleaseFailureTriage, KindClusterUpgrade:
		return RiskMedium
	default:
		return RiskLow
	}
}

// DecisionOption represents one actionable choice presented to the manager.
type DecisionOption struct {
	ExecutionAction string `json:"execution_action,omitempty"`
	OptionID        string `json:"option_id"`
	Label           string `json:"label"`
	ExpectedOutcome string `json:"expected_outcome"`
	Risk            string `json:"risk"`
}

// DeclassifySpec pins the exact source artifact, destination URI, and reviewed public payload digest
// inside a KindDeclassify DecisionItem so neither post-review payload swaps nor partial publish failures can occur.
type DeclassifySpec struct {
	DeclassID           string `json:"declass_id"`
	SourceURI           string `json:"source_uri"`
	SourceSHA256        string `json:"source_sha256,omitempty"`
	TargetPublicURI     string `json:"target_public_uri"`
	PublicPayload       string `json:"public_payload"`
	PublicPayloadSHA256 string `json:"public_payload_sha256"`
	ProducerSeat        string `json:"producer_seat,omitempty"`
	ProducerArchetype   string `json:"producer_archetype,omitempty"`
}

// CaseProposalSpec binds inbound Issue IDs and suggested Seat metadata onto a KindCasePropose DecisionItem
// so the manager can confirm, merge into an active Case, or dismiss with a single click.
type CaseProposalSpec struct {
	LatestRoutineFailure string   `json:"latest_routine_failure,omitempty"`
	IssueIDs             []string `json:"issue_ids"`
	SuggestedSeat        string   `json:"suggested_seat,omitempty"`
	SourceRoutineID      string   `json:"source_routine_id,omitempty"`
	SourceRoutineRunID   string   `json:"source_routine_run_id,omitempty"`
	SourceRoutineTitle   string   `json:"source_routine_title,omitempty"`
}

type NativeQuestionRef struct {
	// Incomplete marks completion feedback in the decision evidence, never an operator directive.
	Incomplete bool   `json:"incomplete,omitempty"`
	NextTurn   bool   `json:"next_turn,omitempty"`
	RunID      string `json:"run_id"`
	StepID     string `json:"step_id"`
	SessionID  string `json:"session_id"`
	CallID     string `json:"call_id"`
}

type ApprovalCandidate struct {
	Repo      string `json:"repo"`
	CommitSHA string `json:"commit_sha"`
}

const AssignRepair = "assign_repair"

type RepairAssignment struct {
	DecisionID    string `json:"decision_id"`
	WorkspaceID   string `json:"workspace_id"`
	TargetSeat    string `json:"target_seat"`
	VerifierSeat  string `json:"verifier_seat"`
	ExecutionType string `json:"execution_type"`
	RepoID        string `json:"repo_id"`
}

// DecisionItem is a structured card in the Manager Decision Inbox.
type DefectRequest struct {
	Reproduction    string `json:"reproduction,omitempty"`
	Expected        string `json:"expected,omitempty"`
	Actual          string `json:"actual,omitempty"`
	Comparison      string `json:"comparison,omitempty"`
	Reason          string `json:"reason,omitempty"`
	Impact          string `json:"impact,omitempty"`
	RelatedSource   string `json:"related_source,omitempty"`
	RelatedDecision string `json:"related_decision,omitempty"`
	SeparateID      string `json:"separate_i_d,omitempty"`
	SeparateBudget  string `json:"separate_budget,omitempty"`
	Group           string `json:"group,omitempty"`
	Key             string `json:"key"`
	Class           string `json:"class"`
	Target          string `json:"target"`
	Create          bool   `json:"create"`
	Workspace       string `json:"workspace"`
	Snapshot        string `json:"snapshot"`
	Criteria        string `json:"criteria"`
	Checks          string `json:"checks"`
	Paths           string `json:"paths"`
}

type DecisionItem struct {
	Defect           *DefectRequest      `json:"defect,omitempty"`
	Repair           *RepairAssignment   `json:"repair,omitempty"`
	CandidateTargets []ApprovalCandidate `json:"candidate_targets,omitempty"`
	NativeQuestion   *NativeQuestionRef  `json:"native_question,omitempty"`
	DecisionID       string              `json:"decision_id"`
	Zone             zone.Zone           `json:"zone,omitempty"`
	RefID            string              `json:"ref_id,omitempty"`
	TargetSHA256     string              `json:"target_sha256,omitempty"`
	Declassify       *DeclassifySpec     `json:"declassify,omitempty"`
	CaseProposal     *CaseProposalSpec   `json:"case_proposal,omitempty"`
	CaseID           string              `json:"case_id"`
	Kind             DecisionKind        `json:"kind"`
	RiskTier         RiskTier            `json:"risk_tier,omitempty"`
	EvidenceViewed   bool                `json:"evidence_viewed,omitempty"`
	BlockingCase     bool                `json:"blocking_case"`
	Headline         string              `json:"headline"`
	BlockingImpact   string              `json:"blocking_impact"`
	TriedAndEvidence []string            `json:"tried_and_evidence"`
	Options          []DecisionOption    `json:"options"`
	ApproveOptions   []string            `json:"approve_options,omitempty"`
	SystemActions    []string            `json:"system_actions"`
	Recommendation   string              `json:"recommendation"`
	Resolved         bool                `json:"resolved"`
	SelectedOption   string              `json:"selected_option,omitempty"`
}

// EffectiveRiskTier returns d.RiskTier when explicitly set to a valid RiskTier, or DefaultRiskTier(d.Kind) otherwise.
func (d DecisionItem) EffectiveRiskTier() RiskTier {
	if d.RiskTier.Valid() {
		return d.RiskTier
	}
	return DefaultRiskTier(d.Kind)
}

// HasUnresolvedDecision reports whether any decision card is still pending on this Case.
func (c *Case) ProtectedPathsAllowed() bool {
	if c == nil || c.Zone != zone.Secure {
		return false
	}
	for _, d := range c.Decisions {
		if d.Kind == KindProtectedPaths && d.Resolved && d.IsApprovalOption(d.SelectedOption) {
			return true
		}
	}
	return false
}

// HasPendingProtectedPathsRequest reports whether a protected_paths approval card is awaiting resolution.
func (c *Case) HasPendingProtectedPathsRequest() bool {
	if c == nil {
		return false
	}
	for _, d := range c.Decisions {
		if d.Kind == KindProtectedPaths && !d.Resolved {
			return true
		}
	}
	return false
}

// IsApprovalOption reports whether option is an affirmative approval choice rather than a rejection,
// defer, or abort_case action. When ApproveOptions is populated, it enforces that explicit allow-list.
func (d DecisionItem) IsApprovalOption(option string) bool {
	opt := strings.TrimSpace(option)
	if opt == "" || opt == "defer" || opt == "abort_case" || slices.Contains(d.SystemActions, opt) {
		return false
	}
	if len(d.ApproveOptions) > 0 {
		return slices.Contains(d.ApproveOptions, opt)
	}
	return !strings.HasPrefix(opt, "reject_")
}

// EvidenceDigest computes a deterministic SHA-256 fingerprint over the immutable evidence and target hashes
// displayed on this DecisionItem so one-time evidence tokens invalidate automatically if evidence changes.
func (d DecisionItem) EvidenceDigest() string {
	h := sha256.New()
	fmt.Fprintf(h, "case:%s\ndec:%s\nkind:%s\ntarget:%s\n", d.CaseID, d.DecisionID, d.Kind, d.TargetSHA256)
	for _, ev := range d.TriedAndEvidence {
		fmt.Fprintf(h, "ev:%s\n", ev)
	}
	if d.Declassify != nil {
		fmt.Fprintf(h, "declass:%s|%s|%s|%s|%s\n",
			d.Declassify.DeclassID,
			d.Declassify.SourceURI,
			d.Declassify.SourceSHA256,
			d.Declassify.TargetPublicURI,
			d.Declassify.PublicPayloadSHA256,
		)
	}
	if d.CaseProposal != nil {
		fmt.Fprintf(h, "proposal:%s|%s\n", strings.Join(d.CaseProposal.IssueIDs, ","), d.CaseProposal.SuggestedSeat)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// ValidateDecision ensures agents never escalate vague questions, invalid decision kinds,
// non-canonical decision_id prefixes, or ApproveOptions absent from Options.
func ValidateDecision(d DecisionItem) error {
	if d.DecisionID == "" || d.CaseID == "" {
		return errors.New("decision_id and case_id are required")
	}
	if !strings.HasPrefix(d.DecisionID, "dec_") {
		return fmt.Errorf("decision_id %q must use canonical prefix \"dec_\"", d.DecisionID)
	}
	if !d.Kind.Valid() {
		return fmt.Errorf("invalid decision kind %q", d.Kind)
	}
	if d.Headline == "" {
		return errors.New("headline is required")
	}
	if len(d.TriedAndEvidence) == 0 {
		return errors.New("tried_and_evidence must contain at least one concrete observation")
	}
	if len(d.Options) == 0 {
		return errors.New("options must contain at least one choice")
	}
	optSet := make(map[string]bool, len(d.Options))
	for _, opt := range d.Options {
		optSet[opt.OptionID] = true
	}
	for _, ao := range d.ApproveOptions {
		if !optSet[ao] {
			return fmt.Errorf("approve_option %q is not defined in options[]", ao)
		}
	}
	return nil
}

// Case holds the reconstructed state of a single problem-solving case.
type HandoffResult struct {
	Text   string `json:"text"`
	Failed bool   `json:"failed"`
	Commit string `json:"commit,omitempty"`
}

type RecoverySource struct {
	CaseID string `json:"case_id"`
	Base   string `json:"base_sha"`
	Head   string `json:"head_sha"`
}
type CheckpointRecovery struct {
	RepoID    string           `json:"repo_id"`
	ReleaseID string           `json:"release_id"`
	Owner     string           `json:"recovery_case_id"`
	Candidate string           `json:"candidate_sha"`
	Sources   []RecoverySource `json:"sources"`
}

// CasePullRequest records a Pull Request / Merge Request opened or linked for a Case.
type CasePullRequest struct {
	Recovery   *CheckpointRecovery `json:"checkpoint_recovery,omitempty"`
	Connector  string              `json:"connector,omitempty"`
	Repo       string              `json:"repo,omitempty"`
	Number     int                 `json:"number"`
	URL        string              `json:"url,omitempty"`
	HeadBranch string              `json:"head_branch,omitempty"`
	BaseBranch string              `json:"base_branch,omitempty"`
	HeadSHA    string              `json:"head_sha,omitempty"`
	MergeSHA   string              `json:"merge_sha,omitempty"`
	Title      string              `json:"title,omitempty"`
}

// VerificationTarget binds a read-only release verification Case to a specific release milestone.
type VerificationTarget struct {
	ReleaseID    string `json:"release_id"`
	StageID      string `json:"stage_id,omitempty"`
	MilestoneID  string `json:"milestone_id"`
	CandidateSHA string `json:"candidate_sha,omitempty"`
}

// RemoteHandoffRef binds a read-only Case created on a remote node to an incoming
// remote handoff request approved in the remote /inbox.
type RemoteHandoffRef struct {
	Node       string `json:"node,omitempty"`
	HandoffID  string `json:"handoff_id"`
	ParentCase string `json:"parent_case,omitempty"`
	Project    string `json:"project,omitempty"`
}

type BackMergeProgress struct {
	CaseID     string `json:"case_id"`
	ReleaseID  string `json:"release_id"`
	Status     string `json:"status"`
	PRNumber   int    `json:"pr_number,omitempty"`
	PRURL      string `json:"pr_url,omitempty"`
	HeadSHA    string `json:"head_sha,omitempty"`
	BaseSHA    string `json:"base_sha,omitempty"`
	MergeSHA   string `json:"merge_sha,omitempty"`
	Reason     string `json:"reason,omitempty"`
	NextAction string `json:"next_action,omitempty"`
	Attempts   int    `json:"attempts,omitempty"`
	RetryAt    int64  `json:"retry_at,omitempty"`
}

// SeatRecommendation records system decisions only. Free-form judge output and
// request text never enter this projection.
type SeatRecommendation struct {
	Required   string          `json:"required"`
	Path       string          `json:"path"`
	Selected   string          `json:"selected,omitempty"`
	Reason     string          `json:"reason"`
	Candidates []SeatCandidate `json:"candidates,omitempty"`
}
type SeatCandidate struct {
	SeatID   string `json:"seat_id"`
	Eligible bool   `json:"eligible"`
	Reason   string `json:"reason"`
}

type Case struct {
	ApprovedDefects     string                  `json:"-"` // Replayed subset of Details for isolated peer review.
	SeatRecommendation  *SeatRecommendation     `json:"seat_recommendation,omitempty"`
	Repair              *RepairAssignment       `json:"repair,omitempty"`
	CreatedAt           string                  `json:"created_at,omitempty"`
	BackMerge           *BackMergeProgress      `json:"back_merge,omitempty"`
	ProjectID           string                  `json:"project_id,omitempty"`
	WorkspaceID         string                  `json:"workspace_id,omitempty"`
	HandoffResult       *HandoffResult          `json:"handoff_result,omitempty"`
	VerificationTarget  *VerificationTarget     `json:"verification_target,omitempty"`
	RemoteHandoff       *RemoteHandoffRef       `json:"remote_handoff,omitempty"`
	ParentCase          string                  `json:"parent_case,omitempty"`
	ID                  string                  `json:"case_id"`
	Goal                string                  `json:"goal"`
	Details             string                  `json:"details,omitempty"`
	AssignedSeat        string                  `json:"assigned_seat,omitempty"`
	AssignedSession     string                  `json:"assigned_session,omitempty"`
	TargetBranch        string                  `json:"target_branch,omitempty"`
	TargetReleaseID     string                  `json:"target_release_id,omitempty"`
	AutoMergeOnVerify   bool                    `json:"auto_merge_on_verify,omitempty"`
	SourceRoutineID     string                  `json:"source_routine_id,omitempty"`
	SourceRoutineRunID  string                  `json:"source_routine_run_id,omitempty"`
	SourceRoutineTitle  string                  `json:"source_routine_title,omitempty"`
	ExternalRef         string                  `json:"external_ref,omitempty"`
	ExternalURL         string                  `json:"external_url,omitempty"`
	ExternalPRRefs      []string                `json:"external_pr_refs,omitempty"`
	ExternalPRURLs      map[string]string       `json:"external_pr_urls,omitempty"`
	PullRequests        []CasePullRequest       `json:"pull_requests,omitempty"`
	Zone                zone.Zone               `json:"zone"`
	State               HillState               `json:"state"`
	ExecutionGeneration int64                   `json:"execution_generation,omitempty"`
	Interrupted         bool                    `json:"interrupted,omitempty"`
	Aborted             bool                    `json:"aborted,omitempty"`
	ResumeTarget        HillState               `json:"resume_target,omitempty"`
	EvidenceSecured     bool                    `json:"evidence_secured"`
	Appetite            Appetite                `json:"appetite"`
	GatesPassed         int                     `json:"gates_passed"`
	GatesTotal          int                     `json:"gates_total"`
	Decisions           map[string]DecisionItem `json:"decisions"`
}

// New creates a Case in Triage state.
func New(id, goal string, z zone.Zone, maxMinutes int, maxCostUSD float64) (*Case, error) {
	if id == "" || goal == "" {
		return nil, errors.New("case id and goal are required")
	}
	if !z.Valid() {
		return nil, zone.ErrInvalidZone
	}
	if maxMinutes <= 0 || maxCostUSD <= 0 {
		return nil, errors.New("appetite limits must be positive")
	}
	return &Case{
		ID:        id,
		Goal:      goal,
		Zone:      z,
		State:     Triage,
		Appetite:  Appetite{MaxMinutes: maxMinutes, MaxCostUSD: maxCostUSD},
		Decisions: make(map[string]DecisionItem),
	}, nil
}

// Admit moves a Triage case into Uphill Investigating.
func (c *Case) Admit() error {
	if c.State != Triage {
		return fmt.Errorf("cannot admit case in state %s", c.State)
	}
	c.State = Investigating
	return nil
}

// StartCoordinating transitions Uphill investigation into multi-seat coordination.
func (c *Case) StartCoordinating() error {
	if c.State != Investigating && c.State != AtRisk {
		return fmt.Errorf("cannot coordinate from state %s", c.State)
	}
	c.State = Coordinating
	return nil
}

// DiscardIntegrating closes a Loop 1 case automatically when Integration Cell metrics miss target
// (docs/ARCHITECTURE.md §2.1 Integrating --> Closed: resolution=discarded).
func (c *Case) DiscardIntegrating() error {
	if c.State != Integrating {
		return fmt.Errorf("cannot discard case from state %s", c.State)
	}
	c.State = Closed
	return nil
}

// RecordSpend updates spent time/cost and triggers either early AtRisk warning (50% without evidence)
// or the 100% Appetite circuit breaker (BlockedOnDecision with shallow history preserved).
func (c *Case) RecordSpend(addMinutes int, addCostUSD float64) HillState {
	c.Appetite.SpentMinutes += addMinutes
	c.Appetite.SpentCostUSD += addCostUSD

	if c.State == Closed || c.State == Verified || c.State == BlockedOnDecision {
		return c.State
	}

	exhausted := c.Appetite.SpentMinutes >= c.Appetite.MaxMinutes || c.Appetite.SpentCostUSD >= c.Appetite.MaxCostUSD
	if exhausted {
		c.ResumeTarget = c.resumePoint()
		c.State = BlockedOnDecision
		return c.State
	}

	halfTime := c.Appetite.SpentMinutes*2 >= c.Appetite.MaxMinutes
	if c.State == Investigating && halfTime && !c.EvidenceSecured {
		c.State = AtRisk
	}
	return c.State
}

// RecordEvidence marks reproduction/root-cause evidence found and clears AtRisk back to Investigating.
func (c *Case) RecordEvidence() {
	c.EvidenceSecured = true
	if c.State == AtRisk {
		c.State = Investigating
	}
}

// RequestDecision adds a DecisionItem. Non-blocking decisions leave the active HillState running;
// blocking decisions save ResumeTarget (shallow history) and move to BlockedOnDecision.
func (c *Case) RequestDecision(d DecisionItem) error {
	if len(d.SystemActions) == 0 {
		d.SystemActions = []string{"defer", "abort_case"}
	}
	if err := ValidateDecision(d); err != nil {
		return err
	}
	c.Decisions[d.DecisionID] = d
	if d.BlockingCase && c.State != BlockedOnDecision && c.State != Closed {
		c.ResumeTarget = c.resumePoint()
		c.State = BlockedOnDecision
	}
	return nil
}

// IsDefectRecheck identifies the blocking card created after defect triage.
func (d DecisionItem) IsDefectRecheck(option string) bool {
	return d.Kind == KindAgentClarify && d.BlockingCase && strings.HasPrefix(d.DecisionID, "dec_recheck_") && option == "retry_after_fix"
}

// ResolveDecision resolves a pending decision and restores the exact prior substate via ResumeTarget
// when no other blocking decisions remain open.
func (c *Case) ResolveDecision(decisionID, actionOrOption string, extendMinutes int, extendCostUSD float64) error {
	d, ok := c.Decisions[decisionID]
	if !ok {
		return fmt.Errorf("unknown decision %q", decisionID)
	}
	if d.Resolved {
		return fmt.Errorf("decision %q already resolved", decisionID)
	}
	if actionOrOption == "defer" {
		return nil
	}
	if actionOrOption == "abort_case" {
		d.Resolved = true
		d.SelectedOption = "abort_case"
		c.Decisions[decisionID] = d
		c.Aborted = true
		c.State = Closed
		return nil
	}

	validOpt := actionOrOption == "custom_directive" && d.Kind != KindDeclassify
	for _, opt := range d.Options {
		if opt.OptionID == actionOrOption {
			validOpt = true
			break
		}
	}
	if !validOpt && d.Kind == KindBudgetTripped && extendMinutes > 0 {
		validOpt = true
	}
	if !validOpt {
		return fmt.Errorf("unknown option %q for decision %q", actionOrOption, decisionID)
	}

	d.Resolved = true
	d.SelectedOption = actionOrOption
	if actionOrOption == "separate_defect" && d.Defect != nil && d.Defect.SeparateID != "" {
		independent := *d.Defect
		independent.Target, independent.Create, independent.Snapshot = independent.SeparateID, true, independent.SeparateBudget
		d.Defect = &independent
	}
	c.Decisions[decisionID] = d
	if d.Kind == KindAgentClarify && actionOrOption == AssignRepair && d.Repair != nil {
		c.Repair = d.Repair
	}

	if d.Kind == KindCasePropose {
		if d.IsApprovalOption(actionOrOption) || actionOrOption == "custom_directive" {
			c.State = Investigating
			c.ResumeTarget = ""
		} else {
			c.Aborted = true
			c.State = Closed
			c.ResumeTarget = ""
		}
		return nil
	}

	if d.Kind == KindAgentClarify && actionOrOption == "complete_without_changes" {
		c.State = Verified
		c.ResumeTarget = ""
		return nil
	}

	if extendMinutes > 0 {
		c.Appetite.MaxMinutes += extendMinutes
	}
	if extendCostUSD > 0 {
		c.Appetite.MaxCostUSD += extendCostUSD
	}

	if c.State == BlockedOnDecision && !c.hasOpenBlockingDecision() {
		if c.ResumeTarget != "" {
			c.State = c.ResumeTarget
			// The cell stopped on the external defect. Resume through the queue.
			if c.State == CellRunning && d.IsDefectRecheck(actionOrOption) {
				c.State = Coordinating
			}
			c.ResumeTarget = ""
		} else {
			c.State = Investigating
		}
	}
	return nil
}

func (c *Case) hasOpenBlockingDecision() bool {
	for _, d := range c.Decisions {
		if d.BlockingCase && !d.Resolved {
			return true
		}
	}
	return false
}

func (c *Case) resumePoint() HillState {
	if c.State == AtRisk {
		return Investigating
	}
	return c.State
}

// IsDismissedProposal reports whether c was an auto-generated Triage proposal shell that was merged into
// another Case or dismissed without ever entering active investigation.
func (c *Case) IsDismissedProposal() bool {
	if c == nil || !c.Aborted || c.State != Closed || len(c.Decisions) == 0 {
		return false
	}
	for _, d := range c.Decisions {
		if d.Kind != KindCasePropose {
			return false
		}
	}
	return true
}
