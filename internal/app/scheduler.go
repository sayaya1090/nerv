package app

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sayaya1090/nerv/internal/core/zone"
)

// SchedulerConfig configures periodic background connector polling, idle Dream consolidation, and Stale artifact triage.
type SchedulerConfig struct {
	Enabled          bool          `json:"enabled"`
	SyncInterval     time.Duration `json:"sync_interval"`
	DreamInterval    time.Duration `json:"dream_interval"`
	StaleInterval    time.Duration `json:"stale_interval"`
	OpenStaleCases   bool          `json:"open_stale_cases"`
	AutoProposeCases bool          `json:"auto_propose_cases"`
}

// SchedulerJobStatus reports runtime state and last outcome of one periodic background job.
type SchedulerJobStatus struct {
	Job               string        `json:"job"`
	Kind              string        `json:"kind,omitempty"` // "system"
	Enabled           bool          `json:"enabled"`
	Interval          string        `json:"interval"`
	LastRunAt         string        `json:"last_run_at,omitempty"`
	NextRunAt         string        `json:"next_run_at,omitempty"`
	LastStatus        RoutineStatus `json:"last_status"`
	LastSummary       string        `json:"last_summary,omitempty"`
	ConsecutiveErrors int           `json:"consecutive_errors,omitempty"`
	RunsTotal         int           `json:"runs_total"`
}

// SchedulerStatus summarizes the background daemon's live state for Web Console Runtime (`/agents`) and CLI inspection.
type SchedulerStatus struct {
	Enabled   bool                 `json:"enabled"`
	Running   bool                 `json:"running"`
	Jobs      []SchedulerJobStatus `json:"jobs"`
	Routines  []CompanionRoutine   `json:"routines"`
	UpdatedAt string               `json:"updated_at"`
}

// Scheduler coordinates jittered, backoff-protected background maintenance loops on Service.
type Scheduler struct {
	svc         *Service
	mu          sync.Mutex
	cfg         SchedulerConfig
	running     bool
	hostCtx     context.Context
	cancel      context.CancelFunc
	loopWG      sync.WaitGroup
	onNotify    func(zone.Zone)
	jobs        map[string]*SchedulerJobStatus
	routines    map[string]*CompanionRoutine
	routineRuns []RoutineRunRecord
	routineExec RoutineExecutor
	inFlight    map[string]bool
}

func newScheduler(svc *Service, cfg SchedulerConfig) *Scheduler {
	sc := &Scheduler{
		svc:      svc,
		cfg:      cfg,
		jobs:     make(map[string]*SchedulerJobStatus, 3),
		routines: make(map[string]*CompanionRoutine),
		inFlight: make(map[string]bool, 3),
	}
	sc.resetJobEntriesLocked()
	sc.loadRoutinesLocked()
	sc.loadRoutineRunsLocked()
	sc.recoverInterruptedRoutines()
	return sc
}

func (sc *Scheduler) resetJobEntriesLocked() {
	defs := []struct {
		name string
		dur  time.Duration
	}{
		{"connector_sync", sc.cfg.SyncInterval},
		{"idle_dream", 0}, // Operator-triggered only.
		{"stale_triage", sc.cfg.StaleInterval},
	}
	for _, d := range defs {
		enabled := sc.cfg.Enabled && d.dur > 0
		if d.name == "connector_sync" && sc.svc.DeploymentTier().ForbidsExternalConnectors() {
			enabled = false
		}
		prev := sc.jobs[d.name]
		st := &SchedulerJobStatus{
			Job:        d.name,
			Kind:       "system",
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
	s.scheduler.Reconfigure(cfg)
	return s
}

// Scheduler returns the Service's background Scheduler.
func (s *Service) Scheduler() *Scheduler {
	return s.scheduler
}

// SchedulerStatus returns a zone-filtered snapshot of the background scheduler's jobs and companion routines.
func (s *Service) SchedulerStatus(readerZone zone.Zone) SchedulerStatus {
	return s.Scheduler().Status(readerZone)
}

// SchedulerStatusForWorkspace returns a zone- and workspace-filtered snapshot of the unified scheduler.
func (s *Service) SchedulerStatusForWorkspace(readerZone zone.Zone, workspaceID string) SchedulerStatus {
	return s.Scheduler().StatusFiltered(readerZone, workspaceID, "")
}

// AutoProposeCasesEnabled reports whether automatic Case Proposal generation (`case_propose`) is enabled on intake/sync.
func (s *Service) AutoProposeCasesEnabled() bool {
	if s.scheduler == nil {
		return false
	}
	return s.scheduler.AutoProposeCasesEnabled()
}

// AutoProposeCasesEnabled reports whether `auto_propose_cases` is active in the scheduler configuration.
func (sc *Scheduler) AutoProposeCasesEnabled() bool {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	return sc.cfg.AutoProposeCases
}

// Reconfigure updates intervals/enabled flags in-place and starts or stops active loops whenever bound to a host context.
func (sc *Scheduler) Reconfigure(cfg SchedulerConfig) {
	sc.mu.Lock()
	oldCancel := sc.cancel
	sc.cancel = nil
	sc.running = false
	sc.cfg = cfg
	sc.resetJobEntriesLocked()
	sc.mu.Unlock()

	if oldCancel != nil {
		oldCancel()
		sc.loopWG.Wait()
	}

	sc.mu.Lock()
	defer sc.mu.Unlock()
	if sc.cfg.Enabled && sc.hostCtx != nil && sc.hostCtx.Err() == nil && !sc.running {
		sc.startLoopsLocked()
	}
}

// Start binds the host lifecycle context and notification callback, launching background goroutines if enabled.
func (sc *Scheduler) Start(parent context.Context, onNotify func(zone.Zone)) {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	if parent != nil {
		sc.hostCtx = parent
	}
	if onNotify != nil {
		sc.onNotify = onNotify
	}
	if sc.running {
		return
	}
	if !sc.cfg.Enabled || sc.hostCtx == nil || sc.hostCtx.Err() != nil {
		sc.resetJobEntriesLocked()
		return
	}
	sc.startLoopsLocked()
}

func (sc *Scheduler) startLoopsLocked() {
	if sc.hostCtx == nil || sc.hostCtx.Err() != nil {
		return
	}
	var activeJobs []struct {
		name string
		dur  time.Duration
	}
	if sc.cfg.SyncInterval > 0 && !sc.svc.DeploymentTier().ForbidsExternalConnectors() {
		activeJobs = append(activeJobs, struct {
			name string
			dur  time.Duration
		}{"connector_sync", sc.cfg.SyncInterval})
	}
	if sc.cfg.StaleInterval > 0 {
		activeJobs = append(activeJobs, struct {
			name string
			dur  time.Duration
		}{"stale_triage", sc.cfg.StaleInterval})
	}
	sc.resetJobEntriesLocked()
	hasRoutineLoop := sc.cfg.Enabled
	if len(activeJobs) == 0 && !hasRoutineLoop {
		sc.running = false
		return
	}
	loopCtx, cancel := context.WithCancel(sc.hostCtx)
	sc.cancel = cancel
	sc.running = true
	for _, jb := range activeJobs {
		sc.loopWG.Add(1)
		go sc.runLoop(loopCtx, jb.name, jb.dur)
	}
	if hasRoutineLoop {
		sc.loopWG.Add(1)
		go sc.runRoutineLoop(loopCtx)
	}
	// One-shot startup GC for leftover nerv/work/* branches and orphaned worktrees (#853).
	sc.loopWG.Add(1)
	go func() {
		defer sc.loopWG.Done()
		gcCtx, gcCancel := context.WithTimeout(loopCtx, 15*time.Second)
		defer gcCancel()
		b, w := sc.svc.PruneStaleWorktreesAndBranches(gcCtx)
		if b > 0 || w > 0 {
			log.Printf("worktree gc (startup): pruned %d stale nerv/work/* branch(es), %d orphan worktree(s)", b, w)
		}
	}()
}

// Stop halts any active background scheduler loops and unbinds the host context.
func (sc *Scheduler) Stop() {
	sc.mu.Lock()
	oldCancel := sc.cancel
	sc.cancel = nil
	sc.hostCtx = nil
	sc.running = false
	sc.mu.Unlock()
	if oldCancel != nil {
		oldCancel()
		sc.loopWG.Wait()
	}
}

func (sc *Scheduler) runLoop(ctx context.Context, jobName string, baseInterval time.Duration) {
	defer sc.loopWG.Done()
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

// TriggerNow executes one scheduler job (`connector_sync`, `idle_dream`, `stale_triage`, or `routine:<id>`) immediately.
func (sc *Scheduler) TriggerNow(ctx context.Context, jobName string) (SchedulerJobStatus, error) {
	trimmed := strings.TrimSpace(jobName)
	if strings.HasPrefix(strings.ToLower(trimmed), "routine:") {
		routineID := strings.TrimSpace(trimmed[len("routine:"):])
		rt, err := sc.TriggerRoutineNow(ctx, routineID)
		return SchedulerJobStatus{
			Job:               "routine:" + rt.ID,
			Kind:              "companion",
			Enabled:           rt.Enabled,
			Interval:          rt.Schedule,
			LastRunAt:         rt.LastRunAt,
			NextRunAt:         rt.NextRunAt,
			LastStatus:        rt.LastStatus,
			LastSummary:       rt.LastSummary,
			ConsecutiveErrors: rt.ConsecutiveErrors,
			RunsTotal:         rt.RunsTotal,
		}, err
	}
	clean := strings.ToLower(trimmed)
	switch clean {
	case "connector_sync", "sync":
		clean = "connector_sync"
	case "idle_dream", "dream":
		clean = "idle_dream"
	case "stale_triage", "stale":
		clean = "stale_triage"
	default:
		return SchedulerJobStatus{}, fmt.Errorf("unknown scheduler job %q (want connector_sync, idle_dream, or stale_triage)", jobName)
	}

	sc.mu.Lock()
	if sc.inFlight[clean] {
		var snap SchedulerJobStatus
		if js, ok := sc.jobs[clean]; ok {
			snap = *js
		} else {
			snap = SchedulerJobStatus{Job: clean}
		}
		sc.mu.Unlock()
		return snap, nil
	}
	sc.inFlight[clean] = true
	sc.mu.Unlock()
	defer func() {
		sc.mu.Lock()
		delete(sc.inFlight, clean)
		sc.mu.Unlock()
	}()

	var summary string
	var runErr error
	var touchedOpen bool

	switch clean {
	case "connector_sync":
		summary, touchedOpen, runErr = sc.execConnectorSync(ctx)
	case "idle_dream":
		summary, touchedOpen, runErr = sc.execIdleDream(ctx)
	case "stale_triage":
		summary, touchedOpen, runErr = sc.execStaleTriage(ctx)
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
	if sc.svc.DeploymentTier().ForbidsExternalConnectors() {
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
	proposedCount := 0
	if sc.AutoProposeCasesEnabled() {
		if proposedCaseIDs, pErr := sc.svc.ProposeCasesForUnlinkedIssues(ctx); pErr == nil && len(proposedCaseIDs) > 0 {
			proposedCount = len(proposedCaseIDs)
			for _, cid := range proposedCaseIDs {
				if c, lErr := sc.svc.LoadCase(ctx, cid); lErr == nil && c != nil && c.Zone == zone.Open {
					touchedOpen = true
				}
			}
		}
	}
	if proposedCount > 0 {
		return fmt.Sprintf("커넥터 %d개 점검 완료 (신규 %d건, 갱신 %d건, 케이스 제안 %d건)", synced, opened, updated, proposedCount), touchedOpen, nil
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
	reconciledRels, _ := sc.svc.ReconcileAllScriptReceipts(ctx)
	prunedBr, prunedWt := sc.svc.PruneStaleWorktreesAndBranches(ctx)
	touchedOpen := false
	for _, rel := range reconciledRels {
		if rel.Zone == zone.Open {
			touchedOpen = true
		}
	}
	issues, err := sc.svc.TriageStaleArtifacts(ctx, openCases)
	if err != nil {
		return "", touchedOpen, err
	}
	openedCases := 0
	for _, iss := range issues {
		if iss.ActiveCaseID != "" {
			openedCases++
		}
	}
	var extras []string
	if len(reconciledRels) > 0 {
		extras = append(extras, fmt.Sprintf("스크립트 영수증 %d건 정산", len(reconciledRels)))
	}
	if prunedBr > 0 || prunedWt > 0 {
		extras = append(extras, fmt.Sprintf("잔여 브랜치 %d·워크트리 %d 정리", prunedBr, prunedWt))
	}
	if len(extras) > 0 {
		return fmt.Sprintf("갱신 필요 산출물 이슈 %d건 점검 (연결 케이스 %d건 · %s)", len(issues), openedCases, strings.Join(extras, " · ")), touchedOpen, nil
	}
	return fmt.Sprintf("갱신 필요 산출물 이슈 %d건 점검 (연결 케이스 %d건)", len(issues), openedCases), touchedOpen, nil
}

// Status returns a zone-safe snapshot of all scheduler jobs and companion routines.
func (sc *Scheduler) Status(readerZone zone.Zone) SchedulerStatus {
	return sc.StatusFiltered(readerZone, "", "")
}

// StatusFiltered returns a zone-, workspace-, and seat-filtered snapshot of all scheduler jobs and companion routines.
func (sc *Scheduler) StatusFiltered(readerZone zone.Zone, workspaceID, seatID string) SchedulerStatus {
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
		cp.Kind = "system"
		if readerZone == zone.Open {
			cp.LastSummary = ""
		}
		out = append(out, cp)
	}
	return SchedulerStatus{
		Enabled:   sc.cfg.Enabled,
		Running:   sc.running,
		Jobs:      out,
		Routines:  sc.listRoutinesLocked(readerZone, workspaceID, seatID),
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
