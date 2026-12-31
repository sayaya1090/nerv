package app

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
	org "github.com/sayaya1090/nerv/sdk/organalysis"
)

const (
	orgImpactVersion               = "org-impact-v1"
	orgProvisionCompletedEventType = "org.provision.completed"
	defaultOrgImpactWindowDays     = 30
	defaultOrgImpactMinSamples     = 3
)

// WithSpecializedSessionStatsProvider registers an optional harness provider (e.g. MAGI)
// that exports strictly permitted specialized-session summary metadata.
func (s *Service) WithSpecializedSessionStatsProvider(p port.SpecializedSessionStatsProvider) *Service {
	s.cfgMu.Lock()
	s.specializedStats = p
	s.cfgMu.Unlock()
	return s
}

// OrgImpactRequest scopes a read-only before/after provisioning impact evaluation.
type OrgImpactRequest struct {
	Analysis    OrgAnalyzer `json:"-"`
	Zone        zone.Zone   `json:"zone"`
	WorkspaceID string      `json:"workspace_id,omitempty"`
	ProvisionID string      `json:"provision_id,omitempty"`
	WindowDays  int         `json:"window_days,omitempty"`
	MinSamples  int         `json:"min_samples,omitempty"`
	Now         time.Time   `json:"-"`
}

// OrgImpactProvisionSummary identifies a completed provisioning anchor in the global ledger.
type OrgImpactProvisionSummary struct {
	ProvisionID  string    `json:"provision_id"`
	ProposalID   string    `json:"proposal_id,omitempty"`
	SeatID       string    `json:"seat_id"`
	WorkspaceIDs []string  `json:"workspace_ids,omitempty"`
	RepoID       string    `json:"repo_id,omitempty"`
	AreaKey      string    `json:"area_key,omitempty"`
	AppliedAt    time.Time `json:"applied_at"`
}

// OrgImpactMetrics holds nil-preserving before or after metrics for comparable cases.
// Missing metrics remain nil and are never filled with 0.
type OrgImpactMetrics struct {
	PeriodStart            time.Time `json:"period_start"`
	PeriodEnd              time.Time `json:"period_end"`
	TotalCases             int       `json:"total_cases"`
	CompletedCases         int       `json:"completed_cases"`
	AvgExecWaitMS          *float64  `json:"avg_exec_wait_ms"`
	CostPerCompletedUSD    *float64  `json:"cost_per_completed_case_usd"`
	TokensPerCompletedCase *float64  `json:"tokens_per_completed_case"`
	ReworkRate             *float64  `json:"rework_rate"`
	HandoffRoundTrips      *int      `json:"handoff_round_trips"`
	OperatorInterventions  *int      `json:"operator_interventions"`
	ModelsObserved         []string  `json:"models_observed,omitempty"`
	HarnessesObserved      []string  `json:"harnesses_observed,omitempty"`
	CaseRefs               []string  `json:"case_refs,omitempty"`
}

// OrgImpactDelta records before-to-after changes (negative means reduction/improvement).
type OrgImpactDelta = org.OrgImpactDelta
type OrgImpactConfounder = org.OrgImpactConfounder

// OrgImpactReport is the deterministic, 0-LLM output of GET /api/telemetry/org-impact.
type OrgImpactReport struct {
	Version                   string                        `json:"version"`
	Zone                      zone.Zone                     `json:"zone"`
	WorkspaceID               string                        `json:"workspace_id,omitempty"`
	WindowDays                int                           `json:"window_days"`
	EvaluatedAt               time.Time                     `json:"evaluated_at"`
	LLMCalls                  int                           `json:"llm_calls"`
	TargetProvision           *OrgImpactProvisionSummary    `json:"target_provision,omitempty"`
	Provisions                []OrgImpactProvisionSummary   `json:"provisions"`
	Before                    *OrgImpactMetrics             `json:"before,omitempty"`
	After                     *OrgImpactMetrics             `json:"after,omitempty"`
	Delta                     *OrgImpactDelta               `json:"delta,omitempty"`
	Confounders               []OrgImpactConfounder         `json:"confounders"`
	Verdict                   string                        `json:"verdict"`        // improved | inconclusive | degraded | no_provision
	Recommendation            string                        `json:"recommendation"` // keep_current | review_keep_or_reassign | no_action
	RecommendationSummary     string                        `json:"recommendation_summary"`
	ReaderAdvice              string                        `json:"reader_advice,omitempty"`
	SpecializedStatsSupported bool                          `json:"specialized_session_stats_supported"`
	SpecializedSessions       []port.SpecializedSessionStat `json:"specialized_sessions"`
}

type provisionCompletedEventData struct {
	ProvisionID  string    `json:"provision_id"`
	ProposalID   string    `json:"proposal_id"`
	SeatID       string    `json:"seat_id"`
	WorkspaceID  string    `json:"workspace_id"`
	WorkspaceIDs []string  `json:"workspace_ids"`
	RepoID       string    `json:"repo_id"`
	AreaKey      string    `json:"area_key"`
	AppliedAt    time.Time `json:"applied_at"`
	CompletedAt  time.Time `json:"completed_at"`
}

// EvaluateOrgImpact computes a deterministic, 0-LLM before/after impact evaluation anchored
// on completed seat provisioning events (`org.provision.completed`) within the caller's visible scope.
func (s *Service) EvaluateOrgImpact(ctx context.Context, req OrgImpactRequest) (OrgImpactReport, error) {
	if !req.Zone.Valid() {
		return OrgImpactReport{}, zone.ErrInvalidZone
	}
	now := req.Now.UTC()
	if now.IsZero() {
		now = time.Now().UTC()
	}
	windowDays := req.WindowDays
	if windowDays <= 0 {
		windowDays = defaultOrgImpactWindowDays
	}
	if windowDays > 365 {
		windowDays = 365
	}
	minSamples := req.MinSamples
	if minSamples <= 0 {
		minSamples = defaultOrgImpactMinSamples
	}
	wsID := strings.TrimSpace(req.WorkspaceID)

	report := OrgImpactReport{
		Version:             orgImpactVersion,
		Zone:                req.Zone,
		WorkspaceID:         wsID,
		WindowDays:          windowDays,
		EvaluatedAt:         now,
		LLMCalls:            0,
		Provisions:          []OrgImpactProvisionSummary{},
		Confounders:         []OrgImpactConfounder{},
		Verdict:             "no_provision",
		Recommendation:      "no_action",
		SpecializedSessions: []port.SpecializedSessionStat{},
	}

	// Strictly scope workspace repositories & seats when wsID is specified.
	var allowedSeats map[string]bool
	var allowedRepos map[string]bool
	var wsSeatList []string
	if wsID != "" {
		ws, ok := s.Workspace(wsID)
		allowedSeats = map[string]bool{}
		allowedRepos = map[string]bool{}
		if ok {
			for _, sid := range ws.Seats {
				if clean := strings.TrimSpace(sid); clean != "" {
					allowedSeats[clean] = true
					wsSeatList = append(wsSeatList, clean)
				}
			}
			for _, rid := range ws.Repositories {
				if clean := strings.TrimSpace(rid); clean != "" {
					allowedRepos[clean] = true
				}
			}
		}
	}

	// 1. Discover completed provisioning anchors from the global ledger.
	provisions := s.loadCompletedOrgProvisions(ctx, req.Zone, wsID)
	report.Provisions = provisions

	var target *OrgImpactProvisionSummary
	wantProv := strings.TrimSpace(req.ProvisionID)
	if wantProv != "" {
		for i := range provisions {
			if provisions[i].ProvisionID == wantProv {
				cp := provisions[i]
				target = &cp
				break
			}
		}
	} else if len(provisions) > 0 {
		// Pick the most recently applied completed provisioning.
		cp := provisions[len(provisions)-1]
		target = &cp
	}

	// 2. Collect optional harness specialized-session summary metadata (if supported).
	windowDur := time.Duration(windowDays) * 24 * time.Hour
	statsSince := now.Add(-windowDur)
	statsUntil := now
	var statsSeats []string
	if target != nil && strings.TrimSpace(target.SeatID) != "" {
		statsSeats = append(statsSeats, target.SeatID)
	}
	for _, sid := range wsSeatList {
		if !slices.Contains(statsSeats, sid) {
			statsSeats = append(statsSeats, sid)
		}
	}
	supported, specStats := s.collectSpecializedSessionStats(ctx, req.Zone, wsID, statsSeats, statsSince, statsUntil)
	report.SpecializedStatsSupported = supported
	report.SpecializedSessions = specStats

	if target == nil {
		report.RecommendationSummary = "완료된 에이전트 구성 변경(프로비저닝) 이력이 아직 없어 전후 효과를 비교할 수 없습니다."
		return report, nil
	}
	report.TargetProvision = target

	// 3. Evaluate comparable cases in [AppliedAt - window, AppliedAt) vs [AppliedAt, min(Now, AppliedAt + window)].
	beforeStart := target.AppliedAt.Add(-windowDur)
	beforeEnd := target.AppliedAt
	afterStart := target.AppliedAt
	afterEnd := target.AppliedAt.Add(windowDur)
	if afterEnd.After(now) {
		afterEnd = now
	}

	var before, after []caseImpactObs
	// Build confirmed (repo_id, area) -> case_id index from ComputeOrgCoupling (0 LLM calls)
	// so before/after impact evaluation strictly compares cases in the same target area.
	confirmedCaseAreas := map[string]map[string]bool{}
	confirmedCaseRepos := map[string]map[string]bool{}
	if target.RepoID != "" || target.AreaKey != "" {
		couplingWindow := windowDays*2 + 2
		if couplingWindow > 365 {
			couplingWindow = 365
		}
		var repoFilter []string
		if target.RepoID != "" {
			repoFilter = []string{target.RepoID}
		}
		if snap, cErr := s.computeOrgCoupling(ctx, OrgCouplingQuery{
			Zone:        req.Zone,
			WorkspaceID: wsID,
			RepoIDs:     repoFilter,
			WindowDays:  couplingWindow,
			Now:         afterEnd,
		}, true); cErr == nil {
			for _, dom := range snap.Domains {
				for _, cid := range dom.CaseRefs {
					if confirmedCaseAreas[cid] == nil {
						confirmedCaseAreas[cid] = map[string]bool{}
					}
					if confirmedCaseRepos[cid] == nil {
						confirmedCaseRepos[cid] = map[string]bool{}
					}
					if dom.RepoID != "" {
						confirmedCaseRepos[cid][dom.RepoID] = true
					}
					if dom.Area != "" {
						confirmedCaseAreas[cid][dom.Area] = true
						if dom.RepoID != "" {
							confirmedCaseAreas[cid][dom.RepoID+":"+dom.Area] = true
						}
					}
					if dom.DomainID != "" {
						confirmedCaseAreas[cid][dom.DomainID] = true
					}
				}
			}
		}
	}

	s.cfgMu.RLock()
	repoBoundaries := make(map[string][]string, len(s.repoModuleBoundaries))
	for k, v := range s.repoModuleBoundaries {
		repoBoundaries[k] = slices.Clone(v)
	}
	s.cfgMu.RUnlock()

	caseIDs, err := s.store.ListCases(ctx)
	if err != nil {
		return OrgImpactReport{}, err
	}
	for _, cid := range caseIDs {
		c, err := s.LoadCase(ctx, cid)
		if err != nil || c == nil || c.IsDismissedProposal() {
			continue
		}
		if req.Zone == zone.Open && c.Zone != zone.Open {
			continue
		}
		events, err := s.store.ReadCase(ctx, cid, 0)
		if err != nil {
			continue
		}
		obs := observeCaseForImpact(c, events, repoBoundaries)
		if wsID != "" {
			if !caseBelongsToWorkspaceStrict(c, obs.repoIDs, wsID, allowedSeats, allowedRepos) {
				continue
			}
		}
		if !caseMatchesImpactTarget(target, c, obs, confirmedCaseRepos[cid], confirmedCaseAreas[cid]) {
			continue
		}
		if obs.anchorTS.IsZero() {
			continue
		}
		if !obs.anchorTS.Before(beforeStart) && obs.anchorTS.Before(beforeEnd) {
			before = append(before, obs)
		} else if !obs.anchorTS.Before(afterStart) && !obs.anchorTS.After(afterEnd) {
			after = append(after, obs)
		}
	}

	if req.Analysis == nil || req.Zone != zone.Secure || wsID == "" {
		return OrgImpactReport{}, ErrCapabilityDenied
	}
	var recent []port.SpecializedSessionStat
	if !afterStart.Before(statsSince) && afterEnd.Equal(statsUntil) && target.SeatID != "" {
		_, recent = s.collectSpecializedSessionStats(ctx, req.Zone, wsID, []string{target.SeatID}, afterStart, afterEnd)
	}
	result, err := runImpact(ctx, req.Analysis, before, after, minSamples, specStats, recent)
	if err != nil {
		return OrgImpactReport{}, err
	}
	report.Before = restoreMetrics(result.Before, before, beforeStart, beforeEnd)
	report.After = restoreMetrics(result.After, after, afterStart, afterEnd)
	report.Delta = &result.Delta
	report.Confounders = result.Confounders
	report.Verdict = result.Verdict
	report.ReaderAdvice = result.Advice
	report.Recommendation = result.Recommendation
	report.RecommendationSummary = result.Summary
	return report, nil
}

func (s *Service) loadCompletedOrgProvisions(ctx context.Context, readerZone zone.Zone, wsID string) []OrgImpactProvisionSummary {
	zonesToRead := []zone.Zone{zone.Open}
	if readerZone == zone.Secure {
		zonesToRead = []zone.Zone{zone.Secure, zone.Open}
	}
	byID := map[string]OrgImpactProvisionSummary{}
	for _, z := range zonesToRead {
		evs, err := s.store.ReadGlobal(ctx, z, readerZone, 0)
		if err != nil {
			continue
		}
		for _, ev := range evs {
			if string(ev.Type) != orgProvisionCompletedEventType {
				continue
			}
			var d provisionCompletedEventData
			if err := json.Unmarshal(ev.Data, &d); err != nil {
				continue
			}
			pid := strings.TrimSpace(d.ProvisionID)
			if pid == "" {
				pid = fmt.Sprintf("orgprov_%d", ev.Seq)
			}
			wsList := make([]string, 0, len(d.WorkspaceIDs)+1)
			if clean := strings.TrimSpace(d.WorkspaceID); clean != "" {
				wsList = append(wsList, clean)
			}
			for _, w := range d.WorkspaceIDs {
				if clean := strings.TrimSpace(w); clean != "" && !slices.Contains(wsList, clean) {
					wsList = append(wsList, clean)
				}
			}
			if wsID != "" && !slices.Contains(wsList, wsID) {
				continue
			}
			appliedAt := d.AppliedAt.UTC()
			if appliedAt.IsZero() {
				appliedAt = d.CompletedAt.UTC()
			}
			if appliedAt.IsZero() {
				appliedAt = ev.TS.UTC()
			}
			byID[pid] = OrgImpactProvisionSummary{
				ProvisionID:  pid,
				ProposalID:   strings.TrimSpace(d.ProposalID),
				SeatID:       strings.TrimSpace(d.SeatID),
				WorkspaceIDs: wsList,
				RepoID:       strings.TrimSpace(d.RepoID),
				AreaKey:      strings.TrimSpace(d.AreaKey),
				AppliedAt:    appliedAt,
			}
		}
	}
	out := make([]OrgImpactProvisionSummary, 0, len(byID))
	for _, item := range byID {
		out = append(out, item)
	}
	slices.SortFunc(out, func(a, b OrgImpactProvisionSummary) int {
		if a.AppliedAt.Before(b.AppliedAt) {
			return -1
		}
		if a.AppliedAt.After(b.AppliedAt) {
			return 1
		}
		return strings.Compare(a.ProvisionID, b.ProvisionID)
	})
	return out
}

func (s *Service) collectSpecializedSessionStats(ctx context.Context, z zone.Zone, wsID string, seatIDs []string, since, until time.Time) (bool, []port.SpecializedSessionStat) {
	s.cfgMu.RLock()
	explicit := s.specializedStats
	delegates := make([]port.DelegateAdapter, 0, len(s.delegates))
	for _, d := range s.delegates {
		delegates = append(delegates, d)
	}
	s.cfgMu.RUnlock()

	var providers []port.SpecializedSessionStatsProvider
	if explicit != nil {
		providers = append(providers, explicit)
	}
	for _, d := range delegates {
		if p, ok := d.(port.SpecializedSessionStatsProvider); ok {
			providers = append(providers, p)
		}
	}
	if len(providers) == 0 {
		return false, []port.SpecializedSessionStat{}
	}

	supported := false
	out := []port.SpecializedSessionStat{}
	for _, p := range providers {
		rows, err := p.ListSpecializedSessionStats(ctx, z, wsID, seatIDs, since, until)
		if err != nil {
			continue
		}
		supported = true
		for _, r := range rows {
			topic := strings.TrimSpace(r.Topic)
			if topic == "" || (len(seatIDs) > 0 && !slices.Contains(seatIDs, strings.TrimSpace(r.SeatID))) {
				continue
			}
			cleanRefs := make([]string, 0, len(r.EvidenceRefs))
			for _, ref := range r.EvidenceRefs {
				if clean := strings.TrimSpace(ref); clean != "" {
					cleanRefs = append(cleanRefs, clean)
				}
			}
			out = append(out, port.SpecializedSessionStat{
				Harness:          strings.TrimSpace(r.Harness),
				SessionKey:       strings.TrimSpace(r.SessionKey),
				SeatID:           strings.TrimSpace(r.SeatID),
				Topic:            topic,
				RunCount:         r.RunCount,
				CreationCount:    r.CreationCount,
				InterruptedCount: r.InterruptedCount,
				Areas:            r.Areas,
				AreaRuns:         r.AreaRuns,
				ReuseCount:       r.ReuseCount,
				Scope:            strings.TrimSpace(r.Scope),
				TokensUsed:       r.TokensUsed,
				CostUSD:          r.CostUSD,
				EvidenceRefs:     cleanRefs,
			})
		}
	}
	slices.SortFunc(out, func(a, b port.SpecializedSessionStat) int {
		if a.ReuseCount != b.ReuseCount {
			if a.ReuseCount > b.ReuseCount {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Topic, b.Topic)
	})
	return supported, out
}

func caseBelongsToWorkspaceStrict(c *caseflow.Case, repoIDs []string, wsID string, allowedSeats, allowedRepos map[string]bool) bool {
	if strings.TrimSpace(c.WorkspaceID) != "" {
		return strings.TrimSpace(c.WorkspaceID) == wsID
	}
	for _, rid := range repoIDs {
		if allowedRepos[rid] {
			return true
		}
	}
	if sid := strings.TrimSpace(c.AssignedSeat); sid != "" && allowedSeats[sid] {
		return true
	}
	return false
}

type caseImpactObs struct {
	caseID                string
	repoIDs               []string
	areas                 []string
	anchorTS              time.Time
	completed             bool
	hasWait               bool
	execWaitMS            float64
	hasCost               bool
	costUSD               float64
	hasTokens             bool
	tokens                int
	evaluated             bool
	reworked              bool
	handoffRoundTrips     int
	operatorInterventions int
	maxCostUSD            float64
	maxMinutes            int
	models                []string
	harnesses             []string
}

func caseMatchesImpactTarget(target *OrgImpactProvisionSummary, c *caseflow.Case, obs caseImpactObs, confirmedRepos, confirmedAreas map[string]bool) bool {
	if target == nil {
		return true
	}
	wantRepo := strings.TrimSpace(target.RepoID)
	wantArea := strings.TrimSpace(target.AreaKey)
	if wantRepo != "" {
		hasAnyRepo := len(obs.repoIDs) > 0 || len(confirmedRepos) > 0
		if hasAnyRepo && !slices.Contains(obs.repoIDs, wantRepo) && !confirmedRepos[wantRepo] {
			return false
		}
	}
	if wantArea == "" {
		return true
	}
	// Strip optional "repo:" prefix for canonical area comparison.
	wantAreaBare := wantArea
	if _, after, ok := strings.Cut(wantArea, ":"); ok && strings.TrimSpace(after) != "" {
		wantAreaBare = strings.TrimSpace(after)
	}
	matchesArea := func(candidate string) bool {
		clean := strings.TrimSpace(candidate)
		if clean == "" {
			return false
		}
		if clean == wantArea || clean == wantAreaBare {
			return true
		}
		if _, after, ok := strings.Cut(clean, ":"); ok && strings.TrimSpace(after) == wantAreaBare {
			return true
		}
		if wantRepo != "" && clean == wantRepo+":"+wantAreaBare {
			return true
		}
		return false
	}
	hasAnyArea := len(confirmedAreas) > 0 || len(obs.areas) > 0
	for a := range confirmedAreas {
		if matchesArea(a) {
			return true
		}
	}
	for _, a := range obs.areas {
		if matchesArea(a) {
			return true
		}
	}
	if hasAnyArea {
		// Case has known area(s) that do NOT match target.AreaKey -> strictly exclude unrelated domain work.
		return false
	}
	// If no area metadata exists on the case, allow only if explicitly handled by the provisioned seat.
	return target.SeatID != "" && strings.TrimSpace(c.AssignedSeat) == strings.TrimSpace(target.SeatID)
}

func observeCaseForImpact(c *caseflow.Case, events []ledger.Event, repoBoundaries map[string][]string) caseImpactObs {
	obs := caseImpactObs{
		caseID:     c.ID,
		completed:  c.State == caseflow.Verified || c.State == caseflow.Closed,
		maxCostUSD: c.Appetite.MaxCostUSD,
		maxMinutes: c.Appetite.MaxMinutes,
	}
	repoSet := map[string]bool{}
	areaSet := map[string]bool{}
	for _, pr := range c.PullRequests {
		if rid := strings.TrimSpace(pr.Repo); rid != "" {
			repoSet[rid] = true
		}
	}
	addAreaPath := func(repoID, rawPath string) {
		p := strings.TrimSpace(rawPath)
		if p == "" {
			return
		}
		area := ClassifyRepoArea(p, repoBoundaries[strings.TrimSpace(repoID)])
		if area != "" {
			areaSet[area] = true
			if strings.TrimSpace(repoID) != "" {
				areaSet[strings.TrimSpace(repoID)+":"+area] = true
			}
		}
	}
	var openedAt time.Time
	var firstExecStart time.Time
	var lastTS time.Time
	seenRuns := map[string]bool{}
	taskRuns := map[string]int{}
	seatSeq := []string{}
	modelSet := map[string]bool{}
	harnessSet := map[string]bool{}

	for _, ev := range events {
		ts := ev.TS.UTC()
		if !ts.IsZero() {
			lastTS = ts
		}
		switch ev.Type {
		case ledger.CaseOpened:
			if openedAt.IsZero() {
				openedAt = ts
			}
			var openMeta struct {
				RepoID  string   `json:"repo_id"`
				AreaKey string   `json:"area_key"`
				Files   []string `json:"files"`
			}
			if err := json.Unmarshal(ev.Data, &openMeta); err == nil {
				rid := strings.TrimSpace(openMeta.RepoID)
				if rid != "" {
					repoSet[rid] = true
				}
				if ak := strings.TrimSpace(openMeta.AreaKey); ak != "" {
					areaSet[ak] = true
					if rid != "" && !strings.Contains(ak, ":") {
						areaSet[rid+":"+ak] = true
					}
				}
				for _, f := range openMeta.Files {
					addAreaPath(rid, f)
				}
			}
		case ledger.CaseClosed:
			obs.completed = true
			obs.anchorTS = ts
		case ledger.CellCheckpoint:
			if firstExecStart.IsZero() && !ts.IsZero() {
				firstExecStart = ts
			}
		case ledger.CellCompleted:
			obs.evaluated = true
			var payload struct {
				RunID       string   `json:"run_id"`
				TaskID      string   `json:"task_id"`
				SeatID      string   `json:"seat_id"`
				Delegate    string   `json:"delegate"`
				ModelFamily string   `json:"model_family"`
				Model       string   `json:"model"`
				TokensUsed  int      `json:"tokens_used"`
				CostUSD     *float64 `json:"cost_usd"`
				DurationMS  int64    `json:"duration_ms"`
				ExecWaitMS  *float64 `json:"exec_wait_ms"`
			}
			_ = json.Unmarshal(ev.Data, &payload)
			if payload.RunID != "" {
				if seenRuns[payload.RunID] {
					continue
				}
				seenRuns[payload.RunID] = true
			}
			if payload.TokensUsed > 0 {
				obs.hasTokens = true
				obs.tokens += payload.TokensUsed
			}
			if payload.CostUSD != nil {
				obs.hasCost = true
				obs.costUSD += *payload.CostUSD
			}
			if payload.ExecWaitMS != nil && *payload.ExecWaitMS >= 0 {
				obs.hasWait = true
				obs.execWaitMS = *payload.ExecWaitMS
			} else if firstExecStart.IsZero() && !ts.IsZero() {
				est := ts
				if payload.DurationMS > 0 {
					est = ts.Add(-time.Duration(payload.DurationMS) * time.Millisecond)
				}
				firstExecStart = est
			}
			if tid := strings.TrimSpace(payload.TaskID); tid != "" {
				taskRuns[tid]++
				if taskRuns[tid] > 1 {
					obs.reworked = true
				}
			}
			if sid := strings.TrimSpace(payload.SeatID); sid != "" {
				if len(seatSeq) == 0 || seatSeq[len(seatSeq)-1] != sid {
					seatSeq = append(seatSeq, sid)
				}
			}
			if m := strings.TrimSpace(payload.Model); m != "" {
				modelSet[m] = true
			} else if mf := strings.TrimSpace(payload.ModelFamily); mf != "" {
				modelSet[mf] = true
			}
			if d := strings.TrimSpace(payload.Delegate); d != "" {
				harnessSet[d] = true
			}
		case ledger.GateEvaluated:
			obs.evaluated = true
			var payload struct {
				Passed bool `json:"passed"`
			}
			if err := json.Unmarshal(ev.Data, &payload); err == nil && !payload.Passed {
				obs.reworked = true
			}
		case ledger.PactRevised:
			obs.evaluated = true
			obs.reworked = true
		case ledger.PeerWorkUpdated, ledger.HandoffRated:
			obs.handoffRoundTrips++
		case ledger.DecisionResolved, ledger.DecisionInquired:
			obs.operatorInterventions++
		}
	}

	// Count seat-to-seat switches within the case as boundary handoffs.
	if len(seatSeq) > 1 {
		obs.handoffRoundTrips += len(seatSeq) - 1
	}

	// Fallback cost from Case appetite if cell events didn't carry per-cell cost.
	if !obs.hasCost && c.Appetite.SpentCostUSD > 0 {
		obs.hasCost = true
		obs.costUSD = c.Appetite.SpentCostUSD
	}
	// Derive exec wait from openedAt -> firstExecStart if explicit exec_wait_ms wasn't provided.
	if !obs.hasWait && !openedAt.IsZero() && !firstExecStart.IsZero() {
		wait := firstExecStart.Sub(openedAt).Milliseconds()
		if wait < 0 {
			wait = 0
		}
		obs.hasWait = true
		obs.execWaitMS = float64(wait)
	}
	if obs.anchorTS.IsZero() {
		if !lastTS.IsZero() {
			obs.anchorTS = lastTS
		} else {
			obs.anchorTS = openedAt
		}
	}
	for r := range repoSet {
		obs.repoIDs = append(obs.repoIDs, r)
	}
	slices.Sort(obs.repoIDs)
	for a := range areaSet {
		obs.areas = append(obs.areas, a)
	}
	slices.Sort(obs.areas)
	for m := range modelSet {
		obs.models = append(obs.models, m)
	}
	slices.Sort(obs.models)
	for h := range harnessSet {
		obs.harnesses = append(obs.harnesses, h)
	}
	slices.Sort(obs.harnesses)
	return obs
}
