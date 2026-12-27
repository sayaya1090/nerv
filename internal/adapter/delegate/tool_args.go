package delegate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

const defaultToolArgsMaxBytes = 2048

var singleLineReplacer = strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ")

// formatSingleLineText flattens CR/LF newlines into spaces so line-oriented stream frames
// ([tool], [cmd], etc.) never leak continuation lines outside their fold box.
func formatSingleLineText(s string) string {
	return strings.TrimSpace(singleLineReplacer.Replace(strings.TrimSpace(s)))
}

// formatToolArgsJSON serializes tool call arguments into a single-line, UTF-8 safe string
// bounded to maxBytes (default 2048B) so live dock foldouts can inspect full parameters
// without breaking line-oriented stream framing.
func formatToolArgsJSON(raw any, maxBytes int) string {
	if raw == nil {
		return ""
	}
	if maxBytes <= 0 {
		maxBytes = defaultToolArgsMaxBytes
	}
	var s string
	switch v := raw.(type) {
	case string:
		s = strings.TrimSpace(v)
	case json.RawMessage:
		s = strings.TrimSpace(string(v))
	case []byte:
		s = strings.TrimSpace(string(v))
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return ""
		}
		s = strings.TrimSpace(string(b))
	}
	if s == "" || s == "{}" || s == "[]" || s == "null" {
		return ""
	}
	// Compact valid JSON to a single line without collapsing spaces inside string values.
	// If compaction fails (e.g. malformed/truncated JSON), always flatten CR/LF as fallback.
	compacted := false
	if (strings.HasPrefix(s, "{") && strings.HasSuffix(s, "}")) || (strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]")) {
		var buf bytes.Buffer
		if json.Compact(&buf, []byte(s)) == nil {
			s = buf.String()
			compacted = true
		}
	}
	if !compacted {
		s = formatSingleLineText(s)
	}
	if s == "" || s == "{}" || s == "[]" || s == "null" {
		return ""
	}
	if len(s) > maxBytes {
		cut := maxBytes
		for cut > 0 && (s[cut]&0xC0) == 0x80 {
			cut--
		}
		s = strings.TrimSpace(s[:cut]) + "…"
	}
	return s
}

func firstNonNilField(m map[string]any, keys ...string) any {
	if m == nil {
		return nil
	}
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			return v
		}
	}
	return nil
}

func formatToolCallLine(prefix, name string, rawArgs any) string {
	cleanName := formatSingleLineText(name)
	if cleanName == "" {
		return ""
	}
	args := formatToolArgsJSON(rawArgs, defaultToolArgsMaxBytes)
	if args == "" {
		return prefix + cleanName
	}
	return prefix + cleanName + " | " + args
}

func cleanToolCallID(callID string) string {
	id := formatSingleLineText(callID)
	if id == "" {
		return ""
	}
	// Strip delimiters that would confuse line parsing.
	id = strings.NewReplacer(" ", "_", "|", "_", "#", "_").Replace(id)
	if len(id) > 64 {
		id = id[:64]
	}
	return id
}

func formatToolDuration(ms int) string {
	if ms <= 0 {
		return ""
	}
	if ms < 1000 {
		return fmt.Sprintf("%dms", ms)
	}
	if ms < 60000 {
		return fmt.Sprintf("%.1fs", float64(ms)/1000.0)
	}
	sec := ms / 1000
	return fmt.Sprintf("%dm%02ds", sec/60, sec%60)
}

// formatToolStartLine formats a canonical `[tool:start] <name>#<call_id>[ | <args>]` line
// when callID is present, or falls back to `[tool] <name>[ | <args>]` for legacy events without a call ID.
func formatToolStartLine(name, callID string, rawArgs any) string {
	cleanName := formatSingleLineText(name)
	if cleanName == "" {
		return ""
	}
	cleanID := cleanToolCallID(callID)
	prefix := "[tool] "
	head := cleanName
	if cleanID != "" {
		prefix = "[tool:start] "
		head = cleanName + "#" + cleanID
	}
	args := formatToolArgsJSON(rawArgs, defaultToolArgsMaxBytes)
	if args == "" {
		return prefix + head
	}
	return prefix + head + " | " + args
}

// formatToolDoneLine formats a canonical `[tool:done] <name>[#<call_id>][ (<duration>)][ => <detail>]` line.
func formatToolDoneLine(name, callID string, durationMs int, detail string) string {
	cleanName := truncateStreamField(strings.TrimSpace(name), 120)
	cleanID := cleanToolCallID(callID)
	if cleanName == "" && cleanID == "" {
		return ""
	}
	var b strings.Builder
	b.WriteString("[tool:done] ")
	b.WriteString(cleanName)
	if cleanID != "" {
		b.WriteByte('#')
		b.WriteString(cleanID)
	}
	if dur := formatToolDuration(durationMs); dur != "" {
		b.WriteString(" (")
		b.WriteString(dur)
		b.WriteByte(')')
	}
	if cleanDetail := truncateStreamField(strings.TrimSpace(detail), 220); cleanDetail != "" {
		b.WriteString(" => ")
		b.WriteString(cleanDetail)
	}
	return b.String()
}

// formatToolFailLineWithMeta formats `[tool:fail] <name>[#<call_id>][ (exit N)][ (<duration>)][ => <detail>]`.
func formatToolFailLineWithMeta(name, callID string, exitCode, durationMs int, detail string) string {
	cleanName := truncateStreamField(strings.TrimSpace(name), 120)
	cleanID := cleanToolCallID(callID)
	if cleanName == "" && cleanID == "" {
		cleanName = "tool"
	}
	var b strings.Builder
	b.WriteString(toolFailPrefix)
	b.WriteString(cleanName)
	if cleanID != "" {
		b.WriteByte('#')
		b.WriteString(cleanID)
	}
	if exitCode != 0 {
		fmt.Fprintf(&b, " (exit %d)", exitCode)
	}
	if dur := formatToolDuration(durationMs); dur != "" {
		b.WriteString(" (")
		b.WriteString(dur)
		b.WriteByte(')')
	}
	if cleanDetail := truncateStreamField(strings.TrimSpace(detail), 220); cleanDetail != "" {
		b.WriteString(" => ")
		b.WriteString(cleanDetail)
	}
	return b.String()
}
