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

func TestBuildReplayUICommandsPreservesOrderAndStripsSecrets(t *testing.T) {
	secrets := []string{"super-runtime-secret-value-999"}
	raw := []UICommand{
		{CommandID: "c1", Type: UICmdNavigate, Path: "/releases/new"},
		{CommandID: "c2", Type: UICmdFill, Fields: map[string]string{
			"#new-rel-version": "v0.10.105",
			"#api-key-input":   "should-be-dropped-by-selector",
			"#new-rel-notes":   "contains super-runtime-secret-value-999 inside",
			"#new-rel-token":   "should-be-dropped-token-selector",
			"#new-rel-branch":  "release/v0.10.105",
		}},
		{CommandID: "c3", Type: UICmdFill, Selector: "#new-rel-auto-merge", Value: "true"},
		{CommandID: "c4", Type: UICmdFill, Selector: "#new-rel-desc", Value: "ghp_1234567890abcdef1234567890abcdef"},
		{CommandID: "c5", Type: UICmdFill, Selector: "#new-rel-auth", Value: "Bearer eyJhbGciOiJIUzI1NiJ9.abcdef123456"},
		{CommandID: "", Type: UICmdDiagram, Message: "graph TD; A-->B;"},
		{CommandID: "c6", Type: UICmdNotify, Message: "done"},
		{CommandID: "c7", Type: UICmdHighlight, Selector: "#submit-new-release", Message: "Check super-runtime-secret-value-999"},
	}
	replay := buildReplayUICommands(raw, secrets)
	if len(replay) != 4 {
		t.Fatalf("expected 4 replay commands (navigate, fill, fill, highlight), got %d: %+v", len(replay), replay)
	}
	if replay[0].Type != UICmdNavigate || replay[0].Path != "/releases/new" || replay[0].CommandID != "" {
		t.Fatalf("unexpected replay[0]: %+v", replay[0])
	}
	if replay[1].Type != UICmdFill || replay[1].CommandID != "" {
		t.Fatalf("unexpected replay[1]: %+v", replay[1])
	}
	if len(replay[1].Fields) != 2 || replay[1].Fields["#new-rel-version"] != "v0.10.105" || replay[1].Fields["#new-rel-branch"] != "release/v0.10.105" {
		t.Fatalf("expected only safe fields preserved, got %+v", replay[1].Fields)
	}
	if replay[2].Type != UICmdFill || replay[2].Selector != "#new-rel-auto-merge" || replay[2].Value != "true" || replay[2].CommandID != "" {
		t.Fatalf("unexpected replay[2]: %+v", replay[2])
	}
	if replay[3].Type != UICmdHighlight || replay[3].Selector != "#submit-new-release" || strings.Contains(replay[3].Message, "super-runtime-secret-value-999") {
		t.Fatalf("unexpected replay[3]: %+v", replay[3])
	}
	// Bare navigate or sensitive-only fills produce nil replay list.
	if got := buildReplayUICommands([]UICommand{
		{CommandID: "n1", Type: UICmdNavigate, Path: "/releases"},
		{CommandID: "f1", Type: UICmdFill, Selector: "#setup-unlock-token", Value: "nerv_sec_1234567890abcdef"},
	}, secrets); got != nil {
		t.Fatalf("expected nil replay when no safe actionable commands remain, got %+v", got)
	}
}

func TestGuideReplayPersistsAcrossSuccessPartialAndUnconfirmedWithoutAutoExec(t *testing.T) {
	s := new(Service)
	col := &uiCommandCollector{live: true, onAdd: func(seq int, cmds []UICommand) {
		switch seq {
		case 1:
			// First call: navigate + fill -> ack success
			s.AcknowledgeGuide(GuideResult{CommandID: cmds[0].CommandID, Status: "success"})
			s.AcknowledgeGuide(GuideResult{CommandID: cmds[1].CommandID, Status: "success", Fields: []string{"success", "success"}})
		case 2:
			// Second call: partial failure (one field missing, one success)
			s.AcknowledgeGuide(GuideResult{CommandID: cmds[0].CommandID, Status: "partial", Fields: []string{"missing", "success"}})
		case 3:
			// Third call: unconfirmed (no ack sent)
		}
	}}
	ctx := withUICommandCollector(t.Context(), col)
	// Call 1: success
	r1, err := s.mcpUIGuide(ctx, json.RawMessage(`{"commands":[{"type":"navigate","path":"/releases/new"},{"type":"fill","fields":{"#new-rel-version":"v0.10.105","#new-rel-branch":"release/v0.10.105"}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if res := r1.(map[string]any)["results"].([]GuideResult); res[0].Status != "success" || res[1].Status != "success" {
		t.Fatalf("call 1 expected success, got %+v", res)
	}
	// Call 2: partial
	r2, err := s.mcpUIGuide(ctx, json.RawMessage(`{"commands":[{"type":"fill","fields":{"#new-rel-case-chips":"CASE-1125","#new-rel-missing":"x"}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if res := r2.(map[string]any)["results"].([]GuideResult); res[0].Status != "partial" {
		t.Fatalf("call 2 expected partial, got %+v", res)
	}
	// Call 3: unconfirmed (cancelled context immediately so dispatchGuide does not wait 20s)
	shortCtx, cancel := context.WithCancel(ctx)
	cancel()
	r3, err := s.mcpUIGuide(shortCtx, json.RawMessage(`{"commands":[{"type":"fill","selector":"#new-rel-auto-merge","value":"true"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if res := r3.(map[string]any)["results"].([]GuideResult); res[0].Status != "unconfirmed" {
		t.Fatalf("call 3 expected unconfirmed, got %+v", res)
	}
	// Also render a diagram (CommandID == "")
	if _, err := s.mcpRenderDiagram(ctx, json.RawMessage(`{"title":"flow","mermaid":"graph LR; A-->B"}`)); err != nil {
		t.Fatal(err)
	}

	// Simulate seat_ask.go separation of UICommands (auto-exec / non-live) vs ReplayUICommands (manual replay)
	snap := col.snapshot()
	var autoUICommands []UICommand
	for _, cmd := range snap {
		if cmd.CommandID == "" {
			autoUICommands = append(autoUICommands, cmd)
		}
	}
	replay := buildReplayUICommands(snap, nil)

	if len(autoUICommands) != 1 || autoUICommands[0].Type != UICmdDiagram {
		t.Fatalf("live commands leaked into auto UICommands: %+v", autoUICommands)
	}
	if len(replay) != 4 {
		t.Fatalf("expected 4 ordered replay commands across all 3 calls, got %d: %+v", len(replay), replay)
	}
	if replay[0].Type != UICmdNavigate || replay[0].Path != "/releases/new" ||
		replay[1].Type != UICmdFill || replay[1].Fields["#new-rel-version"] != "v0.10.105" ||
		replay[2].Type != UICmdFill || replay[2].Fields["#new-rel-case-chips"] != "CASE-1125" ||
		replay[3].Type != UICmdFill || replay[3].Selector != "#new-rel-auto-merge" || replay[3].Value != "true" {
		t.Fatalf("replay order or values corrupted: %+v", replay)
	}
	for i, c := range replay {
		if c.CommandID != "" {
			t.Fatalf("replay[%d] retained CommandID %q", i, c.CommandID)
		}
	}
}

func TestGuideConsoleWalkthrough(t *testing.T) {
	s := new(Service)
	res, err := s.mcpSystemGuide(t.Context(), json.RawMessage(`{"topic":"ui"}`))
	if err != nil {
		t.Fatal(err)
	}
	guide := res.(map[string]any)
	actions := guide["actions"].(map[string]guideAction)
	ui := guide["topic_docs"].(map[string]string)["WEB_UI.md"]
	for _, marker := range []string{"#companion-workloads-panel", "LaneCarousel", "wiki_targets", ".rel-backmerge-panel", "#dock-seat", ".md-code-copy-btn"} {
		if !strings.Contains(ui, marker) {
			t.Errorf("missing from embedded UI excerpt: %s", marker)
		}
	}
	for _, id := range []string{"dashboard.workloads", "dashboard.reorder", "dashboard.resetOrder", "case.kanban", "release.backmerge", "dock.companion"} {
		a := actions[id]
		if a.Ko == "" || a.En == "" || !strings.Contains(guide["guide"].(string), id) {
			t.Errorf("missing bilingual action or walkthrough: %s", id)
		}
	}
	col := new(uiCommandCollector)
	ctx := withUICommandCollector(t.Context(), col)
	_, err = s.mcpUIGuide(ctx, json.RawMessage(`{"commands":[{"type":"highlight","action_id":"release.backmerge","target_id":"REL/42"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	cmd := col.snapshot()[0]
	if cmd.Path != "/releases/REL%2F42" || cmd.Selector != ".rel-backmerge-panel .rel-bm-heading" || cmd.LabelKey != "releases.bm.title" {
		t.Fatal(cmd)
	}
	for _, bad := range []string{`{"type":"highlight","action_id":"release.backmerge"}`, `{"type":"highlight","action_id":"release.backmerge","target_id":"REL-42","stage_id":"prod"}`, `{"type":"fill","action_id":"dashboard.reorder","value":"x"}`} {
		if _, err := s.mcpUIGuide(ctx, json.RawMessage(`{"commands":[`+bad+`]}`)); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}
