package web

import (
	"net/http"
	"slices"
	"sort"

	"github.com/sayaya1090/nerv/internal/adapter/nodecatalog"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func (s *Server) isNodeAdminForHandoffs(r *http.Request, z zone.Zone) bool {
	if s.nodeCatalog == nil {
		return false
	}
	if s.authenticate(r) == privSecureManager {
		if session := requestSession(r); session != nil {
			return session.life.Err() == nil && zone.CanFlowDirect(z, session.grant.Scope)
		}
		return true
	}
	if session := requestSession(r); session != nil && session.life.Err() == nil {
		return session.grant.Role == "admin" && zone.CanFlowDirect(z, session.grant.Scope)
	}
	return false
}

func (s *Server) canManageHandoffs(r *http.Request, z zone.Zone) bool {
	if s.nodeCatalog == nil {
		return false
	}
	if s.isNodeAdminForHandoffs(r, z) {
		return true
	}
	session := requestSession(r)
	return session != nil && session.life.Err() == nil &&
		(session.grant.Role == "operator" || session.grant.Role == "member") &&
		len(session.grant.ManagedSeats) > 0 && zone.CanFlowDirect(z, session.grant.Scope)
}

func (s *Server) managedHandoffs(r *http.Request, z zone.Zone) []nodecatalog.Handoff {
	if !s.canManageHandoffs(r, z) {
		return nil
	}
	if s.isNodeAdminForHandoffs(r, z) {
		return s.nodeCatalog.Inbox(z)
	}
	seats := requestSession(r).grant.ManagedSeats
	return slices.DeleteFunc(s.nodeCatalog.Inbox(z), func(j nodecatalog.Handoff) bool {
		if !slices.Contains(seats, j.Seat) {
			return true
		}
		grant := requestSession(r).grant
		if grant.Role != "member" {
			return false
		}
		// Match explicit workspace scope key directly first; otherwise resolve unambiguous repository binding.
		var bound string
		if ws, ok := s.svc.Workspace(j.Project); ok && slices.Contains(ws.Seats, j.Seat) {
			bound = ws.ID
		} else {
			for _, ws := range s.svc.Workspaces() {
				if slices.Contains(ws.Seats, j.Seat) && slices.Contains(ws.Repositories, j.Project) {
					if bound != "" {
						return true
					}
					bound = ws.ID
				}
			}
		}
		role := grant.WorkspaceRoles[bound]
		return bound == "" || role != "operator" && role != "admin"
	})
}

func (s *Server) managedHandoffsForWorkspace(r *http.Request, z zone.Zone, workspaceID string) []nodecatalog.Handoff {
	jobs := s.managedHandoffs(r, z)
	if workspaceID == "" || len(jobs) == 0 {
		return jobs
	}
	ws, ok := s.svc.Workspace(workspaceID)
	if !ok {
		return nil
	}
	return slices.DeleteFunc(jobs, func(j nodecatalog.Handoff) bool {
		if !slices.Contains(ws.Seats, j.Seat) {
			return true
		}
		if j.Project != "" && j.Project != ws.ID && !slices.Contains(ws.Repositories, j.Project) {
			return true
		}
		return false
	})
}

func (s *Server) remoteInbox(w http.ResponseWriter, r *http.Request) {
	s.remoteInboxForWorkspace(w, r, "")
}

func (s *Server) remoteInboxForWorkspace(w http.ResponseWriter, r *http.Request, workspaceID string) {
	if s.nodeCatalog == nil {
		http.NotFound(w, r)
		return
	}
	if s.authenticate(r) != privSecureManager && !canOperate(r) && !(requestSession(r) != nil && requestSession(r).grant.Role == "member") {
		writeJSONError(w, 403, "work permission required")
		return
	}
	z, ok := s.authorizeZoneParam(w, r)
	if !ok {
		return
	}
	jobs := s.managedHandoffsForWorkspace(r, z, workspaceID)
	if r.Method == "GET" {
		if r.URL.Query().Get("count") == "1" {
			writeNoStoreJSON(w, 200, map[string]int{"count": len(jobs)})
			return
		}
		for i := range jobs {
			if jobs[i].WorkspaceID == "" {
				jobs[i].WorkspaceID = s.svc.ResolveHandoffWorkspaceID(r.Context(), z, jobs[i].Seat, jobs[i].Project, jobs[i].CaseID)
			}
		}
		writeNoStoreJSON(w, 200, map[string]any{"requests": jobs})
		return
	}
	var req struct{ Node, ID, Action, Result string }
	if !decodeRequiredJSONBody(w, r, &req) {
		return
	}
	if !slices.ContainsFunc(jobs, func(j nodecatalog.Handoff) bool { return j.Node == req.Node && j.ID == req.ID }) {
		writeJSONError(w, 403, "target agent manager required")
		return
	}
	decideCtx := port.WithRemoteHandoffWorkspaceHint(s.bgCtx, workspaceID)
	if err := s.nodeCatalog.Decide(decideCtx, z, req.Node, req.ID, req.Action, s.webActorID(r), req.Result); err != nil {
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
	local := nodecatalog.Node{Zone: z, Protocol: "a2a", Online: true}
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
