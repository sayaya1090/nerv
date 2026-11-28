package web

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/dossier"
	"github.com/sayaya1090/nerv/internal/core/forecast"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

const sessionCookieName = "__nerv_session"

// Config parameterizes the Go BFF + SSE server (`cmd/nerv-web`, docs/WEB_UI.md §5).
type Config struct {
	SessionToken  string   // manager token granting both secure & open zone access
	OpenToken     string   // optional restricted viewer token confined strictly to open zone
	AllowedHosts  []string // optional extra Host headers beyond 127.0.0.1 / localhost / [::1]
	StaticRoot    string   // optional compiled GWT assets directory
	SSEPollPeriod time.Duration
	MaxSSEClients int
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
	privSecureManager
)

// Server serves NERV's zone-aware REST API, single-stream SSE (`/api/events`), and GWT static assets
// enforcing Host-header DNS-rebinding checks, mandatory token auth across ALL `/api/*` routes (including GET & SSE),
// zone-bound token privileges, mandatory snapshot tokens, symlink-safe static serving, and bounded SSE fanout.
type Server struct {
	svc           *app.Service
	store         port.LedgerStore
	secureToken   string
	openToken     string
	allowedHosts  map[string]bool
	staticRoot    string
	pollPeriod    time.Duration
	maxSSEClients int32
	activeSSE     atomic.Int32

	resolveMu   sync.Mutex
	subMu       sync.Mutex
	subscribers map[chan struct{}]zone.Zone

	mux *http.ServeMux
}

// NewServer constructs a hardened NERV Web BFF handler around svc and store.
func NewServer(svc *app.Service, store port.LedgerStore, cfg Config) (*Server, error) {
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
	for _, h := range cfg.AllowedHosts {
		clean := normalizeHostOnly(h)
		if clean != "" {
			hosts[clean] = true
		}
	}

	poll := cfg.SSEPollPeriod
	if poll <= 0 {
		poll = 1 * time.Second
	}
	maxSSE := cfg.MaxSSEClients
	if maxSSE <= 0 {
		maxSSE = 16
	}

	s := &Server{
		svc:           svc,
		store:         store,
		secureToken:   secTok,
		openToken:     opTok,
		allowedHosts:  hosts,
		staticRoot:    strings.TrimSpace(cfg.StaticRoot),
		pollPeriod:    poll,
		maxSSEClients: int32(maxSSE),
		subscribers:   make(map[chan struct{}]zone.Zone),
		mux:           http.NewServeMux(),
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
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'")

	// 1. DNS Rebinding Defense: enforce strict Host header allowlist on EVERY request!
	if !s.isAllowedHost(r.Host) {
		writeJSONError(w, http.StatusForbidden, "forbidden Host header (DNS rebinding guard)")
		return
	}

	// 2. Authenticate ALL `/api/*` requests (including GET and SSE!), never serving unauthenticated data!
	if strings.HasPrefix(r.URL.Path, "/api/") {
		priv := s.authenticate(r)
		if priv == privUnauthenticated {
			writeJSONError(w, http.StatusUnauthorized, "missing or invalid session token")
			return
		}
		if isMutatingMethod(r.Method) {
			if !s.checkOrigin(r) {
				writeJSONError(w, http.StatusForbidden, "cross-origin state mutation blocked")
				return
			}
			// Open-only viewer tokens cannot perform manager state mutations!
			if priv != privSecureManager {
				writeJSONError(w, http.StatusForbidden, "mutation requires secure manager session token")
				return
			}
		}
	}

	s.mux.ServeHTTP(w, r)
}

func (s *Server) registerRoutes() {
	s.mux.HandleFunc("GET /api/menus", s.handleMenus)
	s.mux.HandleFunc("GET /api/inbox", s.handleInbox)
	s.mux.HandleFunc("POST /api/decisions/resolve", s.handleResolveDecision)
	s.mux.HandleFunc("GET /api/cases", s.handleCases)
	s.mux.HandleFunc("GET /api/secure/hub", s.handleSecureHub)
	s.mux.HandleFunc("GET /api/open/hub", s.handleOpenHub)
	s.mux.HandleFunc("GET /api/seats", s.handleSeats)
	s.mux.HandleFunc("DELETE /api/seats/{seatID}/dossier/{entryID}", s.handlePruneDossier)
	s.mux.HandleFunc("GET /api/releases", s.handleReleases)
	s.mux.HandleFunc("GET /api/agents", s.handleAgents)
	s.mux.HandleFunc("GET /api/events", s.handleSSE)
	s.mux.HandleFunc("/", s.handleAssetsOrCleanURL)
}

func (s *Server) handleMenus(w http.ResponseWriter, r *http.Request) {
	z, ok := s.authorizeZoneParam(w, r)
	if !ok {
		return
	}
	var menus []MenuEntry
	if z == zone.Secure {
		inbox, _ := s.reviewInbox(r.Context())
		menus = append(menus, MenuEntry{ID: "inbox", Title: "결정 수신함", Path: "/inbox", Badge: len(inbox)})
	}
	caseIDs, _ := s.store.ListCases(r.Context())
	visibleCases := 0
	for _, cid := range caseIDs {
		if c, err := s.svc.LoadCase(r.Context(), cid); err == nil {
			if z == zone.Secure || c.Zone == zone.Open {
				visibleCases++
			}
		}
	}
	menus = append(menus,
		MenuEntry{ID: "cases", Title: "케이스 상황판", Path: "/cases", Badge: visibleCases},
		MenuEntry{ID: "hub", Title: "공유 산출물 허브", Path: "/hub"},
		MenuEntry{ID: "seats", Title: "9대 직군 · Dossier", Path: "/seats"},
		MenuEntry{ID: "releases", Title: "릴리즈 · 배포 관문", Path: "/releases"},
		MenuEntry{ID: "agents", Title: "에이전트 가동 상태", Path: "/agents"},
	)
	writeNoStoreJSON(w, http.StatusOK, map[string]any{"zone": z, "menus": menus})
}

func (s *Server) handleInbox(w http.ResponseWriter, r *http.Request) {
	if s.authenticate(r) != privSecureManager {
		writeJSONError(w, http.StatusForbidden, "manager decision inbox requires secure manager privilege")
		return
	}
	z, ok := s.authorizeZoneParam(w, r)
	if !ok {
		return
	}
	if z != zone.Secure {
		writeJSONError(w, http.StatusForbidden, "manager decision inbox requires secure zone")
		return
	}
	items, err := s.reviewInbox(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"snapshot_token": webInboxSnapshot(items),
		"items":          items,
	})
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
		EvidenceViewed *bool  `json:"evidence_viewed,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON body")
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
	if req.EvidenceViewed != nil && !*req.EvidenceViewed && card.RiskTier == caseflow.RiskHigh &&
		req.Option != "defer" && req.Option != "abort_case" && !strings.HasPrefix(req.Option, "reject_") {
		writeJSONError(w, http.StatusBadRequest, "high-risk decision requires reviewing evidence before approval")
		return
	}
	publish := card.Kind == caseflow.KindDeclassify && (req.Option == "approve_public" || req.Option == "approve_declass")
	if publish && (card.Declassify == nil || card.Declassify.SourceSHA256 == "" || card.Declassify.PublicPayloadSHA256 == "") {
		writeJSONError(w, http.StatusBadRequest, "원본과 공개본의 검토 해시가 필요합니다. 반출을 다시 요청하세요.")
		return
	}
	if err := s.svc.ResolveDecision(r.Context(), req.CaseID, req.DecisionID, req.Option); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.broadcastSSE(zone.Secure)
	s.broadcastSSE(zone.Open)
	resp := map[string]any{"resolved": true, "published": publish, "decision_id": req.DecisionID}
	if publish {
		resp["published_uri"] = card.Declassify.TargetPublicURI
	}
	writeNoStoreJSON(w, http.StatusOK, resp)
}

func (s *Server) handleCases(w http.ResponseWriter, r *http.Request) {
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
	type caseView struct {
		*caseflow.Case
		Forecast  forecast.View     `json:"forecast"`
		GateTasks []taskGateSummary `json:"gate_tasks,omitempty"`
	}
	var cases []any
	for _, id := range ids {
		c, err := s.svc.LoadCase(r.Context(), id)
		if err != nil {
			continue
		}
		if z == zone.Open && c.Zone != zone.Open {
			continue
		}
		if z == zone.Open {
			for decID, decision := range c.Decisions {
				if decision.Kind == caseflow.KindDeclassify {
					delete(c.Decisions, decID)
				}
			}
		}
		fv := forecast.Compute(c, nil, nil, nil, nil, 1)
		var gateTasks []taskGateSummary
		if evs, rErr := s.store.ReadCase(r.Context(), id, 0); rErr == nil {
			byTask := make(map[string]taskGateSummary)
			var taskOrder []string
			for _, ev := range evs {
				if ev.Type != ledger.GateEvaluated {
					continue
				}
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
			for _, tid := range taskOrder {
				gateTasks = append(gateTasks, byTask[tid])
			}
		}
		cases = append(cases, caseView{Case: c, Forecast: fv, GateTasks: gateTasks})
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{"zone": z, "cases": cases})
}

func (s *Server) handleSecureHub(w http.ResponseWriter, r *http.Request) {
	if s.authenticate(r) != privSecureManager {
		writeJSONError(w, http.StatusForbidden, "secure hub requires secure manager privilege")
		return
	}
	s.serveHubForZone(w, r, zone.Secure)
}

func (s *Server) handleOpenHub(w http.ResponseWriter, r *http.Request) {
	// SECURITY INVARIANT (WEB_UI.md §4.3): /api/open/hub reads ONLY ledger/open/global.jsonl!
	s.serveHubForZone(w, r, zone.Open)
}

func (s *Server) serveHubForZone(w http.ResponseWriter, r *http.Request, readerZone zone.Zone) {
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
	type hubItem struct {
		port.ArtifactRecord
		Tainted bool `json:"tainted"`
	}
	out := make([]hubItem, 0, len(list))
	for _, rec := range list {
		key := fmt.Sprintf("%s@v%d", rec.ArtifactURI, rec.Version)
		if rec.Content == "" {
			if bodyBytes, _, cErr := s.svc.Artifacts().ReadContent(r.Context(), readerZone, key); cErr == nil && len(bodyBytes) > 0 {
				const maxPreviewBytes = 8192
				if len(bodyBytes) > maxPreviewBytes {
					rec.Content = string(bodyBytes[:maxPreviewBytes]) + "\n… (생략)"
				} else {
					rec.Content = string(bodyBytes)
				}
			}
		}
		out = append(out, hubItem{ArtifactRecord: rec, Tainted: tainted[key]})
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{"zone": readerZone, "artifacts": out})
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
	writeNoStoreJSON(w, http.StatusOK, map[string]any{"zone": z, "seats": seats, "dossiers": dossiers})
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
	var resolved map[string]delivery.VerifiedDecision
	if z == zone.Secure {
		resolved, _ = s.svc.AllResolvedDecisions(r.Context())
	}
	type releaseView struct {
		Release   delivery.Release         `json:"release"`
		Readiness delivery.ReadinessReport `json:"readiness"`
	}
	out := make([]releaseView, 0, len(rels))
	for _, rel := range rels {
		out = append(out, releaseView{Release: rel, Readiness: rel.CheckReadiness(issues, resolved)})
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{"zone": z, "releases": out})
}

func (s *Server) handleAgents(w http.ResponseWriter, r *http.Request) {
	z, ok := s.authorizeZoneParam(w, r)
	if !ok {
		return
	}
	fleet, err := s.svc.ListDelegateStatuses(r.Context(), z)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{"zone": z, "agents": fleet})
}

// handleSSE owns the single per-tab `/api/events` stream (WEB_UI.md §3.3), enforcing connection bounds
// and zone-bound token authorization.
func (s *Server) handleSSE(w http.ResponseWriter, r *http.Request) {
	z, ok := s.authorizeZoneParam(w, r)
	if !ok {
		return
	}
	if s.activeSSE.Add(1) > s.maxSSEClients {
		s.activeSSE.Add(-1)
		writeJSONError(w, http.StatusTooManyRequests, "maximum concurrent SSE connections exceeded")
		return
	}
	defer s.activeSSE.Add(-1)

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSONError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	var fromSeq int64
	if raw := strings.TrimSpace(r.URL.Query().Get("from_seq")); raw != "" {
		if parsed, err := strconv.ParseInt(raw, 10, 64); err == nil && parsed >= 0 {
			fromSeq = parsed
		}
	}

	wakeCh := make(chan struct{}, 1)
	s.subMu.Lock()
	s.subscribers[wakeCh] = z
	s.subMu.Unlock()
	defer func() {
		s.subMu.Lock()
		delete(s.subscribers, wakeCh)
		s.subMu.Unlock()
	}()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprintf(w, ": nerv-sse-connected zone=%s\n\n", z)
	flusher.Flush()

	sendDelta := func() error {
		evs, err := s.store.ReadGlobal(r.Context(), z, z, fromSeq)
		if err != nil {
			return err
		}
		for _, ev := range evs {
			b, err := json.Marshal(ev)
			if err != nil {
				continue
			}
			_, _ = fmt.Fprintf(w, "id: %d\nevent: ledger\ndata: %s\n\n", ev.Seq, string(b))
			fromSeq = ev.Seq
		}
		if len(evs) > 0 {
			flusher.Flush()
		}
		return nil
	}

	_ = sendDelta()
	if r.URL.Query().Get("once") == "1" {
		return
	}

	ticker := time.NewTicker(s.pollPeriod)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-wakeCh:
			if z == zone.Secure {
				if _, err := fmt.Fprint(w, "event: inbox.changed\ndata: {}\n\n"); err != nil {
					return
				}
			}
			if _, err := fmt.Fprintf(w, "event: state.changed\ndata: {\"zone\":%q}\n\n", z); err != nil {
				return
			}
			flusher.Flush()

			if err := sendDelta(); err != nil {
				return
			}
		case <-ticker.C:
			if err := sendDelta(); err != nil {
				return
			}
		}
	}
}

func (s *Server) broadcastSSE(z zone.Zone) {
	s.subMu.Lock()
	defer s.subMu.Unlock()
	for ch, subscribed := range s.subscribers {
		if subscribed != z {
			continue
		}
		select {
		case ch <- struct{}{}:
		default:
		}
	}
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
				http.ServeFile(w, r, realFile)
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
			http.ServeFile(w, r, realIdx)
			return
		}
	}
	_, _ = w.Write([]byte(defaultShellHTML))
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

func (s *Server) authenticate(r *http.Request) authPrivilege {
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
	return strings.EqualFold(u.Host, r.Host)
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
