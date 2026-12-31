package app

import (
	"slices"
	"time"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/work"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

// WorkCase is the caller-visible case and the optional set of public pact tasks.
// A nil set means the case has no pact or is being read by a secure reader.
type WorkCase struct {
	Case        *caseflow.Case
	PublicTasks map[string]bool
	Active      []ActiveRunInfo
}

type WorkView struct {
	Items    []work.WorkItem    `json:"items"`
	Routines []CompanionRoutine `json:"routines"`
	work.Page
}

func (s *Service) WorkView(z zone.Zone, ws string, cases []WorkCase, q work.Query, period string, history bool) WorkView {
	view := WorkView{Items: []work.WorkItem{}, Routines: []CompanionRoutine{}}
	if !z.Valid() {
		return view
	}
	var raw []work.WorkRun
	// Resolve links only between visible records in the same original scope.
	type binding struct {
		ws      string
		z       zone.Zone
		routine string
	}
	type execution struct {
		binding
		run string
	}
	definitions := map[binding]int{}
	derived := map[execution][]string{}
	sources := map[int]execution{}
	for _, source := range cases {
		c := source.Case
		if c == nil || (ws != "" && c.WorkspaceID != ws) || (z == zone.Open && c.Zone != zone.Open) || c.IsDismissedProposal() {
			continue
		}
		if c.SourceRoutineID != "" {
			src := execution{binding{c.WorkspaceID, c.Zone, c.SourceRoutineID}, c.SourceRoutineRunID}
			sources[len(view.Items)] = src
			if src.run != "" {
				derived[src] = append(derived[src], c.ID)
			}
		}
		itemIdx := len(view.Items)
		view.Items = append(view.Items, work.WorkItem{
			Kind: work.Case, ID: c.ID, SeatID: c.AssignedSeat, CreatedAt: c.CreatedAt,
			Title: c.Goal, Status: string(c.State),
			Archived: s.GetCaseArchive(c.ID, z, c.Zone).Archived,
		})
		visible := func(task string, mode RunMode) bool {
			return z == zone.Secure || source.PublicTasks == nil || task == "" || source.PublicTasks[task] || mode == "peer"
		}
		includeRuns := history && q.Kind != work.Routine && q.RoutineID == "" && (q.CaseID == "" || q.CaseID == c.ID)
		seenRun := map[string]bool{}
		recordSummary := func(runID, at, status string) {
			if runID != "" {
				if seenRun[runID] {
					return
				}
				seenRun[runID] = true
			}
			it := &view.Items[itemIdx]
			it.RunCount++
			if it.LastRunAt == "" || at >= it.LastRunAt {
				it.LastRunID = runID
				it.LastRunAt = at
				it.LastRunStatus = status
			}
		}
		for _, a := range source.Active {
			if a.CaseID != c.ID || !zone.CanReaderSeeCaseItem(z, c.Zone, a.Zone) || !visible(a.TaskID, a.Mode) {
				continue
			}
			recordSummary(a.RunID, a.StartedAt, "running")
			if !includeRuns {
				continue
			}
			raw = append(raw, work.WorkRun{
				Trigger:       string(a.Trigger),
				Attempt:       a.Attempt,
				PreviousRunID: a.PreviousRunID,
				SessionID:     a.SessionID,
				CostUSD:       a.CostUSD,
				TokensUsed:    a.TokensUsed,
				RunID:         a.RunID,
				CaseID:        c.ID,
				Title:         c.Goal,
				SeatID:        a.SeatID,
				Delegate:      a.Delegate,
				Model:         a.Model,
				StartedAt:     a.StartedAt,
				Status:        "running",
			})
		}
		for _, o := range s.caseOutputHistory(c, z, nil, true) {
			if o.CaseID != c.ID || !visible(o.TaskID, o.Mode) {
				continue
			}
			rid := firstNonEmptyStr(o.RunID, o.OutputID)
			at := firstNonEmptyStr(o.StartedAt, o.CreatedAt)
			recordSummary(rid, at, string(o.Status))
			if !includeRuns {
				continue
			}
			raw = append(raw, work.WorkRun{
				Trigger:       string(o.Trigger),
				Attempt:       o.Attempt,
				PreviousRunID: o.PreviousRunID,
				SessionID:     o.SessionID,
				CostUSD:       o.CostUSD,
				TokensUsed:    o.TokensUsed,
				Artifacts:     slices.Clone(o.Artifacts),
				RunID:         rid,
				CaseID:        c.ID,
				Title:         firstNonEmptyStr(o.Headline, c.Goal),
				SeatID:        o.SeatID,
				Delegate:      o.Delegate,
				Model:         o.Model,
				StartedAt:     o.StartedAt,
				FinishedAt:    o.CreatedAt,
				DurationMS:    o.DurationMS,
				Status:        string(o.Status),
				Summary:       o.Excerpt,
				Error:         o.RuntimeError,
			})
		}
	}
	// Match the legacy detail API. A missing workspace is not global access.
	scope, _ := s.Workspace(ws)
	visibleRoutine := func(workspaceID, seatID string) bool {
		return ws == "" || workspaceID == ws || workspaceID == "" && slices.Contains(scope.Seats, seatID)
	}
	sc := s.Scheduler()
	sc.mu.Lock()
	routines := sc.listRoutinesLocked(z, ws, "")
	var records []RoutineRunRecord
	if len(routines) > 0 || len(derived) > 0 || (history && q.Kind != work.Case && q.CaseID == "") {
		records = slices.Clone(sc.routineRuns)
	}
	sc.mu.Unlock()
	for _, r := range routines {
		if !visibleRoutine(r.WorkspaceID, r.SeatID) {
			continue
		}
		status := string(r.LastStatus)
		if status == "" {
			status = "idle"
			if !r.Enabled {
				status = "disabled"
			}
			if r.AutoPaused {
				status = "paused"
			}
		}
		definitions[binding{r.WorkspaceID, r.Zone, r.ID}] = len(view.Items)
		view.Items = append(view.Items, work.WorkItem{Kind: work.Routine, ID: r.ID, Title: r.Title, SeatID: r.SeatID, Status: status, CreatedAt: r.CreatedAt})
		view.Routines = append(view.Routines, r)
	}
	for _, ids := range derived {
		slices.Sort(ids)
	}
	visibleRuns := map[execution]bool{}
	seenRoutineRun := map[binding]map[string]bool{}
	for _, r := range records {
		if !visibleRoutine(r.WorkspaceID, r.SeatID) || (z == zone.Open && r.Zone != zone.Open) {
			continue
		}
		bind := binding{r.WorkspaceID, r.Zone, r.RoutineID}
		if defIdx, hasDef := definitions[bind]; hasDef {
			seen := seenRoutineRun[bind]
			if seen == nil {
				seen = map[string]bool{}
				seenRoutineRun[bind] = seen
			}
			if r.RunID == "" || !seen[r.RunID] {
				if r.RunID != "" {
					seen[r.RunID] = true
				}
				it := &view.Items[defIdx]
				it.RunCount++
				at := firstNonEmptyStr(r.StartedAt, r.FinishedAt)
				if it.LastRunAt == "" || at >= it.LastRunAt {
					it.LastRunID = r.RunID
					it.LastRunAt = at
					it.LastRunStatus = string(r.Status)
				}
			}
		}
		src := execution{bind, r.RunID}
		if _, ok := derived[src]; ok {
			visibleRuns[src] = true
		}
		if !history || q.Kind == work.Case || q.CaseID != "" {
			continue
		}
		row := r.workRun()
		row.DerivedCaseIDs = derived[src]
		raw = append(raw, row)
	}
	for idx, src := range sources {
		item := &view.Items[idx]
		if i, ok := definitions[src.binding]; ok {
			item.SourceRoutineID = src.routine
			parent := &view.Items[i]
			parent.DerivedCaseIDs = append(parent.DerivedCaseIDs, item.ID)
		}
		if visibleRuns[src] {
			item.SourceRoutineRunID = src.run
		}
	}
	for _, i := range definitions {
		slices.Sort(view.Items[i].DerivedCaseIDs)
	}
	// A previous attempt can belong to a task hidden from this reader.
	// Resolve navigation against visible history before applying search filters.
	type runKey struct{ caseID, routineID, id string }
	allowed := make(map[runKey]bool, len(raw))
	for _, r := range raw {
		allowed[runKey{r.CaseID, r.RoutineID, r.RunID}] = true
	}
	for i, r := range raw {
		if r.PreviousRunID != "" && !allowed[runKey{r.CaseID, r.RoutineID, r.PreviousRunID}] {
			raw[i].PreviousRunID = ""
		}
	}
	q.Since = parseRoutineRunCutoff(period, time.Now().UTC())
	view.Page = work.PageRuns(raw, q)
	return view
}

type caseArtifactRunKey struct{}

// Capture only publications made by this turn. Keep earlier snapshots immutable.
func (s *Service) recordWorkArtifact(runID, caseID, seatID string, z zone.Zone, ref work.Artifact) {
	s.activeRunsMu.Lock()
	defer s.activeRunsMu.Unlock()
	e, ok := s.activeRuns[runID]
	if !ok || e.info.CaseID != caseID || e.info.SeatID != seatID || e.info.Zone != z {
		return
	}
	for _, a := range e.artifacts {
		if a.URI == ref.URI && a.Version == ref.Version {
			return
		}
	}
	e.artifacts = append(slices.Clone(e.artifacts), ref)
	s.activeRuns[runID] = e
}

func (r RoutineRunRecord) workRun() work.WorkRun {
	return work.WorkRun{
		Trigger:       string(r.Trigger),
		Attempt:       r.Attempt,
		PreviousRunID: r.PreviousRunID,
		SessionID:     r.SessionID,
		CostUSD:       r.CostUSD,
		TokensUsed:    r.TokensUsed,
		Reason:        r.Reason,
		RunID:         r.RunID,
		RoutineID:     r.RoutineID,
		Title:         r.RoutineTitle,
		SeatID:        r.SeatID,
		Delegate:      r.Delegate,
		Model:         r.Model,
		StartedAt:     r.StartedAt,
		FinishedAt:    r.FinishedAt,
		DurationMS:    r.DurationMS,
		Status:        string(r.Status),
		Summary:       r.Summary,
		Error:         r.Error,
		Artifacts:     slices.Clone(r.Artifacts),
	}
}
