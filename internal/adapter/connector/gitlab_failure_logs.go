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
	"github.com/sayaya1090/nerv/internal/port"
)

var _ port.CIFailureLogProvider = (*GitLabConnector)(nil)

type glPipelineJob struct {
	ID            int64  `json:"id"`
	Name          string `json:"name"`
	Stage         string `json:"stage"`
	Status        string `json:"status"`
	FailureReason string `json:"failure_reason"`
	WebURL        string `json:"web_url"`
}

// FetchRunFailureLog retrieves failed job names and redacted trace log excerpts for a failed
// or cancelled GitLab CI pipeline, caching results per (pipeline_id, attempt).
func (g *GitLabConnector) FetchRunFailureLog(ctx context.Context, check delivery.CIWorkflowCheck) (string, string, error) {
	pipelineID, err := strconv.ParseInt(strings.TrimSpace(check.RunID), 10, 64)
	if err != nil || pipelineID <= 0 {
		return "", "", fmt.Errorf("invalid gitlab pipeline run_id %q", check.RunID)
	}
	cacheKey := fmt.Sprintf("%d:%d", pipelineID, check.Attempt)
	if cached, ok := g.getCachedFailureLog(cacheKey); ok {
		return cached.summary, cached.logText, nil
	}

	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	jobsURL := g.projectURL(fmt.Sprintf("/pipelines/%d/jobs?scope[]=failed&per_page=100", pipelineID))
	var failedJobs []glPipelineJob
	if _, _, err := g.doGETPage(reqCtx, jobsURL, &failedJobs); err != nil {
		return "", "", err
	}
	if len(failedJobs) == 0 && check.Status == delivery.CIStatusCancelled {
		canceledURL := g.projectURL(fmt.Sprintf("/pipelines/%d/jobs?scope[]=canceled&per_page=100", pipelineID))
		_, _, _ = g.doGETPage(reqCtx, canceledURL, &failedJobs)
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
		jobLabel := strings.TrimSpace(j.Name)
		if jobLabel == "" {
			jobLabel = fmt.Sprintf("job-%d", j.ID)
		}
		stage := strings.TrimSpace(j.Stage)
		status := strings.ToLower(strings.TrimSpace(j.Status))
		if stage != "" {
			summaryParts = append(summaryParts, fmt.Sprintf("%s (%s)", jobLabel, stage))
		} else if status != "" {
			summaryParts = append(summaryParts, fmt.Sprintf("%s [%s]", jobLabel, status))
		} else {
			summaryParts = append(summaryParts, jobLabel)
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
		rawLog, dlErr := g.downloadJobTrace(reqCtx, j.ID)
		if dlErr != nil || strings.TrimSpace(rawLog) == "" {
			continue
		}
		excerpt := extractCIFailureLogExcerpt(rawLog, perJobBudget)
		if excerpt == "" {
			continue
		}
		statusLabel := strings.ToLower(strings.TrimSpace(j.Status))
		if statusLabel == "" {
			statusLabel = "failed"
		}
		header := fmt.Sprintf("=== %s (%s) ===", strings.TrimSpace(j.Name), statusLabel)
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

func (g *GitLabConnector) downloadJobTrace(ctx context.Context, jobID int64) (string, error) {
	traceURL := g.projectURL(fmt.Sprintf("/jobs/%d/trace", jobID))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, traceURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "nerv-governance-connector/1.0")
	if tok := g.authToken(); tok != "" {
		req.Header.Set("PRIVATE-TOKEN", tok)
	}
	resp, err := g.client.Do(req)
	if err != nil {
		return "", sanitizeHTTPError("gitlab", http.MethodGet, traceURL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("gitlab job trace returned HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxGitHubJobLogDownloadBytes))
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func (g *GitLabConnector) getCachedFailureLog(key string) (ghFailureLogEntry, bool) {
	g.cacheMu.Lock()
	defer g.cacheMu.Unlock()
	if g.failureLogCache == nil {
		return ghFailureLogEntry{}, false
	}
	ent, ok := g.failureLogCache[key]
	return ent, ok
}

func (g *GitLabConnector) storeCachedFailureLog(key string, ent ghFailureLogEntry) {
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
