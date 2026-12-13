package connector_test

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/adapter/connector"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestReleaseArtifactsBoundToProviderAttempt(t *testing.T) {
	for _, provider := range []string{"github", "gitlab"} {
		t.Run(provider, func(t *testing.T) {
			sha := strings.Repeat("a", 40)
			wf, attempt := "ci.yml", 2
			if provider == "gitlab" {
				wf, attempt = "pipeline", 67
			}
			check := delivery.CIWorkflowCheck{Repo: "org/repo", RunID: "22", CommitSHA: sha, Workflow: wf}
			if provider == "github" {
				check.Attempt = attempt
			}
			report := map[string]any{"version": 1, "repository": check.Repo, "candidate_sha": sha, "workflow": wf, "run_id": "22", "job_id": "bench", "platform": "linux", "attempt": attempt, "job_status": "passed", "report_complete": true, "tests": []map[string]string{{"id": "boot", "outcome": "passed"}, {"id": "resume", "outcome": "skipped"}}}
			raw, _ := json.Marshal(report)
			var blob bytes.Buffer
			z := zip.NewWriter(&blob)
			entry, _ := z.Create("test/results.json")
			_, _ = entry.Write(raw)
			if err := z.Close(); err != nil {
				t.Fatal(err)
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/repos/org/repo/actions/runs/22/artifacts":
					if r.URL.Query().Get("name") != "linux-2" {
						t.Errorf("unexpected artifact %s", r.URL.RawQuery)
					}
					fmt.Fprint(w, `{"total_count":1,"artifacts":[{"id":7,"name":"linux-2"}]}`)
				case "/repos/org/repo/actions/artifacts/7/zip":
					_, _ = w.Write(blob.Bytes())
				case "/api/v4/projects/org/repo/pipelines/22/jobs":
					fmt.Fprint(w, `[{"id":67,"name":"bench","status":"success"}]`)
				case "/api/v4/projects/org/repo/jobs/67/artifacts/test/results.json":
					_, _ = w.Write(raw)
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			profile := config.IntegrationProfile{Name: "ci", Repo: check.Repo, Zone: zone.Open, APIBaseURL: srv.URL}
			var ci port.CIReportProvider
			var err error
			if provider == "github" {
				ci, err = connector.NewGitHubConnector(profile, true)
			} else {
				ci, err = connector.NewGitLabConnector(profile, true)
			}
			if err != nil {
				t.Fatal(err)
			}
			got, err := ci.FetchReleaseReport(t.Context(), check, "linux", "bench", "test/results.json")
			if err != nil {
				t.Fatal(err)
			}
			for _, tc := range []struct {
				id   string
				pass bool
			}{{"boot", true}, {"resume", false}, {"absent", false}} {
				err := got.Verify(check, "bench", "linux", []delivery.TestRequirement{{ID: tc.id, Platforms: []string{"linux"}}})
				if (err == nil) != tc.pass {
					t.Errorf("%s: %v", tc.id, err)
				}
			}
			check.CommitSHA = strings.Repeat("b", 40)
			if got.Verify(check, "bench", "linux", nil) == nil {
				t.Fatal("accepted another candidate's report")
			}
			if _, err = ci.FetchReleaseReport(t.Context(), check, "linux", "bench", "missing.json"); err == nil {
				t.Fatal("accepted missing report")
			}
		})
	}
}

func TestStageDispatchReturnsQueryableRun(t *testing.T) {
	sha := strings.Repeat("a", 40)
	for _, provider := range []string{"github", "gitlab"} {
		t.Run(provider, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/repos/org/repo/commits/main", "/api/v4/projects/org/repo/repository/commits/main":
					_ = json.NewEncoder(w).Encode(map[string]string{"sha": sha, "id": sha})
				case "/repos/org/repo/actions/workflows/ci.yml/dispatches":
					var body struct {
						ReturnDetails bool `json:"return_run_details"`
					}
					if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&body) != nil || !body.ReturnDetails {
						t.Error("missing run detail request")
					}
					fmt.Fprint(w, `{"workflow_run_id":22}`)
				case "/api/v4/projects/org/repo/pipeline":
					fmt.Fprint(w, `{"id":22}`)
				case "/api/v4/projects/org/repo/pipelines/22":
					_ = json.NewEncoder(w).Encode(map[string]any{"id": 22, "status": "success", "sha": sha})
				case "/repos/org/repo/actions/runs/22":
					_ = json.NewEncoder(w).Encode(map[string]any{"id": 22, "repository": map[string]string{"full_name": "org/repo"}, "head_sha": sha, "status": "completed", "conclusion": "success", "path": ".github/workflows/ci.yml"})
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			profile := config.IntegrationProfile{Name: "ci", Repo: "org/repo", Zone: zone.Open, APIBaseURL: srv.URL, AllowOutboundPush: true}
			var ci port.ReleaseRunDispatcher
			var err error
			wf := "ci.yml"
			if provider == "github" {
				ci, err = connector.NewGitHubConnector(profile, true)
			} else {
				ci, err = connector.NewGitLabConnector(profile, true)
				wf = "pipeline"
			}
			if err != nil {
				t.Fatal(err)
			}
			id, err := ci.DispatchReleaseRun(t.Context(), wf, "main", sha, nil)
			if err != nil || id != "22" {
				t.Fatalf("run %q: %v", id, err)
			}
			check, err := ci.FetchReleaseRun(t.Context(), wf, sha, id)
			if err != nil || check.RunID != id || check.Status != delivery.CIStatusPassed {
				t.Fatalf("check %+v: %v", check, err)
			}
			if _, err := ci.FetchReleaseRun(t.Context(), wf, strings.Repeat("b", 40), id); err == nil {
				t.Fatal("run from wrong revision accepted")
			}
		})
	}
}

func TestGitHubDispatchUsesImmutableCandidateTagWhenBranchAdvances(t *testing.T) {
	candidateSHA := "e23b0bb883ecde93c0539fd051d609add76d4930"
	newerMainSHA := "6dcf43a000000000000000000000000000000000"
	expectedTag := "nerv-candidate-e23b0bb883ec"
	var createdRef, createdSHA, dispatchedRef string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/repos/org/repo/commits/main":
			_ = json.NewEncoder(w).Encode(map[string]string{"sha": newerMainSHA})
		case r.Method == http.MethodGet && r.URL.Path == "/repos/org/repo/git/ref/tags/"+expectedTag:
			http.NotFound(w, r)
		case r.Method == http.MethodPost && r.URL.Path == "/repos/org/repo/git/refs":
			var body struct {
				Ref string `json:"ref"`
				SHA string `json:"sha"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			createdRef, createdSHA = body.Ref, body.SHA
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"ref": body.Ref, "object": map[string]string{"sha": body.SHA}})
		case r.Method == http.MethodPost && r.URL.Path == "/repos/org/repo/actions/workflows/deploy.yml/dispatches":
			var body struct {
				Ref string `json:"ref"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			dispatchedRef = body.Ref
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	gh, err := connector.NewGitHubConnector(config.IntegrationProfile{
		Name: "gh", Repo: "org/repo", Zone: zone.Secure, APIBaseURL: srv.URL, AllowOutboundPush: true,
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := gh.DispatchReleaseWorkflow(t.Context(), "deploy.yml", "main", candidateSHA, nil); err != nil {
		t.Fatalf("DispatchReleaseWorkflow failed: %v", err)
	}
	if createdRef != "refs/tags/"+expectedTag || createdSHA != candidateSHA {
		t.Fatalf("expected candidate tag refs/tags/%s -> %s, got %s -> %s", expectedTag, candidateSHA, createdRef, createdSHA)
	}
	if dispatchedRef != expectedTag {
		t.Fatalf("expected workflow dispatched on candidate tag %s, got %s", expectedTag, dispatchedRef)
	}
}

func TestGitHubFetchReleaseArtifact(t *testing.T) {
	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	fw, err := zw.Create("docs/release-notes.md")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fw.Write([]byte("# v0.3.0 Release Notes\n- Markdown Hub\n"))
	_ = zw.Close()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/org/repo/actions/runs/55/artifacts":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"total_count": 1,
				"artifacts":   []map[string]any{{"id": 9, "name": "release-notes", "expired": false}},
			})
		case "/repos/org/repo/actions/artifacts/9/zip":
			w.Header().Set("Content-Type", "application/zip")
			_, _ = w.Write(zipBuf.Bytes())
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	gh, err := connector.NewGitHubConnector(config.IntegrationProfile{
		Name: "gh", Repo: "org/repo", Zone: zone.Secure, APIBaseURL: srv.URL,
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	check := delivery.CIWorkflowCheck{RunID: "55", Repo: "org/repo", Workflow: "post.yml", Status: delivery.CIStatusPassed}
	fname, raw, err := gh.FetchReleaseArtifact(t.Context(), check, "release-notes:docs/release-notes.md")
	if err != nil {
		t.Fatalf("FetchReleaseArtifact failed: %v", err)
	}
	if fname != "release-notes.md" || !strings.Contains(string(raw), "v0.3.0 Release Notes") {
		t.Fatalf("unexpected artifact: fname=%q body=%q", fname, string(raw))
	}
}
