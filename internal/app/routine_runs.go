package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sayaya1090/nerv/internal/core/work"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

const (
	maxPersistedRoutineRuns = 2000
	defaultRoutineRunLimit  = 50
	maxRoutineRunLimit      = 200
)

// RoutineRunTrigger distinguishes scheduled vs manual routine invocations.
type RoutineRunTrigger string

const (
	RoutineTriggerScheduled RoutineRunTrigger = "scheduled"
	RoutineTriggerManual    RoutineRunTrigger = "manual"
)

// RoutineRunArtifactRef links a routine run to a published Artifact Hub version.
type RoutineRunArtifactRef = work.Artifact

// RoutineRunRecord persists a single autonomous CompanionRoutine execution with
// its unique RRUN ID, timing, outcome, cost, and published /hub artifacts.
type RoutineRunRecord struct {
	SessionID     string                  `json:"session_id,omitempty"`
	InquiryID     string                  `json:"inquiry_id,omitempty"`
	Attempt       work.Attempt            `json:"attempt,omitempty"`
	PreviousRunID string                  `json:"previous_run_id,omitempty"`
	Reason        string                  `json:"reason,omitempty"`
	Delegate      string                  `json:"delegate,omitempty"`
	Model         string                  `json:"model,omitempty"`
	RunID         string                  `json:"run_id"`
	RoutineID     string                  `json:"routine_id"`
	RoutineTitle  string                  `json:"routine_title"`
	SeatID        string                  `json:"seat_id"`
	WorkspaceID   string                  `json:"workspace_id,omitempty"`
	Zone          zone.Zone               `json:"zone"`
	Trigger       RoutineRunTrigger       `json:"trigger"`
	StartedAt     string                  `json:"started_at"`
	FinishedAt    string                  `json:"finished_at,omitempty"`
	DurationMS    int64                   `json:"duration_ms,omitempty"`
	Status        RoutineStatus           `json:"status"`
	Summary       string                  `json:"summary,omitempty"`
	Error         string                  `json:"error,omitempty"`
	TokensUsed    int                     `json:"tokens_used,omitempty"`
	CostUSD       float64                 `json:"cost_usd,omitempty"`
	Artifacts     []RoutineRunArtifactRef `json:"artifacts,omitempty"`
}

// RoutineRunQuery filters and paginates persisted RoutineRunRecords.
type RoutineRunQuery struct {
	WorkspaceID string
	RoutineID   string
	SeatID      string
	Status      string
	Query       string
	Range       string // "24h" | "7d" | "30d" | "all"
	Cursor      string // decimal offset into filtered newest-first list
	Limit       int
}

// RoutineRunPage holds a paginated slice of RoutineRunRecords.
type RoutineRunPage struct {
	Runs       []RoutineRunRecord `json:"runs"`
	Total      int                `json:"total"`
	NextCursor string             `json:"next_cursor,omitempty"`
}

type routineRunContextKey struct{}

// routineRunContext is attached to the execution context of a CompanionRoutine run
// so MCP tools (e.g. nerv_hub_publish_artifact) automatically stamp source_routine_id
// and source_routine_run_id and register published artifacts back onto the run record.
type routineRunContext struct {
	// Bound by the scheduler only for the default seat executor.
	captureOnce sync.Once
	captureSeat func(inquiryID, sessionID, delegate, model string)

	RoutineID   string
	RunID       string
	WorkspaceID string

	mu        sync.Mutex
	artifacts []RoutineRunArtifactRef
}

func withRoutineRunContext(ctx context.Context, rc *routineRunContext) context.Context {
	return context.WithValue(ctx, routineRunContextKey{}, rc)
}

func routineRunContextFrom(ctx context.Context) (*routineRunContext, bool) {
	rc, ok := ctx.Value(routineRunContextKey{}).(*routineRunContext)
	return rc, ok && rc != nil
}

func (rc *routineRunContext) recordArtifact(uri string, version int, title string) {
	uri = strings.TrimSpace(uri)
	if uri == "" || version <= 0 {
		return
	}
	rc.mu.Lock()
	defer rc.mu.Unlock()
	for i := range rc.artifacts {
		if rc.artifacts[i].URI == uri && rc.artifacts[i].Version == version {
			if rc.artifacts[i].Title == "" && strings.TrimSpace(title) != "" {
				rc.artifacts[i].Title = strings.TrimSpace(title)
			}
			return
		}
	}
	rc.artifacts = append(rc.artifacts, RoutineRunArtifactRef{
		URI:     uri,
		Version: version,
		Title:   strings.TrimSpace(title),
	})
}

func (rc *routineRunContext) snapshotArtifacts() []RoutineRunArtifactRef {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	if len(rc.artifacts) == 0 {
		return nil
	}
	return slices.Clone(rc.artifacts)
}

// newRoutineRunID generates a unique routine execution ID formatted as RRUN-YYYYMMDD-<8HEX>.
func newRoutineRunID(now time.Time) string {
	var buf [4]byte
	if _, err := rand.Read(buf[:]); err != nil {
		n := now.UTC().UnixNano()
		buf[0] = byte(n >> 24)
		buf[1] = byte(n >> 16)
		buf[2] = byte(n >> 8)
		buf[3] = byte(n)
	}
	return fmt.Sprintf("RRUN-%s-%s", now.UTC().Format("20060102"), strings.ToUpper(hex.EncodeToString(buf[:])))
}

func (sc *Scheduler) routineRunsPath() string {
	if sc.svc == nil || strings.TrimSpace(sc.svc.stateRoot) == "" {
		return ""
	}
	return filepath.Join(sc.svc.stateRoot, "routine-runs.json")
}

func (sc *Scheduler) loadRoutineRunsLocked() {
	path := sc.routineRunsPath()
	if path == "" {
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var list []RoutineRunRecord
	if err := json.Unmarshal(raw, &list); err != nil {
		return
	}
	sc.routineRuns = list
}

func (sc *Scheduler) persistRoutineRunsLocked() error {
	path := sc.routineRunsPath()
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(sc.routineRuns, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (sc *Scheduler) upsertRoutineRunLocked(rec RoutineRunRecord) {
	if strings.TrimSpace(rec.RunID) == "" {
		return
	}
	for i := len(sc.routineRuns) - 1; i >= 0; i-- {
		if sc.routineRuns[i].RunID == rec.RunID {
			sc.routineRuns[i] = rec
			_ = sc.persistRoutineRunsLocked()
			return
		}
	}
	sc.routineRuns = append(sc.routineRuns, rec)
	if len(sc.routineRuns) > maxPersistedRoutineRuns {
		sc.routineRuns = slices.Clone(sc.routineRuns[len(sc.routineRuns)-maxPersistedRoutineRuns:])
	}
	_ = sc.persistRoutineRunsLocked()
}

func parseRoutineRunCutoff(rangeSpec string, now time.Time) time.Time {
	switch strings.ToLower(strings.TrimSpace(rangeSpec)) {
	case "", "all":
		return time.Time{}
	case "24h", "1d":
		return now.Add(-24 * time.Hour)
	case "7d":
		return now.Add(-7 * 24 * time.Hour)
	case "30d":
		return now.Add(-30 * 24 * time.Hour)
	default:
		if d, err := parseRoutineInterval(rangeSpec); err == nil && d > 0 {
			return now.Add(-d)
		}
		return time.Time{}
	}
}

func routineRunMatchesStatus(recStatus RoutineStatus, filter string) bool {
	f := strings.ToLower(strings.TrimSpace(filter))
	if f == "" || f == "all" {
		return true
	}
	if f == "error" || f == "failed" {
		return recStatus == RoutineStatusBackoff || recStatus == RoutineStatusPaused
	}
	return strings.EqualFold(string(recStatus), f)
}

func routineRunMatchesQuery(rec RoutineRunRecord, q string) bool {
	if q == "" {
		return true
	}
	var b strings.Builder
	b.WriteString(rec.RunID)
	b.WriteByte(' ')
	b.WriteString(rec.InquiryID)
	b.WriteByte(' ')
	b.WriteString(rec.RoutineID)
	b.WriteByte(' ')
	b.WriteString(rec.RoutineTitle)
	b.WriteByte(' ')
	b.WriteString(rec.SeatID)
	b.WriteByte(' ')
	b.WriteString(rec.Summary)
	b.WriteByte(' ')
	b.WriteString(rec.Error)
	for _, a := range rec.Artifacts {
		b.WriteByte(' ')
		b.WriteString(a.URI)
		b.WriteByte(' ')
		b.WriteString(a.Title)
	}
	return strings.Contains(strings.ToLower(b.String()), q)
}

// ListRoutineRuns returns zone-filtered, searchable, cursor-paginated routine execution history.
func (sc *Scheduler) ListRoutineRuns(readerZone zone.Zone, q RoutineRunQuery) RoutineRunPage {
	sc.mu.Lock()
	snapshot := slices.Clone(sc.routineRuns)
	sc.mu.Unlock()

	wsFilter := strings.TrimSpace(q.WorkspaceID)
	rtFilter := strings.TrimSpace(q.RoutineID)
	seatFilter := strings.TrimSpace(q.SeatID)
	statusFilter := strings.TrimSpace(q.Status)
	kw := strings.ToLower(strings.TrimSpace(q.Query))
	cutoff := parseRoutineRunCutoff(q.Range, time.Now().UTC())

	filtered := make([]RoutineRunRecord, 0, len(snapshot))
	// Iterate newest-first.
	for i := len(snapshot) - 1; i >= 0; i-- {
		rec := snapshot[i]
		if readerZone == zone.Open && rec.Zone != zone.Open {
			continue
		}
		if wsFilter != "" && rec.WorkspaceID != wsFilter {
			continue
		}
		if rtFilter != "" && rec.RoutineID != rtFilter {
			continue
		}
		if seatFilter != "" && rec.SeatID != seatFilter {
			continue
		}
		if !routineRunMatchesStatus(rec.Status, statusFilter) {
			continue
		}
		if !cutoff.IsZero() {
			if ts, err := time.Parse(time.RFC3339, rec.StartedAt); err == nil && ts.Before(cutoff) {
				continue
			}
		}
		if !routineRunMatchesQuery(rec, kw) {
			continue
		}
		filtered = append(filtered, rec)
	}

	total := len(filtered)
	limit := q.Limit
	if limit <= 0 {
		limit = defaultRoutineRunLimit
	}
	if limit > maxRoutineRunLimit {
		limit = maxRoutineRunLimit
	}
	offset := 0
	if cur := strings.TrimSpace(q.Cursor); cur != "" {
		if n, err := strconv.Atoi(cur); err == nil && n > 0 {
			offset = n
		}
	}
	if offset > total {
		offset = total
	}
	end := min(offset+limit, total)
	page := RoutineRunPage{
		Runs:  filtered[offset:end],
		Total: total,
	}
	if end < total {
		page.NextCursor = strconv.Itoa(end)
	}
	return page
}

// GetRoutineRun returns a single RoutineRunRecord by run_id respecting readerZone boundaries.
func (sc *Scheduler) GetRoutineRun(readerZone zone.Zone, runID string) (RoutineRunRecord, bool) {
	clean := strings.TrimSpace(runID)
	if clean == "" {
		return RoutineRunRecord{}, false
	}
	sc.mu.Lock()
	defer sc.mu.Unlock()
	for i := len(sc.routineRuns) - 1; i >= 0; i-- {
		rec := sc.routineRuns[i]
		if rec.RunID != clean {
			continue
		}
		if readerZone == zone.Open && rec.Zone != zone.Open {
			return RoutineRunRecord{}, false
		}
		return rec, true
	}
	return RoutineRunRecord{}, false
}

// ListRoutineRuns returns zone-filtered, searchable routine execution history.
func (s *Service) ListRoutineRuns(readerZone zone.Zone, q RoutineRunQuery) RoutineRunPage {
	return s.Scheduler().ListRoutineRuns(readerZone, q)
}

// GetRoutineRun returns a single RoutineRunRecord by run_id.
func (s *Service) GetRoutineRun(readerZone zone.Zone, runID string) (RoutineRunRecord, bool) {
	return s.Scheduler().GetRoutineRun(readerZone, runID)
}
