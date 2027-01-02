package connector

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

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
		g.storeCachedFailureLog(cacheKey, ciFailureLogEntry{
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
	if limit > maxCIFailedJobsToFetch {
		limit = maxCIFailedJobsToFetch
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

	g.storeCachedFailureLog(cacheKey, ciFailureLogEntry{
		summary:  summary,
		logText:  combinedLog,
		storedAt: g.now(),
	})
	return summary, combinedLog, nil
}

func (g *GitHubConnector) downloadJobFailureLog(ctx context.Context, jobID int64) (string, error) {
	logURL := fmt.Sprintf("%s/repos/%s/actions/jobs/%d/logs", g.prof.APIBaseURL, g.prof.Repo, jobID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, logURL, nil)
	if err != nil {
		return "", err
	}
	g.applyHeaders(req)

	resp, err := g.doAPI(req)
	if err != nil {
		return "", err
	}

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
			resp, err = g.doAPI(dlReq)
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
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxCIJobLogDownloadBytes))
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func (g *GitHubConnector) getCachedFailureLog(key string) (ciFailureLogEntry, bool) {
	g.cacheMu.Lock()
	defer g.cacheMu.Unlock()
	if g.failureLogCache == nil {
		return ciFailureLogEntry{}, false
	}
	ent, ok := g.failureLogCache[key]
	return ent, ok
}

func (g *GitHubConnector) storeCachedFailureLog(key string, ent ciFailureLogEntry) {
	g.cacheMu.Lock()
	defer g.cacheMu.Unlock()
	if g.failureLogCache == nil {
		g.failureLogCache = make(map[string]ciFailureLogEntry, 16)
	}
	if _, exists := g.failureLogCache[key]; !exists && len(g.failureLogCache) >= maxCIFailureLogCacheEntries {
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
