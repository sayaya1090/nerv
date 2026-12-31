package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

var (
	ErrRemoteNodeProvisionDenied   = errors.New("direct provisioning on a remote node is denied; review and apply on the target node")
	ErrProvisionConfigConflict     = errors.New("external configuration changed since approval; re-approval required without overwriting")
	ErrProvisionSeatIDConflict     = errors.New("seat ID already exists under a different owner or proposal")
	ErrProvisionInProgress         = errors.New("provisioning is already in progress for this proposal")
	ErrOrgProposalNotApproved      = errors.New("organization proposal is not in approved state")
	ErrOrgProposalNotProvisionable = errors.New("organization proposal action_kind is not provision_seat")
	ErrSeatProvisionIncomplete     = errors.New("seat provisioning is incomplete and cannot be used until activation succeeds")
	ErrProvisionWorkspaceNotFound  = errors.New("target workspace does not exist")
)

const (
	OrgProvisionStepPreflight       = "preflight"
	OrgProvisionStepReserveRegister = "reserve_register"
	OrgProvisionStepAssignRoles     = "assign_roles"
	OrgProvisionStepInitActivate    = "init_activate"

	OrgProvisionStateStarted   = "started"
	OrgProvisionStateFailed    = "failed"
	OrgProvisionStateCompleted = "completed"

	defaultOrgProvisionLeaseDuration = 5 * time.Minute
)

// OrgProvisionRoleUpdate describes an approved R&R update on an existing seat during provisioning.
type OrgProvisionRoleUpdate struct {
	SeatID string `json:"seat_id"`
	Before string `json:"before"`
	After  string `json:"after"`
}

// OrgProvisionHooks supplies host persistence/notification callbacks for provisioning execution and recovery.
type OrgProvisionHooks struct {
	PersistWorkspaceSeat func(ctx context.Context, workspaceID, seatID string) error
	NotifyRoleChange     func(ctx context.Context, z zone.Zone, seatID, summary string) error
	AfterStepHook        func(step string) error
	Now                  time.Time
}

// OrgProvisionSnapshot is the immutable approved configuration persisted in `org.provision.started`
// so process restarts can recover unfinished provisions solely from global.jsonl.
type OrgProvisionSnapshot struct {
	SeatID                    string                   `json:"seat_id"`
	ArchetypeID               string                   `json:"archetype_id"`
	Delegate                  string                   `json:"delegate"`
	Model                     string                   `json:"model,omitempty"`
	EndpointProfile           string                   `json:"endpoint_profile,omitempty"`
	RepoID                    string                   `json:"repo_id,omitempty"`
	AreaKey                   string                   `json:"area_key,omitempty"`
	StartDir                  string                   `json:"start_dir,omitempty"`
	Folder                    string                   `json:"folder,omitempty"`
	AllowedNamespaces         []string                 `json:"allowed_namespaces,omitempty"`
	Responsibility            string                   `json:"responsibility"`
	Instructions              string                   `json:"instructions,omitempty"`
	WorkspaceIDs              []string                 `json:"workspace_ids,omitempty"`
	UpdatedExistingRoles      []OrgProvisionRoleUpdate `json:"updated_existing_roles,omitempty"`
	ReferenceCases            []string                 `json:"reference_cases,omitempty"`
	ReferenceArtifacts        []string                 `json:"reference_artifacts,omitempty"`
	ExpectedTeamRolesRevision *int64                   `json:"expected_team_roles_revision,omitempty"`
	Actor                     string                   `json:"actor,omitempty"`
}

// OrgProvisionRequest supplies the approved proposal payload to execute or recover locally.
type OrgProvisionRequest struct {
	ProposalID                string                   `json:"proposal_id"`
	ApprovedVersion           int                      `json:"approved_version"`
	ApprovedHash              string                   `json:"approved_hash"`
	Zone                      zone.Zone                `json:"zone"`
	LocalNodeID               string                   `json:"-"` // Server-owned only; never decoded from HTTP JSON.
	TargetNode                string                   `json:"target_node"`
	SeatID                    string                   `json:"seat_id"`
	ArchetypeID               string                   `json:"archetype_id"`
	Delegate                  string                   `json:"delegate"`
	Model                     string                   `json:"model,omitempty"`
	EndpointProfile           string                   `json:"endpoint_profile,omitempty"`
	RepoID                    string                   `json:"repo_id,omitempty"`
	AreaKey                   string                   `json:"area_key,omitempty"`
	StartDir                  string                   `json:"start_dir,omitempty"`
	Folder                    string                   `json:"folder,omitempty"`
	AllowedNamespaces         []string                 `json:"allowed_namespaces,omitempty"`
	Responsibility            string                   `json:"responsibility"`
	Instructions              string                   `json:"instructions,omitempty"`
	WorkspaceIDs              []string                 `json:"workspace_ids,omitempty"`
	UpdatedExistingRoles      []OrgProvisionRoleUpdate `json:"updated_existing_roles,omitempty"`
	ReferenceCases            []string                 `json:"reference_cases,omitempty"`
	ReferenceArtifacts        []string                 `json:"reference_artifacts,omitempty"`
	ExpectedTeamRolesRevision *int64                   `json:"expected_team_roles_revision,omitempty"`
	Actor                     string                   `json:"actor,omitempty"`
	Now                       time.Time                `json:"-"`
	LeaseDuration             time.Duration            `json:"-"`

	// Optional hooks for persistence/notification/testing.
	PersistWorkspaceSeat func(ctx context.Context, workspaceID, seatID string) error          `json:"-"`
	NotifyRoleChange     func(ctx context.Context, z zone.Zone, seatID, summary string) error `json:"-"`
	AfterStepHook        func(step string) error                                              `json:"-"`
}

// OrgProvisionRecord is the replayed state of a single provisioning execution in global.jsonl.
type OrgProvisionRecord struct {
	ProvisionID       string                `json:"provision_id"`
	ProposalID        string                `json:"proposal_id"`
	ApprovedVersion   int                   `json:"approved_version"`
	ApprovedHash      string                `json:"approved_hash"`
	Zone              zone.Zone             `json:"zone"`
	TargetNode        string                `json:"target_node"`
	CorrelationID     string                `json:"correlation_id"`
	OwnerInstanceID   string                `json:"owner_instance_id,omitempty"`
	LeaseUntil        time.Time             `json:"lease_until,omitempty"`
	SeatID            string                `json:"seat_id"`
	RepoID            string                `json:"repo_id,omitempty"`
	AreaKey           string                `json:"area_key,omitempty"`
	WorkspaceIDs      []string              `json:"workspace_ids,omitempty"`
	State             string                `json:"state"` // "started" | "failed" | "completed"
	CompletedSteps    map[string]string     `json:"completed_steps"`
	AppliedChanges    []string              `json:"applied_changes,omitempty"`
	FailedStep        string                `json:"failed_step,omitempty"`
	LastError         string                `json:"last_error,omitempty"`
	Recoverable       bool                  `json:"recoverable"`
	TeamRolesRevision int64                 `json:"team_roles_revision,omitempty"`
	NotifiedOnce      bool                  `json:"notified_once"`
	DefaultSessionID  string                `json:"default_session_id,omitempty"`
	AppliedAt         time.Time             `json:"applied_at,omitempty"`
	UpdatedAt         time.Time             `json:"updated_at"`
	ApprovedSnapshot  *OrgProvisionSnapshot `json:"approved_snapshot,omitempty"`
}

func localProvisionNodeID(explicit string) string {
	if clean := strings.TrimSpace(explicit); clean != "" {
		return clean
	}
	if hn, err := os.Hostname(); err == nil && strings.TrimSpace(hn) != "" {
		return strings.TrimSpace(hn)
	}
	return "local"
}

func computeProvisionID(proposalID string, version int, hash string) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%d|%s", strings.TrimSpace(proposalID), version, strings.TrimSpace(hash))))
	return "orgprov_" + hex.EncodeToString(sum[:8])
}

func (s *Service) provisionOwnerID() string {
	if strings.TrimSpace(s.instanceID) != "" {
		return strings.TrimSpace(s.instanceID)
	}
	return fmt.Sprintf("pid-%d", os.Getpid())
}

// ExecuteApprovedOrgProposal loads the approved OrgProposal directly from global.jsonl,
// verifies its approval version, config hash, and local node binding, and executes/recovers
// the 4-step local provisioning pipeline strictly from the ledger-approved configuration.
func (s *Service) ExecuteApprovedOrgProposal(ctx context.Context, z zone.Zone, proposalID string, approvedVersion int, actor string, hooks OrgProvisionHooks) (OrgProvisionRecord, error) {
	if !z.Valid() {
		return OrgProvisionRecord{}, zone.ErrInvalidZone
	}
	cleanID := strings.TrimSpace(proposalID)
	if cleanID == "" {
		return OrgProvisionRecord{}, ErrOrgProposalNotFound
	}
	prop, err := s.GetOrgProposal(ctx, z, cleanID)
	if err != nil {
		return OrgProvisionRecord{}, err
	}
	if prop.State != OrgProposalStateApproved || prop.Approval == nil {
		return OrgProvisionRecord{}, fmt.Errorf("%w: state=%q", ErrOrgProposalNotApproved, prop.State)
	}
	if prop.ActionKind != OrgActionProvisionSeat {
		return OrgProvisionRecord{}, fmt.Errorf("%w: action_kind=%q", ErrOrgProposalNotProvisionable, prop.ActionKind)
	}
	if approvedVersion > 0 && prop.Approval.ApprovedVersion != approvedVersion {
		return OrgProvisionRecord{}, fmt.Errorf("%w: requested version %d != approved version %d", ErrStaleProposalApproval, approvedVersion, prop.Approval.ApprovedVersion)
	}
	recomputedHash := ComputeOrgConfigHash(prop.ProposedConfig)
	if recomputedHash != prop.Approval.ApprovedHash {
		return OrgProvisionRecord{}, fmt.Errorf("%w: proposal config hash drifted from approved hash", ErrStaleProposalApproval)
	}
	req := s.provisionRequestFromProposal(prop, actor, hooks)
	return s.ExecuteOrRecoverOrgProvision(ctx, req)
}

func (s *Service) provisionRequestFromProposal(prop OrgProposal, actor string, hooks OrgProvisionHooks) OrgProvisionRequest {
	cfg := prop.ProposedConfig
	wsIDs := slices.Clone(cfg.WorkspaceIDs)
	if len(wsIDs) == 0 && strings.TrimSpace(prop.Scope.WorkspaceID) != "" {
		wsIDs = []string{strings.TrimSpace(prop.Scope.WorkspaceID)}
	}
	roleUpdates := make([]OrgProvisionRoleUpdate, 0, len(cfg.UpdatedExistingRoles))
	for _, ru := range cfg.UpdatedExistingRoles {
		roleUpdates = append(roleUpdates, OrgProvisionRoleUpdate{
			SeatID: ru.SeatID,
			Before: ru.Before,
			After:  ru.After,
		})
	}
	repoID := strings.TrimSpace(cfg.RepoID)
	if repoID == "" && len(prop.Scope.RepoIDs) == 1 {
		repoID = strings.TrimSpace(prop.Scope.RepoIDs[0])
	}
	areaKey := strings.TrimSpace(cfg.AreaKey)
	if areaKey == "" && strings.TrimSpace(cfg.StartDir) != "" {
		s.cfgMu.RLock()
		bounds := s.repoModuleBoundaries[repoID]
		s.cfgMu.RUnlock()
		areaKey = ClassifyRepoArea(strings.TrimSpace(cfg.StartDir), bounds)
	}
	targetNode := strings.TrimSpace(prop.TargetNode)
	if prop.Approval != nil && strings.TrimSpace(prop.Approval.TargetNode) != "" {
		targetNode = strings.TrimSpace(prop.Approval.TargetNode)
	}
	archID := strings.TrimSpace(cfg.ArchetypeID)
	if archID == "" {
		archID = string(archetype.BackendDev)
	}
	return OrgProvisionRequest{
		ProposalID:           prop.ProposalID,
		ApprovedVersion:      prop.Approval.ApprovedVersion,
		ApprovedHash:         prop.Approval.ApprovedHash,
		Zone:                 prop.Scope.Zone,
		LocalNodeID:          localProvisionNodeID(""),
		TargetNode:           targetNode,
		SeatID:               strings.TrimSpace(cfg.SeatID),
		ArchetypeID:          archID,
		Delegate:             strings.TrimSpace(cfg.Delegate),
		Model:                strings.TrimSpace(cfg.Model),
		EndpointProfile:      strings.TrimSpace(cfg.EndpointProfile),
		RepoID:               repoID,
		AreaKey:              areaKey,
		StartDir:             strings.TrimSpace(cfg.StartDir),
		Folder:               strings.TrimSpace(cfg.Folder),
		Responsibility:       strings.TrimSpace(cfg.Responsibility),
		Instructions:         strings.TrimSpace(cfg.Instructions),
		WorkspaceIDs:         wsIDs,
		UpdatedExistingRoles: roleUpdates,
		ReferenceCases:       slices.Clone(cfg.ReferenceCases),
		ReferenceArtifacts:   slices.Clone(cfg.ReferenceArtifacts),
		Actor:                strings.TrimSpace(actor),
		Now:                  hooks.Now,
		PersistWorkspaceSeat: hooks.PersistWorkspaceSeat,
		NotifyRoleChange:     hooks.NotifyRoleChange,
		AfterStepHook:        hooks.AfterStepHook,
	}
}

// RecoverIncompleteOrgProvisions scans all zones on startup and automatically resumes
// any recoverable unfinished provisioning executions whose previous lease has expired.
func (s *Service) RecoverIncompleteOrgProvisions(ctx context.Context, hooks OrgProvisionHooks) ([]OrgProvisionRecord, error) {
	now := hooks.Now.UTC()
	if now.IsZero() {
		now = time.Now().UTC()
	}
	var recovered []OrgProvisionRecord
	var firstErr error
	for _, z := range []zone.Zone{zone.Secure, zone.Open} {
		list, err := s.ListOrgProvisions(ctx, z)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		seenApproved := make(map[string]bool, len(list))
		for _, rec := range list {
			seenApproved[fmt.Sprintf("%s:v%d", rec.ProposalID, rec.ApprovedVersion)] = true
			if rec.State == OrgProvisionStateCompleted || !rec.Recoverable {
				continue
			}
			// Respect an active lease held by a different live instance.
			if rec.State == OrgProvisionStateStarted && rec.OwnerInstanceID != "" && rec.OwnerInstanceID != s.provisionOwnerID() && now.Before(rec.LeaseUntil) {
				continue
			}
			var out OrgProvisionRecord
			var rErr error
			if rec.ApprovedSnapshot != nil {
				snap := rec.ApprovedSnapshot
				out, rErr = s.ExecuteOrRecoverOrgProvision(ctx, OrgProvisionRequest{
					ProposalID:                rec.ProposalID,
					ApprovedVersion:           rec.ApprovedVersion,
					ApprovedHash:              rec.ApprovedHash,
					Zone:                      rec.Zone,
					LocalNodeID:               localProvisionNodeID(""),
					TargetNode:                rec.TargetNode,
					SeatID:                    snap.SeatID,
					ArchetypeID:               snap.ArchetypeID,
					Delegate:                  snap.Delegate,
					Model:                     snap.Model,
					EndpointProfile:           snap.EndpointProfile,
					RepoID:                    snap.RepoID,
					AreaKey:                   snap.AreaKey,
					StartDir:                  snap.StartDir,
					Folder:                    snap.Folder,
					AllowedNamespaces:         slices.Clone(snap.AllowedNamespaces),
					Responsibility:            snap.Responsibility,
					Instructions:              snap.Instructions,
					WorkspaceIDs:              slices.Clone(snap.WorkspaceIDs),
					UpdatedExistingRoles:      slices.Clone(snap.UpdatedExistingRoles),
					ReferenceCases:            slices.Clone(snap.ReferenceCases),
					ReferenceArtifacts:        slices.Clone(snap.ReferenceArtifacts),
					ExpectedTeamRolesRevision: snap.ExpectedTeamRolesRevision,
					Actor:                     snap.Actor,
					Now:                       now,
					PersistWorkspaceSeat:      hooks.PersistWorkspaceSeat,
					NotifyRoleChange:          hooks.NotifyRoleChange,
					AfterStepHook:             hooks.AfterStepHook,
				})
			} else {
				out, rErr = s.ExecuteApprovedOrgProposal(ctx, rec.Zone, rec.ProposalID, rec.ApprovedVersion, "startup-recovery", hooks)
			}
			if rErr != nil && firstErr == nil {
				firstErr = rErr
			}
			if out.ProvisionID != "" {
				recovered = append(recovered, out)
			}
		}

		// Also recover approved provision_seat proposals that have never started provisioning
		// (e.g. crash between org.proposal.approved and org.provision.started).
		proposals, pErr := s.ListOrgProposals(ctx, z, "", true)
		if pErr != nil {
			if firstErr == nil {
				firstErr = pErr
			}
			continue
		}
		localNode := localProvisionNodeID("")
		for _, prop := range proposals {
			if prop.State != OrgProposalStateApproved || prop.ActionKind != OrgActionProvisionSeat || prop.Approval == nil {
				continue
			}
			key := fmt.Sprintf("%s:v%d", prop.ProposalID, prop.Approval.ApprovedVersion)
			if seenApproved[key] {
				continue
			}
			targetNode := strings.TrimSpace(prop.TargetNode)
			if strings.TrimSpace(prop.Approval.TargetNode) != "" {
				targetNode = strings.TrimSpace(prop.Approval.TargetNode)
			}
			if targetNode != "" && targetNode != localNode {
				continue
			}
			out, rErr := s.ExecuteApprovedOrgProposal(ctx, z, prop.ProposalID, prop.Approval.ApprovedVersion, "startup-recovery", hooks)
			if rErr != nil && firstErr == nil {
				firstErr = rErr
			}
			if out.ProvisionID != "" {
				recovered = append(recovered, out)
			}
		}
	}
	return recovered, firstErr
}

// ExecuteOrRecoverOrgProvision executes a 4-step crash-recoverable local seat provisioning
// backed solely by global.jsonl (AppendGlobalIfSeq CAS + cross-process lease + per-step idempotency keys).
func (s *Service) ExecuteOrRecoverOrgProvision(ctx context.Context, req OrgProvisionRequest) (OrgProvisionRecord, error) {
	if !req.Zone.Valid() {
		return OrgProvisionRecord{}, zone.ErrInvalidZone
	}
	localNode := localProvisionNodeID(req.LocalNodeID)
	targetNode := strings.TrimSpace(req.TargetNode)
	if targetNode == "" {
		targetNode = localNode
	}
	if targetNode != localNode {
		return OrgProvisionRecord{}, fmt.Errorf("%w: target=%q local=%q", ErrRemoteNodeProvisionDenied, targetNode, localNode)
	}
	if strings.TrimSpace(req.ProposalID) == "" || req.ApprovedVersion <= 0 || strings.TrimSpace(req.SeatID) == "" {
		return OrgProvisionRecord{}, errors.New("proposal_id, approved_version, and seat_id are required")
	}
	now := req.Now.UTC()
	if now.IsZero() {
		now = time.Now().UTC()
	}
	leaseDur := req.LeaseDuration
	if leaseDur <= 0 {
		leaseDur = defaultOrgProvisionLeaseDuration
	}
	ownerID := s.provisionOwnerID()

	provID := computeProvisionID(req.ProposalID, req.ApprovedVersion, req.ApprovedHash)
	corrID := fmt.Sprintf("%s:v%d", strings.TrimSpace(req.ProposalID), req.ApprovedVersion)

	// Normalize area_key when repo_id + start_dir are present.
	areaKey := strings.TrimSpace(req.AreaKey)
	if areaKey == "" && strings.TrimSpace(req.StartDir) != "" {
		s.cfgMu.RLock()
		bounds := s.repoModuleBoundaries[strings.TrimSpace(req.RepoID)]
		s.cfgMu.RUnlock()
		areaKey = ClassifyRepoArea(strings.TrimSpace(req.StartDir), bounds)
	}

	// Serialize local provisioning attempts in-process and use AppendGlobalIfSeq for cross-process CAS.
	s.proposalMu.Lock()
	defer s.proposalMu.Unlock()

	rec, lastSeq, err := s.replayOrgProvisionLocked(ctx, req.Zone, provID)
	if err != nil {
		return OrgProvisionRecord{}, err
	}
	if rec != nil && rec.State == OrgProvisionStateCompleted {
		return *rec, nil
	}

	snapshot := &OrgProvisionSnapshot{
		SeatID:                    strings.TrimSpace(req.SeatID),
		ArchetypeID:               strings.TrimSpace(req.ArchetypeID),
		Delegate:                  strings.TrimSpace(req.Delegate),
		Model:                     strings.TrimSpace(req.Model),
		EndpointProfile:           strings.TrimSpace(req.EndpointProfile),
		RepoID:                    strings.TrimSpace(req.RepoID),
		AreaKey:                   areaKey,
		StartDir:                  strings.TrimSpace(req.StartDir),
		Folder:                    strings.TrimSpace(req.Folder),
		AllowedNamespaces:         slices.Clone(req.AllowedNamespaces),
		Responsibility:            strings.TrimSpace(req.Responsibility),
		Instructions:              strings.TrimSpace(req.Instructions),
		WorkspaceIDs:              slices.Clone(req.WorkspaceIDs),
		UpdatedExistingRoles:      slices.Clone(req.UpdatedExistingRoles),
		ReferenceCases:            slices.Clone(req.ReferenceCases),
		ReferenceArtifacts:        slices.Clone(req.ReferenceArtifacts),
		ExpectedTeamRolesRevision: req.ExpectedTeamRolesRevision,
		Actor:                     strings.TrimSpace(req.Actor),
	}

	if rec == nil {
		// Claim execution atomically via AppendGlobalIfSeq so double-approvals execute at most once.
		startPayload := OrgProvisionRecord{
			ProvisionID:      provID,
			ProposalID:       strings.TrimSpace(req.ProposalID),
			ApprovedVersion:  req.ApprovedVersion,
			ApprovedHash:     strings.TrimSpace(req.ApprovedHash),
			Zone:             req.Zone,
			TargetNode:       targetNode,
			CorrelationID:    corrID,
			OwnerInstanceID:  ownerID,
			LeaseUntil:       now.Add(leaseDur),
			SeatID:           strings.TrimSpace(req.SeatID),
			RepoID:           strings.TrimSpace(req.RepoID),
			AreaKey:          areaKey,
			WorkspaceIDs:     slices.Clone(req.WorkspaceIDs),
			State:            OrgProvisionStateStarted,
			CompletedSteps:   make(map[string]string),
			Recoverable:      true,
			UpdatedAt:        now,
			ApprovedSnapshot: snapshot,
		}
		raw, _ := json.Marshal(startPayload)
		ev := ledger.Event{
			Type: ledger.OrgProvisionStarted,
			Zone: req.Zone,
			TS:   now,
			Data: raw,
		}
		if err := s.appendGlobalCAS(ctx, req.Zone, lastSeq, ev); err != nil {
			if errors.Is(err, port.ErrLedgerSeqConflict) {
				if again, _, rErr := s.replayOrgProvisionLocked(ctx, req.Zone, provID); rErr == nil && again != nil {
					if again.State == OrgProvisionStateCompleted {
						return *again, nil
					}
					return *again, ErrProvisionInProgress
				}
			}
			return OrgProvisionRecord{}, err
		}
		rec = &startPayload
	} else {
		// Cross-process execution lease guard: another live process currently owns this started execution.
		if rec.State == OrgProvisionStateStarted && rec.OwnerInstanceID != "" && rec.OwnerInstanceID != ownerID && now.Before(rec.LeaseUntil) {
			return *rec, ErrProvisionInProgress
		}
		// Reclaim lease atomically via AppendGlobalIfSeq before resuming.
		rec.State = OrgProvisionStateStarted
		rec.OwnerInstanceID = ownerID
		rec.LeaseUntil = now.Add(leaseDur)
		if rec.RepoID == "" {
			rec.RepoID = strings.TrimSpace(req.RepoID)
		}
		if rec.AreaKey == "" {
			rec.AreaKey = areaKey
		}
		if rec.ApprovedSnapshot == nil {
			rec.ApprovedSnapshot = snapshot
		}
		rec.UpdatedAt = now
		raw, _ := json.Marshal(rec)
		ev := ledger.Event{
			Type: ledger.OrgProvisionStarted,
			Zone: req.Zone,
			TS:   now,
			Data: raw,
		}
		if err := s.appendGlobalCAS(ctx, req.Zone, lastSeq, ev); err != nil {
			if errors.Is(err, port.ErrLedgerSeqConflict) {
				return *rec, ErrProvisionInProgress
			}
			return OrgProvisionRecord{}, err
		}
	}

	// A former owner must never publish progress after takeover. Recheck the
	// lease and commit against the same ledger sequence, including terminal writes.
	ctx, cancelWork := context.WithCancelCause(ctx)
	defer cancelWork(nil)
	clockNow := func() time.Time {
		if !req.Now.IsZero() {
			return now
		}
		return time.Now().UTC()
	}
	appendOwned := func(ev ledger.Event) error {
		for attempt := 0; attempt < 4; attempt++ {
			if err := context.Cause(ctx); err != nil {
				return err
			}
			latest, seq, err := s.replayOrgProvisionLocked(ctx, req.Zone, provID)
			if err != nil {
				return err
			}
			if latest == nil || latest.State != OrgProvisionStateStarted || latest.OwnerInstanceID != ownerID || !clockNow().Before(latest.LeaseUntil) {
				return ErrProvisionInProgress
			}
			if err = s.appendGlobalCAS(ctx, req.Zone, seq, ev); !errors.Is(err, port.ErrLedgerSeqConflict) {
				return err
			}
		}
		return ErrProvisionInProgress
	}
	failStep := func(step string, stepErr error, recoverable bool) (OrgProvisionRecord, error) {
		rec.State = OrgProvisionStateFailed
		rec.FailedStep = step
		rec.LastError = stepErr.Error()
		rec.Recoverable = recoverable
		rec.UpdatedAt = now
		raw, _ := json.Marshal(map[string]any{
			"provision_id":    rec.ProvisionID,
			"proposal_id":     rec.ProposalID,
			"step":            step,
			"error":           stepErr.Error(),
			"applied_changes": rec.AppliedChanges,
			"recoverable":     recoverable,
		})
		if err := appendOwned(ledger.Event{
			Type: ledger.OrgProvisionFailed,
			Zone: req.Zone,
			TS:   now,
			Data: raw,
		}); err != nil {
			return *rec, errors.Join(stepErr, err)
		}
		return *rec, stepErr
	}

	var leaseMu sync.Mutex
	renewLeaseCAS := func(step, idemKey string) error {
		leaseMu.Lock()
		defer leaseMu.Unlock()
		for attempt := 0; attempt < 4; attempt++ {
			latest, curSeq, rErr := s.replayOrgProvisionLocked(ctx, req.Zone, provID)
			if rErr != nil {
				return rErr
			}
			if latest == nil || latest.State != OrgProvisionStateStarted || latest.OwnerInstanceID != ownerID || !clockNow().Before(latest.LeaseUntil) {
				return ErrProvisionInProgress
			}
			stepTS := now
			if req.Now.IsZero() {
				stepTS = time.Now().UTC()
			}
			nextLease := stepTS.Add(leaseDur)
			raw, _ := json.Marshal(map[string]any{
				"provision_id":      rec.ProvisionID,
				"step":              step,
				"idempotency_key":   idemKey,
				"owner_instance_id": ownerID,
				"lease_until":       nextLease,
			})
			err := s.appendGlobalCAS(ctx, req.Zone, curSeq, ledger.Event{
				Type: ledger.OrgProvisionStepStarted,
				Zone: req.Zone,
				TS:   stepTS,
				Data: raw,
			})
			if err == nil {
				rec.OwnerInstanceID = ownerID
				rec.LeaseUntil = nextLease
				rec.UpdatedAt = stepTS
				return nil
			}
			if !errors.Is(err, port.ErrLedgerSeqConflict) {
				return err
			}
		}
		return ErrProvisionInProgress
	}

	startStepHeartbeat := func(step, idemKey string) func() {
		hbInterval := leaseDur / 3
		if hbInterval < 25*time.Millisecond {
			hbInterval = 25 * time.Millisecond
		}
		stopCh := make(chan struct{})
		doneCh := make(chan struct{})
		go func() {
			defer close(doneCh)
			ticker := time.NewTicker(hbInterval)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-stopCh:
					return
				case <-ticker.C:
					if err := renewLeaseCAS(step, idemKey+":heartbeat"); err != nil {
						cancelWork(err)
						return
					}
				}
			}
		}()
		var once sync.Once
		return func() {
			once.Do(func() {
				close(stopCh)
				<-doneCh
			})
		}
	}

	recordStepStarted := func(step, idemKey string) error {
		return renewLeaseCAS(step, idemKey)
	}

	recordStepCompleted := func(step, idemKey, evidence string, appliedChange string) error {
		if appliedChange != "" && !slices.Contains(rec.AppliedChanges, appliedChange) {
			rec.AppliedChanges = append(rec.AppliedChanges, appliedChange)
		}
		if rec.CompletedSteps == nil {
			rec.CompletedSteps = make(map[string]string)
		}
		rec.CompletedSteps[step] = evidence
		rec.UpdatedAt = now
		raw, _ := json.Marshal(map[string]any{
			"provision_id":        rec.ProvisionID,
			"step":                step,
			"idempotency_key":     idemKey,
			"evidence":            evidence,
			"applied_changes":     rec.AppliedChanges,
			"team_roles_revision": rec.TeamRolesRevision,
			"notified_once":       rec.NotifiedOnce,
			"default_session_id":  rec.DefaultSessionID,
		})
		err := appendOwned(ledger.Event{
			Type: ledger.OrgProvisionStepCompleted,
			Zone: req.Zone,
			TS:   now,
			Data: raw,
		})
		return err
	}

	// Step 1: Preflight
	if _, done := rec.CompletedSteps[OrgProvisionStepPreflight]; !done {
		idem := provID + ":" + OrgProvisionStepPreflight
		if err := recordStepStarted(OrgProvisionStepPreflight, idem); err != nil {
			return *rec, err
		}
		stopHB := startStepHeartbeat(OrgProvisionStepPreflight, idem)
		preErr := s.runProvisionPreflight(ctx, req, corrID)
		stopHB()
		if cause := context.Cause(ctx); cause != nil {
			return *rec, cause
		}
		if preErr != nil {
			return failStep(OrgProvisionStepPreflight, preErr, !errors.Is(preErr, ErrProvisionConfigConflict) && !errors.Is(preErr, ErrProvisionSeatIDConflict))
		}
		if err := recordStepCompleted(OrgProvisionStepPreflight, idem, "preflight_ok", ""); err != nil {
			return *rec, err
		}
		if req.AfterStepHook != nil {
			if hErr := req.AfterStepHook(OrgProvisionStepPreflight); hErr != nil {
				return *rec, hErr
			}
		}
	}

	// Step 2: Reserve & Register seat via standard ProvisionSeat path (reusing if already registered with corrID)
	if _, done := rec.CompletedSteps[OrgProvisionStepReserveRegister]; !done {
		idem := provID + ":" + OrgProvisionStepReserveRegister
		if err := recordStepStarted(OrgProvisionStepReserveRegister, idem); err != nil {
			return *rec, err
		}
		stopHB := startStepHeartbeat(OrgProvisionStepReserveRegister, idem)
		evid, err := s.runProvisionReserveRegister(ctx, req, corrID)
		stopHB()
		if cause := context.Cause(ctx); cause != nil {
			return *rec, cause
		}
		if err != nil {
			return failStep(OrgProvisionStepReserveRegister, err, !errors.Is(err, ErrProvisionSeatIDConflict))
		}
		if err := recordStepCompleted(OrgProvisionStepReserveRegister, idem, evid, "seat:"+req.SeatID); err != nil {
			return *rec, err
		}
		if req.AfterStepHook != nil {
			if hErr := req.AfterStepHook(OrgProvisionStepReserveRegister); hErr != nil {
				return *rec, hErr
			}
		}
	}

	// Step 3: Workspace assignment & TeamRoles synchronization (+ single notification)
	assignDone := false
	if _, done := rec.CompletedSteps[OrgProvisionStepAssignRoles]; done {
		assignDone = s.allWorkspacesHaveSeat(req.WorkspaceIDs, req.SeatID)
	}
	if !assignDone {
		idem := provID + ":" + OrgProvisionStepAssignRoles
		if err := recordStepStarted(OrgProvisionStepAssignRoles, idem); err != nil {
			return *rec, err
		}
		stopHB := startStepHeartbeat(OrgProvisionStepAssignRoles, idem)
		evid, err := s.runProvisionAssignRoles(ctx, req, rec)
		stopHB()
		if cause := context.Cause(ctx); cause != nil {
			return *rec, cause
		}
		if err != nil {
			return failStep(OrgProvisionStepAssignRoles, err, !errors.Is(err, ErrProvisionWorkspaceNotFound))
		}
		if err := recordStepCompleted(OrgProvisionStepAssignRoles, idem, evid, "roles_and_workspaces"); err != nil {
			return *rec, err
		}
		if req.AfterStepHook != nil {
			if hErr := req.AfterStepHook(OrgProvisionStepAssignRoles); hErr != nil {
				return *rec, hErr
			}
		}
	}

	// Step 4: Initialize & Activate (verify seat, delegate, reference access, default session, emit completed)
	if _, done := rec.CompletedSteps[OrgProvisionStepInitActivate]; !done {
		idem := provID + ":" + OrgProvisionStepInitActivate
		if err := recordStepStarted(OrgProvisionStepInitActivate, idem); err != nil {
			return *rec, err
		}
		stopHB := startStepHeartbeat(OrgProvisionStepInitActivate, idem)
		actErr := s.runProvisionInitActivate(ctx, req, rec)
		stopHB()
		if cause := context.Cause(ctx); cause != nil {
			return *rec, cause
		}
		if actErr != nil {
			return failStep(OrgProvisionStepInitActivate, actErr, true)
		}
		if err := recordStepCompleted(OrgProvisionStepInitActivate, idem, "activated:"+rec.DefaultSessionID, "activated:"+req.SeatID); err != nil {
			return *rec, err
		}
		if req.AfterStepHook != nil {
			if hErr := req.AfterStepHook(OrgProvisionStepInitActivate); hErr != nil {
				return *rec, hErr
			}
		}
	}

	// Emit single org.provision.completed event carrying target repo_id, area_key, and applied_at.
	rec.State = OrgProvisionStateCompleted
	rec.FailedStep = ""
	rec.LastError = ""
	rec.Recoverable = false
	rec.AppliedAt = clockNow()
	rec.UpdatedAt = rec.AppliedAt
	compRaw, _ := json.Marshal(rec)
	if err := appendOwned(ledger.Event{
		Type: ledger.OrgProvisionCompleted,
		Zone: req.Zone,
		TS:   rec.AppliedAt,
		Data: compRaw,
	}); err != nil {
		return *rec, err
	}
	return *rec, nil
}

func (s *Service) runProvisionPreflight(ctx context.Context, req OrgProvisionRequest, corrID string) error {
	if _, ok := archetype.Lookup(archetype.ID(req.ArchetypeID)); !ok {
		return fmt.Errorf("unknown archetype %q", req.ArchetypeID)
	}
	seats, err := s.ListSeats(ctx, req.Zone)
	if err != nil {
		return err
	}
	if existing, exists := seats[req.SeatID]; exists {
		if !seatMatchesCorrelation(existing, corrID) {
			return fmt.Errorf("%w: seat %q already registered", ErrProvisionSeatIDConflict, req.SeatID)
		}
	}
	if req.ExpectedTeamRolesRevision != nil && s.stateRoot != "" {
		curRoles, rErr := s.TeamRoles(req.Zone)
		if rErr != nil {
			return rErr
		}
		if curRoles.Revision != *req.ExpectedTeamRolesRevision {
			return fmt.Errorf("%w: team_roles revision %d != expected %d", ErrProvisionConfigConflict, curRoles.Revision, *req.ExpectedTeamRolesRevision)
		}
	}
	s.cfgMu.RLock()
	repos := s.repos
	endpoints := s.endpoints
	workspaces := s.workspaces
	s.cfgMu.RUnlock()
	if req.RepoID != "" && len(repos) > 0 {
		if _, ok := repos[req.RepoID]; !ok {
			return fmt.Errorf("repo_id %q is not registered", req.RepoID)
		}
	}
	for _, wsID := range req.WorkspaceIDs {
		cleanWS := strings.TrimSpace(wsID)
		if cleanWS == "" {
			continue
		}
		if _, ok := workspaces[cleanWS]; !ok {
			return fmt.Errorf("%w: %q", ErrProvisionWorkspaceNotFound, cleanWS)
		}
	}
	if req.EndpointProfile != "" && len(endpoints) > 0 {
		found := false
		for _, ep := range endpoints {
			if ep.Name == req.EndpointProfile && ep.Zone == req.Zone {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("endpoint_profile %q is unavailable for zone %q", req.EndpointProfile, req.Zone)
		}
	}
	return nil
}

func seatMatchesCorrelation(st archetype.Seat, corrID string) bool {
	marker := "[nerv-provision:" + corrID + "]"
	return strings.Contains(st.Instructions, marker)
}

func (s *Service) runProvisionReserveRegister(ctx context.Context, req OrgProvisionRequest, corrID string) (string, error) {
	seats, err := s.ListSeats(ctx, req.Zone)
	if err != nil {
		return "", err
	}
	if existing, exists := seats[req.SeatID]; exists {
		if seatMatchesCorrelation(existing, corrID) {
			return "reused_seat:" + req.SeatID, nil
		}
		return "", fmt.Errorf("%w: seat %q owned by another registration", ErrProvisionSeatIDConflict, req.SeatID)
	}

	s.cfgMu.RLock()
	var ep zone.EndpointProfile
	for _, cand := range s.endpoints {
		if cand.Name == req.EndpointProfile && cand.Zone == req.Zone {
			ep = cand
			break
		}
	}
	s.cfgMu.RUnlock()
	if ep.Name == "" {
		ep = zone.EndpointProfile{Name: req.EndpointProfile, Zone: req.Zone, ApprovedForSecure: req.Zone == zone.Secure}
	}

	marker := "[nerv-provision:" + corrID + "]"
	inst := strings.TrimSpace(req.Instructions)
	if !strings.Contains(inst, marker) {
		if inst != "" {
			inst += "\n\n"
		}
		inst += marker
	}
	ns := slices.Clone(req.AllowedNamespaces)
	if len(ns) == 0 {
		ns = []string{"services/" + strings.TrimSpace(req.SeatID) + "/**"}
	}
	seat := archetype.Seat{
		SeatID:            strings.TrimSpace(req.SeatID),
		ArchetypeID:       archetype.ID(strings.TrimSpace(req.ArchetypeID)),
		Zone:              req.Zone,
		Delegate:          strings.TrimSpace(req.Delegate),
		EndpointProfile:   strings.TrimSpace(req.EndpointProfile),
		Model:             strings.TrimSpace(req.Model),
		RepoID:            strings.TrimSpace(req.RepoID),
		StartDir:          strings.TrimSpace(req.StartDir),
		Folder:            strings.TrimSpace(req.Folder),
		AllowedNamespaces: ns,
		Responsibility:    strings.TrimSpace(req.Responsibility),
		Instructions:      inst,
	}
	if err := context.Cause(ctx); err != nil {
		return "", err
	}
	if err := s.ProvisionSeat(ctx, seat, ep); err != nil {
		return "", err
	}
	return "registered_seat:" + seat.SeatID, nil
}

func (s *Service) allWorkspacesHaveSeat(wsIDs []string, seatID string) bool {
	if len(wsIDs) == 0 {
		return true
	}
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	for _, id := range wsIDs {
		clean := strings.TrimSpace(id)
		if clean == "" {
			continue
		}
		ws, ok := s.workspaces[clean]
		if !ok || !slices.Contains(ws.Seats, seatID) {
			return false
		}
	}
	return true
}

func (s *Service) runProvisionAssignRoles(ctx context.Context, req OrgProvisionRequest, rec *OrgProvisionRecord) (string, error) {
	// 1. Assign seat to requested workspaces idempotently; fail explicitly if any workspace does not exist.
	if len(req.WorkspaceIDs) > 0 {
		s.cfgMu.Lock()
		if s.workspaces == nil {
			s.workspaces = make(map[string]workspace.Workspace)
		}
		for _, wsID := range req.WorkspaceIDs {
			cleanWS := strings.TrimSpace(wsID)
			if cleanWS == "" {
				continue
			}
			ws, ok := s.workspaces[cleanWS]
			if !ok {
				s.cfgMu.Unlock()
				return "", fmt.Errorf("%w: %q", ErrProvisionWorkspaceNotFound, cleanWS)
			}
			if !slices.Contains(ws.Seats, req.SeatID) {
				ws.Seats = append(ws.Seats, req.SeatID)
				s.workspaces[cleanWS] = ws
				s.connectorRevision++
			}
		}
		s.cfgMu.Unlock()

		if req.PersistWorkspaceSeat != nil {
			for _, wsID := range req.WorkspaceIDs {
				if cleanWS := strings.TrimSpace(wsID); cleanWS != "" {
					if err := context.Cause(ctx); err != nil {
						return "", err
					}
					if err := req.PersistWorkspaceSeat(ctx, cleanWS, req.SeatID); err != nil {
						return "", err
					}
				}
			}
		}
	}

	// 2. Synchronize TeamRoles roster (if stateRoot is configured) without ignoring errors.
	if s.stateRoot != "" && strings.TrimSpace(req.Responsibility) != "" {
		curRoles, err := s.TeamRoles(req.Zone)
		if err != nil {
			return "", err
		}
		alreadySynced := false
		for _, line := range strings.Split(curRoles.Text, "\n") {
			sid, duty, ok := strings.Cut(line, "|")
			if ok && strings.TrimSpace(sid) == req.SeatID && strings.TrimSpace(duty) == strings.TrimSpace(req.Responsibility) {
				alreadySynced = true
				break
			}
		}
		if !alreadySynced {
			var lines []string
			for _, line := range strings.Split(curRoles.Text, "\n") {
				trimmed := strings.TrimSpace(line)
				if trimmed == "" {
					continue
				}
				sid, duty, ok := strings.Cut(trimmed, "|")
				if ok {
					cleanSID := strings.TrimSpace(sid)
					cleanDuty := strings.TrimSpace(duty)
					for _, upd := range req.UpdatedExistingRoles {
						if cleanSID == strings.TrimSpace(upd.SeatID) && (upd.Before == "" || cleanDuty == strings.TrimSpace(upd.Before)) {
							cleanDuty = strings.TrimSpace(upd.After)
						}
					}
					lines = append(lines, cleanSID+" | "+cleanDuty)
				}
			}
			lines = append(lines, strings.TrimSpace(req.SeatID)+" | "+strings.TrimSpace(req.Responsibility))
			nextRoles := TeamRoles{
				Revision: curRoles.Revision,
				Text:     strings.Join(lines, "\n"),
			}
			if err := context.Cause(ctx); err != nil {
				return "", err
			}
			if err := s.SaveTeamRoles(ctx, req.Zone, nextRoles); err != nil {
				return "", err
			}
			if afterRoles, aErr := s.TeamRoles(req.Zone); aErr == nil {
				rec.TeamRolesRevision = afterRoles.Revision
			}
		} else {
			rec.TeamRolesRevision = curRoles.Revision
		}
	}

	// 3. Emit role-change notification at most once across crash/recovery cycles.
	if !rec.NotifiedOnce && req.NotifyRoleChange != nil {
		summary := fmt.Sprintf("Provisioned seat %s (%s)", req.SeatID, strings.TrimSpace(req.Responsibility))
		if err := context.Cause(ctx); err != nil {
			return "", err
		}
		if err := req.NotifyRoleChange(ctx, req.Zone, req.SeatID, summary); err != nil {
			return "", err
		}
		rec.NotifiedOnce = true
	}
	return fmt.Sprintf("roles_rev:%d", rec.TeamRolesRevision), nil
}

func (s *Service) runProvisionInitActivate(ctx context.Context, req OrgProvisionRequest, rec *OrgProvisionRecord) error {
	// 1. Confirm the seat is actually registered and resolvable in the target zone.
	seats, err := s.ListSeats(ctx, req.Zone)
	if err != nil {
		return fmt.Errorf("verify registered seat: %w", err)
	}
	st, ok := seats[strings.TrimSpace(req.SeatID)]
	if !ok {
		return fmt.Errorf("registered seat %q not found during activation", req.SeatID)
	}
	// 2. Verify delegate runtime availability when delegates are configured on this node.
	s.cfgMu.RLock()
	hasDelegates := len(s.delegates) > 0
	_, delOK := s.delegates[strings.TrimSpace(st.Delegate)]
	s.cfgMu.RUnlock()
	if hasDelegates && strings.TrimSpace(st.Delegate) != "" && !delOK {
		return fmt.Errorf("delegate %q is not registered on this node for session initialization", st.Delegate)
	}
	// 3. Verify reference cases are readable within the seat's zone.
	for _, cid := range req.ReferenceCases {
		cleanCID := strings.TrimSpace(cid)
		if cleanCID == "" {
			continue
		}
		c, err := s.LoadCase(ctx, cleanCID)
		if err != nil {
			return fmt.Errorf("reference case %q unavailable: %w", cleanCID, err)
		}
		if req.Zone == zone.Open && c.Zone != zone.Open {
			return fmt.Errorf("reference case %q is outside open zone", cleanCID)
		}
	}
	// 4. Verify reference /hub artifacts are visible within the seat's zone when artifact store is wired.
	if len(req.ReferenceArtifacts) > 0 && s.artifacts != nil {
		visible, aErr := s.artifacts.ListVisible(ctx, req.Zone)
		if aErr != nil {
			return fmt.Errorf("reference artifact check failed: %w", aErr)
		}
		visSet := map[string]bool{}
		for _, a := range visible {
			visSet[strings.TrimSpace(a.ArtifactURI)] = true
		}
		for _, uri := range req.ReferenceArtifacts {
			cleanURI := strings.TrimSpace(uri)
			if cleanURI != "" && !visSet[cleanURI] {
				return fmt.Errorf("reference artifact %q is not accessible in zone %q", cleanURI, req.Zone)
			}
		}
	}
	rec.DefaultSessionID = "seat-" + strings.TrimSpace(req.SeatID)
	return nil
}

// ListOrgProvisions replays all org.provision.* records from global.jsonl for readerZone.
func (s *Service) ListOrgProvisions(ctx context.Context, readerZone zone.Zone) ([]OrgProvisionRecord, error) {
	if !readerZone.Valid() {
		return nil, zone.ErrInvalidZone
	}
	byID, _, err := s.replayAllOrgProvisionsLocked(ctx, readerZone)
	if err != nil {
		return nil, err
	}
	out := make([]OrgProvisionRecord, 0, len(byID))
	for _, r := range byID {
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b OrgProvisionRecord) int {
		if !a.UpdatedAt.Equal(b.UpdatedAt) {
			if a.UpdatedAt.After(b.UpdatedAt) {
				return -1
			}
			return 1
		}
		return strings.Compare(a.ProvisionID, b.ProvisionID)
	})
	return out, nil
}

// IsSeatProvisionIncomplete reports whether seatID has an unfinished (started/failed) provisioning record
// owned by the same provisioning correlation ID, blocking conversation, case assignment, autonomous execution,
// auto-assignment, and peer discovery until activation completes.
// Pre-existing healthy seats with a different (or absent) correlation ID are NOT blocked if a conflicting proposal fails.
// Ledger/seat read errors fail closed (return true).
func (s *Service) IsSeatProvisionIncomplete(ctx context.Context, z zone.Zone, seatID string) bool {
	cleanSeat := strings.TrimSpace(seatID)
	if !z.Valid() || cleanSeat == "" {
		return false
	}
	byID, _, err := s.replayAllOrgProvisionsLocked(ctx, z)
	if err != nil {
		return true
	}
	var pending []OrgProvisionRecord
	for _, r := range byID {
		if r.SeatID == cleanSeat && r.State != OrgProvisionStateCompleted {
			pending = append(pending, r)
		}
	}
	if len(pending) == 0 {
		return false
	}
	seats, err := s.ListSeats(ctx, z)
	if err != nil {
		return true
	}
	existing, exists := seats[cleanSeat]
	for _, r := range pending {
		if exists && r.CorrelationID != "" && !seatMatchesCorrelation(existing, r.CorrelationID) {
			// A different healthy seat already occupies this seat_id; do not block it due to a colliding proposal.
			continue
		}
		return true
	}
	return false
}

func (s *Service) appendGlobalCAS(ctx context.Context, z zone.Zone, expectedLastSeq int64, ev ledger.Event) error {
	if casStore, ok := s.store.(interface {
		AppendGlobalIfSeq(context.Context, zone.Zone, int64, ...ledger.Event) ([]int64, error)
	}); ok {
		_, err := casStore.AppendGlobalIfSeq(ctx, z, expectedLastSeq, ev)
		return err
	}
	return errors.New("provisioning requires atomic global ledger writes")
}

func (s *Service) replayOrgProvisionLocked(ctx context.Context, z zone.Zone, provID string) (*OrgProvisionRecord, int64, error) {
	byID, lastSeq, err := s.replayAllOrgProvisionsLocked(ctx, z)
	if err != nil {
		return nil, lastSeq, err
	}
	if rec, ok := byID[provID]; ok {
		cp := rec
		return &cp, lastSeq, nil
	}
	return nil, lastSeq, nil
}

func (s *Service) replayAllOrgProvisionsLocked(ctx context.Context, z zone.Zone) (map[string]OrgProvisionRecord, int64, error) {
	evs, err := s.store.ReadGlobal(ctx, z, z, 0)
	if err != nil {
		return nil, 0, err
	}
	var lastSeq int64
	byID := make(map[string]OrgProvisionRecord)
	for _, ev := range evs {
		if ev.Seq > lastSeq {
			lastSeq = ev.Seq
		}
		switch ev.Type {
		case ledger.OrgProvisionStarted:
			var r OrgProvisionRecord
			if json.Unmarshal(ev.Data, &r) == nil && r.ProvisionID != "" {
				if prev, ok := byID[r.ProvisionID]; ok {
					// Preserve prior completed steps and applied changes across lease renewals.
					if len(r.CompletedSteps) == 0 && len(prev.CompletedSteps) > 0 {
						r.CompletedSteps = prev.CompletedSteps
					}
					if len(r.AppliedChanges) == 0 && len(prev.AppliedChanges) > 0 {
						r.AppliedChanges = prev.AppliedChanges
					}
					if r.ApprovedSnapshot == nil {
						r.ApprovedSnapshot = prev.ApprovedSnapshot
					}
					if !r.NotifiedOnce {
						r.NotifiedOnce = prev.NotifiedOnce
					}
				}
				if r.CompletedSteps == nil {
					r.CompletedSteps = make(map[string]string)
				}
				byID[r.ProvisionID] = r
			}
		case ledger.OrgProvisionStepStarted:
			var ss struct {
				ProvisionID     string    `json:"provision_id"`
				OwnerInstanceID string    `json:"owner_instance_id"`
				LeaseUntil      time.Time `json:"lease_until"`
			}
			if json.Unmarshal(ev.Data, &ss) == nil && ss.ProvisionID != "" {
				if r, ok := byID[ss.ProvisionID]; ok {
					if ss.OwnerInstanceID != "" {
						r.OwnerInstanceID = ss.OwnerInstanceID
					}
					if !ss.LeaseUntil.IsZero() {
						r.LeaseUntil = ss.LeaseUntil
					}
					r.UpdatedAt = ev.TS
					byID[ss.ProvisionID] = r
				}
			}
		case ledger.OrgProvisionStepCompleted:
			var sc struct {
				ProvisionID       string   `json:"provision_id"`
				Step              string   `json:"step"`
				Evidence          string   `json:"evidence"`
				AppliedChanges    []string `json:"applied_changes"`
				TeamRolesRevision int64    `json:"team_roles_revision"`
				NotifiedOnce      bool     `json:"notified_once"`
				DefaultSessionID  string   `json:"default_session_id"`
			}
			if json.Unmarshal(ev.Data, &sc) == nil && sc.ProvisionID != "" {
				if r, ok := byID[sc.ProvisionID]; ok {
					if r.CompletedSteps == nil {
						r.CompletedSteps = make(map[string]string)
					}
					r.CompletedSteps[sc.Step] = sc.Evidence
					if len(sc.AppliedChanges) > 0 {
						r.AppliedChanges = sc.AppliedChanges
					}
					if sc.TeamRolesRevision > 0 {
						r.TeamRolesRevision = sc.TeamRolesRevision
					}
					if sc.NotifiedOnce {
						r.NotifiedOnce = true
					}
					if sc.DefaultSessionID != "" {
						r.DefaultSessionID = sc.DefaultSessionID
					}
					r.UpdatedAt = ev.TS
					byID[sc.ProvisionID] = r
				}
			}
		case ledger.OrgProvisionFailed:
			var pf struct {
				ProvisionID    string   `json:"provision_id"`
				Step           string   `json:"step"`
				Error          string   `json:"error"`
				AppliedChanges []string `json:"applied_changes"`
				Recoverable    bool     `json:"recoverable"`
			}
			if json.Unmarshal(ev.Data, &pf) == nil && pf.ProvisionID != "" {
				if r, ok := byID[pf.ProvisionID]; ok {
					r.State = OrgProvisionStateFailed
					r.FailedStep = pf.Step
					r.LastError = pf.Error
					r.Recoverable = pf.Recoverable
					if len(pf.AppliedChanges) > 0 {
						r.AppliedChanges = pf.AppliedChanges
					}
					r.UpdatedAt = ev.TS
					byID[pf.ProvisionID] = r
				}
			}
		case ledger.OrgProvisionCompleted:
			var r OrgProvisionRecord
			if json.Unmarshal(ev.Data, &r) == nil && r.ProvisionID != "" {
				if prev, ok := byID[r.ProvisionID]; ok {
					if r.CompletedSteps == nil {
						r.CompletedSteps = prev.CompletedSteps
					}
					if r.ApprovedSnapshot == nil {
						r.ApprovedSnapshot = prev.ApprovedSnapshot
					}
					if r.RepoID == "" {
						r.RepoID = prev.RepoID
					}
					if r.AreaKey == "" {
						r.AreaKey = prev.AreaKey
					}
				}
				r.State = OrgProvisionStateCompleted
				r.Recoverable = false
				if r.AppliedAt.IsZero() {
					r.AppliedAt = ev.TS
				}
				r.UpdatedAt = ev.TS
				byID[r.ProvisionID] = r
			}
		}
	}
	return byID, lastSeq, nil
}
