package app

import (
	"encoding/json"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestStreamedChecklistCompletesOriginalSteps(t *testing.T) {
	t.Parallel()
	s := NewService(nil, nil)
	const id = "case-stream"
	_, finish := s.registerActiveRun(t.Context(), ActiveRunInfo{RunID: "stream", CaseID: id, Zone: zone.Secure})
	defer finish()
	get := func() []CaseStep { return s.ListCaseSteps(id, zone.Secure, zone.Secure) }
	s.UpdateActiveRunOutput("stream", "- [ ] 2.")
	if steps := get(); len(steps) != 0 {
		t.Fatalf("stored partial line: %+v", steps)
	}
	s.UpdateActiveRunOutput("stream", "검증\n- [ ] 검증 보고서 작성\n")
	steps := get()
	if len(steps) != 2 {
		t.Fatalf("expected two distinct steps: %+v", steps)
	}
	original := steps[0].StepID
	// Previously persisted fragments and duplicates must not block this case.
	steps = append(steps, CaseStep{StepID: "step_3", Title: "2.", Status: "pending"}, CaseStep{StepID: "step_4", Title: "검증", Status: "pending"})
	if _, err := s.SaveCaseSteps(id, zone.Secure, steps); err != nil {
		t.Fatal(err)
	}
	s.UpdateActiveRunOutput("stream", "- [x] 검증\n- [x] 검증 보고서")
	s.UpdateActiveRunOutput("stream", " 작성")
	if err := s.RecordCaseAgentOutput(zone.Secure, CaseAgentOutputEntry{RunID: "stream", CaseID: id, Zone: zone.Secure, Status: "completed", Excerpt: "검증을 마쳤습니다."}); err != nil {
		t.Fatal(err)
	}
	if steps = get(); len(steps) != 2 || steps[0].StepID != original || unfinishedTodoReason(steps) != "" {
		t.Fatalf("completion did not update original steps: %+v", steps)
	}
}

func TestNativeTodoEventBetweenTextDeltas(t *testing.T) {
	t.Parallel()
	var lines todoLineBuffer
	lines.feed("- [ ] 2.")
	event := `{"todos":[]}`
	if records := lines.feed(event); len(records) != 1 || records[0] != event {
		t.Fatalf("native event: %v", records)
	}
	if records := lines.feed("검증\n"); len(records) != 1 || records[0] != "- [ ] 2.검증" {
		t.Fatalf("text deltas: %v", records)
	}
}

func TestFinalReportPreservesCompletionAfterNativeSnapshot(t *testing.T) {
	t.Parallel()
	steps, snapshot := extractTodoUpdate("- [ ] superseded\n" + `{"todos":[{"id":"native","content":"2. 검증","status":"pending"}]}` + "\n- [x] 검증")
	if !snapshot || len(steps) != 1 || steps[0].StepID != "native" || unfinishedTodoReason(steps) != "" {
		t.Fatalf("final report reverted the streamed completion: %+v", steps)
	}
}

func TestPlanRevisionsAndScopedMCP(t *testing.T) {
	t.Parallel()
	s := NewService(nil, nil)
	s.stateRoot = t.TempDir()
	const id = "CASE-REV"
	save := func(text string) {
		s.maybeExtractAndSaveCaseSteps("r", id, zone.Secure, "case_solve", "seat", "session", text)
	}
	save(`{"plan":[{"step":"A"},{"step":"B"},{"step":"C"}]}`)
	first := s.ListCaseSteps(id, zone.Secure, zone.Secure)
	save(`{"plan":[{"step":"C"},{"step":"D"},{"step":"A"}]}`)
	active, history := s.CaseStepPlan(id, zone.Secure, zone.Secure)
	if len(active) != 3 || len(history) != 1 || history[0].StepID != first[1].StepID || active[0].StepID != first[2].StepID || active[2].StepID != first[0].StepID || active[1].StepID == first[1].StepID {
		t.Fatalf("plan identity: %+v / %+v", active, history)
	}
	g := peerGroup{svc: s, c: &caseflow.Case{ID: id, Zone: zone.Secure}, step: "case_solve", runID: "r"}
	_, end := s.registerActiveRun(t.Context(), ActiveRunInfo{RunID: "r", CaseID: id, Zone: zone.Secure})
	defer end()
	edit := func(rev string, items []mcpTodo) error {
		body, _ := json.Marshal(map[string]any{"revision": rev, "items": items})
		_, err := g.tool(t.Context(), "update_todos", body)
		return err
	}
	list, err := g.tool(t.Context(), "list_todos", nil)
	if err != nil {
		t.Fatal(err)
	}
	rev := list.(map[string]any)["revision"].(string)
	if err := edit(rev, []mcpTodo{{ID: active[0].StepID, Title: "renamed", Status: "done"}}); err != nil {
		t.Fatal(err)
	}
	if err := edit(rev, []mcpTodo{}); err == nil {
		t.Fatal("stale revision applied")
	}
	save("- [ ] B")
	current, history := s.CaseStepPlan(id, zone.Secure, zone.Secure)
	if len(current) != 1 || current[0].StepID != active[0].StepID || unfinishedTodoReason(current) != "" || len(history) != 3 {
		t.Fatalf("stale plan revived: %+v / %+v", current, history)
	}
	g.step = "unassigned"
	if _, err := g.tool(t.Context(), "list_todos", nil); err == nil {
		t.Fatal("missing parent fell back to whole plan")
	}
	if active, history := s.CaseStepPlan(id, zone.Open, zone.Secure); len(active)+len(history) != 0 {
		t.Fatal("cross-zone history")
	}
}

func TestAssignedStepMCPEditsOnlyOwnChecklist(t *testing.T) {
	t.Parallel()
	s := NewService(nil, nil)
	g := peerGroup{svc: s, c: &caseflow.Case{ID: "CASE-TEAM", Zone: zone.Secure}, owner: archetype.Seat{SeatID: "worker"}, session: "native", step: "parent"}
	_, err := s.SaveCaseSteps(g.c.ID, zone.Secure, []CaseStep{
		{StepID: "parent", Title: "implement", Status: "in_progress", AssignedSeat: "worker", AssignedSession: "native", Todos: []CaseStep{{StepID: "original", Title: "old", Status: "pending"}}},
		{StepID: "sibling", Title: "review", AssignedSeat: "reviewer"},
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := g.tool(t.Context(), "list_todos", nil)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{"revision": got.(map[string]any)["revision"], "items": []mcpTodo{{Title: "new", Status: "done"}}})
	if _, err := g.tool(t.Context(), "update_todos", body); err != nil {
		t.Fatal(err)
	}
	active, history := s.CaseStepPlan(g.c.ID, zone.Secure, zone.Secure)
	if len(active) != 2 || active[1].StepID != "sibling" || active[0].Status != "in_progress" || len(active[0].Todos) != 1 || unfinishedTodoReason(active[0].Todos) != "" || len(history) != 1 || history[0].ParentStepID != "parent" {
		t.Fatalf("unexpected scoped revision: %+v / %+v", active, history)
	}
	g.session = "different"
	if _, err := g.tool(t.Context(), "list_todos", nil); err == nil {
		t.Fatal("accepted a different session")
	}
}
