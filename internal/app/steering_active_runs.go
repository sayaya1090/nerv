package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/sayaya1090/nerv/internal/core/work"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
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

// RunMode declares the execution context mode of an active agent run or recorded output.
type RunMode string

const (
	RunModeInvestigate    RunMode = "investigate"
	RunModeExecute        RunMode = "execute"
	RunModeConsultExtract RunMode = "consult_extract"
	RunModeVerify         RunMode = "verify"
	RunModeRoutine        RunMode = "routine"
	RunModePeer           RunMode = "peer"
	RunModeRemoteHandoff  RunMode = "remote_handoff"
	RunModeDispatch       RunMode = "dispatch"
	RunModeAssessment     RunMode = "assessment"
	RunModeAutoPR         RunMode = "auto_pr"
)

// Valid reports whether m is a recognized RunMode enum value.
func (m RunMode) Valid() bool {
	switch m {
	case RunModeInvestigate, RunModeExecute, RunModeConsultExtract, RunModeVerify,
		RunModeRoutine, RunModePeer, RunModeRemoteHandoff, RunModeDispatch,
		RunModeAssessment, RunModeAutoPR:
		return true
	default:
		return false
	}
}

// ActiveRunInfo describes a live in-flight Delegate subprocess currently executing inside NERV,
// including a bounded UTF-8 tail of its live normalized output so managers can read progress before steering.
type ActiveRunInfo struct {
	Trigger       string       `json:"trigger,omitempty"`
	Attempt       work.Attempt `json:"attempt,omitempty"`
	PreviousRunID string       `json:"previous_run_id,omitempty"`
	CostUSD       float64      `json:"cost_usd,omitempty"`

	Model           string                 `json:"model,omitempty"`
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
	Mode            RunMode                `json:"mode"`
	StartedAt       string                 `json:"started_at"`
	UpdatedAt       string                 `json:"updated_at,omitempty"`
	RequestSummary  string                 `json:"request_summary,omitempty"`
	Question        string                 `json:"question,omitempty"`
	RequestPrompt   string                 `json:"request_prompt,omitempty"`
	OutputHeadline  string                 `json:"output_headline,omitempty"`
	ArchiveBytes    int64                  `json:"archive_bytes,omitempty"`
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

// OutputStatus declares the terminal outcome of a recorded agent turn or case execution output.
type OutputStatus string

const (
	OutputStatusCompleted     OutputStatus = "completed"
	OutputStatusFailed        OutputStatus = "failed"
	OutputStatusInterrupted   OutputStatus = "interrupted"
	OutputStatusAwaitingInput OutputStatus = "awaiting_input"
	OutputStatusIncomplete    OutputStatus = "incomplete"
)

// Valid reports whether s is a recognized OutputStatus enum value.
func (s OutputStatus) Valid() bool {
	switch s {
	case OutputStatusCompleted, OutputStatusFailed, OutputStatusInterrupted, OutputStatusAwaitingInput, OutputStatusIncomplete:
		return true
	default:
		return false
	}
}

// IsFailure reports whether the output represents an error or interrupted outcome.
func (s OutputStatus) IsFailure() bool {
	return s == OutputStatusFailed || s == OutputStatusInterrupted
}

// NormalizeOutputStatus maps raw/legacy status strings into a canonical OutputStatus,
// explicitly falling back to OutputStatusFailed for unknown non-empty values.
func NormalizeOutputStatus(raw string) OutputStatus {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "completed", "ok", "success":
		return OutputStatusCompleted
	case "awaiting_input":
		return OutputStatusAwaitingInput
	case "incomplete":
		return OutputStatusIncomplete
	case "interrupted", "cancelled", "canceled":
		return OutputStatusInterrupted
	case "failed", "error":
		return OutputStatusFailed
	default:
		return OutputStatusFailed
	}
}

// CaseAgentOutputEntry records bounded recent output (and the request sent to the agent) from an investigation,
// execution, or verification turn on a Case so operators can inspect both request and output before steering.
type CaseAgentOutputEntry struct {
	ArchiveBytes    int64 `json:"archive_bytes,omitempty"`
	ReportTruncated bool  `json:"report_truncated,omitempty"`

	Trigger       string          `json:"trigger,omitempty"`
	Attempt       work.Attempt    `json:"attempt,omitempty"`
	PreviousRunID string          `json:"previous_run_id,omitempty"`
	CostUSD       float64         `json:"cost_usd,omitempty"`
	Artifacts     []work.Artifact `json:"artifacts,omitempty"`

	Model           string                 `json:"model,omitempty"`
	StartedAt       string                 `json:"started_at,omitempty"`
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
	Mode            RunMode          `json:"mode"`
	Status          OutputStatus     `json:"status"` // OutputStatusCompleted | OutputStatusInterrupted | OutputStatusFailed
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
	artifacts     []work.Artifact
	explicitTodos bool
	userCancelled bool
	todoLines     todoLineBuffer
	info          ActiveRunInfo
	cancel        context.CancelFunc
	runFile       string
	cancelFile    string
	lastPersistAt time.Time
	persistTimer  *time.Timer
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
	OnlyTargetRun    bool `json:"-"`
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
			info.Zone = effectiveVisibilityZone(c.Zone, info.Zone)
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
	if info.CaseID != "" {
		if info.Trigger == "" {
			info.Trigger = string(info.Mode)
		}
		if info.Attempt == "" {
			info.Attempt = work.Start
		}
		parent = context.WithValue(parent, caseArtifactRunKey{}, info.RunID)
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
		}(cancelFile, info.RunID, info.Delegate, info.CaseID, string(info.Mode))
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
		s.updateDockOutput(&ent.info, combined)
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
					s.updateDockOutput(&ent.info, ent.info.LatestOutput+line)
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
