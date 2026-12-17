package connector

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestGitHubConnector_IncrementalSinceAndETag304SkipsCommentFetches(t *testing.T) {
	t.Parallel()

	var (
		mu             sync.Mutex
		issueCalls     int
		pullCalls      int
		commentCalls   []string
		seenQueries    []string
		seenIssueETags []string
		seenPullETags  []string
		phase          = 1
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		p := phase
		mu.Unlock()

		switch {
		case strings.HasSuffix(r.URL.Path, "/issues"):
			mu.Lock()
			issueCalls++
			seenQueries = append(seenQueries, r.URL.RawQuery)
			inm := r.Header.Get("If-None-Match")
			seenIssueETags = append(seenIssueETags, inm)
			mu.Unlock()

			switch p {
			case 1:
				w.Header().Set("ETag", `"issues-full-v1"`)
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode([]map[string]any{
					{
						"number":     10,
						"title":      "Issue 10",
						"body":       "Body 10",
						"state":      "open",
						"created_at": "2026-12-16T01:00:00Z",
						"updated_at": "2026-12-17T01:00:00Z",
						"comments":   2,
						"user":       map[string]any{"login": "alice"},
					},
					{
						"number":     11,
						"title":      "Issue 11",
						"body":       "Body 11",
						"state":      "open",
						"created_at": "2026-12-16T02:00:00Z",
						"updated_at": "2026-12-17T02:00:00Z",
						"comments":   1,
						"user":       map[string]any{"login": "bob"},
					},
				})
			case 2:
				w.Header().Set("ETag", `"issues-inc-empty-v1"`)
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`[]`))
			case 3:
				if inm == `"issues-inc-empty-v1"` {
					w.WriteHeader(http.StatusNotModified)
					return
				}
				w.WriteHeader(http.StatusInternalServerError)
			case 4:
				w.Header().Set("ETag", `"issues-inc-v2"`)
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode([]map[string]any{
					{
						"number":     11,
						"title":      "Issue 11 edited",
						"body":       "Body 11 updated",
						"state":      "open",
						"created_at": "2026-12-16T02:00:00Z",
						"updated_at": "2026-12-17T03:00:00Z",
						"comments":   2,
						"user":       map[string]any{"login": "bob"},
					},
				})
			}

		case strings.HasSuffix(r.URL.Path, "/pulls"):
			mu.Lock()
			pullCalls++
			inm := r.Header.Get("If-None-Match")
			seenPullETags = append(seenPullETags, inm)
			mu.Unlock()

			if inm == `"pulls-v1"` {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", `"pulls-v1"`)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{
					"number": 20,
					"title":  "Fix #10",
					"body":   "Closes #10",
					"state":  "open",
					"user":   map[string]any{"login": "dev"},
					"head":   map[string]any{"ref": "fix-10", "sha": "abc1234"},
					"base":   map[string]any{"ref": "main"},
				},
			})

		case strings.Contains(r.URL.Path, "/comments"):
			mu.Lock()
			commentCalls = append(commentCalls, r.URL.Path)
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"id": 1001, "body": "comment body", "created_at": "2026-12-17T02:30:00Z", "user": map[string]any{"login": "carol"}},
			})

		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	conn, err := NewGitHubConnector(config.IntegrationProfile{
		Name:       "github-inc",
		Provider:   "github",
		Repo:       "acme/nerv",
		APIBaseURL: srv.URL,
		Zone:       zone.Secure,
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	conn.nowFn = func() time.Time { return time.Date(2026, 12, 17, 2, 5, 0, 0, time.UTC) }

	// Phase 1: initial full pull (`state=open`, no `since`).
	iss1, prs1, err := conn.FetchOpenItems(context.Background())
	if err != nil {
		t.Fatalf("phase 1 FetchOpenItems: %v", err)
	}
	if len(iss1) != 2 || len(prs1) != 1 {
		t.Fatalf("phase 1: want 2 issues & 1 PR, got %d issues & %d PRs", len(iss1), len(prs1))
	}
	mu.Lock()
	if len(commentCalls) != 2 {
		t.Fatalf("phase 1: want 2 comment fetches, got %d (%v)", len(commentCalls), commentCalls)
	}
	commentCalls = nil
	phase = 2
	mu.Unlock()

	// Phase 2: incremental pull sends `state=all&since=2026-12-17T02:00:00Z`; pulls returns 304 Not Modified.
	iss2, prs2, err := conn.FetchOpenItems(context.Background())
	if err != nil {
		t.Fatalf("phase 2 FetchOpenItems: %v", err)
	}
	if len(iss2) != 0 || len(prs2) != 0 {
		t.Fatalf("phase 2: want 0 issues & 0 PRs on empty/304, got %d issues & %d PRs", len(iss2), len(prs2))
	}
	mu.Lock()
	if len(commentCalls) != 0 {
		t.Fatalf("phase 2: want 0 comment calls, got %v", commentCalls)
	}
	q2 := seenQueries[1]
	if !strings.Contains(q2, "state=all") || !strings.Contains(q2, "since=2026-12-17T02%3A00%3A00Z") {
		t.Fatalf("phase 2: expected incremental query with state=all and since, got %q", q2)
	}
	if seenPullETags[1] != `"pulls-v1"` {
		t.Fatalf("phase 2: expected pulls If-None-Match %q, got %q", `"pulls-v1"`, seenPullETags[1])
	}
	phase = 3
	mu.Unlock()

	// Phase 3: both issues & pulls return 304 Not Modified -> 0 items, 0 comment API calls!
	iss3, prs3, err := conn.FetchOpenItems(context.Background())
	if err != nil {
		t.Fatalf("phase 3 FetchOpenItems: %v", err)
	}
	if len(iss3) != 0 || len(prs3) != 0 {
		t.Fatalf("phase 3: want 0 issues & 0 PRs on 304, got %d issues & %d PRs", len(iss3), len(prs3))
	}
	mu.Lock()
	if seenIssueETags[2] != `"issues-inc-empty-v1"` {
		t.Fatalf("phase 3: expected issues If-None-Match %q, got %q", `"issues-inc-empty-v1"`, seenIssueETags[2])
	}
	if len(commentCalls) != 0 {
		t.Fatalf("phase 3: want 0 comment calls on 304, got %v", commentCalls)
	}
	phase = 4
	mu.Unlock()

	// Phase 4: only Issue #11 changed -> only #11 comment API is called and cursor advances to 03:00:00Z.
	iss4, prs4, err := conn.FetchOpenItems(context.Background())
	if err != nil {
		t.Fatalf("phase 4 FetchOpenItems: %v", err)
	}
	if len(iss4) != 1 || iss4[0].ExternalRef != "github:acme/nerv#11" || len(prs4) != 0 {
		t.Fatalf("phase 4: want only issue #11, got issues=%+v prs=%+v", iss4, prs4)
	}
	mu.Lock()
	if len(commentCalls) != 1 || !strings.HasSuffix(commentCalls[0], "/issues/11/comments") {
		t.Fatalf("phase 4: want only 1 comment call for #11, got %v", commentCalls)
	}
	mu.Unlock()
	if got := conn.getIssuesSince(); got != "2026-12-17T03:00:00Z" {
		t.Fatalf("phase 4: expected since cursor to advance to 2026-12-17T03:00:00Z, got %q", got)
	}
}

func TestGitHubConnector_FetchOpenItemsWithSkipSkipsCommentAPIAndPersistsCursor(t *testing.T) {
	t.Parallel()

	var (
		mu           sync.Mutex
		commentCalls []string
		seenQueries  []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/issues"):
			mu.Lock()
			seenQueries = append(seenQueries, r.URL.RawQuery)
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{
					"number":     101,
					"title":      "Linked issue",
					"body":       "Already in case",
					"state":      "open",
					"updated_at": "2026-12-17T04:00:00Z",
					"comments":   5,
					"user":       map[string]any{"login": "alice"},
				},
				{
					"number":     102,
					"title":      "Open unlinked issue",
					"body":       "Needs sync",
					"state":      "open",
					"updated_at": "2026-12-17T04:05:00Z",
					"comments":   1,
					"user":       map[string]any{"login": "bob"},
				},
			})
		case strings.HasSuffix(r.URL.Path, "/pulls"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[]`))
		case strings.Contains(r.URL.Path, "/comments"):
			mu.Lock()
			commentCalls = append(commentCalls, r.URL.Path)
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"id": 1, "body": "hi", "created_at": "2026-12-17T04:05:00Z", "user": map[string]any{"login": "bob"}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	stateDir := t.TempDir()
	prof := config.IntegrationProfile{
		Name:       "github-persist",
		Provider:   "github",
		Repo:       "acme/nerv",
		APIBaseURL: srv.URL,
		Zone:       zone.Secure,
	}
	conn1, err := NewGitHubConnector(prof, true)
	if err != nil {
		t.Fatal(err)
	}
	conn1.SetSyncStateDir(stateDir)

	issues, _, err := conn1.FetchOpenItemsWithSkip(context.Background(), func(extRef, _ string) bool {
		return extRef == "github:acme/nerv#101"
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(issues) != 1 || issues[0].ExternalRef != "github:acme/nerv#102" {
		t.Fatalf("expected only #102 returned when #101 skipped, got %+v", issues)
	}
	mu.Lock()
	if len(commentCalls) != 1 || !strings.HasSuffix(commentCalls[0], "/issues/102/comments") {
		t.Fatalf("expected comment API called only for #102, got %v", commentCalls)
	}
	mu.Unlock()

	// Simulate server restart with a brand new GitHubConnector pointing at the same syncStateDir.
	conn2, err := NewGitHubConnector(prof, true)
	if err != nil {
		t.Fatal(err)
	}
	conn2.SetSyncStateDir(stateDir)
	if _, _, err := conn2.FetchOpenItems(context.Background()); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	q2 := seenQueries[1]
	mu.Unlock()
	if !strings.Contains(q2, "state=all") || !strings.Contains(q2, "since=2026-12-17T04%3A05%3A00Z") {
		t.Fatalf("expected restarted connector to resume with persisted since cursor, got %q", q2)
	}
}
