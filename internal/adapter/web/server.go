package web

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/sayaya1090/nerv/internal/adapter/delegate"
	"github.com/sayaya1090/nerv/internal/adapter/nodecatalog"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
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
	wsMetaMu             sync.Mutex
	wsMetaState          map[string]nodecatalog.WorkspaceMetaSnapshot
	upgradeMgr           *nodecatalog.ClusterUpgradeManager
	peerUpgradeApplyOpts *nodecatalog.PeerApplyOptions
	svc                  *app.Service
	store                port.LedgerStore
	magiControls         delegate.MagiControlClient
	sessionControls      *delegate.SessionControlRegistry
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
		svc.SetAutoMergeConflictResolver(s.makeReleaseConflictResolver("squash", "auto-merge"))
		s.startSeatQueueWatchdog()
	}
	if err := s.initSetupBootstrap(cfg); err != nil {
		return nil, err
	}
	s.registerRoutes()
	if s.nodeCatalog != nil {
		s.nodeCatalog.SetWorkspaceMetaProvider(s.buildWorkspaceMetaSnapshot)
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

func (s *Server) handleMenus(w http.ResponseWriter, r *http.Request) {
	z, ok := s.authorizeZoneParam(w, r)
	if !ok {
		return
	}
	s.serveScopedMenus(w, r, z, nil)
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
	s.serveScopedInbox(w, r, z, nil)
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
	activeReleases := make([]map[string]any, 0)
	activeReleaseIDs := make([]string, 0)
	if z == zone.Secure && len(allRels) > 0 {
		relIDs := make([]string, 0, len(allRels))
		for rid := range allRels {
			relIDs = append(relIDs, rid)
		}
		slices.Sort(relIDs)
		for _, rid := range relIDs {
			rel := allRels[rid]
			if !rel.State.CanUpdateMilestones() {
				continue
			}
			if s.svc.GetReleaseArchive(rel.ReleaseID, z, rel.Zone).Archived {
				continue
			}
			if workspaceID != "" && rel.WorkspaceID != "" && rel.WorkspaceID != workspaceID {
				continue
			}
			activeReleaseIDs = append(activeReleaseIDs, rel.ReleaseID)
			activeReleases = append(activeReleases, map[string]any{
				"release_id":   rel.ReleaseID,
				"version":      rel.Version,
				"title":        rel.Title,
				"state":        rel.State,
				"workspace_id": rel.WorkspaceID,
			})
		}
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
				resolvedDefaults := app.ResolveCaseProposalDefaults(cObj.TargetReleaseID, cObj.AutoMergeOnVerify, activeReleaseIDs, nil)
				proposalDraftsByDec[it.DecisionID] = app.CaseProposalOverride{
					Goal:              strings.TrimSpace(cObj.Goal),
					Details:           cObj.Details,
					AssignedSeat:      seatHint,
					MaxMinutes:        cObj.Appetite.MaxMinutes,
					WorkspaceID:       strings.TrimSpace(cObj.WorkspaceID),
					TargetBranch:      strings.TrimSpace(cObj.TargetBranch),
					TargetReleaseID:   resolvedDefaults.TargetReleaseID,
					AutoMergeOnVerify: resolvedDefaults.AutoMergeOnVerify,
					ProjectID:         strings.TrimSpace(cObj.ProjectID),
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
		"active_releases":           activeReleases,
		"proposal_drafts":           proposalDraftsByDec,
		"seat_runtime_states":       s.seatRuntimeStatesForRequest(r, z, seats, s.svc.ListActiveRuns(z)),
		"seat_dossiers":             s.loadScopedSeatDossiers(ctx, z, seats),
		"case_sessions":             caseSessionsByCase,
		"case_seats":                caseSeats,
		"case_goals":                caseGoals,
		"case_links":                caseLinksByCase,
		"ci_reports":                ciByDec,
		"gitops_reports":            gitopsByDec,
		"canary_reports":            canaryByDec,
		"doc_refs":                  docRefsByDec,
		"decision_contexts":         contextsByDec,
	}
	if workspaceID != "" {
		if wsObj, ok := s.svc.Workspace(workspaceID); ok {
			payload["workspace_projects"] = workspaceProjectList(wsObj, z)
		}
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
	if updatedInbox, snapErr := s.reviewInbox(r.Context()); snapErr == nil {
		resp["snapshot_token"] = webInboxSnapshot(updatedInbox)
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
