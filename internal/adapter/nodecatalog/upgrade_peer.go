package nodecatalog

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
)

const (
	peerUpgradeRoutePrefix      = "/api/peers/upgrade/"
	peerUpgradeStagedRoute      = "/api/peers/upgrade/staged"
	peerUpgradeTriggerSyncRoute = "/api/peers/upgrade/trigger-sync"
	defaultPeerUpgradePoll      = 20 * time.Second
)

// SetUpgradeSyncTrigger registers a handler invoked when a paired coordinator asks this
// peer over mTLS (POST /api/peers/upgrade/trigger-sync) to pull and apply staged upgrades immediately.
func (c *Catalog) SetUpgradeSyncTrigger(fn func(context.Context) []PeerApplyResult) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.upgradeSyncTrigger = fn
	c.mu.Unlock()
}

// SetUpgradeManager attaches a ClusterUpgradeManager so paired peers can fetch staged
// upgrade manifests, download verified artifacts, and submit apply acknowledgements
// directly over the Catalog mTLS listener.
func (c *Catalog) SetUpgradeManager(mgr *ClusterUpgradeManager) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.upgradeMgr = mgr
	c.mu.Unlock()
}

// UpgradeManager returns the attached ClusterUpgradeManager, if any.
func (c *Catalog) UpgradeManager() *ClusterUpgradeManager {
	if c == nil {
		return nil
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.upgradeMgr
}

// ListStagedForPeer returns non-expired staged or rolling-out upgrades targeting peerID
// that the peer has not yet acknowledged as applied.
func (m *ClusterUpgradeManager) ListStagedForPeer(peerID string) []UpgradeManifest {
	if m == nil {
		return nil
	}
	pid := strings.TrimSpace(peerID)
	now := time.Now().UTC()
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []UpgradeManifest
	for _, man := range m.upgrades {
		if man.State != UpgradeStaged && man.State != UpgradeRollingOut {
			continue
		}
		if !man.ExpiresAt.IsZero() && now.After(man.ExpiresAt) {
			m.cleanupStagingLocked(man)
			man.State = UpgradeCancelled
			man.CancelReason = "staging_expired"
			continue
		}
		if pid != "" {
			if len(man.TargetPeers) > 0 && !slices.Contains(man.TargetPeers, pid) {
				continue
			}
			if man.PeerStatuses[pid] == "applied" {
				continue
			}
		}
		out = append(out, cloneManifest(*man))
	}
	return out
}

// servePeerUpgrade handles mTLS-authenticated peer upgrade endpoints on the Catalog listener:
//   - GET  /api/peers/upgrade/staged
//   - GET  /api/peers/upgrade/{upgradeID}/artifact
//   - POST /api/peers/upgrade/{upgradeID}/ack
func (c *Catalog) servePeerUpgrade(w http.ResponseWriter, r *http.Request, p Peer) {
	mgr := c.UpgradeManager()
	if mgr == nil {
		http.Error(w, "cluster upgrade manager unavailable", http.StatusServiceUnavailable)
		return
	}

	if r.URL.Path == peerUpgradeTriggerSyncRoute {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		c.mu.RLock()
		trigger := c.upgradeSyncTrigger
		c.mu.RUnlock()
		if trigger == nil {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			_ = json.NewEncoder(w).Encode(map[string]any{"triggered": false, "results": []PeerApplyResult{}})
			return
		}
		results := trigger(r.Context())
		if results == nil {
			results = []PeerApplyResult{}
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(map[string]any{"triggered": true, "results": results})
		return
	}

	if r.URL.Path == peerUpgradeStagedRoute {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		staged := mgr.ListStagedForPeer(p.ID)
		if staged == nil {
			staged = []UpgradeManifest{}
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(map[string]any{"upgrades": staged})
		return
	}

	rest := strings.TrimPrefix(r.URL.Path, peerUpgradeRoutePrefix)
	parts := strings.Split(rest, "/")
	if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" {
		http.NotFound(w, r)
		return
	}
	upgradeID, err := url.PathUnescape(parts[0])
	if err != nil || strings.TrimSpace(upgradeID) == "" {
		http.NotFound(w, r)
		return
	}
	action := parts[1]

	switch action {
	case "artifact":
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		artPath, man, err := mgr.OpenStagedArtifact(upgradeID, p.ID)
		if err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		w.Header().Set("X-Nerv-Upgrade-ID", man.UpgradeID)
		w.Header().Set("X-Nerv-Upgrade-Version", man.Version)
		w.Header().Set("X-Nerv-Upgrade-SHA256", man.SHA256)
		w.Header().Set("Cache-Control", "no-store")
		http.ServeFile(w, r, artPath)

	case "ack":
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		// Always attribute the acknowledgement to the mTLS-verified peer identity.
		man, err := mgr.MarkPeerApplied(upgradeID, p.ID)
		if err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		if c.work != nil && c.work.notify != nil {
			c.work.notify(p.Zone)
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(map[string]any{"upgrade": man})

	default:
		http.NotFound(w, r)
	}
}

// PeerApplyOptions configures how a peer node pulls, verifies, swaps, acknowledges,
// and optionally restarts for a coordinator-staged cluster upgrade.
type PeerApplyOptions struct {
	StateDir       string
	BinaryPath     string
	ApplyFunc      func(ctx context.Context, stagedArtifactPath string, man UpgradeManifest) error
	RestartFunc    func(ctx context.Context, man UpgradeManifest) error
	OverrideClient *http.Client
}

// PeerApplyResult summarizes one attempted upgrade apply on a peer node.
type PeerApplyResult struct {
	CoordinatorID string `json:"coordinator_id"`
	UpgradeID     string `json:"upgrade_id"`
	Version       string `json:"version"`
	SHA256        string `json:"sha256,omitempty"`
	AppliedPath   string `json:"applied_path,omitempty"`
	Acknowledged  bool   `json:"acknowledged"`
	Restarted     bool   `json:"restarted"`
	Error         string `json:"error,omitempty"`
}

// AtomicReplaceBinary copies a verified staged artifact into targetPath's directory,
// sets executable permissions (0755), backs up the previous binary to targetPath.prev,
// and atomically renames the new binary into place (rolling back on rename failure).
func AtomicReplaceBinary(stagedArtifactPath, targetPath string) error {
	staged := strings.TrimSpace(stagedArtifactPath)
	target := strings.TrimSpace(targetPath)
	if staged == "" || target == "" {
		return errors.New("staged artifact path and target binary path are required")
	}
	targetDir := filepath.Dir(target)
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return fmt.Errorf("prepare target binary dir: %w", err)
	}
	src, err := os.Open(staged)
	if err != nil {
		return fmt.Errorf("open staged artifact: %w", err)
	}
	defer src.Close()

	newPath := target + ".new"
	dst, err := os.OpenFile(newPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return fmt.Errorf("create replacement binary: %w", err)
	}
	if _, err := io.Copy(dst, io.LimitReader(src, maxUpgradeArtifactSize)); err != nil {
		_ = dst.Close()
		_ = os.Remove(newPath)
		return fmt.Errorf("write replacement binary: %w", err)
	}
	if err := dst.Sync(); err != nil {
		_ = dst.Close()
		_ = os.Remove(newPath)
		return fmt.Errorf("sync replacement binary: %w", err)
	}
	if err := dst.Close(); err != nil {
		_ = os.Remove(newPath)
		return fmt.Errorf("close replacement binary: %w", err)
	}
	if err := os.Chmod(newPath, 0o755); err != nil {
		_ = os.Remove(newPath)
		return fmt.Errorf("chmod replacement binary: %w", err)
	}

	backupPath := target + ".prev"
	hadExisting := false
	if _, statErr := os.Stat(target); statErr == nil {
		hadExisting = true
		_ = os.Remove(backupPath)
		if err := os.Rename(target, backupPath); err != nil {
			_ = os.Remove(newPath)
			return fmt.Errorf("backup existing binary: %w", err)
		}
	}
	if err := os.Rename(newPath, target); err != nil {
		_ = os.Remove(newPath)
		if hadExisting {
			_ = os.Rename(backupPath, target)
		}
		return fmt.Errorf("swap binary into place: %w", err)
	}
	return nil
}

// TriggerPeerSync notifies a paired peer over mTLS to immediately pull and apply any staged
// upgrades from its coordinators without waiting for the background poll interval.
func (c *Catalog) TriggerPeerSync(ctx context.Context, peerID string, overrideClient *http.Client) ([]PeerApplyResult, error) {
	if c == nil {
		return nil, errors.New("node catalog unavailable")
	}
	pid := strings.TrimSpace(peerID)
	var target *Peer
	for _, p := range c.ListPeers() {
		if p.ID == pid {
			cp := p
			target = &cp
			break
		}
	}
	if target == nil {
		return nil, fmt.Errorf("peer %q not found", peerID)
	}
	baseURL := strings.TrimRight(strings.TrimSpace(target.URL), "/")
	if baseURL == "" {
		return nil, fmt.Errorf("peer %q has empty URL", peerID)
	}
	client := overrideClient
	var tr *http.Transport
	if client == nil {
		client, tr = c.peerClient(*target)
	}
	if tr != nil {
		defer tr.CloseIdleConnections()
	}
	reqCtx, cancel := context.WithTimeout(ctx, defaultPeerUpgradePoll)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, baseURL+peerUpgradeTriggerSyncRoute, bytes.NewReader([]byte("{}")))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("peer trigger-sync returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	var body struct {
		Triggered bool              `json:"triggered"`
		Results   []PeerApplyResult `json:"results"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); err != nil {
		return nil, err
	}
	return body.Results, nil
}

// PollAndApplyUpgrades polls all registered peers for staged cluster upgrades targeting
// this node, downloads and SHA-256 verifies each artifact via PullAndVerifyFromCoordinator,
// applies the binary replacement, acknowledges completion to the coordinator over mTLS,
// and optionally triggers opts.RestartFunc.
func (c *Catalog) PollAndApplyUpgrades(ctx context.Context, opts PeerApplyOptions) []PeerApplyResult {
	if c == nil {
		return nil
	}
	peers := c.ListPeers()
	if len(peers) == 0 {
		return nil
	}
	stateDir := strings.TrimSpace(opts.StateDir)
	if stateDir == "" {
		stateDir = os.TempDir()
	}
	var results []PeerApplyResult
	for _, p := range peers {
		baseURL := strings.TrimRight(strings.TrimSpace(p.URL), "/")
		if baseURL == "" {
			continue
		}
		client := opts.OverrideClient
		var tr *http.Transport
		if client == nil {
			client, tr = c.peerClient(p)
		}
		if tr != nil {
			defer tr.CloseIdleConnections()
		}

		pollCtx, cancel := context.WithTimeout(ctx, defaultPeerUpgradePoll)
		staged, err := fetchStagedUpgradesFromPeer(pollCtx, baseURL+peerUpgradeStagedRoute, client)
		cancel()
		if err != nil || len(staged) == 0 {
			continue
		}

		for _, man := range staged {
			if strings.TrimSpace(man.UpgradeID) == "" || strings.TrimSpace(man.SHA256) == "" {
				continue
			}
			res := PeerApplyResult{
				CoordinatorID: p.ID,
				UpgradeID:     man.UpgradeID,
				Version:       man.Version,
			}
			localPlatform := runtime.GOOS + "/" + runtime.GOARCH
			if stagedPlat := strings.TrimSpace(man.Platform); stagedPlat != "" && stagedPlat != localPlatform {
				res.Error = fmt.Sprintf("arch_mismatch: peer is %s, staged artifact is %s", localPlatform, stagedPlat)
				results = append(results, res)
				continue
			}
			destPath := filepath.Join(stateDir, "staging", "peer-apply", man.UpgradeID, "nerv")
			artURL := baseURL + peerUpgradeRoutePrefix + url.PathEscape(man.UpgradeID) + "/artifact"
			gotSHA, pullErr := PullAndVerifyFromCoordinator(ctx, artURL, man.SHA256, destPath, client)
			if pullErr != nil {
				res.Error = pullErr.Error()
				results = append(results, res)
				continue
			}
			res.SHA256 = gotSHA

			var applyErr error
			if opts.ApplyFunc != nil {
				applyErr = opts.ApplyFunc(ctx, destPath, man)
				res.AppliedPath = destPath
			} else {
				targetBin := strings.TrimSpace(opts.BinaryPath)
				if targetBin == "" {
					if exe, eErr := os.Executable(); eErr == nil {
						targetBin = exe
					}
				}
				applyErr = AtomicReplaceBinary(destPath, targetBin)
				res.AppliedPath = targetBin
			}
			if applyErr != nil {
				res.Error = applyErr.Error()
				results = append(results, res)
				continue
			}

			ackURL := baseURL + peerUpgradeRoutePrefix + url.PathEscape(man.UpgradeID) + "/ack"
			if ackErr := postPeerUpgradeAck(ctx, ackURL, c.config.ID, client); ackErr != nil {
				res.Error = fmt.Sprintf("applied locally but ack failed: %v", ackErr)
				results = append(results, res)
				continue
			}
			res.Acknowledged = true
			_ = os.RemoveAll(filepath.Join(stateDir, "staging", "peer-apply", man.UpgradeID))

			if opts.RestartFunc != nil {
				if rErr := opts.RestartFunc(ctx, man); rErr != nil {
					res.Error = fmt.Sprintf("acknowledged but restart hook failed: %v", rErr)
				} else {
					res.Restarted = true
				}
			}
			results = append(results, res)
		}
	}
	return results
}

func fetchStagedUpgradesFromPeer(ctx context.Context, endpoint string, client *http.Client) ([]UpgradeManifest, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("staged upgrades query returned HTTP %d", resp.StatusCode)
	}
	var body struct {
		Upgrades []UpgradeManifest `json:"upgrades"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); err != nil {
		return nil, err
	}
	return body.Upgrades, nil
}

func postPeerUpgradeAck(ctx context.Context, endpoint, localNodeID string, client *http.Client) error {
	payload, _ := json.Marshal(map[string]string{"peer_id": strings.TrimSpace(localNodeID)})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("ack returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	return nil
}

// TriggerPeerSync notifies a paired peer over mTLS to immediately pull and apply any staged
// upgrades from its coordinators without waiting for the background poll interval.
func (c *Catalog) TriggerPeerSync(ctx context.Context, peerID string, overrideClient *http.Client) ([]PeerApplyResult, error) {
	if c == nil {
		return nil, errors.New("node catalog unavailable")
	}
	pid := strings.TrimSpace(peerID)
	var target *Peer
	for _, p := range c.ListPeers() {
		if p.ID == pid {
			cp := p
			target = &cp
			break
		}
	}
	if target == nil {
		return nil, fmt.Errorf("peer %q not found", peerID)
	}
	baseURL := strings.TrimRight(strings.TrimSpace(target.URL), "/")
	if baseURL == "" {
		return nil, fmt.Errorf("peer %q has empty URL", peerID)
	}
	client := overrideClient
	var tr *http.Transport
	if client == nil {
		client, tr = c.peerClient(*target)
	}
	if tr != nil {
		defer tr.CloseIdleConnections()
	}
	reqCtx, cancel := context.WithTimeout(ctx, defaultPeerUpgradePoll)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, baseURL+peerUpgradeTriggerSyncRoute, bytes.NewReader([]byte("{}")))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("peer trigger-sync returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	var body struct {
		Triggered bool              `json:"triggered"`
		Results   []PeerApplyResult `json:"results"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); err != nil {
		return nil, err
	}
	return body.Results, nil
}
