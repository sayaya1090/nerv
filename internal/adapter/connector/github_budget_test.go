package connector

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func budgetFixture(t *testing.T, handler http.HandlerFunc) *GitHubConnector {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	g, err := NewGitHubConnector(config.IntegrationProfile{Name: "test", Repo: "org/repo", Zone: zone.Secure, APIBaseURL: srv.URL, AllowOutboundPush: true}, true)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func TestGitHubBudgetPOST(t *testing.T) {
	for _, tc := range []struct {
		name                          string
		code                          int
		remaining, retry, msg, reason string
		wait                          time.Duration
	}{
		{"primary", 403, "0", "10", "limit", "기본 호출 한도", 120 * time.Second},
		{"secondary", 403, "18", "", "You have exceeded a secondary rate limit", "보조 호출 제한", time.Minute},
		{"retry", 429, "18", "30", "", "보조 호출 제한", 30 * time.Second},
		{"bounded", 429, "", "99999999", "", "보조 호출 제한", time.Hour},
		{"permission", 403, "18", "", "Resource not accessible by integration", "권한 부족", 0},
		{"unknown", 403, "18", "", "no details", "원인 미상", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Date(2026, 12, 29, 3, 0, 0, 0, time.UTC)
			reset := now.Add(120 * time.Second)
			var hits, posts atomic.Int32
			g := budgetFixture(t, func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				if r.Method == "POST" {
					if posts.Add(1) > 1 {
						w.WriteHeader(201)
						fmt.Fprint(w, `{"number":7,"state":"open","html_url":"https://github.com/org/repo/pull/7","head":{"ref":"fix","repo":{"full_name":"org/repo"}},"base":{"ref":"main","repo":{"full_name":"org/repo"}}}`)
						return
					}
					w.Header().Set("Retry-After", tc.retry)
					w.Header().Set("X-RateLimit-Remaining", tc.remaining)
					w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(reset.Unix(), 10))
					w.WriteHeader(tc.code)
					fmt.Fprintf(w, `{"message":"%s SECRET"}`, tc.msg)
					return
				}
				if r.URL.Query().Get("head") != "" {
					fmt.Fprint(w, "[]")
				} else {
					fmt.Fprint(w, `{"number":1}`)
				}
			})
			g.nowFn = func() time.Time { return now }
			req := port.CreatePRRequest{HeadBranch: "fix", BaseBranch: "main", Title: "change"}
			_, err := g.CreatePullRequest(t.Context(), req)
			if err == nil || !strings.Contains(err.Error(), tc.reason) || strings.Contains(err.Error(), "SECRET") || hits.Load() != 2 {
				t.Fatal(err, hits.Load())
			}
			if posts.Load() != 1 {
				t.Fatal("unexpected POST retry")
			}
			t.Logf("first POST=%d retries=%d error=%v", tc.code, posts.Load()-1, err)
			if tc.wait != 0 {
				if !strings.Contains(err.Error(), now.Add(tc.wait).Format(time.RFC3339)) {
					t.Fatal(err)
				}
				now = now.Add(tc.wait - time.Nanosecond)
				if _, e := g.GetPullRequestSummary(t.Context(), 1); e == nil {
					t.Fatal("GET during cooldown")
				}
				if e := g.doPOST(t.Context(), g.prof.APIBaseURL, nil); e == nil || hits.Load() != 2 {
					t.Fatal(e, hits.Load())
				}
				t.Logf("wait=%s cooldown outbound=%d", tc.wait, hits.Load()-2)
				now = now.Add(time.Nanosecond)
			}
			if _, e := g.GetPullRequestSummary(t.Context(), 1); e != nil || hits.Load() != 3 {
				t.Fatal(e, hits.Load())
			}
			if tc.wait > 0 {
				pr, e := g.CreatePullRequest(t.Context(), req)
				if e != nil || pr.Number != 7 || posts.Load() != 2 || hits.Load() != 5 {
					t.Fatal(pr, e, posts.Load(), hits.Load())
				}
				t.Logf("recovered at %s GET=200 POST=201 PR=#%d", now.Format(time.RFC3339), pr.Number)
			} else if posts.Load() != 1 {
				t.Fatal("permission failure triggered another POST")
			}

		})
	}
}

func TestGitHubBudgetRecovery(t *testing.T) {
	var hits atomic.Int32
	g := budgetFixture(t, func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		if r.Method == "POST" {
			t.Error("write escaped cooldown")
		}
		if n != 3 {
			w.WriteHeader(429)
			return
		}
		fmt.Fprint(w, "{}")
	})
	now := time.Now()
	g.nowFn = func() time.Time { return now }
	for i, wait := range []time.Duration{time.Minute, 2 * time.Minute, 0, time.Minute} {
		_, err := g.GetPullRequestSummary(t.Context(), 1)
		t.Logf("attempt=%d wait=%s err=%v", i+1, wait, err)
		if wait == 0 {
			if err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err == nil || !g.throttle.until.Equal(now.Add(wait)) {
			t.Fatal(err)
		}
		if _, e := g.CommentOnIssue(t.Context(), 1, "x"); e == nil || hits.Load() != int32(i+1) {
			t.Fatal(e, hits.Load())
		}
		now = now.Add(wait)
	}
}

func TestGitHubBudgetLostPOST(t *testing.T) {
	for _, status := range []int{201, 422, 502} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			var posts atomic.Int32
			g := budgetFixture(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method == "POST" {
					posts.Add(1)
					w.WriteHeader(status)
					return
				}
				if r.URL.Query().Get("head") != "org:fix" || r.URL.Query().Get("base") != "main" {
					t.Error(r.URL)
				}
				if posts.Load() == 0 {
					fmt.Fprint(w, "[]")
					return
				}
				fmt.Fprint(w, `[{"number":7,"state":"open","html_url":"https://github.com/org/repo/pull/7","head":{"ref":"fix","repo":{"full_name":"org/repo"}},"base":{"ref":"main","repo":{"full_name":"org/repo"}}}]`)
			})
			for range 2 {
				pr, e := g.CreatePullRequest(t.Context(), port.CreatePRRequest{HeadBranch: "fix", BaseBranch: "main", Title: "x"})
				if e != nil || !pr.Reused || pr.Number != 7 || posts.Load() != 1 {
					t.Fatal(pr, e, posts.Load())
				}
			}
		})
	}
}

func TestGitHubBudgetScopeAndLiveHead(t *testing.T) {
	var hits atomic.Int32
	g := budgetFixture(t, func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		fmt.Fprintf(w, `{"number":1,"merged":true,"merge_commit_sha":"%040d","head":{"sha":"%040d"}}`, n, n)
	})
	g.prof.AuthEnv = "NERV_GH_TEST_SCOPE"
	t.Setenv(g.prof.AuthEnv, "first")
	now := time.Now()
	g.nowFn = func() time.Time { return now }
	read := func(want int32) {
		pr, err := g.GetPullRequestSummary(t.Context(), 1)
		if err != nil || hits.Load() != want || pr.HeadSHA != fmt.Sprintf("%040d", want) {
			t.Fatal(pr, err, hits.Load())
		}
	}
	read(1)
	read(1)
	t.Setenv(g.prof.AuthEnv, "second")
	read(2)
	now = now.Add(6 * time.Minute)
	read(3)
	live, err := g.GetLivePullRequestSummary(t.Context(), 1)
	if err != nil || live.HeadSHA != fmt.Sprintf("%040d", 4) {
		t.Fatal(live, err)
	}
}
