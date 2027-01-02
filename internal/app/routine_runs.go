package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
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

// RoutineRunActivity represents a single public-safe chronological stage, tool,
// or artifact event recorded during a routine execution.
type RoutineRunActivity struct {
	ID     string `json:"id,omitempty"`
	At     string `json:"at,omitempty"`
	Kind   string `json:"kind"`             // "stage" | "tool" | "artifact" | "status"
	Label  string `json:"label"`
	Detail string `json:"detail,omitempty"`
	Status string `json:"status,omitempty"` // "running" | "ok" | "error"
}

// RoutineRunRecord persists a single autonomous CompanionRoutine execution with
// its unique RRUN ID, timing, outcome, cost, and published /hub artifacts.
type RoutineRunRecord struct {
	Diagnostic     *RoutineDiagnostic      `json:"diagnostic,omitempty"`
	SessionID      string                  `json:"session_id,omitempty"`
	InquiryID      string                  `json:"inquiry_id,omitempty"`
	Attempt        work.Attempt            `json:"attempt,omitempty"`
	PreviousRunID  string                  `json:"previous_run_id,omitempty"`
	Reason         string                  `json:"reason,omitempty"`
	Delegate       string                  `json:"delegate,omitempty"`
	Model          string                  `json:"model,omitempty"`
	RunID          string                  `json:"run_id"`
	RoutineID      string                  `json:"routine_id"`
	RoutineTitle   string                  `json:"routine_title"`
	SeatID         string                  `json:"seat_id"`
	WorkspaceID    string                  `json:"workspace_id,omitempty"`
	Zone           zone.Zone               `json:"zone"`
	Trigger        RoutineRunTrigger       `json:"trigger"`
	StartedAt      string                  `json:"started_at"`
	FinishedAt     string                  `json:"finished_at,omitempty"`
	DurationMS     int64                   `json:"duration_ms,omitempty"`
	Status         RoutineStatus           `json:"status"`
	Summary        string                  `json:"summary,omitempty"`
	Error          string                  `json:"error,omitempty"`
	TokensUsed     int                     `json:"tokens_used,omitempty"`
	CostUSD        float64                 `json:"cost_usd,omitempty"`
	Artifacts      []RoutineRunArtifactRef `json:"artifacts,omitempty"`
	RequestSummary string                  `json:"request_summary,omitempty"`
	RequestPrompt  string                  `json:"request_prompt,omitempty"`
	Stage          string                  `json:"stage,omitempty"`
	Activities     []RoutineRunActivity    `json:"activities,omitempty"`
	LatestOutput   string                  `json:"latest_output,omitempty"`
	FinalAnswer    string                  `json:"final_answer,omitempty"`
	NextAction     string                  `json:"next_action,omitempty"`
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
	retryCount int
	// Bound by the scheduler only for the default seat executor.
	artifactTarget string
	captureOnce    sync.Once
	captureSeat    func(inquiryID, sessionID, delegate, model string)

	RoutineID   string
	RunID       string
	WorkspaceID string

	mu           sync.Mutex
	artifacts    []RoutineRunArtifactRef
	stage        string
	activities   []RoutineRunActivity
	outputBuf    strings.Builder
	lineRem      string
	lastPushAt   time.Time
	onLiveUpdate func()
}

var (
	routineThoughtTagRe = regexp.MustCompile(`(?is)<(thought|thinking|reasoning)\b[^>]*>.*?</\s*(thought|thinking|reasoning)\s*>`)
	routineJWTRe        = regexp.MustCompile(`eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+`)
	routineAuthCodeRe   = regexp.MustCompile(`(?i)\b(user_code|device_code|verification_code|otp|auth_code)\s*[:=]\s*[A-Za-z0-9_-]{4,}`)
)

func sanitizeRoutinePublicText(raw string, secrets ...string) string {
	s := routineThoughtTagRe.ReplaceAllString(raw, "")
	s = zone.RedactSecrets(s, secrets...)
	s = routineJWTRe.ReplaceAllString(s, "[REDACTED]")
	s = routineAuthCodeRe.ReplaceAllString(s, "$1=[REDACTED]")
	// Drop any [thinking] lines so private model reasoning never leaks.
	if strings.Contains(s, "[thinking]") {
		lines := strings.Split(s, "\n")
		kept := make([]string, 0, len(lines))
		for _, ln := range lines {
			if strings.HasPrefix(strings.TrimSpace(ln), "[thinking]") {
				continue
			}
			kept = append(kept, ln)
		}
		s = strings.Join(kept, "\n")
	}
	return strings.TrimSpace(s)
}

func summarizeRoutineRequest(prompt string, secrets ...string) (summary, full string) {
	full = sanitizeRoutinePublicText(prompt, secrets...)
	if full == "" {
		return "", ""
	}
	firstLine := full
	if idx := strings.IndexByte(firstLine, '\n'); idx > 0 {
		firstLine = strings.TrimSpace(firstLine[:idx])
	}
	summary = trimUTF8Head(firstLine, 180)
	full = trimUTF8Head(full, 8000)
	return summary, full
}

func (rc *routineRunContext) recordActivity(kind, label, detail, status string) {
	label = sanitizeRoutinePublicText(label)
	detail = sanitizeRoutinePublicText(detail)
	if label == "" && detail == "" {
		return
	}
	if status == "" {
		status = "ok"
	}
	rc.mu.Lock()
	if kind == "tool" && status == "running" {
		rc.stage = "tool"
	} else if kind == "artifact" {
		rc.stage = "publishing"
	}
	if len(rc.activities) < 80 {
		rc.activities = append(rc.activities, RoutineRunActivity{
			ID:     fmt.Sprintf("act-%d", len(rc.activities)+1),
			At:     time.Now().UTC().Format(time.RFC3339),
			Kind:   kind,
			Label:  trimUTF8Head(label, 120),
			Detail: trimUTF8Head(detail, 240),
			Status: status,
		})
	}
	cb := rc.onLiveUpdate
	rc.lastPushAt = time.Now()
	rc.mu.Unlock()
	if cb != nil {
		cb()
	}
}

func (rc *routineRunContext) appendOutput(chunk string, secrets ...string) {
	if chunk == "" {
		return
	}
	rc.mu.Lock()
	rc.lineRem += chunk
	immediate := false
	for {
		nl := strings.IndexByte(rc.lineRem, '\n')
		if nl < 0 {
			break
		}
		rawLine := rc.lineRem[:nl]
		rc.lineRem = rc.lineRem[nl+1:]
		trimmed := strings.TrimSpace(rawLine)
		if trimmed == "" || strings.HasPrefix(trimmed, "[thinking]") {
			continue
		}
		clean := sanitizeRoutinePublicText(rawLine, secrets...)
		if clean == "" {
			continue
		}
		switch {
		case strings.HasPrefix(clean, "[tool:fail] "):
			lbl := strings.TrimSpace(strings.TrimPrefix(clean, "[tool:fail] "))
			if len(rc.activities) < 80 {
				rc.activities = append(rc.activities, RoutineRunActivity{
					ID: fmt.Sprintf("act-%d", len(rc.activities)+1), At: time.Now().UTC().Format(time.RFC3339),
					Kind: "tool", Label: trimUTF8Head(lbl, 120), Status: "error",
				})
			}
			immediate = true
		case strings.HasPrefix(clean, "[tool] "):
			lbl := strings.TrimSpace(strings.TrimPrefix(clean, "[tool] "))
			rc.stage = "tool"
			if len(rc.activities) < 80 {
				rc.activities = append(rc.activities, RoutineRunActivity{
					ID: fmt.Sprintf("act-%d", len(rc.activities)+1), At: time.Now().UTC().Format(time.RFC3339),
					Kind: "tool", Label: trimUTF8Head(lbl, 120), Status: "ok",
				})
			}
			immediate = true
		case strings.HasPrefix(clean, "[cmd] "):
			lbl := strings.TrimSpace(strings.TrimPrefix(clean, "[cmd] "))
			rc.stage = "tool"
			if len(rc.activities) < 80 {
				rc.activities = append(rc.activities, RoutineRunActivity{
					ID: fmt.Sprintf("act-%d", len(rc.activities)+1), At: time.Now().UTC().Format(time.RFC3339),
					Kind: "tool", Label: trimUTF8Head(lbl, 120), Status: "ok",
				})
			}
			immediate = true
		default:
			if rc.stage == "" || rc.stage == "queued" {
				rc.stage = "running"
			}
			if rc.outputBuf.Len() == 0 {
				immediate = true
			}
			if rc.outputBuf.Len() > 0 {
				rc.outputBuf.WriteByte('\n')
			}
			rc.outputBuf.WriteString(clean)
			if rc.outputBuf.Len() > 16000 {
				s := rc.outputBuf.String()
				rc.outputBuf.Reset()
				rc.outputBuf.WriteString(s[len(s)-12000:])
			}
		}
	}
	shouldPush := immediate || time.Since(rc.lastPushAt) >= 250*time.Millisecond
	var cb func()
	if shouldPush && rc.onLiveUpdate != nil {
		rc.lastPushAt = time.Now()
		cb = rc.onLiveUpdate
	}
	rc.mu.Unlock()
	if cb != nil {
		cb()
	}
}

func (rc *routineRunContext) snapshotLive() (stage string, activities []RoutineRunActivity, latestOutput string) {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	stage = rc.stage
	if len(rc.activities) > 0 {
		activities = slices.Clone(rc.activities)
	}
	latestOutput = rc.outputBuf.String()
	if rem := sanitizeRoutinePublicText(rc.lineRem); rem != "" && !strings.HasPrefix(rem, "[tool") && !strings.HasPrefix(rem, "[cmd]") {
		if latestOutput != "" {
			latestOutput += "\n" + rem
		} else {
			latestOutput = rem
		}
	}
	return stage, activities, trimUTF8Head(strings.TrimSpace(latestOutput), 12000)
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

// ListRoutineRuns returns zone-filtered, searchable, cursor-paginated routine execution history.
func (sc *Scheduler) ListRoutineRuns(readerZone zone.Zone, q RoutineRunQuery) RoutineRunPage {
	sc.mu.Lock()
	snapshot := slices.Clone(sc.routineRuns)
	sc.mu.Unlock()

	wsFilter := strings.TrimSpace(q.WorkspaceID)
	filter := work.Query{RoutineID: strings.TrimSpace(q.RoutineID), SeatID: strings.TrimSpace(q.SeatID), Status: q.Status, Search: q.Query, Since: parseRoutineRunCutoff(q.Range, time.Now().UTC())}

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
		if !filter.Matches(rec.workRun(), rec.InquiryID) {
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
