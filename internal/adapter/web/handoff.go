package web

import (
	"net/http"
	"sort"

	"github.com/sayaya1090/nerv/internal/adapter/nodecatalog"
)

func (s *Server) remoteInbox(w http.ResponseWriter, r *http.Request) {
	if s.nodeCatalog == nil {
		http.NotFound(w, r)
		return
	}
	if s.authenticate(r) != privSecureManager && !canOperate(r) {
		writeJSONError(w, 403, "work permission required")
		return
	}
	z, ok := s.authorizeZoneParam(w, r)
	if !ok {
		return
	}
	if r.Method == "GET" {
		if r.URL.Query().Get("count") == "1" {
			writeNoStoreJSON(w, 200, map[string]int{"count": s.nodeCatalog.PendingHandoffs(z)})
			return
		}
		writeNoStoreJSON(w, 200, map[string]any{"requests": s.nodeCatalog.Inbox(z)})
		return
	}
	var req struct{ Node, ID, Action, Result string }
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	if err := s.nodeCatalog.Decide(s.bgCtx, z, req.Node, req.ID, req.Action, s.webActorID(r), req.Result); err != nil {
		writeJSONError(w, 409, err.Error())
		return
	}
	writeNoStoreJSON(w, 200, map[string]bool{"saved": true})
}

func (s *Server) cluster(w http.ResponseWriter, r *http.Request) {
	z, ok := s.authorizeZoneParam(w, r)
	if !ok {
		return
	}
	seats, err := s.svc.ListSeats(r.Context(), z)
	if err != nil {
		writeJSONError(w, 500, "cannot load agents")
		return
	}
	local := nodecatalog.Node{Zone: z, Online: true}
	states := s.svc.SeatRuntimeStates(z, s.svc.ListActiveRuns(z))
	for _, seat := range seats {
		if seat.Zone == z {
			state := states[seat.SeatID]
			local.Seats = append(local.Seats, nodecatalog.Seat{ID: seat.SeatID, Role: seat.Responsibility, Busy: state.ActiveRuns > 0 || state.State == "working"})
		}
	}
	var remote []nodecatalog.Node
	if s.nodeCatalog != nil {
		local.ID = s.nodeCatalog.LocalID()
		remote = s.nodeCatalog.Nodes(z)
	}
	sort.Slice(local.Seats, func(i, j int) bool { return local.Seats[i].ID < local.Seats[j].ID })
	writeNoStoreJSON(w, 200, map[string]any{"local": local, "peers": remote})
}
