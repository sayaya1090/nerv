package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

const orgCouplingAggregationVersion = "org_coupling_v1"

// OrgOptimizationPolicy holds optional `[org_optimization]` policy defaults loaded from nerv.toml.
// Zero values indicate no configured policy default (manual diagnosis remains supported without hardcoded thresholds).
type OrgOptimizationPolicy struct {
	WindowDays        int  `json:"window_days,omitempty"`
	MinSamples        int  `json:"min_samples,omitempty"`
	DeferCooldownDays int  `json:"defer_cooldown_days,omitempty"`
	DeferCooldownSet  bool `json:"-"`
}

// OrgCouplingQuery specifies the deterministic observation scope for ComputeOrgCoupling.
type OrgCouplingQuery struct {
	Analyze     OrgPairAnalyzer `json:"-"`
	NodeID      string          `json:"node_id,omitempty"`
	Zone        zone.Zone       `json:"zone"`
	WorkspaceID string          `json:"workspace_id,omitempty"`
	RepoIDs     []string        `json:"repo_ids,omitempty"`
	WindowDays  int             `json:"window_days,omitempty"`
	Now         time.Time       `json:"-"`
}

// OrgExcludedCase records why a case was excluded from confirmed coupling aggregation.
type OrgExcludedCase struct {
	CaseID string `json:"case_id"`
	Reason string `json:"reason"`
}

// OrgDomainSummary summarizes confirmed case activity within a single (repo_id, area) domain.
type OrgDomainSummary struct {
	directories []string       // Local inputs to MAGI area hashes. Never serialized.
	DomainID    string         `json:"domain_id"`
	RepoID      string         `json:"repo_id"`
	Area        string         `json:"area"`
	CaseCount   int            `json:"case_count"`
	CaseRefs    []string       `json:"case_refs"`
	Seats       map[string]int `json:"seats,omitempty"`
}

// OrgCouplingPair captures asymmetric directional co-change ratios between two domains:
// FromToRatio = n(A,B)/n(A), ToFromRatio = n(A,B)/n(B). Nil when denominator is 0.
type OrgCouplingPair struct {
	FromDomain    string   `json:"from_domain"`
	ToDomain      string   `json:"to_domain"`
	FromCount     int      `json:"from_count"`
	ToCount       int      `json:"to_count"`
	CoChangeCount int      `json:"co_change_count"`
	FromToRatio   *float64 `json:"from_to_ratio"`
	ToFromRatio   *float64 `json:"to_from_ratio"`
	CaseRefs      []string `json:"case_refs"`
}

// OrgSeatLoadRow summarizes per-seat workload, wait separation, retry/rework, and usage strictly within the authorized scope.
// Missing metrics remain nil rather than being filled with 0.
type OrgSeatLoadRow struct {
	SeatID                 string         `json:"seat_id"`
	Zone                   zone.Zone      `json:"zone"`
	SharedAcrossWorkspaces bool           `json:"shared_across_workspaces,omitempty"`
	CaseCount              int            `json:"case_count"`
	CompletedCases         int            `json:"completed_cases"`
	RunsByStatus           map[string]int `json:"runs_by_status"`
	RetryCount             int            `json:"retry_count"`
	ReworkCount            int            `json:"rework_count"`
	ApprovalWaitMS         *int64         `json:"approval_wait_ms"`
	ExecutionWaitMS        *int64         `json:"execution_wait_ms"`
	CompletionDurationMS   *int64         `json:"completion_duration_ms"`
	TokensUsed             *int           `json:"tokens_used"`
	UncachedInputTokens    *int           `json:"uncached_input_tokens"`
	CompactionCount        *int           `json:"compaction_count"`
	SpentCostUSD           *float64       `json:"spent_cost_usd"`
	UsageSourceScope       string         `json:"usage_source_scope"`
	UsageUnits             string         `json:"usage_units"`
	DomainConcentration    map[string]int `json:"domain_concentration,omitempty"`
}

// OrgHandoffEdge summarizes directional handoffs and round-trips between two seats.
type OrgHandoffEdge struct {
	FromSeat         string   `json:"from_seat"`
	ToSeat           string   `json:"to_seat"`
	Count            int      `json:"count"`
	RoundTrips       int      `json:"round_trips"`
	AvgResumeDelayMS *int64   `json:"avg_resume_delay_ms"`
	CaseRefs         []string `json:"case_refs"`
}

// OrgCaseFileEvidence records non-confirmed supporting evidence (Priority 3 checkpoints or Priority 4 commit-message candidates).
type OrgCaseFileEvidence struct {
	CaseID     string   `json:"case_id"`
	Source     string   `json:"source"` // "cell_checkpoint" | "commit_message_candidate"
	RepoID     string   `json:"repo_id"`
	CommitSHAs []string `json:"commit_shas"`
	Domains    []string `json:"domains,omitempty"`
}

// OrgCouplingSnapshot is the deterministic, zero-LLM output of ComputeOrgCoupling.
type OrgCouplingSnapshot struct {
	SnapshotID           string                `json:"snapshot_id"`
	AggregationVersion   string                `json:"aggregation_version"`
	NodeID               string                `json:"node_id"`
	Zone                 zone.Zone             `json:"zone"`
	WorkspaceID          string                `json:"workspace_id,omitempty"`
	RepoIDs              []string              `json:"repo_ids"`
	WindowDays           int                   `json:"window_days"`
	WindowStart          *time.Time            `json:"window_start,omitempty"`
	DataWatermark        *time.Time            `json:"data_watermark,omitempty"`
	Policy               OrgOptimizationPolicy `json:"policy"`
	ConfirmedCaseSamples int                   `json:"confirmed_case_samples"`
	TotalCasesInspected  int                   `json:"total_cases_inspected"`
	NonRepoCases         int                   `json:"non_repo_cases"`
	MissingCoverageRate  *float64              `json:"missing_coverage_rate"`
	ExcludedCases        []OrgExcludedCase     `json:"excluded_cases"`
	Domains              []OrgDomainSummary    `json:"domains"`
	CouplingPairs        []OrgCouplingPair     `json:"coupling_pairs"`
	Seats                []OrgSeatLoadRow      `json:"seats"`
	Handoffs             []OrgHandoffEdge      `json:"handoffs"`
	SupportingEvidence   []OrgCaseFileEvidence `json:"supporting_evidence"`
	CaseRefs             []string              `json:"case_refs"`
	ModelCalls           int                   `json:"model_calls"`
}

// normalizeRepoRelPath cleans a repository-relative path using forward slashes without leading "./" or "/".
func normalizeRepoRelPath(p string) string {
	s := strings.TrimSpace(p)
	if s == "" {
		return ""
	}
	s = filepath.ToSlash(filepath.Clean(s))
	s = strings.TrimPrefix(s, "./")
	s = strings.TrimPrefix(s, "/")
	s = strings.TrimSuffix(s, "/")
	return s
}

// ClassifyRepoArea classifies a repository-relative file path using longest-prefix matching
// against operator-configured module boundaries, falling back to directory depth 2.
func ClassifyRepoArea(relPath string, boundaries []string) string {
	norm := normalizeRepoRelPath(relPath)
	if norm == "" || norm == "." {
		return "."
	}
	best := ""
	for _, raw := range boundaries {
		b := normalizeRepoRelPath(raw)
		if b == "" || b == "." {
			continue
		}
		if norm == b || strings.HasPrefix(norm, b+"/") {
			if len(b) > len(best) {
				best = b
			}
		}
	}
	if best != "" {
		return best
	}
	parts := strings.Split(norm, "/")
	if len(parts) <= 1 {
		return "."
	}
	dirs := parts[:len(parts)-1]
	if len(dirs) >= 2 {
		return dirs[0] + "/" + dirs[1]
	}
	return dirs[0]
}

// ComputeOrgCoupling computes deterministic directional co-change coupling, seat load,
// wait-time separation, handoffs, and scoped usage without invoking any LLM.
func (s *Service) ComputeOrgCoupling(ctx context.Context, q OrgCouplingQuery) (OrgCouplingSnapshot, error) {
	return s.computeOrgCoupling(ctx, q, false)
}

func (s *Service) computeOrgCoupling(ctx context.Context, q OrgCouplingQuery, domainsOnly bool) (OrgCouplingSnapshot, error) {
	if !q.Zone.Valid() {
		return OrgCouplingSnapshot{}, zone.ErrInvalidZone
	}

	s.cfgMu.RLock()
	reposCopy := make(map[string]string, len(s.repos))
	for k, v := range s.repos {
		reposCopy[k] = v
	}
	boundsCopy := make(map[string][]string, len(s.repoModuleBoundaries))
	for k, v := range s.repoModuleBoundaries {
		boundsCopy[k] = slices.Clone(v)
	}
	policy := s.orgOptPolicy
	wsCopy := make(map[string]workspace.Workspace, len(s.workspaces))
	for k, v := range s.workspaces {
		wsCopy[k] = v
	}
	s.cfgMu.RUnlock()

	nodeID := strings.TrimSpace(q.NodeID)
	if nodeID == "" {
		if hn, err := os.Hostname(); err == nil && strings.TrimSpace(hn) != "" {
			nodeID = strings.TrimSpace(hn)
		} else {
			nodeID = "local"
		}
	}

	wsID := strings.TrimSpace(q.WorkspaceID)
	wsScoped := wsID != ""
	allowedRepos := make(map[string]bool)
	allowedSeats := make(map[string]bool)
	if wsScoped {
		if ws, ok := wsCopy[wsID]; ok {
			for _, rid := range ws.Repositories {
				if clean := strings.TrimSpace(rid); clean != "" {
					allowedRepos[clean] = true
				}
			}
			for _, sid := range ws.Seats {
				if clean := strings.TrimSpace(sid); clean != "" {
					allowedSeats[clean] = true
				}
			}
		}
	}

	// Count in how many workspaces each seat is registered so shared seats are flagged.
	seatWorkspaceCount := make(map[string]int)
	for _, ws := range wsCopy {
		seen := make(map[string]bool)
		for _, sid := range ws.Seats {
			if clean := strings.TrimSpace(sid); clean != "" && !seen[clean] {
				seen[clean] = true
				seatWorkspaceCount[clean]++
			}
		}
	}

	repoFilter := make(map[string]bool)
	for _, rid := range q.RepoIDs {
		if clean := strings.TrimSpace(rid); clean != "" {
			if wsScoped && !allowedRepos[clean] {
				continue
			}
			repoFilter[clean] = true
		}
	}

	scopedRepos := make([]string, 0, len(reposCopy))
	for rid := range reposCopy {
		if len(repoFilter) > 0 && !repoFilter[rid] {
			continue
		}
		if wsScoped && !allowedRepos[rid] {
			continue
		}
		scopedRepos = append(scopedRepos, rid)
	}
	slices.Sort(scopedRepos)
	if q.Analyze != nil {
		if !wsScoped || q.Zone != zone.Secure {
			return OrgCouplingSnapshot{}, ErrCapabilityDenied
		}
		_, ok := wsCopy[wsID]
		if !ok {
			return OrgCouplingSnapshot{}, ErrCapabilityDenied
		}

		for id := range reposCopy {
			if _, ok := slices.BinarySearch(scopedRepos, id); !ok {
				delete(reposCopy, id)
			}
		}
		for _, id := range q.RepoIDs {
			if id = strings.TrimSpace(id); id != "" && !allowedRepos[id] {
				return OrgCouplingSnapshot{}, ErrCapabilityDenied
			}
		}
	}

	windowDays := q.WindowDays
	if windowDays <= 0 {
		windowDays = policy.WindowDays
	}
	now := q.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	var windowStart *time.Time
	if windowDays > 0 {
		wsTime := now.Add(-time.Duration(windowDays) * 24 * time.Hour).UTC()
		windowStart = &wsTime
	}

	seatsByID, err := s.ListSeats(ctx, q.Zone)
	if err != nil {
		return OrgCouplingSnapshot{}, err
	}

	usageScope := "zone_scoped_cases"
	if wsID != "" {
		usageScope = "workspace_scoped_cases"
	}

	type seatAcc struct {
		row            OrgSeatLoadRow
		approvalWaitMS int64
		hasApproval    bool
		execWaitMS     int64
		hasExecWait    bool
		compDurMS      int64
		hasCompDur     bool
		tokens         int
		hasTokens      bool
		uncached       int
		hasUncached    bool
		compactions    int
		hasCompactions bool
		costUSD        float64
		hasCost        bool
	}
	seatAccs := make(map[string]*seatAcc)
	ensureSeat := func(sid string) *seatAcc {
		if sid == "" {
			return nil
		}
		if acc, ok := seatAccs[sid]; ok {
			return acc
		}
		st, hasSeat := seatsByID[sid]
		if q.Zone == zone.Open && hasSeat && st.Zone != zone.Open {
			return nil
		}
		sz := q.Zone
		if hasSeat {
			sz = st.Zone
		}
		acc := &seatAcc{
			row: OrgSeatLoadRow{
				SeatID:                 sid,
				Zone:                   sz,
				SharedAcrossWorkspaces: seatWorkspaceCount[sid] > 1,
				RunsByStatus:           make(map[string]int),
				UsageSourceScope:       usageScope,
				UsageUnits:             "tokens,usd,ms",
				DomainConcentration:    make(map[string]int),
			},
		}
		seatAccs[sid] = acc
		return acc
	}
	for sid, st := range seatsByID {
		if q.Zone == zone.Open && st.Zone != zone.Open {
			continue
		}
		if wsScoped && !allowedSeats[sid] {
			continue
		}
		ensureSeat(sid)
	}

	// Load historical release.pr_merged events from global ledger to map merged PR SHAs onto cases.
	type mergedPRRecord struct {
		Connector string
		Repo      string
		Number    int
		MergeSHA  string
	}
	mergedPRsByCase := make(map[string][]mergedPRRecord)
	if globalEvs, gErr := s.store.ReadGlobal(ctx, q.Zone, q.Zone, 0); gErr == nil {
		for _, gev := range globalEvs {
			if gev.Type != ledger.ReleasePRMerged {
				continue
			}
			var mp struct {
				CaseID    string `json:"case_id"`
				Connector string `json:"connector"`
				Repo      string `json:"repo"`
				PRNumber  int    `json:"pr_number"`
				MergeSHA  string `json:"merge_sha"`
				Merged    bool   `json:"merged"`
			}
			if json.Unmarshal(gev.Data, &mp) == nil && mp.CaseID != "" && strings.TrimSpace(mp.MergeSHA) != "" {
				mergedPRsByCase[strings.TrimSpace(mp.CaseID)] = append(mergedPRsByCase[strings.TrimSpace(mp.CaseID)], mergedPRRecord{
					Connector: strings.TrimSpace(mp.Connector),
					Repo:      strings.TrimSpace(mp.Repo),
					Number:    mp.PRNumber,
					MergeSHA:  strings.TrimSpace(mp.MergeSHA),
				})
			}
		}
	}

	s.cfgMu.RLock()
	connsCopy := make(map[string]port.ExternalConnector, len(s.connectors))
	for k, v := range s.connectors {
		if q.Analyze == nil || slices.Contains(wsCopy[wsID].Connectors, k) {
			connsCopy[k] = v
		}
	}
	s.cfgMu.RUnlock()

	caseIDs, err := s.store.ListCases(ctx)
	if err != nil {
		return OrgCouplingSnapshot{}, err
	}
	slices.Sort(caseIDs)

	domainCases := make(map[string]map[string]bool)
	domainRepo := make(map[string]string)
	domainArea := make(map[string]string)
	domainDirs := map[string]map[string]bool{}
	domainSeatCounts := make(map[string]map[string]int)

	type handoffAcc struct {
		from       string
		to         string
		count      int
		roundTrips int
		delaySumMS int64
		delayCount int
		caseRefs   map[string]bool
	}
	handoffAccs := make(map[[2]string]*handoffAcc)
	recordHandoff := func(from, to, caseID string, resumeDelayMS *int64) {
		if from == "" || to == "" || from == to {
			return
		}
		k := [2]string{from, to}
		h, ok := handoffAccs[k]
		if !ok {
			h = &handoffAcc{from: from, to: to, caseRefs: make(map[string]bool)}
			handoffAccs[k] = h
		}
		h.count++
		h.caseRefs[caseID] = true
		if resumeDelayMS != nil && *resumeDelayMS >= 0 {
			h.delaySumMS += *resumeDelayMS
			h.delayCount++
		}
	}

	seenRunIDs := make(map[string]bool)
	var excluded []OrgExcludedCase
	var supporting []OrgCaseFileEvidence
	var confirmedRefs []string
	nonRepoCases := 0
	completedRepoCases := 0
	missingCoverageCases := 0
	totalInspected := 0
	var watermark time.Time

	for _, cid := range caseIDs {
		c, evs, loadErr := s.LoadCaseWithEvents(ctx, cid)
		if loadErr != nil {
			if q.Analyze != nil {
				return OrgCouplingSnapshot{}, fmt.Errorf("coupling projection unavailable")
			}
			continue
		}
		if (q.Analyze != nil || q.Zone == zone.Open) && c.Zone != q.Zone {
			continue
		}
		if wsID != "" && strings.TrimSpace(c.WorkspaceID) != wsID {
			continue
		}

		var caseStartTS, caseEndTS time.Time
		for _, ev := range evs {
			if caseStartTS.IsZero() || ev.TS.Before(caseStartTS) {
				caseStartTS = ev.TS
			}
			if ev.TS.After(caseEndTS) {
				caseEndTS = ev.TS
			}
		}
		if windowStart != nil && !caseEndTS.IsZero() && caseEndTS.Before(*windowStart) {
			excluded = append(excluded, OrgExcludedCase{CaseID: cid, Reason: "outside_window"})
			continue
		}
		if caseEndTS.After(watermark) {
			watermark = caseEndTS
		}

		// Determine case's associated repositories (if any).
		caseRepos := collectCaseRepoIDs(c, seatsByID, reposCopy)
		if len(repoFilter) > 0 {
			matched := false
			for _, rid := range caseRepos {
				if repoFilter[rid] {
					matched = true
					break
				}
			}
			if !matched {
				excluded = append(excluded, OrgExcludedCase{CaseID: cid, Reason: "outside_repo_filter"})
				continue
			}
		}

		totalInspected++

		// Track per-case workload, runs (deduplicated by run_id), wait times, retries, handoffs, and usage.
		caseSeats := make(map[string]bool)
		primarySeat := strings.TrimSpace(c.AssignedSeat)
		if primarySeat != "" {
			caseSeats[primarySeat] = true
		}

		reqTimeByDec := make(map[string]time.Time)
		reqBlockingByDec := make(map[string]bool)
		firstExecStartBySeat := make(map[string]time.Time)
		taskAttempts := make(map[string]int)
		var lastRunSeat string
		var lastRunEnd time.Time
		caseHandoffPairs := make(map[[2]string]bool)

		// Collect Priority 2 merge_commits_by_repo and Priority 3 cell.checkpoint SHAs from events.
		mergeCommitsByRepo := make(map[string][]string)
		checkpointCommitsByRepo := make(map[string][]string)

		for _, ev := range evs {
			switch ev.Type {
			case ledger.DecisionRequested:
				var dr struct {
					DecisionID string `json:"decision_id"`
					Blocking   *bool  `json:"blocking_case"`
				}
				if json.Unmarshal(ev.Data, &dr) == nil && dr.DecisionID != "" {
					reqTimeByDec[dr.DecisionID] = ev.TS
					reqBlockingByDec[dr.DecisionID] = dr.Blocking == nil || *dr.Blocking
				}
			case ledger.DecisionResolved:
				var dr struct {
					DecisionID string `json:"decision_id"`
				}
				if json.Unmarshal(ev.Data, &dr) == nil && dr.DecisionID != "" {
					if reqTS, ok := reqTimeByDec[dr.DecisionID]; ok && reqBlockingByDec[dr.DecisionID] {
						waitMS := ev.TS.Sub(reqTS).Milliseconds()
						if waitMS < 0 {
							waitMS = 0
						}
						if primarySeat != "" {
							if acc := ensureSeat(primarySeat); acc != nil {
								acc.approvalWaitMS += waitMS
								acc.hasApproval = true
							}
						}
					}
				}
			case ledger.CellCheckpoint:
				var cp struct {
					RepoID    string `json:"repo_id"`
					CommitSHA string `json:"commit_sha"`
					HeadSHA   string `json:"head_sha"`
				}
				if json.Unmarshal(ev.Data, &cp) == nil {
					sha := strings.TrimSpace(cp.CommitSHA)
					if sha == "" {
						sha = strings.TrimSpace(cp.HeadSHA)
					}
					if sha != "" {
						rid := resolveCaseRepoID(cp.RepoID, caseRepos, reposCopy)
						if rid != "" {
							checkpointCommitsByRepo[rid] = appendUniqueString(checkpointCommitsByRepo[rid], sha)
						}
					}
				}
			case ledger.CellCompleted:
				var cc struct {
					RunID       string           `json:"run_id"`
					TaskID      string           `json:"task_id"`
					Seat        string           `json:"seat"`
					Status      string           `json:"status"`
					TokensUsed  *int             `json:"tokens_used"`
					DurationMS  int64            `json:"duration_ms"`
					Compactions *int             `json:"compaction_count"`
					CacheUsage  *port.CacheUsage `json:"cache_usage"`
				}
				if json.Unmarshal(ev.Data, &cc) != nil {
					continue
				}
				if runID := strings.TrimSpace(cc.RunID); runID != "" {
					if seenRunIDs[runID] {
						continue
					}
					seenRunIDs[runID] = true
				}
				seat := strings.TrimSpace(cc.Seat)
				if seat == "" {
					seat = primarySeat
				}
				if seat == "" {
					continue
				}
				caseSeats[seat] = true
				acc := ensureSeat(seat)
				if acc == nil {
					continue
				}
				status := strings.TrimSpace(cc.Status)
				if status == "" {
					status = "completed"
				}
				acc.row.RunsByStatus[status]++
				if cc.TaskID != "" {
					taskAttempts[cc.TaskID]++
					if taskAttempts[cc.TaskID] > 1 {
						acc.row.RetryCount++
					}
				}
				if cc.TokensUsed != nil && *cc.TokensUsed > 0 {
					acc.tokens += *cc.TokensUsed
					acc.hasTokens = true
				}
				if cc.CacheUsage != nil && cc.CacheUsage.InputTokens > 0 {
					uncached := cc.CacheUsage.InputTokens - cc.CacheUsage.ReadTokens
					if uncached < 0 {
						uncached = 0
					}
					acc.uncached += uncached
					acc.hasUncached = true
				}
				if cc.Compactions != nil && *cc.Compactions > 0 {
					acc.compactions += *cc.Compactions
					acc.hasCompactions = true
				}
				runStart := ev.TS
				if cc.DurationMS > 0 {
					runStart = ev.TS.Add(-time.Duration(cc.DurationMS) * time.Millisecond)
				}
				if _, seen := firstExecStartBySeat[seat]; !seen && !caseStartTS.IsZero() {
					firstExecStartBySeat[seat] = runStart
					waitMS := runStart.Sub(caseStartTS).Milliseconds()
					if waitMS < 0 {
						waitMS = 0
					}
					acc.execWaitMS += waitMS
					acc.hasExecWait = true
				}
				if lastRunSeat != "" && lastRunSeat != seat {
					var delayPtr *int64
					if !lastRunEnd.IsZero() && !runStart.Before(lastRunEnd) {
						d := runStart.Sub(lastRunEnd).Milliseconds()
						delayPtr = &d
					}
					recordHandoff(lastRunSeat, seat, cid, delayPtr)
					caseHandoffPairs[[2]string{lastRunSeat, seat}] = true
				}
				lastRunSeat = seat
				lastRunEnd = ev.TS
			case ledger.GateEvaluated:
				var ge struct {
					Seat   string `json:"seat"`
					Passed bool   `json:"passed"`
				}
				if json.Unmarshal(ev.Data, &ge) == nil && !ge.Passed {
					seat := strings.TrimSpace(ge.Seat)
					if seat == "" {
						seat = primarySeat
					}
					if acc := ensureSeat(seat); acc != nil {
						acc.row.ReworkCount++
					}
				}
			case ledger.PeerWorkUpdated:
				var pw struct {
					FromSeat string `json:"from_seat"`
					ToSeat   string `json:"to_seat"`
					Status   string `json:"status"`
				}
				if json.Unmarshal(ev.Data, &pw) == nil && pw.FromSeat != "" && pw.ToSeat != "" {
					if pw.Status == "" || pw.Status == "requested" || pw.Status == "accepted" {
						recordHandoff(pw.FromSeat, pw.ToSeat, cid, nil)
						caseHandoffPairs[[2]string{pw.FromSeat, pw.ToSeat}] = true
					}
				}
			case ledger.HillMoved, ledger.CaseClosed:
				var cv struct {
					MergeCommitsByRepo map[string]string `json:"merge_commits_by_repo"`
					MergeCommitSHA     string            `json:"merge_commit_sha"`
					MergeCommit        string            `json:"merge_commit"`
					RepoID             string            `json:"repo_id"`
				}
				if json.Unmarshal(ev.Data, &cv) == nil {
					for rid, sha := range cv.MergeCommitsByRepo {
						cleanR := strings.TrimSpace(rid)
						cleanS := strings.TrimSpace(sha)
						if cleanR != "" && cleanS != "" {
							mergeCommitsByRepo[cleanR] = appendUniqueString(mergeCommitsByRepo[cleanR], cleanS)
						}
					}
					for _, cand := range []string{cv.MergeCommitSHA, cv.MergeCommit} {
						if cleanS := strings.TrimSpace(cand); cleanS != "" {
							rid := resolveCaseRepoID(cv.RepoID, caseRepos, reposCopy)
							if rid != "" {
								mergeCommitsByRepo[rid] = appendUniqueString(mergeCommitsByRepo[rid], cleanS)
							}
						}
					}
				}
			}
		}

		// Record round-trips when both A->B and B->A occurred in the same case.
		for pair := range caseHandoffPairs {
			rev := [2]string{pair[1], pair[0]}
			if caseHandoffPairs[rev] {
				if h := handoffAccs[pair]; h != nil {
					h.roundTrips++
				}
			}
		}

		isCompleted := c.State == caseflow.Verified || c.State == caseflow.Closed
		for sid := range caseSeats {
			if acc := ensureSeat(sid); acc != nil {
				acc.row.CaseCount++
				if isCompleted {
					acc.row.CompletedCases++
					if !caseStartTS.IsZero() && !caseEndTS.IsZero() && !caseEndTS.Before(caseStartTS) {
						acc.compDurMS += caseEndTS.Sub(caseStartTS).Milliseconds()
						acc.hasCompDur = true
					}
				}
				if c.Appetite.SpentCostUSD > 0 && sid == primarySeat {
					acc.costUSD += c.Appetite.SpentCostUSD
					acc.hasCost = true
				}
			}
		}
		if !isCompleted {
			// Still record active/failed/aborted case state in RunsByStatus if no runs were logged yet.
			if primarySeat != "" {
				if acc := ensureSeat(primarySeat); acc != nil && len(acc.row.RunsByStatus) == 0 {
					acc.row.RunsByStatus[string(c.State)]++
				}
			}
			excluded = append(excluded, OrgExcludedCase{CaseID: cid, Reason: "not_completed:" + string(c.State)})
			continue
		}

		caseMergedPRs := mergedPRsByCase[cid]
		if len(caseRepos) == 0 && len(c.PullRequests) == 0 && len(mergeCommitsByRepo) == 0 && len(caseMergedPRs) == 0 {
			nonRepoCases++
			excluded = append(excluded, OrgExcludedCase{CaseID: cid, Reason: "non_repo_case"})
			continue
		}
		completedRepoCases++

		// Priority 1 (Confirmed): Connected PR MergeSHAs, release.pr_merged, and retroactive read-only connector lookup.
		confirmedFiles := make(map[[2]string]bool) // [repoID, relPath]
		expectedSources := 0
		resolvedSources := 0
		seenPRNums := make(map[string]bool)

		resolvePRFiles := func(connectorName, repoHint string, prNum int, mergeSHA string) (int, bool) {
			rid := resolveCaseRepoID(repoHint, caseRepos, reposCopy)
			if q.Analyze != nil && (rid == "" || repoHint != "" && repoHint != rid && !strings.HasSuffix(repoHint, "/"+rid)) {
				return 0, false
			}
			repoPath := ""
			if rid != "" {
				repoPath = reposCopy[rid]
			}
			var files []string
			if mergeSHA != "" && repoPath != "" {
				files = s.gitCommitChangedFiles(ctx, repoPath, mergeSHA)
			}
			if len(files) == 0 && prNum > 0 {
				if detail, ok := lookupMergedPRDetail(ctx, connsCopy, connectorName, repoHint, prNum); ok && detail.Merged {
					if detail.MergeSHA != "" && repoPath != "" {
						files = s.gitCommitChangedFiles(ctx, repoPath, detail.MergeSHA)
					}
					if len(files) == 0 && len(detail.Files) > 0 {
						for _, f := range detail.Files {
							if norm := normalizeRepoRelPath(f.Filename); norm != "" && norm != "." {
								files = append(files, norm)
							}
						}
					}
				}
			}
			if len(files) == 0 || rid == "" {
				return 0, false
			}
			for _, f := range files {
				confirmedFiles[[2]string{rid, f}] = true
			}
			return len(files), true
		}

		for _, pr := range c.PullRequests {
			sha := strings.TrimSpace(pr.MergeSHA)
			if sha == "" {
				for _, mp := range caseMergedPRs {
					if mp.Number == pr.Number && (mp.Repo == "" || pr.Repo == "" || strings.EqualFold(mp.Repo, pr.Repo)) {
						sha = mp.MergeSHA
						break
					}
				}
			}
			prKey := fmt.Sprintf("%s#%d", strings.ToLower(strings.TrimSpace(pr.Repo)), pr.Number)
			seenPRNums[prKey] = true
			if sha != "" || pr.Number > 0 {
				expectedSources++
				if _, ok := resolvePRFiles(pr.Connector, pr.Repo, pr.Number, sha); ok {
					resolvedSources++
				}
			}
		}
		for _, mp := range caseMergedPRs {
			prKey := fmt.Sprintf("%s#%d", strings.ToLower(strings.TrimSpace(mp.Repo)), mp.Number)
			if seenPRNums[prKey] {
				continue
			}
			expectedSources++
			if _, ok := resolvePRFiles(mp.Connector, mp.Repo, mp.Number, mp.MergeSHA); ok {
				resolvedSources++
			}
		}

		// Priority 2 (Confirmed): merge_commits_by_repo / merge_commit_sha direct integration commits.
		for rid, shas := range mergeCommitsByRepo {
			repoPath := reposCopy[rid]
			for _, sha := range shas {
				expectedSources++
				if repoPath == "" {
					continue
				}
				files := s.gitCommitChangedFiles(ctx, repoPath, sha)
				if len(files) > 0 {
					resolvedSources++
					for _, f := range files {
						confirmedFiles[[2]string{rid, f}] = true
					}
				}
			}
		}

		// Priority 3 (Supporting evidence ONLY, never mixed into confirmed coupling): CellCheckpoint.
		for rid, shas := range checkpointCommitsByRepo {
			repoPath := reposCopy[rid]
			domSet := make(map[string]bool)
			if repoPath != "" {
				for _, sha := range shas {
					for _, f := range s.gitCommitChangedFiles(ctx, repoPath, sha) {
						domSet[rid+":"+ClassifyRepoArea(f, boundsCopy[rid])] = true
					}
				}
			}
			supporting = append(supporting, OrgCaseFileEvidence{
				CaseID:     cid,
				Source:     "cell_checkpoint",
				RepoID:     rid,
				CommitSHAs: slices.Clone(shas),
				Domains:    sortedKeys(domSet),
			})
		}

		// P2: Exclude incomplete/partial multi-PR or multi-repo coverage from confirmed aggregation.
		if expectedSources > 0 && resolvedSources > 0 && resolvedSources < expectedSources {
			missingCoverageCases++
			excluded = append(excluded, OrgExcludedCase{CaseID: cid, Reason: "partial_repo_file_coverage"})
			continue
		}

		if len(confirmedFiles) == 0 {
			missingCoverageCases++
			// Priority 4 (Tracking candidate ONLY, never mixed into confirmed coupling): commit message CASE ID grep.
			for _, rid := range caseRepos {
				repoPath := reposCopy[rid]
				if repoPath == "" {
					continue
				}
				shas := s.gitFindCommitsByCaseID(ctx, repoPath, cid)
				if len(shas) == 0 {
					continue
				}
				domSet := make(map[string]bool)
				for _, sha := range shas {
					for _, f := range s.gitCommitChangedFiles(ctx, repoPath, sha) {
						domSet[rid+":"+ClassifyRepoArea(f, boundsCopy[rid])] = true
					}
				}
				supporting = append(supporting, OrgCaseFileEvidence{
					CaseID:     cid,
					Source:     "commit_message_candidate",
					RepoID:     rid,
					CommitSHAs: shas,
					Domains:    sortedKeys(domSet),
				})
			}
			excluded = append(excluded, OrgExcludedCase{CaseID: cid, Reason: "no_confirmed_merge_files"})
			continue
		}

		// Union of (repo_id, area) for this single completed case sample.
		caseDomains := make(map[string]bool)
		for rf := range confirmedFiles {
			rid, relPath := rf[0], rf[1]
			area := ClassifyRepoArea(relPath, boundsCopy[rid])
			domID := rid + ":" + area
			caseDomains[domID] = true
			domainRepo[domID] = rid
			domainArea[domID] = area
			if domainDirs[domID] == nil {
				domainDirs[domID] = map[string]bool{}
			}
			for dir := filepath.Dir(relPath); dir != "." && dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
				if dir != area && !strings.HasPrefix(dir, area+"/") {
					break
				}
				domainDirs[domID][dir] = true
			}
		}

		confirmedRefs = append(confirmedRefs, cid)
		domList := sortedKeys(caseDomains)
		for _, d := range domList {
			if domainCases[d] == nil {
				domainCases[d] = make(map[string]bool)
			}
			domainCases[d][cid] = true
			if domainSeatCounts[d] == nil {
				domainSeatCounts[d] = make(map[string]int)
			}
			for sid := range caseSeats {
				domainSeatCounts[d][sid]++
				if acc := ensureSeat(sid); acc != nil {
					acc.row.DomainConcentration[d]++
				}
			}
		}
	}
	domains := make([]OrgDomainSummary, 0, len(domainCases))
	for domID, cset := range domainCases {
		domains = append(domains, OrgDomainSummary{
			DomainID:    domID,
			RepoID:      domainRepo[domID],
			Area:        domainArea[domID],
			directories: sortedKeys(domainDirs[domID]),
			CaseCount:   len(cset),
			CaseRefs:    sortedKeys(cset),
			Seats:       domainSeatCounts[domID],
		})
	}
	slices.SortFunc(domains, func(a, b OrgDomainSummary) int {
		if a.CaseCount != b.CaseCount {
			return b.CaseCount - a.CaseCount
		}
		return strings.Compare(a.DomainID, b.DomainID)
	})

	if domainsOnly {
		return OrgCouplingSnapshot{Domains: domains}, nil
	}
	var pairs []OrgCouplingPair
	if q.Analyze != nil {
		pairs, err = q.Analyze(ctx, domains)
		if err != nil {
			return OrgCouplingSnapshot{}, err
		}
	} else {
		pairs = localOrgPairs(domainCases)
	}

	seatRows := make([]OrgSeatLoadRow, 0, len(seatAccs))
	for _, acc := range seatAccs {
		row := acc.row
		if acc.hasApproval {
			v := acc.approvalWaitMS
			row.ApprovalWaitMS = &v
		}
		if acc.hasExecWait {
			v := acc.execWaitMS
			row.ExecutionWaitMS = &v
		}
		if acc.hasCompDur {
			v := acc.compDurMS
			row.CompletionDurationMS = &v
		}
		if acc.hasTokens {
			v := acc.tokens
			row.TokensUsed = &v
		}
		if acc.hasUncached {
			v := acc.uncached
			row.UncachedInputTokens = &v
		}
		if acc.hasCompactions {
			v := acc.compactions
			row.CompactionCount = &v
		}
		if acc.hasCost {
			v := acc.costUSD
			row.SpentCostUSD = &v
		}
		seatRows = append(seatRows, row)
	}
	slices.SortFunc(seatRows, func(a, b OrgSeatLoadRow) int {
		if a.CaseCount != b.CaseCount {
			return b.CaseCount - a.CaseCount
		}
		return strings.Compare(a.SeatID, b.SeatID)
	})

	handoffs := make([]OrgHandoffEdge, 0, len(handoffAccs))
	for _, h := range handoffAccs {
		var avgDelay *int64
		if h.delayCount > 0 {
			v := h.delaySumMS / int64(h.delayCount)
			avgDelay = &v
		}
		handoffs = append(handoffs, OrgHandoffEdge{
			FromSeat:         h.from,
			ToSeat:           h.to,
			Count:            h.count,
			RoundTrips:       h.roundTrips,
			AvgResumeDelayMS: avgDelay,
			CaseRefs:         sortedKeys(h.caseRefs),
		})
	}
	slices.SortFunc(handoffs, func(a, b OrgHandoffEdge) int {
		if a.Count != b.Count {
			return b.Count - a.Count
		}
		if c := strings.Compare(a.FromSeat, b.FromSeat); c != 0 {
			return c
		}
		return strings.Compare(a.ToSeat, b.ToSeat)
	})

	if excluded == nil {
		excluded = []OrgExcludedCase{}
	}
	if supporting == nil {
		supporting = []OrgCaseFileEvidence{}
	}
	if confirmedRefs == nil {
		confirmedRefs = []string{}
	}
	slices.Sort(confirmedRefs)

	var wmPtr *time.Time
	if !watermark.IsZero() {
		wm := watermark.UTC()
		wmPtr = &wm
	}

	var missingRate *float64
	if completedRepoCases > 0 {
		r := float64(missingCoverageCases) / float64(completedRepoCases)
		missingRate = &r
	}

	snap := OrgCouplingSnapshot{
		AggregationVersion:   orgCouplingAggregationVersion,
		NodeID:               nodeID,
		Zone:                 q.Zone,
		WorkspaceID:          wsID,
		RepoIDs:              scopedRepos,
		WindowDays:           windowDays,
		WindowStart:          windowStart,
		DataWatermark:        wmPtr,
		Policy:               policy,
		ConfirmedCaseSamples: len(confirmedRefs),
		TotalCasesInspected:  totalInspected,
		NonRepoCases:         nonRepoCases,
		MissingCoverageRate:  missingRate,
		ExcludedCases:        excluded,
		Domains:              domains,
		CouplingPairs:        pairs,
		Seats:                seatRows,
		Handoffs:             handoffs,
		SupportingEvidence:   supporting,
		CaseRefs:             confirmedRefs,
		ModelCalls:           0,
	}
	snap.SnapshotID = computeOrgCouplingSnapshotID(snap)
	return snap, nil
}

func computeOrgCouplingSnapshotID(snap OrgCouplingSnapshot) string {
	type keyPayload struct {
		Version     string    `json:"v"`
		NodeID      string    `json:"n"`
		Zone        zone.Zone `json:"z"`
		WorkspaceID string    `json:"w"`
		RepoIDs     []string  `json:"r"`
		WindowDays  int       `json:"d"`
		Watermark   string    `json:"m"`
		CaseRefs    []string  `json:"c"`
	}
	wm := ""
	if snap.DataWatermark != nil {
		wm = snap.DataWatermark.UTC().Format(time.RFC3339Nano)
	}
	raw, _ := json.Marshal(keyPayload{
		Version:     snap.AggregationVersion,
		NodeID:      snap.NodeID,
		Zone:        snap.Zone,
		WorkspaceID: snap.WorkspaceID,
		RepoIDs:     snap.RepoIDs,
		WindowDays:  snap.WindowDays,
		Watermark:   wm,
		CaseRefs:    snap.CaseRefs,
	})
	sum := sha256.Sum256(raw)
	return "snap_" + hex.EncodeToString(sum[:8])
}

func collectCaseRepoIDs(c *caseflow.Case, seats map[string]archetype.Seat, repos map[string]string) []string {
	seen := make(map[string]bool)
	add := func(rid string) {
		clean := strings.TrimSpace(rid)
		if clean == "" {
			return
		}
		if _, ok := repos[clean]; ok {
			seen[clean] = true
		}
	}
	if st, ok := seats[strings.TrimSpace(c.AssignedSeat)]; ok {
		add(st.RepoID)
	}
	for _, pr := range c.PullRequests {
		add(pr.Repo)
		if idx := strings.LastIndex(pr.Repo, "/"); idx >= 0 {
			add(pr.Repo[idx+1:])
		}
	}
	return sortedKeys(seen)
}

func resolveCaseRepoID(hint string, caseRepos []string, repos map[string]string) string {
	clean := strings.TrimSpace(hint)
	if clean != "" {
		if _, ok := repos[clean]; ok {
			return clean
		}
		if idx := strings.LastIndex(clean, "/"); idx >= 0 {
			tail := strings.TrimSpace(clean[idx+1:])
			if _, ok := repos[tail]; ok {
				return tail
			}
		}
	}
	if len(caseRepos) == 1 {
		return caseRepos[0]
	}
	if _, ok := repos["default"]; ok && len(repos) == 1 {
		return "default"
	}
	return ""
}

func (s *Service) gitCommitChangedFiles(ctx context.Context, repoPath, sha string) []string {
	if s.repository.History == nil {
		return nil
	}
	out, err := s.repository.History.CommitPaths(ctx, repoPath, sha)
	if err != nil {
		return nil
	}
	lines := bytes.Split(out, []byte{'\n'})
	seen := make(map[string]bool, len(lines))
	for _, raw := range lines {
		p := normalizeRepoRelPath(string(raw))
		if p != "" && p != "." {
			seen[p] = true
		}
	}
	return sortedKeys(seen)
}

func (s *Service) gitFindCommitsByCaseID(ctx context.Context, repoPath, caseID string) []string {
	if s.repository.History == nil {
		return nil
	}
	out, err := s.repository.History.CaseCommits(ctx, repoPath, caseID)
	if err != nil {
		return nil
	}
	lines := bytes.Split(out, []byte{'\n'})
	var shas []string
	for _, raw := range lines {
		if s := strings.TrimSpace(string(raw)); s != "" {
			shas = append(shas, s)
		}
	}
	return shas
}

func lookupMergedPRDetail(ctx context.Context, conns map[string]port.ExternalConnector, connName, repoHint string, prNum int) (port.GitHubPRDetail, bool) {
	if prNum <= 0 || len(conns) == 0 {
		return port.GitHubPRDetail{}, false
	}
	type prDetailReader interface {
		GetPullRequestDetail(ctx context.Context, number int) (port.GitHubPRDetail, error)
	}
	if clean := strings.TrimSpace(connName); clean != "" {
		if c, ok := conns[clean]; ok {
			if reader, ok2 := c.(prDetailReader); ok2 {
				if detail, err := reader.GetPullRequestDetail(ctx, prNum); err == nil {
					return detail, true
				}
			}
		}
	}
	if cleanRepo := strings.TrimSpace(repoHint); cleanRepo != "" {
		for _, c := range conns {
			if strings.EqualFold(strings.TrimSpace(c.Target()), cleanRepo) {
				if reader, ok := c.(prDetailReader); ok {
					if detail, err := reader.GetPullRequestDetail(ctx, prNum); err == nil {
						return detail, true
					}
				}
			}
		}
	}
	return port.GitHubPRDetail{}, false
}

func appendUniqueString(slice []string, v string) []string {
	if slices.Contains(slice, v) {
		return slice
	}
	return append(slice, v)
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// OrgPairAnalyzer receives confirmed domain membership after scope filtering.
type OrgPairAnalyzer func(context.Context, []OrgDomainSummary) ([]OrgCouplingPair, error)

// Preserve direct, node and open-zone callers outside the secure workspace contract.
func localOrgPairs(domainCases map[string]map[string]bool) []OrgCouplingPair {
	byCase := map[string][]string{}
	for domain, cases := range domainCases {
		for id := range cases {
			byCase[id] = append(byCase[id], domain)
		}
	}
	pairCases := map[[2]string]map[string]bool{}
	for cid, domains := range byCase {
		slices.Sort(domains)
		for i, a := range domains {
			for _, b := range domains[i+1:] {
				k := [2]string{a, b}
				if pairCases[k] == nil {
					pairCases[k] = map[string]bool{}
				}
				pairCases[k][cid] = true
			}
		}
	}
	pairs := make([]OrgCouplingPair, 0, len(pairCases))
	for k, cset := range pairCases {
		nA := len(domainCases[k[0]])
		nB := len(domainCases[k[1]])
		nAB := len(cset)
		var fromTo, toFrom *float64
		if nA > 0 {
			r := float64(nAB) / float64(nA)
			fromTo = &r
		}
		if nB > 0 {
			r := float64(nAB) / float64(nB)
			toFrom = &r
		}
		pairs = append(pairs, OrgCouplingPair{
			FromDomain:    k[0],
			ToDomain:      k[1],
			FromCount:     nA,
			ToCount:       nB,
			CoChangeCount: nAB,
			FromToRatio:   fromTo,
			ToFromRatio:   toFrom,
			CaseRefs:      sortedKeys(cset),
		})
	}
	slices.SortFunc(pairs, func(a, b OrgCouplingPair) int {
		if a.CoChangeCount != b.CoChangeCount {
			return b.CoChangeCount - a.CoChangeCount
		}
		if c := strings.Compare(a.FromDomain, b.FromDomain); c != 0 {
			return c
		}
		return strings.Compare(a.ToDomain, b.ToDomain)
	})

	return pairs
}
