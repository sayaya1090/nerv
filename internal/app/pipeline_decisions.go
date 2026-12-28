package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/dossier"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/pact"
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
	IssueSyncError     string            `json:"issue_sync_error,omitempty"`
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
	normConsultWritable, cwErr := archetype.NormalizeConsultWritablePaths(seat.ConsultWritablePaths)
	if cwErr != nil {
		return cwErr
	}
	seat.ConsultWritablePaths = normConsultWritable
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
	if err := s.checkRetiredSeatID(ctx, seat.Zone, seat.SeatID); err != nil {
		return err
	}
	seat.DisplayName = firstNonEmptyStr(strings.TrimSpace(seat.DisplayName), seat.SeatID)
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
		history, starts, conflicts := legacySeatOwners(evs)
		for _, ev := range evs {
			switch ev.Type {
			case ledger.SeatProvisioned:
				var st archetype.Seat
				if err := json.Unmarshal(ev.Data, &st); err != nil {
					return nil, err
				}
				st.DisplayName = firstNonEmptyStr(st.DisplayName, st.SeatID)
				st.PreviousSeatIDs = history[st.SeatID]
				st.SessionStart = starts[st.SeatID]
				st.SessionHomeConflict = conflicts[st.SeatID]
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
		if err := s.resolveDecisionRecordOnly(ctx, c, req.CaseID, req.DecisionID, req.ApprovalOption, req.EvidenceVerification, req.EvidenceTokenSHA256, nil); err != nil {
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
