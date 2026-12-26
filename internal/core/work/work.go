// Package work defines read models. Commands stay with caseflow and the scheduler.
package work

import (
	"slices"
	"strconv"
	"strings"
	"time"
)

type Kind string

const (
	Case    Kind = "case"
	Routine Kind = "routine"
)

type WorkItem struct {
	Kind   Kind   `json:"type"`
	ID     string `json:"id"`
	Title  string `json:"title"`
	SeatID string `json:"seat_id,omitempty"`
	Status string `json:"status"`
}

type Artifact struct {
	URI     string `json:"uri"`
	Version int    `json:"version"`
	Title   string `json:"title,omitempty"`
}

type WorkRun struct {
	RunID      string     `json:"run_id"`
	CaseID     string     `json:"case_id,omitempty"`
	RoutineID  string     `json:"routine_id,omitempty"`
	Title      string     `json:"title"`
	SeatID     string     `json:"seat_id,omitempty"`
	Delegate   string     `json:"delegate,omitempty"`
	Model      string     `json:"model,omitempty"`
	Status     string     `json:"status"`
	StartedAt  string     `json:"started_at,omitempty"`
	FinishedAt string     `json:"finished_at,omitempty"`
	DurationMS int64      `json:"duration_ms,omitempty"`
	Summary    string     `json:"summary,omitempty"`
	Error      string     `json:"error,omitempty"`
	Artifacts  []Artifact `json:"artifacts,omitempty"`
}

func (r WorkRun) Timestamp() string {
	if r.StartedAt != "" {
		return r.StartedAt
	}
	return r.FinishedAt
}

type Query struct {
	Kind                                                     Kind
	CaseID, RoutineID, RunID, SeatID, Status, Search, Cursor string
	Since                                                    time.Time
	Limit                                                    int
}

func (q Query) matches(r WorkRun) bool {
	kind := Case
	if r.RoutineID != "" {
		kind = Routine
	}
	if q.Kind != "" && q.Kind != kind || q.CaseID != "" && q.CaseID != r.CaseID || q.RoutineID != "" && q.RoutineID != r.RoutineID ||
		q.RunID != "" && q.RunID != r.RunID || q.SeatID != "" && q.SeatID != r.SeatID || q.Status != "" && q.Status != r.Status {
		return false
	}
	if !q.Since.IsZero() {
		ts, err := time.Parse(time.RFC3339, r.Timestamp())
		if err == nil && ts.Before(q.Since) {
			return false
		}
	}
	if q.Search == "" {
		return true
	}
	needle := strings.ToLower(q.Search)
	for _, v := range []string{r.RunID, r.Title, r.SeatID, r.Summary, r.Error, r.RoutineID, r.CaseID} {
		if strings.Contains(strings.ToLower(v), needle) {
			return true
		}
	}
	for _, a := range r.Artifacts {
		if strings.Contains(strings.ToLower(a.URI), needle) {
			return true
		}
	}
	return false
}

type Page struct {
	Runs       []WorkRun `json:"runs"`
	Total      int       `json:"total"`
	NextCursor string    `json:"next_cursor,omitempty"`
}

// PageRuns receives only visible runs. Collapse before filtering so a previous
// status cannot resurrect a finished run. The cursor anchors on an immutable ID.
func PageRuns(raw []WorkRun, q Query) Page {
	byID := make(map[string]WorkRun, len(raw))
	for _, r := range raw {
		if r.RunID == "" {
			continue
		}
		if prev, ok := byID[r.RunID]; ok && prev.FinishedAt != "" && (r.FinishedAt == "" || prev.FinishedAt > r.FinishedAt) {
			continue
		}
		byID[r.RunID] = r
	}
	rows := make([]WorkRun, 0, len(byID))
	for _, r := range byID {
		if q.matches(r) {
			rows = append(rows, r)
		}
	}
	slices.SortFunc(rows, func(a, b WorkRun) int {
		if d := strings.Compare(b.Timestamp(), a.Timestamp()); d != 0 {
			return d
		}
		return strings.Compare(a.RunID, b.RunID)
	})
	page := Page{Total: len(rows)}
	if q.Cursor != "" {
		i := slices.IndexFunc(rows, func(r WorkRun) bool { return r.RunID == q.Cursor })
		if i >= 0 {
			rows = rows[i+1:]
		} else if offset, err := strconv.Atoi(q.Cursor); err == nil && offset >= 0 && q.Kind == Routine {
			// Original /routines bookmarks used a decimal offset.
			rows = rows[min(offset, len(rows)):]
		} else {
			rows = rows[:0]
		}
	}
	if q.Limit <= 0 {
		q.Limit = 50
	}
	q.Limit = min(q.Limit, 200)
	if len(rows) > q.Limit {
		rows = rows[:q.Limit]
		page.NextCursor = rows[len(rows)-1].RunID
	}
	page.Runs = rows
	return page
}
