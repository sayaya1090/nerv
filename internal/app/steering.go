package app

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/dossier"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

var (
	ErrManagerInterrupted = errors.New("execution interrupted by manager mid-flight steering")
	ErrCaseFinalized      = errors.New("cannot steer or interrupt an already verified or closed case")
)

var nonSessionChars = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// ActiveRunInfo describes a live in-flight Delegate subprocess currently executing inside NERV.
type ActiveRunInfo struct {
	RunID     string    `json:"run_id"`
	CaseID    string    `json:"case_id"`
	TaskID    string    `json:"task_id,omitempty"`
	SeatID    string    `json:"seat_id"`
	Delegate  string    `json:"delegate"`
	Zone      zone.Zone `json:"zone"`
	Mode      string    `json:"mode"` // "investigate" | "execute" | "consult_extract"
	StartedAt string    `json:"started_at"`
}

type activeRunEntry struct {
	info   ActiveRunInfo
	cancel context.CancelFunc
}

// CaseSteeringEntry records a pre-decision mid-flight manager intervention (nudge or interrupt+steer) on a Case.
type CaseSteeringEntry struct {
	SteerID           string             `json:"steer_id"`
	CaseID            string             `json:"case_id"`
	SeatID            string             `json:"seat_id,omitempty"`
	SessionID         string             `json:"session_id,omitempty"`
	Zone              zone.Zone          `json:"zone"`
	Action            string             `json:"action"` // "nudge" | "interrupt" | "interrupt_and_steer"
	Directive         string             `json:"directive,omitempty"`
	AgentAck          string             `json:"agent_ack,omitempty"`
	AckSource         string             `json:"ack_source,omitempty"` // "delegate_consult" | "queued_directive" | "interrupt_halt"
	PinnedToDossier   bool               `json:"pinned_to_dossier,omitempty"`
	InterruptedRunIDs []string           `json:"interrupted_run_ids,omitempty"`
	PreviousState     caseflow.HillState `json:"previous_state"`
	ResultingState    caseflow.HillState `json:"resulting_state"`
	CreatedAt         string             `json:"created_at"`
}

// SteerCaseRequest specifies how a manager intervenes on an in-progress Case before a Decision card is reached.
type SteerCaseRequest struct {
	CaseID       string `json:"case_id"`
	SeatID       string `json:"seat_id,omitempty"`
	SessionID    string `json:"session_id,omitempty"`
	Action       string `json:"action"` // "nudge" | "interrupt" | "interrupt_and_steer"
	Directive    string `json:"directive,omitempty"`
	PinToDossier bool   `json:"pin_to_dossier,omitempty"`
}

// SteerCaseResult returns the recorded steering entry, interrupted run count, and updated HillState.
type SteerCaseResult struct {
	Entry            CaseSteeringEntry  `json:"entry"`
	InterruptedCount int                `json:"interrupted_count"`
	ResultingState   caseflow.HillState `json:"resulting_state"`
}

func (s *Service) registerActiveRun(parent context.Context, info ActiveRunInfo) (context.Context, func()) {
	if info.StartedAt == "" {
		info.StartedAt = time.Now().UTC().Format(time.RFC3339)
	}
	runCtx, cancel := context.WithCancel(parent)
	s.activeRunsMu.Lock()
	s.activeRuns[info.RunID] = activeRunEntry{info: info, cancel: cancel}
	s.activeRunsMu.Unlock()

	cleanup := func() {
		cancel()
		s.activeRunsMu.Lock()
		delete(s.activeRuns, info.RunID)
		s.activeRunsMu.Unlock()
	}
	return runCtx, cleanup
}

// ListActiveRuns returns live in-flight runs visible to readerZone.
func (s *Service) ListActiveRuns(readerZone zone.Zone) []ActiveRunInfo {
	s.activeRunsMu.Lock()
	defer s.activeRunsMu.Unlock()

	out := make([]ActiveRunInfo, 0, len(s.activeRuns))
	for _, ent := range s.activeRuns {
		if readerZone == zone.Open && ent.info.Zone != zone.Open {
			continue
		}
		out = append(out, ent.info)
	}
	slices.SortFunc(out, func(a, b ActiveRunInfo) int {
		if a.CaseID != b.CaseID {
			return strings.Compare(a.CaseID, b.CaseID)
		}
		return strings.Compare(a.RunID, b.RunID)
	})
	return out
}

func defaultCaseSessionID(caseID string) string {
	clean := nonSessionChars.ReplaceAllString(strings.TrimSpace(caseID), "-")
	clean = strings.Trim(clean, "-")
	if clean == "" {
		clean = "case"
	}
	res := "case-" + clean
	if len(res) > 64 {
		res = res[:64]
	}
	return res
}

// SteerCase performs pre-decision mid-flight steering or immediate execution interruption on a Case:
//   - "nudge": records a high-priority steering directive injected into subsequent Case turns and consults the Seat.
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

	rawSess := strings.TrimSpace(req.SessionID)
	if rawSess == "" {
		rawSess = defaultCaseSessionID(c.ID)
	}
	sessID, err := normalizeSeatSessionID(rawSess)
	if err != nil {
		return SteerCaseResult{}, err
	}

	seatID := strings.TrimSpace(req.SeatID)
	var chosenSeat archetype.Seat
	var hasSeat bool
	if seatID != "" {
		seats, sErr := s.ListSeats(ctx, zone.Secure)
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

	if action == "interrupt" || action == "interrupt_and_steer" {
		s.activeRunsMu.Lock()
		toStop := make([]activeRunEntry, 0)
		for _, ent := range s.activeRuns {
			if ent.info.CaseID == c.ID {
				toStop = append(toStop, ent)
			}
		}
		s.activeRunsMu.Unlock()

		for _, ent := range toStop {
			interruptedIDs = append(interruptedIDs, ent.info.RunID)
			ent.cancel()
			if len(s.delegates) > 0 {
				if del, ok := s.delegates[ent.info.Delegate]; ok && del != nil {
					_ = del.Interrupt(ctx, ent.info.RunID)
				}
			}
		}
		slices.Sort(interruptedIDs)

		if c.State != caseflow.Coordinating {
			nextState = caseflow.Coordinating
			reason := "manager mid-flight steering interrupt"
			if directive != "" {
				reason += ": " + directive
			}
			mvBytes, _ := json.Marshal(hillMovedPayload{
				From:   prevState,
				To:     nextState,
				Reason: reason,
			})
			if _, err := s.store.AppendCase(ctx, c.ID, ledger.Event{
				Type:   ledger.HillMoved,
				CaseID: c.ID,
				Zone:   c.Zone,
				Actor:  ledger.Actor{Kind: "manager", ID: "steer"},
				Data:   mvBytes,
			}); err != nil {
				return SteerCaseResult{}, err
			}
		}
	}

	steerID := newRandomInquiryID("steer_" + c.ID)
	pinned := false
	if req.PinToDossier && hasSeat && directive != "" && s.dossiers != nil {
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

	var agentAck string
	ackSource := "queued_directive"
	if action == "interrupt" && directive == "" {
		ackSource = "interrupt_halt"
		if len(interruptedIDs) > 0 {
			agentAck = fmt.Sprintf("실행 중이던 작업 %d건(%s)에 즉시 중단 신호(SIGTERM)를 전달하고 케이스를 조율(coordinating) 상태로 전환했습니다.",
				len(interruptedIDs), strings.Join(interruptedIDs, ", "))
		} else {
			agentAck = "케이스 자동 진행을 일시 정지하고 관리자 조율(coordinating) 상태로 전환했습니다."
		}
	} else if hasSeat && directive != "" {
		askPrompt := fmt.Sprintf("[케이스 %s (%s) 관리자 실시간 방향 교정 지시]\n지시 사항: %s\n위 지시를 다음 조사 및 구현에서 어떻게 반영할지 핵심만 간결히 답하세요.",
			c.ID, c.Goal, directive)
		if inq, aErr := s.AskSeatDirectly(ctx, zone.Secure, chosenSeat.SeatID, sessID, askPrompt); aErr == nil {
			if inq.Source == "delegate_consult" {
				agentAck = inq.Answer
				ackSource = "delegate_consult"
			} else {
				agentAck = fmt.Sprintf("[%s 지시 접수 완료] 다음 조사 및 태스크 실행 프롬프트 최상단에 본 교정 지시가 자동 주입됩니다.", chosenSeat.SeatID)
				ackSource = "queued_directive"
			}
		}
	} else if directive != "" {
		agentAck = "케이스 공통 스티어링 지시로 등록되었습니다. 이후 이 케이스를 수행하는 모든 에이전트 프롬프트 최상단에 자동 주입됩니다."
	}

	entry := CaseSteeringEntry{
		SteerID:           steerID,
		CaseID:            c.ID,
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
	}
	if err := s.appendCaseSteeringEntry(entry); err != nil {
		return SteerCaseResult{}, err
	}

	return SteerCaseResult{
		Entry:            entry,
		InterruptedCount: len(interruptedIDs),
		ResultingState:   nextState,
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
	if readerZone == zone.Open && c.Zone != zone.Open {
		return nil, nil
	}
	return s.readCaseSteeringEntries(c.Zone, c.ID), nil
}

// FormatCaseSteeringPrompt formats active manager steering directives for caseID so InvestigateCase
// and ExecutePact automatically enforce them on subsequent agent turns within compatible zones.
func (s *Service) FormatCaseSteeringPrompt(caseID string, targetZone zone.Zone) string {
	var entries []CaseSteeringEntry
	if targetZone == zone.Secure {
		entries = append(entries, s.readCaseSteeringEntries(zone.Open, caseID)...)
		entries = append(entries, s.readCaseSteeringEntries(zone.Secure, caseID)...)
	} else {
		entries = s.readCaseSteeringEntries(zone.Open, caseID)
	}
	var lines []string
	for _, e := range entries {
		d := strings.TrimSpace(e.Directive)
		if d == "" {
			continue
		}
		if e.SeatID != "" {
			lines = append(lines, fmt.Sprintf("- [%s 대상 지시] %s", e.SeatID, d))
		} else {
			lines = append(lines, "- "+d)
		}
	}
	if len(lines) == 0 {
		return ""
	}
	if len(lines) > 8 {
		lines = lines[len(lines)-8:]
	}
	return "[관리자 실시간 방향 교정 지시 - 최우선 준수]\n" + strings.Join(lines, "\n")
}

func (s *Service) caseSteeringFilePath(z zone.Zone, caseID string) string {
	return filepath.Join(s.stateRoot, "case-steering", string(z), sanitizeSeatFilename(caseID)+".jsonl")
}

func (s *Service) appendCaseSteeringEntry(entry CaseSteeringEntry) error {
	s.inquiryMu.Lock()
	defer s.inquiryMu.Unlock()

	memKey := string(entry.Zone) + "/" + entry.CaseID
	if s.stateRoot == "" {
		s.memCaseSteering[memKey] = append(s.memCaseSteering[memKey], entry)
		return nil
	}
	p := s.caseSteeringFilePath(entry.Zone, entry.CaseID)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	line, err := json.Marshal(entry)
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

	memKey := string(z) + "/" + caseID
	if s.stateRoot == "" {
		return slices.Clone(s.memCaseSteering[memKey])
	}
	p := s.caseSteeringFilePath(z, caseID)
	f, err := os.Open(p)
	if err != nil {
		return nil
	}
	defer f.Close()

	var out []CaseSteeringEntry
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var item CaseSteeringEntry
		if json.Unmarshal([]byte(line), &item) == nil && item.CaseID != "" {
			out = append(out, item)
		}
	}
	return out
}
