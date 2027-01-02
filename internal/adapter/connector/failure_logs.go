package connector

import (
	"regexp"
	"strings"
	"time"
)

const (
	maxCIFailureLogCacheEntries = 64
	maxCIFailedJobsToFetch      = 3
	maxCIJobLogDownloadBytes    = 2 << 20 // 2 MiB per job log download
	maxCIFailureLogBytes        = 5 * 1024
	ciFailureLogTailLines       = 40
)

type ciFailureLogEntry struct {
	summary  string
	logText  string
	storedAt time.Time
}

var (
	ciTimestampPrefixRe = regexp.MustCompile(`^\x{feff}?\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?Z\s+`)
	ansiEscapeRe        = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)
	secretPatternsRe    = []*regexp.Regexp{
		regexp.MustCompile(`gh[pousr]_[A-Za-z0-9_]{16,}`),
		regexp.MustCompile(`github_pat_[A-Za-z0-9_]{20,}`),
		regexp.MustCompile(`(?i)(authorization\s*[:=]\s*bearer\s+)[^\s"']+`),
		regexp.MustCompile(`(?i)\b(bearer\s+)[A-Za-z0-9._\-]{16,}`),
		regexp.MustCompile(`(?i)\b((?:token|password|passwd|secret|api_?key|access_?key)\s*[:=]\s*["']?)[^\s"',;}{]+`),
		regexp.MustCompile(`\bsk-[A-Za-z0-9_\-]{16,}\b`),
		regexp.MustCompile(`\bAIza[0-9A-Za-z_\-]{20,}\b`),
		regexp.MustCompile(`\bxox[baprs]-[0-9A-Za-z\-]{10,}\b`),
		regexp.MustCompile(`\bgl(?:pat|dt|rt)-[A-Za-z0-9_\-]{16,}\b`),
	}
)

func isFailureMarkerLine(line string) bool {
	return strings.Contains(line, "--- FAIL:") ||
		strings.Contains(line, "FAIL\t") ||
		strings.Contains(line, "panic:") ||
		strings.Contains(line, "Error:") ||
		strings.Contains(line, "ERROR:") ||
		strings.Contains(line, "FAILURE:") ||
		strings.Contains(line, "##[error]") ||
		strings.Contains(line, "fatal:") ||
		strings.Contains(line, "exit status ") ||
		strings.Contains(line, "Process completed with exit code")
}

func extractCIFailureLogExcerpt(raw string, maxBytes int) string {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	rawLines := strings.Split(raw, "\n")
	lines := make([]string, 0, len(rawLines))
	for _, l := range rawLines {
		cleaned := ansiEscapeRe.ReplaceAllString(l, "")
		cleaned = ciTimestampPrefixRe.ReplaceAllString(cleaned, "")
		cleaned = strings.TrimRight(cleaned, " \t\r")
		if cleaned != "" {
			lines = append(lines, cleaned)
		}
	}
	if len(lines) == 0 {
		return ""
	}

	selected := make([]bool, len(lines))
	// Mark failure marker lines with +-3 lines of context.
	for i, l := range lines {
		if isFailureMarkerLine(l) {
			lo := i - 2
			if lo < 0 {
				lo = 0
			}
			hi := i + 5
			if hi >= len(lines) {
				hi = len(lines) - 1
			}
			for j := lo; j <= hi; j++ {
				selected[j] = true
			}
		}
	}
	// Always include the tail lines.
	tailStart := len(lines) - ciFailureLogTailLines
	if tailStart < 0 {
		tailStart = 0
	}
	for j := tailStart; j < len(lines); j++ {
		selected[j] = true
	}

	var out []string
	prevIdx := -1
	for i, ok := range selected {
		if !ok {
			continue
		}
		if prevIdx >= 0 && i > prevIdx+1 {
			out = append(out, "...")
		}
		out = append(out, lines[i])
		prevIdx = i
	}
	joined := strings.Join(out, "\n")
	if maxBytes > 0 && len(joined) > maxBytes {
		// Cleanup and later warnings can displace the only failing test and
		// its diagnostic. Reserve space for them before retaining the tail.
		const gap = "\n... [truncated]\n"
		if maxBytes <= 20 {
			return truncateUTF8(joined, maxBytes)
		}
		for i, line := range out {
			if strings.Contains(line, "--- FAIL:") || strings.HasPrefix(line, "panic:") {
				if len(strings.Join(out[i:], "\n")) <= maxBytes-20 {
					break // The normal tail already includes the full failure.
				}
				head := truncateUTF8(strings.Join(out[i:min(i+6, len(out))], "\n"), (maxBytes-len(gap))/2)
				tail := joined[len(joined)-(maxBytes-len(head)-len(gap)):]
				if nl := strings.IndexByte(tail, '\n'); nl >= 0 {
					tail = tail[nl+1:]
				} else {
					tail = ""
				}
				return head + gap + tail
			}
		}
		// Other log formats generally put the error near the end.
		keep := joined[len(joined)-(maxBytes-20):]
		if nl := strings.IndexByte(keep, '\n'); nl >= 0 && nl < len(keep)-1 {
			keep = keep[nl+1:]
		}
		return "... [truncated]\n" + keep
	}
	return joined
}

func redactCIFailureLog(text string) string {
	if text == "" {
		return ""
	}
	out := text
	for i, re := range secretPatternsRe {
		if i == 2 || i == 3 || i == 4 {
			out = re.ReplaceAllString(out, "${1}[REDACTED]")
		} else {
			out = re.ReplaceAllString(out, "[REDACTED]")
		}
	}
	return out
}

func truncateUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes || maxBytes <= 0 {
		return s
	}
	for maxBytes > 0 && (s[maxBytes]&0xC0) == 0x80 {
		maxBytes--
	}
	return s[:maxBytes]
}
