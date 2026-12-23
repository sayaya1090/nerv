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

type latestArtifactKey struct {
	zone zone.Zone
	uri  string
}

func latestArtifactsByZoneURI(visible []port.ArtifactRecord) []port.ArtifactRecord {
	bestIdx := make(map[latestArtifactKey]int, len(visible))
	out := make([]port.ArtifactRecord, 0, len(visible))
	for _, rec := range visible {
		k := latestArtifactKey{
			zone: rec.OriginZone,
			uri:  strings.TrimSpace(rec.ArtifactURI),
		}
		if idx, ok := bestIdx[k]; ok {
			if rec.Version > out[idx].Version {
				out[idx] = rec
			}
			continue
		}
		bestIdx[k] = len(out)
		out = append(out, rec)
	}
	return out
}

func staleIssueArtifactURI(iss delivery.Issue) string {
	if iss.Kind != "stale_artifact" {
		return ""
	}
	const prefix = "상위 정본 변경에 따른 산출물 재검증:"
	raw := strings.TrimSpace(iss.Title)
	rest, ok := strings.CutPrefix(raw, prefix)
	if !ok {
		return ""
	}
	ref := strings.TrimSpace(rest)
	if idx := strings.LastIndex(ref, "@v"); idx > 0 {
		return strings.TrimSpace(ref[:idx])
	}
	return ref
}

func isOpenStaleIssueStatus(st delivery.IssueStatus) bool {
	return st == delivery.IssueOpen || st == delivery.IssueTriaged || st == delivery.IssueInCase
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
	latestVisible := latestArtifactsByZoneURI(visible)
	prefix := published.ArtifactURI + "@v"
	updatedRef := fmt.Sprintf("%s@v%d", published.ArtifactURI, published.Version)
	markedAny := false

	for _, cand := range latestVisible {
		if cand.WorkspaceID != published.WorkspaceID {
			continue
		}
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
// re-verification `Issue`, never crossing `secure -> open` and never auto-spawning hardcoded Cases.
func (s *Service) TriageStaleArtifacts(ctx context.Context, _ bool) ([]delivery.Issue, error) {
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

	latestVisible := latestArtifactsByZoneURI(visible)
	activeStaleByArtifact := make(map[latestArtifactKey]bool)
	for _, iss := range existingIssues {
		if !isOpenStaleIssueStatus(iss.Status) {
			continue
		}
		if uri := staleIssueArtifactURI(iss); uri != "" {
			activeStaleByArtifact[latestArtifactKey{zone: iss.Zone, uri: uri}] = true
		}
	}

	var opened []delivery.Issue
	for _, rec := range latestVisible {
		if !rec.Stale {
			continue
		}
		if s.checkZoneAllowedByTier(rec.OriginZone) != nil {
			continue
		}
		artKey := latestArtifactKey{zone: rec.OriginZone, uri: strings.TrimSpace(rec.ArtifactURI)}
		if activeStaleByArtifact[artKey] {
			continue
		}
		verURI := fmt.Sprintf("%s@v%d", rec.ArtifactURI, rec.Version)
		digest := strings.ToUpper(sha256Hex([]byte("stale:" + string(rec.OriginZone) + ":" + verURI))[:8])
		issID := "ISS-STALE-" + digest
		if _, exists := existingIssues[issID]; exists {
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

		wsID := strings.TrimSpace(rec.WorkspaceID)
		if wsID == "" {
			if srcCaseID := strings.TrimSpace(rec.SourceCaseID); srcCaseID != "" {
				if srcCase, lErr := s.LoadCase(ctx, srcCaseID); lErr == nil && srcCase != nil {
					wsID = strings.TrimSpace(srcCase.WorkspaceID)
				}
			}
		}
		ownerSeat := strings.TrimSpace(rec.ProducerSeat)

		newIss := delivery.Issue{
			IssueID:     issID,
			Title:       fmt.Sprintf("상위 정본 변경에 따른 산출물 재검증: %s", verURI),
			Kind:        "stale_artifact",
			Severity:    delivery.SeverityMedium,
			Status:      delivery.IssueOpen,
			Zone:        rec.OriginZone,
			WorkspaceID: wsID,
			OwnerSeat:   ownerSeat,
			FeedbackIDs: []string{fbID},
		}
		if err := s.OpenIssue(ctx, newIss); err != nil {
			return opened, err
		}
		existingIssues[issID] = newIss
		activeStaleByArtifact[artKey] = true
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

type fanOutCandidateParams struct {
	runCtx            context.Context
	isInterrupted     func(stepCtx, parentRunCtx context.Context) bool
	p                 pact.Pact
	task              pact.Task
	seat              archetype.Seat
	repoID            string
	slot              int
	totalProducers    int
	prodDel           port.DelegateAdapter
	defaultVer        port.DelegateAdapter
	opts              ExecuteOptions
	verdictSchemaPath string
	extractSchemaPath string
	recallPrompt      string
	taintedMap        map[string]bool
	stateMu           *sync.Mutex
	localScratchBlobs map[string][]byte
	localProvenance   map[string][]string
	untaintedOutputs  map[string]string
}

func (s *Service) runFanOutCandidate(cp fanOutCandidateParams) fanCandidateResult {
	cr := fanCandidateResult{
		idx:        cp.slot,
		prodDel:    cp.prodDel,
		localBlobs: make(map[string][]byte),
		localProv:  make(map[string][]string),
		untainted:  make(map[string]string),
	}

	// Pick a cross-model verifier for this candidate producer.
	verDel := cp.defaultVer
	sameModel := cp.prodDel.ModelFamily() == verDel.ModelFamily()
	if sameModel && !cp.opts.AllowSameModelVerify {
		if alt, found := s.pickCrossModelVerifier(cp.runCtx, cp.task.Zone, cp.prodDel.ModelFamily()); found {
			verDel = alt
			sameModel = false
		} else {
			cr.err = fmt.Errorf("%w: fan_out candidate=%s(%s)", ErrSameModelForbidden, cp.prodDel.Name(), cp.prodDel.ModelFamily())
			return cr
		}
	}
	cr.verDel = verDel
	cr.sameModel = sameModel

	fanTaskID := fmt.Sprintf("%s-fan%d", cp.task.TaskID, cp.slot+1)
	wc, cErr := s.createTaskWorkCell(cp.runCtx, cp.repoID, cp.p.CaseID, fanTaskID, cp.task.Zone, cp.opts.TargetBranch)
	if cErr != nil {
		cr.err = cErr
		return cr
	}
	cr.workCell = wc
	cr.hasWorkCell = true

	stagedRes, stageErr := s.stageTaskCellInputs(
		cp.runCtx, wc.Path, cp.task, cp.taintedMap, cp.stateMu,
		cp.localScratchBlobs, cp.localProvenance, cp.untaintedOutputs, false,
	)
	if stageErr != nil {
		cr.err = stageErr
		return cr
	}
	staged := stagedRes.summary
	combinedLineage := stagedRes.combinedLineage

	protectedBefore := snapshotProtectedCellPaths(wc.Path)
	if !cp.task.AllowProtectedPaths && hasProtectedSnapshotError(protectedBefore) {
		cr.tampered = []string{"__snapshot_error__"}
		cr.err = fmt.Errorf("%w: failed to snapshot protected cell paths before fan_out task %s", ErrProtectedPathTampered, cp.task.TaskID)
		return cr
	}
	seatEP, epErr := s.resolveSeatEndpoint(cp.task.Zone, cp.seat.EndpointProfile)
	if epErr != nil {
		cr.err = epErr
		return cr
	}

	modeLabel := "execute"
	if cp.task.Mode == pact.ModeConsultExtractOnly {
		modeLabel = "consult_extract"
	}
	reqSummary := strings.TrimSpace(cp.task.Handoff.AnswerAs)
	if reqSummary == "" {
		reqSummary = cp.task.TaskID
	}
	reqSummary = fmt.Sprintf("[후보 %d/%d %s] %s", cp.slot+1, cp.totalProducers, cp.prodDel.Name(), reqSummary)

	var runID string
	var runOut port.RunOutput
	ownedRunIDs := make(map[string]struct{})
	defer s.releaseSteeringLoopRuns(ownedRunIDs)
	for candTurn := 0; ; candTurn++ {
		runID = fmt.Sprintf("%s-%s-fan%d", cp.p.CaseID, cp.task.TaskID, cp.slot+1)
		if candTurn > 0 {
			runID = fmt.Sprintf("%s-%s-fan%d-n%d", cp.p.CaseID, cp.task.TaskID, cp.slot+1, candTurn)
		}
		ownedRunIDs[runID] = struct{}{}
		s.registerSteeringLoopRun(runID)
		claimedSteer, _ := s.claimPendingCaseSteering(cp.p.CaseID, cp.seat.Zone, cp.seat.SeatID, cp.task.SessionID, runID, ownedRunIDs)
		turnRecall := cp.recallPrompt
		if claimedSteer != "" {
			if turnRecall != "" {
				turnRecall = claimedSteer + "\n\n" + turnRecall
			} else {
				turnRecall = claimedSteer
			}
		}
		reqPromptText := fmt.Sprintf("Task: %s [fan_out %d/%d, delegate=%s, metric=%s]\nAnswerAs: %s\nSoThat: %s",
			cp.task.TaskID, cp.slot+1, cp.totalProducers, cp.prodDel.Name(), cp.task.WinnerMetric, cp.task.Handoff.AnswerAs, cp.task.Handoff.SoThat)
		if strings.TrimSpace(turnRecall) != "" {
			reqPromptText += "\n" + strings.TrimSpace(turnRecall)
		}
		consultPrompt := ""
		if cp.task.Mode == pact.ModeConsultExtractOnly {
			consultPrompt = fmt.Sprintf("Task %s (%s) [fan_out candidate %d/%d]\nInputs: %s\nAnswerAs: %s\nWinnerMetric: %s\nNonGoals: %s",
				cp.task.TaskID, cp.task.Seat, cp.slot+1, cp.totalProducers, strings.Join(staged, ", "),
				cp.task.Handoff.AnswerAs, cp.task.WinnerMetric, strings.Join(cp.task.NonGoals, "; "))
			if turnRecall != "" {
				consultPrompt += "\n\n" + turnRecall
			}
		}

		turnRes := s.runPactProducerTurn(pactProducerTurnParams{
			runCtx:            cp.runCtx,
			isInterrupted:     cp.isInterrupted,
			p:                 cp.p,
			task:              cp.task,
			seat:              cp.seat,
			sessionID:         cp.task.SessionID,
			prodDel:           cp.prodDel,
			delegateName:      cp.prodDel.Name(),
			workCellPath:      wc.Path,
			runID:             runID,
			modeLabel:         modeLabel,
			reqSummary:        reqSummary,
			reqPromptText:     reqPromptText,
			consultPrompt:     consultPrompt,
			recallPrompt:      turnRecall,
			extractSchemaPath: cp.extractSchemaPath,
			seatEP:            seatEP,
			includeOnQuestion: false,
		})
		if turnRes.setupErr != nil {
			cr.err = turnRes.setupErr
			return cr
		}
		accumulateRunOutput(&runOut, turnRes.turnOut)
		cr.runOut = runOut
		if turnRes.interrupted {
			cr.err = ErrManagerInterrupted
			return cr
		}
		if turnRes.runErr != nil {
			cr.err = turnRes.runErr
			return cr
		}
		if !runOut.NeedsUserInput && candTurn < maxFollowUpNudgeTurns && s.hasPendingCaseSteering(cp.p.CaseID, cp.seat.Zone, cp.seat.SeatID, cp.task.SessionID, ownedRunIDs) {
			continue
		}
		break
	}
	s.releaseSteeringLoopRuns(ownedRunIDs)

	if !cp.task.AllowProtectedPaths {
		if tampered := diffProtectedCellPaths(wc.Path, protectedBefore); len(tampered) > 0 {
			cr.tampered = tampered
			cr.err = fmt.Errorf("%w: %s", ErrProtectedPathTampered, strings.Join(tampered, ", "))
			return cr
		}
	}

	// Read local outputs BEFORE CommitWorkCell removes `scratch/`.
	receiptID := fmt.Sprintf("gate_%s_%s_fan%d_%x", cp.p.CaseID, cp.task.TaskID, cp.slot+1, time.Now().UTC().UnixNano())
	cr.receiptID = receiptID
	if cp.task.Mode == pact.ModeConsultExtractOnly && hasStrictExtractRunner(cp.task) {
		cr.untaintedVia = zone.UntaintStrictExtractPrefix + receiptID
	}
	for _, locOut := range cp.task.LocalOutputs {
		if b, rdErr := os.ReadFile(filepath.Join(wc.Path, filepath.FromSlash(locOut))); rdErr == nil {
			cr.localBlobs[locOut] = b
		}
		if cr.untaintedVia != "" {
			cr.untainted[locOut] = cr.untaintedVia
		}
		cr.localProv[locOut] = combinedLineage
	}

	if cp.task.Mode == pact.ModeCellExecute && wc.RepoBacked {
		_ = os.RemoveAll(filepath.Join(wc.Path, "scratch"))
		wc, _, cErr = s.cells.CommitWorkCell(cp.runCtx, wc, fmt.Sprintf("nerv(%s): %s [fan%d:%s]", cp.p.CaseID, cp.task.TaskID, cp.slot+1, cp.prodDel.Name()))
		if cErr != nil {
			cr.err = cErr
			return cr
		}
		cr.workCell = wc
	}

	vcCell, vErr := s.cells.CreateVerifyCell(cp.runCtx, wc)
	if vErr != nil {
		cr.err = vErr
		return cr
	}
	runnerRes, rcErr := s.runners.RunTaskChecks(cp.runCtx, vcCell.Path, cp.task)
	if cp.isInterrupted(nil, cp.runCtx) {
		_ = s.cells.Cleanup(context.Background(), vcCell)
		cr.err = ErrManagerInterrupted
		return cr
	}
	cr.runnerRes = runnerRes
	allPassed, passedNames := evaluateTaskRunnerResults(runnerRes, len(cp.task.VerifyCmds), rcErr)
	cr.passedNames = passedNames

	if allPassed {
		verEP := s.defaultZoneEndpoint(cp.task.Zone)
		verOut, verInterrupted, vfErr := s.runPactVerifierTurn(
			cp.runCtx, cp.isInterrupted, cp.p, cp.task, cp.seat.SeatID, verDel,
			runID+"-verify", fmt.Sprintf("검증 관문 심사 (%s fan%d)", cp.task.TaskID, cp.slot+1),
			fmt.Sprintf("Verify task %s fan_out candidate %d", cp.task.TaskID, cp.slot+1),
			vcCell.Path, cp.verdictSchemaPath, verEP,
		)
		if verInterrupted {
			_ = s.cells.Cleanup(context.Background(), vcCell)
			cr.err = ErrManagerInterrupted
			return cr
		}
		cr.verOut = verOut
		valid1 := vfErr == nil && verOut.Verdict != nil
		pass1 := valid1 && verOut.Verdict.Passed
		cr.ver1Passed = pass1
		if cp.task.VerifyQuorum == 2 {
			verDel2, v2SelErr := s.selectSecondVerifier(cp.prodDel, verDel)
			if v2SelErr != nil {
				cr.err = v2SelErr
			} else {
				cr.verDel2 = verDel2
				vcCell2, vc2Err := s.cells.CreateVerifyCell(cp.runCtx, wc)
				if vc2Err != nil {
					cr.err = vc2Err
				} else {
					verOut2, ver2Interrupted, vfErr2 := s.runPactVerifierTurn(
						cp.runCtx, cp.isInterrupted, cp.p, cp.task, cp.seat.SeatID, verDel2,
						runID+"-verify2", fmt.Sprintf("검증 관문 2차 심사 (%s fan%d)", cp.task.TaskID, cp.slot+1),
						fmt.Sprintf("Independent quorum verify #2 for task %s fan_out candidate %d", cp.task.TaskID, cp.slot+1),
						vcCell2.Path, cp.verdictSchemaPath, verEP,
					)
					_ = s.cells.Cleanup(context.Background(), vcCell2)
					if ver2Interrupted {
						_ = s.cells.Cleanup(context.Background(), vcCell)
						cr.err = ErrManagerInterrupted
						return cr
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
		cr.publishes = collectTaskPublishArtifacts(
			wc.Path, cp.p, cp.task, cp.seat, cr.receiptID, cr.untaintedVia,
			combinedLineage, cr.passedNames, cp.prodDel, verDel, sameModel,
		)
	}
	return cr
}

func resolveFanOutMetrics(metricSpec pact.WinnerMetricSpec, task pact.Task, results []fanCandidateResult) pact.WinnerMetricSpec {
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
	return resolvedSpec
}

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
			results[slot] = s.runFanOutCandidate(fanOutCandidateParams{
				runCtx:            runCtx,
				isInterrupted:     isInterrupted,
				p:                 p,
				task:              task,
				seat:              seat,
				repoID:            repoID,
				slot:              slot,
				totalProducers:    len(producers),
				prodDel:           prodDel,
				defaultVer:        defaultVer,
				opts:              opts,
				verdictSchemaPath: verdictSchemaPath,
				extractSchemaPath: extractSchemaPath,
				recallPrompt:      recallPrompt,
				taintedMap:        taintedMap,
				stateMu:           stateMu,
				localScratchBlobs: localScratchBlobs,
				localProvenance:   localProvenance,
				untaintedOutputs:  untaintedOutputs,
			})
		}(idx, candProd)
	}
	wg.Wait()

	cleanupAll := func(ctx context.Context) {
		for _, cr := range results {
			if cr.hasWorkCell {
				_ = s.cells.Cleanup(ctx, cr.workCell)
			}
		}
	}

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
		cleanupAll(context.Background())
		return waveTaskOutcome{}, ErrManagerInterrupted
	}
	if runCtx.Err() != nil {
		cleanupAll(context.Background())
		return waveTaskOutcome{}, runCtx.Err()
	}

	// Resolve ONE authoritative metric source across ALL candidates.
	resolvedSpec := resolveFanOutMetrics(metricSpec, task, results)

	// Security invariant: if ANY fan_out candidate tampered with protected paths, clean up all cells and abort immediately.
	for _, cr := range results {
		if len(cr.tampered) > 0 || errors.Is(cr.err, ErrProtectedPathTampered) {
			cleanupAll(runCtx)
			s.appendProtectedPathTamperGateEvent(runCtx, p, task.TaskID, cr.prodDel.Name(), cr.tampered)
			return waveTaskOutcome{}, fmt.Errorf("%w: task %s candidate %s modified %s",
				ErrProtectedPathTampered, task.TaskID, cr.prodDel.Name(), strings.Join(cr.tampered, ", "))
		}
	}

	// Record `cell.completed` for every executed candidate and pick the quantitative winner.
	winnerIdx := -1
	bestSplitIdx := -1
	var sumMinutesUsed int
	var contenderSummary []map[string]any

	for i, cr := range results {
		if cr.runOut.DurationMS > 0 {
			sumMinutesUsed += int((cr.runOut.DurationMS + 59999) / 60000)
		}
		if cr.hasWorkCell && cr.runOut.TokensUsed >= 0 && (cr.err == nil || cr.quorumSplit) {
			cellBytes := buildCellCompletedPayload(task, cr.prodDel, cr.runOut, cr.untaintedVia, i+1)
			_, _ = s.store.AppendCase(runCtx, p.CaseID, ledger.Event{
				Type: ledger.CellCompleted, CaseID: p.CaseID, Zone: p.Zone,
				Actor: ledger.Actor{Kind: "seat", ID: task.Seat}, Data: cellBytes,
			})
		}
		entry := map[string]any{
			"delegate":     cr.prodDel.Name(),
			"verified":     cr.verified,
			"quorum_split": cr.quorumSplit,
			"has_metric":   cr.hasMetric,
			"metric":       cr.metricVal,
		}
		if cr.err != nil {
			entry["error"] = cr.err.Error()
		}
		contenderSummary = append(contenderSummary, entry)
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
	// escalate to `contest` so the manager arbitrates.
	escalateSplit := bestSplitIdx != -1 && (winnerIdx == -1 ||
		(results[bestSplitIdx].hasMetric && ((maximize && results[bestSplitIdx].metricVal > results[winnerIdx].metricVal) ||
			(!maximize && results[bestSplitIdx].metricVal < results[winnerIdx].metricVal))))
	if escalateSplit {
		sp := results[bestSplitIdx]
		decID := fmt.Sprintf("dec_contest_%s_%s", p.CaseID, task.TaskID)
		candSHA := computeCandidateOutputSHA256(pactDigest, task.TaskID, sp.workCell, sp.localBlobs, sp.publishes)
		splitGateBytes := buildQuorumSplitGatePayload(
			sp.receiptID, pactDigest, task.TaskID, sp.workCell, sp.untaintedVia, decID, candSHA,
			sp.runnerRes, sp.prodDel, sp.verDel, sp.verDel2, sp.sameModel,
			sp.localBlobs, sp.localProv, sp.publishes, len(producers),
		)
		_, _ = s.store.AppendCase(runCtx, p.CaseID, ledger.Event{
			Type: ledger.GateEvaluated, CaseID: p.CaseID, Zone: p.Zone,
			Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: splitGateBytes,
		})
		splitErr := s.escalateVerifySplitContest(runCtx, p, task, decID, candSHA, sp.verDel, sp.verOut, sp.ver1Passed, sp.verDel2, sp.verOut2, sp.ver2Passed)
		cleanupAll(runCtx)
		return waveTaskOutcome{}, splitErr
	}

	// Clean up all losing/failed candidate Work Cells immediately.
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
