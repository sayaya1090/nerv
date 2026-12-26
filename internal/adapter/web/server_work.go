package web

import (
	"net/http"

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
	history := params.Get("history") != "0"
	sources := make([]app.WorkCase, 0, len(loaded))
	for _, pc := range loaded {
		source := app.WorkCase{Case: pc.c, Active: active[pc.c.ID]}
		if history && z == zone.Open {
			for _, ev := range pc.evs {
				if ev.Type == ledger.PactDrafted || ev.Type == ledger.PactRevised {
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
	view := s.svc.WorkView(z, wsID, sources, q, filter.Range, history)
	writeNoStoreJSON(w, http.StatusOK, view)
}
