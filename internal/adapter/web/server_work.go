package web

import (
	"net/http"
	"slices"
	"strings"

	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/work"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

type preloadedCase struct {
	c   *caseflow.Case
	evs []ledger.Event
}

func (s *Server) handleWork(w http.ResponseWriter, r *http.Request) {
	s.serveCases(w, r, nil, "", true)
}

func (s *Server) serveWorkspaceWork(w http.ResponseWriter, r *http.Request, wc workspaceRequestContext) {
	ws, ok := s.requireWorkspace(w, wc.current.ID, "workspace not found")
	if !ok {
		return
	}
	s.serveCases(w, r, &ws, wc.current.Role, true)
}

func (s *Server) writeWork(w http.ResponseWriter, r *http.Request, z zone.Zone, ws *workspace.Workspace, loaded []preloadedCase, active map[string][]app.ActiveRunInfo) {
	var wsID string
	if ws != nil {
		wsID = ws.ID
	}
	params := r.URL.Query()
	// The workspace router uses ServeMux.Handler without setting PathValue.
	// Read only the segments of the already matched route.
	if strings.Contains(strings.ToLower(r.URL.EscapedPath()), "%2f") {
		writeJSONError(w, http.StatusNotFound, "work not found")
		return
	}
	path := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/"), "/")
	aggregate := path[0] == "work"
	runDetail := path[0] == "work-runs"
	itemDetail := path[0] == "work-items" && len(path) > 1
	itemRuns := itemDetail && len(path) == 3
	history := aggregate && params.Get("history") != "0" || runDetail || itemRuns
	sources := make([]app.WorkCase, 0, len(loaded))
	for _, pc := range loaded {
		source := app.WorkCase{Case: pc.c, Active: active[pc.c.ID]}
		if history && z == zone.Open {
			for _, ev := range pc.evs {
				if ev.Type == ledger.PactDrafted || ev.Type == ledger.PactRevised {
					source.PublicTasks = map[string]bool{}
					if _, p := pactFromLedgerEvent(ev); p != nil {
						source.PublicTasks = openVisibleTaskIDs(p)
					}
				}
			}
		}
		sources = append(sources, source)
	}
	filter := parseRoutineRunQuery(r, wsID)
	q := work.Query{
		Kind:      work.Kind(params.Get("type")),
		RunID:     params.Get("run_id"),
		CaseID:    params.Get("case_id"),
		RoutineID: filter.RoutineID,
		SeatID:    filter.SeatID,
		Search:    filter.Query,
		Status:    filter.Status,
		Cursor:    filter.Cursor,
		Limit:     filter.Limit,
	}
	if wsID == "" {
		wsID = filter.WorkspaceID
	}
	// Filter only list projections, after building history and source links.
	// Detail lookups must still resolve IDs against the full authorized set.
	listItems := func(items []work.WorkItem) []work.WorkItem {
		if params.Get("include_archived") == "1" {
			return items
		}
		return slices.DeleteFunc(items, func(item work.WorkItem) bool { return item.Archived })
	}
	if aggregate || q.Search != "" {
		if seats, err := s.svc.ListSeats(r.Context(), z); err == nil {
			q.SeatNames = map[string]string{}
			var members []string
			if ws != nil {
				members = ws.Seats
			} else if wsID != "" {
				scope, _ := s.svc.Workspace(wsID)
				members = scope.Seats
			}
			for id, st := range seats {
				if st.Zone == z && (wsID == "" || slices.Contains(members, id)) {
					q.SeatNames[id] = st.DisplayName
				}
			}
		}
	}
	if aggregate {
		view := s.svc.WorkView(z, wsID, sources, q, filter.Range, history)
		view.Items = listItems(view.Items)
		writeNoStoreJSON(w, http.StatusOK, struct {
			app.WorkView
			SeatNames map[string]string `json:"seat_names,omitempty"`
		}{view, q.SeatNames})
		return
	}
	if q.Kind != "" && q.Kind != work.Case && q.Kind != work.Routine {
		writeJSONError(w, http.StatusBadRequest, "invalid work type")
		return
	}
	missing := func() { writeJSONError(w, http.StatusNotFound, "work not found") }
	if runDetail {
		// A direct lookup is independent of time windows, cursors and search.
		view := s.svc.WorkView(z, wsID, sources, work.Query{RunID: path[1], CaseID: q.CaseID, RoutineID: q.RoutineID, Kind: q.Kind}, "all", true)
		if len(view.Runs) != 1 {
			missing()
			return
		}
		writeNoStoreJSON(w, http.StatusOK, view.Runs[0])
		return
	}
	if path[0] == "seats" {
		seats, err := s.svc.ListSeats(r.Context(), z)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "seat lookup failed")
			return
		}
		st, ok := seats[path[1]]
		if !ok || z == zone.Open && st.Zone != zone.Open || ws != nil && !slices.Contains(ws.Seats, path[1]) {
			missing()
			return
		}
		q.SeatID = path[1]
	}
	view := s.svc.WorkView(z, wsID, sources, work.Query{}, "all", false)
	if !itemDetail {
		writeNoStoreJSON(w, http.StatusOK, work.PageItems(listItems(view.Items), q))
		return
	}
	item, ok := work.FindItem(view.Items, q.Kind, path[1])
	if !ok {
		missing()
		return
	}
	if !itemRuns {
		writeNoStoreJSON(w, http.StatusOK, item)
		return
	}
	q.Kind = item.Kind
	q.CaseID, q.RoutineID = "", ""
	if item.Kind == work.Case {
		q.CaseID = item.ID
	} else {
		q.RoutineID = item.ID
	}
	page := s.svc.WorkView(z, wsID, sources, q, filter.Range, true).Page
	writeNoStoreJSON(w, http.StatusOK, page)
}
