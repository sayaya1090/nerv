package app

import (
	"testing"

	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestStreamedChecklistCompletesOriginalSteps(t *testing.T) {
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
	steps, snapshot := extractTodoUpdate("- [ ] superseded\n" + `{"todos":[{"id":"native","content":"2. 검증","status":"pending"}]}` + "\n- [x] 검증")
	if !snapshot || len(steps) != 1 || steps[0].StepID != "native" || unfinishedTodoReason(steps) != "" {
		t.Fatalf("final report reverted the streamed completion: %+v", steps)
	}
}
