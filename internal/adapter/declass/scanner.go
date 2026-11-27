package declass

import (
	"regexp"
	"strings"

	"github.com/sayaya1090/nerv/internal/port"
)

var _ port.Declassifier = (*Scanner)(nil)

var (
	reSecretToken  = regexp.MustCompile(`(?i)(sk-[a-z0-9]{16,}|ghp_[a-z0-9]{20,}|AKIA[0-9A-Z]{16}|Bearer\s+[A-Za-z0-9._\-]{16,}|-----BEGIN [A-Z ]+ PRIVATE KEY-----)`)
	reInternalHost = regexp.MustCompile(`(?i)\b([a-z0-9\-]+\.(internal|corp|lan|local)|10\.\d{1,3}\.\d{1,3}\.\d{1,3}|192\.168\.\d{1,3}\.\d{1,3})\b`)
	reAbsPath      = regexp.MustCompile(`(?:^|[\s"'=(])(/(?:Users|home|var|etc|opt|srv)/[^\s"')]+)`)
)

// Scanner performs deterministic 1st-pass checks on secure-to-open outbound summaries.
type Scanner struct {
	CustomDenylist []string
}

// New creates a declassification Scanner with optional organization denylist terms.
func New(customDenylist ...string) *Scanner {
	return &Scanner{CustomDenylist: customDenylist}
}

func (s *Scanner) Scan(text string) port.ScanReceipt {
	rules := []string{
		"secret_tokens",
		"internal_domains",
		"abs_file_paths",
		"code_blocks_over_5_lines",
	}
	if len(s.CustomDenylist) > 0 {
		rules = append(rules, "custom_denylist")
	}

	var findings []string
	if m := reSecretToken.FindString(text); m != "" {
		findings = append(findings, "secret_tokens: potential credential pattern detected")
	}
	if m := reInternalHost.FindString(text); m != "" {
		findings = append(findings, "internal_domains: "+m)
	}
	if m := reAbsPath.FindStringSubmatch(text); len(m) > 1 {
		findings = append(findings, "abs_file_paths: "+m[1])
	}
	if hasLongCodeFence(text, 5) {
		findings = append(findings, "code_blocks_over_5_lines: fenced code exceeds 5 lines")
	}
	lower := strings.ToLower(text)
	for _, kw := range s.CustomDenylist {
		if kw != "" && strings.Contains(lower, strings.ToLower(kw)) {
			findings = append(findings, "custom_denylist: "+kw)
		}
	}

	return port.ScanReceipt{
		Passed:       len(findings) == 0,
		CheckedRules: rules,
		Findings:     findings,
	}
}

func hasLongCodeFence(text string, maxLines int) bool {
	inFence := false
	count := 0
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			if inFence {
				if count > maxLines {
					return true
				}
				inFence = false
				count = 0
			} else {
				inFence = true
				count = 0
			}
			continue
		}
		if inFence {
			count++
			if count > maxLines {
				return true
			}
		}
	}
	return false
}
