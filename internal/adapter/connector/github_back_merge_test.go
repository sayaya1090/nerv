package connector

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestBackMergeRunBinding(t *testing.T) {
	sha := strings.Repeat("a", 40)
	result := fmt.Sprintf("ci_running 1058 created %s %s - 33", sha, sha)
	attempt := 2
	absent := false
	m := delivery.BackMergeMilestone{Intent: "test", Attempt: 3, Repo: "sayaya1090/nerv", Connector: "gh", Candidate: sha, Branch: "release/v1", Pending: true}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/sayaya1090/nerv/actions/workflows/back-merge.yml/dispatches":
			var req struct {
				Ref    string
				Inputs map[string]string
			}
			if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&req) != nil || req.Ref != "main" || req.Inputs["branch"] != m.Branch || req.Inputs["candidate"] != sha || req.Inputs["release"] != "R" {
				t.Error(req)
			}
			fmt.Fprint(w, `{"workflow_run_id":42}`)
		case "/repos/sayaya1090/nerv/actions/workflows/back-merge.yml/runs":
			if r.URL.Query().Get("page") == "" {
				if !absent {
					w.Header().Set("Link", `<http://`+r.Host+r.URL.Path+`?page=2>; rel="next"`)
				}
				fmt.Fprint(w, `{"workflow_runs":[{"id":43,"display_title":"bm-other-3"}]}`)
				return
			}
			fmt.Fprint(w, `{"workflow_runs":[{"id":42,"run_attempt":2,"display_title":"bm-test-3","event":"workflow_dispatch","path":".github/workflows/back-merge.yml","head_branch":"main","status":"completed","conclusion":"success","repository":{"full_name":"sayaya1090/nerv"}}]}`)
		case "/repos/sayaya1090/nerv/actions/runs/42/jobs":
			fmt.Fprintf(w, `{"jobs":[{"id":55,"run_id":42,"run_attempt":2,"name":"sync","conclusion":"success"},{"run_id":42,"run_attempt":%d,"name":"bm-result %s","conclusion":"success"}]}`, attempt, result)
		default:
			t.Errorf("unexpected API call %s", r.URL.Path)
		}
	}))
	defer server.Close()
	g, err := NewGitHubConnector(config.IntegrationProfile{Name: m.Connector, Repo: m.Repo, APIBaseURL: server.URL, Zone: zone.Secure, AllowOutboundPush: true}, true)
	if err != nil {
		t.Fatal(err)
	}
	if id, err := g.DispatchBackMerge(t.Context(), "R", m); err != nil || id != 42 {
		t.Fatal(id, err)
	}
	// Lost dispatch response: recover by exact intent, attempt and trusted ref.
	got, err := g.ObserveBackMerge(t.Context(), m)
	if err != nil || got.Status != "ci_running" || got.Pending || got.RunID != 42 || got.PRNumber != 1058 || !strings.HasSuffix(got.JobURL, "/job/55") || !strings.HasSuffix(got.CIURL, "/runs/33") {
		t.Fatal(got, err)
	}
	attempt = 1
	if _, err := g.ObserveBackMerge(t.Context(), m); err == nil {
		t.Fatal("accepted a result from a previous workflow attempt")
	}
	attempt = 2
	absent = true
	if _, err := g.ObserveBackMerge(t.Context(), m); err != port.ErrBackMergeRunAbsent {
		t.Fatal("missing run", err)
	}
	absent = false
	m.HeadSHA, m.BaseSHA, m.MergeSHA = sha, sha, sha
	for _, invalid := range []string{
		"ready 1058 reuse - - - 33",
		"ready 1058 reuse " + sha + " " + sha + " - 0",
		"merged 1058 reuse " + sha + " " + sha + " - 33",
		"contained 1058 reuse - - - 0",
	} {
		result = invalid
		if _, err := g.ObserveBackMerge(t.Context(), m); err == nil {
			t.Fatal("accepted incomplete result", invalid)
		}
	}
	result = fmt.Sprintf("ready 1058 reuse %s %s - 33", sha, sha)
	m.PRNumber = 44
	if _, err = g.ObserveBackMerge(t.Context(), m); err == nil {
		t.Fatal("PR substitution")
	}
	m.Attempt++
	if _, err = g.ObserveBackMerge(t.Context(), m); err == nil {
		t.Fatal("stale attempt")
	}
}

func TestCustomBackMergeRunBinding(t *testing.T) {
	m := delivery.BackMergeMilestone{Intent: "test", Attempt: 1, Repo: "acme/api", Connector: "acme-gh", Candidate: strings.Repeat("f", 40), Branch: "release/v2", BaseBranch: "trunk/stable", Workflow: "synchronize.yaml", CIWorkflow: "review.yml"}
	branch, path, repo := m.BaseBranch, m.Workflow, m.Repo
	duplicate := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/acme/api/actions/workflows/synchronize.yaml/dispatches":
			var request struct{ Ref string }
			if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&request) != nil || request.Ref != m.BaseBranch {
				t.Error(request)
			}
			fmt.Fprint(w, `{"workflow_run_id":11}`)
		case "/repos/acme/api/actions/workflows/synchronize.yaml/runs":
			if r.URL.Query().Get("branch") != m.BaseBranch {
				t.Error(r.URL)
			}
			run := fmt.Sprintf(`{"id":11,"display_title":"bm-test-1","event":"workflow_dispatch","path":".github/workflows/%s","head_branch":"%s","status":"queued","repository":{"full_name":"%s"}}`, path, branch, repo)
			if duplicate {
				run += "," + run
			}
			fmt.Fprintf(w, `{"workflow_runs":[%s]}`, run)
		default:
			t.Error("unexpected URL", r.URL)
		}
	}))
	defer server.Close()
	g, err := NewGitHubConnector(config.IntegrationProfile{Name: m.Connector, Repo: m.Repo, APIBaseURL: server.URL, Zone: zone.Secure, AllowOutboundPush: true}, true)
	if err != nil {
		t.Fatal(err)
	}
	if id, err := g.DispatchBackMerge(t.Context(), "R", m); err != nil || id != 11 {
		t.Fatal(id, err)
	}
	if result, err := g.ObserveBackMerge(t.Context(), m); err != nil || result.RunID != 11 {
		t.Fatal(result, err)
	}
	reject := func() {
		t.Helper()
		if _, err := g.ObserveBackMerge(t.Context(), m); err == nil {
			t.Fatal("accepted unrelated or ambiguous run")
		}
	}
	branch = "main"
	reject()
	branch, path = m.BaseBranch, "back-merge.yml"
	reject()
	path, repo = m.Workflow, "fork/api"
	reject()
	repo, duplicate = m.Repo, true
	reject()
	m.Workflow = "../escape.yml"
	if _, err := g.DispatchBackMerge(t.Context(), "R", m); err == nil {
		t.Fatal("accepted invalid workflow path")
	}
}
