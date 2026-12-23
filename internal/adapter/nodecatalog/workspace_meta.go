package nodecatalog

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// WorkspaceRepoHint is a strictly non-sensitive repository remote hint shared across cluster peers.
// Local filesystem paths and embedded URL credentials are always stripped.
type WorkspaceRepoHint struct {
	RepoID    string `json:"repo_id"`
	RemoteURL string `json:"remote_url,omitempty"`
}

// WorkspaceStageMeta is a strictly non-sensitive deployment stage definition shared across cluster peers.
// Vault secrets, connector tokens, and local paths are never included.
type WorkspaceStageMeta struct {
	ProjectID          string   `json:"project_id"`
	Name               string   `json:"name"`
	TargetRepoID       string   `json:"target_repo_id,omitempty"`
	DefaultBranch      string   `json:"default_branch,omitempty"`
	DefaultEnvironment string   `json:"default_environment,omitempty"`
	UpstreamTargets    []string `json:"upstream_targets,omitempty"`
	Description        string   `json:"description,omitempty"`
}

// WorkspaceMetaSnapshot is the non-sensitive workspace metadata exchanged during cluster join pairing
// and mTLS peer gossip. Vault secrets, tokens, local filesystem paths, and user/session data are NEVER included.
type WorkspaceMetaSnapshot struct {
	WorkspaceID  string               `json:"workspace_id"`
	Name         string               `json:"name"`
	Description  string               `json:"description,omitempty"`
	RepoHints    []WorkspaceRepoHint  `json:"repo_hints,omitempty"`
	Stages       []WorkspaceStageMeta `json:"stages,omitempty"`
	Revision     uint64               `json:"revision,omitempty"`
	UpdatedAt    string               `json:"updated_at,omitempty"`
	OriginNodeID string               `json:"origin_node_id,omitempty"`
	SHA256       string               `json:"sha256,omitempty"`
}

// WorkspaceMetaDigest summarizes a workspace's metadata revision and content digest for anti-entropy pull.
type WorkspaceMetaDigest struct {
	WorkspaceID  string `json:"workspace_id"`
	Revision     uint64 `json:"revision"`
	UpdatedAt    string `json:"updated_at,omitempty"`
	OriginNodeID string `json:"origin_node_id,omitempty"`
	SHA256       string `json:"sha256"`
}

// SanitizeRemoteURL strips userinfo credentials and query/fragment tokens from a Git remote URL
// and rejects local filesystem paths. Returns "" for local paths or unparseable values.
func SanitizeRemoteURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	// Reject local filesystem paths (absolute, home-relative, relative, or file://).
	if strings.HasPrefix(s, "/") || strings.HasPrefix(s, "~") || strings.HasPrefix(s, ".") ||
		strings.HasPrefix(strings.ToLower(s), "file://") {
		return ""
	}
	// Handle SCP-style SSH remotes like git@github.com:org/repo.git (no password allowed).
	if !strings.Contains(s, "://") {
		atIdx := strings.Index(s, "@")
		colonIdx := strings.Index(s, ":")
		if atIdx > 0 && colonIdx > atIdx+1 {
			userPart := s[:atIdx]
			if strings.Contains(userPart, ":") {
				// Strip embedded password if present.
				userPart = userPart[:strings.Index(userPart, ":")]
			}
			hostAndPath := s[atIdx+1:]
			return userPart + "@" + hostAndPath
		}
		return ""
	}
	u, err := url.Parse(s)
	if err != nil {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "https" && scheme != "http" && scheme != "ssh" && scheme != "git" {
		return ""
	}
	if u.Hostname() == "" {
		return ""
	}
	u.User = nil
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}

// ComputeSHA256 computes a deterministic canonical SHA-256 hex digest over the non-sensitive
// workspace metadata fields (excluding volatile revision/timestamp/origin fields).
func (s WorkspaceMetaSnapshot) ComputeSHA256() string {
	type canonical struct {
		WorkspaceID string               `json:"workspace_id"`
		Name        string               `json:"name"`
		Description string               `json:"description,omitempty"`
		RepoHints   []WorkspaceRepoHint  `json:"repo_hints,omitempty"`
		Stages      []WorkspaceStageMeta `json:"stages,omitempty"`
	}
	hints := slices.Clone(s.RepoHints)
	slices.SortFunc(hints, func(a, b WorkspaceRepoHint) int {
		if a.RepoID != b.RepoID {
			return strings.Compare(a.RepoID, b.RepoID)
		}
		return strings.Compare(a.RemoteURL, b.RemoteURL)
	})
	stages := slices.Clone(s.Stages)
	for i := range stages {
		stages[i].UpstreamTargets = slices.Clone(stages[i].UpstreamTargets)
		slices.Sort(stages[i].UpstreamTargets)
	}
	slices.SortFunc(stages, func(a, b WorkspaceStageMeta) int {
		return strings.Compare(a.ProjectID, b.ProjectID)
	})
	raw, _ := json.Marshal(canonical{
		WorkspaceID: strings.TrimSpace(s.WorkspaceID),
		Name:        strings.TrimSpace(s.Name),
		Description: strings.TrimSpace(s.Description),
		RepoHints:   hints,
		Stages:      stages,
	})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// ShouldAdoptWorkspaceMeta applies deterministic LWW (Lamport revision -> updated_at -> origin_node_id)
// to decide whether remote should overwrite local.
func ShouldAdoptWorkspaceMeta(local, remote WorkspaceMetaSnapshot) bool {
	if strings.TrimSpace(remote.WorkspaceID) == "" {
		return false
	}
	remoteHash := remote.SHA256
	if remoteHash == "" {
		remoteHash = remote.ComputeSHA256()
	}
	localHash := local.SHA256
	if localHash == "" && strings.TrimSpace(local.WorkspaceID) != "" {
		localHash = local.ComputeSHA256()
	}
	if remote.Revision > local.Revision {
		return true
	}
	if remote.Revision < local.Revision {
		return false
	}
	if remoteHash == localHash {
		return false
	}
	if remote.UpdatedAt != local.UpdatedAt {
		return remote.UpdatedAt > local.UpdatedAt
	}
	return remote.OriginNodeID > local.OriginNodeID
}

// SetWorkspaceMetaProvider registers a callback used by the mTLS pairing listener to include
// non-sensitive workspace metadata in POST /api/peers/pair responses.
func (c *Catalog) SetWorkspaceMetaProvider(fn func(wsID string) *WorkspaceMetaSnapshot) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.wsMetaProvider = fn
}

// WorkspaceMetaForProject invokes the registered provider (if any) for wsID.
func (c *Catalog) WorkspaceMetaForProject(wsID string) *WorkspaceMetaSnapshot {
	c.mu.RLock()
	fn := c.wsMetaProvider
	c.mu.RUnlock()
	if fn == nil {
		return nil
	}
	return fn(strings.TrimSpace(wsID))
}

// PairWithRemoteWithMeta sends this node's PairingRequest to the inviter's `/api/peers/pair` endpoint
// using TLS pinned to bundle.CertSHA256, upserts the peer, and returns any non-sensitive workspace_meta
// included by the inviting hub node.
func (c *Catalog) PairWithRemoteWithMeta(ctx context.Context, bundle PairingInviteBundle, selfURL string, sendHandoffs bool, client *http.Client) (Peer, *WorkspaceMetaSnapshot, error) {
	nodeID, listen, certPin := c.LocalInfo()
	if !identifier.MatchString(nodeID) || len(certPin) != 64 {
		return Peer{}, nil, errors.New("local node catalog identity or certificate pin is unavailable")
	}
	if strings.TrimSpace(selfURL) == "" {
		if strings.HasPrefix(listen, ":") {
			listen = "127.0.0.1" + listen
		}
		selfURL = "https://" + listen
	}
	if err := validatePeerURL(selfURL); err != nil {
		return Peer{}, nil, fmt.Errorf("invalid local url: %w", err)
	}
	reqPayload := PairingRequest{
		PairingToken: bundle.PairingToken,
		NodeID:       nodeID,
		URL:          selfURL,
		CertSHA256:   certPin,
		Zone:         bundle.Zone,
		Project:      bundle.Project,
		SendHandoffs: sendHandoffs,
	}
	body, err := json.Marshal(reqPayload)
	if err != nil {
		return Peer{}, nil, err
	}
	if client == nil {
		client = c.DialPinnedClient(bundle.CertSHA256)
	}
	pairEndpoint := strings.TrimRight(bundle.URL, "/") + "/api/peers/pair"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, pairEndpoint, bytes.NewReader(body))
	if err != nil {
		return Peer{}, nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(httpReq)
	if err != nil {
		return Peer{}, nil, fmt.Errorf("remote pairing request failed: %w", err)
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if resp.StatusCode != http.StatusOK {
		return Peer{}, nil, fmt.Errorf("remote pairing rejected (%d): %s", resp.StatusCode, strings.TrimSpace(string(respBody)))
	}
	var parsed struct {
		WorkspaceMeta *WorkspaceMetaSnapshot `json:"workspace_meta"`
	}
	_ = json.Unmarshal(respBody, &parsed)

	peer := Peer{
		ID:           bundle.NodeID,
		URL:          bundle.URL,
		CertSHA256:   strings.ToLower(bundle.CertSHA256),
		Project:      bundle.Project,
		Zone:         bundle.Zone,
		SendHandoffs: sendHandoffs,
		Publish:      []Publication{},
	}
	if err := c.UpsertPeer(peer); err != nil {
		return Peer{}, nil, err
	}
	return peer, parsed.WorkspaceMeta, nil
}
