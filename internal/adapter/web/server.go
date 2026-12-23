package web

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/nodecatalog"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

const sessionCookieName = "__nerv_session"

// Config parameterizes the Go BFF + WebSocket server (`cmd/nerv-web`, docs/WEB_UI.md §5).
type Config struct {
	IdentityProvider        IdentityProvider
	UserFile                string
	OIDCFile                string
	EnvironmentOIDC         bool
	NodeCatalog             *nodecatalog.Catalog
	SessionToken            string            // manager token granting both secure & open zone access
	OpenToken               string            // optional restricted viewer token confined strictly to open zone
	AllowedHosts            []string          // optional extra Host headers beyond 127.0.0.1 / localhost / [::1]
	BasePath                string            // optional URL subpath prefix (e.g. "/magi") for multi-instance path routing
	ProxyRoutes             map[string]string // optional sibling subpath -> loopback upstream URL map (e.g. "/other" -> "http://127.0.0.1:18181")
	HostRoutes              map[string]string // optional virtual-host domain -> loopback upstream URL map (e.g. "codemate.sayaya.dev" -> "http://127.0.0.1:18181")
	StaticRoot              string            // optional compiled GWT assets directory on disk
	StaticFS                fs.FS             // optional embedded GWT console filesystem when StaticRoot is empty
	ConfigPath              string            // optional path to nerv.toml for /api/settings & /api/doctor
	StateDir                string            // optional state directory for initial-setup-token persistence
	EnableBootstrap         bool              // when true and ConfigPath does not exist, enters Jenkins-style /setup bootstrap mode
	AllowLoopbackConnectors bool              // test-only loopback connector override
	SSEPollPeriod           time.Duration     // Deprecated: live streams are event driven.
	MaxSSEClients           int
	StreamTicketTTL         time.Duration // lifetime of one-time /api/stream tickets (default 30s)
}

var validBasePathPattern = regexp.MustCompile(`^/[A-Za-z0-9._-]+(/[A-Za-z0-9._-]+)*$`)

type subpathProxyRoute struct {
	prefix string
	proxy  *httputil.ReverseProxy
}

// NormalizeBasePath validates and normalizes an optional URL subpath prefix (e.g. "/magi").
func NormalizeBasePath(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "/" {
		return "", nil
	}
	clean := strings.TrimRight(trimmed, "/")
	if !validBasePathPattern.MatchString(clean) {
		return "", fmt.Errorf("invalid base path %q (must look like /magi or /team/nerv)", raw)
	}
	if clean == "/api" || strings.HasPrefix(clean, "/api/") {
		return "", fmt.Errorf("base path %q cannot use reserved /api prefix", raw)
	}
	return clean, nil
}

// MenuEntry represents a server-driven navigation rail destination (`GET /api/menus`).
type MenuEntry struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Path  string `json:"path"`
	Badge int    `json:"badge,omitempty"`
}

type authPrivilege int

const (
	privUnauthenticated authPrivilege = iota
	privOpenOnly
	privSecureViewer
	privSecureManager
)

// Server serves NERV's zone-aware REST API, WebSocket event stream (`/api/stream`), and GWT static assets
// enforcing Host-header DNS-rebinding checks, mandatory token auth across ALL `/api/*` routes,
// zone-bound token privileges, mandatory snapshot tokens, and symlink-safe static serving.
type caseIdemEntry struct {
	caseID    string
	expiresAt time.Time
}

type Server struct {
	oidcFile             string
	envOIDC              bool
	users                *nodeUsers
	nodeCatalog          *nodecatalog.Catalog
	peerPairClient       *http.Client
	upgradeMgr           *nodecatalog.ClusterUpgradeManager
	peerUpgradeApplyOpts *nodecatalog.PeerApplyOptions
	svc                  *app.Service
	store                port.LedgerStore
	secureToken          string
	caseIdemMu           sync.Mutex
	caseIdem             map[string]caseIdemEntry
	openToken            string
	allowedHosts         map[string]bool
	explicitAllowedHosts map[string]bool
	basePath             string
	proxyRoutes          []subpathProxyRoute
	hostRoutes           map[string]*httputil.ReverseProxy
	staticRoot           string
	staticFS             fs.FS
	configPath           string
	setupMu              sync.Mutex
	setupStateDir        string
	setupToken           string
	setupTokenFile       string
	setupRequired        bool
	allowLoopback        bool
	settingsMu           sync.Mutex
	maxSSEClients        int32
	activeSSE            atomic.Int32

	resolveMu       sync.Mutex
	caseExecMu      sync.Mutex
	caseRunning     map[string]caseExecutionKind
	seatRunning     map[string]string
	seatQueues      map[string][]*queuedCaseSolve
	caseQueued      map[string]string
	bgCtx           context.Context
	bgCancel        context.CancelFunc
	bgWG            sync.WaitGroup
	ciWatchMu       sync.Mutex
	ciWatching      map[string]bool
	releaseExtCache *releaseExternalCache
	subMu           sync.Mutex
	stream          *streamHub

	mux *http.ServeMux
}

// NewServer constructs a hardened NERV Web BFF handler around svc and store.
func NewServer(svc *app.Service, store port.LedgerStore, cfg Config) (*Server, error) {
	users, err := loadNodeUsers(cfg.IdentityProvider, cfg.UserFile)
	if err != nil {
		return nil, err
	}
	secTok := strings.TrimSpace(cfg.SessionToken)
	if secTok == "" {
		var err error
		secTok, err = randomHexToken()
		if err != nil {
			return nil, err
		}
	}
	opTok := strings.TrimSpace(cfg.OpenToken)
	if opTok == "" {
		var err error
		opTok, err = randomHexToken()
		if err != nil {
			return nil, err
		}
	}
	if secTok == opTok {
		return nil, errors.New("secure session token and open token must be distinct")
	}

	hosts := map[string]bool{
		"127.0.0.1": true,
		"localhost": true,
		"::1":       true,
	}
	explicitHosts := make(map[string]bool)
	for _, h := range cfg.AllowedHosts {
		clean := normalizeHostOnly(h)
		if clean != "" {
			hosts[clean] = true
			explicitHosts[clean] = true
		}
	}

	basePath, err := NormalizeBasePath(cfg.BasePath)
	if err != nil {
		return nil, err
	}
	var proxyRoutes []subpathProxyRoute
	for rawPrefix, rawTarget := range cfg.ProxyRoutes {
		pfx, pErr := NormalizeBasePath(rawPrefix)
		if pErr != nil || pfx == "" {
			return nil, fmt.Errorf("invalid proxy route prefix %q: %v", rawPrefix, pErr)
		}
		if pfx == basePath {
			return nil, fmt.Errorf("proxy route prefix %q collides with server base path %q", pfx, basePath)
		}
		u, uErr := url.Parse(strings.TrimSpace(rawTarget))
		if uErr != nil || (u.Scheme != "http" && u.Scheme != "https") || !IsLoopbackListenAddr(u.Host) {
			return nil, fmt.Errorf("proxy route %q target %q must be an http(s) loopback address (e.g. http://127.0.0.1:18181)", pfx, rawTarget)
		}
		targetURL := &url.URL{Scheme: u.Scheme, Host: u.Host}
		rp := &httputil.ReverseProxy{
			Rewrite: func(pr *httputil.ProxyRequest) {
				pr.SetURL(targetURL)
				pr.Out.Host = pr.In.Host
			},
		}
		proxyRoutes = append(proxyRoutes, subpathProxyRoute{prefix: pfx, proxy: rp})
	}
	slices.SortFunc(proxyRoutes, func(a, b subpathProxyRoute) int {
		if len(a.prefix) != len(b.prefix) {
			return len(b.prefix) - len(a.prefix)
		}
		return strings.Compare(a.prefix, b.prefix)
	})

	hostRoutes := make(map[string]*httputil.ReverseProxy, len(cfg.HostRoutes))
	for rawHost, rawTarget := range cfg.HostRoutes {
		cleanHost := normalizeHostOnly(rawHost)
		if cleanHost == "" {
			return nil, fmt.Errorf("invalid virtual-host route key %q", rawHost)
		}
		u, uErr := url.Parse(strings.TrimSpace(rawTarget))
		if uErr != nil || (u.Scheme != "http" && u.Scheme != "https") || !IsLoopbackListenAddr(u.Host) {
			return nil, fmt.Errorf("virtual-host route %q target %q must be an http(s) loopback address (e.g. http://127.0.0.1:18181)", cleanHost, rawTarget)
		}
		hosts[cleanHost] = true
		explicitHosts[cleanHost] = true
		targetURL := &url.URL{Scheme: u.Scheme, Host: u.Host}
		hostRoutes[cleanHost] = &httputil.ReverseProxy{
			Rewrite: func(pr *httputil.ProxyRequest) {
				pr.SetURL(targetURL)
				pr.Out.Host = pr.In.Host
			},
		}
	}

	maxSSE := cfg.MaxSSEClients
	if maxSSE <= 0 {
		maxSSE = 16
	}

	bgCtx, bgCancel := context.WithCancel(context.Background())
	if svc != nil && svc.HasInvestigationEngine() {
		_ = svc.ReconcileStalledAgentClarifyCases(bgCtx)
	}
	s := &Server{
		oidcFile: cfg.OIDCFile, envOIDC: cfg.EnvironmentOIDC,
		users:                users,
		nodeCatalog:          cfg.NodeCatalog,
		svc:                  svc,
		store:                store,
		secureToken:          secTok,
		openToken:            opTok,
		allowedHosts:         hosts,
		explicitAllowedHosts: explicitHosts,
		basePath:             basePath,
		proxyRoutes:          proxyRoutes,
		hostRoutes:           hostRoutes,
		staticRoot:           strings.TrimSpace(cfg.StaticRoot),
		staticFS:             cfg.StaticFS,
		configPath:           strings.TrimSpace(cfg.ConfigPath),
		allowLoopback:        cfg.AllowLoopbackConnectors,
		maxSSEClients:        int32(maxSSE),
		caseRunning:          make(map[string]caseExecutionKind),
		seatRunning:          make(map[string]string),
		seatQueues:           make(map[string][]*queuedCaseSolve),
		caseQueued:           make(map[string]string),
		bgCtx:                bgCtx,
		bgCancel:             bgCancel,
		ciWatching:           make(map[string]bool),
		releaseExtCache:      newReleaseExternalCache(defaultReleaseExternalCacheTTL),
		stream:               newStreamHub(cfg.StreamTicketTTL),
		mux:                  http.NewServeMux(),
	}
	if svc != nil {
		svc.AddRuntimeNotifyHook(func(z zone.Zone) {
			s.wakeFeed(z, true)
			s.drainIdleSeatQueues()
		})
		svc.AddUIGuideHook(func(ev app.UIGuideEvent) {
			s.notifyDockUIGuide(ev)
		})
		s.startSeatQueueWatchdog()
	}
	if err := s.initSetupBootstrap(cfg); err != nil {
		return nil, err
	}
	s.registerRoutes()
	if s.nodeCatalog != nil {
		s.ensureUpgradeManager()
	}
	return s, nil
}

// Token returns the manager (`secure` + `open`) session token.
func (s *Server) Token() string {
	return s.secureToken
}

// OpenToken returns the restricted `open`-only viewer token.
func (s *Server) OpenToken() string {
	return s.openToken
}

// Close cancels background auto-investigation tasks and waits for clean shutdown.
func (s *Server) Close() {
	s.caseExecMu.Lock()
	var stranded []*queuedCaseSolve
	for _, q := range s.seatQueues {
		stranded = append(stranded, q...)
	}
	if s.bgCancel != nil {
		s.bgCancel()
	}
	clear(s.seatQueues)
	clear(s.caseQueued)
	s.caseExecMu.Unlock()
	s.persistShutdownQueuedCases(stranded)
	s.bgWG.Wait()
}

// IsLoopbackListenAddr verifies that addr binds strictly to a loopback interface (`127.0.0.1`, `::1`, or `localhost`).
func IsLoopbackListenAddr(addr string) bool {
	host, _, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil || host == "" {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// 1. DNS Rebinding Defense: enforce strict Host header allowlist on EVERY request!
	if !s.isAllowedHost(r.Host) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		writeJSONError(w, http.StatusForbidden, "forbidden Host header (DNS rebinding guard)")
		return
	}

	// 1a. Host-based virtual-host routing (`-vhost codemate.sayaya.dev=http://127.0.0.1:18181`).
	if len(s.hostRoutes) > 0 {
		if vhp := s.hostRoutes[normalizeHostOnly(r.Host)]; vhp != nil {
			if r.TLS != nil {
				w.Header().Set("Strict-Transport-Security", "max-age=31536000")
			}
			vhp.ServeHTTP(w, r)
			return
		}
	}

	// 1b. Sibling subpath routing (`-route /other=http://127.0.0.1:18181`) for multi-instance HTTPS gateways.
	for _, rt := range s.proxyRoutes {
		if r.URL.Path == rt.prefix {
			http.Redirect(w, r, rt.prefix+"/", http.StatusMovedPermanently)
			return
		}
		if strings.HasPrefix(r.URL.Path, rt.prefix+"/") {
			if r.TLS != nil {
				w.Header().Set("Strict-Transport-Security", "max-age=31536000")
			}
			rt.proxy.ServeHTTP(w, r)
			return
		}
	}

	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'")
	if r.TLS != nil {
		w.Header().Set("Strict-Transport-Security", "max-age=31536000")
	}

	// 1c. Local subpath mount (`-base-path /magi`).
	if s.basePath != "" {
		if r.URL.Path == s.basePath {
			http.Redirect(w, r, s.basePath+"/", http.StatusMovedPermanently)
			return
		}
		if r.URL.Path == "/" && r.Method == http.MethodGet {
			http.Redirect(w, r, s.basePath+"/", http.StatusFound)
			return
		}
		if !strings.HasPrefix(r.URL.Path, s.basePath+"/") {
			http.NotFound(w, r)
			return
		}
		r2 := r.Clone(r.Context())
		uCopy := *r.URL
		uCopy.Path = strings.TrimPrefix(r.URL.Path, s.basePath)
		if r.URL.RawPath != "" && strings.HasPrefix(r.URL.RawPath, s.basePath+"/") {
			uCopy.RawPath = strings.TrimPrefix(r.URL.RawPath, s.basePath)
		}
		r2.URL = &uCopy
		r = r2
	}

	// 2. Authenticate ALL `/api/*` requests (including GET and SSE!), never serving unauthenticated data!
	// 2a. The WebSocket stream authenticates with a one-time ticket (browsers cannot send X-Nerv-Token on upgrade);
	//     handleStream enforces strict same-origin Origin and ticket consumption itself.
	if r.Method == http.MethodGet && r.URL.Path == "/api/stream" {
		s.mux.ServeHTTP(w, r)
		return
	}
	// Remote peer pairing authenticates via its single-use cryptographic pairing_token.
	if r.Method == http.MethodPost && r.URL.Path == "/api/peers/pair" {
		s.mux.ServeHTTP(w, r)
		return
	}
	// Initial zero-config bootstrap routes authenticate via the one-time initial-setup-token.
	if r.URL.Path == "/api/setup/status" || r.URL.Path == "/api/setup/unlock" ||
		(strings.HasPrefix(r.URL.Path, "/api/setup/") && strings.TrimSpace(r.Header.Get(setupTokenHeader)) != "") {
		s.mux.ServeHTTP(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/") {
		session := s.externalSession(r)
		if session != nil {
			r = r.WithContext(context.WithValue(r.Context(), identityKey{}, session))
		}
		priv := s.authenticate(r)
		if priv == privUnauthenticated {
			writeJSONError(w, http.StatusUnauthorized, "missing or invalid session token")
			return
		}
		if session != nil && session.grant.Role == "member" || r.Header.Get("X-Nerv-Workspace") != "" {
			if isMutatingMethod(r.Method) && !s.checkOrigin(r) {
				writeJSONError(w, 403, "cross-origin state mutation blocked")
				return
			}
			s.serveWorkspace(w, r)
			return
		}
		if priv != privSecureManager && s.svc.HasWorkspaces() && r.URL.Path != "/api/logout" {
			writeJSONError(w, 403, "workspace membership required")
			return
		}
		if isMutatingMethod(r.Method) {
			if !s.checkOrigin(r) {
				writeJSONError(w, http.StatusForbidden, "cross-origin state mutation blocked")
				return
			}
			// Open-only viewer tokens cannot perform manager state mutations! (Stream tickets are read-only
			// and zone-bound, so viewers may obtain open-zone tickets.)
			_, pattern := s.mux.Handler(r)
			allowed := pattern == "POST /api/stream/ticket" || pattern == "POST /api/logout"
			if session != nil && session.grant.Role == "operator" {
				allowed = allowed || pattern == "POST /api/remote-handoffs" || pattern == "POST /api/cases/{caseID}/solve" || pattern == "POST /api/cases/{caseID}/steer"
			}
			if priv != privSecureManager && !allowed {
				writeJSONError(w, http.StatusForbidden, "mutation requires secure manager session token")
				return
			}
		}
	}

	s.mux.ServeHTTP(w, r)
}

func (s *Server) registerRoutes() {
	s.mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeNoStoreJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	s.mux.HandleFunc("GET /auth/options", func(w http.ResponseWriter, r *http.Request) {
		writeNoStoreJSON(w, 200, map[string]bool{
			"oidc":           s.users.externalIssuer() != "",
			"local":          s.users != nil,
			"setup_required": s.IsSetupRequired(),
		})
	})
	s.registerSetupRoutes()
	s.mux.HandleFunc("POST /auth/password", s.localPassword)
	s.mux.HandleFunc("POST /auth/recover", s.localPassword)
	s.mux.HandleFunc("POST /api/users/recovery", s.manageUsers)
	s.mux.HandleFunc("GET /auth/login", s.login)
	s.mux.HandleFunc("GET /auth/callback", s.callback)
	s.mux.HandleFunc("POST /api/logout", s.logout)
	s.mux.HandleFunc("POST /api/users/end-sessions", s.manageUsers)
	s.mux.HandleFunc("PUT /api/workspaces", s.saveWorkspace)
	s.mux.HandleFunc("PUT /api/workspace/membership", s.serveWorkspace)
	s.mux.HandleFunc("GET /api/users", s.manageUsers)
	s.mux.HandleFunc("PUT /api/users", s.manageUsers)
	s.mux.HandleFunc("DELETE /api/users", s.manageUsers)
	s.mux.HandleFunc("GET /api/cluster", s.cluster)
	s.mux.HandleFunc("GET /api/remote-handoffs", s.remoteInbox)
	s.mux.HandleFunc("POST /api/remote-handoffs", s.remoteInbox)
	s.registerPeerRoutes()
	s.mux.HandleFunc("GET /api/menus", s.handleMenus)
	s.mux.HandleFunc("GET /api/inbox", s.handleInbox)
	s.mux.HandleFunc("POST /api/decisions/ask", s.handleAskDecision)
	s.mux.HandleFunc("POST /api/decisions/evidence", s.handleInspectDecisionEvidence)
	s.mux.HandleFunc("POST /api/decisions/resolve", s.handleResolveDecision)
	s.mux.HandleFunc("GET /api/cases", s.handleCases)
	s.mux.HandleFunc("POST /api/cases", s.handleCreateCase)
	s.mux.HandleFunc("POST /api/cases/archive-completed", s.handleArchiveCompletedCases)
	s.mux.HandleFunc("POST /api/cases/{caseID}/archive", s.handleArchiveCase)
	s.mux.HandleFunc("POST /api/cases/{caseID}/extend-budget", s.handleExtendCaseBudget)
	s.mux.HandleFunc("POST /api/cases/{caseID}/workspace", s.handleAssignCaseWorkspace)
	s.mux.HandleFunc("POST /api/cases/{caseID}/protected-paths/request", s.handleRequestProtectedPaths)
	s.mux.HandleFunc("POST /api/cases/{caseID}/solve", s.handleSolveCase)
	s.mux.HandleFunc("POST /api/cases/{caseID}/resolve-conflict", s.handleResolveCaseConflict)
	s.mux.HandleFunc("POST /api/cases/{caseID}/steps", s.handleUpdateCaseSteps)
	s.mux.HandleFunc("POST /api/cases/{caseID}/plan-steps", s.handlePlanCaseSteps)
	s.mux.HandleFunc("POST /api/cases/{caseID}/investigate", s.handleInvestigateCase)
	s.mux.HandleFunc("POST /api/cases/{caseID}/pact/submit", s.handleSubmitCasePact)
	s.mux.HandleFunc("POST /api/cases/{caseID}/pact/ratify", s.handleRatifyCasePact)
	s.mux.HandleFunc("POST /api/cases/{caseID}/run", s.handleRunCase)
	s.mux.HandleFunc("POST /api/cases/{caseID}/steer", s.handleSteerCase)
	s.mux.HandleFunc("POST /api/cases/{caseID}/docs", s.handleAttachCaseDoc)
	s.mux.HandleFunc("POST /api/cases/{caseID}/retro", s.handleExportCaseRetro)
	s.mux.HandleFunc("POST /api/cases/{caseID}/sync-issues", s.handleSyncCaseIssues)
	s.mux.HandleFunc("POST /api/issues/triage", s.handleTriageIssues)
	s.mux.HandleFunc("POST /api/issues/propose", s.handleProposeIssues)
	s.mux.HandleFunc("POST /api/issues/{issueID}/close", s.handleCloseIssue)
	s.mux.HandleFunc("GET /api/secure/hub", s.handleSecureHub)
	s.mux.HandleFunc("POST /api/hub/sync-docs", s.handleHubSyncDocs)
	s.mux.HandleFunc("GET /api/open/hub", s.handleOpenHub)
	s.mux.HandleFunc("POST /api/declassify", s.handleRequestDeclassify)
	s.mux.HandleFunc("GET /api/seats", s.handleSeats)
	s.mux.HandleFunc("GET /api/seats/{seatID}/sessions", s.handleSearchSeatSessions)
	s.mux.HandleFunc("GET /api/seats/{seatID}/sessions/{sessionID}", s.handleSeatSessionTranscript)
	s.mux.HandleFunc("GET /api/seat-folder", s.handleSeatFolder)
	s.mux.HandleFunc("POST /api/seats", s.handleProvisionSeat)
	s.mux.HandleFunc("POST /api/team-roles", s.handleTeamRoles)
	s.mux.HandleFunc("POST /api/judges", s.handleSaveJudge)
	s.mux.HandleFunc("POST /api/judges/diagnose-roles", s.handleDiagnoseRoleGaps)
	s.mux.HandleFunc("DELETE /api/seats/{seatID}", s.handleDeleteSeat)
	s.mux.HandleFunc("POST /api/seats/{seatID}/ask", s.handleAskSeat)
	s.mux.HandleFunc("POST /api/seats/{seatID}/cancel", s.handleCancelSeatRun)
	s.mux.HandleFunc("POST /api/seats/{seatID}/switch", s.handleSwitchSeat)
	s.mux.HandleFunc("POST /api/seats/{seatID}/dream", s.handleDreamSeat)
	s.mux.HandleFunc("POST /api/seats/{seatID}/restart", s.handleRestartSeat)
	s.mux.HandleFunc("DELETE /api/seats/{seatID}/dossier/{entryID}", s.handlePruneDossier)
	s.mux.HandleFunc("GET /api/projects", s.handleListProjects)
	s.mux.HandleFunc("POST /api/projects", s.handleUpsertProject)
	s.mux.HandleFunc("PUT /api/projects/{projectID}", s.handleUpsertProject)
	s.mux.HandleFunc("DELETE /api/projects/{projectID}", s.handleDeleteProject)
	s.mux.HandleFunc("POST /api/projects/{projectID}/validate", s.handleValidateProject)
	s.mux.HandleFunc("GET /api/releases", s.handleReleases)
	s.mux.HandleFunc("GET /api/releases/ci", s.handleReleasesCI)
	s.mux.HandleFunc("POST /api/releases/{releaseID}/tests", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Confirm     string `json:"confirm,omitempty"`
			StageID     string `json:"stage_id,omitempty"`
			Workflow    string `json:"workflow,omitempty"`
			MilestoneID string `json:"milestone_id,omitempty"`
			Force       bool   `json:"force,omitempty"`
		}
		if err := decodeOptionalJSONBody(w, r, &req); err != nil {
			writeJSONDecodeError(w, err)
			return
		}
		relID := r.PathValue("releaseID")
		var confirmSlice []string
		if strings.TrimSpace(req.Confirm) != "" {
			confirmSlice = []string{req.Confirm}
		}
		if err := s.svc.StartReleaseTestsWithOptions(r.Context(), relID, app.ReleaseTestStartOptions{
			StageID:     req.StageID,
			Workflow:    req.Workflow,
			MilestoneID: req.MilestoneID,
			Retry:       true,
			Force:       req.Force,
			Confirm:     confirmSlice,
		}); err != nil {
			var unknown *app.UnconfirmedTestRequest
			if errors.As(err, &unknown) {
				writeNoStoreJSON(w, 409, map[string]string{"error": err.Error(), "confirm": unknown.Token, "workflow": unknown.Workflow})
				return
			}
			writeJSONError(w, 409, err.Error())
			return
		}
		s.broadcastSSE(zone.Secure)
		s.watchReleaseTests(relID)
		writeNoStoreJSON(w, 200, map[string]bool{"checked": true})
	})
	s.mux.HandleFunc("POST /api/releases", s.handlePlanRelease)
	s.mux.HandleFunc("PATCH /api/releases/{releaseID}", s.handleUpdateReleasePlan)
	s.mux.HandleFunc("POST /api/releases/{releaseID}/milestones/{milestoneID}", s.handleUpdateReleaseMilestone)
	s.mux.HandleFunc("POST /api/releases/{releaseID}/milestones/{milestoneID}/attachments", s.handleUploadMilestoneAttachment)
	s.mux.HandleFunc("GET /api/releases/{releaseID}/milestones/{milestoneID}/attachments/{fileID}", s.handleGetMilestoneAttachment)
	s.mux.HandleFunc("POST /api/releases/{releaseID}/request-deploy", s.handleRequestReleaseDeploy)
	s.mux.HandleFunc("POST /api/releases/{releaseID}/request-waive", s.handleRequestMilestoneWaive)
	s.mux.HandleFunc("POST /api/releases/{releaseID}/deploy", s.handleDeployRelease)
	s.mux.HandleFunc("POST /api/releases/{releaseID}/merge-prs", s.handleMergeReleasePRs)
	s.mux.HandleFunc("POST /api/releases/{releaseID}/rollback", s.handleRollbackRelease)
	s.mux.HandleFunc("POST /api/releases/{releaseID}/archive", s.handleArchiveRelease)
	s.mux.HandleFunc("POST /api/releases/{releaseID}/docs", s.handlePublishReleaseDocs)
	s.mux.HandleFunc("GET /api/connectors", s.handleConnectors)
	s.mux.HandleFunc("POST /api/connectors/{name}/sync", s.handleConnectorSync)
	s.mux.HandleFunc("POST /webhooks/{name}", s.handleExternalWebhook)
	s.mux.HandleFunc("POST /webhooks/{name}/cases", s.handleExternalCaseWebhook)
	s.mux.HandleFunc("GET /api/telemetry/usage", s.handleTelemetryUsage)
	s.mux.HandleFunc("GET /api/telemetry/org-coupling", s.handleTelemetryOrgCoupling)
	s.mux.HandleFunc("GET /api/telemetry/org-impact", s.handleTelemetryOrgImpact)
	s.registerOrgOptimizationRoutes()
	s.registerOrgProvisionRoutes()
	s.mux.HandleFunc("GET /api/agents", s.handleAgents)
	s.mux.HandleFunc("POST /api/scheduler/run", s.handleSchedulerRun)
	s.mux.HandleFunc("GET /api/scheduler/routines", s.handleListSchedulerRoutines)
	s.mux.HandleFunc("POST /api/scheduler/routines", s.handleCreateSchedulerRoutine)
	s.mux.HandleFunc("PUT /api/scheduler/routines/{routineID}", s.handleUpdateSchedulerRoutine)
	s.mux.HandleFunc("DELETE /api/scheduler/routines/{routineID}", s.handleDeleteSchedulerRoutine)
	s.mux.HandleFunc("POST /api/scheduler/routines/{routineID}/run", s.handleRunSchedulerRoutine)
	s.mux.HandleFunc("GET /api/settings/oidc", s.oidcSettings)
	s.mux.HandleFunc("PUT /api/settings/oidc", s.oidcSettings)
	s.mux.HandleFunc("GET /api/settings", s.handleGetSettings)
	s.mux.HandleFunc("POST /api/settings", s.handleSaveSettings)
	s.mux.HandleFunc("GET /api/doctor", s.handleDoctor)
	s.mux.HandleFunc("GET /api/a2a/card", s.handleGetA2ACard)
	s.mux.HandleFunc("POST /api/stream/ticket", s.handleStreamTicket)
	s.mux.HandleFunc("GET /api/stream", s.handleStream)
	s.mux.HandleFunc("/", s.handleAssetsOrCleanURL)
}

func (s *Server) handleMenus(w http.ResponseWriter, r *http.Request) {
	z, ok := s.authorizeZoneParam(w, r)
	if !ok {
		return
	}
	var menus []MenuEntry
	remoteCount := len(s.managedHandoffs(r, z))
	if z == zone.Secure && s.authenticate(r) == privSecureManager {
		inbox, _ := s.reviewInbox(r.Context())
		menus = append(menus, MenuEntry{ID: "inbox", Title: "결정 수신함", Path: "/inbox", Badge: len(inbox) + remoteCount})
	} else if s.canManageHandoffs(r, z) {
		menus = append(menus, MenuEntry{ID: "inbox", Title: "결정 수신함", Path: "/inbox", Badge: remoteCount})
	}
	caseIDs, _ := s.store.ListCases(r.Context())
	visibleCases := 0
	for _, cid := range caseIDs {
		if c, err := s.svc.LoadCase(r.Context(), cid); err == nil && c != nil && !c.IsDismissedProposal() {
			if (z == zone.Secure || c.Zone == zone.Open) && !s.svc.GetCaseArchive(c.ID, z, c.Zone).Archived {
				visibleCases++
			}
		}
	}
	activeReleases := 0
	if rels, err := s.svc.ListReleases(r.Context(), z); err == nil {
		for _, rel := range rels {
			if (z == zone.Secure || rel.Zone == zone.Open) && rel.State.CanDeploy() && !s.svc.GetReleaseArchive(rel.ReleaseID, z, rel.Zone).Archived {
				activeReleases++
			}
		}
	}
	menus = append(menus,
		MenuEntry{ID: "cases", Title: "케이스", Path: "/cases", Badge: visibleCases},
		MenuEntry{ID: "releases", Title: "릴리즈 및 배포", Path: "/releases", Badge: activeReleases},
		MenuEntry{ID: "hub", Title: "산출물 저장소", Path: "/hub"},
		MenuEntry{ID: "seats", Title: "컴패니언", Path: "/companions"},
		MenuEntry{ID: "agents", Title: "런타임 상태", Path: "/agents"},
		MenuEntry{ID: "cost", Title: "비용 및 승인 품질", Path: "/cost"},
	)
	writeETagJSON(w, r, map[string]any{
		"zone":            z,
		"can_switch_zone": s.authenticate(r) != privOpenOnly,
		"can_operate":     canOperate(r) || s.authenticate(r) == privSecureManager,
		"user_management": s.authenticate(r) == privSecureManager,
		"node_admin":      s.authenticate(r) == privSecureManager,
		"workspaces":      s.svc.Workspaces(),
		"external_login":  s.users.externalIssuer() != "",
		"can_manage":      s.authenticate(r) == privSecureManager,
		"onboarding":      s.buildOnboardingStatus(r.Context(), z, ""),
		"menus":           menus,
	})
}

type onboardingStatus struct {
	NeedsOnboarding bool `json:"needs_onboarding"`
	ReposCount      int  `json:"repos_count"`
	SeatsCount      int  `json:"seats_count"`
	ConnectorsCount int  `json:"connectors_count"`
	WorkspacesCount int  `json:"workspaces_count"`
}

func (s *Server) buildOnboardingStatus(ctx context.Context, z zone.Zone, workspaceID string) onboardingStatus {
	st := onboardingStatus{
		WorkspacesCount: len(s.svc.Workspaces()),
	}
	if workspaceID != "" {
		if ws, ok := s.svc.Workspace(workspaceID); ok {
			st.ReposCount = len(ws.Repositories)
			st.ConnectorsCount = len(ws.Connectors)
			if allSeats, err := s.svc.ListSeats(ctx, z); err == nil {
				for _, sid := range ws.Seats {
					if _, exists := allSeats[sid]; exists {
						st.SeatsCount++
					}
				}
			}
			st.NeedsOnboarding = st.ReposCount == 0 || st.SeatsCount == 0
			return st
		}
	}
	st.ReposCount = len(s.svc.ConfiguredRepoIDs(z))
	if seats, err := s.svc.ListSeats(ctx, z); err == nil {
		st.SeatsCount = len(seats)
	}
	if conns, err := s.svc.ListConnectors(z); err == nil {
		st.ConnectorsCount = len(conns)
	}
	st.NeedsOnboarding = st.ReposCount == 0 || st.SeatsCount == 0
	return st
}

func (s *Server) handleInbox(w http.ResponseWriter, r *http.Request) {
	z, ok := s.authorizeZoneParam(w, r)
	if !ok {
		return
	}
	remote := s.managedHandoffs(r, z)
	if s.authenticate(r) != privSecureManager || z != zone.Secure {
		if !s.canManageHandoffs(r, z) {
			writeJSONError(w, 403, "inbox access denied")
			return
		}
		writeETagJSON(w, r, map[string]any{"remote_requests": remote})
		return
	}
	items, err := s.reviewInbox(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	seats, _ := s.svc.ListSeats(r.Context(), zone.Secure)
	writeETagJSON(w, r, s.buildInboxPayload(r, zone.Secure, items, items, nil, seats, nil, ""))
}

// buildInboxPayload constructs the unified GET /api/inbox response used by both the global
// node-admin view and workspace-scoped views so decision metadata never drifts between them.
func (s *Server) buildInboxPayload(
	r *http.Request,
	z zone.Zone,
	snapshotSource []caseflow.DecisionItem,
	fullCards []caseflow.DecisionItem,
	summaryCards []any,
	seats map[string]archetype.Seat,
	preferredOverride map[string]string,
	workspaceID string,
) map[string]any {
	ctx := r.Context()
	remote := s.managedHandoffsForWorkspace(r, z, workspaceID)
	allIssues, _ := s.svc.ListIssues(ctx, z)
	allRels, _ := s.svc.ListReleases(ctx, z)
	if workspaceID != "" {
		scoped := make(map[string]delivery.Release)
		for id, rel := range allRels {
			if rel.WorkspaceID == workspaceID {
				scoped[id] = rel
			}
		}
		allRels = scoped
	}
	origins := s.svc.ConnectorProviderOrigins(z)
	inquiriesByDec := make(map[string][]app.DecisionInquiry)
	assigneesByDec := make(map[string][]string)
	caseLinksByCase := make(map[string][]delivery.ExternalLink)
	caseSessionsByCase := make(map[string]string)
	caseSeats := make(map[string]string)
	caseGoals := make(map[string]string)
	proposalDraftsByDec := make(map[string]app.CaseProposalOverride)
	ciByDec := make(map[string]*delivery.ReleaseCIReport)
	gitopsByDec := make(map[string]*delivery.ReleaseGitOpsReport)
	canaryByDec := make(map[string]*delivery.ReleaseCanaryReport)
	docRefsByDec := make(map[string][]delivery.DocReference)
	contextsByDec := make(map[string]inboxDecisionContext)
	eventsByCase := make(map[string][]ledger.Event)
	inquiriesByCase := make(map[string][]app.DecisionInquiry)
	docsByCase := make(map[string][]delivery.DocReference)
	caseCache := make(map[string]*caseflow.Case)
	for _, it := range fullCards {
		var evs []ledger.Event
		if strings.TrimSpace(it.CaseID) != "" {
			var loaded bool
			evs, loaded = eventsByCase[it.CaseID]
			if !loaded {
				evs, _ = s.store.ReadCase(ctx, it.CaseID, 0)
				eventsByCase[it.CaseID] = evs
				inquiriesByCase[it.CaseID] = app.ExtractDecisionInquiries(evs)
				docsByCase[it.CaseID], _ = s.svc.ListCaseDocReferences(ctx, it.CaseID, z, true)
				if cObj, lErr := s.svc.LoadCase(ctx, it.CaseID); lErr == nil && cObj != nil {
					caseCache[it.CaseID] = cObj
					if strings.TrimSpace(cObj.Goal) != "" {
						caseGoals[it.CaseID] = strings.TrimSpace(cObj.Goal)
					}
					if strings.TrimSpace(cObj.AssignedSession) != "" {
						caseSeats[it.CaseID] = cObj.AssignedSeat
						caseSessionsByCase[it.CaseID] = strings.TrimSpace(cObj.AssignedSession)
					}
					if links := s.svc.ResolveCaseExternalLinks(cObj, allIssues, origins, z); len(links) > 0 {
						caseLinksByCase[it.CaseID] = links
					}
				}
			}
		}
		if dc, ok := s.buildInboxDecisionContext(ctx, z, workspaceID, it, caseCache[it.CaseID], allRels, caseCache); ok {
			contextsByDec[it.DecisionID] = dc
		}
		if it.Kind == caseflow.KindCasePropose && !it.Resolved {
			if cObj := caseCache[it.CaseID]; cObj != nil && (workspaceID == "" || cObj.WorkspaceID == workspaceID) && (z == zone.Secure || cObj.Zone == z) {
				seatHint := strings.TrimSpace(cObj.AssignedSeat)
				if seatHint == "" && it.CaseProposal != nil {
					seatHint = strings.TrimSpace(it.CaseProposal.SuggestedSeat)
				}
				proposalDraftsByDec[it.DecisionID] = app.CaseProposalOverride{
					Goal:         strings.TrimSpace(cObj.Goal),
					Details:      cObj.Details,
					AssignedSeat: seatHint,
					MaxMinutes:   cObj.Appetite.MaxMinutes,
					WorkspaceID:  strings.TrimSpace(cObj.WorkspaceID),
					TargetBranch: strings.TrimSpace(cObj.TargetBranch),
				}
			}
		}
		assigneesByDec[it.DecisionID] = app.ResolveDecisionAssignees(it, seats, evs)
		if strings.TrimSpace(it.CaseID) != "" {
			for _, inq := range inquiriesByCase[it.CaseID] {
				if inq.DecisionID == it.DecisionID {
					inquiriesByDec[it.DecisionID] = append(inquiriesByDec[it.DecisionID], inq)
				}
			}
			for _, dr := range docsByCase[it.CaseID] {
				if dr.DecisionID == "" || dr.DecisionID == it.DecisionID {
					docRefsByDec[it.DecisionID] = append(docRefsByDec[it.DecisionID], dr)
				}
			}
		}
		if it.Kind == caseflow.KindDeployApprove && strings.TrimSpace(it.RefID) != "" {
			if rel, ok := allRels[strings.TrimSpace(it.RefID)]; ok {
				cand := resolveInboxDeployCandidate(it, rel)
				if cand.CanInspectCI {
					if ciRep, ciErr := s.svc.InspectCommitCI(ctx, rel, cand.CICommitSHA, z); ciErr == nil && ciRep != nil {
						ciByDec[it.DecisionID] = ciRep
					}
				}
				if goRep, goErr := s.svc.InspectAppGitOps(ctx, rel, z); goErr == nil && goRep != nil {
					gitopsByDec[it.DecisionID] = goRep
				}
				if canRep, canErr := s.svc.InspectPlanCanary(ctx, rel, z); canErr == nil && canRep != nil {
					canaryByDec[it.DecisionID] = canRep
				}
			}
		}
	}
	visibleItems := make([]any, 0, len(fullCards)+len(summaryCards))
	for _, card := range fullCards {
		visibleItems = append(visibleItems, card)
	}
	visibleItems = append(visibleItems, summaryCards...)
	orgProposals, _ := s.svc.ListOrgProposals(ctx, z, workspaceID, false)
	if orgProposals == nil {
		orgProposals = []app.OrgProposal{}
	}
	availableSeats := make([]string, 0, len(seats))
	for sid := range seats {
		availableSeats = append(availableSeats, sid)
	}
	slices.Sort(availableSeats)
	orgProvisions := s.inboxOrgProvisionsForWorkspace(ctx, z, workspaceID)
	payload := map[string]any{
		"snapshot_token":            webInboxSnapshot(snapshotSource),
		"remote_requests":           remote,
		"items":                     visibleItems,
		"org_proposals":             orgProposals,
		"org_provisions":            orgProvisions,
		"can_approve_org_proposals": s.authenticate(r) == privSecureManager,
		"inquiries":                 inquiriesByDec,
		"assignees":                 assigneesByDec,
		"available_seats":           availableSeats,
		"proposal_drafts":           proposalDraftsByDec,
		"seat_runtime_states":       s.seatRuntimeStatesForRequest(r, z, seats, s.svc.ListActiveRuns(z)),
		"case_sessions":       caseSessionsByCase,
		"case_seats":          caseSeats,
		"case_goals":          caseGoals,
		"case_links":          caseLinksByCase,
		"ci_reports":          ciByDec,
		"gitops_reports":      gitopsByDec,
		"canary_reports":      canaryByDec,
		"doc_refs":            docRefsByDec,
		"decision_contexts":   contextsByDec,
	}
	if preferredOverride != nil {
		payload["preferred_sessions"] = preferredOverride
	} else {
		seatInquiries, _ := s.svc.ListSeatInquiries(ctx, z)
		seatSessions, seatSessionMeta := s.svc.BuildSeatSessionsAndMeta(ctx, z, seats, seatInquiries, nil, nil, nil)
		payload["seat_sessions"] = seatSessions
		payload["seat_session_meta"] = seatSessionMeta
		payload["preferred_sessions"] = s.svc.PreferredSessions(z, seatSessionMeta)
	}
	return payload
}

func (s *Server) handleAskDecision(w http.ResponseWriter, r *http.Request) {
	var req struct {
		CaseID     string `json:"case_id"`
		DecisionID string `json:"decision_id"`
		TargetSeat string `json:"target_seat"`
		SessionID  string `json:"session_id,omitempty"`
		Question   string `json:"question"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	if wsID := strings.TrimSpace(r.Header.Get("X-Nerv-Workspace")); wsID != "" {
		c, lErr := s.svc.LoadCase(r.Context(), strings.TrimSpace(req.CaseID))
		if lErr != nil || c == nil || c.WorkspaceID != wsID {
			writeJSONError(w, http.StatusNotFound, "case unavailable")
			return
		}
	}
	inq, err := s.svc.AskDecisionOwnerInSession(r.Context(), req.CaseID, req.DecisionID, req.TargetSeat, req.SessionID, req.Question)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	writeNoStoreJSON(w, http.StatusOK, map[string]any{"inquiry": inq})
}

func (s *Server) handleInspectDecisionEvidence(w http.ResponseWriter, r *http.Request) {
	var req struct {
		CaseID     string `json:"case_id"`
		DecisionID string `json:"decision_id"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	if ws := r.Header.Get("X-Nerv-Workspace"); ws != "" {
		var card caseflow.DecisionItem
		found := false
		if strings.TrimSpace(req.CaseID) != "" {
			if c, err := s.svc.LoadCase(r.Context(), req.CaseID); err == nil && c != nil {
				card, found = c.Decisions[req.DecisionID]
			}
		}
		if !found {
			if globalDecs, gErr := s.svc.GlobalDecisions(r.Context()); gErr == nil {
				card, found = globalDecs[req.DecisionID]
			}
		}
		if !found || !s.workspaceDecisionAllowed(r, card) {
			writeJSONError(w, 403, "decision unavailable")
			return
		}
	}
	receipt, err := s.svc.InspectDecisionEvidence(r.Context(), req.CaseID, req.DecisionID, s.webActorID(r))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeNoStoreJSON(w, http.StatusOK, receipt)
}

func webInboxSnapshot(items []caseflow.DecisionItem) string {
	data, _ := json.Marshal(items)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func (s *Server) handleResolveDecision(w http.ResponseWriter, r *http.Request) {
	var req struct {
		CaseID           string                    `json:"case_id"`
		DecisionID       string                    `json:"decision_id"`
		Option           string                    `json:"option"`
		SnapshotToken    string                    `json:"snapshot_token"`
		EvidenceToken    string                    `json:"evidence_token,omitempty"`
		Answer           string                    `json:"answer,omitempty"`
		SeatID           string                    `json:"seat_id,omitempty"`
		SessionID        string                    `json:"session_id,omitempty"`
		Directive        string                    `json:"directive,omitempty"`
		EvidenceViewed   *bool                     `json:"evidence_viewed,omitempty"`
		ProposalOverride *app.CaseProposalOverride `json:"proposal_override,omitempty"`
		Goal             string                    `json:"goal,omitempty"`
		Details          string                    `json:"details,omitempty"`
		AssignedSeat     string                    `json:"assigned_seat,omitempty"`
		MaxMinutes       int                       `json:"max_minutes,omitempty"`
		WorkspaceID      string                    `json:"workspace_id,omitempty"`
		TargetBranch     string                    `json:"target_branch,omitempty"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.SnapshotToken) == "" {
		writeJSONError(w, http.StatusBadRequest, "snapshot_token is required to prevent TOCTOU queue shifts")
		return
	}
	s.resolveMu.Lock()
	defer s.resolveMu.Unlock()
	currentInbox, err := s.reviewInbox(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	currSnap := webInboxSnapshot(currentInbox)
	if req.SnapshotToken != currSnap {
		writeNoStoreJSON(w, http.StatusConflict, map[string]any{
			"error":          "inbox queue shifted since snapshot; refresh before resolving",
			"snapshot_token": currSnap,
		})
		return
	}
	var card *caseflow.DecisionItem
	for i := range currentInbox {
		if currentInbox[i].DecisionID == req.DecisionID && (currentInbox[i].CaseID == req.CaseID || currentInbox[i].CaseID == "") {
			card = &currentInbox[i]
			break
		}
	}
	if card == nil || (card.Resolved && req.Option != card.SelectedOption) {
		writeJSONError(w, http.StatusConflict, "decision is no longer in the inbox")
		return
	}
	proposalOverride := req.ProposalOverride
	if proposalOverride == nil {
		proposalOverride = (&app.CaseProposalOverride{
			Goal:         req.Goal,
			Details:      req.Details,
			AssignedSeat: req.AssignedSeat,
			MaxMinutes:   req.MaxMinutes,
			WorkspaceID:  req.WorkspaceID,
			TargetBranch: req.TargetBranch,
		}).Normalized()
	} else {
		proposalOverride = proposalOverride.Normalized()
	}
	if wsHeader := strings.TrimSpace(r.Header.Get("X-Nerv-Workspace")); wsHeader != "" {
		optAllowed := slices.ContainsFunc(card.Options, func(o caseflow.DecisionOption) bool { return o.OptionID == req.Option }) ||
			slices.Contains(card.SystemActions, req.Option) ||
			(req.Option == "answer_text" && card.NativeQuestion != nil)
		wsOverrideBlocked := proposalOverride != nil && proposalOverride.WorkspaceID != "" && proposalOverride.WorkspaceID != wsHeader
		if !s.workspaceDecisionAllowed(r, *card) || req.Directive != "" || req.SeatID != "" || req.SessionID != "" || !optAllowed || wsOverrideBlocked {
			writeJSONError(w, 403, "decision unavailable")
			return
		}
	}
	targetSeat := strings.TrimSpace(req.SeatID)
	targetSess := strings.TrimSpace(req.SessionID)
	directive := strings.TrimSpace(req.Directive)
	if req.Option == "custom_directive" {
		if card.Kind == caseflow.KindDeclassify {
			writeJSONError(w, http.StatusBadRequest, "반출 승인 카드는 수기 지침으로 대체할 수 없습니다.")
			return
		}
		if directive == "" {
			writeJSONError(w, http.StatusBadRequest, "실행 지침을 입력하세요.")
			return
		}
	}
	if targetSeat != "" {
		seats, sErr := s.svc.ListSeats(r.Context(), zone.Secure)
		if sErr != nil {
			writeJSONError(w, http.StatusInternalServerError, sErr.Error())
			return
		}
		st, ok := seats[targetSeat]
		if !ok {
			writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("seat %q is not provisioned", targetSeat))
			return
		}
		if card.Zone == zone.Open && st.Zone == zone.Secure {
			writeJSONError(w, http.StatusBadRequest, "cannot target open-zone case with a secure seat")
			return
		}
	}
	isApproval := card.IsApprovalOption(req.Option)
	publish := card.Kind == caseflow.KindDeclassify && isApproval
	if publish && (card.Declassify == nil || card.Declassify.SourceSHA256 == "" || card.Declassify.PublicPayloadSHA256 == "") {
		writeJSONError(w, http.StatusBadRequest, "원본과 개방 구역 게시본의 검토 해시가 필요합니다. 반출 승인을 다시 요청하세요.")
		return
	}
	wasLiveQuestion := card.NativeQuestion != nil && !card.NativeQuestion.NextTurn && s.svc.HasLiveQuestion(req.DecisionID)
	if req.Option == "answer_text" && card.NativeQuestion != nil {
		err = s.svc.AnswerNativeQuestion(r.Context(), req.CaseID, req.DecisionID, req.Answer)
	} else {
		err = s.svc.ResolveDecisionVerifiedWithOverride(r.Context(), req.CaseID, req.DecisionID, req.Option, req.EvidenceToken, s.webActorID(r), proposalOverride)
	}
	if err != nil {
		if errors.Is(err, app.ErrIssueAlreadyAssigned) {
			writeJSONError(w, http.StatusConflict, err.Error())
			return
		}
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if directive != "" {
		if _, steerErr := s.svc.SteerCase(r.Context(), app.SteerCaseRequest{
			CaseID:    req.CaseID,
			Action:    "nudge",
			SeatID:    targetSeat,
			SessionID: targetSess,
			Directive: directive,
		}); steerErr != nil {
			writeJSONError(w, http.StatusBadRequest, steerErr.Error())
			return
		}
	}
	resp := map[string]any{"resolved": true, "published": publish, "decision_id": req.DecisionID}
	if publish {
		resp["published_uri"] = card.Declassify.TargetPublicURI
	}
	if card.Kind == caseflow.KindReleaseFailureTriage {
		triageRes, triageErr := s.svc.ExecuteReleaseFailureTriageAction(r.Context(), *card, req.Option)
		if triageRes.ReleaseID != "" {
			resp["release_id"] = triageRes.ReleaseID
		}
		if triageRes.MilestoneID != "" {
			resp["milestone_id"] = triageRes.MilestoneID
		}
		if triageRes.CreatedCaseID != "" {
			resp["created_case_id"] = triageRes.CreatedCaseID
			if seatID, started := s.startAutoInvestigationWithTarget(triageRes.CreatedCaseID, targetSeat, targetSess); seatID != "" {
				resp["assigned_seat"] = seatID
				resp["auto_investigating"] = started
			}
		}
		if triageRes.RerunDispatched {
			resp["rerun_dispatched"] = true
			if triageRes.ReleaseID != "" {
				s.watchReleaseTests(triageRes.ReleaseID)
			}
		}
		if triageErr != nil {
			resp["action_error"] = triageErr.Error()
		}
	}
	s.broadcastSSE(zone.Secure)
	s.broadcastSSE(zone.Open)
	shouldDispatch := req.Option == "custom_directive" ||
		(card.Kind == caseflow.KindCasePropose && req.Option == "admit_case") ||
		(card.Kind == caseflow.KindRetriesExhausted && req.Option == "retry_autonomous") ||
		(card.Kind == caseflow.KindBudgetTripped && card.RefID == "autonomous_time" && isBudgetExtendOption(req.Option)) ||
		(card.Kind == caseflow.KindProtectedPaths && card.IsApprovalOption(req.Option)) ||
		(card.Kind == caseflow.KindAgentClarify && (req.Option == "resume_autonomous" || (strings.HasPrefix(req.Option, "answer_") && card.NativeQuestion != nil && (card.NativeQuestion.NextTurn || !wasLiveQuestion))))
	if shouldDispatch {
		if cLoaded, lErr := s.svc.LoadCase(r.Context(), req.CaseID); lErr == nil && cLoaded != nil {
			if targetSeat != "" {
				resp["assigned_seat"] = targetSeat
			} else if cLoaded.AssignedSeat != "" {
				resp["assigned_seat"] = cLoaded.AssignedSeat
			}
			if targetSess != "" {
				resp["assigned_session"] = targetSess
			} else if cLoaded.AssignedSession != "" {
				resp["assigned_session"] = cLoaded.AssignedSession
			}
		}
		if seatID, started := s.startAutoInvestigationWithTarget(req.CaseID, targetSeat, targetSess); seatID != "" {
			resp["assigned_seat"] = seatID
			resp["auto_investigating"] = started
		}
	}
	writeNoStoreJSON(w, http.StatusOK, resp)
}

func (s *Server) handleSecureHub(w http.ResponseWriter, r *http.Request) {
	if priv := s.authenticate(r); priv != privSecureManager && priv != privSecureViewer {
		writeJSONError(w, http.StatusForbidden, "secure hub requires secure zone access")
		return
	}
	s.serveHubForZone(w, r, zone.Secure, "")
}

func (s *Server) handleOpenHub(w http.ResponseWriter, r *http.Request) {
	// SECURITY INVARIANT (WEB_UI.md §4.3): /api/open/hub reads ONLY ledger/open/global.jsonl!
	s.serveHubForZone(w, r, zone.Open, "")
}

func (s *Server) handleHubSyncDocs(w http.ResponseWriter, r *http.Request) {
	if priv := s.authenticate(r); priv != privSecureManager {
		writeJSONError(w, http.StatusForbidden, "manager privilege required to sync repository docs to hub")
		return
	}
	s.serveHubSyncDocs(w, r, zone.Secure, "", "operator")
}

func (s *Server) serveHubSyncDocs(w http.ResponseWriter, r *http.Request, defaultZone zone.Zone, workspaceID, actorID string) {
	var req struct {
		RepoID string `json:"repo_id"`
		Zone   string `json:"zone"`
	}
	if r.Body != nil {
		raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, "cannot read request body")
			return
		}
		if strings.TrimSpace(string(raw)) != "" {
			if err := json.Unmarshal(raw, &req); err != nil {
				writeJSONError(w, http.StatusBadRequest, "invalid JSON body")
				return
			}
		}
	}
	targetZone := defaultZone
	if zStr := strings.TrimSpace(req.Zone); zStr != "" {
		if zStr == string(zone.Open) {
			targetZone = zone.Open
		} else if zStr == string(zone.Secure) {
			if defaultZone != zone.Secure {
				writeJSONError(w, http.StatusForbidden, "cannot sync into secure zone from open session")
				return
			}
			targetZone = zone.Secure
		} else {
			writeJSONError(w, http.StatusBadRequest, "invalid zone")
			return
		}
	}

	var repoIDs []string
	if rid := strings.TrimSpace(req.RepoID); rid != "" {
		if workspaceID != "" {
			ws, ok := s.svc.Workspace(workspaceID)
			if !ok || !slices.Contains(ws.Repositories, rid) {
				writeJSONError(w, http.StatusForbidden, "repository outside workspace")
				return
			}
		}
		repoIDs = []string{rid}
	} else if workspaceID != "" {
		if ws, ok := s.svc.Workspace(workspaceID); ok {
			repoIDs = append(repoIDs, ws.Repositories...)
		}
	} else {
		repoIDs = s.svc.ConfiguredRepoIDs(targetZone)
	}

	merged := app.HubDocSyncResult{
		Published: []string{},
		Skipped:   []string{},
	}
	for _, rid := range repoIDs {
		repoPath := s.svc.ConfiguredRepoPath(targetZone, rid)
		if repoPath == "" {
			continue
		}
		sub, err := s.svc.SyncRepoDocsToHub(r.Context(), targetZone, workspaceID, repoPath, "", actorID, nil)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		if sub.ManifestFound {
			merged.ManifestFound = true
		}
		merged.Published = append(merged.Published, sub.Published...)
		merged.Skipped = append(merged.Skipped, sub.Skipped...)
		merged.StaleMarked += sub.StaleMarked
	}
	writeNoStoreJSON(w, http.StatusOK, merged)
}

func (s *Server) workspaceArtifactScope(ctx context.Context, readerZone zone.Zone, workspaceID string) (wsCases, wsReleases, wsSeats map[string]bool) {
	wsCases = make(map[string]bool)
	wsReleases = make(map[string]bool)
	wsSeats = make(map[string]bool)
	if workspaceID == "" {
		return
	}
	if ws, ok := s.svc.Workspace(workspaceID); ok {
		for _, seatID := range ws.Seats {
			wsSeats[seatID] = true
		}
	}
	if cids, err := s.store.ListCases(ctx); err == nil {
		for _, cid := range cids {
			if cObj, lErr := s.svc.LoadCase(ctx, cid); lErr == nil && cObj != nil && cObj.WorkspaceID == workspaceID {
				wsCases[cid] = true
			}
		}
	}
	if rels, err := s.svc.ListReleases(ctx, zone.Secure); err == nil {
		for id, rel := range rels {
			if rel.WorkspaceID == workspaceID {
				wsReleases[id] = true
				continue
			}
			if rel.WorkspaceID == "" {
				if rel.ProjectID != "" {
					if p, ok := s.svc.GetProject(rel.ProjectID, zone.Secure); ok && p.WorkspaceID == workspaceID {
						wsReleases[id] = true
						continue
					}
				}
				for _, cid := range rel.IncludedCases {
					if wsCases[cid] {
						wsReleases[id] = true
						break
					}
				}
			}
		}
	}
	return
}

func matchesWorkspaceReleaseURI(uri string, wsReleases map[string]bool) bool {
	rest, ok := strings.CutPrefix(strings.TrimSpace(uri), "releases/")
	if !ok || rest == "" {
		return false
	}
	if idx := strings.IndexByte(rest, '@'); idx >= 0 {
		rest = rest[:idx]
	}
	if wsReleases[rest] {
		return true
	}
	for relID := range wsReleases {
		if relID != "" && strings.HasPrefix(rest, relID+"/") {
			return true
		}
	}
	return false
}

func artifactBelongsToWorkspace(rec port.ArtifactRecord, workspaceID string, wsCases, wsReleases, wsSeats map[string]bool) bool {
	if rec.WorkspaceID != "" {
		return rec.WorkspaceID == workspaceID
	}
	if rec.SourceCaseID != "" {
		return wsCases[rec.SourceCaseID]
	}
	if matchesWorkspaceReleaseURI(rec.ArtifactURI, wsReleases) {
		return true
	}
	for _, ref := range rec.DerivedFrom {
		if matchesWorkspaceReleaseURI(ref, wsReleases) {
			return true
		}
	}
	if strings.HasPrefix(rec.ArtifactURI, "releases/") {
		return false
	}
	return rec.ProducerSeat != "" && wsSeats[rec.ProducerSeat]
}

func (s *Server) serveHubForZone(w http.ResponseWriter, r *http.Request, readerZone zone.Zone, workspaceID string) {
	if s.svc.Artifacts() == nil {
		writeETagJSON(w, r, map[string]any{"zone": readerZone, "artifacts": []any{}})
		return
	}
	list, err := s.svc.Artifacts().ListVisible(r.Context(), readerZone)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	tainted, _ := s.svc.TransitiveTaintedArtifacts(r.Context(), readerZone)
	declassSourceByID := make(map[string]string)
	if readerZone == zone.Secure {
		if evs, rErr := s.store.ReadGlobal(r.Context(), zone.Secure, zone.Secure, 0); rErr == nil {
			for _, ev := range evs {
				if ev.Type != ledger.ArtifactDeclassified {
					continue
				}
				var rec struct {
					DeclassID string `json:"declass_id"`
					SourceURI string `json:"source_uri"`
				}
				if json.Unmarshal(ev.Data, &rec) == nil && rec.DeclassID != "" && rec.SourceURI != "" {
					declassSourceByID[rec.DeclassID] = rec.SourceURI
				}
			}
		}
	}
	type hubItem struct {
		port.ArtifactRecord
		Tainted             bool   `json:"tainted"`
		DeclassifiedFromURI string `json:"declassified_from_uri,omitempty"`
	}
	var openHiddenCaseIDs []string
	openHiddenCaseSet := make(map[string]bool)
	if readerZone == zone.Open {
		if cids, cErr := s.store.ListCases(r.Context()); cErr == nil {
			for _, cid := range cids {
				if cObj, lErr := s.svc.LoadCase(r.Context(), cid); lErr != nil || cObj.Zone != zone.Open {
					openHiddenCaseIDs = append(openHiddenCaseIDs, cid)
					openHiddenCaseSet[cid] = true
				}
			}
			slices.SortFunc(openHiddenCaseIDs, func(a, b string) int {
				if len(a) != len(b) {
					return len(b) - len(a)
				}
				return strings.Compare(a, b)
			})
		}
	}
	previewReader, hasFastPreview := s.svc.Artifacts().(interface {
		ReadRecordPreview(rec port.ArtifactRecord, maxBytes int) (string, error)
	})
	const maxPreviewBytes = 8192
	var wsCases, wsReleases, wsSeats map[string]bool
	if workspaceID != "" {
		wsCases, wsReleases, wsSeats = s.workspaceArtifactScope(r.Context(), readerZone, workspaceID)
	}
	out := make([]hubItem, 0, len(list))
	for _, rec := range list {
		if workspaceID != "" && !artifactBelongsToWorkspace(rec, workspaceID, wsCases, wsReleases, wsSeats) {
			continue
		}
		key := fmt.Sprintf("%s@v%d", rec.ArtifactURI, rec.Version)
		if rec.Content == "" {
			if hasFastPreview {
				if preview, pErr := previewReader.ReadRecordPreview(rec, maxPreviewBytes); pErr == nil && preview != "" {
					rec.Content = preview
				}
			} else if bodyBytes, _, cErr := s.svc.Artifacts().ReadContent(r.Context(), readerZone, key); cErr == nil && len(bodyBytes) > 0 {
				if len(bodyBytes) > maxPreviewBytes {
					rec.Content = string(bodyBytes[:maxPreviewBytes]) + "\n… (생략)"
				} else {
					rec.Content = string(bodyBytes)
				}
			}
		}
		if readerZone == zone.Open {
			if rec.SourceCaseID != "" && openHiddenCaseSet[rec.SourceCaseID] {
				rec.SourceCaseID = ""
			}
			if strings.HasPrefix(rec.ArtifactURI, "releases/") && rec.Content != "" && len(openHiddenCaseIDs) > 0 {
				for _, hiddenCID := range openHiddenCaseIDs {
					rec.Content = strings.ReplaceAll(rec.Content, hiddenCID, "—")
				}
			}
		}
		var declassSrc string
		if readerZone == zone.Secure && rec.DeclassifiedFromDeclass != "" {
			declassSrc = declassSourceByID[rec.DeclassifiedFromDeclass]
		}
		out = append(out, hubItem{
			ArtifactRecord:      rec,
			Tainted:             tainted[key],
			DeclassifiedFromURI: declassSrc,
		})
	}
	slices.SortStableFunc(out, func(a, b hubItem) int {
		if !a.PublishedAt.Equal(b.PublishedAt) {
			if a.PublishedAt.After(b.PublishedAt) {
				return -1
			}
			return 1
		}
		if a.Version != b.Version {
			return b.Version - a.Version
		}
		return strings.Compare(b.ArtifactURI, a.ArtifactURI)
	})
	resp := map[string]any{"zone": readerZone, "artifacts": out}
	if readerZone == zone.Secure {
		var secCases []string
		if cids, cErr := s.store.ListCases(r.Context()); cErr == nil {
			for _, cid := range cids {
				if cObj, lErr := s.svc.LoadCase(r.Context(), cid); lErr == nil && cObj.Zone == zone.Secure && cObj.State != caseflow.Closed && (workspaceID == "" || cObj.WorkspaceID == workspaceID) {
					secCases = append(secCases, cObj.ID)
				}
			}
			slices.Sort(secCases)
		}
		resp["cases"] = secCases
		resp["deployment_tier"] = s.svc.DeploymentTier()
	}
	writeETagJSON(w, r, resp)
}

func (s *Server) handleConnectors(w http.ResponseWriter, r *http.Request) {
	z, ok := s.authorizeZoneParam(w, r)
	if !ok {
		return
	}
	list, err := s.svc.ListConnectors(z)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	vaults := s.svc.ListVaults(z)
	safeVaults := make([]map[string]any, 0, len(vaults))
	for _, vc := range vaults {
		safeVaults = append(safeVaults, map[string]any{"name": vc.Name, "zone": vc.Zone})
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"zone":            z,
		"deployment_tier": s.svc.DeploymentTier(),
		"connectors":      list,
		"vaults":          safeVaults,
	})
}

func (s *Server) handleConnectorSync(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.PathValue("name"))
	if name == "" {
		writeJSONError(w, http.StatusBadRequest, "missing connector name")
		return
	}
	var req struct {
		Direction string `json:"direction"`
		IssueID   string `json:"issue_id,omitempty"`
		CaseID    string `json:"case_id,omitempty"`
	}
	if err := decodeOptionalJSONBody(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	dir := strings.ToLower(strings.TrimSpace(req.Direction))
	if dir == "" {
		dir = "pull"
	}
	switch dir {
	case "pull":
		sum, err := s.svc.PullExternalConnector(r.Context(), name)
		if err != nil {
			writeConnectorError(w, err)
			return
		}
		s.broadcastSSE(zone.Secure)
		if sum.Zone == zone.Open {
			s.broadcastSSE(zone.Open)
		}
		writeNoStoreJSON(w, http.StatusOK, sum)

	case "push":
		if err := s.svc.PushExternalGovernanceStatus(r.Context(), name, req.IssueID, req.CaseID); err != nil {
			writeConnectorError(w, err)
			return
		}
		writeNoStoreJSON(w, http.StatusOK, map[string]any{"pushed": true, "connector": name})

	default:
		writeJSONError(w, http.StatusBadRequest, "direction must be pull or push")
	}
}

// handleExternalWebhook authenticates inbound external tracker webhooks (GitHub Issues/PRs, Jira, Linear)
// strictly via constant-time HMAC-SHA256 (`X-Hub-Signature-256` / `X-Nerv-Signature-256`) before ingesting
// Thin Governance Envelopes into the connector's target security Zone.
func (s *Server) handleExternalWebhook(w http.ResponseWriter, r *http.Request) {
	if strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Nerv-Event")), "case.create") {
		s.handleExternalCaseWebhook(w, r)
		return
	}
	name := strings.TrimSpace(r.PathValue("name"))
	if name == "" {
		writeJSONError(w, http.StatusBadRequest, "missing connector name")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		writeJSONError(w, http.StatusRequestEntityTooLarge, "webhook payload exceeds 1MiB limit")
		return
	}
	headers := make(map[string]string, len(r.Header))
	for k, vals := range r.Header {
		if len(vals) > 0 {
			headers[k] = vals[0]
		}
	}
	sum, err := s.svc.HandleExternalWebhook(r.Context(), name, headers, body)
	if err != nil {
		writeConnectorError(w, err)
		return
	}
	s.broadcastSSE(zone.Secure)
	if sum.Zone == zone.Open {
		s.broadcastSSE(zone.Open)
	}
	writeNoStoreJSON(w, http.StatusOK, sum)
}

// handleExternalCaseWebhook authenticates inbound CI/automation case-creation webhooks
// strictly via constant-time HMAC-SHA256 (`X-Nerv-Signature-256` / `X-Hub-Signature-256`)
// against the connector's `webhook_secret_env`, enforces workspace/zone boundaries and
// idempotency_key deduplication, and optionally kicks off autonomous investigation.
func (s *Server) handleExternalCaseWebhook(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.PathValue("name"))
	if name == "" {
		writeJSONError(w, http.StatusBadRequest, "missing connector name")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		writeJSONError(w, http.StatusRequestEntityTooLarge, "webhook payload exceeds 1MiB limit")
		return
	}
	headers := make(map[string]string, len(r.Header))
	for k, vals := range r.Header {
		if len(vals) > 0 {
			headers[k] = vals[0]
		}
	}
	res, err := s.svc.HandleExternalCaseWebhook(r.Context(), name, headers, body)
	if err != nil {
		writeConnectorError(w, err)
		return
	}
	if res.Created {
		if res.AutoInvestigate && res.Case != nil {
			s.startAutoInvestigationIfIdle(res.Case.ID)
		}
		s.broadcastSSE(zone.Secure)
		if res.Case != nil && res.Case.Zone == zone.Open {
			s.broadcastSSE(zone.Open)
		}
		writeNoStoreJSON(w, http.StatusCreated, res)
		return
	}
	writeNoStoreJSON(w, http.StatusOK, res)
}

const maxWebJSONBodyBytes = 1 << 20 // 1 MiB

func decodeRequiredJSONBody(w http.ResponseWriter, r *http.Request, dst any) bool {
	if r.Body == nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON body")
		return false
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxWebJSONBodyBytes))
	if err != nil {
		writeJSONDecodeError(w, err)
		return false
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON body")
		return false
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON body")
		return false
	}
	return true
}

func decodeOptionalJSONBody(w http.ResponseWriter, r *http.Request, dst any) error {
	if r.Body == nil {
		return nil
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxWebJSONBodyBytes))
	if err != nil {
		return err
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return nil
	}
	return json.Unmarshal(raw, dst)
}

func writeJSONDecodeError(w http.ResponseWriter, err error) {
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		writeJSONError(w, http.StatusRequestEntityTooLarge, "JSON request body exceeds 1MiB limit")
		return
	}
	writeJSONError(w, http.StatusBadRequest, "invalid JSON body")
}

func writeConnectorError(w http.ResponseWriter, err error) {
	status := http.StatusBadRequest
	msg := "external connector request failed"
	switch {
	case errors.Is(err, port.ErrInvalidWebhookSignature):
		status = http.StatusUnauthorized
		msg = "invalid or expired webhook signature"
	case errors.Is(err, app.ErrWebhookReplayDetected):
		status = http.StatusConflict
		msg = "duplicate webhook delivery rejected"
	case errors.Is(err, app.ErrWebhookDeliveryInFlight):
		status = http.StatusConflict
		msg = "webhook delivery is already being processed"
	case errors.Is(err, app.ErrWebhookReplayStoreCorrupt):
		status = http.StatusInternalServerError
		msg = "webhook replay protection store unavailable"
	case errors.Is(err, app.ErrConnectorNotConfigured):
		status = http.StatusNotFound
		msg = "external connector is not configured"
	case errors.Is(err, zone.ErrZoneWriteDownDenied):
		status = http.StatusForbidden
		msg = "zone write-down denied"
	case errors.Is(err, app.ErrSecurePublicPushBlocked):
		status = http.StatusForbidden
		msg = "secure connector push to public external host is blocked"
	case errors.Is(err, app.ErrTierForbidsExternalConnect),
		errors.Is(err, app.ErrTierForbidsOpenZone),
		errors.Is(err, app.ErrCrossZoneIDCollision):
		status = http.StatusForbidden
		msg = "blocked by deployment_tier or zone isolation policy"
	case errors.Is(err, app.ErrWebhookWorkspaceForbidden):
		status = http.StatusForbidden
		msg = "connector is not bound to the requested workspace"
	case errors.Is(err, app.ErrWebhookZoneForbidden):
		status = http.StatusForbidden
		msg = "connector is not allowed to create cases in the requested zone"
	case errors.Is(err, app.ErrWebhookCaseInvalidPayload):
		status = http.StatusBadRequest
		msg = err.Error()
	}
	writeJSONError(w, status, msg)
}

func (s *Server) handleTelemetryUsage(w http.ResponseWriter, r *http.Request) {
	z, ok := s.authorizeZoneParam(w, r)
	if !ok {
		return
	}
	proj, err := s.svc.ComputeUsageProjection(r.Context(), z)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeETagJSON(w, r, proj)
}

func (s *Server) handleTelemetryOrgCoupling(w http.ResponseWriter, r *http.Request) {
	z, ok := s.authorizeZoneParam(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	wsID := strings.TrimSpace(q.Get("workspace_id"))
	if wsID == "" {
		wsID = strings.TrimSpace(q.Get("ws"))
	}
	var repoIDs []string
	for _, raw := range q["repo_id"] {
		for _, part := range strings.Split(raw, ",") {
			if clean := strings.TrimSpace(part); clean != "" {
				repoIDs = append(repoIDs, clean)
			}
		}
	}
	windowDays := 0
	if rawWin := strings.TrimSpace(q.Get("window_days")); rawWin != "" {
		n, err := parseNonNegInt(rawWin)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, "window_days must be a non-negative integer")
			return
		}
		windowDays = n
	}
	snap, err := s.svc.ComputeOrgCoupling(r.Context(), app.OrgCouplingQuery{
		Zone:        z,
		WorkspaceID: wsID,
		RepoIDs:     repoIDs,
		WindowDays:  windowDays,
	})
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeNoStoreJSON(w, http.StatusOK, snap)
}

func releaseHasActiveCITests(rel delivery.Release) bool {
	if !rel.State.CanDeploy() {
		return false
	}
	cleanSHA := strings.TrimSpace(rel.Deployment.CandidateSHA)
	for _, m := range rel.TestSchedule {
		if strings.TrimSpace(m.Script) != "" && m.Status == delivery.MilestoneRunning {
			return true
		}
		if m.Workflow == "" {
			continue
		}
		if m.Status == delivery.MilestoneRunning {
			return true
		}
		if m.StageID != "" && rel.StageBlockedByUpstream(m.StageID) {
			continue
		}
		if m.Status == delivery.MilestonePending {
			if d, ok := rel.TestDispatchFor(m.StageID, m.Workflow); ok && (d.State == "accepted" || d.State == "sending" || d.State == "observed") && strings.EqualFold(strings.TrimSpace(d.CandidateSHA), cleanSHA) {
				return true
			}
		}
		// Keep watching unblocked observe-mode workflows while pending or failed so manual
		// GitHub Actions re-runs (attempt 2+) are observed automatically without manual refresh.
		if m.Trigger == "observe" && cleanSHA != "" && (m.Status == delivery.MilestonePending || m.Status == delivery.MilestoneFailed) {
			if d, ok := rel.TestDispatchFor(m.StageID, m.Workflow); !ok || strings.EqualFold(strings.TrimSpace(d.CandidateSHA), cleanSHA) {
				return true
			}
		}
	}
	return false
}

func (s *Server) hasPromotableNonProdStage(rel delivery.Release) bool {
	if !rel.State.CanDeploy() || s.svc == nil {
		return false
	}
	stages := rel.TargetIDs
	if len(stages) == 0 && strings.TrimSpace(rel.ProjectID) != "" {
		stages = []string{strings.TrimSpace(rel.ProjectID)}
	}
	for _, stID := range stages {
		if rel.StageStates != nil && rel.StageStates[stID] == delivery.ReleaseReleased {
			continue
		}
		stageEnv := rel.Deployment.Environment
		if proj, ok := s.svc.GetProject(stID, rel.Zone); ok && proj.DefaultEnvironment != "" {
			stageEnv = proj.DefaultEnvironment
		}
		if stageEnv == delivery.EnvProduction {
			if strings.TrimSpace(rel.Deployment.CandidateSHA) == "" && len(rel.Deployment.Candidates) == 0 {
				continue
			}
		}
		if rel.StageBlockedByUpstream(stID) {
			continue
		}
		allOK := true
		for _, m := range rel.TestSchedule {
			if m.StageID != "" && m.StageID != stID {
				continue
			}
			if m.Status != delivery.MilestonePassed && m.Status != delivery.MilestoneWaived {
				allOK = false
				break
			}
		}
		if allOK {
			return true
		}
	}
	return false
}

// reconcileReleaseCIAndPromote projects fresh CI results onto rel, triggers non-prod
// auto-promotion if all stage milestones are now satisfied (unblocking downstream stages),
// and ensures the background CI watcher is running whenever active/re-runnable CI gates exist.
func (s *Server) reconcileReleaseCIAndPromote(ctx context.Context, rel *delivery.Release, ciRep *delivery.ReleaseCIReport, z zone.Zone) {
	if rel == nil || !rel.State.CanDeploy() {
		return
	}
	rel.ProjectCIMilestones(ciRep)
	if ciRep != nil && ciRep.Error == "" && s.hasPromotableNonProdStage(*rel) {
		prevDecID := rel.Deployment.DeployDecisionID
		if promotedRel, promoted, pErr := s.svc.AutoPromoteNonProdStages(ctx, rel.ReleaseID, ciRep); pErr == nil && (len(promoted) > 0 || promotedRel.Deployment.DeployDecisionID != prevDecID) {
			*rel = promotedRel
			rel.ProjectCIMilestones(ciRep)
			s.updateReleaseExternalCIReport(rel.ReleaseID, ciRep)
			s.notifyReleaseCI(z)
		}
	}
	if releaseHasActiveCITests(*rel) {
		s.watchReleaseTests(rel.ReleaseID)
	}
}

func releaseCIMilestoneSignature(rel delivery.Release) string {
	var b strings.Builder
	for _, m := range rel.TestSchedule {
		if m.Workflow == "" && strings.TrimSpace(m.Script) == "" {
			continue
		}
		b.WriteString(m.MilestoneID)
		b.WriteByte(':')
		b.WriteString(string(m.Status))
		b.WriteByte(':')
		b.WriteString(m.ArtifactURI)
		b.WriteByte(';')
	}
	return b.String()
}

// watchReleaseTests polls GitHub/GitLab CI status in the background while a
// release has dispatched or running CI milestones, pushing SSE updates whenever
// any milestone transitions (e.g. pending -> running -> passed/failed).
func (s *Server) watchReleaseTests(releaseID string) {
	releaseID = strings.TrimSpace(releaseID)
	if releaseID == "" || s.svc == nil || s.bgCtx == nil || s.bgCtx.Err() != nil {
		return
	}
	s.ciWatchMu.Lock()
	if s.ciWatching == nil {
		s.ciWatching = make(map[string]bool)
	}
	if s.ciWatching[releaseID] {
		s.ciWatchMu.Unlock()
		return
	}
	s.ciWatching[releaseID] = true
	s.ciWatchMu.Unlock()

	s.bgWG.Add(1)
	go func() {
		defer s.bgWG.Done()
		defer func() {
			s.ciWatchMu.Lock()
			delete(s.ciWatching, releaseID)
			s.ciWatchMu.Unlock()
		}()

		const initialDelay = 5 * time.Second
		const pollInterval = 30 * time.Second
		const maxWatch = 30 * time.Minute
		deadline := time.Now().Add(maxWatch)
		timer := time.NewTimer(initialDelay)
		defer timer.Stop()

		lastSig := ""
		for {
			select {
			case <-s.bgCtx.Done():
				return
			case <-timer.C:
			}
			if time.Now().After(deadline) {
				return
			}
			pollCtx, cancel := context.WithTimeout(s.bgCtx, 20*time.Second)
			reconciledRel, reconciledCount, _ := s.svc.ReconcileReleaseScriptReceipts(pollCtx, releaseID)
			rels, err := s.svc.ListReleases(pollCtx, zone.Secure)
			if err != nil {
				cancel()
				timer.Reset(pollInterval)
				continue
			}
			rel, ok := rels[releaseID]
			if !ok || s.svc.GetReleaseArchive(rel.ReleaseID, zone.Secure, rel.Zone).Archived {
				cancel()
				return
			}
			if reconciledCount > 0 && reconciledRel.ReleaseID != "" {
				rel = reconciledRel
				s.notifyReleaseCI(zone.Secure)
				if rel.Zone == zone.Open {
					s.notifyReleaseCI(zone.Open)
				}
			}
			if !rel.State.CanDeploy() {
				cancel()
				return
			}
			rep, ciErr := s.svc.InspectCommitCI(pollCtx, rel, rel.Deployment.CandidateSHA, rel.Zone)
			cancel()
			if ciErr != nil || rep == nil {
				if reconciledCount > 0 {
					lastSig = releaseCIMilestoneSignature(rel)
				}
				if !releaseHasActiveCITests(rel) {
					return
				}
				timer.Reset(pollInterval)
				continue
			}
			rel.ProjectCIMilestones(rep)
			promoteCtx, promoteCancel := context.WithTimeout(s.bgCtx, 20*time.Second)
			prevDecID := rel.Deployment.DeployDecisionID
			promotedRel, promoted, pErr := s.svc.AutoPromoteNonProdStages(promoteCtx, rel.ReleaseID, rep)
			promoteCancel()
			if pErr == nil && (len(promoted) > 0 || promotedRel.Deployment.DeployDecisionID != prevDecID) {
				rel = promotedRel
				rel.ProjectCIMilestones(rep)
				lastSig = releaseCIMilestoneSignature(rel)
				s.updateReleaseExternalCIReport(rel.ReleaseID, rep)
				s.notifyReleaseCI(zone.Secure)
				if rel.Zone == zone.Open {
					s.notifyReleaseCI(zone.Open)
				}
			} else {
				sig := releaseCIMilestoneSignature(rel)
				if sig != lastSig {
					lastSig = sig
					s.updateReleaseExternalCIReport(rel.ReleaseID, rep)
					s.notifyReleaseCI(zone.Secure)
					if rel.Zone == zone.Open {
						s.notifyReleaseCI(zone.Open)
					}
				}
			}
			if !releaseHasActiveCITests(rel) {
				return
			}
			timer.Reset(pollInterval)
		}
	}()
}

// pactFromLedgerEvent decodes a pact.drafted / pact.revised payload. A Pact without tasks keeps the previous one.
func pactFromLedgerEvent(ev ledger.Event) (string, *pact.Pact) {
	var pw struct {
		PactID string     `json:"pact_id"`
		Pact   *pact.Pact `json:"pact"`
	}
	if json.Unmarshal(ev.Data, &pw) != nil {
		return "", nil
	}
	pid := pw.PactID
	if pw.Pact == nil || len(pw.Pact.Tasks) == 0 {
		return pid, nil
	}
	if pw.Pact.PactID != "" {
		pid = pw.Pact.PactID
	}
	return pid, pw.Pact
}

// openVisibleTaskIDs is the single task-visibility rule for open viewers, shared by GET /api/cases and /api/stream:
// a task is visible only if projectPactForZone keeps it in the open projection of the latest Pact.
func openVisibleTaskIDs(raw *pact.Pact) map[string]bool {
	out := map[string]bool{}
	if proj := projectPactForZone(raw, zone.Open); proj != nil {
		for _, t := range proj.Tasks {
			out[t.TaskID] = true
		}
	}
	return out
}

// projectPactForZone is the single zone-projection chokepoint whenever a persisted Pact is read for web views:
// in open zone it strips all secure tasks, non-open decisions, blast_radius, and cross-zone task dependencies.
func projectPactForZone(p *pact.Pact, z zone.Zone) *pact.Pact {
	if p == nil {
		return nil
	}
	if z == zone.Secure {
		cp := *p
		return &cp
	}
	out := pact.Pact{
		SchemaVersion: p.SchemaVersion,
		PactID:        p.PactID,
		Revision:      p.Revision,
		CaseID:        p.CaseID,
		Zone:          zone.Open,
	}
	visibleIDs := make(map[string]bool)
	for _, dn := range p.Decisions {
		if dn.ZoneVisibility == zone.Open {
			out.Decisions = append(out.Decisions, dn)
			visibleIDs["decision:"+dn.DecisionID] = true
		}
	}
	for _, t := range p.Tasks {
		if t.Zone == zone.Open {
			visibleIDs[t.TaskID] = true
			visibleIDs["task:"+t.TaskID] = true
		}
	}
	for _, t := range p.Tasks {
		if t.Zone != zone.Open {
			continue
		}
		tCopy := t
		tCopy.DependsOn = nil
		for _, dep := range t.DependsOn {
			if visibleIDs[dep] {
				tCopy.DependsOn = append(tCopy.DependsOn, dep)
			}
		}
		out.Tasks = append(out.Tasks, tCopy)
	}
	return &out
}

// NotifyZone signals a change to the shared WebSocket feed for z.
func (s *Server) NotifyZone(z zone.Zone) {
	s.broadcastSSE(z)
}

func (s *Server) broadcastSSE(z zone.Zone) {
	s.wakeFeed(z, false)
}

func (s *Server) rewriteIndexHTML(raw []byte) []byte {
	if s.basePath == "" {
		return raw
	}
	html := string(raw)
	html = strings.Replace(html, "<html ", `<html data-nerv-base="`+s.basePath+`" `, 1)
	html = strings.ReplaceAll(html, `href="/`, `href="`+s.basePath+`/`)
	html = strings.ReplaceAll(html, `src="/`, `src="`+s.basePath+`/`)
	return []byte(html)
}

func (s *Server) serveIndexBytes(w http.ResponseWriter, raw []byte) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(s.rewriteIndexHTML(raw))
}

func (s *Server) handleAssetsOrCleanURL(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		writeJSONError(w, http.StatusNotFound, "unknown API endpoint")
		return
	}
	setAssetCacheHeaders(w, r.URL.Path)

	if s.staticRoot != "" {
		cleanRel := filepath.Clean(strings.TrimPrefix(r.URL.Path, "/"))
		if cleanRel == "." || cleanRel == "" {
			cleanRel = "index.html"
		}
		if !strings.Contains(cleanRel, "..") {
			if realFile, ok := resolveSafeStaticFile(s.staticRoot, cleanRel); ok {
				if cleanRel == "index.html" && s.basePath != "" {
					if raw, err := os.ReadFile(realFile); err == nil {
						s.serveIndexBytes(w, raw)
						return
					}
				}
				http.ServeFile(w, r, realFile)
				return
			}
		}
	} else if s.staticFS != nil {
		cleanSlash := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if cleanSlash == "" || cleanSlash == "." {
			cleanSlash = "index.html"
		}
		if fs.ValidPath(cleanSlash) {
			if cleanSlash == "index.html" && s.basePath != "" {
				if raw, err := fs.ReadFile(s.staticFS, "index.html"); err == nil {
					s.serveIndexBytes(w, raw)
					return
				}
			}
			if serveEmbeddedStaticFile(w, r, s.staticFS, cleanSlash) {
				return
			}
		}
	}

	// Clean URL fallback ONLY when Accept includes text/html and NOT application/json (WEB_UI.md §5.3).
	accept := r.Header.Get("Accept")
	isHTMLNav := r.URL.Path == "/" || r.URL.Path == "/index.html" ||
		(strings.Contains(accept, "text/html") && !strings.Contains(accept, "application/json"))
	if !isHTMLNav {
		http.NotFound(w, r)
		return
	}

	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if s.staticRoot != "" {
		if realIdx, ok := resolveSafeStaticFile(s.staticRoot, "index.html"); ok {
			if s.basePath != "" {
				if raw, err := os.ReadFile(realIdx); err == nil {
					s.serveIndexBytes(w, raw)
					return
				}
			}
			http.ServeFile(w, r, realIdx)
			return
		}
	} else if s.staticFS != nil {
		if s.basePath != "" {
			if raw, err := fs.ReadFile(s.staticFS, "index.html"); err == nil {
				s.serveIndexBytes(w, raw)
				return
			}
		}
		if serveEmbeddedStaticFile(w, r, s.staticFS, "index.html") {
			return
		}
	}
	s.serveIndexBytes(w, []byte(defaultShellHTML))
}

func serveEmbeddedStaticFile(w http.ResponseWriter, r *http.Request, fsys fs.FS, relPath string) bool {
	info, err := fs.Stat(fsys, relPath)
	if err != nil || info.IsDir() {
		return false
	}
	data, err := fs.ReadFile(fsys, relPath)
	if err != nil {
		return false
	}
	ext := strings.ToLower(path.Ext(relPath))
	switch ext {
	case ".html":
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
	case ".js", ".mjs":
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	case ".css":
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
	case ".json":
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
	case ".svg":
		w.Header().Set("Content-Type", "image/svg+xml")
	case ".woff2":
		w.Header().Set("Content-Type", "font/woff2")
	default:
		if ct := mime.TypeByExtension(ext); ct != "" {
			w.Header().Set("Content-Type", ct)
		}
	}
	http.ServeContent(w, r, path.Base(relPath), info.ModTime(), strings.NewReader(string(data)))
	return true
}

// resolveSafeStaticFile resolves symlinks on BOTH staticRoot and relPath and rejects any symlink or
// path that escapes outside realStaticRoot!
func resolveSafeStaticFile(staticRoot, relPath string) (string, bool) {
	realRoot, err := filepath.EvalSymlinks(staticRoot)
	if err != nil {
		return "", false
	}
	realRoot = filepath.Clean(realRoot)
	candidate := filepath.Join(realRoot, relPath)
	lstat, err := os.Lstat(candidate)
	if err != nil || lstat.IsDir() || lstat.Mode()&os.ModeSymlink != 0 {
		return "", false
	}
	realCand, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return "", false
	}
	realCand = filepath.Clean(realCand)
	if !strings.HasPrefix(realCand, realRoot+string(filepath.Separator)) {
		return "", false
	}
	return realCand, true
}

func setAssetCacheHeaders(w http.ResponseWriter, urlPath string) {
	switch {
	case strings.HasSuffix(urlPath, ".cache.js") || strings.HasPrefix(urlPath, "/vendor/") || strings.HasPrefix(urlPath, "/fonts/"):
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	default:
		w.Header().Set("Cache-Control", "no-store")
	}
}

func (s *Server) extractRequestCredential(r *http.Request) string {
	cand := strings.TrimSpace(r.Header.Get("X-Nerv-Token"))
	if cand == "" {
		if bearer, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
			cand = strings.TrimSpace(bearer)
		}
	}
	if cand == "" {
		if c, err := r.Cookie(sessionCookieName); err == nil {
			cand = strings.TrimSpace(c.Value)
		}
	}
	return cand
}

// webActorID builds a non-secret audit actor identifier (`web:tok_<sha256[:8]>`) so ledger records
// distinguish which session token performed a web mutation without exposing the raw token.
func (s *Server) webActorID(r *http.Request) string {
	if session := requestSession(r); session != nil {
		return session.grant.actor()
	}
	cred := s.extractRequestCredential(r)
	if cred == "" {
		return "web"
	}
	sum := sha256.Sum256([]byte(cred))
	return "web:tok_" + hex.EncodeToString(sum[:])[:8]
}

func (s *Server) authenticate(r *http.Request) authPrivilege {
	if session := requestSession(r); session != nil {
		if session.grant.Role == "admin" {
			return privSecureManager
		}
		if session.grant.Scope == zone.Secure {
			return privSecureViewer
		}
		return privOpenOnly
	}
	cand := s.extractRequestCredential(r)
	if cand == "" {
		return privUnauthenticated
	}
	if len(cand) == len(s.secureToken) && subtle.ConstantTimeCompare([]byte(cand), []byte(s.secureToken)) == 1 {
		return privSecureManager
	}
	if len(cand) == len(s.openToken) && subtle.ConstantTimeCompare([]byte(cand), []byte(s.openToken)) == 1 {
		return privOpenOnly
	}
	return privUnauthenticated
}

func (s *Server) authorizeZoneParam(w http.ResponseWriter, r *http.Request) (zone.Zone, bool) {
	priv := s.authenticate(r)
	raw := strings.TrimSpace(r.URL.Query().Get("zone"))
	if raw == "" {
		if priv == privOpenOnly {
			return zone.Open, true
		}
		return zone.Secure, true
	}
	z := zone.Zone(raw)
	if !z.Valid() {
		writeJSONError(w, http.StatusBadRequest, "invalid zone parameter")
		return "", false
	}
	if priv == privOpenOnly && z != zone.Open {
		writeJSONError(w, http.StatusForbidden, "open-scoped token cannot read secure zone")
		return "", false
	}
	return z, true
}

func (s *Server) isAllowedHost(hostHeader string) bool {
	h := normalizeHostOnly(hostHeader)
	return h != "" && s.allowedHosts[h]
}

func normalizeHostOnly(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if h, _, err := net.SplitHostPort(trimmed); err == nil {
		return strings.ToLower(strings.Trim(h, "[]"))
	}
	return strings.ToLower(strings.Trim(trimmed, "[]"))
}

func (s *Server) matchesOriginHost(r *http.Request, u *url.URL) bool {
	if u == nil || u.Host == "" {
		return false
	}
	if strings.EqualFold(u.Host, r.Host) {
		return true
	}
	// Support loopback HTTPS terminators (e.g. Tailscale Serve) that rewrite r.Host to 127.0.0.1:<port>
	// while forwarding the browser's `Origin: https://<allowed-host>` header, strictly when the operator
	// explicitly allowlisted `<allowed-host>` via Config.AllowedHosts (`-allow-hosts`).
	if u.Scheme == "https" && s.explicitAllowedHosts[normalizeHostOnly(u.Host)] {
		return true
	}
	return false
}

func (s *Server) checkOrigin(r *http.Request) bool {
	if sfs := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site"))); sfs != "" && sfs != "same-origin" && sfs != "none" {
		return false
	}
	orig := strings.TrimSpace(r.Header.Get("Origin"))
	hasExplicitHeaderAuth := strings.TrimSpace(r.Header.Get("X-Nerv-Token")) != "" ||
		strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ")
	if orig == "" {
		// Cookie-authenticated browser mutations MUST supply a matching Origin header (CSRF guard)!
		return hasExplicitHeaderAuth
	}
	u, err := url.Parse(orig)
	if err != nil || u.Host == "" {
		return false
	}
	return s.matchesOriginHost(r, u)
}

func isMutatingMethod(m string) bool {
	return m == http.MethodPost || m == http.MethodPut || m == http.MethodDelete || m == http.MethodPatch
}

func randomHexToken() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}

func writeNoStoreJSON(w http.ResponseWriter, code int, body any) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(body)
}

// writeETagJSON serializes body as JSON, computes a content-hash ETag, and
// responds with 304 Not Modified when the request's If-None-Match matches.
func writeETagJSON(w http.ResponseWriter, r *http.Request, body any) {
	raw, err := json.Marshal(body)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	sum := sha256.Sum256(raw)
	etag := `W/"` + hex.EncodeToString(sum[:16]) + `"`
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("ETag", etag)
	if r != nil && etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
	_, _ = w.Write([]byte{'\n'})
}

func etagMatches(ifNoneMatch, etag string) bool {
	ifNoneMatch = strings.TrimSpace(ifNoneMatch)
	if ifNoneMatch == "" || etag == "" {
		return false
	}
	if ifNoneMatch == "*" {
		return true
	}
	norm := func(s string) string {
		s = strings.TrimSpace(s)
		if strings.HasPrefix(s, "W/") || strings.HasPrefix(s, "w/") {
			s = strings.TrimSpace(s[2:])
		}
		return s
	}
	target := norm(etag)
	for _, part := range strings.Split(ifNoneMatch, ",") {
		if norm(part) == target {
			return true
		}
	}
	return false
}

func writeJSONError(w http.ResponseWriter, code int, msg string) {
	writeNoStoreJSON(w, code, map[string]any{"error": msg})
}

const defaultShellHTML = `<!doctype html>
<html lang="ko" color-theme="dark">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>NERV Operations Console</title>
</head>
<body>
  <div id="nerv-shell-root" data-nerv-console="m3"></div>
</body>
</html>
`
