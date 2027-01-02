package web

import (
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"testing"
)

func TestDefectPriorityQueue(t *testing.T) {
	s := Server{caseExecManager: newCaseExecManager(t.Context(), nil)}
	s.seatRunning["ui"] = "active"
	enqueue := func(id string, priority bool, want int) {
		_, queued, position, ok := s.enqueueOrDispatchSolve(&caseflow.Case{ID: id, AssignedSeat: "ui"}, app.AutonomousSolveRequest{CaseID: id, Dispatch: app.CaseDispatch{Source: "dependencies", Priority: priority}})
		if position != want || ok != (want != 0) || queued != ok {
			t.Fatalf("%s queued %t position %d accepted %t", id, queued, position, ok)
		}
	}
	enqueue("regular", false, 1)
	enqueue("first", true, 1)
	enqueue("second", true, 2)
	enqueue("first", true, 0)
	if len(s.seatQueues["ui"]) != 3 || s.seatRunning["ui"] != "active" {
		t.Fatal("duplicate or preemption")
	}
	for i, id := range []string{"first", "second", "regular"} {
		if s.seatQueues["ui"][i].c.ID != id {
			t.Fatal(id)
		}
	}
}
