package app

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/ledger"
)

func TestExecutionGenerationRejectsReturningSeat(t *testing.T) {
	s, g, c := newTestPeerGroup(t, nil)
	ctx := t.Context()
	for _, seat := range []string{"replacement", c.AssignedSeat} {
		data, _ := json.Marshal(caseAssignedPayload{AssignedSeat: seat, AssignedSession: c.AssignedSession})
		if _, err := s.store.AppendCase(ctx, c.ID, ledger.Event{Type: ledger.CaseAssigned, Zone: c.Zone, CaseID: c.ID, Data: data}); err != nil {
			t.Fatal(err)
		}
	}
	fresh, err := s.LoadCase(ctx, c.ID)
	if err != nil || fresh.ExecutionGeneration == c.ExecutionGeneration || fresh.AssignedSeat != c.AssignedSeat {
		t.Fatalf("generation replay: %v %+v", err, fresh)
	}
	report := []byte(`{"key":"late","report":"verified"}`)
	if _, err := g.submitResult(ctx, report); !errors.Is(err, errResumeChanged) {
		t.Fatalf("late submission: %v", err)
	}
	g.c = fresh
	if _, err := g.submitResult(ctx, report); err != nil {
		t.Fatal(err)
	}
}

func TestExecutionHoldSurvivesTranslation(t *testing.T) {
	d := caseflow.DecisionItem{DecisionID: "decision", Kind: caseflow.KindAgentClarify, Resolved: true, SelectedOption: "answer_1", Options: []caseflow.DecisionOption{{OptionID: "answer_1", Label: "translated"}}}
	c := &caseflow.Case{State: caseflow.CellRunning, Decisions: map[string]caseflow.DecisionItem{d.DecisionID: d}}
	data, _ := json.Marshal(decisionResolvedPayload{DecisionID: d.DecisionID, Action: d.SelectedOption, ExecutionAction: "hold"})
	events := []ledger.Event{{Type: ledger.DecisionResolved, Data: data}}
	p := new(Service).CaseProgress(t.Context(), c, events)
	if p.Stage != caseflow.CellRunning || p.ExecutionState != "blocked" || p.Owner != "operator" {
		t.Fatalf("progress: %+v", p)
	}
	events = append(events, ledger.Event{Type: ledger.CaseRetryUpdated, Data: []byte(`{"resume":true}`)})
	if operatorHold(c, events) != "" {
		t.Fatal("explicit resume ignored")
	}
}
