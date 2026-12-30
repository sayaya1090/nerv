package connector

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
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

func TestBackMergeNervCIRead(t *testing.T) {
	const repo = "org/private"
	const root = "/repos/" + repo
	const file = ".github/workflows/ci.yml"
	head, base := strings.Repeat("a", 40), strings.Repeat("b", 40)
	clean := true
	pr := port.GitHubPRDetail{Number: 7, HeadRepo: repo, HeadRef: "release/v1", HeadSHA: head, BaseRef: "main", BaseSHA: base, State: "open", Mergeable: &clean, MergeableState: "clean"}
	policy := delivery.BackMergePolicy{Repo: repo, Connector: "gh", Base: pr.BaseRef, Branch: pr.HeadRef, BackMergeSettings: delivery.BackMergeSettings{BackMergeVerification: delivery.BackMergeNervCI, BackMergeMode: "case", PRUsage: "allowed", BackMergeMethod: "merge", BackMergeCI: "ci.yml", BackMergeCheck: "pr-gate"}}
	for _, tc := range []struct{ kind, want string }{
		{"ok", "ready"}, {"workflow_changed", "binding_error"}, {"workflow_unavailable", "ci_unknown"}, {"wrong_workflow", "ci_unknown"},
		{"missing", "ci_missing"}, {"other_pr", "ci_missing"}, {"wrong_sha", "ci_unknown"}, {"wrong_base", "behind"}, {"new_run", "ci_running"}, {"rerun", "ci_unknown"},
		{"failed", "ci_failed"}, {"cancelled", "ci_failed"}, {"unlinked_newer", "ci_unknown"}, {"incomplete_page", "ci_unknown"}, {"duplicate_run", "ci_unknown"},
		{"missing_job", "ci_unknown"}, {"duplicate_job", "ci_unknown"}, {"old_attempt", "ci_unknown"}, {"wrong_job_sha", "ci_unknown"}, {"other_run_job", "ci_unknown"},
		{"job_in_progress", "ci_running"}, {"job_skipped", "ci_failed"}, {"job_denied", "ci_unknown"}, {"job_partial", "ci_unknown"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			var reads atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" && r.URL.Path != "/graphql" {
					t.Error("unexpected write")
				}
				write := func(v any) {
					if err := json.NewEncoder(w).Encode(v); err != nil {
						t.Error(err)
					}
				}
				ref := func(name, sha string) map[string]any {
					return map[string]any{"ref": name, "sha": sha, "repo": map[string]string{"full_name": repo}}
				}
				link := map[string]any{"number": 7, "head": ref("release/v1", head), "base": ref("main", base)}
				switch r.URL.Path {
				case root + "/pulls/7":
					link["state"], link["mergeable"], link["mergeable_state"], link["body"] = "open", true, "clean", "NERV back-merge R "+head+" intent"
					write(link)
				case root + "/contents/" + file:
					rev := r.URL.Query().Get("ref")
					if rev != head && rev != base {
						t.Error("mutable ref")
					}
					if tc.kind == "workflow_unavailable" {
						w.WriteHeader(403)
						return
					}
					sha := strings.Repeat("c", 40)
					if tc.kind == "workflow_changed" && rev == head {
						sha = strings.Repeat("d", 40)
					}
					write(map[string]string{"type": "file", "path": file, "sha": sha})
				case root + "/actions/workflows/ci.yml/runs":
					if r.URL.Query().Get("head_sha") != head || r.URL.Query().Get("event") != "pull_request" {
						t.Error(r.URL)
					}
					second := reads.Add(1)%2 == 0
					run := func(id int) map[string]any {
						return map[string]any{"id": id, "head_repository": map[string]string{"full_name": repo}, "run_attempt": 2, "head_sha": head, "event": "pull_request", "path": file, "pull_requests": []any{link}, "status": "completed", "conclusion": "success"}
					}
					latest := run(42)
					runs := []any{latest, run(39)}
					switch tc.kind {
					case "wrong_workflow":
						latest["path"] = ".github/workflows/other.yml"
					case "missing":
						runs = []any{}
					case "other_pr":
						link["number"] = 8
					case "wrong_sha":
						latest["head_sha"] = base
					case "wrong_base":
						link["base"] = ref("main", head)
					case "new_run":
						if second {
							newer := run(43)
							newer["status"] = "queued"
							runs = append(runs, newer)
						}
					case "rerun":
						if second {
							latest["run_attempt"] = 3
						}
					case "failed":
						latest["conclusion"] = "failure"
					case "cancelled":
						latest["conclusion"] = "cancelled"
					case "unlinked_newer":
						latest["pull_requests"] = []any{}
					case "incomplete_page":
						w.Header().Set("Link", `<http://`+r.Host+r.URL.Path+`?page=2>; rel="next"`)
					case "duplicate_run":
						runs = append(runs, run(42))
					}
					write(map[string]any{"total_count": len(runs), "workflow_runs": runs})
				case root + "/actions/runs/42/jobs":
					if r.URL.Query().Get("filter") != "latest" {
						t.Error(r.URL)
					}
					job := map[string]any{"name": "pr-gate", "run_id": 42, "run_attempt": 2, "head_sha": head, "status": "completed", "conclusion": "success"}
					jobs := []any{job}
					switch tc.kind {
					case "missing_job":
						jobs = []any{}
					case "duplicate_job":
						jobs = append(jobs, job)
					case "old_attempt":
						job["run_attempt"] = 1
					case "wrong_job_sha":
						job["head_sha"] = base
					case "other_run_job":
						job["run_id"] = 39
					case "job_in_progress":
						job["status"] = "in_progress"
					case "job_skipped":
						job["conclusion"] = "skipped"
					case "job_denied":
						w.WriteHeader(403)
						return
					}
					total := len(jobs)
					if tc.kind == "job_partial" {
						total++
					}
					write(map[string]any{"jobs": jobs, "total_count": total})
				case "/graphql":
					write(map[string]any{"data": map[string]any{"repository": map[string]any{"pullRequest": map[string]any{"reviewDecision": nil, "headRefOid": head, "baseRefOid": base, "mergeStateStatus": "CLEAN"}}}})
				default:
					t.Error(r.URL)
					w.WriteHeader(404)
				}
			}))
			defer server.Close()
			g, err := NewGitHubConnector(config.IntegrationProfile{Name: "gh", Repo: repo, Zone: zone.Secure, Provider: "github", APIBaseURL: server.URL}, true)
			if err != nil {
				t.Fatal(err)
			}
			err = g.VerifyBackMergeCI(t.Context(), policy, pr)
			if (err == nil) != (tc.want == "ready") || err != nil && err.Error() != tc.want {
				t.Fatalf("case: want %s, got %v", tc.want, err)
			}
			reads.Store(0)
			gate := delivery.BackMergeMilestone{Repo: repo, Connector: "gh", Intent: "intent", Candidate: head, BaseBranch: "main", Branch: "release/v1", Workflow: "merge.yml", CIWorkflow: "ci.yml", RequiredCheck: "pr-gate", PRNumber: 7, Verification: delivery.BackMergeNervCI}
			got, err := g.InspectBackMerge(t.Context(), "R", gate)
			if got.Status != tc.want || err != nil && tc.want != "ci_unknown" {
				t.Fatalf("actions: want %s, got %+v %v", tc.want, got, err)
			}
		})
	}
}
