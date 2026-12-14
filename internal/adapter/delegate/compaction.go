package delegate

import (
	"fmt"
	"math"
	"strings"
)

const (
	compactionStartPrefix = "[compaction:start]"
	compactionDonePrefix  = "[compaction:done]"
)

// formatCompactionStart formats a normalized live-stream line indicating context compaction started.
func formatCompactionStart(detail string) string {
	d := strings.TrimSpace(detail)
	if d == "" {
		return compactionStartPrefix
	}
	return compactionStartPrefix + " " + d
}

// formatCompactionProgress formats a Magi `tool.progress` (name="compact") payload into a concise
// `[compaction:start]` progress line containing summary part, received chars, and elapsed seconds.
func formatCompactionProgress(dataMap map[string]any) string {
	if progress, ok := dataMap["progress"].(map[string]any); ok {
		done := jsonIntField(progress, "done")
		total := jsonIntField(progress, "total")
		chars := jsonIntField(progress, "chars")
		elapsedMs := jsonIntField(progress, "elapsedMs", "elapsed_ms")
		var parts []string
		if total > 0 {
			part := done + 1
			if part > total {
				part = total
			}
			parts = append(parts, fmt.Sprintf("part %d/%d", part, total))
		}
		if chars > 0 {
			parts = append(parts, fmt.Sprintf("%d chars", chars))
		}
		if elapsedMs >= 1000 {
			parts = append(parts, fmt.Sprintf("%ds", elapsedMs/1000))
		}
		if len(parts) > 0 {
			return formatCompactionStart(strings.Join(parts, " · "))
		}
	}
	return formatCompactionStart(jsonStringField(dataMap, "text", "message", "detail"))
}

// formatCompactionDone formats a normalized live-stream line indicating context compaction finished,
// optionally including before/after token counts and reduction percentage.
func formatCompactionDone(tokensBefore, tokensAfter int, detail string) string {
	var parts []string
	if tokensBefore > 0 && tokensAfter > 0 {
		pct := 0
		if tokensBefore > tokensAfter {
			pct = int(math.Round(float64(tokensBefore-tokensAfter) * 100.0 / float64(tokensBefore)))
		}
		if pct > 0 {
			parts = append(parts, fmt.Sprintf("%s → %s (-%d%%)", formatCompactTokenCount(tokensBefore), formatCompactTokenCount(tokensAfter), pct))
		} else {
			parts = append(parts, fmt.Sprintf("%s → %s", formatCompactTokenCount(tokensBefore), formatCompactTokenCount(tokensAfter)))
		}
	} else if tokensBefore > 0 {
		parts = append(parts, fmt.Sprintf("pre %s", formatCompactTokenCount(tokensBefore)))
	} else if tokensAfter > 0 {
		parts = append(parts, fmt.Sprintf("after %s", formatCompactTokenCount(tokensAfter)))
	}
	if d := strings.TrimSpace(detail); d != "" {
		parts = append(parts, d)
	}
	if len(parts) == 0 {
		return compactionDonePrefix
	}
	return compactionDonePrefix + " " + strings.Join(parts, " · ")
}

func formatCompactTokenCount(n int) string {
	if n >= 1000000 {
		return fmt.Sprintf("%.1fM", float64(n)/1000000.0)
	}
	if n >= 10000 {
		return fmt.Sprintf("%dk", int(math.Round(float64(n)/1000.0)))
	}
	if n >= 1000 {
		return fmt.Sprintf("%.1fk", float64(n)/1000.0)
	}
	return fmt.Sprintf("%d", n)
}

// detectCompactionDrop detects an implicit context compaction when a harness without explicit
// compaction events (such as AGY) drops LastInputTokens by >= 40% from a substantial context (>= 8k).
func detectCompactionDrop(prevLastInput, nextLastInput int) (string, bool) {
	if prevLastInput < 8000 || nextLastInput <= 0 {
		return "", false
	}
	if float64(nextLastInput) > float64(prevLastInput)*0.60 {
		return "", false
	}
	return formatCompactionDone(prevLastInput, nextLastInput, "auto"), true
}

func jsonIntField(m map[string]any, keys ...string) int {
	if m == nil {
		return 0
	}
	for _, k := range keys {
		if raw, ok := m[k]; ok {
			switch v := raw.(type) {
			case float64:
				if v > 0 {
					return int(v)
				}
			case int:
				if v > 0 {
					return v
				}
			case int64:
				if v > 0 {
					return int(v)
				}
			}
		}
	}
	return 0
}

func jsonStringField(m map[string]any, keys ...string) string {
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
