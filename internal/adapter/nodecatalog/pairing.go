package nodecatalog

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/zone"
)

const (
	InviteKeyPrefix   = "nerv-peer-v1:"
	DefaultInviteTTL  = 10 * time.Minute
	MaxPairingPeers   = 64
)

var (
	ErrPairingTokenInvalid = errors.New("invalid or already used pairing token")
	ErrPairingTokenExpired = errors.New("pairing token has expired")
	ErrPeerNotFound        = errors.New("peer not found")
)

type pairingInvite struct {
	Token     string
	Zone      zone.Zone
	Project   string
	ExpiresAt time.Time
	Used      bool
}

// PairingInviteBundle is the public invite payload encoded inside a one-time `nerv-peer-v1:` key.
// It never includes private keys, session tokens, or credentials.
type PairingInviteBundle struct {
	Version      int       `json:"v"`
	NodeID       string    `json:"node_id"`
	URL          string    `json:"url"`
	CertSHA256   string    `json:"cert_sha256"`
	Zone         zone.Zone `json:"zone"`
	Project      string    `json:"project"`
	PairingToken string    `json:"pairing_token"`
	ExpiresAt    time.Time `json:"expires_at"`
}

// PairingRequest is sent by a registering node to the inviting node's POST /api/peers/pair endpoint.
type PairingRequest struct {
	PairingToken string    `json:"pairing_token"`
	NodeID       string    `json:"node_id"`
	URL          string    `json:"url"`
	CertSHA256   string    `json:"cert_sha256"`
	Zone         zone.Zone `json:"zone"`
	Project      string    `json:"project"`
	SendHandoffs bool      `json:"send_handoffs,omitempty"`
}

// LocalInfo returns this node's public catalog identity and certificate pin.
func (c *Catalog) LocalInfo() (nodeID, listen, certSHA256 string) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.config.ID, c.config.Listen, c.localCertSHA256
}

// ListPeers returns a snapshot of configured peers for UI management.
func (c *Catalog) ListPeers() []Peer {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]Peer, 0, len(c.config.Peers))
	for _, p := range c.config.Peers {
		cp := p
		cp.Publish = slices.Clone(p.Publish)
		out = append(out, cp)
	}
	return out
}

// CreateInvite mints a single-use short-lived pairing token and encodes a public `nerv-peer-v1:` invite key.
func (c *Catalog) CreateInvite(z zone.Zone, project, advertiseURL string, ttl time.Duration) (string, PairingInviteBundle, error) {
	if !z.Valid() {
		return "", PairingInviteBundle{}, zone.ErrInvalidZone
	}
	cleanProj := strings.TrimSpace(project)
	if !identifier.MatchString(cleanProj) {
		return "", PairingInviteBundle{}, errors.New("valid project/workspace scope identifier is required")
	}
	if ttl <= 0 {
		ttl = DefaultInviteTTL
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !identifier.MatchString(c.config.ID) || len(c.localCertSHA256) != 64 {
		return "", PairingInviteBundle{}, errors.New("local node catalog identity or certificate pin is unavailable")
	}
	advURL := strings.TrimSpace(advertiseURL)
	if advURL == "" {
		host, port, err := net.SplitHostPort(strings.TrimSpace(c.config.Listen))
		if err != nil || strings.TrimSpace(port) == "" || isUnspecifiedHost(host) {
			return "", PairingInviteBundle{}, errors.New("advertise_url is required when node catalog listens on a wildcard address (e.g. 0.0.0.0 or ::); specify a routable HTTPS URL for remote peers")
		}
		advURL = "https://" + net.JoinHostPort(host, port)
	}
	if err := validatePeerURL(advURL); err != nil {
		return "", PairingInviteBundle{}, fmt.Errorf("invalid advertise url: %w", err)
	}
	if u, uErr := url.Parse(advURL); uErr == nil && isUnspecifiedHost(u.Hostname()) {
		return "", PairingInviteBundle{}, errors.New("invalid advertise url: host must be a routable address, not a wildcard bind address (0.0.0.0 or ::)")
	}
	var tokBytes [32]byte
	if _, err := rand.Read(tokBytes[:]); err != nil {
		return "", PairingInviteBundle{}, err
	}
	tok := hex.EncodeToString(tokBytes[:])
	now := time.Now().UTC()
	exp := now.Add(ttl)
	if c.invites == nil {
		c.invites = map[string]pairingInvite{}
	}
	// Prune expired invites opportunistically.
	for k, v := range c.invites {
		if v.Used || now.After(v.ExpiresAt) {
			delete(c.invites, k)
		}
	}
	c.invites[tok] = pairingInvite{
		Token:     tok,
		Zone:      z,
		Project:   cleanProj,
		ExpiresAt: exp,
	}
	bundle := PairingInviteBundle{
		Version:      1,
		NodeID:       c.config.ID,
		URL:          advURL,
		CertSHA256:   c.localCertSHA256,
		Zone:         z,
		Project:      cleanProj,
		PairingToken: tok,
		ExpiresAt:    exp,
	}
	raw, err := json.Marshal(bundle)
	if err != nil {
		return "", PairingInviteBundle{}, err
	}
	key := InviteKeyPrefix + base64.RawURLEncoding.EncodeToString(raw)
	return key, bundle, nil
}

func isUnspecifiedHost(host string) bool {
	h := strings.TrimSpace(strings.Trim(host, "[]"))
	if h == "" || h == "0.0.0.0" || h == "::" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsUnspecified()
}

// ParseInviteKey decodes and validates a `nerv-peer-v1:` invite key without mutating state.
func ParseInviteKey(rawKey string) (PairingInviteBundle, error) {
	trimmed := strings.TrimSpace(rawKey)
	if !strings.HasPrefix(trimmed, InviteKeyPrefix) {
		return PairingInviteBundle{}, errors.New("invite key must start with " + InviteKeyPrefix)
	}
	encoded := strings.TrimPrefix(trimmed, InviteKeyPrefix)
	data, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return PairingInviteBundle{}, fmt.Errorf("invalid invite key encoding: %w", err)
	}
	var b PairingInviteBundle
	if err := decode(data, &b); err != nil {
		return PairingInviteBundle{}, fmt.Errorf("invalid invite key payload: %w", err)
	}
	if b.Version != 1 || !identifier.MatchString(b.NodeID) || !b.Zone.Valid() || !identifier.MatchString(b.Project) || strings.TrimSpace(b.PairingToken) == "" {
		return PairingInviteBundle{}, errors.New("incomplete or invalid invite key fields")
	}
	if err := validatePeerURL(b.URL); err != nil {
		return PairingInviteBundle{}, err
	}
	if err := validatePin(b.CertSHA256); err != nil {
		return PairingInviteBundle{}, err
	}
	return b, nil
}

// AcceptPairing validates and atomically consumes a single-use pairing token, then registers the
// caller's peer identity into the local catalog and persists nodes.json atomically.
func (c *Catalog) AcceptPairing(req PairingRequest, now time.Time) (Peer, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	tok := strings.TrimSpace(req.PairingToken)
	if tok == "" {
		return Peer{}, ErrPairingTokenInvalid
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	inv, ok := c.invites[tok]
	if !ok || inv.Used {
		return Peer{}, ErrPairingTokenInvalid
	}
	if now.After(inv.ExpiresAt) {
		delete(c.invites, tok)
		return Peer{}, ErrPairingTokenExpired
	}
	if req.Zone != inv.Zone || strings.TrimSpace(req.Project) != inv.Project {
		return Peer{}, errors.New("pairing scope or zone does not match invite")
	}
	peer := Peer{
		ID:           strings.TrimSpace(req.NodeID),
		URL:          strings.TrimSpace(req.URL),
		CertSHA256:   strings.ToLower(strings.TrimSpace(req.CertSHA256)),
		Project:      inv.Project,
		Zone:         inv.Zone,
		SendHandoffs: req.SendHandoffs,
		Publish:      []Publication{},
	}
	if err := c.validatePeerLocked(peer); err != nil {
		return Peer{}, err
	}
	// Consume token strictly once before mutating peers.
	delete(c.invites, tok)
	if err := c.upsertPeerLocked(peer); err != nil {
		return Peer{}, err
	}
	return peer, nil
}

// UpsertPeer validates, registers/updates a peer in memory, and atomically persists nodes.json.
func (c *Catalog) UpsertPeer(p Peer) error {
	p.ID = strings.TrimSpace(p.ID)
	p.URL = strings.TrimSpace(p.URL)
	p.CertSHA256 = strings.ToLower(strings.TrimSpace(p.CertSHA256))
	p.Project = strings.TrimSpace(p.Project)
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.validatePeerLocked(p); err != nil {
		return err
	}
	return c.upsertPeerLocked(p)
}

// UpdatePeerPublish updates a peer's send_handoffs flag and published seat list atomically.
func (c *Catalog) UpdatePeerPublish(peerID string, sendHandoffs *bool, publish []Publication) (Peer, error) {
	cleanID := strings.TrimSpace(peerID)
	c.mu.Lock()
	defer c.mu.Unlock()
	idx := -1
	for i, p := range c.config.Peers {
		if p.ID == cleanID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return Peer{}, ErrPeerNotFound
	}
	seen := map[string]bool{}
	cleanPub := make([]Publication, 0, len(publish))
	for _, pub := range publish {
		pub.Seat = strings.TrimSpace(pub.Seat)
		pub.Role = strings.TrimSpace(pub.Role)
		pub.Environment = strings.TrimSpace(pub.Environment)
		if !identifier.MatchString(pub.Seat) || seen[pub.Seat] || len(pub.Role) > 256 || len(pub.Environment) > 128 {
			return Peer{}, fmt.Errorf("invalid publication for seat %q", pub.Seat)
		}
		seen[pub.Seat] = true
		cleanPub = append(cleanPub, pub)
	}
	updated := c.config.Peers[idx]
	if sendHandoffs != nil {
		updated.SendHandoffs = *sendHandoffs
	}
	updated.Publish = cleanPub
	c.config.Peers[idx] = updated
	c.byCert[strings.ToLower(updated.CertSHA256)] = updated
	if err := c.saveConfigLocked(); err != nil {
		return Peer{}, err
	}
	return updated, nil
}

// DeletePeer removes a peer from runtime state and atomically persists nodes.json.
func (c *Catalog) DeletePeer(peerID string) error {
	cleanID := strings.TrimSpace(peerID)
	c.mu.Lock()
	defer c.mu.Unlock()
	idx := -1
	for i, p := range c.config.Peers {
		if p.ID == cleanID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return ErrPeerNotFound
	}
	removed := c.config.Peers[idx]
	c.config.Peers = append(c.config.Peers[:idx], c.config.Peers[idx+1:]...)
	delete(c.byCert, strings.ToLower(removed.CertSHA256))
	delete(c.nodes, removed.ID)
	return c.saveConfigLocked()
}

// DialPinnedClient constructs an HTTPS client pinned strictly to expectedCertSHA256.
func (c *Catalog) DialPinnedClient(expectedCertSHA256 string) *http.Client {
	c.mu.RLock()
	baseTLS := c.tls
	c.mu.RUnlock()
	var tlsCfg *tls.Config
	if baseTLS != nil {
		tlsCfg = baseTLS.Clone()
	} else {
		tlsCfg = &tls.Config{MinVersion: tls.VersionTLS13}
	}
	pin := strings.ToLower(strings.TrimSpace(expectedCertSHA256))
	tlsCfg.VerifyConnection = func(cs tls.ConnectionState) error {
		if len(cs.PeerCertificates) == 0 || !strings.EqualFold(fingerprint(cs.PeerCertificates[0]), pin) {
			return errors.New("peer certificate pin mismatch")
		}
		return nil
	}
	return &http.Client{
		Timeout:   10 * time.Second,
		Transport: &http.Transport{TLSClientConfig: tlsCfg},
	}
}

// PairWithRemote sends this node's PairingRequest to the inviter's `/api/peers/pair` endpoint
// using TLS pinned to bundle.CertSHA256, completing mutual trust in a single step.
func (c *Catalog) PairWithRemote(ctx context.Context, bundle PairingInviteBundle, selfURL string, sendHandoffs bool, client *http.Client) (Peer, error) {
	nodeID, listen, certPin := c.LocalInfo()
	if !identifier.MatchString(nodeID) || len(certPin) != 64 {
		return Peer{}, errors.New("local node catalog identity or certificate pin is unavailable")
	}
	if strings.TrimSpace(selfURL) == "" {
		if strings.HasPrefix(listen, ":") {
			listen = "127.0.0.1" + listen
		}
		selfURL = "https://" + listen
	}
	if err := validatePeerURL(selfURL); err != nil {
		return Peer{}, fmt.Errorf("invalid local url: %w", err)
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
		return Peer{}, err
	}
	if client == nil {
		client = c.DialPinnedClient(bundle.CertSHA256)
	}
	pairEndpoint := strings.TrimRight(bundle.URL, "/") + "/api/peers/pair"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, pairEndpoint, bytes.NewReader(body))
	if err != nil {
		return Peer{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(httpReq)
	if err != nil {
		return Peer{}, fmt.Errorf("remote pairing request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return Peer{}, fmt.Errorf("remote pairing rejected (%d): %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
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
		return Peer{}, err
	}
	return peer, nil
}

const pairingRoute = "/api/peers/pair"

// TLSConfig returns a clone of the node catalog's mTLS configuration.
func (c *Catalog) TLSConfig() *tls.Config {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.tls == nil {
		return nil
	}
	return c.tls.Clone()
}

// servePairing handles POST /api/peers/pair directly on the nodecatalog mTLS HTTPS listener,
// eliminating the need for an extra HTTPS reverse proxy in front of the HTTP web console.
// The registering node's verified mTLS client certificate fingerprint must match req.CertSHA256.
func (c *Catalog) servePairing(w http.ResponseWriter, r *http.Request, clientCertPin string) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 32*1024))
	if err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	var req PairingRequest
	if err := decode(body, &req); err != nil {
		http.Error(w, "invalid pairing payload", http.StatusBadRequest)
		return
	}
	if !strings.EqualFold(strings.TrimSpace(req.CertSHA256), clientCertPin) {
		http.Error(w, "client certificate fingerprint mismatch", http.StatusForbidden)
		return
	}
	peer, err := c.AcceptPairing(req, time.Now().UTC())
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, ErrPairingTokenInvalid) || errors.Is(err, ErrPairingTokenExpired) {
			status = http.StatusForbidden
		}
		http.Error(w, err.Error(), status)
		return
	}
	nodeID, _, _ := c.LocalInfo()
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"paired":     true,
		"peer":       peer,
		"local_node": nodeID,
	})
}

func validatePeerURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("peer URL must be an https origin without path, query, or userinfo")
	}
	return nil
}

func validatePin(pin string) error {
	b, err := hex.DecodeString(strings.TrimSpace(pin))
	if err != nil || len(b) != 32 {
		return errors.New("cert_sha256 must be a 64-char hex SHA-256 fingerprint")
	}
	return nil
}

func (c *Catalog) validatePeerLocked(p Peer) error {
	if err := validatePeerURL(p.URL); err != nil {
		return err
	}
	if err := validatePin(p.CertSHA256); err != nil {
		return err
	}
	if !identifier.MatchString(p.ID) || p.ID == c.config.ID || !p.Zone.Valid() || !identifier.MatchString(p.Project) || len(p.Publish) > 128 {
		return fmt.Errorf("invalid catalog peer %q", p.ID)
	}
	if strings.EqualFold(p.CertSHA256, c.localCertSHA256) {
		return errors.New("peer certificate pin matches local node")
	}
	seen := map[string]bool{}
	for _, v := range p.Publish {
		if !identifier.MatchString(v.Seat) || seen[v.Seat] || len(v.Role) > 256 || len(v.Environment) > 128 {
			return fmt.Errorf("invalid publication for %s", p.ID)
		}
		seen[v.Seat] = true
	}
	return nil
}

func (c *Catalog) upsertPeerLocked(p Peer) error {
	key := strings.ToLower(p.CertSHA256)
	replaced := false
	for i, cur := range c.config.Peers {
		if cur.ID == p.ID {
			// Preserve existing publications when re-pairing the same peer ID.
			if len(p.Publish) == 0 && len(cur.Publish) > 0 {
				p.Publish = slices.Clone(cur.Publish)
			}
			delete(c.byCert, strings.ToLower(cur.CertSHA256))
			c.config.Peers[i] = p
			replaced = true
			break
		}
	}
	if !replaced {
		if len(c.config.Peers) >= MaxPairingPeers {
			return errors.New("maximum peer count reached")
		}
		if existing, ok := c.byCert[key]; ok && existing.ID != p.ID {
			return errors.New("duplicate peer certificate pin")
		}
		c.config.Peers = append(c.config.Peers, p)
	}
	if c.byCert == nil {
		c.byCert = map[string]Peer{}
	}
	if c.nodes == nil {
		c.nodes = map[string]Node{}
	}
	c.byCert[key] = p
	curNode := c.nodes[p.ID]
	curNode.ID = p.ID
	curNode.Project = p.Project
	curNode.Zone = p.Zone
	c.nodes[p.ID] = curNode
	return c.saveConfigLocked()
}

func (c *Catalog) saveConfigLocked() error {
	if strings.TrimSpace(c.configPath) == "" {
		return nil
	}
	raw, err := json.MarshalIndent(c.config, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(c.configPath)
	tmp, err := os.CreateTemp(dir, ".nodes-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return os.Rename(tmpName, c.configPath)
}
