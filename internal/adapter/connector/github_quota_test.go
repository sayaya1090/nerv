package connector

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestGitHubConnector_ETag304ReusesCachedBodyAndNextLink(t *testing.T) {
	var hits atomic.Int32
	var seenIfNoneMatch atomic.Value
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		if inm := r.Header.Get("If-None-Match"); inm != "" {
			seenIfNoneMatch.Store(inm)
		}
		if n >= 2 && r.Header.Get("If-None-Match") == `"etag-v1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"etag-v1"`)
		w.Header().Set("Link", `<`+srv.URL+`/repos/sayaya1090/nerv/actions/runs?page=2>; rel="next"`)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"value":"cached-ok"}`))
	}))
	defer srv.Close()

	conn, err := NewGitHubConnector(config.IntegrationProfile{
		Name:       "github-nerv",
		Provider:   "github",
		Repo:       "sayaya1090/nerv",
		APIBaseURL: srv.URL,
		Zone:       zone.Secure,
	}, true)
	if err != nil {
		t.Fatalf("NewGitHubConnector: %v", err)
	}

	var first struct {
		Value string `json:"value"`
	}
	next1, err := conn.doGETPage(context.Background(), srv.URL+"/repos/sayaya1090/nerv/actions/runs?page=1", &first)
	if err != nil {
		t.Fatalf("first doGETPage: %v", err)
	}
	if first.Value != "cached-ok" || !strings.HasSuffix(next1, "page=2") {
		t.Fatalf("unexpected first response: %+v next=%q", first, next1)
	}

	var second struct {
		Value string `json:"value"`
	}
	next2, err := conn.doGETPage(context.Background(), srv.URL+"/repos/sayaya1090/nerv/actions/runs?page=1", &second)
	if err != nil {
		t.Fatalf("second doGETPage (304): %v", err)
	}
	if second.Value != "cached-ok" || next2 != next1 {
		t.Fatalf("expected 304 to reuse cached body & next link, got %+v next=%q", second, next2)
	}
	if got, _ := seenIfNoneMatch.Load().(string); got != `"etag-v1"` {
		t.Fatalf("expected If-None-Match header %q, got %q", `"etag-v1"`, got)
	}
}

func TestGitHubConnector_RateLimitBackoffBlocksFollowupGETs(t *testing.T) {
	now := time.Date(2026, 12, 10, 5, 0, 0, 0, time.UTC)
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		if n == 1 {
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(now.Add(2*time.Minute).Unix(), 10))
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"message":"API rate limit exceeded"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	conn, err := NewGitHubConnector(config.IntegrationProfile{
		Name:       "github-nerv",
		Provider:   "github",
		Repo:       "sayaya1090/nerv",
		APIBaseURL: srv.URL,
		Zone:       zone.Secure,
	}, true)
	if err != nil {
		t.Fatalf("NewGitHubConnector: %v", err)
	}
	conn.nowFn = func() time.Time { return now }

	var dst map[string]any
	if _, err := conn.doGETPage(context.Background(), srv.URL+"/repos/sayaya1090/nerv/pulls/1", &dst); err == nil {
		t.Fatal("expected first rate-limited call to return error")
	}
	if hits.Load() != 1 {
		t.Fatalf("expected 1 HTTP hit, got %d", hits.Load())
	}

	// Follow-up GET before reset time must be short-circuited locally without hitting server.
	if _, err := conn.doGETPage(context.Background(), srv.URL+"/repos/sayaya1090/nerv/pulls/2", &dst); err == nil || !strings.Contains(err.Error(), "rate limit exceeded until") {
		t.Fatalf("expected local rate-limit skip error, got %v", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected follow-up GET during backoff to make 0 HTTP hits, got total %d", hits.Load())
	}

	// After reset passes, requests resume normally.
	now = now.Add(3 * time.Minute)
	if _, err := conn.doGETPage(context.Background(), srv.URL+"/repos/sayaya1090/nerv/pulls/2", &dst); err != nil {
		t.Fatalf("expected GET after reset to succeed, got %v", err)
	}
	if hits.Load() != 2 {
		t.Fatalf("expected 2 total HTTP hits after reset, got %d", hits.Load())
	}
}

func TestGitHubConnector_RetryAfter429Backoff(t *testing.T) {
	now := time.Date(2026, 12, 10, 5, 0, 0, 0, time.UTC)
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Retry-After", "30")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()

	conn, err := NewGitHubConnector(config.IntegrationProfile{
		Name:       "github-nerv",
		Provider:   "github",
		Repo:       "sayaya1090/nerv",
		APIBaseURL: srv.URL,
		Zone:       zone.Secure,
	}, true)
	if err != nil {
		t.Fatalf("NewGitHubConnector: %v", err)
	}
	conn.nowFn = func() time.Time { return now }

	var dst map[string]any
	_, _ = conn.doGETPage(context.Background(), srv.URL+"/repos/sayaya1090/nerv/issues", &dst)
	_, err = conn.doGETPage(context.Background(), srv.URL+"/repos/sayaya1090/nerv/issues", &dst)
	if err == nil || !strings.Contains(err.Error(), "rate limit exceeded until") {
		t.Fatalf("expected Retry-After backoff error, got %v", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected 1 HTTP hit due to 429 Retry-After backoff, got %d", hits.Load())
	}
}
