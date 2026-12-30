package web

import (
	"errors"
	"net/http"

	"github.com/sayaya1090/nerv/internal/app"
)

func (s *Server) handleDependencies(w http.ResponseWriter, r *http.Request) {
	z, ok := s.authorizeZoneParam(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	ws := r.Header.Get("X-Nerv-Workspace")
	query := r.URL.Query().Get("workspace_id")
	matches := func(scope string) bool { return (ws == "" || ws == scope) && (query == "" || query == scope) }
	id := r.PathValue("caseID")
	var roots []string
	var edit *app.DependencyEdit
	if id != "" {
		if !s.allowCaseWork(w, r, id) {
			return
		}
		c, err := s.svc.LoadCase(ctx, id)
		if err != nil || c == nil || c.Zone != z || !matches(c.WorkspaceID) {
			writeJSONError(w, 404, "case unavailable")
			return
		}
		ws = c.WorkspaceID
		if r.Method == http.MethodPost {
			edit = &app.DependencyEdit{}
			if !decodeRequiredJSONBody(w, r, edit) {
				return
			}
		}
	} else {
		rels, err := s.svc.ListReleases(ctx, z)
		rel, ok := rels[r.PathValue("releaseID")]
		if err != nil || !ok || rel.Zone != z || !matches(rel.WorkspaceID) {
			writeJSONError(w, 404, "release unavailable")
			return
		}
		ws = rel.WorkspaceID
		roots = rel.IncludedCases
	}
	if edit != nil && !edit.Preview {
		s.caseExecMu.Lock()
		busy := s.caseRunning[id] != caseIdle
		s.caseExecMu.Unlock()
		if busy {
			writeNoStoreJSON(w, 409, map[string]string{"code": "case_running", "error": "case_running"})
			return
		}
	}
	g, err := s.svc.Dependencies(ctx, z, ws, id, roots, edit)
	if err != nil {
		status := 400
		code := err.Error()
		switch {
		case errors.Is(err, app.ErrDependencyConflict):
			status = 409
		case errors.Is(err, app.ErrDependencyScope):
			status = 404
		case code == "cycle":
			writeNoStoreJSON(w, 400, map[string]any{"code": code, "error": code, "cycle": g.Cycle})
			return
		case code == "duplicate" || code == "case_not_editable" || code == "missing_prerequisites":
		default:
			status = 503
			code = "dependency_unavailable"
		}
		writeNoStoreJSON(w, status, map[string]string{"code": code, "error": code})
		return
	}
	if edit != nil && !edit.Preview {
		s.broadcastSSE(z)
	}
	writeNoStoreJSON(w, 200, g)
}
