package web

import (
	"net/http"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/adapter/delegate"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

type sessionControlsResponse struct {
	Supported       bool   `json:"supported"`
	Harness         string `json:"harness,omitempty"`
	SeatID          string `json:"seat_id"`
	SessionID       string `json:"session_id"`
	ActiveSessionID string `json:"active_session_id,omitempty"`
	ContextPercent  int    `json:"context_percent"`
	ContextTokens   int64  `json:"context_tokens,omitempty"`
	ContextWindow   int64  `json:"context_window,omitempty"`
	CouncilEnabled  *bool  `json:"council_enabled,omitempty"`
	CouncilReadable bool   `json:"council_readable"`
	Compacting      bool   `json:"compacting"`
	Error           string `json:"error,omitempty"`
}

func (s *Server) magiControlClient() delegate.MagiControlClient {
	if s.magiControls != nil {
		return s.magiControls
	}
	return delegate.UnixMagiControlClient{}
}

func (s *Server) sessionControlRegistry() *delegate.SessionControlRegistry {
	if s.sessionControls != nil {
		return s.sessionControls
	}
	return delegate.DefaultSessionControlRegistry()
}

func (s *Server) lookupSeatInZone(r *http.Request, z zone.Zone, seatID string) (archetype.Seat, bool) {
	seats, err := s.svc.ListSeats(r.Context(), z)
	if err != nil {
		return archetype.Seat{}, false
	}
	target := strings.TrimSpace(seatID)
	for _, st := range seats {
		if st.Zone == z && strings.TrimSpace(st.SeatID) == target {
			return st, true
		}
	}
	return archetype.Seat{}, false
}

func isMagiSeat(seat archetype.Seat) bool {
	return strings.EqualFold(strings.TrimSpace(seat.Delegate), "magi")
}

func (s *Server) handleGetSeatSessionControls(w http.ResponseWriter, r *http.Request) {
	z, ok := s.authorizeZoneParam(w, r)
	if !ok {
		return
	}
	seatID := strings.TrimSpace(r.PathValue("seatID"))
	sessionID := strings.TrimSpace(r.PathValue("sessionID"))
	if seatID == "" || sessionID == "" {
		writeJSONError(w, http.StatusBadRequest, "seat_id and session_id are required")
		return
	}
	s.serveSeatSessionControls(w, r, z, seatID, sessionID)
}

func (s *Server) serveSeatSessionControls(w http.ResponseWriter, r *http.Request, z zone.Zone, seatID, sessionID string) {
	seat, ok := s.lookupSeatInZone(r, z, seatID)
	if !ok || !s.controlScope(r, z, seatID, sessionID) {
		writeJSONError(w, http.StatusNotFound, "seat not found")
		return
	}
	reg := s.sessionControlRegistry()
	compacting := reg.IsCompacting(string(z), seatID, sessionID)
	if !isMagiSeat(seat) {
		writeNoStoreJSON(w, http.StatusOK, sessionControlsResponse{
			Supported:       false,
			Harness:         strings.TrimSpace(seat.Delegate),
			SeatID:          seatID,
			SessionID:       sessionID,
			CouncilReadable: false,
			Compacting:      false,
		})
		return
	}
	socketPath, activeSess, hasSocket := reg.LookupMagiSocket(string(z), seatID, sessionID)
	resp := sessionControlsResponse{
		Supported: true,
		Harness:   "magi",
		SeatID:    seatID,
		SessionID: sessionID,

		CouncilReadable: false,
		Compacting:      compacting,
	}
	if !hasSocket || activeSess == "" {
		resp.Error = "active magi daemon session not connected"
		writeNoStoreJSON(w, http.StatusOK, resp)
		return
	}
	st, err := s.magiControlClient().ReadControls(r.Context(), socketPath, activeSess)
	if err != nil {
		// Never misreport an unreadable council state as disabled (false).
		resp.CouncilReadable = false
		resp.CouncilEnabled = nil
		resp.Error = "session controls unavailable"
		writeNoStoreJSON(w, http.StatusOK, resp)
		return
	}
	if st.ActiveSessionID != "" && st.ActiveSessionID != activeSess {
		writeJSONError(w, 409, "session changed")
		return
	}
	resp.ActiveSessionID = sessionID
	resp.ContextPercent = st.ContextPercent
	resp.ContextTokens = st.ContextTokens
	resp.ContextWindow = st.ContextWindow
	resp.CouncilEnabled = st.CouncilEnabled
	resp.CouncilReadable = st.CouncilReadable
	writeNoStoreJSON(w, http.StatusOK, resp)
}

func (s *Server) handleCompactSeatSession(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Nerv-Workspace") == "" && s.authenticate(r) != privSecureManager {
		writeJSONError(w, http.StatusForbidden, "manager privilege required")
		return
	}
	z, ok := s.authorizeZoneParam(w, r)
	if !ok {
		return
	}
	seatID := strings.TrimSpace(r.PathValue("seatID"))
	sessionID := strings.TrimSpace(r.PathValue("sessionID"))
	s.serveCompactSeatSession(w, r, z, seatID, sessionID)
}

func (s *Server) serveCompactSeatSession(w http.ResponseWriter, r *http.Request, z zone.Zone, seatID, sessionID string) {
	if seatID == "" || sessionID == "" {
		writeJSONError(w, http.StatusBadRequest, "seat_id and session_id are required")
		return
	}
	var req struct {
		SessionID string `json:"session_id,omitempty"`
	}
	if err := decodeOptionalJSONBody(w, r, &req); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	if req.SessionID != "" && strings.TrimSpace(req.SessionID) != sessionID {
		writeJSONError(w, http.StatusConflict, "session_id mismatch; active conversation changed")
		return
	}
	seat, ok := s.lookupSeatInZone(r, z, seatID)
	if !ok || !s.controlScope(r, z, seatID, sessionID) {
		writeJSONError(w, http.StatusNotFound, "seat not found")
		return
	}
	if !isMagiSeat(seat) {
		writeJSONError(w, http.StatusBadRequest, "session compaction is only supported for magi harness")
		return
	}
	reg := s.sessionControlRegistry()
	socketPath, activeSess, hasSocket := reg.LookupMagiSocket(string(z), seatID, sessionID)
	if !hasSocket || activeSess == "" {
		writeJSONError(w, http.StatusConflict, "no active magi daemon session for this seat")
		return
	}
	if !reg.TryStartCompact(string(z), seatID, sessionID) {
		writeJSONError(w, http.StatusConflict, "compaction already in progress for this session")
		return
	}
	defer reg.FinishCompact(string(z), seatID, sessionID)

	if err := s.magiControlClient().Compact(r.Context(), socketPath, activeSess); err != nil {
		writeJSONError(w, http.StatusBadGateway, "session control failed")
		return
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"seat_id":    seatID,
		"session_id": sessionID,
		"compacting": false,
	})
}

func (s *Server) handleSetSeatSessionCouncilMode(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Nerv-Workspace") == "" && s.authenticate(r) != privSecureManager {
		writeJSONError(w, http.StatusForbidden, "manager privilege required")
		return
	}
	z, ok := s.authorizeZoneParam(w, r)
	if !ok {
		return
	}
	seatID := strings.TrimSpace(r.PathValue("seatID"))
	sessionID := strings.TrimSpace(r.PathValue("sessionID"))
	s.serveSetSeatSessionCouncilMode(w, r, z, seatID, sessionID)
}

func (s *Server) serveSetSeatSessionCouncilMode(w http.ResponseWriter, r *http.Request, z zone.Zone, seatID, sessionID string) {
	if seatID == "" || sessionID == "" {
		writeJSONError(w, http.StatusBadRequest, "seat_id and session_id are required")
		return
	}
	var req struct {
		Enabled   *bool  `json:"enabled"`
		SessionID string `json:"session_id,omitempty"`
	}
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	if req.Enabled == nil {
		writeJSONError(w, http.StatusBadRequest, "enabled boolean is required")
		return
	}
	if req.SessionID != "" && strings.TrimSpace(req.SessionID) != sessionID {
		writeJSONError(w, http.StatusConflict, "session_id mismatch; active conversation changed")
		return
	}
	seat, ok := s.lookupSeatInZone(r, z, seatID)
	if !ok || !s.controlScope(r, z, seatID, sessionID) {
		writeJSONError(w, http.StatusNotFound, "seat not found")
		return
	}
	if !isMagiSeat(seat) {
		writeJSONError(w, http.StatusBadRequest, "council mode is only supported for magi harness")
		return
	}
	reg := s.sessionControlRegistry()
	socketPath, activeSess, hasSocket := reg.LookupMagiSocket(string(z), seatID, sessionID)
	if !hasSocket || activeSess == "" {
		writeJSONError(w, http.StatusConflict, "no active magi daemon session for this seat")
		return
	}
	if err := s.magiControlClient().SetCouncilMode(r.Context(), socketPath, activeSess, *req.Enabled); err != nil {
		writeJSONError(w, http.StatusBadGateway, "session control failed")
		return
	}
	writeNoStoreJSON(w, http.StatusOK, map[string]any{
		"ok":               true,
		"seat_id":          seatID,
		"session_id":       sessionID,
		"council_enabled":  *req.Enabled,
		"council_readable": true,
	})
}

func (s *Server) controlScope(r *http.Request, z zone.Zone, seat, session string) bool {
	if z != zone.Secure || s.authenticate(r) == privOpenOnly {
		return false
	}
	ws := r.Header.Get("X-Nerv-Workspace")
	if ws == "" {
		return s.authenticate(r) == privSecureManager && !strings.HasPrefix(session, "dock-u-") && !strings.HasPrefix(session, "ws-")
	}
	w, ok := s.svc.Workspace(ws)
	// Legacy unbound sessions may be readable by a node administrator, but
	// never mutate one through a workspace route.
	return ok && slices.Contains(w.Seats, seat) && session != "" &&
		workspaceRunVisible(ws, userDockSessionID(r, ws), ws, session, seat, "")
}
