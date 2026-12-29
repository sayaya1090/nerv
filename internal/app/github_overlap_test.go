package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/adapter/connector"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// Two overlapping views plus one subsequent refresh. Two merged PRs, two
// open on the same SHA. Running CI must prevent an actual merge.
func TestGitHubReleaseOverlap(t *testing.T) {
	s, _, rel := newBranchGuardFixture(t, 1, 2, 3, 4)
	var mu sync.Mutex
	var active, peak, prs, ci, refs, merged int
	sha := strings.Repeat("b", 40)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		active++
		peak = max(peak, active)
		mu.Unlock()
		defer func() { mu.Lock(); active--; mu.Unlock() }()
		time.Sleep(35 * time.Millisecond)
		mu.Lock()
		defer mu.Unlock()
		path := strings.TrimPrefix(r.URL.Path, "/repos/org/repo/")
		var n int
		switch {
		case r.Method != "GET":
			t.Errorf("unsafe request %s", r.Method)
		case strings.HasPrefix(path, "pulls/"):
			prs++
			fmt.Sscanf(path, "pulls/%d", &n)
			if n > 2 {
				merged++
			}
			fmt.Fprintf(w, `{"number":%d,"merged":%t,"merge_commit_sha":"%s","state":"open","mergeable":true,"head":{"sha":"%s","ref":"nerv/case-test"},"base":{"ref":"%s"}}`, n, n > 2, rel.Deployment.CandidateSHA, sha, testDedicatedBranch)
		case path == "actions/runs":
			ci++
			fmt.Fprintf(w, `{"workflow_runs":[{"id":1,"path":".github/workflows/ci.yml","name":"ci","head_sha":"%s","status":"in_progress"}]}`, sha)
		case strings.HasPrefix(path, "branches/"):
			refs++
			fmt.Fprintf(w, `{"commit":{"sha":"%s"}}`, rel.Deployment.CandidateSHA)
		default:
			t.Errorf("unexpected %s", path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	g, err := connector.NewGitHubConnector(config.IntegrationProfile{Name: "gh", Provider: "github", Zone: zone.Secure, Repo: "org/repo", APIBaseURL: server.URL, AllowOutboundPush: true}, true)
	if err != nil {
		t.Fatal(err)
	}
	s.WithConnectors(map[string]port.ExternalConnector{"gh": g})
	inspect := func() {
		report := s.InspectReleasePRs(t.Context(), rel)
		if report == nil || report.MergedCount != 2 || report.OpenCount != 2 {
			t.Errorf("bad report %+v", report)
		}
	}
	var wg sync.WaitGroup
	wg.Go(inspect)
	result := s.AutoMergeReleasePRs(t.Context(), rel.ReleaseID, "squash", "test")
	wg.Wait()
	if len(result.SkippedPRs) != 2 || result.MergedCount != 0 {
		t.Fatalf("%+v", result)
	}
	inspect()
	mu.Lock()
	defer mu.Unlock()
	t.Logf("PR GET=%d/12 CI GET=%d/6 branch GET=%d/3 peak=%d avoided=%d/18 merged reused=%d/6", prs, ci, refs, peak, 18-prs-ci, 6-merged)
	if merged != 2 || prs > 8 || ci > 4 || refs != 3 || peak > 6 {
		t.Fatal("duplicate release traffic")
	}
}

// Auto-merge must not trust a prior inspection if the branch or CI moved.
func TestGitHubReleaseFinalGuard(t *testing.T) {
	for _, change := range []string{"head", "draft", "base", "ci", "ci403", "clean"} {
		t.Run(change, func(t *testing.T) {
			s, _, rel := newBranchGuardFixture(t, 2)
			var prs, ci, writes atomic.Int32
			sha := strings.Repeat("b", 40)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				path := strings.TrimPrefix(r.URL.Path, "/repos/org/repo/")
				switch {
				case path == "pulls/2" && r.Method == "GET":
					n := prs.Add(1)
					head, base := sha, testDedicatedBranch
					if n == 3 && change == "head" {
						head = strings.Repeat("c", 40)
					}
					if n == 3 && change == "base" {
						base = "main"
					}
					fmt.Fprintf(w, `{"number":2,"state":"open","draft":%t,"mergeable":true,"head":{"sha":"%s","ref":"nerv/case-test"},"base":{"ref":"%s"}}`, n == 3 && change == "draft", head, base)
				case path == "actions/runs":
					n := ci.Add(1)
					if change == "ci403" && n == 2 {
						w.WriteHeader(403)
						return
					}
					conclusion := "success"
					if n == 2 && change == "ci" {
						conclusion = "failure"
					}
					fmt.Fprintf(w, `{"workflow_runs":[{"id":1,"name":"ci","path":".github/workflows/ci.yml","head_sha":"%s","status":"completed","conclusion":"%s"}]}`, sha, conclusion)
				case path == "pulls/2/merge" && r.Method == "PUT":
					writes.Add(1)
					var body map[string]string
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["sha"] != sha {
						t.Error("missing SHA guard")
					}
					fmt.Fprintf(w, `{"merged":true,"sha":"%s"}`, rel.Deployment.CandidateSHA)
				case strings.HasPrefix(path, "branches/"):
					fmt.Fprintf(w, `{"commit":{"sha":"%s"}}`, rel.Deployment.CandidateSHA)
				case r.Method == "DELETE" && strings.HasPrefix(path, "git/refs/heads/nerv/"):
					w.WriteHeader(204)
				default:
					t.Errorf("unexpected %s %s", r.Method, path)
					w.WriteHeader(404)
				}
			}))
			defer server.Close()
			g, e := connector.NewGitHubConnector(config.IntegrationProfile{Name: "gh", Provider: "github", Zone: zone.Secure, Repo: "org/repo", APIBaseURL: server.URL, AllowOutboundPush: true}, true)
			if e != nil {
				t.Fatal(e)
			}
			s.WithConnectors(map[string]port.ExternalConnector{"gh": g})
			result := s.AutoMergeReleasePRs(t.Context(), rel.ReleaseID, "squash", "test")
			want := 0
			if change == "clean" {
				want = 1
			}
			if ci.Load() != 2 || !strings.HasPrefix(change, "ci") && prs.Load() != 3 || int(writes.Load()) != want || result.MergedCount != want {
				t.Fatalf("PR %d CI %d PUT %d result %+v", prs.Load(), ci.Load(), writes.Load(), result)
			}
		})
	}
}
