package app

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/dossier"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/telemetry"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

var (
	ErrManagerInterrupted   = errors.New("execution interrupted by manager mid-flight steering")
	ErrSteeringRunEnded     = errors.New("the selected case run is no longer active")
	ErrCaseFinalized        = errors.New("cannot steer or interrupt an already verified or closed case")
	ErrInterruptUnconfirmed = errors.New("active run owner did not confirm interruption before timeout")
)

var nonSessionChars = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// ActiveRunInfo describes a live in-flight Delegate subprocess currently executing inside NERV,
// including a bounded UTF-8 tail of its live normalized output so managers can read progress before steering.
type ActiveRunInfo struct {
	QuotaAtStart    *telemetry.QuotaWindow `json:"last_known_quota_at_start,omitempty"`
	QuotaObservedAt string                 `json:"quota_observed_at,omitempty"`
	WorkspaceID     string                 `json:"workspace_id,omitempty"`
	RequestID       string                 `json:"request_id,omitempty"`
	WaitingForPeers bool                   `json:"waiting_for_peers,omitempty"`
	RunID           string                 `json:"run_id"`
	CaseID          string                 `json:"case_id"`
	TaskID          string                 `json:"task_id,omitempty"`
	SeatID          string                 `json:"seat_id"`
	SessionID       string                 `json:"session_id,omitempty"`
	Delegate        string                 `json:"delegate"`
	Zone            zone.Zone              `json:"zone"`
	Mode            string                 `json:"mode"` // "investigate" | "execute" | "consult_extract"
	StartedAt       string                 `json:"started_at"`
	UpdatedAt       string                 `json:"updated_at,omitempty"`
	RequestSummary  string                 `json:"request_summary,omitempty"`
	Question        string                 `json:"question,omitempty"`
	RequestPrompt   string                 `json:"request_prompt,omitempty"`
	OutputHeadline  string                 `json:"output_headline,omitempty"`
	LatestOutput    string                 `json:"latest_output,omitempty"`
	Compacting      bool                   `json:"compacting,omitempty"`
	CompactionNote  string                 `json:"compaction_note,omitempty"`
	TokensUsed      int                    `json:"tokens_used,omitempty"`
	CacheUsage      *port.CacheUsage       `json:"cache_usage,omitempty"`
}

const (
	maxAgentOutputExcerptBytes   = 3072
	maxLiveRunOutputBytes        = 64 * 1024
	maxAgentOutputHeadlineRunes  = 160
	maxRecentCaseOutputs         = 10
	maxStoredCaseOutputsOnDisk   = 32
	compactCaseOutputThreshold   = 48 * 1024
	maxCaseOutputTailReadBytes   = 128 * 1024
	activeRunPersistInterval     = 100 * time.Millisecond
	delegateInterruptCallTimeout = 5 * time.Second
)

// CaseAgentOutputEntry records bounded recent output (and the request sent to the agent) from an investigation,
// execution, or verification turn on a Case so operators can inspect both request and output before steering.
type CaseAgentOutputEntry struct {
	RuntimeError    string                 `json:"runtime_error,omitempty"`
	UsageStatus     string                 `json:"usage_status,omitempty"`
	QuotaAtStart    *telemetry.QuotaWindow `json:"last_known_quota_at_start,omitempty"`
	QuotaObservedAt string                 `json:"quota_observed_at,omitempty"`
	Report          string                 `json:"report,omitempty"`
	fullReport      string
	OutputID        string           `json:"output_id"`
	RunID           string           `json:"run_id,omitempty"`
	CaseID          string           `json:"case_id"`
	TaskID          string           `json:"task_id,omitempty"`
	SeatID          string           `json:"seat_id"`
	SessionID       string           `json:"session_id,omitempty"`
	Delegate        string           `json:"delegate"`
	Zone            zone.Zone        `json:"zone"`
	Mode            string           `json:"mode"`   // "investigate" | "execute" | "consult_extract" | "verify"
	Status          string           `json:"status"` // "completed" | "interrupted" | "failed"
	RequestSummary  string           `json:"request_summary,omitempty"`
	RequestPrompt   string           `json:"request_prompt,omitempty"`
	Headline        string           `json:"headline"`
	Excerpt         string           `json:"excerpt"`
	TokensUsed      int              `json:"tokens_used,omitempty"`
	CacheUsage      *port.CacheUsage `json:"cache_usage,omitempty"`
	DurationMS      int64            `json:"duration_ms,omitempty"`
	CreatedAt       string           `json:"created_at"`
}

func effectiveVisibilityZone(caseZone, itemZone zone.Zone) zone.Zone {
	return zone.EffectiveItemVisibility(caseZone, itemZone)
}

type activeRunEntry struct {
	explicitTodos bool
	userCancelled bool
	todoLines      todoLineBuffer
	info           ActiveRunInfo
	cancel         context.CancelFunc
	runFile        string
	cancelFile     string
	lastPersistAt  time.Time
	persistTimer   *time.Timer
}

type persistedActiveRun struct {
	ActiveRunInfo
	OwnerID  string `json:"owner_id"`
	OwnerPID int    `json:"owner_pid"`
}

func hasUnresolvedBlockingDecision(c *caseflow.Case) bool {
	if c == nil {
		return false
	}
	if c.State == caseflow.BlockedOnDecision {
		return true
	}
	for _, dec := range c.Decisions {
		if !dec.Resolved && dec.BlockingCase {
			return true
		}
	}
	return false
}

const (
	SteeringStatusRegistered = "registered"
	SteeringStatusDelivered  = "delivered"
	SteeringStatusApplied    = "applied"

	SteeringModeInFlight = "in_flight"
	SteeringModeNextTurn = "next_turn"

	TargetRunStateRunning   = "running"
	TargetRunStateCompleted = "completed"
	TargetRunStateUnknown   = "unknown"

	maxSteeringDirectivesPerTurn = 8
	maxFollowUpNudgeTurns        = 8
)

// CaseSteeringEntry records a pre-decision mid-flight manager intervention (nudge or interrupt+steer) on a Case.
type CaseSteeringEntry struct {
	SteerID           string             `json:"steer_id"`
	CaseID            string             `json:"case_id"`
	RunID             string             `json:"run_id,omitempty"`
	SeatID            string             `json:"seat_id,omitempty"`
	SessionID         string             `json:"session_id,omitempty"`
	Zone              zone.Zone          `json:"zone"`
	Action            string             `json:"action"` // "nudge" | "interrupt" | "interrupt_and_steer"
	Directive         string             `json:"directive,omitempty"`
	AgentAck          string             `json:"agent_ack,omitempty"`
	AckSource         string             `json:"ack_source,omitempty"` // "delegate_consult" | "queued_directive" | "in_flight_steer" | "interrupt_halt" | "already_completed"
	PinnedToDossier   bool               `json:"pinned_to_dossier,omitempty"`
	InterruptedRunIDs []string           `json:"interrupted_run_ids,omitempty"`
	PreviousState     caseflow.HillState `json:"previous_state"`
	ResultingState    caseflow.HillState `json:"resulting_state"`
	CreatedAt         string             `json:"created_at"`
	TargetRunState    string             `json:"target_run_state,omitempty"` // "running" | "completed" | "unknown"
	DeliveryStatus    string             `json:"delivery_status,omitempty"`  // "registered" | "delivered" | "applied"
	DeliveryMode      string             `json:"delivery_mode,omitempty"`    // "in_flight" | "next_turn"
	DeliveredRunID    string             `json:"delivered_run_id,omitempty"`
	DeliveredAt       string             `json:"delivered_at,omitempty"`
	AppliedRunID      string             `json:"applied_run_id,omitempty"`
	AppliedAt         string             `json:"applied_at,omitempty"`
}

// SteerCaseRequest specifies how a manager intervenes on an in-progress Case before a Decision card is reached.
type SteerCaseRequest struct {
	queueOnly        bool
	RequireActiveRun bool   `json:"-"` // The operator selected a live run in the dock.
	CaseID           string `json:"case_id"`
	RunID            string `json:"run_id,omitempty"`
	SeatID           string `json:"seat_id,omitempty"`
	SessionID        string `json:"session_id,omitempty"`
	Action           string `json:"action"` // "nudge" | "interrupt" | "interrupt_and_steer"
	Directive        string `json:"directive,omitempty"`
	PinToDossier     bool   `json:"pin_to_dossier,omitempty"`
}

// SteerCaseResult returns the recorded steering entry, interrupted run count, and updated HillState.
type SteerCaseResult struct {
	Entry            CaseSteeringEntry  `json:"entry"`
	InterruptedCount int                `json:"interrupted_count"`
	ResultingState   caseflow.HillState `json:"resulting_state"`
	RunID            string             `json:"run_id,omitempty"`
	TargetRunState   string             `json:"target_run_state,omitempty"`
	DeliveryStatus   string             `json:"delivery_status,omitempty"`
	DeliveryMode     string             `json:"delivery_mode,omitempty"`
}

// AddRuntimeNotifyHook registers an optional listener invoked when active run registrations, live output tails,
// or completed turn excerpts change, passing the visibility zone of the affected run (`secure` or `open`).
func (s *Service) AddRuntimeNotifyHook(fn func(zone.Zone)) {
	if fn == nil {
		return
	}
	s.runtimeNotifyMu.Lock()
	s.runtimeNotifyHooks = append(s.runtimeNotifyHooks, fn)
	s.runtimeNotifyMu.Unlock()
}

func (s *Service) notifyRuntimeChange(visZone zone.Zone) {
	s.runtimeNotifyMu.Lock()
	hooks := slices.Clone(s.runtimeNotifyHooks)
	s.runtimeNotifyMu.Unlock()
	for _, fn := range hooks {
		fn(zone.Secure)
		if visZone == zone.Open {
			fn(zone.Open)
		}
	}
}

// RuntimeHistoryFingerprint identifies changes to visible outputs, steering updates and case steps.
func (s *Service) RuntimeHistoryFingerprint(ctx context.Context, readerZone zone.Zone) string {
	var openCases map[string]bool
	if readerZone == zone.Open {
		openCases = s.openZoneCaseIDSet(ctx)
	}
	var b strings.Builder
	if s.stateRoot == "" {
		s.inquiryMu.Lock()
		keys := make([]string, 0, len(s.memCaseOutputs))
		for k := range s.memCaseOutputs {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			if readerZone == zone.Open {
				caseID, ok := strings.CutPrefix(k, "open/")
				if !ok || !openCases[caseID] {
					continue
				}
			}
			list := s.memCaseOutputs[k]
			lastID := ""
			if len(list) > 0 {
				lastID = list[len(list)-1].OutputID
			}
			fmt.Fprintf(&b, "mem:%s:%d:%s\n", k, len(list), lastID)
		}
		steerKeys := make([]string, 0, len(s.memCaseSteering))
		for k := range s.memCaseSteering {
			if readerZone == zone.Open {
				caseID, ok := strings.CutPrefix(k, "open/")
				if !ok || !openCases[caseID] {
					continue
				}
			}
			steerKeys = append(steerKeys, k)
		}
		slices.Sort(steerKeys)
		for _, k := range steerKeys {
			fmt.Fprintf(&b, "steering:%s:%d\n", k, len(s.memCaseSteering[k]))
		}
		stepKeys := make([]string, 0, len(s.memCaseSteps))
		for k := range s.memCaseSteps {
			stepKeys = append(stepKeys, k)
		}
		slices.Sort(stepKeys)
		for _, k := range stepKeys {
			if readerZone == zone.Open {
				caseID, ok := strings.CutPrefix(k, "open/")
				if !ok || !openCases[caseID] {
					continue
				}
			}
			for _, stp := range s.memCaseSteps[k] {
				fmt.Fprintf(&b, "step:%s:%s:%s:%s\n", k, stp.StepID, stp.Status, stp.Title)
			}
		}
		inqKeys := make([]string, 0, len(s.memSeatInquiries))
		for k := range s.memSeatInquiries {
			if readerZone == zone.Open && !strings.HasPrefix(k, "open/") {
				continue
			}
			inqKeys = append(inqKeys, k)
		}
		slices.Sort(inqKeys)
		for _, k := range inqKeys {
			list := s.memSeatInquiries[k]
			lastID := ""
			if len(list) > 0 {
				lastID = list[len(list)-1].InquiryID
			}
			fmt.Fprintf(&b, "inquiry:%s:%d:%s\n", k, len(list), lastID)
		}
		s.inquiryMu.Unlock()
	} else {
		zonesToScan := []zone.Zone{zone.Open}
		if readerZone == zone.Secure {
			zonesToScan = append(zonesToScan, zone.Secure)
		}
		var openStems map[string]bool
		if readerZone == zone.Open {
			openStems = make(map[string]bool, len(openCases))
			for cid := range openCases {
				openStems[sanitizeSeatFilename(cid)] = true
			}
		}
		for _, z := range zonesToScan {
			for _, tree := range []string{"case-outputs", "case-steps", "case-steering"} {
				ext := ".jsonl"
				if tree == "case-steps" {
					ext = ".json"
				}
				entries, _ := os.ReadDir(filepath.Join(s.stateRoot, tree, string(z)))
				for _, entry := range entries {
					stem, ok := strings.CutSuffix(entry.Name(), ext)
					if !ok || entry.IsDir() || (openStems != nil && !openStems[stem]) {
						continue
					}
					if info, err := entry.Info(); err == nil {
						fmt.Fprintf(&b, "%s:%s/%s:%d:%d\n", tree, z, entry.Name(), info.Size(), info.ModTime().UnixNano())
					}
				}
			}
			inqEntries, _ := os.ReadDir(filepath.Join(s.stateRoot, "seat-inquiries", string(z)))
			for _, entry := range inqEntries {
				if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".jsonl") {
					continue
				}
				if info, err := entry.Info(); err == nil {
					fmt.Fprintf(&b, "seat-inquiries:%s/%s:%d:%d\n", z, entry.Name(), info.Size(), info.ModTime().UnixNano())
				}
			}
		}
	}
	for _, name := range s.SyncingConnectors(readerZone) {
		fmt.Fprintf(&b, "syncing:%s\n", name)
	}
	return sha256Hex([]byte(b.String()))
}

func (s *Service) activeRunPaths(runID string) (dir, runFile, cancelFile string) {
	if s.stateRoot == "" || strings.TrimSpace(runID) == "" {
		return "", "", ""
	}
	dir = filepath.Join(s.stateRoot, "active-runs")
	base := sha256Hex([]byte(runID))[:24]
	return dir, filepath.Join(dir, base+".json"), filepath.Join(dir, base+".cancel")
}

func (s *Service) writePersistedActiveRun(runFile string, info ActiveRunInfo) {
	if runFile == "" {
		return
	}
	dir := filepath.Dir(runFile)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	b, err := json.Marshal(persistedActiveRun{
		ActiveRunInfo: info,
		OwnerID:       s.instanceID,
		OwnerPID:      os.Getpid(),
	})
	if err != nil {
		return
	}
	tf, err := os.CreateTemp(dir, "run-*.tmp")
	if err != nil {
		return
	}
	tmpPath := tf.Name()
	_ = tf.Chmod(0o600)
	_, wErr := tf.Write(b)
	cErr := tf.Close()
	if wErr != nil || cErr != nil {
		_ = os.Remove(tmpPath)
		return
	}
	if err := os.Rename(tmpPath, runFile); err != nil {
		_ = os.Remove(tmpPath)
	}
}

// persistActiveRunIfLive serializes on-disk active-run writes with cleanup() removal (`activeRunDiskMu` -> `activeRunsMu`),
// ensuring a delayed flush timer or concurrent output chunk can NEVER recreate `runFile` after a run finishes.
func (s *Service) persistActiveRunIfLive(runID, runFile string) {
	if runID == "" || runFile == "" {
		return
	}
	s.activeRunDiskMu.Lock()
	defer s.activeRunDiskMu.Unlock()
	s.activeRunsMu.Lock()
	cur, alive := s.activeRuns[runID]
	var snap ActiveRunInfo
	if alive {
		snap = cur.info
	}
	s.activeRunsMu.Unlock()
	if !alive {
		return
	}
	s.writePersistedActiveRun(runFile, snap)
}

func (s *Service) collectRuntimeSecretLiterals() []string {
	var out []string
	s.cfgMu.RLock()
	eps := slices.Clone(s.endpoints)
	s.cfgMu.RUnlock()
	for _, ep := range eps {
		if k := strings.TrimSpace(ep.AuthEnv); k != "" {
			if v := strings.TrimSpace(os.Getenv(k)); len(v) >= 6 {
				out = append(out, v)
			}
		}
	}
	for _, kv := range os.Environ() {
		name, val, ok := strings.Cut(kv, "=")
		if !ok || len(strings.TrimSpace(val)) < 8 {
			continue
		}
		upper := strings.ToUpper(strings.TrimSpace(name))
		if strings.HasSuffix(upper, "_TOKEN") || strings.HasSuffix(upper, "_API_KEY") ||
			strings.HasSuffix(upper, "_SECRET") || strings.HasSuffix(upper, "_PASSWORD") ||
			strings.HasSuffix(upper, "_PASSWD") || upper == "API_KEY" || upper == "SECRET_KEY" {
			out = append(out, strings.TrimSpace(val))
		}
	}
	return out
}

func (s *Service) redactObservabilityText(text string) string {
	if text == "" {
		return ""
	}
	return zone.RedactSecrets(text, s.collectRuntimeSecretLiterals()...)
}

func (s *Service) registerActiveRun(parent context.Context, info ActiveRunInfo) (context.Context, func()) {
	if info.CaseID != "" && s.store != nil {
		if c, err := s.LoadCase(parent, info.CaseID); err == nil && c != nil {
			info.WorkspaceID = c.WorkspaceID
			if info.SeatID != "" && info.Delegate != "" {
				statuses, _ := s.ListDelegateStatusesWithOpenCases(parent, info.Zone, map[string]bool{info.CaseID: c.Zone == zone.Open})
				for _, st := range statuses {
					if st.Zone == info.Zone && st.Delegate == info.Delegate && st.ActiveSeatID == info.SeatID && st.Quota.RemainingPct >= 0 {
						q := st.Quota
						info.QuotaAtStart = &q
						info.QuotaObservedAt = st.UpdatedAt
						break
					}
				}
			}
		}
	}
	if info.StartedAt == "" {
		info.StartedAt = time.Now().UTC().Format(time.RFC3339)
	}
	info.RequestPrompt = trimUTF8Head(strings.TrimSpace(s.redactObservabilityText(info.RequestPrompt)), maxAgentOutputExcerptBytes)
	info.RequestSummary = extractFirstMeaningfulLine(s.redactObservabilityText(info.RequestSummary), maxAgentOutputHeadlineRunes)
	if info.RequestSummary == "" && info.RequestPrompt != "" {
		info.RequestSummary = extractFirstMeaningfulLine(info.RequestPrompt, maxAgentOutputHeadlineRunes)
	}
	_, runFile, cancelFile := s.activeRunPaths(info.RunID)
	if cancelFile != "" {
		_ = os.Remove(cancelFile)
	}
	runCtx, cancel := context.WithCancel(parent)
	runCtx = port.WithLiveUsage(runCtx, func(tokensUsed int, cache *port.CacheUsage) {
		s.UpdateActiveRunUsage(info.RunID, tokensUsed, cache)
	})
	s.activeRunsMu.Lock()
	s.activeRuns[info.RunID] = activeRunEntry{
		info:       info,
		cancel:     cancel,
		runFile:    runFile,
		cancelFile: cancelFile,
	}
	s.activeRunsMu.Unlock()
	s.persistActiveRunIfLive(info.RunID, runFile)
	s.notifyRuntimeChange(info.Zone)

	doneCh := make(chan struct{})
	if cancelFile != "" {
		go func(cPath, runID, delName, caseID, mode string) {
			ticker := time.NewTicker(25 * time.Millisecond)
			defer ticker.Stop()
			for {
				select {
				case <-doneCh:
					return
				case <-ticker.C:
					if _, statErr := os.Stat(cPath); statErr == nil {
						s.markRunUserCancelled(runID)
						cancel()
						if len(s.delegates) > 0 && delName != "" && delName != "coordinator" {
							if del, ok := s.delegates[delName]; ok && del != nil {
								intCtx, intCancel := context.WithTimeout(context.Background(), delegateInterruptCallTimeout)
								_ = del.Interrupt(intCtx, runID)
								intCancel()
							}
						}
						if mode == "pipeline" && caseID != "" {
							var siblings []activeRunEntry
							s.activeRunsMu.Lock()
							for _, sib := range s.activeRuns {
								if sib.info.CaseID == caseID && sib.info.RunID != runID {
									siblings = append(siblings, sib)
								}
							}
							s.activeRunsMu.Unlock()
							for _, sib := range siblings {
								sib.cancel()
								if len(s.delegates) > 0 && sib.info.Delegate != "" && sib.info.Delegate != "coordinator" {
									if del, ok := s.delegates[sib.info.Delegate]; ok && del != nil {
										intCtx, intCancel := context.WithTimeout(context.Background(), delegateInterruptCallTimeout)
										_ = del.Interrupt(intCtx, sib.info.RunID)
										intCancel()
									}
								}
							}
						}
						return
					}
				}
			}
		}(cancelFile, info.RunID, info.Delegate, info.CaseID, info.Mode)
	}

	var once sync.Once
	cleanup := func() {
		once.Do(func() {
			close(doneCh)
			cancel()
			s.activeRunDiskMu.Lock()
			s.activeRunsMu.Lock()
			if cur, exists := s.activeRuns[info.RunID]; exists && cur.persistTimer != nil {
				cur.persistTimer.Stop()
			}
			delete(s.activeRuns, info.RunID)
			s.activeRunsMu.Unlock()
			if runFile != "" {
				_ = os.Remove(runFile)
			}
			if cancelFile != "" {
				_ = os.Remove(cancelFile)
			}
			s.activeRunDiskMu.Unlock()
			s.notifyRuntimeChange(info.Zone)
		})
	}
	return runCtx, cleanup
}

func (s *Service) markRunUserCancelled(runID string) {
	if strings.TrimSpace(runID) == "" {
		return
	}
	s.activeRunsMu.Lock()
	if ent, ok := s.activeRuns[runID]; ok {
		ent.userCancelled = true
		s.activeRuns[runID] = ent
	}
	s.activeRunsMu.Unlock()
}

func (s *Service) isRunUserCancelled(runID string) bool {
	if strings.TrimSpace(runID) == "" {
		return false
	}
	s.activeRunsMu.Lock()
	ent, ok := s.activeRuns[runID]
	s.activeRunsMu.Unlock()
	return ok && ent.userCancelled
}

func (s *Service) readCrossProcessActiveRuns() []persistedActiveRun {
	if s.stateRoot == "" {
		return nil
	}
	dir := filepath.Join(s.stateRoot, "active-runs")
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []persistedActiveRun
	for _, de := range ents {
		if de.IsDir() || !strings.HasSuffix(de.Name(), ".json") {
			continue
		}
		full := filepath.Join(dir, de.Name())
		raw, rErr := os.ReadFile(full)
		if rErr != nil {
			continue
		}
		var rec persistedActiveRun
		if json.Unmarshal(raw, &rec) != nil || rec.RunID == "" {
			continue
		}
		if rec.OwnerPID > 0 && !isProcessAlive(rec.OwnerPID) {
			_ = os.Remove(full)
			_ = os.Remove(strings.TrimSuffix(full, ".json") + ".cancel")
			continue
		}
		out = append(out, rec)
	}
	return out
}

// ListActiveRuns returns live in-flight runs (both in-process and cross-process) visible to readerZone,
// enforcing parent-Case zone visibility so secure Case IDs or run IDs never leak to open viewers.
func (s *Service) ListActiveRuns(readerZone zone.Zone) []ActiveRunInfo {
	return s.ListActiveRunsWithOpenCases(readerZone, nil)
}

// ListActiveRunsWithOpenCases returns live in-flight runs visible to readerZone, reusing a precomputed
// `openCases` set when non-nil so BFF queries never re-read every Case ledger repeatedly.
func (s *Service) ListActiveRunsWithOpenCases(readerZone zone.Zone, openCases map[string]bool) []ActiveRunInfo {
	byID := make(map[string]ActiveRunInfo)
	s.activeRunsMu.Lock()
	for id, ent := range s.activeRuns {
		byID[id] = ent.info
	}
	s.activeRunsMu.Unlock()

	for _, rec := range s.readCrossProcessActiveRuns() {
		if _, exists := byID[rec.RunID]; !exists {
			byID[rec.RunID] = rec.ActiveRunInfo
		}
	}

	if readerZone == zone.Open && openCases == nil {
		openCases = s.openZoneCaseIDSet(context.Background())
	}

	hasConcreteByCase := make(map[string]bool)
	for _, info := range byID {
		if info.Mode != "pipeline" {
			hasConcreteByCase[info.CaseID] = true
		}
	}

	out := make([]ActiveRunInfo, 0, len(byID))
	for _, info := range byID {
		if info.Mode == "pipeline" && hasConcreteByCase[info.CaseID] {
			continue
		}
		if readerZone == zone.Open {
			if info.Zone != zone.Open || !openCases[info.CaseID] {
				continue
			}
		}
		out = append(out, info)
	}
	slices.SortFunc(out, func(a, b ActiveRunInfo) int {
		if a.CaseID != b.CaseID {
			return strings.Compare(a.CaseID, b.CaseID)
		}
		return strings.Compare(a.RunID, b.RunID)
	})
	return out
}

type todoLineBuffer struct {
	pending []byte
	skip    bool
}

// Text deltas have no semantic boundary. Only a newline or a complete native
// JSON event commits a record. Drop oversized lines through their delimiter.
func (b *todoLineBuffer) feed(chunk string) []string {
	// A harness can publish a native plan between two assistant text deltas.
	if record := strings.TrimSpace(chunk); strings.HasPrefix(record, "{") && json.Valid([]byte(record)) {
		return []string{record}
	}
	var records []string
	for chunk != "" {
		part, rest, complete := strings.Cut(chunk, "\n")
		if len(part)+len(b.pending) > 1024*1024 {
			b.skip = true
			b.pending = nil
		}
		if !b.skip {
			b.pending = append(b.pending, part...)
			if !complete && strings.HasSuffix(strings.TrimSpace(part), "}") {
				complete = json.Valid(b.pending)
			}
			if complete {
				records = append(records, string(b.pending))
				b.pending = nil
			}
		}
		if complete {
			b.skip = false
		}
		chunk = rest
	}
	return records
}

// applyCompactionChunkState updates ActiveRunInfo.Compacting and CompactionNote from normalized
// `[compaction:start]` / `[compaction:done]` stream lines and clears Compacting once normal output resumes.
// It returns true if at least one `[compaction:done]` line was observed in chunk.
func applyCompactionChunkState(info *ActiveRunInfo, chunk string) bool {
	compactionDone := false
	for _, rawLine := range strings.Split(chunk, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		switch {
		case strings.HasPrefix(line, "[compaction:start]"):
			info.Compacting = true
			info.CompactionNote = strings.TrimSpace(strings.TrimPrefix(line, "[compaction:start]"))
		case strings.HasPrefix(line, "[compaction:done]"):
			info.Compacting = false
			info.CompactionNote = strings.TrimSpace(strings.TrimPrefix(line, "[compaction:done]"))
			compactionDone = true
		default:
			if info.Compacting {
				info.Compacting = false
			}
		}
	}
	return compactionDone
}

// mergeCompactionProgressOutput replaces the trailing `[compaction:start]` line in-place when
// periodic compaction progress updates arrive (e.g. Magi 2s `tool.progress`), preventing log spam.
func mergeCompactionProgressOutput(existing, chunk string) string {
	trimmed := strings.TrimSpace(chunk)
	if !strings.HasPrefix(trimmed, "[compaction:start]") || strings.Contains(trimmed, "\n") {
		return existing + chunk
	}
	withoutTrailingNL := strings.TrimRight(existing, "\r\n")
	if withoutTrailingNL == "" {
		return existing + chunk
	}
	lastNL := strings.LastIndex(withoutTrailingNL, "\n")
	lastLine := strings.TrimSpace(withoutTrailingNL[lastNL+1:])
	if !strings.HasPrefix(lastLine, "[compaction:start]") {
		return existing + chunk
	}
	trailing := "\n"
	if !strings.HasSuffix(chunk, "\n") {
		trailing = ""
	}
	if lastNL < 0 {
		return trimmed + trailing
	}
	return withoutTrailingNL[:lastNL+1] + trimmed + trailing
}

// UpdateActiveRunOutput appends a normalized live output chunk onto a running Delegate's tail buffer,
// scrubbing secrets across chunk boundaries and coalescing on-disk `active-runs` writes to avoid per-line I/O amplification.
func (s *Service) UpdateActiveRunOutput(runID, chunk string) {
	if strings.TrimSpace(runID) == "" || chunk == "" {
		return
	}
	secrets := s.collectRuntimeSecretLiterals()
	var records []string
	var updatedInfo ActiveRunInfo
	var runFile string
	writeNow := false
	compactionDone := false
	now := time.Now()

	s.activeRunsMu.Lock()
	ent, ok := s.activeRuns[runID]
	if ok {
		if ent.info.CaseID != "" && ent.info.Mode != "peer" {
			records = ent.todoLines.feed(chunk)
		}
		compactionDone = applyCompactionChunkState(&ent.info, chunk)
		combined := zone.RedactSecrets(mergeCompactionProgressOutput(ent.info.LatestOutput, chunk), secrets...)
		ent.info.LatestOutput = trimUTF8TailOnLineBoundary(combined, maxLiveRunOutputBytes)
		if hl := extractLastNonEmptyLine(ent.info.LatestOutput, maxAgentOutputHeadlineRunes); hl != "" {
			ent.info.OutputHeadline = hl
		}
		ent.info.UpdatedAt = now.UTC().Format(time.RFC3339)
		updatedInfo = ent.info
		runFile = ent.runFile
		if runFile != "" {
			if since := now.Sub(ent.lastPersistAt); since >= activeRunPersistInterval {
				ent.lastPersistAt = now
				if ent.persistTimer != nil {
					ent.persistTimer.Stop()
					ent.persistTimer = nil
				}
				writeNow = true
			} else if ent.persistTimer == nil {
				wait := activeRunPersistInterval - since
				ent.persistTimer = time.AfterFunc(wait, func() {
					var deferredFile string
					s.activeRunsMu.Lock()
					if cur, still := s.activeRuns[runID]; still {
						cur.lastPersistAt = time.Now()
						cur.persistTimer = nil
						s.activeRuns[runID] = cur
						deferredFile = cur.runFile
					}
					s.activeRunsMu.Unlock()
					if deferredFile != "" {
						s.persistActiveRunIfLive(runID, deferredFile)
					}
				})
			}
		}
		s.activeRuns[runID] = ent
	}
	s.activeRunsMu.Unlock()
	if ok && writeNow && runFile != "" {
		s.persistActiveRunIfLive(runID, runFile)
	}
	if ok && compactionDone {
		s.InvalidateSeatInstructionsMarker(updatedInfo.Zone, updatedInfo.SeatID, updatedInfo.Delegate, updatedInfo.SessionID)
	}
	for _, record := range records {
		s.maybeExtractAndSaveCaseSteps(runID, updatedInfo.CaseID, updatedInfo.Zone, updatedInfo.TaskID, updatedInfo.SeatID, updatedInfo.SessionID, zone.RedactSecrets(record, secrets...))
	}
	if ok {
		s.notifyRuntimeChange(updatedInfo.Zone)
	}
}

// UpdateActiveRunUsage records live cumulative token and cache usage for an in-flight run so
// `/api/usage` and live monitors reflect token burn in real time while a task is still running.
func (s *Service) UpdateActiveRunUsage(runID string, tokensUsed int, cache *port.CacheUsage) {
	if strings.TrimSpace(runID) == "" || (tokensUsed <= 0 && cache == nil) {
		return
	}
	var updatedZone zone.Zone
	var runFile string
	var compactedInfo ActiveRunInfo
	compactionDone := false
	changed := false
	writeNow := false
	now := time.Now()

	s.activeRunsMu.Lock()
	ent, ok := s.activeRuns[runID]
	if ok {
		if tokensUsed > ent.info.TokensUsed {
			ent.info.TokensUsed = tokensUsed
			changed = true
		}
		if cache != nil {
			c := *cache
			prev := ent.info.CacheUsage
			if prev == nil ||
				c.InputTokens > prev.InputTokens ||
				c.ReadTokens > prev.ReadTokens ||
				c.OutputTokens > prev.OutputTokens ||
				(c.LastInputTokens > 0 && c.LastInputTokens != prev.LastInputTokens) {
				if ent.info.Delegate == "agy" && prev != nil && prev.LastInputTokens >= 8000 && c.LastInputTokens > 0 && float64(c.LastInputTokens) <= float64(prev.LastInputTokens)*0.60 {
					pct := int(float64(prev.LastInputTokens-c.LastInputTokens)*100.0/float64(prev.LastInputTokens) + 0.5)
					note := fmt.Sprintf("%dk → %dk (-%d%%) · auto", (prev.LastInputTokens+500)/1000, (c.LastInputTokens+500)/1000, pct)
					ent.info.Compacting = false
					ent.info.CompactionNote = note
					line := "[compaction:done] " + note + "\n"
					ent.info.LatestOutput = trimUTF8TailOnLineBoundary(ent.info.LatestOutput+line, maxLiveRunOutputBytes)
					compactionDone = true
					compactedInfo = ent.info
				}
				ent.info.CacheUsage = &c
				changed = true
			}
		}
		if changed {
			ent.info.UpdatedAt = now.UTC().Format(time.RFC3339)
			updatedZone = ent.info.Zone
			runFile = ent.runFile
			if runFile != "" {
				if since := now.Sub(ent.lastPersistAt); since >= activeRunPersistInterval {
					ent.lastPersistAt = now
					if ent.persistTimer != nil {
						ent.persistTimer.Stop()
						ent.persistTimer = nil
					}
					writeNow = true
				} else if ent.persistTimer == nil {
					wait := activeRunPersistInterval - since
					ent.persistTimer = time.AfterFunc(wait, func() {
						var deferredFile string
						s.activeRunsMu.Lock()
						if cur, still := s.activeRuns[runID]; still {
							cur.lastPersistAt = time.Now()
							cur.persistTimer = nil
							s.activeRuns[runID] = cur
							deferredFile = cur.runFile
						}
						s.activeRunsMu.Unlock()
						if deferredFile != "" {
							s.persistActiveRunIfLive(runID, deferredFile)
						}
					})
				}
			}
			s.activeRuns[runID] = ent
		}
	}
	s.activeRunsMu.Unlock()
	if changed && writeNow && runFile != "" {
		s.persistActiveRunIfLive(runID, runFile)
	}
	if compactionDone {
		s.InvalidateSeatInstructionsMarker(compactedInfo.Zone, compactedInfo.SeatID, compactedInfo.Delegate, compactedInfo.SessionID)
	}
	if changed {
		s.notifyRuntimeChange(updatedZone)
	}
}

// ActiveRunOutputSnapshot returns the current live output tail captured for runID before cleanup.
func (s *Service) ActiveRunOutputSnapshot(runID string) string {
	if strings.TrimSpace(runID) == "" {
		return ""
	}
	s.activeRunsMu.Lock()
	defer s.activeRunsMu.Unlock()
	if ent, ok := s.activeRuns[runID]; ok {
		return ent.info.LatestOutput
	}
	return ""
}

func trimUTF8TailOnLineBoundary(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := len(s) - maxBytes
	for cut < len(s) && !utf8.RuneStart(s[cut]) {
		cut++
	}
	trimmed := s[cut:]
	if nl := strings.IndexByte(trimmed, '\n'); nl >= 0 && nl+1 < len(trimmed) {
		return trimmed[nl+1:]
	}
	return trimmed
}

func trimUTF8Tail(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := len(s) - maxBytes
	for cut < len(s) && !utf8.RuneStart(s[cut]) {
		cut++
	}
	trimmed := s[cut:]
	if nl := strings.IndexByte(trimmed, '\n'); nl >= 0 && nl < len(trimmed)/3 {
		trimmed = trimmed[nl+1:]
	}
	return trimmed
}

func trimUTF8Head(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	end := maxBytes
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	if end <= 0 {
		return ""
	}
	return strings.TrimSpace(s[:end]) + "\n…"
}

func extractLastNonEmptyLine(s string, maxRunes int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		t := strings.TrimSpace(lines[i])
		if t == "" {
			continue
		}
		runes := []rune(t)
		if len(runes) > maxRunes {
			return string(runes[:maxRunes]) + "…"
		}
		return t
	}
	return ""
}

func extractFirstMeaningfulLine(s string, maxRunes int) string {
	for _, raw := range strings.Split(strings.TrimSpace(s), "\n") {
		t := strings.TrimSpace(raw)
		if t == "" {
			continue
		}
		runes := []rune(t)
		if len(runes) > maxRunes {
			return string(runes[:maxRunes]) + "…"
		}
		return t
	}
	return ""
}

func defaultCaseSessionID(caseID string) string {
	clean := nonSessionChars.ReplaceAllString(strings.TrimSpace(caseID), "-")
	clean = strings.Trim(clean, "-")
	if clean == "" {
		clean = "case"
	}
	res := "case-" + clean
	if len(res) > 64 {
		res = res[:64]
	}
	return res
}

// SteerCase performs pre-decision mid-flight steering or immediate execution interruption on a Case:
//   - "nudge": records a high-priority steering directive injected into subsequent Case turns.
//   - "interrupt": immediately cancels & SIGTERM-interrupts any running Delegate subprocess on the Case and parks it in Coordinating.
//   - "interrupt_and_steer": interrupts active runs, parks the Case in Coordinating, and records/injects the new steering directive.
func (s *Service) SteerCase(ctx context.Context, req SteerCaseRequest) (SteerCaseResult, error) {
	cleanCaseID := strings.TrimSpace(req.CaseID)
	if cleanCaseID == "" {
		return SteerCaseResult{}, errors.New("case_id is required")
	}
	c, err := s.LoadCase(ctx, cleanCaseID)
	if err != nil {
		return SteerCaseResult{}, err
	}
	if err := s.checkZoneAllowedByTier(c.Zone); err != nil {
		return SteerCaseResult{}, err
	}
	if c.Aborted || c.State == caseflow.Closed || c.State == caseflow.Verified {
		return SteerCaseResult{}, fmt.Errorf("%w: %s is %s", ErrCaseFinalized, c.ID, c.State)
	}

	action := strings.ToLower(strings.TrimSpace(req.Action))
	if action == "" {
		action = "nudge"
	}
	if action != "nudge" && action != "interrupt" && action != "interrupt_and_steer" {
		return SteerCaseResult{}, fmt.Errorf("invalid steer action %q (want nudge, interrupt, or interrupt_and_steer)", req.Action)
	}

	directive := strings.TrimSpace(req.Directive)
	if (action == "nudge" || action == "interrupt_and_steer") && directive == "" {
		return SteerCaseResult{}, errors.New("steering directive message is required")
	}

	sessID, err := normalizeOptionalSessionID(req.SessionID)
	if err != nil {
		return SteerCaseResult{}, err
	}

	seatID := strings.TrimSpace(req.SeatID)
	var chosenSeat archetype.Seat
	var hasSeat bool
	if seatID != "" {
		seats, sErr := s.caseSeats(ctx, c)
		if sErr != nil {
			return SteerCaseResult{}, sErr
		}
		st, ok := seats[seatID]
		if !ok {
			return SteerCaseResult{}, fmt.Errorf("seat %q is not provisioned", seatID)
		}
		if err := s.checkZoneAllowedByTier(st.Zone); err != nil {
			return SteerCaseResult{}, err
		}
		if !zone.CanFlowDirect(c.Zone, st.Zone) {
			return SteerCaseResult{}, fmt.Errorf("%w: cannot steer %s case %q using %s seat %q",
				zone.ErrZoneWriteDownDenied, c.Zone, c.ID, st.Zone, st.SeatID)
		}
		if st.Zone == zone.Secure && c.Zone == zone.Open {
			return SteerCaseResult{}, errors.New("cannot steer open-zone case with a secure seat")
		}
		chosenSeat = st
		hasSeat = true
	}

	prevState := c.State
	nextState := c.State
	var interruptedIDs []string
	completedBeforeInterrupt := false

	if action == "interrupt" || action == "interrupt_and_steer" {
		type stopTarget struct {
			runID   string
			mode    string
			runFile string
		}
		targetsByID := make(map[string]stopTarget)

		s.activeRunsMu.Lock()
		toStopLocal := make([]activeRunEntry, 0)
		for _, ent := range s.activeRuns {
			if ent.info.CaseID == c.ID {
				toStopLocal = append(toStopLocal, ent)
				targetsByID[ent.info.RunID] = stopTarget{
					runID:   ent.info.RunID,
					mode:    ent.info.Mode,
					runFile: ent.runFile,
				}
			}
		}
		s.activeRunsMu.Unlock()

		var directInterruptErr error
		for _, ent := range toStopLocal {
			ent.cancel()
			if len(s.delegates) > 0 && ent.info.Delegate != "" && ent.info.Delegate != "coordinator" {
				if del, ok := s.delegates[ent.info.Delegate]; ok && del != nil {
					intCtx, intCancel := context.WithTimeout(ctx, delegateInterruptCallTimeout)
					iErr := del.Interrupt(intCtx, ent.info.RunID)
					intCancel()
					if iErr != nil && !strings.Contains(strings.ToLower(iErr.Error()), "not found") {
						directInterruptErr = iErr
					}
				}
			}
		}

		// Signal any cross-process / sibling-Service active runs on this Case and wait for confirmation!
		var confirmFiles []string
		var confirmLocalIDs []string
		for _, ent := range toStopLocal {
			confirmLocalIDs = append(confirmLocalIDs, ent.info.RunID)
		}
		for _, rec := range s.readCrossProcessActiveRuns() {
			if rec.CaseID != c.ID || rec.OwnerID == s.instanceID {
				continue
			}
			_, runFile, cancelFile := s.activeRunPaths(rec.RunID)
			if cancelFile == "" {
				continue
			}
			if err := os.WriteFile(cancelFile, []byte("interrupt\n"), 0o600); err != nil {
				return SteerCaseResult{}, fmt.Errorf("signal active run %s: %w", rec.RunID, err)
			}
			targetsByID[rec.RunID] = stopTarget{
				runID:   rec.RunID,
				mode:    rec.Mode,
				runFile: runFile,
			}
			if runFile != "" {
				confirmFiles = append(confirmFiles, runFile)
			}
		}

		if len(confirmLocalIDs) > 0 || len(confirmFiles) > 0 {
			deadline := time.Now().Add(5 * time.Second)
			for {
				allCleared := true
				if len(confirmLocalIDs) > 0 {
					s.activeRunsMu.Lock()
					for _, lid := range confirmLocalIDs {
						if _, still := s.activeRuns[lid]; still {
							allCleared = false
							break
						}
					}
					s.activeRunsMu.Unlock()
				}
				if allCleared {
					for _, rf := range confirmFiles {
						if _, statErr := os.Stat(rf); !errors.Is(statErr, os.ErrNotExist) {
							allCleared = false
							break
						}
					}
				}
				if allCleared {
					break
				}
				if time.Now().After(deadline) {
					if directInterruptErr != nil {
						return SteerCaseResult{}, fmt.Errorf("%w: case %s still has running work (%v)", ErrInterruptUnconfirmed, c.ID, directInterruptErr)
					}
					return SteerCaseResult{}, fmt.Errorf("%w: case %s still has running work", ErrInterruptUnconfirmed, c.ID)
				}
				select {
				case <-ctx.Done():
					return SteerCaseResult{}, ctx.Err()
				case <-time.After(20 * time.Millisecond):
				}
			}
		}

		if directInterruptErr != nil {
			return SteerCaseResult{}, fmt.Errorf("%w: %v", ErrInterruptUnconfirmed, directInterruptErr)
		}

		hasNonPipeline := false
		for _, tgt := range targetsByID {
			if tgt.mode != "pipeline" {
				hasNonPipeline = true
				break
			}
		}
		for _, tgt := range targetsByID {
			if tgt.mode == "pipeline" && hasNonPipeline {
				continue
			}
			interruptedIDs = append(interruptedIDs, tgt.runID)
		}
		slices.Sort(interruptedIDs)

		// Reload latest Case state + sequence under CAS (`AppendCaseIfSeq`):
		// - NEVER overwrite an unresolved blocking decision (`blocked_on_decision`) with `coordinating`!
		// - NEVER reopen an already finalized Case (`verified` / `closed` / aborted) that finished while waiting for stop confirmation!
		// - Only transition from allowed active non-terminal departure states!
		for casAttempt := 0; casAttempt < 5; casAttempt++ {
			latestCase, latestEvs, lErr := s.LoadCaseWithEvents(ctx, c.ID)
			if lErr != nil {
				return SteerCaseResult{}, lErr
			}
			c = latestCase
			prevState = c.State
			nextState = c.State
			var lastSeq int64
			if len(latestEvs) > 0 {
				lastSeq = latestEvs[len(latestEvs)-1].Seq
			}

			if isFinalizedCaseState(c) {
				completedBeforeInterrupt = true
				interruptedIDs = nil
				break
			}
			if !canInterruptTransitionToCoordinating(c) {
				break
			}

			nextState = caseflow.Coordinating
			reason := "manager mid-flight steering interrupt"
			if directive != "" {
				reason += ": " + directive
			}
			mvBytes, _ := json.Marshal(hillMovedPayload{
				From:        prevState,
				To:          nextState,
				Interrupted: true,
				Reason:      reason,
			})
			appErr := s.appendCaseIfSeq(ctx, c.ID, lastSeq, ledger.Event{
				Type:   ledger.HillMoved,
				CaseID: c.ID,
				Zone:   c.Zone,
				Actor:  ledger.Actor{Kind: "manager", ID: "steer"},
				Data:   mvBytes,
			})
			if appErr == nil {
				break
			}
			if errors.Is(appErr, port.ErrLedgerSeqConflict) && casAttempt < 4 {
				continue
			}
			return SteerCaseResult{}, appErr
		}
	}

	steerID := newRandomInquiryID("steer_" + c.ID)
	pinned := false
	if !completedBeforeInterrupt && req.PinToDossier && hasSeat && directive != "" && s.dossiers != nil {
		for attempt := 0; attempt < 3; attempt++ {
			dos, dErr := s.dossiers.LoadDossier(ctx, chosenSeat.SeatID, chosenSeat.Zone)
			if dErr != nil {
				return SteerCaseResult{}, dErr
			}
			if dos == nil {
				dos = dossier.New(chosenSeat.SeatID, chosenSeat.ArchetypeID, chosenSeat.Zone)
			}
			if aErr := dos.AddCorrection(dossier.Correction{
				ID:           "cor_" + steerID,
				Pinned:       true,
				SourceZone:   c.Zone,
				FromDecision: "steer:" + c.ID,
				Rule:         directive,
			}, false); aErr != nil {
				return SteerCaseResult{}, aErr
			}
			if sErr := s.dossiers.SaveDossier(ctx, dos); sErr != nil {
				if errors.Is(sErr, dossier.ErrConcurrentModification) && attempt < 2 {
					continue
				}
				return SteerCaseResult{}, sErr
			}
			pinned = true
			break
		}
	}

	targetRunID := strings.TrimSpace(req.RunID)
	var agentAck string
	ackSource := "queued_directive"
	var targetRunState, deliveryStatus, deliveryMode, deliveredRunID, deliveredAt string
	if completedBeforeInterrupt {
		ackSource = "already_completed"
		agentAck = fmt.Sprintf("중단 확인 대기 중 케이스 작업이 이미 완료되어 최종 상태(%s)를 유지했습니다.", nextState)
	} else if action == "interrupt" && directive == "" {
		ackSource = "interrupt_halt"
		if nextState == caseflow.BlockedOnDecision || hasUnresolvedBlockingDecision(c) {
			if len(interruptedIDs) > 0 {
				agentAck = fmt.Sprintf("실행 중이던 작업 %d건(%s)에 즉시 중단 신호를 전달하고 미해결 결정 대기 상태(%s)를 유지했습니다.",
					len(interruptedIDs), strings.Join(interruptedIDs, ", "), nextState)
			} else {
				agentAck = fmt.Sprintf("미해결 결정 카드가 존재하여 승인 대기 상태(%s)를 유지했습니다.", nextState)
			}
		} else if len(interruptedIDs) > 0 {
			agentAck = fmt.Sprintf("실행 중이던 작업 %d건(%s)에 즉시 중단 신호(SIGTERM)를 전달하고 케이스를 조율(coordinating) 상태로 전환했습니다.",
				len(interruptedIDs), strings.Join(interruptedIDs, ", "))
		} else {
			agentAck = "케이스 자동 진행을 일시 정지하고 관리자 조율(coordinating) 상태로 전환했습니다."
		}
	} else if directive != "" {
		if targetRunID != "" {
			targetRunState = s.resolveTargetRunState(c.ID, c.Zone, targetRunID)
		}
		if action == "nudge" && !req.queueOnly {
			if inFlightRunID, sendErr := s.tryInFlightSteer(ctx, c.ID, targetRunID, chosenSeat.SeatID, sessID, directive); errors.Is(sendErr, port.ErrInFlightSteerUnconfirmed) {
				deliveryStatus = "unconfirmed"
				deliveryMode = SteeringModeInFlight
				deliveredRunID = inFlightRunID
				agentAck = "하네스에 전송했으며 수신 확인이 지연되고 있습니다."
			} else if sendErr == nil {
				ackSource = "in_flight_steer"
				deliveryStatus = SteeringStatusDelivered
				deliveryMode = SteeringModeInFlight
				deliveredRunID = inFlightRunID
				deliveredAt = time.Now().Format(time.RFC3339)
				if targetRunID != "" {
					targetRunState = TargetRunStateRunning
				}
				agentAck = fmt.Sprintf("실행 중인 작업(%s)에 지시를 즉시 전달했습니다.", inFlightRunID)
			}
		}
		if deliveryStatus == "" {
			deliveryStatus = SteeringStatusRegistered
			deliveryMode = SteeringModeNextTurn
			if targetRunID != "" && targetRunState == TargetRunStateCompleted {
				agentAck = fmt.Sprintf("대상 실행(%s)이 종료되어 같은 세션의 다음 실행 턴에 반영할 지시로 등록했습니다.", targetRunID)
			} else {
				agentAck = "다음 실행 턴에 반영할 지시로 등록했습니다."
			}
		}
	}

	entry := CaseSteeringEntry{
		SteerID:           steerID,
		CaseID:            c.ID,
		RunID:             targetRunID,
		SeatID:            chosenSeat.SeatID,
		SessionID:         sessID,
		Zone:              c.Zone,
		Action:            action,
		Directive:         directive,
		AgentAck:          agentAck,
		AckSource:         ackSource,
		PinnedToDossier:   pinned,
		InterruptedRunIDs: interruptedIDs,
		PreviousState:     prevState,
		ResultingState:    nextState,
		CreatedAt:         time.Now().Format(time.RFC3339),
		TargetRunState:    targetRunState,
		DeliveryStatus:    deliveryStatus,
		DeliveryMode:      deliveryMode,
		DeliveredRunID:    deliveredRunID,
		DeliveredAt:       deliveredAt,
	}
	if err := s.appendCaseSteeringEntry(&entry, req.RequireActiveRun); err != nil {
		return SteerCaseResult{}, err
	}
	s.notifyRuntimeChange(c.Zone)

	return SteerCaseResult{
		Entry:            entry,
		InterruptedCount: len(interruptedIDs),
		ResultingState:   nextState,
		RunID:            entry.RunID,
		TargetRunState:   entry.TargetRunState,
		DeliveryStatus:   entry.DeliveryStatus,
		DeliveryMode:     entry.DeliveryMode,
	}, nil
}

// ListCaseSteering returns recorded mid-flight steering entries for caseID visible to readerZone.
func (s *Service) ListCaseSteering(ctx context.Context, caseID string, readerZone zone.Zone) ([]CaseSteeringEntry, error) {
	if !readerZone.Valid() {
		return nil, zone.ErrInvalidZone
	}
	c, err := s.LoadCase(ctx, strings.TrimSpace(caseID))
	if err != nil {
		return nil, err
	}
	return s.CaseSteeringForLoaded(c, readerZone), nil
}

// CaseSteeringForLoaded returns recorded steering entries for an already-loaded Case without re-reading its ledger.
func (s *Service) CaseSteeringForLoaded(c *caseflow.Case, readerZone zone.Zone) []CaseSteeringEntry {
	if c == nil || !readerZone.Valid() || (readerZone == zone.Open && c.Zone != zone.Open) {
		return nil
	}
	return s.readCaseSteeringEntries(c.Zone, c.ID)
}

// FormatCaseSteeringPrompt formats active manager steering directives for caseID so InvestigateCase
// and ExecutePact automatically enforce them on subsequent agent turns within compatible zones.
func (s *Service) FormatCaseSteeringPrompt(caseID string, targetZone zone.Zone) string {
	return s.FormatCaseSteeringPromptForSession(caseID, targetZone, "", "")
}

// FormatCaseSteeringPromptForSession formats active manager steering directives for caseID filtered to general
// Case-wide directives plus directives targeting `seatID` / `sessionID`.
func (s *Service) FormatCaseSteeringPromptForSession(caseID string, targetZone zone.Zone, seatID, sessionID string) string {
	var entries []CaseSteeringEntry
	if targetZone == zone.Secure {
		entries = append(entries, s.readCaseSteeringEntries(zone.Open, caseID)...)
		entries = append(entries, s.readCaseSteeringEntries(zone.Secure, caseID)...)
	} else {
		entries = s.readCaseSteeringEntries(zone.Open, caseID)
	}
	cleanSeat := strings.TrimSpace(seatID)
	cleanSess := strings.TrimSpace(sessionID)
	var matched []CaseSteeringEntry
	for _, e := range entries {
		if strings.TrimSpace(e.Directive) == "" {
			continue
		}
		if steeringEntryMatchesSession(e, cleanSeat, cleanSess) {
			matched = append(matched, e)
		}
	}
	return formatSteeringEntries(matched)
}

func steeringEntryMatchesSession(e CaseSteeringEntry, seatID, sessionID string) bool {
	cleanSeat := strings.TrimSpace(seatID)
	cleanSess := strings.TrimSpace(sessionID)
	if cleanSeat == "" {
		if e.SeatID != "" {
			return false
		}
	} else if e.SeatID != "" && e.SeatID != cleanSeat {
		return false
	}
	if cleanSess == "" {
		if e.SessionID != "" {
			return false
		}
	} else if e.SessionID != "" && e.SessionID != cleanSess {
		return false
	}
	return true
}

func formatSteeringEntries(entries []CaseSteeringEntry) string {
	var lines []string
	for _, e := range entries {
		d := strings.TrimSpace(e.Directive)
		if d == "" {
			continue
		}
		switch {
		case e.SeatID != "" && e.SessionID != "":
			lines = append(lines, fmt.Sprintf("- [%s / 세션:%s 대상 지시] %s", e.SeatID, e.SessionID, d))
		case e.SeatID != "":
			lines = append(lines, fmt.Sprintf("- [%s 대상 지시] %s", e.SeatID, d))
		default:
			lines = append(lines, "- "+d)
		}
	}
	if len(lines) == 0 {
		return ""
	}
	if len(lines) > maxSteeringDirectivesPerTurn {
		lines = lines[len(lines)-maxSteeringDirectivesPerTurn:]
	}
	return "[관리자 실시간 방향 교정 지시 - 최우선 준수]" + "\n" + strings.Join(lines, "\n")
}

func (s *Service) isRunActive(runID string) bool {
	if strings.TrimSpace(runID) == "" {
		return false
	}
	s.activeRunsMu.Lock()
	_, active := s.activeRuns[runID]
	s.activeRunsMu.Unlock()
	if active {
		return true
	}
	if s.stateRoot != "" {
		_, runFile, _ := s.activeRunPaths(runID)
		if runFile != "" {
			if _, err := os.Stat(runFile); err == nil {
				return true
			}
		}
	}
	return false
}

func (s *Service) registerSteeringLoopRun(runID string) {
	if strings.TrimSpace(runID) == "" {
		return
	}
	s.inquiryMu.Lock()
	if s.activeSteeringLoops == nil {
		s.activeSteeringLoops = make(map[string]struct{})
	}
	s.activeSteeringLoops[runID] = struct{}{}
	s.inquiryMu.Unlock()
}

func (s *Service) releaseSteeringLoopRuns(owned map[string]struct{}) {
	if len(owned) == 0 {
		return
	}
	s.inquiryMu.Lock()
	for id := range owned {
		delete(s.activeSteeringLoops, id)
	}
	s.inquiryMu.Unlock()
}

func (s *Service) isSteeringLoopActive(runID string) bool {
	if strings.TrimSpace(runID) == "" {
		return false
	}
	s.inquiryMu.Lock()
	_, ok := s.activeSteeringLoops[runID]
	s.inquiryMu.Unlock()
	return ok
}

func (s *Service) resolveTargetRunState(caseID string, caseZone zone.Zone, runID string) string {
	cleanRunID := strings.TrimSpace(runID)
	if cleanRunID == "" {
		return ""
	}
	if s.isRunActive(cleanRunID) || s.isSteeringLoopActive(cleanRunID) {
		return TargetRunStateRunning
	}
	s.inquiryMu.Lock()
	_, done := s.completedSteerRuns[cleanRunID]
	s.inquiryMu.Unlock()
	if done {
		return TargetRunStateCompleted
	}
	for _, out := range s.readCaseOutputEntries(caseZone, caseID) {
		if out.RunID == cleanRunID {
			return TargetRunStateCompleted
		}
	}
	return TargetRunStateUnknown
}

func (s *Service) findActiveCaseRunForSession(z zone.Zone, seatID, sessionID string) (ActiveRunInfo, bool) {
	s.activeRunsMu.Lock()
	defer s.activeRunsMu.Unlock()
	var matches []ActiveRunInfo
	for _, ent := range s.activeRuns {
		info := ent.info
		if info.Zone != z || info.CaseID == "" || info.Mode == "pipeline" || info.Delegate == "" || info.Delegate == "coordinator" {
			continue
		}
		if info.SeatID != seatID {
			continue
		}
		if sessionID != "" && info.SessionID != "" && info.SessionID != sessionID {
			continue
		}
		matches = append(matches, info)
	}
	if len(matches) != 1 {
		return ActiveRunInfo{}, false
	}
	return matches[0], true
}

func (s *Service) tryInFlightSteer(ctx context.Context, caseID, targetRunID, seatID, sessionID, directive string) (string, error) {
	if len(s.delegates) == 0 || strings.TrimSpace(directive) == "" {
		return "", port.ErrInFlightSteerUnsupported
	}
	s.activeRunsMu.Lock()
	var matches []ActiveRunInfo
	for _, ent := range s.activeRuns {
		info := ent.info
		if info.CaseID != caseID || info.Mode == "pipeline" || info.Delegate == "" || info.Delegate == "coordinator" {
			continue
		}
		if targetRunID != "" && info.RunID != targetRunID {
			continue
		}
		if seatID != "" && info.SeatID != seatID {
			continue
		}
		if sessionID != "" && info.SessionID != "" && info.SessionID != sessionID {
			continue
		}
		matches = append(matches, info)
	}
	s.activeRunsMu.Unlock()
	// Only inject directly when the target active run is unambiguous so parallel runs are never disrupted.
	if len(matches) != 1 {
		return "", port.ErrInFlightSteerUnsupported
	}
	target := matches[0]
	// Never race in-flight steering against an open native ask_operator question on the target run;
	// reject cleanly so SteerCase queues the directive for the next turn boundary.
	if s.hasOpenLiveQuestion(caseID, target.RunID) {
		return target.RunID, port.ErrInFlightSteerRejected
	}
	del, ok := s.delegates[target.Delegate]
	if !ok || del == nil {
		return "", port.ErrInFlightSteerUnsupported
	}
	steerer, ok := del.(port.InFlightSteerer)
	if !ok {
		return "", port.ErrInFlightSteerUnsupported
	}
	steerCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if err := steerer.SteerInFlight(steerCtx, target.RunID, directive); err != nil {
		return target.RunID, err
	}
	return target.RunID, nil
}

func (s *Service) steeringEntryMatchesRunLocked(e CaseSteeringEntry, ownedRunIDs map[string]struct{}) bool {
	targetRunID := strings.TrimSpace(e.RunID)
	if targetRunID == "" {
		return true
	}
	if ownedRunIDs != nil {
		if _, ok := ownedRunIDs[targetRunID]; ok {
			return true
		}
	}
	// If another live parallel run/loop owns targetRunID, never steal it into a sibling run.
	if _, liveLoop := s.activeSteeringLoops[targetRunID]; liveLoop {
		return false
	}
	if s.isRunActive(targetRunID) {
		return false
	}
	// Target run/loop is no longer alive (e.g., finished before case ended or crashed before restart):
	// allow the next turn in the same case/seat/session to recover and apply it cleanly.
	return true
}

func (s *Service) steeringEntryIsPending(e CaseSteeringEntry, currentRunID string) bool {
	if strings.TrimSpace(e.Directive) == "" {
		return false
	}
	if e.DeliveryStatus == SteeringStatusApplied || e.DeliveryStatus == "unconfirmed" {
		return false
	}
	if e.DeliveryStatus == SteeringStatusDelivered && e.DeliveredRunID != "" && e.DeliveredRunID != currentRunID {
		if s.isRunActive(e.DeliveredRunID) {
			return false
		}
	}
	return true
}

func (s *Service) zonesForSteeringTarget(targetZone zone.Zone) []zone.Zone {
	if targetZone == zone.Secure {
		return []zone.Zone{zone.Open, zone.Secure}
	}
	return []zone.Zone{zone.Open}
}

// claimPendingCaseSteering atomically claims up to maxSteeringDirectivesPerTurn unapplied steering directives
// for a turn, marks ONLY those prompt-included directives as delivered (`next_turn`) for runID, and leaves any
// overflow directives in `registered` state for subsequent turns.
func (s *Service) claimPendingCaseSteering(caseID string, targetZone zone.Zone, seatID, sessionID, runID string, ownedRunIDs map[string]struct{}) (string, []CaseSteeringEntry) {
	return s.claimPendingCaseSteeringFiltered(caseID, targetZone, seatID, sessionID, runID, ownedRunIDs, false, maxSteeringDirectivesPerTurn)
}

func (s *Service) claimPendingCaseSteeringFiltered(caseID string, targetZone zone.Zone, seatID, sessionID, runID string, ownedRunIDs map[string]struct{}, requireExplicitTarget bool, limit int) (string, []CaseSteeringEntry) {
	if limit <= 0 {
		return "", nil
	}
	s.inquiryMu.Lock()
	var claimed []CaseSteeringEntry
	now := time.Now().Format(time.RFC3339)
	for _, z := range s.zonesForSteeringTarget(targetZone) {
		if len(claimed) >= limit {
			break
		}
		for _, e := range s.readCaseSteeringEntriesLocked(z, caseID) {
			if len(claimed) >= limit {
				break
			}
			if requireExplicitTarget && e.SeatID == "" && e.SessionID == "" && e.RunID == "" {
				continue
			}
			if !steeringEntryMatchesSession(e, seatID, sessionID) || !s.steeringEntryMatchesRunLocked(e, ownedRunIDs) || !s.steeringEntryIsPending(e, runID) {
				continue
			}
			e.DeliveryStatus = SteeringStatusDelivered
			e.DeliveryMode = SteeringModeNextTurn
			e.DeliveredRunID = runID
			e.DeliveredAt = now
			if err := s.appendCaseSteeringEntryLocked(&e); err == nil {
				claimed = append(claimed, e)
			}
		}
	}
	s.inquiryMu.Unlock()
	if len(claimed) > 0 {
		s.notifyRuntimeChange(targetZone)
	}
	return formatSteeringEntries(claimed), claimed
}

func (s *Service) hasPendingCaseSteering(caseID string, targetZone zone.Zone, seatID, sessionID string, ownedRunIDs map[string]struct{}) bool {
	return s.hasPendingCaseSteeringFiltered(caseID, targetZone, seatID, sessionID, ownedRunIDs, false)
}

func (s *Service) hasPendingCaseSteeringFiltered(caseID string, targetZone zone.Zone, seatID, sessionID string, ownedRunIDs map[string]struct{}, requireExplicitTarget bool) bool {
	s.inquiryMu.Lock()
	defer s.inquiryMu.Unlock()
	found := false
	scan := func() error {
		for _, z := range s.zonesForSteeringTarget(targetZone) {
			for _, e := range s.readCaseSteeringEntriesLocked(z, caseID) {
				if requireExplicitTarget && e.SeatID == "" && e.SessionID == "" && e.RunID == "" {
					continue
				}
				if steeringEntryMatchesSession(e, seatID, sessionID) && s.steeringEntryMatchesRunLocked(e, ownedRunIDs) && s.steeringEntryIsPending(e, "") {
					found = true
					return nil
				}
			}
		}
		return nil
	}
	if err := s.withSteeringQueueLock(scan); err != nil {
		// Preserve existing, readable instructions if the lock file is unavailable.
		_ = scan()
	}
	return found
}

func (s *Service) claimPendingPeerSteering(childCaseID, parentCaseID string, targetZone zone.Zone, seatID, sessionID, runID string, ownedRunIDs map[string]struct{}) (string, []CaseSteeringEntry) {
	_, childClaimed := s.claimPendingCaseSteeringFiltered(childCaseID, targetZone, seatID, sessionID, runID, ownedRunIDs, false, maxSteeringDirectivesPerTurn)
	var all []CaseSteeringEntry
	all = append(all, childClaimed...)
	remaining := maxSteeringDirectivesPerTurn - len(all)
	if remaining > 0 && parentCaseID != "" && parentCaseID != childCaseID {
		_, parentClaimed := s.claimPendingCaseSteeringFiltered(parentCaseID, targetZone, seatID, sessionID, runID, ownedRunIDs, true, remaining)
		all = append(all, parentClaimed...)
	}
	return formatSteeringEntries(all), all
}

func (s *Service) hasPendingPeerSteering(childCaseID, parentCaseID string, targetZone zone.Zone, seatID, sessionID string, ownedRunIDs map[string]struct{}) bool {
	if s.hasPendingCaseSteeringFiltered(childCaseID, targetZone, seatID, sessionID, ownedRunIDs, false) {
		return true
	}
	if parentCaseID != "" && parentCaseID != childCaseID {
		return s.hasPendingCaseSteeringFiltered(parentCaseID, targetZone, seatID, sessionID, ownedRunIDs, true)
	}
	return false
}

// markCaseSteeringApplied promotes all directives delivered to runID (both in-flight and next-turn)
// to `applied` once the turn completes successfully, preventing duplicate re-delivery.
func (s *Service) markCaseSteeringApplied(caseID string, targetZone zone.Zone, runID string) {
	if strings.TrimSpace(runID) == "" {
		return
	}
	now := time.Now().Format(time.RFC3339)
	updated := false
	s.inquiryMu.Lock()
	if s.completedSteerRuns == nil {
		s.completedSteerRuns = make(map[string]string)
	}
	if len(s.completedSteerRuns) > 256 {
		clear(s.completedSteerRuns)
	}
	s.completedSteerRuns[runID] = now
	for _, z := range s.zonesForSteeringTarget(targetZone) {
		for _, e := range s.readCaseSteeringEntriesLocked(z, caseID) {
			if e.DeliveryStatus != SteeringStatusDelivered || e.DeliveredRunID != runID {
				continue
			}
			e.DeliveryStatus = SteeringStatusApplied
			e.AppliedRunID = runID
			e.AppliedAt = now
			if err := s.appendCaseSteeringEntryLocked(&e); err == nil {
				updated = true
			}
		}
	}
	s.inquiryMu.Unlock()
	if updated {
		s.notifyRuntimeChange(targetZone)
	}
}

func (s *Service) caseSteeringFilePath(z zone.Zone, caseID string) string {
	return filepath.Join(s.stateRoot, "case-steering", string(z), sanitizeSeatFilename(caseID)+".jsonl")
}

// The last check for queued input runs after the owner retires the run. Share
// its lock with registration so an owner in another process cannot miss an
// instruction that the web process acknowledged.
func (s *Service) withSteeringQueueLock(fn func() error) error {
	if s.stateRoot == "" {
		return fn()
	}
	return withExclusiveFileLock(filepath.Join(s.stateRoot, ".steering-queue.lock"), fn)
}

func (s *Service) appendCaseSteeringEntry(entry *CaseSteeringEntry, requireActive bool) error {
	entry.Directive = s.redactObservabilityText(entry.Directive)
	entry.AgentAck = s.redactObservabilityText(entry.AgentAck)

	s.inquiryMu.Lock()
	defer s.inquiryMu.Unlock()
	if requireActive && entry.DeliveryStatus == SteeringStatusRegistered {
		return s.withSteeringQueueLock(func() error {
			if !s.isRunActive(entry.RunID) {
				return ErrSteeringRunEnded
			}
			return s.appendCaseSteeringEntryLocked(entry)
		})
	}
	return s.appendCaseSteeringEntryLocked(entry)
}

func (s *Service) appendCaseSteeringEntryLocked(entry *CaseSteeringEntry) error {
	if entry.DeliveryStatus == SteeringStatusDelivered && entry.DeliveryMode == SteeringModeInFlight && entry.DeliveredRunID != "" {
		if completedAt, ok := s.completedSteerRuns[entry.DeliveredRunID]; ok {
			entry.DeliveryStatus = SteeringStatusApplied
			entry.AppliedRunID = entry.DeliveredRunID
			entry.AppliedAt = completedAt
		}
	}
	memKey := string(entry.Zone) + "/" + entry.CaseID
	if s.stateRoot == "" {
		s.memCaseSteering[memKey] = append(s.memCaseSteering[memKey], *entry)
		return nil
	}
	p := s.caseSteeringFilePath(entry.Zone, entry.CaseID)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	line, err := json.Marshal(*entry)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Write(append(line, '\n')); err != nil {
		return err
	}
	return f.Sync()
}

func (s *Service) readCaseSteeringEntries(z zone.Zone, caseID string) []CaseSteeringEntry {
	s.inquiryMu.Lock()
	defer s.inquiryMu.Unlock()
	return s.readCaseSteeringEntriesLocked(z, caseID)
}

func (s *Service) readCaseSteeringEntriesLocked(z zone.Zone, caseID string) []CaseSteeringEntry {
	var raw []CaseSteeringEntry
	memKey := string(z) + "/" + caseID
	if s.stateRoot == "" {
		raw = s.memCaseSteering[memKey]
	} else {
		p := s.caseSteeringFilePath(z, caseID)
		f, err := os.Open(p)
		if err != nil {
			return nil
		}
		defer f.Close()

		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" {
				continue
			}
			var item CaseSteeringEntry
			if json.Unmarshal([]byte(line), &item) == nil && item.CaseID != "" {
				raw = append(raw, item)
			}
		}
	}
	if len(raw) == 0 {
		return nil
	}
	out := make([]CaseSteeringEntry, 0, len(raw))
	idxByID := make(map[string]int, len(raw))
	for _, item := range raw {
		if item.SteerID != "" {
			if idx, ok := idxByID[item.SteerID]; ok {
				out[idx] = item
				continue
			}
			idxByID[item.SteerID] = len(out)
		}
		out = append(out, item)
	}
	return out
}

func (s *Service) caseOutputFilePath(z zone.Zone, caseID string) string {
	return filepath.Join(s.stateRoot, "case-outputs", string(z), sanitizeSeatFilename(caseID)+".jsonl")
}

func (s *Service) reportPath(entry CaseAgentOutputEntry) string {
	key := sha256.Sum256([]byte(entry.CaseID + "\x00" + entry.OutputID))
	return filepath.Join(s.stateRoot, "case-reports", string(entry.Zone), fmt.Sprintf("%x.md", key))
}

// LoadOutputReport expands the preview only after the caller has selected a visible entry.
func (s *Service) LoadOutputReport(entry CaseAgentOutputEntry, reader zone.Zone) string {
	if !zone.CanFlowDirect(entry.Zone, reader) {
		return ""
	}
	if s.stateRoot == "" {
		return entry.fullReport
	}
	raw, err := os.ReadFile(s.reportPath(entry))
	if err != nil {
		return ""
	}
	return string(raw)
}

// RecordCaseAgentOutput persists a bounded excerpt of a completed, interrupted, or failed agent turn,
// enforcing strict No-Write-Down zone storage (any secure Case or secure Seat/Task output stays in secure).
func (s *Service) RecordCaseAgentOutput(caseZone zone.Zone, entry CaseAgentOutputEntry) error {
	if strings.TrimSpace(entry.CaseID) == "" {
		return nil
	}
	secrets := s.collectRuntimeSecretLiterals()
	s.activeRunsMu.Lock()
	live, ok := s.activeRuns[entry.RunID]
	s.activeRunsMu.Unlock()
	if ok && live.info.CaseID == entry.CaseID && live.info.SeatID == entry.SeatID {
		entry.QuotaAtStart, entry.QuotaObservedAt = live.info.QuotaAtStart, live.info.QuotaObservedAt
		if entry.TokensUsed == 0 {
			entry.TokensUsed = live.info.TokensUsed
		}
		if entry.CacheUsage == nil {
			entry.CacheUsage = live.info.CacheUsage
		}
	}
	rawExcerpt := strings.TrimSpace(zone.RedactSecrets(entry.Excerpt, secrets...))
	entry.RuntimeError = strings.TrimSpace(zone.RedactSecrets(entry.RuntimeError, secrets...))
	if entry.Status == "failed" || entry.Status == "interrupted" {
		entry.UsageStatus = "unreported"
		if entry.TokensUsed > 0 || entry.CacheUsage != nil {
			entry.UsageStatus = "reported_before_stop"
		}
		if entry.RuntimeError != "" && !strings.Contains(rawExcerpt, entry.RuntimeError) {
			rawExcerpt = strings.TrimSpace(rawExcerpt + "\n" + entry.RuntimeError)
		}
	}
	if rawExcerpt == "" && entry.Status != "interrupted" {
		return nil
	}
	if rawExcerpt == "" && entry.Status == "interrupted" {
		rawExcerpt = "(출력 생성 전 관리자 즉시 중단됨)"
	}
	entry.Zone = effectiveVisibilityZone(caseZone, entry.Zone)
	if entry.Mode != "assessment" && entry.Mode != "dispatch" && entry.Status != "interrupted" && rawExcerpt != "" {
		if entry.Status == "completed" {
			s.activeRunsMu.Lock()
			ent := s.activeRuns[entry.RunID]
			s.activeRunsMu.Unlock()
			if ent.info.CaseID == entry.CaseID && len(ent.todoLines.pending) != 0 {
				s.maybeExtractAndSaveCaseSteps(entry.RunID, entry.CaseID, entry.Zone, entry.TaskID, entry.SeatID, entry.SessionID, zone.RedactSecrets(string(ent.todoLines.pending), secrets...))
			}
		}
		s.maybeExtractAndSaveCaseSteps(entry.RunID, entry.CaseID, entry.Zone, entry.TaskID, entry.SeatID, entry.SessionID, rawExcerpt)
	}
	entry.RequestPrompt = trimUTF8Head(strings.TrimSpace(zone.RedactSecrets(entry.RequestPrompt, secrets...)), maxAgentOutputExcerptBytes)
	entry.RequestSummary = extractFirstMeaningfulLine(zone.RedactSecrets(entry.RequestSummary, secrets...), maxAgentOutputHeadlineRunes)
	if entry.RequestSummary == "" && entry.RequestPrompt != "" {
		entry.RequestSummary = extractFirstMeaningfulLine(entry.RequestPrompt, maxAgentOutputHeadlineRunes)
	}
	entry.Excerpt = trimUTF8Tail(rawExcerpt, maxAgentOutputExcerptBytes)
	entry.Headline = strings.TrimSpace(zone.RedactSecrets(entry.Headline, secrets...))
	if strings.TrimSpace(entry.Headline) == "" {
		if entry.Status == "interrupted" {
			entry.Headline = extractLastNonEmptyLine(entry.Excerpt, maxAgentOutputHeadlineRunes)
		} else {
			entry.Headline = extractFirstMeaningfulLine(entry.Excerpt, maxAgentOutputHeadlineRunes)
		}
	}
	if entry.OutputID == "" {
		entry.OutputID = fmt.Sprintf("out_%s_%x", sanitizeSeatFilename(entry.CaseID), time.Now().UTC().UnixNano())
	}
	if entry.CreatedAt == "" {
		entry.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	}

	if len(rawExcerpt) > maxAgentOutputExcerptBytes {
		if s.stateRoot == "" {
			entry.fullReport = rawExcerpt
		} else {
			path := s.reportPath(entry)
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				return err
			}
			f, err := os.CreateTemp(filepath.Dir(path), ".report-*")
			if err != nil {
				return err
			}
			defer os.Remove(f.Name())
			_, err = io.WriteString(f, rawExcerpt)
			closeErr := f.Close()
			if err != nil {
				return err
			}
			if closeErr != nil {
				return closeErr
			}
			if err = os.Rename(f.Name(), path); err != nil {
				return err
			}
		}
	}
	s.inquiryMu.Lock()
	memKey := string(entry.Zone) + "/" + entry.CaseID
	if s.stateRoot == "" {
		list := append(s.memCaseOutputs[memKey], entry)
		if len(list) > maxRecentCaseOutputs*2 {
			list = list[len(list)-maxRecentCaseOutputs*2:]
		}
		s.memCaseOutputs[memKey] = list
		s.inquiryMu.Unlock()
		s.notifyRuntimeChange(entry.Zone)
		return nil
	}
	p := s.caseOutputFilePath(entry.Zone, entry.CaseID)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		s.inquiryMu.Unlock()
		return err
	}
	line, err := json.Marshal(entry)
	if err != nil {
		s.inquiryMu.Unlock()
		return err
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		s.inquiryMu.Unlock()
		return err
	}
	_, wErr := f.Write(append(line, '\n'))
	syncErr := f.Sync()
	fi, stErr := f.Stat()
	_ = f.Close()
	if wErr == nil && syncErr == nil && stErr == nil && fi.Size() > compactCaseOutputThreshold {
		s.compactCaseOutputFileLocked(p)
	}
	s.inquiryMu.Unlock()
	if wErr != nil {
		return wErr
	}
	if syncErr != nil {
		return syncErr
	}
	s.notifyRuntimeChange(entry.Zone)
	return nil
}

func (s *Service) compactCaseOutputFileLocked(path string) {
	items := scanCaseOutputFileBounded(path, maxCaseOutputTailReadBytes*2)
	if len(items) <= maxStoredCaseOutputsOnDisk {
		return
	}
	items = items[len(items)-maxStoredCaseOutputsOnDisk:]
	dir := filepath.Dir(path)
	tf, err := os.CreateTemp(dir, "case-out-*.tmp")
	if err != nil {
		return
	}
	tmpPath := tf.Name()
	_ = tf.Chmod(0o600)
	ok := true
	for _, it := range items {
		b, mErr := json.Marshal(it)
		if mErr != nil {
			ok = false
			break
		}
		if _, wErr := tf.Write(append(b, '\n')); wErr != nil {
			ok = false
			break
		}
	}
	if !ok || tf.Sync() != nil || tf.Close() != nil {
		_ = tf.Close()
		_ = os.Remove(tmpPath)
		return
	}
	if os.Rename(tmpPath, path) != nil {
		_ = os.Remove(tmpPath)
	}
}

func (s *Service) recordVerifierTurnOutput(
	caseZone zone.Zone,
	caseID, taskID, seatID, delegateName string,
	taskZone zone.Zone,
	runID, reqSummary, reqPrompt string,
	verOut port.RunOutput,
	verErr error,
	wasInterrupted bool,
) {
	liveTail := s.ActiveRunOutputSnapshot(runID)
	status := "completed"
	excerpt := strings.TrimSpace(verOut.Text)
	if excerpt == "" && verOut.Verdict != nil {
		excerpt = strings.TrimSpace(verOut.Verdict.Summary)
	}
	if excerpt == "" {
		excerpt = strings.TrimSpace(liveTail)
	}
	if wasInterrupted || errors.Is(verErr, ErrManagerInterrupted) {
		status = "interrupted"
	} else if verErr != nil {
		status = "failed"
		if excerpt == "" {
			excerpt = verErr.Error()
		}
	} else if verOut.Verdict != nil && !verOut.Verdict.Passed {
		status = "failed"
	}
	_ = s.RecordCaseAgentOutput(caseZone, CaseAgentOutputEntry{
		RunID:          runID,
		CaseID:         caseID,
		TaskID:         taskID,
		SeatID:         seatID,
		Delegate:       delegateName,
		Zone:           taskZone,
		Mode:           "verify",
		Status:         status,
		RequestSummary: reqSummary,
		RequestPrompt:  reqPrompt,
		Excerpt:        excerpt,
		TokensUsed:     verOut.TokensUsed,
		DurationMS:     verOut.DurationMS,
	})
}

func isFinalizedCaseState(c *caseflow.Case) bool {
	if c == nil {
		return false
	}
	return c.Aborted || c.State == caseflow.Closed || c.State == caseflow.Verified
}

func canInterruptTransitionToCoordinating(c *caseflow.Case) bool {
	if c == nil || isFinalizedCaseState(c) || hasUnresolvedBlockingDecision(c) {
		return false
	}
	switch c.State {
	case caseflow.Triage,
		caseflow.Investigating,
		caseflow.AtRisk,
		caseflow.PactDrafted,
		caseflow.CrestReview,
		caseflow.CellRunning,
		caseflow.GateChecking,
		caseflow.Integrating:
		return true
	default:
		return false
	}
}

func (s *Service) appendCaseIfSeq(ctx context.Context, caseID string, expectedLastSeq int64, evs ...ledger.Event) error {
	if casStore, ok := s.store.(port.ConditionalLedgerStore); ok {
		_, err := casStore.AppendCaseIfSeq(ctx, caseID, expectedLastSeq, evs...)
		return err
	}
	curEvs, err := s.store.ReadCase(ctx, caseID, 0)
	if err != nil {
		return err
	}
	var curSeq int64
	if len(curEvs) > 0 {
		curSeq = curEvs[len(curEvs)-1].Seq
	}
	if curSeq != expectedLastSeq {
		return fmt.Errorf("%w: case %s got seq %d, expected %d", port.ErrLedgerSeqConflict, caseID, curSeq, expectedLastSeq)
	}
	_, err = s.store.AppendCase(ctx, caseID, evs...)
	return err
}

// ListCaseAgentOutputs returns up to maxRecentCaseOutputs recent agent turn outputs for caseID
// strictly filtered to readerZone (open viewers never read secure Case or secure Task outputs),
// excluding any `run_id` that is still live in `active_runs` so completion handoffs never double-render.
func (s *Service) ListCaseAgentOutputs(ctx context.Context, caseID string, readerZone zone.Zone) ([]CaseAgentOutputEntry, error) {
	cleanID := strings.TrimSpace(caseID)
	if cleanID == "" {
		return nil, nil
	}
	c, err := s.LoadCase(ctx, cleanID)
	if err != nil {
		return nil, err
	}
	return s.CaseAgentOutputsForLoaded(c, readerZone, s.ListActiveRuns(readerZone)), nil
}

// CaseAgentOutputsForLoaded returns recent completed/interrupted agent turn outputs for an already-loaded Case
// without re-reading the case ledger, deduplicating any `run_id` still present in `activeRuns`.
func (s *Service) CaseAgentOutputsForLoaded(c *caseflow.Case, readerZone zone.Zone, activeRuns []ActiveRunInfo) []CaseAgentOutputEntry {
	if c == nil || !readerZone.Valid() || (readerZone == zone.Open && c.Zone != zone.Open) {
		return nil
	}
	activeRunIDs := make(map[string]bool, len(activeRuns))
	for _, ar := range activeRuns {
		if ar.RunID != "" {
			activeRunIDs[ar.RunID] = true
		}
	}

	var raw []CaseAgentOutputEntry
	if readerZone == zone.Secure {
		raw = append(raw, s.readCaseOutputEntries(zone.Secure, c.ID)...)
		if c.Zone == zone.Open {
			raw = append(raw, s.readCaseOutputEntries(zone.Open, c.ID)...)
		}
	} else {
		raw = s.readCaseOutputEntries(zone.Open, c.ID)
	}
	combined := make([]CaseAgentOutputEntry, 0, len(raw))
	for _, item := range raw {
		if item.RunID != "" && activeRunIDs[item.RunID] {
			continue
		}
		if !zone.CanReaderSeeCaseItem(readerZone, c.Zone, item.Zone) {
			continue
		}
		combined = append(combined, item)
	}
	slices.SortFunc(combined, func(a, b CaseAgentOutputEntry) int {
		return strings.Compare(a.CreatedAt, b.CreatedAt)
	})
	if len(combined) > maxRecentCaseOutputs {
		combined = combined[len(combined)-maxRecentCaseOutputs:]
	}
	return combined
}

// MergeCaseActiveRuns combines active runs directly on caseID with active runs on any
// linked handoff child cases, preserving order and deduplicating by RunID.
func MergeCaseActiveRuns(caseID string, childCaseIDs []string, runsByCase map[string][]ActiveRunInfo) []ActiveRunInfo {
	own := runsByCase[caseID]
	if len(childCaseIDs) == 0 {
		return own
	}
	var merged []ActiveRunInfo
	seen := make(map[string]bool, len(own)+len(childCaseIDs))
	appendRuns := func(runs []ActiveRunInfo) {
		for _, r := range runs {
			if r.RunID != "" {
				if seen[r.RunID] {
					continue
				}
				seen[r.RunID] = true
			}
			merged = append(merged, r)
		}
	}
	appendRuns(own)
	for _, childID := range childCaseIDs {
		if childID == "" || childID == caseID {
			continue
		}
		appendRuns(runsByCase[childID])
	}
	return merged
}

// CaseAgentOutputsWithPeers returns recent agent turn outputs for case c merged with
// outputs from its linked handoff child cases, deduplicated and ordered by CreatedAt.
func (s *Service) CaseAgentOutputsWithPeers(c *caseflow.Case, children []*caseflow.Case, readerZone zone.Zone, activeRuns []ActiveRunInfo) []CaseAgentOutputEntry {
	own := s.CaseAgentOutputsForLoaded(c, readerZone, activeRuns)
	if len(children) == 0 {
		return own
	}
	combined := make([]CaseAgentOutputEntry, 0, len(own)+len(children)*2)
	seen := make(map[string]bool, len(own)+len(children)*2)
	appendEntry := func(item CaseAgentOutputEntry) {
		key := item.OutputID
		if key == "" {
			key = item.CaseID + ":" + item.RunID + ":" + item.CreatedAt
		}
		if seen[key] {
			return
		}
		seen[key] = true
		combined = append(combined, item)
	}
	for _, item := range own {
		appendEntry(item)
	}
	for _, child := range children {
		if child == nil || (c != nil && child.ID == c.ID) {
			continue
		}
		for _, item := range s.CaseAgentOutputsForLoaded(child, readerZone, activeRuns) {
			appendEntry(item)
		}
	}
	slices.SortFunc(combined, func(a, b CaseAgentOutputEntry) int {
		return strings.Compare(a.CreatedAt, b.CreatedAt)
	})
	if len(combined) > maxRecentCaseOutputs {
		combined = combined[len(combined)-maxRecentCaseOutputs:]
	}
	return combined
}

// LatestDelegateOutputs returns the most recent completed/interrupted output entry per "<zone>:<delegate>"
// visible to readerZone, loading each Case ledger at most once.
func (s *Service) LatestDelegateOutputs(ctx context.Context, readerZone zone.Zone) map[string]CaseAgentOutputEntry {
	if s.store == nil {
		return make(map[string]CaseAgentOutputEntry)
	}
	ids, err := s.store.ListCases(ctx)
	if err != nil {
		return make(map[string]CaseAgentOutputEntry)
	}
	loaded := make([]*caseflow.Case, 0, len(ids))
	openCases := make(map[string]bool)
	for _, cid := range ids {
		c, lErr := s.LoadCase(ctx, cid)
		if lErr != nil || c == nil {
			continue
		}
		if c.Zone == zone.Open {
			openCases[c.ID] = true
		}
		if readerZone == zone.Open && c.Zone != zone.Open {
			continue
		}
		loaded = append(loaded, c)
	}
	active := s.ListActiveRunsWithOpenCases(readerZone, openCases)
	return s.LatestDelegateOutputsForCases(loaded, readerZone, active)
}

// LatestDelegateOutputsForCases aggregates the latest completed/interrupted output per "<zone>:<delegate>"
// across already-loaded Cases without touching the Case ledger store, skipping any `run_id` still in `activeRuns`.
func (s *Service) LatestDelegateOutputsForCases(loaded []*caseflow.Case, readerZone zone.Zone, activeRuns []ActiveRunInfo) map[string]CaseAgentOutputEntry {
	res := make(map[string]CaseAgentOutputEntry)
	for _, c := range loaded {
		outs := s.CaseAgentOutputsForLoaded(c, readerZone, activeRuns)
		for _, item := range outs {
			if item.Delegate == "" {
				continue
			}
			key := string(item.Zone) + ":" + item.Delegate
			if prev, exists := res[key]; !exists || item.CreatedAt >= prev.CreatedAt {
				res[key] = item
			}
			if readerZone == zone.Secure {
				if prevAny, existsAny := res[item.Delegate]; !existsAny || item.CreatedAt >= prevAny.CreatedAt {
					res[item.Delegate] = item
				}
			}
		}
	}
	return res
}

func (s *Service) readCaseOutputEntries(z zone.Zone, caseID string) []CaseAgentOutputEntry {
	s.inquiryMu.Lock()
	defer s.inquiryMu.Unlock()

	memKey := string(z) + "/" + caseID
	if s.stateRoot == "" {
		return slices.Clone(s.memCaseOutputs[memKey])
	}
	return scanCaseOutputFileBounded(s.caseOutputFilePath(z, caseID), maxCaseOutputTailReadBytes)
}

func (s *Service) readAllZoneCaseOutputs(z zone.Zone) []CaseAgentOutputEntry {
	if !z.Valid() {
		return nil
	}
	s.inquiryMu.Lock()
	defer s.inquiryMu.Unlock()

	var out []CaseAgentOutputEntry
	prefix := string(z) + "/"
	if s.stateRoot == "" {
		keys := make([]string, 0, len(s.memCaseOutputs))
		for k := range s.memCaseOutputs {
			if strings.HasPrefix(k, prefix) {
				keys = append(keys, k)
			}
		}
		slices.Sort(keys)
		for _, k := range keys {
			out = append(out, s.memCaseOutputs[k]...)
		}
		return out
	}
	dir := filepath.Join(s.stateRoot, "case-outputs", string(z))
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
			continue
		}
		out = append(out, scanCaseOutputFileBounded(filepath.Join(dir, e.Name()), maxCaseOutputTailReadBytes)...)
	}
	return out
}

func scanCaseOutputFileBounded(path string, maxTailBytes int64) []CaseAgentOutputEntry {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()

	skipPartialFirstLine := false
	if maxTailBytes > 0 {
		if fi, stErr := f.Stat(); stErr == nil && fi.Size() > maxTailBytes {
			if _, sErr := f.Seek(fi.Size()-maxTailBytes, io.SeekStart); sErr == nil {
				skipPartialFirstLine = true
			}
		}
	}

	var out []CaseAgentOutputEntry
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	first := true
	for sc.Scan() {
		if first && skipPartialFirstLine {
			first = false
			continue
		}
		first = false
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var item CaseAgentOutputEntry
		if json.Unmarshal([]byte(line), &item) == nil && item.CaseID != "" {
			out = append(out, item)
		}
	}
	return out
}
