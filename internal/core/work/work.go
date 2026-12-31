// Package work defines read models. Commands stay with caseflow and the scheduler.
package work

import (
	"net/url"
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
	CreatedAt          string   `json:"created_at,omitempty"`
	Archived           bool     `json:"archived,omitempty"`
	SourceRoutineID    string   `json:"source_routine_id,omitempty"`
	SourceRoutineRunID string   `json:"source_routine_run_id,omitempty"`
	DerivedCaseIDs     []string `json:"derived_case_ids,omitempty"`

	Kind          Kind   `json:"type"`
	ID            string `json:"id"`
	Title         string `json:"title"`
	SeatID        string `json:"seat_id,omitempty"`
	Status        string `json:"status"`
	RunCount      int    `json:"run_count"`
	LastRunID     string `json:"last_run_id,omitempty"`
	LastRunAt     string `json:"last_run_at,omitempty"`
	LastRunStatus string `json:"last_run_status,omitempty"`
}

type Artifact struct {
	URI     string `json:"uri"`
	Version int    `json:"version"`
	Title   string `json:"title,omitempty"`
}

// Attempt describes why this execution was started, independently of the
// initiating trigger (a scheduled run may itself be a retry).
type Attempt string

const (
	Start  Attempt = "start"
	Retry  Attempt = "retry"
	Resume Attempt = "resume"
)

type WorkRun struct {
	DerivedCaseIDs []string `json:"derived_case_ids,omitempty"`

	WorkType      Kind       `json:"work_type"`
	WorkID        string     `json:"work_id"`
	Trigger       string     `json:"trigger,omitempty"`
	Attempt       Attempt    `json:"attempt,omitempty"`
	PreviousRunID string     `json:"previous_run_id,omitempty"`
	SessionID     string     `json:"session_id,omitempty"`
	Reason        string     `json:"reason,omitempty"`
	TokensUsed    int        `json:"tokens_used,omitempty"`
	CostUSD       float64    `json:"cost_usd,omitempty"`
	RunID         string     `json:"run_id"`
	CaseID        string     `json:"case_id,omitempty"`
	RoutineID     string     `json:"routine_id,omitempty"`
	Title         string     `json:"title"`
	SeatID        string     `json:"seat_id,omitempty"`
	Delegate      string     `json:"delegate,omitempty"`
	Model         string     `json:"model,omitempty"`
	Status        string     `json:"status"`
	StartedAt     string     `json:"started_at,omitempty"`
	FinishedAt    string     `json:"finished_at,omitempty"`
	DurationMS    int64      `json:"duration_ms,omitempty"`
	Summary       string     `json:"summary,omitempty"`
	Error         string     `json:"error,omitempty"`
	Artifacts     []Artifact `json:"artifacts,omitempty"`
}

func (r WorkRun) Timestamp() string {
	if r.StartedAt != "" {
		return r.StartedAt
	}
	return r.FinishedAt
}

type Query struct {
	SeatNames                                                map[string]string
	Kind                                                     Kind
	CaseID, RoutineID, RunID, SeatID, Status, Search, Cursor string
	Since                                                    time.Time
	Limit                                                    int
}

// Matches applies the same history filters to legacy and unified readers.
func (q Query) Matches(r WorkRun, extraSearchFields ...string) bool {
	kind := Case
	if r.RoutineID != "" {
		kind = Routine
	}
	if q.Kind != "" && q.Kind != kind || q.CaseID != "" && q.CaseID != r.CaseID || q.RoutineID != "" && q.RoutineID != r.RoutineID ||
		q.RunID != "" && q.RunID != r.RunID || q.SeatID != "" && q.SeatID != r.SeatID {
		return false
	}
	status := strings.ToLower(strings.TrimSpace(q.Status))
	if kind == Routine && (status == "error" || status == "failed") {
		if r.Status != "backoff" && r.Status != "paused" {
			return false
		}
	} else if status != "" && status != "all" && !strings.EqualFold(status, r.Status) {
		return false
	}
	if !q.Since.IsZero() {
		ts, err := time.Parse(time.RFC3339, r.Timestamp())
		if err == nil && ts.Before(q.Since) {
			return false
		}
	}
	needle := strings.ToLower(strings.TrimSpace(q.Search))
	if needle == "" {
		return true
	}
	fields := append([]string{r.RunID}, extraSearchFields...)
	fields = append(fields, r.RoutineID, r.Title, r.SeatID, r.Summary, r.Error)
	if name := q.SeatNames[r.SeatID]; name != "" {
		fields = append(fields, name)
	}
	for _, a := range r.Artifacts {
		fields = append(fields, a.URI, a.Title)
	}
	if r.CaseID != "" {
		fields = append(fields, r.CaseID)
	}
	return strings.Contains(strings.ToLower(strings.Join(fields, " ")), needle)
}

type Page struct {
	Runs       []WorkRun `json:"runs"`
	Total      int       `json:"total"`
	NextCursor string    `json:"next_cursor,omitempty"`
}

// PageRuns receives only visible runs. Collapse before filtering so a previous
// status cannot resurrect a finished run. The cursor anchors on an immutable ID.
func PageRuns(raw []WorkRun, q Query) Page {
	type identity struct {
		kind      Kind
		item, run string
	}
	byID := make(map[identity]WorkRun, len(raw))
	counts := make(map[string]int)
	for _, r := range raw {
		if r.RunID == "" {
			continue
		}
		switch {
		case r.CaseID != "" && r.RoutineID == "":
			r.WorkType, r.WorkID = Case, r.CaseID
		case r.RoutineID != "" && r.CaseID == "":
			r.WorkType, r.WorkID = Routine, r.RoutineID
		default:
			continue
		}
		key := identity{r.WorkType, r.WorkID, r.RunID}
		if prev, ok := byID[key]; ok {
			if prev.FinishedAt != "" && (r.FinishedAt == "" || prev.FinishedAt > r.FinishedAt) {
				continue
			}
		} else {
			counts[r.RunID]++
		}
		byID[key] = r
	}
	// A bare, ambiguous detail link must never silently select another item.
	if q.RunID != "" && counts[q.RunID] > 1 && q.RoutineID == "" && q.CaseID == "" {
		return Page{Runs: []WorkRun{}}
	}
	cursor := func(r WorkRun) string {
		if counts[r.RunID] == 1 && !strings.HasPrefix(r.RunID, "~") {
			return r.RunID
		}
		return "~" + string(r.WorkType) + "/" + url.PathEscape(r.WorkID) + "/" + url.PathEscape(r.RunID)
	}
	rows := make([]WorkRun, 0, len(byID))
	for _, r := range byID {
		if q.Matches(r) {
			rows = append(rows, r)
		}
	}
	slices.SortFunc(rows, func(a, b WorkRun) int {
		if d := strings.Compare(b.Timestamp(), a.Timestamp()); d != 0 {
			return d
		}
		if d := strings.Compare(a.RunID, b.RunID); d != 0 {
			return d
		}
		return strings.Compare(cursor(a), cursor(b))
	})
	page := Page{Total: len(rows)}
	if q.Cursor != "" {
		i := slices.IndexFunc(rows, func(r WorkRun) bool { return cursor(r) == q.Cursor })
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
		page.NextCursor = cursor(rows[len(rows)-1])
	}
	page.Runs = rows
	return page
}
