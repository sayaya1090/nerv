package web

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/adapter/nodecatalog"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func (s *Server) registerPeerUpgradeRoutes() {
	s.mux.HandleFunc("GET /api/peers/upgrade", s.handleGetClusterUpgradeStatus)
	s.mux.HandleFunc("PUT /api/peers/upgrade/config", s.handleUpdateUpgradeConfig)
	s.mux.HandleFunc("POST /api/peers/upgrade/check", s.handleCheckReleaseFeed)
	s.mux.HandleFunc("POST /api/peers/upgrade/detect", s.handleDetectPeerUpgrade)
	s.mux.HandleFunc("POST /api/peers/upgrade/trigger", s.handleTriggerManualUpgrade)
	s.mux.HandleFunc("POST /api/peers/upgrade/{upgradeID}/approve", s.handleApproveClusterUpgrade)
	s.mux.HandleFunc("POST /api/peers/upgrade/{upgradeID}/apply-local", s.handleApplyLocalUpgrade)
	s.mux.HandleFunc("POST /api/peers/upgrade/{upgradeID}/cancel", s.handleCancelClusterUpgrade)
	s.mux.HandleFunc("GET /api/peers/upgrade/{upgradeID}/artifact", s.handleDownloadStagedUpgradeArtifact)
	s.mux.HandleFunc("POST /api/peers/upgrade/{upgradeID}/ack", s.handleAckPeerUpgrade)
	s.mux.HandleFunc("POST /api/peers/upgrade/sync", s.handleSyncPeerUpgrades)
}

func (s *Server) ensureUpgradeManager() *nodecatalog.ClusterUpgradeManager {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	if s.upgradeMgr != nil {
		return s.upgradeMgr
	}
	stateDir := strings.TrimSpace(s.setupStateDir)
	if stateDir == "" {
		stateDir = os.TempDir()
	}
	feedURL := nodecatalog.DefaultReleaseFeedURL
	if cfgPath := s.effectiveConfigPath(); strings.TrimSpace(cfgPath) != "" {
		if cfg, err := config.Load(cfgPath); err == nil && cfg != nil && strings.TrimSpace(cfg.Upgrade.ReleaseFeedURL) != "" {
			feedURL = strings.TrimSpace(cfg.Upgrade.ReleaseFeedURL)
		}
	}
	localVer := nodecatalog.NodeVersionInfo{
		Version:         "v1.0.0",
		ProtocolVersion: nodecatalog.DefaultProtocolVersion,
		ReleaseChannel:  "stable",
	}
	if s.nodeCatalog != nil {
		if lv := s.nodeCatalog.LocalVersionInfo(); strings.TrimSpace(lv.Version) != "" {
			localVer = lv
		}
	}
	s.upgradeMgr = nodecatalog.NewClusterUpgradeManager(stateDir, localVer, feedURL, s.peerPairClient)
	if s.peerUpgradeApplyOpts != nil {
		s.upgradeMgr.SetLocalApplyOptions(*s.peerUpgradeApplyOpts)
	}
	if s.nodeCatalog != nil {
		s.nodeCatalog.SetUpgradeManager(s.upgradeMgr)
	}
	return s.upgradeMgr
}

func (s *Server) defaultTargetPeerIDs() []string {
	if s.nodeCatalog == nil {
		return nil
	}
	peers := s.nodeCatalog.ListPeers()
	ids := make([]string, 0, len(peers))
	for _, p := range peers {
		ids = append(ids, p.ID)
	}
	return ids
}

func (s *Server) handleGetClusterUpgradeStatus(w http.ResponseWriter, r *http.Request) {
	if s.authenticate(r) != privSecureManager {
		writeJSONError(w, http.StatusForbidden, "node administrator required")
		return
	}
	mgr := s.ensureUpgradeManager()
	var livePeers []nodecatalog.PeerLiveStatus
	if s.nodeCatalog != nil {
		livePeers = s.nodeCatalog.ProbeAllPeers(r.Context(), s.peerPairClient)
	} else {
		livePeers = []nodecatalog.PeerLiveStatus{}
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"local_version":    mgr.LocalVersion(),
		"release_feed_url": mgr.FeedURL(),
		"peers":            livePeers,
		"upgrades":         mgr.ListUpgrades(),
	})
}

func (s *Server) handleUpdateUpgradeConfig(w http.ResponseWriter, r *http.Request) {
	if s.authenticate(r) != privSecureManager {
		writeJSONError(w, http.StatusForbidden, "node administrator required")
		return
	}
	var req struct {
		ReleaseFeedURL string `json:"release_feed_url"`
		AutoSync       *bool  `json:"auto_sync,omitempty"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	mgr := s.ensureUpgradeManager()
	if err := mgr.SetFeedURL(req.ReleaseFeedURL); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	s.settingsMu.Lock()
	cfgPath := s.effectiveConfigPath()
	if strings.TrimSpace(cfgPath) != "" {
		if cfg, err := config.Load(cfgPath); err == nil && cfg != nil {
			cfg.Upgrade.ReleaseFeedURL = mgr.FeedURL()
			if req.AutoSync != nil {
				cfg.Upgrade.AutoSync = *req.AutoSync
			}
			_ = config.SaveAtomic(cfgPath, cfg)
		}
	}
	s.settingsMu.Unlock()

	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"saved":            true,
		"release_feed_url": mgr.FeedURL(),
	})
}

func (s *Server) handleCheckReleaseFeed(w http.ResponseWriter, r *http.Request) {
	if s.authenticate(r) != privSecureManager {
		writeJSONError(w, http.StatusForbidden, "node administrator required")
		return
	}
	var req struct {
		FeedURL string `json:"feed_url,omitempty"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)

	mgr := s.ensureUpgradeManager()
	entries, usedURL, err := mgr.CheckFeed(r.Context(), req.FeedURL)
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, err.Error())
		return
	}
	local := mgr.LocalVersion()
	latestVer := ""
	for _, e := range entries {
		if e.Yanked || nodecatalog.IsDevVersion(e.Version) {
			continue
		}
		if latestVer == "" || nodecatalog.CompareSemver(e.Version, latestVer) > 0 {
			latestVer = e.Version
		}
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"feed_url":         usedURL,
		"local_version":    local,
		"latest_verified":  latestVer,
		"update_available": latestVer != "" && !local.IsDevBuild && nodecatalog.CompareSemver(latestVer, local.Version) > 0,
		"releases":         entries,
	})
}

func (s *Server) handleDetectPeerUpgrade(w http.ResponseWriter, r *http.Request) {
	if s.authenticate(r) != privSecureManager {
		writeJSONError(w, http.StatusForbidden, "node administrator required")
		return
	}
	var req struct {
		PeerID      string   `json:"peer_id"`
		PeerVersion string   `json:"peer_version"`
		TargetPeers []string `json:"target_peers,omitempty"`
		FeedURL     string   `json:"feed_url,omitempty"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	targets := req.TargetPeers
	if len(targets) == 0 {
		targets = s.defaultTargetPeerIDs()
	}
	mgr := s.ensureUpgradeManager()
	man, err := mgr.ProposeFromPeerVersion(r.Context(), req.PeerID, req.PeerVersion, targets, req.FeedURL)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"upgrade": man,
	})
}

func (s *Server) handleTriggerManualUpgrade(w http.ResponseWriter, r *http.Request) {
	if s.authenticate(r) != privSecureManager {
		writeJSONError(w, http.StatusForbidden, "node administrator required")
		return
	}
	var req struct {
		Version     string   `json:"version"`
		TargetPeers []string `json:"target_peers,omitempty"`
		FeedURL     string   `json:"feed_url,omitempty"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	targets := req.TargetPeers
	if len(targets) == 0 {
		targets = s.defaultTargetPeerIDs()
	}
	mgr := s.ensureUpgradeManager()
	man, err := mgr.TriggerManualUpgrade(r.Context(), req.Version, targets, req.FeedURL)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"upgrade": man,
	})
}

func (s *Server) handleApproveClusterUpgrade(w http.ResponseWriter, r *http.Request) {
	if s.authenticate(r) != privSecureManager {
		writeJSONError(w, http.StatusForbidden, "node administrator required")
		return
	}
	upgradeID := strings.TrimSpace(r.PathValue("upgradeID"))
	mgr := s.ensureUpgradeManager()
	man, err := mgr.ApproveAndStage(r.Context(), upgradeID)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"approved": true,
		"upgrade":  man,
	})
}

func (s *Server) handleApplyLocalUpgrade(w http.ResponseWriter, r *http.Request) {
	if s.authenticate(r) != privSecureManager {
		writeJSONError(w, http.StatusForbidden, "node administrator required")
		return
	}
	upgradeID := strings.TrimSpace(r.PathValue("upgradeID"))
	mgr := s.ensureUpgradeManager()
	opts := s.buildPeerApplyOptions()
	man, err := mgr.ApplyLocalUpgradeWithOptions(r.Context(), upgradeID, opts, false)
	if err != nil {
		status := http.StatusBadRequest
		if strings.Contains(err.Error(), "not found") {
			status = http.StatusNotFound
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	restartScheduled := opts.RestartFunc != nil
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"applied":           true,
		"restart_scheduled": restartScheduled,
		"upgrade":           man,
	})
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}
	if opts.RestartFunc != nil {
		restartFn := opts.RestartFunc
		snap := man
		go func() {
			time.Sleep(150 * time.Millisecond)
			_ = restartFn(context.Background(), snap)
		}()
	}
}

func (s *Server) handleCancelClusterUpgrade(w http.ResponseWriter, r *http.Request) {
	if s.authenticate(r) != privSecureManager {
		writeJSONError(w, http.StatusForbidden, "node administrator required")
		return
	}
	upgradeID := strings.TrimSpace(r.PathValue("upgradeID"))
	var req struct {
		Reason string `json:"reason,omitempty"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	if strings.TrimSpace(req.Reason) == "" {
		req.Reason = "operator_cancelled"
	}
	mgr := s.ensureUpgradeManager()
	man, err := mgr.CancelAndCleanup(upgradeID, req.Reason)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"cancelled": true,
		"upgrade":   man,
	})
}

func (s *Server) handleDownloadStagedUpgradeArtifact(w http.ResponseWriter, r *http.Request) {
	if s.authenticate(r) != privSecureManager {
		writeJSONError(w, http.StatusForbidden, "node administrator or paired peer required")
		return
	}
	upgradeID := strings.TrimSpace(r.PathValue("upgradeID"))
	peerID := strings.TrimSpace(r.URL.Query().Get("peer_id"))
	mgr := s.ensureUpgradeManager()
	artPath, man, err := mgr.OpenStagedArtifact(upgradeID, peerID)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, err.Error())
		return
	}
	w.Header().Set("X-Nerv-Upgrade-ID", man.UpgradeID)
	w.Header().Set("X-Nerv-Upgrade-Version", man.Version)
	w.Header().Set("X-Nerv-Upgrade-SHA256", man.SHA256)
	w.Header().Set("Cache-Control", "no-store")
	http.ServeFile(w, r, artPath)
}

func (s *Server) handleAckPeerUpgrade(w http.ResponseWriter, r *http.Request) {
	if s.authenticate(r) != privSecureManager {
		writeJSONError(w, http.StatusForbidden, "node administrator required")
		return
	}
	upgradeID := strings.TrimSpace(r.PathValue("upgradeID"))
	var req struct {
		PeerID string `json:"peer_id"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	mgr := s.ensureUpgradeManager()
	man, err := mgr.MarkPeerApplied(upgradeID, req.PeerID)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"upgrade": man,
	})
}

func (s *Server) peerUpgradeAutoSyncEnabled() bool {
	s.settingsMu.Lock()
	cfgPath := s.effectiveConfigPath()
	s.settingsMu.Unlock()
	if strings.TrimSpace(cfgPath) == "" {
		return false
	}
	cfg, err := config.Load(cfgPath)
	return err == nil && cfg != nil && cfg.Upgrade.AutoSync
}

func (s *Server) buildPeerApplyOptions() nodecatalog.PeerApplyOptions {
	s.settingsMu.Lock()
	override := s.peerUpgradeApplyOpts
	stateDir := strings.TrimSpace(s.setupStateDir)
	s.settingsMu.Unlock()
	if override != nil {
		opts := *override
		if opts.StateDir == "" {
			opts.StateDir = stateDir
		}
		if opts.OverrideClient == nil {
			opts.OverrideClient = s.peerPairClient
		}
		return opts
	}
	return nodecatalog.PeerApplyOptions{
		StateDir:       stateDir,
		OverrideClient: s.peerPairClient,
	}
}

// StartPeerUpgradePoller periodically polls paired coordinators for staged upgrades
// whenever `[upgrade] auto_sync = true` is enabled, pulling and SHA-256 verifying
// artifacts via nodecatalog.PullAndVerifyFromCoordinator, applying them atomically,
// and acknowledging completion back to the coordinator over mTLS.
func (s *Server) StartPeerUpgradePoller(ctx context.Context, interval time.Duration) {
	if s == nil || s.nodeCatalog == nil {
		return
	}
	if interval <= 0 {
		interval = 60 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if !s.peerUpgradeAutoSyncEnabled() {
				continue
			}
			results := s.nodeCatalog.PollAndApplyUpgrades(ctx, s.buildPeerApplyOptions())
			if len(results) > 0 {
				s.broadcastSSE(zone.Secure)
			}
		}
	}
}

func (s *Server) handleSyncPeerUpgrades(w http.ResponseWriter, r *http.Request) {
	if s.authenticate(r) != privSecureManager {
		writeJSONError(w, http.StatusForbidden, "node administrator required")
		return
	}
	if s.nodeCatalog == nil {
		writeNoStoreJSON(w, http.StatusOK, map[string]any{"results": []nodecatalog.PeerApplyResult{}})
		return
	}
	results := s.nodeCatalog.PollAndApplyUpgrades(r.Context(), s.buildPeerApplyOptions())
	if results == nil {
		results = []nodecatalog.PeerApplyResult{}
	}
	if len(results) > 0 {
		s.broadcastSSE(zone.Secure)
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"results": results,
	})
}
