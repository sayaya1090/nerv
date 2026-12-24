// Package nodecatalog exchanges owner-authored public seat descriptions with
// explicitly paired NERV nodes. Its peer listener has no console or MCP routes.
package nodecatalog

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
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
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/sayaya1090/nerv/internal/core/a2a"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

const route = "/node/v1/seats"
const maxBody = 128 << 10

var identifier = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

type Seat struct {
	Handoff     bool   `json:"handoff,omitempty"`
	ID          string `json:"id"`
	Role        string `json:"role"`
	Environment string `json:"environment"`
	Busy        bool   `json:"busy"`
}
type Publication struct {
	Handoff     bool   `json:"handoff,omitempty"`
	Seat        string `json:"seat"`
	Role        string `json:"role"`
	Environment string `json:"environment"`
}
type Peer struct {
	SendHandoffs bool          `json:"send_handoffs,omitempty"`
	ID           string        `json:"id"`
	URL          string        `json:"url"`
	CertSHA256   string        `json:"cert_sha256"`
	Project      string        `json:"project"`
	Zone         zone.Zone     `json:"zone"`
	Publish      []Publication `json:"publish"`
}
type config struct {
	ID                  string `json:"id"`
	Listen              string `json:"listen"`
	CA                  string `json:"ca"`
	Cert                string `json:"cert"`
	Key                 string `json:"key"`
	DisableLegacyRoutes bool   `json:"disable_legacy_routes,omitempty"`
	Peers               []Peer `json:"peers"`
}
type Node struct {
	ID          string           `json:"node_id"`
	Project     string           `json:"project"`
	Zone        zone.Zone        `json:"zone"`
	Protocol    string           `json:"protocol,omitempty"`
	VersionInfo *NodeVersionInfo `json:"version_info,omitempty"`
	Online      bool             `json:"online"`
	Seats       []Seat           `json:"seats"`
	LastSeen    time.Time        `json:"last_seen"`
}
type advertisement struct {
	Owner   string    `json:"owner"`
	Project string    `json:"project"`
	Zone    zone.Zone `json:"zone"`
	Seats   []Seat    `json:"seats"`
}
type Catalog struct {
	work            *handoffs
	config          config
	configPath      string
	localCertSHA256 string
	tls             *tls.Config
	byCert          map[string]Peer
	invites         map[string]pairingInvite
	local           func(context.Context, Peer) ([]Seat, error)
	onReply         func(context.Context, port.RemoteReply)
	wsMetaProvider  func(string) *WorkspaceMetaSnapshot
	mu              sync.RWMutex
	nodes           map[string]Node
	localVersion       NodeVersionInfo
	upgradeMgr         *ClusterUpgradeManager
	upgradeSyncTrigger func(context.Context) []PeerApplyResult
}

// LocalVersionInfo returns the NERV binary & protocol version advertised by this node.
func (c *Catalog) LocalVersionInfo() NodeVersionInfo {
	c.mu.RLock()
	defer c.mu.RUnlock()
	v := c.localVersion
	if strings.TrimSpace(v.ProtocolVersion) == "" {
		v.ProtocolVersion = DefaultProtocolVersion
	}
	if strings.TrimSpace(v.OS) == "" {
		v.OS = runtime.GOOS
	}
	if strings.TrimSpace(v.Arch) == "" {
		v.Arch = runtime.GOARCH
	}
	v.IsDevBuild = v.IsDevBuild || IsDevVersion(v.Version)
	return v
}

// SetLocalVersionInfo updates the node's advertised version metadata.
func (c *Catalog) SetLocalVersionInfo(v NodeVersionInfo) {
	if strings.TrimSpace(v.ProtocolVersion) == "" {
		v.ProtocolVersion = DefaultProtocolVersion
	}
	v.IsDevBuild = v.IsDevBuild || IsDevVersion(v.Version)
	c.mu.Lock()
	c.localVersion = v
	c.mu.Unlock()
}

func fingerprint(c *x509.Certificate) string {
	sum := sha256.Sum256(c.Raw)
	return hex.EncodeToString(sum[:])
}

func Load(path string, local func(context.Context, Peer) ([]Seat, error)) (*Catalog, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var cfg config
	if err := decode(raw, &cfg); err != nil {
		return nil, err
	}
	if !identifier.MatchString(cfg.ID) || cfg.Listen == "" || len(cfg.Peers) > 64 {
		return nil, errors.New("invalid local node ID, listen address or peer count")
	}
	resolve := func(p string) string {
		if filepath.IsAbs(p) {
			return p
		}
		return filepath.Join(filepath.Dir(path), p)
	}
	pair, err := tls.LoadX509KeyPair(resolve(cfg.Cert), resolve(cfg.Key))
	if err != nil {
		return nil, err
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return nil, err
	}
	pem, err := os.ReadFile(resolve(cfg.CA))
	if err != nil {
		return nil, err
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(pem) {
		return nil, errors.New("invalid node CA")
	}
	c := &Catalog{
		config:          cfg,
		configPath:      path,
		localCertSHA256: fingerprint(leaf),
		byCert:          map[string]Peer{},
		invites:         map[string]pairingInvite{},
		nodes:           map[string]Node{},
		local:           local,
		tls:             &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: roots, ClientCAs: roots, Certificates: []tls.Certificate{pair}, ClientAuth: tls.RequireAndVerifyClientCert},
	}
	for _, p := range cfg.Peers {
		u, err := url.Parse(p.URL)
		pin, e := hex.DecodeString(p.CertSHA256)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || e != nil || len(pin) != 32 || !identifier.MatchString(p.ID) || p.ID == cfg.ID || !p.Zone.Valid() || !identifier.MatchString(p.Project) || len(p.Publish) > 128 {
			return nil, fmt.Errorf("invalid catalog peer %q", p.ID)
		}
		key := strings.ToLower(p.CertSHA256)
		if c.byCert[key].ID != "" || c.nodes[p.ID].ID != "" || strings.EqualFold(key, fingerprint(leaf)) {
			return nil, errors.New("duplicate peer identity")
		}
		seen := map[string]bool{}
		for _, v := range p.Publish {
			if !identifier.MatchString(v.Seat) || seen[v.Seat] || len(v.Role) > 256 || len(v.Environment) > 128 {
				return nil, fmt.Errorf("invalid publication for %s", p.ID)
			}
			seen[v.Seat] = true
		}
		c.byCert[key] = p
		c.nodes[p.ID] = Node{ID: p.ID, Project: p.Project, Zone: p.Zone}
	}
	return c, nil
}

func decode(b []byte, v any) error {
	d := json.NewDecoder(strings.NewReader(string(b)))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return errors.New("unexpected trailing data")
	}
	return nil
}

func (c *Catalog) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 {
		http.Error(w, "forbidden", 403)
		return
	}
	clientCertPin := fingerprint(r.TLS.VerifiedChains[0][0])
	if r.URL.Path == pairingRoute {
		c.servePairing(w, r, clientCertPin)
		return
	}
	c.mu.RLock()
	p, ok := c.byCert[clientCertPin]
	c.mu.RUnlock()
	if !ok {
		http.Error(w, "forbidden", 403)
		return
	}
	if r.URL.Path == a2a.AgentCardPath {
		c.serveA2ACard(w, r, p)
		return
	}
	if c.work != nil && r.URL.Path == a2a.RPCRoute {
		c.serveA2ARPC(w, r, p)
		return
	}
	if r.URL.Path == handoffCallbackRoute {
		c.receiveCallback(w, r, p)
		return
	}
	if strings.HasPrefix(r.URL.Path, peerUpgradeRoutePrefix) {
		c.servePeerUpgrade(w, r, p)
		return
	}
	if c.config.DisableLegacyRoutes {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Deprecation", "true")
	if c.work != nil && r.URL.Path == handoffRoute {
		c.receive(w, r, p)
		return
	}
	if r.URL.Path != route {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "method not allowed", 405)
		return
	}
	seats, err := c.local(r.Context(), p)
	if err != nil {
		http.Error(w, "catalog unavailable", 503)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(advertisement{c.config.ID, p.Project, p.Zone, seats})
}

func (c *Catalog) Nodes(z zone.Zone) []Node {
	c.mu.RLock()
	defer c.mu.RUnlock()
	var out []Node
	for _, n := range c.nodes {
		if n.Zone == z {
			n.Seats = slices.Clone(n.Seats)
			out = append(out, n)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func fetch(ctx context.Context, client *http.Client, p Peer) ([]Seat, error) {
	if seats, fallback, err := fetchA2A(ctx, client, p); !fallback {
		return seats, err
	}
	req, err := http.NewRequestWithContext(ctx, "GET", p.URL+route, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("catalog response %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil || len(b) > maxBody {
		return nil, errors.New("invalid catalog response")
	}
	var a advertisement
	if err = decode(b, &a); err != nil {
		return nil, err
	}
	if a.Owner != p.ID || a.Project != p.Project || a.Zone != p.Zone || len(a.Seats) > 128 {
		return nil, errors.New("catalog scope mismatch")
	}
	seen := map[string]bool{}
	for _, s := range a.Seats {
		if !identifier.MatchString(s.ID) || seen[s.ID] || len(s.Role) > 256 || len(s.Environment) > 128 {
			return nil, errors.New("invalid seat")
		}
		seen[s.ID] = true
	}
	sort.Slice(a.Seats, func(i, j int) bool { return a.Seats[i].ID < a.Seats[j].ID })
	return a.Seats, nil
}

func (c *Catalog) peerClient(p Peer) (*http.Client, *http.Transport) {
	conf := c.tls.Clone()
	conf.VerifyConnection = func(cs tls.ConnectionState) error {
		if len(cs.VerifiedChains) == 0 || !strings.EqualFold(fingerprint(cs.VerifiedChains[0][0]), p.CertSHA256) {
			return errors.New("unexpected node certificate")
		}
		return nil
	}
	tr := &http.Transport{TLSClientConfig: conf}
	client := &http.Client{Transport: tr, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return client, tr
}
func (c *Catalog) syncPeer(ctx context.Context, p Peer, notify func(zone.Zone)) {
	client, tr := c.peerClient(p)
	defer tr.CloseIdleConnections()
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		seats, err := fetch(ctx, client, p)
		if ctx.Err() != nil {
			return
		}
		c.mu.Lock()
		n := c.nodes[p.ID]
		changed := n.Online != (err == nil) || !slices.Equal(n.Seats, seats)
		n.Online, n.Seats, n.Protocol = err == nil, seats, "a2a"
		if err == nil {
			n.LastSeen = time.Now().UTC()
		}
		c.nodes[p.ID] = n
		c.mu.Unlock()
		if changed {
			notify(p.Zone)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (c *Catalog) Start(ctx context.Context, notify func(zone.Zone)) (func(), error) {
	ln, err := net.Listen("tcp", c.config.Listen)
	if err != nil {
		return nil, err
	}
	life, cancel := context.WithCancel(ctx)
	srv := &http.Server{Handler: c, ReadTimeout: 5 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 8192, BaseContext: func(net.Listener) context.Context { return life }}
	var wg sync.WaitGroup
	wg.Go(func() { _ = srv.Serve(tls.NewListener(ln, c.tls)) })
	for _, p := range c.config.Peers {
		wg.Go(func() { c.syncPeer(life, p, notify) })
	}
	return func() { cancel(); _ = srv.Close(); wg.Wait() }, nil
}

func (c *Catalog) LocalID() string { return c.config.ID }
