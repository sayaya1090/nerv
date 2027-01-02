package connector

import (
	"reflect"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/port"
)

func TestGitHubBackMergeWake(t *testing.T) {
	const repo = "sayaya1090/nerv"
	sha := strings.Repeat("d", 40)
	pr := `{"number":1058,"head":{"ref":"release/v1","sha":"` + sha + `"},"base":{"ref":"main"}}`
	prefix := `{"repository":{"full_name":"sayaya1090/nerv"},`
	run := prefix + `"action":"completed","workflow_run":{"id":77,"path":".github/workflows/ci.yml","head_sha":"` + sha + `","pull_requests":[` + pr + `]}}`
	closed := prefix + `"action":"closed","pull_request":{"number":1058,"merged":true,"base":{"ref":"main"}}}`
	pulls := []port.PullRequestHint{{Number: 1058, Base: "main", Head: "release/v1", Revision: sha}}
	c := &GitHubConnector{}
	for _, tc := range []struct {
		name, event, body string
		want              port.BackMergeWake
	}{
		{"run", "workflow_run", run, port.BackMergeWake{Repository: repo, Workflow: "ci.yml", RunID: 77, Revision: sha, Pulls: pulls}},
		{"custom", "workflow_run", strings.Replace(run, "ci.yml", "custom.yml", 1), port.BackMergeWake{Repository: repo, Workflow: "custom.yml", RunID: 77, Revision: sha, Pulls: pulls}},
		{"review", "pull_request_review", prefix + `"pull_request":` + pr + "}", port.BackMergeWake{Repository: repo, Review: true, Pulls: pulls}},
		{"synchronize", "pull_request", prefix + `"action":"synchronize","pull_request":` + pr + "}", port.BackMergeWake{Repository: repo, Pulls: pulls}},
		{"merged", "pull_request", closed, port.BackMergeWake{Repository: repo, Pulls: []port.PullRequestHint{{Number: 1058, Base: "main"}}}},
		{"closed-unmerged", "pull_request", strings.Replace(closed, "true", "false", 1), port.BackMergeWake{}},
		{"pending", "workflow_run", strings.Replace(run, "completed", "requested", 1), port.BackMergeWake{}},
		{"wrong-path", "workflow_run", strings.Replace(run, ".github/workflows/", "", 1), port.BackMergeWake{}},
		{"wrong-event", "issues", run, port.BackMergeWake{}},
		{"malformed", "workflow_run", "{", port.BackMergeWake{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := c.BackMergeWake(map[string]string{"x-github-event": tc.event}, []byte(tc.body))
			if ok != (tc.want.Repository != "") || ok && !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %+v, %v want %+v", got, ok, tc.want)
			}
		})
	}
}
