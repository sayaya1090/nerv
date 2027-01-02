package web

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/sayaya1090/nerv/internal/adapter/delegate"
	"github.com/sayaya1090/nerv/internal/adapter/nodecatalog"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/capability"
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
	"time"
)

const sessionCookieName = "__nerv_session"

// Config parameterizes the Go BFF + WebSocket server (`cmd/nerv-web`, docs/WEB_UI.md §5).
type Config struct {
	Capabilities            *capability.Registry
	Packages                []port.BuiltinPackage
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
	servicePolicies  map[serviceScope]*servicePolicy
	onboarding       *capability.Registry
	operations       map[port.PackageOperation]string
	legacyRoutes     map[string]string
	executionGrants  sync.Map
	featureApprovals map[approvalKey]featureApproval
	capabilities     *capability.Registry
	bundleKey        string
	packageOwners    map[string]string
	packages         map[string]registeredPackage
	externalClosed   bool
	quotas           providerQuotaCache
	magiControls     delegate.MagiControlClient
	sessionControls  *delegate.SessionControlRegistry
	authState
	clusterState
	routingState
	setupState
	caseExecManager
	releaseWatcher
	sseHub

	svc           *app.Service
	store         port.LedgerStore
	configPath    string
	allowLoopback bool
	settingsMu    sync.Mutex
	mux           *http.ServeMux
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
	s := &Server{bundleKey: rand.Text(),
		capabilities: cfg.Capabilities,
		authState: authState{
			oidcFile:             cfg.OIDCFile,
			envOIDC:              cfg.EnvironmentOIDC,
			users:                users,
			secureToken:          secTok,
			openToken:            opTok,
			allowedHosts:         hosts,
			explicitAllowedHosts: explicitHosts,
		},
		clusterState: clusterState{
			nodeCatalog: cfg.NodeCatalog,
		},
		routingState: routingState{
			basePath:    basePath,
			proxyRoutes: proxyRoutes,
			hostRoutes:  hostRoutes,
			staticRoot:  strings.TrimSpace(cfg.StaticRoot),
			staticFS:    cfg.StaticFS,
		},
		caseExecManager: newCaseExecManager(bgCtx, bgCancel),
		releaseWatcher:  newReleaseWatcher(defaultReleaseExternalCacheTTL),
		sseHub:          newSSEHub(maxSSE, cfg.StreamTicketTTL),
		svc:             svc,
		store:           store,
		configPath:      strings.TrimSpace(cfg.ConfigPath),
		allowLoopback:   cfg.AllowLoopbackConnectors,
		mux:             http.NewServeMux(),
	}
	if svc != nil {
		svc.AddRuntimeNotifyHook(func(z zone.Zone) {
			s.wakeFeed(z, true)
			s.drainIdleSeatQueues()
		})
		svc.AddUIGuideHook(func(ev app.UIGuideEvent) {
			s.notifyDockUIGuide(ev)
		})
		svc.SetAutoMergeConflictResolver(s.makeReleaseConflictResolver(delivery.PRMergeMethodSquash, "auto-merge"))
		s.startSeatQueueWatchdog()
	}
	if err := s.initSetupBootstrap(cfg); err != nil {
		return nil, err
	}
	if err := s.prepareModules(cfg.Packages); err != nil {
		s.Close()
		return nil, err
	}
	if err := s.RegisterPackages(cfg.Packages...); err != nil {
		s.Close()
		return nil, err
	}
	if len(s.operations) > 0 {
		svc.BindPackageExecution(s.executionAllowed)
	}
	if svc != nil {
		svc.BindProjectSettings(&s.settingsMu, s.saveCaseSettings)
	}
	s.registerRoutes()
	if svc != nil && (svc.HasInvestigationEngine() || svc.HasBackMergeActions()) {
		go s.watchBackMerges()
		go s.watchMergePreviews()
	}
	if s.nodeCatalog != nil {
		s.nodeCatalog.SetWorkspaceMetaProvider(s.buildWorkspaceMetaSnapshot)
		s.ensureUpgradeManager()
	}
	if svc != nil {
		svc.SetPluginGuideProvider(s)
		if cfg.StateDir != "" {
			svc.WithManagedCodex(delegate.NewManagedCodex(cfg.StateDir))
		}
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
	s.settingsMu.Lock()
	s.externalClosed = true
	for id := range s.packages {
		s.unregisterPackageLocked(id)
	}
	s.settingsMu.Unlock()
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
	issueIndex := indexCaseIssues(allIssues)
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
	proposalDraftsByDec := make(map[string]*app.ProposalDraft)
	ciByDec := make(map[string]*delivery.ReleaseCIReport)
	gitopsByDec := make(map[string]*delivery.ReleaseGitOpsReport)
	canaryByDec := make(map[string]*delivery.ReleaseCanaryReport)
	docRefsByDec := make(map[string][]delivery.DocReference)
	contextsByDec := make(map[string]inboxDecisionContext)
	eventsByCase := make(map[string][]ledger.Event)
	progressByCase := map[string]*app.CaseProgress{}
	inquiriesByCase := make(map[string][]app.DecisionInquiry)
	docsByCase := make(map[string][]delivery.DocReference)
	caseCache := make(map[string]*caseflow.Case)
	for _, it := range fullCards {
		var evs []ledger.Event
		if strings.TrimSpace(it.CaseID) != "" {
			var loaded bool
			evs, loaded = eventsByCase[it.CaseID]
			if !loaded {
				cObj, events, lErr := s.svc.LoadCaseWithEvents(ctx, it.CaseID)
				evs = events
				eventsByCase[it.CaseID] = evs
				inquiriesByCase[it.CaseID] = app.ExtractDecisionInquiries(evs)
				docsByCase[it.CaseID], _ = s.svc.ListCaseDocReferences(ctx, it.CaseID, z, true)
				if lErr == nil && cObj != nil {
					caseCache[it.CaseID] = cObj
					if strings.TrimSpace(cObj.Goal) != "" {
						caseGoals[it.CaseID] = strings.TrimSpace(cObj.Goal)
					}
					if strings.TrimSpace(cObj.AssignedSession) != "" {
						caseSeats[it.CaseID] = cObj.AssignedSeat
						caseSessionsByCase[it.CaseID] = strings.TrimSpace(cObj.AssignedSession)
					}
					if links := s.svc.ResolveCaseExternalLinks(cObj, issueIndex.forCase(cObj), origins, z); len(links) > 0 {
						caseLinksByCase[it.CaseID] = links
					}
				}
			}
		}
		dc, ok := s.buildInboxDecisionContext(ctx, z, workspaceID, it, caseCache[it.CaseID], allRels, caseCache)
		if c := caseCache[it.CaseID]; c != nil && (workspaceID == "" || c.WorkspaceID == workspaceID) && (z == zone.Secure || c.Zone == z) {
			if progressByCase[c.ID] == nil {
				p := s.svc.CaseProgress(ctx, c, eventsByCase[c.ID])
				progressByCase[c.ID] = &p
			}
			dc.Progress = progressByCase[c.ID]
		}
		if ok || dc.Progress != nil {
			contextsByDec[it.DecisionID] = dc
		}
		if app.IsEditableProposal(it) {
			if c := caseCache[it.CaseID]; c != nil && (workspaceID == "" || c.WorkspaceID == workspaceID) && (z == zone.Secure || c.Zone == z) {
				if draft, err := s.svc.ProposalDraftFor(ctx, c, it, "", ""); err == nil {
					proposalDraftsByDec[it.DecisionID] = draft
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
	activeReleases := make([]map[string]any, 0)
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
			activeReleases = append(activeReleases, map[string]any{
				"release_id":   rel.ReleaseID,
				"version":      rel.Version,
				"title":        rel.Title,
				"state":        rel.State,
				"workspace_id": rel.WorkspaceID,
			})
		}
	}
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
		"seat_names":                seatDisplayNames(seats, availableSeats),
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
	} else if r.URL.Query().Get("view") != "summary" || r.URL.Query().Get("board") != "1" || detailResourceID(r, "inbox") != "" {
		// The board loads session choices on demand from the selected seat.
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

	approving := req.Option == "approve_defect" || req.Option == "admit_case"
	if approving {
		if req.SeatID != "" || req.SessionID != "" || req.Directive != "" {
			proposalDenied(w)
			return
		}
		if c, err := s.svc.LoadCase(r.Context(), req.CaseID); err == nil {
			if prior, ok := c.Decisions[req.DecisionID]; ok && prior.Resolved && (prior.Defect != nil || prior.Kind == caseflow.KindCasePropose) {
				if !s.workspaceDecisionAllowed(r, prior) {
					proposalDenied(w)
					return
				}
				if err := s.svc.CheckProposalRetry(r.Context(), c.ID, prior.DecisionID, req.Option, proposalOverride); err != nil {
					if !proposalError(w, err) {
						proposalDenied(w)
					}
					return
				}
				writeNoStoreJSON(w, 200, map[string]any{"resolved": true, "decision_id": prior.DecisionID, "next_snapshot_token": currSnap, "snapshot_token": currSnap})
				return
			}
		}
	}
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
	if wsHeader := strings.TrimSpace(r.Header.Get("X-Nerv-Workspace")); wsHeader != "" {
		optAllowed := slices.ContainsFunc(card.Options, func(o caseflow.DecisionOption) bool { return o.OptionID == req.Option }) ||
			slices.Contains(card.SystemActions, req.Option) ||
			(req.Option == "answer_text" && card.NativeQuestion != nil)
		wsOverrideBlocked := proposalOverride != nil && proposalOverride.WorkspaceID != "" && proposalOverride.WorkspaceID != wsHeader
		if !s.workspaceDecisionAllowed(r, *card) || req.Directive != "" || req.SeatID != "" || req.SessionID != "" || !optAllowed || wsOverrideBlocked {
			if approving {
				proposalDenied(w)
				return
			}
			writeJSONError(w, 403, "decision unavailable")
			return
		}
	}
	targetSeat := strings.TrimSpace(req.SeatID)
	targetSess := strings.TrimSpace(req.SessionID)
	directive := strings.TrimSpace(req.Directive)
	if card.Kind == caseflow.KindAgentClarify && strings.HasPrefix(req.Option, "answer_") && (targetSeat != "" || targetSess != "" || directive != "" || proposalOverride != nil) {
		writeJSONError(w, http.StatusBadRequest, "답변으로 담당자를 변경할 수 없습니다. 수정 배정을 별도로 요청하세요")
		return
	}
	handler := decisionResolveHandlers[card.Kind]
	if handler.validate != nil {
		if err := handler.validate(card, req.Option); err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if req.Option == "custom_directive" && directive == "" {
		writeJSONError(w, http.StatusBadRequest, "실행 지침을 입력하세요.")
		return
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
	// Resolving a live question removes it, so decide whether to restart now.
	shouldDispatch := req.Option == "custom_directive" ||
		(handler.dispatch != nil && handler.dispatch(s, card, req.Option))
	if req.Option == caseflow.AssignRepair {
		if card.Repair == nil || targetSeat != "" || targetSess != "" || directive != "" || proposalOverride != nil || req.Answer != "" {
			writeJSONError(w, 400, "배정 대상을 변경할 수 없습니다. 수신함을 새로고침하세요")
			return
		}
		err = s.svc.ApproveRepair(r.Context(), req.CaseID, req.DecisionID, s.webActorID(r))
		if errors.Is(err, port.ErrLedgerSeqConflict) {
			writeJSONError(w, http.StatusConflict, "승인 중 케이스가 변경되어 수정 배정을 중단했습니다. 수신함을 새로고침하고 담당자와 상태를 확인하세요.")
			return
		}
	} else if req.Option == "answer_text" && card.NativeQuestion != nil {
		err = s.svc.AnswerNativeQuestion(r.Context(), req.CaseID, req.DecisionID, req.Answer)
	} else {
		err = s.svc.ResolveDecisionVerifiedWithOverride(r.Context(), req.CaseID, req.DecisionID, req.Option, req.EvidenceToken, s.webActorID(r), proposalOverride)
	}
	if err != nil {
		if proposalError(w, err) {
			return
		}
		if errors.Is(err, app.ErrIssueAlreadyAssigned) {
			writeJSONError(w, http.StatusConflict, err.Error())
			return
		}
		if approving {
			if errors.Is(err, port.ErrLedgerSeqConflict) {
				writeNoStoreJSON(w, 409, map[string]any{"code": "proposal_target_changed", "error": "reload proposal"})
				return
			}
			proposalError(w, &app.ProposalError{Code: "proposal_invalid", Message: err.Error(), Field: "proposal_override"})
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
	resp := map[string]any{"resolved": true, "published": false, "decision_id": req.DecisionID}
	if handler.afterResolve != nil {
		handler.afterResolve(s, r.Context(), card, req.Option, targetSeat, targetSess, resp)
	}
	s.broadcastSSE(zone.Secure)
	s.broadcastSSE(zone.Open)
	if req.Option == caseflow.AssignRepair {
		resp["assigned_seat"] = card.Repair.TargetSeat
		c, e := s.svc.LoadCase(r.Context(), req.CaseID)
		if e == nil && c != nil && c.Repair != nil && c.Repair.DecisionID == req.DecisionID && c.AssignedSeat == card.Repair.TargetSeat && c.State == caseflow.Coordinating {
			id, queued, _, accepted := s.enqueueOrDispatchSolve(c, app.AutonomousSolveRequest{CaseID: c.ID, SeatID: c.AssignedSeat, SessionID: c.AssignedSession, RepairDecisionID: req.DecisionID})
			if accepted {
				resp["repair_accepted"], resp["queued"], resp["request_id"] = true, queued, id
				if err := s.svc.RecordCaseAgentOutput(c.Zone, app.CaseAgentOutputEntry{CaseID: c.ID, Zone: c.Zone, SeatID: c.AssignedSeat, RunID: id, TaskID: "repair_dispatch", Mode: "dispatch", Status: app.OutputStatusCompleted, Excerpt: "수정 실행 요청 접수 · " + req.DecisionID}); err != nil {
					resp["action_error"] = "접수 이력 기록 실패. 중복 요청 전에 케이스 실행 상태를 확인하세요."
				}
			}
		}
		if resp["repair_accepted"] != true {
			resp["action_error"] = "담당자 변경 후 실행 요청을 접수하지 못했습니다. 진행 중인 실행과 보류 상태를 확인하고 기존 케이스에서 재개하세요."
		}
	} else if shouldDispatch && card.IsDefectRecheck(req.Option) {
		c, events, err := s.svc.LoadCaseWithEvents(r.Context(), req.CaseID)
		if err != nil || c == nil || !s.svc.HasInvestigationEngine() || s.bgCtx == nil || s.bgCtx.Err() != nil {
			resp["action_error"] = "재검증 실행 환경 또는 케이스를 확인할 수 없습니다"
		} else if seq, reason := s.svc.DefectRecheckDispatch(r.Context(), c, events, req.DecisionID); reason != "" {
			resp["action_error"] = reason
		} else if s.svc.DependencyRemaining(r.Context(), c) > 0 {
			resp["dependency_wait"] = true
		} else {
			id, queued, _, ok := s.enqueueOrDispatchSolve(c, app.AutonomousSolveRequest{CaseID: c.ID, SeatID: c.AssignedSeat, SessionID: c.AssignedSession, Dispatch: app.CaseDispatch{Source: "dependencies", DependencySeq: seq}})
			resp["auto_investigating"], resp["queued"], resp["request_id"] = ok, queued, id
			if !ok {
				resp["action_error"] = "재검증 실행 또는 대기열 등록을 확인하지 못했습니다. 기존 실행과 대기열을 확인하세요."
			}
		}
	} else if shouldDispatch {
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
	if nextInbox, nextErr := s.reviewInbox(r.Context()); nextErr == nil {
		nextSnap := webInboxSnapshot(nextInbox)
		resp["snapshot_token"] = nextSnap
		resp["next_snapshot_token"] = nextSnap
	}
	writeNoStoreJSON(w, http.StatusOK, resp)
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
	received := time.Now().UTC()
	sum, err := s.svc.HandleExternalWebhookWithPRNotify(r.Context(), name, headers, body, func(verified app.SyncSummary) {
		s.enqueuePRChanges(verified, received)
	})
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
