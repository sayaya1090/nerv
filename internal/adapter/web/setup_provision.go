package web

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/adapter/engine"
	"github.com/sayaya1090/nerv/internal/adapter/nodecatalog"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/a2a"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"golang.org/x/crypto/bcrypt"
)

func resolveJoinPeerBundle(jp *provisionJoinPeerSpec) (nodecatalog.PairingInviteBundle, error) {
	if jp == nil {
		return nodecatalog.PairingInviteBundle{}, errors.New("join_peer specification is required")
	}
	rawKey := strings.TrimSpace(jp.InviteKey)
	if rawKey != "" {
		if strings.HasPrefix(rawKey, nodecatalog.InviteKeyPrefix) {
			return nodecatalog.ParseInviteKey(rawKey)
		}
		if strings.HasPrefix(rawKey, "{") {
			var b nodecatalog.PairingInviteBundle
			if err := json.Unmarshal([]byte(rawKey), &b); err != nil {
				return nodecatalog.PairingInviteBundle{}, fmt.Errorf("invalid invite JSON payload: %w", err)
			}
			if b.Version == 0 {
				b.Version = 1
			}
			if !b.Zone.Valid() {
				b.Zone = zone.Secure
			}
			if strings.TrimSpace(b.URL) == "" || strings.TrimSpace(b.PairingToken) == "" || strings.TrimSpace(b.Project) == "" {
				return nodecatalog.PairingInviteBundle{}, errors.New("invite JSON must include url, project, and pairing_token")
			}
			if u, err := url.Parse(strings.TrimSpace(b.URL)); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
				return nodecatalog.PairingInviteBundle{}, errors.New("invalid remote cluster url")
			}
			return b, nil
		}
		return nodecatalog.PairingInviteBundle{}, fmt.Errorf("invite_key must start with %s or be valid JSON", nodecatalog.InviteKeyPrefix)
	}
	remoteURL := strings.TrimSpace(jp.URL)
	tok := strings.TrimSpace(jp.PairingToken)
	proj := strings.TrimSpace(jp.Project)
	if remoteURL == "" || tok == "" || proj == "" {
		return nodecatalog.PairingInviteBundle{}, errors.New("join_peer requires invite_key or (url, project, pairing_token)")
	}
	if u, err := url.Parse(remoteURL); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return nodecatalog.PairingInviteBundle{}, errors.New("invalid remote cluster url")
	}
	z := zone.Zone(strings.TrimSpace(jp.Zone))
	if !z.Valid() {
		z = zone.Secure
	}
	return nodecatalog.PairingInviteBundle{
		Version:      1,
		NodeID:       strings.TrimSpace(jp.NodeID),
		URL:          remoteURL,
		CertSHA256:   strings.TrimSpace(jp.CertSHA256),
		Zone:         z,
		Project:      proj,
		PairingToken: tok,
	}, nil
}

func (s *Server) probeJoinPeerReachability(ctx context.Context, remoteURL string) error {
	probeCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	baseURL := strings.TrimRight(strings.TrimSpace(remoteURL), "/")
	client := s.peerPairClient
	if client == nil {
		client = &http.Client{Timeout: 4 * time.Second}
	}
	doProbe := func(path string) (int, error) {
		req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, baseURL+path, nil)
		if err != nil {
			return 0, err
		}
		resp, err := client.Do(req)
		if err != nil {
			return 0, err
		}
		_ = resp.Body.Close()
		return resp.StatusCode, nil
	}

	status, err := doProbe(a2a.AgentCardPath)
	if err != nil {
		return err
	}
	// Legacy fallback: allow console-proxied peers that expose /api/a2a/card instead of /.well-known/agent.json.
	if status == http.StatusNotFound {
		if fbStatus, fbErr := doProbe("/api/a2a/card"); fbErr == nil {
			status = fbStatus
		}
	}
	// Accept 2xx (Agent Card OK) and 401/403 (unpaired mTLS catalog or authenticated console endpoint).
	// Reject 404 and all other non-2xx error responses so invalid endpoints fail reachability checks.
	if (status >= 200 && status < 300) || status == http.StatusUnauthorized || status == http.StatusForbidden {
		return nil
	}
	return fmt.Errorf("remote peer returned HTTP %d", status)
}

type provisionPlanRequest struct {
	OnboardingVersion   int                         `json:"onboarding_version,omitempty"`
	DryRun              bool                        `json:"dry_run"`
	DeploymentTier      string                      `json:"deployment_tier,omitempty"`
	ProvisioningHarness string                      `json:"provisioning_harness,omitempty"`
	ProvisioningModel   string                      `json:"provisioning_model,omitempty"`
	AdminUsername       string                      `json:"admin_username,omitempty"`
	AdminPassword       string                      `json:"admin_password,omitempty"`
	JoinPeer            *provisionJoinPeerSpec      `json:"join_peer,omitempty"`
	Workspace           provisionWorkspaceSpec      `json:"workspace"`
	Repos               []webRepoProfile            `json:"repos,omitempty"`
	Integrations        []config.IntegrationProfile `json:"integrations,omitempty"`
	Endpoints           []zone.EndpointProfile      `json:"endpoints,omitempty"`
	Vaults              []config.VaultProfile       `json:"vaults,omitempty"`
	Seats               []provisionSeatSpec         `json:"seats,omitempty"`
	ExistingSeats       []string                    `json:"existing_seats,omitempty"`
	Stages              []provisionStageSpec        `json:"stages,omitempty"`
	Members             []provisionMemberSpec       `json:"members,omitempty"`
}

func (s *Server) handleSetupApply(w http.ResponseWriter, r *http.Request) {
	if !s.IsSetupRequired() {
		writeJSONError(w, http.StatusNotFound, "initial setup is already completed")
		return
	}
	if !s.verifySetupToken(r.Header.Get(setupTokenHeader)) {
		writeJSONError(w, http.StatusForbidden, "valid initial setup token required")
		return
	}
	var plan provisionPlanRequest
	if !decodeRequiredJSONBody(w, r, &plan) {
		return
	}
	s.executeProvisionPlan(w, r, plan, true)
}

func (s *Server) handleWorkspaceProvision(w http.ResponseWriter, r *http.Request) {
	if s.authenticate(r) != privSecureManager {
		writeJSONError(w, http.StatusForbidden, "node administrator required")
		return
	}
	var plan provisionPlanRequest
	if !decodeRequiredJSONBody(w, r, &plan) {
		return
	}
	s.executeProvisionPlan(w, r, plan, false)
}

func (s *Server) executeProvisionPlan(w http.ResponseWriter, r *http.Request, plan provisionPlanRequest, isInitial bool) {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()

	v1 := plan.OnboardingVersion == 1
	safeError := func(detail string) string {
		if v1 {
			return "onboarding request failed"
		}
		return detail
	}
	if isInitial && !s.IsSetupRequired() {
		writeJSONError(w, http.StatusConflict, "setup already completed")
		return
	}
	checks := make([]map[string]any, 0, 8)
	addCheck := func(id string, ok bool, detail string) {
		if v1 && !strings.HasPrefix(id, "stage:") {
			detail = "구성 유효"
			if !ok {
				detail = "구성을 확인하세요."
			}
		}
		checks = append(checks, map[string]any{"id": id, "ok": ok, "detail": detail})
	}

	var joinBundle nodecatalog.PairingInviteBundle
	hasJoinPeer := plan.JoinPeer != nil
	if v1 && hasJoinPeer && len(plan.Stages) > 0 && !plan.DryRun {
		writeJSONError(w, http.StatusBadRequest, "cluster join cannot provision stages")
		return
	}
	if hasJoinPeer && (!v1 || len(plan.Stages) == 0) {
		b, jErr := resolveJoinPeerBundle(plan.JoinPeer)
		if jErr != nil {
			addCheck("join_peer:invite", false, safeError(jErr.Error()))
			if !plan.DryRun {
				writeJSONError(w, http.StatusBadRequest, safeError(jErr.Error()))
				return
			}
		} else if !b.ExpiresAt.IsZero() && time.Now().UTC().After(b.ExpiresAt) {
			addCheck("join_peer:invite", false, "pairing invite has expired")
			if !plan.DryRun {
				writeJSONError(w, http.StatusBadRequest, "pairing invite has expired")
				return
			}
		} else {
			joinBundle = b
			addCheck("join_peer:invite", true, fmt.Sprintf("%s (%s / %s)", b.URL, b.Zone, b.Project))
			if s.nodeCatalog == nil {
				addCheck("join_peer:catalog", false, "node catalog is not enabled on this node")
				if !plan.DryRun {
					writeJSONError(w, http.StatusServiceUnavailable, "node catalog is not enabled on this node")
					return
				}
			} else {
				addCheck("join_peer:catalog", true, "local mTLS node catalog ready")
			}
			if plan.DryRun {
				if pErr := s.probeJoinPeerReachability(r.Context(), b.URL); pErr != nil {
					addCheck("join_peer:reachability", false, fmt.Sprintf("remote cluster unreachable: %v", pErr))
				} else {
					addCheck("join_peer:reachability", true, fmt.Sprintf("reachable (%s)", b.URL))
				}
			}
		}
	}

	wsName := strings.TrimSpace(plan.Workspace.Name)
	wsID := strings.TrimSpace(plan.Workspace.ID)
	if wsID == "" && wsName != "" {
		wsID = slugifyID(wsName, "default")
	}
	if wsID == "" && hasJoinPeer && strings.TrimSpace(joinBundle.Project) != "" {
		wsID = strings.TrimSpace(joinBundle.Project)
		if wsName == "" {
			wsName = wsID
		}
	}
	if wsName == "" {
		wsName = wsID
	}
	if !workspace.ValidID(wsID) {
		if plan.DryRun && (hasJoinPeer || v1) {
			addCheck("workspace", false, "valid workspace_id or invite project is required")
		} else {
			writeJSONError(w, http.StatusBadRequest, "valid workspace_id is required")
			return
		}
	}

	cfgPath := s.effectiveConfigPath()
	var original []byte
	var readErr error
	if v1 && !plan.DryRun {
		original, readErr = os.ReadFile(cfgPath)
		if readErr != nil && !os.IsNotExist(readErr) {
			writeJSONError(w, 500, "cannot read configuration")
			return
		}
	}
	existing, loadErr := config.Load(cfgPath)
	if loadErr != nil && !os.IsNotExist(loadErr) {
		writeJSONError(w, http.StatusInternalServerError, "failed to load existing runtime configuration")
		return
	}

	if v1 && plan.conflicts(existing, wsID) {
		addCheck("scope", false, "ID conflict")
		if !plan.DryRun {
			writeJSONError(w, http.StatusConflict, "configuration ID already exists")
			return
		}
	}
	nextCfg := &config.Config{
		DeploymentTier: strings.TrimSpace(plan.DeploymentTier),
		Endpoints:      make(map[string]zone.EndpointProfile),
		Repos:          make(map[string]string),
		Delegates:      make(map[string]config.DelegateProfile),
		Judges:         make(map[zone.Zone]config.JudgeProfile),
		Integrations:   make(map[string]config.IntegrationProfile),
		Vaults:         make(map[string]config.VaultProfile),
		Workspaces:     make(map[string]workspace.Workspace),
		Projects:       make(map[string]delivery.Project),
	}
	if existing != nil {
		if v1 && !isInitial && existing.DeploymentTier != "" && nextCfg.DeploymentTier != "" && nextCfg.DeploymentTier != existing.DeploymentTier {
			addCheck("deployment_tier", false, "")
		}
		if nextCfg.DeploymentTier == "" {
			nextCfg.DeploymentTier = existing.DeploymentTier
		}
		nextCfg.Upgrade = existing.Upgrade
		nextCfg.RepoModuleBoundaries = existing.RepoModuleBoundaries
		nextCfg.Scheduler = existing.Scheduler
		nextCfg.OrgOptimization = existing.OrgOptimization
		nextCfg.Setup = existing.Setup
		for k, v := range existing.Endpoints {
			nextCfg.Endpoints[k] = v
		}
		for k, v := range existing.Repos {
			nextCfg.Repos[k] = v
		}
		for k, v := range existing.Delegates {
			nextCfg.Delegates[k] = v
		}
		for k, v := range existing.Judges {
			nextCfg.Judges[k] = v
		}
		for k, v := range existing.Integrations {
			nextCfg.Integrations[k] = v
		}
		for k, v := range existing.Vaults {
			nextCfg.Vaults[k] = v
		}
		for k, v := range existing.Workspaces {
			nextCfg.Workspaces[k] = v
		}
		for k, v := range existing.Projects {
			nextCfg.Projects[k] = v
		}
	}
	if nextCfg.DeploymentTier == "" {
		nextCfg.DeploymentTier = "hybrid-zones"
	}

	var wsRepoIDs []string
	for _, rp := range plan.Repos {
		id := strings.TrimSpace(rp.ID)
		p := expandUserHomePath(rp.Path)
		if id == "" || p == "" {
			continue
		}
		if fi, stErr := os.Stat(p); stErr != nil || !fi.IsDir() {
			addCheck("repo:"+id, false, fmt.Sprintf("repository path does not exist: %s", rp.Path))
			if !plan.DryRun {
				writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("repository path does not exist for %q", id))
				return
			}
		} else {
			addCheck("repo:"+id, true, p)
		}
		nextCfg.Repos[id] = p
		if !slices.Contains(wsRepoIDs, id) {
			wsRepoIDs = append(wsRepoIDs, id)
		}
	}

	for _, vp := range plan.Vaults {
		nm := strings.TrimSpace(vp.Name)
		if nm == "" {
			continue
		}
		vp.Name = nm
		if vp.Zone == "" {
			vp.Zone = zone.Secure
		}
		vp.Path = expandUserHomePath(vp.Path)
		nextCfg.Vaults[nm] = vp
		addCheck("vault:"+nm, true, vp.Path)
	}

	for _, ep := range plan.Endpoints {
		nm := strings.TrimSpace(ep.Name)
		if nm == "" {
			continue
		}
		ep.Name = nm
		if ep.Zone == "" {
			ep.Zone = zone.Secure
		}
		nextCfg.Endpoints[nm] = ep
		addCheck("endpoint:"+nm, true, ep.BaseURL)
	}

	var wsConnNames []string
	for _, ip := range plan.Integrations {
		nm := strings.TrimSpace(ip.Name)
		if nm == "" {
			continue
		}
		ip.Name = nm
		if ip.Zone == "" {
			ip.Zone = zone.Secure
		}
		if ip.AutoPR && !ip.AllowOutboundPush {
			addCheck("connector:"+nm, false, "auto_pr requires allow_outbound_push = true")
			if !plan.DryRun {
				writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("connector %q: auto_pr requires allow_outbound_push = true", nm))
				return
			}
		} else {
			addCheck("connector:"+nm, true, fmt.Sprintf("%s (%s)", ip.Provider, ip.Repo))
		}
		nextCfg.Integrations[nm] = ip
		if !slices.Contains(wsConnNames, nm) {
			wsConnNames = append(wsConnNames, nm)
		}
	}

	var wsSeatIDs []string
	for _, sid := range plan.ExistingSeats {
		if clean := strings.TrimSpace(sid); clean != "" && !slices.Contains(wsSeatIDs, clean) {
			wsSeatIDs = append(wsSeatIDs, clean)
		}
	}
	seatsToCreate := make([]archetype.Seat, 0, len(plan.Seats))
	for _, sp := range plan.Seats {
		sid := strings.TrimSpace(sp.SeatID)
		if sid == "" {
			continue
		}
		arch := sp.ArchetypeID
		if arch == "" {
			arch = archetype.CodeReadWrite
		}
		spec, ok := archetype.Lookup(arch)
		if !ok {
			addCheck("seat:"+sid, false, fmt.Sprintf("unknown archetype %q", arch))
			if !plan.DryRun {
				writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("seat %q: unknown archetype %q", sid, arch))
				return
			}
			continue
		}
		sz := sp.Zone
		if sz == "" {
			sz = spec.DefaultZone
		}
		del := strings.TrimSpace(sp.Delegate)
		if del == "" {
			del = "codex"
		}
		ns := sp.AllowedNamespaces
		if len(ns) == 0 {
			ns = []string{"services/**"}
		}
		seat := archetype.Seat{
			SeatID:               sid,
			ArchetypeID:          spec.ID,
			Zone:                 sz,
			Delegate:             del,
			EndpointProfile:      strings.TrimSpace(sp.EndpointProfile),
			Model:                strings.TrimSpace(sp.Model),
			RepoID:               strings.TrimSpace(sp.RepoID),
			AllowedNamespaces:    ns,
			Responsibility:       strings.TrimSpace(sp.Responsibility),
			Instructions:         strings.TrimSpace(sp.Instructions),
			RequiredCapabilities: sp.RequiredCapabilities,
			ToolPresets:          spec.DefaultPresetsForZone(sz),
		}
		var ep zone.EndpointProfile
		if seat.EndpointProfile != "" {
			if found, ok := nextCfg.Endpoints[seat.EndpointProfile]; ok {
				ep = found
			}
		}
		if vErr := archetype.ValidateSeat(seat, ep); vErr != nil {
			addCheck("seat:"+sid, false, vErr.Error())
			if !plan.DryRun {
				writeJSONError(w, http.StatusBadRequest, safeError(fmt.Sprintf("seat %q: %v", sid, vErr)))
				return
			}
			continue
		}
		addCheck("seat:"+sid, true, fmt.Sprintf("%s (%s)", seat.Delegate, seat.ArchetypeID))
		seatsToCreate = append(seatsToCreate, seat)
		if !slices.Contains(wsSeatIDs, sid) {
			wsSeatIDs = append(wsSeatIDs, sid)
		}
	}

	if h := strings.TrimSpace(plan.ProvisioningHarness); h != "" {
		nextCfg.Setup.ProvisioningHarness = h
	}
	if m := strings.TrimSpace(plan.ProvisioningModel); m != "" {
		nextCfg.Setup.ProvisioningModel = m
	}
	if isInitial && nextCfg.Setup.ProvisioningHarness == "" && len(seatsToCreate) > 0 {
		nextCfg.Setup.ProvisioningHarness = strings.TrimSpace(seatsToCreate[0].Delegate)
	}

	if workspace.ValidID(wsID) {
		if existingWS, exists := nextCfg.Workspaces[wsID]; exists && hasJoinPeer {
			// When joining a remote cluster into an existing local workspace ID,
			// preserve existing local metadata/repos/seats/connectors and append any new items.
			merged := existingWS
			for _, rid := range wsRepoIDs {
				if !slices.Contains(merged.Repositories, rid) {
					merged.Repositories = append(merged.Repositories, rid)
				}
			}
			for _, sid := range wsSeatIDs {
				if !slices.Contains(merged.Seats, sid) {
					merged.Seats = append(merged.Seats, sid)
				}
			}
			for _, cid := range wsConnNames {
				if !slices.Contains(merged.Connectors, cid) {
					merged.Connectors = append(merged.Connectors, cid)
				}
			}
			nextCfg.Workspaces[wsID] = merged
		} else {
			nextCfg.Workspaces[wsID] = workspace.Workspace{
				ID:           wsID,
				Name:         wsName,
				Description:  strings.TrimSpace(plan.Workspace.Description),
				Repositories: wsRepoIDs,
				Seats:        wsSeatIDs,
				Connectors:   wsConnNames,
			}
		}
	}

	defaultPlanner := ""
	if len(wsSeatIDs) > 0 {
		defaultPlanner = wsSeatIDs[0]
	}
	var createdStageIDs []string
	results := make([]stageResult, len(plan.Stages))
	seenStages := map[string]bool{}
	for i, stg := range plan.Stages {
		pid := strings.TrimSpace(stg.ProjectID)
		if pid == "" && !v1 {
			continue
		}
		env := stg.DefaultEnvironment
		if env == "" {
			env = delivery.EnvStaging
		}
		branch := strings.TrimSpace(stg.DefaultBranch)
		if branch == "" {
			branch = "main"
		}
		project := delivery.Project{
			ProjectID:          pid,
			Name:               strings.TrimSpace(stg.Name),
			WorkspaceID:        wsID,
			RepoID:             strings.TrimSpace(stg.TargetRepoID),
			DefaultBranch:      branch,
			DefaultEnvironment: env,
			CIConnector:        strings.TrimSpace(stg.CIConnector),
			UpstreamTargets:    slices.Clone(stg.UpstreamTargets),
			DefaultPlannerSeat: defaultPlanner,
			Description:        strings.TrimSpace(stg.Description),
		}
		if v1 {
			project.Zone = zone.Secure
			project.Policy = stg.Policy
			project.BackMergeSettings = stg.BackMergeSettings
			project.Milestones = stg.Milestones
			result := &results[i]
			result.ProjectID = pid
			result.Approved = []string{}
			code, field := stageConfigCheck(project, nextCfg, hasJoinPeer, seenStages[pid])
			if code == "" && app.CheckStageCapabilities(s.setupRegistry(), project.RepoID, nextCfg.Repos[project.RepoID] != "") != nil {
				code, field = "policy_conflict", "target_repo_id"
			}
			seenStages[pid] = true
			if existing != nil {
				if _, exists := existing.Projects[pid]; exists {
					code, field = "scope_mismatch", "project_id"
				}
			}
			if code != "" {
				result.report(i, stageDiagnostic{code, "fail", field, "스테이지 설정과 적용 범위를 확인하세요."})
				continue
			}
			project = delivery.NormalizeProject(project)
			result.Approved = s.svc.ApprovedStageRunners(project)
		} else {
			addCheck("stage:"+pid, true, string(env))
		}
		nextCfg.Projects[pid] = project
		createdStageIDs = append(createdStageIDs, pid)
	}

	if v1 {
		for i := range results {
			result := &results[i]
			if result.Readiness == "" {
				if code, field := checkStageChain(nextCfg.Projects[result.ProjectID], nextCfg.Projects); code != "" {
					result.report(i, stageDiagnostic{code, "fail", field, "정책과 선행 스테이지 및 검증 관문 참조를 확인하세요."})
				}
			}
			addCheck("stage:"+result.ProjectID, result.Readiness == "", map[bool]string{true: "구성 유효", false: "스테이지 구성 오류"}[result.Readiness == ""])
		}
	}
	validatedCfg, valErr := config.ValidateRoundTrip(nextCfg)
	if valErr != nil {
		addCheck("config", false, sanitizeSettingsError(valErr, cfgPath))
		if !plan.DryRun && !v1 {
			writeJSONError(w, http.StatusBadRequest, sanitizeSettingsError(valErr, cfgPath))
			return
		}
	} else {
		addCheck("config", true, "nerv.toml validation passed")
	}

	allOK := true
	for _, ch := range checks {
		if ok, _ := ch["ok"].(bool); !ok {
			allOK = false
			break
		}
	}
	var bundle app.RuntimeConfigBundle
	opts := engine.Options{DisableOSSandbox: os.Getenv("NERV_DISABLE_OS_SANDBOX") == "1", AllowLoopbackTargets: s.allowLoopback}
	if (v1 && allOK) || (!v1 && !plan.DryRun) {
		var err error
		bundle, err = engine.PrepareRuntimeConfig(r.Context(), s.svc, validatedCfg, opts)
		if err != nil {
			if !v1 {
				writeJSONError(w, http.StatusBadRequest, sanitizeSettingsError(err, cfgPath))
				return
			}
			allOK = false
			addCheck("runtime", false, "")
		}
	}
	if v1 {
		if allOK {
			for i, result := range results {
				p := bundle.Projects[result.ProjectID]
				if app.CheckStageCI(s.setupRegistry(), p, bundle.Workspaces[wsID], bundle.Connectors[p.CIConnector]) != nil {
					results[i].report(i, stageDiagnostic{"policy_conflict", "fail", "ci_connector", "자동 관문에 필요한 커넥터 기능과 권한을 확인하세요."})
					allOK = false
				}
			}
		}
		if !allOK && !plan.DryRun {
			writeJSONError(w, http.StatusBadRequest, "invalid onboarding configuration")
			return
		}
		if allOK {
			probeStages(r.Context(), bundle, results)
		} else {
			for i := range results {
				if results[i].Readiness == "" {
					if plan.Stages[i].BackMergeMode == "disabled" {
						results[i].report(i, skippedBackMerge())
						continue
					}
					results[i].report(i, stageDiagnostic{"provider_unavailable", "unknown", "ci_connector", "구성 오류를 수정한 후 다시 확인하세요."})
				}
			}
		}
	}
	if plan.DryRun {
		dryResp := map[string]any{
			"dry_run":      true,
			"valid":        allOK,
			"workspace_id": wsID,
			"checks":       checks,
		}
		if v1 {
			attachReadiness(dryResp, results, allOK)
		}
		if hasJoinPeer && joinBundle.URL != "" {
			if previewMeta := s.probeRemoteWorkspaceMeta(r.Context(), joinBundle); previewMeta != nil {
				dryResp["workspace_meta"] = previewMeta
			}
		}
		writeNoStoreJSON(w, http.StatusOK, dryResp)
		return
	}

	var prevBundle app.RuntimeConfigBundle
	var hasPrevBundle bool
	if existing != nil {
		if pb, pbErr := engine.PrepareRuntimeConfig(r.Context(), s.svc, existing, opts); pbErr == nil {
			prevBundle = pb
			hasPrevBundle = true
		}
	}

	prevBytes, prevReadErr := os.ReadFile(cfgPath)
	hadPrevFile := prevReadErr == nil
	prevWorkspaces := s.svc.Workspaces()
	prevProjects := s.svc.ListProjects(zone.Secure)

	rollbackAll := func(provisionedSeats []archetype.Seat) {
		for _, ps := range provisionedSeats {
			_ = s.svc.RetireSeat(r.Context(), ps.SeatID, ps.Zone, "rollback after workspace provisioning failure")
		}
		if hadPrevFile {
			_ = os.WriteFile(cfgPath, prevBytes, 0o600)
		} else {
			_ = os.Remove(cfgPath)
		}
		if hasPrevBundle {
			_ = s.svc.ApplyRuntimeConfig(prevBundle)
		}
		wsMap := make(map[string]workspace.Workspace, len(prevWorkspaces))
		for _, wItem := range prevWorkspaces {
			wsMap[wItem.ID] = wItem
		}
		s.svc.WithWorkspaces(wsMap)
		projMap := make(map[string]delivery.Project, len(prevProjects))
		for _, pItem := range prevProjects {
			projMap[pItem.ProjectID] = pItem
		}
		s.svc.WithProjects(projMap)
	}

	if v1 {
		if (isInitial && (!s.IsSetupRequired() || !s.verifySetupToken(r.Header.Get(setupTokenHeader)))) ||
			(!isInitial && s.authenticate(r) != privSecureManager) {
			writeJSONError(w, 403, "authorization changed")
			return
		}
		for _, stage := range plan.Stages {
			id := strings.TrimSpace(stage.TargetRepoID)
			if app.CheckStageCapabilities(s.setupRegistry(), id, validatedCfg.Repos[id] != "" && slices.Contains(validatedCfg.Workspaces[wsID].Repositories, id)) != nil {
				writeJSONError(w, 409, "stage dependencies changed")
				return
			}
		}
		latest, err := os.ReadFile(cfgPath)
		if (err != nil && !os.IsNotExist(err)) || os.IsNotExist(err) != os.IsNotExist(readErr) || !bytes.Equal(original, latest) {
			writeJSONError(w, 409, "configuration changed")
			return
		}
	}
	if err := config.SaveAtomic(cfgPath, validatedCfg); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to persist nerv.toml")
		return
	}
	if err := s.svc.ApplyRuntimeConfig(bundle); err != nil {
		rollbackAll(nil)
		writeJSONError(w, http.StatusInternalServerError, safeError("failed to apply runtime configuration: "+err.Error()))
		return
	}

	wsMap := make(map[string]workspace.Workspace, len(validatedCfg.Workspaces))
	for id, wp := range validatedCfg.Workspaces {
		wp.ID = id
		wsMap[id] = wp
	}
	s.svc.WithWorkspaces(wsMap)

	projMap := make(map[string]delivery.Project, len(validatedCfg.Projects))
	for id, pp := range validatedCfg.Projects {
		pp.ProjectID = id
		projMap[id] = pp
	}
	s.svc.WithProjects(projMap)

	var provisionedSeats []archetype.Seat
	for _, seat := range seatsToCreate {
		var ep zone.EndpointProfile
		if seat.EndpointProfile != "" {
			ep = validatedCfg.Endpoints[seat.EndpointProfile]
		}
		if err := s.svc.ProvisionSeat(r.Context(), seat, ep); err != nil {
			rollbackAll(provisionedSeats)
			writeJSONError(w, http.StatusBadRequest, safeError(fmt.Sprintf("provision seat %q: %v", seat.SeatID, err)))
			return
		}
		provisionedSeats = append(provisionedSeats, seat)
	}

	var joinedPeer *nodecatalog.Peer
	var joinedWorkspaceMeta *nodecatalog.WorkspaceMetaSnapshot
	var publishedSeats []string
	if hasJoinPeer {
		if s.nodeCatalog == nil {
			rollbackAll(provisionedSeats)
			writeJSONError(w, http.StatusServiceUnavailable, "node catalog is not enabled on this node")
			return
		}
		peer, remoteMeta, pErr := s.nodeCatalog.PairWithRemoteWithMeta(r.Context(), joinBundle, plan.JoinPeer.LocalURL, plan.JoinPeer.SendHandoffs, s.peerPairClient)
		if pErr != nil {
			rollbackAll(provisionedSeats)
			writeJSONError(w, http.StatusBadGateway, safeError(fmt.Sprintf("pair with remote cluster: %v", pErr)))
			return
		}
		if remoteMeta != nil {
			joinedWorkspaceMeta = remoteMeta
			metaChanged := false
			if curWS, ok := validatedCfg.Workspaces[wsID]; ok {
				if strings.TrimSpace(plan.Workspace.Name) == "" && strings.TrimSpace(remoteMeta.Name) != "" {
					curWS.Name = strings.TrimSpace(remoteMeta.Name)
					wsName = curWS.Name
					metaChanged = true
				}
				if strings.TrimSpace(plan.Workspace.Description) == "" && strings.TrimSpace(remoteMeta.Description) != "" {
					curWS.Description = strings.TrimSpace(remoteMeta.Description)
					metaChanged = true
				}
				validatedCfg.Workspaces[wsID] = curWS
				wsMap[wsID] = curWS
			}
			for _, stg := range remoteMeta.Stages {
				pid := strings.TrimSpace(stg.ProjectID)
				if pid == "" {
					continue
				}
				if _, exists := validatedCfg.Projects[pid]; exists {
					continue
				}
				env := delivery.DeployEnvironment(strings.TrimSpace(stg.DefaultEnvironment))
				if env == "" {
					env = delivery.EnvStaging
				}
				branch := strings.TrimSpace(stg.DefaultBranch)
				if branch == "" {
					branch = "main"
				}
				name := strings.TrimSpace(stg.Name)
				if name == "" {
					name = pid
				}
				p := delivery.Project{
					ProjectID:          pid,
					Name:               name,
					WorkspaceID:        wsID,
					RepoID:             strings.TrimSpace(stg.TargetRepoID),
					DefaultBranch:      branch,
					DefaultEnvironment: env,
					UpstreamTargets:    slices.Clone(stg.UpstreamTargets),
					DefaultPlannerSeat: defaultPlanner,
					Description:        strings.TrimSpace(stg.Description),
					Zone:               zone.Secure,
				}
				validatedCfg.Projects[pid] = p
				projMap[pid] = p
				createdStageIDs = append(createdStageIDs, pid)
				metaChanged = true
			}
			if metaChanged {
				s.svc.WithWorkspaces(wsMap)
				s.svc.WithProjects(projMap)
				_ = config.SaveAtomic(cfgPath, validatedCfg)
			}
			s.wsMetaMu.Lock()
			if s.wsMetaState == nil {
				s.wsMetaState = make(map[string]nodecatalog.WorkspaceMetaSnapshot)
			}
			adopted := *remoteMeta
			if adopted.SHA256 == "" {
				adopted.SHA256 = adopted.ComputeSHA256()
			}
			s.wsMetaState[wsID] = adopted
			s.wsMetaMu.Unlock()
		}
		if len(plan.JoinPeer.PublishSeats) > 0 {
			pubs := make([]nodecatalog.Publication, 0, len(plan.JoinPeer.PublishSeats))
			for _, sid := range plan.JoinPeer.PublishSeats {
				cleanSID := strings.TrimSpace(sid)
				if cleanSID == "" {
					continue
				}
				pubs = append(pubs, nodecatalog.Publication{
					Seat:    cleanSID,
					Role:    cleanSID,
					Handoff: true,
				})
				publishedSeats = append(publishedSeats, cleanSID)
			}
			if len(pubs) > 0 {
				if updated, uErr := s.nodeCatalog.UpdatePeerPublish(peer.ID, nil, pubs); uErr == nil {
					peer = updated
				}
			}
		}
		joinedPeer = &peer
	}

	// Optional member role assignments.
	if s.users != nil {
		for _, m := range plan.Members {
			subj := strings.TrimSpace(m.Subject)
			role := strings.TrimSpace(m.Role)
			if subj == "" || !validWorkspaceRole(role) {
				continue
			}
			_ = s.users.update(userGrant{
				Issuer:         localIssuer,
				Subject:        subj,
				Role:           "member",
				Scope:          zone.Secure,
				WorkspaceRoles: map[string]string{wsID: role},
			}, false)
		}
	}

	// Optional initial local administrator account creation.
	var adminCreated bool
	if isInitial && s.users != nil && strings.TrimSpace(plan.AdminUsername) != "" && len(plan.AdminPassword) >= 8 {
		hash, hErr := bcrypt.GenerateFromPassword([]byte(plan.AdminPassword), bcrypt.DefaultCost)
		if hErr == nil {
			s.users.mu.Lock()
			rec := storedUser{
				userGrant: userGrant{
					Issuer:  localIssuer,
					Subject: strings.TrimSpace(plan.AdminUsername),
					Role:    "admin",
					Scope:   zone.Secure,
				},
				Hash: string(hash),
			}
			if rErr := s.users.replaceLocked(rec, false); rErr == nil {
				adminCreated = true
			}
			s.users.mu.Unlock()
		}
	}

	if savedBytes, rErr := os.ReadFile(cfgPath); rErr == nil {
		sum := sha256.Sum256(savedBytes)
		_ = s.svc.RecordRuntimeConfigChange(r.Context(), s.webActorID(r), validatedCfg.DeploymentTier, hex.EncodeToString(sum[:]), validatedCfg.Scheduler.Enabled, []string{"provision:" + wsID})
	}
	_, _, _ = s.svc.SyncTeamRolesFromSeats(r.Context(), zone.Secure)

	if isInitial {
		s.completeBootstrap()
	}

	s.broadcastSSE(zone.Secure)
	s.broadcastSSE(zone.Open)

	resp := map[string]any{
		"provisioned":        true,
		"mode":               map[bool]string{true: "initial", false: "workspace"}[isInitial],
		"workspace_id":       wsID,
		"workspace_name":     wsName,
		"provisioning_agent": validatedCfg.Setup,
		"repos":              wsRepoIDs,
		"connectors":         wsConnNames,
		"seats":              wsSeatIDs,
		"stages":             createdStageIDs,
		"admin_created":      adminCreated,
		"checks":             checks,
	}
	if v1 {
		attachReadiness(resp, results, true)
	}
	if isInitial {
		resp["session_token"] = s.secureToken
	}
	if joinedPeer != nil {
		resp["joined_peer"] = joinedPeer
		resp["published_seats"] = publishedSeats
	}
	if joinedWorkspaceMeta != nil {
		resp["workspace_meta"] = joinedWorkspaceMeta
	}
	writeNoStoreJSON(w, http.StatusOK, resp)
}
