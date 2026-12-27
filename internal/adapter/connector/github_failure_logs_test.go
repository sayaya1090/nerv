package connector

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestFailureExcerptKeepsGoFailureBeforeCleanup(t *testing.T) {
	raw := "--- FAIL: TestParallelPeerWorkReturnsToOriginalSession (3s)\n    peer_work_test.go:146: git merge: fatal: index.lock\n" +
		strings.Repeat("warn: injected delivery write failure\n", 200) + "FAIL\tinternal/app\nPost job cleanup."
	got := extractCIFailureLogExcerpt(raw, 512)
	if len(got) > 512 || !strings.Contains(got, "--- FAIL: TestParallelPeerWork") ||
		!strings.Contains(got, "fatal: index.lock") || !strings.Contains(got, "Post job cleanup.") {
		t.Fatalf("missing failure context: %s", got)
	}
}

func TestGitHubConnector_FetchRunFailureLogExtractsRedactsCachesAndCaps(t *testing.T) {
	t.Parallel()

	var jobsHits atomic.Int32
	var logHits atomic.Int32

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/actions/runs/777/jobs"):
			jobsHits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jobs": []map[string]any{
					{
						"id":         100,
						"name":       "go-test-core",
						"status":     "completed",
						"conclusion": "success",
						"steps": []map[string]any{
							{"name": "Run core tests", "conclusion": "success"},
						},
					},
					{
						"id":         200,
						"name":       "go-test-app",
						"status":     "completed",
						"conclusion": "failure",
						"steps": []map[string]any{
							{"name": "Checkout", "conclusion": "success"},
							{"name": "Run Go app tests", "conclusion": "failure"},
						},
					},
					{
						"id":         300,
						"name":       "console-smoke",
						"status":     "completed",
						"conclusion": "timed_out",
						"steps": []map[string]any{
							{"name": "Playwright smoke", "conclusion": "timed_out"},
						},
					},
				},
			})

		case strings.HasSuffix(r.URL.Path, "/actions/jobs/200/logs"):
			logHits.Add(1)
			http.Redirect(w, r, srv.URL+"/downloaded-logs/200", http.StatusFound)

		case r.URL.Path == "/downloaded-logs/200":
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte(
				"2026-12-17T09:27:55.1234567Z === RUN TestFoo\n" +
					"2026-12-17T09:27:56.1234567Z \x1b[31m--- FAIL: TestFoo (0.04s)\x1b[0m\n" +
					"2026-12-17T09:27:56.2000000Z     pipeline_test.go:73: git [add -A]: signal: segmentation fault ()\n" +
					"2026-12-17T09:27:56.3000000Z     debug token=super_secret_value_12345 ghp_abcdefghijklmnopqrstuvwxyz123456\n" +
					"2026-12-17T09:27:56.4000000Z     Authorization: Bearer secret_bearer_token_9876543210\n" +
					"2026-12-17T09:27:56.5000000Z FAIL\tgithub.com/sayaya1090/nerv/internal/app\t10.1s\n",
			))

		case strings.HasSuffix(r.URL.Path, "/actions/jobs/300/logs"):
			logHits.Add(1)
			w.Header().Set("Content-Type", "text/plain")
			var b strings.Builder
			for i := 0; i < 400; i++ {
				b.WriteString("2026-12-17T09:28:00.0000000Z verbose line padding to exceed max cap 0123456789abcdef0123456789abcdef\n")
			}
			b.WriteString("2026-12-17T09:28:01.0000000Z Error: Playwright timeout waiting for selector #console\n")
			_, _ = w.Write([]byte(b.String()))

		default:
			http.NotFound(w, r)
		}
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
		t.Fatal(err)
	}

	check := delivery.CIWorkflowCheck{
		Provider:   "github",
		Repo:       "sayaya1090/nerv",
		Workflow:   "ci.yml",
		CommitSHA:  "9f3fee2a22abd152aa9051911be6c2c217938034",
		Status:     delivery.CIStatusFailed,
		Conclusion: "failure",
		RunID:      "777",
		Attempt:    1,
	}

	summary, logText, err := conn.FetchRunFailureLog(context.Background(), check)
	if err != nil {
		t.Fatalf("FetchRunFailureLog: %v", err)
	}
	if !strings.Contains(summary, "go-test-app (Run Go app tests)") || !strings.Contains(summary, "console-smoke (Playwright smoke)") {
		t.Fatalf("unexpected failure summary: %q", summary)
	}
	if strings.Contains(summary, "go-test-core") {
		t.Fatalf("passing job must not appear in failure summary: %q", summary)
	}
	if !strings.Contains(logText, "--- FAIL: TestFoo") || !strings.Contains(logText, "Playwright timeout") {
		t.Fatalf("expected failure excerpts from both failed jobs, got:\n%s", logText)
	}
	if strings.Contains(logText, "ghp_abcdefghijklmnopqrstuvwxyz123456") ||
		strings.Contains(logText, "super_secret_value_12345") ||
		strings.Contains(logText, "secret_bearer_token_9876543210") {
		t.Fatalf("expected all secrets redacted from failure log, got:\n%s", logText)
	}
	if !strings.Contains(logText, "[REDACTED]") {
		t.Fatalf("expected [REDACTED] placeholder in failure log, got:\n%s", logText)
	}
	if len(logText) > maxCIFailureLogBytes {
		t.Fatalf("expected failure log length <= %d, got %d", maxCIFailureLogBytes, len(logText))
	}

	// Second call for the same (run_id, attempt) must hit cache with zero additional HTTP calls.
	summary2, logText2, err := conn.FetchRunFailureLog(context.Background(), check)
	if err != nil || summary2 != summary || logText2 != logText {
		t.Fatalf("cached call mismatch: err=%v sum=%q logLen=%d", err, summary2, len(logText2))
	}
	if jobsHits.Load() != 1 || logHits.Load() != 2 {
		t.Fatalf("expected 1 jobs hit and 2 log hits (cached on 2nd call), got jobs=%d logs=%d", jobsHits.Load(), logHits.Load())
	}
}

func TestGitHubConnector_FetchRunFailureLogFallsBackToSummaryWhenLogDownloadFails(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/actions/runs/888/jobs"):
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jobs": []map[string]any{
					{
						"id":         400,
						"name":       "build-linux",
						"status":     "completed",
						"conclusion": "failure",
						"steps": []map[string]any{
							{"name": "Compile binary", "conclusion": "failure"},
						},
					},
				},
			})
		case strings.HasSuffix(r.URL.Path, "/actions/jobs/400/logs"):
			w.WriteHeader(http.StatusForbidden)
		default:
			http.NotFound(w, r)
		}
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
		t.Fatal(err)
	}

	summary, logText, err := conn.FetchRunFailureLog(context.Background(), delivery.CIWorkflowCheck{
		RunID:      "888",
		Status:     delivery.CIStatusFailed,
		Conclusion: "failure",
	})
	if err != nil {
		t.Fatalf("expected graceful fallback to job/step summary on log 403, got err=%v", err)
	}
	if summary != "build-linux (Compile binary)" {
		t.Fatalf("expected summary %q, got %q", "build-linux (Compile binary)", summary)
	}
	if logText != "" {
		t.Fatalf("expected empty logText on 403, got %q", logText)
	}
}
