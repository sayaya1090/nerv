package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestGuideAcknowledgement(t *testing.T) {
	s := new(Service)
	col := &uiCommandCollector{live: true, onAdd: func(seq int, cmds []UICommand) {
		if cmds[0].Path != "/companions/UI%2FUX/edit" || cmds[0].Value != "private draft" {
			t.Fatal("binding or draft not delivered")
		}
		s.AcknowledgeGuide(GuideResult{CommandID: "wrong", Status: "success"})
		s.AcknowledgeGuide(GuideResult{CommandID: cmds[0].CommandID, Status: "private draft"})
		s.AcknowledgeGuide(GuideResult{CommandID: cmds[1].CommandID, Status: "partial", Fields: []string{"success", "missing"}})
		s.AcknowledgeGuide(GuideResult{CommandID: cmds[0].CommandID, Status: "success", Fields: []string{"success"}, Locale: "en", Label: "private draft"})
	}}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	res, err := s.mcpUIGuide(withUICommandCollector(ctx, col), json.RawMessage(`{"commands":[{"type":"fill","action_id":"companion.instructions","target_id":"UI/UX","value":"private draft"},{"type":"fill","fields":{".b":"private draft",".a":"a"}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(res)
	if strings.Contains(string(b), "private draft") {
		t.Fatal("raw value echoed")
	}
	m := res.(map[string]any)
	r := m["results"].([]GuideResult)
	if m["queued"] != 2 || r[0].Status != "success" || r[0].Label != guideActions["companion.instructions"].En || r[1].Status != "partial" || m["commands"].([]UICommand)[1].FieldOrder[0] != ".a" {
		t.Fatalf("unexpected acknowledgements %v", r)
	}
	s.guidePending.Range(func(_, _ any) bool { t.Fatal("leaked guide"); return false })
}

func TestGuideWorkflowScope(t *testing.T) {
	s := new(Service)
	col := new(uiCommandCollector)
	_, err := s.mcpUIGuide(withUICommandCollector(t.Context(), col), json.RawMessage(`{"commands":[{"type":"highlight","action_id":"release.rerun","target_id":"REL-42","stage_id":"staging","milestone_id":"m1_unit"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	cmd := col.snapshot()[0]
	if cmd.Path != "/releases/REL-42" || cmd.StageID != "staging" || cmd.MilestoneID != "m1_unit" || cmd.LabelKey != "releases.rerunWorkflow" {
		t.Fatal("lost workflow scope")
	}
}

func TestGuideUnconfirmedAndInvalidTargets(t *testing.T) {
	s := new(Service)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	m := s.dispatchGuide(withUICommandCollector(ctx, &uiCommandCollector{live: true}), []UICommand{{Type: UICmdNotify}})
	if m["results"].([]GuideResult)[0].Status != "unconfirmed" {
		t.Fatal("missing ack must not succeed")
	}
	for _, cmd := range []string{`{"type":"navigate","path":"//example.com"}`, `{"type":"highlight","action_id":"release.deploy","target_id":"REL-1"}`, `{"type":"highlight","action_id":"unknown"}`, `{"type":"highlight","action_id":"release.deploy","target_id":"REL-42","stage_id":"staging","milestone_id":"m1_unit"}`, `{"type":"fill","action_id":"release.deploy","target_id":"REL-1","stage_id":"stage"}`, `{"type":"fill","action_id":"companion.instructions"}`} {
		if _, err := s.mcpUIGuide(t.Context(), json.RawMessage(`{"commands":[`+cmd+`]}`)); err == nil {
			t.Errorf("accepted %s", cmd)
		}
	}
}
