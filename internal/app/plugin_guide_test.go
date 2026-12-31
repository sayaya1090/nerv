package app

import (
	"context"
	"encoding/json"
	"sync"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/sdk/pluginmanifest"
)

type stubPluginGuideProvider struct {
	mu     sync.RWMutex
	guides map[string][]PluginGuideDescriptor // workspaceID -> descriptors
}

func (p *stubPluginGuideProvider) set(ws string, list []PluginGuideDescriptor) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.guides == nil {
		p.guides = map[string][]PluginGuideDescriptor{}
	}
	p.guides[ws] = list
}

func (p *stubPluginGuideProvider) ListPluginGuides(_ context.Context, workspaceID string) []PluginGuideDescriptor {
	p.mu.RLock()
	defer p.mu.RUnlock()
	list := p.guides[workspaceID]
	out := make([]PluginGuideDescriptor, len(list))
	copy(out, list)
	return out
}

func TestPluginGuideDiscoveryExecutionIsolationAndLifecycle(t *testing.T) {
	s := &Service{}
	seat := archetype.Seat{SeatID: "guide-seat", Zone: zone.Secure}
	wsACtx := WithMCPCallerScope(t.Context(), MCPCallerScope{WorkspaceID: "ws-a", Role: zone.RoleAdmin})
	wsBCtx := WithMCPCallerScope(t.Context(), MCPCallerScope{WorkspaceID: "ws-b", Role: zone.RoleAdmin})

	// 1. Uninstalled / no provider baseline: core nerv_system_guide & nerv_ui_guide work normally.
	sysRes, handled, err := s.handleSystemMCP(wsACtx, seat, "nerv_system_guide", json.RawMessage(`{"topic":"ui"}`))
	if err != nil || !handled {
		t.Fatalf("core nerv_system_guide failed: handled=%v err=%v", handled, err)
	}
	sysMap := sysRes.(map[string]any)
	if _, hasPlugin := sysMap["plugin_guides"]; hasPlugin {
		t.Fatalf("expected no plugin_guides when uninstalled, got %+v", sysMap["plugin_guides"])
	}
	if _, _, err := s.handleSystemMCP(wsACtx, seat, "nerv_ui_guide", json.RawMessage(`{"commands":[{"type":"attention","action_id":"ext-notes.summary","message":"hi"}]}`)); err == nil {
		t.Fatal("expected error for uninstalled plugin action")
	}

	// 2. Install & approve v1.0.0 in ws-a only; ws-b remains isolated.
	prov := &stubPluginGuideProvider{}
	v1 := PluginGuideDescriptor{
		ContractVersion: 1,
		PluginID:        "ext-notes",
		PluginVersion:   "1.0.0",
		WorkspaceID:     "ws-a",
		Route:           "/plugins/ext-notes",
		Actions: map[string]pluginmanifest.GuideActionSpec{
			"ext-notes.summary": {
				Ko: "노트 요약", En: "Notes Summary",
				Supports: []string{"highlight", "attention", "scroll"},
			},
			"ext-notes.editor": {
				Ko: "노트 입력", En: "Note Editor",
				Supports: []string{"attention", "fill"},
				Fields:   []string{"title", "note"},
			},
		},
		Tutorials: []pluginmanifest.GuideTutorial{{
			ID: "quickstart", TitleKo: "빠른 시작", TitleEn: "Quickstart",
			Steps: []pluginmanifest.GuideTutorialStep{{
				ActionID: "ext-notes.summary", Type: "attention",
				MessageKo: "요약을 확인하세요.", MessageEn: "Check the summary.",
			}},
		}},
	}
	prov.set("ws-a", []PluginGuideDescriptor{v1})
	s.SetPluginGuideProvider(prov)

	// ws-a discovers v1; ws-b does NOT.
	resA, _, err := s.handleSystemMCP(wsACtx, seat, "nerv_system_guide", json.RawMessage(`{"topic":"ui"}`))
	if err != nil {
		t.Fatal(err)
	}
	gotGuidesA, ok := resA.(map[string]any)["plugin_guides"].([]PluginGuideDescriptor)
	if !ok || len(gotGuidesA) != 1 || gotGuidesA[0].PluginVersion != "1.0.0" {
		t.Fatalf("expected v1.0.0 guide in ws-a, got %+v", resA.(map[string]any)["plugin_guides"])
	}
	resB, _, err := s.handleSystemMCP(wsBCtx, seat, "nerv_system_guide", json.RawMessage(`{"topic":"ui"}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, has := resB.(map[string]any)["plugin_guides"]; has {
		t.Fatalf("ws-b must not see ws-a plugin guides")
	}
	if _, _, err := s.handleSystemMCP(wsBCtx, seat, "nerv_ui_guide", json.RawMessage(`{"commands":[{"type":"attention","action_id":"ext-notes.summary","message":"hi"}]}`)); err == nil {
		t.Fatal("ws-b must not execute ws-a plugin guide action")
	}

	// Reject sensitive field and undeclared field in plugin fill.
	if _, _, err := s.handleSystemMCP(wsACtx, seat, "nerv_ui_guide", json.RawMessage(`{"commands":[{"type":"fill","action_id":"ext-notes.editor","fields":{"api_token":"secret"}}]}`)); err == nil {
		t.Fatal("expected sensitive plugin field to be rejected")
	}
	if _, _, err := s.handleSystemMCP(wsACtx, seat, "nerv_ui_guide", json.RawMessage(`{"commands":[{"type":"fill","action_id":"ext-notes.editor","fields":{"unknown_field":"x"}}]}`)); err == nil {
		t.Fatal("expected undeclared plugin field to be rejected")
	}

	// 3. Execute multi-step plugin guide in ws-a with live ack:
	//    cmd 0: attention -> success (ko label resolved from plugin guide.json, not browser text)
	//    cmd 1: fill 2 fields -> partial (["success", "dirty"])
	col := &uiCommandCollector{
		live: true,
		onAdd: func(_ int, cmds []UICommand) {
			for _, cmd := range cmds {
				if cmd.PluginID != "ext-notes" || cmd.PluginVersion != "1.0.0" || cmd.WorkspaceID != "ws-a" || cmd.Path != "/plugins/ext-notes" {
					t.Errorf("unexpected plugin scoping on UICommand: %+v", cmd)
				}
				if cmd.Type == UICmdAttention {
					s.AcknowledgeGuide(GuideResult{CommandID: cmd.CommandID, Status: "success", Locale: "ko", Label: "SPOOFED"})
				} else if cmd.Type == UICmdFill {
					s.AcknowledgeGuide(GuideResult{CommandID: cmd.CommandID, Status: "partial", Locale: "en", Fields: []string{"success", "dirty"}})
				}
			}
		},
	}
	execRes, _, err := s.handleSystemMCP(withUICommandCollector(wsACtx, col), seat, "nerv_ui_guide", json.RawMessage(`{"commands":[
		{"type":"attention","action_id":"ext-notes.summary","message":"요약을 확인하세요."},
		{"type":"fill","action_id":"ext-notes.editor","fields":{"note":"hello","title":"memo"}}
	]}`))
	if err != nil {
		t.Fatalf("plugin nerv_ui_guide failed: %v", err)
	}
	execMap := execRes.(map[string]any)
	results := execMap["results"].([]GuideResult)
	if len(results) != 2 || results[0].Status != "success" || results[0].Label != "노트 요약" || results[1].Status != "partial" {
		t.Fatalf("unexpected plugin guide results: %+v", results)
	}
	audit := s.PluginGuideAuditSnapshot()
	if len(audit) != 2 || audit[0].PluginID != "ext-notes" || audit[0].Status != "success" || audit[1].Status != "partial" {
		t.Fatalf("unexpected plugin guide audit: %+v", audit)
	}

	// 4. Version upgrade (1.0.0 -> 2.0.0) & rollback (2.0.0 -> 1.0.0)
	v2 := v1
	v2.PluginVersion = "2.0.0"
	v2.Actions = map[string]pluginmanifest.GuideActionSpec{
		"ext-notes.v2panel": {Ko: "V2 패널", En: "V2 Panel", Supports: []string{"attention"}},
	}
	prov.set("ws-a", []PluginGuideDescriptor{v2})
	if _, _, err := s.handleSystemMCP(wsACtx, seat, "nerv_ui_guide", json.RawMessage(`{"commands":[{"type":"attention","action_id":"ext-notes.summary","message":"old"}]}`)); err == nil {
		t.Fatal("v1 action must not resolve after upgrade to v2.0.0")
	}
	if _, _, err := s.handleSystemMCP(wsACtx, seat, "nerv_ui_guide", json.RawMessage(`{"commands":[{"type":"attention","action_id":"ext-notes.v2panel","message":"new"}]}`)); err != nil {
		t.Fatalf("v2 action should resolve after upgrade: %v", err)
	}
	// Rollback to v1.0.0
	prov.set("ws-a", []PluginGuideDescriptor{v1})
	if _, _, err := s.handleSystemMCP(wsACtx, seat, "nerv_ui_guide", json.RawMessage(`{"commands":[{"type":"attention","action_id":"ext-notes.v2panel","message":"new"}]}`)); err == nil {
		t.Fatal("v2 action must not resolve after rollback to v1.0.0")
	}

	// 5. Disable / uninstall / revoke removes guide immediately.
	prov.set("ws-a", nil)
	if _, _, err := s.handleSystemMCP(wsACtx, seat, "nerv_ui_guide", json.RawMessage(`{"commands":[{"type":"attention","action_id":"ext-notes.summary","message":"revoked"}]}`)); err == nil {
		t.Fatal("revoked plugin action must be rejected")
	}
}
