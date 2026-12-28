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
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func (s *Server) handleWorkspaceSeats(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	ws, ok := s.svc.Workspace(wc.current.ID)
	if !ok {
		writeJSONError(w, http.StatusNotFound, "workspace not found")
		return
	}
	s.serveScopedSeats(w, r, wc.zone, &ws, &wc)
}

func (s *Server) handleWorkspaceProvisionSeat(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	ws, ok := s.requireWorkspace(w, wc.current.ID, "workspace not found")
	if !ok {
		return
	}
	s.provisionSeat(w, r, &ws)
}

func (s *Server) handleWorkspaceSeatSessions(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	seatID, _, ok := s.requireWorkspaceSeat(w, r, wc)
	if !ok {
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	items, err := s.svc.SearchSeatSessions(r.Context(), wc.zone, seatID, q)
	if err != nil {
		status := http.StatusBadRequest
		if strings.Contains(err.Error(), "not provisioned") {
			status = http.StatusNotFound
		}
		writeJSONError(w, status, err.Error())
		return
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
}

func (s *Server) handleWorkspaceSeatSessionTranscript(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	seatID, ok1 := parseSeatPathSegment(r.URL.EscapedPath(), 0)
	sessionID, ok2 := parseSeatPathSegment(r.URL.EscapedPath(), 2)
	if !ok1 || !ok2 {
		writeJSONError(w, http.StatusBadRequest, "seatID and sessionID are required")
		return
	}
	ws, ok := s.requireWorkspace(w, wc.current.ID, "workspace not found")
	if !ok {
		return
	}
	if !slices.Contains(ws.Seats, seatID) {
		writeJSONError(w, http.StatusNotFound, "agent outside workspace")
		return
	}
	if !s.workspaceSessionAccessible(r, wc.current.ID, seatID, sessionID) {
		writeJSONError(w, http.StatusForbidden, "session outside workspace")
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

func (s *Server) handleWorkspaceSeatDream(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	if _, _, ok := s.requireWorkspaceSeat(w, r, wc); !ok {
		return
	}
	s.mux.ServeHTTP(w, r)
}

func (s *Server) handleWorkspaceSeatRestart(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	seatID, ws, ok := s.requireWorkspaceSeat(w, r, wc)
	if !ok {
		return
	}
	if s.isSeatSharedAcrossWorkspaces(ws.ID, seatID) {
		writeJSONError(w, http.StatusConflict, "다른 워크스페이스와 공유 중인 에이전트는 재부팅할 수 없습니다 (shared seat cannot be restarted from workspace)")
		return
	}
	s.mux.ServeHTTP(w, r)
}

func (s *Server) handleWorkspaceSeatSwitch(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	seatID, ws, ok := s.requireWorkspaceSeat(w, r, wc)
	if !ok {
		return
	}
	if s.isSeatSharedAcrossWorkspaces(ws.ID, seatID) {
		writeJSONError(w, http.StatusConflict, "다른 워크스페이스와 공유 중인 에이전트는 변경할 수 없습니다 (shared seat cannot be modified from workspace)")
		return
	}
	rawBody, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid request body")
		return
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
				return
			}
		}
		if peek.NewFolder != nil {
			cleanFolder := strings.TrimSpace(*peek.NewFolder)
			if cleanFolder != "" {
				writeJSONError(w, http.StatusForbidden, "workspace administrators must bind seats to workspace repositories rather than host folders")
				return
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
					return
				}
			}
		}
	}
	s.mux.ServeHTTP(w, r)
}

func (s *Server) handleWorkspaceSeatPruneDossier(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	seatID, ok := parseSeatPathSegment(r.URL.EscapedPath(), 0)
	if !ok {
		writeJSONError(w, http.StatusBadRequest, "missing seatID")
		return
	}
	ws, ok := s.requireWorkspace(w, wc.current.ID, "workspace not found")
	if !ok {
		return
	}
	if !slices.Contains(ws.Seats, seatID) {
		writeJSONError(w, http.StatusNotFound, "agent outside workspace")
		return
	}
	if s.isSeatSharedAcrossWorkspaces(ws.ID, seatID) {
		writeJSONError(w, http.StatusConflict, "다른 워크스페이스와 공유 중인 에이전트의 도시에 기록은 삭제할 수 없습니다 (shared seat dossier cannot be modified from workspace)")
		return
	}
	s.mux.ServeHTTP(w, r)
}

func (s *Server) handleWorkspaceDeleteSeat(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	seatID, ok := parseSeatPathSegment(r.URL.EscapedPath(), 0)
	if !ok {
		writeJSONError(w, http.StatusBadRequest, "missing seatID")
		return
	}
	ws, ok := s.requireWorkspace(w, wc.current.ID, "workspace not found")
	if !ok {
		return
	}
	if !slices.Contains(ws.Seats, seatID) {
		writeJSONError(w, http.StatusNotFound, "agent outside workspace")
		return
	}
	if s.isSeatSharedAcrossWorkspaces(ws.ID, seatID) {
		writeJSONError(w, http.StatusConflict, "다른 워크스페이스와 공유 중인 에이전트는 삭제할 수 없습니다 (shared seat cannot be deleted from workspace)")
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
		return
	}
	if err := s.removeSeatFromWorkspaceConfig(ws.ID, seatID); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "seat retired but could not persist workspace configuration: "+err.Error())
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
	s.serveScopedAgents(w, r, wc.zone, &ws, &wc)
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
	writeETagJSON(w, r, proj)
}

func (s *Server) handleWorkspaceSeatMemory(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	if !wc.isAdmin() || !wc.isSecure() {
		writeJSONError(w, 403, "secure workspace admin required")
		return
	}
	id, ws, ok := s.requireWorkspaceSeat(w, r, wc)
	if !ok {
		return
	}
	var req struct {
		Operation string `json:"operation"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	seats, err := s.svc.ListSeats(r.Context(), zone.Secure)
	st, ok := seats[id]
	if err != nil || !ok || st.Zone != zone.Secure || s.isSeatSharedAcrossWorkspaces(ws.ID, id) {
		writeJSONError(w, 409, "exclusive secure companion required")
		return
	}
	if err = s.svc.ChangeSeatMemory(st, ws.ID, req.Operation); err != nil {
		writeJSONError(w, 409, "memory operation unavailable")
		return
	}
	writeNoStoreJSON(w, http.StatusOK, s.svc.SeatMemory(st, ws.ID))
}
