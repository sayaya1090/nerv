package app

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sayaya1090/nerv/internal/core/zone"
)

// SchedulerConfig configures periodic background connector polling, idle Dream consolidation, and Stale artifact triage.
type SchedulerConfig struct {
	Enabled        bool          `json:"enabled"`
	SyncInterval   time.Duration `json:"sync_interval"`
	DreamInterval  time.Duration `json:"dream_interval"`
	StaleInterval  time.Duration `json:"stale_interval"`
	OpenStaleCases bool          `json:"open_stale_cases"`
}

// SchedulerJobStatus reports runtime state and last outcome of one periodic background job.
type SchedulerJobStatus struct {
	Job               string `json:"job"`
	Enabled           bool   `json:"enabled"`
	Interval          string `json:"interval"`
	LastRunAt         string `json:"last_run_at,omitempty"`
	NextRunAt         string `json:"next_run_at,omitempty"`
	LastStatus        string `json:"last_status"` // "idle" | "ok" | "backoff" | "disabled"
	LastSummary       string `json:"last_summary,omitempty"`
	ConsecutiveErrors int    `json:"consecutive_errors,omitempty"`
	RunsTotal         int    `json:"runs_total"`
}

// SchedulerStatus summarizes the background daemon's live state for Web Console Runtime (`/agents`) and CLI inspection.
type SchedulerStatus struct {
	Enabled   bool                 `json:"enabled"`
	Running   bool                 `json:"running"`
	Jobs      []SchedulerJobStatus `json:"jobs"`
	UpdatedAt string               `json:"updated_at"`
}

// Scheduler coordinates jittered, backoff-protected background maintenance loops on Service.
type Scheduler struct {
	svc      *Service
	mu       sync.Mutex
	cfg      SchedulerConfig
	running  bool
	cancel   context.CancelFunc
	onNotify func(zone.Zone)
	jobs     map[string]*SchedulerJobStatus
}

func newScheduler(svc *Service, cfg SchedulerConfig) *Scheduler {
	sc := &Scheduler{
		svc:  svc,
		cfg:  cfg,
		jobs: make(map[string]*SchedulerJobStatus, 3),
	}
	sc.resetJobEntriesLocked()
	return sc
}

func (sc *Scheduler) resetJobEntriesLocked() {
	defs := []struct {
		name string
		dur  time.Duration
	}{
		{"connector_sync", sc.cfg.SyncInterval},
		{"idle_dream", sc.cfg.DreamInterval},
		{"stale_triage", sc.cfg.StaleInterval},
	}
	for _, d := range defs {
		enabled := sc.cfg.Enabled && d.dur > 0
		if d.name == "connector_sync" && sc.svc.deploymentTier == "airgapped" {
			enabled = false
		}
		prev := sc.jobs[d.name]
		st := &SchedulerJobStatus{
			Job:        d.name,
			Enabled:    enabled,
			Interval:   formatIntervalLabel(d.dur),
			LastStatus: "disabled",
		}
		if enabled {
			st.LastStatus = "idle"
		}
		if prev != nil {
			st.LastRunAt = prev.LastRunAt
			st.LastSummary = prev.LastSummary
			st.RunsTotal = prev.RunsTotal
			st.ConsecutiveErrors = prev.ConsecutiveErrors
			if enabled && prev.LastStatus != "disabled" {
				st.LastStatus = prev.LastStatus
			}
		}
		sc.jobs[d.name] = st
	}
}

func formatIntervalLabel(d time.Duration) string {
	if d <= 0 {
		return "off"
	}
	return d.String()
}

// WithScheduler configures or updates the periodic background Scheduler on Service.
func (s *Service) WithScheduler(cfg SchedulerConfig) *Service {
	if s.scheduler == nil {
		s.scheduler = newScheduler(s, cfg)
		return s
	}
	s.scheduler.Reconfigure(cfg)
	return s
}

// Scheduler returns the Service's background Scheduler (creating an idle disabled instance if unset).
func (s *Service) Scheduler() *Scheduler {
	if s.scheduler == nil {
		s.scheduler = newScheduler(s, SchedulerConfig{})
	}
	return s.scheduler
}

// SchedulerStatus returns a zone-filtered snapshot of the background scheduler's jobs.
func (s *Service) SchedulerStatus(readerZone zone.Zone) SchedulerStatus {
	return s.Scheduler().Status(readerZone)
}

// Reconfigure updates intervals/enabled flags in-place and restarts active loops if running.
func (sc *Scheduler) Reconfigure(cfg SchedulerConfig) {
	sc.mu.Lock()
	wasRunning := sc.running
	notify := sc.onNotify
	if sc.cancel != nil {
		sc.cancel()
		sc.cancel = nil
		sc.running = false
	}
	sc.cfg = cfg
	sc.resetJobEntriesLocked()
	sc.mu.Unlock()
	if wasRunning && cfg.Enabled {
		sc.Start(context.Background(), notify)
	}
}

// Start launches background goroutines for enabled scheduler jobs until ctx is cancelled or Stop is called.
func (sc *Scheduler) Start(parent context.Context, onNotify func(zone.Zone)) {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	if sc.running {
		return
	}
	sc.onNotify = onNotify
	if !sc.cfg.Enabled {
		sc.resetJobEntriesLocked()
		return
	}
	loopCtx, cancel := context.WithCancel(parent)
	sc.cancel = cancel
	sc.running = true
	sc.resetJobEntriesLocked()

	if sc.cfg.SyncInterval > 0 && sc.svc.deploymentTier != "airgapped" {
		go sc.runLoop(loopCtx, "connector_sync", sc.cfg.SyncInterval)
	}
	if sc.cfg.DreamInterval > 0 {
		go sc.runLoop(loopCtx, "idle_dream", sc.cfg.DreamInterval)
	}
	if sc.cfg.StaleInterval > 0 {
		go sc.runLoop(loopCtx, "stale_triage", sc.cfg.StaleInterval)
	}
}

// Stop halts any active background scheduler loops.
func (sc *Scheduler) Stop() {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	if sc.cancel != nil {
		sc.cancel()
		sc.cancel = nil
	}
	sc.running = false
}

func (sc *Scheduler) runLoop(ctx context.Context, jobName string, baseInterval time.Duration) {
	for {
		sc.mu.Lock()
		errCount := 0
		if js, ok := sc.jobs[jobName]; ok {
			errCount = js.ConsecutiveErrors
		}
		sc.mu.Unlock()

		wait := computeJitteredBackoff(baseInterval, errCount)
		nextAt := time.Now().UTC().Add(wait).Format(time.RFC3339)
		sc.mu.Lock()
		if js, ok := sc.jobs[jobName]; ok {
			js.NextRunAt = nextAt
		}
		sc.mu.Unlock()

		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		_, _ = sc.TriggerNow(ctx, jobName)
	}
}

// TriggerNow executes one scheduler job (`connector_sync`, `idle_dream`, or `stale_triage`) immediately.
func (sc *Scheduler) TriggerNow(ctx context.Context, jobName string) (SchedulerJobStatus, error) {
	clean := strings.ToLower(strings.TrimSpace(jobName))
	var summary string
	var runErr error
	var touchedOpen bool

	switch clean {
	case "connector_sync", "sync":
		clean = "connector_sync"
		summary, touchedOpen, runErr = sc.execConnectorSync(ctx)
	case "idle_dream", "dream":
		clean = "idle_dream"
		summary, touchedOpen, runErr = sc.execIdleDream(ctx)
	case "stale_triage", "stale":
		clean = "stale_triage"
		summary, touchedOpen, runErr = sc.execStaleTriage(ctx)
	default:
		return SchedulerJobStatus{}, fmt.Errorf("unknown scheduler job %q (want connector_sync, idle_dream, or stale_triage)", jobName)
	}

	nowStr := time.Now().UTC().Format(time.RFC3339)
	sc.mu.Lock()
	js, ok := sc.jobs[clean]
	if !ok {
		js = &SchedulerJobStatus{Job: clean}
		sc.jobs[clean] = js
	}
	js.LastRunAt = nowStr
	js.RunsTotal++
	if runErr != nil {
		js.ConsecutiveErrors++
		js.LastStatus = "backoff"
		js.LastSummary = runErr.Error()
	} else {
		js.ConsecutiveErrors = 0
		js.LastStatus = "ok"
		js.LastSummary = summary
	}
	snap := *js
	notify := sc.onNotify
	sc.mu.Unlock()

	if notify != nil && runErr == nil {
		notify(zone.Secure)
		if touchedOpen {
			notify(zone.Open)
		}
	}
	return snap, runErr
}

func (sc *Scheduler) execConnectorSync(ctx context.Context) (string, bool, error) {
	if sc.svc.deploymentTier == "airgapped" {
		return "폐쇄망 등급으로 외부 동기화 비활성", false, nil
	}
	conns, err := sc.svc.ListConnectors(zone.Secure)
	if err != nil {
		return "", false, err
	}
	synced := 0
	opened := 0
	updated := 0
	touchedOpen := false
	var firstErr error
	for _, c := range conns {
		switch c.Provider {
		case "confluence", "argocd", "prometheus", "slack", "webhook":
			continue
		}
		sum, pErr := sc.svc.PullExternalConnector(ctx, c.Name)
		if pErr != nil {
			if firstErr == nil {
				firstErr = pErr
			}
			continue
		}
		synced++
		opened += sum.IssuesOpened
		updated += sum.IssuesUpdated
		if sum.Zone == zone.Open && (sum.IssuesOpened > 0 || sum.IssuesUpdated > 0 || sum.PRsLinked > 0) {
			touchedOpen = true
		}
	}
	if firstErr != nil && synced == 0 {
		return "", false, firstErr
	}
	return fmt.Sprintf("커넥터 %d개 점검 완료 (신규 %d건, 갱신 %d건)", synced, opened, updated), touchedOpen, nil
}

func (sc *Scheduler) execIdleDream(ctx context.Context) (string, bool, error) {
	if sc.svc.dossiers == nil {
		return "직무 보관함 미연결", false, nil
	}
	seats, err := sc.svc.ListSeats(ctx, zone.Secure)
	if err != nil {
		return "", false, err
	}
	consolidated := 0
	touchedOpen := false
	ids := make([]string, 0, len(seats))
	for id := range seats {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		st := seats[id]
		dos, dErr := sc.svc.dossiers.LoadDossier(ctx, st.SeatID, st.Zone)
		if dErr != nil || dos == nil {
			continue
		}
		cands := dos.ExtractAutoDreamCandidates()
		if len(cands) == 0 && !dos.ShouldTriggerDream() {
			continue
		}
		if _, rErr := sc.svc.RunDreamConsolidation(ctx, st.SeatID, st.Zone, cands, nil); rErr == nil {
			consolidated++
			if st.Zone == zone.Open {
				touchedOpen = true
			}
		}
	}
	return fmt.Sprintf("유휴 좌석 점검 완료 (공고화 %d석)", consolidated), touchedOpen, nil
}

func (sc *Scheduler) execStaleTriage(ctx context.Context) (string, bool, error) {
	sc.mu.Lock()
	openCases := sc.cfg.OpenStaleCases
	sc.mu.Unlock()
	issues, err := sc.svc.TriageStaleArtifacts(ctx, openCases)
	if err != nil {
		return "", false, err
	}
	openedCases := 0
	for _, iss := range issues {
		if iss.ActiveCaseID != "" {
			openedCases++
		}
	}
	return fmt.Sprintf("갱신 필요 산출물 이슈 %d건 점검 (연결 케이스 %d건)", len(issues), openedCases), false, nil
}

// Status returns a zone-safe snapshot of all scheduler jobs (redacting secure error details for open viewers).
func (sc *Scheduler) Status(readerZone zone.Zone) SchedulerStatus {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	order := []string{"connector_sync", "idle_dream", "stale_triage"}
	out := make([]SchedulerJobStatus, 0, len(order))
	for _, name := range order {
		js, ok := sc.jobs[name]
		if !ok {
			continue
		}
		cp := *js
		if readerZone == zone.Open && cp.LastStatus == "backoff" {
			cp.LastSummary = "관리자 구역에서 상태 확인 필요"
		}
		out = append(out, cp)
	}
	return SchedulerStatus{
		Enabled:   sc.cfg.Enabled,
		Running:   sc.running,
		Jobs:      out,
		UpdatedAt: time.Now().UTC().Format(time.RFC3339),
	}
}

func computeJitteredBackoff(base time.Duration, consecutiveErrors int) time.Duration {
	if base <= 0 {
		base = time.Minute
	}
	d := base
	for i := 0; i < consecutiveErrors && i < 4; i++ {
		d *= 2
	}
	maxWait := 30 * time.Minute
	if d > maxWait {
		d = maxWait
	}
	// Apply +/-10% cryptographic jitter to prevent synchronized thundering-herd spikes.
	var buf [2]byte
	_, _ = rand.Read(buf[:])
	frac := (float64(binary.LittleEndian.Uint16(buf[:]))/65535.0)*0.2 - 0.1
	jittered := time.Duration(float64(d) * (1.0 + frac))
	if jittered < 50*time.Millisecond {
		jittered = 50 * time.Millisecond
	}
	return jittered
}
