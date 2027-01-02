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

func TestGitLabConnectorCreateMergeRequestAndReuse(t *testing.T) {
	t.Setenv("TEST_GL_MR_TOKEN", "glpat_test_secret_456")
	var postCount int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("PRIVATE-TOKEN") != "glpat_test_secret_456" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if r.Method == http.MethodPost {
			postCount++
			if postCount == 1 {
				w.WriteHeader(http.StatusCreated)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"iid":           7,
					"web_url":       "https://gitlab.example/acme/nerv/-/merge_requests/7",
					"source_branch": "nerv/case-7",
					"target_branch": "main",
				})
				return
			}
			w.WriteHeader(http.StatusConflict)
			return
		}
		if r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode([]map[string]any{{
				"iid":           7,
				"web_url":       "https://gitlab.example/acme/nerv/-/merge_requests/7",
				"source_branch": "nerv/case-7",
				"target_branch": "main",
			}})
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	conn, err := NewGitLabConnector(config.IntegrationProfile{
		Name:              "gl-nerv",
		Provider:          "gitlab",
		Repo:              "acme/nerv",
		Zone:              zone.Secure,
		APIBaseURL:        srv.URL,
		AuthEnv:           "TEST_GL_MR_TOKEN",
		AllowOutboundPush: true,
		AutoPR:            true,
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	mr1, err := conn.CreatePullRequest(context.Background(), port.CreatePRRequest{
		HeadBranch: "nerv/case-7",
		BaseBranch: "main",
		Title:      "[CASE-7] Fix",
	})
	if err != nil || mr1.Number != 7 || mr1.Reused {
		t.Fatalf("unexpected MR1: %+v err=%v", mr1, err)
	}
	mr2, err := conn.CreatePullRequest(context.Background(), port.CreatePRRequest{
		HeadBranch: "nerv/case-7",
		BaseBranch: "main",
		Title:      "[CASE-7] Fix",
	})
	if err != nil || mr2.Number != 7 || !mr2.Reused {
		t.Fatalf("expected reused MR2: %+v err=%v", mr2, err)
	}
}
