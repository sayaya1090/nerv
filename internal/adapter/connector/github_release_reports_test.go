package connector_test

import (
	"archive/zip"
	"bytes"
	"encoding/json"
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

// Register the GitHub vectors together with their provider-specific tests.
func init() { reportProviders = append(reportProviders, "github") }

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
	gh, err := connector.NewExternalConnector(config.IntegrationProfile{
		Name: "gh", Provider: "github", Repo: "org/repo", Zone: zone.Secure, APIBaseURL: srv.URL, AllowOutboundPush: true,
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := gh.(port.ReleaseWorkflowDispatcher).DispatchReleaseWorkflow(t.Context(), "deploy.yml", "main", candidateSHA, nil); err != nil {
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
	gh, err := connector.NewExternalConnector(config.IntegrationProfile{
		Name: "gh", Provider: "github", Repo: "org/repo", Zone: zone.Secure, APIBaseURL: srv.URL,
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	check := delivery.CIWorkflowCheck{RunID: "55", Repo: "org/repo", Workflow: "post.yml", Status: delivery.CIStatusPassed}
	fname, raw, err := gh.(port.CIDeliverableProvider).FetchReleaseArtifact(t.Context(), check, "release-notes:docs/release-notes.md")
	if err != nil {
		t.Fatalf("FetchReleaseArtifact failed: %v", err)
	}
	if fname != "release-notes.md" || !strings.Contains(string(raw), "v0.3.0 Release Notes") {
		t.Fatalf("unexpected artifact: fname=%q body=%q", fname, string(raw))
	}
}
