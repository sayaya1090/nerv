package pluginmanifest

import (
	"encoding/json"
	"testing"
)

func TestParseGuideAndExtensionRules(t *testing.T) {
	raw := example(t, "json")
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	// ui.guide without ui.iframe must be rejected
	mNoFrame := m
	mNoFrame.Extensions = []string{"api.read", "ui.guide"}
	bNoFrame, _ := json.Marshal(mNoFrame)
	if _, err := Parse(bNoFrame); err != ErrInvalid {
		t.Fatalf("expected ErrInvalid for ui.guide without ui.iframe, got %v", err)
	}

	// ui.guide with ui.iframe must be accepted
	m.Extensions = []string{"api.read", "ui.iframe", "ui.guide"}
	bOK, _ := json.Marshal(m)
	parsed, err := Parse(bOK)
	if err != nil {
		t.Fatalf("expected valid manifest with ui.guide, got %v", err)
	}

	guideJSON := `{
		"contract_version": 1,
		"plugin_id": "ext-audit",
		"plugin_version": "1.2.0",
		"actions": {
			"ext-audit.summary": {
				"ko": "감사 요약",
				"en": "Audit Summary",
				"supports": ["highlight", "attention", "scroll"]
			},
			"ext-audit.note": {
				"ko": "메모 입력",
				"en": "Note Input",
				"supports": ["highlight", "attention", "fill"],
				"fields": ["note", "tag"]
			}
		},
		"tutorials": [
			{
				"id": "quickstart",
				"title_ko": "빠른 시작",
				"title_en": "Quickstart",
				"steps": [
					{
						"action_id": "ext-audit.summary",
						"type": "attention",
						"style": "spotlight",
						"message_ko": "요약 카드를 확인하세요.",
						"message_en": "Review the summary card."
					},
					{
						"action_id": "ext-audit.note",
						"type": "fill",
						"message_ko": "메모를 입력해 보세요.",
						"message_en": "Try filling a note.",
						"fields": {"note": "sample"}
					}
				]
			}
		]
	}`
	g, err := ParseGuide(parsed, []byte(guideJSON))
	if err != nil {
		t.Fatalf("expected valid guide, got %v", err)
	}
	if len(g.Actions) != 2 || len(g.Tutorials) != 1 {
		t.Fatalf("unexpected guide structure: %+v", g)
	}

	// Reject invalid guide declarations
	for _, tc := range []struct {
		name string
		raw  string
	}{
		{"wrong contract_version", `{"contract_version":2,"plugin_id":"ext-audit","plugin_version":"1.2.0","actions":{"ext-audit.a":{"ko":"가","en":"A","supports":["highlight"]}}}`},
		{"wrong plugin_id", `{"contract_version":1,"plugin_id":"ext-other","plugin_version":"1.2.0","actions":{"ext-audit.a":{"ko":"가","en":"A","supports":["highlight"]}}}`},
		{"wrong plugin_version", `{"contract_version":1,"plugin_id":"ext-audit","plugin_version":"2.0.0","actions":{"ext-audit.a":{"ko":"가","en":"A","supports":["highlight"]}}}`},
		{"unnamespaced action_id", `{"contract_version":1,"plugin_id":"ext-audit","plugin_version":"1.2.0","actions":{"menu.dashboard":{"ko":"가","en":"A","supports":["highlight"]}}}`},
		{"unsupported command navigate", `{"contract_version":1,"plugin_id":"ext-audit","plugin_version":"1.2.0","actions":{"ext-audit.a":{"ko":"가","en":"A","supports":["navigate"]}}}`},
		{"sensitive field name", `{"contract_version":1,"plugin_id":"ext-audit","plugin_version":"1.2.0","actions":{"ext-audit.a":{"ko":"가","en":"A","supports":["fill"],"fields":["api_token"]}}}`},
		{"missing en label", `{"contract_version":1,"plugin_id":"ext-audit","plugin_version":"1.2.0","actions":{"ext-audit.a":{"ko":"가","en":"","supports":["highlight"]}}}`},
		{"tutorial undeclared action", `{"contract_version":1,"plugin_id":"ext-audit","plugin_version":"1.2.0","actions":{"ext-audit.a":{"ko":"가","en":"A","supports":["highlight"]}},"tutorials":[{"id":"t1","title_ko":"가","title_en":"A","steps":[{"action_id":"ext-audit.missing","type":"highlight","message_ko":"가","message_en":"A"}]}]}`},
		{"tutorial sensitive field", `{"contract_version":1,"plugin_id":"ext-audit","plugin_version":"1.2.0","actions":{"ext-audit.a":{"ko":"가","en":"A","supports":["fill"]}},"tutorials":[{"id":"t1","title_ko":"가","title_en":"A","steps":[{"action_id":"ext-audit.a","type":"fill","message_ko":"가","message_en":"A","fields":{"user_secret":"123"}}]}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseGuide(parsed, []byte(tc.raw)); err != ErrGuide {
				t.Fatalf("expected ErrGuide for %s, got %v", tc.name, err)
			}
		})
	}
}
