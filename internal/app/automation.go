package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/telemetry"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

var (
	ErrPhaseBPrerequisitesUnmet = errors.New("Phase C contract_retire blocked: Phase B prerequisite migration cases are not all verified")
	ErrFanOutNoVerifiedWinner   = errors.New("competitive fan_out task produced zero verified candidates with valid winner_metric")
)

// DreamSeatSummary reports the result of an idle/manual RoleDossier Dream consolidation run.
type DreamSeatSummary struct {
	SeatID             string    `json:"seat_id"`
	Zone               zone.Zone `json:"zone"`
	DreamRevision      int       `json:"dream_revision"`
	ActivePrinciples   int       `json:"active_principles"`
	ArchivedPrinciples int       `json:"archived_principles"`
}

// TriggerDreamConsolidation runs immediate RoleDossier sleep consolidation (`dream.consolidated`)
// for a single Seat or across all provisioned Seats (`all == true`), without waiting for 5 episodes.
func (s *Service) TriggerDreamConsolidation(ctx context.Context, seatID string, seatZone zone.Zone, all bool) ([]DreamSeatSummary, error) {
	if s.dossiers == nil {
		return nil, ErrEngineNotConfigured
	}
	seats, err := s.ListSeats(ctx, zone.Secure)
	if err != nil {
		return nil, err
	}
	var targets []archetype.Seat
	if all {
		ids := make([]string, 0, len(seats))
		for id := range seats {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		for _, id := range ids {
			st := seats[id]
			if err := s.checkZoneAllowedByTier(st.Zone); err != nil {
				continue
			}
			targets = append(targets, st)
		}
	} else {
		st, ok := seats[strings.TrimSpace(seatID)]
		if !ok {
			return nil, fmt.Errorf("seat %q not found", seatID)
		}
		if seatZone != "" && st.Zone != seatZone {
			return nil, fmt.Errorf("seat %q is in zone %s, not %s", seatID, st.Zone, seatZone)
		}
		if err := s.checkZoneAllowedByTier(st.Zone); err != nil {
			return nil, err
		}
		targets = append(targets, st)
	}

	out := make([]DreamSeatSummary, 0, len(targets))
	for _, st := range targets {
		dos, err := s.RunDreamConsolidation(ctx, st.SeatID, st.Zone, nil, nil)
		if err != nil {
			return out, err
		}
		out = append(out, DreamSeatSummary{
			SeatID:             st.SeatID,
			Zone:               st.Zone,
			DreamRevision:      dos.DreamRevision,
			ActivePrinciples:   len(dos.SemanticPrinciples),
			ArchivedPrinciples: len(dos.ArchivedPrinciples),
		})
	}
	return out, nil
}

// ResolveConfiguredEndpoint resolves an EndpointProfile by name from s.endpoints (falling back to zone defaults
// if registered) so Web BFF Seat provisioning enforces identical EndpointProfile bindings as the CLI.
func (s *Service) ResolveConfiguredEndpoint(name string, seatZone zone.Zone) (zone.EndpointProfile, error) {
	target := strings.TrimSpace(name)
	if target == "" {
		if seatZone == zone.Open {
			target = "public-cloud"
		} else {
			target = "local-ollama"
		}
	}
	eps := s.endpointsSnapshot()
	for _, ep := range eps {
		if ep.Name == target {
			return ep, nil
		}
	}
	for _, ep := range eps {
		if ep.Zone == seatZone && zone.ValidateSeatBinding(seatZone, ep) == nil {
			return ep, nil
		}
	}
	if seatZone == zone.Secure && (target == "local-ollama" || len(eps) == 0) {
		return zone.EndpointProfile{
			Name:              target,
			Zone:              zone.Secure,
			BaseURL:           "http://127.0.0.1:11434/v1",
			ApprovedForSecure: true,
		}, nil
	}
	return zone.EndpointProfile{}, fmt.Errorf("endpoint profile %q is not configured", target)
}

func pactRequiresPhaseCRetire(p pact.Pact) bool {
	if strings.EqualFold(strings.TrimSpace(p.OutcomeForecast.Compatibility), "breaking_retire") || len(p.PrerequisiteCases) > 0 {
		return true
	}
	for _, dn := range p.Decisions {
		if dn.Kind == caseflow.KindContractRetire {
			return true
		}
	}
	return false
}

// verifyPhaseCPrerequisites enforces ARCHITECTURE.md §7 (`Expand-and-Contract` Phase C):
//  1. Every Phase B migration Case in `p.PrerequisiteCases` MUST exist, MUST have reached `Verified` or `Closed`
//     (and NOT discarded/aborted), and MUST carry a passed `gate.evaluated` receipt in its case ledger.
//  2. Every `contract_retire` DecisionNode declared on `p` MUST be resolved with its `RequiredOption` in `c.Decisions`.
func (s *Service) verifyPhaseCPrerequisites(ctx context.Context, p pact.Pact, c *caseflow.Case) error {
	if !pactRequiresPhaseCRetire(p) {
		return nil
	}
	if len(p.PrerequisiteCases) == 0 {
		return fmt.Errorf("%w: prerequisite_cases is empty", ErrPhaseBPrerequisitesUnmet)
	}
	for _, rawCID := range p.PrerequisiteCases {
		cid := strings.TrimSpace(rawCID)
		if cid == "" || cid == p.CaseID {
			return fmt.Errorf("%w: invalid prerequisite case %q", ErrPhaseBPrerequisitesUnmet, rawCID)
		}
		preCase, err := s.LoadCase(ctx, cid)
		if err != nil {
			return fmt.Errorf("%w: cannot load Phase B case %q: %v", ErrPhaseBPrerequisitesUnmet, cid, err)
		}
		if preCase.State != caseflow.Verified && preCase.State != caseflow.Closed {
			return fmt.Errorf("%w: Phase B case %q is in state %s (want verified or closed)", ErrPhaseBPrerequisitesUnmet, cid, preCase.State)
		}
		evs, err := s.store.ReadCase(ctx, cid, 0)
		if err != nil {
			return err
		}
		hasPassedGate := false
		wasDiscarded := false
		for _, ev := range evs {
			switch ev.Type {
			case ledger.GateEvaluated:
				var gp struct {
					Passed bool `json:"passed"`
				}
				if json.Unmarshal(ev.Data, &gp) == nil && gp.Passed {
					hasPassedGate = true
				}
			case ledger.CaseClosed:
				var cp struct {
					Resolution string `json:"resolution"`
				}
				if json.Unmarshal(ev.Data, &cp) == nil && cp.Resolution == "discarded" {
					wasDiscarded = true
				}
			}
		}
		if wasDiscarded || !hasPassedGate {
			return fmt.Errorf("%w: Phase B case %q lacks verified passing gate receipt (discarded=%v)", ErrPhaseBPrerequisitesUnmet, cid, wasDiscarded)
		}
	}

	if c != nil {
		foundRetireApproval := false
		for _, dn := range p.Decisions {
			if dn.Kind != caseflow.KindContractRetire {
				continue
			}
			resolved, ok := c.Decisions[dn.DecisionID]
			if !ok || !resolved.Resolved || resolved.SelectedOption != dn.RequiredOption {
				return fmt.Errorf("%w: Phase C contract_retire decision %q (want option %q)", ErrDecisionNotApproved, dn.DecisionID, dn.RequiredOption)
			}
			foundRetireApproval = true
		}
		if !foundRetireApproval {
			return fmt.Errorf("%w: Phase C breaking_retire Pact requires an approved contract_retire decision", ErrDecisionNotApproved)
		}
	}
	return nil
}

// PropagateUpstreamArtifactSupersede checks whether publishing `published` (`version > 1`) supersedes an earlier
// version depended on by existing Hub artifacts (`derived_from`), automatically emitting `artifact.stale_marked`
// within zone-flow boundaries (`CanFlowDirect`) and triaging stale artifacts into re-verification Issues!
func (s *Service) PropagateUpstreamArtifactSupersede(ctx context.Context, published port.ArtifactRecord) ([]delivery.Issue, error) {
	if s.artifacts == nil || published.Version <= 1 {
		return nil, nil
	}
	visible, err := s.artifacts.ListVisible(ctx, zone.Secure)
	if err != nil {
		return nil, err
	}
	prefix := published.ArtifactURI + "@v"
	updatedRef := fmt.Sprintf("%s@v%d", published.ArtifactURI, published.Version)
	markedAny := false

	for _, cand := range visible {
		if cand.Stale || (cand.ArtifactURI == published.ArtifactURI && cand.Version == published.Version) {
			continue
		}
		// Never write a secure upstream artifact URI into the open ledger!
		if !zone.CanFlowDirect(published.OriginZone, cand.OriginZone) {
			continue
		}
		if s.checkZoneAllowedByTier(cand.OriginZone) != nil {
			continue
		}
		dependsOnOlder := false
		for _, dep := range cand.DerivedFrom {
			if verStr, ok := strings.CutPrefix(strings.TrimSpace(dep), prefix); ok {
				if v, pErr := strconv.Atoi(verStr); pErr == nil && v > 0 && v < published.Version {
					dependsOnOlder = true
					break
				}
			}
		}
		if !dependsOnOlder {
			continue
		}
		staleData, _ := json.Marshal(map[string]any{
			"artifact_uri":         cand.ArtifactURI,
			"version":              cand.Version,
			"updated_upstream_uri": updatedRef,
		})
		if _, err := s.store.AppendGlobal(ctx, cand.OriginZone, ledger.Event{
			Type:   ledger.ArtifactStaleMarked,
			CaseID: published.SourceCaseID,
			Zone:   cand.OriginZone,
			Actor:  ledger.Actor{Kind: "coordinator", ID: "nerv"},
			Data:   staleData,
		}); err != nil {
			return nil, err
		}
		markedAny = true
	}
	if !markedAny {
		return nil, nil
	}
	return s.TriageStaleArtifacts(ctx, false)
}

// TriageStaleArtifacts scans visible Hub artifacts marked `stale == true` and idempotently opens a zone-matched
// re-verification `Issue` (and an optional `Case` when `openCases == true`), never crossing `secure -> open`.
func (s *Service) TriageStaleArtifacts(ctx context.Context, openCases bool) ([]delivery.Issue, error) {
	if s.artifacts == nil {
		return nil, ErrEngineNotConfigured
	}
	visible, err := s.artifacts.ListVisible(ctx, zone.Secure)
	if err != nil {
		return nil, err
	}
	existingIssues, err := s.ListIssues(ctx, zone.Secure)
	if err != nil {
		return nil, err
	}

	var opened []delivery.Issue
	for _, rec := range visible {
		if !rec.Stale {
			continue
		}
		if s.checkZoneAllowedByTier(rec.OriginZone) != nil {
			continue
		}
		verURI := fmt.Sprintf("%s@v%d", rec.ArtifactURI, rec.Version)
		digest := strings.ToUpper(sha256Hex([]byte("stale:" + string(rec.OriginZone) + ":" + verURI))[:8])
		issID := "ISS-STALE-" + digest
		if prev, exists := existingIssues[issID]; exists {
			if openCases && prev.ActiveCaseID == "" {
				cid := "CASE-STALE-" + digest
				if _, cErr := s.LoadCase(ctx, cid); cErr != nil {
					if _, oErr := s.OpenCase(ctx, cid, fmt.Sprintf("구버전 의존 산출물 재검증: %s", verURI), rec.OriginZone, 25, 1.5); oErr != nil {
						return opened, oErr
					}
				}
				prev.ActiveCaseID = cid
				prev.Status = delivery.IssueInCase
				if uErr := s.UpdateIssue(ctx, prev); uErr != nil {
					return opened, uErr
				}
				opened = append(opened, prev)
			}
			continue
		}

		fbID := "fb_stale_" + strings.ToLower(digest)
		ch := delivery.ChannelQATesting
		if rec.OriginZone == zone.Open {
			ch = delivery.ChannelCustomerPortal
		}
		_ = s.RecordFeedback(ctx, delivery.Feedback{
			FeedbackID:    fbID,
			Channel:       ch,
			OriginZone:    rec.OriginZone,
			Reporter:      "stale-detector",
			Summary:       fmt.Sprintf("상위 정본 갱신으로 %s 재검증 필요", verURI),
			LinkedIssueID: issID,
		})

		activeCaseID := ""
		status := delivery.IssueOpen
		if openCases {
			cid := "CASE-STALE-" + digest
			if _, lErr := s.LoadCase(ctx, cid); lErr != nil {
				if _, oErr := s.OpenCase(ctx, cid, fmt.Sprintf("구버전 의존 산출물 재검증: %s", verURI), rec.OriginZone, 25, 1.5); oErr != nil {
					return opened, oErr
				}
			}
			activeCaseID = cid
			status = delivery.IssueInCase
		}

		newIss := delivery.Issue{
			IssueID:      issID,
			Title:        fmt.Sprintf("상위 정본 변경에 따른 산출물 재검증: %s", verURI),
			Kind:         "stale_artifact",
			Severity:     delivery.SeverityMedium,
			Status:       status,
			Zone:         rec.OriginZone,
			FeedbackIDs:  []string{fbID},
			ActiveCaseID: activeCaseID,
		}
		if err := s.OpenIssue(ctx, newIss); err != nil {
			return opened, err
		}
		existingIssues[issID] = newIss
		opened = append(opened, newIss)
	}
	return opened, nil
}

func extractMetricFromSource(ms pact.WinnerMetricSpec, blobs map[string][]byte, publishes []port.ArtifactRecord, runnerRes []port.RunnerResult) (float64, bool) {
	if ms.Key == "" {
		return 0, false
	}
	tryJSONBytes := func(raw []byte) (float64, bool) {
		var obj map[string]any
		if json.Unmarshal(raw, &obj) != nil {
			return 0, false
		}
		if v, ok := numericFromAny(obj[ms.Key]); ok {
			return v, true
		}
		if nested, ok := obj["metrics"].(map[string]any); ok {
			if v, ok2 := numericFromAny(nested[ms.Key]); ok2 {
				return v, true
			}
		}
		return 0, false
	}

	switch ms.Source {
	case pact.MetricSourceRunner:
		kvRe := regexp.MustCompile(regexp.QuoteMeta(ms.Key) + `\s*[:=]\s*(-?[0-9]+(?:\.[0-9]+)?)`)
		for _, rr := range runnerRes {
			if ms.Selector != "" && rr.RunnerID != ms.Selector {
				continue
			}
			if v, ok := tryJSONBytes([]byte(strings.TrimSpace(rr.Output))); ok {
				return v, true
			}
			if m := kvRe.FindStringSubmatch(rr.Output); len(m) == 2 {
				if v, err := strconv.ParseFloat(m[1], 64); err == nil && !math.IsNaN(v) && !math.IsInf(v, 0) {
					return v, true
				}
			}
		}
		return 0, false

	case pact.MetricSourceLocalOutput:
		if ms.Selector != "" {
			raw, ok := blobs[ms.Selector]
			if !ok {
				return 0, false
			}
			return tryJSONBytes(raw)
		}
		blobKeys := make([]string, 0, len(blobs))
		for k := range blobs {
			blobKeys = append(blobKeys, k)
		}
		slices.Sort(blobKeys)
		for _, k := range blobKeys {
			if v, ok := tryJSONBytes(blobs[k]); ok {
				return v, true
			}
		}
		return 0, false

	case pact.MetricSourceArtifact:
		wantBase, wantVer := parseArtifactVersion(ms.Selector)
		for _, pub := range publishes {
			if ms.Selector != "" {
				if pub.ArtifactURI != ms.Selector && !(pub.ArtifactURI == wantBase && pub.Version == wantVer) {
					continue
				}
			}
			if v, ok := tryJSONBytes([]byte(pub.Content)); ok {
				return v, true
			}
		}
		return 0, false

	default:
		return 0, false
	}
}

func numericFromAny(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		if !math.IsNaN(n) && !math.IsInf(n, 0) {
			return n, true
		}
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	}
	return 0, false
}

func (s *Service) selectFanOutProducers(ctx context.Context, z zone.Zone, task pact.Task, seat archetype.Seat, primary port.DelegateAdapter, fanOut int) ([]port.DelegateAdapter, error) {
	if err := s.validateTaskDelegateForSeat(task, seat, primary.Name()); err != nil {
		return nil, err
	}
	unhealthy := make(map[string]bool)
	if fleet, err := s.ListDelegateStatuses(ctx, z); err == nil {
		for _, ds := range fleet {
			if ds.Zone == z && !ds.State.CanAcceptNewWork() {
				unhealthy[ds.Delegate] = true
			}
		}
	}
	selected := []port.DelegateAdapter{primary}
	usedNames := map[string]bool{primary.Name(): true}
	usedFamilies := map[string]bool{primary.ModelFamily(): true}

	var names []string
	for k := range s.delegates {
		names = append(names, k)
	}
	slices.Sort(names)

	// Pass 1: pick healthy, capability-compatible delegates from distinct model families!
	for _, k := range names {
		if len(selected) >= fanOut {
			break
		}
		cand := s.delegates[k]
		if usedNames[k] || unhealthy[k] || usedFamilies[cand.ModelFamily()] {
			continue
		}
		if s.validateTaskDelegateForSeat(task, seat, k) != nil {
			continue
		}
		selected = append(selected, cand)
		usedNames[k] = true
		usedFamilies[cand.ModelFamily()] = true
	}
	// Pass 2: fill remaining slots with any healthy, capability-compatible distinct delegate if needed.
	for _, k := range names {
		if len(selected) >= fanOut {
			break
		}
		if usedNames[k] || unhealthy[k] {
			continue
		}
		if s.validateTaskDelegateForSeat(task, seat, k) != nil {
			continue
		}
		selected = append(selected, s.delegates[k])
		usedNames[k] = true
	}
	if len(selected) < 2 {
		return nil, fmt.Errorf("task fan_out=%d requires at least 2 healthy compatible delegates (have %d)", fanOut, len(selected))
	}
	return selected, nil
}

// runCompetitiveFanOutTask executes `task.FanOut` (2..3) distinct producer delegates concurrently in isolated
// Work Cells, runs independent cross-model Verify Cells on each, adopts ONLY the verified candidate with the
// best quantitative `task.WinnerMetric` (`:min` default or `:max`), and discards losing cells without human diff toil!
func (s *Service) runCompetitiveFanOutTask(
	runCtx context.Context,
	isInterrupted func(stepCtx, parentRunCtx context.Context) bool,
	p pact.Pact,
	pactDigest string,
	task pact.Task,
	seat archetype.Seat,
	repoID string,
	primaryProd port.DelegateAdapter,
	defaultVer port.DelegateAdapter,
	opts ExecuteOptions,
	verdictSchemaPath, extractSchemaPath, recallPrompt string,
	taintedMap map[string]bool,
	stateMu *sync.Mutex,
	localScratchBlobs map[string][]byte,
	localProvenance map[string][]string,
	untaintedOutputs map[string]string,
	taskSawExternalInput bool,
) (waveTaskOutcome, error) {
	if isInterrupted == nil {
		isInterrupted = func(stepCtx, parentRunCtx context.Context) bool {
			return (stepCtx != nil && errors.Is(stepCtx.Err(), context.Canceled)) || errors.Is(parentRunCtx.Err(), context.Canceled)
		}
	}
	producers, err := s.selectFanOutProducers(runCtx, task.Zone, task, seat, primaryProd, task.FanOut)
	if err != nil {
		return waveTaskOutcome{}, err
	}
	metricSpec, mErr := pact.ParseWinnerMetricSpec(task.WinnerMetric)
	if mErr != nil {
		return waveTaskOutcome{}, mErr
	}
	maximize := metricSpec.Maximize

	type fanCandidateResult struct {
		idx          int
		prodDel      port.DelegateAdapter
		verDel       port.DelegateAdapter
		verDel2      port.DelegateAdapter
		sameModel    bool
		workCell     port.Cell
		hasWorkCell  bool
		runOut       port.RunOutput
		runnerRes    []port.RunnerResult
		passedNames  []string
		verOut       port.RunOutput
		verOut2      port.RunOutput
		ver1Passed   bool
		ver2Passed   bool
		quorumSplit  bool
		verified     bool
		tampered     []string
		metricVal    float64
		hasMetric    bool
		localBlobs   map[string][]byte
		localProv    map[string][]string
		untainted    map[string]string
		publishes    []port.ArtifactRecord
		untaintedVia string
		receiptID    string
		err          error
	}

	stateMu.Lock()
	for _, locIn := range append(slices.Clone(task.LocalInputs), task.ImageInputs...) {
		if untaintedOutputs[locIn] == "" && len(localProvenance[locIn]) > 0 {
			for _, upURI := range localProvenance[locIn] {
				if taintedMap[upURI] {
					taskSawExternalInput = true
					break
				}
			}
		}
	}
	stateMu.Unlock()

	results := make([]fanCandidateResult, len(producers))
	var wg sync.WaitGroup
	wg.Add(len(producers))

	for idx, candProd := range producers {
		go func(slot int, prodDel port.DelegateAdapter) {
			defer wg.Done()
			cr := fanCandidateResult{
				idx:        slot,
				prodDel:    prodDel,
				localBlobs: make(map[string][]byte),
				localProv:  make(map[string][]string),
				untainted:  make(map[string]string),
			}

			// Pick a cross-model verifier for this candidate producer!
			verDel := defaultVer
			sameModel := prodDel.ModelFamily() == verDel.ModelFamily()
			if sameModel && !opts.AllowSameModelVerify {
				if alt, found := s.pickCrossModelVerifier(runCtx, task.Zone, prodDel.ModelFamily()); found {
					verDel = alt
					sameModel = false
				} else {
					cr.err = fmt.Errorf("%w: fan_out candidate=%s(%s)", ErrSameModelForbidden, prodDel.Name(), prodDel.ModelFamily())
					results[slot] = cr
					return
				}
			}
			cr.verDel = verDel
			cr.sameModel = sameModel

			fanTaskID := fmt.Sprintf("%s-fan%d", task.TaskID, slot+1)
			wc, cErr := s.createTaskWorkCell(runCtx, repoID, p.CaseID, fanTaskID, task.Zone, opts.TargetBranch)
			if cErr != nil {
				cr.err = cErr
				results[slot] = cr
				return
			}
			cr.workCell = wc
			cr.hasWorkCell = true

			var staged []string
			for _, inURI := range task.HubInputs {
				content, rec, rErr := s.artifacts.ReadContent(runCtx, task.Zone, inURI)
				if rErr != nil {
					cr.err = rErr
					results[slot] = cr
					return
				}
				inRel := filepath.Join("scratch", "hub_inputs", sanitizeArtifactFilename(inURI))
				inFull := filepath.Join(wc.Path, inRel)
				if mkErr := os.MkdirAll(filepath.Dir(inFull), 0o700); mkErr != nil {
					cr.err = mkErr
					results[slot] = cr
					return
				}
				if len(content) == 0 {
					content, _ = json.Marshal(rec)
				}
				if wrErr := os.WriteFile(inFull, content, 0o600); wrErr != nil {
					cr.err = wrErr
					results[slot] = cr
					return
				}
				staged = append(staged, fmt.Sprintf("%s -> %s", inURI, filepath.ToSlash(inRel)))
			}

			stateMu.Lock()
			allLocalAndImages := append(slices.Clone(task.LocalInputs), task.ImageInputs...)
			for _, locIn := range allLocalAndImages {
				if data, ok := localScratchBlobs[locIn]; ok {
					dst := filepath.Join(wc.Path, filepath.FromSlash(locIn))
					_ = os.MkdirAll(filepath.Dir(dst), 0o700)
					_ = os.WriteFile(dst, data, 0o600)
					staged = append(staged, locIn)
				}
			}
			combinedLineage := combineLineage(task.HubInputs, allLocalAndImages, localProvenance, untaintedOutputs)
			stateMu.Unlock()

			protectedBefore := snapshotProtectedCellPaths(wc.Path)
			if !task.AllowProtectedPaths && hasProtectedSnapshotError(protectedBefore) {
				cr.tampered = []string{"__snapshot_error__"}
				cr.err = fmt.Errorf("%w: failed to snapshot protected cell paths before fan_out task %s", ErrProtectedPathTampered, task.TaskID)
				results[slot] = cr
				return
			}
			seatEP, epErr := s.resolveSeatEndpoint(task.Zone, seat.EndpointProfile)
			if epErr != nil {
				cr.err = epErr
				results[slot] = cr
				return
			}

			modeLabel := "execute"
			if task.Mode == pact.ModeConsultExtractOnly {
				modeLabel = "consult_extract"
			}
			reqSummary := strings.TrimSpace(task.Handoff.AnswerAs)
			if reqSummary == "" {
				reqSummary = task.TaskID
			}
			reqSummary = fmt.Sprintf("[후보 %d/%d %s] %s", slot+1, len(producers), prodDel.Name(), reqSummary)
			var runID string
			var runOut port.RunOutput
			ownedRunIDs := make(map[string]struct{})
			defer s.releaseSteeringLoopRuns(ownedRunIDs)
			for candTurn := 0; ; candTurn++ {
				runID = fmt.Sprintf("%s-%s-fan%d", p.CaseID, task.TaskID, slot+1)
				if candTurn > 0 {
					runID = fmt.Sprintf("%s-%s-fan%d-n%d", p.CaseID, task.TaskID, slot+1, candTurn)
				}
				ownedRunIDs[runID] = struct{}{}
				s.registerSteeringLoopRun(runID)
				claimedSteer, _ := s.claimPendingCaseSteering(p.CaseID, seat.Zone, seat.SeatID, task.SessionID, runID, ownedRunIDs)
				turnRecall := recallPrompt
				if claimedSteer != "" {
					if turnRecall != "" {
						turnRecall = claimedSteer + "\n\n" + turnRecall
					} else {
						turnRecall = claimedSteer
					}
				}
				reqPromptText := fmt.Sprintf("Task: %s [fan_out %d/%d, delegate=%s, metric=%s]\nAnswerAs: %s\nSoThat: %s",
					task.TaskID, slot+1, len(producers), prodDel.Name(), task.WinnerMetric, task.Handoff.AnswerAs, task.Handoff.SoThat)
				if strings.TrimSpace(turnRecall) != "" {
					reqPromptText += "\n" + strings.TrimSpace(turnRecall)
				}

				candCtx, finishCandRun := s.registerActiveRun(runCtx, ActiveRunInfo{
					RunID:          runID,
					CaseID:         p.CaseID,
					TaskID:         task.TaskID,
					SeatID:         seat.SeatID,
					SessionID:      task.SessionID,
					Delegate:       prodDel.Name(),
					Zone:           effectiveVisibilityZone(p.Zone, task.Zone),
					Mode:           modeLabel,
					RequestSummary: reqSummary,
					RequestPrompt:  reqPromptText,
				})
				var turnOut port.RunOutput
				var rErr error
				if task.Mode == pact.ModeConsultExtractOnly {
					consultSchema := extractSchemaPath
					for _, vc := range task.VerifyCmds {
						if relS, ok := vc.Args["schema"].(string); ok && strings.TrimSpace(relS) != "" {
							cand := filepath.Join(wc.Path, filepath.FromSlash(relS))
							if _, stErr := os.Stat(cand); stErr == nil {
								consultSchema = cand
								break
							}
						}
					}
					prompt := fmt.Sprintf("Task %s (%s) [fan_out candidate %d/%d]\nInputs: %s\nAnswerAs: %s\nWinnerMetric: %s\nNonGoals: %s",
						task.TaskID, task.Seat, slot+1, len(producers), strings.Join(staged, ", "),
						task.Handoff.AnswerAs, task.WinnerMetric, strings.Join(task.NonGoals, "; "))
					if turnRecall != "" {
						prompt += "\n\n" + turnRecall
					}
					turnOut, rErr = prodDel.Consult(candCtx, port.ConsultRequest{
						StartDir: seat.StartDir, SeatID: seat.SeatID, SessionID: task.SessionID,
						RunID: runID, Workdir: wc.Path, Zone: task.Zone, Prompt: prompt,
						ImagePaths: slices.Clone(task.ImageInputs),
						JSONSchema: consultSchema, Endpoint: seatEP, Model: seat.Model,
						OnOutput: func(chunk string) { s.UpdateActiveRunOutput(runID, chunk) },
					})
					if rErr == nil && len(task.LocalOutputs) > 0 {
						outFile := filepath.Join(wc.Path, filepath.FromSlash(task.LocalOutputs[0]))
						if mkErr := os.MkdirAll(filepath.Dir(outFile), 0o700); mkErr != nil {
							rErr = mkErr
						} else {
							rErr = os.WriteFile(outFile, []byte(turnOut.Text), 0o600)
						}
					}
				} else {
					var proj *pact.ProjectedTaskSpec
					if task.Zone == zone.Open {
						pr, prErr := pact.ProjectForOpenTask(p, task.TaskID)
						if prErr != nil {
							finishCandRun()
							cr.err = prErr
							results[slot] = cr
							return
						}
						proj = &pr
					}
					turnOut, rErr = prodDel.Execute(candCtx, port.ExecuteRequest{
						StartDir: seat.StartDir,
						RunID:    runID, CellPath: wc.Path, Zone: task.Zone, Task: task,
						ImagePaths:    slices.Clone(task.ImageInputs),
						ProjectedSpec: proj, RecallContext: turnRecall, Endpoint: seatEP, Model: seat.Model,
						OnOutput: func(chunk string) { s.UpdateActiveRunOutput(runID, chunk) },
					})
				}
				candInterrupted := isInterrupted(candCtx, runCtx)
				liveCandTail := s.ActiveRunOutputSnapshot(runID)

				turnStatus := "completed"
				turnExcerpt := strings.TrimSpace(turnOut.Text)
				if turnExcerpt == "" {
					turnExcerpt = strings.TrimSpace(liveCandTail)
				}
				if candInterrupted || errors.Is(rErr, ErrManagerInterrupted) {
					turnStatus = "interrupted"
				} else if rErr != nil {
					turnStatus = "failed"
					if turnExcerpt == "" {
						turnExcerpt = rErr.Error()
					}
				}
				_ = s.RecordCaseAgentOutput(p.Zone, CaseAgentOutputEntry{
					RunID:          runID,
					CaseID:         p.CaseID,
					TaskID:         task.TaskID,
					SeatID:         seat.SeatID,
					SessionID:      task.SessionID,
					Delegate:       prodDel.Name(),
					Zone:           task.Zone,
					Mode:           modeLabel,
					Status:         turnStatus,
					RequestSummary: reqSummary,
					RequestPrompt:  reqPromptText,
					Excerpt:        turnExcerpt,
					TokensUsed:     turnOut.TokensUsed,
					DurationMS:     turnOut.DurationMS,
				})
				if rErr == nil && !candInterrupted {
					s.markCaseSteeringApplied(p.CaseID, seat.Zone, runID)
				}
				finishCandRun()

				runOut.Text = turnOut.Text
				runOut.ModelFamily = turnOut.ModelFamily
				runOut.NeedsUserInput = turnOut.NeedsUserInput
				runOut.QuestionText = turnOut.QuestionText
				runOut.TokensUsed += turnOut.TokensUsed
				runOut.DurationMS += turnOut.DurationMS
				if turnOut.CacheUsage != nil {
					runOut.CacheUsage = turnOut.CacheUsage
				}

				cr.runOut = runOut
				if candInterrupted || errors.Is(rErr, ErrManagerInterrupted) {
					cr.err = ErrManagerInterrupted
					results[slot] = cr
					return
				}
				if rErr != nil {
					cr.err = rErr
					results[slot] = cr
					return
				}
				if !runOut.NeedsUserInput && candTurn < maxFollowUpNudgeTurns && s.hasPendingCaseSteering(p.CaseID, seat.Zone, seat.SeatID, task.SessionID, ownedRunIDs) {
					continue
				}
				break
			}
			s.releaseSteeringLoopRuns(ownedRunIDs)

			if !task.AllowProtectedPaths {
				if tampered := diffProtectedCellPaths(wc.Path, protectedBefore); len(tampered) > 0 {
					cr.tampered = tampered
					cr.err = fmt.Errorf("%w: %s", ErrProtectedPathTampered, strings.Join(tampered, ", "))
					results[slot] = cr
					return
				}
			}

			// Read local outputs BEFORE CommitWorkCell removes `scratch/`!
			receiptID := fmt.Sprintf("gate_%s_%s_fan%d_%x", p.CaseID, task.TaskID, slot+1, time.Now().UTC().UnixNano())
			cr.receiptID = receiptID
			if task.Mode == pact.ModeConsultExtractOnly && hasStrictExtractRunner(task) {
				cr.untaintedVia = zone.UntaintStrictExtractPrefix + receiptID
			}
			for _, locOut := range task.LocalOutputs {
				if b, rdErr := os.ReadFile(filepath.Join(wc.Path, filepath.FromSlash(locOut))); rdErr == nil {
					cr.localBlobs[locOut] = b
				}
				if cr.untaintedVia != "" {
					cr.untainted[locOut] = cr.untaintedVia
				}
				cr.localProv[locOut] = combinedLineage
			}

			if task.Mode == pact.ModeCellExecute && wc.RepoBacked {
				_ = os.RemoveAll(filepath.Join(wc.Path, "scratch"))
				wc, _, cErr = s.cells.CommitWorkCell(runCtx, wc, fmt.Sprintf("nerv(%s): %s [fan%d:%s]", p.CaseID, task.TaskID, slot+1, prodDel.Name()))
				if cErr != nil {
					cr.err = cErr
					results[slot] = cr
					return
				}
				cr.workCell = wc
			}

			vcCell, vErr := s.cells.CreateVerifyCell(runCtx, wc)
			if vErr != nil {
				cr.err = vErr
				results[slot] = cr
				return
			}
			runnerRes, rcErr := s.runners.RunTaskChecks(runCtx, vcCell.Path, task)
			if isInterrupted(nil, runCtx) {
				_ = s.cells.Cleanup(context.Background(), vcCell)
				cr.err = ErrManagerInterrupted
				results[slot] = cr
				return
			}
			cr.runnerRes = runnerRes
			allPassed := rcErr == nil && len(runnerRes) == len(task.VerifyCmds)
			for _, rr := range runnerRes {
				if !rr.Passed {
					allPassed = false
				} else {
					cr.passedNames = append(cr.passedNames, rr.RunnerID)
				}
			}
			if allPassed {
				verEP := s.defaultZoneEndpoint(task.Zone)
				verRunID := runID + "-verify"
				verPrompt := fmt.Sprintf("Verify task %s fan_out candidate %d", task.TaskID, slot+1)
				verReqSummary := fmt.Sprintf("검증 관문 심사 (%s fan%d)", task.TaskID, slot+1)
				verCtx, finishVerRun := s.registerActiveRun(runCtx, ActiveRunInfo{
					RunID:          verRunID,
					CaseID:         p.CaseID,
					TaskID:         task.TaskID,
					SeatID:         seat.SeatID,
					Delegate:       verDel.Name(),
					Zone:           effectiveVisibilityZone(p.Zone, task.Zone),
					Mode:           "verify",
					RequestSummary: verReqSummary,
					RequestPrompt:  verPrompt,
				})
				verOut, vfErr := verDel.Verify(verCtx, port.VerifyRequest{
					RunID: verRunID, VerifyCellPath: vcCell.Path, Zone: task.Zone,
					SchemaPath: verdictSchemaPath, Prompt: verPrompt,
					Endpoint: verEP,
					OnOutput: func(chunk string) { s.UpdateActiveRunOutput(verRunID, chunk) },
				})
				verInterrupted := isInterrupted(verCtx, runCtx)
				s.recordVerifierTurnOutput(p.Zone, p.CaseID, task.TaskID, seat.SeatID, verDel.Name(), task.Zone, verRunID, verReqSummary, verPrompt, verOut, vfErr, verInterrupted)
				finishVerRun()
				if verInterrupted || errors.Is(vfErr, ErrManagerInterrupted) {
					_ = s.cells.Cleanup(context.Background(), vcCell)
					cr.err = ErrManagerInterrupted
					results[slot] = cr
					return
				}
				cr.verOut = verOut
				valid1 := vfErr == nil && verOut.Verdict != nil
				pass1 := valid1 && verOut.Verdict.Passed
				cr.ver1Passed = pass1
				if task.VerifyQuorum == 2 {
					verDel2, v2SelErr := s.selectSecondVerifier(prodDel, verDel)
					if v2SelErr != nil {
						cr.err = v2SelErr
					} else {
						cr.verDel2 = verDel2
						vcCell2, vc2Err := s.cells.CreateVerifyCell(runCtx, wc)
						if vc2Err != nil {
							cr.err = vc2Err
						} else {
							ver2RunID := runID + "-verify2"
							ver2Prompt := fmt.Sprintf("Independent quorum verify #2 for task %s fan_out candidate %d", task.TaskID, slot+1)
							ver2ReqSummary := fmt.Sprintf("검증 관문 2차 심사 (%s fan%d)", task.TaskID, slot+1)
							ver2Ctx, finishVer2Run := s.registerActiveRun(runCtx, ActiveRunInfo{
								RunID:          ver2RunID,
								CaseID:         p.CaseID,
								TaskID:         task.TaskID,
								SeatID:         seat.SeatID,
								Delegate:       verDel2.Name(),
								Zone:           effectiveVisibilityZone(p.Zone, task.Zone),
								Mode:           "verify",
								RequestSummary: ver2ReqSummary,
								RequestPrompt:  ver2Prompt,
							})
							verOut2, vfErr2 := verDel2.Verify(ver2Ctx, port.VerifyRequest{
								RunID: ver2RunID, VerifyCellPath: vcCell2.Path, Zone: task.Zone,
								SchemaPath: verdictSchemaPath, Prompt: ver2Prompt,
								Endpoint: verEP,
								OnOutput: func(chunk string) { s.UpdateActiveRunOutput(ver2RunID, chunk) },
							})
							ver2Interrupted := isInterrupted(ver2Ctx, runCtx)
							s.recordVerifierTurnOutput(p.Zone, p.CaseID, task.TaskID, seat.SeatID, verDel2.Name(), task.Zone, ver2RunID, ver2ReqSummary, ver2Prompt, verOut2, vfErr2, ver2Interrupted)
							finishVer2Run()
							_ = s.cells.Cleanup(context.Background(), vcCell2)
							if ver2Interrupted || errors.Is(vfErr2, ErrManagerInterrupted) {
								_ = s.cells.Cleanup(context.Background(), vcCell)
								cr.err = ErrManagerInterrupted
								results[slot] = cr
								return
							}
							cr.verOut2 = verOut2
							valid2 := vfErr2 == nil && verOut2.Verdict != nil
							pass2 := valid2 && verOut2.Verdict.Passed
							cr.ver2Passed = pass2
							if valid1 && valid2 {
								if pass1 && pass2 {
									cr.verified = true
								} else if pass1 != pass2 {
									cr.quorumSplit = true
								}
							} else if vfErr != nil {
								cr.err = vfErr
							} else if vfErr2 != nil {
								cr.err = vfErr2
							}
						}
					}
				} else if pass1 {
					cr.verified = true
				}
			}
			_ = s.cells.Cleanup(context.Background(), vcCell)

			if cr.verified || cr.quorumSplit {
				for _, pubURI := range task.PublishArtifacts {
					baseURI, ver := parseArtifactVersion(pubURI)
					relPath := filepath.Join("artifacts", baseURI, fmt.Sprintf("v%d", ver), "output.json")
					payloadBytes, _ := os.ReadFile(filepath.Join(wc.Path, relPath))
					cr.publishes = append(cr.publishes, port.ArtifactRecord{
						ArtifactURI: baseURI, Version: ver, SHA256: sha256Hex(payloadBytes),
						Title: task.Handoff.AnswerAs, Kind: "structured_json", Canonical: true,
						ProducerSeat: seat.SeatID, ProducerArchetype: string(seat.ArchetypeID),
						SourceCaseID: p.CaseID, OriginZone: task.Zone, ExternalSourced: task.Zone == zone.Open,
						UntaintedVia: cr.untaintedVia, DerivedFrom: combinedLineage, Content: string(payloadBytes),
						GateReceipt: port.GateReceipt{
							ReceiptID: cr.receiptID, PlaybookID: task.PlaybookID, RunnersPassed: cr.passedNames,
							ProducerDelegate: prodDel.Name(), ProducerModelFamily: prodDel.ModelFamily(),
							VerifierDelegate: verDel.Name(), VerifierModelFamily: verDel.ModelFamily(),
							SameModelVerified: sameModel,
						},
					})
				}
			}
			results[slot] = cr
		}(idx, candProd)
	}
	wg.Wait()

	fanInterrupted := isInterrupted(nil, runCtx)
	if !fanInterrupted {
		for _, cr := range results {
			if errors.Is(cr.err, ErrManagerInterrupted) {
				fanInterrupted = true
				break
			}
		}
	}
	if fanInterrupted {
		for _, cr := range results {
			if cr.hasWorkCell {
				_ = s.cells.Cleanup(context.Background(), cr.workCell)
			}
		}
		return waveTaskOutcome{}, ErrManagerInterrupted
	}
	if runCtx.Err() != nil {
		for _, cr := range results {
			if cr.hasWorkCell {
				_ = s.cells.Cleanup(context.Background(), cr.workCell)
			}
		}
		return waveTaskOutcome{}, runCtx.Err()
	}

	// Resolve ONE authoritative metric source across ALL candidates so producer outputs NEVER override runner measurements
	// and candidates are NEVER compared across different sources!
	resolvedSpec := metricSpec
	if resolvedSpec.Source == pact.MetricSourceAuto {
		runnerProbe := pact.WinnerMetricSpec{Source: pact.MetricSourceRunner, Key: resolvedSpec.Key, Maximize: resolvedSpec.Maximize}
		anyRunnerMeasured := false
		for _, cr := range results {
			if cr.verified || cr.quorumSplit {
				if _, ok := extractMetricFromSource(runnerProbe, nil, nil, cr.runnerRes); ok {
					anyRunnerMeasured = true
					break
				}
			}
		}
		switch {
		case anyRunnerMeasured:
			resolvedSpec.Source = pact.MetricSourceRunner
		case len(task.LocalOutputs) > 0:
			resolvedSpec.Source = pact.MetricSourceLocalOutput
			resolvedSpec.Selector = task.LocalOutputs[0]
		case len(task.PublishArtifacts) > 0:
			resolvedSpec.Source = pact.MetricSourceArtifact
			resolvedSpec.Selector = task.PublishArtifacts[0]
		default:
			resolvedSpec.Source = pact.MetricSourceRunner
		}
	}
	for i := range results {
		if results[i].verified || results[i].quorumSplit {
			if val, ok := extractMetricFromSource(resolvedSpec, results[i].localBlobs, results[i].publishes, results[i].runnerRes); ok {
				results[i].metricVal = val
				results[i].hasMetric = true
			}
		}
	}

	// Security invariant: if ANY fan_out candidate tampered with protected paths, clean up all cells and abort immediately!
	for _, cr := range results {
		if len(cr.tampered) > 0 || errors.Is(cr.err, ErrProtectedPathTampered) {
			for _, c := range results {
				if c.hasWorkCell {
					_ = s.cells.Cleanup(runCtx, c.workCell)
				}
			}
			gateData, _ := json.Marshal(map[string]any{
				"receipt_id":        fmt.Sprintf("gate_tamper_%s_%s_%x", p.CaseID, task.TaskID, time.Now().UTC().UnixNano()),
				"scope":             "task",
				"task_id":           task.TaskID,
				"passed":            false,
				"reason":            "protected_path_tampered",
				"tampered_paths":    cr.tampered,
				"producer_delegate": cr.prodDel.Name(),
			})
			_, _ = s.store.AppendCase(runCtx, p.CaseID, ledger.Event{
				Type: ledger.GateEvaluated, CaseID: p.CaseID, Zone: p.Zone,
				Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: gateData,
			})
			return waveTaskOutcome{}, fmt.Errorf("%w: task %s candidate %s modified %s",
				ErrProtectedPathTampered, task.TaskID, cr.prodDel.Name(), strings.Join(cr.tampered, ", "))
		}
	}

	// Record `cell.completed` for every executed candidate (accurate token & Appetite compute accounting) and pick the quantitative winner!
	winnerIdx := -1
	bestSplitIdx := -1
	var sumMinutesUsed int
	var contenderSummary []map[string]any

	for i, cr := range results {
		if cr.runOut.DurationMS > 0 {
			sumMinutesUsed += int((cr.runOut.DurationMS + 59999) / 60000)
		}
		if cr.hasWorkCell && cr.runOut.TokensUsed >= 0 && (cr.err == nil || cr.quorumSplit) {
			cellBytes, _ := json.Marshal(map[string]any{
				"task_id":       task.TaskID,
				"seat":          task.Seat,
				"task_class":    task.TaskClass,
				"mode":          task.Mode,
				"delegate":      cr.prodDel.Name(),
				"model_family":  cr.prodDel.ModelFamily(),
				"duration_ms":   cr.runOut.DurationMS,
				"tokens_used":   cr.runOut.TokensUsed,
				"cache_usage":   cr.runOut.CacheUsage,
				"untainted_via": cr.untaintedVia,
				"fan_out_slot":  i + 1,
				"interrupted":   false,
			})
			_, _ = s.store.AppendCase(runCtx, p.CaseID, ledger.Event{
				Type: ledger.CellCompleted, CaseID: p.CaseID, Zone: p.Zone,
				Actor: ledger.Actor{Kind: "seat", ID: task.Seat}, Data: cellBytes,
			})
		}
		contenderSummary = append(contenderSummary, map[string]any{
			"delegate":     cr.prodDel.Name(),
			"verified":     cr.verified,
			"quorum_split": cr.quorumSplit,
			"has_metric":   cr.hasMetric,
			"metric":       cr.metricVal,
		})
		if cr.verified && cr.hasMetric {
			if winnerIdx == -1 {
				winnerIdx = i
			} else {
				best := results[winnerIdx].metricVal
				if (maximize && cr.metricVal > best) || (!maximize && cr.metricVal < best) {
					winnerIdx = i
				}
			}
		} else if cr.quorumSplit {
			if bestSplitIdx == -1 {
				bestSplitIdx = i
			} else if cr.hasMetric && !results[bestSplitIdx].hasMetric {
				bestSplitIdx = i
			} else if cr.hasMetric && results[bestSplitIdx].hasMetric {
				best := results[bestSplitIdx].metricVal
				if (maximize && cr.metricVal > best) || (!maximize && cr.metricVal < best) {
					bestSplitIdx = i
				}
			}
		}
	}

	// If `verify_quorum == 2` produced a 1:1 split on the only candidate (or on a candidate outperforming any 2/2 winner),
	// do NOT silently bypass quorum — escalate to `contest` so the manager arbitrates!
	escalateSplit := bestSplitIdx != -1 && (winnerIdx == -1 ||
		(results[bestSplitIdx].hasMetric && ((maximize && results[bestSplitIdx].metricVal > results[winnerIdx].metricVal) ||
			(!maximize && results[bestSplitIdx].metricVal < results[winnerIdx].metricVal))))
	if escalateSplit {
		sp := results[bestSplitIdx]
		decID := fmt.Sprintf("dec_contest_%s_%s", p.CaseID, task.TaskID)
		candSHA := computeCandidateOutputSHA256(pactDigest, task.TaskID, sp.workCell, sp.localBlobs, sp.publishes)
		splitGateBytes, _ := json.Marshal(map[string]any{
			"receipt_id":                   sp.receiptID,
			"pact_sha256":                  pactDigest,
			"scope":                        "task",
			"task_id":                      task.TaskID,
			"repo_id":                      sp.workCell.RepoID,
			"base_sha":                     sp.workCell.BaseSHA,
			"head_sha":                     sp.workCell.HeadSHA,
			"untainted_via":                sp.untaintedVia,
			"passed":                       false,
			"fan_out":                      len(producers),
			"reason":                       "verify_quorum_split",
			"contest_decision_id":          decID,
			"candidate_sha256":             candSHA,
			"runner_results":               sp.runnerRes,
			"producer_delegate":            sp.prodDel.Name(),
			"producer_model_family":        sp.prodDel.ModelFamily(),
			"verifier_delegate":            sp.verDel.Name(),
			"verifier_model_family":        sp.verDel.ModelFamily(),
			"second_verifier_delegate":     sp.verDel2.Name(),
			"second_verifier_model_family": sp.verDel2.ModelFamily(),
			"same_model_verified":          sp.sameModel,
			"local_outputs":                sp.localBlobs,
			"local_provenance":             sp.localProv,
			"pending_publishes":            sp.publishes,
		})
		_, _ = s.store.AppendCase(runCtx, p.CaseID, ledger.Event{
			Type: ledger.GateEvaluated, CaseID: p.CaseID, Zone: p.Zone,
			Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: splitGateBytes,
		})
		splitErr := s.escalateVerifySplitContest(runCtx, p, task, decID, candSHA, sp.verDel, sp.verOut, sp.ver1Passed, sp.verDel2, sp.verOut2, sp.ver2Passed)
		for _, cr := range results {
			if cr.hasWorkCell {
				_ = s.cells.Cleanup(runCtx, cr.workCell)
			}
		}
		return waveTaskOutcome{}, splitErr
	}

	// Clean up all losing/failed candidate Work Cells immediately!
	for i, cr := range results {
		if i != winnerIdx && cr.hasWorkCell {
			_ = s.cells.Cleanup(runCtx, cr.workCell)
		}
	}

	if winnerIdx == -1 {
		failGateBytes, _ := json.Marshal(map[string]any{
			"receipt_id": fmt.Sprintf("gate_fanout_fail_%s_%s_%x", p.CaseID, task.TaskID, time.Now().UTC().UnixNano()),
			"scope":      "task",
			"task_id":    task.TaskID,
			"passed":     false,
			"fan_out":    len(producers),
			"reason":     "fan_out_no_verified_winner",
		})
		_, _ = s.store.AppendCase(runCtx, p.CaseID, ledger.Event{
			Type: ledger.GateEvaluated, CaseID: p.CaseID, Zone: p.Zone,
			Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: failGateBytes,
		})
		for _, cr := range results {
			if cr.err != nil {
				if cls := telemetry.ClassifyDelegateError(cr.err.Error()); !cls.RetryableSameDelegate {
					tCopy := task
					tCopy.Delegate = cr.prodDel.Name()
					return waveTaskOutcome{}, s.escalateDelegateFailover(runCtx, p, tCopy, seat.EndpointProfile, seat.Model, cr.prodDel.ModelFamily(), cls, cr.err.Error())
				}
			}
		}
		return waveTaskOutcome{}, fmt.Errorf("%w: task=%s metric=%s contenders=%v", ErrFanOutNoVerifiedWinner, task.TaskID, task.WinnerMetric, contenderSummary)
	}

	win := results[winnerIdx]
	var citations []string
	if win.verOut.Verdict != nil {
		citations = win.verOut.Verdict.Citations
	}
	gateBytes, _ := json.Marshal(map[string]any{
		"receipt_id":            win.receiptID,
		"pact_sha256":           pactDigest,
		"scope":                 "task",
		"task_id":               task.TaskID,
		"repo_id":               win.workCell.RepoID,
		"base_sha":              win.workCell.BaseSHA,
		"head_sha":              win.workCell.HeadSHA,
		"untainted_via":         win.untaintedVia,
		"passed":                true,
		"fan_out":               len(producers),
		"winner_metric":         task.WinnerMetric,
		"winner_metric_value":   win.metricVal,
		"fan_out_contenders":    contenderSummary,
		"runner_results":        win.runnerRes,
		"producer_delegate":     win.prodDel.Name(),
		"producer_model_family": win.prodDel.ModelFamily(),
		"verifier_delegate":     win.verDel.Name(),
		"verifier_model_family": win.verDel.ModelFamily(),
		"same_model_verified":   win.sameModel,
		"citations":             citations,
		"local_outputs":         win.localBlobs,
		"local_provenance":      win.localProv,
		"pending_publishes":     win.publishes,
	})
	if _, err := s.store.AppendCase(runCtx, p.CaseID, ledger.Event{
		Type: ledger.GateEvaluated, CaseID: p.CaseID, Zone: p.Zone,
		Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: gateBytes,
	}); err != nil {
		_ = s.cells.Cleanup(runCtx, win.workCell)
		return waveTaskOutcome{}, err
	}

	verSummary := ""
	if !taskSawExternalInput && win.verOut.Verdict != nil {
		verSummary = strings.TrimSpace(win.verOut.Verdict.Summary)
	}
	out := waveTaskOutcome{
		task:         task,
		verifiedNote: fmt.Sprintf("fan_out_winner=%s %s=%v gates=[%s] verdict=%s", win.prodDel.Name(), resolvedSpec.Key, win.metricVal, strings.Join(win.passedNames, ","), verSummary),
		noteTainted:  taskSawExternalInput,
		firstPass:    true,
		minutesUsed:  sumMinutesUsed,
		localBlobs:   win.localBlobs,
		localProv:    win.localProv,
		untainted:    win.untainted,
		publishes:    win.publishes,
	}
	if task.Mode == pact.ModeCellExecute && win.workCell.RepoBacked {
		wcCopy := win.workCell
		out.workCell = &wcCopy
		out.cleanupCell = &wcCopy
	} else {
		_ = s.cells.Cleanup(runCtx, win.workCell)
	}
	return out, nil
}
