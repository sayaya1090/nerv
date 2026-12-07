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
	"log"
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
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/adapter/delegate"
	"github.com/sayaya1090/nerv/internal/adapter/engine"
	"github.com/sayaya1090/nerv/internal/adapter/nodecatalog"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/dossier"
	"github.com/sayaya1090/nerv/internal/core/forecast"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/telemetry"
	"github.com/sayaya1090/nerv/internal/core/workspace"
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
type Server struct {
	oidcFile             string
	envOIDC              bool
	users                *nodeUsers
	nodeCatalog          *nodecatalog.Catalog
	svc                  *app.Service
	store                port.LedgerStore
	secureToken          string
	openToken            string
	allowedHosts         map[string]bool
	explicitAllowedHosts map[string]bool
	basePath             string
	proxyRoutes          []subpathProxyRoute
	hostRoutes           map[string]*httputil.ReverseProxy
	staticRoot           string
	staticFS             fs.FS
	configPath           string
	allowLoopback        bool
	settingsMu           sync.Mutex
	maxSSEClients        int32
	activeSSE            atomic.Int32

	resolveMu   sync.Mutex
	caseExecMu  sync.Mutex
	caseRunning map[string]caseExecutionKind
	seatRunning map[string]string
	seatQueues  map[string][]*queuedCaseSolve
	caseQueued  map[string]string
	bgCtx       context.Context
	bgCancel    context.CancelFunc
	bgWG        sync.WaitGroup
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
	}
	s.registerRoutes()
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
	if s.bgCancel != nil {
		s.bgCancel()
	}
	clear(s.seatQueues)
	clear(s.caseQueued)
	s.caseExecMu.Unlock()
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
		writeNoStoreJSON(w, 200, map[string]bool{"oidc": s.users.externalIssuer() != "", "local": s.users != nil})
	})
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
	s.mux.HandleFunc("GET /api/menus", s.handleMenus)
	s.mux.HandleFunc("GET /api/inbox", s.handleInbox)
	s.mux.HandleFunc("POST /api/decisions/ask", s.handleAskDecision)
	s.mux.HandleFunc("POST /api/decisions/evidence", s.handleInspectDecisionEvidence)
	s.mux.HandleFunc("POST /api/decisions/resolve", s.handleResolveDecision)
	s.mux.HandleFunc("GET /api/cases", s.handleCases)
	s.mux.HandleFunc("POST /api/cases", s.handleCreateCase)
	s.mux.HandleFunc("POST /api/cases/archive-completed", s.handleArchiveCompletedCases)
	s.mux.HandleFunc("POST /api/cases/{caseID}/archive", s.handleArchiveCase)
	s.mux.HandleFunc("POST /api/cases/{caseID}/protected-paths/request", s.handleRequestProtectedPaths)
	s.mux.HandleFunc("POST /api/cases/{caseID}/solve", s.handleSolveCase)
	s.mux.HandleFunc("POST /api/cases/{caseID}/steps", s.handleUpdateCaseSteps)
	s.mux.HandleFunc("POST /api/cases/{caseID}/plan-steps", s.handlePlanCaseSteps)
	s.mux.HandleFunc("POST /api/cases/{caseID}/investigate", s.handleInvestigateCase)
	s.mux.HandleFunc("POST /api/cases/{caseID}/pact/submit", s.handleSubmitCasePact)
	s.mux.HandleFunc("POST /api/cases/{caseID}/pact/ratify", s.handleRatifyCasePact)
	s.mux.HandleFunc("POST /api/cases/{caseID}/run", s.handleRunCase)
	s.mux.HandleFunc("POST /api/cases/{caseID}/steer", s.handleSteerCase)
	s.mux.HandleFunc("POST /api/cases/{caseID}/docs", s.handleAttachCaseDoc)
	s.mux.HandleFunc("POST /api/cases/{caseID}/retro", s.handleExportCaseRetro)
	s.mux.HandleFunc("POST /api/issues/triage", s.handleTriageIssues)
	s.mux.HandleFunc("POST /api/issues/propose", s.handleProposeIssues)
	s.mux.HandleFunc("POST /api/issues/{issueID}/close", s.handleCloseIssue)
	s.mux.HandleFunc("GET /api/secure/hub", s.handleSecureHub)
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
	s.mux.HandleFunc("GET /api/telemetry/usage", s.handleTelemetryUsage)
	s.mux.HandleFunc("GET /api/agents", s.handleAgents)
	s.mux.HandleFunc("POST /api/scheduler/run", s.handleSchedulerRun)
	s.mux.HandleFunc("GET /api/settings/oidc", s.oidcSettings)
	s.mux.HandleFunc("PUT /api/settings/oidc", s.oidcSettings)
	s.mux.HandleFunc("GET /api/settings", s.handleGetSettings)
	s.mux.HandleFunc("POST /api/settings", s.handleSaveSettings)
	s.mux.HandleFunc("GET /api/doctor", s.handleDoctor)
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
			if (z == zone.Secure || rel.Zone == zone.Open) && rel.State.CanDeploy() {
				activeReleases++
			}
		}
	}
	menus = append(menus,
		MenuEntry{ID: "cases", Title: "케이스", Path: "/cases", Badge: visibleCases},
		MenuEntry{ID: "releases", Title: "릴리즈 및 배포", Path: "/releases", Badge: activeReleases},
		MenuEntry{ID: "hub", Title: "산출물 저장소", Path: "/hub"},
		MenuEntry{ID: "seats", Title: "담당 에이전트", Path: "/seats"},
		MenuEntry{ID: "agents", Title: "런타임 상태", Path: "/agents"},
		MenuEntry{ID: "cost", Title: "비용 및 승인 품질", Path: "/cost"},
	)
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"zone":            z,
		"can_switch_zone": s.authenticate(r) != privOpenOnly,
		"can_operate":     canOperate(r) || s.authenticate(r) == privSecureManager,
		"user_management": s.authenticate(r) == privSecureManager,
		"node_admin":      s.authenticate(r) == privSecureManager,
		"workspaces":      s.svc.Workspaces(),
		"external_login":  s.users.externalIssuer() != "",
		"can_manage":      s.authenticate(r) == privSecureManager,
		"menus":           menus,
	})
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
		writeNoStoreJSON(w, 200, map[string]any{"remote_requests": remote})
		return
	}
	items, err := s.reviewInbox(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	seats, _ := s.svc.ListSeats(r.Context(), zone.Secure)
	writeNoStoreJSON(w, http.StatusOK, s.buildInboxPayload(r, zone.Secure, items, items, nil, seats, nil))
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
) map[string]any {
	ctx := r.Context()
	remote := s.managedHandoffs(r, z)
	allIssues, _ := s.svc.ListIssues(ctx, z)
	allRels, _ := s.svc.ListReleases(ctx, z)
	origins := s.svc.ConnectorProviderOrigins(z)
	inquiriesByDec := make(map[string][]app.DecisionInquiry)
	assigneesByDec := make(map[string][]string)
	caseLinksByCase := make(map[string][]delivery.ExternalLink)
	caseSessionsByCase := make(map[string]string)
	caseSeats := make(map[string]string)
	caseGoals := make(map[string]string)
	ciByDec := make(map[string]*delivery.ReleaseCIReport)
	gitopsByDec := make(map[string]*delivery.ReleaseGitOpsReport)
	canaryByDec := make(map[string]*delivery.ReleaseCanaryReport)
	docRefsByDec := make(map[string][]delivery.DocReference)
	eventsByCase := make(map[string][]ledger.Event)
	inquiriesByCase := make(map[string][]app.DecisionInquiry)
	docsByCase := make(map[string][]delivery.DocReference)
	for _, it := range fullCards {
		evs, loaded := eventsByCase[it.CaseID]
		if !loaded {
			evs, _ = s.store.ReadCase(ctx, it.CaseID, 0)
			eventsByCase[it.CaseID] = evs
			inquiriesByCase[it.CaseID] = app.ExtractDecisionInquiries(evs)
			docsByCase[it.CaseID], _ = s.svc.ListCaseDocReferences(ctx, it.CaseID, z, true)
			if cObj, lErr := s.svc.LoadCase(ctx, it.CaseID); lErr == nil && cObj != nil {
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
		assigneesByDec[it.DecisionID] = app.ResolveDecisionAssignees(it, seats, evs)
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
		if it.Kind == caseflow.KindDeployApprove && strings.TrimSpace(it.RefID) != "" {
			if rel, ok := allRels[strings.TrimSpace(it.RefID)]; ok {
				candSHA := strings.TrimSpace(it.TargetSHA256)
				if candSHA == "" {
					candSHA = strings.TrimSpace(rel.Deployment.CandidateSHA)
				}
				if ciRep, ciErr := s.svc.InspectCommitCI(ctx, rel, candSHA, z); ciErr == nil && ciRep != nil {
					ciByDec[it.DecisionID] = ciRep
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
	payload := map[string]any{
		"snapshot_token":      webInboxSnapshot(snapshotSource),
		"remote_requests":     remote,
		"items":               visibleItems,
		"inquiries":           inquiriesByDec,
		"assignees":           assigneesByDec,
		"seat_runtime_states": s.seatRuntimeStatesForRequest(r, z, seats, s.svc.ListActiveRuns(z)),
		"case_sessions":       caseSessionsByCase,
		"case_seats":          caseSeats,
		"case_goals":          caseGoals,
		"case_links":          caseLinksByCase,
		"ci_reports":          ciByDec,
		"gitops_reports":      gitopsByDec,
		"canary_reports":      canaryByDec,
		"doc_refs":            docRefsByDec,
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
		c, err := s.svc.LoadCase(r.Context(), req.CaseID)
		if err != nil || c == nil || !s.workspaceDecisionAllowed(r, c.Decisions[req.DecisionID]) {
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
		CaseID         string `json:"case_id"`
		DecisionID     string `json:"decision_id"`
		Option         string `json:"option"`
		SnapshotToken  string `json:"snapshot_token"`
		EvidenceToken  string `json:"evidence_token,omitempty"`
		Answer         string `json:"answer,omitempty"`
		SeatID         string `json:"seat_id,omitempty"`
		SessionID      string `json:"session_id,omitempty"`
		Directive      string `json:"directive,omitempty"`
		EvidenceViewed *bool  `json:"evidence_viewed,omitempty"`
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
		if currentInbox[i].DecisionID == req.DecisionID && currentInbox[i].CaseID == req.CaseID {
			card = &currentInbox[i]
			break
		}
	}
	if card == nil || (card.Resolved && req.Option != card.SelectedOption) {
		writeJSONError(w, http.StatusConflict, "decision is no longer in the inbox")
		return
	}
	if r.Header.Get("X-Nerv-Workspace") != "" && (!s.workspaceDecisionAllowed(r, *card) || req.Directive != "" || req.SeatID != "" || req.SessionID != "" || !slices.ContainsFunc(card.Options, func(o caseflow.DecisionOption) bool { return o.OptionID == req.Option })) {
		writeJSONError(w, 403, "decision unavailable")
		return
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
		err = s.svc.ResolveDecisionVerified(r.Context(), req.CaseID, req.DecisionID, req.Option, req.EvidenceToken, s.webActorID(r))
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
	s.broadcastSSE(zone.Secure)
	s.broadcastSSE(zone.Open)
	resp := map[string]any{"resolved": true, "published": publish, "decision_id": req.DecisionID}
	if publish {
		resp["published_uri"] = card.Declassify.TargetPublicURI
	}
	shouldDispatch := req.Option == "custom_directive" ||
		(card.Kind == caseflow.KindCasePropose && req.Option == "admit_case") ||
		(card.Kind == caseflow.KindRetriesExhausted && req.Option == "retry_autonomous") ||
		(card.Kind == caseflow.KindBudgetTripped && card.RefID == "autonomous_time" && req.Option == "extend_15m") ||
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

func (s *Server) handleCases(w http.ResponseWriter, r *http.Request) {
	s.serveCases(w, r, nil, "")
}

func (s *Server) serveCases(w http.ResponseWriter, r *http.Request, wsScope *workspace.Workspace, wsRole string) {
	z, ok := s.authorizeZoneParam(w, r)
	if !ok {
		return
	}
	ids, err := s.store.ListCases(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	type taskGateSummary struct {
		TaskID            string `json:"task_id"`
		Passed            bool   `json:"passed"`
		ProducerDelegate  string `json:"producer_delegate,omitempty"`
		VerifierDelegate  string `json:"verifier_delegate,omitempty"`
		SameModelVerified bool   `json:"same_model_verified,omitempty"`
	}
	type caseDAGNode struct {
		ID        string    `json:"id"`
		Kind      string    `json:"kind"` // "decision" | "task"
		Label     string    `json:"label"`
		Sub       string    `json:"sub,omitempty"`
		Zone      zone.Zone `json:"zone,omitempty"`
		Status    string    `json:"status"` // "blocked" | "pending" | "running" | "passed" | "failed"
		DependsOn []string  `json:"depends_on,omitempty"`
	}
	type caseView struct {
		*caseflow.Case
		PactID           string                         `json:"pact_id,omitempty"`
		PactRatified     bool                           `json:"pact_ratified,omitempty"`
		CanRatifyPact    bool                           `json:"can_ratify_pact,omitempty"`
		RatifyDecisionID string                         `json:"ratify_decision_id,omitempty"`
		MaxRetries       int                            `json:"max_retries"`
		Forecast         forecast.View                  `json:"forecast"`
		GateTasks        []taskGateSummary              `json:"gate_tasks,omitempty"`
		DAGNodes         []caseDAGNode                  `json:"dag_nodes,omitempty"`
		ExternalLinks    []delivery.ExternalLink        `json:"external_links,omitempty"`
		DocRefs          []delivery.DocReference        `json:"doc_refs,omitempty"`
		PublishedDocs    []delivery.PublishedDocReceipt `json:"published_docs,omitempty"`
		SteeringNotes    []app.CaseSteeringEntry        `json:"steering_notes,omitempty"`
		ActiveRuns       []app.ActiveRunInfo            `json:"active_runs,omitempty"`
		RecentOutputs    []app.CaseAgentOutputEntry     `json:"recent_outputs,omitempty"`
		PeerWork         []app.PeerWork                 `json:"peer_work,omitempty"`
		Steps            []app.CaseStep                 `json:"steps,omitempty"`
		SubmittedResults []app.AssignmentResult         `json:"submitted_results,omitempty"`
		RemovedSteps     []app.CaseStep                 `json:"removed_steps,omitempty"`
		CanArchive            bool                           `json:"can_archive"`
		Archived              bool                           `json:"archived,omitempty"`
		ArchivedAt            string                         `json:"archived_at,omitempty"`
		ProtectedPathsAllowed bool                           `json:"protected_paths_allowed,omitempty"`
		ProtectedPathsPending bool                           `json:"protected_paths_pending,omitempty"`
		Queued           bool                           `json:"queued,omitempty"`
		QueuePosition    int                            `json:"queue_position,omitempty"`
		CanExportRetro   bool                           `json:"can_export_retro,omitempty"`
		CanPublishWiki   bool                           `json:"can_publish_wiki,omitempty"`
	}
	type preloadedCase struct {
		c   *caseflow.Case
		evs []ledger.Event
	}
	preloaded := make([]preloadedCase, 0, len(ids))
	openCaseIDs := make(map[string]bool)
	for _, id := range ids {
		c, evs, lErr := s.svc.LoadCaseWithEvents(r.Context(), id)
		if lErr != nil || c == nil {
			continue
		}
		if c.Zone == zone.Open {
			openCaseIDs[c.ID] = true
		}
		if c.IsDismissedProposal() {
			continue
		}
		if z == zone.Open && c.Zone != zone.Open {
			continue
		}
		if wsScope != nil && c.WorkspaceID != wsScope.ID {
			continue
		}
		preloaded = append(preloaded, preloadedCase{c: c, evs: evs})
	}

	activeRunsAll := s.svc.ListActiveRunsWithOpenCases(z, openCaseIDs)
	if wsScope != nil {
		private := userDockSessionID(r, wsScope.ID)
		activeRunsAll = slices.DeleteFunc(activeRunsAll, func(run app.ActiveRunInfo) bool {
			return !slices.Contains(wsScope.Seats, run.SeatID) || !workspaceRunVisible(wsScope.ID, private, run.WorkspaceID, run.SessionID, run.SeatID, run.CaseID)
		})
	}
	activeRunsByCase := make(map[string][]app.ActiveRunInfo)
	for _, ar := range activeRunsAll {
		activeRunsByCase[ar.CaseID] = append(activeRunsByCase[ar.CaseID], ar)
	}
	queuedPositions := s.queuedCasePositions()
	zoneIssues, _ := s.svc.ListIssuesWithOpenCases(r.Context(), z, openCaseIDs)
	origins := s.svc.ConnectorProviderOrigins(z)
	zoneVaults := s.svc.ListVaults(z)
	var zoneConns []app.ConnectorInfo
	if wsScope != nil {
		zoneConns = s.svc.WorkspaceConnectors(*wsScope, z)
	} else {
		zoneConns, _ = s.svc.ListConnectors(z)
	}
	hasVaultByZone := make(map[zone.Zone]bool, len(zoneVaults))
	for _, vc := range zoneVaults {
		hasVaultByZone[vc.Zone] = true
	}
	hasConfluenceForZone := func(srcZone zone.Zone) bool {
		for _, cs := range zoneConns {
			if cs.Provider == "confluence" && zone.CanFlowDirect(srcZone, cs.Zone) {
				return true
			}
		}
		return false
	}
	var cases []any
	var loadedForMatrix []loadedCaseForMatrix
	var allSteeringNotes []app.CaseSteeringEntry
	var allRecentOutputs []app.CaseAgentOutputEntry
	visibleCaseIDs := make(map[string]bool, len(preloaded))
	for _, pc := range preloaded {
		c := pc.c
		evs := pc.evs
		visibleCaseIDs[c.ID] = true
		cCopy := *c
		cCopy.Decisions = make(map[string]caseflow.DecisionItem, len(c.Decisions))
		for decID, decision := range c.Decisions {
			if z == zone.Open {
				if decision.Kind == caseflow.KindDeclassify || decision.Zone == zone.Secure {
					continue
				}
				if len(decision.Options) > 0 {
					filteredOpts := make([]caseflow.DecisionOption, 0, len(decision.Options))
					for _, opt := range decision.Options {
						if targetID, isMerge := strings.CutPrefix(opt.OptionID, "merge_case:"); isMerge {
							if !openCaseIDs[strings.TrimSpace(targetID)] {
								continue
							}
						}
						filteredOpts = append(filteredOpts, opt)
					}
					decision.Options = filteredOpts
				}
			}
			cCopy.Decisions[decID] = decision
		}
		var gateTasks []taskGateSummary
		byTask := make(map[string]taskGateSummary)
		var rawPact *pact.Pact
		var latestPactID string
		ratifiedDigests := make(map[string]string)
		{
			var taskOrder []string
			for _, ev := range evs {
				switch ev.Type {
				case ledger.PactDrafted, ledger.PactRevised:
					pid, p := pactFromLedgerEvent(ev)
					if pid != "" {
						latestPactID = pid
					}
					if p != nil {
						rawPact = p
					}
				case ledger.PactRatified:
					var rp struct {
						PactID     string `json:"pact_id"`
						PactSHA256 string `json:"pact_sha256"`
					}
					if json.Unmarshal(ev.Data, &rp) == nil && rp.PactID != "" && rp.PactSHA256 != "" {
						ratifiedDigests[rp.PactID] = rp.PactSHA256
					}
				case ledger.GateEvaluated:
					var gp struct {
						Scope             string `json:"scope"`
						TaskID            string `json:"task_id"`
						Passed            bool   `json:"passed"`
						ProducerDelegate  string `json:"producer_delegate"`
						VerifierDelegate  string `json:"verifier_delegate"`
						SameModelVerified bool   `json:"same_model_verified"`
					}
					if json.Unmarshal(ev.Data, &gp) == nil && gp.Scope == "task" && gp.TaskID != "" {
						if _, seen := byTask[gp.TaskID]; !seen {
							taskOrder = append(taskOrder, gp.TaskID)
						}
						byTask[gp.TaskID] = taskGateSummary{
							TaskID:            gp.TaskID,
							Passed:            gp.Passed,
							ProducerDelegate:  gp.ProducerDelegate,
							VerifierDelegate:  gp.VerifierDelegate,
							SameModelVerified: gp.SameModelVerified,
						}
					}
				}
			}
			for _, tid := range taskOrder {
				gateTasks = append(gateTasks, byTask[tid])
			}
		}

		latestPact := projectPactForZone(rawPact, z)
		var visibleTasks []pact.Task
		visibleTaskSet := make(map[string]bool)
		var dagNodes []caseDAGNode
		if latestPact != nil {
			visibleIDs := make(map[string]bool)
			nodeStatus := make(map[string]string)
			for _, dn := range latestPact.Decisions {
				nid := "decision:" + dn.DecisionID
				visibleIDs[nid] = true
				st := "blocked"
				if dec, exists := cCopy.Decisions[dn.DecisionID]; exists && dec.Resolved {
					if dec.SelectedOption == dn.RequiredOption {
						st = "passed"
					} else {
						st = "failed"
					}
				}
				nodeStatus[nid] = st
				dagNodes = append(dagNodes, caseDAGNode{
					ID:     nid,
					Kind:   "decision",
					Label:  dn.DecisionID,
					Sub:    string(dn.Kind),
					Zone:   dn.ZoneVisibility,
					Status: st,
				})
			}
			for _, t := range latestPact.Tasks {
				visibleTasks = append(visibleTasks, t)
				visibleIDs[t.TaskID] = true
				visibleTaskSet[t.TaskID] = true
			}
			passedCount := 0
			caseCompletedClean := cCopy.State == caseflow.Verified ||
				(cCopy.State == caseflow.Closed && !cCopy.Aborted && cCopy.GatesTotal > 0 && cCopy.GatesPassed >= cCopy.GatesTotal)
			for _, t := range visibleTasks {
				var deps []string
				decBlocked := false
				upstreamIncomplete := false
				for _, rawDep := range t.DependsOn {
					norm := rawDep
					if !strings.HasPrefix(norm, "decision:") {
						norm = strings.TrimPrefix(norm, "task:")
					}
					if !visibleIDs[norm] {
						continue
					}
					deps = append(deps, norm)
					if strings.HasPrefix(norm, "decision:") {
						if nodeStatus[norm] != "passed" {
							decBlocked = true
						}
					} else if nodeStatus[norm] != "passed" {
						upstreamIncomplete = true
					}
				}
				st := "pending"
				if gt, evaluated := byTask[t.TaskID]; evaluated {
					if gt.Passed {
						st = "passed"
						passedCount++
					} else {
						st = "failed"
					}
				} else if caseCompletedClean {
					st = "passed"
					passedCount++
				} else if cCopy.Aborted || cCopy.State == caseflow.Closed {
					st = "cancelled"
				} else if decBlocked {
					st = "blocked"
				} else if !upstreamIncomplete && (cCopy.State == caseflow.CellRunning || cCopy.State == caseflow.GateChecking) {
					st = "running"
				}
				nodeStatus[t.TaskID] = st
				dagNodes = append(dagNodes, caseDAGNode{
					ID:        t.TaskID,
					Kind:      "task",
					Label:     t.TaskID,
					Sub:       t.Seat + " / " + t.Delegate,
					Zone:      t.Zone,
					Status:    st,
					DependsOn: deps,
				})
			}
			if cCopy.GatesTotal == 0 && len(visibleTasks) > 0 {
				cCopy.GatesTotal = len(visibleTasks)
				cCopy.GatesPassed = passedCount
			}
		}
		if z == zone.Open {
			openTasks := openVisibleTaskIDs(rawPact) // same rule as the /api/stream filter
			var openGates []taskGateSummary
			for _, gt := range gateTasks {
				if openTasks[gt.TaskID] {
					openGates = append(openGates, gt)
				}
			}
			gateTasks = openGates
		}

		var projectedPact *pact.Pact
		if len(visibleTasks) > 0 {
			projectedPact = &pact.Pact{Tasks: visibleTasks}
		}
		fv := forecast.Compute(&cCopy, projectedPact, nil, nil, nil, 1)
		docRefs, _ := s.svc.CaseDocReferencesFromLoaded(r.Context(), &cCopy, evs, z, true)
		pubDocs, _ := s.svc.CasePublishedDocsFromLoaded(&cCopy, evs, z)
		caseLinks := s.svc.ResolveCaseExternalLinks(&cCopy, zoneIssues, origins, z)
		for _, pd := range pubDocs {
			if pd.URL != "" {
				caseLinks = append(caseLinks, delivery.ExternalLink{
					Provider: pd.Provider,
					Kind:     "doc",
					Ref:      fmt.Sprintf("%s:report:%s:%s", pd.Provider, cCopy.ID, pd.DocID),
					Label:    fmt.Sprintf("Confluence 보고서 #%s", pd.DocID),
					URL:      pd.URL,
				})
			}
		}
		isClosedCase := cCopy.State == caseflow.Verified || cCopy.State == caseflow.Closed
		canRetro := z == zone.Secure && isClosedCase && hasVaultByZone[cCopy.Zone]
		canWiki := z == zone.Secure && isClosedCase && hasConfluenceForZone(cCopy.Zone)
		var pactRatified, canRatifyPact bool
		var ratifyDecID string
		if z == zone.Secure && rawPact != nil && !isClosedCase {
			rawDigest, dErr := pact.ComputeSHA256(*rawPact)
			if dErr == nil && rawDigest != "" {
				if ratifiedDigests[rawPact.PactID] == rawDigest {
					pactRatified = true
				} else {
					canRatifyPact, ratifyDecID = app.ResolvePactRatifyEligibility(&cCopy, *rawPact, rawDigest)
				}
			}
		}
		var steeringNotes []app.CaseSteeringEntry
		if z == zone.Secure {
			steeringNotes = s.svc.CaseSteeringForLoaded(&cCopy, z)
		}
		caseActiveRuns := activeRunsByCase[cCopy.ID]
		recentOutputs := s.svc.CaseAgentOutputsForLoaded(&cCopy, z, caseActiveRuns)
		if z == zone.Open && len(recentOutputs) > 0 && rawPact != nil {
			openTasks := openVisibleTaskIDs(rawPact)
			var filteredOuts []app.CaseAgentOutputEntry
			for _, ro := range recentOutputs {
				if ro.Zone == zone.Open && (ro.TaskID == "" || openTasks[ro.TaskID]) {
					filteredOuts = append(filteredOuts, ro)
				}
			}
			recentOutputs = filteredOuts
		}
		maxRetries := 2
		for _, vt := range visibleTasks {
			if vt.Budget.MaxRetries > maxRetries {
				maxRetries = vt.Budget.MaxRetries
			}
		}
		allSteeringNotes = append(allSteeringNotes, steeringNotes...)
		allRecentOutputs = append(allRecentOutputs, recentOutputs...)
		var submissions []app.AssignmentResult
		if r.URL.Query().Get("report_case") == cCopy.ID {
			submissions = app.AssignmentResults(pc.evs)
			for i := range recentOutputs {
				recentOutputs[i].Report = s.svc.LoadOutputReport(recentOutputs[i], z)
			}
		}
		steps, removedSteps := s.svc.CaseStepPlan(c.ID, z, c.Zone)
		archMeta := s.svc.GetCaseArchive(c.ID, z, c.Zone)
		cases = append(cases, caseView{
			Case:             &cCopy,
			PactID:           latestPactID,
			PactRatified:     pactRatified,
			CanRatifyPact:    canRatifyPact,
			RatifyDecisionID: ratifyDecID,
			MaxRetries:       maxRetries,
			Forecast:         fv,
			GateTasks:        gateTasks,
			DAGNodes:         dagNodes,
			ExternalLinks:    caseLinks,
			DocRefs:          docRefs,
			PublishedDocs:    pubDocs,
			SteeringNotes:    steeringNotes,
			ActiveRuns:       caseActiveRuns,
			RecentOutputs:    recentOutputs,
			Steps:            steps,
			RemovedSteps:     removedSteps,
			SubmittedResults: submissions,
			PeerWork:         app.CasePeerWork(pc.evs),
			CanArchive:            app.CanArchiveCase(c, len(caseActiveRuns) > 0),
			Archived:              archMeta.Archived,
			ArchivedAt:            archMeta.ArchivedAt,
			ProtectedPathsAllowed: c.ProtectedPathsAllowed(),
			ProtectedPathsPending: c.HasPendingProtectedPathsRequest(),
			Queued:           queuedPositions[c.ID] > 0,
			QueuePosition:    queuedPositions[c.ID],
			CanExportRetro:   canRetro,
			CanPublishWiki:   canWiki,
		})
		if !archMeta.Archived {
			byTaskGate := make(map[string]matrixGateStatus, len(gateTasks))
			for _, gt := range gateTasks {
				byTaskGate[gt.TaskID] = matrixGateStatus{Passed: gt.Passed, Verifier: gt.VerifierDelegate}
			}
			loadedForMatrix = append(loadedForMatrix, loadedCaseForMatrix{
				Case:    &cCopy,
				RawPact: rawPact,
				ByGate:  byTaskGate,
			})
		}
	}
	fleetForMatrix, _ := s.svc.ListDelegateStatusesWithOpenCases(r.Context(), z, openCaseIDs)
	matrix := s.buildSquadMatrixFromLoadedWithFleet(r.Context(), z, loadedForMatrix, fleetForMatrix, activeRunsAll)
	vaultNames := make([]map[string]any, 0, len(zoneVaults))
	for _, vc := range zoneVaults {
		vaultNames = append(vaultNames, map[string]any{"name": vc.Name, "zone": vc.Zone})
	}
	var seatList []map[string]any
	var workspaceSeatIDs []string
	var seatsMapForSessions map[string]archetype.Seat
	if z == zone.Secure || wsScope != nil {
		if seatsMap, sErr := s.svc.ListSeats(r.Context(), z); sErr == nil {
			if wsScope != nil {
				filtered := make(map[string]archetype.Seat, len(wsScope.Seats))
				for _, sid := range wsScope.Seats {
					if st, ok := seatsMap[sid]; ok && st.Zone == z {
						filtered[sid] = st
						workspaceSeatIDs = append(workspaceSeatIDs, sid)
					}
				}
				seatsMap = filtered
			}
			seatsMapForSessions = seatsMap
			sids := make([]string, 0, len(seatsMap))
			for sid := range seatsMap {
				sids = append(sids, sid)
			}
			slices.Sort(sids)
			for _, sid := range sids {
				st := seatsMap[sid]
				seatList = append(seatList, map[string]any{
					"seat_id":            st.SeatID,
					"archetype_id":       st.ArchetypeID,
					"delegate":           st.Delegate,
					"zone":               st.Zone,
					"allowed_namespaces": st.AllowedNamespaces,
				})
			}
		}
	}
	type caseIssueView struct {
		delivery.Issue
		Tainted       bool                    `json:"tainted"`
		ExternalLinks []delivery.ExternalLink `json:"external_links,omitempty"`
	}
	feedbacks, _ := s.svc.ListFeedback(r.Context(), z)
	fbByID := make(map[string]delivery.Feedback, len(feedbacks))
	for _, fb := range feedbacks {
		fbByID[fb.FeedbackID] = fb
	}
	var openRelIDs map[string]bool
	if z == zone.Open {
		if rels, rErr := s.svc.ListReleases(r.Context(), z); rErr == nil {
			openRelIDs = make(map[string]bool, len(rels))
			for rid := range rels {
				openRelIDs[rid] = true
			}
		}
	}
	issIDs := make([]string, 0, len(zoneIssues))
	for iid := range zoneIssues {
		issIDs = append(issIDs, iid)
	}
	slices.Sort(issIDs)
	issList := make([]caseIssueView, 0, len(issIDs))
	for _, iid := range issIDs {
		rawIss := zoneIssues[iid]
		if wsScope != nil && !s.svc.IssueBelongsToWorkspace(rawIss, *wsScope) && !visibleCaseIDs[rawIss.ActiveCaseID] {
			continue
		}
		iss, ok := delivery.ProjectIssueForZone(rawIss, z, visibleCaseIDs, openRelIDs, nil)
		if !ok {
			continue
		}
		if issArch := s.svc.GetIssueArchive(iss.IssueID, z, iss.Zone); issArch.Archived {
			iss.Archived = true
			iss.ArchivedAt = issArch.ArchivedAt
		}
		issList = append(issList, caseIssueView{
			Issue:         iss,
			Tainted:       iss.IsTainted(fbByID),
			ExternalLinks: delivery.ResolveExternalLinks(iss.ExternalRef, iss.ExternalURL, iss.ExternalPRRefs, iss.ExternalPRURLs, origins),
		})
	}
	var seatSessions map[string][]string
	var seatSessionMeta map[string][]app.SeatSessionSummary
	var preferred map[string]string
	if wsScope == nil {
		seatSessions, seatSessionMeta = s.svc.BuildSeatSessionsAndMeta(r.Context(), z, seatsMapForSessions, nil, activeRunsAll, allSteeringNotes, allRecentOutputs)
		preferred = s.svc.PreferredSessions(z, seatSessionMeta)
	} else {
		seatSessions = make(map[string][]string)
		preferred = make(map[string]string)
		for seat := range seatsMapForSessions {
			primary := workspace.SeatSessionID(wsScope.ID, seat)
			preferred[seat] = primary
			seatSessions[seat] = []string{primary}
		}
		for _, pc := range preloaded {
			seat, session := pc.c.AssignedSeat, pc.c.AssignedSession
			if primary := preferred[seat]; primary != "" && strings.HasPrefix(session, primary+"-") && !slices.Contains(seatSessions[seat], session) {
				seatSessions[seat] = append(seatSessions[seat], session)
			}
		}
	}
	resp := map[string]any{
		"zone":                  z,
		"deployment_tier":       s.svc.DeploymentTier(),
		"investigate_enabled":   z == zone.Secure && s.svc.HasInvestigationEngine(),
		"execution_enabled":     z == zone.Secure && s.svc.HasExecutionEngine(),
		"cases":                 cases,
		"issues":                issList,
		"squad_matrix":          matrix,
		"seats":                 seatList,
		"seat_sessions":         seatSessions,
		"seat_session_meta":     seatSessionMeta,
		"preferred_sessions":    preferred,
		"seat_runtime_states":   s.seatRuntimeStatesForRequest(r, z, seatsMapForSessions, activeRunsAll),
		"repo_default_branches": s.svc.RepoDefaultBranches(z),
		"vaults":                vaultNames,
		"connectors":            zoneConns,
	}
	if wsScope != nil {
		if workspaceSeatIDs == nil {
			workspaceSeatIDs = []string{}
		}
		resp["workspace_seats"] = workspaceSeatIDs
		resp["workspace_projects"] = workspaceProjectList(*wsScope, z)
		resp["can_create_workspace_case"] = wsRole != "viewer"
		resp["can_sync_workspace_issues"] = wsRole != "viewer" && len(zoneConns) > 0 && s.svc.DeploymentTier() != "airgapped"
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
		writeNoStoreJSON(w, http.StatusOK, map[string]any{"zone": readerZone, "artifacts": []any{}})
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
	writeNoStoreJSON(w, http.StatusOK, resp)
}

func (s *Server) handleTeamRoles(w http.ResponseWriter, r *http.Request) {
	if s.authenticate(r) != privSecureManager {
		writeJSONError(w, 403, "manager required")
		return
	}
	var req struct {
		Zone zone.Zone `json:"zone"`
		app.TeamRoles
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	if err := s.svc.SaveTeamRoles(r.Context(), req.Zone, req.TeamRoles); err != nil {
		status := 400
		if errors.Is(err, app.ErrRoleConflict) {
			status = 409
		}
		writeJSONError(w, status, err.Error())
		return
	}
	writeNoStoreJSON(w, 200, map[string]bool{"saved": true})
}

func (s *Server) handleSeats(w http.ResponseWriter, r *http.Request) {
	z, ok := s.authorizeZoneParam(w, r)
	if !ok {
		return
	}
	seats, err := s.svc.ListSeats(r.Context(), z)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	type dossierView struct {
		*dossier.RoleDossier
		ActiveTokens int `json:"active_tokens"`
	}
	dossiers := make(map[string]dossierView)
	if s.svc.Dossiers() != nil {
		for seatID, st := range seats {
			if z == zone.Open && st.Zone != zone.Open {
				continue
			}
			if dos, dErr := s.svc.Dossiers().LoadDossier(r.Context(), seatID, st.Zone); dErr == nil && dos != nil {
				rb := dos.Recall("")
				dossiers[seatID] = dossierView{RoleDossier: dos, ActiveTokens: rb.TokensUsed}
			}
		}
	}
	activeRuns := s.svc.ListActiveRuns(z)
	inquiries, _ := s.svc.SeatInquiriesForRuns(r.Context(), z, activeRuns)
	if inquiries == nil {
		inquiries = make(map[string][]app.SeatInquiry)
	}
	roles, err := s.svc.TeamRoles(z)
	if err != nil {
		writeJSONError(w, 500, err.Error())
		return
	}
	for id, st := range seats {
		if strings.TrimSpace(st.Responsibility) == "" {
			if ds := roles.Duties(id); len(ds) > 0 {
				st.Responsibility = strings.Join(ds, ", ")
				seats[id] = st
			}
		}
	}
	seatSessions, seatSessionMeta := s.svc.BuildSeatSessionsAndMeta(r.Context(), z, seats, inquiries, activeRuns, nil, nil)
	var remote []nodecatalog.Node
	var localNode string
	if s.nodeCatalog != nil {
		localNode = s.nodeCatalog.LocalID()
		remote = s.nodeCatalog.Nodes(z)
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"zone":              z,
		"remote_nodes":      remote,
		"local_node":        localNode,
		"deployment_tier":   s.svc.DeploymentTier(),
		"templates":         archetype.All(),
		"template_routes":   s.svc.TemplateRoutes(z),
		"native_routes":     s.svc.NativeTemplateRoutes(z),
		"runtime_providers": delegate.DiscoverRuntimeProviders(r.Context()),
		"endpoints":         s.svc.ConfiguredEndpointNames(z),
		"endpoint_profiles": s.svc.VisibleEndpointProfiles(z),
		"team_roles":        roles, "judges": s.configuredJudges(z),
		"repos":               s.svc.ConfiguredRepoIDs(z),
		"seats":               seats,
		"seat_sessions":       seatSessions,
		"seat_session_meta":   seatSessionMeta,
		"preferred_sessions":  s.svc.PreferredSessions(z, seatSessionMeta),
		"resident_sessions":   s.svc.ResidentSessions(z),
		"seat_runtime_states": s.svc.SeatRuntimeStates(z, activeRuns),
		"active_runs":         activeRuns,
		"dossiers":            dossiers,
		"inquiries":           inquiries,
	})
}

func (s *Server) handleSearchSeatSessions(w http.ResponseWriter, r *http.Request) {
	z, ok := s.authorizeZoneParam(w, r)
	if !ok {
		return
	}
	seatID := strings.TrimSpace(r.PathValue("seatID"))
	if seatID == "" {
		writeJSONError(w, http.StatusBadRequest, "seatID is required")
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	items, err := s.svc.SearchSeatSessions(r.Context(), z, seatID, q)
	if err != nil {
		status := http.StatusBadRequest
		if strings.Contains(err.Error(), "not provisioned") {
			status = http.StatusNotFound
		}
		writeJSONError(w, status, err.Error())
		return
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"seat_id":  seatID,
		"query":    q,
		"sessions": items,
	})
}

func (s *Server) handleSeatSessionTranscript(w http.ResponseWriter, r *http.Request) {
	if s.authenticate(r) != privSecureManager {
		writeJSONError(w, http.StatusForbidden, "seat session transcript requires secure manager privilege")
		return
	}
	seatID := strings.TrimSpace(r.PathValue("seatID"))
	sessionID := strings.TrimSpace(r.PathValue("sessionID"))
	if seatID == "" || sessionID == "" {
		writeJSONError(w, http.StatusBadRequest, "seatID and sessionID are required")
		return
	}
	turns, err := s.svc.LoadSeatSessionTranscript(r.Context(), zone.Secure, seatID, sessionID)
	if err != nil {
		status := http.StatusBadRequest
		if strings.Contains(err.Error(), "not provisioned") {
			status = http.StatusNotFound
		}
		writeJSONError(w, status, err.Error())
		return
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"seat_id":    seatID,
		"session_id": sessionID,
		"turns":      turns,
	})
}

func (s *Server) handlePruneDossier(w http.ResponseWriter, r *http.Request) {
	z, ok := s.authorizeZoneParam(w, r)
	if !ok {
		return
	}
	if s.svc.Dossiers() == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "dossier store not configured")
		return
	}
	seatID := r.PathValue("seatID")
	entryID := r.PathValue("entryID")
	for attempt := 0; attempt < 3; attempt++ {
		dos, err := s.svc.Dossiers().LoadDossier(r.Context(), seatID, z)
		if err != nil || dos == nil {
			writeJSONError(w, http.StatusNotFound, "dossier not found")
			return
		}
		if !dos.Prune(entryID) {
			writeJSONError(w, http.StatusNotFound, "entry_id not found in dossier")
			return
		}
		if err := s.svc.Dossiers().SaveDossier(r.Context(), dos); err != nil {
			if attempt < 2 && strings.Contains(err.Error(), "changed since read") {
				continue
			}
			writeJSONError(w, http.StatusConflict, err.Error())
			return
		}
		break
	}
	evBytes, _ := json.Marshal(map[string]any{"seat_id": seatID, "removed_id": entryID, "actor": "manager"})
	if _, err := s.store.AppendGlobal(r.Context(), z, ledger.Event{
		Type: ledger.DossierPruned, Zone: z,
		Actor: ledger.Actor{Kind: "manager", ID: "web"}, Data: evBytes,
	}); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.broadcastSSE(z)
	writeNoStoreJSON(w, http.StatusOK, map[string]any{"pruned": true, "seat_id": seatID, "removed_id": entryID})
}

func (s *Server) handleReleases(w http.ResponseWriter, r *http.Request) {
	z, ok := s.authorizeZoneParam(w, r)
	if !ok {
		return
	}
	rels, err := s.svc.ListReleases(r.Context(), z)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	issues, _ := s.svc.ListIssues(r.Context(), z)
	feedbacks, _ := s.svc.ListFeedback(r.Context(), z)
	var resolved map[string]delivery.VerifiedDecision
	if z == zone.Secure {
		resolved, _ = s.svc.AllResolvedDecisions(r.Context())
	}

	origins := s.svc.ConnectorProviderOrigins(z)
	seatsByID, _ := s.svc.ListSeats(r.Context(), z)
	releasedCases := make(map[string]bool)
	for _, rel := range rels {
		if rel.State == delivery.ReleaseReleased {
			for _, cid := range rel.IncludedCases {
				releasedCases[cid] = true
			}
		}
	}
	type caseSummary struct {
		CaseID        string                  `json:"case_id"`
		Goal          string                  `json:"goal"`
		State         caseflow.HillState      `json:"state"`
		Zone          zone.Zone               `json:"zone"`
		RepoID        string                  `json:"repo_id,omitempty"`
		Archived      bool                    `json:"archived,omitempty"`
		Released      bool                    `json:"released,omitempty"`
		GatesPassed   int                     `json:"gates_passed"`
		GatesTotal    int                     `json:"gates_total"`
		ExternalLinks []delivery.ExternalLink `json:"external_links,omitempty"`
	}
	visibleCases := make(map[string]bool)
	loadedCases := make(map[string]*caseflow.Case)
	caseLinksByID := make(map[string][]delivery.ExternalLink)
	var caseList []caseSummary
	if caseIDs, cErr := s.store.ListCases(r.Context()); cErr == nil {
		for _, cid := range caseIDs {
			c, lErr := s.svc.LoadCase(r.Context(), cid)
			if lErr != nil || c == nil || c.IsDismissedProposal() || (z == zone.Open && c.Zone != zone.Open) {
				continue
			}
			visibleCases[c.ID] = true
			loadedCases[c.ID] = c
			cLinks := s.svc.ResolveCaseExternalLinks(c, issues, origins, z)
			caseLinksByID[c.ID] = cLinks
			repoID := ""
			if c.AssignedSeat != "" {
				if st, ok := seatsByID[c.AssignedSeat]; ok {
					repoID = strings.TrimSpace(st.RepoID)
					if repoID == "" && strings.TrimSpace(st.Folder) != "" {
						repoID = filepath.Base(strings.TrimSpace(st.Folder))
					}
				}
			}
			arch := s.svc.GetCaseArchive(c.ID, z, c.Zone)
			caseList = append(caseList, caseSummary{
				CaseID:        c.ID,
				Goal:          c.Goal,
				State:         c.State,
				Zone:          c.Zone,
				RepoID:        repoID,
				Archived:      arch.Archived,
				Released:      releasedCases[c.ID],
				GatesPassed:   c.GatesPassed,
				GatesTotal:    c.GatesTotal,
				ExternalLinks: cLinks,
			})
		}
	}

	type releaseView struct {
		Release                 delivery.Release                    `json:"release"`
		Readiness               delivery.ReadinessReport            `json:"readiness"`
		StageReadiness          map[string]delivery.ReadinessReport `json:"stage_readiness,omitempty"`
		DeployApprovalRequested bool                                `json:"deploy_approval_requested,omitempty"`
		CIReport                *delivery.ReleaseCIReport           `json:"ci_report,omitempty"`
		PRReport                *delivery.ReleasePRReport           `json:"pr_report,omitempty"`
		GitOpsReport            *delivery.ReleaseGitOpsReport       `json:"gitops_report,omitempty"`
		CanaryReport            *delivery.ReleaseCanaryReport       `json:"canary_report,omitempty"`
		PostDeployVerification  *delivery.PostDeployVerification    `json:"post_deploy_verification,omitempty"`
		PublishedDocs           []delivery.PublishedDocReceipt      `json:"published_docs,omitempty"`
		ApprovedWaiveDecisions  map[string]string                   `json:"approved_waive_decisions,omitempty"`
		CanExportVault          bool                                `json:"can_export_vault,omitempty"`
		CanPublishWiki          bool                                `json:"can_publish_wiki,omitempty"`
		Archived                bool                                `json:"archived,omitempty"`
		ArchivedAt              string                              `json:"archived_at,omitempty"`
		ExternalLinks           []delivery.ExternalLink             `json:"external_links,omitempty"`
	}
	pendingDeployDecs := s.pendingDeployDecisionIDs(r.Context(), z)
	pubByRel, _ := s.svc.ListReleasePublishedDocs(r.Context(), z)
	zoneVaults := s.svc.ListVaults(z)
	zoneConns, _ := s.svc.ListConnectors(z)
	hasVaultForRel := func(rz zone.Zone) bool {
		for _, vc := range zoneVaults {
			if zone.CanFlowDirect(rz, vc.Zone) {
				return true
			}
		}
		return false
	}
	hasWikiForRel := func(rz zone.Zone) bool {
		for _, cs := range zoneConns {
			if cs.Provider == "confluence" && zone.CanFlowDirect(rz, cs.Zone) {
				return true
			}
		}
		return false
	}
	relIDs := make([]string, 0, len(rels))
	for id := range rels {
		relIDs = append(relIDs, id)
	}
	slices.Sort(relIDs)

	relArchiveByID := make(map[string]app.ReleaseArchiveMeta, len(relIDs))
	extTargets := make([]releaseExternalTarget, 0, len(relIDs))
	for _, id := range relIDs {
		rel := rels[id]
		relArch := s.svc.GetReleaseArchive(rel.ReleaseID, z, rel.Zone)
		relArchiveByID[id] = relArch
		extTargets = append(extTargets, releaseExternalTarget{
			Release:  rel,
			Archived: relArch.Archived,
		})
	}
	asyncMode := r.URL.Query().Get("async") == "1"
	forceRefresh := r.URL.Query().Get("refresh") == "1"
	extSnapshots, extRefreshing := s.resolveReleaseExternalSnapshots(r.Context(), z, extTargets, loadedCases, asyncMode, forceRefresh)

	out := make([]releaseView, 0, len(relIDs))
	visibleRels := make(map[string]bool, len(relIDs))
	for _, id := range relIDs {
		rel := rels[id]
		visibleRels[id] = true
		var rLinks []delivery.ExternalLink
		seenRef := make(map[string]bool)
		addUniq := func(items []delivery.ExternalLink) {
			for _, it := range items {
				if it.Ref != "" && !seenRef[it.Ref] {
					seenRef[it.Ref] = true
					rLinks = append(rLinks, it)
				}
			}
		}
		for _, iid := range rel.IncludedIssue {
			if iss, ok := issues[iid]; ok && (z != zone.Open || iss.Zone == zone.Open) && iss.Status != delivery.IssueWontFix && iss.Status != "closed" {
				addUniq(delivery.ResolveExternalLinks(iss.ExternalRef, iss.ExternalURL, iss.ExternalPRRefs, iss.ExternalPRURLs, origins))
			}
		}
		for _, cid := range rel.IncludedCases {
			addUniq(caseLinksByID[cid])
		}
		extSnap := extSnapshots[rel.ReleaseID]
		ciRep := extSnap.CIReport
		if ciRep != nil {
			shortSHA := ciRep.CandidateSHA
			if len(shortSHA) > 7 {
				shortSHA = shortSHA[:7]
			}
			for _, chk := range ciRep.Checks {
				if chk.RunURL != "" {
					addUniq([]delivery.ExternalLink{{
						Provider: chk.Provider,
						Kind:     "ci",
						Ref:      fmt.Sprintf("%s:ci:%s@%s", chk.Provider, chk.Workflow, shortSHA),
						Label:    fmt.Sprintf("CI %s (%s)", chk.Workflow, chk.Status),
						URL:      chk.RunURL,
					}})
				}
			}
		}
		if rel.State.CanDeploy() {
			rel.ProjectCIMilestones(ciRep)
		}
		goRep := extSnap.GitOpsReport
		if goRep != nil && goRep.AppURL != "" {
			addUniq([]delivery.ExternalLink{{
				Provider: "argocd",
				Kind:     "gitops",
				Ref:      "argocd:" + goRep.Application,
				Label:    fmt.Sprintf("Argo CD %s (%s/%s)", goRep.Application, goRep.SyncStatus, goRep.HealthStatus),
				URL:      goRep.AppURL,
			}})
		}
		canRep := extSnap.CanaryReport
		relPubDocs := pubByRel[rel.ReleaseID]
		for _, pd := range relPubDocs {
			if pd.URL != "" {
				addUniq([]delivery.ExternalLink{{
					Provider: pd.Provider,
					Kind:     "doc",
					Ref:      fmt.Sprintf("%s:relnote:%s:%s", pd.Provider, rel.ReleaseID, pd.DocID),
					Label:    fmt.Sprintf("Confluence 릴리즈 노트 #%s", pd.DocID),
					URL:      pd.URL,
				}})
			}
		}
		var approvedWaives map[string]string
		if z == zone.Secure && len(resolved) > 0 {
			for decID, vd := range resolved {
				if vd.Kind == string(caseflow.KindMilestoneWaive) && vd.SelectedOption == "approve_waive" && vd.ConsumedByEntity == "" {
					if msID, ok := strings.CutPrefix(vd.RefID, rel.ReleaseID+":"); ok && msID != "" {
						if approvedWaives == nil {
							approvedWaives = make(map[string]string)
						}
						approvedWaives[msID] = decID
					}
				}
			}
		}
		prRep := extSnap.PRReport
		readiness := rel.CheckReadiness(issues, resolved)
		stageReadiness := s.computeStageReadiness(rel, issues, resolved)
		if rel.State.CanDeploy() && prRep != nil {
			delivery.ApplyPRReadinessBlockers(&readiness, prRep)
			for stID, stRep := range stageReadiness {
				if rel.StageStates != nil && rel.StageStates[stID] == delivery.ReleaseReleased {
					continue
				}
				delivery.ApplyPRReadinessBlockers(&stRep, prRep)
				stageReadiness[stID] = stRep
			}
		}
		postDeployVer := rel.PostDeploy
		if postDeployVer == nil && (rel.State == delivery.ReleaseReleased || len(rel.StageDeployedSHA) > 0) {
			postDeployVer = delivery.EvaluatePostDeployVerification(rel, "", goRep, canRep)
		}
		relArch := relArchiveByID[id]
		out = append(out, releaseView{
			Release:                 rel,
			Readiness:               readiness,
			StageReadiness:          stageReadiness,
			DeployApprovalRequested: isDeployApprovalRequested(rel, pendingDeployDecs, resolved),
			CIReport:                ciRep,
			PRReport:                prRep,
			GitOpsReport:            goRep,
			CanaryReport:            canRep,
			PostDeployVerification:  postDeployVer,
			PublishedDocs:           relPubDocs,
			ApprovedWaiveDecisions: approvedWaives,
			CanExportVault:         z == zone.Secure && hasVaultForRel(rel.Zone),
			CanPublishWiki:         z == zone.Secure && hasWikiForRel(rel.Zone),
			Archived:               relArch.Archived,
			ArchivedAt:             relArch.ArchivedAt,
			ExternalLinks:          rLinks,
		})
	}

	type feedbackView struct {
		delivery.Feedback
		Tainted       bool                    `json:"tainted"`
		ExternalLinks []delivery.ExternalLink `json:"external_links,omitempty"`
	}
	fbByID := make(map[string]delivery.Feedback, len(feedbacks))
	fbViews := make([]feedbackView, 0, len(feedbacks))
	for _, fb := range feedbacks {
		fbByID[fb.FeedbackID] = fb
		var linkedPtr *delivery.Issue
		if fb.LinkedIssueID != "" {
			if iss, ok := issues[fb.LinkedIssueID]; ok {
				linkedPtr = &iss
			} else if z == zone.Open {
				fb.LinkedIssueID = ""
			}
		}
		fb.Status = delivery.DeriveFeedbackStatus(fb, linkedPtr)
		if fbArch := s.svc.GetFeedbackArchive(fb.FeedbackID, z, fb.OriginZone); fbArch.Archived {
			fb.Archived = true
			fb.ArchivedAt = fbArch.ArchivedAt
		}
		fbViews = append(fbViews, feedbackView{
			Feedback:      fb,
			Tainted:       fb.IsTainted(),
			ExternalLinks: delivery.ResolveExternalLinks(fb.ExternalRef, fb.ExternalURL, nil, nil, origins),
		})
	}

	type issueView struct {
		delivery.Issue
		Tainted       bool                    `json:"tainted"`
		ExternalLinks []delivery.ExternalLink `json:"external_links,omitempty"`
	}
	issIDs := make([]string, 0, len(issues))
	for id := range issues {
		issIDs = append(issIDs, id)
	}
	slices.Sort(issIDs)
	issViews := make([]issueView, 0, len(issIDs))
	for _, id := range issIDs {
		iss, ok := delivery.ProjectIssueForZone(issues[id], z, visibleCases, visibleRels, nil)
		if !ok {
			continue
		}
		if issArch := s.svc.GetIssueArchive(iss.IssueID, z, iss.Zone); issArch.Archived {
			iss.Archived = true
			iss.ArchivedAt = issArch.ArchivedAt
		}
		issViews = append(issViews, issueView{
			Issue:         iss,
			Tainted:       iss.IsTainted(fbByID),
			ExternalLinks: delivery.ResolveExternalLinks(iss.ExternalRef, iss.ExternalURL, iss.ExternalPRRefs, iss.ExternalPRURLs, origins),
		})
	}

	// Offer a deterministic, repository-bound internal agent and repo HEAD/workflow/project defaults for each release target.
	repoHeads, planners := s.buildRepoReleaseDefaults(r.Context(), z, s.svc.ConfiguredRepoIDs(z), zoneConns, seatsByID)
	todayStr := time.Now().Format("2006-01-02")
	baseRelID := "REL-" + time.Now().Format("2006.01.02")
	nextRelID := baseRelID
	for seq := 2; rels[nextRelID].ReleaseID != ""; seq++ {
		nextRelID = fmt.Sprintf("%s-%d", baseRelID, seq)
	}
	nextVersion := suggestNextReleaseVersion(rels)
	seatIDs := make([]string, 0, len(seatsByID))
	if z == zone.Secure {
		for sid := range seatsByID {
			seatIDs = append(seatIDs, sid)
		}
		slices.Sort(seatIDs)
	}
	projects := s.svc.ListProjects(z)
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"zone":                z,
		"releases":            out,
		"issues":              issViews,
		"feedbacks":           fbViews,
		"cases":               caseList,
		"connectors":          zoneConns,
		"projects":            projects,
		"release_targets":     s.releaseTargetDefaults(r.Context(), projects, rels, z),
		"workspaces":          s.svc.Workspaces(),
		"workspace_contexts":  workspaceContexts(s.svc.Workspaces(), z),
		"target_projects":     targetProjectMap(s.svc.Workspaces(), z),
		"seat_ids":            seatIDs,
		"release_planners":    planners,
		"repo_heads":          repoHeads,
		"today":               todayStr,
		"next_release_id":     nextRelID,
		"next_version":        nextVersion,
		"has_connector_ci":    s.svc.HasLatestWorkflowConnectors(z),
		"external_refreshing": extRefreshing,
	})
}

func suggestNextReleaseVersion(rels map[string]delivery.Release) string {
	bestMaj, bestMin, bestPat := 0, 1, -1
	for _, rel := range rels {
		v := strings.TrimPrefix(strings.TrimSpace(rel.Version), "v")
		parts := strings.Split(v, ".")
		if len(parts) < 3 {
			continue
		}
		maj, e1 := strconv.Atoi(parts[0])
		min, e2 := strconv.Atoi(parts[1])
		patStr := strings.SplitN(parts[2], "-", 2)[0]
		pat, e3 := strconv.Atoi(patStr)
		if e1 != nil || e2 != nil || e3 != nil {
			continue
		}
		if bestPat < 0 || maj > bestMaj || (maj == bestMaj && min > bestMin) || (maj == bestMaj && min == bestMin && pat > bestPat) {
			bestMaj, bestMin, bestPat = maj, min, pat
		}
	}
	if bestPat < 0 {
		return "v0.1.0"
	}
	return fmt.Sprintf("v%d.%d.%d", bestMaj, bestMin, bestPat+1)
}

func (s *Server) handleReleasesCI(w http.ResponseWriter, r *http.Request) {
	z, ok := s.authorizeZoneParam(w, r)
	if !ok {
		return
	}
	if reconciled, _ := s.svc.ReconcileAllScriptReceipts(r.Context()); len(reconciled) > 0 {
		s.notifyReleaseCI(zone.Secure)
		if z == zone.Open {
			s.notifyReleaseCI(zone.Open)
		}
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"zone":         z,
		"connector_ci": s.svc.ListConnectorCIReports(r.Context(), z),
	})
}

func (s *Server) handleDeployRelease(w http.ResponseWriter, r *http.Request) {
	releaseID := strings.TrimSpace(r.PathValue("releaseID"))
	if releaseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing releaseID")
		return
	}
	var req struct {
		CandidateSHA string `json:"candidate_sha,omitempty"`
		StageID      string `json:"stage_id,omitempty"`
	}
	if err := decodeOptionalJSONBody(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	stageID := strings.TrimSpace(req.StageID)
	if stageID == "" {
		stageID = strings.TrimSpace(r.URL.Query().Get("stage"))
	}
	rel, err := s.svc.DeployReleaseStageByActor(r.Context(), releaseID, strings.TrimSpace(req.CandidateSHA), stageID, ledger.Actor{Kind: "manager", ID: s.webActorID(r)})
	if err != nil {
		status := http.StatusBadRequest
		switch {
		case errors.Is(err, app.ErrReleaseFinalized),
			errors.Is(err, app.ErrInvalidReleaseState),
			errors.Is(err, delivery.ErrDeployDecisionReused),
			errors.Is(err, delivery.ErrStaleRollout),
			errors.Is(err, delivery.ErrPostDeployUnhealthy):
			status = http.StatusConflict
		case strings.Contains(err.Error(), "not found"):
			status = http.StatusNotFound
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.invalidateReleaseExternalCache(releaseID)
	if rel.State == delivery.ReleaseDeploying {
		s.NotifyZone(rel.Zone)
		writeNoStoreJSON(w, http.StatusAccepted, map[string]any{"released": false, "release": rel})
		return
	}
	if rel.State == delivery.ReleaseReadyForDeploy {
		s.watchReleaseTests(rel.ReleaseID)
		s.NotifyZone(rel.Zone)
		writeNoStoreJSON(w, http.StatusOK, map[string]any{"released": false, "release": rel})
		return
	}
	s.broadcastSSE(zone.Secure)
	s.broadcastSSE(zone.Open)
	writeNoStoreJSON(w, http.StatusOK, map[string]any{"released": true, "release": rel})
}

func (s *Server) handleMergeReleasePRs(w http.ResponseWriter, r *http.Request) {
	releaseID := strings.TrimSpace(r.PathValue("releaseID"))
	if releaseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing releaseID")
		return
	}
	var req struct {
		Repo             string            `json:"repo,omitempty"`
		PRNumber         int               `json:"pr_number,omitempty"`
		MergeMethod      string            `json:"merge_method,omitempty"`
		ExpectedHeadSHA  string            `json:"expected_head_sha,omitempty"`
		ExpectedHeadSHAs map[string]string `json:"expected_head_shas,omitempty"`
	}
	if err := decodeOptionalJSONBody(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	actorID := "operator"
	if sess := s.externalSession(r); sess != nil && strings.TrimSpace(sess.grant.Subject) != "" {
		actorID = strings.TrimSpace(sess.grant.Subject)
	}
	res, err := s.svc.MergeReleasePRs(r.Context(), releaseID, app.MergeReleasePRsRequest{
		Repo:             req.Repo,
		PRNumber:         req.PRNumber,
		MergeMethod:      req.MergeMethod,
		ExpectedHeadSHA:  req.ExpectedHeadSHA,
		ExpectedHeadSHAs: req.ExpectedHeadSHAs,
		ActorID:          actorID,
	})
	if err != nil {
		status := http.StatusBadRequest
		switch {
		case errors.Is(err, app.ErrReleaseFinalized),
			errors.Is(err, app.ErrInvalidReleaseState),
			errors.Is(err, delivery.ErrPRHeadSHAMismatch),
			errors.Is(err, delivery.ErrPROutOfScope):
			status = http.StatusConflict
		case strings.Contains(err.Error(), "not found"):
			status = http.StatusNotFound
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.invalidateReleaseExternalCache(releaseID)
	if res.TestsChecked && res.TestDispatchError == "" {
		s.watchReleaseTests(res.Release.ReleaseID)
	}
	s.broadcastSSE(zone.Secure)
	s.broadcastSSE(zone.Open)
	writeNoStoreJSON(w, http.StatusOK, res)
}

func (s *Server) handleRollbackRelease(w http.ResponseWriter, r *http.Request) {
	releaseID := strings.TrimSpace(r.PathValue("releaseID"))
	if releaseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing releaseID")
		return
	}
	var req struct {
		Reason string `json:"reason,omitempty"`
	}
	if err := decodeOptionalJSONBody(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		reason = "operator rollback via web console"
	}
	rel, err := s.svc.RollbackReleaseByActor(r.Context(), releaseID, reason, ledger.Actor{Kind: "manager", ID: s.webActorID(r)})
	if err != nil {
		status := http.StatusBadRequest
		switch {
		case errors.Is(err, app.ErrReleaseFinalized),
			errors.Is(err, app.ErrInvalidReleaseState),
			errors.Is(err, delivery.ErrPostDeployUnhealthy):
			status = http.StatusConflict
		case strings.Contains(err.Error(), "not found"):
			status = http.StatusNotFound
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	s.broadcastSSE(zone.Open)
	if rel.State == delivery.ReleaseRollingBack {
		writeNoStoreJSON(w, http.StatusAccepted, map[string]any{"rolled_back": false, "release": rel})
		return
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{"rolled_back": true, "release": rel})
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

func (s *Server) handleAttachCaseDoc(w http.ResponseWriter, r *http.Request) {
	caseID := strings.TrimSpace(r.PathValue("caseID"))
	if caseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing caseID")
		return
	}
	var req struct {
		Provider   string `json:"provider"`
		DecisionID string `json:"decision_id,omitempty"`
		Vault      string `json:"vault,omitempty"`
		File       string `json:"file,omitempty"`
		Connector  string `json:"connector,omitempty"`
		Page       string `json:"page,omitempty"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	var ref delivery.DocReference
	var err error
	switch strings.ToLower(strings.TrimSpace(req.Provider)) {
	case "", "obsidian", "markdown":
		ref, err = s.svc.AttachVaultDoc(r.Context(), caseID, req.DecisionID, req.Vault, req.File)
	case "confluence":
		ref, err = s.svc.AttachConfluenceDoc(r.Context(), caseID, req.DecisionID, req.Connector, req.Page)
	default:
		writeJSONError(w, http.StatusBadRequest, "unsupported provider (want obsidian or confluence)")
		return
	}
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	s.broadcastSSE(zone.Open)
	writeNoStoreJSON(w, http.StatusOK, map[string]any{"doc_ref": ref})
}

func (s *Server) handleExportCaseRetro(w http.ResponseWriter, r *http.Request) {
	caseID := strings.TrimSpace(r.PathValue("caseID"))
	if caseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing caseID")
		return
	}
	var req struct {
		Provider  string `json:"provider,omitempty"` // "obsidian" (default) | "confluence"
		Vault     string `json:"vault,omitempty"`
		Connector string `json:"connector,omitempty"`
	}
	if err := decodeOptionalJSONBody(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	prov := strings.ToLower(strings.TrimSpace(req.Provider))
	var receipt delivery.RetroExportReceipt
	var err error
	switch prov {
	case "", "obsidian", "markdown":
		receipt, err = s.svc.ExportCaseRetrospective(r.Context(), caseID, req.Vault)
	case "confluence":
		receipt, err = s.svc.PublishCaseReportToConfluence(r.Context(), caseID, req.Connector)
	default:
		writeJSONError(w, http.StatusBadRequest, "unsupported provider (want obsidian or confluence)")
		return
	}
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	receipt.AbsPath = ""
	s.broadcastSSE(zone.Secure)
	s.broadcastSSE(zone.Open)
	writeNoStoreJSON(w, http.StatusOK, map[string]any{"retro": receipt})
}

func (s *Server) handlePublishReleaseDocs(w http.ResponseWriter, r *http.Request) {
	releaseID := strings.TrimSpace(r.PathValue("releaseID"))
	if releaseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing releaseID")
		return
	}
	var req struct {
		Provider  string `json:"provider,omitempty"` // "obsidian" | "confluence"
		Vault     string `json:"vault,omitempty"`
		Connector string `json:"connector,omitempty"`
	}
	if err := decodeOptionalJSONBody(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	target := strings.TrimSpace(req.Vault)
	if strings.EqualFold(strings.TrimSpace(req.Provider), "confluence") {
		target = strings.TrimSpace(req.Connector)
	}
	rec, err := s.svc.PublishReleaseNotes(r.Context(), releaseID, req.Provider, target, false)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	s.broadcastSSE(zone.Open)
	writeNoStoreJSON(w, http.StatusOK, map[string]any{"published_doc": rec})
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
	writeNoStoreJSON(w, http.StatusOK, proj)
}

func (s *Server) handleCreateCase(w http.ResponseWriter, r *http.Request) {
	var req struct {
		WorkspaceID     string    `json:"workspace_id,omitempty"`
		ProjectID       string    `json:"project_id,omitempty"`
		CaseID          string    `json:"case_id"`
		Goal            string    `json:"goal"`
		Details         string    `json:"details,omitempty"`
		AssignedSeat    string    `json:"assigned_seat,omitempty"`
		SessionID       string    `json:"session_id,omitempty"`
		AssignedSession string    `json:"assigned_session,omitempty"`
		Zone            zone.Zone `json:"zone"`
		ExternalRef     string    `json:"external_ref,omitempty"`
		MaxMinutes      int       `json:"max_minutes,omitempty"`
		MaxCostUSD      float64   `json:"max_cost_usd,omitempty"`
		AutoInvestigate bool      `json:"auto_investigate,omitempty"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Goal) == "" && strings.TrimSpace(req.Details) == "" {
		writeJSONError(w, http.StatusBadRequest, "goal or details is required")
		return
	}
	wsID := strings.TrimSpace(r.Header.Get("X-Nerv-Workspace"))
	z := req.Zone
	if wsID != "" {
		authZ, ok := s.authorizeZoneParam(w, r)
		if !ok {
			return
		}
		z = authZ
		req.WorkspaceID = wsID
		if seat := strings.TrimSpace(req.AssignedSeat); seat != "" {
			if ws, ok := s.svc.Workspace(wsID); !ok || !slices.Contains(ws.Seats, seat) {
				writeJSONError(w, http.StatusForbidden, "agent outside workspace")
				return
			}
		}
	}
	if z == "" {
		z = zone.Secure
	}
	maxMin := req.MaxMinutes
	if maxMin <= 0 {
		maxMin = 45
	}
	maxCost := req.MaxCostUSD
	if maxCost <= 0 {
		maxCost = 2.0
	}
	reqSess := strings.TrimSpace(req.SessionID)
	if reqSess == "" {
		reqSess = strings.TrimSpace(req.AssignedSession)
	}
	if wsID != "" {
		reqSess = workspaceCaseSession(wsID, req.AssignedSeat, reqSess)
	}
	if req.ProjectID != "" {
		s.settingsMu.Lock()
	}
	c, err := s.svc.OpenCaseWithOptions(r.Context(), app.OpenCaseOptions{
		WorkspaceID:     req.WorkspaceID,
		ProjectID:       strings.TrimSpace(req.ProjectID),
		ID:              strings.TrimSpace(req.CaseID),
		AutoGenerateID:  strings.TrimSpace(req.CaseID) == "",
		Goal:            strings.TrimSpace(req.Goal),
		Details:         req.Details,
		AssignedSeat:    strings.TrimSpace(req.AssignedSeat),
		AssignedSession: reqSess,
		ExternalRef:     strings.TrimSpace(req.ExternalRef),
		Zone:            z,
		MaxMinutes:      maxMin,
		MaxCostUSD:      maxCost,
	})
	if req.ProjectID != "" {
		s.settingsMu.Unlock()
	}
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, app.ErrTierForbidsOpenZone) {
			status = http.StatusForbidden
		}
		writeJSONError(w, status, err.Error())
		return
	}
	if req.AutoInvestigate {
		s.startAutoInvestigationIfIdle(c.ID)
	}
	s.broadcastSSE(zone.Secure)
	if c.Zone == zone.Open {
		s.broadcastSSE(zone.Open)
	}
	writeNoStoreJSON(w, http.StatusCreated, c)
}

type caseExecutionKind uint8

const (
	caseIdle caseExecutionKind = iota
	caseManualExecution
	caseAutonomousSolve
)

type queuedCaseSolve struct {
	c         *caseflow.Case
	req       app.AutonomousSolveRequest
	seatKey   string
	requestID string
}

func (s *Server) startAutoInvestigationIfIdle(caseID string) (string, bool) {
	return s.startAutoInvestigationWithTarget(caseID, "", "")
}

func (s *Server) startAutoInvestigationWithTarget(caseID, targetSeat, targetSession string) (string, bool) {
	if s.svc == nil || !s.svc.HasInvestigationEngine() || s.bgCtx == nil || s.bgCtx.Err() != nil {
		return "", false
	}
	c, err := s.svc.LoadCase(s.bgCtx, caseID)
	if err != nil || c == nil || (c.State != caseflow.Investigating && c.State != caseflow.Coordinating) {
		return "", false
	}
	seatID := strings.TrimSpace(targetSeat)
	if seatID == "" {
		seatID = strings.TrimSpace(c.AssignedSeat)
	}
	if seatID == "" {
		return "", false
	}
	sessID := strings.TrimSpace(targetSession)
	if sessID == "" && seatID == strings.TrimSpace(c.AssignedSeat) {
		sessID = strings.TrimSpace(c.AssignedSession)
	}
	_, _, _, accepted := s.enqueueOrDispatchSolve(c, app.AutonomousSolveRequest{CaseID: c.ID, SeatID: seatID, SessionID: sessID})
	return seatID, accepted
}

func (s *Server) activeSeatSet() map[string]bool {
	busy := make(map[string]bool)
	if s.svc == nil {
		return busy
	}
	for _, ar := range s.svc.ListActiveRuns(zone.Secure) {
		// Standalone dock consultations (CaseID == "") do not drain seatQueues and must not block case dispatch.
		if strings.TrimSpace(ar.CaseID) == "" {
			continue
		}
		if id := strings.TrimSpace(ar.SeatID); id != "" {
			busy[id] = true
		}
	}
	return busy
}

// ResumeShutdownPausedCases automatically re-enqueues cases that were cleanly paused by
// server shutdown (app.ShutdownPauseReason) so restarts do not strand active work.
func (s *Server) ResumeShutdownPausedCases(ctx context.Context) int {
	if s.svc == nil {
		return 0
	}
	paused, err := s.svc.ListShutdownPausedCases(ctx)
	if err != nil || len(paused) == 0 {
		return 0
	}
	resumed := 0
	for _, c := range paused {
		if _, _, _, ok := s.enqueueOrDispatchSolve(c, app.AutonomousSolveRequest{
			CaseID:    c.ID,
			SeatID:    c.AssignedSeat,
			SessionID: c.AssignedSession,
		}); ok {
			resumed++
		}
	}
	if resumed > 0 {
		log.Printf("auto-resumed %d shutdown-paused case(s)", resumed)
	}
	return resumed
}

func (s *Server) resolveSolveSeatKey(c *caseflow.Case, req app.AutonomousSolveRequest) string {
	if id := strings.TrimSpace(req.SeatID); id != "" {
		return id
	}
	if c != nil {
		if id := strings.TrimSpace(c.AssignedSeat); id != "" {
			return id
		}
	}
	return ""
}

func (s *Server) enqueueOrDispatchSolve(c *caseflow.Case, req app.AutonomousSolveRequest) (requestID string, queued bool, queuePos int, accepted bool) {
	seatKey := s.resolveSolveSeatKey(c, req)
	activeSeats := s.activeSeatSet()
	s.caseExecMu.Lock()
	if s.bgCtx != nil && s.bgCtx.Err() != nil {
		s.caseExecMu.Unlock()
		return "", false, 0, false
	}
	if s.caseRunning[c.ID] != caseIdle || s.caseQueued[c.ID] != "" {
		s.caseExecMu.Unlock()
		return "", false, 0, false
	}
	requestID = rand.Text()
	if seatKey != "" && (s.seatRunning[seatKey] != "" || activeSeats[seatKey]) {
		item := &queuedCaseSolve{c: c, req: req, seatKey: seatKey, requestID: requestID}
		s.seatQueues[seatKey] = append(s.seatQueues[seatKey], item)
		s.caseQueued[c.ID] = seatKey
		queuePos = len(s.seatQueues[seatKey])
		s.caseExecMu.Unlock()
		return requestID, true, queuePos, true
	}
	s.bgWG.Add(1)
	s.caseRunning[c.ID] = caseAutonomousSolve
	if seatKey != "" {
		s.seatRunning[seatKey] = c.ID
	}
	s.caseExecMu.Unlock()
	s.launchSolveGoroutine(c, req, seatKey, requestID, false)
	return requestID, false, 0, true
}

func (s *Server) launchSolveGoroutine(c *caseflow.Case, req app.AutonomousSolveRequest, seatKey, requestID string, fromQueue bool) {
	go func() {
		defer s.bgWG.Done()
		defer s.finishSeatSolveAndDrain(c.ID, seatKey)
		if s.bgCtx != nil && s.bgCtx.Err() != nil {
			return
		}
		if fromQueue {
			if fresh, lErr := s.svc.LoadCase(s.bgCtx, c.ID); lErr == nil && fresh != nil {
				if fresh.Aborted || fresh.State == caseflow.Verified || fresh.State == caseflow.Closed {
					return
				}
				if arch := s.svc.GetCaseArchive(c.ID, zone.Secure, fresh.Zone); arch.Archived {
					return
				}
			}
		}
		_, err := s.svc.SolveCaseAutonomously(s.bgCtx, req)
		if err != nil && s.bgCtx.Err() == nil && !errors.Is(err, app.ErrManagerInterrupted) {
			seat, session := req.SeatID, req.SessionID
			if seat == "" {
				seat = c.AssignedSeat
			}
			if session == "" && seat == c.AssignedSeat {
				session = c.AssignedSession
			}
			// Manager-supplied parameters and validation errors may describe secure resources.
			entry := app.CaseAgentOutputEntry{CaseID: c.ID, RunID: requestID, Zone: zone.Secure, TaskID: "case_solve", SeatID: seat, SessionID: session, Mode: "dispatch", Status: "failed", RequestSummary: c.Goal, Excerpt: err.Error()}
			if writeErr := s.svc.RecordCaseAgentOutput(c.Zone, entry); writeErr != nil {
				log.Printf("record solve error for %s (%s): %v", c.ID, requestID, writeErr)
			}
		}
		s.broadcastSSE(zone.Secure)
		if c.Zone == zone.Open {
			s.broadcastSSE(zone.Open)
		}
	}()
}

func (s *Server) finishSeatSolveAndDrain(caseID, seatKey string) {
	var next *queuedCaseSolve
	s.caseExecMu.Lock()
	delete(s.caseRunning, caseID)
	if seatKey != "" && s.seatRunning[seatKey] == caseID {
		delete(s.seatRunning, seatKey)
	}
	if seatKey != "" && (s.bgCtx == nil || s.bgCtx.Err() == nil) {
		q := s.seatQueues[seatKey]
		for len(q) > 0 {
			cand := q[0]
			q = q[1:]
			delete(s.caseQueued, cand.c.ID)
			if s.caseRunning[cand.c.ID] != caseIdle {
				continue
			}
			s.bgWG.Add(1)
			s.caseRunning[cand.c.ID] = caseAutonomousSolve
			s.seatRunning[seatKey] = cand.c.ID
			next = cand
			break
		}
		if len(q) == 0 {
			delete(s.seatQueues, seatKey)
		} else {
			s.seatQueues[seatKey] = q
		}
	}
	s.caseExecMu.Unlock()
	if next != nil {
		s.launchSolveGoroutine(next.c, next.req, next.seatKey, next.requestID, true)
		s.broadcastSSE(zone.Secure)
		if next.c.Zone == zone.Open {
			s.broadcastSSE(zone.Open)
		}
	}
}

func (s *Server) drainIdleSeatQueues() {
	s.caseExecMu.Lock()
	if len(s.seatQueues) == 0 || (s.bgCtx != nil && s.bgCtx.Err() != nil) {
		s.caseExecMu.Unlock()
		return
	}
	var candidateSeats []string
	for seatKey, q := range s.seatQueues {
		if len(q) > 0 && s.seatRunning[seatKey] == "" {
			candidateSeats = append(candidateSeats, seatKey)
		}
	}
	s.caseExecMu.Unlock()
	if len(candidateSeats) == 0 {
		return
	}
	activeSeats := s.activeSeatSet()
	var toLaunch []*queuedCaseSolve
	s.caseExecMu.Lock()
	if s.bgCtx == nil || s.bgCtx.Err() == nil {
		for _, seatKey := range candidateSeats {
			if s.seatRunning[seatKey] != "" || activeSeats[seatKey] {
				continue
			}
			q := s.seatQueues[seatKey]
			for len(q) > 0 {
				cand := q[0]
				q = q[1:]
				delete(s.caseQueued, cand.c.ID)
				if s.caseRunning[cand.c.ID] != caseIdle {
					continue
				}
				s.bgWG.Add(1)
				s.caseRunning[cand.c.ID] = caseAutonomousSolve
				s.seatRunning[seatKey] = cand.c.ID
				toLaunch = append(toLaunch, cand)
				break
			}
			if len(q) == 0 {
				delete(s.seatQueues, seatKey)
			} else {
				s.seatQueues[seatKey] = q
			}
		}
	}
	s.caseExecMu.Unlock()
	for _, item := range toLaunch {
		s.launchSolveGoroutine(item.c, item.req, item.seatKey, item.requestID, true)
		s.broadcastSSE(zone.Secure)
		if item.c.Zone == zone.Open {
			s.broadcastSSE(zone.Open)
		}
	}
}

// cancelQueuedCaseSolve reports the kind of work present before the interruption.
func (s *Server) cancelQueuedCaseSolve(caseID string) caseExecutionKind {
	s.caseExecMu.Lock()
	defer s.caseExecMu.Unlock()
	seatKey, ok := s.caseQueued[caseID]
	if !ok {
		return s.caseRunning[caseID]
	}
	delete(s.caseQueued, caseID)
	q := s.seatQueues[seatKey]
	filtered := q[:0]
	for _, item := range q {
		if item.c.ID != caseID {
			filtered = append(filtered, item)
		}
	}
	if len(filtered) == 0 {
		delete(s.seatQueues, seatKey)
	} else {
		s.seatQueues[seatKey] = filtered
	}
	return caseAutonomousSolve
}

func (s *Server) queuedCasePositions() map[string]int {
	s.caseExecMu.Lock()
	defer s.caseExecMu.Unlock()
	if len(s.caseQueued) == 0 {
		return nil
	}
	pos := make(map[string]int, len(s.caseQueued))
	for _, q := range s.seatQueues {
		for i, item := range q {
			pos[item.c.ID] = i + 1
		}
	}
	return pos
}

func (s *Server) acquireCaseExecutionSlot(caseID string) bool {
	s.caseExecMu.Lock()
	defer s.caseExecMu.Unlock()
	if s.caseRunning[caseID] != caseIdle || s.caseQueued[caseID] != "" || (s.bgCtx != nil && s.bgCtx.Err() != nil) {
		return false
	}
	s.caseRunning[caseID] = caseManualExecution
	return true
}

func (s *Server) releaseCaseExecutionSlot(caseID string) {
	s.caseExecMu.Lock()
	delete(s.caseRunning, caseID)
	s.caseExecMu.Unlock()
}

func splitTrimCSV(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if clean := strings.TrimSpace(part); clean != "" {
			out = append(out, clean)
		}
	}
	return out
}

func (s *Server) handleSolveCase(w http.ResponseWriter, r *http.Request) {
	caseID := strings.TrimSpace(r.PathValue("caseID"))
	if !s.allowCaseWork(w, r, caseID) {
		return
	}
	if caseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing caseID")
		return
	}
	var req struct {
		SeatID       string `json:"seat_id,omitempty"`
		SessionID    string `json:"session_id,omitempty"`
		TargetBranch string `json:"target_branch,omitempty"`
		Prompt       string `json:"prompt,omitempty"`
		ResetFresh   bool   `json:"reset_fresh,omitempty"`
	}
	if r.ContentLength != 0 {
		if !decodeRequiredJSONBody(w, r, &req) {
			return
		}
	}
	if !s.svc.HasInvestigationEngine() {
		writeJSONError(w, http.StatusServiceUnavailable, "웹 실행 엔진이 비활성 상태입니다 (nerv-web -enable-execution 옵션으로 기동하세요)")
		return
	}
	if s.bgCtx == nil || s.bgCtx.Err() != nil {
		writeJSONError(w, http.StatusServiceUnavailable, "서버가 종료 중입니다")
		return
	}
	cLoaded, lErr := s.svc.LoadCase(r.Context(), caseID)
	if lErr != nil || cLoaded == nil {
		writeJSONError(w, http.StatusNotFound, fmt.Sprintf("케이스 %q를 찾을 수 없습니다", caseID))
		return
	}
	solveReq := app.AutonomousSolveRequest{
		CaseID:       caseID,
		SeatID:       strings.TrimSpace(req.SeatID),
		SessionID:    strings.TrimSpace(req.SessionID),
		TargetBranch: strings.TrimSpace(req.TargetBranch),
		Prompt:       strings.TrimSpace(req.Prompt),
		ResetFresh:   req.ResetFresh,
	}
	if wsID := r.Header.Get("X-Nerv-Workspace"); wsID != "" {
		seat := solveReq.SeatID
		if seat == "" {
			seat = cLoaded.AssignedSeat
		}
		if seat == cLoaded.AssignedSeat && (solveReq.SessionID == "" || solveReq.SessionID == cLoaded.AssignedSession) && cLoaded.AssignedSession != "" && !s.workspaceSessionAccessible(r, wsID, seat, cLoaded.AssignedSession) {
			writeJSONError(w, 409, "case session is unavailable to this user")
			return
		}
		if seat != cLoaded.AssignedSeat || solveReq.SessionID != "" && solveReq.SessionID != cLoaded.AssignedSession {
			solveReq.SessionID = workspaceCaseSession(wsID, seat, solveReq.SessionID)
		}
	}
	requestID, queued, queuePos, accepted := s.enqueueOrDispatchSolve(cLoaded, solveReq)
	if !accepted {
		writeJSONError(w, http.StatusConflict, "해당 케이스에서 이미 에이전트 작업이 실행 중이거나 대기열에 등록되어 있습니다")
		return
	}

	s.broadcastSSE(zone.Secure)
	if cLoaded.Zone == zone.Open {
		s.broadcastSSE(zone.Open)
	}
	status := "accepted"
	if queued {
		status = "queued"
	}
	resp := map[string]any{
		"case_id":    caseID,
		"seat_id":    solveReq.SeatID,
		"session_id": solveReq.SessionID,
		"status":     status,
		"queued":     queued,
		"request_id": requestID,
		"async":      true,
	}
	if queuePos > 0 {
		resp["queue_position"] = queuePos
	}
	writeNoStoreJSON(w, http.StatusAccepted, resp)
}

func (s *Server) handleArchiveCase(w http.ResponseWriter, r *http.Request) {
	caseID := strings.TrimSpace(r.PathValue("caseID"))
	if !s.allowCaseWork(w, r, caseID) {
		return
	}
	if caseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing caseID")
		return
	}
	var req struct {
		Archived *bool `json:"archived"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	target := true
	if req.Archived != nil {
		target = *req.Archived
	}
	if target {
		s.cancelQueuedCaseSolve(caseID)
	}
	meta, err := s.svc.SetCaseArchived(r.Context(), caseID, target)
	if err != nil {
		status := http.StatusBadRequest
		if strings.Contains(err.Error(), "not found") {
			status = http.StatusNotFound
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	s.broadcastSSE(zone.Open)
	writeNoStoreJSON(w, http.StatusOK, meta)
}

func (s *Server) handleArchiveRelease(w http.ResponseWriter, r *http.Request) {
	releaseID := strings.TrimSpace(r.PathValue("releaseID"))
	if releaseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing releaseID")
		return
	}
	var req struct {
		Archived *bool `json:"archived"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	target := true
	if req.Archived != nil {
		target = *req.Archived
	}
	meta, err := s.svc.SetReleaseArchived(r.Context(), releaseID, target)
	if err != nil {
		status := http.StatusBadRequest
		if strings.Contains(err.Error(), "not found") {
			status = http.StatusNotFound
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	s.broadcastSSE(zone.Open)
	writeNoStoreJSON(w, http.StatusOK, meta)
}

func (s *Server) handleRequestProtectedPaths(w http.ResponseWriter, r *http.Request) {
	caseID := strings.TrimSpace(r.PathValue("caseID"))
	if !s.allowCaseWork(w, r, caseID) {
		return
	}
	if caseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing caseID")
		return
	}
	var req struct {
		Reason string `json:"reason"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	dec, err := s.svc.RequestProtectedPathsApproval(r.Context(), caseID, req.Reason)
	if err != nil {
		status := http.StatusBadRequest
		if strings.Contains(err.Error(), "not found") {
			status = http.StatusNotFound
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	writeNoStoreJSON(w, http.StatusCreated, map[string]any{
		"case_id":     caseID,
		"decision_id": dec.DecisionID,
		"resolved":    dec.Resolved,
	})
}

func (s *Server) handleArchiveCompletedCases(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Zone string `json:"zone"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	targetZone := zone.Secure
	if strings.TrimSpace(req.Zone) == "open" {
		targetZone = zone.Open
	}
	var count int
	var err error
	if wsID := strings.TrimSpace(r.Header.Get("X-Nerv-Workspace")); wsID != "" {
		authZ, ok := s.authorizeZoneParam(w, r)
		if !ok {
			return
		}
		targetZone = authZ
		caseIDs, lErr := s.store.ListCases(r.Context())
		if lErr != nil {
			writeJSONError(w, http.StatusInternalServerError, lErr.Error())
			return
		}
		for _, cid := range caseIDs {
			c, cErr := s.svc.LoadCase(r.Context(), cid)
			if cErr != nil || c == nil || c.WorkspaceID != wsID {
				continue
			}
			if targetZone == zone.Open && c.Zone != zone.Open {
				continue
			}
			if s.svc.GetCaseArchive(c.ID, targetZone, c.Zone).Archived || !app.CanArchiveCase(c, false) {
				continue
			}
			if _, aErr := s.svc.SetCaseArchived(r.Context(), c.ID, true); aErr == nil {
				count++
			}
		}
	} else {
		count, err = s.svc.ArchiveCompletedCases(r.Context(), targetZone)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	s.broadcastSSE(zone.Secure)
	if targetZone == zone.Open {
		s.broadcastSSE(zone.Open)
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"zone":  targetZone,
		"count": count,
	})
}

func (s *Server) handleUpdateCaseSteps(w http.ResponseWriter, r *http.Request) {
	caseID := strings.TrimSpace(r.PathValue("caseID"))
	if !s.allowCaseWork(w, r, caseID) {
		return
	}
	if caseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing caseID")
		return
	}
	var req struct {
		Steps []app.CaseStep `json:"steps"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	c, err := s.svc.LoadCase(r.Context(), caseID)
	if err != nil || c == nil {
		writeJSONError(w, http.StatusNotFound, "case not found")
		return
	}
	saved, err := s.svc.SaveCaseSteps(c.ID, c.Zone, req.Steps)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	if c.Zone == zone.Open {
		s.broadcastSSE(zone.Open)
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"case_id": c.ID,
		"steps":   saved,
	})
}

func (s *Server) handlePlanCaseSteps(w http.ResponseWriter, r *http.Request) {
	caseID := strings.TrimSpace(r.PathValue("caseID"))
	if !s.allowCaseWork(w, r, caseID) {
		return
	}
	if caseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing caseID")
		return
	}
	var req struct {
		SeatID    string `json:"seat_id,omitempty"`
		SessionID string `json:"session_id,omitempty"`
	}
	if err := decodeOptionalJSONBody(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	res, err := s.svc.PlanCaseSteps(r.Context(), app.PlanCaseStepsRequest{
		CaseID:    caseID,
		SeatID:    req.SeatID,
		SessionID: req.SessionID,
	})
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	writeNoStoreJSON(w, http.StatusOK, res)
}

func (s *Server) handleInvestigateCase(w http.ResponseWriter, r *http.Request) {
	caseID := strings.TrimSpace(r.PathValue("caseID"))
	if !s.allowCaseWork(w, r, caseID) {
		return
	}
	if caseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing caseID")
		return
	}
	var req struct {
		SeatID      string   `json:"seat_id"`
		SessionID   string   `json:"session_id,omitempty"`
		Question    string   `json:"question"`
		HubInputs   []string `json:"hub_inputs,omitempty"`
		BaseRef     string   `json:"base_ref,omitempty"`
		EvidenceRef string   `json:"evidence_ref,omitempty"`
		CostUSD     float64  `json:"cost_usd,omitempty"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.SeatID) == "" || strings.TrimSpace(req.Question) == "" {
		writeJSONError(w, http.StatusBadRequest, "seat_id and question are required")
		return
	}
	if !s.svc.HasInvestigationEngine() {
		writeJSONError(w, http.StatusServiceUnavailable, "웹 실행 엔진이 비활성 상태입니다 (nerv-web -enable-execution 옵션으로 기동하거나 nerv case investigate를 사용하세요)")
		return
	}
	if !s.acquireCaseExecutionSlot(caseID) {
		writeJSONError(w, http.StatusConflict, "해당 케이스에서 다른 조사 또는 실행 작업이 이미 진행 중입니다")
		return
	}
	defer s.releaseCaseExecutionSlot(caseID)

	res, err := s.svc.InvestigateCase(r.Context(), app.InvestigateRequest{
		CaseID:      caseID,
		SeatID:      strings.TrimSpace(req.SeatID),
		SessionID:   strings.TrimSpace(req.SessionID),
		Question:    strings.TrimSpace(req.Question),
		HubInputs:   req.HubInputs,
		BaseRef:     strings.TrimSpace(req.BaseRef),
		EvidenceRef: strings.TrimSpace(req.EvidenceRef),
		CostUSD:     req.CostUSD,
	})
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, app.ErrManagerInterrupted) {
			status = http.StatusConflict
		} else if errors.Is(err, app.ErrEngineNotConfigured) {
			status = http.StatusServiceUnavailable
		} else if errors.Is(err, app.ErrTierForbidsOpenZone) || errors.Is(err, zone.ErrZoneWriteDownDenied) {
			status = http.StatusForbidden
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	s.broadcastSSE(zone.Open)
	writeNoStoreJSON(w, http.StatusOK, res)
}

func (s *Server) handleSubmitCasePact(w http.ResponseWriter, r *http.Request) {
	caseID := strings.TrimSpace(r.PathValue("caseID"))
	if caseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing caseID")
		return
	}
	var req struct {
		Pact       pact.Pact `json:"pact"`
		DecisionID string    `json:"decision_id,omitempty"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	sum, decID, err := s.svc.SubmitCasePact(r.Context(), caseID, req.Pact, req.DecisionID)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, app.ErrTierForbidsOpenZone) {
			status = http.StatusForbidden
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	s.broadcastSSE(zone.Open)
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"submitted":   true,
		"case_id":     caseID,
		"pact_id":     req.Pact.PactID,
		"pact_sha256": sum,
		"decision_id": decID,
	})
}

func (s *Server) handleRatifyCasePact(w http.ResponseWriter, r *http.Request) {
	caseID := strings.TrimSpace(r.PathValue("caseID"))
	if caseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing caseID")
		return
	}
	var req struct {
		DecisionID string     `json:"decision_id,omitempty"`
		Pact       *pact.Pact `json:"pact,omitempty"`
	}
	if err := decodeOptionalJSONBody(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	sha, err := s.svc.RatifyCasePact(r.Context(), caseID, s.webActorID(r), req.DecisionID, req.Pact)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, app.ErrRatifyDecisionRequired) || errors.Is(err, app.ErrTierForbidsOpenZone) {
			status = http.StatusForbidden
		} else if errors.Is(err, app.ErrPactIntegrityMismatch) {
			status = http.StatusConflict
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	s.broadcastSSE(zone.Open)
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"ratified":    true,
		"case_id":     caseID,
		"pact_sha256": sha,
	})
}

func (s *Server) handleRunCase(w http.ResponseWriter, r *http.Request) {
	caseID := strings.TrimSpace(r.PathValue("caseID"))
	if !s.allowCaseWork(w, r, caseID) {
		return
	}
	if caseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing caseID")
		return
	}
	var req struct {
		TargetBranch         string `json:"target_branch,omitempty"`
		SessionID            string `json:"session_id,omitempty"`
		DefaultVerifier      string `json:"default_verifier,omitempty"`
		MaxParallelCells     int    `json:"max_parallel_cells,omitempty"`
		AllowSameModelVerify bool   `json:"allow_same_model_verify,omitempty"`
	}
	if err := decodeOptionalJSONBody(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	if !s.svc.HasExecutionEngine() {
		writeJSONError(w, http.StatusServiceUnavailable, "웹 실행 엔진이 비활성 상태입니다 (nerv-web -enable-execution 옵션으로 기동하거나 nerv case run을 사용하세요)")
		return
	}
	if !s.acquireCaseExecutionSlot(caseID) {
		writeJSONError(w, http.StatusConflict, "해당 케이스에서 다른 조사 또는 실행 작업이 이미 진행 중입니다")
		return
	}
	defer s.releaseCaseExecutionSlot(caseID)

	p, expectedSHA, err := s.svc.LoadRatifiedPact(r.Context(), caseID)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	branch := strings.TrimSpace(req.TargetBranch)
	if branch == "" {
		repoHint := ""
		if len(p.Tasks) > 0 {
			if seatsMap, sErr := s.svc.ListSeats(r.Context(), zone.Secure); sErr == nil {
				if st, ok := seatsMap[p.Tasks[0].Seat]; ok {
					repoHint = st.RepoID
				}
			}
		}
		branch = s.svc.ResolveDefaultBranchForRepo(repoHint)
	}
	defVer := strings.TrimSpace(req.DefaultVerifier)
	autoRotate := false
	if defVer == "" {
		defVer = "claude"
		autoRotate = true
	}
	sum, err := s.svc.ExecutePact(r.Context(), p, expectedSHA, app.ExecuteOptions{
		TargetBranch:         branch,
		DefaultSessionID:     strings.TrimSpace(req.SessionID),
		DefaultVerifier:      defVer,
		AutoRotateVerifier:   autoRotate,
		AllowSameModelVerify: req.AllowSameModelVerify,
		MaxParallelCells:     req.MaxParallelCells,
	})
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, app.ErrManagerInterrupted) {
			status = http.StatusConflict
		} else if errors.Is(err, app.ErrEngineNotConfigured) {
			status = http.StatusServiceUnavailable
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	s.broadcastSSE(zone.Open)
	writeNoStoreJSON(w, http.StatusOK, sum)
}

func (s *Server) handleSteerCase(w http.ResponseWriter, r *http.Request) {
	caseID := strings.TrimSpace(r.PathValue("caseID"))
	if !s.allowCaseWork(w, r, caseID) {
		return
	}
	if caseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing caseID")
		return
	}
	var req struct {
		RunID        string `json:"run_id,omitempty"`
		SeatID       string `json:"seat_id,omitempty"`
		SessionID    string `json:"session_id,omitempty"`
		Action       string `json:"action"` // "nudge" | "interrupt" | "interrupt_and_steer"
		Directive    string `json:"directive,omitempty"`
		PinToDossier bool   `json:"pin_to_dossier,omitempty"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	if ws := r.Header.Get("X-Nerv-Workspace"); ws != "" {
		c, err := s.svc.LoadCase(r.Context(), caseID)
		if err != nil || c == nil {
			writeJSONError(w, 404, "case unavailable")
			return
		}
		seat := strings.TrimSpace(req.SeatID)
		if seat == "" {
			seat = c.AssignedSeat
		}
		for _, binding := range []struct{ seat, session string }{{seat, strings.TrimSpace(req.SessionID)}, {c.AssignedSeat, c.AssignedSession}} {
			if binding.session != "" && !s.workspaceSessionAccessible(r, ws, binding.seat, binding.session) {
				writeJSONError(w, 409, "case session is unavailable to this user")
				return
			}
		}
	}
	// A dock nudge names the exact run the operator was watching. Reject a stale
	// selection before queuing a directive for its case and session.
	if req.RunID != "" {
		if req.Action != "nudge" || req.SeatID == "" || req.SessionID == "" {
			writeJSONError(w, http.StatusBadRequest, "a targeted nudge requires a seat and session")
			return
		}
		z, ok := s.authorizeZoneParam(w, r)
		if !ok {
			return
		}
		if !slices.ContainsFunc(s.svc.ListActiveRuns(z), func(run app.ActiveRunInfo) bool {
			return run.RunID == req.RunID && run.CaseID == caseID && run.SeatID == req.SeatID && run.SessionID == req.SessionID
		}) {
			writeJSONError(w, http.StatusConflict, "the selected case run is no longer active")
			return
		}
	}
	var priorExecution caseExecutionKind
	if req.Action == "interrupt" || req.Action == "interrupt_and_steer" {
		priorExecution = s.cancelQueuedCaseSolve(caseID)
	}
	res, err := s.svc.SteerCase(r.Context(), app.SteerCaseRequest{
		RequireActiveRun: req.RunID != "",
		CaseID:           caseID,
		RunID:            req.RunID,
		SeatID:           req.SeatID,
		SessionID:        req.SessionID,
		Action:           req.Action,
		Directive:        req.Directive,
		PinToDossier:     req.PinToDossier,
	})
	if err != nil {
		status := http.StatusBadRequest
		switch {
		case errors.Is(err, app.ErrTierForbidsOpenZone) || errors.Is(err, zone.ErrZoneWriteDownDenied):
			status = http.StatusForbidden
		case errors.Is(err, app.ErrCaseFinalized), errors.Is(err, app.ErrSteeringRunEnded):
			status = http.StatusConflict
		case errors.Is(err, app.ErrInterruptUnconfirmed):
			status = http.StatusGatewayTimeout
		case strings.Contains(err.Error(), "not found") || strings.Contains(err.Error(), "not provisioned"):
			status = http.StatusNotFound
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	if res.Entry.Zone == zone.Open {
		s.broadcastSSE(zone.Open)
	}
	// An explicit steer can also start an idle case. A manual investigation or Pact run
	// keeps its own execution path, including when another process owns the run.
	resumeSolve := priorExecution == caseAutonomousSolve || (priorExecution == caseIdle && res.InterruptedCount == 0)
	if req.Action == "interrupt_and_steer" && resumeSolve && res.ResultingState == caseflow.Coordinating {
		// Immediately resume execution with the newly recorded steering directive once the interrupted slot frees.
		go func(cid, seatID, sessID string) {
			bgCtx := s.bgCtx
			if bgCtx == nil {
				bgCtx = context.Background()
			}
			deadline := time.Now().Add(4 * time.Second)
			for time.Now().Before(deadline) {
				if bgCtx.Err() != nil {
					return
				}
				c, lErr := s.svc.LoadCase(bgCtx, cid)
				if lErr != nil || c == nil || c.Aborted {
					return
				}
				_, _, _, accepted := s.enqueueOrDispatchSolve(c, app.AutonomousSolveRequest{
					CaseID:    cid,
					SeatID:    seatID,
					SessionID: sessID,
				})
				if accepted {
					s.broadcastSSE(zone.Secure)
					if c.Zone == zone.Open {
						s.broadcastSSE(zone.Open)
					}
					return
				}
				time.Sleep(150 * time.Millisecond)
			}
		}(caseID, res.Entry.SeatID, res.Entry.SessionID)
	}
	writeNoStoreJSON(w, http.StatusOK, res)
}

func (s *Server) handleRequestDeclassify(w http.ResponseWriter, r *http.Request) {
	var req struct {
		CaseID     string `json:"case_id"`
		DecisionID string `json:"decision_id,omitempty"`
		SourceURI  string `json:"source_uri"`
		Summary    string `json:"summary"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	caseID := strings.TrimSpace(req.CaseID)
	srcURI := strings.TrimSpace(req.SourceURI)
	summary := strings.TrimSpace(req.Summary)
	if caseID == "" || srcURI == "" || summary == "" {
		writeJSONError(w, http.StatusBadRequest, "case_id, source_uri, and summary are required")
		return
	}
	decID := strings.TrimSpace(req.DecisionID)
	if decID == "" {
		sum := sha256.Sum256([]byte(caseID + "|" + srcURI + "|" + summary))
		decID = "dec_declass_" + hex.EncodeToString(sum[:])[:8]
	}
	rec, err := s.svc.RequestDeclassification(r.Context(), caseID, decID, srcURI, summary)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, app.ErrTierForbidsOpenZone) {
			status = http.StatusForbidden
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	if !rec.Passed {
		writeNoStoreJSON(w, http.StatusUnprocessableEntity, map[string]any{
			"passed":   false,
			"findings": rec.Findings,
			"error":    "반출 스캐너 차단: " + strings.Join(rec.Findings, "; "),
		})
		return
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"passed":        true,
		"decision_id":   decID,
		"checked_rules": rec.CheckedRules,
	})
}

func (s *Server) handleTriageIssues(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Handling        string    `json:"handling"`
		Mode            string    `json:"mode"` // "bundle_new_case" | "assign_existing_case"
		IssueIDs        []string  `json:"issue_ids"`
		CaseID          string    `json:"case_id"`
		Goal            string    `json:"goal,omitempty"`
		Details         string    `json:"details,omitempty"`
		AssignedSeat    string    `json:"assigned_seat,omitempty"`
		SessionID       string    `json:"session_id,omitempty"`
		AssignedSession string    `json:"assigned_session,omitempty"`
		Zone            zone.Zone `json:"zone,omitempty"`
		MaxMinutes      int       `json:"max_minutes,omitempty"`
		MaxCostUSD      float64   `json:"max_cost_usd,omitempty"`
		AutoInvestigate bool      `json:"auto_investigate,omitempty"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	switch mode {
	case "set_handling":
		if len(req.IssueIDs) != 1 {
			writeJSONError(w, http.StatusBadRequest, "one issue is required")
			return
		}
		z, err := s.svc.SetIssueHandling(r.Context(), req.IssueIDs[0], req.Handling)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.broadcastSSE(zone.Secure)
		if z == zone.Open {
			s.broadcastSSE(zone.Open)
		}
		writeNoStoreJSON(w, http.StatusOK, map[string]string{"mode": mode})
	case "bundle_new_case", "bundle":
		bundleSess := strings.TrimSpace(req.SessionID)
		if bundleSess == "" {
			bundleSess = strings.TrimSpace(req.AssignedSession)
		}
		c, updated, err := s.svc.BundleIssuesIntoNewCaseWithSession(
			r.Context(), req.IssueIDs, req.CaseID, req.Goal, req.Details, req.AssignedSeat, bundleSess, req.Zone, req.MaxMinutes, req.MaxCostUSD,
		)
		if err != nil {
			status := http.StatusBadRequest
			if errors.Is(err, app.ErrTierForbidsOpenZone) || errors.Is(err, zone.ErrZoneWriteDownDenied) {
				status = http.StatusForbidden
			} else if errors.Is(err, app.ErrCaseAlreadyExists) || errors.Is(err, app.ErrIssueAlreadyFinalized) {
				status = http.StatusConflict
			} else if errors.Is(err, app.ErrIssueNotFound) {
				status = http.StatusNotFound
			}
			writeJSONError(w, status, err.Error())
			return
		}
		if req.AutoInvestigate {
			s.startAutoInvestigationIfIdle(c.ID)
		}
		s.broadcastSSE(zone.Secure)
		s.broadcastSSE(zone.Open)
		writeNoStoreJSON(w, http.StatusCreated, map[string]any{
			"mode":    "bundle_new_case",
			"case":    c,
			"issues":  updated,
			"count":   len(updated),
			"case_id": c.ID,
		})

	case "assign_existing_case", "assign":
		updated, err := s.svc.AssignIssuesToCase(r.Context(), req.IssueIDs, req.CaseID)
		if err != nil {
			status := http.StatusBadRequest
			if errors.Is(err, app.ErrTierForbidsOpenZone) || errors.Is(err, zone.ErrZoneWriteDownDenied) {
				status = http.StatusForbidden
			} else if errors.Is(err, app.ErrIssueAlreadyFinalized) {
				status = http.StatusConflict
			} else if errors.Is(err, app.ErrIssueNotFound) || strings.Contains(err.Error(), "not found") {
				status = http.StatusNotFound
			}
			writeJSONError(w, status, err.Error())
			return
		}
		s.broadcastSSE(zone.Secure)
		s.broadcastSSE(zone.Open)
		writeNoStoreJSON(w, http.StatusOK, map[string]any{
			"mode":    "assign_existing_case",
			"case_id": strings.TrimSpace(req.CaseID),
			"issues":  updated,
			"count":   len(updated),
		})

	default:
		writeJSONError(w, http.StatusBadRequest, "invalid triage mode (want bundle_new_case or assign_existing_case)")
	}
}

func (s *Server) handleProposeIssues(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IssueIDs []string `json:"issue_ids,omitempty"`
	}
	if err := decodeOptionalJSONBody(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	var cleanIDs []string
	for _, raw := range req.IssueIDs {
		if trimmed := strings.TrimSpace(raw); trimmed != "" {
			cleanIDs = append(cleanIDs, trimmed)
		}
	}
	if len(cleanIDs) > 0 {
		c, dec, err := s.svc.ProposeCaseForIssues(r.Context(), cleanIDs)
		if err != nil {
			status := http.StatusBadRequest
			if errors.Is(err, app.ErrTierForbidsOpenZone) || errors.Is(err, zone.ErrZoneWriteDownDenied) {
				status = http.StatusForbidden
			} else if errors.Is(err, app.ErrIssueAlreadyFinalized) {
				status = http.StatusConflict
			} else if errors.Is(err, app.ErrIssueNotFound) {
				status = http.StatusNotFound
			}
			writeJSONError(w, status, err.Error())
			return
		}
		s.broadcastSSE(zone.Secure)
		if c != nil && c.Zone == zone.Open {
			s.broadcastSSE(zone.Open)
		}
		writeNoStoreJSON(w, http.StatusCreated, map[string]any{
			"proposed":    true,
			"count":       1,
			"case_id":     c.ID,
			"decision_id": dec.DecisionID,
			"case_ids":    []string{c.ID},
		})
		return
	}
	createdIDs, err := s.svc.ProposeCasesForUnlinkedIssues(r.Context())
	if err != nil && len(createdIDs) == 0 {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(createdIDs) > 0 {
		s.broadcastSSE(zone.Secure)
		s.broadcastSSE(zone.Open)
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"proposed": len(createdIDs) > 0,
		"count":    len(createdIDs),
		"case_ids": createdIDs,
	})
}

func (s *Server) handleCloseIssue(w http.ResponseWriter, r *http.Request) {
	issueID := strings.TrimSpace(r.PathValue("issueID"))
	if issueID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing issueID")
		return
	}
	var req struct {
		SeatID       string `json:"seat_id,omitempty"`
		Resolution   string `json:"resolution"`
		Comment      string `json:"comment,omitempty"`
		PushExternal bool   `json:"push_external,omitempty"`
		Connector    string `json:"connector,omitempty"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	res, err := s.svc.CloseIssueWithAgentComment(r.Context(), app.CloseIssueRequest{
		IssueID:      issueID,
		SeatID:       req.SeatID,
		Resolution:   req.Resolution,
		Comment:      req.Comment,
		PushExternal: req.PushExternal,
		Connector:    req.Connector,
	})
	if err != nil {
		status := http.StatusBadRequest
		switch {
		case errors.Is(err, app.ErrOutboundCommentBlocked) || errors.Is(err, app.ErrConnectorCannotCloseIssue):
			status = http.StatusUnprocessableEntity
		case errors.Is(err, app.ErrTierForbidsOpenZone) ||
			errors.Is(err, app.ErrTierForbidsExternalConnect) ||
			errors.Is(err, app.ErrSecurePublicPushBlocked) ||
			errors.Is(err, zone.ErrZoneWriteDownDenied):
			status = http.StatusForbidden
		case errors.Is(err, app.ErrIssueAlreadyFinalized) || errors.Is(err, app.ErrIssueVerificationRequired):
			status = http.StatusConflict
		case errors.Is(err, app.ErrIssueNotFound) || strings.Contains(err.Error(), "not provisioned"):
			status = http.StatusNotFound
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	if res.Issue.Zone == zone.Open {
		s.broadcastSSE(zone.Open)
	}
	writeNoStoreJSON(w, http.StatusOK, res)
}

func (s *Server) handleAskSeat(w http.ResponseWriter, r *http.Request) {
	seatID := strings.TrimSpace(r.PathValue("seatID"))
	if seatID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing seatID")
		return
	}
	var req struct {
		Conversation string `json:"conversation,omitempty"`
		CaseID       string `json:"case_id,omitempty"`
		RequestID    string `json:"request_id,omitempty"`
		SessionID    string `json:"session_id,omitempty"`
		Question     string `json:"question"`
		Context      *struct {
			Page              string `json:"page,omitempty"`
			Path              string `json:"path,omitempty"`
			Zone              string `json:"zone,omitempty"`
			WorkspaceID       string `json:"workspace_id,omitempty"`
			FocusedKind       string `json:"focused_kind,omitempty"`
			FocusedID         string `json:"focused_id,omitempty"`
			FocusedLabel      string `json:"focused_label,omitempty"`
			LastChangeTarget  string `json:"last_change_target,omitempty"`
			LastChangeSummary string `json:"last_change_summary,omitempty"`
		} `json:"context,omitempty"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	wsID := strings.TrimSpace(r.Header.Get("X-Nerv-Workspace"))
	askCtx := r.Context() // serveWorkspace binds the authenticated workspace and role.
	if wsID != "" {
		ws, ok := s.svc.Workspace(wsID)
		seats, err := s.svc.ListSeats(askCtx, zone.Secure)
		st := seats[seatID]
		inWS := ok && err == nil && st.Zone == zone.Secure && slices.Contains(ws.Seats, seatID)
		isPlanner := inWS && slices.ContainsFunc(s.svc.ListProjects(zone.Secure), func(p delivery.Project) bool {
			return p.WorkspaceID == wsID && p.Zone == zone.Secure && p.RepoID == st.RepoID && p.DefaultPlannerSeat == seatID
		})
		if !(inWS && (req.Context != nil || isPlanner)) {
			writeJSONError(w, 403, "planner outside workspace")
			return
		}
	}
	if req.RequestID != "" && !workspace.ValidID(req.RequestID) {
		writeJSONError(w, http.StatusBadRequest, "invalid request_id")
		return
	}
	if wsID != "" {
		primary := workspace.SeatSessionID(wsID, seatID)
		switch req.Conversation {
		case "", "private": // Older clients only offered private direct chat.
			req.SessionID = userDockSessionID(r, wsID)
		case "workspace":
			req.SessionID = primary
		case "case":
			c, err := s.svc.LoadCase(askCtx, req.CaseID)
			if err != nil || c == nil || c.WorkspaceID != wsID || c.Zone != zone.Secure || c.AssignedSeat != seatID {
				writeJSONError(w, 404, "case conversation unavailable")
				return
			}
			bound := c.AssignedSession
			if !s.workspaceSessionAccessible(r, wsID, seatID, bound) {
				writeJSONError(w, 409, "legacy session has no workspace ownership binding")
				return
			}
			if req.SessionID != "" && req.SessionID != bound {
				writeJSONError(w, 409, "assigned session changed")
				return
			}
			req.SessionID = bound
		default:
			writeJSONError(w, 400, "unknown conversation")
			return
		}
	} else if req.Context != nil && strings.TrimSpace(req.CaseID) == "" && (req.Conversation == "" || req.Conversation == "private") && (strings.TrimSpace(req.SessionID) == "" || strings.TrimSpace(req.SessionID) == "default") {
		// Isolate general node-mode dock consultations from autonomous case runs on the "default" session.
		req.SessionID = userDockSessionID(r, "")
	}
	question := strings.TrimSpace(req.Question)
	if req.Context != nil {
		var ctxLines []string
		if p := strings.TrimSpace(req.Context.Page); p != "" {
			ctxLines = append(ctxLines, "현재 화면: "+p+" ("+strings.TrimSpace(req.Context.Path)+")")
		}
		if z := strings.TrimSpace(req.Context.Zone); z != "" {
			ctxLines = append(ctxLines, "구역: "+z)
		}
		if wsID != "" {
			ctxLines = append(ctxLines, "워크스페이스: "+wsID)
		}
		if fid := strings.TrimSpace(req.Context.FocusedID); fid != "" {
			lbl := strings.TrimSpace(req.Context.FocusedLabel)
			if lbl != "" && lbl != fid {
				ctxLines = append(ctxLines, "가리키는 항목: "+fid+" ("+lbl+")")
			} else {
				ctxLines = append(ctxLines, "가리키는 항목: "+fid)
			}
			if kind := strings.TrimSpace(req.Context.FocusedKind); kind != "" {
				ctxLines = append(ctxLines, "항목 유형: "+kind)
			}
		}
		if lct := strings.TrimSpace(req.Context.LastChangeTarget); lct != "" {
			lcs := strings.TrimSpace(req.Context.LastChangeSummary)
			if lcs != "" {
				ctxLines = append(ctxLines, "직전 변경 항목: "+lct+" ("+lcs+")")
			} else {
				ctxLines = append(ctxLines, "직전 변경 항목: "+lct)
			}
		}
		if len(ctxLines) > 0 {
			question = "[콘솔 맥락]\n" + strings.Join(ctxLines, " | ") +
				"\n\n[사용자 요청]\n" + question
		}
	}
	inq, err := s.svc.AskSeatFromDock(askCtx, zone.Secure, seatID, req.SessionID, question, req.RequestID)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, app.ErrTierForbidsOpenZone) || errors.Is(err, zone.ErrZoneWriteDownDenied) {
			status = http.StatusForbidden
		} else if strings.Contains(err.Error(), "not provisioned") {
			status = http.StatusNotFound
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	if inq.Zone == zone.Open {
		s.broadcastSSE(zone.Open)
	}
	writeNoStoreJSON(w, http.StatusOK, inq)
}

func (s *Server) handleCancelSeatRun(w http.ResponseWriter, r *http.Request) {
	seatID := strings.TrimSpace(r.PathValue("seatID"))
	if seatID == "" {
		writeJSONError(w, http.StatusBadRequest, "seatID is required")
		return
	}
	var req struct {
		RunID     string `json:"run_id,omitempty"`
		RequestID string `json:"request_id,omitempty"`
		SessionID string `json:"session_id,omitempty"`
	}
	if err := decodeOptionalJSONBody(w, r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.RequestID != "" && !workspace.ValidID(req.RequestID) {
		writeJSONError(w, http.StatusBadRequest, "invalid request_id")
		return
	}
	wsID := strings.TrimSpace(r.Header.Get("X-Nerv-Workspace"))
	var allowedPrivate string
	if wsID != "" {
		ws, ok := s.svc.Workspace(wsID)
		seats, err := s.svc.ListSeats(r.Context(), zone.Secure)
		st := seats[seatID]
		if !(ok && err == nil && st.Zone == zone.Secure && slices.Contains(ws.Seats, seatID)) {
			writeJSONError(w, http.StatusForbidden, "seat outside workspace")
			return
		}
		allowedPrivate = userDockSessionID(r, wsID)
	}
	res, err := s.svc.CancelSeatRun(r.Context(), zone.Secure, app.CancelSeatRunRequest{
		SeatID:                seatID,
		RunID:                 req.RunID,
		RequestID:             req.RequestID,
		SessionID:             req.SessionID,
		WorkspaceID:           wsID,
		AllowedPrivateSession: allowedPrivate,
	})
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, app.ErrTierForbidsOpenZone) || errors.Is(err, zone.ErrZoneWriteDownDenied) {
			status = http.StatusForbidden
		} else if errors.Is(err, app.ErrInterruptUnconfirmed) {
			status = http.StatusConflict
		} else if strings.Contains(err.Error(), "not provisioned") {
			status = http.StatusNotFound
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	writeNoStoreJSON(w, http.StatusOK, res)
}

func (s *Server) handlePlanRelease(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ProjectID         string                   `json:"project_id,omitempty"`
		TargetIDs         []string                 `json:"target_ids,omitempty"`
		StageStrategies   map[string]string        `json:"stage_strategies,omitempty"`
		TargetRepoID      string                   `json:"target_repo_id,omitempty"`
		ReleaseID         string                   `json:"release_id"`
		Version           string                   `json:"version"`
		Title             string                   `json:"title"`
		Zone              zone.Zone                `json:"zone,omitempty"`
		FreezeDate        string                   `json:"freeze_date,omitempty"`
		ReleaseDate       string                   `json:"release_date,omitempty"`
		Environment       string                   `json:"environment,omitempty"`
		Strategy          string                   `json:"strategy,omitempty"`
		RollbackRef       string                            `json:"rollback_ref,omitempty"`
		CandidateSHA      string                            `json:"candidate_sha,omitempty"`
		Candidates        []delivery.ReleaseCandidateTarget `json:"candidates,omitempty"`
		Connector         string                            `json:"connector,omitempty"`
		RequiredWorkflows []string                 `json:"required_workflows,omitempty"`
		WorkflowsCSV      string                   `json:"workflows_csv,omitempty"`
		GitOpsConnector   string                   `json:"gitops_connector,omitempty"`
		GitOpsApp         string                   `json:"gitops_app,omitempty"`
		CanaryConnector   string                   `json:"canary_connector,omitempty"`
		CanaryWindow      string                   `json:"canary_window,omitempty"`
		IncludedCases     []string                 `json:"included_cases,omitempty"`
		CasesCSV          string                   `json:"cases_csv,omitempty"`
		IncludedIssues    []string                   `json:"included_issues,omitempty"`
		IssuesCSV         string                     `json:"issues_csv,omitempty"`
		PinnedPRs         []delivery.PinnedReleasePR `json:"pinned_prs,omitempty"`
		DeployCaseID      string                     `json:"deploy_case_id,omitempty"`
		DeployDecisionID  string                   `json:"deploy_decision_id,omitempty"`
		TestPlanReview    *delivery.TestPlanReview `json:"test_plan_review,omitempty"`
		TestSchedule      []delivery.TestMilestone `json:"test_schedule,omitempty"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	relID := strings.TrimSpace(req.ReleaseID)
	ver := strings.TrimSpace(req.Version)
	title := strings.TrimSpace(req.Title)
	if relID == "" || ver == "" || title == "" {
		writeJSONError(w, http.StatusBadRequest, "release_id, version, and title are required")
		return
	}
	relZone := req.Zone
	if relZone == "" {
		relZone = zone.Secure
	}
	targetRepo := strings.TrimSpace(req.TargetRepoID)
	if targetRepo != "" && !slices.Contains(s.svc.ConfiguredRepoIDs(relZone), targetRepo) {
		writeJSONError(w, http.StatusBadRequest, "unknown release target repository")
		return
	}
	relDate := strings.TrimSpace(req.ReleaseDate)
	if relDate == "" {
		relDate = time.Now().UTC().Add(48 * time.Hour).Format("2006-01-02")
	}
	freezeDate := strings.TrimSpace(req.FreezeDate)
	if freezeDate == "" {
		freezeDate = relDate
	}
	rollback := strings.TrimSpace(req.RollbackRef)
	if rollback == "" && strings.TrimSpace(req.ProjectID) == "" {
		rollback = "HEAD~1"
	}
	envName := delivery.DeployEnvironment(strings.TrimSpace(req.Environment))
	if envName == "" {
		envName = delivery.EnvProduction
	}
	strat := delivery.DeployStrategy(strings.TrimSpace(req.Strategy))
	if strat == "" && strings.TrimSpace(req.ProjectID) == "" {
		strat = delivery.StrategyRolling
	}
	wfs := slices.Clone(req.RequiredWorkflows)
	if len(wfs) == 0 && strings.TrimSpace(req.WorkflowsCSV) != "" {
		wfs = splitTrimCSV(req.WorkflowsCSV)
	}
	incCases := slices.Clone(req.IncludedCases)
	if len(incCases) == 0 && strings.TrimSpace(req.CasesCSV) != "" {
		incCases = splitTrimCSV(req.CasesCSV)
	}
	incIssues := slices.Clone(req.IncludedIssues)
	if len(incIssues) == 0 && strings.TrimSpace(req.IssuesCSV) != "" {
		incIssues = splitTrimCSV(req.IssuesCSV)
	}
	depCase := strings.TrimSpace(req.DeployCaseID)
	depDec := strings.TrimSpace(req.DeployDecisionID)
	if depCase != "" && depDec == "" {
		depDec = "dec_deploy_" + relID
	}
	schedule := req.TestSchedule
	for i := range schedule {
		if schedule[i].PlannedDate == "" {
			schedule[i].PlannedDate = relDate
		}
	}
	projID := strings.TrimSpace(req.ProjectID)
	var cleanTargets []string
	seenT := map[string]bool{}
	for _, t := range req.TargetIDs {
		t = strings.TrimSpace(t)
		if t != "" && !seenT[t] {
			seenT[t] = true
			cleanTargets = append(cleanTargets, t)
		}
	}
	if projID == "" && len(cleanTargets) > 0 {
		projID = cleanTargets[0]
	} else if projID != "" && !seenT[projID] {
		cleanTargets = append([]string{projID}, cleanTargets...)
	}
	var stageStrats map[string]delivery.DeployStrategy
	if len(req.StageStrategies) > 0 {
		stageStrats = make(map[string]delivery.DeployStrategy, len(req.StageStrategies))
		for k, v := range req.StageStrategies {
			k = strings.TrimSpace(k)
			v = strings.TrimSpace(v)
			if k != "" && v != "" {
				stageStrats[k] = delivery.DeployStrategy(v)
			}
		}
	}
	rel := delivery.Release{
		ReleaseID:       relID,
		ProjectID:       projID,
		TargetIDs:       cleanTargets,
		StageStrategies: stageStrats,
		TargetRepoID:    targetRepo,
		Version:         ver,
		Title:           title,
		Zone:            relZone,
		FreezeDate:      freezeDate,
		ReleaseDate:     relDate,
		IncludedCases:   incCases,
		IncludedIssue:   incIssues,
		PinnedPRs:       delivery.NormalizePinnedReleasePRs(req.PinnedPRs),
		TestSchedule:    schedule, TestPlanReview: req.TestPlanReview,
		Deployment: delivery.DeploymentPlan{
			Environment:       delivery.DeployEnvironment(strings.TrimSpace(req.Environment)),
			Strategy:          delivery.DeployStrategy(strings.TrimSpace(req.Strategy)),
			PlannedWindow:     relDate,
			CandidateSHA:      strings.TrimSpace(req.CandidateSHA),
			Candidates:        delivery.NormalizeReleaseCandidates(req.Candidates),
			Connector:         strings.TrimSpace(req.Connector),
			RequiredWorkflows: wfs,
			GitOpsConnector:   strings.TrimSpace(req.GitOpsConnector),
			GitOpsApp:         strings.TrimSpace(req.GitOpsApp),
			CanaryConnector:   strings.TrimSpace(req.CanaryConnector),
			CanaryWindow:      strings.TrimSpace(req.CanaryWindow),
			RollbackRef:       strings.TrimSpace(req.RollbackRef),
			DeployCaseID:      depCase,
			DeployDecisionID:  depDec,
		},
	}
	for i, m := range rel.TestSchedule {
		if m.Workflow != "" || m.Trigger != "" || m.VerifiedSHA != "" || m.WaiveDecisionID != "" || m.Status != "" && m.Status != delivery.MilestonePending {
			writeJSONError(w, 400, "new test steps must be pending; use verify_with for an automatic test")
			return
		}
		rel.TestSchedule[i].Status = delivery.MilestonePending
	}
	if id := r.Header.Get("X-Nerv-Workspace"); id != "" {
		p, ok := s.svc.GetProject(rel.ProjectID, zone.Secure)
		if !ok || p.WorkspaceID != id || p.Zone != zone.Secure || rel.Zone != zone.Secure {
			writeJSONError(w, 403, "release must reference a deployment target and cases in this workspace")
			return
		}
		rel.WorkspaceID = id
		rel.Deployment.Connector = p.CIConnector
		rel.Deployment.GitOpsConnector = p.GitOpsConnector
		rel.Deployment.GitOpsApp = p.GitOpsApp
		rel.Deployment.CanaryConnector = p.CanaryConnector
	}
	if rel.ProjectID != "" {
		if pErr := s.svc.ResolveReleaseDefaultsFromProject(r.Context(), rel.ProjectID, &rel, freezeDate, relDate); pErr != nil {
			writeJSONError(w, http.StatusBadRequest, pErr.Error())
			return
		}
	}
	if rel.Deployment.Environment == "" {
		rel.Deployment.Environment = envName
	}
	if rel.Deployment.Strategy == "" {
		rel.Deployment.Strategy = strat
	}
	if rel.Deployment.RollbackRef == "" {
		rel.Deployment.RollbackRef = rollback
	}
	artURI, err := s.svc.PlanRelease(r.Context(), rel)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, app.ErrCrossZoneIDCollision) || errors.Is(err, app.ErrTierForbidsOpenZone) {
			status = http.StatusForbidden
		} else if errors.Is(err, app.ErrReleaseAlreadyExists) {
			status = http.StatusConflict
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	if relZone == zone.Open {
		s.broadcastSSE(zone.Open)
	}
	dispatchError := ""
	if rel.ProjectID != "" {
		if err := s.svc.StartReleaseTests(r.Context(), rel.ReleaseID, false); err != nil {
			dispatchError = err.Error()
		} else {
			s.watchReleaseTests(rel.ReleaseID)
		}
	}
	writeNoStoreJSON(w, http.StatusCreated, map[string]any{
		"test_dispatch_error": dispatchError,
		"planned":             true,
		"release":             rel,
		"artifact_uri":        artURI,
	})
}

func (s *Server) handleUpdateReleasePlan(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Nerv-Workspace") == "" && s.authenticate(r) != privSecureManager {
		writeJSONError(w, http.StatusForbidden, "manager privilege required to update release plan")
		return
	}
	releaseID := strings.TrimSpace(r.PathValue("releaseID"))
	if releaseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing releaseID")
		return
	}
	var req struct {
		TestPlanReview    *delivery.TestPlanReview `json:"test_plan_review,omitempty"`
		TestSchedule      []delivery.TestMilestone `json:"test_schedule,omitempty"`
		Version           *string                  `json:"version,omitempty"`
		Title             *string                  `json:"title,omitempty"`
		FreezeDate        *string                  `json:"freeze_date,omitempty"`
		ReleaseDate       *string                  `json:"release_date,omitempty"`
		CandidateSHA      *string                           `json:"candidate_sha,omitempty"`
		Candidates        []delivery.ReleaseCandidateTarget `json:"candidates,omitempty"`
		RollbackRef       *string                           `json:"rollback_ref,omitempty"`
		Connector         *string                  `json:"connector,omitempty"`
		RequiredWorkflows []string                 `json:"required_workflows,omitempty"`
		WorkflowsCSV      *string                  `json:"workflows_csv,omitempty"`
		IncludedCases     []string                 `json:"included_cases,omitempty"`
		CasesCSV          *string                  `json:"cases_csv,omitempty"`
		IncludedIssues    []string                   `json:"included_issues,omitempty"`
		IssuesCSV         *string                    `json:"issues_csv,omitempty"`
		PinnedPRs         []delivery.PinnedReleasePR `json:"pinned_prs,omitempty"`
		DeployCaseID      *string                    `json:"deploy_case_id,omitempty"`
		ResetFromStage    string                   `json:"reset_from_stage,omitempty"`
		ResetReason       string                   `json:"reset_reason,omitempty"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	if r.Header.Get("X-Nerv-Workspace") != "" {
		req.Connector = nil // Workspace plans inherit the configured target connection.
	}
	patch := app.ReleasePlanPatch{TestPlanReview: req.TestPlanReview, TestSchedule: req.TestSchedule,
		Version:        req.Version,
		Title:          req.Title,
		FreezeDate:     req.FreezeDate,
		ReleaseDate:    req.ReleaseDate,
		CandidateSHA:   req.CandidateSHA,
		RollbackRef:    req.RollbackRef,
		Connector:      req.Connector,
		DeployCaseID:   req.DeployCaseID,
		ResetFromStage: req.ResetFromStage,
		ResetReason:    req.ResetReason,
	}
	if req.Candidates != nil {
		patch.HasCandidates = true
		patch.Candidates = req.Candidates
	}
	if req.WorkflowsCSV != nil {
		patch.HasWorkflows = true
		patch.RequiredWorkflows = splitTrimCSV(*req.WorkflowsCSV)
	} else if req.RequiredWorkflows != nil {
		patch.HasWorkflows = true
		patch.RequiredWorkflows = req.RequiredWorkflows
	}
	if req.CasesCSV != nil {
		patch.HasCases = true
		patch.IncludedCases = splitTrimCSV(*req.CasesCSV)
	} else if req.IncludedCases != nil {
		patch.HasCases = true
		patch.IncludedCases = req.IncludedCases
	}
	if req.IssuesCSV != nil {
		patch.HasIssues = true
		patch.IncludedIssues = splitTrimCSV(*req.IssuesCSV)
	} else if req.IncludedIssues != nil {
		patch.HasIssues = true
		patch.IncludedIssues = req.IncludedIssues
	}
	if req.PinnedPRs != nil {
		patch.HasPinnedPRs = true
		patch.PinnedPRs = req.PinnedPRs
	}
	updated, err := s.svc.UpdateReleasePlan(r.Context(), releaseID, patch)
	if err != nil {
		status := http.StatusBadRequest
		switch {
		case errors.Is(err, app.ErrReleaseFinalized):
			status = http.StatusConflict
		case strings.Contains(err.Error(), "not found"):
			status = http.StatusNotFound
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.invalidateReleaseExternalCache(releaseID)
	s.broadcastSSE(zone.Secure)
	if updated.Zone == zone.Open {
		s.broadcastSSE(zone.Open)
	}
	dispatchError := ""
	if strings.TrimSpace(updated.Deployment.CandidateSHA) != "" && (updated.ProjectID != "" || len(updated.TargetIDs) > 0) {
		if err := s.svc.StartReleaseTests(r.Context(), updated.ReleaseID, false); err != nil {
			dispatchError = err.Error()
		} else {
			s.watchReleaseTests(updated.ReleaseID)
		}
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{"release": updated, "test_dispatch_error": dispatchError})
}

func releaseHasActiveCITests(rel delivery.Release) bool {
	if !rel.State.CanDeploy() {
		return false
	}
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
		if m.Status == delivery.MilestonePending {
			if d, ok := rel.TestDispatchFor(m.StageID, m.Workflow); ok && (d.State == "accepted" || d.State == "sending" || d.State == "observed") && d.CandidateSHA == rel.Deployment.CandidateSHA {
				return true
			}
		}
	}
	return false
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
		const pollInterval = 15 * time.Second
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
			promotedRel, promoted, pErr := s.svc.AutoPromoteNonProdStages(promoteCtx, rel.ReleaseID, rep)
			promoteCancel()
			if pErr == nil && len(promoted) > 0 {
				rel = promotedRel
				rel.ProjectCIMilestones(rep)
				lastSig = releaseCIMilestoneSignature(rel)
				s.notifyReleaseCI(zone.Secure)
				if rel.Zone == zone.Open {
					s.notifyReleaseCI(zone.Open)
				}
			} else {
				sig := releaseCIMilestoneSignature(rel)
				if sig != lastSig {
					lastSig = sig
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

func (s *Server) handleUpdateReleaseMilestone(w http.ResponseWriter, r *http.Request) {
	releaseID := strings.TrimSpace(r.PathValue("releaseID"))
	milestoneID := strings.TrimSpace(r.PathValue("milestoneID"))
	if releaseID == "" || milestoneID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing releaseID or milestoneID")
		return
	}
	var req struct {
		Status          string                         `json:"status"`
		StageID         *string                        `json:"stage_id,omitempty"`
		OwnerSeat       *string                        `json:"owner_seat,omitempty"`
		DueDate         *string                        `json:"due_date,omitempty"`
		Labels          *[]string                      `json:"labels,omitempty"`
		AddComment      string                         `json:"add_comment,omitempty"`
		Attachments     *[]delivery.MilestoneAttachment `json:"attachments,omitempty"`
		Checklist       *[]delivery.ChecklistItem      `json:"checklist,omitempty"`
		Evidence        []delivery.TestEvidence        `json:"evidence,omitempty"`
		ArtifactURI     string                         `json:"artifact_uri,omitempty"`
		WaiveDecisionID string                         `json:"waive_decision_id,omitempty"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	var (
		rel delivery.Release
		uri string
		err error
	)
	hasMeta := req.StageID != nil || req.OwnerSeat != nil || req.DueDate != nil || req.Labels != nil || strings.TrimSpace(req.AddComment) != "" || req.Attachments != nil || req.Checklist != nil
	metaPatch := app.MilestoneMetaPatch{
		StageID:     req.StageID,
		OwnerSeat:   req.OwnerSeat,
		DueDate:     req.DueDate,
		Labels:      req.Labels,
		AddComment:  req.AddComment,
		Attachments: req.Attachments,
		Checklist:   req.Checklist,
	}
	if hasMeta && strings.TrimSpace(req.Status) == "" {
		rel, err = s.svc.UpdateReleaseMilestoneMeta(r.Context(), releaseID, milestoneID, metaPatch, s.webActorID(r))
	} else {
		var mp *app.MilestoneMetaPatch
		if hasMeta {
			mp = &metaPatch
		}
		rel, uri, err = s.svc.UpdateReleaseMilestoneWithMeta(
			r.Context(),
			releaseID,
			milestoneID,
			delivery.MilestoneStatus(strings.TrimSpace(req.Status)),
			strings.TrimSpace(req.ArtifactURI),
			strings.TrimSpace(req.WaiveDecisionID),
			s.webActorID(r),
			mp,
			req.Evidence...,
		)
	}
	if err != nil {
		status := http.StatusBadRequest
		switch {
		case errors.Is(err, app.ErrReleaseFinalized):
			status = http.StatusConflict
		case errors.Is(err, app.ErrWaiveApprovalRequired):
			status = http.StatusForbidden
		case strings.Contains(err.Error(), "not found"):
			status = http.StatusNotFound
		}
		writeJSONError(w, status, err.Error())
		return
	}
	if rel.State.CanDeploy() {
		if promotedRel, promoted, pErr := s.svc.AutoPromoteNonProdStages(r.Context(), rel.ReleaseID, nil); pErr == nil && len(promoted) > 0 {
			rel = promotedRel
			if releaseHasActiveCITests(rel) {
				s.watchReleaseTests(rel.ReleaseID)
			}
		}
	}
	s.broadcastSSE(zone.Secure)
	s.broadcastSSE(zone.Open)
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"updated":      true,
		"release":      rel,
		"artifact_uri": uri,
	})
}

var validAttachIDRe = regexp.MustCompile(`^att_[0-9a-f]{16}$`)

func (s *Server) releaseAttachmentDir(releaseID, milestoneID string) string {
	base := filepath.Join(os.TempDir(), "nerv-release-attachments")
	if strings.TrimSpace(s.configPath) != "" {
		base = filepath.Join(filepath.Dir(s.configPath), "state", "release-attachments")
	}
	cleanSeg := func(v string) string {
		var b strings.Builder
		for _, r := range strings.TrimSpace(v) {
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
				b.WriteRune(r)
			} else {
				b.WriteByte('_')
			}
		}
		res := strings.Trim(b.String(), ".")
		if res == "" {
			return "item"
		}
		return res
	}
	return filepath.Join(base, cleanSeg(releaseID), cleanSeg(milestoneID))
}

func (s *Server) handleUploadMilestoneAttachment(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Nerv-Workspace") == "" && s.authenticate(r) != privSecureManager {
		writeJSONError(w, http.StatusForbidden, "manager privilege required to upload attachment")
		return
	}
	releaseID := strings.TrimSpace(r.PathValue("releaseID"))
	milestoneID := strings.TrimSpace(r.PathValue("milestoneID"))
	if releaseID == "" || milestoneID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing releaseID or milestoneID")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 10<<20)
	if err := r.ParseMultipartForm(10 << 20); err != nil {
		writeJSONError(w, http.StatusBadRequest, "file too large or invalid multipart form (max 10MB)")
		return
	}
	file, hdr, err := r.FormFile("file")
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "missing file field")
		return
	}
	defer file.Close()

	origName := filepath.Base(strings.TrimSpace(hdr.Filename))
	if origName == "" || origName == "." || origName == "/" {
		origName = "attachment.bin"
	}
	safeName := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, origName)
	if len(safeName) > 80 {
		safeName = safeName[len(safeName)-80:]
	}
	var rnd [8]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to allocate file id")
		return
	}
	fileID := "att_" + hex.EncodeToString(rnd[:])
	dir := s.releaseAttachmentDir(releaseID, milestoneID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to create attachment directory")
		return
	}
	dstPath := filepath.Join(dir, fileID+"_"+safeName)
	outFile, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to write attachment")
		return
	}
	if _, err := io.Copy(outFile, file); err != nil {
		outFile.Close()
		_ = os.Remove(dstPath)
		writeJSONError(w, http.StatusInternalServerError, "failed to save attachment")
		return
	}
	_ = outFile.Close()

	// Append to milestone's existing attachments list
	rels, err := s.svc.ListReleases(r.Context(), zone.Secure)
	if err != nil {
		_ = os.Remove(dstPath)
		writeJSONError(w, http.StatusInternalServerError, "failed to load release")
		return
	}
	curRel, ok := rels[releaseID]
	if !ok {
		_ = os.Remove(dstPath)
		writeJSONError(w, http.StatusNotFound, "release not found")
		return
	}
	var existingAtts []delivery.MilestoneAttachment
	for _, m := range curRel.TestSchedule {
		if m.MilestoneID == milestoneID {
			existingAtts = slices.Clone(m.Attachments)
			break
		}
	}
	attURL := fmt.Sprintf("/api/releases/%s/milestones/%s/attachments/%s", url.PathEscape(releaseID), url.PathEscape(milestoneID), fileID)
	newAtt := delivery.MilestoneAttachment{
		ID:      fileID,
		Title:   origName,
		URL:     attURL,
		AddedBy: s.webActorID(r),
		AddedAt: time.Now().UTC().Format(time.RFC3339),
	}
	existingAtts = append(existingAtts, newAtt)
	updatedRel, err := s.svc.UpdateReleaseMilestoneMeta(r.Context(), releaseID, milestoneID, app.MilestoneMetaPatch{
		Attachments: &existingAtts,
	}, s.webActorID(r))
	if err != nil {
		_ = os.Remove(dstPath)
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	artURI := ""
	if s.svc.Artifacts() != nil {
		if rawBytes, rErr := os.ReadFile(dstPath); rErr == nil {
			artURI = fmt.Sprintf("releases/%s/%s/%s", releaseID, milestoneID, safeName)
			ext := strings.ToLower(filepath.Ext(origName))
			isTextExt := ext == ".md" || ext == ".markdown" || ext == ".txt" || ext == ".json" || ext == ".yaml" || ext == ".yml" || ext == ".toml" || ext == ".csv" || ext == ".log" || ext == ".html" || ext == ".xml"
			kind := "attachment"
			content := fmt.Sprintf("# %s\n\n- 릴리즈: `%s` (%s)\n- 검증 항목: `%s`\n- 파일 다운로드: [%s](%s)\n", origName, releaseID, updatedRel.Version, milestoneID, origName, attURL)
			if isTextExt && len(rawBytes) <= 256*1024 && utf8.Valid(rawBytes) {
				content = string(rawBytes)
				if ext == ".md" || ext == ".markdown" {
					kind = "markdown_deliverable"
				} else {
					kind = "text_attachment"
				}
			}
			sum := sha256.Sum256(rawBytes)
			_ = s.svc.Artifacts().Publish(r.Context(), port.ArtifactRecord{
				ArtifactURI:       artURI,
				Version:           0,
				SHA256:            hex.EncodeToString(sum[:]),
				Title:             fmt.Sprintf("[%s] %s - %s", updatedRel.Version, milestoneID, origName),
				Kind:              kind,
				Canonical:         true,
				ProducerSeat:      s.webActorID(r),
				ProducerArchetype: "qa-release",
				OriginZone:        updatedRel.Zone,
				DerivedFrom:       []string{},
				Content:           content,
			})
		}
	}
	s.broadcastSSE(zone.Secure)
	s.broadcastSSE(zone.Open)
	resp := map[string]any{
		"uploaded":   true,
		"attachment": newAtt,
		"release":    updatedRel,
	}
	if artURI != "" {
		resp["artifact_uri"] = artURI
	}
	writeNoStoreJSON(w, http.StatusOK, resp)
}

func (s *Server) handleGetMilestoneAttachment(w http.ResponseWriter, r *http.Request) {
	priv := s.authenticate(r)
	if priv == privUnauthenticated && strings.TrimSpace(r.Header.Get("X-Nerv-Workspace")) == "" {
		writeJSONError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	releaseID := strings.TrimSpace(r.PathValue("releaseID"))
	milestoneID := strings.TrimSpace(r.PathValue("milestoneID"))
	fileID := strings.TrimSpace(r.PathValue("fileID"))
	if releaseID == "" || milestoneID == "" || !validAttachIDRe.MatchString(fileID) {
		writeJSONError(w, http.StatusBadRequest, "invalid attachment reference")
		return
	}
	allowedZone := zone.Secure
	if priv == privOpenOnly {
		allowedZone = zone.Open
	}
	rels, err := s.svc.ListReleases(r.Context(), allowedZone)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to verify release access")
		return
	}
	rel, ok := rels[releaseID]
	if !ok {
		writeJSONError(w, http.StatusNotFound, "attachment not found")
		return
	}
	if wsID := strings.TrimSpace(r.Header.Get("X-Nerv-Workspace")); wsID != "" && rel.WorkspaceID != wsID {
		writeJSONError(w, http.StatusNotFound, "attachment not found")
		return
	}
	dir := s.releaseAttachmentDir(releaseID, milestoneID)
	entries, err := os.ReadDir(dir)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "attachment not found")
		return
	}
	prefix := fileID + "_"
	var foundName string
	for _, e := range entries {
		if !e.IsDir() && strings.HasPrefix(e.Name(), prefix) {
			foundName = e.Name()
			break
		}
	}
	if foundName == "" {
		writeJSONError(w, http.StatusNotFound, "attachment not found")
		return
	}
	origName := strings.TrimPrefix(foundName, prefix)
	ext := strings.ToLower(filepath.Ext(origName))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	switch ext {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp":
		w.Header().Set("Content-Disposition", fmt.Sprintf("inline; filename=%q", origName))
	default:
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", origName))
	}
	http.ServeFile(w, r, filepath.Join(dir, foundName))
}

func (s *Server) computeStageReadiness(rel delivery.Release, issues map[string]delivery.Issue, resolved map[string]delivery.VerifiedDecision) map[string]delivery.ReadinessReport {
	stageTargets := rel.TargetIDs
	if len(stageTargets) == 0 && strings.TrimSpace(rel.ProjectID) != "" {
		stageTargets = []string{strings.TrimSpace(rel.ProjectID)}
	}
	if len(stageTargets) == 0 {
		return nil
	}
	out := make(map[string]delivery.ReadinessReport, len(stageTargets))
	for _, stID := range stageTargets {
		stageEnv := rel.Deployment.Environment
		if proj, ok := s.svc.GetProject(stID, rel.Zone); ok && proj.DefaultEnvironment != "" {
			stageEnv = proj.DefaultEnvironment
		}
		out[stID] = rel.CheckStageReadiness(stID, stageEnv, issues, resolved)
	}
	return out
}

func (s *Server) pendingDeployDecisionIDs(ctx context.Context, z zone.Zone) map[string]bool {
	out := make(map[string]bool)
	if z != zone.Secure {
		return out
	}
	cards, err := s.reviewInbox(ctx)
	if err != nil {
		return out
	}
	for _, card := range cards {
		if card.Kind == caseflow.KindDeployApprove && card.DecisionID != "" {
			out[card.DecisionID] = true
		}
	}
	return out
}

func isDeployApprovalRequested(rel delivery.Release, pending map[string]bool, resolved map[string]delivery.VerifiedDecision) bool {
	decID := strings.TrimSpace(rel.Deployment.DeployDecisionID)
	if decID == "" {
		return false
	}
	if pending[decID] {
		return true
	}
	if vd, ok := resolved[decID]; ok && vd.Kind == string(caseflow.KindDeployApprove) && vd.SelectedOption == "approve_deploy" &&
		vd.ConsumedByEntity == "" &&
		(vd.TargetSHA == "" || vd.TargetSHA == rel.Deployment.CandidateSHA) {
		return true
	}
	return false
}

func (s *Server) handleRequestReleaseDeploy(w http.ResponseWriter, r *http.Request) {
	releaseID := strings.TrimSpace(r.PathValue("releaseID"))
	if releaseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing releaseID")
		return
	}
	var req struct {
		CaseID       string `json:"case_id"`
		CandidateSHA string `json:"candidate_sha,omitempty"`
		DecisionID   string `json:"decision_id,omitempty"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	caseID := strings.TrimSpace(req.CaseID)
	if ws := r.Header.Get("X-Nerv-Workspace"); ws != "" {
		c, err := s.svc.LoadCase(r.Context(), caseID)
		if err != nil || c == nil || c.WorkspaceID != ws || c.Zone != zone.Secure {
			writeJSONError(w, 404, "case unavailable")
			return
		}
	}
	if caseID == "" {
		writeJSONError(w, http.StatusBadRequest, "case_id is required")
		return
	}
	decID := strings.TrimSpace(req.DecisionID)
	if decID == "" {
		var err error
		decID, err = s.svc.NextDeployDecisionID(r.Context(), releaseID)
		if err != nil {
			writeJSONError(w, 500, "cannot read prior release approvals")
			return
		}
	}
	if err := s.svc.RequestDeployApprovalWithCandidate(r.Context(), caseID, decID, releaseID, strings.TrimSpace(req.CandidateSHA)); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, app.ErrReleaseFinalized) || errors.Is(err, delivery.ErrReleaseNotReady) {
			status = http.StatusConflict
		} else if strings.Contains(err.Error(), "does not exist") || strings.Contains(err.Error(), "not found") {
			status = http.StatusNotFound
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"requested":   true,
		"release_id":  releaseID,
		"case_id":     caseID,
		"decision_id": decID,
	})
}

func (s *Server) handleRequestMilestoneWaive(w http.ResponseWriter, r *http.Request) {
	releaseID := strings.TrimSpace(r.PathValue("releaseID"))
	if releaseID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing releaseID")
		return
	}
	var req struct {
		MilestoneID string `json:"milestone_id"`
		CaseID      string `json:"case_id"`
		Reason      string `json:"reason"`
		DecisionID  string `json:"decision_id,omitempty"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	msID := strings.TrimSpace(req.MilestoneID)
	caseID := strings.TrimSpace(req.CaseID)
	if ws := r.Header.Get("X-Nerv-Workspace"); ws != "" {
		c, err := s.svc.LoadCase(r.Context(), caseID)
		if err != nil || c == nil || c.WorkspaceID != ws || c.Zone != zone.Secure {
			writeJSONError(w, 404, "case unavailable")
			return
		}
	}
	reason := strings.TrimSpace(req.Reason)
	if msID == "" || caseID == "" || reason == "" {
		writeJSONError(w, http.StatusBadRequest, "milestone_id, case_id, and reason are required")
		return
	}
	decID := strings.TrimSpace(req.DecisionID)
	if decID == "" {
		decID = fmt.Sprintf("dec_waive_%s_%s", releaseID, msID)
	}
	if err := s.svc.RequestMilestoneWaive(r.Context(), caseID, decID, releaseID, msID, reason); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, app.ErrReleaseFinalized) || errors.Is(err, delivery.ErrReleaseNotReady) {
			status = http.StatusConflict
		} else if strings.Contains(err.Error(), "does not exist") || strings.Contains(err.Error(), "not found") {
			status = http.StatusNotFound
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"requested":    true,
		"release_id":   releaseID,
		"milestone_id": msID,
		"case_id":      caseID,
		"decision_id":  decID,
	})
}

func (s *Server) handleSeatFolder(w http.ResponseWriter, r *http.Request) {
	if s.authenticate(r) != privSecureManager {
		writeJSONError(w, http.StatusForbidden, "manager access required")
		return
	}
	result, err := s.svc.InspectSeatFolder(r.Context(), r.URL.Query().Get("path"))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeNoStoreJSON(w, http.StatusOK, result)
}

func (s *Server) handleProvisionSeat(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Folder               *string                `json:"folder,omitempty"`
		StartDir             string                 `json:"start_dir,omitempty"`
		SeatID               string                 `json:"seat_id"`
		ArchetypeID          archetype.ID           `json:"archetype_id"`
		Zone                 zone.Zone              `json:"zone,omitempty"`
		EndpointProfile      string                 `json:"endpoint_profile,omitempty"`
		Delegate             string                 `json:"delegate,omitempty"`
		Model                string                 `json:"model,omitempty"`
		RepoID               string                 `json:"repo_id,omitempty"`
		RequiredCapabilities []archetype.Capability `json:"required_capabilities,omitempty"`
		Responsibility       string                 `json:"responsibility,omitempty"`
		Instructions         string                 `json:"instructions,omitempty"`
		AllowedNamespaces    []string               `json:"allowed_namespaces"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	spec, ok := archetype.Lookup(req.ArchetypeID)
	if !ok {
		writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("unknown archetype_id %q", req.ArchetypeID))
		return
	}
	seatZone := spec.DefaultZone
	if req.Zone != "" {
		seatZone = req.Zone
	}
	cleanEP := strings.TrimSpace(req.EndpointProfile)
	var ep zone.EndpointProfile
	if !spec.Legacy {
		if cleanEP == "" {
			route, err := s.svc.SelectNativeTemplateRouteWithCapabilities(spec.ID, seatZone, req.Delegate, req.Model, req.RequiredCapabilities)
			if err != nil {
				writeJSONError(w, http.StatusBadRequest, err.Error())
				return
			}
			req.Delegate, req.EndpointProfile, req.Model = route.Delegate, "", route.Model
		} else {
			route, err := s.svc.SelectTemplateRouteWithCapabilities(spec.ID, seatZone, cleanEP, req.Delegate, req.Model, req.RequiredCapabilities)
			if err != nil {
				writeJSONError(w, http.StatusBadRequest, err.Error())
				return
			}
			req.Delegate, req.EndpointProfile, req.Model = route.Delegate, route.Endpoint, route.Model
			resolved, rErr := s.svc.ResolveConfiguredEndpoint(req.EndpointProfile, seatZone)
			if rErr != nil {
				writeJSONError(w, http.StatusBadRequest, rErr.Error())
				return
			}
			ep = resolved
		}
	} else if cleanEP != "" {
		resolved, err := s.svc.ResolveConfiguredEndpoint(cleanEP, seatZone)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		ep = resolved
	}
	delName := strings.TrimSpace(req.Delegate)
	if delName == "" {
		delName = "codex"
	}
	seat := archetype.Seat{
		StartDir:             req.StartDir,
		SeatID:               strings.TrimSpace(req.SeatID),
		ArchetypeID:          spec.ID,
		Zone:                 seatZone,
		EndpointProfile:      ep.Name,
		Delegate:             delName,
		Model:                strings.TrimSpace(req.Model),
		RepoID:               strings.TrimSpace(req.RepoID),
		RequiredCapabilities: req.RequiredCapabilities,
		Responsibility:       req.Responsibility,
		Instructions:         req.Instructions,
		ToolPresets:          spec.DefaultPresetsForZone(seatZone),
		AllowedNamespaces:    req.AllowedNamespaces,
	}
	if req.Folder != nil {
		seat.Folder = strings.TrimSpace(*req.Folder)
		seat.DedicatedFolder = seat.Folder == ""
	}
	if err := s.svc.ProvisionSeat(r.Context(), seat, ep); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, app.ErrTierForbidsOpenZone) {
			status = http.StatusForbidden
		}
		writeJSONError(w, status, err.Error())
		return
	}
	_, _, _ = s.svc.SyncTeamRolesFromSeats(r.Context(), seat.Zone)
	s.broadcastSSE(zone.Secure)
	if seat.Zone == zone.Open {
		s.broadcastSSE(zone.Open)
	}
	writeNoStoreJSON(w, http.StatusCreated, seat)
}

func (s *Server) handleSwitchSeat(w http.ResponseWriter, r *http.Request) {
	seatID := strings.TrimSpace(r.PathValue("seatID"))
	if seatID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing seatID")
		return
	}
	var req struct {
		Zone                    zone.Zone               `json:"zone,omitempty"`
		NewArchetypeID          archetype.ID            `json:"new_archetype_id,omitempty"`
		NewRequiredCapabilities *[]archetype.Capability `json:"new_required_capabilities,omitempty"`
		NewDelegate             string                  `json:"new_delegate,omitempty"`
		NewEndpoint             *string                 `json:"new_endpoint,omitempty"`
		NewModel                *string                 `json:"new_model,omitempty"`
		NewFolder               *string                 `json:"new_folder,omitempty"`
		NewStartDir             *string                 `json:"new_start_dir,omitempty"`
		NewResponsibility       *string                 `json:"new_responsibility,omitempty"`
		NewInstructions         *string                 `json:"new_instructions,omitempty"`
		Reason                  string                  `json:"reason,omitempty"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	seatZone := req.Zone
	if seatZone == "" {
		seatZone = zone.Secure
	}
	var resolvedEP *zone.EndpointProfile
	clearEndpoint := false
	if req.NewEndpoint != nil {
		cleanNewEP := strings.TrimSpace(*req.NewEndpoint)
		if cleanNewEP == "" {
			clearEndpoint = true
		} else {
			ep, err := s.svc.ResolveConfiguredEndpoint(cleanNewEP, seatZone)
			if err != nil {
				writeJSONError(w, http.StatusBadRequest, err.Error())
				return
			}
			resolvedEP = &ep
		}
	}
	newModelStr := ""
	clearModel := false
	if req.NewModel != nil {
		newModelStr = strings.TrimSpace(*req.NewModel)
		if newModelStr == "" {
			clearModel = true
		}
	}
	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		reason = "operator switch via web console"
	}
	if err := s.svc.SwitchSeatRouting(r.Context(), seatID, seatZone, app.SeatRoutingUpdate{
		NewArchetypeID:          req.NewArchetypeID,
		NewRequiredCapabilities: req.NewRequiredCapabilities,
		NewDelegate:             strings.TrimSpace(req.NewDelegate),
		NewEndpoint:             resolvedEP,
		ClearEndpoint:           clearEndpoint,
		NewModel:                newModelStr,
		ClearModel:              clearModel,
		NewFolder:               req.NewFolder,
		NewStartDir:             req.NewStartDir,
		NewResponsibility:       req.NewResponsibility,
		NewInstructions:         req.NewInstructions,
		Reason:                  reason,
	}); err != nil {
		status := http.StatusBadRequest
		if strings.Contains(err.Error(), "not found") {
			status = http.StatusNotFound
		} else if errors.Is(err, app.ErrTierForbidsOpenZone) {
			status = http.StatusForbidden
		}
		writeJSONError(w, status, err.Error())
		return
	}
	_, _, _ = s.svc.SyncTeamRolesFromSeats(r.Context(), seatZone)
	s.broadcastSSE(zone.Secure)
	if seatZone == zone.Open {
		s.broadcastSSE(zone.Open)
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{"switched": true, "seat_id": seatID})
}

func (s *Server) handleDeleteSeat(w http.ResponseWriter, r *http.Request) {
	seatID := strings.TrimSpace(r.PathValue("seatID"))
	if seatID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing seatID")
		return
	}
	rawZone := strings.TrimSpace(r.URL.Query().Get("zone"))
	var seatZone zone.Zone
	if rawZone != "" {
		seatZone = zone.Zone(rawZone)
		if !seatZone.Valid() {
			writeJSONError(w, http.StatusBadRequest, "invalid zone parameter")
			return
		}
	}
	if err := s.svc.RetireSeat(r.Context(), seatID, seatZone, "operator deleted seat via web console"); err != nil {
		status := http.StatusBadRequest
		if strings.Contains(err.Error(), "not found") {
			status = http.StatusNotFound
		} else if errors.Is(err, app.ErrTierForbidsOpenZone) {
			status = http.StatusForbidden
		} else if strings.Contains(err.Error(), "실행 중인 작업") {
			status = http.StatusConflict
		}
		writeJSONError(w, status, err.Error())
		return
	}
	syncZones := []zone.Zone{zone.Secure, zone.Open}
	if seatZone.Valid() {
		syncZones = []zone.Zone{seatZone}
	}
	for _, sz := range syncZones {
		_, _, _ = s.svc.SyncTeamRolesFromSeats(r.Context(), sz)
	}
	s.broadcastSSE(zone.Secure)
	s.broadcastSSE(zone.Open)
	writeNoStoreJSON(w, http.StatusOK, map[string]any{"deleted": true, "seat_id": seatID})
}

func (s *Server) handleDreamSeat(w http.ResponseWriter, r *http.Request) {
	seatID := strings.TrimSpace(r.PathValue("seatID"))
	if seatID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing seatID")
		return
	}
	var req struct {
		Zone zone.Zone `json:"zone,omitempty"`
	}
	if err := decodeOptionalJSONBody(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	sums, err := s.svc.TriggerDreamConsolidation(r.Context(), seatID, req.Zone, false)
	if err != nil {
		status := http.StatusBadRequest
		if strings.Contains(err.Error(), "not found") {
			status = http.StatusNotFound
		}
		writeJSONError(w, status, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	if len(sums) > 0 && sums[0].Zone == zone.Open {
		s.broadcastSSE(zone.Open)
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{"consolidated": true, "seats": sums})
}

func (s *Server) handleAgents(w http.ResponseWriter, r *http.Request) {
	z, ok := s.authorizeZoneParam(w, r)
	if !ok {
		return
	}
	caseIDs, _ := s.store.ListCases(r.Context())
	openCaseIDs := make(map[string]bool)
	loadedCases := make([]*caseflow.Case, 0, len(caseIDs))
	loadedForMatrix := make([]loadedCaseForMatrix, 0, len(caseIDs))
	for _, cid := range caseIDs {
		c, evs, lErr := s.svc.LoadCaseWithEvents(r.Context(), cid)
		if lErr != nil || c == nil {
			continue
		}
		if c.Zone == zone.Open {
			openCaseIDs[c.ID] = true
		}
		if c.IsDismissedProposal() {
			continue
		}
		if z == zone.Open && c.Zone != zone.Open {
			continue
		}
		loadedCases = append(loadedCases, c)
		var rawPact *pact.Pact
		byTaskGate := make(map[string]matrixGateStatus)
		for _, ev := range evs {
			switch ev.Type {
			case ledger.PactDrafted, ledger.PactRevised:
				var pw struct {
					Pact *pact.Pact `json:"pact"`
				}
				if json.Unmarshal(ev.Data, &pw) == nil && pw.Pact != nil && len(pw.Pact.Tasks) > 0 {
					rawPact = pw.Pact
				}
			case ledger.GateEvaluated:
				var gp struct {
					Scope            string `json:"scope"`
					TaskID           string `json:"task_id"`
					Passed           bool   `json:"passed"`
					VerifierDelegate string `json:"verifier_delegate"`
				}
				if json.Unmarshal(ev.Data, &gp) == nil && gp.Scope == "task" && gp.TaskID != "" {
					byTaskGate[gp.TaskID] = matrixGateStatus{Passed: gp.Passed, Verifier: gp.VerifierDelegate}
				}
			}
		}
		if !s.svc.GetCaseArchive(c.ID, z, c.Zone).Archived {
			loadedForMatrix = append(loadedForMatrix, loadedCaseForMatrix{Case: c, RawPact: rawPact, ByGate: byTaskGate})
		}
	}
	fleet, err := s.svc.ListDelegateStatusesWithOpenCases(r.Context(), z, openCaseIDs)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	activeRuns := s.svc.ListActiveRunsWithOpenCases(z, openCaseIDs)
	matrix := s.buildSquadMatrixFromLoadedWithFleet(r.Context(), z, loadedForMatrix, fleet, activeRuns)
	caseBudgets := map[string]map[string]float64{}
	for _, c := range loadedCases {
		caseBudgets[c.ID] = map[string]float64{"limit": c.Appetite.MaxCostUSD, "spent": c.Appetite.SpentCostUSD}
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"zone":           z,
		"agents":         fleet,
		"case_budgets":   caseBudgets,
		"active_runs":    activeRuns,
		"recent_outputs": s.svc.LatestDelegateOutputsForCases(loadedCases, z, activeRuns),
		"squad_matrix":   matrix,
		"scheduler":      s.svc.SchedulerStatus(z),
	})
}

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
		for k, v := range existing.Delegates {
			nextCfg.Delegates[k] = v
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
	if cfg, err := config.Load(cfgPath); err == nil && cfg != nil {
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
	rep := s.svc.RunDoctor(r.Context(), effTier, tierMode, cfgViolations, probes)
	writeNoStoreJSON(w, http.StatusOK, rep)
}

type squadTeamCol struct {
	SeatID      string    `json:"seat_id"`
	ArchetypeID string    `json:"archetype_id"`
	Delegate    string    `json:"delegate"`
	Model       string    `json:"model,omitempty"`
	Zone        zone.Zone `json:"zone"`
	AgentState  string    `json:"agent_state"`
}

type squadCellTask struct {
	TaskID           string `json:"task_id"`
	TaskClass        string `json:"task_class,omitempty"`
	Delegate         string `json:"delegate,omitempty"`
	Status           string `json:"status"` // "blocked" | "pending" | "running" | "passed" | "failed"
	VerifierDelegate string `json:"verifier_delegate,omitempty"`
	LockDecisionID   string `json:"lock_decision_id,omitempty"`
}

type squadMatrixRow struct {
	CaseID      string                     `json:"case_id"`
	Goal        string                     `json:"goal"`
	State       caseflow.HillState         `json:"state"`
	Zone        zone.Zone                  `json:"zone"`
	GatesPassed int                        `json:"gates_passed"`
	GatesTotal  int                        `json:"gates_total"`
	Cells       map[string][]squadCellTask `json:"cells"`
}

type squadMatrixView struct {
	Teams  []squadTeamCol   `json:"teams"`
	Squads []squadMatrixRow `json:"squads"`
}

type matrixGateStatus struct {
	Passed   bool
	Verifier string
}

type loadedCaseForMatrix struct {
	Case    *caseflow.Case
	RawPact *pact.Pact
	ByGate  map[string]matrixGateStatus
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

// buildSquadMatrix constructs a zone-isolated Squad(Case rail) x Team(Seat/Delegate) 2D assignment grid.
func (s *Server) buildSquadMatrix(ctx context.Context, z zone.Zone) squadMatrixView {
	var loaded []loadedCaseForMatrix
	openCaseIDs := make(map[string]bool)
	caseIDs, _ := s.store.ListCases(ctx)
	for _, cid := range caseIDs {
		c, evs, err := s.svc.LoadCaseWithEvents(ctx, cid)
		if err != nil || c == nil {
			continue
		}
		if c.Zone == zone.Open {
			openCaseIDs[c.ID] = true
		}
		if c.IsDismissedProposal() {
			continue
		}
		if z == zone.Open && c.Zone != zone.Open {
			continue
		}
		if s.svc.GetCaseArchive(c.ID, z, c.Zone).Archived {
			continue
		}
		var rawPact *pact.Pact
		byTaskGate := make(map[string]matrixGateStatus)
		for _, ev := range evs {
			switch ev.Type {
			case ledger.PactDrafted, ledger.PactRevised:
				var pw struct {
					Pact *pact.Pact `json:"pact"`
				}
				if json.Unmarshal(ev.Data, &pw) == nil && pw.Pact != nil && len(pw.Pact.Tasks) > 0 {
					rawPact = pw.Pact
				}
			case ledger.GateEvaluated:
				var gp struct {
					Scope            string `json:"scope"`
					TaskID           string `json:"task_id"`
					Passed           bool   `json:"passed"`
					VerifierDelegate string `json:"verifier_delegate"`
				}
				if json.Unmarshal(ev.Data, &gp) == nil && gp.Scope == "task" && gp.TaskID != "" {
					byTaskGate[gp.TaskID] = matrixGateStatus{Passed: gp.Passed, Verifier: gp.VerifierDelegate}
				}
			}
		}
		loaded = append(loaded, loadedCaseForMatrix{Case: c, RawPact: rawPact, ByGate: byTaskGate})
	}
	fleet, _ := s.svc.ListDelegateStatusesWithOpenCases(ctx, z, openCaseIDs)
	return s.buildSquadMatrixFromLoadedWithFleet(ctx, z, loaded, fleet, s.svc.ListActiveRuns(z))
}

func (s *Server) buildSquadMatrixFromLoaded(ctx context.Context, z zone.Zone, loaded []loadedCaseForMatrix) squadMatrixView {
	fleet, _ := s.svc.ListDelegateStatuses(ctx, z)
	return s.buildSquadMatrixFromLoadedWithFleet(ctx, z, loaded, fleet, s.svc.ListActiveRuns(z))
}

func (s *Server) buildSquadMatrixFromLoadedWithFleet(ctx context.Context, z zone.Zone, loaded []loadedCaseForMatrix, fleet []telemetry.DelegateStatus, activeRuns []app.ActiveRunInfo) squadMatrixView {
	seatsMap, _ := s.svc.ListSeats(ctx, z)
	agentStateByDel := make(map[string]string, len(fleet))
	runsByCase := make(map[string][]app.ActiveRunInfo)
	for _, run := range activeRuns {
		if run.SeatID != "" && run.Mode != "pipeline" && (z != zone.Open || run.Zone == zone.Open) {
			runsByCase[run.CaseID] = append(runsByCase[run.CaseID], run)
		}
	}
	for _, ag := range fleet {
		if z == zone.Open && ag.Zone != zone.Open {
			continue
		}
		key := string(ag.Zone) + ":" + ag.Delegate
		agentStateByDel[key] = string(ag.State)
	}

	teamIndex := make(map[string]squadTeamCol, len(seatsMap))
	for _, st := range seatsMap {
		if z == zone.Open && st.Zone != zone.Open {
			continue
		}
		agState := agentStateByDel[string(st.Zone)+":"+st.Delegate]
		if agState == "" {
			agState = "idle"
		}
		teamIndex[st.SeatID] = squadTeamCol{
			SeatID:      st.SeatID,
			ArchetypeID: string(st.ArchetypeID),
			Delegate:    st.Delegate,
			Model:       st.Model,
			Zone:        st.Zone,
			AgentState:  agState,
		}
	}

	var squads []squadMatrixRow
	for _, item := range loaded {
		c := item.Case
		if c == nil || (z == zone.Open && c.Zone != zone.Open) {
			continue
		}
		rawPact := item.RawPact
		byTaskGate := item.ByGate

		cells := make(map[string][]squadCellTask)
		gatesTotal := c.GatesTotal
		gatesPassed := c.GatesPassed
		if rawPact != nil {
			decApproved := make(map[string]bool, len(rawPact.Decisions))
			decVisible := make(map[string]bool, len(rawPact.Decisions))
			for _, dn := range rawPact.Decisions {
				if z == zone.Open && dn.ZoneVisibility != zone.Open {
					continue
				}
				decVisible[dn.DecisionID] = true
				if dec, ok := c.Decisions[dn.DecisionID]; ok && dec.Resolved && dec.SelectedOption == dn.RequiredOption {
					decApproved[dn.DecisionID] = true
				}
			}
			visibleTaskCount := 0
			passedTaskCount := 0
			for _, t := range rawPact.Tasks {
				if z == zone.Open && t.Zone != zone.Open {
					continue
				}
				visibleTaskCount++
				if _, exists := teamIndex[t.Seat]; !exists {
					agState := agentStateByDel[string(t.Zone)+":"+t.Delegate]
					if agState == "" {
						agState = "pending_seat"
					}
					teamIndex[t.Seat] = squadTeamCol{
						SeatID:      t.Seat,
						ArchetypeID: "pending",
						Delegate:    t.Delegate,
						Zone:        t.Zone,
						AgentState:  agState,
					}
				}
				var lockDec string
				for _, dep := range t.DependsOn {
					if decID, ok := strings.CutPrefix(dep, "decision:"); ok {
						if !decApproved[decID] {
							if z == zone.Secure || decVisible[decID] {
								lockDec = decID
							} else {
								lockDec = "pending"
							}
						}
					}
				}
				st := "pending"
				var verifier string
				if gt, evaluated := byTaskGate[t.TaskID]; evaluated {
					verifier = gt.Verifier
					if gt.Passed {
						st = "passed"
						passedTaskCount++
					} else {
						st = "failed"
					}
				} else if c.State == caseflow.Verified || (c.State == caseflow.Closed && !c.Aborted && c.GatesTotal > 0 && c.GatesPassed >= c.GatesTotal) {
					st = "passed"
					passedTaskCount++
				} else if c.Aborted || c.State == caseflow.Closed {
					st = "cancelled"
				} else if lockDec != "" {
					st = "blocked"
				}
				cells[t.Seat] = append(cells[t.Seat], squadCellTask{
					TaskID:           t.TaskID,
					TaskClass:        string(t.TaskClass),
					Delegate:         t.Delegate,
					Status:           st,
					VerifierDelegate: verifier,
					LockDecisionID:   lockDec,
				})
			}
			if gatesTotal == 0 && visibleTaskCount > 0 {
				gatesTotal = visibleTaskCount
				gatesPassed = passedTaskCount
			}
		}
		for _, run := range runsByCase[c.ID] {
			if _, ok := teamIndex[run.SeatID]; !ok {
				teamIndex[run.SeatID] = squadTeamCol{SeatID: run.SeatID, Delegate: run.Delegate, Zone: run.Zone, AgentState: "healthy"}
			}
			taskID := run.TaskID
			if taskID == "" {
				taskID = run.RunID
			}
			status := "running"
			if run.WaitingForPeers {
				status = "waiting_for_peers"
			}
			tasks := cells[run.SeatID]
			index := slices.IndexFunc(tasks, func(t squadCellTask) bool { return t.TaskID == taskID })
			if index < 0 {
				cells[run.SeatID] = append(tasks, squadCellTask{TaskID: taskID, Delegate: run.Delegate, Status: status})
			} else if tasks[index].Status != "running" || status == "running" {
				tasks[index].Status = status
				tasks[index].Delegate = run.Delegate
				tasks[index].LockDecisionID = ""
			}
		}
		if rawPact == nil && c.AssignedSeat != "" && len(cells[c.AssignedSeat]) == 0 {
			if col, ok := teamIndex[c.AssignedSeat]; ok {
				status := "pending"
				switch {
				case c.Aborted:
					status = "cancelled"
				case c.State == caseflow.Verified:
					status = "passed"
				case c.State == caseflow.Closed:
					status = "closed"
				case c.State == caseflow.BlockedOnDecision:
					status = "blocked"
				}
				cells[c.AssignedSeat] = []squadCellTask{{TaskID: "case_assignment", Delegate: col.Delegate, Status: status}}
			}
		}

		squads = append(squads, squadMatrixRow{
			CaseID:      c.ID,
			Goal:        c.Goal,
			State:       c.State,
			Zone:        c.Zone,
			GatesPassed: gatesPassed,
			GatesTotal:  gatesTotal,
			Cells:       cells,
		})
	}

	seatIDs := make([]string, 0, len(teamIndex))
	for id := range teamIndex {
		seatIDs = append(seatIDs, id)
	}
	slices.Sort(seatIDs)
	teams := make([]squadTeamCol, 0, len(seatIDs))
	for _, id := range seatIDs {
		teams = append(teams, teamIndex[id])
	}
	return squadMatrixView{Teams: teams, Squads: squads}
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
