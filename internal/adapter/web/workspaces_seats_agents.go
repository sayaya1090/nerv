package web

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/adapter/delegate"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/dossier"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/telemetry"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func (s *Server) handleWorkspaceSeats(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	ws, ok := s.svc.Workspace(wc.current.ID)
	if !ok {
		writeJSONError(w, http.StatusNotFound, "workspace not found")
		return
	}
	z := wc.zone
	allSeats, err := s.svc.ListSeats(r.Context(), z)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "cannot read workspace seats")
		return
	}
	roles, _ := s.svc.TeamRoles(z)
	filteredSeats := make(map[string]archetype.Seat)
	for id, st := range allSeats {
		if z == zone.Open && st.Zone != zone.Open {
			continue
		}
		if slices.Contains(ws.Seats, id) {
			if strings.TrimSpace(st.Responsibility) == "" {
				if ds := roles.Duties(id); len(ds) > 0 {
					st.Responsibility = strings.Join(ds, ", ")
				}
			}
			filteredSeats[id] = st
		}
	}

	type dossierView struct {
		*dossier.RoleDossier
		ActiveTokens int `json:"active_tokens"`
	}
	dossiers := make(map[string]dossierView)
	if s.svc.Dossiers() != nil {
		for seatID, st := range filteredSeats {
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
	allInquiries, _ := s.svc.SeatInquiriesForRuns(r.Context(), z, activeRuns)
	preferred := make(map[string]string, len(filteredSeats))
	filteredInquiries := make(map[string][]app.SeatInquiry, len(filteredSeats))
	prefSess := userDockSessionID(r, wc.current.ID)
	caseAccess := make(map[string]bool)
	for id := range filteredSeats {
		preferred[id] = workspace.SeatSessionID(wc.current.ID, id)
		var visible []app.SeatInquiry
		for _, inq := range allInquiries[id] {
			if inq.WorkspaceID != wc.current.ID {
				continue
			}
			if cid := strings.TrimSpace(inq.CaseID); cid != "" {
				allowed, checked := caseAccess[cid]
				if !checked {
					c, lErr := s.svc.LoadCase(r.Context(), cid)
					allowed = lErr == nil && c != nil && c.WorkspaceID == wc.current.ID && zone.CanFlowDirect(c.Zone, z)
					caseAccess[cid] = allowed
				}
				if !allowed {
					continue
				}
			}
			if inq.CaseID == "" && !workspaceRunVisible(wc.current.ID, prefSess, inq.WorkspaceID, inq.SessionID, id, "") {
				continue
			}
			visible = append(visible, inq)
		}
		if len(visible) > 0 {
			filteredInquiries[id] = visible
		}
	}
	type externalActiveRun struct {
		RunID          string `json:"run_id"`
		WorkspaceID    string `json:"workspace_id,omitempty"`
		CaseID         string `json:"case_id"`
		SeatID         string `json:"seat_id"`
		Mode           string `json:"mode"`
		RequestSummary string `json:"request_summary,omitempty"`
	}
	var visibleRuns []app.ActiveRunInfo
	var otherWorkspaceRuns []externalActiveRun
	for _, run := range activeRuns {
		if _, ok := filteredSeats[run.SeatID]; ok && workspaceRunVisible(wc.current.ID, prefSess, run.WorkspaceID, run.SessionID, run.SeatID, run.CaseID) {
			visibleRuns = append(visibleRuns, run)
			continue
		}
		if run.CaseID != "" && run.WorkspaceID != wc.current.ID && (run.Mode == "peer" || run.TaskID == "uphill_consult") {
			canSeeOther := wc.nodeAdmin || (run.WorkspaceID != "" && wc.session != nil && validWorkspaceRole(wc.session.grant.WorkspaceRoles[run.WorkspaceID]))
			if canSeeOther {
				otherWorkspaceRuns = append(otherWorkspaceRuns, externalActiveRun{
					RunID:          run.RunID,
					WorkspaceID:    run.WorkspaceID,
					CaseID:         run.CaseID,
					SeatID:         run.SeatID,
					Mode:           run.Mode,
					RequestSummary: run.RequestSummary,
				})
			}
		}
	}

	rawSessions, rawSessionMeta := s.svc.BuildSeatSessionsAndMeta(r.Context(), z, filteredSeats, filteredInquiries, visibleRuns, nil, nil)
	seatSessions := make(map[string][]string, len(filteredSeats))
	seatSessionMeta := make(map[string][]app.SeatSessionSummary, len(filteredSeats))
	for seatID := range filteredSeats {
		var kept []string
		for _, sid := range rawSessions[seatID] {
			if s.workspaceSessionAccessible(r, wc.current.ID, seatID, sid) {
				kept = append(kept, sid)
			}
		}
		if len(kept) > 0 {
			seatSessions[seatID] = kept
		}
		if metaList := rawSessionMeta[seatID]; len(metaList) > 0 {
			var keptMeta []app.SeatSessionSummary
			for _, m := range metaList {
				if s.workspaceSessionAccessible(r, wc.current.ID, seatID, m.SessionID) {
					keptMeta = append(keptMeta, m)
				}
			}
			if len(keptMeta) > 0 {
				seatSessionMeta[seatID] = keptMeta
			}
		}
	}

	r.Header.Set("X-Nerv-Workspace", wc.current.ID)
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"zone":                        z,
		"workspace_id":                wc.current.ID,
		"workspace_role":              wc.current.Role,
		"node_admin":                  wc.nodeAdmin,
		"can_manage_workspace_seats":  wc.isAdmin() && wc.isSecure(),
		"can_operate_workspace_seats": wc.canOperate() && wc.isSecure(),
		"deployment_tier":             s.svc.DeploymentTier(),
		"templates":                   archetype.All(),
		"template_routes":             s.svc.TemplateRoutes(z),
		"native_routes":               s.svc.NativeTemplateRoutes(z),
		"runtime_providers":           delegate.DiscoverRuntimeProviders(r.Context()),
		"endpoints":                   s.svc.ConfiguredEndpointNames(z),
		"endpoint_profiles":           s.svc.VisibleEndpointProfiles(z),
		"repos":                       ws.Repositories,
		"seats":                       filteredSeats,
		"seat_sessions":               seatSessions,
		"seat_session_meta":           seatSessionMeta,
		"preferred_sessions":          preferred,
		"private_session":             prefSess,
		"seat_runtime_states":         s.seatRuntimeStatesForRequest(r, z, filteredSeats, visibleRuns),
		"active_runs":                 visibleRuns,
		"other_workspace_runs":        otherWorkspaceRuns,
		"dossiers":                    dossiers,
		"inquiries":                   filteredInquiries,
		"routines":                    s.svc.ListCompanionRoutines(z, wc.current.ID, ""),
	})
}

func (s *Server) serveWorkspaceSeatActions(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) bool {
	switch wc.pattern {
	case "POST /api/seats":
		if !wc.isAdmin() || !wc.isSecure() {
			writeJSONError(w, http.StatusForbidden, "workspace administrator in secure zone required")
			return true
		}
		ws, ok := s.requireWorkspace(w, wc.current.ID, "workspace not found")
		if !ok {
			return true
		}
		s.provisionSeat(w, r, &ws)
		return true

	case "GET /api/seats/{seatID}/sessions":
		seatID, ok := parseSeatPathSegment(r.URL.EscapedPath(), 0)
		if !ok {
			writeJSONError(w, http.StatusBadRequest, "seatID is required")
			return true
		}
		ws, ok := s.requireWorkspace(w, wc.current.ID, "workspace not found")
		if !ok {
			return true
		}
		if !slices.Contains(ws.Seats, seatID) {
			writeJSONError(w, http.StatusNotFound, "agent outside workspace")
			return true
		}
		q := strings.TrimSpace(r.URL.Query().Get("q"))
		items, err := s.svc.SearchSeatSessions(r.Context(), wc.zone, seatID, q)
		if err != nil {
			status := http.StatusBadRequest
			if strings.Contains(err.Error(), "not provisioned") {
				status = http.StatusNotFound
			}
			writeJSONError(w, status, err.Error())
			return true
		}
		filtered := make([]app.SeatSessionSummary, 0, len(items))
		for _, it := range items {
			if s.workspaceSessionAccessible(r, wc.current.ID, seatID, it.SessionID) {
				filtered = append(filtered, it)
			}
		}
		writeNoStoreJSON(w, http.StatusOK, map[string]any{
			"seat_id":  seatID,
			"query":    q,
			"sessions": filtered,
		})
		return true

	case "GET /api/seats/{seatID}/sessions/{sessionID}":
		if !wc.isSecure() {
			writeJSONError(w, http.StatusForbidden, "seat session transcript requires secure zone")
			return true
		}
		seatID, ok1 := parseSeatPathSegment(r.URL.EscapedPath(), 0)
		sessionID, ok2 := parseSeatPathSegment(r.URL.EscapedPath(), 2)
		if !ok1 || !ok2 {
			writeJSONError(w, http.StatusBadRequest, "seatID and sessionID are required")
			return true
		}
		ws, ok := s.requireWorkspace(w, wc.current.ID, "workspace not found")
		if !ok {
			return true
		}
		if !slices.Contains(ws.Seats, seatID) {
			writeJSONError(w, http.StatusNotFound, "agent outside workspace")
			return true
		}
		if !s.workspaceSessionAccessible(r, wc.current.ID, seatID, sessionID) {
			writeJSONError(w, http.StatusForbidden, "session outside workspace")
			return true
		}
		turns, err := s.svc.LoadSeatSessionTranscript(r.Context(), zone.Secure, seatID, sessionID)
		if err != nil {
			status := http.StatusBadRequest
			if strings.Contains(err.Error(), "not provisioned") {
				status = http.StatusNotFound
			}
			writeJSONError(w, status, err.Error())
			return true
		}
		writeNoStoreJSON(w, http.StatusOK, map[string]any{
			"seat_id":    seatID,
			"session_id": sessionID,
			"turns":      turns,
		})
		return true

	case "POST /api/seats/{seatID}/dream":
		if !wc.canOperate() || !wc.isSecure() {
			writeJSONError(w, http.StatusForbidden, "workspace operator or admin in secure zone required")
			return true
		}
		seatID, ok := parseSeatPathSegment(r.URL.EscapedPath(), 0)
		if !ok {
			writeJSONError(w, http.StatusBadRequest, "missing seatID")
			return true
		}
		ws, ok := s.requireWorkspace(w, wc.current.ID, "workspace not found")
		if !ok {
			return true
		}
		if !slices.Contains(ws.Seats, seatID) {
			writeJSONError(w, http.StatusNotFound, "agent outside workspace")
			return true
		}
		s.mux.ServeHTTP(w, r)
		return true

	case "POST /api/seats/{seatID}/restart":
		if !wc.canOperate() || !wc.isSecure() {
			writeJSONError(w, http.StatusForbidden, "workspace operator or admin in secure zone required")
			return true
		}
		seatID, ok := parseSeatPathSegment(r.URL.EscapedPath(), 0)
		if !ok {
			writeJSONError(w, http.StatusBadRequest, "missing seatID")
			return true
		}
		ws, ok := s.requireWorkspace(w, wc.current.ID, "workspace not found")
		if !ok {
			return true
		}
		if !slices.Contains(ws.Seats, seatID) {
			writeJSONError(w, http.StatusNotFound, "agent outside workspace")
			return true
		}
		if s.isSeatSharedAcrossWorkspaces(ws.ID, seatID) {
			writeJSONError(w, http.StatusConflict, "다른 워크스페이스와 공유 중인 에이전트는 재부팅할 수 없습니다 (shared seat cannot be restarted from workspace)")
			return true
		}
		s.mux.ServeHTTP(w, r)
		return true

	case "POST /api/seats/{seatID}/switch":
		if !wc.isAdmin() || !wc.isSecure() {
			writeJSONError(w, http.StatusForbidden, "workspace administrator in secure zone required")
			return true
		}
		seatID, ok := parseSeatPathSegment(r.URL.EscapedPath(), 0)
		if !ok {
			writeJSONError(w, http.StatusBadRequest, "missing seatID")
			return true
		}
		ws, ok := s.requireWorkspace(w, wc.current.ID, "workspace not found")
		if !ok {
			return true
		}
		if !slices.Contains(ws.Seats, seatID) {
			writeJSONError(w, http.StatusNotFound, "agent outside workspace")
			return true
		}
		if s.isSeatSharedAcrossWorkspaces(ws.ID, seatID) {
			writeJSONError(w, http.StatusConflict, "다른 워크스페이스와 공유 중인 에이전트는 변경할 수 없습니다 (shared seat cannot be modified from workspace)")
			return true
		}
		rawBody, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, "invalid request body")
			return true
		}
		r.Body = io.NopCloser(bytes.NewReader(rawBody))
		var peek struct {
			NewRepoID *string `json:"new_repo_id,omitempty"`
			NewFolder *string `json:"new_folder,omitempty"`
		}
		if len(bytes.TrimSpace(rawBody)) > 0 && json.Unmarshal(rawBody, &peek) == nil {
			if peek.NewRepoID != nil {
				cleanRepo := strings.TrimSpace(*peek.NewRepoID)
				if cleanRepo != "" && !slices.Contains(ws.Repositories, cleanRepo) {
					writeJSONError(w, http.StatusForbidden, "repository outside workspace")
					return true
				}
			}
			if peek.NewFolder != nil {
				cleanFolder := strings.TrimSpace(*peek.NewFolder)
				if cleanFolder != "" {
					writeJSONError(w, http.StatusForbidden, "workspace administrators must bind seats to workspace repositories rather than host folders")
					return true
				}
				// Empty new_folder ("") means "not using a host folder" (or clearing one).
				// Only reject if the seat was previously bound to a host folder and no workspace repo is supplied.
				seats, sErr := s.svc.ListSeats(r.Context(), zone.Secure)
				curSeat := seats[seatID]
				if sErr == nil && strings.TrimSpace(curSeat.Folder) != "" {
					effRepo := strings.TrimSpace(curSeat.RepoID)
					if peek.NewRepoID != nil {
						effRepo = strings.TrimSpace(*peek.NewRepoID)
					}
					if effRepo == "" || !slices.Contains(ws.Repositories, effRepo) {
						writeJSONError(w, http.StatusForbidden, "workspace administrators must bind seats to workspace repositories rather than host folders")
						return true
					}
				}
			}
		}
		s.mux.ServeHTTP(w, r)
		return true

	case "DELETE /api/seats/{seatID}/dossier/{entryID}":
		if !wc.isAdmin() || !wc.isSecure() {
			writeJSONError(w, http.StatusForbidden, "workspace administrator in secure zone required")
			return true
		}
		seatID, ok := parseSeatPathSegment(r.URL.EscapedPath(), 0)
		if !ok {
			writeJSONError(w, http.StatusBadRequest, "missing seatID")
			return true
		}
		ws, ok := s.requireWorkspace(w, wc.current.ID, "workspace not found")
		if !ok {
			return true
		}
		if !slices.Contains(ws.Seats, seatID) {
			writeJSONError(w, http.StatusNotFound, "agent outside workspace")
			return true
		}
		if s.isSeatSharedAcrossWorkspaces(ws.ID, seatID) {
			writeJSONError(w, http.StatusConflict, "다른 워크스페이스와 공유 중인 에이전트의 도시에 기록은 삭제할 수 없습니다 (shared seat dossier cannot be modified from workspace)")
			return true
		}
		s.mux.ServeHTTP(w, r)
		return true

	case "DELETE /api/seats/{seatID}":
		if !wc.isAdmin() || !wc.isSecure() {
			writeJSONError(w, http.StatusForbidden, "workspace administrator in secure zone required")
			return true
		}
		seatID, ok := parseSeatPathSegment(r.URL.EscapedPath(), 0)
		if !ok {
			writeJSONError(w, http.StatusBadRequest, "missing seatID")
			return true
		}
		ws, ok := s.requireWorkspace(w, wc.current.ID, "workspace not found")
		if !ok {
			return true
		}
		if !slices.Contains(ws.Seats, seatID) {
			writeJSONError(w, http.StatusNotFound, "agent outside workspace")
			return true
		}
		if s.isSeatSharedAcrossWorkspaces(ws.ID, seatID) {
			writeJSONError(w, http.StatusConflict, "다른 워크스페이스와 공유 중인 에이전트는 삭제할 수 없습니다 (shared seat cannot be deleted from workspace)")
			return true
		}
		rawZone := strings.TrimSpace(r.URL.Query().Get("zone"))
		var seatZone zone.Zone
		if rawZone != "" {
			seatZone = zone.Zone(rawZone)
			if !seatZone.Valid() {
				writeJSONError(w, http.StatusBadRequest, "invalid zone parameter")
				return true
			}
		}
		if err := s.svc.RetireSeat(r.Context(), seatID, seatZone, "workspace admin deleted seat via web console"); err != nil {
			status := http.StatusBadRequest
			if strings.Contains(err.Error(), "not found") {
				status = http.StatusNotFound
			} else if errors.Is(err, app.ErrTierForbidsOpenZone) {
				status = http.StatusForbidden
			} else if strings.Contains(err.Error(), "실행 중인 작업") {
				status = http.StatusConflict
			}
			writeJSONError(w, status, err.Error())
			return true
		}
		if err := s.removeSeatFromWorkspaceConfig(ws.ID, seatID); err != nil {
			writeJSONError(w, http.StatusInternalServerError, "seat retired but could not persist workspace configuration: "+err.Error())
			return true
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
		return true
	}
	return false
}

func parseSeatPathSegment(escapedPath string, idx int) (string, bool) {
	rest := strings.TrimPrefix(escapedPath, "/api/seats/")
	if rest == escapedPath {
		return "", false
	}
	parts := strings.Split(rest, "/")
	if idx < 0 || idx >= len(parts) || parts[idx] == "" {
		return "", false
	}
	val, err := url.PathUnescape(parts[idx])
	if err != nil || strings.TrimSpace(val) == "" {
		return "", false
	}
	return strings.TrimSpace(val), true
}

func (s *Server) isSeatSharedAcrossWorkspaces(wsID, seatID string) bool {
	for _, other := range s.svc.Workspaces() {
		if other.ID != wsID && slices.Contains(other.Seats, seatID) {
			return true
		}
	}
	return false
}

func (s *Server) addSeatToWorkspaceConfig(wsID, seatID string) error {
	wsID = strings.TrimSpace(wsID)
	seatID = strings.TrimSpace(seatID)
	if wsID == "" || seatID == "" {
		return nil
	}
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()

	path := strings.TrimSpace(s.effectiveConfigPath())
	if path != "" {
		cfg, err := config.Load(path)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				log.Printf("warn: addSeatToWorkspaceConfig(%q, %q) failed to load %s: %v", wsID, seatID, path, err)
				return err
			}
		} else if cfg != nil && cfg.Workspaces != nil {
			if ws, ok := cfg.Workspaces[wsID]; ok {
				if !slices.Contains(ws.Seats, seatID) {
					ws.Seats = append(ws.Seats, seatID)
					cfg.Workspaces[wsID] = ws
					if err := config.SaveAtomic(path, cfg); err != nil {
						log.Printf("warn: addSeatToWorkspaceConfig(%q, %q) failed to save %s: %v", wsID, seatID, path, err)
						return err
					}
				}
				s.svc.WithWorkspaces(cfg.Workspaces)
				return nil
			}
		}
	}

	wsMap := make(map[string]workspace.Workspace)
	for _, w := range s.svc.Workspaces() {
		wsMap[w.ID] = w
	}
	if ws, ok := wsMap[wsID]; ok {
		if !slices.Contains(ws.Seats, seatID) {
			ws.Seats = append(ws.Seats, seatID)
			wsMap[wsID] = ws
			s.svc.WithWorkspaces(wsMap)
		}
	}
	return nil
}

func (s *Server) removeSeatFromWorkspaceConfig(wsID, seatID string) error {
	wsID = strings.TrimSpace(wsID)
	seatID = strings.TrimSpace(seatID)
	if wsID == "" || seatID == "" {
		return nil
	}
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()

	path := strings.TrimSpace(s.effectiveConfigPath())
	if path != "" {
		cfg, err := config.Load(path)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				log.Printf("warn: removeSeatFromWorkspaceConfig(%q, %q) failed to load %s: %v", wsID, seatID, path, err)
				return err
			}
		} else if cfg != nil && cfg.Workspaces != nil {
			if ws, ok := cfg.Workspaces[wsID]; ok && slices.Contains(ws.Seats, seatID) {
				ws.Seats = slices.DeleteFunc(slices.Clone(ws.Seats), func(id string) bool { return id == seatID })
				cfg.Workspaces[wsID] = ws
				projectsChanged := false
				for pid, p := range cfg.Projects {
					if p.WorkspaceID == wsID && strings.TrimSpace(p.DefaultPlannerSeat) == seatID {
						p.DefaultPlannerSeat = ""
						cfg.Projects[pid] = p
						projectsChanged = true
					}
				}
				if err := config.SaveAtomic(path, cfg); err != nil {
					log.Printf("warn: removeSeatFromWorkspaceConfig(%q, %q) failed to save %s: %v", wsID, seatID, path, err)
					return err
				}
				s.svc.WithWorkspaces(cfg.Workspaces)
				if projectsChanged {
					s.svc.WithProjects(cfg.Projects)
				}
				return nil
			}
		}
	}

	wsMap := make(map[string]workspace.Workspace)
	for _, w := range s.svc.Workspaces() {
		wsMap[w.ID] = w
	}
	if ws, ok := wsMap[wsID]; ok && slices.Contains(ws.Seats, seatID) {
		ws.Seats = slices.DeleteFunc(slices.Clone(ws.Seats), func(id string) bool { return id == seatID })
		wsMap[wsID] = ws
		s.svc.WithWorkspaces(wsMap)
	}
	return nil
}

func (s *Server) handleWorkspaceAgents(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	ws, ok := s.requireWorkspace(w, wc.current.ID, "workspace not found")
	if !ok {
		return
	}
	z := wc.zone
	allSeats, err := s.svc.ListSeats(r.Context(), z)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "cannot read workspace seats")
		return
	}
	allowedSeats := make(map[string]bool, len(ws.Seats))
	allowedDelegates := make(map[string]bool)
	for id, st := range allSeats {
		if z == zone.Open && st.Zone != zone.Open {
			continue
		}
		if slices.Contains(ws.Seats, id) {
			allowedSeats[id] = true
			if d := strings.TrimSpace(st.Delegate); d != "" {
				allowedDelegates[string(st.Zone)+":"+d] = true
			}
		}
	}

	caseIDs, _ := s.store.ListCases(r.Context())
	openCaseIDs := make(map[string]bool)
	wsCaseIDs := make(map[string]bool)
	loadedCases := make([]*caseflow.Case, 0, len(caseIDs))
	loadedForMatrix := make([]loadedCaseForMatrix, 0, len(caseIDs))
	for _, cid := range caseIDs {
		c, evs, lErr := s.svc.LoadCaseWithEvents(r.Context(), cid)
		if lErr != nil || c == nil || c.WorkspaceID != ws.ID {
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
		wsCaseIDs[c.ID] = true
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

	allFleet, err := s.svc.ListDelegateStatusesWithOpenCases(r.Context(), z, openCaseIDs)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	filteredFleet := make([]telemetry.DelegateStatus, 0, len(allFleet))
	for _, ag := range allFleet {
		if !allowedDelegates[string(ag.Zone)+":"+ag.Delegate] {
			continue
		}
		if (ag.ActiveCaseID != "" && !wsCaseIDs[ag.ActiveCaseID]) || (ag.ActiveSeatID != "" && !allowedSeats[ag.ActiveSeatID]) {
			ag.ActiveCaseID = ""
			ag.ActiveTaskID = ""
			ag.ActiveSeatID = ""
		}
		filteredFleet = append(filteredFleet, ag)
	}

	prefSess := userDockSessionID(r, ws.ID)
	allActiveRuns := s.svc.ListActiveRunsWithOpenCases(z, openCaseIDs)
	visibleRuns := make([]app.ActiveRunInfo, 0, len(allActiveRuns))
	for _, run := range allActiveRuns {
		if run.SeatID != "" && !allowedSeats[run.SeatID] {
			continue
		}
		if run.CaseID != "" {
			if !wsCaseIDs[run.CaseID] {
				continue
			}
		} else if !workspaceRunVisible(ws.ID, prefSess, run.WorkspaceID, run.SessionID, run.SeatID, "") {
			continue
		}
		visibleRuns = append(visibleRuns, run)
	}

	matrix := s.buildSquadMatrixFromLoadedWithFleet(r.Context(), z, loadedForMatrix, filteredFleet, visibleRuns, &ws)
	caseBudgets := map[string]map[string]float64{}
	for _, c := range loadedCases {
		caseBudgets[c.ID] = map[string]float64{"limit": c.Appetite.MaxCostUSD, "spent": c.Appetite.SpentCostUSD}
	}
	wsSeatSummaries := make([]routineSeatSummary, 0, len(allowedSeats))
	for id, st := range allSeats {
		if !allowedSeats[id] {
			continue
		}
		wsSeatSummaries = append(wsSeatSummaries, routineSeatSummary{
			SeatID:      st.SeatID,
			Zone:        st.Zone,
			ArchetypeID: string(st.ArchetypeID),
			Delegate:    st.Delegate,
		})
	}
	slices.SortFunc(wsSeatSummaries, func(a, b routineSeatSummary) int {
		return strings.Compare(a.SeatID, b.SeatID)
	})
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"zone":                         z,
		"workspace_id":                 ws.ID,
		"workspace_role":               wc.current.Role,
		"node_admin":                   wc.nodeAdmin,
		"can_operate_workspace_agents": wc.canOperate() && wc.isSecure(),
		"agents":                       filteredFleet,
		"seats":                        wsSeatSummaries,
		"case_budgets":                 caseBudgets,
		"active_runs":                  visibleRuns,
		"recent_outputs":               s.svc.LatestDelegateOutputsForCases(loadedCases, z, visibleRuns),
		"squad_matrix":                 matrix,
		"scheduler":                    s.svc.SchedulerStatusForWorkspace(z, ws.ID),
	})
}

func (s *Server) handleWorkspaceTelemetryUsage(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	ws, ok := s.requireWorkspace(w, wc.current.ID, "workspace not found")
	if !ok {
		return
	}
	proj, err := s.svc.ComputeUsageProjectionForWorkspace(r.Context(), wc.zone, &ws)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeNoStoreJSON(w, http.StatusOK, proj)
}
