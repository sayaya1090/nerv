package web

import (
	"context"
	"errors"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
)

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
	// Remote peer workspace metadata gossip & non-sensitive digest exchange.
	if (r.Method == http.MethodPost && r.URL.Path == "/api/peers/workspace-meta/gossip") ||
		(r.Method == http.MethodGet && r.URL.Path == "/api/peers/workspace-meta/digest") {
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
				allowed = allowed || pattern == "POST /api/remote-handoffs" || pattern == "POST /api/cases/{caseID}/solve" || pattern == "POST /api/cases/{caseID}/steer" || pattern == "POST /api/runs/{runID}/interrupt" || pattern == "POST /api/runs/{runID}/steer"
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
	s.mux.HandleFunc("POST /api/cases/{caseID}/release-options", s.handleUpdateCaseReleaseOptions)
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
	s.mux.HandleFunc("GET /api/seats/{seatID}/sessions/{sessionID}/controls", s.handleGetSeatSessionControls)
	s.mux.HandleFunc("POST /api/seats/{seatID}/sessions/{sessionID}/compact", s.handleCompactSeatSession)
	s.mux.HandleFunc("POST /api/seats/{seatID}/sessions/{sessionID}/council-mode", s.handleSetSeatSessionCouncilMode)
	s.mux.HandleFunc("GET /api/seat-folder", s.handleSeatFolder)
	s.mux.HandleFunc("POST /api/seats", s.handleProvisionSeat)
	s.mux.HandleFunc("POST /api/team-roles", s.handleTeamRoles)
	s.mux.HandleFunc("POST /api/judges", s.handleSaveJudge)
	s.mux.HandleFunc("POST /api/judges/diagnose-roles", s.handleDiagnoseRoleGaps)
	s.mux.HandleFunc("DELETE /api/seats/{seatID}", s.handleDeleteSeat)
	s.mux.HandleFunc("POST /api/seats/{seatID}/ask", s.handleAskSeat)
	s.mux.HandleFunc("POST /api/seats/{seatID}/cancel", s.handleCancelSeatRun)
	s.mux.HandleFunc("POST /api/runs/{runID}/interrupt", s.handleInterruptRun)
	s.mux.HandleFunc("POST /api/runs/{runID}/steer", s.handleSteerRun)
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
