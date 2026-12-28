package connector

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

const (
	maxGitHubFailureLogCacheEntries = 64
	maxGitHubFailedJobsToFetch      = 3
	maxGitHubJobLogDownloadBytes    = 2 << 20 // 2 MiB per job log download
	maxCIFailureLogBytes            = 5 * 1024
	ciFailureLogTailLines           = 40
)

type ghFailureLogEntry struct {
	summary  string
	logText  string
	storedAt time.Time
}

type ghActionStep struct {
	Name       string `json:"name"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	Number     int    `json:"number"`
}

type ghActionJob struct {
	ID         int64          `json:"id"`
	Name       string         `json:"name"`
	Status     string         `json:"status"`
	Conclusion string         `json:"conclusion"`
	Steps      []ghActionStep `json:"steps"`
}

func isFailedGHConclusion(conclusion string) bool {
	switch strings.ToLower(strings.TrimSpace(conclusion)) {
	case "failure", "timed_out", "startup_failure", "cancelled", "action_required":
		return true
	}
	return false
}

// FetchRunFailureLog retrieves failed job/step names and redacted error log excerpts for a failed
// or cancelled GitHub Actions workflow run, caching results per (run_id, attempt).
func (g *GitHubConnector) FetchRunFailureLog(ctx context.Context, check delivery.CIWorkflowCheck) (string, string, error) {
	runID, err := strconv.ParseInt(strings.TrimSpace(check.RunID), 10, 64)
	if err != nil || runID <= 0 {
		return "", "", fmt.Errorf("invalid github run_id %q", check.RunID)
	}
	cacheKey := fmt.Sprintf("%d:%d", runID, check.Attempt)
	if cached, ok := g.getCachedFailureLog(cacheKey); ok {
		return cached.summary, cached.logText, nil
	}

	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	jobsURL := fmt.Sprintf("%s/repos/%s/actions/runs/%d/jobs?per_page=100", g.prof.APIBaseURL, g.prof.Repo, runID)
	var jobsResp struct {
		Jobs []ghActionJob `json:"jobs"`
	}
	if _, err := g.doGETPage(reqCtx, jobsURL, &jobsResp); err != nil {
		return "", "", err
	}

	var failedJobs []ghActionJob
	for _, j := range jobsResp.Jobs {
		if isFailedGHConclusion(j.Conclusion) {
			failedJobs = append(failedJobs, j)
		}
	}
	if len(failedJobs) == 0 {
		summary := strings.TrimSpace(check.Conclusion)
		if summary == "" {
			summary = string(check.Status)
		}
		g.storeCachedFailureLog(cacheKey, ghFailureLogEntry{
			summary:  summary,
			storedAt: g.now(),
		})
		return summary, "", nil
	}

	var summaryParts []string
	for _, j := range failedJobs {
		var failedSteps []string
		for _, st := range j.Steps {
			if isFailedGHConclusion(st.Conclusion) && strings.TrimSpace(st.Name) != "" {
				failedSteps = append(failedSteps, strings.TrimSpace(st.Name))
			}
		}
		jobLabel := strings.TrimSpace(j.Name)
		if jobLabel == "" {
			jobLabel = fmt.Sprintf("job-%d", j.ID)
		}
		if len(failedSteps) > 0 {
			summaryParts = append(summaryParts, fmt.Sprintf("%s (%s)", jobLabel, strings.Join(failedSteps, ", ")))
		} else {
			summaryParts = append(summaryParts, fmt.Sprintf("%s [%s]", jobLabel, strings.ToLower(strings.TrimSpace(j.Conclusion))))
		}
	}
	summary := strings.Join(summaryParts, "; ")

	limit := len(failedJobs)
	if limit > maxGitHubFailedJobsToFetch {
		limit = maxGitHubFailedJobsToFetch
	}
	perJobBudget := maxCIFailureLogBytes / limit
	if perJobBudget < 1024 {
		perJobBudget = 1024
	}

	var logSections []string
	for i := 0; i < limit; i++ {
		j := failedJobs[i]
		if j.ID <= 0 {
			continue
		}
		rawLog, dlErr := g.downloadJobFailureLog(reqCtx, j.ID)
		if dlErr != nil || strings.TrimSpace(rawLog) == "" {
			continue
		}
		excerpt := extractCIFailureLogExcerpt(rawLog, perJobBudget)
		if excerpt == "" {
			continue
		}
		header := fmt.Sprintf("=== %s (%s) ===", strings.TrimSpace(j.Name), strings.ToLower(strings.TrimSpace(j.Conclusion)))
		logSections = append(logSections, header+"\n"+excerpt)
	}

	combinedLog := strings.Join(logSections, "\n\n")
	combinedLog = redactCIFailureLog(combinedLog)
	if len(combinedLog) > maxCIFailureLogBytes {
		combinedLog = truncateUTF8(combinedLog, maxCIFailureLogBytes-20) + "\n... [truncated]"
	}

	g.storeCachedFailureLog(cacheKey, ghFailureLogEntry{
		summary:  summary,
		logText:  combinedLog,
		storedAt: g.now(),
	})
	return summary, combinedLog, nil
}

func (g *GitHubConnector) downloadJobFailureLog(ctx context.Context, jobID int64) (string, error) {
	now := g.now()
	if until := g.rateLimitResetUntil(); now.Before(until) {
		return "", fmt.Errorf("github log download skipped: rate limit exceeded until %s", until.UTC().Format(time.RFC3339))
	}
	logURL := fmt.Sprintf("%s/repos/%s/actions/jobs/%d/logs", g.prof.APIBaseURL, g.prof.Repo, jobID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, logURL, nil)
	if err != nil {
		return "", err
	}
	g.applyHeaders(req)

	resp, err := g.client.Do(req)
	if err != nil {
		return "", sanitizeHTTPError("github", http.MethodGet, logURL, err)
	}
	g.recordRateLimit(resp, now)

	if resp.StatusCode == http.StatusFound || resp.StatusCode == http.StatusTemporaryRedirect || resp.StatusCode == http.StatusSeeOther {
		loc, locErr := resp.Location()
		resp.Body.Close()
		if locErr != nil || loc == nil || (loc.Scheme != "https" && loc.Scheme != "http") || loc.User != nil || loc.Hostname() == "" {
			return "", fmt.Errorf("invalid job log redirect location")
		}
		if strings.EqualFold(loc.Scheme, "https") && !strings.EqualFold(req.URL.Hostname(), loc.Hostname()) {
			apiHost := strings.ToLower(req.URL.Hostname())
			if apiHost != "api.github.com" {
				return "", fmt.Errorf("self-hosted github job log redirect across origins rejected")
			}
			if err := ValidateExternalTargetURL(loc.String(), zone.Open, false); err != nil {
				return "", err
			}
			dlReq, err := http.NewRequestWithContext(ctx, http.MethodGet, loc.String(), nil)
			if err != nil {
				return "", err
			}
			public := newSafeHTTPClient(zone.Open, false)
			defer public.CloseIdleConnections()
			resp, err = public.Do(dlReq)
			if err != nil {
				return "", err
			}
		} else if strings.EqualFold(req.URL.Host, loc.Host) {
			dlReq, err := http.NewRequestWithContext(ctx, http.MethodGet, loc.String(), nil)
			if err != nil {
				return "", err
			}
			resp, err = g.client.Do(dlReq)
			if err != nil {
				return "", err
			}
		} else {
			return "", fmt.Errorf("disallowed job log redirect")
		}
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("github job log returned HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxGitHubJobLogDownloadBytes))
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func (g *GitHubConnector) getCachedFailureLog(key string) (ghFailureLogEntry, bool) {
	g.cacheMu.Lock()
	defer g.cacheMu.Unlock()
	if g.failureLogCache == nil {
		return ghFailureLogEntry{}, false
	}
	ent, ok := g.failureLogCache[key]
	return ent, ok
}

func (g *GitHubConnector) storeCachedFailureLog(key string, ent ghFailureLogEntry) {
	g.cacheMu.Lock()
	defer g.cacheMu.Unlock()
	if g.failureLogCache == nil {
		g.failureLogCache = make(map[string]ghFailureLogEntry, 16)
	}
	if _, exists := g.failureLogCache[key]; !exists && len(g.failureLogCache) >= maxGitHubFailureLogCacheEntries {
		var oldestKey string
		var oldestTime time.Time
		for k, v := range g.failureLogCache {
			if oldestKey == "" || v.storedAt.Before(oldestTime) {
				oldestKey = k
				oldestTime = v.storedAt
			}
		}
		if oldestKey != "" {
			delete(g.failureLogCache, oldestKey)
		}
	}
	g.failureLogCache[key] = ent
}

var (
	ghTimestampPrefixRe = regexp.MustCompile(`^\x{feff}?\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?Z\s+`)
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
		cleaned = ghTimestampPrefixRe.ReplaceAllString(cleaned, "")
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
