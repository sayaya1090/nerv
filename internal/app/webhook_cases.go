package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

var (
	ErrWebhookWorkspaceForbidden = errors.New("webhook connector is not bound to the requested workspace")
	ErrWebhookZoneForbidden      = errors.New("webhook connector is not allowed to create cases in the requested zone")
	ErrWebhookCaseInvalidPayload = errors.New("invalid webhook case trigger payload")
)

const maxWebhookCaseIdemEntries = 10000

type webhookCaseIdemEntry struct {
	CaseID    string `json:"case_id"`
	UpdatedAt int64  `json:"updated_at"`
}

// WebhookCaseTriggerRequest is the signed JSON payload accepted by `POST /webhooks/{name}/cases`
// (and `POST /webhooks/{name}` with `X-Nerv-Event: case.create`) for CI/automation case creation.
type WebhookCaseTriggerRequest struct {
	Goal            string  `json:"goal"`
	Details         string  `json:"details,omitempty"`
	WorkspaceID     string  `json:"workspace_id,omitempty"`
	ProjectID       string  `json:"project_id,omitempty"`
	Zone            string  `json:"zone,omitempty"`
	AssignedSeat    string  `json:"assigned_seat,omitempty"`
	AssignedSession string  `json:"assigned_session,omitempty"`
	SessionID       string  `json:"session_id,omitempty"`
	ExternalRef     string  `json:"external_ref,omitempty"`
	IdempotencyKey  string  `json:"idempotency_key,omitempty"`
	AutoInvestigate *bool   `json:"auto_investigate,omitempty"`
	MaxMinutes      int     `json:"max_minutes,omitempty"`
	MaxCostUSD      float64 `json:"max_cost_usd,omitempty"`
}

// WebhookCaseTriggerResult is returned after a signed inbound webhook opens or deduplicates a case.
type WebhookCaseTriggerResult struct {
	Case            *caseflow.Case `json:"case"`
	Created         bool           `json:"created"`
	AutoInvestigate bool           `json:"auto_investigate"`
	Connector       string         `json:"connector"`
	WorkspaceID     string         `json:"workspace_id,omitempty"`
	IdempotencyKey  string         `json:"idempotency_key,omitempty"`
}

// HandleExternalCaseWebhook verifies a connector's HMAC-SHA256 webhook signature, enforces
// timestamp freshness, workspace/zone isolation, replay protection, and idempotency_key
// deduplication, and opens a new NERV case bound to the connector's allowed scope.
func (s *Service) HandleExternalCaseWebhook(
	ctx context.Context,
	name string,
	headers map[string]string,
	body []byte,
) (WebhookCaseTriggerResult, error) {
	if s.DeploymentTier().ForbidsExternalConnectors() {
		return WebhookCaseTriggerResult{}, ErrTierForbidsExternalConnect
	}
	conn, err := s.resolveConnector(name)
	if err != nil {
		return WebhookCaseTriggerResult{}, err
	}
	if tsRaw := webhookHeaderCI(headers, "X-Nerv-Timestamp"); tsRaw != "" {
		tsSec, parseErr := strconv.ParseInt(tsRaw, 10, 64)
		if parseErr != nil {
			return WebhookCaseTriggerResult{}, port.ErrInvalidWebhookSignature
		}
		diff := time.Now().Unix() - tsSec
		if diff < -300 || diff > 300 {
			return WebhookCaseTriggerResult{}, port.ErrInvalidWebhookSignature
		}
	}
	verifier, ok := conn.(port.WebhookSignatureVerifier)
	if !ok {
		return WebhookCaseTriggerResult{}, port.ErrInvalidWebhookSignature
	}
	if err := verifier.VerifyWebhookSignature(headers, body); err != nil {
		return WebhookCaseTriggerResult{}, err
	}
	if err := validateWebhookEventFreshness(body, time.Now()); err != nil {
		return WebhookCaseTriggerResult{}, err
	}

	var req WebhookCaseTriggerRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return WebhookCaseTriggerResult{}, fmt.Errorf("%w: %v", ErrWebhookCaseInvalidPayload, err)
	}
	goal := strings.TrimSpace(req.Goal)
	if goal == "" {
		return WebhookCaseTriggerResult{}, fmt.Errorf("%w: goal is required", ErrWebhookCaseInvalidPayload)
	}

	targetZone := conn.Zone()
	if rawZone := strings.TrimSpace(req.Zone); rawZone != "" {
		z := zone.Zone(rawZone)
		if !z.Valid() {
			return WebhookCaseTriggerResult{}, fmt.Errorf("%w: invalid zone %q", ErrWebhookCaseInvalidPayload, rawZone)
		}
		if z != conn.Zone() {
			return WebhookCaseTriggerResult{}, fmt.Errorf("%w: connector %q is bound to zone %q, not %q", ErrWebhookZoneForbidden, conn.Name(), conn.Zone(), z)
		}
		targetZone = z
	}
	if !targetZone.Valid() {
		return WebhookCaseTriggerResult{}, zone.ErrInvalidZone
	}
	if err := s.checkZoneAllowedByTier(targetZone); err != nil {
		return WebhookCaseTriggerResult{}, err
	}

	wsID, err := s.resolveWebhookCaseWorkspace(conn.Name(), strings.TrimSpace(req.WorkspaceID))
	if err != nil {
		return WebhookCaseTriggerResult{}, err
	}

	autoInvestigate := true
	if req.AutoInvestigate != nil {
		autoInvestigate = *req.AutoInvestigate
	}

	idemKey := strings.TrimSpace(req.IdempotencyKey)
	scopedIdemKey := ""
	if idemKey != "" {
		scopedIdemKey = conn.Name() + "\x00" + wsID + "\x00" + string(targetZone) + "\x00" + idemKey
		existingID, lErr := s.lookupWebhookCaseIdempotency(scopedIdemKey)
		if lErr != nil {
			return WebhookCaseTriggerResult{}, lErr
		}
		if existingID != "" {
			if existingCase, cErr := s.LoadCase(ctx, existingID); cErr == nil && existingCase != nil && existingCase.WorkspaceID == wsID && existingCase.Zone == targetZone {
				return WebhookCaseTriggerResult{
					Case:            existingCase,
					Created:         false,
					AutoInvestigate: autoInvestigate,
					Connector:       conn.Name(),
					WorkspaceID:     wsID,
					IdempotencyKey:  idemKey,
				}, nil
			}
		}
	}

	var extraReplayKeys []string
	if scopedIdemKey != "" {
		extraReplayKeys = append(extraReplayKeys, conn.Name()+":case-idem:"+scopedIdemKey)
	}
	commitReplay, abortReplay, err := s.beginWebhookReplayLeaseWithExtra(conn.Name(), headers, body, extraReplayKeys)
	if err != nil {
		return WebhookCaseTriggerResult{}, err
	}

	maxMin := req.MaxMinutes
	if maxMin <= 0 {
		maxMin = 45
	}
	maxCost := req.MaxCostUSD
	if maxCost <= 0 {
		maxCost = 2.0
	}
	reqSess := strings.TrimSpace(req.SessionID)
	if reqSess == "" {
		reqSess = strings.TrimSpace(req.AssignedSession)
	}

	c, openErr := s.OpenCaseWithOptions(ctx, OpenCaseOptions{
		WorkspaceID:     wsID,
		ProjectID:       strings.TrimSpace(req.ProjectID),
		AutoGenerateID:  true,
		Goal:            goal,
		Details:         req.Details,
		AssignedSeat:    strings.TrimSpace(req.AssignedSeat),
		AssignedSession: reqSess,
		ExternalRef:     strings.TrimSpace(req.ExternalRef),
		Zone:            targetZone,
		MaxMinutes:      maxMin,
		MaxCostUSD:      maxCost,
	})
	if openErr != nil {
		abortReplay()
		return WebhookCaseTriggerResult{}, fmt.Errorf("%w: %v", ErrWebhookCaseInvalidPayload, openErr)
	}

	if scopedIdemKey != "" {
		if saveErr := s.saveWebhookCaseIdempotency(scopedIdemKey, c.ID); saveErr != nil {
			_ = commitReplay()
			return WebhookCaseTriggerResult{}, saveErr
		}
	}
	if cErr := commitReplay(); cErr != nil {
		return WebhookCaseTriggerResult{}, cErr
	}

	return WebhookCaseTriggerResult{
		Case:            c,
		Created:         true,
		AutoInvestigate: autoInvestigate,
		Connector:       conn.Name(),
		WorkspaceID:     c.WorkspaceID,
		IdempotencyKey:  idemKey,
	}, nil
}

func (s *Service) resolveWebhookCaseWorkspace(connectorName, requestedWS string) (string, error) {
	if !s.HasWorkspaces() {
		if requestedWS != "" {
			return "", fmt.Errorf("%w: workspace %q is not configured", ErrWebhookWorkspaceForbidden, requestedWS)
		}
		return "", nil
	}
	var allowed []workspace.Workspace
	for _, ws := range s.Workspaces() {
		for _, c := range s.WorkspaceConnectors(ws, zone.Secure) {
			if c.Name == connectorName {
				allowed = append(allowed, ws)
				break
			}
		}
	}
	if requestedWS != "" {
		if slices.ContainsFunc(allowed, func(ws workspace.Workspace) bool { return ws.ID == requestedWS }) {
			return requestedWS, nil
		}
		return "", fmt.Errorf("%w: connector %q cannot create cases in workspace %q", ErrWebhookWorkspaceForbidden, connectorName, requestedWS)
	}
	switch len(allowed) {
	case 0:
		return "", fmt.Errorf("%w: connector %q is not bound to any workspace", ErrWebhookWorkspaceForbidden, connectorName)
	case 1:
		return allowed[0].ID, nil
	default:
		return "", fmt.Errorf("%w: workspace_id is required because connector %q is bound to multiple workspaces", ErrWebhookCaseInvalidPayload, connectorName)
	}
}

func (s *Service) lookupWebhookCaseIdempotency(scopedKey string) (string, error) {
	if strings.TrimSpace(s.stateRoot) == "" {
		s.evidenceMu.Lock()
		defer s.evidenceMu.Unlock()
		if ent, ok := s.memWebhookCaseIdem[scopedKey]; ok {
			return ent.CaseID, nil
		}
		return "", nil
	}
	lockPath := filepath.Join(s.stateRoot, "webhook-case-idempotency.json.lock")
	target := filepath.Join(s.stateRoot, "webhook-case-idempotency.json")
	var found string
	s.evidenceMu.Lock()
	err := withExclusiveFileLock(lockPath, func() error {
		entries, rErr := readWebhookCaseIdemStore(target)
		if rErr != nil {
			return rErr
		}
		if ent, ok := entries[scopedKey]; ok {
			found = ent.CaseID
		}
		return nil
	})
	s.evidenceMu.Unlock()
	return found, err
}

func (s *Service) saveWebhookCaseIdempotency(scopedKey, caseID string) error {
	nowUnix := time.Now().Unix()
	if strings.TrimSpace(s.stateRoot) == "" {
		s.evidenceMu.Lock()
		defer s.evidenceMu.Unlock()
		if s.memWebhookCaseIdem == nil {
			s.memWebhookCaseIdem = make(map[string]webhookCaseIdemEntry)
		}
		s.memWebhookCaseIdem[scopedKey] = webhookCaseIdemEntry{CaseID: caseID, UpdatedAt: nowUnix}
		evictOldestCaseIdemEntries(s.memWebhookCaseIdem, maxWebhookCaseIdemEntries)
		return nil
	}
	if err := os.MkdirAll(s.stateRoot, 0o700); err != nil {
		return err
	}
	lockPath := filepath.Join(s.stateRoot, "webhook-case-idempotency.json.lock")
	target := filepath.Join(s.stateRoot, "webhook-case-idempotency.json")
	s.evidenceMu.Lock()
	err := withExclusiveFileLock(lockPath, func() error {
		entries, rErr := readWebhookCaseIdemStore(target)
		if rErr != nil {
			return rErr
		}
		entries[scopedKey] = webhookCaseIdemEntry{CaseID: caseID, UpdatedAt: nowUnix}
		evictOldestCaseIdemEntries(entries, maxWebhookCaseIdemEntries)
		data, mErr := json.Marshal(entries)
		if mErr != nil {
			return mErr
		}
		tmp := target + ".tmp"
		if wErr := os.WriteFile(tmp, data, 0o600); wErr != nil {
			return wErr
		}
		return os.Rename(tmp, target)
	})
	s.evidenceMu.Unlock()
	return err
}

func readWebhookCaseIdemStore(path string) (map[string]webhookCaseIdemEntry, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return make(map[string]webhookCaseIdemEntry), nil
		}
		return nil, fmt.Errorf("%w: %v", ErrWebhookReplayStoreCorrupt, err)
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return make(map[string]webhookCaseIdemEntry), nil
	}
	var entries map[string]webhookCaseIdemEntry
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrWebhookReplayStoreCorrupt, err)
	}
	if entries == nil {
		entries = make(map[string]webhookCaseIdemEntry)
	}
	return entries, nil
}

func evictOldestCaseIdemEntries(entries map[string]webhookCaseIdemEntry, limit int) {
	if len(entries) <= limit {
		return
	}
	type pair struct {
		k  string
		ts int64
	}
	all := make([]pair, 0, len(entries))
	for k, v := range entries {
		all = append(all, pair{k: k, ts: v.UpdatedAt})
	}
	sort.Slice(all, func(i, j int) bool { return all[i].ts < all[j].ts })
	excess := len(entries) - limit
	for i := 0; i < excess; i++ {
		delete(entries, all[i].k)
	}
}
