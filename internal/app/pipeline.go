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
	"sync"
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
	ErrEngineNotConfigured      = errors.New("execution engine ports are not configured on Service")
	ErrDecisionNotApproved      = errors.New("task depends on a decision that is unresolved or did not select required_option")
	ErrPactNotRatified          = errors.New("cannot execute Pact: no matching pact.ratified event recorded in case ledger")
	ErrRatifyDecisionRequired   = errors.New("pact requires an explicit resolved pact_ratify decision_id (not eligible for Loop 1 auto)")
	ErrInvalidExecutionState    = errors.New("cannot execute Pact: case must be in crest_review, cell_running, gate_checking, or integrating state")
	ErrRepoProviderRequired     = errors.New("task or seat specifies repo_id, which requires a multi-repo RepoCellProvider")
	ErrSameModelForbidden       = errors.New("verifier model family matches producer model family under cross-model gate policy")
	ErrTaskRetriesExhausted     = errors.New("task failed verification gate after exhausting max_retries")
	ErrIntegrationVerifyFailed  = errors.New("post-merge re-verification failed inside Integration Cell")
	ErrDeclassHashMismatch      = errors.New("declassification source or payload sha256 changed since request (TOCTOU blocked)")
	ErrPactIntegrityMismatch    = errors.New("pact sha256 does not match ratified digest in case ledger")
	ErrProtectedPathTampered    = errors.New("protected harness or hook configuration path was modified inside Work Cell")
	ErrVerifyQuorumSplitContest = errors.New("dual cross-model verifiers split 1:1; escalated contest decision card")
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
	DefaultSessionID     string            // optional session_id fallback for tasks without explicit task.SessionID
	VerifierByTask       map[string]string // task_id -> verifier delegate name (e.g. "claude")
	DefaultVerifier      string            // fallback verifier delegate name
	AllowSameModelVerify bool              // operator override for air-gapped single-model environments
	AutoRotateVerifier   bool              // auto-pick healthy cross-model verifier when DefaultVerifier conflicts
	MaxParallelCells     int               // max concurrent Work Cells per topological wave (<=1 means sequential)
	Loop1TargetMet       *bool             // optional Keep-or-Discard outcome; false triggers DiscardIntegrating
	MeasuredMetrics      map[string]any    // optional After metrics recorded in case.closed
}

// ExecuteSummary reports the verified result of a completed ExecutePact pipeline run.
type ExecuteSummary struct {
	LearningError      string            `json:"learning_error,omitempty"`
	CaseID             string            `json:"case_id"`
	ExecutionOrder     []string          `json:"execution_order"`
	ResumedTasks       []string          `json:"resumed_tasks,omitempty"`
	VerifierRotations  map[string]string `json:"verifier_rotations,omitempty"`
	MergeCommitSHA     string            `json:"merge_commit_sha,omitempty"`
	MergeCommitsByRepo map[string]string `json:"merge_commits_by_repo,omitempty"`
	Discarded          bool              `json:"discarded"`
	PublishedArtifacts []string          `json:"published_artifacts,omitempty"`
	UntaintedOutputs   map[string]string `json:"untainted_outputs,omitempty"`
}

type waveTaskOutcome struct {
	task         pact.Task
	resumed      bool
	rotatedVer   string
	verifiedNote string
	noteTainted  bool
	firstPass    bool
	minutesUsed  int
	workCell     *port.Cell
	cleanupCell  *port.Cell
	localBlobs   map[string][]byte
	localProv    map[string][]string
	untainted    map[string]string
	publishes    []port.ArtifactRecord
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
	EvidenceVerification string
	EvidenceTokenSHA256  string
}

// ProvisionSeat validates N:1 Archetype bounds, EndpointProfile Zone safety, repo/model bindings, and ToolPresets,
// appends seat.provisioned to the target Zone's global ledger, and initializes an empty RoleDossier.
func (s *Service) ProvisionSeat(ctx context.Context, seat archetype.Seat, ep zone.EndpointProfile) error {
	seat.Responsibility = strings.TrimSpace(strings.ReplaceAll(seat.Responsibility, "\r\n", "\n"))
	if seat.Folder != "" {
		if seat.Zone != zone.Secure || seat.StartDir != "" || seat.RepoID != "" {
			return errors.New("folder requires a secure seat and is exclusive with repo_id and start_dir")
		}
		folder, err := s.InspectSeatFolder(ctx, seat.Folder)
		if err != nil {
			return err
		}
		seat.Folder, seat.RepoRoot, seat.RepoID = folder.Path, folder.RepoRoot, folder.RepoID
	}
	seat.StartDir = strings.TrimSpace(seat.StartDir)
	if seat.StartDir == "." {
		seat.StartDir = ""
	}
	if seat.StartDir != "" {
		if seat.Zone != zone.Secure {
			return errors.New("start_dir requires a repository-backed secure seat")
		}
		if _, err := archetype.ResolveStartDir(s.seatRepoRootPath(seat), seat.StartDir); err != nil {
			return err
		}
		seat.StartDir = filepath.Clean(seat.StartDir)
	}
	seat.Instructions = strings.TrimSpace(seat.Instructions)
	if err := s.checkZoneAllowedByTier(seat.Zone); err != nil {
		return err
	}
	hasExplicitEndpoint := strings.TrimSpace(seat.EndpointProfile) != "" ||
		strings.TrimSpace(ep.Name) != "" ||
		strings.TrimSpace(ep.BaseURL) != "" ||
		ep.Zone != "" ||
		len(ep.AllowedDomains) > 0
	if hasExplicitEndpoint {
		if err := s.checkZoneAllowedByTier(ep.Zone); err != nil {
			return err
		}
		if !s.isEndpointAuthAvailable(ep) {
			return fmt.Errorf("%w: endpoint %q (auth_mode=%s)", ErrEndpointAuthUnavailable, ep.Name, ep.AuthMode)
		}
	}
	if seat.Zone == zone.Open && seat.Responsibility != "" && s.declass != nil {
		if scan := s.declass.Scan(seat.Responsibility); !scan.Passed {
			return fmt.Errorf("%w: open-zone seat responsibility blocked by declassification scanner (%s)",
				zone.ErrZoneWriteDownDenied, strings.Join(scan.Findings, "; "))
		}
	}
	if seat.Zone == zone.Open && seat.Instructions != "" && s.declass != nil {
		if scan := s.declass.Scan(seat.Instructions); !scan.Passed {
			return fmt.Errorf("%w: open-zone seat instructions blocked by declassification scanner (%s)",
				zone.ErrZoneWriteDownDenied, strings.Join(scan.Findings, "; "))
		}
	}
	normCaps, capErr := archetype.NormalizeCapabilities(seat.RequiredCapabilities)
	if capErr != nil {
		return capErr
	}
	seat.RequiredCapabilities = normCaps
	if spec, ok := archetype.Lookup(seat.ArchetypeID); ok && !spec.Legacy {
		if seat.ToolPresets == nil {
			seat.ToolPresets = spec.DefaultPresetsForZone(seat.Zone)
		}
		if hasExplicitEndpoint && seat.Model == "" {
			if defModel, hasModel := ep.ResolveModel(""); hasModel {
				seat.Model = defModel.Name
			}
		}
	}
	if err := archetype.ValidateSeat(seat, ep); err != nil {
		return err
	}
	if spec, ok := archetype.Lookup(seat.ArchetypeID); ok && !spec.Legacy {
		if hasExplicitEndpoint || (s.delegates != nil && s.delegates[seat.Delegate] != nil) {
			if _, err := matchRequiredCapabilities(seat.EffectiveRequiredCapabilities(), s.delegates[seat.Delegate]); err != nil {
				return err
			}
		}
	} else if len(seat.RequiredCapabilities) > 0 && s.delegates != nil && s.delegates[seat.Delegate] != nil {
		if _, err := matchRequiredCapabilities(seat.RequiredCapabilities, s.delegates[seat.Delegate]); err != nil {
			return err
		}
	}
	if err := s.validateSeatRepoID(seat.RepoID); err != nil {
		return err
	}
	if seat.DedicatedFolder {
		if seat.Zone != zone.Secure || seat.StartDir != "" || seat.RepoID != "" || s.stateRoot == "" {
			return errors.New("dedicated folder requires a secure seat with persistent state")
		}
		path := filepath.Join(s.stateRoot, "seat-folders", fmt.Sprintf("%x", sha256.Sum256([]byte(seat.SeatID))))
		if err := os.MkdirAll(path, 0700); err != nil {
			return err
		}
		abs, err := filepath.Abs(path)
		if err != nil {
			return err
		}
		f, err := s.InspectSeatFolder(ctx, abs)
		if err != nil {
			return err
		}
		seat.Folder, seat.RepoRoot, seat.RepoID = f.Path, f.RepoRoot, f.RepoID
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

// RetireSeat retires (deletes) an active Seat from its security zone's global ledger after verifying no live
// delegate run is currently executing on that Seat.
func (s *Service) RetireSeat(ctx context.Context, seatID string, seatZone zone.Zone, reason string) error {
	cleanID := strings.TrimSpace(seatID)
	if cleanID == "" {
		return errors.New("seat_id is required")
	}
	seats, err := s.ListSeats(ctx, zone.Secure)
	if err != nil {
		return err
	}
	st, exists := seats[cleanID]
	if !exists || (seatZone != "" && st.Zone != seatZone) {
		return fmt.Errorf("seat %q not found", cleanID)
	}
	if err := s.checkZoneAllowedByTier(st.Zone); err != nil {
		return err
	}
	for _, ar := range s.ListActiveRuns(zone.Secure) {
		if ar.SeatID == cleanID {
			return fmt.Errorf("현재 실행 중인 작업이 있는 담당 에이전트(%s)는 종료 후 삭제할 수 있습니다", cleanID)
		}
	}
	cleanReason := strings.TrimSpace(reason)
	if cleanReason == "" {
		cleanReason = "operator removed seat"
	}
	evBytes, err := json.Marshal(map[string]any{
		"seat_id": cleanID,
		"zone":    st.Zone,
		"reason":  cleanReason,
	})
	if err != nil {
		return err
	}
	_, err = s.store.AppendGlobal(ctx, st.Zone, ledger.Event{
		Type:  ledger.SeatRetired,
		Zone:  st.Zone,
		Actor: ledger.Actor{Kind: "manager", ID: "local"},
		Data:  evBytes,
	})
	return err
}

// ApproveDeclassification enforces review-time ledger hash pinning (CONTRACTS.md §5.2 & §10),
// verifies all URIs and digests against the DecisionItem's pinned DeclassifySpec (so a caller can
// NEVER swap PublicPayload + ExpectedPublicSHA256 after manager review!), resolves the decision,
// and idempotently resumes/completes receipt + open-Hub publication if a prior Hub write was interrupted.
func (s *Service) ApproveDeclassification(ctx context.Context, req DeclassifyApproval) error {
	if s.artifacts == nil {
		return ErrEngineNotConfigured
	}
	if err := s.checkZoneAllowedByTier(zone.Open); err != nil {
		return err
	}
	c, err := s.LoadCase(ctx, req.CaseID)
	if err != nil {
		return err
	}
	dec, hasDec := c.Decisions[req.DecisionID]
	allowedOpts := dec.ApproveOptions
	if len(allowedOpts) == 0 {
		allowedOpts = []string{"approve_declass", "approve_public"}
	}
	if !hasDec || dec.Kind != caseflow.KindDeclassify ||
		(dec.RefID != "" && req.DeclassID != "" && dec.RefID != req.DeclassID) ||
		!slices.Contains(allowedOpts, req.ApprovalOption) {
		return fmt.Errorf("%w: decision %q is not an approved declassify decision for %q",
			ErrDecisionNotApproved, req.DecisionID, req.DeclassID)
	}
	if dec.Resolved && dec.SelectedOption != req.ApprovalOption {
		return fmt.Errorf("%w: decision %q was already resolved with %q",
			ErrDecisionNotApproved, req.DecisionID, dec.SelectedOption)
	}

	// Enforce immutable binding against the DeclassifySpec pinned when the manager decision card was created!
	if spec := dec.Declassify; spec != nil {
		if req.DeclassID == "" {
			req.DeclassID = spec.DeclassID
		}
		if req.SourceArtifactURI == "" {
			req.SourceArtifactURI = spec.SourceURI
		}
		if req.TargetPublicURI == "" {
			req.TargetPublicURI = spec.TargetPublicURI
		}
		if req.PublicPayload == "" && req.ExpectedPublicSHA256 == "" {
			req.PublicPayload = spec.PublicPayload
			req.ExpectedPublicSHA256 = spec.PublicPayloadSHA256
		}
		if req.SourceArtifactURI != spec.SourceURI || req.TargetPublicURI != spec.TargetPublicURI {
			return fmt.Errorf("%w: declassify URI mismatch (got %s -> %s, approved %s -> %s)",
				ErrDeclassHashMismatch, req.SourceArtifactURI, req.TargetPublicURI, spec.SourceURI, spec.TargetPublicURI)
		}
		if spec.SourceSHA256 != "" && req.ExpectedSourceSHA256 != "" && req.ExpectedSourceSHA256 != spec.SourceSHA256 {
			return fmt.Errorf("%w: expected source sha256 %s does not match decision-pinned %s",
				ErrDeclassHashMismatch, req.ExpectedSourceSHA256, spec.SourceSHA256)
		}
		if spec.SourceSHA256 != "" && req.ExpectedSourceSHA256 == "" {
			req.ExpectedSourceSHA256 = spec.SourceSHA256
		}
		if spec.PublicPayloadSHA256 != "" && sha256Hex([]byte(req.PublicPayload)) != spec.PublicPayloadSHA256 {
			return fmt.Errorf("%w: public payload differs from manager-reviewed text pinned in decision %s",
				ErrDeclassHashMismatch, req.DecisionID)
		}
		if req.ProducerSeat == "" {
			req.ProducerSeat = spec.ProducerSeat
		}
		if req.ProducerArchetype == "" {
			req.ProducerArchetype = spec.ProducerArchetype
		}
	} else if dec.TargetSHA256 != "" && sha256Hex([]byte(req.PublicPayload)) != dec.TargetSHA256 {
		return fmt.Errorf("%w: public payload sha256 does not match decision target_sha256", ErrDeclassHashMismatch)
	}

	srcRec, found, err := s.artifacts.Lookup(ctx, zone.Secure, req.SourceArtifactURI)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("source artifact %q not found in secure hub", req.SourceArtifactURI)
	}
	if strings.TrimSpace(req.ExpectedSourceSHA256) == "" || strings.TrimSpace(srcRec.SHA256) == "" {
		return fmt.Errorf("%w: missing mandatory source_sha256 for declassification", ErrDeclassHashMismatch)
	}
	if srcRec.SHA256 != req.ExpectedSourceSHA256 {
		return fmt.Errorf("%w: source sha256 got %s, want %s", ErrDeclassHashMismatch, srcRec.SHA256, req.ExpectedSourceSHA256)
	}
	pubHash := sha256Hex([]byte(req.PublicPayload))
	if strings.TrimSpace(req.ExpectedPublicSHA256) == "" && dec.TargetSHA256 != "" {
		req.ExpectedPublicSHA256 = dec.TargetSHA256
	}
	if strings.TrimSpace(req.ExpectedPublicSHA256) == "" {
		return fmt.Errorf("%w: missing mandatory public_payload_sha256 for declassification", ErrDeclassHashMismatch)
	}
	if pubHash != req.ExpectedPublicSHA256 {
		return fmt.Errorf("%w: public payload sha256 got %s, want %s", ErrDeclassHashMismatch, pubHash, req.ExpectedPublicSHA256)
	}

	baseURI, ver := splitPublicURI(req.TargetPublicURI)
	pubLookupURI := fmt.Sprintf("%s@v%d", baseURI, ver)
	existing, exists, err := s.artifacts.Lookup(ctx, zone.Open, pubLookupURI)
	if err != nil {
		return err
	}
	if exists {
		if existing.SHA256 != pubHash || existing.SourceCaseID != req.CaseID || existing.DeclassifiedFromDeclass != req.DeclassID {
			return fmt.Errorf("public artifact %q is already occupied", pubLookupURI)
		}
		if dec.Resolved {
			return fmt.Errorf("%w: declassification decision %q was already resolved and published", ErrDecisionNotApproved, req.DecisionID)
		}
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

	if !dec.Resolved {
		if err := s.resolveDecisionRecordOnly(ctx, c, req.CaseID, req.DecisionID, req.ApprovalOption, req.EvidenceVerification, req.EvidenceTokenSHA256); err != nil {
			return err
		}
	}

	if !s.hasDeclassifiedReceipt(ctx, req.DeclassID) {
		approvedBy := strings.TrimSpace(req.ApprovedBy)
		if approvedBy == "" {
			approvedBy = "manager"
		}
		evVer := req.EvidenceVerification
		if evVer == "" {
			evVer = "self_reported_programmatic"
		}
		receiptPayload, _ := json.Marshal(map[string]any{
			"declass_id":            req.DeclassID,
			"decision_id":           req.DecisionID,
			"source_uri":            req.SourceArtifactURI,
			"source_sha256":         srcRec.SHA256,
			"target_public_uri":     req.TargetPublicURI,
			"public_payload_sha256": pubHash,
			"approved_by":           approvedBy,
			"evidence_verification": evVer,
			"evidence_token_sha256": req.EvidenceTokenSHA256,
		})
		if _, err := s.store.AppendGlobal(ctx, zone.Secure, ledger.Event{
			Type: ledger.ArtifactDeclassified, CaseID: req.CaseID, Zone: zone.Secure,
			Actor: ledger.Actor{Kind: "manager", ID: approvedBy}, Data: receiptPayload,
		}); err != nil {
			return err
		}
	}

	if existingPub, pubExists, lErr := s.artifacts.Lookup(ctx, zone.Open, pubLookupURI); lErr == nil && pubExists && existingPub.SHA256 == pubHash {
		return nil
	}
	prodSeat := req.ProducerSeat
	if prodSeat == "" {
		prodSeat = srcRec.ProducerSeat
	}
	prodArch := req.ProducerArchetype
	if prodArch == "" {
		prodArch = srcRec.ProducerArchetype
	}
	wsID := strings.TrimSpace(srcRec.WorkspaceID)
	if wsID == "" && strings.TrimSpace(req.CaseID) != "" {
		if cObj, cErr := s.LoadCase(ctx, req.CaseID); cErr == nil && cObj != nil {
			wsID = cObj.WorkspaceID
		}
	}
	pubRec := port.ArtifactRecord{
		ArtifactURI:             baseURI,
		Version:                 ver,
		SHA256:                  pubHash,
		Title:                   baseURI,
		Kind:                    "markdown_summary",
		Canonical:               true,
		ProducerSeat:            prodSeat,
		ProducerArchetype:       prodArch,
		SourceCaseID:            req.CaseID,
		WorkspaceID:             wsID,
		OriginZone:              zone.Open,
		ExternalSourced:         false,
		DeclassifiedFromDeclass: req.DeclassID,
		DerivedFrom:             []string{},
		Content:                 req.PublicPayload,
	}
	return s.artifacts.Publish(ctx, pubRec)
}

func (s *Service) hasDeclassifiedReceipt(ctx context.Context, declassID string) bool {
	if declassID == "" {
		return false
	}
	evs, err := s.store.ReadGlobal(ctx, zone.Secure, zone.Secure, 0)
	if err != nil {
		return false
	}
	for _, ev := range evs {
		if ev.Type != ledger.ArtifactDeclassified {
			continue
		}
		var rec struct {
			DeclassID string `json:"declass_id"`
		}
		if json.Unmarshal(ev.Data, &rec) == nil && rec.DeclassID == declassID {
			return true
		}
	}
	return false
}

// RatifyPact validates Loop 1 unattended eligibility when no decision_id is given;
// cross-zone, decision-gated, or non-reversible Pacts MUST call RatifyPactWithDecision with a resolved pact_ratify decision!
func (s *Service) RatifyPact(ctx context.Context, p pact.Pact, approvedBy string) (string, error) {
	if !isEligibleForLoop1Auto(p) {
		return "", fmt.Errorf("%w: pact %q has external decisions, open-zone tasks, allow_protected_paths, or non-reversible changes", ErrRatifyDecisionRequired, p.PactID)
	}
	return s.recordRatifiedPact(ctx, p, approvedBy, "auto_loop1")
}

// RequestPactRatification queues a pact_ratify DecisionItem in the Manager Decision Inbox for Loop 2 Pacts.
func (s *Service) RequestPactRatification(ctx context.Context, p pact.Pact, decisionID string) error {
	if err := s.checkZoneAllowedByTier(p.Zone); err != nil {
		return err
	}
	for _, t := range p.Tasks {
		if err := s.checkZoneAllowedByTier(t.Zone); err != nil {
			return err
		}
	}
	c, err := s.LoadCase(ctx, p.CaseID)
	if err != nil {
		return err
	}
	if c.State == caseflow.Closed || c.State == caseflow.Verified {
		return fmt.Errorf("cannot submit pact for finalized case %s (state=%s)", c.ID, c.State)
	}
	if c.Zone != p.Zone {
		return fmt.Errorf("pact zone %q does not match case %s zone %q", p.Zone, c.ID, c.Zone)
	}
	if !strings.HasPrefix(decisionID, "dec_") {
		decisionID = "dec_" + decisionID
	}
	digest, err := pact.ComputeSHA256(p)
	if err != nil {
		return err
	}
	riskTier := caseflow.DefaultRiskTier(caseflow.KindPactRatify)
	evidence := []string{fmt.Sprintf("pact_sha256: %s", digest)}
	var protTasks []string
	for _, t := range p.Tasks {
		if t.AllowProtectedPaths {
			protTasks = append(protTasks, t.TaskID)
		}
	}
	if len(protTasks) > 0 {
		riskTier = caseflow.RiskHigh
		evidence = append(evidence, fmt.Sprintf("보호 경로 쓰기 예외(allow_protected_paths) 포함 태스크: %s — 에이전트 설정/훅 파일 변경 허용 여부 확인 필수", strings.Join(protTasks, ", ")))
	}
	dec := caseflow.DecisionItem{
		DecisionID:       decisionID,
		Zone:             p.Zone,
		RefID:            p.PactID,
		TargetSHA256:     digest,
		CaseID:           p.CaseID,
		Kind:             caseflow.KindPactRatify,
		RiskTier:         riskTier,
		BlockingCase:     true,
		Headline:         fmt.Sprintf("실행 계획 %s (rev %d) 승인 요청", p.PactID, p.Revision),
		BlockingImpact:   "실행 계획 승인 전까지 격리 작업공간 실행 대기",
		TriedAndEvidence: evidence,
		Options: []caseflow.DecisionOption{
			{OptionID: "approve_pact", Label: "(권장) 실행 계획 승인", ExpectedOutcome: "격리 작업공간 실행 및 검증 시작", Risk: p.OutcomeForecast.Rollback},
			{OptionID: "reject_pact", Label: "실행 계획 반려 (범위 및 제약 재수정)", ExpectedOutcome: "원인 및 해법 조사 단계로 복귀", Risk: "실행 지연"},
		},
		ApproveOptions: []string{"approve_pact"},
		SystemActions:  []string{"defer", "abort_case"},
		Recommendation: "approve_pact",
	}
	prev := c.State
	if err := c.RequestDecision(dec); err != nil {
		return err
	}
	draftBytes, err := json.Marshal(map[string]any{
		"pact_id":        p.PactID,
		"schema_version": p.SchemaVersion,
		"revision":       p.Revision,
		"pact_sha256":    digest,
		"pact":           p,
	})
	if err != nil {
		return err
	}
	b, err := json.Marshal(dec)
	if err != nil {
		return err
	}
	evs := []ledger.Event{
		{Type: ledger.PactDrafted, CaseID: p.CaseID, Zone: p.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: draftBytes},
		{Type: ledger.DecisionRequested, CaseID: p.CaseID, Zone: p.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: b},
	}
	if c.State != prev {
		mvBytes, _ := json.Marshal(hillMovedPayload{
			From: prev, To: c.State, ResumeTarget: c.ResumeTarget, Reason: "pact ratification requested",
		})
		evs = append(evs, ledger.Event{
			Type: ledger.HillMoved, CaseID: p.CaseID, Zone: p.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: mvBytes,
		})
	}
	_, err = s.store.AppendCase(ctx, p.CaseID, evs...)
	return err
}

// RatifyPactWithDecision verifies that decisionID is a resolved pact_ratify DecisionItem in the Case ledger
// whose RefID AND TargetSHA256 match p (blocking TOCTOU Pact modifications after manager approval!)
// and whose SelectedOption is in the explicit ApproveOptions allow-list before recording pact.ratified!
func (s *Service) RatifyPactWithDecision(ctx context.Context, p pact.Pact, approvedBy, decisionID string) (string, error) {
	if !strings.HasPrefix(decisionID, "dec_") {
		return "", fmt.Errorf("%w: invalid decision_id %q", ErrRatifyDecisionRequired, decisionID)
	}
	digest, err := pact.ComputeSHA256(p)
	if err != nil {
		return "", err
	}
	c, err := s.LoadCase(ctx, p.CaseID)
	if err != nil {
		return "", err
	}
	dec, ok := c.Decisions[decisionID]
	allowed := dec.ApproveOptions
	if len(allowed) == 0 {
		allowed = []string{"approve_pact"}
	}
	if !ok || dec.Kind != caseflow.KindPactRatify || !dec.Resolved || !slices.Contains(allowed, dec.SelectedOption) {
		return "", fmt.Errorf("%w: decision %q is not an approved pact_ratify decision", ErrRatifyDecisionRequired, decisionID)
	}
	if dec.RefID != p.PactID {
		return "", fmt.Errorf("%w: decision %q approved pact %q, not %q", ErrPactIntegrityMismatch, decisionID, dec.RefID, p.PactID)
	}
	expectedDigest := dec.TargetSHA256
	if expectedDigest == "" {
		for _, evLine := range dec.TriedAndEvidence {
			if rest, ok := strings.CutPrefix(strings.TrimSpace(evLine), "pact_sha256:"); ok {
				expectedDigest = strings.TrimSpace(rest)
				break
			}
		}
	}
	if expectedDigest == "" || expectedDigest != digest {
		return "", fmt.Errorf("%w: pact modified after approval (approved sha256=%s vs input sha256=%s)", ErrPactIntegrityMismatch, expectedDigest, digest)
	}
	return s.recordRatifiedPact(ctx, p, approvedBy, decisionID)
}

// ResolvePactRatifyEligibility jointly computes whether `p` (with SHA-256 `rawDigest`) can be ratified right now
// and which approved `decision_id` (if any) must be submitted:
//   - If a resolved & approved `pact_ratify` decision matching `(p.PactID, rawDigest)` exists -> `(true, approvedID)`.
//   - Else if a resolved & rejected `pact_ratify` decision matching `(p.PactID, rawDigest)` exists -> `(false, "")`.
//   - Else if `IsEligibleForLoop1Auto(p)` -> `(true, "")` (never returning an unresolved pending decision ID!).
func ResolvePactRatifyEligibility(c *caseflow.Case, p pact.Pact, rawDigest string) (bool, string) {
	if rawDigest == "" {
		var err error
		rawDigest, err = pact.ComputeSHA256(p)
		if err != nil || rawDigest == "" {
			return false, ""
		}
	}
	var approvedID string
	explicitlyRejected := false
	if c != nil && len(c.Decisions) > 0 {
		ids := make([]string, 0, len(c.Decisions))
		for id := range c.Decisions {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		for _, id := range ids {
			dec := c.Decisions[id]
			if dec.Kind != caseflow.KindPactRatify || dec.RefID != p.PactID || !dec.Resolved {
				continue
			}
			expectedDigest := strings.TrimSpace(dec.TargetSHA256)
			if expectedDigest == "" {
				for _, evLine := range dec.TriedAndEvidence {
					if rest, ok := strings.CutPrefix(strings.TrimSpace(evLine), "pact_sha256:"); ok {
						expectedDigest = strings.TrimSpace(rest)
						break
					}
				}
			}
			if expectedDigest != "" && expectedDigest != rawDigest {
				continue
			}
			if dec.IsApprovalOption(dec.SelectedOption) {
				approvedID = id
			} else {
				explicitlyRejected = true
			}
		}
	}
	if approvedID != "" {
		return true, approvedID
	}
	if explicitlyRejected {
		return false, ""
	}
	if isEligibleForLoop1Auto(p) {
		return true, ""
	}
	return false, ""
}

// IsEligibleForLoop1Auto reports whether p qualifies for unattended Loop 1 auto-ratification
// without a separate human `pact_ratify` decision card.
func IsEligibleForLoop1Auto(p pact.Pact) bool {
	return isEligibleForLoop1Auto(p)
}

// SubmitCasePact validates `p` against allowlisted runners, provisioned seats, and transitive taint rules,
// then appends `pact.drafted` + `decision.requested` (`pact_ratify`) onto `caseID`.
func (s *Service) SubmitCasePact(ctx context.Context, caseID string, p pact.Pact, decisionID string) (string, string, error) {
	cleanCase := strings.TrimSpace(caseID)
	if cleanCase == "" {
		return "", "", errors.New("case_id is required")
	}
	if strings.TrimSpace(p.CaseID) == "" {
		p.CaseID = cleanCase
	} else if strings.TrimSpace(p.CaseID) != cleanCase {
		return "", "", fmt.Errorf("pact case_id %q does not match target case %q", p.CaseID, cleanCase)
	}
	if p.SchemaVersion == 0 {
		p.SchemaVersion = 1
	}
	if p.Revision <= 0 {
		p.Revision = 1
	}
	c, err := s.LoadCase(ctx, cleanCase)
	if err != nil {
		return "", "", err
	}
	if p.Zone == "" {
		p.Zone = c.Zone
	}
	seats, err := s.ListSeats(ctx, zone.Secure)
	if err != nil {
		return "", "", err
	}
	tainted, err := s.TransitiveTaintedArtifacts(ctx, zone.Secure)
	if err != nil {
		return "", "", err
	}
	if _, err := pact.Validate(p, s.runnerAllow, seats, tainted); err != nil {
		return "", "", err
	}
	if err := s.validatePactTaskRuntimes(p, seats); err != nil {
		return "", "", err
	}
	id := strings.TrimSpace(decisionID)
	if id == "" {
		id = "dec_ratify_" + p.PactID
	} else if !strings.HasPrefix(id, "dec_") {
		id = "dec_" + id
	}
	if err := s.RequestPactRatification(ctx, p, id); err != nil {
		return "", "", err
	}
	sum, _ := pact.ComputeSHA256(p)
	return sum, id, nil
}

// RatifyCasePact ratifies either `override` (if non-nil) or the latest drafted Pact on `caseID`,
// automatically binding the resolved `pact_ratify` decision when `decisionID` is omitted (or using Loop 1 auto when eligible).
func (s *Service) RatifyCasePact(ctx context.Context, caseID, approvedBy, decisionID string, override *pact.Pact) (string, error) {
	cleanCase := strings.TrimSpace(caseID)
	if cleanCase == "" {
		return "", errors.New("case_id is required")
	}
	var p pact.Pact
	if override != nil {
		p = *override
		if strings.TrimSpace(p.CaseID) == "" {
			p.CaseID = cleanCase
		} else if strings.TrimSpace(p.CaseID) != cleanCase {
			return "", fmt.Errorf("pact case_id %q does not match target case %q", p.CaseID, cleanCase)
		}
	} else {
		evs, err := s.store.ReadCase(ctx, cleanCase, 0)
		if err != nil {
			return "", err
		}
		var found *pact.Pact
		for _, ev := range evs {
			if ev.Type == ledger.PactDrafted || ev.Type == ledger.PactRevised {
				var pw struct {
					Pact *pact.Pact `json:"pact"`
				}
				if json.Unmarshal(ev.Data, &pw) == nil && pw.Pact != nil && len(pw.Pact.Tasks) > 0 {
					found = pw.Pact
				}
			}
		}
		if found == nil {
			return "", fmt.Errorf("no drafted pact found on case %q", cleanCase)
		}
		p = *found
	}
	if strings.TrimSpace(approvedBy) == "" {
		approvedBy = "web"
	}
	decID := strings.TrimSpace(decisionID)
	if decID == "" {
		if c, err := s.LoadCase(ctx, cleanCase); err == nil {
			digest, _ := pact.ComputeSHA256(p)
			canRatify, approvedID := ResolvePactRatifyEligibility(c, p, digest)
			if !canRatify {
				return "", fmt.Errorf("%w: pact %q requires an approved pact_ratify decision", ErrRatifyDecisionRequired, p.PactID)
			}
			decID = approvedID
		}
	}
	if decID != "" {
		return s.RatifyPactWithDecision(ctx, p, approvedBy, decID)
	}
	return s.RatifyPact(ctx, p, approvedBy)
}

func isEligibleForLoop1Auto(p pact.Pact) bool {
	if p.Zone != zone.Secure || len(p.Decisions) > 0 || len(p.PrerequisiteCases) > 0 {
		return false
	}
	if p.OutcomeForecast.Rollback != "instant_git_revert" {
		return false
	}
	if p.OutcomeForecast.Compatibility != "backward_compatible" && p.OutcomeForecast.Compatibility != "internal" {
		return false
	}
	for _, t := range p.Tasks {
		if t.Zone != zone.Secure || t.AllowProtectedPaths {
			return false
		}
	}
	return true
}

func (s *Service) recordRatifiedPact(ctx context.Context, p pact.Pact, approvedBy, decisionID string) (string, error) {
	if err := s.checkZoneAllowedByTier(p.Zone); err != nil {
		return "", err
	}
	seats, err := s.ListSeats(ctx, zone.Secure)
	if err != nil {
		return "", err
	}
	for _, t := range p.Tasks {
		if err := s.checkZoneAllowedByTier(t.Zone); err != nil {
			return "", err
		}
		if st, ok := seats[t.Seat]; ok {
			if err := s.checkZoneAllowedByTier(st.Zone); err != nil {
				return "", err
			}
		}
	}
	tainted, err := s.TransitiveTaintedArtifacts(ctx, zone.Secure)
	if err != nil {
		return "", err
	}
	if _, err := pact.Validate(p, s.runnerAllow, seats, tainted); err != nil {
		return "", err
	}
	if err := s.validatePactTaskRuntimes(p, seats); err != nil {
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
	if err := s.verifyPhaseCPrerequisites(ctx, p, c); err != nil {
		return "", err
	}
	draftBytes, _ := json.Marshal(map[string]any{
		"pact_id":        p.PactID,
		"schema_version": p.SchemaVersion,
		"revision":       p.Revision,
		"pact_sha256":    digest,
		"pact":           p,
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
	evs := []ledger.Event{
		{Type: ledger.PactDrafted, CaseID: p.CaseID, Zone: p.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: draftBytes},
	}
	if decisionID == "auto_loop1" && c != nil {
		ids := make([]string, 0, len(c.Decisions))
		for id := range c.Decisions {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		for _, id := range ids {
			dec := c.Decisions[id]
			if dec.Kind == caseflow.KindPactRatify && !dec.Resolved && dec.RefID == p.PactID && (dec.TargetSHA256 == "" || dec.TargetSHA256 == digest) {
				resBytes, _ := json.Marshal(decisionResolvedPayload{DecisionID: id, Action: "approve_pact"})
				evs = append(evs, ledger.Event{
					Type: ledger.DecisionResolved, CaseID: p.CaseID, Zone: p.Zone,
					Actor: ledger.Actor{Kind: "manager", ID: approvedBy}, Data: resBytes,
				})
			}
		}
	}
	evs = append(evs,
		ledger.Event{Type: ledger.PactRatified, CaseID: p.CaseID, Zone: p.Zone, Actor: ledger.Actor{Kind: "manager", ID: approvedBy}, Data: ratBytes},
		ledger.Event{Type: ledger.HillMoved, CaseID: p.CaseID, Zone: p.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: mvBytes},
	)
	_, err = s.store.AppendCase(ctx, p.CaseID, evs...)
	return digest, err
}

type repoIntegPlan struct {
	repoID       string
	cells        []port.Cell
	tasks        []pact.Task
	baseSHA      string
	candidateSHA string
}

type pactExecutionEnv struct {
	outerCtx              context.Context
	execCtx               context.Context
	p                     pact.Pact
	digest                string
	opts                  ExecuteOptions
	c                     *caseflow.Case
	seats                 map[string]archetype.Seat
	taintedMap            map[string]bool
	order                 []string
	taskByID              map[string]pact.Task
	verdictSchemaPath     string
	extractSchemaPath     string
	checkpoints           map[string]taskCheckpoint
	isInterruptedCtx      func(stepCtx, parentRunCtx context.Context) bool
	isPipelineInterrupted func() bool

	stateMu             *sync.Mutex
	localScratchBlobs   map[string][]byte
	localProvenance     map[string][]string // local_output path -> upstream hub URIs
	untaintedOutputs    map[string]string
	verifierRotations   map[string]string
	retriedBySeat       map[string]bool
	verifiedNotesByTask map[string]string
	taintedNotesByTask  map[string]bool
	resumedTasks        []string
	cleanupCells        []port.Cell
	secureWorkCells     []port.Cell
	secureExecTasks     []pact.Task
	pendingPublishes    []port.ArtifactRecord
	cumulativeMinutes   int
}

func (e *pactExecutionEnv) cleanupAllCells(cells port.CellProvider) {
	for _, wc := range e.cleanupCells {
		_ = cells.Cleanup(context.Background(), wc)
	}
}

// ExecutePact runs the complete Downhill pipeline across three explicit stages:
//  1. Pre-flight ratification/zone/DAG/decision validation and runtime schema staging (`validateAndPreparePactExecution`)
//  2. Wave-ordered isolated Work & Verify Cell execution (`executePactWaves` -> `runSinglePactTask`)
//  3. Coordinator Integration Cell merge/re-verification (`integrateAndVerifyPactRepos`) and canonical artifact
//     publication + 2-phase Polyrepo branch advance (`publishAndAdvancePactRepos`).
func (s *Service) ExecutePact(ctx context.Context, p pact.Pact, expectedSHA256 string, opts ExecuteOptions) (ExecuteSummary, error) {
	env, schemaDir, err := s.validateAndPreparePactExecution(ctx, p, expectedSHA256, opts)
	if err != nil {
		return ExecuteSummary{}, err
	}
	defer os.RemoveAll(schemaDir)

	pipeRunID := fmt.Sprintf("pipe_%s_%x", p.CaseID, time.Now().UTC().UnixNano())
	execCtx, finishPipelineRun := s.registerActiveRun(ctx, ActiveRunInfo{
		RunID:          pipeRunID,
		CaseID:         p.CaseID,
		TaskID:         "pact_pipeline",
		SeatID:         "coordinator",
		Delegate:       "coordinator",
		Zone:           effectiveVisibilityZone(env.c.Zone, p.Zone),
		Mode:           "pipeline",
		RequestSummary: env.c.Goal,
		RequestPrompt:  fmt.Sprintf("Pact: %s (%d tasks)\nGoal: %s", p.PactID, len(p.Tasks), env.c.Goal),
	})
	defer finishPipelineRun()
	defer env.cleanupAllCells(s.cells)

	env.execCtx = execCtx
	env.isInterruptedCtx = func(stepCtx, parentRunCtx context.Context) bool {
		if ctx.Err() != nil {
			return false
		}
		if errors.Is(execCtx.Err(), context.Canceled) {
			return true
		}
		return stepCtx != nil && errors.Is(stepCtx.Err(), context.Canceled) && parentRunCtx.Err() == nil
	}
	env.isPipelineInterrupted = func() bool {
		return env.isInterruptedCtx(nil, execCtx)
	}

	if env.c.State != caseflow.CellRunning {
		if err := s.appendHillMove(execCtx, p.CaseID, p.Zone, env.c.State, caseflow.CellRunning, "starting downhill execution"); err != nil {
			if env.isPipelineInterrupted() {
				return ExecuteSummary{}, ErrManagerInterrupted
			}
			return ExecuteSummary{}, err
		}
	}
	env.checkpoints = s.loadTaskCheckpoints(execCtx, env.c, env.digest)

	if err := s.executePactWaves(env); err != nil {
		return ExecuteSummary{}, err
	}
	repoOrder, byRepo, discardedSum, discarded, err := s.integrateAndVerifyPactRepos(env)
	if err != nil {
		return ExecuteSummary{}, err
	}
	if discarded {
		return discardedSum, nil
	}
	return s.publishAndAdvancePactRepos(env, repoOrder, byRepo)
}

func (s *Service) validateAndPreparePactExecution(ctx context.Context, p pact.Pact, expectedSHA256 string, opts ExecuteOptions) (*pactExecutionEnv, string, error) {
	if s.cells == nil || s.runners == nil || s.artifacts == nil || len(s.delegates) == 0 {
		return nil, "", ErrEngineNotConfigured
	}
	if opts.TargetBranch == "" {
		opts.TargetBranch = "main"
	}

	// SECURITY INVARIANT (Critical #2): always verify p's digest against the persisted pact.ratified event in the Case ledger!
	ledgerSHA, err := s.loadRatifiedPactDigest(ctx, p.CaseID, p.PactID)
	if err != nil {
		return nil, "", err
	}
	digest, err := pact.ComputeSHA256(p)
	if err != nil {
		return nil, "", err
	}
	if digest != ledgerSHA || (expectedSHA256 != "" && digest != expectedSHA256) {
		return nil, "", fmt.Errorf("%w: computed %s vs ledger %s", ErrPactIntegrityMismatch, digest, ledgerSHA)
	}

	c, err := s.LoadCase(ctx, p.CaseID)
	if err != nil {
		return nil, "", err
	}
	if err := s.checkZoneAllowedByTier(p.Zone); err != nil {
		return nil, "", err
	}
	if err := s.checkZoneAllowedByTier(c.Zone); err != nil {
		return nil, "", err
	}
	if err := s.verifyPhaseCPrerequisites(ctx, p, c); err != nil {
		return nil, "", err
	}
	switch c.State {
	case caseflow.CrestReview, caseflow.CellRunning, caseflow.GateChecking, caseflow.Integrating:
	default:
		return nil, "", fmt.Errorf("%w: current state is %s", ErrInvalidExecutionState, c.State)
	}

	seats, err := s.ListSeats(ctx, zone.Secure)
	if err != nil {
		return nil, "", err
	}
	for _, t := range p.Tasks {
		if err := s.checkZoneAllowedByTier(t.Zone); err != nil {
			return nil, "", fmt.Errorf("task %q: %w", t.TaskID, err)
		}
		if st, ok := seats[t.Seat]; ok {
			if err := s.checkZoneAllowedByTier(st.Zone); err != nil {
				return nil, "", fmt.Errorf("seat %q: %w", t.Seat, err)
			}
		}
	}
	taintedMap, err := s.TransitiveTaintedArtifacts(ctx, zone.Secure)
	if err != nil {
		return nil, "", err
	}
	order, err := pact.Validate(p, s.runnerAllow, seats, taintedMap)
	if err != nil {
		return nil, "", err
	}
	if err := s.validatePactTaskRuntimes(p, seats); err != nil {
		return nil, "", err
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
					return nil, "", fmt.Errorf("%w: task %q requires decision %s=%q (got %q)",
						ErrDecisionNotApproved, t.TaskID, decID, dn.RequiredOption, gotOpt)
				}
			}
		}
	}

	// Prepare temporary read-only JSON schema files inside isolated nerv-runtime-<uid> vault outside Cells
	// so Execute runs cannot read or tamper with verification schemas!
	rtRoot := filepath.Join(os.TempDir(), fmt.Sprintf("nerv-runtime-%d", os.Getuid()))
	if err := os.MkdirAll(rtRoot, 0o700); err != nil {
		return nil, "", err
	}
	schemaDir, err := os.MkdirTemp(rtRoot, "schemas-*")
	if err != nil {
		return nil, "", err
	}
	verdictSchemaPath := filepath.Join(schemaDir, "verdict.schema.json")
	extractSchemaPath := filepath.Join(schemaDir, "extract.schema.json")
	if err := os.WriteFile(verdictSchemaPath, []byte(verdictJSONSchema), 0o600); err != nil {
		_ = os.RemoveAll(schemaDir)
		return nil, "", err
	}
	if err := os.WriteFile(extractSchemaPath, []byte(defaultConsultExtractSchema), 0o600); err != nil {
		_ = os.RemoveAll(schemaDir)
		return nil, "", err
	}

	env := &pactExecutionEnv{
		outerCtx:            ctx,
		p:                   p,
		digest:              digest,
		opts:                opts,
		c:                   c,
		seats:               seats,
		taintedMap:          taintedMap,
		order:               order,
		taskByID:            taskByID,
		verdictSchemaPath:   verdictSchemaPath,
		extractSchemaPath:   extractSchemaPath,
		stateMu:             &sync.Mutex{},
		localScratchBlobs:   make(map[string][]byte),
		localProvenance:     make(map[string][]string),
		untaintedOutputs:    make(map[string]string),
		verifierRotations:   make(map[string]string),
		retriedBySeat:       make(map[string]bool),
		verifiedNotesByTask: make(map[string]string),
		taintedNotesByTask:  make(map[string]bool),
		cumulativeMinutes:   c.Appetite.SpentMinutes,
	}
	return env, schemaDir, nil
}

func (s *Service) runSinglePactTask(env *pactExecutionEnv, runCtx context.Context, task pact.Task) (waveTaskOutcome, error) {
	p := env.p
	c := env.c
	opts := env.opts
	digest := env.digest
	seats := env.seats
	taintedMap := env.taintedMap
	checkpoints := env.checkpoints
	verdictSchemaPath := env.verdictSchemaPath
	extractSchemaPath := env.extractSchemaPath
	isInterruptedCtx := env.isInterruptedCtx
	stateMu := env.stateMu
	localScratchBlobs := env.localScratchBlobs
	localProvenance := env.localProvenance
	untaintedOutputs := env.untaintedOutputs

	seat := seats[task.Seat]
	repoID := effectiveTaskRepoID(task, seat)
	if err := s.validateManagedFolderRepo(seat, repoID); err != nil {
		return waveTaskOutcome{}, err
	}

	// 0. Idempotent Checkpoint Resume: if this exact (pact_sha256, task_id) already passed its Gate
	//    in an earlier interrupted run (or had a verify_quorum=2 split verdict explicitly accepted via
	//    `accept_task_output`), restore its outputs/commit SHA without re-running the Delegate!
	if ckpt, ok := checkpoints[task.TaskID]; ok {
		if !ckpt.AlreadyPassedInLedger && ckpt.ContestDecisionID != "" {
			if err := s.appendHillMove(runCtx, p.CaseID, p.Zone, caseflow.CellRunning, caseflow.GateChecking, "contest accepted "+task.TaskID); err != nil {
				return waveTaskOutcome{}, err
			}
			accPayload := map[string]any{
				"receipt_id":            fmt.Sprintf("gate_%s_%s_contest_%x", p.CaseID, task.TaskID, time.Now().UTC().UnixNano()),
				"pact_sha256":           digest,
				"scope":                 "task",
				"task_id":               task.TaskID,
				"repo_id":               ckpt.RepoID,
				"base_sha":              ckpt.BaseSHA,
				"head_sha":              ckpt.HeadSHA,
				"untainted_via":         ckpt.UntaintedVia,
				"passed":                true,
				"reason":                "contest_accepted",
				"contest_decision_id":   ckpt.ContestDecisionID,
				"runner_results":        ckpt.RunnerResults,
				"producer_delegate":     ckpt.ProducerDelegate,
				"producer_model_family": ckpt.ProducerModelFamily,
				"verifier_delegate":     ckpt.VerifierDelegate,
				"verifier_model_family": ckpt.VerifierModelFamily,
				"local_outputs":         ckpt.LocalOutputs,
				"local_provenance":      ckpt.LocalProvenance,
				"pending_publishes":     ckpt.PendingPublishes,
			}
			accBytes, _ := json.Marshal(accPayload)
			if _, err := s.store.AppendCase(runCtx, p.CaseID, ledger.Event{
				Type: ledger.GateEvaluated, CaseID: p.CaseID, Zone: p.Zone,
				Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: accBytes,
			}); err != nil {
				return waveTaskOutcome{}, err
			}
		}
		out := waveTaskOutcome{
			task:       task,
			resumed:    true,
			localBlobs: ckpt.LocalOutputs,
			localProv:  ckpt.LocalProvenance,
			untainted:  make(map[string]string),
			publishes:  ckpt.PendingPublishes,
		}
		if ckpt.UntaintedVia != "" {
			for _, locOut := range task.LocalOutputs {
				out.untainted[locOut] = ckpt.UntaintedVia
			}
		}
		if task.Mode == pact.ModeCellExecute && task.Zone == zone.Secure && ckpt.HeadSHA != "" {
			restoredCell := port.Cell{
				ID:         "resumed-" + task.TaskID,
				Kind:       port.CellWork,
				Zone:       zone.Secure,
				RepoID:     ckpt.RepoID,
				BaseSHA:    ckpt.BaseSHA,
				HeadSHA:    ckpt.HeadSHA,
				RepoBacked: true,
			}
			out.workCell = &restoredCell
		}
		return out, nil
	}

	// Resolve active producer delegate (including Seat hot-swap or failover decision).
	activeDelegateName := task.Delegate
	if seat.Delegate != "" && seat.Delegate != task.Delegate {
		activeDelegateName = seat.Delegate
	}
	if failDec, hasFailDec := c.Decisions[fmt.Sprintf("dec_failover_%s_%s", p.CaseID, task.TaskID)]; hasFailDec && failDec.Resolved {
		if newDel, ok := strings.CutPrefix(failDec.SelectedOption, "failover_"); ok && newDel != "" {
			activeDelegateName = newDel
		}
	}
	prodDel, ok := s.delegates[activeDelegateName]
	if !ok {
		return waveTaskOutcome{}, fmt.Errorf("delegate %q is not registered", activeDelegateName)
	}
	if err := s.validateTaskDelegateForSeat(task, seat, activeDelegateName); err != nil {
		return waveTaskOutcome{}, err
	}

	explicitVer := opts.VerifierByTask[task.TaskID]
	if verFailDec, hasVerFail := c.Decisions[fmt.Sprintf("dec_verifier_failover_%s_%s", p.CaseID, task.TaskID)]; hasVerFail && verFailDec.Resolved {
		if newVer, ok := strings.CutPrefix(verFailDec.SelectedOption, "failover_"); ok && newVer != "" {
			explicitVer = newVer
		}
	}
	verName := explicitVer
	if verName == "" {
		verName = opts.DefaultVerifier
	}
	verDel, ok := s.delegates[verName]
	if !ok {
		return waveTaskOutcome{}, fmt.Errorf("verifier delegate %q is not registered", verName)
	}

	// Cross-Model Gate with automatic Verifier Rotation when failover or AutoRotateVerifier caused a collision!
	var rotatedVerifier string
	sameModel := prodDel.ModelFamily() == verDel.ModelFamily()
	if sameModel && !opts.AllowSameModelVerify {
		canAutoRotate := explicitVer == "" && (activeDelegateName != task.Delegate || opts.AutoRotateVerifier)
		if canAutoRotate {
			if alt, found := s.pickCrossModelVerifier(runCtx, task.Zone, prodDel.ModelFamily()); found {
				verDel = alt
				sameModel = false
				rotatedVerifier = alt.Name()
			}
		}
		if sameModel {
			return waveTaskOutcome{}, fmt.Errorf("%w: producer=%s(%s) verifier=%s(%s)",
				ErrSameModelForbidden, prodDel.Name(), prodDel.ModelFamily(), verDel.Name(), verDel.ModelFamily())
		}
	}

	// Audit cross-zone (open -> secure) artifact reads in the secure global ledger (CONTRACTS.md §1.1)
	// and track whether any task input carries open-origin or tainted prose so Verifier summaries never launder taint into secure Dossiers!
	taskSawExternalInput := task.Zone == zone.Open
	for _, inURI := range task.HubInputs {
		if taintedMap[inURI] {
			taskSawExternalInput = true
		}
		if rec, found, lErr := s.artifacts.Lookup(runCtx, task.Zone, inURI); lErr != nil {
			return waveTaskOutcome{}, lErr
		} else if found {
			if rec.OriginZone == zone.Open || rec.ExternalSourced {
				taskSawExternalInput = true
			}
			if rec.OriginZone == zone.Open && task.Zone == zone.Secure {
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
				if _, err := s.store.AppendGlobal(runCtx, zone.Secure, ledger.Event{
					Type: ledger.ArtifactRead, CaseID: p.CaseID, Zone: zone.Secure,
					Actor: ledger.Actor{Kind: "seat", ID: task.Seat}, Data: readBytes,
				}); err != nil {
					return waveTaskOutcome{}, err
				}
			}
		}
	}

	rawSessionID := strings.TrimSpace(task.SessionID)
	if rawSessionID == "" {
		rawSessionID = strings.TrimSpace(opts.DefaultSessionID)
	}
	effectiveSessionID, sErr := s.caseRunSession(runCtx, rawSessionID, c, seat)
	if sErr != nil {
		return waveTaskOutcome{}, sErr
	}
	task.SessionID = effectiveSessionID

	baseSessionCtx := s.BuildSeatSessionContext(seat.Zone, seat.SeatID, effectiveSessionID)
	combineRecall := func(steerPrompt string) string {
		var parts []string
		if inst := strings.TrimSpace(seat.Instructions); inst != "" {
			parts = append(parts, inst)
		}
		if sp := strings.TrimSpace(steerPrompt); sp != "" {
			parts = append(parts, sp)
		}
		if sc := strings.TrimSpace(baseSessionCtx); sc != "" {
			parts = append(parts, sc)
		}
		return strings.Join(parts, "\n\n")
	}

	maxAttempts := task.Budget.MaxRetries + 1
	if maxAttempts < 1 {
		maxAttempts = 1
	}

	if task.FanOut > 1 {
		return s.runCompetitiveFanOutTask(
			runCtx, isInterruptedCtx, p, digest, task, seat, repoID, prodDel, verDel, opts,
			verdictSchemaPath, extractSchemaPath, combineRecall(""), taintedMap,
			stateMu, localScratchBlobs, localProvenance, untaintedOutputs, taskSawExternalInput,
		)
	}

	// Pre-flight check: short-circuit immediately if assigned delegate is already offline/exhausted.
	if existingFleet, fErr := s.ListDelegateStatuses(runCtx, task.Zone); fErr == nil {
		for _, ds := range existingFleet {
			if ds.Delegate == activeDelegateName && ds.Zone == task.Zone && !ds.State.CanAcceptNewWork() && ds.State != telemetry.StateRateLimited {
				tCopy := task
				tCopy.Delegate = activeDelegateName
				return waveTaskOutcome{}, s.escalateDelegateFailover(runCtx, p, tCopy, seat.EndpointProfile, seat.Model, prodDel.ModelFamily(), telemetry.FailureClassification{
					State:                 ds.State,
					RetryableSameDelegate: false,
					RecoveryHint:          ds.RecoveryHint,
				}, ds.LastError)
			}
		}
	}

	for attempt := 1; attempt <= maxAttempts; attempt++ {
		workCell, err := s.createTaskWorkCell(runCtx, repoID, p.CaseID, task.TaskID, task.Zone, opts.TargetBranch)
		if err != nil {
			return waveTaskOutcome{}, err
		}

		var stagedInputSummary []string
		for _, inURI := range task.HubInputs {
			content, rec, rErr := s.artifacts.ReadContent(runCtx, task.Zone, inURI)
			if rErr != nil {
				_ = s.cells.Cleanup(runCtx, workCell)
				return waveTaskOutcome{}, rErr
			}
			inRel := filepath.Join("scratch", "hub_inputs", sanitizeArtifactFilename(inURI))
			inFull := filepath.Join(workCell.Path, inRel)
			if err := os.MkdirAll(filepath.Dir(inFull), 0o700); err != nil {
				_ = s.cells.Cleanup(runCtx, workCell)
				return waveTaskOutcome{}, err
			}
			if len(content) == 0 {
				metaBytes, _ := json.Marshal(rec)
				content = metaBytes
			}
			if err := os.WriteFile(inFull, content, 0o600); err != nil {
				_ = s.cells.Cleanup(runCtx, workCell)
				return waveTaskOutcome{}, err
			}
			stagedInputSummary = append(stagedInputSummary, fmt.Sprintf("%s -> %s", inURI, filepath.ToSlash(inRel)))
		}

		stateMu.Lock()
		for _, locIn := range append(slices.Clone(task.LocalInputs), task.ImageInputs...) {
			if untaintedOutputs[locIn] == "" && len(localProvenance[locIn]) > 0 {
				for _, upURI := range localProvenance[locIn] {
					if taintedMap[upURI] {
						taskSawExternalInput = true
					}
				}
			}
			if data, ok := localScratchBlobs[locIn]; ok {
				dst := filepath.Join(workCell.Path, filepath.FromSlash(locIn))
				if mkErr := os.MkdirAll(filepath.Dir(dst), 0o700); mkErr != nil {
					stateMu.Unlock()
					_ = s.cells.Cleanup(runCtx, workCell)
					return waveTaskOutcome{}, mkErr
				}
				if wrErr := os.WriteFile(dst, data, 0o600); wrErr != nil {
					stateMu.Unlock()
					_ = s.cells.Cleanup(runCtx, workCell)
					return waveTaskOutcome{}, wrErr
				}
				stagedInputSummary = append(stagedInputSummary, locIn)
			}
		}
		stateMu.Unlock()

		protectedBefore := snapshotProtectedCellPaths(workCell.Path)
		if !task.AllowProtectedPaths && hasProtectedSnapshotError(protectedBefore) {
			_ = s.cells.Cleanup(runCtx, workCell)
			return waveTaskOutcome{}, fmt.Errorf("%w: failed to snapshot protected cell paths before task %s", ErrProtectedPathTampered, task.TaskID)
		}

		var runID string
		var runOut port.RunOutput
		modeLabel := "execute"
		if task.Mode == pact.ModeConsultExtractOnly {
			modeLabel = "consult_extract"
		}
		reqSummary := strings.TrimSpace(task.Handoff.AnswerAs)
		if reqSummary == "" {
			reqSummary = task.TaskID
		}
		ownedRunIDs := make(map[string]struct{})
		defer s.releaseSteeringLoopRuns(ownedRunIDs)
		for nudgeTurn := 0; ; nudgeTurn++ {
			runID = fmt.Sprintf("%s-%s-try%d", p.CaseID, task.TaskID, attempt)
			if nudgeTurn > 0 {
				runID = fmt.Sprintf("%s-%s-try%d-n%d", p.CaseID, task.TaskID, attempt, nudgeTurn)
			}
			ownedRunIDs[runID] = struct{}{}
			s.registerSteeringLoopRun(runID)
			claimedSteer, _ := s.claimPendingCaseSteering(p.CaseID, seat.Zone, seat.SeatID, effectiveSessionID, runID, ownedRunIDs)
			turnRecallPrompt := combineRecall(claimedSteer)
			var reqPromptLines []string
			reqPromptLines = append(reqPromptLines, fmt.Sprintf("Task: %s (seat=%s, mode=%s)", task.TaskID, task.Seat, task.Mode))
			if task.Handoff.AnswerAs != "" {
				reqPromptLines = append(reqPromptLines, "AnswerAs: "+task.Handoff.AnswerAs)
			}
			if task.Handoff.SoThat != "" {
				reqPromptLines = append(reqPromptLines, "SoThat: "+task.Handoff.SoThat)
			}
			if len(task.NonGoals) > 0 {
				reqPromptLines = append(reqPromptLines, "NonGoals: "+strings.Join(task.NonGoals, "; "))
			}
			if len(stagedInputSummary) > 0 {
				reqPromptLines = append(reqPromptLines, "Inputs: "+strings.Join(stagedInputSummary, ", "))
			}
			if strings.TrimSpace(turnRecallPrompt) != "" {
				reqPromptLines = append(reqPromptLines, strings.TrimSpace(turnRecallPrompt))
			}
			reqPromptText := strings.Join(reqPromptLines, "\n")

			attemptCtx, finishAttemptRun := s.registerActiveRun(runCtx, ActiveRunInfo{
				RunID:          runID,
				CaseID:         p.CaseID,
				TaskID:         task.TaskID,
				SeatID:         seat.SeatID,
				SessionID:      effectiveSessionID,
				Delegate:       activeDelegateName,
				Zone:           effectiveVisibilityZone(p.Zone, task.Zone),
				Mode:           modeLabel,
				RequestSummary: reqSummary,
				RequestPrompt:  reqPromptText,
			})
			var turnOut port.RunOutput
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
				if turnRecallPrompt != "" {
					prompt += "\n\n" + turnRecallPrompt
				}
				seatEP, epErr := s.resolveSeatEndpoint(task.Zone, seat.EndpointProfile)
				if epErr != nil {
					finishAttemptRun()
					_ = s.cells.Cleanup(runCtx, workCell)
					return waveTaskOutcome{}, epErr
				}
				turnOut, err = prodDel.Consult(attemptCtx, port.ConsultRequest{
					StartDir:   seat.StartDir,
					RunID:      runID,
					SeatID:     seat.SeatID,
					SessionID:  effectiveSessionID,
					Workdir:    workCell.Path,
					Zone:       task.Zone,
					Prompt:     prompt,
					ImagePaths: slices.Clone(task.ImageInputs),
					JSONSchema: consultSchema,
					Endpoint:   seatEP,
					Model:      seat.Model,
					OnOutput:   func(chunk string) { s.UpdateActiveRunOutput(runID, chunk) },
					OnQuestion: s.nativeCaseQuestion(&caseflow.Case{ID: p.CaseID, Zone: task.Zone}, seat.SeatID, effectiveSessionID, task.TaskID, runID),
				})
				if err == nil && len(task.LocalOutputs) > 0 {
					outFile := filepath.Join(workCell.Path, filepath.FromSlash(task.LocalOutputs[0]))
					if mkErr := os.MkdirAll(filepath.Dir(outFile), 0o700); mkErr != nil {
						err = mkErr
					} else {
						err = os.WriteFile(outFile, []byte(turnOut.Text), 0o600)
					}
				}
			} else {
				var proj *pact.ProjectedTaskSpec
				if task.Zone == zone.Open {
					pr, prErr := pact.ProjectForOpenTask(p, task.TaskID)
					if prErr != nil {
						finishAttemptRun()
						_ = s.cells.Cleanup(runCtx, workCell)
						return waveTaskOutcome{}, prErr
					}
					proj = &pr
				}
				seatEP, epErr := s.resolveSeatEndpoint(task.Zone, seat.EndpointProfile)
				if epErr != nil {
					finishAttemptRun()
					_ = s.cells.Cleanup(runCtx, workCell)
					return waveTaskOutcome{}, epErr
				}
				turnOut, err = prodDel.Execute(attemptCtx, port.ExecuteRequest{
					StartDir:      seat.StartDir,
					RunID:         runID,
					CellPath:      workCell.Path,
					Zone:          task.Zone,
					Task:          task,
					ImagePaths:    slices.Clone(task.ImageInputs),
					ProjectedSpec: proj,
					RecallContext: turnRecallPrompt,
					Endpoint:      seatEP,
					Model:         seat.Model,
					OnOutput:      func(chunk string) { s.UpdateActiveRunOutput(runID, chunk) },
					OnQuestion:    s.nativeCaseQuestion(&caseflow.Case{ID: p.CaseID, Zone: task.Zone}, seat.SeatID, effectiveSessionID, task.TaskID, runID),
				})
			}
			wasManagerInterrupt := isInterruptedCtx(attemptCtx, runCtx)
			liveAttemptTail := s.ActiveRunOutputSnapshot(runID)

			turnStatus := "completed"
			turnExcerpt := strings.TrimSpace(turnOut.Text)
			if turnExcerpt == "" {
				turnExcerpt = strings.TrimSpace(liveAttemptTail)
			}
			if wasManagerInterrupt || errors.Is(err, ErrManagerInterrupted) {
				turnStatus = "interrupted"
			} else if err != nil {
				turnStatus = "failed"
				if turnExcerpt == "" {
					turnExcerpt = err.Error()
				}
			}
			_ = s.RecordCaseAgentOutput(p.Zone, CaseAgentOutputEntry{
				RunID:          runID,
				CaseID:         p.CaseID,
				TaskID:         task.TaskID,
				SeatID:         seat.SeatID,
				SessionID:      effectiveSessionID,
				Delegate:       activeDelegateName,
				Zone:           task.Zone,
				Mode:           modeLabel,
				Status:         turnStatus,
				RequestSummary: reqSummary,
				RequestPrompt:  reqPromptText,
				Excerpt:        turnExcerpt,
				TokensUsed:     turnOut.TokensUsed,
				DurationMS:     turnOut.DurationMS,
			})
			if err == nil && !wasManagerInterrupt {
				s.markCaseSteeringApplied(p.CaseID, seat.Zone, runID)
			}
			finishAttemptRun()

			runOut.Text = turnOut.Text
			runOut.ModelFamily = turnOut.ModelFamily
			runOut.NeedsUserInput = turnOut.NeedsUserInput
			runOut.QuestionText = turnOut.QuestionText
			runOut.TokensUsed += turnOut.TokensUsed
			runOut.DurationMS += turnOut.DurationMS
			if turnOut.CacheUsage != nil {
				runOut.CacheUsage = turnOut.CacheUsage
			}

			if wasManagerInterrupt || errors.Is(err, ErrManagerInterrupted) {
				_ = s.cells.Cleanup(context.Background(), workCell)
				return waveTaskOutcome{}, ErrManagerInterrupted
			}
			if err != nil {
				_ = s.cells.Cleanup(runCtx, workCell)
				if runCtx.Err() != nil {
					return waveTaskOutcome{}, runCtx.Err()
				}
				cls := telemetry.ClassifyDelegateError(err.Error())
				if !cls.RetryableSameDelegate {
					tCopy := task
					tCopy.Delegate = activeDelegateName
					return waveTaskOutcome{}, s.escalateDelegateFailover(runCtx, p, tCopy, seat.EndpointProfile, seat.Model, prodDel.ModelFamily(), cls, err.Error())
				}
				return waveTaskOutcome{}, err
			}
			// Consume any nudge that arrived during this Pact producer turn in the same
			// work cell and session before committing and running verification gates.
			if !runOut.NeedsUserInput && nudgeTurn < maxFollowUpNudgeTurns && s.hasPendingCaseSteering(p.CaseID, seat.Zone, seat.SeatID, effectiveSessionID, ownedRunIDs) {
				continue
			}
			break
		}
		s.releaseSteeringLoopRuns(ownedRunIDs)

		if !task.AllowProtectedPaths {
			if tampered := diffProtectedCellPaths(workCell.Path, protectedBefore); len(tampered) > 0 {
				_ = s.cells.Cleanup(runCtx, workCell)
				gateData, _ := json.Marshal(map[string]any{
					"receipt_id":        fmt.Sprintf("gate_tamper_%s_%s_%x", p.CaseID, task.TaskID, time.Now().UTC().UnixNano()),
					"scope":             "task",
					"task_id":           task.TaskID,
					"passed":            false,
					"reason":            "protected_path_tampered",
					"tampered_paths":    tampered,
					"producer_delegate": prodDel.Name(),
				})
				_, _ = s.store.AppendCase(runCtx, p.CaseID, ledger.Event{
					Type: ledger.GateEvaluated, CaseID: p.CaseID, Zone: p.Zone,
					Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: gateData,
				})
				return waveTaskOutcome{}, fmt.Errorf("%w: task %s modified %s", ErrProtectedPathTampered, task.TaskID, strings.Join(tampered, ", "))
			}
		}

		if task.Mode == pact.ModeCellExecute && workCell.RepoBacked {
			_ = os.RemoveAll(filepath.Join(workCell.Path, "scratch"))
			workCell, _, err = s.cells.CommitWorkCell(runCtx, workCell, fmt.Sprintf("nerv(%s): %s", p.CaseID, task.TaskID))
			if err != nil {
				_ = s.cells.Cleanup(runCtx, workCell)
				return waveTaskOutcome{}, err
			}
		}

		if err := s.appendHillMove(runCtx, p.CaseID, p.Zone, caseflow.CellRunning, caseflow.GateChecking, "verifying "+task.TaskID); err != nil {
			_ = s.cells.Cleanup(runCtx, workCell)
			return waveTaskOutcome{}, err
		}

		verifyCell, err := s.cells.CreateVerifyCell(runCtx, workCell)
		if err != nil {
			_ = s.cells.Cleanup(runCtx, workCell)
			return waveTaskOutcome{}, err
		}

		runnerRes, runCheckErr := s.runners.RunTaskChecks(runCtx, verifyCell.Path, task)
		if isInterruptedCtx(nil, runCtx) {
			_ = s.cells.Cleanup(context.Background(), verifyCell)
			_ = s.cells.Cleanup(context.Background(), workCell)
			return waveTaskOutcome{}, ErrManagerInterrupted
		}
		if runCtx.Err() != nil {
			_ = s.cells.Cleanup(context.Background(), verifyCell)
			_ = s.cells.Cleanup(context.Background(), workCell)
			return waveTaskOutcome{}, runCtx.Err()
		}
		allRunnersPassed := runCheckErr == nil && len(runnerRes) == len(task.VerifyCmds)
		var passedNames []string
		for _, rr := range runnerRes {
			if !rr.Passed {
				allRunnersPassed = false
			} else {
				passedNames = append(passedNames, rr.RunnerID)
			}
		}

		var verOut, verOut2 port.RunOutput
		var verDel2 port.DelegateAdapter
		var ver1Passed, ver2Passed bool
		var verFailureReason string
		verifierPassed := false
		isQuorumSplit := false
		if allRunnersPassed {
			verEP := s.defaultZoneEndpoint(task.Zone)
			verRunID := runID + "-verify"
			verPrompt := fmt.Sprintf("Verify task %s output and runner logs", task.TaskID)
			verReqSummary := fmt.Sprintf("검증 관문 심사 (%s)", task.TaskID)
			verCtx, finishVerRun := s.registerActiveRun(runCtx, ActiveRunInfo{
				RunID:          verRunID,
				CaseID:         p.CaseID,
				TaskID:         task.TaskID,
				SeatID:         seat.SeatID,
				Delegate:       verDel.Name(),
				Zone:           effectiveVisibilityZone(p.Zone, task.Zone),
				Mode:           "verify",
				RequestSummary: verReqSummary,
				RequestPrompt:  verPrompt,
			})
			verOut, err = verDel.Verify(verCtx, port.VerifyRequest{
				RunID:          verRunID,
				VerifyCellPath: verifyCell.Path,
				Zone:           task.Zone,
				SchemaPath:     verdictSchemaPath,
				Prompt:         verPrompt,
				Endpoint:       verEP,
				OnOutput:       func(chunk string) { s.UpdateActiveRunOutput(verRunID, chunk) },
			})
			verInterrupted := isInterruptedCtx(verCtx, runCtx)
			s.recordVerifierTurnOutput(p.Zone, p.CaseID, task.TaskID, seat.SeatID, verDel.Name(), task.Zone, verRunID, verReqSummary, verPrompt, verOut, err, verInterrupted)
			finishVerRun()
			if verInterrupted || errors.Is(err, ErrManagerInterrupted) {
				_ = s.cells.Cleanup(context.Background(), verifyCell)
				_ = s.cells.Cleanup(context.Background(), workCell)
				return waveTaskOutcome{}, ErrManagerInterrupted
			}
			if runCtx.Err() != nil {
				_ = s.cells.Cleanup(context.Background(), verifyCell)
				_ = s.cells.Cleanup(context.Background(), workCell)
				return waveTaskOutcome{}, runCtx.Err()
			}
			ver1Valid := err == nil && verOut.Verdict != nil
			ver1Passed = ver1Valid && verOut.Verdict.Passed
			if err != nil {
				if cls := telemetry.ClassifyDelegateError(err.Error()); !cls.RetryableSameDelegate {
					_ = s.cells.Cleanup(context.Background(), verifyCell)
					_ = s.cells.Cleanup(context.Background(), workCell)
					return waveTaskOutcome{}, s.escalateVerifierFailover(
						runCtx, p, task, 1, verDel.Name(), verDel.ModelFamily(), prodDel.ModelFamily(),
						opts.AllowSameModelVerify, []string{prodDel.Name()}, cls, err.Error(),
					)
				}
				verFailureReason = "verifier_error"
			} else if !ver1Valid {
				verFailureReason = "verifier_missing_verdict"
			}
			if task.VerifyQuorum == 2 {
				var err2 error
				if ver2FailDec, hasV2Fail := c.Decisions[fmt.Sprintf("dec_verifier2_failover_%s_%s", p.CaseID, task.TaskID)]; hasV2Fail && ver2FailDec.Resolved {
					if newVer2, ok := strings.CutPrefix(ver2FailDec.SelectedOption, "failover_"); ok && newVer2 != "" {
						cand2, ok2 := s.delegates[newVer2]
						if !ok2 {
							err2 = fmt.Errorf("second verifier delegate %q is not registered", newVer2)
						} else if cand2.Name() == verDel.Name() || (!opts.AllowSameModelVerify && cand2.ModelFamily() == prodDel.ModelFamily()) {
							err2 = fmt.Errorf("%w: second verifier=%s(%s) conflicts with producer=%s(%s) or first verifier=%s",
								ErrSameModelForbidden, cand2.Name(), cand2.ModelFamily(), prodDel.Name(), prodDel.ModelFamily(), verDel.Name())
						} else {
							verDel2 = cand2
						}
					}
				}
				if verDel2 == nil && err2 == nil {
					verDel2, err2 = s.selectSecondVerifier(prodDel, verDel)
				}
				if err2 != nil {
					_ = s.cells.Cleanup(context.Background(), verifyCell)
					_ = s.cells.Cleanup(context.Background(), workCell)
					return waveTaskOutcome{}, err2
				}
				verifyCell2, vc2Err := s.cells.CreateVerifyCell(runCtx, workCell)
				if vc2Err != nil {
					_ = s.cells.Cleanup(context.Background(), verifyCell)
					_ = s.cells.Cleanup(context.Background(), workCell)
					return waveTaskOutcome{}, vc2Err
				}
				ver2RunID := runID + "-verify2"
				ver2Prompt := fmt.Sprintf("Verify task %s output and runner logs (quorum reviewer 2)", task.TaskID)
				ver2ReqSummary := fmt.Sprintf("검증 관문 2차 심사 (%s)", task.TaskID)
				ver2Ctx, finishVer2Run := s.registerActiveRun(runCtx, ActiveRunInfo{
					RunID:          ver2RunID,
					CaseID:         p.CaseID,
					TaskID:         task.TaskID,
					SeatID:         seat.SeatID,
					Delegate:       verDel2.Name(),
					Zone:           effectiveVisibilityZone(p.Zone, task.Zone),
					Mode:           "verify",
					RequestSummary: ver2ReqSummary,
					RequestPrompt:  ver2Prompt,
				})
				var v2Err error
				verOut2, v2Err = verDel2.Verify(ver2Ctx, port.VerifyRequest{
					RunID:          ver2RunID,
					VerifyCellPath: verifyCell2.Path,
					Zone:           task.Zone,
					SchemaPath:     verdictSchemaPath,
					Prompt:         ver2Prompt,
					Endpoint:       verEP,
					OnOutput:       func(chunk string) { s.UpdateActiveRunOutput(ver2RunID, chunk) },
				})
				ver2Interrupted := isInterruptedCtx(ver2Ctx, runCtx)
				s.recordVerifierTurnOutput(p.Zone, p.CaseID, task.TaskID, seat.SeatID, verDel2.Name(), task.Zone, ver2RunID, ver2ReqSummary, ver2Prompt, verOut2, v2Err, ver2Interrupted)
				finishVer2Run()
				_ = s.cells.Cleanup(context.Background(), verifyCell2)
				if ver2Interrupted || errors.Is(v2Err, ErrManagerInterrupted) {
					_ = s.cells.Cleanup(context.Background(), verifyCell)
					_ = s.cells.Cleanup(context.Background(), workCell)
					return waveTaskOutcome{}, ErrManagerInterrupted
				}
				if runCtx.Err() != nil {
					_ = s.cells.Cleanup(context.Background(), verifyCell)
					_ = s.cells.Cleanup(context.Background(), workCell)
					return waveTaskOutcome{}, runCtx.Err()
				}
				ver2Valid := v2Err == nil && verOut2.Verdict != nil
				ver2Passed = ver2Valid && verOut2.Verdict.Passed
				if v2Err != nil {
					if cls := telemetry.ClassifyDelegateError(v2Err.Error()); !cls.RetryableSameDelegate {
						_ = s.cells.Cleanup(context.Background(), verifyCell)
						_ = s.cells.Cleanup(context.Background(), workCell)
						return waveTaskOutcome{}, s.escalateVerifierFailover(
							runCtx, p, task, 2, verDel2.Name(), verDel2.ModelFamily(), prodDel.ModelFamily(),
							opts.AllowSameModelVerify, []string{prodDel.Name(), verDel.Name()}, cls, v2Err.Error(),
						)
					}
					verFailureReason = "second_verifier_error"
				} else if !ver2Valid && verFailureReason == "" {
					verFailureReason = "second_verifier_missing_verdict"
				}
				// Escalate a 1:1 `contest` decision ONLY when BOTH verifiers returned valid structured verdicts!
				if ver1Valid && ver2Valid {
					if ver1Passed && ver2Passed {
						verifierPassed = true
					} else if ver1Passed != ver2Passed {
						isQuorumSplit = true
					}
				}
			} else if ver1Valid && ver1Passed {
				verifierPassed = true
			}
		}
		_ = s.cells.Cleanup(context.Background(), verifyCell)

		receiptID := fmt.Sprintf("gate_%s_%s_%x", p.CaseID, task.TaskID, time.Now().UTC().UnixNano())
		var untaintedVia string
		if allRunnersPassed && (verifierPassed || isQuorumSplit) && task.Mode == pact.ModeConsultExtractOnly && hasStrictExtractRunner(task) {
			untaintedVia = zone.UntaintStrictExtractPrefix + receiptID
		}

		verSummary := ""
		if !taskSawExternalInput && verOut.Verdict != nil && strings.TrimSpace(verOut.Verdict.Summary) != "" {
			verSummary = strings.TrimSpace(verOut.Verdict.Summary)
		}
		out := waveTaskOutcome{
			task:         task,
			rotatedVer:   rotatedVerifier,
			verifiedNote: fmt.Sprintf("gates=[%s] verdict=%s (%s)", strings.Join(passedNames, ","), verSummary, task.Handoff.AnswerAs),
			noteTainted:  taskSawExternalInput,
			firstPass:    attempt == 1,
			minutesUsed:  int((runOut.DurationMS + 59999) / 60000),
			localBlobs:   make(map[string][]byte),
			localProv:    make(map[string][]string),
			untainted:    make(map[string]string),
		}

		if allRunnersPassed && (verifierPassed || isQuorumSplit) {
			stateMu.Lock()
			combinedLineage := combineLineage(task.HubInputs, task.LocalInputs, localProvenance, untaintedOutputs)
			stateMu.Unlock()

			for _, locOut := range task.LocalOutputs {
				b, rErr := os.ReadFile(filepath.Join(workCell.Path, filepath.FromSlash(locOut)))
				if rErr == nil {
					out.localBlobs[locOut] = b
				}
				if untaintedVia != "" {
					out.untainted[locOut] = untaintedVia
				}
				out.localProv[locOut] = combinedLineage
			}
			recVerDel := verDel
			if isQuorumSplit && ver2Passed && verDel2 != nil {
				recVerDel = verDel2
			}
			for _, pubURI := range task.PublishArtifacts {
				baseURI, ver := parseArtifactVersion(pubURI)
				relPath := filepath.Join("artifacts", baseURI, fmt.Sprintf("v%d", ver), "output.json")
				payloadBytes, _ := os.ReadFile(filepath.Join(workCell.Path, relPath))
				out.publishes = append(out.publishes, port.ArtifactRecord{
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
						VerifierDelegate:    recVerDel.Name(),
						VerifierModelFamily: recVerDel.ModelFamily(),
						SameModelVerified:   sameModel,
					},
				})
			}
		}

		if isQuorumSplit {
			decID := fmt.Sprintf("dec_contest_%s_%s", p.CaseID, task.TaskID)
			if _, exists := c.Decisions[decID]; exists {
				for seq := 2; ; seq++ {
					cand := fmt.Sprintf("dec_contest_%s_%s_%d", p.CaseID, task.TaskID, seq)
					if _, taken := c.Decisions[cand]; !taken {
						decID = cand
						break
					}
				}
			}
			candSHA := computeCandidateOutputSHA256(digest, task.TaskID, workCell, out.localBlobs, out.publishes)
			cellBytes, _ := json.Marshal(map[string]any{
				"task_id":       task.TaskID,
				"seat":          task.Seat,
				"task_class":    task.TaskClass,
				"mode":          task.Mode,
				"delegate":      prodDel.Name(),
				"model_family":  prodDel.ModelFamily(),
				"duration_ms":   runOut.DurationMS,
				"tokens_used":   runOut.TokensUsed,
				"cache_usage":   runOut.CacheUsage,
				"untainted_via": untaintedVia,
				"interrupted":   false,
			})
			splitGateBytes, _ := json.Marshal(map[string]any{
				"receipt_id":                   receiptID,
				"pact_sha256":                  digest,
				"scope":                        "task",
				"task_id":                      task.TaskID,
				"repo_id":                      workCell.RepoID,
				"base_sha":                     workCell.BaseSHA,
				"head_sha":                     workCell.HeadSHA,
				"untainted_via":                untaintedVia,
				"passed":                       false,
				"reason":                       "verify_quorum_split",
				"contest_decision_id":          decID,
				"candidate_sha256":             candSHA,
				"runner_results":               runnerRes,
				"producer_delegate":            prodDel.Name(),
				"producer_model_family":        prodDel.ModelFamily(),
				"verifier_delegate":            verDel.Name(),
				"verifier_model_family":        verDel.ModelFamily(),
				"second_verifier_delegate":     verDel2.Name(),
				"second_verifier_model_family": verDel2.ModelFamily(),
				"same_model_verified":          sameModel,
				"local_outputs":                out.localBlobs,
				"local_provenance":             out.localProv,
				"pending_publishes":            out.publishes,
			})
			if _, err := s.store.AppendCase(runCtx, p.CaseID,
				ledger.Event{Type: ledger.CellCompleted, CaseID: p.CaseID, Zone: p.Zone, Actor: ledger.Actor{Kind: "seat", ID: task.Seat}, Data: cellBytes},
				ledger.Event{Type: ledger.GateEvaluated, CaseID: p.CaseID, Zone: p.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: splitGateBytes},
			); err != nil {
				_ = s.cells.Cleanup(runCtx, workCell)
				return waveTaskOutcome{}, err
			}
			splitErr := s.escalateVerifySplitContest(runCtx, p, task, decID, candSHA, verDel, verOut, ver1Passed, verDel2, verOut2, ver2Passed)
			_ = s.cells.Cleanup(runCtx, workCell)
			return waveTaskOutcome{}, splitErr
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
			"cache_usage":   runOut.CacheUsage,
			"untainted_via": untaintedVia,
			"interrupted":   false,
		})
		var citations []string
		if verOut.Verdict != nil {
			citations = verOut.Verdict.Citations
		}
		gatePayload := map[string]any{
			"receipt_id":            receiptID,
			"pact_sha256":           digest,
			"scope":                 "task",
			"task_id":               task.TaskID,
			"repo_id":               workCell.RepoID,
			"base_sha":              workCell.BaseSHA,
			"head_sha":              workCell.HeadSHA,
			"untainted_via":         untaintedVia,
			"passed":                allRunnersPassed && verifierPassed,
			"runner_results":        runnerRes,
			"producer_delegate":     prodDel.Name(),
			"producer_model_family": prodDel.ModelFamily(),
			"verifier_delegate":     verDel.Name(),
			"verifier_model_family": verDel.ModelFamily(),
			"same_model_verified":   sameModel,
			"citations":             citations,
		}
		if verFailureReason != "" {
			gatePayload["reason"] = verFailureReason
		}
		if allRunnersPassed && verifierPassed {
			gatePayload["local_outputs"] = out.localBlobs
			gatePayload["local_provenance"] = out.localProv
			gatePayload["pending_publishes"] = out.publishes
		}
		gateBytes, _ := json.Marshal(gatePayload)
		if _, err := s.store.AppendCase(runCtx, p.CaseID,
			ledger.Event{Type: ledger.CellCompleted, CaseID: p.CaseID, Zone: p.Zone, Actor: ledger.Actor{Kind: "seat", ID: task.Seat}, Data: cellBytes},
			ledger.Event{Type: ledger.GateEvaluated, CaseID: p.CaseID, Zone: p.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: gateBytes},
		); err != nil {
			_ = s.cells.Cleanup(runCtx, workCell)
			return waveTaskOutcome{}, err
		}

		if verFailureReason != "" {
			gatePayload["reason"] = verFailureReason
		}
		if allRunnersPassed && verifierPassed {
			if task.Mode == pact.ModeCellExecute && workCell.RepoBacked {
				wcCopy := workCell
				out.workCell = &wcCopy
				out.cleanupCell = &wcCopy
			} else {
				_ = s.cells.Cleanup(runCtx, workCell)
			}
			return out, nil
		}

		_ = s.cells.Cleanup(runCtx, workCell)
		if attempt < maxAttempts {
			if err := s.appendHillMove(runCtx, p.CaseID, p.Zone, caseflow.GateChecking, caseflow.CellRunning, "retrying "+task.TaskID); err != nil {
				return waveTaskOutcome{}, err
			}
		}
	}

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
		ApproveOptions: []string{"retry_once"},
		SystemActions:  []string{"defer", "abort_case"},
		Recommendation: "retry_once",
	}
	decBytes, _ := json.Marshal(dec)
	mvBytes, _ := json.Marshal(hillMovedPayload{
		From: caseflow.GateChecking, To: caseflow.BlockedOnDecision, ResumeTarget: caseflow.CellRunning, Reason: "retries exhausted",
	})
	if _, err := s.store.AppendCase(runCtx, p.CaseID,
		ledger.Event{Type: ledger.DecisionRequested, CaseID: p.CaseID, Zone: p.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: decBytes},
		ledger.Event{Type: ledger.HillMoved, CaseID: p.CaseID, Zone: p.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: mvBytes},
	); err != nil {
		return waveTaskOutcome{}, err
	}
	return waveTaskOutcome{}, fmt.Errorf("%w: %s", ErrTaskRetriesExhausted, task.TaskID)
}

func (s *Service) executePactWaves(env *pactExecutionEnv) error {
	p := env.p
	c := env.c
	opts := env.opts
	execCtx := env.execCtx
	isPipelineInterrupted := env.isPipelineInterrupted

	waves := buildTopologicalWaves(env.order, env.taskByID)
	for _, wave := range waves {
		if isPipelineInterrupted() {
			return ErrManagerInterrupted
		}
		outcomes := make([]waveTaskOutcome, len(wave))
		if len(wave) == 1 || opts.MaxParallelCells <= 1 {
			for i, tid := range wave {
				out, err := s.runSinglePactTask(env, execCtx, env.taskByID[tid])
				if err != nil {
					if isPipelineInterrupted() {
						return ErrManagerInterrupted
					}
					return err
				}
				outcomes[i] = out
			}
		} else {
			waveCtx, cancelWave := context.WithCancel(execCtx)
			sem := make(chan struct{}, opts.MaxParallelCells)
			errs := make([]error, len(wave))
			var wg sync.WaitGroup
			wg.Add(len(wave))
			for i, tid := range wave {
				go func(idx int, task pact.Task) {
					defer wg.Done()
					select {
					case sem <- struct{}{}:
						defer func() { <-sem }()
					case <-waveCtx.Done():
						errs[idx] = waveCtx.Err()
						return
					}
					out, err := s.runSinglePactTask(env, waveCtx, task)
					if err != nil {
						errs[idx] = err
						cancelWave()
						return
					}
					outcomes[idx] = out
				}(i, env.taskByID[tid])
			}
			wg.Wait()
			cancelWave()
			var firstRootErr, firstAnyErr error
			for _, wErr := range errs {
				if wErr != nil {
					if firstAnyErr == nil {
						firstAnyErr = wErr
					}
					if !errors.Is(wErr, context.Canceled) && firstRootErr == nil {
						firstRootErr = wErr
					}
				}
			}
			if isPipelineInterrupted() || firstAnyErr != nil {
				for _, o := range outcomes {
					if o.cleanupCell != nil {
						_ = s.cells.Cleanup(context.Background(), *o.cleanupCell)
					}
				}
				if isPipelineInterrupted() || errors.Is(firstRootErr, ErrManagerInterrupted) {
					return ErrManagerInterrupted
				}
				if firstRootErr != nil {
					return firstRootErr
				}
				return firstAnyErr
			}
		}

		// Deterministically commit wave outputs in exact topological wave order.
		env.stateMu.Lock()
		for _, out := range outcomes {
			if out.cleanupCell != nil {
				env.cleanupCells = append(env.cleanupCells, *out.cleanupCell)
			}
			if out.resumed {
				env.resumedTasks = append(env.resumedTasks, out.task.TaskID)
			}
			if out.rotatedVer != "" {
				env.verifierRotations[out.task.TaskID] = out.rotatedVer
			}

			if !out.resumed && !out.firstPass {
				env.retriedBySeat[out.task.Seat] = true
			}
			if out.verifiedNote != "" {
				env.verifiedNotesByTask[out.task.TaskID] = out.verifiedNote
			}
			if out.noteTainted {
				env.taintedNotesByTask[out.task.TaskID] = true
			}
			env.cumulativeMinutes += out.minutesUsed
			for k, v := range out.localBlobs {
				env.localScratchBlobs[k] = v
			}
			for k, v := range out.localProv {
				env.localProvenance[k] = v
			}
			for k, v := range out.untainted {
				env.untaintedOutputs[k] = v
			}
			env.pendingPublishes = append(env.pendingPublishes, out.publishes...)
			if out.workCell != nil {
				env.secureWorkCells = append(env.secureWorkCells, *out.workCell)
				env.secureExecTasks = append(env.secureExecTasks, out.task)
			}
		}
		env.stateMu.Unlock()

		if c.Appetite.MaxMinutes > 0 && env.cumulativeMinutes > c.Appetite.MaxMinutes {
			return fmt.Errorf("case %s exceeded appetite budget (%d/%d minutes)", p.CaseID, env.cumulativeMinutes, c.Appetite.MaxMinutes)
		}
	}
	return nil
}

func (s *Service) integrateAndVerifyPactRepos(env *pactExecutionEnv) ([]string, map[string]*repoIntegPlan, ExecuteSummary, bool, error) {
	ctx := env.outerCtx
	execCtx := env.execCtx
	p := env.p
	opts := env.opts
	isPipelineInterrupted := env.isPipelineInterrupted

	if isPipelineInterrupted() {
		return nil, nil, ExecuteSummary{}, false, ErrManagerInterrupted
	}

	// Coordinator Integration Cell Phase: merge in topological order per repository and re-verify before advancing TargetBranch.
	if err := s.appendHillMove(execCtx, p.CaseID, p.Zone, caseflow.GateChecking, caseflow.Integrating, "merging validated cells in topological order"); err != nil {
		if isPipelineInterrupted() {
			return nil, nil, ExecuteSummary{}, false, ErrManagerInterrupted
		}
		return nil, nil, ExecuteSummary{}, false, err
	}

	var repoOrder []string
	byRepo := make(map[string]*repoIntegPlan)
	for i, wc := range env.secureWorkCells {
		rID := wc.RepoID
		plan, ok := byRepo[rID]
		if !ok {
			plan = &repoIntegPlan{repoID: rID}
			byRepo[rID] = plan
			repoOrder = append(repoOrder, rID)
		}
		plan.cells = append(plan.cells, wc)
		plan.tasks = append(plan.tasks, env.secureExecTasks[i])
	}

	if len(repoOrder) > 0 {
		var allIntegResults []port.RunnerResult
		integPassed := true

		for _, rID := range repoOrder {
			if isPipelineInterrupted() {
				return nil, nil, ExecuteSummary{}, false, ErrManagerInterrupted
			}
			plan := byRepo[rID]
			integCell, err := s.createRepoIntegrationCell(execCtx, rID, p.CaseID, opts.TargetBranch)
			if err != nil {
				if isPipelineInterrupted() {
					return nil, nil, ExecuteSummary{}, false, ErrManagerInterrupted
				}
				return nil, nil, ExecuteSummary{}, false, err
			}
			defer func(ic port.Cell) { _ = s.cells.Cleanup(context.Background(), ic) }(integCell)

			plan.baseSHA = integCell.BaseSHA
			mergedSHA := integCell.HeadSHA
			for i, wc := range plan.cells {
				if wc.HeadSHA == "" || wc.HeadSHA == wc.BaseSHA {
					continue
				}
				if isPipelineInterrupted() {
					return nil, nil, ExecuteSummary{}, false, ErrManagerInterrupted
				}
				mergedSHA, err = s.cells.MergeIntoIntegration(execCtx, integCell, wc.HeadSHA,
					fmt.Sprintf("nerv(%s): integrate %s", p.CaseID, plan.tasks[i].TaskID))
				if isPipelineInterrupted() {
					return nil, nil, ExecuteSummary{}, false, ErrManagerInterrupted
				}
				if err != nil {
					_ = s.appendHillMove(ctx, p.CaseID, p.Zone, caseflow.Integrating, caseflow.CellRunning, "integration merge conflict")
					return nil, nil, ExecuteSummary{}, false, err
				}
			}
			plan.candidateSHA = mergedSHA

			for _, st := range plan.tasks {
				if isPipelineInterrupted() {
					return nil, nil, ExecuteSummary{}, false, ErrManagerInterrupted
				}
				resList, rErr := s.runners.RunTaskChecks(execCtx, integCell.Path, st)
				if isPipelineInterrupted() {
					return nil, nil, ExecuteSummary{}, false, ErrManagerInterrupted
				}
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
			if !integPassed {
				break
			}
		}

		if isPipelineInterrupted() {
			return nil, nil, ExecuteSummary{}, false, ErrManagerInterrupted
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
			return nil, nil, ExecuteSummary{}, false, err
		}

		if !integPassed {
			if err := s.appendHillMove(ctx, p.CaseID, p.Zone, caseflow.Integrating, caseflow.CellRunning, "integration re-verification failed"); err != nil {
				return nil, nil, ExecuteSummary{}, false, err
			}
			return nil, nil, ExecuteSummary{}, false, ErrIntegrationVerifyFailed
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
				return nil, nil, ExecuteSummary{}, false, err
			}
			s.pruneCaseCheckpoints(ctx, p.CaseID)
			return repoOrder, byRepo, ExecuteSummary{CaseID: p.CaseID, ExecutionOrder: env.order, Discarded: true}, true, nil
		}
	}
	return repoOrder, byRepo, ExecuteSummary{}, false, nil
}

func (s *Service) publishAndAdvancePactRepos(env *pactExecutionEnv, repoOrder []string, byRepo map[string]*repoIntegPlan) (ExecuteSummary, error) {
	ctx := env.outerCtx
	execCtx := env.execCtx
	p := env.p
	opts := env.opts
	pendingPublishes := env.pendingPublishes
	isPipelineInterrupted := env.isPipelineInterrupted

	if isPipelineInterrupted() {
		return ExecuteSummary{}, ErrManagerInterrupted
	}

	// Publish canonical artifacts (with physical file Content) BEFORE advancing TargetBranch!
	var caseWS string
	if cObj, cErr := s.LoadCase(ctx, p.CaseID); cErr == nil && cObj != nil {
		caseWS = cObj.WorkspaceID
	}
	var pubURIs []string
	for _, rec := range pendingPublishes {
		if rec.WorkspaceID == "" && caseWS != "" {
			rec.WorkspaceID = caseWS
		}
		if isPipelineInterrupted() {
			s.markPublishedArtifactsStale(context.Background(), p.CaseID, opts.TargetBranch, pendingPublishes)
			return ExecuteSummary{}, ErrManagerInterrupted
		}
		if err := s.artifacts.Publish(execCtx, rec); err != nil {
			if isPipelineInterrupted() {
				s.markPublishedArtifactsStale(context.Background(), p.CaseID, opts.TargetBranch, pendingPublishes)
				return ExecuteSummary{}, ErrManagerInterrupted
			}
			return ExecuteSummary{}, err
		}
		_, _ = s.PropagateUpstreamArtifactSupersede(ctx, rec)
		pubURIs = append(pubURIs, fmt.Sprintf("%s@v%d", rec.ArtifactURI, rec.Version))
	}

	if isPipelineInterrupted() {
		s.markPublishedArtifactsStale(context.Background(), p.CaseID, opts.TargetBranch, pendingPublishes)
		return ExecuteSummary{}, ErrManagerInterrupted
	}

	var finalMergeSHA string
	mergeCommitsByRepo := make(map[string]string)

	// 2-Phase Polyrepo Branch Advance:
	// Phase 1 (Pre-flight): verify fast-forward eligibility and clean working trees across ALL target repositories
	// BEFORE mutating any branch ref so a dirty/diverged second repo never leaves partial branch advances!
	prevTipsByRepo := make(map[string]string, len(repoOrder))
	for _, rID := range repoOrder {
		if isPipelineInterrupted() {
			s.markPublishedArtifactsStale(context.Background(), p.CaseID, opts.TargetBranch, pendingPublishes)
			return ExecuteSummary{}, ErrManagerInterrupted
		}
		plan := byRepo[rID]
		if plan.candidateSHA == "" || plan.candidateSHA == plan.baseSHA {
			continue
		}
		prevTip, pfErr := s.preflightRepoBranchAdvance(execCtx, rID, opts.TargetBranch, plan.candidateSHA)
		if pfErr != nil {
			s.markPublishedArtifactsStale(context.Background(), p.CaseID, opts.TargetBranch, pendingPublishes)
			if isPipelineInterrupted() {
				return ExecuteSummary{}, ErrManagerInterrupted
			}
			return ExecuteSummary{}, pfErr
		}
		prevTipsByRepo[rID] = prevTip
	}

	if isPipelineInterrupted() {
		s.markPublishedArtifactsStale(context.Background(), p.CaseID, opts.TargetBranch, pendingPublishes)
		return ExecuteSummary{}, ErrManagerInterrupted
	}

	// Phase 2 (Commit with compensating rollback): advance each repo branch; if a subsequent repo fails,
	// atomically roll back already-advanced repositories to their Phase-1 tip without wiping user edits,
	// and explicitly surface any repository whose rollback failed!
	var advancedRepos []string
	for _, rID := range repoOrder {
		plan := byRepo[rID]
		if plan.candidateSHA == "" || plan.candidateSHA == plan.baseSHA {
			continue
		}
		if err := s.advanceRepoBranch(ctx, rID, opts.TargetBranch, plan.candidateSHA); err != nil {
			var rbErrs []error
			var unrolledRepos []string
			for i := len(advancedRepos) - 1; i >= 0; i-- {
				prevRepo := advancedRepos[i]
				if rbErr := s.rollbackRepoBranchAdvance(ctx, prevRepo, opts.TargetBranch, byRepo[prevRepo].candidateSHA, prevTipsByRepo[prevRepo]); rbErr != nil {
					unrolledRepos = append(unrolledRepos, fmt.Sprintf("%s@%s", prevRepo, byRepo[prevRepo].candidateSHA))
					rbErrs = append(rbErrs, fmt.Errorf("rollback repo %q failed (left at %s, restore target %s): %w",
						prevRepo, byRepo[prevRepo].candidateSHA, prevTipsByRepo[prevRepo], rbErr))
				}
			}
			s.markPublishedArtifactsStale(ctx, p.CaseID, opts.TargetBranch, pendingPublishes)
			if len(rbErrs) > 0 {
				return ExecuteSummary{}, fmt.Errorf("advance repo %q failed (%w); compensating rollback incomplete on %v: %w",
					rID, err, unrolledRepos, errors.Join(rbErrs...))
			}
			return ExecuteSummary{}, err
		}
		advancedRepos = append(advancedRepos, rID)
		if finalMergeSHA == "" {
			finalMergeSHA = plan.candidateSHA
		}
		if rID != "" {
			mergeCommitsByRepo[rID] = plan.candidateSHA
		}
	}

	verMove, _ := json.Marshal(hillMovedPayload{From: caseflow.Integrating, To: caseflow.Verified, Reason: "integration gate passed"})
	closeMove, _ := json.Marshal(hillMovedPayload{From: caseflow.Verified, To: caseflow.Closed, Reason: "artifacts published and case closed"})
	plan := planLearning(p, env.order, env.taskByID, env.seats, env.retriedBySeat, env.verifiedNotesByTask, env.taintedNotesByTask)
	closeData, _ := json.Marshal(map[string]any{
		"learning":         plan,
		"resolution":       "verified",
		"merge_commit_sha": finalMergeSHA,
		"measured_metrics": opts.MeasuredMetrics,
	})
	_, err := s.store.AppendCase(ctx, p.CaseID,
		ledger.Event{Type: ledger.HillMoved, CaseID: p.CaseID, Zone: p.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: verMove},
		ledger.Event{Type: ledger.HillMoved, CaseID: p.CaseID, Zone: p.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: closeMove},
		ledger.Event{Type: ledger.CaseClosed, CaseID: p.CaseID, Zone: p.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: closeData},
	)
	var learningError string
	if err == nil {
		s.pruneCaseCheckpoints(ctx, p.CaseID)
		if learningErr := s.applyLearning(ctx, p.CaseID, plan); learningErr != nil {
			learningError = learningErr.Error()
		}
	}
	verifierRotations := env.verifierRotations
	if len(verifierRotations) == 0 {
		verifierRotations = nil
	}
	if len(mergeCommitsByRepo) == 0 {
		mergeCommitsByRepo = nil
	}
	return ExecuteSummary{
		LearningError:      learningError,
		CaseID:             p.CaseID,
		ExecutionOrder:     env.order,
		ResumedTasks:       env.resumedTasks,
		VerifierRotations:  verifierRotations,
		MergeCommitSHA:     finalMergeSHA,
		MergeCommitsByRepo: mergeCommitsByRepo,
		PublishedArtifacts: pubURIs,
		UntaintedOutputs:   env.untaintedOutputs,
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

// LoadRatifiedPact reconstructs the latest ratified Pact and its pinned SHA-256 digest from caseID's ledger
// so `nerv case run -id CASE-ID` can execute directly from the ratified ledger record without requiring `-file`.
func (s *Service) LoadRatifiedPact(ctx context.Context, caseID string) (pact.Pact, string, error) {
	evs, err := s.store.ReadCase(ctx, caseID, 0)
	if err != nil {
		return pact.Pact{}, "", err
	}
	draftsBySHA := make(map[string]pact.Pact)
	var latestRatifiedSHA, latestPactID string
	for _, ev := range evs {
		switch ev.Type {
		case ledger.PactDrafted, ledger.PactRevised:
			var d struct {
				PactSHA256 string     `json:"pact_sha256"`
				Pact       *pact.Pact `json:"pact"`
			}
			if json.Unmarshal(ev.Data, &d) == nil && d.Pact != nil {
				sha := d.PactSHA256
				if sha == "" {
					sha, _ = pact.ComputeSHA256(*d.Pact)
				}
				if sha != "" {
					draftsBySHA[sha] = *d.Pact
				}
			}
		case ledger.PactRatified:
			var r struct {
				PactID     string `json:"pact_id"`
				PactSHA256 string `json:"pact_sha256"`
			}
			if json.Unmarshal(ev.Data, &r) == nil && r.PactSHA256 != "" {
				latestPactID = r.PactID
				latestRatifiedSHA = r.PactSHA256
			}
		}
	}
	if latestRatifiedSHA == "" {
		return pact.Pact{}, "", fmt.Errorf("%w: case=%s", ErrPactNotRatified, caseID)
	}
	p, ok := draftsBySHA[latestRatifiedSHA]
	if !ok {
		return pact.Pact{}, "", fmt.Errorf("%w: ratified pact %s (sha256=%s) body not found in case ledger", ErrPactIntegrityMismatch, latestPactID, latestRatifiedSHA)
	}
	computed, err := pact.ComputeSHA256(p)
	if err != nil {
		return pact.Pact{}, "", err
	}
	if computed != latestRatifiedSHA {
		return pact.Pact{}, "", fmt.Errorf("%w: computed %s vs ratified %s", ErrPactIntegrityMismatch, computed, latestRatifiedSHA)
	}
	return p, latestRatifiedSHA, nil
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

type taskCheckpoint struct {
	TaskID                string
	RepoID                string
	BaseSHA               string
	HeadSHA               string
	UntaintedVia          string
	LocalOutputs          map[string][]byte
	LocalProvenance       map[string][]string
	PendingPublishes      []port.ArtifactRecord
	AlreadyPassedInLedger bool
	ContestDecisionID     string
	RunnerResults         []port.RunnerResult
	ProducerDelegate      string
	ProducerModelFamily   string
	VerifierDelegate      string
	VerifierModelFamily   string
}

func (s *Service) loadTaskCheckpoints(ctx context.Context, c *caseflow.Case, pactDigest string) map[string]taskCheckpoint {
	if c == nil {
		return nil
	}
	evs, err := s.store.ReadCase(ctx, c.ID, 0)
	if err != nil {
		return nil
	}
	out := make(map[string]taskCheckpoint)
	for _, ev := range evs {
		if ev.Type != ledger.GateEvaluated {
			continue
		}
		var payload struct {
			PactSHA256          string                `json:"pact_sha256"`
			Scope               string                `json:"scope"`
			TaskID              string                `json:"task_id"`
			RepoID              string                `json:"repo_id"`
			BaseSHA             string                `json:"base_sha"`
			HeadSHA             string                `json:"head_sha"`
			UntaintedVia        string                `json:"untainted_via"`
			Passed              bool                  `json:"passed"`
			Reason              string                `json:"reason"`
			ContestDecisionID   string                `json:"contest_decision_id"`
			CandidateSHA256     string                `json:"candidate_sha256"`
			RunnerResults       []port.RunnerResult   `json:"runner_results"`
			ProducerDelegate    string                `json:"producer_delegate"`
			ProducerModelFamily string                `json:"producer_model_family"`
			VerifierDelegate    string                `json:"verifier_delegate"`
			VerifierModelFamily string                `json:"verifier_model_family"`
			LocalOutputs        map[string][]byte     `json:"local_outputs"`
			LocalProvenance     map[string][]string   `json:"local_provenance"`
			PendingPublishes    []port.ArtifactRecord `json:"pending_publishes"`
		}
		if json.Unmarshal(ev.Data, &payload) != nil {
			continue
		}
		if payload.Scope != "task" || payload.PactSHA256 != pactDigest || payload.TaskID == "" {
			continue
		}
		if payload.Passed {
			out[payload.TaskID] = taskCheckpoint{
				TaskID:                payload.TaskID,
				RepoID:                payload.RepoID,
				BaseSHA:               payload.BaseSHA,
				HeadSHA:               payload.HeadSHA,
				UntaintedVia:          payload.UntaintedVia,
				LocalOutputs:          payload.LocalOutputs,
				LocalProvenance:       payload.LocalProvenance,
				PendingPublishes:      payload.PendingPublishes,
				AlreadyPassedInLedger: true,
			}
			continue
		}
		if payload.Reason == "verify_quorum_split" && payload.ContestDecisionID != "" {
			dec, exists := c.Decisions[payload.ContestDecisionID]
			if exists && dec.Resolved && dec.SelectedOption == "accept_task_output" &&
				(dec.TargetSHA256 == "" || dec.TargetSHA256 == payload.CandidateSHA256) {
				out[payload.TaskID] = taskCheckpoint{
					TaskID:                payload.TaskID,
					RepoID:                payload.RepoID,
					BaseSHA:               payload.BaseSHA,
					HeadSHA:               payload.HeadSHA,
					UntaintedVia:          payload.UntaintedVia,
					LocalOutputs:          payload.LocalOutputs,
					LocalProvenance:       payload.LocalProvenance,
					PendingPublishes:      payload.PendingPublishes,
					AlreadyPassedInLedger: false,
					ContestDecisionID:     payload.ContestDecisionID,
					RunnerResults:         payload.RunnerResults,
					ProducerDelegate:      payload.ProducerDelegate,
					ProducerModelFamily:   payload.ProducerModelFamily,
					VerifierDelegate:      payload.VerifierDelegate,
					VerifierModelFamily:   payload.VerifierModelFamily,
				}
			}
		}
	}
	return out
}

func computeCandidateOutputSHA256(pactDigest, taskID string, wc port.Cell, blobs map[string][]byte, publishes []port.ArtifactRecord) string {
	if wc.HeadSHA != "" && len(blobs) == 0 && len(publishes) == 0 {
		return wc.HeadSHA
	}
	h := sha256.New()
	fmt.Fprintf(h, "pact:%s\ntask:%s\nrepo:%s\nbase:%s\nhead:%s\n", pactDigest, taskID, wc.RepoID, wc.BaseSHA, wc.HeadSHA)
	keys := make([]string, 0, len(blobs))
	for k := range blobs {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		fmt.Fprintf(h, "blob:%s:%s\n", k, sha256Hex(blobs[k]))
	}
	for _, pub := range publishes {
		fmt.Fprintf(h, "pub:%s@v%d:%s\n", pub.ArtifactURI, pub.Version, pub.SHA256)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (s *Service) pickCrossModelVerifier(ctx context.Context, z zone.Zone, producerFamily string) (port.DelegateAdapter, bool) {
	unhealthy := make(map[string]bool)
	if fleet, err := s.ListDelegateStatuses(ctx, z); err == nil {
		for _, ds := range fleet {
			if ds.Zone == z && !ds.State.CanAcceptNewWork() {
				unhealthy[ds.Delegate] = true
			}
		}
	}
	var names []string
	for name := range s.delegates {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		if unhealthy[name] {
			continue
		}
		cand := s.delegates[name]
		if cand.ModelFamily() != "" && cand.ModelFamily() != producerFamily {
			return cand, true
		}
	}
	return nil, false
}

func buildTopologicalWaves(order []string, taskByID map[string]pact.Task) [][]string {
	waveOf := make(map[string]int, len(order))
	maxWave := -1
	for _, tid := range order {
		w := 0
		for _, dep := range taskByID[tid].DependsOn {
			if depTask, ok := strings.CutPrefix(dep, "task:"); ok {
				if dw, exists := waveOf[depTask]; exists && dw+1 > w {
					w = dw + 1
				}
			}
		}
		waveOf[tid] = w
		if w > maxWave {
			maxWave = w
		}
	}
	if maxWave < 0 {
		return nil
	}
	waves := make([][]string, maxWave+1)
	for _, tid := range order {
		w := waveOf[tid]
		waves[w] = append(waves[w], tid)
	}
	return waves
}

func effectiveTaskRepoID(task pact.Task, seat archetype.Seat) string {
	if strings.TrimSpace(task.RepoID) != "" {
		return strings.TrimSpace(task.RepoID)
	}
	return strings.TrimSpace(seat.RepoID)
}

func (s *Service) validateSeatRepoID(repoID string) error {
	clean := strings.TrimSpace(repoID)
	if clean == "" {
		return nil
	}
	if s.cells != nil {
		rcp, ok := s.cells.(port.RepoCellProvider)
		if !ok {
			return fmt.Errorf("%w: repo_id=%q", ErrRepoProviderRequired, clean)
		}
		if hr, hasCheck := rcp.(interface{ HasRepo(string) bool }); hasCheck && !hr.HasRepo(clean) {
			return fmt.Errorf("unknown repo_id %q", clean)
		}
		return nil
	}
	s.cfgMu.RLock()
	hasRepo := len(s.repos) > 0 && s.repos[clean] != ""
	repoCount := len(s.repos)
	s.cfgMu.RUnlock()
	if repoCount == 0 {
		return fmt.Errorf("%w: repo_id=%q (no [repos] configured)", ErrRepoProviderRequired, clean)
	}
	if !hasRepo {
		return fmt.Errorf("unknown repo_id %q", clean)
	}
	return nil
}

func (s *Service) createTaskWorkCell(ctx context.Context, repoID, caseID, taskID string, z zone.Zone, baseRef string) (port.Cell, error) {
	if z == zone.Secure {
		baseRef = s.syncAutoPRBaseRef(ctx, "", repoID, baseRef)
	}
	if repoID != "" {
		rcp, ok := s.cells.(port.RepoCellProvider)
		if !ok {
			return port.Cell{}, fmt.Errorf("%w: repo_id=%q", ErrRepoProviderRequired, repoID)
		}
		return rcp.CreateWorkCellForRepo(ctx, repoID, caseID, taskID, z, baseRef)
	}
	return s.cells.CreateWorkCell(ctx, caseID, taskID, z, baseRef)
}

func (s *Service) createRepoIntegrationCell(ctx context.Context, repoID, caseID, targetBranch string) (port.Cell, error) {
	if repoID != "" {
		rcp, ok := s.cells.(port.RepoCellProvider)
		if !ok {
			return port.Cell{}, fmt.Errorf("%w: repo_id=%q", ErrRepoProviderRequired, repoID)
		}
		return rcp.CreateIntegrationCellForRepo(ctx, repoID, caseID, targetBranch)
	}
	return s.cells.CreateIntegrationCell(ctx, caseID, targetBranch)
}

func (s *Service) advanceRepoBranch(ctx context.Context, repoID, targetBranch, commitSHA string) error {
	if repoID != "" {
		rcp, ok := s.cells.(port.RepoCellProvider)
		if !ok {
			return fmt.Errorf("%w: repo_id=%q", ErrRepoProviderRequired, repoID)
		}
		return rcp.AdvanceBranchForRepo(ctx, repoID, targetBranch, commitSHA)
	}
	return s.cells.AdvanceBranch(ctx, targetBranch, commitSHA)
}

func (s *Service) preflightRepoBranchAdvance(ctx context.Context, repoID, targetBranch, commitSHA string) (string, error) {
	if txp, ok := s.cells.(port.TransactionalRepoCellProvider); ok {
		return txp.CheckFastForwardForRepo(ctx, repoID, targetBranch, commitSHA)
	}
	if repoID != "" {
		if _, ok := s.cells.(port.RepoCellProvider); !ok {
			return "", fmt.Errorf("%w: repo_id=%q", ErrRepoProviderRequired, repoID)
		}
	}
	if ffChecker, ok := s.cells.(interface {
		CheckFastForward(ctx context.Context, targetBranch, commitSHA string) (string, error)
	}); ok && repoID == "" {
		return ffChecker.CheckFastForward(ctx, targetBranch, commitSHA)
	}
	return "", nil
}

func (s *Service) rollbackRepoBranchAdvance(ctx context.Context, repoID, targetBranch, expectedCurrentSHA, restoreSHA string) error {
	if restoreSHA == "" {
		return nil
	}
	if txp, ok := s.cells.(port.TransactionalRepoCellProvider); ok {
		return txp.ResetBranchForRepo(ctx, repoID, targetBranch, expectedCurrentSHA, restoreSHA)
	}
	if resetter, ok := s.cells.(interface {
		ResetBranch(ctx context.Context, targetBranch, expectedCurrentSHA, restoreSHA string) error
	}); ok && repoID == "" {
		return resetter.ResetBranch(ctx, targetBranch, expectedCurrentSHA, restoreSHA)
	}
	return nil
}

func (s *Service) markPublishedArtifactsStale(ctx context.Context, caseID, targetBranch string, pendingPublishes []port.ArtifactRecord) {
	for _, rec := range pendingPublishes {
		staleBytes, _ := json.Marshal(map[string]any{
			"artifact_uri":         rec.ArtifactURI,
			"version":              rec.Version,
			"updated_upstream_uri": "branch_advance_failed:" + targetBranch,
		})
		_, _ = s.store.AppendGlobal(ctx, rec.OriginZone, ledger.Event{
			Type: ledger.ArtifactStaleMarked, CaseID: caseID, Zone: rec.OriginZone,
			Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: staleBytes,
		})
	}
}

func (s *Service) pruneCaseCheckpoints(ctx context.Context, caseID string) {
	if pruner, ok := s.cells.(interface {
		PruneCaseCheckpoints(ctx context.Context, caseID string) error
	}); ok {
		_ = pruner.PruneCaseCheckpoints(ctx, caseID)
	}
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

var protectedCellRelPaths = []string{
	".claude",
	".codex",
	".gemini",
	".agents",
	".cursor",
	".vscode",
	".git/hooks",
	".git/config",
	".github",
	".gitmodules",
	".gitattributes",
	".gitconfig",
	".nerv",
	"AGENTS.md",
	"CLAUDE.md",
	"GEMINI.md",
	"nerv.toml",
}

func isProtectedPathComponent(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case ".claude", ".codex", ".gemini", ".agents", ".cursor", ".vscode",
		".github", ".gitmodules", ".gitattributes", ".gitconfig", ".nerv",
		"agents.md", "claude.md", "gemini.md", "nerv.toml":
		return true
	default:
		return false
	}
}

// isThirdPartyDependencyOrCacheDir identifies package-manager install trees and build caches whose upstream
// tarballs routinely ship `.github`, `.vscode`, `.claude`, or `.gitattributes` metadata unrelated to repo control files.
func isThirdPartyDependencyOrCacheDir(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "node_modules", ".bun", ".pnpm-store", "bower_components",
		".venv", "venv", "__pycache__", ".pytest_cache", ".tox",
		".gradle", ".cargo", ".next", ".nuxt", ".turbo", ".magi":
		return true
	default:
		return false
	}
}

func snapshotProtectedCellPaths(cellPath string) map[string]string {
	out := make(map[string]string, len(protectedCellRelPaths)+4)
	for _, rel := range protectedCellRelPaths {
		out[rel] = hashProtectedSubtree(filepath.Join(cellPath, filepath.FromSlash(rel)), true)
	}
	// Protect git worktree `.git` pointer file (when `.git` is a file or symlink rather than a directory).
	gitRoot := filepath.Join(cellPath, ".git")
	if fi, err := os.Lstat(gitRoot); err == nil && !fi.IsDir() {
		out[".git"] = hashProtectedSubtree(gitRoot, false)
	} else if err != nil && !os.IsNotExist(err) {
		out[".git"] = fmt.Sprintf("error:before:%v:%d", err, time.Now().UnixNano())
	} else {
		out[".git"] = "dir_or_absent"
	}
	// Also scan nested subdirectories for case-insensitive instruction/config files (e.g. `services/api/AGENTS.md`).
	_ = filepath.WalkDir(cellPath, func(p string, d os.DirEntry, wErr error) error {
		if p == cellPath {
			if wErr != nil {
				out["__cell_root__"] = fmt.Sprintf("error:root:%v:%d", wErr, time.Now().UnixNano())
			}
			return nil
		}
		if wErr != nil {
			if !os.IsNotExist(wErr) {
				key := "__walk_error__:" + p
				if rel, rErr := filepath.Rel(cellPath, p); rErr == nil {
					key = filepath.ToSlash(rel)
				}
				out[key] = fmt.Sprintf("error:walk:%v:%d", wErr, time.Now().UnixNano())
			}
			return nil
		}
		base := filepath.Base(p)
		if d.IsDir() && isThirdPartyDependencyOrCacheDir(base) {
			return filepath.SkipDir
		}
		if strings.EqualFold(base, ".git") {
			rel, rErr := filepath.Rel(cellPath, p)
			if rErr == nil && rel != ".git" {
				out[filepath.ToSlash(rel)] = hashProtectedSubtree(p, false)
			}
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if isProtectedPathComponent(base) {
			if rel, rErr := filepath.Rel(cellPath, p); rErr == nil {
				slash := filepath.ToSlash(rel)
				if _, exists := out[slash]; !exists {
					out[slash] = hashProtectedSubtree(p, false)
				}
			}
			if d.IsDir() {
				return filepath.SkipDir
			}
		}
		return nil
	})
	return out
}

func hasProtectedSnapshotError(snap map[string]string) bool {
	for _, v := range snap {
		if strings.HasPrefix(v, "error:") {
			return true
		}
	}
	return false
}

func diffProtectedCellPaths(cellPath string, before map[string]string) []string {
	after := snapshotProtectedCellPaths(cellPath)
	seen := make(map[string]bool)
	var changed []string
	checkKey := func(k, bVal, aVal string) {
		if seen[k] {
			return
		}
		if strings.HasPrefix(bVal, "error:") || strings.HasPrefix(aVal, "error:") || bVal != aVal {
			seen[k] = true
			changed = append(changed, k)
		}
	}
	for k, bVal := range before {
		aVal, ok := after[k]
		if !ok {
			aVal = hashProtectedSubtree(filepath.Join(cellPath, filepath.FromSlash(k)), true)
		}
		checkKey(k, bVal, aVal)
	}
	for k, aVal := range after {
		bVal, ok := before[k]
		if !ok {
			bVal = "absent"
		}
		checkKey(k, bVal, aVal)
	}
	slices.Sort(changed)
	return changed
}

func hashProtectedSubtree(root string, allowNotDir bool) string {
	info, err := os.Lstat(root)
	if err != nil {
		if os.IsNotExist(err) || (allowNotDir && strings.Contains(strings.ToLower(err.Error()), "not a directory")) {
			return "absent"
		}
		return fmt.Sprintf("error:%v:%d", err, time.Now().UnixNano())
	}
	h := sha256.New()
	if info.Mode()&os.ModeSymlink != 0 {
		target, lErr := os.Readlink(root)
		if lErr != nil {
			return fmt.Sprintf("error:%v:%d", lErr, time.Now().UnixNano())
		}
		fmt.Fprintf(h, "symlink:%s", target)
		return hex.EncodeToString(h.Sum(nil))
	}
	if !info.IsDir() {
		b, rErr := os.ReadFile(root)
		if rErr != nil {
			return fmt.Sprintf("error:%v:%d", rErr, time.Now().UnixNano())
		}
		fmt.Fprintf(h, "file:%o:", info.Mode().Perm())
		h.Write(b)
		return hex.EncodeToString(h.Sum(nil))
	}
	var entries []string
	var walkFailure error
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, wErr error) error {
		if wErr != nil {
			walkFailure = wErr
			return wErr
		}
		rel, rErr := filepath.Rel(root, p)
		if rErr != nil || rel == "." {
			return nil
		}
		entries = append(entries, filepath.ToSlash(rel))
		return nil
	})
	if walkFailure != nil {
		return fmt.Sprintf("error:%v:%d", walkFailure, time.Now().UnixNano())
	}
	slices.Sort(entries)
	for _, rel := range entries {
		full := filepath.Join(root, filepath.FromSlash(rel))
		fi, stErr := os.Lstat(full)
		if stErr != nil {
			return fmt.Sprintf("error:%v:%d", stErr, time.Now().UnixNano())
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			target, lErr := os.Readlink(full)
			if lErr != nil {
				return fmt.Sprintf("error:%v:%d", lErr, time.Now().UnixNano())
			}
			fmt.Fprintf(h, "L:%s->%s\n", rel, target)
			continue
		}
		if fi.IsDir() {
			fmt.Fprintf(h, "D:%s:%o\n", rel, fi.Mode().Perm())
			continue
		}
		b, rErr := os.ReadFile(full)
		if rErr != nil {
			return fmt.Sprintf("error:%v:%d", rErr, time.Now().UnixNano())
		}
		fmt.Fprintf(h, "F:%s:%o:%s\n", rel, fi.Mode().Perm(), sha256Hex(b))
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (s *Service) selectSecondVerifier(prodDel, firstVer port.DelegateAdapter) (port.DelegateAdapter, error) {
	names := make([]string, 0, len(s.delegates))
	for k := range s.delegates {
		names = append(names, k)
	}
	slices.Sort(names)
	// Prefer a verifier whose model family differs from BOTH producer and first verifier.
	for _, k := range names {
		cand := s.delegates[k]
		if k == firstVer.Name() || k == prodDel.Name() {
			continue
		}
		if cand.ModelFamily() != prodDel.ModelFamily() && cand.ModelFamily() != firstVer.ModelFamily() {
			return cand, nil
		}
	}
	// Fallback to any distinct non-producer delegate in a different model family from producer.
	for _, k := range names {
		cand := s.delegates[k]
		if k == firstVer.Name() || k == prodDel.Name() {
			continue
		}
		if cand.ModelFamily() != prodDel.ModelFamily() {
			return cand, nil
		}
	}
	return nil, fmt.Errorf("verify_quorum=2 requires two distinct cross-model verifier delegates (producer=%s, first=%s)", prodDel.Name(), firstVer.Name())
}

func (s *Service) escalateVerifySplitContest(
	ctx context.Context,
	p pact.Pact,
	task pact.Task,
	decID string,
	candidateSHA256 string,
	v1 port.DelegateAdapter, out1 port.RunOutput, pass1 bool,
	v2 port.DelegateAdapter, out2 port.RunOutput, pass2 bool,
) error {
	sum1, sum2 := "", ""
	var cits1, cits2 []string
	if out1.Verdict != nil {
		sum1 = out1.Verdict.Summary
		cits1 = out1.Verdict.Citations
	}
	if out2.Verdict != nil {
		sum2 = out2.Verdict.Summary
		cits2 = out2.Verdict.Citations
	}
	evLines := []string{
		fmt.Sprintf("검증기 #1 (%s / %s): passed=%v — %s", v1.Name(), v1.ModelFamily(), pass1, sum1),
		fmt.Sprintf("검증기 #2 (%s / %s): passed=%v — %s", v2.Name(), v2.ModelFamily(), pass2, sum2),
	}
	if len(cits1) > 0 {
		evLines = append(evLines, fmt.Sprintf("검증기 #1 citations: %s", strings.Join(cits1, ", ")))
	}
	if len(cits2) > 0 {
		evLines = append(evLines, fmt.Sprintf("검증기 #2 citations: %s", strings.Join(cits2, ", ")))
	}
	dec := caseflow.DecisionItem{
		DecisionID:       decID,
		RefID:            task.TaskID,
		TargetSHA256:     candidateSHA256,
		CaseID:           p.CaseID,
		Kind:             caseflow.KindContest,
		RiskTier:         caseflow.DefaultRiskTier(caseflow.KindContest),
		BlockingCase:     true,
		Headline:         fmt.Sprintf("태스크 %s 2인 이종 검증 판정 불일치(1:1) — 관리자 재정 요청", task.TaskID),
		BlockingImpact:   "관리자 재정 전까지 통합 병합 보류",
		TriedAndEvidence: evLines,
		Options: []caseflow.DecisionOption{
			{OptionID: "retry_task", Label: "(권장) 두 검증 지적을 반영해 태스크 재실행", ExpectedOutcome: "CellRunning 복귀", Risk: "추가 토큰 소모"},
			{OptionID: "accept_task_output", Label: "현재 태스크 산출물 채택 승인", ExpectedOutcome: "관문 통과 처리", Risk: "반대 검증기 지적 사항 감수"},
		},
		ApproveOptions: []string{"accept_task_output"},
		SystemActions:  []string{"defer", "abort_case"},
		Recommendation: "retry_task",
	}
	decBytes, _ := json.Marshal(dec)
	mvBytes, _ := json.Marshal(hillMovedPayload{
		From: caseflow.GateChecking, To: caseflow.BlockedOnDecision, ResumeTarget: caseflow.CellRunning,
		Reason: "verify_quorum=2 split verdict",
	})
	_, _ = s.store.AppendCase(ctx, p.CaseID,
		ledger.Event{Type: ledger.DecisionRequested, CaseID: p.CaseID, Zone: p.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: decBytes},
		ledger.Event{Type: ledger.HillMoved, CaseID: p.CaseID, Zone: p.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: mvBytes},
	)
	return fmt.Errorf("%w: task=%s (%s=%v vs %s=%v)", ErrVerifyQuorumSplitContest, task.TaskID, v1.Name(), pass1, v2.Name(), pass2)
}
