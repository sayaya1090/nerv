package app

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/telemetry"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// SeatUsageRow summarizes token consumption, retry waste, and first-pass verification efficiency per Seat.
type SeatUsageRow struct {
	DisplayName       string    `json:"display_name,omitempty"`
	SeatID            string    `json:"seat_id"`
	Zone              zone.Zone `json:"zone"`
	RunsTotal         int       `json:"runs_total"`
	TokensUsed        int       `json:"tokens_used"`
	RetryWasteTokens  int       `json:"retry_waste_tokens"`
	GatesPassed       int       `json:"gates_passed"`
	GatesTotal        int       `json:"gates_total"`
	FirstPassGates    int       `json:"first_pass_gates"`
	FirstPassGateRate float64   `json:"first_pass_gate_rate"`
	DurationMS        int64     `json:"duration_ms"`
}

// DelegateUsageRow summarizes runtime execution efficiency per CLI Delegate harness.
type DelegateUsageRow struct {
	Delegate          string  `json:"delegate"`
	ModelFamily       string  `json:"model_family"`
	RunsTotal         int     `json:"runs_total"`
	TokensUsed        int     `json:"tokens_used"`
	RetryWasteTokens  int     `json:"retry_waste_tokens"`
	GatesPassed       int     `json:"gates_passed"`
	GatesTotal        int     `json:"gates_total"`
	FirstPassGates    int     `json:"first_pass_gates"`
	FirstPassGateRate float64 `json:"first_pass_gate_rate"`
	DurationMS        int64   `json:"duration_ms"`
}

// CaseUsageRow summarizes appetite burn, token usage, retry waste, and gate pass rate per Case.
type CaseUsageRow struct {
	CaseID            string             `json:"case_id"`
	Zone              zone.Zone          `json:"zone"`
	State             caseflow.HillState `json:"state"`
	Archived          bool               `json:"archived,omitempty"`
	TokensUsed        int                `json:"tokens_used"`
	RetryWasteTokens  int                `json:"retry_waste_tokens"`
	SpentMinutes      int                `json:"spent_minutes"`
	MaxMinutes        int                `json:"max_minutes"`
	SpentCostUSD      float64            `json:"spent_cost_usd"`
	MaxCostUSD        float64            `json:"max_cost_usd"`
	GatesPassed       int                `json:"gates_passed"`
	GatesTotal        int                `json:"gates_total"`
	FirstPassGateRate float64            `json:"first_pass_gate_rate"`
}

// ReleaseUsageRow summarizes appetite burn, token usage, retry waste, and gate pass rate per Release
// by aggregating across its included Cases.
type ReleaseUsageRow struct {
	ReleaseID         string                `json:"release_id"`
	Version           string                `json:"version"`
	Title             string                `json:"title"`
	Zone              zone.Zone             `json:"zone"`
	State             delivery.ReleaseState `json:"state"`
	CaseCount         int                   `json:"case_count"`
	TokensUsed        int                   `json:"tokens_used"`
	RetryWasteTokens  int                   `json:"retry_waste_tokens"`
	SpentMinutes      int                   `json:"spent_minutes"`
	MaxMinutes        int                   `json:"max_minutes"`
	SpentCostUSD      float64               `json:"spent_cost_usd"`
	MaxCostUSD        float64               `json:"max_cost_usd"`
	GatesPassed       int                   `json:"gates_passed"`
	GatesTotal        int                   `json:"gates_total"`
	FirstPassGateRate float64               `json:"first_pass_gate_rate"`
}

// UsageProjection aggregates token consumption, retry waste, first-pass gate rates, and rubber-stamp
// approval quality strictly within readerZone's visibility boundary (docs/WEB_UI.md §4.5).
type UsageProjection struct {
	CacheUsage            *port.CacheUsage                 `json:"cache_usage,omitempty"`
	Zone                  zone.Zone                        `json:"zone"`
	TotalTokens           int                              `json:"total_tokens"`
	TotalRetryWasteTokens int                              `json:"total_retry_waste_tokens"`
	TotalSpentCostUSD     float64                          `json:"total_spent_cost_usd"`
	FirstPassGateRate     float64                          `json:"first_pass_gate_rate"`
	BySeat                []SeatUsageRow                   `json:"by_seat"`
	ByDelegate            []DelegateUsageRow               `json:"by_delegate"`
	ByCase                []CaseUsageRow                   `json:"by_case"`
	ByRelease             []ReleaseUsageRow                `json:"by_release"`
	ApprovalQuality       telemetry.ApprovalQualityMetrics `json:"approval_quality"`
}

// ComputeUsageProjection projects `cell.completed`, `gate.evaluated`, and `decision.*` events without adding
// any new ledger event schema, strictly omitting `secure` Cases, Seats, tasks, and decisions when `readerZone == zone.Open`.
func (s *Service) ComputeUsageProjection(ctx context.Context, readerZone zone.Zone) (UsageProjection, error) {
	return s.computeUsageProjection(ctx, readerZone, nil)
}

// ComputeUsageProjectionForWorkspace projects usage, token burn, and approval quality strictly
// scoped to a single workspace's cases, releases, and assigned seats.
func (s *Service) ComputeUsageProjectionForWorkspace(ctx context.Context, readerZone zone.Zone, ws *workspace.Workspace) (UsageProjection, error) {
	return s.computeUsageProjection(ctx, readerZone, ws)
}

func (s *Service) computeUsageProjection(ctx context.Context, readerZone zone.Zone, ws *workspace.Workspace) (UsageProjection, error) {
	if !readerZone.Valid() {
		return UsageProjection{}, zone.ErrInvalidZone
	}
	var allowedSeats map[string]bool
	if ws != nil {
		allowedSeats = make(map[string]bool, len(ws.Seats))
		for _, sid := range ws.Seats {
			if clean := strings.TrimSpace(sid); clean != "" {
				allowedSeats[clean] = true
			}
		}
	}
	proj := UsageProjection{
		Zone:       readerZone,
		BySeat:     []SeatUsageRow{},
		ByDelegate: []DelegateUsageRow{},
		ByCase:     []CaseUsageRow{},
		ByRelease:  []ReleaseUsageRow{},
	}

	addCacheUsage := func(u *port.CacheUsage) {
		if u == nil {
			return
		}
		if proj.CacheUsage == nil {
			proj.CacheUsage = &port.CacheUsage{}
		}
		proj.CacheUsage.InputTokens += u.InputTokens
		proj.CacheUsage.ReadTokens += u.ReadTokens
		proj.CacheUsage.OutputTokens += u.OutputTokens
	}
	seats, err := s.ListSeats(ctx, readerZone)
	if err != nil {
		return proj, err
	}

	rolledBackCases := make(map[string]bool)
	relsByID, rErr := s.ListReleases(ctx, readerZone)
	if rErr == nil {
		for _, rel := range relsByID {
			if ws != nil && rel.WorkspaceID != ws.ID {
				continue
			}
			if rel.State == delivery.ReleaseRolledBack {
				for _, cid := range rel.IncludedCases {
					rolledBackCases[cid] = true
				}
				if rel.Deployment.DeployCaseID != "" {
					rolledBackCases[rel.Deployment.DeployCaseID] = true
				}
			}
		}
	}

	seatAgg := make(map[string]*SeatUsageRow)
	for id, st := range seats {
		if readerZone == zone.Open && st.Zone != zone.Open {
			continue
		}
		if allowedSeats != nil && !allowedSeats[id] {
			continue
		}
		for _, turn := range s.seatHistory(st) {
			if ws != nil && turn.WorkspaceID != ws.ID {
				continue
			}
			addCacheUsage(turn.CacheUsage)
		}
		seatAgg[id] = &SeatUsageRow{SeatID: id, DisplayName: st.DisplayName, Zone: st.Zone}
	}
	delAgg := make(map[string]*DelegateUsageRow)
	var decisionSamples []telemetry.DecisionAuditSample

	caseIDs, err := s.store.ListCases(ctx)
	if err != nil {
		return proj, err
	}
	slices.Sort(caseIDs)

	totalTasksEvaluated := 0
	totalFirstPassTasks := 0
	type cellRunKey struct {
		taskID string
		seat   string
		tokens int
	}
	recordedRunIDs := make(map[string]bool)
	caseIdxByID := make(map[string]int)

	for _, cid := range caseIDs {
		c, err := s.LoadCase(ctx, cid)
		if err != nil {
			return proj, err
		}
		if readerZone == zone.Open && c.Zone != zone.Open {
			continue
		}
		if ws != nil && c.WorkspaceID != ws.ID {
			continue
		}
		evs, err := s.store.ReadCase(ctx, cid, 0)
		if err != nil {
			return proj, err
		}

		// Determine visible task set in open zone so mixed-case secure tasks are never aggregated into open views!
		var latestPact *pact.Pact
		for _, ev := range evs {
			if ev.Type == ledger.PactDrafted || ev.Type == ledger.PactRevised {
				var pw struct {
					Pact *pact.Pact `json:"pact"`
				}
				if json.Unmarshal(ev.Data, &pw) == nil && pw.Pact != nil && len(pw.Pact.Tasks) > 0 {
					latestPact = pw.Pact
				}
			}
		}
		taskZones := make(map[string]zone.Zone)
		if latestPact != nil {
			for _, t := range latestPact.Tasks {
				taskZones[t.TaskID] = t.Zone
			}
		}

		type pendingCellRun struct {
			seat     string
			delegate string
			family   string
			tokens   int
			durMS    int64
		}
		lastCellByTask := make(map[string]pendingCellRun)
		fanOutWaveByTask := make(map[string][]pendingCellRun)
		splitWasteByTask := make(map[string]pendingCellRun)
		attemptsByTask := make(map[string]int)
		passedByTask := make(map[string]bool)
		firstPassByTask := make(map[string]bool)
		reqTimeByDec := make(map[string]time.Time)
		reqItemByDec := make(map[string]caseflow.DecisionItem)
		cellCompletedCounts := make(map[cellRunKey]int)
		hadRetryExhausted := false
		wasAbortedOrDiscarded := false
		var caseSamples []telemetry.DecisionAuditSample

		caseRow := CaseUsageRow{
			CaseID:       c.ID,
			Zone:         c.Zone,
			State:        c.State,
			Archived:     s.GetCaseArchive(c.ID, readerZone, c.Zone).Archived,
			SpentMinutes: c.Appetite.SpentMinutes,
			MaxMinutes:   c.Appetite.MaxMinutes,
			SpentCostUSD: c.Appetite.SpentCostUSD,
			MaxCostUSD:   c.Appetite.MaxCostUSD,
		}
		proj.TotalSpentCostUSD += c.Appetite.SpentCostUSD

		addWaste := func(r pendingCellRun, sign int) {
			if r.tokens <= 0 {
				return
			}
			delta := r.tokens * sign
			caseRow.RetryWasteTokens += delta
			proj.TotalRetryWasteTokens += delta
			if sr := seatAgg[r.seat]; sr != nil {
				sr.RetryWasteTokens += delta
			}
			if dr := delAgg[r.delegate]; dr != nil {
				dr.RetryWasteTokens += delta
			}
		}

		for _, ev := range evs {
			switch ev.Type {
			case ledger.CellCompleted:
				var cp struct {
					CacheUsage  *port.CacheUsage `json:"cache_usage"`
					TaskID      string           `json:"task_id"`
					Seat        string           `json:"seat"`
					Delegate    string           `json:"delegate"`
					ModelFamily string           `json:"model_family"`
					DurationMS  int64            `json:"duration_ms"`
					TokensUsed  int              `json:"tokens_used"`
					FanOutSlot  int              `json:"fan_out_slot"`
				}
				if json.Unmarshal(ev.Data, &cp) != nil {
					continue
				}
				tz := taskZones[cp.TaskID]
				if tz == "" {
					if st, ok := seats[cp.Seat]; ok {
						tz = st.Zone
					} else {
						tz = c.Zone
					}
				}
				if readerZone == zone.Open && tz != zone.Open {
					continue
				}
				addCacheUsage(cp.CacheUsage)
				curRun := pendingCellRun{
					seat: cp.Seat, delegate: cp.Delegate, family: cp.ModelFamily,
					tokens: cp.TokensUsed, durMS: cp.DurationMS,
				}
				if cp.FanOutSlot > 0 {
					if cp.FanOutSlot == 1 && len(fanOutWaveByTask[cp.TaskID]) > 0 {
						for _, prev := range fanOutWaveByTask[cp.TaskID] {
							addWaste(prev, 1)
						}
						delete(fanOutWaveByTask, cp.TaskID)
					}
					fanOutWaveByTask[cp.TaskID] = append(fanOutWaveByTask[cp.TaskID], curRun)
				} else {
					if prev, hadUnclosed := lastCellByTask[cp.TaskID]; hadUnclosed {
						addWaste(prev, 1)
					}
					lastCellByTask[cp.TaskID] = curRun
				}
				caseRow.TokensUsed += cp.TokensUsed
				proj.TotalTokens += cp.TokensUsed
				cellCompletedCounts[cellRunKey{taskID: cp.TaskID, seat: cp.Seat, tokens: cp.TokensUsed}]++

				sr, ok := seatAgg[cp.Seat]
				if !ok && cp.Seat != "" {
					sr = &SeatUsageRow{SeatID: cp.Seat, Zone: tz}
					seatAgg[cp.Seat] = sr
				}
				if sr != nil {
					sr.RunsTotal++
					sr.TokensUsed += cp.TokensUsed
					sr.DurationMS += cp.DurationMS
				}
				if cp.Delegate != "" {
					dr, ok := delAgg[cp.Delegate]
					if !ok {
						dr = &DelegateUsageRow{Delegate: cp.Delegate, ModelFamily: cp.ModelFamily}
						delAgg[cp.Delegate] = dr
					}
					if dr.ModelFamily == "" && cp.ModelFamily != "" {
						dr.ModelFamily = cp.ModelFamily
					}
					dr.RunsTotal++
					dr.TokensUsed += cp.TokensUsed
					dr.DurationMS += cp.DurationMS
				}

			case ledger.GateEvaluated:
				var gp struct {
					Scope            string `json:"scope"`
					TaskID           string `json:"task_id"`
					Passed           bool   `json:"passed"`
					FanOut           int    `json:"fan_out"`
					Reason           string `json:"reason"`
					ProducerDelegate string `json:"producer_delegate"`
				}
				if json.Unmarshal(ev.Data, &gp) != nil || gp.Scope != "task" || gp.TaskID == "" {
					continue
				}
				tz := taskZones[gp.TaskID]
				if tz == "" {
					tz = c.Zone
				}
				if readerZone == zone.Open && tz != zone.Open {
					continue
				}
				if gp.Passed && gp.Reason == "contest_accepted" {
					if prevSplit, ok := splitWasteByTask[gp.TaskID]; ok {
						addWaste(prevSplit, -1)
						delete(splitWasteByTask, gp.TaskID)
						passedByTask[gp.TaskID] = true
						if sr := seatAgg[prevSplit.seat]; sr != nil {
							sr.GatesPassed++
							if attemptsByTask[gp.TaskID] == 1 {
								firstPassByTask[gp.TaskID] = true
								sr.FirstPassGates++
							}
						}
						delKey := gp.ProducerDelegate
						if delKey == "" {
							delKey = prevSplit.delegate
						}
						if dr := delAgg[delKey]; dr != nil {
							dr.GatesPassed++
							if attemptsByTask[gp.TaskID] == 1 {
								dr.FirstPassGates++
							}
						}
						continue
					}
				}

				attemptsByTask[gp.TaskID]++
				attemptNum := attemptsByTask[gp.TaskID]
				waveRuns := fanOutWaveByTask[gp.TaskID]
				delete(fanOutWaveByTask, gp.TaskID)
				run, hasRun := lastCellByTask[gp.TaskID]
				delete(lastCellByTask, gp.TaskID)
				if !hasRun && len(waveRuns) > 0 {
					run = waveRuns[0]
					for _, wr := range waveRuns {
						if gp.ProducerDelegate != "" && wr.delegate == gp.ProducerDelegate {
							run = wr
							break
						}
					}
					hasRun = true
				}

				var sr *SeatUsageRow
				if hasRun && run.seat != "" {
					sr = seatAgg[run.seat]
				}
				delKey := gp.ProducerDelegate
				if delKey == "" {
					delKey = run.delegate
				}
				var dr *DelegateUsageRow
				if delKey != "" {
					dr = delAgg[delKey]
				}
				if sr != nil {
					sr.GatesTotal++
				}
				if dr != nil {
					dr.GatesTotal++
				}
				if gp.Passed {
					passedByTask[gp.TaskID] = true
					delete(splitWasteByTask, gp.TaskID)
					if sr != nil {
						sr.GatesPassed++
					}
					if dr != nil {
						dr.GatesPassed++
					}
					if attemptNum == 1 {
						firstPassByTask[gp.TaskID] = true
						if sr != nil {
							sr.FirstPassGates++
						}
						if dr != nil {
							dr.FirstPassGates++
						}
					}
				} else if len(waveRuns) > 0 {
					for _, wr := range waveRuns {
						addWaste(wr, 1)
					}
					if gp.Reason == "verify_quorum_split" && hasRun {
						splitWasteByTask[gp.TaskID] = run
					}
				} else if hasRun && run.tokens > 0 {
					addWaste(run, 1)
					if gp.Reason == "verify_quorum_split" {
						splitWasteByTask[gp.TaskID] = run
					}
				}

			case ledger.DecisionRequested:
				var d caseflow.DecisionItem
				if json.Unmarshal(ev.Data, &d) != nil {
					continue
				}
				if d.Kind == caseflow.KindRetriesExhausted {
					hadRetryExhausted = true
				}
				if readerZone == zone.Open && c.Zone != zone.Open {
					continue
				}
				reqItemByDec[d.DecisionID] = d
				if !ev.TS.IsZero() {
					reqTimeByDec[d.DecisionID] = ev.TS
				}

			case ledger.DecisionResolved:
				if readerZone == zone.Open && c.Zone != zone.Open {
					continue
				}
				var rp decisionResolvedPayload
				if json.Unmarshal(ev.Data, &rp) != nil {
					continue
				}
				if rp.Action == "abort_case" {
					wasAbortedOrDiscarded = true
				}
				reqItem, ok := reqItemByDec[rp.DecisionID]
				if !ok {
					continue
				}
				var durMS int64
				if reqAt, hasTS := reqTimeByDec[rp.DecisionID]; hasTS && !ev.TS.IsZero() && ev.TS.After(reqAt) {
					durMS = ev.TS.Sub(reqAt).Milliseconds()
				}
				caseSamples = append(caseSamples, telemetry.DecisionAuditSample{
					DecisionID:             rp.DecisionID,
					Kind:                   string(reqItem.Kind),
					RiskTier:               reqItem.EffectiveRiskTier(),
					DurationMS:             durMS,
					AcceptedRecommendation: reqItem.Recommendation != "" && rp.Action == reqItem.Recommendation,
				})

			case ledger.CaseClosed:
				var cp struct {
					Resolution string `json:"resolution"`
				}
				if json.Unmarshal(ev.Data, &cp) == nil && (cp.Resolution == "aborted" || cp.Resolution == "discarded") {
					wasAbortedOrDiscarded = true
				}
			}
		}

		for _, ent := range s.readCaseOutputEntries(c.Zone, c.ID) {
			if ent.Mode == "dispatch" || (ent.TokensUsed <= 0 && ent.DurationMS <= 0 && ent.CacheUsage == nil) {
				continue
			}
			tz := ent.Zone
			if tz == "" {
				if st, ok := seats[ent.SeatID]; ok {
					tz = st.Zone
				} else {
					tz = c.Zone
				}
			}
			if readerZone == zone.Open && tz != zone.Open {
				continue
			}
			if ent.RunID != "" {
				recordedRunIDs[ent.RunID] = true
			}
			key := cellRunKey{taskID: ent.TaskID, seat: ent.SeatID, tokens: ent.TokensUsed}
			if cellCompletedCounts[key] > 0 {
				cellCompletedCounts[key]--
				continue
			}
			addCacheUsage(ent.CacheUsage)
			caseRow.TokensUsed += ent.TokensUsed
			proj.TotalTokens += ent.TokensUsed
			sr, ok := seatAgg[ent.SeatID]
			if !ok && ent.SeatID != "" {
				sr = &SeatUsageRow{SeatID: ent.SeatID, Zone: tz}
				seatAgg[ent.SeatID] = sr
			}
			if sr != nil {
				sr.RunsTotal++
				sr.TokensUsed += ent.TokensUsed
				sr.DurationMS += ent.DurationMS
			}
			if ent.Delegate != "" {
				dr, ok := delAgg[ent.Delegate]
				if !ok {
					dr = &DelegateUsageRow{Delegate: ent.Delegate}
					delAgg[ent.Delegate] = dr
				}
				dr.RunsTotal++
				dr.TokensUsed += ent.TokensUsed
				dr.DurationMS += ent.DurationMS
			}
		}

		incident := wasAbortedOrDiscarded || hadRetryExhausted || rolledBackCases[c.ID]
		for i := range caseSamples {
			caseSamples[i].FollowedByIncident = incident
		}
		decisionSamples = append(decisionSamples, caseSamples...)

		caseRow.GatesTotal = len(attemptsByTask)
		caseFirstPass := 0
		for tid := range attemptsByTask {
			totalTasksEvaluated++
			if passedByTask[tid] {
				caseRow.GatesPassed++
			}
			if firstPassByTask[tid] {
				caseFirstPass++
				totalFirstPassTasks++
			}
		}
		if caseRow.GatesTotal > 0 {
			caseRow.FirstPassGateRate = float64(caseFirstPass) / float64(caseRow.GatesTotal)
		}
		caseIdxByID[c.ID] = len(proj.ByCase)
		proj.ByCase = append(proj.ByCase, caseRow)
	}

	// Include live in-flight token consumption from active runs so `/cost` updates in real time.
	for _, ar := range s.ListActiveRuns(readerZone) {
		if ws != nil {
			if ar.WorkspaceID != ws.ID {
				continue
			}
			if ar.SeatID != "" && !allowedSeats[ar.SeatID] {
				continue
			}
		}
		if ar.RunID != "" && recordedRunIDs[ar.RunID] {
			continue
		}
		if ar.TokensUsed <= 0 && ar.CacheUsage == nil {
			continue
		}
		tz := ar.Zone
		if tz == "" {
			if st, ok := seats[ar.SeatID]; ok {
				tz = st.Zone
			}
		}
		if readerZone == zone.Open && tz != zone.Open {
			continue
		}
		var durMS int64
		if ts, err := time.Parse(time.RFC3339, ar.StartedAt); err == nil {
			if d := time.Since(ts).Milliseconds(); d > 0 {
				durMS = d
			}
		}
		addCacheUsage(ar.CacheUsage)
		proj.TotalTokens += ar.TokensUsed
		if idx, ok := caseIdxByID[ar.CaseID]; ok {
			proj.ByCase[idx].TokensUsed += ar.TokensUsed
		}
		if ar.SeatID != "" {
			sr, ok := seatAgg[ar.SeatID]
			if !ok {
				sr = &SeatUsageRow{SeatID: ar.SeatID, Zone: tz}
				seatAgg[ar.SeatID] = sr
			}
			sr.RunsTotal++
			sr.TokensUsed += ar.TokensUsed
			sr.DurationMS += durMS
		}
		if ar.Delegate != "" {
			dr, ok := delAgg[ar.Delegate]
			if !ok {
				dr = &DelegateUsageRow{Delegate: ar.Delegate}
				delAgg[ar.Delegate] = dr
			}
			dr.RunsTotal++
			dr.TokensUsed += ar.TokensUsed
			dr.DurationMS += durMS
		}
	}

	if totalTasksEvaluated > 0 {
		proj.FirstPassGateRate = float64(totalFirstPassTasks) / float64(totalTasksEvaluated)
	}

	seatKeys := make([]string, 0, len(seatAgg))
	for k := range seatAgg {
		seatKeys = append(seatKeys, k)
	}
	slices.Sort(seatKeys)
	for _, k := range seatKeys {
		sr := *seatAgg[k]
		if sr.GatesTotal > 0 {
			sr.FirstPassGateRate = float64(sr.FirstPassGates) / float64(sr.GatesTotal)
		}
		proj.BySeat = append(proj.BySeat, sr)
	}

	delKeys := make([]string, 0, len(delAgg))
	for k := range delAgg {
		delKeys = append(delKeys, k)
	}
	slices.Sort(delKeys)
	for _, k := range delKeys {
		dr := *delAgg[k]
		if dr.GatesTotal > 0 {
			dr.FirstPassGateRate = float64(dr.FirstPassGates) / float64(dr.GatesTotal)
		}
		proj.ByDelegate = append(proj.ByDelegate, dr)
	}

	// Aggregate per-release time, cost, and token burn across each release's included cases.
	if len(relsByID) > 0 {
		relKeys := make([]string, 0, len(relsByID))
		for id := range relsByID {
			relKeys = append(relKeys, id)
		}
		slices.Sort(relKeys)
		for _, rid := range relKeys {
			rel := relsByID[rid]
			if readerZone == zone.Open && rel.Zone != zone.Open {
				continue
			}
			if ws != nil && rel.WorkspaceID != ws.ID {
				continue
			}
			rr := ReleaseUsageRow{
				ReleaseID: rel.ReleaseID,
				Version:   rel.Version,
				Title:     rel.Title,
				Zone:      rel.Zone,
				State:     rel.State,
			}
			seenCase := make(map[string]bool)
			for _, cid := range rel.IncludedCases {
				if seenCase[cid] {
					continue
				}
				seenCase[cid] = true
				rr.CaseCount++
				if idx, ok := caseIdxByID[cid]; ok {
					cr := proj.ByCase[idx]
					rr.TokensUsed += cr.TokensUsed
					rr.RetryWasteTokens += cr.RetryWasteTokens
					rr.SpentMinutes += cr.SpentMinutes
					rr.MaxMinutes += cr.MaxMinutes
					rr.SpentCostUSD += cr.SpentCostUSD
					rr.MaxCostUSD += cr.MaxCostUSD
					rr.GatesPassed += cr.GatesPassed
					rr.GatesTotal += cr.GatesTotal
				}
			}
			if rr.GatesTotal > 0 {
				rr.FirstPassGateRate = float64(rr.GatesPassed) / float64(rr.GatesTotal)
			}
			proj.ByRelease = append(proj.ByRelease, rr)
		}
	}

	proj.ApprovalQuality = telemetry.ComputeApprovalQuality(decisionSamples)
	return proj, nil
}
