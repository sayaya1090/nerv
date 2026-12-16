package a2a

import (
	"strings"
	"testing"
)

func TestValidateAgentCardAndTaskHelpers(t *testing.T) {
	t.Parallel()
	if err := ValidateAgentCard(AgentCard{}); err == nil {
		t.Fatal("expected error for empty AgentCard")
	}
	if err := ValidateAgentCard(AgentCard{Name: "agent-1"}); err == nil {
		t.Fatal("expected error for missing URL")
	}
	if err := ValidateAgentCard(AgentCard{Name: "agent-1", URL: "http://127.0.0.1:9500/a2a"}); err != nil {
		t.Fatalf("unexpected error for valid card: %v", err)
	}

	if !StateCompleted.Terminal() || !StateCanceled.Terminal() || !StateFailed.Terminal() || !StateRejected.Terminal() {
		t.Fatal("expected terminal states to return Terminal() == true")
	}
	if StateSubmitted.Terminal() || StateWorking.Terminal() || StateInputRequired.Terminal() {
		t.Fatal("expected non-terminal states to return Terminal() == false")
	}

	msg := TextMessage("agent", "hello")
	if ExtractText(msg.Parts) != "hello" {
		t.Fatalf("ExtractText = %q", ExtractText(msg.Parts))
	}
	dp := DataPart(map[string]any{"k": "v"})
	if dp.Kind != "data" || dp.Data["k"] != "v" {
		t.Fatalf("unexpected DataPart: %+v", dp)
	}

	taskWithMsg := Task{ID: "t1", Status: TaskStatus{State: StateInputRequired, Message: &msg}}
	if ExtractTaskText(taskWithMsg) != "hello" {
		t.Fatalf("ExtractTaskText(status msg) = %q", ExtractTaskText(taskWithMsg))
	}
	taskWithArt := Task{
		ID:     "t2",
		Status: TaskStatus{State: StateCompleted, Message: &msg},
		Artifacts: []Artifact{
			{ArtifactID: "a1", Parts: []Part{TextPart("part1")}},
			{ArtifactID: "a2", Parts: []Part{TextPart("part2")}},
		},
	}
	if got := ExtractTaskText(taskWithArt); got != "part1\npart2" {
		t.Fatalf("ExtractTaskText(artifacts) = %q", got)
	}

	rpcErr := &RPCError{Code: ErrCodeTaskNotFound, Message: "missing"}
	if !strings.Contains(rpcErr.Error(), "-32001") || !strings.Contains(rpcErr.Error(), "missing") {
		t.Fatalf("unexpected RPCError.Error(): %q", rpcErr.Error())
	}
}
