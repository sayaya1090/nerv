package web

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/adapter/nodecatalog"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func (s *Server) registerPeerRoutes() {
	s.mux.HandleFunc("GET /api/peers", s.handleListPeers)
	s.mux.HandleFunc("POST /api/peers/invite", s.handleCreatePeerInvite)
	// Note: Standard remote pairing hits POST /api/peers/pair directly on the nodecatalog mTLS HTTPS listener.
	// This console route is retained for backward compatibility when the web console itself serves HTTPS.
	s.mux.HandleFunc("POST /api/peers/pair", s.handleAcceptPeerPairing)
	s.mux.HandleFunc("POST /api/peers/register", s.handleRegisterPeerWithInvite)
	s.mux.HandleFunc("PUT /api/peers/{peerID}/publish", s.handleUpdatePeerPublish)
	s.mux.HandleFunc("DELETE /api/peers/{peerID}", s.handleDeletePeer)
	s.registerPeerWorkspaceMetaRoutes()
	s.registerPeerUpgradeRoutes()
}

func (s *Server) handleListPeers(w http.ResponseWriter, r *http.Request) {
	if s.authenticate(r) != privSecureManager {
		writeJSONError(w, http.StatusForbidden, "node administrator required")
		return
	}
	if s.nodeCatalog == nil {
		writeNoStoreJSON(w, http.StatusOK, map[string]any{
			"enabled": false,
			"peers":   []nodecatalog.Peer{},
		})
		return
	}
	nodeID, listen, certPin := s.nodeCatalog.LocalInfo()
	wsIDs := make([]string, 0)
	for _, ws := range s.svc.Workspaces() {
		wsIDs = append(wsIDs, ws.ID)
	}
	seatsMap, _ := s.svc.ListSeats(r.Context(), zone.Secure)
	seatIDs := make([]string, 0, len(seatsMap))
	for sid := range seatsMap {
		seatIDs = append(seatIDs, sid)
	}
	slices.Sort(seatIDs)
	rawPeers := s.nodeCatalog.ListPeers()
	liveStatuses := s.nodeCatalog.ProbeAllPeers(r.Context(), s.peerPairClient)
	liveByID := make(map[string]nodecatalog.PeerLiveStatus, len(liveStatuses))
	for _, st := range liveStatuses {
		liveByID[st.PeerID] = st
	}
	type peerWithLiveStatus struct {
		nodecatalog.Peer
		Status          string `json:"status"`
		LatencyMS       int64  `json:"latency_ms"`
		CheckedAt       string `json:"checked_at"`
		Error           string `json:"error,omitempty"`
		Version         string `json:"version,omitempty"`
		CommitSHA       string `json:"commit_sha,omitempty"`
		ProtocolVersion string `json:"protocol_version,omitempty"`
		ReleaseChannel  string `json:"release_channel,omitempty"`
		IsDevBuild      bool   `json:"is_dev_build"`
		VersionRelation string `json:"version_relation"`
	}
	enrichedPeers := make([]peerWithLiveStatus, 0, len(rawPeers))
	for _, p := range rawPeers {
		st := liveByID[p.ID]
		if st.Status == "" {
			st.Status = "offline"
		}
		if st.VersionRelation == "" {
			st.VersionRelation = "unknown"
		}
		enrichedPeers = append(enrichedPeers, peerWithLiveStatus{
			Peer:            p,
			Status:          st.Status,
			LatencyMS:       st.LatencyMS,
			CheckedAt:       st.CheckedAt,
			Error:           st.Error,
			Version:         st.Version,
			CommitSHA:       st.CommitSHA,
			ProtocolVersion: st.ProtocolVersion,
			ReleaseChannel:  st.ReleaseChannel,
			IsDevBuild:      st.IsDevBuild,
			VersionRelation: st.VersionRelation,
		})
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"enabled":           true,
		"local_node":        nodeID,
		"local_listen":      listen,
		"local_cert_sha256": certPin,
		"local_version":     s.nodeCatalog.LocalVersionInfo(),
		"peers":             enrichedPeers,
		"workspaces":        wsIDs,
		"seats":             seatIDs,
	})
}

func (s *Server) handleCreatePeerInvite(w http.ResponseWriter, r *http.Request) {
	if s.authenticate(r) != privSecureManager {
		writeJSONError(w, http.StatusForbidden, "node administrator required")
		return
	}
	if s.nodeCatalog == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "node catalog is not enabled on this node")
		return
	}
	var req struct {
		Zone         zone.Zone `json:"zone"`
		Project      string    `json:"project"`
		AdvertiseURL string    `json:"advertise_url"`
		TTLMinutes   int       `json:"ttl_minutes"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	if !req.Zone.Valid() {
		req.Zone = zone.Secure
	}
	ttl := nodecatalog.DefaultInviteTTL
	if req.TTLMinutes > 0 && req.TTLMinutes <= 60 {
		ttl = time.Duration(req.TTLMinutes) * time.Minute
	}
	advURL := strings.TrimSpace(req.AdvertiseURL)
	if advURL == "" {
		_, listen, _ := s.nodeCatalog.LocalInfo()
		advURL = derivePeerAdvertiseURL(r, listen)
	}
	key, bundle, err := s.nodeCatalog.CreateInvite(req.Zone, req.Project, advURL, ttl)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"invite_key": key,
		"bundle":     bundle,
	})
}

// derivePeerAdvertiseURL derives a remote-routable https://<host>:<catalog-port> URL
// from the incoming HTTP request's X-Forwarded-Host / Host header when the local
// node catalog listens on a wildcard address (0.0.0.0, ::, or :port).
// Returns "" if the listen address is already concrete or if the request host is
// loopback/unspecified (so CreateInvite fails closed with 400).
func derivePeerAdvertiseURL(r *http.Request, listenAddr string) string {
	listenHost, listenPort, err := net.SplitHostPort(strings.TrimSpace(listenAddr))
	if err != nil || strings.TrimSpace(listenPort) == "" {
		return ""
	}
	lh := strings.TrimSpace(strings.Trim(listenHost, "[]"))
	isWildcardListen := lh == "" || lh == "0.0.0.0" || lh == "::"
	if !isWildcardListen {
		if ip := net.ParseIP(lh); ip != nil && ip.IsUnspecified() {
			isWildcardListen = true
		}
	}
	if !isWildcardListen {
		return ""
	}
	if r == nil {
		return ""
	}
	rawHost := strings.TrimSpace(r.Header.Get("X-Forwarded-Host"))
	if idx := strings.Index(rawHost, ","); idx >= 0 {
		rawHost = strings.TrimSpace(rawHost[:idx])
	}
	if rawHost == "" {
		rawHost = strings.TrimSpace(r.Host)
	}
	if rawHost == "" {
		return ""
	}
	reqHost := rawHost
	if h, _, splitErr := net.SplitHostPort(rawHost); splitErr == nil {
		reqHost = h
	}
	reqHost = strings.TrimSpace(strings.Trim(reqHost, "[]"))
	lower := strings.ToLower(reqHost)
	if reqHost == "" || lower == "localhost" || lower == "0.0.0.0" || lower == "::" || lower == "::1" {
		return ""
	}
	if ip := net.ParseIP(reqHost); ip != nil && (ip.IsUnspecified() || ip.IsLoopback()) {
		return ""
	}
	return "https://" + net.JoinHostPort(reqHost, listenPort)
}

func (s *Server) handleAcceptPeerPairing(w http.ResponseWriter, r *http.Request) {
	if s.nodeCatalog == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "node catalog is not enabled on this node")
		return
	}
	var req nodecatalog.PairingRequest
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	peer, err := s.nodeCatalog.AcceptPairing(req, time.Now().UTC())
	if err != nil {
		status := http.StatusBadRequest
		switch {
		case errors.Is(err, nodecatalog.ErrPairingTokenInvalid), errors.Is(err, nodecatalog.ErrPairingTokenExpired):
			status = http.StatusUnauthorized
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.broadcastSSE(peer.Zone)
	resp := map[string]any{
		"paired": true,
		"peer":   peer,
	}
	if meta := s.buildWorkspaceMetaSnapshot(peer.Project); meta != nil {
		resp["workspace_meta"] = meta
	}
	writeNoStoreJSON(w, http.StatusOK, resp)
}

func (s *Server) handleRegisterPeerWithInvite(w http.ResponseWriter, r *http.Request) {
	if s.authenticate(r) != privSecureManager {
		writeJSONError(w, http.StatusForbidden, "node administrator required")
		return
	}
	if s.nodeCatalog == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "node catalog is not enabled on this node")
		return
	}
	var req struct {
		InviteKey       string `json:"invite_key"`
		LocalURL        string `json:"local_url"`
		SendHandoffs    bool   `json:"send_handoffs"`
		CreateWorkspace bool   `json:"create_workspace"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	bundle, err := nodecatalog.ParseInviteKey(req.InviteKey)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	// Fail-closed workspace existence check: never auto-create missing workspace unless operator explicitly opts in.
	if _, wsExists := s.svc.Workspace(bundle.Project); !wsExists {
		// Also check if bundle.Project matches a configured repository (legacy repo-scoped peer).
		repoExists := s.svc.ConfiguredRepoPath(bundle.Zone, bundle.Project) != ""
		if !repoExists {
			if !req.CreateWorkspace {
				writeNoStoreJSON(w, http.StatusConflict, map[string]any{
					"error":             fmt.Sprintf("workspace %q does not exist on this node; set create_workspace=true to create it explicitly", bundle.Project),
					"missing_workspace": bundle.Project,
				})
				return
			}
			if err := s.createLocalWorkspaceExplicitly(bundle.Project); err != nil {
				writeJSONError(w, http.StatusInternalServerError, err.Error())
				return
			}
		}
	}
	peer, remoteMeta, err := s.nodeCatalog.PairWithRemoteWithMeta(r.Context(), bundle, req.LocalURL, req.SendHandoffs, s.peerPairClient)
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, err.Error())
		return
	}
	if remoteMeta != nil {
		_, _ = s.applyRemoteWorkspaceMeta(*remoteMeta, true)
	}
	s.broadcastSSE(peer.Zone)
	resp := map[string]any{
		"paired": true,
		"peer":   peer,
	}
	if remoteMeta != nil {
		resp["workspace_meta"] = remoteMeta
	}
	writeNoStoreJSON(w, http.StatusOK, resp)
}

func (s *Server) createLocalWorkspaceExplicitly(wsID string) error {
	cleanID := strings.TrimSpace(wsID)
	if cleanID == "" {
		return errors.New("workspace id is required")
	}
	ws := workspace.Workspace{ID: cleanID, Name: cleanID}
	all := make(map[string]workspace.Workspace)
	for _, existing := range s.svc.Workspaces() {
		all[existing.ID] = existing
	}
	all[cleanID] = ws
	s.svc.WithWorkspaces(all)

	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	path := s.effectiveConfigPath()
	if strings.TrimSpace(path) == "" {
		return nil
	}
	cfg, err := config.Load(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if cfg.Workspaces == nil {
		cfg.Workspaces = map[string]workspace.Workspace{}
	}
	if _, exists := cfg.Workspaces[cleanID]; !exists {
		cfg.Workspaces[cleanID] = ws
		return config.SaveAtomic(path, cfg)
	}
	return nil
}

func (s *Server) handleUpdatePeerPublish(w http.ResponseWriter, r *http.Request) {
	if s.authenticate(r) != privSecureManager {
		writeJSONError(w, http.StatusForbidden, "node administrator required")
		return
	}
	if s.nodeCatalog == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "node catalog is not enabled on this node")
		return
	}
	peerID := strings.TrimSpace(r.PathValue("peerID"))
	var req struct {
		SendHandoffs *bool                     `json:"send_handoffs,omitempty"`
		Publish      []nodecatalog.Publication `json:"publish,omitempty"`
		// Single-seat convenience toggle used by /seats card toggle.
		ToggleSeat *struct {
			Seat        string `json:"seat"`
			Enabled     bool   `json:"enabled"`
			Role        string `json:"role,omitempty"`
			Handoff     bool   `json:"handoff"`
			Environment string `json:"environment,omitempty"`
		} `json:"toggle_seat,omitempty"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	nextPublish := req.Publish
	if req.ToggleSeat != nil {
		targetSeat := strings.TrimSpace(req.ToggleSeat.Seat)
		if targetSeat == "" {
			writeJSONError(w, http.StatusBadRequest, "toggle_seat.seat is required")
			return
		}
		var cur []nodecatalog.Publication
		foundPeer := false
		for _, p := range s.nodeCatalog.ListPeers() {
			if p.ID == peerID {
				cur = slices.Clone(p.Publish)
				foundPeer = true
				break
			}
		}
		if !foundPeer {
			writeJSONError(w, http.StatusNotFound, nodecatalog.ErrPeerNotFound.Error())
			return
		}
		cur = slices.DeleteFunc(cur, func(pub nodecatalog.Publication) bool {
			return pub.Seat == targetSeat
		})
		if req.ToggleSeat.Enabled {
			role := strings.TrimSpace(req.ToggleSeat.Role)
			if role == "" {
				role = targetSeat
			}
			cur = append(cur, nodecatalog.Publication{
				Seat:        targetSeat,
				Role:        role,
				Handoff:     req.ToggleSeat.Handoff,
				Environment: strings.TrimSpace(req.ToggleSeat.Environment),
			})
		}
		nextPublish = cur
	}
	updated, err := s.nodeCatalog.UpdatePeerPublish(peerID, req.SendHandoffs, nextPublish)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, nodecatalog.ErrPeerNotFound) {
			status = http.StatusNotFound
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.broadcastSSE(updated.Zone)
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"saved": true,
		"peer":  updated,
	})
}

func (s *Server) handleDeletePeer(w http.ResponseWriter, r *http.Request) {
	if s.authenticate(r) != privSecureManager {
		writeJSONError(w, http.StatusForbidden, "node administrator required")
		return
	}
	if s.nodeCatalog == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "node catalog is not enabled on this node")
		return
	}
	peerID := strings.TrimSpace(r.PathValue("peerID"))
	if err := s.nodeCatalog.DeletePeer(peerID); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, nodecatalog.ErrPeerNotFound) {
			status = http.StatusNotFound
		}
		writeJSONError(w, status, err.Error())
		return
	}
	if s.upgradeMgr != nil {
		s.upgradeMgr.PruneTargetPeer(peerID)
	}
	if catMgr := s.nodeCatalog.UpgradeManager(); catMgr != nil && catMgr != s.upgradeMgr {
		catMgr.PruneTargetPeer(peerID)
	}
	s.broadcastSSE(zone.Secure)
	writeNoStoreJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}
