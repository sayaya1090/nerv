package web

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/telemetry"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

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
	s.serveScopedSeats(w, r, z, nil, nil)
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
			Locale            string `json:"locale,omitempty"`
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
	askZone := zone.Secure
	previousSession := false
	if wsID != "" {
		z, authorized := s.authorizeZoneParam(w, r)
		if !authorized {
			return
		}
		askZone = z
		ws, ok := s.svc.Workspace(wsID)
		if !ok || !slices.Contains(ws.Seats, seatID) {
			writeJSONError(w, http.StatusForbidden, "companion unavailable in this workspace")
			return
		}
		seats, err := s.svc.ListSeats(askCtx, askZone)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "cannot read workspace companions")
			return
		}
		st, found := seats[seatID]
		previousSession = previousWorkspaceSession(wsID, req.SessionID, st)
		if !found || st.Zone != askZone {
			writeJSONError(w, http.StatusForbidden, "companion unavailable in this zone")
			return
		}
		if req.Context == nil {
			// Context-free requests are reserved for the repository's deployment planner.
			isPlanner := askZone == zone.Secure && st.RepoID != "" && slices.Contains(ws.Repositories, st.RepoID) &&
				slices.ContainsFunc(s.svc.ListProjects(askZone), func(p delivery.Project) bool {
					return p.WorkspaceID == wsID && p.Zone == askZone && p.RepoID == st.RepoID && p.DefaultPlannerSeat == seatID
				})
			if !isPlanner {
				writeJSONError(w, http.StatusForbidden, "planning requires the designated workspace repository planner")
				return
			}
		} else {
			if claimed := strings.TrimSpace(req.Context.Zone); claimed != "" && claimed != string(askZone) {
				writeJSONError(w, http.StatusForbidden, "conversation context zone mismatch")
				return
			}
			if askZone == zone.Open {
				if req.Conversation == "case" || req.CaseID != "" {
					writeJSONError(w, http.StatusForbidden, "case conversation unavailable in this zone")
					return
				}
				// A browser may retain secure focus, paths and change summaries after
				// switching zones. Never enrich an open prompt from those fields.
				req.Context = nil
			}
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
			if !previousSession {
				req.SessionID = primary
			}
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
		if l := req.Context.Locale; l == "ko" || l == "en" {
			ctxLines = append(ctxLines, "화면 언어: "+l+" · 설명은 질문 언어로, 메뉴·버튼은 현재 표시명 그대로 인용. 동적 대상은 nerv_ui_guide 결과로 확인하고 미확인 시 클릭을 지시하지 마세요.")
		}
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
			focusedCaseID := strings.TrimSpace(req.CaseID)
			if focusedCaseID == "" && strings.EqualFold(strings.TrimSpace(req.Context.FocusedKind), "case") {
				focusedCaseID = strings.TrimSpace(req.Context.FocusedID)
			}
			if focusedCaseID == "" {
				if rest, ok := strings.CutPrefix(strings.TrimPrefix(strings.TrimSpace(req.Context.Path), "/work"), "/cases/"); ok {
					focusedCaseID = strings.TrimSpace(strings.SplitN(rest, "/", 2)[0])
				}
			}
			if focusedCaseID != "" && wsID != "" {
				focused, err := s.svc.LoadCase(askCtx, focusedCaseID)
				if err != nil || focused == nil || focused.WorkspaceID != wsID || focused.Zone != askZone {
					// Treat an inaccessible case exactly like an unknown case.
					focusedCaseID = ""
				}
			}
			var permSnap app.TurnPermissionSnapshot
			if focusedCaseID != "" {
				permSnap = s.svc.CaseTurnPermissionSnapshot(askCtx, focusedCaseID, nil, "consult", false)
			} else {
				permSnap = app.TurnPermissionSnapshot{Mode: "consult", CanWriteWorktree: false}
			}
			permLine := app.FormatTurnPermissionSnapshot(permSnap)
			question = "[콘솔 맥락]\n" + strings.Join(ctxLines, " | ") +
				"\n" + permLine +
				"\n\n[사용자 요청]\n" + question
		}
	}
	// Decouple dock execution from transient browser HTTP disconnects so a brief network drop
	// does not cancel an in-flight turn. Explicit user stop (POST /api/seats/{seatID}/cancel)
	// and server shutdown (s.bgCtx) still cancel the run immediately.
	runCtx, cancelRun := context.WithCancel(context.WithoutCancel(askCtx))
	defer cancelRun()
	if s.bgCtx != nil {
		if s.bgCtx.Err() != nil {
			cancelRun()
		} else {
			stopBg := context.AfterFunc(s.bgCtx, cancelRun)
			defer stopBg()
		}
	}
	inq, err := s.svc.AskSeatFromDock(runCtx, askZone, seatID, req.SessionID, question, req.RequestID)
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
	s.provisionSeat(w, r, nil)
}

func (s *Server) provisionSeat(w http.ResponseWriter, r *http.Request, wsScope *workspace.Workspace) {
	var req struct {
		Folder               *string                `json:"folder,omitempty"`
		StartDir             string                 `json:"start_dir,omitempty"`
		SeatID               string                 `json:"seat_id"`
		DisplayName          string                 `json:"display_name"`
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
		ConsultWritablePaths []string               `json:"consult_writable_paths,omitempty"`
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
	name := strings.TrimSpace(req.DisplayName)
	id := strings.TrimSpace(req.SeatID)
	if name != "" {
		id = "seat-" + strings.ToLower(rand.Text())
	} else {
		name = id
	}
	if id == "" {
		writeJSONError(w, http.StatusBadRequest, "display_name is required")
		return
	}
	if err := s.svc.CheckSeatCreation(r.Context(), id, name); err != nil {
		writeJSONError(w, http.StatusConflict, err.Error())
		return
	}
	seat := archetype.Seat{
		StartDir:             req.StartDir,
		SeatID:               id,
		DisplayName:          name,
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
		ConsultWritablePaths: req.ConsultWritablePaths,
	}
	if req.Folder != nil {
		seat.Folder = strings.TrimSpace(*req.Folder)
		seat.DedicatedFolder = seat.Folder == ""
	}
	if wsScope != nil {
		if seat.Folder != "" || seat.DedicatedFolder {
			writeJSONError(w, http.StatusForbidden, "workspace administrators must bind seats to workspace repositories rather than host folders")
			return
		}
		if seat.RepoID != "" && !slices.Contains(wsScope.Repositories, seat.RepoID) {
			writeJSONError(w, http.StatusForbidden, "repository outside workspace")
			return
		}
	}
	if err := s.svc.ProvisionSeat(r.Context(), seat, ep); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, app.ErrTierForbidsOpenZone) {
			status = http.StatusForbidden
		}
		writeJSONError(w, status, err.Error())
		return
	}
	if wsScope != nil {
		if err := s.addSeatToWorkspaceConfig(wsScope.ID, seat.SeatID); err != nil {
			_ = s.svc.RetireSeat(r.Context(), seat.SeatID, seat.Zone, "rollback seat after workspace config save failure")
			writeJSONError(w, http.StatusInternalServerError, "could not persist seat into workspace configuration: "+err.Error())
			return
		}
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
		DisplayName             *string                 `json:"display_name"`
		NewSeatID               string                  `json:"new_seat_id,omitempty"`
		NewArchetypeID          archetype.ID            `json:"new_archetype_id,omitempty"`
		NewRequiredCapabilities *[]archetype.Capability `json:"new_required_capabilities,omitempty"`
		NewDelegate             string                  `json:"new_delegate,omitempty"`
		NewEndpoint             *string                 `json:"new_endpoint,omitempty"`
		NewModel                *string                 `json:"new_model,omitempty"`
		NewRepoID               *string                 `json:"new_repo_id,omitempty"`
		NewAllowedNamespaces    *[]string               `json:"new_allowed_namespaces,omitempty"`
		NewConsultWritablePaths *[]string               `json:"new_consult_writable_paths,omitempty"`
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
	name := strings.TrimSpace(req.NewSeatID) // pre-display_name clients
	if req.DisplayName != nil {
		name = strings.TrimSpace(*req.DisplayName)
		if name == "" {
			writeJSONError(w, http.StatusBadRequest, "display_name is required")
			return
		}
	}
	if err := s.svc.SwitchSeatRouting(r.Context(), seatID, seatZone, app.SeatRoutingUpdate{
		NewDisplayName:          name,
		NewArchetypeID:          req.NewArchetypeID,
		NewRequiredCapabilities: req.NewRequiredCapabilities,
		NewDelegate:             strings.TrimSpace(req.NewDelegate),
		NewEndpoint:             resolvedEP,
		ClearEndpoint:           clearEndpoint,
		NewModel:                newModelStr,
		ClearModel:              clearModel,
		NewRepoID:               req.NewRepoID,
		NewAllowedNamespaces:    req.NewAllowedNamespaces,
		NewConsultWritablePaths: req.NewConsultWritablePaths,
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
		} else if strings.Contains(err.Error(), "이미 등록된 에이전트 이름") || strings.Contains(err.Error(), "실행 중인 작업") {
			status = http.StatusConflict
		}
		writeJSONError(w, status, err.Error())
		return
	}
	_, _, _ = s.svc.SyncTeamRolesFromSeats(r.Context(), seatZone)
	s.broadcastSSE(zone.Secure)
	if seatZone == zone.Open {
		s.broadcastSSE(zone.Open)
	}
	resp := map[string]any{"switched": true, "seat_id": seatID}
	if name != "" {
		resp["display_name"] = name
	}
	writeNoStoreJSON(w, http.StatusOK, resp)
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

func (s *Server) handleRestartSeat(w http.ResponseWriter, r *http.Request) {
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
	res, err := s.svc.RestartSeat(r.Context(), zone.Secure, app.RestartSeatRequest{
		SeatID: seatID,
		Zone:   req.Zone,
	})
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
	if res.Zone == zone.Open {
		s.broadcastSSE(zone.Open)
	}
	writeNoStoreJSON(w, http.StatusOK, res)
}

func (s *Server) handleAgents(w http.ResponseWriter, r *http.Request) {
	z, ok := s.authorizeZoneParam(w, r)
	if !ok {
		return
	}
	s.serveScopedAgents(w, r, z, nil, nil)
}

type squadTeamCol struct {
	SeatID          string    `json:"seat_id"`
	ArchetypeID     string    `json:"archetype_id"`
	Delegate        string    `json:"delegate"`
	Model           string    `json:"model,omitempty"`
	Zone            zone.Zone `json:"zone"`
	AgentState      string    `json:"agent_state"`
	ActiveRoutines  int       `json:"active_routines,omitempty"`
	RunningRoutines int       `json:"running_routines,omitempty"`
	NextRoutineAt   string    `json:"next_routine_at,omitempty"`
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
	return s.buildSquadMatrixFromLoadedWithFleet(ctx, z, loaded, fleet, s.svc.ListActiveRuns(z), nil)
}

func (s *Server) buildSquadMatrixFromLoaded(ctx context.Context, z zone.Zone, loaded []loadedCaseForMatrix) squadMatrixView {
	fleet, _ := s.svc.ListDelegateStatuses(ctx, z)
	return s.buildSquadMatrixFromLoadedWithFleet(ctx, z, loaded, fleet, s.svc.ListActiveRuns(z), nil)
}

func (s *Server) buildSquadMatrixFromLoadedWithFleet(ctx context.Context, z zone.Zone, loaded []loadedCaseForMatrix, fleet []telemetry.DelegateStatus, activeRuns []app.ActiveRunInfo, wsScope *workspace.Workspace) squadMatrixView {
	seatsMap, _ := s.svc.ListSeats(ctx, z)
	var allowedSeats map[string]bool
	if wsScope != nil {
		allowedSeats = make(map[string]bool, len(wsScope.Seats))
		for _, sid := range wsScope.Seats {
			if clean := strings.TrimSpace(sid); clean != "" {
				allowedSeats[clean] = true
			}
		}
	}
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
		if allowedSeats != nil && !allowedSeats[st.SeatID] {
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
		if c == nil || c.Aborted || s.svc.GetCaseArchive(c.ID, z, c.Zone).Archived || (z == zone.Open && c.Zone != zone.Open) {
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
				if allowedSeats != nil && !allowedSeats[t.Seat] {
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
			if allowedSeats != nil && !allowedSeats[run.SeatID] {
				continue
			}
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

	wsID := ""
	if wsScope != nil {
		wsID = wsScope.ID
	}
	routinesBySeatActive := make(map[string]int)
	routinesBySeatRunning := make(map[string]int)
	nextRoutineBySeat := make(map[string]string)
	for _, rt := range s.svc.ListCompanionRoutines(z, wsID, "") {
		if z == zone.Open && rt.Zone != zone.Open {
			continue
		}
		if allowedSeats != nil && !allowedSeats[rt.SeatID] {
			continue
		}
		if rt.Enabled && !rt.AutoPaused {
			routinesBySeatActive[rt.SeatID]++
			if next := strings.TrimSpace(rt.NextRunAt); next != "" {
				if cur, ok := nextRoutineBySeat[rt.SeatID]; !ok || next < cur {
					nextRoutineBySeat[rt.SeatID] = next
				}
			}
		}
		if rt.LastStatus == "running" {
			routinesBySeatRunning[rt.SeatID]++
		}
	}
	for _, run := range activeRuns {
		if run.SeatID == "" || (z == zone.Open && run.Zone != zone.Open) {
			continue
		}
		if allowedSeats != nil && !allowedSeats[run.SeatID] {
			continue
		}
		if run.Mode == "routine" || strings.HasPrefix(run.TaskID, "routine:") {
			if routinesBySeatRunning[run.SeatID] == 0 {
				routinesBySeatRunning[run.SeatID] = 1
			}
		}
	}

	seatIDs := make([]string, 0, len(teamIndex))
	for id := range teamIndex {
		seatIDs = append(seatIDs, id)
	}
	slices.Sort(seatIDs)
	teams := make([]squadTeamCol, 0, len(seatIDs))
	for _, id := range seatIDs {
		col := teamIndex[id]
		col.ActiveRoutines = routinesBySeatActive[id]
		col.RunningRoutines = routinesBySeatRunning[id]
		col.NextRoutineAt = nextRoutineBySeat[id]
		teams = append(teams, col)
	}
	return squadMatrixView{Teams: teams, Squads: squads}
}
