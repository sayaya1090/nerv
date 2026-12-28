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
)

func TestBackMergeReadOnly(t *testing.T) {
	head, base := strings.Repeat("a", 40), strings.Repeat("b", 40)
	const repo = "org/catalog"
	m := delivery.BackMergeMilestone{Repo: repo, Connector: "gh", Branch: "release/v2", BaseBranch: "stable", Workflow: "sync.yml", CIWorkflow: "test.yml", RequiredCheck: "quality-check", Candidate: head, Intent: strings.Repeat("1", 32), PRNumber: 7}
	for _, tc := range []struct{ kind, want string }{
		{"ok", "ready"}, {"lost_create", "ready"}, {"newer", "ci_running"}, {"failed", "ci_failed"}, {"stale_job", "ci_unknown"}, {"revoked", "approval"}, {"blocked", "protected"}, {"drift", "changed"}, {"oldbase", "behind"}, {"unbound", "binding_error"}, {"error", "ci_unknown"}, {"no_review_field", "ci_unknown"}, {"merged", "merged"}, {"missing", "ci_missing"}, {"unavailable", "ci_unknown"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			gate := m
			if tc.kind == "lost_create" {
				gate.PRNumber = 0
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/graphql" && r.Method != "GET" {
					t.Errorf("unexpected write %s", r.Method)
				}
				root := "/repos/" + repo
				write := func(v any) {
					if err := json.NewEncoder(w).Encode(v); err != nil {
						t.Error(err)
					}
				}
				ref := func(name, sha string) map[string]any {
					return map[string]any{"ref": name, "sha": sha, "repo": map[string]string{"full_name": repo}}
				}
				marker := "NERV back-merge R " + head + " " + m.Intent
				pr := map[string]any{"body": marker, "number": 7, "head": ref(m.Branch, head), "base": ref("stable", base), "state": "open", "mergeable": true, "mergeable_state": "clean"}
				switch r.URL.Path {
				case root + "/pulls":
					write([]any{pr})
				case root + "/pulls/7":
					if tc.kind == "unbound" {
						pr["body"] = "another PR"
					}
					if tc.kind == "merged" {
						pr["merged"] = true
						pr["merge_commit_sha"] = head
					}
					if tc.kind == "unavailable" {
						w.WriteHeader(403)
						return
					}
					write(pr)
				case root + "/actions/workflows/test.yml/runs":
					if r.URL.Query().Get("head_sha") != head || r.URL.Query().Get("event") != "pull_request" {
						t.Error(r.URL)
					}
					if tc.kind == "oldbase" {
						pr["base"] = ref("stable", head)
					}
					run := map[string]any{"id": 42, "run_attempt": 2, "head_sha": head, "head_repository": map[string]string{"full_name": repo}, "pull_requests": []any{pr}, "event": "pull_request", "status": "completed", "conclusion": "success"}
					runs := []any{run}
					if tc.kind == "newer" {
						copyRun := map[string]any{}
						for k, v := range run {
							copyRun[k] = v
						}
						copyRun["id"] = 43
						copyRun["status"] = "queued"
						runs = append(runs, copyRun)
					}
					if tc.kind == "failed" {
						run["conclusion"] = "failure"
					}
					if tc.kind == "missing" {
						runs = []any{}
					}
					write(map[string]any{"workflow_runs": runs})
				case root + "/actions/runs/42/jobs":
					attempt := 2
					if tc.kind == "stale_job" {
						attempt--
					}
					write(map[string]any{"jobs": []any{map[string]any{"run_id": 42, "run_attempt": attempt, "head_sha": head, "name": "quality-check", "status": "completed", "conclusion": "success"}}})
				case "/graphql":
					var request struct{ Query string }
					if json.NewDecoder(r.Body).Decode(&request) != nil || !strings.HasPrefix(request.Query, "query(") {
						t.Error("expected a read-only GraphQL query")
					}
					q := map[string]any{"reviewDecision": "APPROVED", "mergeStateStatus": "CLEAN", "headRefOid": head, "baseRefOid": base}
					switch tc.kind {
					case "revoked":
						q["reviewDecision"] = "CHANGES_REQUESTED"
					case "blocked":
						q["mergeStateStatus"] = "BLOCKED"
					case "drift":
						q["baseRefOid"] = head
					case "no_review_field":
						delete(q, "reviewDecision")
					case "error":
						fmt.Fprint(w, `{"errors":[{}]}`)
						return
					}
					write(map[string]any{"data": map[string]any{"repository": map[string]any{"pullRequest": q}}})
				default:
					t.Error("unexpected", r.URL)
					w.WriteHeader(404)
				}
			}))
			defer server.Close()
			g, err := NewGitHubConnector(config.IntegrationProfile{Name: "gh", Repo: repo, Zone: zone.Secure, Provider: "github", APIBaseURL: server.URL}, true)
			if err != nil {
				t.Fatal(err)
			}
			o, err := g.InspectBackMerge(t.Context(), "R", gate)
			if (err != nil) != (tc.kind == "unavailable") || o.Status != tc.want || o.PRNumber != 7 {
				t.Fatal(o, err)
			}
		})
	}
}
