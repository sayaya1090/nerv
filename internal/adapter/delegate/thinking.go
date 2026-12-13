package delegate

import "strings"

const thinkingLinePrefix = "[thinking] "

// formatThinkingLine normalizes a model reasoning/thinking snippet into a single-line
// `[thinking] ...` stream entry so the live dock renders it inside the collapsible thinking block.
func formatThinkingLine(raw string) string {
	cleaned := truncateStreamField(strings.TrimSpace(raw), 240)
	if cleaned == "" {
		return ""
	}
	return thinkingLinePrefix + cleaned
}

// extractCodexReasoningText extracts human-readable reasoning text from a Codex `reasoning` item,
// supporting plain `text`/`summary` strings as well as structured `summary` arrays.
func extractCodexReasoningText(item map[string]any) string {
	if item == nil {
		return ""
	}
	if txt, _ := item["text"].(string); strings.TrimSpace(txt) != "" {
		return strings.TrimSpace(txt)
	}
	switch s := item["summary"].(type) {
	case string:
		if strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	case []any:
		var parts []string
		for _, el := range s {
			switch v := el.(type) {
			case string:
				if strings.TrimSpace(v) != "" {
					parts = append(parts, strings.TrimSpace(v))
				}
			case map[string]any:
				if txt, _ := v["text"].(string); strings.TrimSpace(txt) != "" {
					parts = append(parts, strings.TrimSpace(txt))
				}
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, " ")
		}
	}
	return ""
}
