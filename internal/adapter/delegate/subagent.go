package delegate

import (
	"encoding/json"
	"strings"
)

const (
	subagentStartPrefix = "[subagent:start]"
	subagentDonePrefix  = "[subagent:done]"
	subagentFailPrefix  = "[subagent:fail]"
)

func formatSubagentLine(status, role, detail string) string {
	prefix := subagentStartPrefix
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "done", "completed", "finished", "ok":
		prefix = subagentDonePrefix
	case "fail", "failed", "error":
		prefix = subagentFailPrefix
	}
	cleanRole := truncateStreamField(strings.TrimSpace(role), 48)
	if cleanRole == "" {
		cleanRole = "subagent"
	}
	cleanDetail := truncateStreamField(strings.TrimSpace(detail), 160)
	if cleanDetail == "" {
		return prefix + " " + cleanRole
	}
	return prefix + " " + cleanRole + " | " + cleanDetail
}

func isSubagentToolName(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "task", "agent", "invoke_subagent", "spawn", "spawn_all", "coding_task", "codingtask":
		return true
	default:
		return false
	}
}

func decodeSubagentArgsMap(raw any) map[string]any {
	switch v := raw.(type) {
	case map[string]any:
		return v
	case json.RawMessage:
		if len(v) == 0 {
			return nil
		}
		var m map[string]any
		if json.Unmarshal(v, &m) == nil {
			return m
		}
	case string:
		trimmed := strings.TrimSpace(v)
		if strings.HasPrefix(trimmed, "{") && strings.HasSuffix(trimmed, "}") {
			var m map[string]any
			if json.Unmarshal([]byte(trimmed), &m) == nil {
				return m
			}
		}
	}
	return nil
}

func subagentMapString(m map[string]any, keys ...string) string {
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

func extractSubagentRoleAndDetail(toolName string, rawArgs any) (role, detail string) {
	m := decodeSubagentArgsMap(rawArgs)
	role = subagentMapString(m, "Role", "role", "subagent_type", "TypeName", "type_name", "agent", "name", "target")
	if role == "" {
		role = strings.TrimSpace(toolName)
	}
	detail = subagentMapString(m, "description", "task", "goal", "Prompt", "prompt", "title", "summary")
	return role, detail
}

// formatSubagentToolCall formats a subagent invocation tool call (Magi spawn/coding_task,
// Claude Task/Agent, AGY invoke_subagent) into a canonical `[subagent:start]` line.
func formatSubagentToolCall(toolName string, rawArgs any) (string, bool) {
	if !isSubagentToolName(toolName) {
		return "", false
	}
	role, detail := extractSubagentRoleAndDetail(toolName, rawArgs)
	return formatSubagentLine("start", role, detail), true
}

// formatSubagentToolResult formats a completed or failed subagent tool call into
// a canonical `[subagent:done]` or `[subagent:fail]` line.
func formatSubagentToolResult(toolName string, rawArgs any, failed bool, summary string) (string, bool) {
	if !isSubagentToolName(toolName) {
		return "", false
	}
	role, detail := extractSubagentRoleAndDetail(toolName, rawArgs)
	if strings.TrimSpace(summary) != "" {
		detail = summary
	}
	status := "done"
	if failed {
		status = "fail"
	}
	return formatSubagentLine(status, role, detail), true
}
