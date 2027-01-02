package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/work"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

const (
	defaultRoutineMaxCostUSD          = 2.0
	defaultRoutineMaxTurns            = 12
	defaultRoutineMaxConsecutiveError = 3
	maxPriorArtifactExcerptChars      = 4000
	routineTickInterval               = 30 * time.Second
)

// RoutineStatus declares the runtime status of a CompanionRoutine or SchedulerJob.
type RoutineStatus string

const (
	RoutineStatusIdle     RoutineStatus = "idle"
	RoutineStatusRunning  RoutineStatus = "running"
	RoutineStatusOK       RoutineStatus = "ok"
	RoutineStatusBackoff  RoutineStatus = "backoff"
	RoutineStatusPaused   RoutineStatus = "paused"
	RoutineStatusDisabled RoutineStatus = "disabled"
)

// Valid reports whether s is a recognized RoutineStatus enum value.
func (s RoutineStatus) Valid() bool {
	switch s {
	case RoutineStatusIdle, RoutineStatusRunning, RoutineStatusOK, RoutineStatusBackoff, RoutineStatusPaused, RoutineStatusDisabled:
		return true
	default:
		return false
	}
}

// CompanionRoutine defines a periodic autonomous mission bound to a specific Seat.
// Unlike deterministic system jobs (`connector_sync`, `stale_triage`), companion routines
// perform open-ended exploration/synthesis and publish versioned deliverables to Artifact Hub (`/hub`).
type CompanionRoutine struct {
	CreatedAt            string    `json:"created_at,omitempty"`
	ResumePending        bool      `json:"resume_pending,omitempty"`
	ID                   string    `json:"id"`
	Kind                 string    `json:"kind"` // always "companion"
	SeatID               string    `json:"seat_id"`
	WorkspaceID          string    `json:"workspace_id,omitempty"`
	Zone                 zone.Zone `json:"zone"`
	Title                string    `json:"title"`
	Enabled              bool      `json:"enabled"`
	Schedule             string    `json:"schedule"` // 5-field cron ("0 9 * * 1,4") or duration ("24h", "7d")
	Prompt               string    `json:"prompt"`
	ArtifactURI          string    `json:"artifact_uri,omitempty"`
	NotifyOnChange       bool      `json:"notify_on_change,omitempty"`
	ProposeCaseOnError   *bool     `json:"propose_case_on_error,omitempty"`
	MaxCostUSD           float64   `json:"max_cost_usd,omitempty"`
	MaxTurns             int       `json:"max_turns,omitempty"`
	MaxConsecutiveErrors int       `json:"max_consecutive_errors,omitempty"`

	// Runtime state & history
	AutoPaused          bool          `json:"auto_paused,omitempty"`
	LastRunID           string        `json:"last_run_id,omitempty"`
	LastRunAt           string        `json:"last_run_at,omitempty"`
	NextRunAt           string        `json:"next_run_at,omitempty"`
	LastStatus          RoutineStatus `json:"last_status"`
	LastSummary         string        `json:"last_summary,omitempty"`
	LastError           string        `json:"last_error,omitempty"`
	LastArtifactURI     string        `json:"last_artifact_uri,omitempty"`
	LastArtifactVersion int           `json:"last_artifact_version,omitempty"`
	ConsecutiveErrors   int           `json:"consecutive_errors,omitempty"`
	RunsTotal           int           `json:"runs_total"`
	UpdatedAt           string        `json:"updated_at,omitempty"`
}

// ShouldProposeCaseOnError reports whether a failed routine execution should automatically
// propose a follow-up Case in the Manager Decision Inbox (defaults to true when omitted).
func (rt CompanionRoutine) ShouldProposeCaseOnError() bool {
	if rt.ProposeCaseOnError == nil {
		return true
	}
	return *rt.ProposeCaseOnError
}

// RoutineExecutionRequest describes a single scheduled or manual invocation of a CompanionRoutine.
type RoutineExecutionRequest struct {
	RunID               string
	Trigger             RoutineRunTrigger
	Routine             CompanionRoutine
	Seat                archetype.Seat
	Prompt              string
	PriorArtifactVer    int
	PriorArtifactLoaded bool
}

// RoutineExecutionResult captures the outcome of running a CompanionRoutine.
type RoutineExecutionResult struct {
	diagnostic      *RoutineDiagnostic
	Reason          string
	Summary         string
	FinalAnswer     string
	ArtifactURI     string
	ArtifactVersion int
	TokensUsed      int
	CostUSD         float64
	Artifacts       []RoutineRunArtifactRef
}

// RoutineExecutor executes a single CompanionRoutine run. Defaults to Service.defaultRoutineExecutor.
type RoutineExecutor func(ctx context.Context, req RoutineExecutionRequest) (RoutineExecutionResult, error)

// ParsedRoutineSchedule represents either a fixed interval or a 5-field UTC/local cron schedule.
type ParsedRoutineSchedule struct {
	IsCron   bool
	Interval time.Duration
	Minutes  [60]bool
	Hours    [24]bool
	DOM      [32]bool // 1..31
	Months   [13]bool // 1..12
	DOW      [7]bool  // 0=Sun..6=Sat
}

// ParseRoutineSchedule parses either a duration string (supporting Go units plus `d` for days, e.g. "30m", "6h", "24h", "7d")
// or a standard 5-field cron expression ("min hour dom month dow", e.g. "0 9 * * 1,4", "*/15 * * * *").
func ParseRoutineSchedule(spec string) (ParsedRoutineSchedule, error) {
	raw := strings.TrimSpace(spec)
	if raw == "" {
		return ParsedRoutineSchedule{}, errors.New("schedule is required (e.g. '24h', '7d', or '0 9 * * 1,4')")
	}
	fields := strings.Fields(raw)
	if len(fields) == 1 {
		d, err := parseRoutineInterval(fields[0])
		if err != nil {
			return ParsedRoutineSchedule{}, fmt.Errorf("invalid schedule %q: %w", raw, err)
		}
		if d < time.Minute {
			return ParsedRoutineSchedule{}, fmt.Errorf("schedule interval %q must be at least 1m", raw)
		}
		return ParsedRoutineSchedule{IsCron: false, Interval: d}, nil
	}
	if len(fields) != 5 {
		return ParsedRoutineSchedule{}, fmt.Errorf("invalid cron schedule %q: expected 5 fields (min hour dom month dow) or an interval like 24h/7d", raw)
	}
	var out ParsedRoutineSchedule
	out.IsCron = true
	if err := parseCronField(fields[0], 0, 59, out.Minutes[:]); err != nil {
		return ParsedRoutineSchedule{}, fmt.Errorf("invalid cron minute %q: %w", fields[0], err)
	}
	if err := parseCronField(fields[1], 0, 23, out.Hours[:]); err != nil {
		return ParsedRoutineSchedule{}, fmt.Errorf("invalid cron hour %q: %w", fields[1], err)
	}
	if err := parseCronField(fields[2], 1, 31, out.DOM[:]); err != nil {
		return ParsedRoutineSchedule{}, fmt.Errorf("invalid cron day-of-month %q: %w", fields[2], err)
	}
	if err := parseCronField(fields[3], 1, 12, out.Months[:]); err != nil {
		return ParsedRoutineSchedule{}, fmt.Errorf("invalid cron month %q: %w", fields[3], err)
	}
	if err := parseCronField(fields[4], 0, 7, nil); err != nil {
		return ParsedRoutineSchedule{}, fmt.Errorf("invalid cron day-of-week %q: %w", fields[4], err)
	}
	// Parse DOW allowing 7 as Sunday (alias of 0).
	var dowRaw [8]bool
	_ = parseCronField(fields[4], 0, 7, dowRaw[:])
	for i := 0; i < 7; i++ {
		out.DOW[i] = dowRaw[i]
	}
	if dowRaw[7] {
		out.DOW[0] = true
	}
	return out, nil
}

func parseRoutineInterval(raw string) (time.Duration, error) {
	lower := strings.ToLower(strings.TrimSpace(raw))
	if strings.HasSuffix(lower, "d") {
		numStr := strings.TrimSuffix(lower, "d")
		days, err := strconv.Atoi(numStr)
		if err != nil || days <= 0 {
			return 0, fmt.Errorf("invalid day interval %q", raw)
		}
		return time.Duration(days) * 24 * time.Hour, nil
	}
	d, err := time.ParseDuration(lower)
	if err != nil {
		return 0, err
	}
	if d <= 0 {
		return 0, fmt.Errorf("interval must be positive: %q", raw)
	}
	return d, nil
}

func parseCronField(expr string, minVal, maxVal int, dst []bool) error {
	parts := strings.Split(expr, ",")
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			return errors.New("empty list item")
		}
		step := 1
		rangePart := part
		if idx := strings.Index(part, "/"); idx >= 0 {
			rangePart = part[:idx]
			stepStr := part[idx+1:]
			n, err := strconv.Atoi(stepStr)
			if err != nil || n <= 0 {
				return fmt.Errorf("invalid step %q", stepStr)
			}
			step = n
		}
		var start, end int
		if rangePart == "*" {
			start, end = minVal, maxVal
		} else if dash := strings.Index(rangePart, "-"); dash >= 0 {
			a, err1 := strconv.Atoi(rangePart[:dash])
			b, err2 := strconv.Atoi(rangePart[dash+1:])
			if err1 != nil || err2 != nil || a < minVal || b > maxVal || a > b {
				return fmt.Errorf("invalid range %q", rangePart)
			}
			start, end = a, b
		} else {
			v, err := strconv.Atoi(rangePart)
			if err != nil || v < minVal || v > maxVal {
				return fmt.Errorf("value %q out of bounds [%d..%d]", rangePart, minVal, maxVal)
			}
			start = v
			if strings.Contains(part, "/") {
				end = maxVal
			} else {
				end = v
			}
		}
		if dst != nil {
			for v := start; v <= end; v += step {
				dst[v] = true
			}
		}
	}
	return nil
}

// NextRun computes the next scheduled run time strictly after `from`.
func (p ParsedRoutineSchedule) NextRun(from time.Time) (time.Time, error) {
	if !p.IsCron {
		return from.UTC().Add(p.Interval), nil
	}
	// Advance to next minute boundary in UTC.
	t := from.UTC().Truncate(time.Minute).Add(time.Minute)
	limit := t.Add(366 * 24 * time.Hour)
	for !t.After(limit) {
		if !p.Months[int(t.Month())] {
			// Jump to 1st of next month 00:00
			t = time.Date(t.Year(), t.Month()+1, 1, 0, 0, 0, 0, time.UTC)
			continue
		}
		if !p.DOM[t.Day()] || !p.DOW[int(t.Weekday())] {
			// Jump to next day 00:00
			t = time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, time.UTC)
			continue
		}
		if !p.Hours[t.Hour()] {
			t = time.Date(t.Year(), t.Month(), t.Day(), t.Hour()+1, 0, 0, 0, time.UTC)
			continue
		}
		if !p.Minutes[t.Minute()] {
			t = t.Add(time.Minute)
			continue
		}
		return t, nil
	}
	return time.Time{}, errors.New("no matching cron occurrence within 1 year")
}

// NextRoutineRun validates `spec` and computes the next run timestamp after `from`.
func NextRoutineRun(spec string, from time.Time) (time.Time, error) {
	parsed, err := ParseRoutineSchedule(spec)
	if err != nil {
		return time.Time{}, err
	}
	return parsed.NextRun(from)
}

func (sc *Scheduler) routinesPath() string {
	if sc.svc == nil || strings.TrimSpace(sc.svc.stateRoot) == "" {
		return ""
	}
	return filepath.Join(sc.svc.stateRoot, "companion-routines.json")
}

func (sc *Scheduler) loadRoutinesLocked() {
	path := sc.routinesPath()
	if path == "" {
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var list []CompanionRoutine
	if err := json.Unmarshal(raw, &list); err != nil {
		return
	}
	if sc.routines == nil {
		sc.routines = make(map[string]*CompanionRoutine, len(list))
	}
	for i := range list {
		rt := list[i]
		if strings.TrimSpace(rt.ID) == "" {
			continue
		}
		rt.Kind = "companion"
		cp := rt
		sc.routines[cp.ID] = &cp
	}
}

// Called once when opening the scheduler, after loading both stores. If
// the terminal record reached disk first, preserve it. The schedule remains
// paused until an operator decides whether another attempt is safe.
func (sc *Scheduler) recoverInterruptedRoutines() {
	changed := false
	for _, rt := range sc.routines {
		if rt.LastStatus != RoutineStatusRunning || rt.LastRunID == "" {
			continue
		}
		rt.LastStatus = RoutineStatusPaused
		rt.Enabled = false
		rt.AutoPaused = true
		rt.NextRunAt = ""
		rt.LastError = "재시작 전 실행 결과를 확인하고 명시적으로 재개하세요 (interrupted)"
		rt.LastSummary = rt.LastError
		changed = true
		for i := range sc.routineRuns {
			r := &sc.routineRuns[i]
			if r.RunID != rt.LastRunID || r.RoutineID != rt.ID || r.WorkspaceID != rt.WorkspaceID || r.Zone != rt.Zone {
				continue
			}
			if r.Status == RoutineStatusRunning {
				r.Status = RoutineStatusPaused
				r.Reason = "interrupted"
				r.Stage = "paused"
				r.Summary, r.Error = rt.LastSummary, rt.LastError
				r.FinishedAt = time.Now().UTC().Format(time.RFC3339)
				*r = routineFailureRecord(*r)
			}
			break
		}
	}
	if changed {
		_ = sc.persistRoutineRunsLocked()
		_ = sc.persistRoutinesLocked()
	}
}

func (sc *Scheduler) persistRoutinesLocked() error {
	path := sc.routinesPath()
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	ids := make([]string, 0, len(sc.routines))
	for id := range sc.routines {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	list := make([]CompanionRoutine, 0, len(ids))
	for _, id := range ids {
		list = append(list, *sc.routines[id])
	}
	raw, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func sanitizeRoutineID(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	prevDash := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		out = fmt.Sprintf("rt-%d", time.Now().UTC().UnixNano()%1000000000)
	}
	if len(out) > 64 {
		out = strings.TrimRight(out[:64], "-")
	}
	return out
}

// SetRoutineExecutor overrides the routine execution callback (used primarily in unit tests).
func (sc *Scheduler) SetRoutineExecutor(fn RoutineExecutor) {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	sc.routineExec = fn
}

// ListRoutines returns zone-safe CompanionRoutines filtered by optional workspaceID and seatID.
func (sc *Scheduler) ListRoutines(readerZone zone.Zone, workspaceID, seatID string) []CompanionRoutine {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	return sc.listRoutinesLocked(readerZone, workspaceID, seatID)
}

func (sc *Scheduler) listRoutinesLocked(readerZone zone.Zone, workspaceID, seatID string) []CompanionRoutine {
	ids := make([]string, 0, len(sc.routines))
	for id := range sc.routines {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	wsFilter := strings.TrimSpace(workspaceID)
	seatFilter := strings.TrimSpace(seatID)
	out := make([]CompanionRoutine, 0, len(ids))
	for _, id := range ids {
		rt := sc.routines[id]
		if rt == nil {
			continue
		}
		if readerZone == zone.Open && rt.Zone != zone.Open {
			continue
		}
		if wsFilter != "" && rt.WorkspaceID != "" && rt.WorkspaceID != wsFilter {
			continue
		}
		if seatFilter != "" && rt.SeatID != seatFilter {
			continue
		}
		cp := *rt
		if readerZone == zone.Open && cp.Zone != zone.Open {
			cp.LastSummary = ""
			cp.LastError = ""
		}
		out = append(out, cp)
	}
	return out
}

// UpsertCompanionRoutine validates and creates or updates a CompanionRoutine on the unified Scheduler.
func (s *Service) UpsertCompanionRoutine(ctx context.Context, input CompanionRoutine) (CompanionRoutine, error) {
	return s.Scheduler().UpsertRoutine(ctx, input)
}

// DeleteCompanionRoutine removes a CompanionRoutine by ID.
func (s *Service) DeleteCompanionRoutine(id string) error {
	return s.Scheduler().DeleteRoutine(id)
}

// ToggleCompanionRoutine enables or disables a CompanionRoutine by ID.
func (s *Service) ToggleCompanionRoutine(id string, enabled bool) (CompanionRoutine, error) {
	return s.Scheduler().ToggleRoutine(id, enabled)
}

// ListCompanionRoutines lists zone-filtered CompanionRoutines.
func (s *Service) ListCompanionRoutines(readerZone zone.Zone, workspaceID, seatID string) []CompanionRoutine {
	return s.Scheduler().ListRoutines(readerZone, workspaceID, seatID)
}

// TriggerRoutineNow immediately runs a CompanionRoutine by ID.
func (s *Service) TriggerRoutineNow(ctx context.Context, id string) (CompanionRoutine, error) {
	return s.Scheduler().TriggerRoutineNow(ctx, id)
}

// UpsertRoutine validates and saves a CompanionRoutine.
func (sc *Scheduler) UpsertRoutine(ctx context.Context, input CompanionRoutine) (CompanionRoutine, error) {
	seatID := strings.TrimSpace(input.SeatID)
	if seatID == "" {
		return CompanionRoutine{}, errors.New("seat_id is required")
	}
	title := strings.TrimSpace(input.Title)
	if title == "" {
		return CompanionRoutine{}, errors.New("title is required")
	}
	prompt := strings.TrimSpace(input.Prompt)
	if prompt == "" {
		return CompanionRoutine{}, errors.New("prompt is required")
	}
	scheduleSpec := strings.TrimSpace(input.Schedule)
	parsed, err := ParseRoutineSchedule(scheduleSpec)
	if err != nil {
		return CompanionRoutine{}, err
	}

	seats, err := sc.svc.ListSeats(ctx, zone.Secure)
	if err != nil {
		return CompanionRoutine{}, fmt.Errorf("cannot verify seat %q: %w", seatID, err)
	}
	st, ok := seats[seatID]
	if !ok {
		return CompanionRoutine{}, fmt.Errorf("seat %q not found", seatID)
	}
	if err := authorizeWork(ctx, strings.TrimSpace(input.WorkspaceID), ""); err != nil {
		return CompanionRoutine{}, err
	}
	if err := sc.svc.prepareWorkSeat(strings.TrimSpace(input.WorkspaceID), st.Zone, st); err != nil {
		return CompanionRoutine{}, err
	}

	id := strings.TrimSpace(input.ID)
	if id == "" {
		id = sanitizeRoutineID(title)
	} else {
		id = sanitizeRoutineID(id)
	}

	maxCost := input.MaxCostUSD
	if maxCost <= 0 {
		maxCost = defaultRoutineMaxCostUSD
	}
	maxTurns := input.MaxTurns
	if maxTurns <= 0 {
		maxTurns = defaultRoutineMaxTurns
	}
	maxErr := input.MaxConsecutiveErrors
	if maxErr <= 0 {
		maxErr = defaultRoutineMaxConsecutiveError
	}

	now := time.Now().UTC()
	sc.mu.Lock()
	defer sc.mu.Unlock()
	if sc.routines == nil {
		sc.routines = make(map[string]*CompanionRoutine)
	}
	prev := sc.routines[id]
	if prev != nil && prev.WorkspaceID != strings.TrimSpace(input.WorkspaceID) {
		return CompanionRoutine{}, zone.ErrZoneReadDenied
	}
	// Creation is server-owned. Legacy routines have no reliable creation time.
	createdAt := now.Format(time.RFC3339Nano)
	if prev != nil {
		createdAt = prev.CreatedAt
	}
	proposeOnErr := true
	if input.ProposeCaseOnError != nil {
		proposeOnErr = *input.ProposeCaseOnError
	} else if prev != nil && prev.ProposeCaseOnError != nil {
		proposeOnErr = *prev.ProposeCaseOnError
	}
	rt := &CompanionRoutine{
		ID:                   id,
		Kind:                 "companion",
		SeatID:               seatID,
		WorkspaceID:          strings.TrimSpace(input.WorkspaceID),
		Zone:                 st.Zone,
		Title:                title,
		Enabled:              input.Enabled,
		Schedule:             scheduleSpec,
		Prompt:               prompt,
		ArtifactURI:          strings.TrimSpace(input.ArtifactURI),
		NotifyOnChange:       input.NotifyOnChange,
		ProposeCaseOnError:   &proposeOnErr,
		MaxCostUSD:           maxCost,
		MaxTurns:             maxTurns,
		MaxConsecutiveErrors: maxErr,
		CreatedAt:            createdAt,
		UpdatedAt:            now.Format(time.RFC3339),
	}
	if prev != nil && prev.Zone == rt.Zone && prev.WorkspaceID == rt.WorkspaceID {
		rt.ResumePending = prev.ResumePending || (!prev.Enabled && rt.Enabled && prev.LastRunID != "")
		rt.LastRunID = prev.LastRunID
		rt.LastRunAt = prev.LastRunAt
		rt.LastSummary = prev.LastSummary
		rt.LastError = prev.LastError
		rt.LastArtifactURI = prev.LastArtifactURI
		rt.LastArtifactVersion = prev.LastArtifactVersion
		rt.RunsTotal = prev.RunsTotal
		if !input.Enabled {
			rt.ConsecutiveErrors = prev.ConsecutiveErrors
			rt.AutoPaused = prev.AutoPaused
		}
	}
	if rt.Enabled {
		rt.AutoPaused = false
		rt.ConsecutiveErrors = 0
		nextAt, err := parsed.NextRun(now)
		if err != nil {
			return CompanionRoutine{}, err
		}
		rt.NextRunAt = nextAt.Format(time.RFC3339)
		rt.LastStatus = "idle"
		if prev != nil && prev.LastStatus == "ok" {
			rt.LastStatus = "ok"
		}
	} else {
		rt.NextRunAt = ""
		if rt.AutoPaused {
			rt.LastStatus = "paused"
		} else {
			rt.LastStatus = "disabled"
		}
	}

	sc.routines[id] = rt
	if err := sc.persistRoutinesLocked(); err != nil {
		return CompanionRoutine{}, err
	}
	return *rt, nil
}

// DeleteRoutine removes a routine by ID.
func (sc *Scheduler) DeleteRoutine(id string) error {
	clean := strings.TrimSpace(id)
	if clean == "" {
		return errors.New("routine id is required")
	}
	sc.mu.Lock()
	defer sc.mu.Unlock()
	if _, ok := sc.routines[clean]; !ok {
		return fmt.Errorf("routine %q not found", clean)
	}
	delete(sc.routines, clean)
	return sc.persistRoutinesLocked()
}

// ToggleRoutine enables or disables an existing routine.
func (sc *Scheduler) ToggleRoutine(id string, enabled bool) (CompanionRoutine, error) {
	clean := strings.TrimSpace(id)
	sc.mu.Lock()
	defer sc.mu.Unlock()
	rt, ok := sc.routines[clean]
	if !ok {
		return CompanionRoutine{}, fmt.Errorf("routine %q not found", clean)
	}
	now := time.Now().UTC()
	if enabled && !rt.Enabled && rt.LastRunID != "" {
		rt.ResumePending = true
	}
	rt.Enabled = enabled
	rt.UpdatedAt = now.Format(time.RFC3339)
	if enabled {
		rt.AutoPaused = false
		rt.ConsecutiveErrors = 0
		nextAt, err := NextRoutineRun(rt.Schedule, now)
		if err != nil {
			return CompanionRoutine{}, err
		}
		rt.NextRunAt = nextAt.Format(time.RFC3339)
		rt.LastStatus = "idle"
	} else {
		rt.NextRunAt = ""
		rt.LastStatus = "disabled"
	}
	if err := sc.persistRoutinesLocked(); err != nil {
		return CompanionRoutine{}, err
	}
	return *rt, nil
}

func (sc *Scheduler) runRoutineLoop(ctx context.Context) {
	defer sc.loopWG.Done()
	ticker := time.NewTicker(routineTickInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			sc.EvaluateDueRoutines(ctx, now.UTC())
		}
	}
}

// EvaluateDueRoutines checks all enabled CompanionRoutines whose NextRunAt <= now and triggers them.
func (sc *Scheduler) EvaluateDueRoutines(ctx context.Context, now time.Time) []string {
	sc.mu.Lock()
	var dueIDs []string
	claims := make(map[string]routineClaim)
	for id, rt := range sc.routines {
		if rt == nil || !rt.Enabled || rt.AutoPaused {
			continue
		}
		if sc.inFlight["routine:"+id] {
			continue
		}
		if rt.NextRunAt == "" {
			if nextAt, err := NextRoutineRun(rt.Schedule, now); err == nil {
				rt.NextRunAt = nextAt.Format(time.RFC3339)
			}
			continue
		}
		nextT, err := time.Parse(time.RFC3339, rt.NextRunAt)
		if err != nil || !now.Before(nextT) {
			dueIDs = append(dueIDs, id)
			claims[id] = routineClaim{rt.LastRunID, rt.NextRunAt}
		}
	}
	sc.mu.Unlock()
	slices.Sort(dueIDs)
	triggered := make([]string, 0, len(dueIDs))
	for _, id := range dueIDs {
		if ctx.Err() != nil {
			break
		}
		if rt, err := sc.triggerRoutine(ctx, id, RoutineTriggerScheduled, claims[id]); err == nil && rt.LastRunID != "" {
			triggered = append(triggered, id)
		}
	}
	return triggered
}

// TriggerRoutineNow executes a single CompanionRoutine immediately, enforcing duplicate-run locking,
// zone isolation, prior artifact context injection, and consecutive-failure auto-pause.
func (sc *Scheduler) TriggerRoutineNow(ctx context.Context, id string) (CompanionRoutine, error) {
	return sc.triggerRoutine(ctx, id, RoutineTriggerManual, routineClaim{})
}

// A scheduled claim goes stale when another tick or a manual run wins.
type routineClaim struct{ lastRunID, nextRunAt string }

func (sc *Scheduler) triggerRoutine(ctx context.Context, id string, trigger RoutineRunTrigger, claim routineClaim) (CompanionRoutine, error) {
	clean := strings.TrimSpace(id)
	flightKey := "routine:" + clean
	if trigger == "" {
		trigger = RoutineTriggerManual
	}
	startedAt := time.Now().UTC()
	runID := newRoutineRunID(startedAt)

	sc.mu.Lock()
	rt, ok := sc.routines[clean]
	if !ok {
		sc.mu.Unlock()
		return CompanionRoutine{}, fmt.Errorf("routine %q not found", clean)
	}
	if err := authorizeWork(ctx, rt.WorkspaceID, ""); err != nil {
		sc.mu.Unlock()
		return CompanionRoutine{}, err
	}
	if trigger == RoutineTriggerScheduled && (!rt.Enabled || rt.AutoPaused || sc.inFlight[flightKey] || rt.LastRunID != claim.lastRunID || rt.NextRunAt != claim.nextRunAt) {
		sc.mu.Unlock()
		return CompanionRoutine{}, nil
	}
	if sc.inFlight[flightKey] {
		snap := *rt
		sc.mu.Unlock()
		return snap, nil
	}
	before := *rt
	sc.inFlight[flightKey] = true
	attempt := work.Start
	previous := ""
	if rt.ResumePending || rt.AutoPaused {
		attempt = work.Resume
		previous = rt.LastRunID
	} else if rt.LastStatus == RoutineStatusBackoff {
		attempt = work.Retry
		previous = rt.LastRunID
	}
	rt.ResumePending = false
	rt.LastStatus = "running"
	rt.LastRunID = runID
	// Persist ownership before dispatch. A restart must never reissue an
	// uncertain side effect merely because the old schedule is still due.
	if err := sc.persistRoutinesLocked(); err != nil {
		*rt = before
		delete(sc.inFlight, flightKey)
		sc.mu.Unlock()
		return CompanionRoutine{}, err
	}
	rtSnap := *rt
	execFn := sc.routineExec
	defaultExecutor := execFn == nil
	reqSummary, reqPrompt := summarizeRoutineRequest(rtSnap.Prompt)
	record := RoutineRunRecord{
		Attempt: attempt, PreviousRunID: previous,
		RunID:          runID,
		RoutineID:      rtSnap.ID,
		RoutineTitle:   rtSnap.Title,
		SeatID:         rtSnap.SeatID,
		WorkspaceID:    rtSnap.WorkspaceID,
		Zone:           rtSnap.Zone,
		Trigger:        trigger,
		StartedAt:      startedAt.Format(time.RFC3339),
		Status:         RoutineStatusRunning,
		Stage:          "queued",
		RequestSummary: reqSummary,
		RequestPrompt:  reqPrompt,
	}
	sc.upsertRoutineRunLocked(record)
	sc.mu.Unlock()

	defer func() {
		sc.mu.Lock()
		delete(sc.inFlight, flightKey)
		sc.mu.Unlock()
	}()

	rc := &routineRunContext{
		artifactTarget: rtSnap.ArtifactURI,
		retryCount:     rtSnap.ConsecutiveErrors,
		RoutineID:      rtSnap.ID,
		RunID:          runID,
		WorkspaceID:    rtSnap.WorkspaceID,
		stage:          "running",
	}
	rc.onLiveUpdate = func() {
		stage, acts, outText := rc.snapshotLive()
		arts := rc.snapshotArtifacts()
		// Serialize with finalization so a delayed stream update cannot
		// overwrite a terminal record with an earlier running snapshot.
		sc.mu.Lock()
		if record.Status != RoutineStatusRunning {
			sc.mu.Unlock()
			return
		}
		if stage != "" {
			record.Stage = stage
		}
		record.Activities = acts
		record.LatestOutput = outText
		if len(arts) > 0 {
			record.Artifacts = arts
		}
		sc.upsertRoutineRunLocked(record)
		notify := sc.onNotify
		sc.mu.Unlock()
		if notify != nil {
			notify(zone.Secure)
			if rtSnap.Zone == zone.Open {
				notify(zone.Open)
			}
		}
	}
	execCtx := withRoutineRunContext(ctx, rc)
	if rtSnap.WorkspaceID != "" {
		execCtx = WithMCPCallerScope(execCtx, MCPCallerScope{WorkspaceID: rtSnap.WorkspaceID, Role: zone.RoleOperator})
	}
	execReq, err := sc.prepareRoutineExecution(execCtx, rtSnap)
	execReq.RunID = runID
	execReq.Trigger = trigger
	if err == nil && strings.TrimSpace(execReq.Prompt) != "" {
		ps, pf := summarizeRoutineRequest(execReq.Prompt)
		sc.mu.Lock()
		record.RequestSummary, record.RequestPrompt = ps, pf
		record.Stage = "running"
		sc.upsertRoutineRunLocked(record)
		sc.mu.Unlock()
	}
	var execRes RoutineExecutionResult
	if err == nil {
		capture := func(inquiryID, sessionID, delegate, model string) {
			sc.mu.Lock()
			record.InquiryID, record.SessionID = inquiryID, sessionID
			record.Delegate, record.Model = delegate, model
			sc.upsertRoutineRunLocked(record)
			sc.mu.Unlock()
		}
		if defaultExecutor {
			// askSeat re-reads the seat. Capture
			// that selection before dispatch, even if the delegate returns no text.
			rc.captureSeat = capture
			execFn = sc.svc.defaultRoutineExecutor
		} else {
			capture("", "", execReq.Seat.Delegate, execReq.Seat.Model)
		}
		execRes, err = executeWorkAttempt(execCtx, func(ctx context.Context) (RoutineExecutionResult, error) {
			res, err := execFn(ctx, execReq)
			if err == nil && res.Reason != "" {
				err = errors.New("루틴 실행 미완료")
			}
			// The default path already validated the entire response before
			// summarizing it. Its first line alone may be a quoted notice.
			if err == nil && !defaultExecutor && (strings.TrimSpace(res.Summary) != "" || res.ArtifactURI == "" && len(res.Artifacts) == 0 && len(rc.snapshotArtifacts()) == 0) {
				err = workResponseError(res.Summary)
			}
			return res, err
		})
	}

	// Never persist free-form reason codes or wrapped errors from a custom executor.
	if !defaultExecutor {
		execRes.Reason = ""
		switch {
		case errors.Is(err, context.DeadlineExceeded):
			err = context.DeadlineExceeded
		case errors.Is(err, context.Canceled):
			err = context.Canceled
		case errors.Is(err, errWorkQuota):
			err = errWorkQuota
		case err != nil && ctx.Err() != nil:
			err = ctx.Err()
		case err != nil:
			execRes.diagnostic = diagnoseRoutine(err.Error())
		}
	}

	// Collect all artifacts published via MCP during this run, plus any explicitly returned.
	for _, a := range execRes.Artifacts {
		rc.recordArtifact(a.URI, a.Version, a.Title)
	}
	if execRes.ArtifactURI != "" && execRes.ArtifactVersion > 0 {
		rc.recordArtifact(execRes.ArtifactURI, execRes.ArtifactVersion, "")
	}

	// Check whether a new version of ArtifactURI was published in seat.Zone.
	if err == nil && rtSnap.ArtifactURI != "" && sc.svc.artifacts != nil && execRes.ArtifactVersion == 0 {
		if latest, found, lErr := sc.svc.artifacts.Lookup(execCtx, execReq.Seat.Zone, rtSnap.ArtifactURI); lErr == nil && found {
			if latest.Version > execReq.PriorArtifactVer && (latest.SourceRoutineRunID == runID || !defaultExecutor && latest.SourceRoutineRunID == "") {
				execRes.ArtifactURI = latest.ArtifactURI
				execRes.ArtifactVersion = latest.Version
				rc.recordArtifact(latest.ArtifactURI, latest.Version, latest.Title)
			}
		}
	}
	if err == nil && rtSnap.ArtifactURI != "" && (execRes.ArtifactURI != rtSnap.ArtifactURI || execRes.ArtifactVersion <= execReq.PriorArtifactVer) {
		execRes.Reason = "artifact_missing"
		execRes.diagnostic = &RoutineDiagnostic{Stage: "publish", Code: "artifact_missing", Message: "지정 산출물 새 버전 미발행", Action: "발행 경로와 쓰기 권한을 확인하세요"}
	}
	if execRes.diagnostic != nil && execRes.diagnostic.RunID == "" {
		d := execRes.diagnostic
		d.Runtime, d.Model, d.RunID, d.InquiryID, d.RetryCount = record.Delegate, record.Model, runID, record.InquiryID, rc.retryCount
		err = d
	}
	publishedArtifacts := rc.snapshotArtifacts()
	if execRes.ArtifactURI == "" && len(publishedArtifacts) > 0 {
		lastArt := publishedArtifacts[len(publishedArtifacts)-1]
		execRes.ArtifactURI = lastArt.URI
		execRes.ArtifactVersion = lastArt.Version
	}

	now := time.Now().UTC()
	durationMS := now.Sub(startedAt).Milliseconds()
	if durationMS < 0 {
		durationMS = 0
	}
	sc.mu.Lock()
	live, stillExists := sc.routines[clean]
	detached := !stillExists || live.WorkspaceID != rtSnap.WorkspaceID || live.Zone != rtSnap.Zone || live.LastRunID != runID
	if detached {
		// A deletion or scope change cannot leave a running record behind or
		// copy its result into the replacement definition.
		live = &rtSnap
	}
	live.LastRunID = runID
	live.LastRunAt = now.Format(time.RFC3339)
	live.UpdatedAt = live.LastRunAt
	live.RunsTotal++

	if err != nil && workInterrupted(ctx, err) {
		live.LastStatus = RoutineStatusPaused
		live.LastError = err.Error()
		live.LastSummary = live.LastError
		live.AutoPaused = true
		live.Enabled = false
		live.NextRunAt = ""
	} else if err != nil {
		live.ConsecutiveErrors++
		live.LastError = err.Error()
		maxErr := live.MaxConsecutiveErrors
		if maxErr <= 0 {
			maxErr = defaultRoutineMaxConsecutiveError
		}
		if live.ConsecutiveErrors >= maxErr {
			live.Enabled = false
			live.AutoPaused = true
			live.LastStatus = "paused"
			live.NextRunAt = ""
			live.LastSummary = fmt.Sprintf("연속 %d회 실패로 자동 일시정지됨: %s", live.ConsecutiveErrors, err.Error())
		} else {
			live.LastStatus = "backoff"
			live.LastSummary = err.Error()
			if live.Enabled {
				if nextAt, nErr := NextRoutineRun(live.Schedule, now); nErr == nil {
					backoff := computeJitteredBackoff(time.Minute, live.ConsecutiveErrors)
					if candidate := now.Add(backoff); candidate.After(nextAt) {
						nextAt = candidate
					}
					live.NextRunAt = nextAt.Format(time.RFC3339)
				}
			}
		}
	} else {
		live.ConsecutiveErrors = 0
		live.LastError = ""
		live.AutoPaused = false
		live.LastStatus = "ok"
		if execRes.ArtifactURI != "" {
			live.LastArtifactURI = execRes.ArtifactURI
		}
		if execRes.ArtifactVersion > 0 {
			live.LastArtifactVersion = execRes.ArtifactVersion
		}
		if strings.TrimSpace(execRes.Summary) != "" {
			live.LastSummary = strings.TrimSpace(execRes.Summary)
		} else if execRes.ArtifactVersion > 0 {
			live.LastSummary = fmt.Sprintf("산출물 발행 완료 (%s@v%d)", live.LastArtifactURI, live.LastArtifactVersion)
		} else {
			live.LastSummary = "자율 루틴 실행 완료"
		}
		if live.Enabled {
			if nextAt, nErr := NextRoutineRun(live.Schedule, now); nErr == nil {
				live.NextRunAt = nextAt.Format(time.RFC3339)
			}
		} else {
			live.NextRunAt = ""
		}
	}
	// Keep the original seat, zone and workspace even if the definition changed mid-run.
	_, finalActs, finalOut := rc.snapshotLive()
	record.FinishedAt = now.Format(time.RFC3339)
	record.DurationMS = durationMS
	record.Status = live.LastStatus
	record.Activities = finalActs
	record.LatestOutput = finalOut
	if err != nil {
		record.Reason = "failed"
		record.Stage = "failed"
		if workInterrupted(ctx, err) {
			record.Reason = "interrupted"
			record.Stage = "aborted"
		}
		if live.AutoPaused {
			record.Stage = "paused"
			record.NextAction = "연속 실패로 자동 일시정지되었습니다. 원인을 확인한 뒤 루틴을 재개하거나 수동 실행으로 검증하세요."
		} else if record.Stage == "aborted" {
			record.NextAction = "실행이 중단되었습니다. 필요 시 수동 실행으로 다시 시도하세요."
		} else {
			record.NextAction = "오류 원인을 확인한 뒤 수동 실행으로 다시 시도하세요."
		}
	} else {
		record.Stage = "completed"
		if strings.TrimSpace(execRes.FinalAnswer) != "" {
			record.FinalAnswer = sanitizeRoutinePublicText(execRes.FinalAnswer)
		}
	}
	if errors.Is(err, errWorkQuota) {
		record.Reason = "quota_exhausted"
	}
	if execRes.Reason != "" {
		record.Reason = execRes.Reason
	}
	record.Diagnostic = execRes.diagnostic
	record.Summary = sanitizeRoutinePublicText(live.LastSummary)
	if err != nil {
		record.Error = sanitizeRoutinePublicText(err.Error())
	} else {
		record.Error = ""
	}
	record.TokensUsed, record.CostUSD = execRes.TokensUsed, execRes.CostUSD
	record.Artifacts = publishedArtifacts
	if err != nil {
		record = routineFailureRecord(record)
	}
	finalRec := record
	sc.upsertRoutineRunLocked(finalRec)
	_ = sc.persistRoutinesLocked()
	snap := *live
	notify := sc.onNotify
	sc.mu.Unlock()

	if !detached && err != nil && !workInterrupted(ctx, err) && snap.ShouldProposeCaseOnError() && sc.svc != nil {
		_, _, _ = sc.svc.proposeRoutineFailure(ctx, snap, finalRec)
	}

	if notify != nil {
		notify(zone.Secure)
		if snap.Zone == zone.Open {
			notify(zone.Open)
		}
	}
	return snap, err
}

// Keep only scheduler metadata and classified failure information. Never
// carry live request, stream, tool or artifact content into failure history.
func routineFailureRecord(r RoutineRunRecord) RoutineRunRecord {
	return RoutineRunRecord{
		RunID: r.RunID, RoutineID: r.RoutineID, RoutineTitle: r.RoutineTitle,
		SeatID: r.SeatID, WorkspaceID: r.WorkspaceID, Zone: r.Zone,
		SessionID: r.SessionID, InquiryID: r.InquiryID, Delegate: r.Delegate, Model: r.Model,
		Attempt: r.Attempt, PreviousRunID: r.PreviousRunID, Trigger: r.Trigger,
		StartedAt: r.StartedAt, FinishedAt: r.FinishedAt, DurationMS: r.DurationMS,
		Status: r.Status, Stage: r.Stage, Reason: r.Reason, Diagnostic: r.Diagnostic,
		Summary: r.Summary, Error: r.Error, NextAction: r.NextAction,
		TokensUsed: r.TokensUsed, CostUSD: r.CostUSD,
	}
}

func (sc *Scheduler) prepareRoutineExecution(ctx context.Context, rt CompanionRoutine) (RoutineExecutionRequest, error) {
	seats, err := sc.svc.ListSeats(ctx, zone.Secure)
	if err != nil {
		return RoutineExecutionRequest{}, errors.New("컴패니언 목록 조회 실패 (seat_lookup)")
	}
	st, ok := seats[rt.SeatID]
	if !ok {
		return RoutineExecutionRequest{}, errors.New("담당 컴패니언을 찾을 수 없습니다 (seat_unavailable)")
	}
	if err := sc.svc.prepareWorkSeat(rt.WorkspaceID, rt.Zone, st); err != nil {
		return RoutineExecutionRequest{}, err
	}

	var priorVer int
	var priorContent string
	priorLoaded := false
	if rt.ArtifactURI != "" && sc.svc.artifacts != nil {
		// Strictly read from st.Zone so open-zone routines can NEVER read secure-zone artifacts.
		content, rec, rErr := sc.svc.artifacts.ReadContent(ctx, st.Zone, rt.ArtifactURI)
		if rErr == nil {
			priorVer = rec.Version
			priorLoaded = true
			priorContent = strings.TrimSpace(string(content))
			if len(priorContent) > maxPriorArtifactExcerptChars {
				priorContent = priorContent[:maxPriorArtifactExcerptChars] + "\n...(truncated)"
			}
		}
	}

	prompt := buildRoutinePrompt(rt, st, priorVer, priorContent, priorLoaded)
	return RoutineExecutionRequest{
		Routine:             rt,
		Seat:                st,
		Prompt:              prompt,
		PriorArtifactVer:    priorVer,
		PriorArtifactLoaded: priorLoaded,
	}, nil
}

func buildRoutinePrompt(rt CompanionRoutine, st archetype.Seat, priorVer int, priorContent string, priorLoaded bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[자율 루틴 실행: %s (%s)]\n", rt.Title, rt.ID)
	fmt.Fprintf(&b, "- 실행 구역: %s | 대상 컴패니언: %s\n", st.Zone, st.SeatID)
	maxTurns := rt.MaxTurns
	if maxTurns <= 0 {
		maxTurns = defaultRoutineMaxTurns
	}
	maxCost := rt.MaxCostUSD
	if maxCost <= 0 {
		maxCost = defaultRoutineMaxCostUSD
	}
	fmt.Fprintf(&b, "- 예산·안전 가드레일: 최대 %d턴, 예상 비용 상한 $%.2f 이내로 핵심 탐색을 마무리하세요.\n", maxTurns, maxCost)
	if st.Zone == zone.Open {
		b.WriteString("- 구역 격리 규칙: 개방 구역(open) 전용 실행입니다. 외부 자료 탐색 및 개방 구역 /hub 산출물 발행만 수행하세요.\n")
	}
	b.WriteString("\n## 수행 지침\n")
	b.WriteString(strings.TrimSpace(rt.Prompt))
	b.WriteString("\n")

	if rt.ArtifactURI != "" {
		b.WriteString("\n## 산출물 발행 규칙 (/hub)\n")
		if priorLoaded {
			fmt.Fprintf(&b, "- 대상 URI: `%s` (직전 최신 버전: `v%d`)\n", rt.ArtifactURI, priorVer)
			b.WriteString("- 아래 직전 산출물에 이미 포함된 내용을 중복 보고하지 말고, **새로운 변화점(diff)·추가 발견** 중심으로 정리해 `nerv_hub_publish_artifact` 도구로 새 버전을 발행하세요.\n")
			b.WriteString("- 유의미한 변화가 없다면 새 버전을 억지로 발행하지 말고 '변경 사항 없음'으로 간결히 요약해 종료하세요.\n")
			if priorContent != "" {
				b.WriteString("\n### 직전 산출물 발췌 (`v")
				b.WriteString(strconv.Itoa(priorVer))
				b.WriteString("`)\n```markdown\n")
				b.WriteString(priorContent)
				b.WriteString("\n```\n")
			}
		} else {
			fmt.Fprintf(&b, "- 대상 URI: `%s` (최초 발행)\n", rt.ArtifactURI)
			b.WriteString("- 탐색 결과를 구조화된 마크다운 보고서로 정리해 `nerv_hub_publish_artifact` 도구로 발행하세요.\n")
		}
	}
	return b.String()
}

func (s *Service) defaultRoutineExecutor(ctx context.Context, req RoutineExecutionRequest) (RoutineExecutionResult, error) {
	session := s.workSession(ctx, req.Routine.WorkspaceID, req.Seat)
	inq, err := s.AskSeatDirectly(ctx, req.Seat.Zone, req.Seat.SeatID, session, req.Prompt)
	if stop := ctx.Err(); stop != nil {
		return RoutineExecutionResult{Reason: "interrupted", TokensUsed: inq.TokensUsed}, stop
	}
	if failure := routineInquiryFailure(inq, err); failure != nil {
		if workInterrupted(ctx, failure) {
			return RoutineExecutionResult{Reason: "interrupted", TokensUsed: inq.TokensUsed}, failure
		}
		reason := "runtime_unavailable"
		if errors.Is(failure, errWorkQuota) {
			reason = "quota_exhausted"
		}
		if inq.Diagnostic != nil && inq.Diagnostic.Code != "runtime_error" && inq.Diagnostic.Code != "empty_response" {
			reason = inq.Diagnostic.Code
		}
		return RoutineExecutionResult{diagnostic: inq.Diagnostic, Reason: reason, TokensUsed: inq.TokensUsed}, failure
	}
	summary := strings.TrimSpace(inq.Answer)
	fullAnswer := sanitizeRoutinePublicText(inq.Answer)
	if idx := strings.IndexByte(summary, '\n'); idx > 0 {
		summary = strings.TrimSpace(summary[:idx])
	}
	summary = trimUTF8Head(summary, 180)
	return RoutineExecutionResult{Summary: summary, FinalAnswer: fullAnswer, TokensUsed: inq.TokensUsed}, nil
}

// A direct inquiry can return a displayable fallback with nil error. Never
// classify by answer text or copy raw delegate errors into history/proposals.
func routineInquiryFailure(inq SeatInquiry, err error) error {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("응답 시간 초과 (timeout): %w", context.DeadlineExceeded)
	case errors.Is(err, context.Canceled), inq.Status == "cancelled", inq.Source == "cancelled":
		return fmt.Errorf("에이전트 실행 취소 (cancelled): %w", context.Canceled)
	case inq.Status == "interrupted", inq.Source == "interrupted":
		return fmt.Errorf("에이전트 실행 중단 (interrupted): %w", context.Canceled)
	case inq.routineFailure != nil:
		return inq.routineFailure
	case errors.Is(err, zone.ErrZoneWriteDownDenied), errors.Is(err, zone.ErrZoneReadDenied), errors.Is(err, ErrTierForbidsOpenZone):
		return errors.New("구역 정책으로 질의 차단 (zone_denied)")
	case err != nil:
		return errors.New("에이전트 질의 실패 (inquiry_error)")
	case inq.Source == "runtime_unavailable":
		return errors.New("에이전트 실행 불가 (runtime_unavailable)")
	case inq.Source != "delegate_consult", strings.TrimSpace(inq.Error) != "", inq.Status != "" && inq.Status != "completed":
		return errors.New("에이전트 실행 실패 (runtime_error)")
	case strings.TrimSpace(inq.Answer) == "":
		return errors.New("에이전트 응답이 비어 있습니다 (empty_response)")
	}
	return nil
}
