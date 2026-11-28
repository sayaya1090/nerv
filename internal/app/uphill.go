package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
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

// InvestigateRequest drives a read-only Uphill investigation turn with automatic RoleDossier recall.
type InvestigateRequest struct {
	CaseID      string
	SeatID      string
	Question    string
	HubInputs   []string
	BaseRef     string
	EvidenceRef string // when non-empty, marks reproduction evidence secured on the Case
	CostUSD     float64
}

// InvestigateResult reports the outcome, recalled memory tokens, and resulting HillState of an Uphill turn.
type InvestigateResult struct {
	CaseID             string             `json:"case_id"`
	SeatID             string             `json:"seat_id"`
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
	if s.cells == nil || len(s.delegates) == 0 {
		return InvestigateResult{}, ErrEngineNotConfigured
	}
	c, err := s.LoadCase(ctx, req.CaseID)
	if err != nil {
		return InvestigateResult{}, err
	}
	if c.State != caseflow.Investigating && c.State != caseflow.AtRisk && c.State != caseflow.Coordinating {
		return InvestigateResult{}, fmt.Errorf("%w: current state is %s", ErrNotInUphillState, c.State)
	}
	seats, err := s.ListSeats(ctx, zone.Secure)
	if err != nil {
		return InvestigateResult{}, err
	}
	seat, ok := seats[req.SeatID]
	if !ok {
		return InvestigateResult{}, fmt.Errorf("seat %q is not provisioned", req.SeatID)
	}
	if seat.Zone == zone.Secure && c.Zone == zone.Open {
		return InvestigateResult{}, errors.New("cannot run secure seat inside an open-zone case")
	}
	del, ok := s.delegates[seat.Delegate]
	if !ok {
		return InvestigateResult{}, fmt.Errorf("delegate %q is not registered", seat.Delegate)
	}

	var recall dossier.RecallBundle
	if s.dossiers != nil {
		if dos, dErr := s.dossiers.LoadDossier(ctx, seat.SeatID, seat.Zone); dErr == nil && dos != nil {
			recall = dos.Recall(c.Goal + " " + req.Question)
		}
	}

	workCell, err := s.createWorkCellForSeat(ctx, seat, req.CaseID, "uphill", seat.Zone, req.BaseRef)
	if err != nil {
		return InvestigateResult{}, err
	}
	defer func() { _ = s.cells.Cleanup(ctx, workCell) }()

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

	prompt := fmt.Sprintf("Uphill Investigation for Case %s (%s)\nQuestion: %s", c.ID, c.Goal, req.Question)
	if recall.FormattedPrompt != "" {
		prompt += "\n\n" + recall.FormattedPrompt
	}

	out, err := del.Consult(ctx, port.ConsultRequest{
		RunID:   fmt.Sprintf("%s-uphill-%s-%x", c.ID, seat.SeatID, time.Now().UTC().UnixNano()),
		Workdir: workCell.Path,
		Zone:    seat.Zone,
		Prompt:  prompt,
	})
	if err != nil {
		return InvestigateResult{}, err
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

	spentMin := int((out.DurationMS + 59999) / 60000)
	if spentMin < 1 {
		spentMin = 1
	}
	nextState := c.RecordSpend(spentMin, req.CostUSD)
	if nextState != prevState {
		if nextState == caseflow.BlockedOnDecision {
			dec := caseflow.DecisionItem{
				DecisionID:       fmt.Sprintf("dec_budget_%s", c.ID),
				CaseID:           c.ID,
				Kind:             caseflow.KindBudgetTripped,
				BlockingCase:     true,
				Headline:         fmt.Sprintf("케이스 %s 오르막 조사 예산(Appetite) 100%% 소진", c.ID),
				BlockingImpact:   "서킷 브레이커 발동 — 관리자 연장 또는 중단 결정 대기",
				TriedAndEvidence: []string{fmt.Sprintf("누적 소요 %d/%d분", c.Appetite.SpentMinutes, c.Appetite.MaxMinutes)},
				Options: []caseflow.DecisionOption{
					{OptionID: "extend_15m", Label: "(권장) 15분 예산 연장 후 조사 재개", ExpectedOutcome: "직전 오르막 단계 복귀", Risk: "추가 시간 소모"},
				},
				SystemActions:  []string{"defer", "abort_case"},
				Recommendation: "extend_15m",
			}
			decBytes, _ := json.Marshal(dec)
			_, _ = s.store.AppendCase(ctx, c.ID, ledger.Event{
				Type: ledger.DecisionRequested, CaseID: c.ID, Zone: c.Zone,
				Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: decBytes,
			})
		}
		mvBytes, _ := json.Marshal(hillMovedPayload{
			From: prevState, To: nextState, ResumeTarget: c.ResumeTarget, Reason: "uphill investigation spend update",
		})
		if _, err := s.store.AppendCase(ctx, c.ID, ledger.Event{
			Type: ledger.HillMoved, CaseID: c.ID, Zone: c.Zone,
			Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: mvBytes,
		}); err != nil {
			return InvestigateResult{}, err
		}
	}

	return InvestigateResult{
		CaseID:             c.ID,
		SeatID:             seat.SeatID,
		Findings:           out.Text,
		RecalledTokens:     recall.TokensUsed,
		CitedPrinciples:    recall.CitedPrincipleIDs,
		ResultingHillState: nextState,
	}, nil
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
	dos, err := s.dossiers.LoadDossier(ctx, seatID, z)
	if err != nil || dos == nil {
		return nil, fmt.Errorf("load dossier for %s (%s): %w", seatID, z, err)
	}
	prevRev := dos.DreamRevision
	prevArchived := len(dos.ArchivedPrinciples)
	if candidates == nil {
		candidates = dos.ExtractAutoDreamCandidates()
	}
	if err := dos.ConsolidateDream(candidates, supersedeIDs); err != nil {
		return nil, err
	}
	dos.Maturity.LastDreamAt = time.Now().UTC().Format(time.RFC3339)
	if err := s.dossiers.SaveDossier(ctx, dos); err != nil {
		return nil, err
	}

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
		"seat_id":        seatID,
		"prev_rev":       prevRev,
		"new_rev":        dos.DreamRevision,
		"promoted_ids":   promotedIDs,
		"superseded_ids": supIDs,
		"archived_ids":   archivedIDs,
	})
	if _, err := s.store.AppendGlobal(ctx, z, ledger.Event{
		Type: ledger.DreamConsolidated, Zone: z,
		Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: evBytes,
	}); err != nil {
		return nil, err
	}
	return dos, nil
}

// recordPostCaseLearning runs automatic post-case Reflection for every Seat that executed a task in p,
// enforcing strict Zone flow (never leaking secure text into an open Seat's Dossier!), propagating all
// ledger/storage errors, and auto-triggering Dream consolidation at DreamTriggerEpisodes (default 5).
func (s *Service) recordPostCaseLearning(
	ctx context.Context,
	p pact.Pact,
	order []string,
	taskByID map[string]pact.Task,
	seats map[string]archetype.Seat,
	citedBySeat map[string][]string,
	verifiedNotesByTask map[string]string,
) error {
	if s.dossiers == nil {
		return nil
	}
	type seatSummary struct {
		seat        archetype.Seat
		appliesWhen string
		lesson      string
		sourceZone  zone.Zone
		pubCount    int
	}
	var seatOrder []string
	bySeat := make(map[string]*seatSummary)

	for _, tid := range order {
		t := taskByID[tid]
		st, ok := seats[t.Seat]
		if !ok {
			continue
		}
		sum, exists := bySeat[st.SeatID]
		if !exists {
			sum = &seatSummary{
				seat:        st,
				appliesWhen: string(t.TaskClass),
				sourceZone:  t.Zone,
			}
			bySeat[st.SeatID] = sum
			seatOrder = append(seatOrder, st.SeatID)
		}
		sum.pubCount += len(t.PublishArtifacts)
		// Zone hygiene: only build lesson text from tasks matching <= seat.Zone!
		if t.Zone == st.Zone || st.Zone == zone.Secure {
			sum.sourceZone = st.Zone
			note := strings.TrimSpace(verifiedNotesByTask[tid])
			if note == "" {
				note = t.Handoff.AnswerAs
			}
			sum.lesson = fmt.Sprintf("[%s/%s] %s", t.TaskClass, t.Mode, note)
		}
	}

	for _, seatID := range seatOrder {
		sum := bySeat[seatID]
		dos, err := s.dossiers.LoadDossier(ctx, seatID, sum.seat.Zone)
		if err != nil {
			return err
		}
		if dos == nil {
			continue
		}
		dos.MarkCaseCompleted(citedBySeat[seatID], sum.pubCount)
		if sum.lesson != "" {
			ep := dossier.Episode{
				EpisodeID:   fmt.Sprintf("ep_%s_%s", p.CaseID, seatID),
				CaseID:      p.CaseID,
				SourceZone:  sum.sourceZone,
				Lesson:      sum.lesson,
				AppliesWhen: sum.appliesWhen,
			}
			if rErr := dos.RecordReflection(ep, false); rErr != nil {
				return rErr
			}
			refBytes, _ := json.Marshal(map[string]any{
				"seat_id":     seatID,
				"case_id":     p.CaseID,
				"source_zone": ep.SourceZone,
				"episode":     ep,
			})
			if _, err := s.store.AppendGlobal(ctx, sum.seat.Zone, ledger.Event{
				Type: ledger.ReflectionRecorded, CaseID: p.CaseID, Zone: sum.seat.Zone,
				Actor: ledger.Actor{Kind: "coordinator", ID: "nerv"}, Data: refBytes,
			}); err != nil {
				return err
			}
		}
		if err := s.dossiers.SaveDossier(ctx, dos); err != nil {
			return err
		}
		if dos.ShouldTriggerDream() {
			if _, err := s.RunDreamConsolidation(ctx, seatID, sum.seat.Zone, nil, nil); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Service) createWorkCellForSeat(ctx context.Context, seat archetype.Seat, caseID, taskID string, z zone.Zone, baseRef string) (port.Cell, error) {
	if rcp, ok := s.cells.(port.RepoCellProvider); ok && strings.TrimSpace(seat.RepoID) != "" {
		return rcp.CreateWorkCellForRepo(ctx, seat.RepoID, caseID, taskID, z, baseRef)
	}
	return s.cells.CreateWorkCell(ctx, caseID, taskID, z, baseRef)
}
