package web

import (
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

type companionWorkloadItem struct {
	Progress         *app.CaseProgress  `json:"progress,omitempty"`
	QueuePosition    int                `json:"queue_position,omitempty"`
	Kind             WorkloadItemKind   `json:"kind"` // WorkloadItemKindCase | WorkloadItemKindRoutine
	ID               string             `json:"id"`
	Title            string             `json:"title"`
	Status           WorkloadItemStatus `json:"status"` // "running" | "queued" | "pending" | "ok" | "error" | "scheduled"
	At               string             `json:"at,omitempty"`
	Schedule         string             `json:"schedule,omitempty"`
	DurationMS       int64              `json:"duration_ms,omitempty"`
	TodoTotal        int                `json:"todo_total,omitempty"`
	TodoCompleted    int                `json:"todo_completed,omitempty"`
	TodoCurrentIndex int                `json:"todo_current_index,omitempty"`
	TodoCurrentTitle string             `json:"todo_current_title,omitempty"`
}

func summarizeCaseTodoProgress(steps []app.CaseStep) (total, completed, currentIdx int, currentTitle string) {
	list := steps
	if len(list) == 1 && len(list[0].Todos) > 0 {
		list = list[0].Todos
	}
	if len(list) == 0 {
		return 0, 0, 0, ""
	}
	total = len(list)
	firstPendingIdx := 0
	firstPendingTitle := ""
	firstFailedIdx := 0
	firstFailedTitle := ""
	for i, st := range list {
		status := app.NormalizeCaseStepStatus(string(st.Status))
		title := strings.TrimSpace(st.Title)
		switch status {
		case app.CaseStepDone, app.CaseStepSkipped:
			completed++
		case app.CaseStepInProgress:
			if currentIdx == 0 {
				currentIdx = i + 1
				currentTitle = title
			}
		case app.CaseStepPending:
			if firstPendingIdx == 0 {
				firstPendingIdx = i + 1
				firstPendingTitle = title
			}
		case app.CaseStepFailed:
			if firstFailedIdx == 0 {
				firstFailedIdx = i + 1
				firstFailedTitle = title
			}
		}
	}
	if currentIdx == 0 {
		switch {
		case firstPendingIdx > 0:
			currentIdx = firstPendingIdx
			currentTitle = firstPendingTitle
		case firstFailedIdx > 0:
			currentIdx = firstFailedIdx
			currentTitle = firstFailedTitle
		default:
			currentIdx = total
			currentTitle = strings.TrimSpace(list[total-1].Title)
		}
	}
	return total, completed, currentIdx, currentTitle
}

type companionWorkloadSummary struct {
	SeatID              string                  `json:"seat_id"`
	DisplayName         string                  `json:"display_name,omitempty"`
	ArchetypeID         string                  `json:"archetype_id,omitempty"`
	Delegate            string                  `json:"delegate"`
	Model               string                  `json:"model,omitempty"`
	Zone                zone.Zone               `json:"zone"`
	Status              WorkloadSeatStatus      `json:"status"` // "running" | "scheduled" | "idle"
	CasesCount24h       int                     `json:"cases_count_24h"`
	RoutinesCount24h    int                     `json:"routines_count_24h"`
	CasesCount7d        int                     `json:"cases_count_7d"`
	RoutinesCount7d     int                     `json:"routines_count_7d"`
	ActiveMinutes24h    int                     `json:"active_minutes_24h"`
	ActiveMinutes7d     int                     `json:"active_minutes_7d"`
	ActiveRoutinesCount int                     `json:"active_routines_count"`
	RunningCount        int                     `json:"running_count"`
	RecentTotal         int                     `json:"recent_total,omitempty"`
	UpcomingTotal       int                     `json:"upcoming_total,omitempty"`
	CurrentWork         []companionWorkloadItem `json:"current_work,omitempty"`
	RecentWork          []companionWorkloadItem `json:"recent_work,omitempty"`
	UpcomingWork        []companionWorkloadItem `json:"upcoming_work,omitempty"`
}

func (s *Server) buildCompanionWorkloads(
	z zone.Zone,
	allSeats map[string]archetype.Seat,
	allowedSeats map[string]bool,
	loadedCases []*caseflow.Case,
	activeRuns []app.ActiveRunInfo,
	routines []app.CompanionRoutine,
	progressByCase map[string]*app.CaseProgress,
) []companionWorkloadSummary {
	now := time.Now().UTC()
	cutoff24h := now.Add(-24 * time.Hour)
	cutoff7d := now.Add(-7 * 24 * time.Hour)
	parseTS := func(raw string) time.Time {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return time.Time{}
		}
		if ts, err := time.Parse(time.RFC3339Nano, raw); err == nil {
			return ts
		}
		if ts, err := time.Parse(time.RFC3339, raw); err == nil {
			return ts
		}
		return time.Time{}
	}

	caseByID := make(map[string]*caseflow.Case, len(loadedCases))
	for _, c := range loadedCases {
		if c != nil {
			caseByID[c.ID] = c
		}
	}

	type todoProgress struct {
		total        int
		completed    int
		currentIndex int
		currentTitle string
	}
	todoProgressByCase := make(map[string]todoProgress)
	applyCaseTodoProgress := func(item *companionWorkloadItem, c *caseflow.Case) {
		if item == nil || item.Kind != WorkloadItemKindCase || c == nil || s.svc == nil {
			return
		}
		prog, cached := todoProgressByCase[c.ID]
		if !cached {
			steps := s.svc.ListCaseSteps(c.ID, z, c.Zone)
			t, comp, idx, title := summarizeCaseTodoProgress(steps)
			prog = todoProgress{total: t, completed: comp, currentIndex: idx, currentTitle: title}
			todoProgressByCase[c.ID] = prog
		}
		if prog.total > 0 {
			item.TodoTotal = prog.total
			item.TodoCompleted = prog.completed
			item.TodoCurrentIndex = prog.currentIndex
			item.TodoCurrentTitle = prog.currentTitle
		}
	}

	type seatAcc struct {
		summary          companionWorkloadSummary
		seenCurrent      map[string]bool
		recentCaseByID   map[string]companionWorkloadItem
		seenCase24h      map[string]bool
		seenCase7d       map[string]bool
		durationMs24h    int64
		durationMs7d     int64
		recentCandidates []companionWorkloadItem
		upcomingCases    []companionWorkloadItem
		upcomingRoutines []companionWorkloadItem
	}
	bySeat := make(map[string]*seatAcc, len(allSeats))
	ensureSeat := func(seatID string, st *archetype.Seat) *seatAcc {
		if acc, ok := bySeat[seatID]; ok {
			return acc
		}
		var sum companionWorkloadSummary
		sum.SeatID = seatID
		sum.Zone = z
		if st != nil {
			sum.DisplayName = st.DisplayName
			sum.ArchetypeID = string(st.ArchetypeID)
			sum.Delegate = st.Delegate
			sum.Model = st.Model
			sum.Zone = st.Zone
		}
		acc := &seatAcc{
			summary:        sum,
			seenCurrent:    make(map[string]bool),
			recentCaseByID: make(map[string]companionWorkloadItem),
			seenCase24h:    make(map[string]bool),
			seenCase7d:     make(map[string]bool),
		}
		bySeat[seatID] = acc
		return acc
	}

	for id, st := range allSeats {
		if z == zone.Open && st.Zone != zone.Open {
			continue
		}
		if allowedSeats != nil && !allowedSeats[id] {
			continue
		}
		stCopy := st
		ensureSeat(id, &stCopy)
	}

	// 1. Active runs (currently running cases & routines)
	runningCasesBySeat := make(map[string]map[string]bool)
	for _, run := range activeRuns {
		sid := strings.TrimSpace(run.SeatID)
		if sid == "" || (z == zone.Open && run.Zone != zone.Open) {
			continue
		}
		if allowedSeats != nil && !allowedSeats[sid] {
			continue
		}
		acc := ensureSeat(sid, nil)
		if acc.summary.Delegate == "" {
			acc.summary.Delegate = run.Delegate
		}
		isRoutine := run.Mode == "routine" || strings.HasPrefix(run.TaskID, "routine:")
		kind := WorkloadItemKindCase
		itemID := strings.TrimSpace(run.CaseID)
		title := strings.TrimSpace(run.RequestSummary)
		if isRoutine {
			kind = WorkloadItemKindRoutine
			itemID = strings.TrimPrefix(run.TaskID, "routine:")
			if itemID == "" {
				itemID = run.RunID
			}
		} else {
			if p := progressByCase[itemID]; p != nil && (p.History || p.State == "blocked" || p.State == "decision" || p.ExecutionState == "finished") {
				continue
			}
			if c := caseByID[itemID]; c != nil {
				if c.Aborted || s.svc.GetCaseArchive(c.ID, z, c.Zone).Archived {
					continue
				}
				if strings.TrimSpace(c.Goal) != "" {
					title = c.Goal
				}
			}
			if itemID != "" {
				if runningCasesBySeat[sid] == nil {
					runningCasesBySeat[sid] = make(map[string]bool)
				}
				runningCasesBySeat[sid][itemID] = true
			}
		}
		if title == "" {
			title = itemID
		}
		key := workloadItemKey(kind, itemID)
		if !acc.seenCurrent[key] {
			acc.seenCurrent[key] = true
			wItem := companionWorkloadItem{
				Kind:   kind,
				ID:     itemID,
				Title:  title,
				Status: WorkloadItemStatusRunning,
				At:     run.StartedAt,
			}
			if kind == WorkloadItemKindCase {
				if c, p := caseByID[itemID], progressByCase[itemID]; c != nil && p != nil {
					current := p.ApplyRuntime(c, false, []app.ActiveRunInfo{run})
					wItem.Progress = &current
				}
				applyCaseTodoProgress(&wItem, caseByID[itemID])
			}
			acc.summary.CurrentWork = append(acc.summary.CurrentWork, wItem)
		}
		if ts := parseTS(run.StartedAt); !ts.IsZero() && now.After(ts) {
			elapsedMs := now.Sub(ts).Milliseconds()
			acc.durationMs24h += elapsedMs
			acc.durationMs7d += elapsedMs
		}
	}

	positions := s.queuedCasePositions()
	// 2. Case outputs & assigned waiting cases
	for _, c := range loadedCases {
		if c == nil || (z == zone.Open && c.Zone != zone.Open) {
			continue
		}
		isArchived := s.svc.GetCaseArchive(c.ID, z, c.Zone).Archived
		isFinal := isArchived || c.Aborted || c.State == caseflow.Verified || c.State == caseflow.Closed
		// Historical failures remain visible on the case and parent, never as successful work.
		progress := progressByCase[c.ID]
		if progress != nil && progress.History {
			continue
		}
		assignedSeat := strings.TrimSpace(c.AssignedSeat)
		outputs := s.svc.CaseAgentOutputsForLoaded(c, z, activeRuns)
		for _, out := range outputs {
			sid := strings.TrimSpace(out.SeatID)
			if sid == "" {
				continue
			}
			if allowedSeats != nil && !allowedSeats[sid] {
				continue
			}
			acc, ok := bySeat[sid]
			if !ok {
				continue
			}
			ts := parseTS(out.CreatedAt)
			if !ts.IsZero() {
				if !ts.Before(cutoff7d) {
					acc.seenCase7d[c.ID] = true
					acc.durationMs7d += out.DurationMS
				}
				if !ts.Before(cutoff24h) {
					acc.seenCase24h[c.ID] = true
					acc.durationMs24h += out.DurationMS
				}
			}
			// A non-final case still assigned to this seat belongs in upcoming_work (queued),
			// not in recent_work (done), so it never appears in both columns at once.
			// For another seat (sid != assignedSeat) on a non-final case, only explicit peer
			// collaboration outputs (mode == "peer") count as completed collaborator work;
			// prior-assignee execute/auto_pr/consult turns must not mark an unfinished case as done.
			if !isFinal && sid != assignedSeat && !strings.EqualFold(strings.TrimSpace(string(out.Mode)), "peer") {
				continue
			}
			if bucket, ok := classifyCaseWorkloadBucket(runningCasesBySeat[sid][c.ID], isFinal, isArchived, sid == assignedSeat); ok && bucket == WorkloadBucketDone {
				st := WorkloadItemStatusOK
				if out.Status.IsFailure() {
					st = WorkloadItemStatusError
				}
				title := strings.TrimSpace(c.Goal)
				if title == "" {
					title = strings.TrimSpace(out.Headline)
				}
				if title == "" {
					title = c.ID
				}
				cand := companionWorkloadItem{
					Kind:       WorkloadItemKindCase,
					ID:         c.ID,
					Title:      title,
					Status:     st,
					At:         out.CreatedAt,
					DurationMS: out.DurationMS,
				}
				applyCaseTodoProgress(&cand, c)
				if prev, exists := acc.recentCaseByID[c.ID]; !exists || strings.Compare(cand.At, prev.At) >= 0 {
					acc.recentCaseByID[c.ID] = cand
				}
			}
		}

		// Assigned waiting / active cases not currently running
		sid := assignedSeat
		if sid == "" || (allowedSeats != nil && !allowedSeats[sid]) {
			continue
		}
		acc, ok := bySeat[sid]
		if !ok {
			continue
		}
		if bucket, ok := classifyCaseWorkloadBucket(runningCasesBySeat[sid][c.ID], isFinal, isArchived, true); ok {
			switch bucket {
			case WorkloadBucketQueued:
				uItem := companionWorkloadItem{Progress: progress, QueuePosition: positions[c.ID],
					Kind:   WorkloadItemKindCase,
					ID:     c.ID,
					Title:  c.Goal,
					Status: WorkloadItemStatus(c.State),
				}
				if progress != nil {
					current := progress.ApplyRuntime(c, positions[c.ID] > 0, nil)
					uItem.Progress = &current
				}
				if progress != nil && (progress.State == "blocked" || progress.State == "decision") {
					uItem.QueuePosition = 0
					uItem.Status = WorkloadItemStatus(progress.State)
				}
				applyCaseTodoProgress(&uItem, c)
				acc.upcomingCases = append(acc.upcomingCases, uItem)
			case WorkloadBucketDone:
				if !c.Aborted && (c.State == caseflow.Verified || c.State == caseflow.Closed) {
					if _, exists := acc.recentCaseByID[c.ID]; !exists {
						title := strings.TrimSpace(c.Goal)
						if title == "" {
							title = c.ID
						}
						rItem := companionWorkloadItem{
							Kind:   WorkloadItemKindCase,
							ID:     c.ID,
							Title:  title,
							Status: WorkloadItemStatusOK,
						}
						applyCaseTodoProgress(&rItem, c)
						acc.recentCaseByID[c.ID] = rItem
					}
				}
			}
		}
		if c.Appetite.SpentMinutes > 0 && acc.durationMs7d == 0 && len(outputs) == 0 {
			acc.seenCase7d[c.ID] = true
			acc.durationMs7d += int64(c.Appetite.SpentMinutes) * 60_000
		}
	}

	// 3. Companion autonomous routines
	for _, rt := range routines {
		sid := strings.TrimSpace(rt.SeatID)
		if sid == "" || (z == zone.Open && rt.Zone != zone.Open) {
			continue
		}
		if allowedSeats != nil && !allowedSeats[sid] {
			continue
		}
		acc, ok := bySeat[sid]
		if !ok {
			continue
		}
		if rt.LastStatus == "running" {
			key := workloadItemKey(WorkloadItemKindRoutine, rt.ID)
			if !acc.seenCurrent[key] {
				acc.seenCurrent[key] = true
				acc.summary.CurrentWork = append(acc.summary.CurrentWork, companionWorkloadItem{
					Kind:     WorkloadItemKindRoutine,
					ID:       rt.ID,
					Title:    rt.Title,
					Status:   WorkloadItemStatusRunning,
					At:       rt.LastRunAt,
					Schedule: rt.Schedule,
				})
			}
		}
		if rt.Enabled && !rt.AutoPaused {
			acc.summary.ActiveRoutinesCount++
			acc.upcomingRoutines = append(acc.upcomingRoutines, companionWorkloadItem{
				Kind:     WorkloadItemKindRoutine,
				ID:       rt.ID,
				Title:    rt.Title,
				Status:   WorkloadItemStatusScheduled,
				At:       rt.NextRunAt,
				Schedule: rt.Schedule,
			})
		}
		if ts := parseTS(rt.LastRunAt); !ts.IsZero() && rt.LastStatus != "running" && !acc.seenCurrent[workloadItemKey(WorkloadItemKindRoutine, rt.ID)] {
			if !ts.Before(cutoff7d) {
				acc.summary.RoutinesCount7d++
			}
			if !ts.Before(cutoff24h) {
				acc.summary.RoutinesCount24h++
			}
			st := WorkloadItemStatusOK
			if rt.LastStatus == "backoff" || rt.LastStatus == "paused" || rt.LastError != "" {
				st = WorkloadItemStatusError
			}
			acc.recentCandidates = append(acc.recentCandidates, companionWorkloadItem{
				Kind:     WorkloadItemKindRoutine,
				ID:       rt.ID,
				Title:    rt.Title,
				Status:   st,
				At:       rt.LastRunAt,
				Schedule: rt.Schedule,
			})
		}
	}

	out := make([]companionWorkloadSummary, 0, len(bySeat))
	for _, acc := range bySeat {
		sum := acc.summary
		sum.CasesCount24h = len(acc.seenCase24h)
		sum.CasesCount7d = len(acc.seenCase7d)
		sum.ActiveMinutes24h = int((acc.durationMs24h + 30_000) / 60_000)
		sum.ActiveMinutes7d = int((acc.durationMs7d + 30_000) / 60_000)
		sum.RunningCount = len(sum.CurrentWork)

		// Enforce strict per-companion mutual exclusion across buckets for cases:
		// WorkloadBucketRunning.Priority() > WorkloadBucketDone.Priority() > WorkloadBucketQueued.Priority().
		caseBucketByID := make(map[string]WorkloadBucket, len(sum.CurrentWork)+len(acc.recentCaseByID)+len(acc.upcomingCases))
		for _, item := range sum.CurrentWork {
			if item.Kind == WorkloadItemKindCase && item.ID != "" {
				caseBucketByID[item.ID] = WorkloadBucketRunning
			}
		}
		for cid, item := range acc.recentCaseByID {
			if prev, exists := caseBucketByID[cid]; exists && prev.Priority() >= WorkloadBucketDone.Priority() {
				continue
			}
			caseBucketByID[cid] = WorkloadBucketDone
			acc.recentCandidates = append(acc.recentCandidates, item)
		}
		slices.SortFunc(acc.recentCandidates, func(a, b companionWorkloadItem) int {
			if cmp := strings.Compare(b.At, a.At); cmp != 0 {
				return cmp
			}
			return strings.Compare(a.ID, b.ID)
		})
		sum.RecentTotal = len(acc.recentCandidates)
		const maxWorkloadListItems = 20
		if len(acc.recentCandidates) > maxWorkloadListItems {
			acc.recentCandidates = acc.recentCandidates[:maxWorkloadListItems]
		}
		sum.RecentWork = acc.recentCandidates

		slices.SortFunc(acc.upcomingRoutines, func(a, b companionWorkloadItem) int {
			if a.At == "" && b.At == "" {
				return strings.Compare(a.Title, b.Title)
			}
			if a.At == "" {
				return 1
			}
			if b.At == "" {
				return -1
			}
			return strings.Compare(a.At, b.At)
		})
		slices.SortStableFunc(acc.upcomingCases, func(a, b companionWorkloadItem) int {
			hasA := a.QueuePosition > 0
			hasB := b.QueuePosition > 0
			if hasA != hasB {
				if hasA {
					return -1
				}
				return 1
			}
			if hasA && hasB && a.QueuePosition != b.QueuePosition {
				return a.QueuePosition - b.QueuePosition
			}
			return 0
		})
		upcoming := make([]companionWorkloadItem, 0, len(acc.upcomingCases)+len(acc.upcomingRoutines))
		for _, item := range acc.upcomingCases {
			if item.Kind == WorkloadItemKindCase && item.ID != "" {
				if prev, exists := caseBucketByID[item.ID]; exists && prev.Priority() >= WorkloadBucketQueued.Priority() {
					continue
				}
				caseBucketByID[item.ID] = WorkloadBucketQueued
			}
			upcoming = append(upcoming, item)
		}
		upcoming = append(upcoming, acc.upcomingRoutines...)
		sum.UpcomingTotal = len(upcoming)
		if len(upcoming) > maxWorkloadListItems {
			upcoming = upcoming[:maxWorkloadListItems]
		}
		sum.UpcomingWork = upcoming

		switch {
		case sum.RunningCount > 0:
			sum.Status = WorkloadSeatStatusRunning
		case len(sum.UpcomingWork) > 0 || sum.ActiveRoutinesCount > 0:
			sum.Status = WorkloadSeatStatusScheduled
		default:
			sum.Status = WorkloadSeatStatusIdle
		}
		out = append(out, sum)
	}

	// CASE-NERV-1037: Keep default companion order deterministic by SeatID regardless of
	// live execution status so rows do not jump when cases transition queued -> running -> done.
	slices.SortFunc(out, func(a, b companionWorkloadSummary) int {
		return strings.Compare(a.SeatID, b.SeatID)
	})
	return out
}
