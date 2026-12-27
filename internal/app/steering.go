package app

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/dossier"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// SteerCase performs pre-decision mid-flight steering or immediate execution interruption on a Case:
//   - "nudge": records a high-priority steering directive injected into subsequent Case turns.
//   - "interrupt": immediately cancels & SIGTERM-interrupts any running Delegate subprocess on the Case and parks it in Coordinating.
//   - "interrupt_and_steer": interrupts active runs, parks the Case in Coordinating, and records/injects the new steering directive.
func (s *Service) SteerCase(ctx context.Context, req SteerCaseRequest) (SteerCaseResult, error) {
	cleanCaseID := strings.TrimSpace(req.CaseID)
	if cleanCaseID == "" {
		return SteerCaseResult{}, errors.New("case_id is required")
	}
	c, err := s.LoadCase(ctx, cleanCaseID)
	if err != nil {
		return SteerCaseResult{}, err
	}
	if err := s.checkZoneAllowedByTier(c.Zone); err != nil {
		return SteerCaseResult{}, err
	}
	if c.Aborted || c.State == caseflow.Closed || c.State == caseflow.Verified {
		return SteerCaseResult{}, fmt.Errorf("%w: %s is %s", ErrCaseFinalized, c.ID, c.State)
	}

	action := strings.ToLower(strings.TrimSpace(req.Action))
	if action == "" {
		action = "nudge"
	}
	if action != "nudge" && action != "interrupt" && action != "interrupt_and_steer" {
		return SteerCaseResult{}, fmt.Errorf("invalid steer action %q (want nudge, interrupt, or interrupt_and_steer)", req.Action)
	}

	directive := strings.TrimSpace(req.Directive)
	if (action == "nudge" || action == "interrupt_and_steer") && directive == "" {
		return SteerCaseResult{}, errors.New("steering directive message is required")
	}

	sessID, err := normalizeOptionalSessionID(req.SessionID)
	if err != nil {
		return SteerCaseResult{}, err
	}

	seatID := strings.TrimSpace(req.SeatID)
	var chosenSeat archetype.Seat
	var hasSeat bool
	if seatID != "" {
		seats, sErr := s.caseSeats(ctx, c)
		if sErr != nil {
			return SteerCaseResult{}, sErr
		}
		st, ok := seats[seatID]
		if !ok {
			return SteerCaseResult{}, fmt.Errorf("seat %q is not provisioned", seatID)
		}
		if err := s.checkZoneAllowedByTier(st.Zone); err != nil {
			return SteerCaseResult{}, err
		}
		if !zone.CanFlowDirect(c.Zone, st.Zone) {
			return SteerCaseResult{}, fmt.Errorf("%w: cannot steer %s case %q using %s seat %q",
				zone.ErrZoneWriteDownDenied, c.Zone, c.ID, st.Zone, st.SeatID)
		}
		if st.Zone == zone.Secure && c.Zone == zone.Open {
			return SteerCaseResult{}, errors.New("cannot steer open-zone case with a secure seat")
		}
		chosenSeat = st
		hasSeat = true
	}

	prevState := c.State
	nextState := c.State
	var interruptedIDs []string
	completedBeforeInterrupt := false

	if action == "interrupt" || action == "interrupt_and_steer" {
		type stopTarget struct {
			runID   string
			mode    string
			runFile string
		}
		targetsByID := make(map[string]stopTarget)

		s.activeRunsMu.Lock()
		toStopLocal := make([]activeRunEntry, 0)
		for _, ent := range s.activeRuns {
			if ent.info.CaseID == c.ID && (!req.OnlyTargetRun || (ent.info.RunID == req.RunID && ent.info.Mode != "pipeline")) {
				toStopLocal = append(toStopLocal, ent)
				targetsByID[ent.info.RunID] = stopTarget{
					runID:   ent.info.RunID,
					mode:    string(ent.info.Mode),
					runFile: ent.runFile,
				}
			}
		}
		s.activeRunsMu.Unlock()

		var directInterruptErr error
		for _, ent := range toStopLocal {
			ent.cancel()
			if len(s.delegates) > 0 && ent.info.Delegate != "" && ent.info.Delegate != "coordinator" {
				if del, ok := s.delegates[ent.info.Delegate]; ok && del != nil {
					intCtx, intCancel := context.WithTimeout(ctx, delegateInterruptCallTimeout)
					iErr := del.Interrupt(intCtx, ent.info.RunID)
					intCancel()
					if iErr != nil && !strings.Contains(strings.ToLower(iErr.Error()), "not found") {
						directInterruptErr = iErr
					}
				}
			}
		}

		// Signal any cross-process / sibling-Service active runs on this Case and wait for confirmation!
		var confirmFiles []string
		var confirmLocalIDs []string
		for _, ent := range toStopLocal {
			confirmLocalIDs = append(confirmLocalIDs, ent.info.RunID)
		}
		for _, rec := range s.readCrossProcessActiveRuns() {
			if (req.OnlyTargetRun && (rec.RunID != req.RunID || rec.Mode == "pipeline")) || rec.CaseID != c.ID || rec.OwnerID == s.instanceID {
				continue
			}
			_, runFile, cancelFile := s.activeRunPaths(rec.RunID)
			if cancelFile == "" {
				continue
			}
			if err := os.WriteFile(cancelFile, []byte("interrupt\n"), 0o600); err != nil {
				return SteerCaseResult{}, fmt.Errorf("signal active run %s: %w", rec.RunID, err)
			}
			targetsByID[rec.RunID] = stopTarget{
				runID:   rec.RunID,
				mode:    string(rec.Mode),
				runFile: runFile,
			}
			if runFile != "" {
				confirmFiles = append(confirmFiles, runFile)
			}
		}

		if len(confirmLocalIDs) > 0 || len(confirmFiles) > 0 {
			deadline := time.Now().Add(5 * time.Second)
			for {
				allCleared := true
				if len(confirmLocalIDs) > 0 {
					s.activeRunsMu.Lock()
					for _, lid := range confirmLocalIDs {
						if _, still := s.activeRuns[lid]; still {
							allCleared = false
							break
						}
					}
					s.activeRunsMu.Unlock()
				}
				if allCleared {
					for _, rf := range confirmFiles {
						if _, statErr := os.Stat(rf); !errors.Is(statErr, os.ErrNotExist) {
							allCleared = false
							break
						}
					}
				}
				if allCleared {
					break
				}
				if time.Now().After(deadline) {
					if directInterruptErr != nil {
						return SteerCaseResult{}, fmt.Errorf("%w: case %s still has running work (%v)", ErrInterruptUnconfirmed, c.ID, directInterruptErr)
					}
					return SteerCaseResult{}, fmt.Errorf("%w: case %s still has running work", ErrInterruptUnconfirmed, c.ID)
				}
				select {
				case <-ctx.Done():
					return SteerCaseResult{}, ctx.Err()
				case <-time.After(20 * time.Millisecond):
				}
			}
		}

		if directInterruptErr != nil {
			return SteerCaseResult{}, fmt.Errorf("%w: %v", ErrInterruptUnconfirmed, directInterruptErr)
		}

		hasNonPipeline := false
		for _, tgt := range targetsByID {
			if tgt.mode != "pipeline" {
				hasNonPipeline = true
				break
			}
		}
		for _, tgt := range targetsByID {
			if tgt.mode == "pipeline" && hasNonPipeline {
				continue
			}
			interruptedIDs = append(interruptedIDs, tgt.runID)
		}
		slices.Sort(interruptedIDs)

		if req.OnlyTargetRun && len(interruptedIDs) != 1 {
			return SteerCaseResult{}, ErrInterruptUnconfirmed
		}
		// Reload latest Case state + sequence under CAS (`AppendCaseIfSeq`):
		// - NEVER overwrite an unresolved blocking decision (`blocked_on_decision`) with `coordinating`!
		// - NEVER reopen an already finalized Case (`verified` / `closed` / aborted) that finished while waiting for stop confirmation!
		// - Only transition from allowed active non-terminal departure states!
		for casAttempt := 0; casAttempt < 5 && !req.OnlyTargetRun; casAttempt++ {
			latestCase, latestEvs, lErr := s.LoadCaseWithEvents(ctx, c.ID)
			if lErr != nil {
				return SteerCaseResult{}, lErr
			}
			c = latestCase
			prevState = c.State
			nextState = c.State
			var lastSeq int64
			if len(latestEvs) > 0 {
				lastSeq = latestEvs[len(latestEvs)-1].Seq
			}

			if isFinalizedCaseState(c) {
				completedBeforeInterrupt = true
				interruptedIDs = nil
				break
			}
			if !canInterruptTransitionToCoordinating(c) {
				break
			}

			nextState = caseflow.Coordinating
			reason := "manager mid-flight steering interrupt"
			if directive != "" {
				reason += ": " + directive
			}
			mvBytes, _ := json.Marshal(hillMovedPayload{
				From:        prevState,
				To:          nextState,
				Interrupted: true,
				Reason:      reason,
			})
			appErr := s.appendCaseIfSeq(ctx, c.ID, lastSeq, ledger.Event{
				Type:   ledger.HillMoved,
				CaseID: c.ID,
				Zone:   c.Zone,
				Actor:  ledger.Actor{Kind: "manager", ID: "steer"},
				Data:   mvBytes,
			})
			if appErr == nil {
				break
			}
			if errors.Is(appErr, port.ErrLedgerSeqConflict) && casAttempt < 4 {
				continue
			}
			return SteerCaseResult{}, appErr
		}
	}

	steerID := newRandomInquiryID("steer_" + c.ID)
	pinned := false
	if !completedBeforeInterrupt && req.PinToDossier && hasSeat && directive != "" && s.dossiers != nil {
		for attempt := 0; attempt < 3; attempt++ {
			dos, dErr := s.dossiers.LoadDossier(ctx, chosenSeat.SeatID, chosenSeat.Zone)
			if dErr != nil {
				return SteerCaseResult{}, dErr
			}
			if dos == nil {
				dos = dossier.New(chosenSeat.SeatID, chosenSeat.ArchetypeID, chosenSeat.Zone)
			}
			if aErr := dos.AddCorrection(dossier.Correction{
				ID:           "cor_" + steerID,
				Pinned:       true,
				SourceZone:   c.Zone,
				FromDecision: "steer:" + c.ID,
				Rule:         directive,
			}, false); aErr != nil {
				return SteerCaseResult{}, aErr
			}
			if sErr := s.dossiers.SaveDossier(ctx, dos); sErr != nil {
				if errors.Is(sErr, dossier.ErrConcurrentModification) && attempt < 2 {
					continue
				}
				return SteerCaseResult{}, sErr
			}
			pinned = true
			break
		}
	}

	targetRunID := strings.TrimSpace(req.RunID)
	var agentAck string
	ackSource := "queued_directive"
	var targetRunState, deliveryStatus, deliveryMode, deliveredRunID, deliveredAt string
	if req.OnlyTargetRun && action == "interrupt" {
		ackSource = "interrupt_halt"
		agentAck = fmt.Sprintf("선택한 실행(%s)의 중단을 확인했습니다.", req.RunID)
	} else if completedBeforeInterrupt {
		ackSource = "already_completed"
		agentAck = fmt.Sprintf("중단 확인 대기 중 케이스 작업이 이미 완료되어 최종 상태(%s)를 유지했습니다.", nextState)
	} else if action == "interrupt" && directive == "" {
		ackSource = "interrupt_halt"
		if nextState == caseflow.BlockedOnDecision || hasUnresolvedBlockingDecision(c) {
			if len(interruptedIDs) > 0 {
				agentAck = fmt.Sprintf("실행 중이던 작업 %d건(%s)에 즉시 중단 신호를 전달하고 미해결 결정 대기 상태(%s)를 유지했습니다.",
					len(interruptedIDs), strings.Join(interruptedIDs, ", "), nextState)
			} else {
				agentAck = fmt.Sprintf("미해결 결정 카드가 존재하여 승인 대기 상태(%s)를 유지했습니다.", nextState)
			}
		} else if len(interruptedIDs) > 0 {
			agentAck = fmt.Sprintf("실행 중이던 작업 %d건(%s)에 즉시 중단 신호(SIGTERM)를 전달하고 케이스를 조율(coordinating) 상태로 전환했습니다.",
				len(interruptedIDs), strings.Join(interruptedIDs, ", "))
		} else {
			agentAck = "케이스 자동 진행을 일시 정지하고 관리자 조율(coordinating) 상태로 전환했습니다."
		}
	} else if directive != "" {
		if targetRunID != "" {
			targetRunState = s.resolveTargetRunState(c.ID, c.Zone, targetRunID)
		}
		if action == "nudge" && !req.queueOnly {
			if inFlightRunID, sendErr := s.tryInFlightSteer(ctx, c.ID, targetRunID, chosenSeat.SeatID, sessID, directive); errors.Is(sendErr, port.ErrInFlightSteerUnconfirmed) {
				deliveryStatus = "unconfirmed"
				deliveryMode = SteeringModeInFlight
				deliveredRunID = inFlightRunID
				agentAck = "하네스에 전송했으며 수신 확인이 지연되고 있습니다."
			} else if sendErr == nil {
				ackSource = "in_flight_steer"
				deliveryStatus = SteeringStatusDelivered
				deliveryMode = SteeringModeInFlight
				deliveredRunID = inFlightRunID
				deliveredAt = time.Now().Format(time.RFC3339)
				if targetRunID != "" {
					targetRunState = TargetRunStateRunning
				}
				agentAck = fmt.Sprintf("실행 중인 작업(%s)에 지시를 즉시 전달했습니다.", inFlightRunID)
			}
		}
		if deliveryStatus == "" {
			deliveryStatus = SteeringStatusRegistered
			deliveryMode = SteeringModeNextTurn
			if targetRunID != "" && targetRunState == TargetRunStateCompleted {
				agentAck = fmt.Sprintf("대상 실행(%s)이 종료되어 같은 세션의 다음 실행 턴에 반영할 지시로 등록했습니다.", targetRunID)
			} else {
				agentAck = "다음 실행 턴에 반영할 지시로 등록했습니다."
			}
		}
	}

	entry := CaseSteeringEntry{
		SteerID:           steerID,
		CaseID:            c.ID,
		RunID:             targetRunID,
		SeatID:            chosenSeat.SeatID,
		SessionID:         sessID,
		Zone:              c.Zone,
		Action:            action,
		Directive:         directive,
		AgentAck:          agentAck,
		AckSource:         ackSource,
		PinnedToDossier:   pinned,
		InterruptedRunIDs: interruptedIDs,
		PreviousState:     prevState,
		ResultingState:    nextState,
		CreatedAt:         time.Now().Format(time.RFC3339),
		TargetRunState:    targetRunState,
		DeliveryStatus:    deliveryStatus,
		DeliveryMode:      deliveryMode,
		DeliveredRunID:    deliveredRunID,
		DeliveredAt:       deliveredAt,
	}
	if err := s.appendCaseSteeringEntry(&entry, req.RequireActiveRun); err != nil {
		return SteerCaseResult{}, err
	}
	s.notifyRuntimeChange(c.Zone)

	return SteerCaseResult{
		Entry:            entry,
		InterruptedCount: len(interruptedIDs),
		ResultingState:   nextState,
		RunID:            entry.RunID,
		TargetRunState:   entry.TargetRunState,
		DeliveryStatus:   entry.DeliveryStatus,
		DeliveryMode:     entry.DeliveryMode,
	}, nil
}

// ListCaseSteering returns recorded mid-flight steering entries for caseID visible to readerZone.
func (s *Service) ListCaseSteering(ctx context.Context, caseID string, readerZone zone.Zone) ([]CaseSteeringEntry, error) {
	if !readerZone.Valid() {
		return nil, zone.ErrInvalidZone
	}
	c, err := s.LoadCase(ctx, strings.TrimSpace(caseID))
	if err != nil {
		return nil, err
	}
	return s.CaseSteeringForLoaded(c, readerZone), nil
}

// CaseSteeringForLoaded returns recorded steering entries for an already-loaded Case without re-reading its ledger.
func (s *Service) CaseSteeringForLoaded(c *caseflow.Case, readerZone zone.Zone) []CaseSteeringEntry {
	if c == nil || !readerZone.Valid() || (readerZone == zone.Open && c.Zone != zone.Open) {
		return nil
	}
	return s.readCaseSteeringEntries(c.Zone, c.ID)
}

// FormatCaseSteeringPrompt formats active manager steering directives for caseID so InvestigateCase
// and ExecutePact automatically enforce them on subsequent agent turns within compatible zones.
func (s *Service) FormatCaseSteeringPrompt(caseID string, targetZone zone.Zone) string {
	return s.FormatCaseSteeringPromptForSession(caseID, targetZone, "", "")
}

// FormatCaseSteeringPromptForSession formats active manager steering directives for caseID filtered to general
// Case-wide directives plus directives targeting `seatID` / `sessionID`.
func (s *Service) FormatCaseSteeringPromptForSession(caseID string, targetZone zone.Zone, seatID, sessionID string) string {
	var entries []CaseSteeringEntry
	if targetZone == zone.Secure {
		entries = append(entries, s.readCaseSteeringEntries(zone.Open, caseID)...)
		entries = append(entries, s.readCaseSteeringEntries(zone.Secure, caseID)...)
	} else {
		entries = s.readCaseSteeringEntries(zone.Open, caseID)
	}
	cleanSeat := strings.TrimSpace(seatID)
	cleanSess := strings.TrimSpace(sessionID)
	var matched []CaseSteeringEntry
	for _, e := range entries {
		if strings.TrimSpace(e.Directive) == "" {
			continue
		}
		if steeringEntryMatchesSession(e, cleanSeat, cleanSess) {
			matched = append(matched, e)
		}
	}
	return formatSteeringEntries(matched)
}

func steeringEntryMatchesSession(e CaseSteeringEntry, seatID, sessionID string) bool {
	cleanSeat := strings.TrimSpace(seatID)
	cleanSess := strings.TrimSpace(sessionID)
	if cleanSeat == "" {
		if e.SeatID != "" {
			return false
		}
	} else if e.SeatID != "" && e.SeatID != cleanSeat {
		return false
	}
	if cleanSess == "" {
		if e.SessionID != "" {
			return false
		}
	} else if e.SessionID != "" && e.SessionID != cleanSess {
		return false
	}
	return true
}

func formatSteeringEntries(entries []CaseSteeringEntry) string {
	var lines []string
	for _, e := range entries {
		d := strings.TrimSpace(e.Directive)
		if d == "" {
			continue
		}
		switch {
		case e.SeatID != "" && e.SessionID != "":
			lines = append(lines, fmt.Sprintf("- [%s / 세션:%s 대상 지시] %s", e.SeatID, e.SessionID, d))
		case e.SeatID != "":
			lines = append(lines, fmt.Sprintf("- [%s 대상 지시] %s", e.SeatID, d))
		default:
			lines = append(lines, "- "+d)
		}
	}
	if len(lines) == 0 {
		return ""
	}
	if len(lines) > maxSteeringDirectivesPerTurn {
		lines = lines[len(lines)-maxSteeringDirectivesPerTurn:]
	}
	return "[관리자 실시간 방향 교정 지시 - 최우선 준수]" + "\n" + strings.Join(lines, "\n")
}

func (s *Service) isRunActive(runID string) bool {
	if strings.TrimSpace(runID) == "" {
		return false
	}
	s.activeRunsMu.Lock()
	_, active := s.activeRuns[runID]
	s.activeRunsMu.Unlock()
	if active {
		return true
	}
	if s.stateRoot != "" {
		_, runFile, _ := s.activeRunPaths(runID)
		if runFile != "" {
			if _, err := os.Stat(runFile); err == nil {
				return true
			}
		}
	}
	return false
}

func (s *Service) registerSteeringLoopRun(runID string) {
	if strings.TrimSpace(runID) == "" {
		return
	}
	s.inquiryMu.Lock()
	if s.activeSteeringLoops == nil {
		s.activeSteeringLoops = make(map[string]struct{})
	}
	s.activeSteeringLoops[runID] = struct{}{}
	s.inquiryMu.Unlock()
}

func (s *Service) releaseSteeringLoopRuns(owned map[string]struct{}) {
	if len(owned) == 0 {
		return
	}
	s.inquiryMu.Lock()
	for id := range owned {
		delete(s.activeSteeringLoops, id)
	}
	s.inquiryMu.Unlock()
}

func (s *Service) isSteeringLoopActive(runID string) bool {
	if strings.TrimSpace(runID) == "" {
		return false
	}
	s.inquiryMu.Lock()
	_, ok := s.activeSteeringLoops[runID]
	s.inquiryMu.Unlock()
	return ok
}

func (s *Service) resolveTargetRunState(caseID string, caseZone zone.Zone, runID string) string {
	cleanRunID := strings.TrimSpace(runID)
	if cleanRunID == "" {
		return ""
	}
	if s.isRunActive(cleanRunID) || s.isSteeringLoopActive(cleanRunID) {
		return TargetRunStateRunning
	}
	s.inquiryMu.Lock()
	_, done := s.completedSteerRuns[cleanRunID]
	s.inquiryMu.Unlock()
	if done {
		return TargetRunStateCompleted
	}
	for _, out := range s.readCaseOutputEntries(caseZone, caseID) {
		if out.RunID == cleanRunID {
			return TargetRunStateCompleted
		}
	}
	return TargetRunStateUnknown
}

func (s *Service) findActiveCaseRunForSession(z zone.Zone, seatID, sessionID string) (ActiveRunInfo, bool) {
	s.activeRunsMu.Lock()
	defer s.activeRunsMu.Unlock()
	var matches []ActiveRunInfo
	for _, ent := range s.activeRuns {
		info := ent.info
		if info.Zone != z || info.CaseID == "" || info.Mode == "pipeline" || info.Delegate == "" || info.Delegate == "coordinator" {
			continue
		}
		if info.SeatID != seatID {
			continue
		}
		if sessionID != "" && info.SessionID != "" && info.SessionID != sessionID {
			continue
		}
		matches = append(matches, info)
	}
	if len(matches) != 1 {
		return ActiveRunInfo{}, false
	}
	return matches[0], true
}

func (s *Service) tryInFlightSteer(ctx context.Context, caseID, targetRunID, seatID, sessionID, directive string) (string, error) {
	if len(s.delegates) == 0 || strings.TrimSpace(directive) == "" {
		return "", port.ErrInFlightSteerUnsupported
	}
	s.activeRunsMu.Lock()
	var matches []ActiveRunInfo
	for _, ent := range s.activeRuns {
		info := ent.info
		if info.CaseID != caseID || info.Mode == "pipeline" || info.Delegate == "" || info.Delegate == "coordinator" {
			continue
		}
		if targetRunID != "" && info.RunID != targetRunID {
			continue
		}
		if seatID != "" && info.SeatID != seatID {
			continue
		}
		if sessionID != "" && info.SessionID != "" && info.SessionID != sessionID {
			continue
		}
		matches = append(matches, info)
	}
	s.activeRunsMu.Unlock()
	// Only inject directly when the target active run is unambiguous so parallel runs are never disrupted.
	if len(matches) != 1 {
		return "", port.ErrInFlightSteerUnsupported
	}
	target := matches[0]
	// Never race in-flight steering against an open native ask_operator question on the target run;
	// reject cleanly so SteerCase queues the directive for the next turn boundary.
	if s.hasOpenLiveQuestion(caseID, target.RunID) {
		return target.RunID, port.ErrInFlightSteerRejected
	}
	del, ok := s.delegates[target.Delegate]
	if !ok || del == nil {
		return "", port.ErrInFlightSteerUnsupported
	}
	steerer, ok := del.(port.InFlightSteerer)
	if !ok {
		return "", port.ErrInFlightSteerUnsupported
	}
	steerCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if err := steerer.SteerInFlight(steerCtx, target.RunID, directive); err != nil {
		return target.RunID, err
	}
	return target.RunID, nil
}

func (s *Service) steeringEntryMatchesRunLocked(e CaseSteeringEntry, ownedRunIDs map[string]struct{}) bool {
	targetRunID := strings.TrimSpace(e.RunID)
	if targetRunID == "" {
		return true
	}
	if ownedRunIDs != nil {
		if _, ok := ownedRunIDs[targetRunID]; ok {
			return true
		}
	}
	// If another live parallel run/loop owns targetRunID, never steal it into a sibling run.
	if _, liveLoop := s.activeSteeringLoops[targetRunID]; liveLoop {
		return false
	}
	if s.isRunActive(targetRunID) {
		return false
	}
	// Target run/loop is no longer alive (e.g., finished before case ended or crashed before restart):
	// allow the next turn in the same case/seat/session to recover and apply it cleanly.
	return true
}

func (s *Service) steeringEntryIsPending(e CaseSteeringEntry, currentRunID string) bool {
	if strings.TrimSpace(e.Directive) == "" {
		return false
	}
	if e.DeliveryStatus == SteeringStatusApplied || e.DeliveryStatus == "unconfirmed" {
		return false
	}
	if e.DeliveryStatus == SteeringStatusDelivered && e.DeliveredRunID != "" && e.DeliveredRunID != currentRunID {
		if s.isRunActive(e.DeliveredRunID) {
			return false
		}
	}
	return true
}

func (s *Service) zonesForSteeringTarget(targetZone zone.Zone) []zone.Zone {
	if targetZone == zone.Secure {
		return []zone.Zone{zone.Open, zone.Secure}
	}
	return []zone.Zone{zone.Open}
}

// claimPendingCaseSteering atomically claims up to maxSteeringDirectivesPerTurn unapplied steering directives
// for a turn, marks ONLY those prompt-included directives as delivered (`next_turn`) for runID, and leaves any
// overflow directives in `registered` state for subsequent turns.
func (s *Service) claimPendingCaseSteering(caseID string, targetZone zone.Zone, seatID, sessionID, runID string, ownedRunIDs map[string]struct{}) (string, []CaseSteeringEntry) {
	return s.claimPendingCaseSteeringFiltered(caseID, targetZone, seatID, sessionID, runID, ownedRunIDs, false, maxSteeringDirectivesPerTurn)
}

func (s *Service) claimPendingCaseSteeringFiltered(caseID string, targetZone zone.Zone, seatID, sessionID, runID string, ownedRunIDs map[string]struct{}, requireExplicitTarget bool, limit int) (string, []CaseSteeringEntry) {
	if limit <= 0 {
		return "", nil
	}
	s.inquiryMu.Lock()
	var claimed []CaseSteeringEntry
	now := time.Now().Format(time.RFC3339)
	for _, z := range s.zonesForSteeringTarget(targetZone) {
		if len(claimed) >= limit {
			break
		}
		for _, e := range s.readCaseSteeringEntriesLocked(z, caseID) {
			if len(claimed) >= limit {
				break
			}
			if requireExplicitTarget && e.SeatID == "" && e.SessionID == "" && e.RunID == "" {
				continue
			}
			if !steeringEntryMatchesSession(e, seatID, sessionID) || !s.steeringEntryMatchesRunLocked(e, ownedRunIDs) || !s.steeringEntryIsPending(e, runID) {
				continue
			}
			e.DeliveryStatus = SteeringStatusDelivered
			e.DeliveryMode = SteeringModeNextTurn
			e.DeliveredRunID = runID
			e.DeliveredAt = now
			if err := s.appendCaseSteeringEntryLocked(&e); err == nil {
				claimed = append(claimed, e)
			}
		}
	}
	s.inquiryMu.Unlock()
	if len(claimed) > 0 {
		s.notifyRuntimeChange(targetZone)
	}
	return formatSteeringEntries(claimed), claimed
}

func (s *Service) hasPendingCaseSteering(caseID string, targetZone zone.Zone, seatID, sessionID string, ownedRunIDs map[string]struct{}) bool {
	return s.hasPendingCaseSteeringFiltered(caseID, targetZone, seatID, sessionID, ownedRunIDs, false)
}

func (s *Service) hasPendingCaseSteeringFiltered(caseID string, targetZone zone.Zone, seatID, sessionID string, ownedRunIDs map[string]struct{}, requireExplicitTarget bool) bool {
	s.inquiryMu.Lock()
	defer s.inquiryMu.Unlock()
	found := false
	scan := func() error {
		for _, z := range s.zonesForSteeringTarget(targetZone) {
			for _, e := range s.readCaseSteeringEntriesLocked(z, caseID) {
				if requireExplicitTarget && e.SeatID == "" && e.SessionID == "" && e.RunID == "" {
					continue
				}
				if steeringEntryMatchesSession(e, seatID, sessionID) && s.steeringEntryMatchesRunLocked(e, ownedRunIDs) && s.steeringEntryIsPending(e, "") {
					found = true
					return nil
				}
			}
		}
		return nil
	}
	if err := s.withSteeringQueueLock(scan); err != nil {
		// Preserve existing, readable instructions if the lock file is unavailable.
		_ = scan()
	}
	return found
}

func (s *Service) claimPendingPeerSteering(childCaseID, parentCaseID string, targetZone zone.Zone, seatID, sessionID, runID string, ownedRunIDs map[string]struct{}) (string, []CaseSteeringEntry) {
	_, childClaimed := s.claimPendingCaseSteeringFiltered(childCaseID, targetZone, seatID, sessionID, runID, ownedRunIDs, false, maxSteeringDirectivesPerTurn)
	var all []CaseSteeringEntry
	all = append(all, childClaimed...)
	remaining := maxSteeringDirectivesPerTurn - len(all)
	if remaining > 0 && parentCaseID != "" && parentCaseID != childCaseID {
		_, parentClaimed := s.claimPendingCaseSteeringFiltered(parentCaseID, targetZone, seatID, sessionID, runID, ownedRunIDs, true, remaining)
		all = append(all, parentClaimed...)
	}
	return formatSteeringEntries(all), all
}

func (s *Service) hasPendingPeerSteering(childCaseID, parentCaseID string, targetZone zone.Zone, seatID, sessionID string, ownedRunIDs map[string]struct{}) bool {
	if s.hasPendingCaseSteeringFiltered(childCaseID, targetZone, seatID, sessionID, ownedRunIDs, false) {
		return true
	}
	if parentCaseID != "" && parentCaseID != childCaseID {
		return s.hasPendingCaseSteeringFiltered(parentCaseID, targetZone, seatID, sessionID, ownedRunIDs, true)
	}
	return false
}

// markCaseSteeringApplied promotes all directives delivered to runID (both in-flight and next-turn)
// to `applied` once the turn completes successfully, preventing duplicate re-delivery.
func (s *Service) markCaseSteeringApplied(caseID string, targetZone zone.Zone, runID string) {
	if strings.TrimSpace(runID) == "" {
		return
	}
	now := time.Now().Format(time.RFC3339)
	updated := false
	s.inquiryMu.Lock()
	if s.completedSteerRuns == nil {
		s.completedSteerRuns = make(map[string]string)
	}
	if len(s.completedSteerRuns) > 256 {
		clear(s.completedSteerRuns)
	}
	s.completedSteerRuns[runID] = now
	for _, z := range s.zonesForSteeringTarget(targetZone) {
		for _, e := range s.readCaseSteeringEntriesLocked(z, caseID) {
			if e.DeliveryStatus != SteeringStatusDelivered || e.DeliveredRunID != runID {
				continue
			}
			e.DeliveryStatus = SteeringStatusApplied
			e.AppliedRunID = runID
			e.AppliedAt = now
			if err := s.appendCaseSteeringEntryLocked(&e); err == nil {
				updated = true
			}
		}
	}
	s.inquiryMu.Unlock()
	if updated {
		s.notifyRuntimeChange(targetZone)
	}
}

func (s *Service) caseSteeringFilePath(z zone.Zone, caseID string) string {
	return filepath.Join(s.stateRoot, "case-steering", string(z), sanitizeSeatFilename(caseID)+".jsonl")
}

// The last check for queued input runs after the owner retires the run. Share
// its lock with registration so an owner in another process cannot miss an
// instruction that the web process acknowledged.
func (s *Service) withSteeringQueueLock(fn func() error) error {
	if s.stateRoot == "" {
		return fn()
	}
	return withExclusiveFileLock(filepath.Join(s.stateRoot, ".steering-queue.lock"), fn)
}

func (s *Service) appendCaseSteeringEntry(entry *CaseSteeringEntry, requireActive bool) error {
	entry.Directive = s.redactObservabilityText(entry.Directive)
	entry.AgentAck = s.redactObservabilityText(entry.AgentAck)

	s.inquiryMu.Lock()
	defer s.inquiryMu.Unlock()
	if requireActive && entry.DeliveryStatus == SteeringStatusRegistered {
		return s.withSteeringQueueLock(func() error {
			if !s.isRunActive(entry.RunID) {
				return ErrSteeringRunEnded
			}
			return s.appendCaseSteeringEntryLocked(entry)
		})
	}
	return s.appendCaseSteeringEntryLocked(entry)
}

func (s *Service) appendCaseSteeringEntryLocked(entry *CaseSteeringEntry) error {
	if entry.DeliveryStatus == SteeringStatusDelivered && entry.DeliveryMode == SteeringModeInFlight && entry.DeliveredRunID != "" {
		if completedAt, ok := s.completedSteerRuns[entry.DeliveredRunID]; ok {
			entry.DeliveryStatus = SteeringStatusApplied
			entry.AppliedRunID = entry.DeliveredRunID
			entry.AppliedAt = completedAt
		}
	}
	memKey := string(entry.Zone) + "/" + entry.CaseID
	if s.stateRoot == "" {
		s.memCaseSteering[memKey] = append(s.memCaseSteering[memKey], *entry)
		return nil
	}
	p := s.caseSteeringFilePath(entry.Zone, entry.CaseID)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	line, err := json.Marshal(*entry)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Write(append(line, '\n')); err != nil {
		return err
	}
	return f.Sync()
}

func (s *Service) readCaseSteeringEntries(z zone.Zone, caseID string) []CaseSteeringEntry {
	s.inquiryMu.Lock()
	defer s.inquiryMu.Unlock()
	return s.readCaseSteeringEntriesLocked(z, caseID)
}

func (s *Service) readCaseSteeringEntriesLocked(z zone.Zone, caseID string) []CaseSteeringEntry {
	var raw []CaseSteeringEntry
	memKey := string(z) + "/" + caseID
	if s.stateRoot == "" {
		raw = s.memCaseSteering[memKey]
	} else {
		p := s.caseSteeringFilePath(z, caseID)
		f, err := os.Open(p)
		if err != nil {
			return nil
		}
		defer f.Close()

		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" {
				continue
			}
			var item CaseSteeringEntry
			if json.Unmarshal([]byte(line), &item) == nil && item.CaseID != "" {
				raw = append(raw, item)
			}
		}
	}
	if len(raw) == 0 {
		return nil
	}
	out := make([]CaseSteeringEntry, 0, len(raw))
	idxByID := make(map[string]int, len(raw))
	for _, item := range raw {
		if item.SteerID != "" {
			if idx, ok := idxByID[item.SteerID]; ok {
				out[idx] = item
				continue
			}
			idxByID[item.SteerID] = len(out)
		}
		out = append(out, item)
	}
	return out
}
