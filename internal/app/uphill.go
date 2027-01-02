package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/sayaya1090/nerv/internal/core/work"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/dossier"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

var ErrNotInUphillState = errors.New("case must be in an uphill state (investigating, at_risk, or coordinating)")

// InvestigateRequest drives a read-only Uphill investigation turn.
type InvestigateRequest struct {
	attempt     work.Attempt
	autonomous  bool
	CaseID      string
	SeatID      string
	SessionID   string
	Question    string
	HubInputs   []string
	BaseRef     string
	EvidenceRef string // when non-empty, marks reproduction evidence secured on the Case
	CostUSD     float64
}

// InvestigateResult reports the outcome, recalled memory tokens, and resulting HillState of an Uphill turn.
type InvestigateResult struct {
	cell               port.Cell
	liveChat           bool
	NeedsUserInput     bool               `json:"needs_user_input,omitempty"`
	AwaitingRemotePeer bool               `json:"awaiting_remote_peer,omitempty"`
	CaseID             string             `json:"case_id"`
	SeatID             string             `json:"seat_id"`
	SessionID          string             `json:"session_id,omitempty"`
	RunID              string             `json:"run_id,omitempty"`
	QuestionText       string             `json:"question_text,omitempty"`
	Findings           string             `json:"findings"`
	RecalledTokens     int                `json:"recalled_tokens"`
	CitedPrinciples    []string           `json:"cited_principles,omitempty"`
	ResultingHillState caseflow.HillState `json:"resulting_hill_state"`
}

// InvestigateCase executes a read-only Uphill investigation turn:
//  1. Injects the Seat's RoleDossier memory in strict priority order (<= 4,096 tokens).
//  2. Runs Delegate.Consult inside a disposable read-only Work Cell (zero repository mutation).
//  3. Records reproduction evidence when EvidenceRef is supplied and updates Case spend
//     (auto-transitioning to AtRisk at 50% without evidence, or BlockedOnDecision at 100%).
func (s *Service) InvestigateCase(ctx context.Context, req InvestigateRequest) (InvestigateResult, error) {
	if _, err := normalizeOptionalSessionID(req.SessionID); err != nil {
		return InvestigateResult{}, err
	}
	c, err := s.LoadCase(ctx, req.CaseID)
	if err != nil {
		return InvestigateResult{}, err
	}
	if err := authorizeWork(ctx, c.WorkspaceID, c.ID); err != nil {
		return InvestigateResult{}, err
	}
	if s.DependencyRemaining(ctx, c) > 0 {
		return InvestigateResult{}, ErrDependenciesPending
	}
	if err := s.checkZoneAllowedByTier(c.Zone); err != nil {
		return InvestigateResult{}, err
	}
	seats, err := s.ListSeats(ctx, zone.Secure)
	if err != nil {
		return InvestigateResult{}, err
	}
	seat, ok := seats[req.SeatID]
	if !ok {
		return InvestigateResult{}, fmt.Errorf("seat %q is not provisioned", req.SeatID)
	}
	if err := s.prepareWorkSeat(c.WorkspaceID, c.Zone, seat); err != nil {
		return InvestigateResult{}, err
	}
	sessID, err := s.caseRunSession(ctx, req.SessionID, c, seat)
	if err != nil {
		return InvestigateResult{}, err
	}
	if c.State != caseflow.Investigating && c.State != caseflow.AtRisk && c.State != caseflow.Coordinating {
		return InvestigateResult{}, fmt.Errorf("%w: current state is %s", ErrNotInUphillState, c.State)
	}
	if hasUnresolvedBlockingDecision(c) {
		return InvestigateResult{}, fmt.Errorf("%w: case %s has an unresolved blocking decision awaiting approval", ErrNotInUphillState, c.ID)
	}
	if (s.cells == nil && seat.Folder == "") || len(s.delegates) == 0 {
		return InvestigateResult{}, ErrEngineNotConfigured
	}
	del, ok := s.delegates[seat.Delegate]
	if !ok {
		return InvestigateResult{}, fmt.Errorf("delegate %q is not registered", seat.Delegate)
	}

	var workCell port.Cell
	var release func()
	if p := s.workspaceProvider(seat); (p != nil || seat.Folder != "") && len(req.HubInputs) == 0 && req.BaseRef == "" {
		workCell, release, err = s.acquireSeatCell(ctx, p, seat, "", false)
		// Wait gracefully when another turn (e.g. Agent Dock chat on a single-seat workspace
		// or shared folder lock) is currently holding the seat workspace, rather than failing
		// immediately with ErrSeatWorkspaceBusy.
		for delay := 100 * time.Millisecond; errors.Is(err, port.ErrSeatWorkspaceBusy); delay = min(delay*2, time.Second) {
			select {
			case <-ctx.Done():
				return InvestigateResult{}, ctx.Err()
			case <-time.After(delay):
				workCell, release, err = s.acquireSeatCell(ctx, p, seat, "", false)
			}
		}
	} else {
		workCell, err = s.createWorkCellForSeat(ctx, seat, req.CaseID, "uphill", seat.Zone, req.BaseRef)
		release = func() { _ = s.cells.Cleanup(ctx, workCell) }
	}
	if err != nil {
		return InvestigateResult{}, err
	}
	defer release()

	if s.artifacts != nil {
		for _, inURI := range req.HubInputs {
			content, rec, rErr := s.artifacts.ReadContent(ctx, seat.Zone, inURI)
			if rErr != nil {
				return InvestigateResult{}, rErr
			}
			inFull := filepath.Join(workCell.Path, "scratch", "hub_inputs", sanitizeArtifactFilename(inURI))
			if err := os.MkdirAll(filepath.Dir(inFull), 0o700); err != nil {
				return InvestigateResult{}, err
			}
			if len(content) == 0 {
				content, _ = json.Marshal(rec)
			}
			if err := os.WriteFile(inFull, content, 0o600); err != nil {
				return InvestigateResult{}, err
			}
		}
	}

	prompt := strings.TrimSpace(req.Question)
	// The recovery prompt already contains the current unfinished scope.
	attempt, _ := ctx.Value(verificationAttemptKey{}).(*verificationAttempt)
	if det := strings.TrimSpace(c.Details); (attempt == nil || attempt.Retry == 0) && det != "" && !strings.Contains(prompt, det) {
		prompt += "\n\n케이스 상세 설명 및 요구사항:\n" + det
	}
	if err := s.adoptLegacySessionHome(seat, sessID); err != nil {
		return InvestigateResult{}, err
	}
	instForTurn, markInstDelivered := s.scopedInstructions(seat, sessID, c.WorkspaceID, false)
	if instForTurn != "" {
		prompt = instForTurn + "\n\n" + prompt
	}
	onboardingForTurn, markOnboardingDelivered := s.nervOnboardingForTurn(seat, sessID, false)
	if onboardingForTurn != "" {
		prompt = onboardingForTurn + "\n\n" + prompt
	}
	if sessCtx := s.BuildSeatSessionContext(seat.Zone, seat.SeatID, sessID); sessCtx != "" {
		prompt += "\n\n" + sessCtx
	}
	seatEP, err := s.resolveSeatEndpoint(seat.Zone, seat.EndpointProfile)
	if err != nil {
		return InvestigateResult{}, err
	}
	_, syncBack := s.StageExistingHarnessSession(ctx, seat, sessID, workCell.Path)
	owned := make(map[string]struct{})
	defer s.releaseSteeringLoopRuns(owned)
	var out port.RunOutput
	var liveChat bool
	var runID string
	var elapsedMS int64
	for turn := 0; ; turn++ {
		nextID := fmt.Sprintf("%s-uphill-%s-%x", c.ID, seat.SeatID, time.Now().UTC().UnixNano())
		owned[nextID] = struct{}{}
		s.registerSteeringLoopRun(nextID)
		steering, _ := s.claimPendingCaseSteering(c.ID, seat.Zone, seat.SeatID, sessID, nextID, owned)
		message := steering
		if turn == 0 {
			message = prompt
			if steering != "" {
				message += "\n\n" + steering
			}
		} else if steering == "" {
			break
		}
		permHeader := s.formatCaseTurnPermissionHeader(ctx, c, "plan", false)
		message = permHeader + "\n\n" + message
		if turn > 0 {
			req.attempt = work.Resume
		}
		runID = nextID
		if attempt != nil {
			current, events, err := s.LoadCaseWithEvents(ctx, c.ID)
			if err != nil {
				return InvestigateResult{}, err
			}
			if attempt.Retry > 0 || attempt.Triage {
				allowed, err := s.verificationResumeSeat(ctx, current, events, *attempt)
				if err != nil {
					return InvestigateResult{}, err
				}
				if allowed.SeatID != seat.SeatID || allowed.Delegate != seat.Delegate || allowed.Zone != seat.Zone || allowed.EndpointProfile != seat.EndpointProfile || current.AssignedSession != sessID {
					return InvestigateResult{}, ErrInvalidReleaseState
				}
			}
			if !attempt.Triage {
				attempt.RunID = runID
				if err := s.recordVerificationAttempt(ctx, c, events, *attempt); err != nil {
					return InvestigateResult{}, err
				}
			}
		}
		out, err = s.runInvestigationTurn(ctx, req, c, seat, sessID, runID, workCell, seatEP, del, message)
		if err != nil {
			return InvestigateResult{}, err
		}
		liveChat = s.consumeRunInFlightChat(runID) || strings.Contains(steering, inFlightLiveChatPrefix)
		elapsedMS += out.DurationMS
		if syncBack != nil {
			syncBack()
		}
		markOnboardingDelivered()
		markInstDelivered()
		more := turn < maxFollowUpNudgeTurns && !out.NeedsUserInput && s.hasPendingCaseSteering(c.ID, seat.Zone, seat.SeatID, sessID, owned)
		if req.autonomous || more {
			fresh, events, err := s.LoadCaseWithEvents(ctx, c.ID)
			if err != nil {
				return InvestigateResult{}, err
			}
			if d, ok := ctx.Value(dispatchKey{}).(CaseDispatch); ok && d.ResumeSeq != 0 && (fresh.WorkspaceID != c.WorkspaceID || fresh.AssignedSeat != c.AssignedSeat || fresh.AssignedSession != c.AssignedSession || fresh.State != c.State && (fresh.State == caseflow.Verified || fresh.State == caseflow.Closed || fresh.Interrupted)) {
				return InvestigateResult{}, errResumeChanged
			}
			if fresh.Aborted || hasUnresolvedBlockingDecision(fresh) || operatorHold(fresh, events) != "" || (fresh.VerificationTarget != nil && (fresh.State == caseflow.Verified || fresh.State == caseflow.Closed)) {
				return InvestigateResult{CaseID: c.ID, SeatID: seat.SeatID, SessionID: sessID, RunID: runID, Findings: out.Text, ResultingHillState: fresh.State}, nil
			}
		}
		if !more || out.AwaitingRemotePeer || (c.Appetite.MaxMinutes > 0 && c.Appetite.SpentMinutes+int((elapsedMS+59999)/60000) >= c.Appetite.MaxMinutes) {
			break
		}
	}
	if out.AwaitingRemotePeer {
		return InvestigateResult{
			CaseID:             c.ID,
			SeatID:             seat.SeatID,
			SessionID:          sessID,
			RunID:              runID,
			Findings:           out.Text,
			ResultingHillState: c.State,
			AwaitingRemotePeer: true,
		}, nil
	}
	prevState := c.State
	if strings.TrimSpace(req.EvidenceRef) != "" {
		evBytes, _ := json.Marshal(map[string]any{"kind": "reproduction", "artifact_ref": req.EvidenceRef})
		if _, err := s.store.AppendCase(ctx, c.ID, ledger.Event{
			Type: ledger.EvidenceRecorded, CaseID: c.ID, Zone: c.Zone,
			Actor: ledger.Actor{Kind: "seat", ID: seat.SeatID}, Data: evBytes,
		}); err != nil {
			return InvestigateResult{}, err
		}
		c.RecordEvidence()
	}

	spentMin := int((elapsedMS + 59999) / 60000)
	if spentMin < 1 {
		spentMin = 1
	}
	nextState := c.RecordSpend(spentMin, req.CostUSD)
	if nextState != prevState && nextState == caseflow.BlockedOnDecision {
		dec := caseflow.DecisionItem{
			DecisionID:       fmt.Sprintf("dec_budget_%s", c.ID),
			Zone:             c.Zone,
			CaseID:           c.ID,
			Kind:             caseflow.KindBudgetTripped,
			BlockingCase:     true,
			Headline:         fmt.Sprintf("케이스 %s 오르막 조사 예산(Appetite) 100%% 소진", c.ID),
			BlockingImpact:   "서킷 브레이커 발동 — 관리자 연장 또는 중단 결정 대기",
			TriedAndEvidence: []string{fmt.Sprintf("누적 소요 %d/%d분", c.Appetite.SpentMinutes, c.Appetite.MaxMinutes)},
			Options:          budgetExtensionDecisionOptions(),
			ApproveOptions:   budgetExtensionApproveOptions(),
			SystemActions:    []string{"defer", "abort_case"},
			Recommendation:   "extend_60m",
		}
		decBytes, _ := json.Marshal(dec)
		_, _ = s.store.AppendCase(ctx, c.ID, ledger.Event{
			Type: ledger.DecisionRequested, CaseID: c.ID, Zone: c.Zone,
			Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: decBytes,
		})
	}
	hmPayload := hillMovedPayload{
		From: prevState, To: nextState, ResumeTarget: c.ResumeTarget,
		SpentMinutes: spentMin, SpentCostUSD: req.CostUSD,
		Reason: "uphill investigation spend update",
	}
	if c.Zone == seat.Zone && (req.autonomous || c.AssignedSeat == "" || c.AssignedSeat == seat.SeatID || strings.TrimSpace(req.SessionID) != "") {
		keepSeat, keepSess := s.preserveReassignedOwner(ctx, c.ID, seat.SeatID, sessID)
		hmPayload.AssignedSeat = keepSeat
		hmPayload.AssignedSession = keepSess
	}
	mvBytes, _ := json.Marshal(hmPayload)
	if _, err := s.store.AppendCase(ctx, c.ID, ledger.Event{
		Type: ledger.HillMoved, CaseID: c.ID, Zone: c.Zone,
		Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: mvBytes,
	}); err != nil {
		return InvestigateResult{}, err
	}

	return InvestigateResult{cell: workCell, liveChat: liveChat, RunID: runID, QuestionText: out.QuestionText,
		CaseID:    c.ID,
		SeatID:    seat.SeatID,
		SessionID: sessID,
		Findings:  out.Text, NeedsUserInput: out.NeedsUserInput,
		ResultingHillState: nextState,
	}, nil
}

func (s *Service) runInvestigationTurn(ctx context.Context, req InvestigateRequest, c *caseflow.Case, seat archetype.Seat, sessID, runID string, workCell port.Cell, seatEP *zone.EndpointProfile, del port.DelegateAdapter, prompt string) (port.RunOutput, error) {
	invCtx, finishRun := s.registerWorkTurn(ctx, seat, sessID, ActiveRunInfo{
		Trigger: "investigate", Attempt: req.attempt,
		RunID:          runID,
		CaseID:         c.ID,
		TaskID:         "uphill_consult",
		Mode:           "investigate",
		RequestSummary: req.Question,
		RequestPrompt:  prompt,
	})
	var handleQuestion port.NativeQuestionHandler
	if req.autonomous {
		handleQuestion = s.nativeCaseQuestion(c, seat.SeatID, sessID, "uphill_consult", runID)
	}
	var todoMu sync.Mutex
	var todoLines todoLineBuffer
	secrets := s.collectRuntimeSecretLiterals()
	onOutput := func(chunk string) {
		s.UpdateActiveRunOutput(runID, chunk)
		todoMu.Lock()
		defer todoMu.Unlock()
		for _, record := range todoLines.feed(chunk) {
			update, snapshot := extractTodoUpdate(zone.RedactSecrets(record, secrets...))
			if snapshot || len(update) > 0 {
				_, _ = s.editCaseSteps(c.ID, c.Zone, func(current []CaseStep) []CaseStep {
					if s.runHasExplicitTodos(runID) {
						return current
					}
					return mergeTodoUpdate(current, update, snapshot)
				})
			}
		}
	}
	consult := func(callCtx context.Context, message string) (port.RunOutput, error) {
		// A reservation or a standalone investigation is not an agent verification start.
		if a, _ := ctx.Value(verificationAttemptKey{}).(*verificationAttempt); a != nil && a.Triage && a.RunID != runID {
			events, err := s.store.ReadCase(ctx, c.ID, 0)
			if err != nil {
				return port.RunOutput{}, err
			}
			last, err := latestVerificationAttempt(events)
			if err != nil {
				return port.RunOutput{}, err
			}
			if last != *a {
				return port.RunOutput{}, ErrInvalidReleaseState
			}
			started := *a
			started.RunID = runID
			if err = s.recordVerificationAttempt(ctx, c, events, started); err != nil {
				return port.RunOutput{}, err
			}
			*a = started
			s.notifyRuntimeChange(c.Zone)
		}
		if d, ok := ctx.Value(dispatchKey{}).(CaseDispatch); ok {
			if err := s.startConsultDispatch(callCtx, c, d, runID); err != nil {
				return port.RunOutput{}, err
			}
		}
		return del.Consult(callCtx, port.ConsultRequest{StartDir: seat.StartDir, OnQuestion: handleQuestion,
			RunID:     runID,
			SeatID:    seat.SeatID,
			SessionID: sessID,
			Workdir:   workCell.Path,
			Zone:      seat.Zone,
			Prompt:    message,
			Endpoint:  seatEP,
			Model:     seat.Model,
			OnOutput:  onOutput,
		})
	}
	var out port.RunOutput
	var err error
	if req.autonomous {
		out, err = s.withCasePeers(invCtx, c, seat, sessID, "uphill_consult", runID, workCell, prompt, consult)
	} else {
		out, err = consult(invCtx, prompt)
		err = s.caseTurnError(invCtx, runID, out, err)
	}

	interrupted := errors.Is(invCtx.Err(), context.Canceled) && ctx.Err() == nil
	liveTail := s.ActiveRunOutputSnapshot(runID)

	outStatus := OutputStatusCompleted
	outText := strings.TrimSpace(out.Text)
	if outText == "" {
		outText = strings.TrimSpace(liveTail)
	}
	if out.NeedsUserInput {
		outStatus = OutputStatusAwaitingInput
		if outText == "" {
			outText = out.QuestionText
		}
	}
	if interrupted {
		outStatus = OutputStatusInterrupted
	} else if err != nil {
		outStatus = OutputStatusFailed
		if outText == "" {
			outText = err.Error()
		}
	}
	// Persist completed/interrupted output BEFORE removing active run so `/cases` and `/agents`
	// never observe a transient disappearance gap; `CaseAgentOutputsForLoaded` deduplicates `run_id` while active!
	_ = s.RecordCaseAgentOutput(c.Zone, CaseAgentOutputEntry{
		RunID:          runID,
		CaseID:         c.ID,
		TaskID:         "uphill_consult",
		SeatID:         seat.SeatID,
		SessionID:      sessID,
		Delegate:       seat.Delegate,
		Zone:           seat.Zone,
		Mode:           "investigate",
		Status:         outStatus,
		RuntimeError:   errorMessage(err),
		RequestSummary: req.Question,
		RequestPrompt:  prompt,
		Excerpt:        outText,
		TokensUsed:     out.TokensUsed,
		CacheUsage:     out.CacheUsage,
		DurationMS:     out.DurationMS,
	})
	if err == nil && !interrupted && invCtx.Err() == nil {
		s.markCaseSteeringApplied(c.ID, seat.Zone, runID)
	}
	finishRun()
	if interrupted {
		return out, ErrManagerInterrupted
	}
	out.Text = outText
	return out, err
}

// RunDreamConsolidation executes offline Dream consolidation for seatID, recording dream.consolidated
// in the Seat's zone global ledger and saving the pruned/promoted RoleDossier.
func (s *Service) RunDreamConsolidation(
	ctx context.Context,
	seatID string,
	z zone.Zone,
	candidates []dossier.Principle,
	supersedeIDs map[string]bool,
) (*dossier.RoleDossier, error) {
	if s.dossiers == nil {
		return nil, ErrEngineNotConfigured
	}
	for attempt := 0; attempt < 3; attempt++ {
		dos, err := s.dossiers.LoadDossier(ctx, seatID, z)
		if err != nil || dos == nil {
			return nil, fmt.Errorf("load dossier for %s (%s): %w", seatID, z, err)
		}
		ev, err := consolidateDream(dos, candidates, supersedeIDs)
		if err != nil {
			return nil, err
		}
		if err := s.dossiers.SaveDossier(ctx, dos); err != nil {
			if errors.Is(err, dossier.ErrConcurrentModification) && attempt < 2 {
				continue
			}
			return nil, err
		}
		if _, err := s.store.AppendGlobal(ctx, z, ev); err != nil {
			return nil, err
		}
		return dos, nil
	}
	return nil, dossier.ErrConcurrentModification
}

func consolidateDream(dos *dossier.RoleDossier, candidates []dossier.Principle, supersedeIDs map[string]bool) (ledger.Event, error) {
	prevRev := dos.DreamRevision
	prevArchived := len(dos.ArchivedPrinciples)
	if candidates == nil {
		candidates = dos.ExtractAutoDreamCandidates()
	}
	if err := dos.ConsolidateDream(candidates, supersedeIDs); err != nil {
		return ledger.Event{}, err
	}
	dos.Maturity.LastDreamAt = time.Now().UTC().Format(time.RFC3339)

	promotedIDs := make([]string, 0, len(candidates))
	for _, c := range candidates {
		promotedIDs = append(promotedIDs, c.ID)
	}
	supIDs := make([]string, 0, len(supersedeIDs))
	for id, v := range supersedeIDs {
		if v {
			supIDs = append(supIDs, id)
		}
	}
	var archivedIDs []string
	for i := prevArchived; i < len(dos.ArchivedPrinciples); i++ {
		archivedIDs = append(archivedIDs, dos.ArchivedPrinciples[i].ID)
	}
	evBytes, _ := json.Marshal(map[string]any{
		"seat_id":        dos.SeatID,
		"prev_rev":       prevRev,
		"new_rev":        dos.DreamRevision,
		"promoted_ids":   promotedIDs,
		"superseded_ids": supIDs,
		"archived_ids":   archivedIDs,
	})
	return ledger.Event{Type: ledger.DreamConsolidated, Zone: dos.Zone, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: evBytes}, nil
}

// seatLearning is the immutable, zone-filtered input saved with case.closed.
type seatLearning struct {
	SeatID         string           `json:"seat_id"`
	Zone           zone.Zone        `json:"zone"`
	Episode        *dossier.Episode `json:"episode,omitempty"`
	Cited          []string         `json:"cited,omitempty"`
	Artifacts      int              `json:"artifacts"`
	CleanFirstPass bool             `json:"clean_first_pass"`
}

func planLearning(
	p pact.Pact,
	order []string,
	taskByID map[string]pact.Task,
	seats map[string]archetype.Seat,
	retriedBySeat map[string]bool,
	verifiedNotesByTask map[string]string,
	taintedNotesByTask map[string]bool,
) []*seatLearning {
	var plan []*seatLearning
	bySeat := make(map[string]*seatLearning)
	for _, tid := range order {
		t := taskByID[tid]
		st, ok := seats[t.Seat]
		if !ok {
			continue
		}
		sum, exists := bySeat[st.SeatID]
		if !exists {
			sum = &seatLearning{
				SeatID:         st.SeatID,
				Zone:           st.Zone,
				CleanFirstPass: !retriedBySeat[st.SeatID],
			}
			bySeat[st.SeatID] = sum
			plan = append(plan, sum)
		}
		sum.Artifacts += len(t.PublishArtifacts)
		noteTainted := taintedNotesByTask[tid] || t.Zone == zone.Open
		if st.Zone == zone.Secure && noteTainted {
			// SECURITY INVARIANT: NEVER record verifier free-form prose derived from open/tainted inputs
			// as an untainted lesson in a secure Seat's RoleDossier (preventing recall_context injection)!
			continue
		}
		if t.Zone == st.Zone {
			note := strings.TrimSpace(verifiedNotesByTask[tid])
			if note == "" {
				note = t.Handoff.AnswerAs
			}
			sum.Episode = &dossier.Episode{
				EpisodeID:   fmt.Sprintf("ep_%s_%s", p.CaseID, st.SeatID),
				CaseID:      p.CaseID,
				SourceZone:  t.Zone,
				Tainted:     noteTainted,
				AppliesWhen: string(t.TaskClass),
				Lesson:      fmt.Sprintf("[%s/%s] %s", t.TaskClass, t.Mode, note),
			}
		}
	}
	return plan
}

// RetryCaseLearning replays only work persisted by a verified case closure.
func (s *Service) RetryCaseLearning(ctx context.Context, caseID string) error {
	evs, err := s.store.ReadCase(ctx, caseID, 0)
	if err != nil {
		return err
	}
	for _, ev := range evs {
		if ev.Type != ledger.CaseClosed {
			continue
		}
		var closed struct {
			Learning []*seatLearning `json:"learning"`
		}
		if err := json.Unmarshal(ev.Data, &closed); err != nil {
			return err
		}
		if closed.Learning == nil {
			return errors.New("case has no recorded learning plan")
		}
		return s.applyLearning(ctx, caseID, closed.Learning)
	}
	return errors.New("case is not closed")
}

func (s *Service) applyLearning(ctx context.Context, caseID string, plan []*seatLearning) error {
	if len(plan) > 0 && s.dossiers == nil {
		return ErrEngineNotConfigured
	}
	for _, item := range plan {
		err := s.dossiers.ApplyCaseLearning(ctx, item.SeatID, item.Zone, caseID, func(dos *dossier.RoleDossier) ([]ledger.Event, error) {
			dos.MarkCaseCompletedWithOutcome(item.Cited, item.Artifacts, item.CleanFirstPass)
			var events []ledger.Event
			if ep := item.Episode; ep != nil {
				if err := dos.RecordReflection(*ep, false); err != nil {
					return nil, err
				}
				data, err := json.Marshal(map[string]any{"seat_id": item.SeatID, "case_id": caseID, "source_zone": ep.SourceZone, "episode": ep})
				if err != nil {
					return nil, err
				}
				events = append(events, ledger.Event{Type: ledger.ReflectionRecorded, Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: data})
			}
			return events, nil
		})
		if err != nil {
			return fmt.Errorf("seat %s: %w", item.SeatID, err)
		}
	}
	return nil
}

func (s *Service) createWorkCellForSeat(ctx context.Context, seat archetype.Seat, caseID, taskID string, z zone.Zone, baseRef string) (port.Cell, error) {
	if err := s.validateManagedFolderRepo(seat, seat.RepoID); err != nil {
		return port.Cell{}, err
	}
	if z == zone.Secure {
		baseRef = s.syncAutoPRBaseRef(ctx, "", seat.RepoID, baseRef)
	}
	if rcp, ok := s.cells.(port.RepoCellProvider); ok && strings.TrimSpace(seat.RepoID) != "" {
		return rcp.CreateWorkCellForRepo(ctx, seat.RepoID, caseID, taskID, z, baseRef)
	}
	return s.cells.CreateWorkCell(ctx, caseID, taskID, z, baseRef)
}
