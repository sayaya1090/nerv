package delegate

import (
	"fmt"
	"strings"
)

const toolFailPrefix = "[tool:fail] "

// formatToolFailLine builds a canonical `[tool:fail] <name>[(exit N)][ => <detail>]` line
// matching the live dock and case timeline parser across all harnesses.
func formatToolFailLine(name string, exitCode int, detail string) string {
	cleanName := truncateStreamField(strings.TrimSpace(name), 120)
	if cleanName == "" {
		cleanName = "tool"
	}
	var b strings.Builder
	b.WriteString(toolFailPrefix)
	b.WriteString(cleanName)
	if exitCode != 0 {
		fmt.Fprintf(&b, " (exit %d)", exitCode)
	}
	if cleanDetail := truncateStreamField(strings.TrimSpace(detail), 220); cleanDetail != "" {
		b.WriteString(" => ")
		b.WriteString(cleanDetail)
	}
	return b.String()
}

func extractToolResultText(raw any) string {
	switch v := raw.(type) {
	case string:
		return strings.TrimSpace(v)
	case []any:
		var parts []string
		for _, el := range v {
			switch item := el.(type) {
			case string:
				if s := strings.TrimSpace(item); s != "" {
					parts = append(parts, s)
				}
			case map[string]any:
				if s := toolFailMapString(item, "text", "error", "message", "output"); s != "" {
					parts = append(parts, s)
				}
			}
		}
		return strings.Join(parts, " ")
	case map[string]any:
		return toolFailMapString(v, "error", "err", "message", "text", "output")
	default:
		return ""
	}
}

func toolFailMapString(m map[string]any, keys ...string) string {
	if m == nil {
		return ""
	}
	for _, k := range keys {
		if raw, ok := m[k]; ok {
			if s, ok := raw.(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}

func toolFailMapBool(m map[string]any, keys ...string) bool {
	if m == nil {
		return false
	}
	for _, k := range keys {
		if raw, ok := m[k]; ok {
			if b, ok := raw.(bool); ok && b {
				return true
			}
		}
	}
	return false
}

func toolFailMapInt(m map[string]any, keys ...string) (int, bool) {
	if m == nil {
		return 0, false
	}
	for _, k := range keys {
		if raw, ok := m[k]; ok && raw != nil {
			switch v := raw.(type) {
			case float64:
				return int(v), true
			case int:
				return v, true
			case int64:
				return int(v), true
			}
		}
	}
	return 0, false
}
