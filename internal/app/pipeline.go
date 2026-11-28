package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/dossier"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/telemetry"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

var (
	ErrEngineNotConfigured     = errors.New("execution engine ports are not configured on Service")
	ErrDecisionNotApproved     = errors.New("task depends on a decision that is unresolved or did not select required_option")
	ErrPactNotRatified         = errors.New("cannot execute Pact: no matching pact.ratified event recorded in case ledger")
	ErrRatifyDecisionRequired  = errors.New("pact requires an explicit resolved pact_ratify decision_id (not eligible for Loop 1 auto)")
	ErrInvalidExecutionState   = errors.New("cannot execute Pact: case must be in crest_review or cell_running state")
	ErrSameModelForbidden      = errors.New("verifier model family matches producer model family under cross-model gate policy")
	ErrTaskRetriesExhausted    = errors.New("task failed verification gate after exhausting max_retries")
	ErrIntegrationVerifyFailed = errors.New("post-merge re-verification failed inside Integration Cell")
	ErrDeclassHashMismatch     = errors.New("declassification source or payload sha256 changed since request (TOCTOU blocked)")
	ErrPactIntegrityMismatch   = errors.New("pact sha256 does not match ratified digest in case ledger")
)

const verdictJSONSchema = `{
  "type": "object",
  "required": ["passed", "summary", "citations"],
  "additionalProperties": false,
  "properties": {
    "passed": { "type": "boolean" },
    "summary": { "type": "string" },
    "citations": { "type": "array", "items": { "type": "string" } }
  }
}`

const defaultConsultExtractSchema = `{
  "type": "object"
}`

// ExecuteOptions parameterizes a Downhill Pact execution & Integration Cell run.
type ExecuteOptions struct {
	TargetBranch         string            // target git branch for Integration Cell (default "main")
	VerifierByTask       map[string]string // task_id -> verifier delegate name (e.g. "claude")
	DefaultVerifier      string            // fallback verifier delegate name
	AllowSameModelVerify bool              // operator override for air-gapped single-model environments
	Loop1TargetMet       *bool             // optional Keep-or-Discard outcome; false triggers DiscardIntegrating
	MeasuredMetrics      map[string]any    // optional After metrics recorded in case.closed
}

// ExecuteSummary reports the verified result of a completed ExecutePact pipeline run.
type ExecuteSummary struct {
	CaseID             string            `json:"case_id"`
	ExecutionOrder     []string          `json:"execution_order"`
	MergeCommitSHA     string            `json:"merge_commit_sha,omitempty"`
	Discarded          bool              `json:"discarded"`
	PublishedArtifacts []string          `json:"published_artifacts,omitempty"`
	UntaintedOutputs   map[string]string `json:"untainted_outputs,omitempty"`
}

// DeclassifyApproval carries the hashes pinned at review time to prevent TOCTOU swaps.
type DeclassifyApproval struct {
	CaseID               string
	DecisionID           string
	DeclassID            string
	ApprovalOption       string
	ApprovedBy           string
	SourceArtifactURI    string // e.g. "specs/team-plan-features@v1"
	ExpectedSourceSHA256 string
	TargetPublicURI      string // e.g. "specs/team-plan-features@v1.public"
	PublicPayload        string
	ExpectedPublicSHA256 string
	ProducerSeat         string
	ProducerArchetype    string
}

// ProvisionSeat validates N:1 Archetype bounds, EndpointProfile Zone safety, and ToolPresets,
// appends seat.provisioned to the target Zone's global ledger, and initializes an empty RoleDossier.
func (s *Service) ProvisionSeat(ctx context.Context, seat archetype.Seat, ep zone.EndpointProfile) error {
	if err := archetype.ValidateSeat(seat, ep); err != nil {
		return err
	}
	b, err := json.Marshal(seat)
	if err != nil {
		return err
	}
	if _, err := s.store.AppendGlobal(ctx, seat.Zone, ledger.Event{
		Type:  ledger.SeatProvisioned,
		Zone:  seat.Zone,
		Actor: ledger.Actor{Kind: "manager", ID: "local"},
		Data:  b,
	}); err != nil {
		return err
	}
	if s.dossiers != nil {
		existing, err := s.dossiers.LoadDossier(ctx, seat.SeatID, seat.Zone)
		if err != nil {
			return err
		}
		if existing == nil {
			if err := s.dossiers.SaveDossier(ctx, dossier.New(seat.SeatID, seat.ArchetypeID, seat.Zone)); err != nil {
				return err
			}
		}
	}
	return nil
}

// ListSeats reconstructs all active Seats visible to readerZone from the global ledger(s).
func (s *Service) ListSeats(ctx context.Context, readerZone zone.Zone) (map[string]archetype.Seat, error) {
	zones := []zone.Zone{zone.Open}
	if readerZone == zone.Secure {
		zones = []zone.Zone{zone.Secure, zone.Open}
	}
	seats := make(map[string]archetype.Seat)
	for _, z := range zones {
		evs, err := s.store.ReadGlobal(ctx, readerZone, z, 0)
		if err != nil {
			return nil, err
		}
		for _, ev := range evs {
			switch ev.Type {
			case ledger.SeatProvisioned:
				var st archetype.Seat
				if err := json.Unmarshal(ev.Data, &st); err != nil {
					return nil, err
				}
				seats[st.SeatID] = st
			case ledger.SeatRetired:
				var p struct {
					SeatID string `json:"seat_id"`
				}
				if json.Unmarshal(ev.Data, &p) == nil {
					delete(seats, p.SeatID)
				}
			}
		}
	}
	return seats, nil
}

// ApproveDeclassification enforces TOCTOU hash pinning (CONTRACTS.md §5.2), re-runs the scanner,
// logs artifact.declassified in the secure global ledger, publishes the .public artifact (with Content!)
// in the open global ledger, and resolves the corresponding DecisionItem.
func (s *Service) ApproveDeclassification(ctx context.Context, req DeclassifyApproval) error {
	if s.artifacts == nil {
		return ErrEngineNotConfigured
	}
	srcRec, found, err := s.artifacts.Lookup(ctx, zone.Secure, req.SourceArtifactURI)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("source artifact %q not found in secure hub", req.SourceArtifactURI)
	}
	if srcRec.SHA256 != req.ExpectedSourceSHA256 {
		return fmt.Errorf("%w: source sha256 got %s, want %s", ErrDeclassHashMismatch, srcRec.SHA256, req.ExpectedSourceSHA256)
	}
	pubHash := sha256Hex([]byte(req.PublicPayload))
	if pubHash != req.ExpectedPublicSHA256 {
		return fmt.Errorf("%w: public payload sha256 got %s, want %s", ErrDeclassHashMismatch, pubHash, req.ExpectedPublicSHA256)
	}
	scan := s.declass.Scan(req.PublicPayload)
	if !scan.Passed {
		rej, _ := json.Marshal(map[string]any{
			"declass_id":  req.DeclassID,
			"decision_id": req.DecisionID,
			"source_uri":  req.SourceArtifactURI,
			"stage":       "manager",
			"reasons":     scan.Findings,
		})
		if _, err := s.store.AppendGlobal(ctx, zone.Secure, ledger.Event{
			Type: ledger.ArtifactDeclassRejected, CaseID: req.CaseID, Zone: zone.Secure,
			Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: rej,
		}); err != nil {
			return err
		}
		return fmt.Errorf("scanner blocked public payload at approval time: %v", scan.Findings)
	}

	receiptPayload, _ := json.Marshal(map[string]any{
		"declass_id":            req.DeclassID,
		"decision_id":           req.DecisionID,
		"source_uri":            req.SourceArtifactURI,
		"source_sha256":         srcRec.SHA256,
		"target_public_uri":     req.TargetPublicURI,
		"public_payload_sha256": pubHash,
		"approved_by":           req.ApprovedBy,
	})
	if _, err := s.store.AppendGlobal(ctx, zone.Secure, ledger.Event{
		Type: ledger.ArtifactDeclassified, CaseID: req.CaseID, Zone: zone.Secure,
		Actor: ledger.Actor{Kind: "manager", ID: req.ApprovedBy}, Data: receiptPayload,
	}); err != nil {
		return err
	}

	baseURI, ver := splitPublicURI(req.TargetPublicURI)
	pubRec := port.ArtifactRecord{
		ArtifactURI:             baseURI,
		Version:                 ver,
		SHA256:                  pubHash,
		Title:                   srcRec.Title + " (Public Declassified)",
		Kind:                    "markdown_summary",
		Canonical:               true,
		ProducerSeat:            req.ProducerSeat,
		ProducerArchetype:       req.ProducerArchetype,
		SourceCaseID:            req.CaseID,
		OriginZone:              zone.Open,
		ExternalSourced:         false,
		DeclassifiedFromDeclass: req.DeclassID,
		DerivedFrom:             []string{},
		Content:                 req.PublicPayload,
	}
	if err := s.artifacts.Publish(ctx, pubRec); err != nil {
		return err
	}
	return s.ResolveDecision(ctx, req.CaseID, req.DecisionID, req.ApprovalOption)
}

// RatifyPact validates Loop 1 unattended eligibility when no decision_id is given;
// cross-zone, decision-gated, or non-reversible Pacts MUST call RatifyPactWithDecision with a resolved pact_ratify decision!
func (s *Service) RatifyPact(ctx context.Context, p pact.Pact, approvedBy string) (string, error) {
	if !isEligibleForLoop1Auto(p) {
		return "", fmt.Errorf("%w: pact %q has external decisions, open-zone tasks, or non-reversible changes", ErrRatifyDecisionRequired, p.PactID)
	}
	return s.recordRatifiedPact(ctx, p, approvedBy, "auto_loop1")
}

// RequestPactRatification queues a pact_ratify DecisionItem in the Manager Decision Inbox for Loop 2 Pacts.
func (s *Service) RequestPactRatification(ctx context.Context, p pact.Pact, decisionID string) error {
	if !strings.HasPrefix(decisionID, "dec_") {
		decisionID = "dec_" + decisionID
	}
	digest, err := pact.ComputeSHA256(p)
	if err != nil {
		return err
	}
	dec := caseflow.DecisionItem{
		DecisionID:       decisionID,
		RefID:            p.PactID,
		CaseID:           p.CaseID,
		Kind:             caseflow.KindPactRatify,
		BlockingCase:     true,
		Headline:         fmt.Sprintf("헌장 %s (rev %d) 비준 요청", p.PactID, p.Revision),
		BlockingImpact:   "비준 전까지 내리막 Cell 실행 대기",
		TriedAndEvidence: []string{fmt.Sprintf("pact_sha256: %s", digest)},
		Options: []caseflow.DecisionOption{
			{OptionID: "approve_pact", Label: "(권장) 헌장 비준 및 실행 승인", ExpectedOutcome: "내리막 격리 실행 시작", Risk: p.OutcomeForecast.Rollback},
			{OptionID: "reject_pact", Label: "헌장 반려 (범위·제약 재수정)", ExpectedOutcome: "오르막 조사 복귀", Risk: "실행 지연"},
		},
		SystemActions:  []string{"defer", "abort_case"},
		Recommendation: "approve_pact",
	}
	b, err := json.Marshal(dec)
	if err != nil {
		return err
	}
	_, err = s.store.AppendCase(ctx, p.CaseID, ledger.Event{
		Type: ledger.DecisionRequested, CaseID: p.CaseID, Zone: p.Zone,
		Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: b,
	})
	return err
}

// RatifyPactWithDecision verifies that decisionID is a resolved pact_ratify DecisionItem in the Case ledger
// before recording pact.ratified!
func (s *Service) RatifyPactWithDecision(ctx context.Context, p pact.Pact, approvedBy, decisionID string) (string, error) {
	if !strings.HasPrefix(decisionID, "dec_") {
		return "", fmt.Errorf("%w: invalid decision_id %q", ErrRatifyDecisionRequired, decisionID)
	}
	c, err := s.LoadCase(ctx, p.CaseID)
	if err != nil {
		return "", err
	}
	dec, ok := c.Decisions[decisionID]
	if !ok || dec.Kind != caseflow.KindPactRatify || !dec.Resolved || dec.SelectedOption == "" || dec.SelectedOption == "abort_case" || strings.HasPrefix(dec.SelectedOption, "reject") {
		return "", fmt.Errorf("%w: decision %q is not a resolved pact_ratify approval", ErrRatifyDecisionRequired, decisionID)
	}
	return s.recordRatifiedPact(ctx, p, approvedBy, decisionID)
}

func isEligibleForLoop1Auto(p pact.Pact) bool {
	if p.Zone != zone.Secure || len(p.Decisions) > 0 {
		return false
	}
	if p.OutcomeForecast.Rollback != "instant_git_revert" {
		return false
	}
	if p.OutcomeForecast.Compatibility != "backward_compatible" && p.OutcomeForecast.Compatibility != "internal" {
		return false
	}
	for _, t := range p.Tasks {
		if t.Zone != zone.Secure {
			return false
		}
	}
	return true
}

func (s *Service) recordRatifiedPact(ctx context.Context, p pact.Pact, approvedBy, decisionID string) (string, error) {
	seats, err := s.ListSeats(ctx, zone.Secure)
	if err != nil {
		return "", err
	}
	tainted, err := s.TransitiveTaintedArtifacts(ctx, zone.Secure)
	if err != nil {
		return "", err
	}
	if _, err := pact.Validate(p, s.runnerAllow, seats, tainted); err != nil {
		return "", err
	}
	digest, err := pact.ComputeSHA256(p)
	if err != nil {
		return "", err
	}
	c, err := s.LoadCase(ctx, p.CaseID)
	if err != nil {
		return "", err
	}
	draftBytes, _ := json.Marshal(map[string]any{
		"pact_id":        p.PactID,
		"schema_version": p.SchemaVersion,
		"revision":       p.Revision,
		"pact_sha256":    digest,
	})
	ratBytes, _ := json.Marshal(map[string]any{
		"pact_id":        p.PactID,
		"decision_id":    decisionID,
		"schema_version": p.SchemaVersion,
		"revision":       p.Revision,
		"pact_sha256":    digest,
		"approved_by":    approvedBy,
	})
	mvBytes, _ := json.Marshal(hillMovedPayload{
		From: c.State, To: caseflow.CrestReview, Reason: "pact ratified",
	})
	_, err = s.store.AppendCase(ctx, p.CaseID,
		ledger.Event{Type: ledger.PactDrafted, CaseID: p.CaseID, Zone: p.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: draftBytes},
		ledger.Event{Type: ledger.PactRatified, CaseID: p.CaseID, Zone: p.Zone, Actor: ledger.Actor{Kind: "manager", ID: approvedBy}, Data: ratBytes},
		ledger.Event{Type: ledger.HillMoved, CaseID: p.CaseID, Zone: p.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: mvBytes},
	)
	return digest, err
}

// ExecutePact runs the complete Downhill pipeline, verifying ratification directly against the Case ledger,
// enforcing RequiredOption on every decision:<id> dependency, staging hub_inputs into each Cell,
// passing explicit JSON schemas to Consult/Verify, propagating all ledger write errors, and publishing
// physical artifact contents before advancing TargetBranch.
func (s *Service) ExecutePact(ctx context.Context, p pact.Pact, expectedSHA256 string, opts ExecuteOptions) (ExecuteSummary, error) {
	if s.cells == nil || s.runners == nil || s.artifacts == nil || len(s.delegates) == 0 {
		return ExecuteSummary{}, ErrEngineNotConfigured
	}
	if opts.TargetBranch == "" {
		opts.TargetBranch = "main"
	}

	// SECURITY INVARIANT (Critical #2): always verify p's digest against the persisted pact.ratified event in the Case ledger!
	ledgerSHA, err := s.loadRatifiedPactDigest(ctx, p.CaseID, p.PactID)
	if err != nil {
		return ExecuteSummary{}, err
	}
	digest, err := pact.ComputeSHA256(p)
	if err != nil {
		return ExecuteSummary{}, err
	}
	if digest != ledgerSHA || (expectedSHA256 != "" && digest != expectedSHA256) {
		return ExecuteSummary{}, fmt.Errorf("%w: computed %s vs ledger %s", ErrPactIntegrityMismatch, digest, ledgerSHA)
	}

	c, err := s.LoadCase(ctx, p.CaseID)
	if err != nil {
		return ExecuteSummary{}, err
	}
	if c.State != caseflow.CrestReview && c.State != caseflow.CellRunning {
		return ExecuteSummary{}, fmt.Errorf("%w: current state is %s", ErrInvalidExecutionState, c.State)
	}

	seats, err := s.ListSeats(ctx, zone.Secure)
	if err != nil {
		return ExecuteSummary{}, err
	}
	taintedMap, err := s.TransitiveTaintedArtifacts(ctx, zone.Secure)
	if err != nil {
		return ExecuteSummary{}, err
	}
	order, err := pact.Validate(p, s.runnerAllow, seats, taintedMap)
	if err != nil {
		return ExecuteSummary{}, err
	}

	// SECURITY INVARIANT (Critical #1): every referenced decision:<id> must be resolved WITH its exact RequiredOption!
	decNodes := make(map[string]pact.DecisionNode, len(p.Decisions))
	for _, dn := range p.Decisions {
		decNodes[dn.DecisionID] = dn
	}
	taskByID := make(map[string]pact.Task, len(p.Tasks))
	for _, t := range p.Tasks {
		taskByID[t.TaskID] = t
		for _, dep := range t.DependsOn {
			if decID, ok := strings.CutPrefix(dep, "decision:"); ok {
				dn, declared := decNodes[decID]
				dec, exists := c.Decisions[decID]
				if !declared || !exists || !dec.Resolved || dec.SelectedOption != dn.RequiredOption {
					gotOpt := ""
					if exists {
						gotOpt = dec.SelectedOption
					}
					return ExecuteSummary{}, fmt.Errorf("%w: task %q requires decision %s=%q (got %q)",
						ErrDecisionNotApproved, t.TaskID, decID, dn.RequiredOption, gotOpt)
				}
			}
		}
	}

	// Prepare temporary read-only JSON schema files outside Cells for Consult & Verify schema-enforced calls.
	schemaDir, err := os.MkdirTemp("", "nerv-schemas-*")
	if err != nil {
		return ExecuteSummary{}, err
	}
	defer os.RemoveAll(schemaDir)
	verdictSchemaPath := filepath.Join(schemaDir, "verdict.schema.json")
	extractSchemaPath := filepath.Join(schemaDir, "extract.schema.json")
	if err := os.WriteFile(verdictSchemaPath, []byte(verdictJSONSchema), 0o600); err != nil {
		return ExecuteSummary{}, err
	}
	if err := os.WriteFile(extractSchemaPath, []byte(defaultConsultExtractSchema), 0o600); err != nil {
		return ExecuteSummary{}, err
	}

	if err := s.appendHillMove(ctx, p.CaseID, p.Zone, c.State, caseflow.CellRunning, "starting downhill execution"); err != nil {
		return ExecuteSummary{}, err
	}

	localScratchBlobs := make(map[string][]byte)
	localProvenance := make(map[string][]string) // local_output path -> upstream hub URIs
	untaintedOutputs := make(map[string]string)
	var secureWorkCells []port.Cell
	var secureExecTasks []pact.Task
	var pendingPublishes []port.ArtifactRecord

	defer func() {
		for _, wc := range secureWorkCells {
			_ = s.cells.Cleanup(ctx, wc)
		}
	}()

	for _, tid := range order {
		task := taskByID[tid]
		seat := seats[task.Seat]
		activeDelegateName := task.Delegate
		if failDec, hasFailDec := c.Decisions[fmt.Sprintf("dec_failover_%s_%s", p.CaseID, task.TaskID)]; hasFailDec && failDec.Resolved {
			if newDel, ok := strings.CutPrefix(failDec.SelectedOption, "failover_"); ok && newDel != "" {
				activeDelegateName = newDel
			}
		}
		prodDel, ok := s.delegates[activeDelegateName]
		if !ok {
			return ExecuteSummary{}, fmt.Errorf("delegate %q is not registered", activeDelegateName)
		}
		verName := opts.VerifierByTask[task.TaskID]
		if verName == "" {
			verName = opts.DefaultVerifier
		}
		verDel, ok := s.delegates[verName]
		if !ok {
			return ExecuteSummary{}, fmt.Errorf("verifier delegate %q is not registered", verName)
		}
		sameModel := prodDel.ModelFamily() == verDel.ModelFamily()
		if sameModel && !opts.AllowSameModelVerify {
			return ExecuteSummary{}, fmt.Errorf("%w: producer=%s(%s) verifier=%s(%s)",
				ErrSameModelForbidden, prodDel.Name(), prodDel.ModelFamily(), verDel.Name(), verDel.ModelFamily())
		}

		// Audit cross-zone (open -> secure) artifact reads in the secure global ledger (CONTRACTS.md §1.1).
		for _, inURI := range task.HubInputs {
			if rec, found, lErr := s.artifacts.Lookup(ctx, task.Zone, inURI); lErr != nil {
				return ExecuteSummary{}, lErr
			} else if found && rec.OriginZone == zone.Open && task.Zone == zone.Secure {
				via := ""
				if task.Mode == pact.ModeConsultExtractOnly && hasStrictExtractRunner(task) {
					via = "pending_strict_extract"
				}
				readBytes, _ := json.Marshal(map[string]any{
					"artifact_uri":  rec.ArtifactURI,
					"version":       rec.Version,
					"sha256":        rec.SHA256,
					"origin_zone":   rec.OriginZone,
					"reader_seat":   task.Seat,
					"case_id":       p.CaseID,
					"task_id":       task.TaskID,
					"untainted_via": via,
				})
				if _, err := s.store.AppendGlobal(ctx, zone.Secure, ledger.Event{
					Type: ledger.ArtifactRead, CaseID: p.CaseID, Zone: zone.Secure,
					Actor: ledger.Actor{Kind: "seat", ID: task.Seat}, Data: readBytes,
				}); err != nil {
					return ExecuteSummary{}, err
				}
			}
		}

		maxAttempts := task.Budget.MaxRetries + 1
		if maxAttempts < 1 {
			maxAttempts = 1
		}

		// Pre-flight check: if the assigned delegate is already recorded as quota_exhausted / auth_expired / unreachable,
		// short-circuit immediately instead of launching a doomed Cell run!
		if existingFleet, fErr := s.ListDelegateStatuses(ctx, task.Zone); fErr == nil {
			for _, ds := range existingFleet {
				if ds.Delegate == activeDelegateName && ds.Zone == task.Zone && !ds.State.CanAcceptNewWork() && ds.State != telemetry.StateRateLimited {
					tCopy := task
					tCopy.Delegate = activeDelegateName
					return ExecuteSummary{}, s.escalateDelegateFailover(ctx, p, tCopy, seat.EndpointProfile, seat.Model, prodDel.ModelFamily(), telemetry.FailureClassification{
						State:                 ds.State,
						RetryableSameDelegate: false,
						RecoveryHint:          ds.RecoveryHint,
					}, ds.LastError)
				}
			}
		}

		var passedGate bool
		for attempt := 1; attempt <= maxAttempts; attempt++ {
			workCell, err := s.cells.CreateWorkCell(ctx, p.CaseID, task.TaskID, task.Zone, opts.TargetBranch)
			if err != nil {
				return ExecuteSummary{}, err
			}

			// Materialize declared hub_inputs (zone-filtered via task.Zone!) and local_inputs into workCell
			// BEFORE taking Consult's pre-turn TreeHash so inputs are present and read-only integrity holds.
			var stagedInputSummary []string
			for _, inURI := range task.HubInputs {
				content, rec, rErr := s.artifacts.ReadContent(ctx, task.Zone, inURI)
				if rErr != nil {
					_ = s.cells.Cleanup(ctx, workCell)
					return ExecuteSummary{}, rErr
				}
				inRel := filepath.Join("scratch", "hub_inputs", sanitizeArtifactFilename(inURI))
				inFull := filepath.Join(workCell.Path, inRel)
				if err := os.MkdirAll(filepath.Dir(inFull), 0o700); err != nil {
					_ = s.cells.Cleanup(ctx, workCell)
					return ExecuteSummary{}, err
				}
				if len(content) == 0 {
					metaBytes, _ := json.Marshal(rec)
					content = metaBytes
				}
				if err := os.WriteFile(inFull, content, 0o600); err != nil {
					_ = s.cells.Cleanup(ctx, workCell)
					return ExecuteSummary{}, err
				}
				stagedInputSummary = append(stagedInputSummary, fmt.Sprintf("%s -> %s", inURI, filepath.ToSlash(inRel)))
			}
			for _, locIn := range task.LocalInputs {
				if data, ok := localScratchBlobs[locIn]; ok {
					dst := filepath.Join(workCell.Path, filepath.FromSlash(locIn))
					if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
						_ = s.cells.Cleanup(ctx, workCell)
						return ExecuteSummary{}, err
					}
					if err := os.WriteFile(dst, data, 0o600); err != nil {
						_ = s.cells.Cleanup(ctx, workCell)
						return ExecuteSummary{}, err
					}
					stagedInputSummary = append(stagedInputSummary, locIn)
				}
			}

			runID := fmt.Sprintf("%s-%s-try%d", p.CaseID, task.TaskID, attempt)
			var runOut port.RunOutput
			if task.Mode == pact.ModeConsultExtractOnly {
				consultSchema := extractSchemaPath
				for _, vc := range task.VerifyCmds {
					if relS, ok := vc.Args["schema"].(string); ok && strings.TrimSpace(relS) != "" {
						cand := filepath.Join(workCell.Path, filepath.FromSlash(relS))
						if _, stErr := os.Stat(cand); stErr == nil {
							consultSchema = cand
							break
						}
					}
				}
				prompt := fmt.Sprintf("Task %s (%s)\nInputs: %s\nAnswerAs: %s\nNonGoals: %s",
					task.TaskID, task.Seat, strings.Join(stagedInputSummary, ", "),
					task.Handoff.AnswerAs, strings.Join(task.NonGoals, "; "))
				runOut, err = prodDel.Consult(ctx, port.ConsultRequest{
					RunID:      runID,
					Workdir:    workCell.Path,
					Zone:       task.Zone,
					Prompt:     prompt,
					JSONSchema: consultSchema,
				})
				if err == nil && len(task.LocalOutputs) > 0 {
					outFile := filepath.Join(workCell.Path, filepath.FromSlash(task.LocalOutputs[0]))
					if mkErr := os.MkdirAll(filepath.Dir(outFile), 0o700); mkErr != nil {
						err = mkErr
					} else {
						err = os.WriteFile(outFile, []byte(runOut.Text), 0o600)
					}
				}
			} else {
				var proj *pact.ProjectedTaskSpec
				if task.Zone == zone.Open {
					pr, prErr := pact.ProjectForOpenTask(p, task.TaskID)
					if prErr != nil {
						_ = s.cells.Cleanup(ctx, workCell)
						return ExecuteSummary{}, prErr
					}
					proj = &pr
				}
				runOut, err = prodDel.Execute(ctx, port.ExecuteRequest{
					RunID:         runID,
					CellPath:      workCell.Path,
					Zone:          task.Zone,
					Task:          task,
					ProjectedSpec: proj,
				})
			}
			if err != nil {
				_ = s.cells.Cleanup(ctx, workCell)
				cls := telemetry.ClassifyDelegateError(err.Error())
				if !cls.RetryableSameDelegate {
					tCopy := task
					tCopy.Delegate = activeDelegateName
					return ExecuteSummary{}, s.escalateDelegateFailover(ctx, p, tCopy, seat.EndpointProfile, seat.Model, prodDel.ModelFamily(), cls, err.Error())
				}
				return ExecuteSummary{}, err
			}

			if task.Mode == pact.ModeCellExecute && workCell.RepoBacked {
				_ = os.RemoveAll(filepath.Join(workCell.Path, "scratch"))
				workCell, _, err = s.cells.CommitWorkCell(ctx, workCell, fmt.Sprintf("nerv(%s): %s", p.CaseID, task.TaskID))
				if err != nil {
					_ = s.cells.Cleanup(ctx, workCell)
					return ExecuteSummary{}, err
				}
			}

			if err := s.appendHillMove(ctx, p.CaseID, p.Zone, caseflow.CellRunning, caseflow.GateChecking, "verifying "+task.TaskID); err != nil {
				_ = s.cells.Cleanup(ctx, workCell)
				return ExecuteSummary{}, err
			}

			verifyCell, err := s.cells.CreateVerifyCell(ctx, workCell)
			if err != nil {
				_ = s.cells.Cleanup(ctx, workCell)
				return ExecuteSummary{}, err
			}

			runnerRes, runCheckErr := s.runners.RunTaskChecks(ctx, verifyCell.Path, task)
			allRunnersPassed := runCheckErr == nil && len(runnerRes) == len(task.VerifyCmds)
			var passedNames []string
			for _, rr := range runnerRes {
				if !rr.Passed {
					allRunnersPassed = false
				} else {
					passedNames = append(passedNames, rr.RunnerID)
				}
			}

			var verOut port.RunOutput
			verifierPassed := false
			if allRunnersPassed {
				verOut, err = verDel.Verify(ctx, port.VerifyRequest{
					RunID:          runID + "-verify",
					VerifyCellPath: verifyCell.Path,
					Zone:           task.Zone,
					SchemaPath:     verdictSchemaPath,
					Prompt:         fmt.Sprintf("Verify task %s output and runner logs", task.TaskID),
				})
				if err == nil && verOut.Verdict != nil && verOut.Verdict.Passed {
					verifierPassed = true
				}
			}
			_ = s.cells.Cleanup(ctx, verifyCell)

			receiptID := fmt.Sprintf("gate_%s_%s_%x", p.CaseID, task.TaskID, time.Now().UTC().UnixNano())
			// SECURITY INVARIANT (Important #1): strict_extract receipt requires BOTH ModeConsultExtractOnly
			// AND passing the "nerv-check-strict-extract" runner (matching pact.Validate)!
			var untaintedVia string
			if allRunnersPassed && verifierPassed && task.Mode == pact.ModeConsultExtractOnly && hasStrictExtractRunner(task) {
				untaintedVia = zone.UntaintStrictExtractPrefix + receiptID
			}

			cellBytes, _ := json.Marshal(map[string]any{
				"task_id":       task.TaskID,
				"seat":          task.Seat,
				"task_class":    task.TaskClass,
				"mode":          task.Mode,
				"delegate":      prodDel.Name(),
				"model_family":  prodDel.ModelFamily(),
				"duration_ms":   runOut.DurationMS,
				"tokens_used":   runOut.TokensUsed,
				"untainted_via": untaintedVia,
				"interrupted":   false,
			})
			var citations []string
			if verOut.Verdict != nil {
				citations = verOut.Verdict.Citations
			}
			gateBytes, _ := json.Marshal(map[string]any{
				"receipt_id":            receiptID,
				"scope":                 "task",
				"task_id":               task.TaskID,
				"passed":                allRunnersPassed && verifierPassed,
				"runner_results":        runnerRes,
				"producer_delegate":     prodDel.Name(),
				"producer_model_family": prodDel.ModelFamily(),
				"verifier_delegate":     verDel.Name(),
				"verifier_model_family": verDel.ModelFamily(),
				"same_model_verified":   sameModel,
				"citations":             citations,
			})
			if _, err := s.store.AppendCase(ctx, p.CaseID,
				ledger.Event{Type: ledger.CellCompleted, CaseID: p.CaseID, Zone: p.Zone, Actor: ledger.Actor{Kind: "seat", ID: task.Seat}, Data: cellBytes},
				ledger.Event{Type: ledger.GateEvaluated, CaseID: p.CaseID, Zone: p.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: gateBytes},
			); err != nil {
				_ = s.cells.Cleanup(ctx, workCell)
				return ExecuteSummary{}, err
			}

			if allRunnersPassed && verifierPassed {
				passedGate = true
				combinedLineage := combineLineage(task.HubInputs, task.LocalInputs, localProvenance, untaintedOutputs)
				for _, locOut := range task.LocalOutputs {
					b, rErr := os.ReadFile(filepath.Join(workCell.Path, filepath.FromSlash(locOut)))
					if rErr == nil {
						localScratchBlobs[locOut] = b
					}
					if untaintedVia != "" {
						untaintedOutputs[locOut] = untaintedVia
					}
					localProvenance[locOut] = combinedLineage
				}
				for _, pubURI := range task.PublishArtifacts {
					baseURI, ver := parseArtifactVersion(pubURI)
					relPath := filepath.Join("artifacts", baseURI, fmt.Sprintf("v%d", ver), "output.json")
					payloadBytes, _ := os.ReadFile(filepath.Join(workCell.Path, relPath))
					pendingPublishes = append(pendingPublishes, port.ArtifactRecord{
						ArtifactURI:       baseURI,
						Version:           ver,
						SHA256:            sha256Hex(payloadBytes),
						Title:             task.Handoff.AnswerAs,
						Kind:              "structured_json",
						Canonical:         true,
						ProducerSeat:      seat.SeatID,
						ProducerArchetype: string(seat.ArchetypeID),
						SourceCaseID:      p.CaseID,
						OriginZone:        task.Zone,
						ExternalSourced:   task.Zone == zone.Open,
						UntaintedVia:      untaintedVia,
						DerivedFrom:       combinedLineage,
						Content:           string(payloadBytes),
						GateReceipt: port.GateReceipt{
							ReceiptID:           receiptID,
							PlaybookID:          task.PlaybookID,
							RunnersPassed:       passedNames,
							ProducerDelegate:    prodDel.Name(),
							ProducerModelFamily: prodDel.ModelFamily(),
							VerifierDelegate:    verDel.Name(),
							VerifierModelFamily: verDel.ModelFamily(),
							SameModelVerified:   sameModel,
						},
					})
				}
				if task.Mode == pact.ModeCellExecute && workCell.RepoBacked {
					secureWorkCells = append(secureWorkCells, workCell)
					secureExecTasks = append(secureExecTasks, task)
				} else {
					_ = s.cells.Cleanup(ctx, workCell)
				}
				break
			}

			_ = s.cells.Cleanup(ctx, workCell)
			if attempt < maxAttempts {
				if err := s.appendHillMove(ctx, p.CaseID, p.Zone, caseflow.GateChecking, caseflow.CellRunning, "retrying "+task.TaskID); err != nil {
					return ExecuteSummary{}, err
				}
			}
		}

		if !passedGate {
			dec := caseflow.DecisionItem{
				DecisionID:       fmt.Sprintf("dec_retry_%s_%s", p.CaseID, task.TaskID),
				CaseID:           p.CaseID,
				Kind:             caseflow.KindRetriesExhausted,
				BlockingCase:     true,
				Headline:         fmt.Sprintf("태스크 %s 검증 관문 재시도 한도(%d회) 소진", task.TaskID, task.Budget.MaxRetries),
				BlockingImpact:   "관리자 개입 전까지 통합 병합 진행 중단",
				TriedAndEvidence: []string{fmt.Sprintf("%d회 실행 및 Verify Cell 검사 실패", maxAttempts)},
				Options: []caseflow.DecisionOption{
					{OptionID: "retry_once", Label: "1회 추가 재시도 허용", ExpectedOutcome: "CellRunning으로 복귀", Risk: "추가 토큰 소비"},
				},
				SystemActions:  []string{"defer", "abort_case"},
				Recommendation: "retry_once",
			}
			decBytes, _ := json.Marshal(dec)
			mvBytes, _ := json.Marshal(hillMovedPayload{
				From: caseflow.GateChecking, To: caseflow.BlockedOnDecision, ResumeTarget: caseflow.CellRunning, Reason: "retries exhausted",
			})
			if _, err := s.store.AppendCase(ctx, p.CaseID,
				ledger.Event{Type: ledger.DecisionRequested, CaseID: p.CaseID, Zone: p.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: decBytes},
				ledger.Event{Type: ledger.HillMoved, CaseID: p.CaseID, Zone: p.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: mvBytes},
			); err != nil {
				return ExecuteSummary{}, err
			}
			return ExecuteSummary{}, fmt.Errorf("%w: %s", ErrTaskRetriesExhausted, task.TaskID)
		}
	}

	// Coordinator Integration Cell Phase: merge in topological order and re-verify before advancing TargetBranch.
	if err := s.appendHillMove(ctx, p.CaseID, p.Zone, caseflow.GateChecking, caseflow.Integrating, "merging validated cells in topological order"); err != nil {
		return ExecuteSummary{}, err
	}

	var candidateMergeSHA string
	var integBaseSHA string
	if len(secureWorkCells) > 0 {
		integCell, err := s.cells.CreateIntegrationCell(ctx, p.CaseID, opts.TargetBranch)
		if err != nil {
			return ExecuteSummary{}, err
		}
		defer func() { _ = s.cells.Cleanup(ctx, integCell) }()

		integBaseSHA = integCell.BaseSHA
		mergedSHA := integCell.HeadSHA
		for i, wc := range secureWorkCells {
			if wc.HeadSHA == "" || wc.HeadSHA == wc.BaseSHA {
				continue
			}
			mergedSHA, err = s.cells.MergeIntoIntegration(ctx, integCell, wc.HeadSHA,
				fmt.Sprintf("nerv(%s): integrate %s", p.CaseID, secureExecTasks[i].TaskID))
			if err != nil {
				_ = s.appendHillMove(ctx, p.CaseID, p.Zone, caseflow.Integrating, caseflow.CellRunning, "integration merge conflict")
				return ExecuteSummary{}, err
			}
		}

		var allIntegResults []port.RunnerResult
		integPassed := true
		for _, st := range secureExecTasks {
			resList, rErr := s.runners.RunTaskChecks(ctx, integCell.Path, st)
			allIntegResults = append(allIntegResults, resList...)
			if rErr != nil {
				integPassed = false
				break
			}
			for _, rr := range resList {
				if !rr.Passed {
					integPassed = false
				}
			}
		}

		integGateBytes, _ := json.Marshal(map[string]any{
			"receipt_id":     fmt.Sprintf("gate_%s_integration_%x", p.CaseID, time.Now().UTC().UnixNano()),
			"scope":          "integration",
			"passed":         integPassed,
			"runner_results": allIntegResults,
		})
		if _, err := s.store.AppendCase(ctx, p.CaseID, ledger.Event{
			Type: ledger.GateEvaluated, CaseID: p.CaseID, Zone: p.Zone,
			Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: integGateBytes,
		}); err != nil {
			return ExecuteSummary{}, err
		}

		if !integPassed {
			if err := s.appendHillMove(ctx, p.CaseID, p.Zone, caseflow.Integrating, caseflow.CellRunning, "integration re-verification failed"); err != nil {
				return ExecuteSummary{}, err
			}
			return ExecuteSummary{}, ErrIntegrationVerifyFailed
		}

		if opts.Loop1TargetMet != nil && !*opts.Loop1TargetMet {
			closedBytes, _ := json.Marshal(map[string]any{
				"resolution":       "discarded",
				"measured_metrics": opts.MeasuredMetrics,
			})
			mvBytes, _ := json.Marshal(hillMovedPayload{
				From: caseflow.Integrating, To: caseflow.Closed, Reason: "Loop 1 target metric not met; discarded cleanly",
			})
			if _, err := s.store.AppendCase(ctx, p.CaseID,
				ledger.Event{Type: ledger.HillMoved, CaseID: p.CaseID, Zone: p.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: mvBytes},
				ledger.Event{Type: ledger.CaseClosed, CaseID: p.CaseID, Zone: p.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: closedBytes},
			); err != nil {
				return ExecuteSummary{}, err
			}
			return ExecuteSummary{CaseID: p.CaseID, ExecutionOrder: order, Discarded: true}, nil
		}
		candidateMergeSHA = mergedSHA
	}

	// Publish canonical artifacts (with physical file Content) BEFORE advancing TargetBranch so a storage
	// failure never leaves TargetBranch advanced without published artifacts or a closed case!
	var pubURIs []string
	for _, rec := range pendingPublishes {
		if err := s.artifacts.Publish(ctx, rec); err != nil {
			return ExecuteSummary{}, err
		}
		pubURIs = append(pubURIs, fmt.Sprintf("%s@v%d", rec.ArtifactURI, rec.Version))
	}

	var finalMergeSHA string
	if candidateMergeSHA != "" && candidateMergeSHA != integBaseSHA {
		if err := s.cells.AdvanceBranch(ctx, opts.TargetBranch, candidateMergeSHA); err != nil {
			// Compensating events: mark published artifacts stale if target branch failed to advance!
			for _, rec := range pendingPublishes {
				staleBytes, _ := json.Marshal(map[string]any{
					"artifact_uri":         rec.ArtifactURI,
					"version":              rec.Version,
					"updated_upstream_uri": "branch_advance_failed:" + opts.TargetBranch,
				})
				_, _ = s.store.AppendGlobal(ctx, rec.OriginZone, ledger.Event{
					Type: ledger.ArtifactStaleMarked, CaseID: p.CaseID, Zone: rec.OriginZone,
					Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: staleBytes,
				})
			}
			return ExecuteSummary{}, err
		}
		finalMergeSHA = candidateMergeSHA
	}

	verMove, _ := json.Marshal(hillMovedPayload{From: caseflow.Integrating, To: caseflow.Verified, Reason: "integration gate passed"})
	closeMove, _ := json.Marshal(hillMovedPayload{From: caseflow.Verified, To: caseflow.Closed, Reason: "artifacts published and case closed"})
	closeData, _ := json.Marshal(map[string]any{
		"resolution":       "verified",
		"merge_commit_sha": finalMergeSHA,
		"measured_metrics": opts.MeasuredMetrics,
	})
	_, err = s.store.AppendCase(ctx, p.CaseID,
		ledger.Event{Type: ledger.HillMoved, CaseID: p.CaseID, Zone: p.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: verMove},
		ledger.Event{Type: ledger.HillMoved, CaseID: p.CaseID, Zone: p.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: closeMove},
		ledger.Event{Type: ledger.CaseClosed, CaseID: p.CaseID, Zone: p.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: closeData},
	)
	return ExecuteSummary{
		CaseID:             p.CaseID,
		ExecutionOrder:     order,
		MergeCommitSHA:     finalMergeSHA,
		PublishedArtifacts: pubURIs,
		UntaintedOutputs:   untaintedOutputs,
	}, err
}

// TransitiveTaintedArtifacts evaluates multi-hop taint closure across all visible artifacts in readerZone.
func (s *Service) TransitiveTaintedArtifacts(ctx context.Context, readerZone zone.Zone) (map[string]bool, error) {
	if s.artifacts == nil {
		return map[string]bool{}, nil
	}
	list, err := s.artifacts.ListVisible(ctx, readerZone)
	if err != nil {
		return nil, err
	}
	nodes := make([]zone.TaintNode, 0, len(list))
	for _, rec := range list {
		nodes = append(nodes, zone.TaintNode{
			Key:             fmt.Sprintf("%s@v%d", rec.ArtifactURI, rec.Version),
			ExternalSourced: rec.ExternalSourced,
			UntaintedVia:    rec.UntaintedVia,
			Inputs:          rec.DerivedFrom,
		})
	}
	return zone.ComputeTaintedSet(nodes), nil
}

func (s *Service) loadRatifiedPactDigest(ctx context.Context, caseID, pactID string) (string, error) {
	evs, err := s.store.ReadCase(ctx, caseID, 0)
	if err != nil {
		return "", err
	}
	var latestSHA string
	for _, ev := range evs {
		if ev.Type == ledger.PactRatified {
			var payload struct {
				PactID     string `json:"pact_id"`
				PactSHA256 string `json:"pact_sha256"`
			}
			if err := json.Unmarshal(ev.Data, &payload); err != nil {
				return "", err
			}
			if payload.PactID == pactID && payload.PactSHA256 != "" {
				latestSHA = payload.PactSHA256
			}
		}
	}
	if latestSHA == "" {
		return "", fmt.Errorf("%w: case=%s pact=%s", ErrPactNotRatified, caseID, pactID)
	}
	return latestSHA, nil
}

func hasStrictExtractRunner(t pact.Task) bool {
	for _, vc := range t.VerifyCmds {
		if vc.RunnerID == "nerv-check-strict-extract" {
			return true
		}
	}
	return false
}

func combineLineage(
	hubInputs []string,
	localInputs []string,
	localProvenance map[string][]string,
	untaintedOutputs map[string]string,
) []string {
	var out []string
	out = append(out, hubInputs...)
	for _, loc := range localInputs {
		// Propagate only canonical upstream Hub URIs (`domain/name@vN`) when the local input was NOT
		// cleared by strict_extract, keeping `derived_from` strictly canonical!
		if untaintedOutputs[loc] != "" {
			continue
		}
		out = append(out, localProvenance[loc]...)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func sanitizeArtifactFilename(uri string) string {
	r := strings.NewReplacer("/", "__", "@", "_")
	return r.Replace(uri) + ".dat"
}

func (s *Service) appendHillMove(ctx context.Context, caseID string, z zone.Zone, from, to caseflow.HillState, reason string) error {
	b, _ := json.Marshal(hillMovedPayload{From: from, To: to, Reason: reason})
	_, err := s.store.AppendCase(ctx, caseID, ledger.Event{
		Type: ledger.HillMoved, CaseID: caseID, Zone: z,
		Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: b,
	})
	return err
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func parseArtifactVersion(uri string) (string, int) {
	base, verStr, ok := strings.Cut(uri, "@v")
	if !ok {
		return uri, 1
	}
	var v int
	_, _ = fmt.Sscanf(verStr, "%d", &v)
	if v <= 0 {
		v = 1
	}
	return base, v
}

func splitPublicURI(uri string) (string, int) {
	if strings.HasSuffix(uri, ".public") {
		trimmed := strings.TrimSuffix(uri, ".public")
		base, v := parseArtifactVersion(trimmed)
		return base + ".public", v
	}
	return parseArtifactVersion(uri)
}
