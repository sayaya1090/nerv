package connector

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestGitHubConnectorCreatePullRequestAndReuse(t *testing.T) {
	t.Setenv("TEST_GH_PR_TOKEN", "ghp_test_secret_123")
	var postCount int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer ghp_test_secret_123" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/repos/acme/nerv/pulls" {
			postCount++
			if postCount == 1 {
				w.WriteHeader(http.StatusCreated)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"number":   42,
					"html_url": "https://github.com/acme/nerv/pull/42",
					"head":     map[string]any{"ref": "nerv/case-42", "repo": map[string]string{"full_name": "acme/nerv"}},
					"state":    "open",
					"base":     map[string]any{"ref": "main", "repo": map[string]string{"full_name": "acme/nerv"}},
				})
				return
			}
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = w.Write([]byte(`{"message":"A pull request already exists"}`))
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == "/repos/acme/nerv/pulls" {
			if postCount == 0 {
				_, _ = w.Write([]byte("[]"))
				return
			}
			_ = json.NewEncoder(w).Encode([]map[string]any{{
				"number":   42,
				"html_url": "https://github.com/acme/nerv/pull/42",
				"state":    "open",
				"head":     map[string]any{"ref": "nerv/case-42", "repo": map[string]string{"full_name": "acme/nerv"}},
				"base":     map[string]any{"ref": "main", "repo": map[string]string{"full_name": "acme/nerv"}},
			}})
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	provider, err := NewExternalConnector(config.IntegrationProfile{
		Name:              "gh-nerv",
		Provider:          "github",
		Repo:              "acme/nerv",
		Zone:              zone.Secure,
		APIBaseURL:        srv.URL,
		AuthEnv:           "TEST_GH_PR_TOKEN",
		AllowOutboundPush: true,
		AutoPR:            true,
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	conn := provider.(port.PullRequestCreator)
	if !conn.AutoPR() || conn.PushAuthToken() != "ghp_test_secret_123" {
		t.Fatalf("unexpected connector flags: autoPR=%v tok=%q", conn.AutoPR(), conn.PushAuthToken())
	}

	pr1, err := conn.CreatePullRequest(context.Background(), port.CreatePRRequest{
		HeadBranch: "nerv/case-42",
		BaseBranch: "main",
		Title:      "[CASE-42] Fix UI",
		Body:       "Summary",
	})
	if err != nil {
		t.Fatalf("first CreatePullRequest failed: %v", err)
	}
	if pr1.Number != 42 || pr1.URL != "https://github.com/acme/nerv/pull/42" || pr1.Reused {
		t.Fatalf("unexpected first PR: %+v", pr1)
	}

	pr2, err := conn.CreatePullRequest(context.Background(), port.CreatePRRequest{
		HeadBranch: "nerv/case-42",
		BaseBranch: "main",
		Title:      "[CASE-42] Fix UI",
		Body:       "Updated summary",
	})
	if err != nil {
		t.Fatalf("idempotent reuse CreatePullRequest failed: %v", err)
	}
	if postCount != 1 {
		t.Fatal(postCount)
	}
	if pr2.Number != 42 || !pr2.Reused {
		t.Fatalf("expected reused PR #42, got %+v", pr2)
	}
}
