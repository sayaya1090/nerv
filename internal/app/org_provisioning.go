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
	"time"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

var (
	ErrRemoteNodeProvisionDenied = errors.New("direct provisioning on a remote node is denied; review and apply on the target node")
	ErrProvisionConfigConflict   = errors.New("external configuration changed since approval; re-approval required without overwriting")
	ErrProvisionSeatIDConflict   = errors.New("seat ID already exists under a different owner or proposal")
	ErrProvisionInProgress       = errors.New("provisioning is already in progress for this proposal")
)

const (
	OrgProvisionStepPreflight       = "preflight"
	OrgProvisionStepReserveRegister = "reserve_register"
	OrgProvisionStepAssignRoles     = "assign_roles"
	OrgProvisionStepInitActivate    = "init_activate"

	OrgProvisionStateStarted   = "started"
	OrgProvisionStateFailed    = "failed"
	OrgProvisionStateCompleted = "completed"
)

// OrgProvisionRoleUpdate describes an approved R&R update on an existing seat during provisioning.
type OrgProvisionRoleUpdate struct {
	SeatID string `json:"seat_id"`
	Before string `json:"before"`
	After  string `json:"after"`
}

// OrgProvisionRequest supplies the approved proposal payload to execute or recover locally.
type OrgProvisionRequest struct {
	ProposalID                string                   `json:"proposal_id"`
	ApprovedVersion           int                      `json:"approved_version"`
	ApprovedHash              string                   `json:"approved_hash"`
	Zone                      zone.Zone                `json:"zone"`
	LocalNodeID               string                   `json:"local_node_id,omitempty"`
	TargetNode                string                   `json:"target_node"`
	SeatID                    string                   `json:"seat_id"`
	ArchetypeID               string                   `json:"archetype_id"`
	Delegate                  string                   `json:"delegate"`
	Model                     string                   `json:"model,omitempty"`
	EndpointProfile           string                   `json:"endpoint_profile,omitempty"`
	RepoID                    string                   `json:"repo_id,omitempty"`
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

	// Optional hooks for persistence/notification/testing.
	PersistWorkspaceSeat func(ctx context.Context, workspaceID, seatID string) error `json:"-"`
	NotifyRoleChange     func(ctx context.Context, z zone.Zone, seatID, summary string) error `json:"-"`
	AfterStepHook        func(step string) error `json:"-"`
}

// OrgProvisionRecord is the replayed state of a single provisioning execution in global.jsonl.
type OrgProvisionRecord struct {
	ProvisionID       string            `json:"provision_id"`
	ProposalID        string            `json:"proposal_id"`
	ApprovedVersion   int               `json:"approved_version"`
	ApprovedHash      string            `json:"approved_hash"`
	Zone              zone.Zone         `json:"zone"`
	TargetNode        string            `json:"target_node"`
	CorrelationID     string            `json:"correlation_id"`
	SeatID            string            `json:"seat_id"`
	WorkspaceIDs      []string          `json:"workspace_ids,omitempty"`
	State             string            `json:"state"` // "started" | "failed" | "completed"
	CompletedSteps    map[string]string `json:"completed_steps"`
	AppliedChanges    []string          `json:"applied_changes,omitempty"`
	FailedStep        string            `json:"failed_step,omitempty"`
	LastError         string            `json:"last_error,omitempty"`
	Recoverable       bool              `json:"recoverable"`
	TeamRolesRevision int64             `json:"team_roles_revision,omitempty"`
	NotifiedOnce      bool              `json:"notified_once"`
	DefaultSessionID  string            `json:"default_session_id,omitempty"`
	UpdatedAt         time.Time         `json:"updated_at"`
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

// ExecuteOrRecoverOrgProvision executes a 4-step crash-recoverable local seat provisioning
// backed solely by global.jsonl (AppendGlobalIfSeq CAS + per-step idempotency keys).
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
	now := req.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}

	provID := computeProvisionID(req.ProposalID, req.ApprovedVersion, req.ApprovedHash)
	corrID := fmt.Sprintf("%s:v%d", strings.TrimSpace(req.ProposalID), req.ApprovedVersion)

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

	if rec == nil {
		// Claim execution atomically via AppendGlobalIfSeq so double-approvals execute at most once.
		startPayload := OrgProvisionRecord{
			ProvisionID:     provID,
			ProposalID:      strings.TrimSpace(req.ProposalID),
			ApprovedVersion: req.ApprovedVersion,
			ApprovedHash:    strings.TrimSpace(req.ApprovedHash),
			Zone:            req.Zone,
			TargetNode:      targetNode,
			CorrelationID:   corrID,
			SeatID:          strings.TrimSpace(req.SeatID),
			WorkspaceIDs:    slices.Clone(req.WorkspaceIDs),
			State:           OrgProvisionStateStarted,
			CompletedSteps:  make(map[string]string),
			Recoverable:     true,
			UpdatedAt:       now,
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
				// Re-read: another caller may have already started or completed this provision.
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
		_, _ = s.store.AppendGlobal(ctx, req.Zone, ledger.Event{
			Type: ledger.OrgProvisionFailed,
			Zone: req.Zone,
			TS:   now,
			Data: raw,
		})
		return *rec, stepErr
	}

	recordStepStarted := func(step, idemKey string) error {
		raw, _ := json.Marshal(map[string]any{
			"provision_id":    rec.ProvisionID,
			"step":            step,
			"idempotency_key": idemKey,
		})
		_, err := s.store.AppendGlobal(ctx, req.Zone, ledger.Event{
			Type: ledger.OrgProvisionStepStarted,
			Zone: req.Zone,
			TS:   now,
			Data: raw,
		})
		return err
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
		_, err := s.store.AppendGlobal(ctx, req.Zone, ledger.Event{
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
		if err := s.runProvisionPreflight(ctx, req, corrID); err != nil {
			return failStep(OrgProvisionStepPreflight, err, !errors.Is(err, ErrProvisionConfigConflict) && !errors.Is(err, ErrProvisionSeatIDConflict))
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
		evid, err := s.runProvisionReserveRegister(ctx, req, corrID)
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
		evid, err := s.runProvisionAssignRoles(ctx, req, rec)
		if err != nil {
			return failStep(OrgProvisionStepAssignRoles, err, true)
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

	// Step 4: Initialize & Activate (verify reference access, default session, emit completed)
	if _, done := rec.CompletedSteps[OrgProvisionStepInitActivate]; !done {
		idem := provID + ":" + OrgProvisionStepInitActivate
		if err := recordStepStarted(OrgProvisionStepInitActivate, idem); err != nil {
			return *rec, err
		}
		if err := s.runProvisionInitActivate(ctx, req, rec); err != nil {
			return failStep(OrgProvisionStepInitActivate, err, true)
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

	// Emit single org.provision.completed event.
	rec.State = OrgProvisionStateCompleted
	rec.FailedStep = ""
	rec.LastError = ""
	rec.Recoverable = false
	rec.UpdatedAt = now
	compRaw, _ := json.Marshal(rec)
	if _, err := s.store.AppendGlobal(ctx, req.Zone, ledger.Event{
		Type: ledger.OrgProvisionCompleted,
		Zone: req.Zone,
		TS:   now,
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
		// Allow only if this seat was already created by the same proposal correlation ID (crash recovery).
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
	s.cfgMu.RUnlock()
	if req.RepoID != "" && len(repos) > 0 {
		if _, ok := repos[req.RepoID]; !ok {
			return fmt.Errorf("repo_id %q is not registered", req.RepoID)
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
		if ws, ok := s.workspaces[clean]; ok && !slices.Contains(ws.Seats, seatID) {
			return false
		}
	}
	return true
}

func (s *Service) runProvisionAssignRoles(ctx context.Context, req OrgProvisionRequest, rec *OrgProvisionRecord) (string, error) {
	// 1. Assign seat to requested workspaces idempotently.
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
				continue
			}
			if !slices.Contains(ws.Seats, req.SeatID) {
				ws.Seats = append(ws.Seats, req.SeatID)
				s.workspaces[cleanWS] = ws
			}
		}
		s.cfgMu.Unlock()

		if req.PersistWorkspaceSeat != nil {
			for _, wsID := range req.WorkspaceIDs {
				if cleanWS := strings.TrimSpace(wsID); cleanWS != "" {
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
		// Check whether our seat entry is already present (crash recovery idempotency).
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
		if err := req.NotifyRoleChange(ctx, req.Zone, req.SeatID, summary); err != nil {
			return "", err
		}
		rec.NotifiedOnce = true
	}
	return fmt.Sprintf("roles_rev:%d", rec.TeamRolesRevision), nil
}

func (s *Service) runProvisionInitActivate(ctx context.Context, req OrgProvisionRequest, rec *OrgProvisionRecord) error {
	// Verify reference cases are readable within the seat's zone.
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

// IsSeatProvisionIncomplete reports whether seatID has an unfinished (started/failed) provisioning record,
// allowing automatic assignment to block incomplete seats until recovery completes.
func (s *Service) IsSeatProvisionIncomplete(ctx context.Context, z zone.Zone, seatID string) bool {
	if !z.Valid() || strings.TrimSpace(seatID) == "" {
		return false
	}
	byID, _, err := s.replayAllOrgProvisionsLocked(ctx, z)
	if err != nil {
		return false
	}
	for _, r := range byID {
		if r.SeatID == strings.TrimSpace(seatID) && r.State != OrgProvisionStateCompleted {
			return true
		}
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
	_, err := s.store.AppendGlobal(ctx, z, ev)
	return err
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
				if r.CompletedSteps == nil {
					r.CompletedSteps = make(map[string]string)
				}
				byID[r.ProvisionID] = r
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
				if prev, ok := byID[r.ProvisionID]; ok && r.CompletedSteps == nil {
					r.CompletedSteps = prev.CompletedSteps
				}
				r.State = OrgProvisionStateCompleted
				r.Recoverable = false
				r.UpdatedAt = ev.TS
				byID[r.ProvisionID] = r
			}
		}
	}
	return byID, lastSeq, nil
}
