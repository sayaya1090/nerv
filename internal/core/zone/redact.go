package zone

import (
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

var (
	rePEMPrivateKey = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----(?:.*?-----END [A-Z0-9 ]*PRIVATE KEY-----|[^\r\n]*)`)
	reAuthScheme    = regexp.MustCompile(`(?i)\b(Bearer|Basic)\s+([A-Za-z0-9._~+/=-]{12,})`)
	reURLUserPass   = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://[^/\s:@]+):([^@\s/"']{4,})@`)
	reKnownTokens   = regexp.MustCompile(`(?i)\b(sk-[a-z0-9_-]{16,}|gh[pousr]_[a-z0-9_]{16,}|github_pat_[a-z0-9_]{16,}|glpat-[a-z0-9_-]{16,}|xox[baprs]-[a-z0-9-]{16,}|AIza[0-9a-z_-]{30,}|(?:AKIA|ASIA)[0-9A-Z]{16}|nerv_(?:proxy|sec|open)_[0-9a-f]{8,})`)
	reEnvAssignment = regexp.MustCompile(`\b([A-Z][A-Z0-9_]*(?:_API_KEY|_SECRET|_TOKEN|_PASSWORD|_PASSWD)|(?:API_KEY|SECRET_KEY|ACCESS_TOKEN|AUTH_TOKEN|PRIVATE_KEY))=("[^"\r\n\\]{6,}"|'[^'\r\n]{6,}'|\\"[A-Za-z0-9._~+/=-]{6,}\\"|[^\s"'` + "`" + `,;}\])\\]{6,})`)
)

// RedactSecrets scrubs literal runtime credentials (proxy tokens, sidecar passwords, resolved AuthEnv values)
// as well as known credential formats (Bearer/Basic headers, API keys, PEM private keys, URL passwords, and
// SECRET/TOKEN/API_KEY/PASSWORD env assignments) before agent requests or outputs are persisted or displayed.
func RedactSecrets(text string, extraLiterals ...string) string {
	if text == "" {
		return ""
	}
	out := text

	if len(extraLiterals) > 0 {
		lits := make([]string, 0, len(extraLiterals))
		for _, s := range extraLiterals {
			t := strings.TrimSpace(s)
			if len(t) >= 6 && t != "[REDACTED]" {
				lits = append(lits, t)
			}
		}
		if len(lits) > 1 {
			slices.SortFunc(lits, func(a, b string) int {
				if len(a) != len(b) {
					return len(b) - len(a)
				}
				return strings.Compare(a, b)
			})
			lits = slices.Compact(lits)
		}
		for _, lit := range lits {
			out = strings.ReplaceAll(out, lit, "[REDACTED]")
		}
	}

	out = rePEMPrivateKey.ReplaceAllString(out, "[REDACTED]")
	out = reAuthScheme.ReplaceAllStringFunc(out, func(m string) string {
		sub := reAuthScheme.FindStringSubmatch(m)
		if len(sub) < 3 || strings.EqualFold(sub[2], "[REDACTED]") {
			return m
		}
		return sub[1] + " [REDACTED]"
	})
	out = reURLUserPass.ReplaceAllString(out, "${1}:[REDACTED]@")
	out = reKnownTokens.ReplaceAllString(out, "[REDACTED]")
	out = reEnvAssignment.ReplaceAllStringFunc(out, func(m string) string {
		sub := reEnvAssignment.FindStringSubmatch(m)
		if len(sub) < 3 {
			return m
		}
		key, rawVal := sub[1], sub[2]
		trimmedVal := strings.Trim(rawVal, `"'`)
		trimmedVal = strings.TrimPrefix(trimmedVal, `\"`)
		trimmedVal = strings.TrimSuffix(trimmedVal, `\"`)
		if trimmedVal == "[REDACTED]" || strings.HasPrefix(trimmedVal, "$") || strings.HasPrefix(trimmedVal, "<") {
			return m
		}
		switch {
		case strings.HasPrefix(rawVal, `"`) && strings.HasSuffix(rawVal, `"`):
			return key + `="[REDACTED]"`
		case strings.HasPrefix(rawVal, `'`) && strings.HasSuffix(rawVal, `'`):
			return key + `='[REDACTED]'`
		case strings.HasPrefix(rawVal, `\"`) && strings.HasSuffix(rawVal, `\"`):
			return key + `=\"[REDACTED]\"`
		default:
			return key + "=[REDACTED]"
		}
	})
	return out
}

// SplitSafeRedactionWindow splits a long non-newline buffer into (emitNow, holdTail) while preserving UTF-8 rune
// boundaries and keeping a trailing overlap window (`holdBytes`) so tokens straddling chunk boundaries are never
// emitted half-unredacted.
func SplitSafeRedactionWindow(buf string, holdBytes int) (emitNow, holdTail string) {
	if holdBytes <= 0 || len(buf) <= holdBytes {
		return buf, ""
	}
	cut := len(buf) - holdBytes
	for cut > 0 && !utf8.RuneStart(buf[cut]) {
		cut--
	}
	// Prefer cutting at whitespace near `cut` so words/tokens stay intact cleanly when possible.
	for i := cut; i > cut-64 && i > 0; i-- {
		if buf[i] == ' ' || buf[i] == '\t' {
			cut = i + 1
			break
		}
	}
	if cut <= 0 {
		return buf, ""
	}
	return buf[:cut], buf[cut:]
}
