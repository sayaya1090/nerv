package connector

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/port"
)

type prReplayTransport func(*http.Request) (*http.Response, error)

func (f prReplayTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestGitHubPRConfirmation(t *testing.T) {
	const pr = `{"number":7,"state":"open","html_url":"https://github.com/org/repo/pull/7","head":{"ref":"fix","repo":{"full_name":"org/repo"}},"base":{"ref":"main","repo":{"full_name":"org/repo"}}}`
	wrongBase := strings.Replace(pr, `"main","repo":{"full_name":"org/repo"`, `"main","repo":{"full_name":"org/other"`, 1)
	for _, tc := range []struct {
		name, list, created string
	}{
		{"null", "null", ""},
		{"partial", "[]", ""},
		{"paginated", "[]", ""},
		{"oversized", "[]" + strings.Repeat(" ", maxConnectorResponseBytes-1), ""},
		{"multiple", "[" + pr + "," + pr + "]", ""},
		{"wrong-base", "[" + wrongBase + "]", ""},
		{"fork", "[]", strings.Replace(pr, `"full_name":"org/repo"`, `"full_name":"other/repo"`, 1)},
		{"missing-repo", "[]", strings.Replace(pr, `"repo":{"full_name":"org/repo"}`, `"repo":null`, 1)},
		{"wrong-target", "[]", wrongBase},
		{"closed", "[]", strings.Replace(pr, "open", "closed", 1)},
		{"merged", "[]", strings.Replace(pr, `"number"`, `"merged":true,"number"`, 1)},
		{"trailing", "[]", pr + "{}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var posts atomic.Int32
			var visible atomic.Bool
			g := budgetFixture(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost {
					posts.Add(1)
					w.WriteHeader(http.StatusCreated)
					_, _ = io.WriteString(w, tc.created)
					return
				}
				if visible.Load() {
					_, _ = io.WriteString(w, "["+pr+"]")
					return
				}
				switch tc.name {
				case "partial":
					w.WriteHeader(http.StatusPartialContent)
				case "paginated":
					w.Header().Set("Link", `<https://example.invalid/pulls?page=2>; rel="next"`)
				}
				_, _ = io.WriteString(w, tc.list)
			})
			req := port.CreatePRRequest{HeadBranch: "fix", BaseBranch: "main", Title: "test"}
			var want int32
			if tc.created != "" {
				want = 1
			}
			for range 2 {
				got, err := g.CreatePullRequest(t.Context(), req)
				if err == nil || got.Number != 0 || posts.Load() != want {
					t.Fatalf("unconfirmed result=%+v err=%v posts=%d want=%d", got, err, posts.Load(), want)
				}
			}
			visible.Store(true)
			got, err := g.CreatePullRequest(t.Context(), req)
			if err != nil || !got.Reused || got.Number != 7 || posts.Load() != want {
				t.Fatal(got, err, posts.Load())
			}
		})
	}
}

func TestGitHubConcurrentPRRedelivery(t *testing.T) {
	for _, visibility := range []string{"visible", "delayed", "lost-visible", "lost-delayed"} {
		t.Run(visibility, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				lost := strings.HasPrefix(visibility, "lost-")
				readable := strings.HasSuffix(visibility, "visible")
				const pr = `{"number":42,"html_url":"https://github.com/acme/nerv/pull/42","state":"open","head":{"ref":"nerv/case-42","repo":{"full_name":"acme/nerv"}},"base":{"ref":"main","repo":{"full_name":"acme/nerv"}}}`
				var posts atomic.Int32
				var visible atomic.Bool
				release := make(chan struct{})
				transport := prReplayTransport(func(r *http.Request) (*http.Response, error) {
					if r.URL.Path != "/repos/acme/nerv/pulls" {
						return nil, errors.New("wrong repository")
					}
					body := "[]"
					switch r.Method {
					case http.MethodGet:
						q := r.URL.Query()
						if q.Get("head") != "acme:nerv/case-42" || q.Get("base") != "main" || q.Get("state") != "open" {
							return nil, errors.New("wrong lookup")
						}
						if visible.Load() {
							body = "[" + pr + "]"
						}
					case http.MethodPost:
						posts.Add(1)
						<-release
						visible.Store(readable)
						if lost {
							return nil, io.ErrUnexpectedEOF
						}
						body = pr
					default:
						return nil, errors.New("unexpected request")
					}
					return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
				})
				g := &GitHubConnector{prof: config.IntegrationProfile{Repo: "acme/nerv", APIBaseURL: "https://example.invalid", AllowOutboundPush: true}, client: &http.Client{Transport: transport}}
				req := port.CreatePRRequest{HeadBranch: "nerv/case-42", BaseBranch: "main", Title: "test"}
				type outcome struct {
					pr  port.CreatedPR
					err error
				}
				start := func(ctx context.Context) <-chan outcome {
					done := make(chan outcome, 1)
					go func() { p, err := g.CreatePullRequest(ctx, req); done <- outcome{p, err} }()
					synctest.Wait()
					return done
				}
				first := start(t.Context())
				duplicate := start(t.Context())
				ctx, cancel := context.WithCancel(t.Context())
				waiter := start(ctx)
				cancel()
				synctest.Wait()
				select {
				case result := <-waiter:
					if !errors.Is(result.err, context.Canceled) {
						t.Errorf("canceled waiter returned %v", result.err)
					}
				default:
					t.Error("canceled waiter still blocked")
				}
				other := req
				other.BaseBranch = "develop"
				// The mock rejects this other lookup immediately. It must not
				// wait for the outstanding creation targeting main.
				otherCtx, stop := context.WithCancel(t.Context())
				otherDone := make(chan error, 1)
				go func() {
					_, err := g.CreatePullRequest(otherCtx, other)
					otherDone <- err
				}()
				synctest.Wait()
				select {
				case err := <-otherDone:
					if err == nil {
						t.Error("unexpected success for another base")
					}
				default:
					t.Error("another base was blocked")
				}
				stop()
				close(release)
				a, b := <-first, <-duplicate
				if len(g.prCreates) != 0 {
					t.Fatal("creation guard retained after request")
				}
				if posts.Load() != 1 {
					t.Fatalf("posts=%d first=%+v duplicate=%+v", posts.Load(), a, b)
				}
				if lost && !readable {
					if a.err == nil || a.pr.Number != 0 {
						t.Fatal("lost response with no visible PR returned success", a)
					}
				} else if a.err != nil || a.pr.Number != 42 || a.pr.Reused != lost {
					t.Fatal("unexpected creation or recovery result", a)
				}
				if readable {
					if b.err != nil || !b.pr.Reused || b.pr.Number != 42 {
						t.Fatal(b)
					}
				} else if b.err == nil || b.pr.Number != 0 {
					t.Fatal("unconfirmed PR returned")
				}
				t.Logf("posts=%d reused=%t", posts.Load(), b.pr.Reused)
			})
		})
	}
}

func TestGitHubSequentialPRRedelivery(t *testing.T) {
	for _, scenario := range []string{"created", "lost", "malformed", "timeout", "server-error", "unprocessable", "canceled"} {
		t.Run(scenario, func(t *testing.T) {
			const pr = `{"number":7,"state":"open","html_url":"https://github.com/org/repo/pull/7","head":{"ref":"fix","repo":{"full_name":"org/repo"}},"base":{"ref":"main","repo":{"full_name":"org/repo"}}}`
			now := time.Unix(1000, 0)
			firstCtx, cancel := context.WithCancel(t.Context())
			defer cancel()
			const authEnv = "TEST_GITHUB_SEQUENTIAL_TOKEN"
			token := "first"
			t.Setenv(authEnv, token)
			posts, reads := 0, 0
			visible := false
			transport := prReplayTransport(func(r *http.Request) (*http.Response, error) {
				if r.Header.Get("Authorization") != "Bearer "+token {
					t.Fatal("request used stale credentials")
				}
				body, code := "[]", http.StatusOK
				switch r.Method {
				case http.MethodGet:
					reads++
					if visible {
						body = "[" + pr + "]"
					}
				case http.MethodPost:
					posts++
					switch scenario {
					case "lost":
						return nil, io.ErrUnexpectedEOF
					case "malformed":
						body, code = "{", 201
					case "timeout":
						code = 408
					case "server-error":
						code = 502
					case "unprocessable":
						code = 422
					case "canceled":
						cancel()
						return nil, context.Canceled
					default:
						body, code = pr, 201
					}
				default:
					t.Fatal(r.Method)
				}
				return &http.Response{StatusCode: code, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
			})
			g := &GitHubConnector{
				prof:   config.IntegrationProfile{Repo: "org/repo", APIBaseURL: "https://example.invalid", AuthEnv: authEnv, AllowOutboundPush: true},
				client: &http.Client{Transport: transport},
				nowFn:  func() time.Time { return now },
			}
			req := port.CreatePRRequest{HeadBranch: "fix", BaseBranch: "main", Title: "test"}
			create := func() (port.CreatedPR, error) { return g.CreatePullRequest(t.Context(), req) }
			first, err := g.CreatePullRequest(firstCtx, req)
			if (err == nil) != (scenario == "created") || posts != 1 {
				t.Fatal(first, err, posts)
			}
			token = "retry"
			t.Setenv(authEnv, token)
			for _, elapsed := range []time.Duration{0, time.Minute - time.Nanosecond} {
				now = now.Add(elapsed)
				before := reads
				p, err := create()
				if err == nil || p.Number != 0 || posts != 1 || reads != before+1 {
					t.Fatalf("unconfirmed retry: posts=%d reads=%d pr=%+v err=%v", posts, reads, p, err)
				}
			}
			visible = true
			p, err := create()
			if err != nil || !p.Reused || p.Number != 7 || posts != 1 {
				t.Fatal(p, err, posts)
			}
			t.Logf("before expiry posts=%d reused=%t", posts, p.Reused)
			visible = false
			now = now.Add(time.Nanosecond)
			_, _ = create()
			if posts != 2 {
				t.Fatalf("explicit retry after expiry: posts=%d", posts)
			}
		})
	}
}
