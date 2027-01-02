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
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// Two overlapping views plus one subsequent refresh. Two merged PRs, two
// open on the same SHA. Running CI must prevent an actual merge.
func TestGitHubReleaseOverlap(t *testing.T) {
	prs, ci, refs, peak, merged, hits := measureReleaseOverlap(t)
	if merged != 2 || prs > 8 || ci > 4 || refs != 3 || peak > 6 || hits != 2 {
		t.Fatal("unexpected duplicate traffic or merged PR cache miss")
	}
}

func measureReleaseOverlap(t *testing.T) (prs, ci, refs, peak, merged, hits int) {
	s, _, rel := newBranchGuardFixture(t, 1, 2, 3, 4)
	var mu sync.Mutex
	var active int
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
	// Both operations have returned. No in-flight request can serve this
	// refresh. Only the two completed PRs are eligible for a stored hit.
	mu.Lock()
	beforeMerged, beforePR, beforeCI := merged, prs, ci
	mu.Unlock()
	inspect()
	mu.Lock()
	defer mu.Unlock()
	hits = 2 - (merged - beforeMerged)
	if prs-beforePR != 4-hits || ci == beforeCI {
		t.Fatal("mutable PR or CI was not refreshed")
	}
	t.Logf("PR GET=%d/12 CI GET=%d/6 branch GET=%d/3 peak=%d avoided=%d/18", prs, ci, refs, peak, 18-prs-ci)
	t.Logf("warm merged cache hits=%d/2 (%.1f%%), warm all PR hits=%d/4 (%.1f%%), warm CI GET=%d", hits, 100*float64(hits)/2, hits, 100*float64(hits)/4, ci-beforeCI)
	return

}

// Auto-merge must not trust a prior inspection if the branch or CI moved.
func TestGitHubReleaseFinalGuard(t *testing.T) {
	for _, change := range []string{"head", "draft", "base", "ci", "ci403", "lateCI", "lateTip", "clean"} {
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
					fmt.Fprintf(w, `{"number":2,"state":"open","draft":%t,"mergeable":true,"head":{"repo":{"full_name":"org/repo"},"sha":"%s","ref":"nerv/case-test"},"base":{"ref":"%s","sha":"%s"}}`, n == 3 && change == "draft", head, base, rel.Deployment.CandidateSHA)
				case path == "compare/"+sha+"..."+rel.Deployment.CandidateSHA:
					fmt.Fprint(w, `{"status":"behind","behind_by":1}`)
				case path == "actions/runs":
					n := ci.Add(1)
					if change == "ci403" && n == 2 {
						w.WriteHeader(403)
						return
					}
					conclusion := "success"
					if n == 2 && change == "ci" || n == 3 && change == "lateCI" {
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
					if change == "lateTip" {
						fmt.Fprintf(w, `{"commit":{"sha":"%s"}}`, strings.Repeat("f", 40))
						return
					}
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
			wantCI := int32(2)
			if change == "clean" || change == "lateTip" || change == "lateCI" {
				wantCI = 3
			}
			if ci.Load() != wantCI || !strings.HasPrefix(change, "ci") && prs.Load() != 3 || int(writes.Load()) != want || result.MergedCount != want {
				t.Fatalf("PR %d CI %d PUT %d result %+v", prs.Load(), ci.Load(), writes.Load(), result)
			}
		})
	}
}

func TestGitHubPermissionNoReleaseRetry(t *testing.T) {
	s, _, rel := newBranchGuardFixture(t)
	var reads, writes atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			reads.Add(1)
			fmt.Fprint(w, `{"number":42,"state":"open"}`)
		case http.MethodPatch:
			writes.Add(1)
			w.WriteHeader(403)
			fmt.Fprint(w, `{"message":"Resource not accessible by integration"}`)
		default:
			t.Errorf("unexpected method %s", r.Method)
		}
	}))
	defer srv.Close()
	g, err := connector.NewGitHubConnector(config.IntegrationProfile{Name: "gh", Provider: "github", Zone: zone.Secure, Repo: "org/repo", APIBaseURL: srv.URL, AllowOutboundPush: true}, true)
	if err != nil {
		t.Fatal(err)
	}
	s.WithConnectors(map[string]port.ExternalConnector{"gh": g})
	reason, closed := s.closeExternalIssueOnRelease(t.Context(), rel, delivery.Issue{IssueID: "ISS-42", Zone: zone.Secure, ExternalRef: "github:org/repo#42", SourceConnector: "gh", Status: delivery.IssueReleased})
	t.Logf("GET=%d PATCH=%d closed=%t reason=%s", reads.Load(), writes.Load(), closed, reason)
	if closed || reads.Load() != 1 || writes.Load() != 1 || !strings.Contains(reason, "403") {
		t.Fatal("permission failure retried or misclassified")
	}
}
