package web

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/adapter/delegate"
	"github.com/sayaya1090/nerv/internal/adapter/engine"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func (s *Server) handleSchedulerRun(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Job string `json:"job"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	st, err := s.svc.Scheduler().TriggerNow(r.Context(), req.Job)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	s.broadcastSSE(zone.Open)
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"job_status": st,
		"scheduler":  s.svc.SchedulerStatus(zone.Secure),
	})
}

func (s *Server) effectiveConfigPath() string {
	if s.configPath != "" {
		return s.configPath
	}
	if env := strings.TrimSpace(os.Getenv("NERV_CONFIG")); env != "" {
		return env
	}
	return "nerv.toml"
}

type webRepoProfile struct {
	ID   string `json:"id"`
	Path string `json:"path"`
}

type webDelegateProfile struct {
	Name        string `json:"name"`
	Protocol    string `json:"protocol,omitempty"`
	Binary      string `json:"binary,omitempty"`
	A2AURL      string `json:"a2a_url,omitempty"`
	AuthEnv     string `json:"auth_env,omitempty"`
	Model       string `json:"model,omitempty"`
	ModelFamily string `json:"model_family,omitempty"`
}

func sortedWebDelegates(delegates map[string]config.DelegateProfile) []webDelegateProfile {
	if len(delegates) == 0 {
		return []webDelegateProfile{}
	}
	names := make([]string, 0, len(delegates))
	for k := range delegates {
		names = append(names, k)
	}
	slices.Sort(names)
	out := make([]webDelegateProfile, 0, len(names))
	for _, k := range names {
		dp := delegates[k]
		out = append(out, webDelegateProfile{
			Name:        k,
			Protocol:    dp.Protocol,
			Binary:      dp.Binary,
			A2AURL:      dp.A2AURL,
			AuthEnv:     dp.AuthEnv,
			Model:       dp.Model,
			ModelFamily: dp.ModelFamily,
		})
	}
	return out
}

func sortedWebRepos(repos map[string]string) []webRepoProfile {
	if len(repos) == 0 {
		return []webRepoProfile{}
	}
	ids := make([]string, 0, len(repos))
	for id := range repos {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	out := make([]webRepoProfile, 0, len(ids))
	for _, id := range ids {
		out = append(out, webRepoProfile{ID: id, Path: repos[id]})
	}
	return out
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	z, ok := s.authorizeZoneParam(w, r)
	if !ok {
		return
	}
	priv := s.authenticate(r)
	if priv != privSecureManager || z != zone.Secure {
		// Restricted open viewer or open-zone view receives display-only metadata without operator nerv.toml internals.
		writeNoStoreJSON(w, http.StatusOK, map[string]any{
			"zone":               z,
			"can_manage":         false,
			"is_manager_session": priv == privSecureManager,
			"deployment_tier":    s.svc.DeploymentTier(),
		})
		return
	}
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()

	cfgPath := s.effectiveConfigPath()
	cfg, err := config.Load(cfgPath)
	if err != nil && !os.IsNotExist(err) {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if cfg == nil {
		cfg = &config.Config{
			DeploymentTier: s.svc.DeploymentTier(),
			Endpoints:      make(map[string]zone.EndpointProfile),
			Integrations:   make(map[string]config.IntegrationProfile),
			Vaults:         make(map[string]config.VaultProfile),
		}
	}
	var cfgDigest string
	if rawBytes, rErr := os.ReadFile(cfgPath); rErr == nil {
		sum := sha256.Sum256(rawBytes)
		cfgDigest = hex.EncodeToString(sum[:])
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"zone":             z,
		"can_manage":       true,
		"config_path":      filepath.Base(cfgPath),
		"config_digest":    cfgDigest,
		"persisted_tier":   s.svc.PersistedDeploymentTier(),
		"deployment_tier":  cfg.DeploymentTier,
		"repos":            sortedWebRepos(cfg.Repos),
		"delegates":        sortedWebDelegates(cfg.Delegates),
		"endpoints":        cfg.AllEndpoints(),
		"integrations":     cfg.AllIntegrations(),
		"vaults":           cfg.AllVaults(),
		"scheduler":        cfg.Scheduler,
		"scheduler_status": s.svc.SchedulerStatus(zone.Secure),
	})
}

func (s *Server) handleSaveSettings(w http.ResponseWriter, r *http.Request) {
	if s.authenticate(r) != privSecureManager {
		writeJSONError(w, http.StatusForbidden, "settings modification requires secure manager privilege")
		return
	}
	var req struct {
		BaseDigest             string                      `json:"base_digest,omitempty"`
		AllowClearIntegrations bool                        `json:"allow_clear_integrations,omitempty"`
		DeploymentTier         string                      `json:"deployment_tier"`
		Repos                  []webRepoProfile            `json:"repos"`
		Delegates              []webDelegateProfile        `json:"delegates"`
		Endpoints              []zone.EndpointProfile      `json:"endpoints"`
		Integrations           []config.IntegrationProfile `json:"integrations"`
		Vaults                 []config.VaultProfile       `json:"vaults"`
		Scheduler              config.SchedulerProfile     `json:"scheduler"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}

	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()

	cfgPath := s.effectiveConfigPath()
	if base := strings.TrimSpace(req.BaseDigest); base != "" {
		if rawBytes, rErr := os.ReadFile(cfgPath); rErr == nil {
			sum := sha256.Sum256(rawBytes)
			currentDigest := hex.EncodeToString(sum[:])
			if currentDigest != base {
				writeJSONError(w, http.StatusConflict, "서버의 nerv.toml이 다른 곳에서 변경되었습니다. 설정 화면을 새로고침한 뒤 다시 저장해 주세요.")
				return
			}
		}
	}
	existing, existingLoadErr := config.Load(cfgPath)
	if existingLoadErr != nil && !os.IsNotExist(existingLoadErr) {
		writeJSONError(w, http.StatusInternalServerError, "failed to load existing runtime configuration")
		return
	}
	nextCfg := &config.Config{
		DeploymentTier: strings.TrimSpace(req.DeploymentTier),
		Endpoints:      make(map[string]zone.EndpointProfile, len(req.Endpoints)),
		Repos:          make(map[string]string),
		Delegates:      make(map[string]config.DelegateProfile),
		Judges:         make(map[zone.Zone]config.JudgeProfile),
		Integrations:   make(map[string]config.IntegrationProfile, len(req.Integrations)),
		Vaults:         make(map[string]config.VaultProfile, len(req.Vaults)),
		Scheduler:      req.Scheduler,
	}
	if existing != nil {
		nextCfg.Workspaces = existing.Workspaces
		nextCfg.Projects = existing.Projects
		if req.Repos == nil {
			for k, v := range existing.Repos {
				nextCfg.Repos[k] = v
			}
		}
		if req.Endpoints == nil {
			for k, v := range existing.Endpoints {
				nextCfg.Endpoints[k] = v
			}
		}
		if req.Vaults == nil {
			for k, v := range existing.Vaults {
				nextCfg.Vaults[k] = v
			}
		}
		if req.Integrations == nil {
			for k, v := range existing.Integrations {
				nextCfg.Integrations[k] = v
			}
		} else if len(req.Integrations) == 0 && len(existing.Integrations) > 0 && !req.AllowClearIntegrations {
			// Guard against accidental full wipe of [integrations.*] from stale or partial UI state.
			for k, v := range existing.Integrations {
				nextCfg.Integrations[k] = v
			}
		}
		if req.Delegates == nil {
			for k, v := range existing.Delegates {
				nextCfg.Delegates[k] = v
			}
		}
		for z, jp := range existing.Judges {
			nextCfg.Judges[z] = jp
		}
	}
	if req.Repos != nil {
		for _, rp := range req.Repos {
			id := strings.TrimSpace(rp.ID)
			path := strings.TrimSpace(rp.Path)
			if id == "" || path == "" {
				continue
			}
			nextCfg.Repos[id] = path
		}
	}
	if req.Delegates != nil {
		for _, dp := range req.Delegates {
			name := strings.TrimSpace(dp.Name)
			if name == "" {
				continue
			}
			a2aURL := strings.TrimSpace(dp.A2AURL)
			if a2aURL != "" {
				u, uErr := url.Parse(a2aURL)
				if uErr != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
					writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("invalid a2a_url for delegate %q", name))
					return
				}
			}
			nextCfg.Delegates[name] = config.DelegateProfile{
				Name:        name,
				Protocol:    strings.ToLower(strings.TrimSpace(dp.Protocol)),
				Binary:      strings.TrimSpace(dp.Binary),
				A2AURL:      a2aURL,
				AuthEnv:     strings.TrimSpace(dp.AuthEnv),
				Model:       strings.TrimSpace(dp.Model),
				ModelFamily: strings.TrimSpace(dp.ModelFamily),
			}
		}
	}
	for _, ep := range req.Endpoints {
		name := strings.TrimSpace(ep.Name)
		if name == "" {
			continue
		}
		ep.Name = name
		if existing != nil {
			if prev, ok := existing.Endpoints[name]; ok {
				if strings.TrimSpace(ep.AuthMode) == "" {
					ep.AuthMode = prev.AuthMode
				}
				if len(ep.Harnesses) == 0 {
					ep.Harnesses = slices.Clone(prev.Harnesses)
				}
				if len(ep.ModelModalities) == 0 {
					ep.ModelModalities = slices.Clone(prev.ModelModalities)
				}
				if len(ep.Capabilities) == 0 {
					ep.Capabilities = slices.Clone(prev.Capabilities)
				}
				if len(ep.Models) == 0 {
					ep.Models = slices.Clone(prev.Models)
				}
			}
		}
		nextCfg.Endpoints[name] = ep
	}
	for _, ip := range req.Integrations {
		name := strings.TrimSpace(ip.Name)
		if name == "" {
			continue
		}
		ip.Name = name
		if ip.SyncMode == "" {
			ip.SyncMode = "envelope_only"
		}
		if ip.Zone == "" {
			ip.Zone = zone.Open
		}
		nextCfg.Integrations[name] = ip
	}
	for _, vp := range req.Vaults {
		name := strings.TrimSpace(vp.Name)
		if name == "" {
			continue
		}
		vp.Name = name
		if vp.Zone == "" {
			vp.Zone = zone.Secure
		}
		nextCfg.Vaults[name] = vp
	}

	// Stage and validate the entire configuration, Web API security boundary, tier transition,
	// ledger compatibility, and connectors in memory BEFORE touching nerv.toml, deployment-tier.json,
	// or live Service runtime state!
	validatedCfg, err := config.ValidateRoundTrip(nextCfg)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, sanitizeSettingsError(err, cfgPath))
		return
	}
	if policyErr := enforceWebSettingsSecurityPolicy(existing, validatedCfg, s.allowLoopback); policyErr != nil {
		writeJSONError(w, http.StatusForbidden, policyErr.Error())
		return
	}
	bundle, err := engine.PrepareRuntimeConfig(r.Context(), s.svc, validatedCfg, engine.Options{
		DisableOSSandbox:     os.Getenv("NERV_DISABLE_OS_SANDBOX") == "1",
		AllowLoopbackTargets: s.allowLoopback,
	})
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, app.ErrPersistedTierDowngrade) || errors.Is(err, app.ErrPersistedTierConfigMissing) {
			status = http.StatusForbidden
		}
		writeJSONError(w, status, sanitizeSettingsError(err, cfgPath))
		return
	}

	var prevBundle app.RuntimeConfigBundle
	var hasPrevBundle bool
	if existing != nil {
		if pb, pbErr := engine.PrepareRuntimeConfig(r.Context(), s.svc, existing, engine.Options{
			DisableOSSandbox:     os.Getenv("NERV_DISABLE_OS_SANDBOX") == "1",
			AllowLoopbackTargets: s.allowLoopback,
		}); pbErr == nil {
			prevBundle = pb
			hasPrevBundle = true
		}
	}

	prevBytes, prevReadErr := os.ReadFile(cfgPath)
	hadPrevFile := prevReadErr == nil
	restorePrevFile := func() error {
		if hadPrevFile {
			return os.WriteFile(cfgPath, prevBytes, 0o600)
		}
		if rmErr := os.Remove(cfgPath); rmErr != nil && !os.IsNotExist(rmErr) {
			return rmErr
		}
		return nil
	}

	if err := config.SaveAtomic(cfgPath, validatedCfg); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to persist runtime configuration")
		return
	}
	if err := s.svc.ApplyRuntimeConfig(bundle); err != nil {
		if rbErr := restorePrevFile(); rbErr != nil {
			writeJSONError(w, http.StatusInternalServerError, "failed to apply runtime configuration and failed to restore previous nerv.toml")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, "failed to apply runtime configuration")
		return
	}

	var cfgDigest string
	if savedBytes, rErr := os.ReadFile(cfgPath); rErr == nil {
		sum := sha256.Sum256(savedBytes)
		cfgDigest = hex.EncodeToString(sum[:])
	}
	changedSections := diffSettingsSections(existing, validatedCfg)
	if auditErr := s.svc.RecordRuntimeConfigChange(r.Context(), s.webActorID(r), validatedCfg.DeploymentTier, cfgDigest, validatedCfg.Scheduler.Enabled, changedSections); auditErr != nil {
		rbFileErr := restorePrevFile()
		var rbMemErr error
		if hasPrevBundle {
			rbMemErr = s.svc.ApplyRuntimeConfig(prevBundle)
		}
		if rbFileErr != nil || rbMemErr != nil {
			writeJSONError(w, http.StatusInternalServerError, "failed to record configuration audit event and rollback was incomplete")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, "failed to record configuration audit event")
		return
	}

	s.broadcastSSE(zone.Secure)
	s.broadcastSSE(zone.Open)
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"saved":            true,
		"deployment_tier":  validatedCfg.DeploymentTier,
		"endpoints":        validatedCfg.AllEndpoints(),
		"judges":           validatedCfg.AllJudges(),
		"integrations":     validatedCfg.AllIntegrations(),
		"vaults":           validatedCfg.AllVaults(),
		"scheduler":        validatedCfg.Scheduler,
		"scheduler_status": s.svc.SchedulerStatus(zone.Secure),
	})
}

func (s *Server) configuredJudges(reader zone.Zone) []config.JudgeProfile {
	cfgPath := s.effectiveConfigPath()
	cfg, err := config.Load(cfgPath)
	if err != nil || cfg == nil {
		return []config.JudgeProfile{}
	}
	all := cfg.AllJudges()
	out := make([]config.JudgeProfile, 0, len(all))
	for _, jp := range all {
		if reader == zone.Secure || jp.Zone == reader {
			out = append(out, jp)
		}
	}
	return out
}

func (s *Server) handleDiagnoseRoleGaps(w http.ResponseWriter, r *http.Request) {
	if s.authenticate(r) != privSecureManager {
		writeJSONError(w, http.StatusForbidden, "role gap diagnosis requires secure manager privilege")
		return
	}
	var req struct {
		Zone zone.Zone `json:"zone"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	z := req.Zone
	if z == "" {
		z = zone.Secure
	}
	diag, err := s.svc.DiagnoseTeamRoleGaps(r.Context(), z)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeNoStoreJSON(w, http.StatusOK, diag)
}

func (s *Server) handleSaveJudge(w http.ResponseWriter, r *http.Request) {
	if s.authenticate(r) != privSecureManager {
		writeJSONError(w, http.StatusForbidden, "judge configuration requires secure manager privilege")
		return
	}
	var req struct {
		Zone            zone.Zone `json:"zone"`
		Delegate        string    `json:"delegate,omitempty"`
		EndpointProfile string    `json:"endpoint_profile,omitempty"`
		Model           string    `json:"model,omitempty"`
		IssueFeatures   []string  `json:"issue_features,omitempty"`
		Delete          bool      `json:"delete,omitempty"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	z := req.Zone
	if z == "" {
		z = zone.Secure
	}
	if !z.Valid() {
		writeJSONError(w, http.StatusBadRequest, zone.ErrInvalidZone.Error())
		return
	}

	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()

	cfgPath := s.effectiveConfigPath()
	cfg, err := config.Load(cfgPath)
	if err != nil {
		if os.IsNotExist(err) {
			writeJSONError(w, http.StatusBadRequest, "nerv.toml이 설정되어 있지 않습니다. 먼저 설정 화면에서 엔드포인트를 등록하세요.")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, "failed to load runtime configuration")
		return
	}
	if cfg.Judges == nil {
		cfg.Judges = make(map[zone.Zone]config.JudgeProfile)
	}
	if req.Delete {
		delete(cfg.Judges, z)
	} else {
		delName := strings.ToLower(strings.TrimSpace(req.Delegate))
		epName := strings.TrimSpace(req.EndpointProfile)
		if delName == "" && epName == "" {
			writeJSONError(w, http.StatusBadRequest, "에이전트 런타임(하네스)을 선택하세요.")
			return
		}
		model := strings.TrimSpace(req.Model)
		if epName != "" {
			ep, ok := cfg.Endpoints[epName]
			if !ok {
				writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("endpoint %q is not configured", epName))
				return
			}
			if ep.Zone != z {
				writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("endpoint %q belongs to zone %q, want %q", epName, ep.Zone, z))
				return
			}
			if model == "" {
				model = strings.TrimSpace(ep.FallbackModel)
			}
		}
		if delName == "" && model == "" {
			writeJSONError(w, http.StatusBadRequest, "판정 모델 ID를 입력하세요.")
			return
		}
		cleanFeatures := make([]string, 0, len(req.IssueFeatures))
		for _, f := range req.IssueFeatures {
			if tf := strings.TrimSpace(f); tf != "" {
				cleanFeatures = append(cleanFeatures, tf)
			}
		}
		cfg.Judges[z] = config.JudgeProfile{
			Zone:            z,
			Delegate:        delName,
			EndpointProfile: epName,
			Model:           model,
			IssueFeatures:   cleanFeatures,
		}
	}

	validatedCfg, err := config.ValidateRoundTrip(cfg)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, config.ErrDeploymentTierViolation) {
			status = http.StatusForbidden
		}
		writeJSONError(w, status, err.Error())
		return
	}
	bundle, err := engine.PrepareRuntimeConfig(r.Context(), s.svc, validatedCfg, engine.Options{
		DisableOSSandbox:     os.Getenv("NERV_DISABLE_OS_SANDBOX") == "1",
		AllowLoopbackTargets: s.allowLoopback,
	})
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := config.SaveAtomic(cfgPath, validatedCfg); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to persist runtime configuration")
		return
	}
	if err := s.svc.ApplyRuntimeConfig(bundle); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to apply judge configuration")
		return
	}
	s.broadcastSSE(zone.Secure)
	s.broadcastSSE(zone.Open)
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"saved":  true,
		"judges": validatedCfg.AllJudges(),
	})
}

func enforceWebSettingsSecurityPolicy(existing, next *config.Config, allowLoopback bool) error {
	var prevVaults map[string]config.VaultProfile
	var prevEndpoints map[string]zone.EndpointProfile
	var prevInts map[string]config.IntegrationProfile
	if existing != nil {
		prevVaults = existing.Vaults
		prevEndpoints = existing.Endpoints
		prevInts = existing.Integrations
	}

	for name, vp := range next.Vaults {
		prev, ok := prevVaults[name]
		if !ok {
			return errors.New("registering new local filesystem vault paths via web API is forbidden; configure [vaults.*] in nerv.toml")
		}
		if strings.TrimSpace(prev.Path) != strings.TrimSpace(vp.Path) {
			return errors.New("modifying local filesystem vault paths via web API is forbidden")
		}
		prevZone := prev.Zone
		if prevZone == "" {
			prevZone = zone.Secure
		}
		nextZone := vp.Zone
		if nextZone == "" {
			nextZone = zone.Secure
		}
		if prevZone != nextZone {
			return errors.New("changing vault security zone via web API is forbidden")
		}
	}

	for name, ep := range next.Endpoints {
		prev, ok := prevEndpoints[name]
		if !ok {
			return errors.New("registering new LLM endpoints via web API is forbidden; configure [endpoints.*] in nerv.toml")
		}
		if strings.TrimSpace(prev.BaseURL) != strings.TrimSpace(ep.BaseURL) ||
			strings.TrimSpace(prev.AuthEnv) != strings.TrimSpace(ep.AuthEnv) ||
			strings.TrimSpace(prev.AuthMode) != strings.TrimSpace(ep.AuthMode) ||
			prev.Zone != ep.Zone ||
			prev.ApprovedForSecure != ep.ApprovedForSecure ||
			!slices.Equal(prev.AllowedDomains, ep.AllowedDomains) {
			return errors.New("modifying endpoint base_url, auth_env, auth_mode, zone, approved_for_secure, or allowed_domains via web API is forbidden")
		}
	}

	allowedAuthByOrigin := make(map[string]map[string]bool)
	allowedWebhookByOrigin := make(map[string]map[string]bool)
	for _, oldInt := range prevInts {
		orig := canonicalSettingsOrigin(oldInt.Provider, oldInt.APIBaseURL)
		if orig == "" {
			continue
		}
		if a := strings.TrimSpace(oldInt.AuthEnv); a != "" {
			if allowedAuthByOrigin[orig] == nil {
				allowedAuthByOrigin[orig] = make(map[string]bool)
			}
			allowedAuthByOrigin[orig][a] = true
		}
		if ws := strings.TrimSpace(oldInt.WebhookSecretEnv); ws != "" {
			if allowedWebhookByOrigin[orig] == nil {
				allowedWebhookByOrigin[orig] = make(map[string]bool)
			}
			allowedWebhookByOrigin[orig][ws] = true
		}
	}

	for name, ip := range next.Integrations {
		prev, exists := prevInts[name]
		orig := canonicalSettingsOrigin(ip.Provider, ip.APIBaseURL)
		authEnv := strings.TrimSpace(ip.AuthEnv)
		webhookEnv := strings.TrimSpace(ip.WebhookSecretEnv)
		if exists {
			prevZone := prev.Zone
			if prevZone == "" {
				prevZone = zone.Open
			}
			if prevZone != ip.Zone {
				return errors.New("changing connector security zone via web API is forbidden")
			}
			if !strings.EqualFold(strings.TrimSpace(prev.Provider), strings.TrimSpace(ip.Provider)) {
				return errors.New("changing connector provider via web API is forbidden")
			}
			if !sameSettingsURLOrigin(prev.APIBaseURL, ip.APIBaseURL) {
				return errors.New("changing connector api_base_url origin via web API is forbidden")
			}
			if authEnv != "" && authEnv != strings.TrimSpace(prev.AuthEnv) && !allowedAuthByOrigin[orig][authEnv] {
				return errors.New("binding an unapproved auth_env credential to connector host via web API is forbidden; configure auth_env in nerv.toml")
			}
			if webhookEnv != "" && webhookEnv != strings.TrimSpace(prev.WebhookSecretEnv) && !allowedWebhookByOrigin[orig][webhookEnv] {
				return errors.New("binding an unapproved webhook_secret_env credential to connector host via web API is forbidden; configure webhook_secret_env in nerv.toml")
			}
			if ip.AutoPR && !ip.AllowOutboundPush {
				return errors.New("auto_pr requires allow_outbound_push = true in nerv.toml")
			}
			if ip.AllowOutboundPush {
				if !prev.AllowOutboundPush ||
					strings.TrimSpace(prev.Repo) != strings.TrimSpace(ip.Repo) ||
					strings.TrimSpace(prev.Project) != strings.TrimSpace(ip.Project) ||
					strings.TrimSpace(prev.App) != strings.TrimSpace(ip.App) {
					return errors.New("enabling allow_outbound_push or retargeting an outbound-push connector via web API is forbidden")
				}
			}
		} else {
			if ip.AutoPR {
				return errors.New("enabling auto_pr on a new connector via web API is forbidden; configure it in nerv.toml")
			}
			if ip.AllowOutboundPush {
				return errors.New("enabling allow_outbound_push via web API is forbidden; configure it in nerv.toml")
			}
			if ip.Zone == zone.Secure && !isPrivateSettingsOrigin(ip.APIBaseURL, allowLoopback) {
				return errors.New("registering a secure-zone connector targeting a public external host via web API is forbidden; configure it in nerv.toml")
			}
			if authEnv != "" && (orig == "" || !allowedAuthByOrigin[orig][authEnv]) {
				return errors.New("binding auth_env on a new connector via web API requires an operator-authorized credential for that host in nerv.toml")
			}
			if webhookEnv != "" && (orig == "" || !allowedWebhookByOrigin[orig][webhookEnv]) {
				return errors.New("binding webhook_secret_env on a new connector via web API requires an operator-authorized credential for that host in nerv.toml")
			}
		}
	}
	return nil
}

func canonicalSettingsOrigin(provider, rawURL string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(rawURL), "/")
	if trimmed == "" && strings.EqualFold(strings.TrimSpace(provider), "github") {
		trimmed = "https://api.github.com"
	}
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	return strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host)
}

func sameSettingsURLOrigin(a, b string) bool {
	ta := strings.TrimRight(strings.TrimSpace(a), "/")
	tb := strings.TrimRight(strings.TrimSpace(b), "/")
	if ta == tb {
		return true
	}
	if ta == "" || tb == "" {
		return false
	}
	ua, errA := url.Parse(ta)
	ub, errB := url.Parse(tb)
	if errA != nil || errB != nil || ua.Host == "" || ub.Host == "" {
		return false
	}
	return strings.EqualFold(ua.Scheme, ub.Scheme) && strings.EqualFold(ua.Host, ub.Host)
}

func isPrivateSettingsOrigin(rawURL string, allowLoopback bool) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Hostname() == "" {
		return false
	}
	host := strings.ToLower(strings.Trim(u.Hostname(), "[]"))
	if strings.HasSuffix(host, ".internal") || strings.HasSuffix(host, ".corp") || strings.HasSuffix(host, ".lan") {
		return true
	}
	if allowLoopback && (host == "localhost" || strings.HasSuffix(host, ".localhost")) {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsPrivate() || (allowLoopback && ip.IsLoopback())
	}
	return false
}

func sanitizeSettingsError(err error, cfgPath string) string {
	if err == nil {
		return ""
	}
	var pathErr *os.PathError
	if errors.As(err, &pathErr) {
		return "invalid filesystem path in configuration"
	}
	msg := err.Error()
	if clean := strings.TrimSpace(cfgPath); clean != "" && clean != "nerv.toml" {
		msg = strings.ReplaceAll(msg, clean, "nerv.toml")
		if dir := filepath.Dir(clean); dir != "" && dir != "." && dir != "/" {
			msg = strings.ReplaceAll(msg, dir, "<config-dir>")
		}
	}
	return msg
}

func diffSettingsSections(prev, next *config.Config) []string {
	var changed []string
	prevTier := ""
	var prevSched config.SchedulerProfile
	if prev != nil {
		prevTier = prev.DeploymentTier
		prevSched = prev.Scheduler
	}
	if prevTier != next.DeploymentTier {
		changed = append(changed, "deployment_tier")
	}
	if prevSched != next.Scheduler {
		changed = append(changed, "scheduler")
	}
	prevEP, _ := json.Marshal(func() any {
		if prev == nil {
			return []zone.EndpointProfile(nil)
		}
		return prev.AllEndpoints()
	}())
	nextEP, _ := json.Marshal(next.AllEndpoints())
	if string(prevEP) != string(nextEP) {
		changed = append(changed, "endpoints")
	}
	prevInt, _ := json.Marshal(func() any {
		if prev == nil {
			return []config.IntegrationProfile(nil)
		}
		return prev.AllIntegrations()
	}())
	nextInt, _ := json.Marshal(next.AllIntegrations())
	if string(prevInt) != string(nextInt) {
		changed = append(changed, "integrations")
	}
	prevV, _ := json.Marshal(func() any {
		if prev == nil {
			return []config.VaultProfile(nil)
		}
		return prev.AllVaults()
	}())
	nextV, _ := json.Marshal(next.AllVaults())
	if string(prevV) != string(nextV) {
		changed = append(changed, "vaults")
	}
	if len(changed) == 0 {
		changed = []string{"unchanged"}
	}
	return changed
}

func (s *Server) handleDoctor(w http.ResponseWriter, r *http.Request) {
	if s.authenticate(r) != privSecureManager {
		writeJSONError(w, http.StatusForbidden, "doctor diagnostics require secure manager privilege")
		return
	}
	cfgPath := s.effectiveConfigPath()
	var effTier, tierMode string
	var cfgViolations []string
	var loadedCfg *config.Config
	if cfg, err := config.Load(cfgPath); err == nil && cfg != nil {
		loadedCfg = cfg
		t, viols, _ := cfg.ValidateDeploymentTier()
		effTier = t
		cfgViolations = viols
		if cfg.DeploymentTier != "" {
			tierMode = "declared"
		} else {
			tierMode = "inferred"
		}
	} else if err != nil && !os.IsNotExist(err) {
		cfgViolations = append(cfgViolations, err.Error())
	}
	probes := make(map[string]port.DelegateAdapter, len(engine.DefaultHarnesses))
	for _, h := range engine.DefaultHarnesses {
		probes[h] = delegate.NewCLIDelegate(delegate.Config{Harness: h})
	}
	if loadedCfg != nil {
		for name, dp := range loadedCfg.Delegates {
			if strings.EqualFold(strings.TrimSpace(dp.Protocol), "a2a") || strings.TrimSpace(dp.A2AURL) != "" {
				probes[name] = delegate.NewA2ADelegate(delegate.A2AConfig{
					Name:        name,
					BaseURL:     dp.A2AURL,
					AuthEnv:     dp.AuthEnv,
					Model:       dp.Model,
					ModelFamily: dp.ModelFamily,
				})
			}
		}
	}
	rep := s.svc.RunDoctor(r.Context(), effTier, tierMode, cfgViolations, probes)
	writeNoStoreJSON(w, http.StatusOK, rep)
}

func (s *Server) handleGetA2ACard(w http.ResponseWriter, r *http.Request) {
	if s.authenticate(r) != privSecureManager {
		writeJSONError(w, http.StatusForbidden, "a2a agent card inspection requires secure manager privilege")
		return
	}
	name := strings.TrimSpace(r.URL.Query().Get("delegate"))
	if name == "" {
		writeJSONError(w, http.StatusBadRequest, "missing delegate query parameter")
		return
	}
	cfg, err := config.Load(s.effectiveConfigPath())
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "runtime configuration unavailable")
		return
	}
	dp, ok := cfg.Delegates[name]
	if !ok || strings.TrimSpace(dp.A2AURL) == "" {
		writeJSONError(w, http.StatusNotFound, "a2a delegate not configured")
		return
	}
	del := delegate.NewA2ADelegate(delegate.A2AConfig{
		Name:        name,
		BaseURL:     dp.A2AURL,
		AuthEnv:     dp.AuthEnv,
		Model:       dp.Model,
		ModelFamily: dp.ModelFamily,
		Timeout:     8 * time.Second,
	})
	card, err := del.FetchAgentCard(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{"delegate": name, "card": card})
}
