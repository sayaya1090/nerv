package connector

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

func (g *GitHubConnector) applyHeaders(req *http.Request) {
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "nerv-governance-connector/1.0")
	if envName := strings.TrimSpace(g.prof.AuthEnv); envName != "" {
		if tok := strings.TrimSpace(os.Getenv(envName)); tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
	}
}

func (g *GitHubConnector) fetchAllIssuesConditional(ctx context.Context, baseURL string, perPage int) ([]ghIssue, bool, error) {
	var all []ghIssue
	seen := make(map[int]bool)
	nextURL := baseURL + "&page=1"
	for page := 1; page <= maxConnectorSyncPages && nextURL != ""; page++ {
		var batch []ghIssue
		linkNext, notModified, err := g.doGETPageConditional(ctx, nextURL, &batch)
		if err != nil {
			return nil, false, err
		}
		if page == 1 && notModified {
			return nil, true, nil
		}
		added := 0
		for _, it := range batch {
			if it.Number > 0 && !seen[it.Number] {
				seen[it.Number] = true
				all = append(all, it)
				added++
			}
		}
		if linkNext != "" && added > 0 {
			nextURL = linkNext
			continue
		}
		if len(batch) < perPage || added == 0 {
			break
		}
		nextURL = fmt.Sprintf("%s&page=%d", baseURL, page+1)
	}
	return all, false, nil
}

func (g *GitHubConnector) fetchAllPullsConditional(ctx context.Context, baseURL string, perPage int) ([]ghPull, bool, error) {
	var all []ghPull
	seen := make(map[int]bool)
	nextURL := baseURL + "&page=1"
	for page := 1; page <= maxConnectorSyncPages && nextURL != ""; page++ {
		var batch []ghPull
		linkNext, notModified, err := g.doGETPageConditional(ctx, nextURL, &batch)
		if err != nil {
			return nil, false, err
		}
		if page == 1 && notModified {
			return nil, true, nil
		}
		added := 0
		for _, it := range batch {
			if it.Number > 0 && !seen[it.Number] {
				seen[it.Number] = true
				all = append(all, it)
				added++
			}
		}
		if linkNext != "" && added > 0 {
			nextURL = linkNext
			continue
		}
		if len(batch) < perPage || added == 0 {
			break
		}
		nextURL = fmt.Sprintf("%s&page=%d", baseURL, page+1)
	}
	return all, false, nil
}

func safeSyncCursorFileName(name string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(name) {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "github"
	}
	return b.String()
}

func (g *GitHubConnector) getIssuesSince() string {
	g.cacheMu.Lock()
	defer g.cacheMu.Unlock()
	if g.issuesSince == "" && !g.sinceLoaded && g.syncStateDir != "" {
		g.sinceLoaded = true
		p := filepath.Join(g.syncStateDir, "github-since-"+safeSyncCursorFileName(g.prof.Name)+".cursor")
		if raw, err := os.ReadFile(p); err == nil {
			if ts := strings.TrimSpace(string(raw)); ts != "" {
				if _, pErr := time.Parse(time.RFC3339, ts); pErr == nil {
					g.issuesSince = ts
				}
			}
		}
	}
	return g.issuesSince
}

func (g *GitHubConnector) setIssuesSince(ts string) {
	ts = strings.TrimSpace(ts)
	if ts == "" {
		return
	}
	g.cacheMu.Lock()
	g.issuesSince = ts
	g.sinceLoaded = true
	dir := g.syncStateDir
	g.cacheMu.Unlock()

	if dir != "" && os.MkdirAll(dir, 0700) == nil {
		p := filepath.Join(dir, "github-since-"+safeSyncCursorFileName(g.prof.Name)+".cursor")
		if f, err := os.CreateTemp(dir, ".gh-since-*"); err == nil {
			tmp := f.Name()
			_, wErr := f.WriteString(ts)
			cErr := f.Close()
			if wErr == nil && cErr == nil {
				_ = os.Rename(tmp, p)
			} else {
				_ = os.Remove(tmp)
			}
		}
	}
}

func nextGitHubIssuesSince(issues []ghIssue, fallback time.Time, prev string) string {
	var maxTime time.Time
	if prev != "" {
		if t, err := time.Parse(time.RFC3339, prev); err == nil {
			maxTime = t.UTC()
		}
	}
	for _, gi := range issues {
		if ts := strings.TrimSpace(gi.UpdatedAt); ts != "" {
			if t, err := time.Parse(time.RFC3339, ts); err == nil {
				t = t.UTC()
				if t.After(maxTime) {
					maxTime = t
				}
			}
		}
	}
	if maxTime.IsZero() {
		return fallback.UTC().Format(time.RFC3339)
	}
	return maxTime.UTC().Format(time.RFC3339)
}

func (g *GitHubConnector) now() time.Time {
	if g.nowFn != nil {
		return g.nowFn()
	}
	return time.Now()
}

func (g *GitHubConnector) rateLimitResetUntil() time.Time {
	g.cacheMu.Lock()
	defer g.cacheMu.Unlock()
	return g.rateLimitUntil
}

func (g *GitHubConnector) getCachedETag(fullURL string) (ghETagEntry, bool) {
	g.cacheMu.Lock()
	defer g.cacheMu.Unlock()
	if g.etagCache == nil {
		return ghETagEntry{}, false
	}
	ent, ok := g.etagCache[fullURL]
	return ent, ok
}

func (g *GitHubConnector) storeCachedETag(fullURL string, ent ghETagEntry) {
	g.cacheMu.Lock()
	defer g.cacheMu.Unlock()
	if g.etagCache == nil {
		g.etagCache = make(map[string]ghETagEntry, 32)
	}
	if _, exists := g.etagCache[fullURL]; !exists && len(g.etagCache) >= maxGitHubETagCacheEntries {
		var oldestKey string
		var oldestTime time.Time
		for k, v := range g.etagCache {
			if oldestKey == "" || v.storedAt.Before(oldestTime) {
				oldestKey = k
				oldestTime = v.storedAt
			}
		}
		if oldestKey != "" {
			delete(g.etagCache, oldestKey)
		}
	}
	g.etagCache[fullURL] = ent
}

func (g *GitHubConnector) recordRateLimit(resp *http.Response, now time.Time) {
	if resp == nil {
		return
	}
	remStr := strings.TrimSpace(resp.Header.Get("X-RateLimit-Remaining"))
	resetStr := strings.TrimSpace(resp.Header.Get("X-RateLimit-Reset"))
	retryAfterStr := strings.TrimSpace(resp.Header.Get("Retry-After"))

	isRateLimitedStatus := resp.StatusCode == http.StatusTooManyRequests ||
		(resp.StatusCode == http.StatusForbidden && (remStr == "0" || retryAfterStr != ""))
	isProactiveExhausted := resp.StatusCode >= 200 && resp.StatusCode < 400 && remStr == "0" && resetStr != ""

	if !isRateLimitedStatus && !isProactiveExhausted {
		return
	}

	var until time.Time
	if retryAfterStr != "" {
		if secs, err := strconv.Atoi(retryAfterStr); err == nil && secs > 0 {
			until = now.Add(time.Duration(secs) * time.Second)
		} else if t, err := http.ParseTime(retryAfterStr); err == nil && t.After(now) {
			until = t
		}
	}
	if until.IsZero() && resetStr != "" {
		if unixSec, err := strconv.ParseInt(resetStr, 10, 64); err == nil && unixSec > 0 {
			t := time.Unix(unixSec, 0)
			if t.After(now) {
				until = t
			}
		}
	}
	if until.IsZero() {
		until = now.Add(defaultGitHubRateBackoff)
	}
	if maxUntil := now.Add(maxGitHubRateBackoff); until.After(maxUntil) {
		until = maxUntil
	}
	if minUntil := now.Add(5 * time.Second); until.Before(minUntil) {
		until = minUntil
	}

	g.cacheMu.Lock()
	if until.After(g.rateLimitUntil) {
		g.rateLimitUntil = until
	}
	g.cacheMu.Unlock()
}

func (g *GitHubConnector) doGETPage(ctx context.Context, fullURL string, dst any) (string, error) {
	nextLink, _, err := g.doGETPageConditional(ctx, fullURL, dst)
	return nextLink, err
}

func (g *GitHubConnector) doGETPageConditional(ctx context.Context, fullURL string, dst any) (string, bool, error) {
	now := g.now()
	if until := g.rateLimitResetUntil(); now.Before(until) {
		return "", false, fmt.Errorf("github API GET %s skipped: rate limit exceeded until %s", RedactedOrigin(fullURL), until.UTC().Format(time.RFC3339))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fullURL, nil)
	if err != nil {
		return "", false, err
	}
	g.applyHeaders(req)
	cached, hasCached := g.getCachedETag(fullURL)
	if hasCached && cached.etag != "" {
		req.Header.Set("If-None-Match", cached.etag)
	}
	resp, err := g.client.Do(req)
	if err != nil {
		return "", false, sanitizeHTTPError("github", http.MethodGet, fullURL, err)
	}
	defer resp.Body.Close()
	g.recordRateLimit(resp, now)
	if resp.StatusCode == http.StatusNotModified && hasCached {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxConnectorResponseBytes))
		if err := json.Unmarshal(cached.body, dst); err != nil {
			return "", false, err
		}
		return cached.nextLink, true, nil
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxConnectorResponseBytes))
	if err != nil {
		return "", false, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if until := g.rateLimitResetUntil(); now.Before(until) {
			return "", false, fmt.Errorf("github API GET %s failed: HTTP %d (rate limit resets at %s)", RedactedOrigin(fullURL), resp.StatusCode, until.UTC().Format(time.RFC3339))
		}
		return "", false, fmt.Errorf("github API GET %s failed: HTTP %d", RedactedOrigin(fullURL), resp.StatusCode)
	}
	nextLink := parseSameOriginLinkNext(resp.Header.Get("Link"), g.prof.APIBaseURL)
	if etag := strings.TrimSpace(resp.Header.Get("ETag")); etag != "" {
		g.storeCachedETag(fullURL, ghETagEntry{
			etag:     etag,
			body:     slices.Clone(raw),
			nextLink: nextLink,
			storedAt: now,
		})
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return "", false, err
	}
	return nextLink, false, nil
}

func (g *GitHubConnector) doPOST(ctx context.Context, fullURL string, payload any) error {
	return g.doMethod(ctx, http.MethodPost, fullURL, payload)
}

func (g *GitHubConnector) doMethod(ctx context.Context, method, fullURL string, payload any) error {
	return g.doMethodResult(ctx, method, fullURL, payload, nil)
}

func (g *GitHubConnector) doMethodResult(ctx context.Context, method, fullURL string, payload, result any) error {
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, method, fullURL, bytes.NewReader(b))
	if err != nil {
		return err
	}
	g.applyHeaders(req)
	req.Header.Set("Content-Type", "application/json")
	resp, err := g.client.Do(req)
	if err != nil {
		return sanitizeHTTPError("github", method, fullURL, err)
	}
	defer resp.Body.Close()
	g.recordRateLimit(resp, g.now())

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("github API %s %s failed: HTTP %d", method, RedactedOrigin(fullURL), resp.StatusCode)
	}
	if result != nil {
		return json.NewDecoder(io.LimitReader(resp.Body, maxConnectorResponseBytes)).Decode(result)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxConnectorResponseBytes))
	return nil
}
