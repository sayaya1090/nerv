package web

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// Config parameterizes the Go BFF + SSE server (`cmd/nerv-web`, docs/WEB_UI.md §5).
type Config struct {
	SessionToken  string
	StaticRoot    string // optional compiled GWT assets directory
	SSEPollPeriod time.Duration
}

// MenuEntry represents a server-driven navigation rail destination (`GET /api/menus`).
type MenuEntry struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Path  string `json:"path"`
	Badge int    `json:"badge,omitempty"`
}

// Server serves NERV's zone-aware REST API, single-stream SSE (`/api/events`), and GWT static assets
// enforcing session-token authentication, Origin CSRF checks, and GWT cache-control invariants.
type Server struct {
	svc        *app.Service
	store      port.LedgerStore
	token      string
	staticRoot string
	pollPeriod time.Duration
	mux        *http.ServeMux
}

// NewServer constructs a hardened NERV Web BFF handler around svc and store.
func NewServer(svc *app.Service, store port.LedgerStore, cfg Config) (*Server, error) {
	tok := strings.TrimSpace(cfg.SessionToken)
	if tok == "" {
		raw := make([]byte, 32)
		if _, err := rand.Read(raw); err != nil {
			return nil, err
		}
		tok = hex.EncodeToString(raw)
	}
	poll := cfg.SSEPollPeriod
	if poll <= 0 {
		poll = 150 * time.Millisecond
	}
	s := &Server{
		svc:        svc,
		store:      store,
		token:      tok,
		staticRoot: strings.TrimSpace(cfg.StaticRoot),
		pollPeriod: poll,
		mux:        http.NewServeMux(),
	}
	s.registerRoutes()
	return s, nil
}

// Token returns the active session token required on mutating requests (`X-Nerv-Token`).
func (s *Server) Token() string {
	return s.token
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if isMutatingMethod(r.Method) {
		if !s.checkOrigin(r) {
			writeJSONError(w, http.StatusForbidden, "cross-origin state mutation blocked")
			return
		}
		if !s.checkToken(r) {
			writeJSONError(w, http.StatusUnauthorized, "missing or invalid session token")
			return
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
	z, ok := parseZoneParam(w, r)
	if !ok {
		return
	}
	var menus []MenuEntry
	if z == zone.Secure {
		_, inbox, _ := s.svc.OrderedInbox(r.Context())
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
	z, ok := parseZoneParam(w, r)
	if !ok {
		return
	}
	if z != zone.Secure {
		writeJSONError(w, http.StatusForbidden, "manager decision inbox requires secure zone")
		return
	}
	_, items, err := s.svc.OrderedInbox(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"snapshot_token": app.InboxSnapshotToken(items),
		"items":          items,
	})
}

func (s *Server) handleResolveDecision(w http.ResponseWriter, r *http.Request) {
	var req struct {
		CaseID        string `json:"case_id"`
		DecisionID    string `json:"decision_id"`
		Option        string `json:"option"`
		SnapshotToken string `json:"snapshot_token"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if strings.TrimSpace(req.SnapshotToken) != "" {
		_, currentInbox, err := s.svc.OrderedInbox(r.Context())
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		currSnap := app.InboxSnapshotToken(currentInbox)
		if req.SnapshotToken != currSnap {
			writeNoStoreJSON(w, http.StatusConflict, map[string]any{
				"error":          "inbox queue shifted since snapshot; refresh before resolving",
				"snapshot_token": currSnap,
			})
			return
		}
	}
	if err := s.svc.ResolveDecision(r.Context(), req.CaseID, req.DecisionID, req.Option); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{"resolved": true, "decision_id": req.DecisionID})
}

func (s *Server) handleCases(w http.ResponseWriter, r *http.Request) {
	z, ok := parseZoneParam(w, r)
	if !ok {
		return
	}
	ids, err := s.store.ListCases(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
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
		cases = append(cases, c)
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{"zone": z, "cases": cases})
}

func (s *Server) handleSecureHub(w http.ResponseWriter, r *http.Request) {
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
		out = append(out, hubItem{ArtifactRecord: rec, Tainted: tainted[key]})
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{"zone": readerZone, "artifacts": out})
}

func (s *Server) handleSeats(w http.ResponseWriter, r *http.Request) {
	z, ok := parseZoneParam(w, r)
	if !ok {
		return
	}
	seats, err := s.svc.ListSeats(r.Context(), z)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{"zone": z, "seats": seats})
}

func (s *Server) handlePruneDossier(w http.ResponseWriter, r *http.Request) {
	z, ok := parseZoneParam(w, r)
	if !ok {
		return
	}
	if s.svc.Dossiers() == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "dossier store not configured")
		return
	}
	seatID := r.PathValue("seatID")
	entryID := r.PathValue("entryID")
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
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	evBytes, _ := json.Marshal(map[string]any{"seat_id": seatID, "removed_id": entryID, "actor": "manager"})
	if _, err := s.store.AppendGlobal(r.Context(), z, ledger.Event{
		Type: ledger.DossierPruned, Zone: z,
		Actor: ledger.Actor{Kind: "manager", ID: "web"}, Data: evBytes,
	}); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{"pruned": true, "seat_id": seatID, "removed_id": entryID})
}

func (s *Server) handleReleases(w http.ResponseWriter, r *http.Request) {
	z, ok := parseZoneParam(w, r)
	if !ok {
		return
	}
	rels, err := s.svc.ListReleases(r.Context(), z)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	issues, _ := s.svc.ListIssues(r.Context(), z)
	issueMap := make(map[string]delivery.Issue, len(issues))
	for _, iss := range issues {
		issueMap[iss.IssueID] = iss
	}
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
		out = append(out, releaseView{Release: rel, Readiness: rel.CheckReadiness(issueMap, resolved)})
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{"zone": z, "releases": out})
}

func (s *Server) handleAgents(w http.ResponseWriter, r *http.Request) {
	z, ok := parseZoneParam(w, r)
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

// handleSSE owns the single per-tab `/api/events` stream (WEB_UI.md §3.3), delivering zone-isolated ledger deltas.
func (s *Server) handleSSE(w http.ResponseWriter, r *http.Request) {
	z, ok := parseZoneParam(w, r)
	if !ok {
		return
	}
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
		case <-ticker.C:
			if err := sendDelta(); err != nil {
				return
			}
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
			candidate := filepath.Join(s.staticRoot, cleanRel)
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
				http.ServeFile(w, r, candidate)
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
		idx := filepath.Join(s.staticRoot, "index.html")
		if _, err := os.Stat(idx); err == nil {
			http.ServeFile(w, r, idx)
			return
		}
	}
	_, _ = w.Write([]byte(defaultShellHTML))
}

func setAssetCacheHeaders(w http.ResponseWriter, urlPath string) {
	switch {
	case strings.HasSuffix(urlPath, ".cache.js") || strings.HasPrefix(urlPath, "/vendor/") || strings.HasPrefix(urlPath, "/fonts/"):
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	default:
		w.Header().Set("Cache-Control", "no-store")
	}
}

func (s *Server) checkToken(r *http.Request) bool {
	got := strings.TrimSpace(r.Header.Get("X-Nerv-Token"))
	if got == "" {
		if bearer, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
			got = strings.TrimSpace(bearer)
		}
	}
	if len(got) != len(s.token) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(s.token)) == 1
}

func (s *Server) checkOrigin(r *http.Request) bool {
	orig := strings.TrimSpace(r.Header.Get("Origin"))
	if orig == "" {
		return true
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

func parseZoneParam(w http.ResponseWriter, r *http.Request) (zone.Zone, bool) {
	raw := strings.TrimSpace(r.URL.Query().Get("zone"))
	if raw == "" {
		return zone.Secure, true
	}
	z := zone.Zone(raw)
	if !z.Valid() {
		writeJSONError(w, http.StatusBadRequest, "invalid zone parameter")
		return "", false
	}
	return z, true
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
