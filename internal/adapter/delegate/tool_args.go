package delegate

import (
	"bytes"
	"encoding/json"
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
