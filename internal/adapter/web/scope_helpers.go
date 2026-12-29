package web

import (
	"net/http"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func seatVisibleInScope(id string, st archetype.Seat, z zone.Zone, allowed []string) bool {
	return (z != zone.Open || st.Zone == zone.Open) && (allowed == nil || slices.Contains(allowed, id))
}

func filterScopedSeats(allSeats map[string]archetype.Seat, z zone.Zone, roles app.TeamRoles, allowedSeatIDs []string) map[string]archetype.Seat {
	out := make(map[string]archetype.Seat, len(allSeats))
	for id, st := range allSeats {
		if !seatVisibleInScope(id, st, z, allowedSeatIDs) {
			continue
		}
		if strings.TrimSpace(st.Responsibility) == "" {
			if ds := roles.Duties(id); len(ds) > 0 {
				st.Responsibility = strings.Join(ds, ", ")
			}
		}
		out[id] = st
	}
	return out
}

// requireWorkspaceSeat extracts the path seatID and verifies that it belongs to wc.current.
func (s *Server) requireWorkspaceSeat(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) (string, workspace.Workspace, bool) {
	seatID, ok := parseSeatPathSegment(r.URL.EscapedPath(), 0)
	if !ok {
		writeJSONError(w, http.StatusBadRequest, "seatID is required")
		return "", workspace.Workspace{}, false
	}
	ws, ok := s.requireWorkspace(w, wc.current.ID, "workspace not found")
	if !ok {
		return "", workspace.Workspace{}, false
	}
	if !slices.Contains(ws.Seats, seatID) {
		writeJSONError(w, http.StatusNotFound, "agent outside workspace")
		return "", workspace.Workspace{}, false
	}
	return seatID, ws, true
}
