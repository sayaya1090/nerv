package app

import (
	"context"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestAssignmentMCP(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	store, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := NewService(store, nil)
	c, err := s.OpenCase(ctx, "case-one", "review deployment", zone.Secure, 10, 1)
	if err != nil {
		t.Fatal(err)
	}
	g := peerGroup{svc: s, c: c, owner: archetype.Seat{SeatID: "worker", Zone: c.Zone}, session: "session", step: "case_solve", runID: "run", cell: port.Cell{Path: t.TempDir()}, request: "review"}
	_, err = s.SaveCaseSteps(c.ID, c.Zone, []CaseStep{{StepID: "verify", Title: "check docs", Status: "pending"}})
	if err != nil {
		t.Fatal(err)
	}
	assignment, err := g.tool(ctx, "get_assignment", nil)
	if err != nil || assignment.(map[string]any)["workdir"] != g.cell.Path || assignment.(map[string]any)["session"] != g.session {
		t.Fatalf("%v %v", assignment, err)
	}
	s.WithProjects(map[string]delivery.Project{
		"rust":  {RepoID: "lib", VerificationInstructions: "cargo test", VerificationRunners: []string{"cargo-test"}},
		"web":   {RepoID: "web", VerificationInstructions: "npm test"},
		"other": {RepoID: "lib", WorkspaceID: "other", VerificationInstructions: "other"},
		"open":  {RepoID: "lib", Zone: zone.Open, VerificationInstructions: "open"},
	})
	g.cell.RepoID, g.cell.RepoBacked = "lib", true
	result, err := g.assignment(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if ids, _ := result.(map[string]any)["verification_runners"].([]string); len(ids) != 1 || ids[0] != "cargo-test" {
		t.Fatalf("assignment runners: %v", ids)
	}
	checks, _ := result.(map[string]any)["verification_instructions"].([]string)
	if len(checks) != 1 || checks[0] != "cargo test" {
		t.Fatalf("instructions: %v", checks)
	}
	report := []byte(`{"key":"r","todo_id":"verify","report":"**test evidence**"}`)
	for range 2 {
		if _, err := g.tool(ctx, "submit_result", report); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := g.tool(ctx, "submit_result", []byte(`{"key":"r","report":"changed"}`)); err == nil {
		t.Fatal("accepted conflicting receipt")
	}
	if _, err := g.tool(ctx, "submit_result", []byte(`{"key":"r2","todo_id":"unknown","report":"test"}`)); err == nil {
		t.Fatal("accepted wrong Todo")
	}
	fresh, events, err := s.LoadCaseWithEvents(ctx, c.ID)
	if err != nil || fresh.State != c.State || len(AssignmentResults(events)) != 1 || unfinishedTodoReason(s.ListCaseSteps(c.ID, c.Zone, c.Zone)) == "" {
		t.Fatalf("invalid result projection: %v", err)
	}
	if _, _, err := g.record(ctx, PeerWork{ID: "handoff", ChildCase: "child", TodoID: "verify", Status: "returned", Result: "ok"}, ""); err != nil {
		t.Fatal(err)
	}
	handoffs, err := g.tool(ctx, "list_handoffs", nil)
	if err != nil || len(handoffs.([]PeerWork)) != 1 || handoffs.([]PeerWork)[0].Result != "ok" {
		t.Fatalf("%+v %v", handoffs, err)
	}

	notify := make(chan struct{}, 1)
	s.AddRuntimeNotifyHook(func(zone.Zone) {
		select {
		case notify <- struct{}{}:
		default:
		}
	})
	for _, freeText := range []bool{true, false} {
		got := make(chan string, 1)
		go func() {
			answer, err := g.tool(ctx, "ask_operator", []byte(`{"question":"Which release?","options":["stable"]}`))
			if err != nil {
				got <- err.Error()
				return
			}
			got <- answer.(map[string]string)["answer"]
		}()
		var id string
		for id == "" {
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-notify:
			}
			state, err := s.LoadCase(ctx, c.ID)
			if err != nil {
				t.Fatal(err)
			}
			for _, d := range state.Decisions {
				if !d.Resolved && d.NativeQuestion != nil && d.NativeQuestion.SessionID == g.session && d.NativeQuestion.StepID == g.step {
					id = d.DecisionID
					break
				}
			}
		}
		want := "stable"
		if freeText {
			want = "wait for QA"
			err = s.AnswerNativeQuestion(ctx, c.ID, id, want)
		} else {
			err = s.ResolveDecision(ctx, c.ID, id, "answer_1")
		}
		if err != nil {
			t.Fatal(err)
		}
		select {
		case reply := <-got:
			if reply != want {
				t.Fatalf("reply %q", reply)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
}
