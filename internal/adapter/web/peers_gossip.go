package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/adapter/nodecatalog"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func (s *Server) registerPeerWorkspaceMetaRoutes() {
	s.mux.HandleFunc("POST /api/peers/workspace-meta/gossip", s.handleWorkspaceMetaGossip)
	s.mux.HandleFunc("GET /api/peers/workspace-meta/digest", s.handleWorkspaceMetaDigest)
}

func readSanitizedGitRemote(repoPath string) string {
	cleanPath := strings.TrimSpace(repoPath)
	if cleanPath == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(ctx, "git", "-C", cleanPath, "config", "--get", "remote.origin.url").Output()
	if err != nil {
		return ""
	}
	return nodecatalog.SanitizeRemoteURL(string(out))
}

// buildWorkspaceMetaSnapshot builds a strictly non-sensitive metadata snapshot for wsID.
// Vault secrets, tokens, local filesystem paths, and user/session data are never included.
func (s *Server) buildWorkspaceMetaSnapshot(wsID string) *nodecatalog.WorkspaceMetaSnapshot {
	cleanID := strings.TrimSpace(wsID)
	if cleanID == "" || s.svc == nil {
		return nil
	}
	ws, ok := s.svc.Workspace(cleanID)
	if !ok {
		return nil
	}
	repoHints := make([]nodecatalog.WorkspaceRepoHint, 0, len(ws.Repositories))
	for _, repoID := range ws.Repositories {
		rid := strings.TrimSpace(repoID)
		if rid == "" {
			continue
		}
		remoteURL := readSanitizedGitRemote(s.svc.ConfiguredRepoPath(zone.Secure, rid))
		repoHints = append(repoHints, nodecatalog.WorkspaceRepoHint{
			RepoID:    rid,
			RemoteURL: remoteURL,
		})
	}
	slices.SortFunc(repoHints, func(a, b nodecatalog.WorkspaceRepoHint) int {
		return strings.Compare(a.RepoID, b.RepoID)
	})

	projects := s.svc.ListProjects(zone.Secure)
	stages := make([]nodecatalog.WorkspaceStageMeta, 0)
	for _, p := range projects {
		if strings.TrimSpace(p.WorkspaceID) != cleanID {
			continue
		}
		stages = append(stages, nodecatalog.WorkspaceStageMeta{
			ProjectID:          strings.TrimSpace(p.ProjectID),
			Name:               strings.TrimSpace(p.Name),
			TargetRepoID:       strings.TrimSpace(p.RepoID),
			DefaultBranch:      strings.TrimSpace(p.DefaultBranch),
			DefaultEnvironment: string(p.DefaultEnvironment),
			UpstreamTargets:    slices.Clone(p.UpstreamTargets),
			Description:        strings.TrimSpace(p.Description),
		})
	}
	slices.SortFunc(stages, func(a, b nodecatalog.WorkspaceStageMeta) int {
		return strings.Compare(a.ProjectID, b.ProjectID)
	})

	localNodeID := "local"
	if s.nodeCatalog != nil {
		if id, _, _ := s.nodeCatalog.LocalInfo(); strings.TrimSpace(id) != "" {
			localNodeID = strings.TrimSpace(id)
		}
	}

	snap := nodecatalog.WorkspaceMetaSnapshot{
		WorkspaceID: cleanID,
		Name:        strings.TrimSpace(ws.Name),
		Description: strings.TrimSpace(ws.Description),
		RepoHints:   repoHints,
		Stages:      stages,
	}
	if snap.Name == "" {
		snap.Name = cleanID
	}
	snap.SHA256 = snap.ComputeSHA256()

	s.wsMetaMu.Lock()
	defer s.wsMetaMu.Unlock()
	if s.wsMetaState == nil {
		s.wsMetaState = make(map[string]nodecatalog.WorkspaceMetaSnapshot)
	}
	prev, exists := s.wsMetaState[cleanID]
	if exists && prev.SHA256 == snap.SHA256 {
		snap.Revision = prev.Revision
		snap.UpdatedAt = prev.UpdatedAt
		snap.OriginNodeID = prev.OriginNodeID
	} else {
		snap.Revision = prev.Revision + 1
		snap.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
		snap.OriginNodeID = localNodeID
		s.wsMetaState[cleanID] = snap
	}
	cp := snap
	return &cp
}

func (s *Server) workspacePeerCountsAndRevisions() (map[string]int, map[string]uint64) {
	counts := map[string]int{}
	revs := map[string]uint64{}
	if s.nodeCatalog != nil {
		for _, p := range s.nodeCatalog.ListPeers() {
			if pid := strings.TrimSpace(p.Project); pid != "" {
				counts[pid]++
			}
		}
	}
	s.wsMetaMu.Lock()
	for id, snap := range s.wsMetaState {
		revs[id] = snap.Revision
	}
	s.wsMetaMu.Unlock()
	return counts, revs
}

// applyRemoteWorkspaceMeta merges a non-sensitive remote WorkspaceMetaSnapshot into local
// runtime state (and nerv.toml if configured). Never overwrites local repo paths, seats,
// connectors, or vault secrets.
func (s *Server) applyRemoteWorkspaceMeta(remote nodecatalog.WorkspaceMetaSnapshot, forceOnJoin bool) (bool, error) {
	wsID := strings.TrimSpace(remote.WorkspaceID)
	if !workspace.ValidID(wsID) {
		return false, errors.New("invalid workspace_id in workspace_meta")
	}
	if remote.SHA256 == "" {
		remote.SHA256 = remote.ComputeSHA256()
	}
	if remote.Revision == 0 {
		remote.Revision = 1
	}

	// Read current adopted/local snapshot state without mutating revision.
	s.wsMetaMu.Lock()
	localSnap := s.wsMetaState[wsID]
	s.wsMetaMu.Unlock()
	if !forceOnJoin && !nodecatalog.ShouldAdoptWorkspaceMeta(localSnap, remote) {
		return false, nil
	}

	// Update in-memory workspace name & description while preserving local repos/seats/connectors.
	allWS := make(map[string]workspace.Workspace)
	for _, existing := range s.svc.Workspaces() {
		allWS[existing.ID] = existing
	}
	curWS, exists := allWS[wsID]
	if !exists {
		curWS = workspace.Workspace{ID: wsID, Name: wsID}
	}
	if rn := strings.TrimSpace(remote.Name); rn != "" {
		curWS.Name = rn
	}
	if rd := strings.TrimSpace(remote.Description); rd != "" || !forceOnJoin {
		curWS.Description = rd
	}
	allWS[wsID] = curWS
	s.svc.WithWorkspaces(allWS)

	// Merge non-sensitive deployment stages for wsID.
	allProjs := make(map[string]delivery.Project)
	for _, p := range s.svc.ListProjects(zone.Secure) {
		allProjs[p.ProjectID] = p
	}
	for _, stg := range remote.Stages {
		pid := strings.TrimSpace(stg.ProjectID)
		if pid == "" {
			continue
		}
		curP, hasP := allProjs[pid]
		if hasP && strings.TrimSpace(curP.WorkspaceID) != "" && strings.TrimSpace(curP.WorkspaceID) != wsID {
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
		curP.ProjectID = pid
		curP.Name = name
		curP.WorkspaceID = wsID
		if strings.TrimSpace(stg.TargetRepoID) != "" {
			curP.RepoID = strings.TrimSpace(stg.TargetRepoID)
		}
		curP.DefaultBranch = branch
		curP.DefaultEnvironment = env
		curP.UpstreamTargets = slices.Clone(stg.UpstreamTargets)
		curP.Description = strings.TrimSpace(stg.Description)
		curP.Zone = zone.Secure
		allProjs[pid] = curP
	}
	s.svc.WithProjects(allProjs)

	// Persist to nerv.toml if a config file is active.
	s.settingsMu.Lock()
	cfgPath := s.effectiveConfigPath()
	if strings.TrimSpace(cfgPath) != "" {
		if cfg, err := config.Load(cfgPath); err == nil {
			if cfg.Workspaces == nil {
				cfg.Workspaces = map[string]workspace.Workspace{}
			}
			cfgWS := cfg.Workspaces[wsID]
			cfgWS.ID = wsID
			cfgWS.Name = curWS.Name
			cfgWS.Description = curWS.Description
			cfg.Workspaces[wsID] = cfgWS
			if cfg.Projects == nil {
				cfg.Projects = map[string]delivery.Project{}
			}
			for _, stg := range remote.Stages {
				pid := strings.TrimSpace(stg.ProjectID)
				if pid == "" {
					continue
				}
				if p, ok := allProjs[pid]; ok && p.WorkspaceID == wsID {
					cfg.Projects[pid] = p
				}
			}
			_ = config.SaveAtomic(cfgPath, cfg)
		}
	}
	s.settingsMu.Unlock()

	s.wsMetaMu.Lock()
	if s.wsMetaState == nil {
		s.wsMetaState = make(map[string]nodecatalog.WorkspaceMetaSnapshot)
	}
	adopted := remote
	adopted.SHA256 = adopted.ComputeSHA256()
	s.wsMetaState[wsID] = adopted
	s.wsMetaMu.Unlock()

	s.broadcastSSE(zone.Secure)
	return true, nil
}

func (s *Server) handleWorkspaceMetaGossip(w http.ResponseWriter, r *http.Request) {
	if s.nodeCatalog == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "node catalog is not enabled on this node")
		return
	}
	var req struct {
		SenderNodeID string                            `json:"sender_node_id,omitempty"`
		Snapshot     nodecatalog.WorkspaceMetaSnapshot `json:"snapshot"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Snapshot.WorkspaceID) == "" {
		writeJSONError(w, http.StatusBadRequest, "snapshot.workspace_id is required")
		return
	}
	// Verify sender is either a known paired peer for this workspace or a local manager.
	isManager := s.authenticate(r) == privSecureManager
	isKnownPeer := false
	sender := strings.TrimSpace(req.SenderNodeID)
	if sender != "" {
		for _, p := range s.nodeCatalog.ListPeers() {
			if p.ID == sender && p.Project == strings.TrimSpace(req.Snapshot.WorkspaceID) {
				isKnownPeer = true
				break
			}
		}
	}
	if !isManager && !isKnownPeer {
		writeJSONError(w, http.StatusForbidden, "unknown peer or unauthorized gossip sender")
		return
	}
	adopted, err := s.applyRemoteWorkspaceMeta(req.Snapshot, false)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if adopted {
		// Re-gossip asynchronously to other paired peers (excluding sender & origin to prevent loops).
		go s.gossipWorkspaceMetaSnapshot(context.Background(), req.Snapshot, sender)
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"adopted":      adopted,
		"workspace_id": req.Snapshot.WorkspaceID,
		"revision":     req.Snapshot.Revision,
	})
}

func (s *Server) handleWorkspaceMetaDigest(w http.ResponseWriter, r *http.Request) {
	wsFilter := strings.TrimSpace(r.URL.Query().Get("workspace"))
	digests := make([]nodecatalog.WorkspaceMetaDigest, 0)
	snapshots := make(map[string]nodecatalog.WorkspaceMetaSnapshot)
	for _, ws := range s.svc.Workspaces() {
		if wsFilter != "" && ws.ID != wsFilter {
			continue
		}
		if snap := s.buildWorkspaceMetaSnapshot(ws.ID); snap != nil {
			digests = append(digests, nodecatalog.WorkspaceMetaDigest{
				WorkspaceID:  snap.WorkspaceID,
				Revision:     snap.Revision,
				UpdatedAt:    snap.UpdatedAt,
				OriginNodeID: snap.OriginNodeID,
				SHA256:       snap.SHA256,
			})
			snapshots[snap.WorkspaceID] = *snap
		}
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"digests":   digests,
		"snapshots": snapshots,
	})
}

// GossipWorkspaceMeta bumps the local snapshot for wsID (if changed) and pushes it to all paired peers.
func (s *Server) GossipWorkspaceMeta(ctx context.Context, wsID string) {
	if s.nodeCatalog == nil {
		return
	}
	snap := s.buildWorkspaceMetaSnapshot(wsID)
	if snap == nil {
		return
	}
	s.gossipWorkspaceMetaSnapshot(ctx, *snap, "")
}

func (s *Server) gossipWorkspaceMetaSnapshot(ctx context.Context, snap nodecatalog.WorkspaceMetaSnapshot, excludePeerID string) {
	if s.nodeCatalog == nil {
		return
	}
	localID, _, _ := s.nodeCatalog.LocalInfo()
	payload, err := json.Marshal(map[string]any{
		"sender_node_id": localID,
		"snapshot":       snap,
	})
	if err != nil {
		return
	}
	for _, p := range s.nodeCatalog.ListPeers() {
		if p.Project != snap.WorkspaceID {
			continue
		}
		if p.ID == excludePeerID || p.ID == snap.OriginNodeID || p.ID == localID {
			continue
		}
		client := s.peerPairClient
		if client == nil {
			client = s.nodeCatalog.DialPinnedClient(p.CertSHA256)
		}
		reqCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
		target := strings.TrimRight(p.URL, "/") + "/api/peers/workspace-meta/gossip"
		req, rErr := http.NewRequestWithContext(reqCtx, http.MethodPost, target, bytes.NewReader(payload))
		if rErr == nil {
			req.Header.Set("Content-Type", "application/json")
			if resp, dErr := client.Do(req); dErr == nil {
				_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
				_ = resp.Body.Close()
			}
		}
		cancel()
	}
}

// PullWorkspaceMetaFromPeers performs anti-entropy pull against paired peers and adopts newer revisions.
func (s *Server) PullWorkspaceMetaFromPeers(ctx context.Context) int {
	if s.nodeCatalog == nil {
		return 0
	}
	adoptedCount := 0
	for _, p := range s.nodeCatalog.ListPeers() {
		if strings.TrimSpace(p.Project) == "" || strings.TrimSpace(p.URL) == "" {
			continue
		}
		client := s.peerPairClient
		if client == nil {
			client = s.nodeCatalog.DialPinnedClient(p.CertSHA256)
		}
		reqCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
		target := strings.TrimRight(p.URL, "/") + "/api/peers/workspace-meta/digest?workspace=" + url.QueryEscape(p.Project)
		req, rErr := http.NewRequestWithContext(reqCtx, http.MethodGet, target, nil)
		if rErr == nil {
			if resp, dErr := client.Do(req); dErr == nil {
				body, _ := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
				_ = resp.Body.Close()
				if resp.StatusCode == http.StatusOK {
					var parsed struct {
						Snapshots map[string]nodecatalog.WorkspaceMetaSnapshot `json:"snapshots"`
					}
					if json.Unmarshal(body, &parsed) == nil {
						if snap, ok := parsed.Snapshots[p.Project]; ok {
							if changed, aErr := s.applyRemoteWorkspaceMeta(snap, false); aErr == nil && changed {
								adoptedCount++
							}
						}
					}
				}
			}
		}
		cancel()
	}
	return adoptedCount
}

func (s *Server) probeRemoteWorkspaceMeta(ctx context.Context, bundle nodecatalog.PairingInviteBundle) *nodecatalog.WorkspaceMetaSnapshot {
	if strings.TrimSpace(bundle.URL) == "" || strings.TrimSpace(bundle.Project) == "" {
		return nil
	}
	client := s.peerPairClient
	if client == nil && s.nodeCatalog != nil && strings.TrimSpace(bundle.CertSHA256) != "" {
		client = s.nodeCatalog.DialPinnedClient(bundle.CertSHA256)
	}
	if client == nil {
		client = &http.Client{Timeout: 4 * time.Second}
	}
	reqCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	target := strings.TrimRight(bundle.URL, "/") + "/api/peers/workspace-meta/digest?workspace=" + url.QueryEscape(bundle.Project)
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, target, nil)
	if err != nil {
		return nil
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	var parsed struct {
		Snapshots map[string]nodecatalog.WorkspaceMetaSnapshot `json:"snapshots"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil
	}
	snap, ok := parsed.Snapshots[strings.TrimSpace(bundle.Project)]
	if !ok {
		return nil
	}
	return &snap
}
