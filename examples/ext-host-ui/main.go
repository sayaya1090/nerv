package main

import (
	"encoding/json"
	"errors"
	"os"
	"strings"

	"github.com/sayaya1090/nerv/sdk/plugin"
)

func read(host *plugin.Host, _ json.RawMessage) (any, error) {
	ws := host.Workspace()
	return map[string]any{
		"schema":   "nerv.host-ui.v1",
		"version":  1,
		"title":    "Host Data View · " + ws.Name,
		"subtitle": "Rendered directly by the NERV host without guest scripts",
		"blocks": []any{
			map[string]any{
				"type":  "table",
				"id":    "summary-table",
				"title": "Workspace Services",
				"columns": []any{
					map[string]any{"key": "service", "label": "Service"},
					map[string]any{"key": "status", "label": "Status"},
					map[string]any{"key": "latency", "label": "P95 (ms)"},
				},
				"rows": []any{
					map[string]any{"service": "orders-api", "status": "healthy", "latency": 42},
					map[string]any{"service": "billing-api", "status": "degraded", "latency": 185},
				},
			},
			map[string]any{
				"type":       "chart",
				"id":         "latency-chart",
				"title":      "Service Latency",
				"chart_type": "horizontal_bar",
				"unit":       "ms",
				"series": []any{
					map[string]any{"label": "orders-api", "value": 42, "max": 200, "tone": "done"},
					map[string]any{"label": "billing-api", "value": 185, "max": 200, "tone": "warn"},
				},
			},
			map[string]any{
				"type":         "form",
				"id":           "threshold-form",
				"action_id":    "set-threshold",
				"title":        "Alert Threshold",
				"submit_label": "Save threshold",
				"fields": []any{
					map[string]any{"name": "service", "label": "Service", "type": "select", "required": true, "value": "orders-api", "options": []any{
						map[string]any{"value": "orders-api", "label": "orders-api"},
						map[string]any{"value": "billing-api", "label": "billing-api"},
					}},
					map[string]any{"name": "limit_ms", "label": "P95 Limit (ms)", "type": "number", "required": true, "min": 10, "max": 5000, "value": 150},
					map[string]any{"name": "note", "label": "Note", "type": "text", "max_length": 120, "placeholder": "Optional reason"},
				},
			},
		},
	}, nil
}

func command(host *plugin.Host, body json.RawMessage) (any, error) {
	var in struct {
		ActionID string         `json:"action_id"`
		Values   map[string]any `json:"values"`
	}
	if err := json.Unmarshal(body, &in); err != nil || strings.TrimSpace(in.ActionID) == "" {
		return nil, errors.New("invalid_command")
	}
	if err := host.Put("threshold", in.Values); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "message": "Threshold updated", "refresh": true}, nil
}

func main() {
	p := plugin.Plugin{
		ID:          "ext-host-ui",
		Version:     "1.0.0",
		Permissions: []string{"workspace.read", "plugin.data.write"},
		Read:        read,
		Command:     command,
	}
	if err := p.Serve(os.Stdin, os.Stdout); err != nil {
		os.Exit(1)
	}
}
