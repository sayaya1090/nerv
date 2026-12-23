package connector

import (
	"context"
	"encoding/json"
	"io"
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

func TestGitLabConnector_OpsAndMergeAndBranchDelete(t *testing.T) {
	t.Setenv("TEST_GL_OPS_TOKEN", "glpat-secret-token-1234567890")

	var approvedCount atomic.Int32
	var discussionCount atomic.Int32
	var deleteCalls atomic.Int32
	var lastMergeBody map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("PRIVATE-TOKEN") != "glpat-secret-token-1234567890" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		path := r.URL.EscapedPath()
		w.Header().Set("Content-Type", "application/json")

		switch {
		case r.Method == http.MethodGet && path == "/api/v4/users":
			u := r.URL.Query().Get("username")
			switch u {
			case "alice":
				_ = json.NewEncoder(w).Encode([]map[string]any{{"id": 101, "username": "alice"}})
			case "bob":
				_ = json.NewEncoder(w).Encode([]map[string]any{{"id": 202, "username": "bob"}})
			default:
				_ = json.NewEncoder(w).Encode([]map[string]any{})
			}

		case r.Method == http.MethodPost && path == "/api/v4/projects/team%2Fapp/issues/7/notes":
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":         901,
				"body":       body["body"],
				"created_at": "2026-12-23T00:00:00Z",
				"author":     map[string]any{"username": "nerv-bot"},
			})

		case r.Method == http.MethodPost && path == "/api/v4/projects/team%2Fapp/issues":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"iid":       15,
				"title":     body["title"],
				"state":     "opened",
				"web_url":   "https://gitlab.example/team/app/-/issues/15",
				"labels":    []string{"bug", "p1"},
				"assignees": []map[string]any{{"id": 101, "username": "alice"}},
			})

		case r.Method == http.MethodGet && path == "/api/v4/projects/team%2Fapp/issues/15":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"iid":       15,
				"title":     "Existing",
				"state":     "opened",
				"web_url":   "https://gitlab.example/team/app/-/issues/15",
				"labels":    []string{"bug"},
				"assignees": []map[string]any{{"id": 101, "username": "alice"}},
			})

		case r.Method == http.MethodPut && path == "/api/v4/projects/team%2Fapp/issues/15":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			state := "opened"
			if body["state_event"] == "close" {
				state = "closed"
			}
			labels := []string{"bug"}
			if al, ok := body["add_labels"].(string); ok && al != "" {
				labels = append(labels, strings.Split(al, ",")...)
			}
			assignees := []map[string]any{{"id": 101, "username": "alice"}}
			if ids, ok := body["assignee_ids"].([]any); ok {
				assignees = nil
				for _, rawID := range ids {
					switch int(rawID.(float64)) {
					case 101:
						assignees = append(assignees, map[string]any{"id": 101, "username": "alice"})
					case 202:
						assignees = append(assignees, map[string]any{"id": 202, "username": "bob"})
					}
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"iid":       15,
				"title":     "Updated",
				"state":     state,
				"web_url":   "https://gitlab.example/team/app/-/issues/15",
				"labels":    labels,
				"assignees": assignees,
			})

		case r.Method == http.MethodGet && path == "/api/v4/projects/team%2Fapp/repository/branches/release%2Fstable":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"name":   "release/stable",
				"commit": map[string]any{"id": "deadbeef0123456789"},
			})

		case r.Method == http.MethodGet && path == "/api/v4/projects/team%2Fapp/merge_requests/12":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"iid":                   12,
				"title":                 "feat: gitlab parity",
				"description":           "Closes #15",
				"state":                 "opened",
				"draft":                 false,
				"has_conflicts":         false,
				"detailed_merge_status": "mergeable",
				"sha":                   "abcdef123456",
				"web_url":               "https://gitlab.example/team/app/-/merge_requests/12",
				"source_branch":         "nerv/case-379",
				"target_branch":         "main",
				"author":                map[string]any{"id": 101, "username": "alice"},
				"labels":                []string{"feature"},
				"assignees":             []map[string]any{{"id": 101, "username": "alice"}},
				"reviewers":             []map[string]any{{"id": 202, "username": "bob"}},
				"diff_refs": map[string]any{
					"base_sha":  "111111111111",
					"start_sha": "111111111111",
					"head_sha":  "abcdef123456",
				},
			})

		case r.Method == http.MethodGet && path == "/api/v4/projects/team%2Fapp/merge_requests/12/changes":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"changes": []map[string]any{
					{
						"old_path": "internal/gitlab_ops.go",
						"new_path": "internal/gitlab_ops.go",
						"new_file": true,
						"diff":     "@@ -0,0 +1,2 @@\n+package connector\n+func ok() {}\n",
					},
				},
			})

		case r.Method == http.MethodGet && path == "/api/v4/projects/team%2Fapp/merge_requests/12/approvals":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"approved_by": []map[string]any{
					{"user": map[string]any{"id": 202, "username": "bob"}},
				},
			})

		case r.Method == http.MethodGet && path == "/api/v4/projects/team%2Fapp/merge_requests/12/notes":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{
					"id":         10,
					"body":       "system event",
					"system":     true,
					"created_at": "2026-12-23T00:00:00Z",
					"author":     map[string]any{"username": "sys"},
				},
				{
					"id":         11,
					"body":       "Looks solid",
					"system":     false,
					"created_at": "2026-12-23T00:01:00Z",
					"author":     map[string]any{"username": "bob"},
				},
				{
					"id":         12,
					"body":       "Nit: rename var",
					"system":     false,
					"created_at": "2026-12-23T00:02:00Z",
					"author":     map[string]any{"username": "bob"},
					"position": map[string]any{
						"new_path": "internal/gitlab_ops.go",
						"new_line": 2,
					},
				},
			})

		case r.Method == http.MethodPost && path == "/api/v4/projects/team%2Fapp/merge_requests/12/approve":
			approvedCount.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"approved": true})

		case r.Method == http.MethodPost && path == "/api/v4/projects/team%2Fapp/merge_requests/12/notes":
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":         950,
				"body":       body["body"],
				"created_at": "2026-12-23T00:03:00Z",
				"author":     map[string]any{"username": "nerv-bot"},
			})

		case r.Method == http.MethodPost && path == "/api/v4/projects/team%2Fapp/merge_requests/12/discussions":
			discussionCount.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "disc-1"})

		case r.Method == http.MethodPut && path == "/api/v4/projects/team%2Fapp/merge_requests/12":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"iid":           12,
				"title":         "feat: updated MR",
				"state":         "opened",
				"source_branch": "nerv/case-379",
				"target_branch": "develop",
				"web_url":       "https://gitlab.example/team/app/-/merge_requests/12",
			})

		case r.Method == http.MethodPut && path == "/api/v4/projects/team%2Fapp/merge_requests/12/merge":
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &lastMergeBody)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"iid":               12,
				"state":             "merged",
				"squash_commit_sha": "feedface9999",
			})

		case r.Method == http.MethodDelete && path == "/api/v4/projects/team%2Fapp/repository/branches/nerv%2Fcase-379":
			n := deleteCalls.Add(1)
			if n == 1 {
				w.WriteHeader(http.StatusNoContent)
			} else {
				w.WriteHeader(http.StatusNotFound)
			}

		default:
			t.Errorf("unexpected gitlab request: %s %s", r.Method, path)
			http.Error(w, "not found", http.StatusNotFound)
		}
	}))
	defer srv.Close()

	conn, err := NewGitLabConnector(config.IntegrationProfile{
		Name:              "gl-app",
		Provider:          "gitlab",
		Repo:              "team/app",
		APIBaseURL:        srv.URL,
		AuthEnv:           "TEST_GL_OPS_TOKEN",
		Zone:              zone.Secure,
		AllowOutboundPush: true,
	}, true)
	if err != nil {
		t.Fatalf("NewGitLabConnector: %v", err)
	}
	ctx := context.Background()

	// 1. Issue comment / create / update / labels / assign / unassign
	cm, err := conn.CommentOnIssue(ctx, 7, "확인했습니다")
	if err != nil || cm.ID != 901 || cm.Author != "nerv-bot" {
		t.Fatalf("CommentOnIssue failed: %+v err=%v", cm, err)
	}
	created, err := conn.CreateIssue(ctx, port.GitHubIssueCreateRequest{
		Title:     "New issue",
		Body:      "details",
		Labels:    []string{"bug", "p1"},
		Assignees: []string{"alice"},
	})
	if err != nil || created.Number != 15 || created.State != "open" {
		t.Fatalf("CreateIssue failed: %+v err=%v", created, err)
	}
	closedState := "closed"
	updated, err := conn.UpdateIssue(ctx, 15, port.GitHubIssueUpdateRequest{State: &closedState})
	if err != nil || updated.State != "closed" {
		t.Fatalf("UpdateIssue failed: %+v err=%v", updated, err)
	}
	lbls, err := conn.AddIssueLabels(ctx, 15, []string{"urgent"})
	if err != nil || len(lbls) != 2 {
		t.Fatalf("AddIssueLabels failed: %v err=%v", lbls, err)
	}
	if err := conn.RemoveIssueLabel(ctx, 15, "urgent"); err != nil {
		t.Fatalf("RemoveIssueLabel failed: %v", err)
	}
	assigned, err := conn.AssignIssue(ctx, 15, []string{"bob"})
	if err != nil || len(assigned.Assignees) != 2 {
		t.Fatalf("AssignIssue failed: %+v err=%v", assigned, err)
	}
	unassigned, err := conn.UnassignIssue(ctx, 15, []string{"alice"})
	if err != nil || len(unassigned.Assignees) != 0 {
		t.Fatalf("UnassignIssue failed: %+v err=%v", unassigned, err)
	}

	// 2. BranchHead + MR Summary + MR Detail
	if sha, err := conn.BranchHead(ctx, "release/stable"); err != nil || sha != "deadbeef0123456789" {
		t.Fatalf("BranchHead failed: sha=%q err=%v", sha, err)
	}
	summary, err := conn.GetPullRequestSummary(ctx, 12)
	if err != nil || summary.Number != 12 || summary.Mergeable == nil || !*summary.Mergeable {
		t.Fatalf("GetPullRequestSummary failed: %+v err=%v", summary, err)
	}
	detail, err := conn.GetPullRequestDetail(ctx, 12)
	if err != nil {
		t.Fatalf("GetPullRequestDetail failed: %v", err)
	}
	if len(detail.Files) != 1 || detail.Files[0].Status != "added" || detail.Files[0].Additions != 2 {
		t.Fatalf("unexpected MR files: %+v", detail.Files)
	}
	if len(detail.Reviews) != 2 || detail.Reviews[0].State != "APPROVED" || detail.Reviews[1].State != "COMMENTED" {
		t.Fatalf("unexpected MR reviews: %+v", detail.Reviews)
	}
	if len(detail.Comments) != 1 || detail.Comments[0].Path != "internal/gitlab_ops.go" || detail.Comments[0].Line != 2 {
		t.Fatalf("unexpected MR inline comments: %+v", detail.Comments)
	}

	// 3. SubmitPRReview (APPROVE + inline discussion) + RequestPRReviewers + UpdatePullRequest
	rv, err := conn.SubmitPRReview(ctx, 12, port.GitHubPRReviewRequest{
		Event:    "APPROVE",
		Body:     "LGTM!",
		CommitID: "abcdef123456",
		Comments: []port.GitHubInlineComment{{Path: "internal/gitlab_ops.go", Line: 2, Body: "Nice!"}},
	})
	if err != nil || rv.State != "APPROVED" || approvedCount.Load() != 1 || discussionCount.Load() != 1 {
		t.Fatalf("SubmitPRReview failed: %+v approved=%d disc=%d err=%v", rv, approvedCount.Load(), discussionCount.Load(), err)
	}
	if err := conn.RequestPRReviewers(ctx, 12, []string{"bob"}, nil); err != nil {
		t.Fatalf("RequestPRReviewers failed: %v", err)
	}
	newBase := "develop"
	updMR, err := conn.UpdatePullRequest(ctx, 12, port.GitHubPRUpdateRequest{Base: &newBase})
	if err != nil || updMR.BaseRef != "develop" {
		t.Fatalf("UpdatePullRequest failed: %+v err=%v", updMR, err)
	}

	// 4. MergePullRequest + DeleteBranch (safety guard + idempotency)
	mRes, err := conn.MergePullRequest(ctx, 12, port.GitHubPRMergeRequest{
		MergeMethod: "squash",
		CommitTitle: "feat: gitlab parity",
		SHA:         "abcdef123456",
	})
	if err != nil || !mRes.Merged || mRes.SHA != "feedface9999" {
		t.Fatalf("MergePullRequest failed: %+v err=%v", mRes, err)
	}
	if squash, _ := lastMergeBody["squash"].(bool); !squash {
		t.Fatalf("expected squash=true in merge payload, got %+v", lastMergeBody)
	}
	for _, bad := range []string{"main", "master", "develop", "../nerv/case-1", "nerv/bad branch"} {
		if err := conn.DeleteBranch(ctx, bad); err == nil {
			t.Fatalf("expected DeleteBranch(%q) to be refused", bad)
		}
	}
	if err := conn.DeleteBranch(ctx, "nerv/case-379"); err != nil {
		t.Fatalf("DeleteBranch 204 failed: %v", err)
	}
	if err := conn.DeleteBranch(ctx, "nerv/case-379"); err != nil {
		t.Fatalf("DeleteBranch 404 should be idempotent, got: %v", err)
	}

	// 5. Read-only connector rejects writes fail-closed.
	roConn, err := NewGitLabConnector(config.IntegrationProfile{
		Name:              "gl-ro",
		Provider:          "gitlab",
		Repo:              "team/app",
		APIBaseURL:        srv.URL,
		Zone:              zone.Secure,
		AllowOutboundPush: false,
	}, true)
	if err != nil {
		t.Fatalf("NewGitLabConnector ro: %v", err)
	}
	if _, err := roConn.CommentOnIssue(ctx, 7, "nope"); err == nil {
		t.Fatalf("expected CommentOnIssue on read-only connector to fail")
	}
	if _, err := roConn.MergePullRequest(ctx, 12, port.GitHubPRMergeRequest{}); err == nil {
		t.Fatalf("expected MergePullRequest on read-only connector to fail")
	}
}

func TestGitLabConnector_FetchRunFailureLogExtractsRedactsAndCaches(t *testing.T) {
	t.Setenv("TEST_GL_LOG_TOKEN", "glpat-log-token-9876543210")

	var jobsCalls atomic.Int32
	var traceCalls atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.EscapedPath()
		switch {
		case path == "/api/v4/projects/team%2Fapp/pipelines/444/jobs":
			jobsCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"id": 501, "name": "unit-test", "stage": "test", "status": "failed"},
				{"id": 502, "name": "lint", "stage": "verify", "status": "failed"},
			})

		case path == "/api/v4/projects/team%2Fapp/jobs/501/trace":
			traceCalls.Add(1)
			_, _ = w.Write([]byte("\x1b[31m--- FAIL: TestGitLabPipeline (0.02s)\x1b[0m\n" +
				"    token=glpat-abcdefghijklmnop123456\n" +
				"    Authorization: Bearer super_secret_token_value_12345\n" +
				"FAIL\tgithub.com/sayaya1090/nerv/internal/adapter/connector\t0.10s\n"))

		case path == "/api/v4/projects/team%2Fapp/jobs/502/trace":
			traceCalls.Add(1)
			http.Error(w, "trace unavailable", http.StatusForbidden)

		default:
			http.Error(w, "not found", http.StatusNotFound)
		}
	}))
	defer srv.Close()

	conn, err := NewGitLabConnector(config.IntegrationProfile{
		Name:       "gl-app",
		Provider:   "gitlab",
		Repo:       "team/app",
		APIBaseURL: srv.URL,
		AuthEnv:    "TEST_GL_LOG_TOKEN",
		Zone:       zone.Secure,
	}, true)
	if err != nil {
		t.Fatalf("NewGitLabConnector: %v", err)
	}

	check := delivery.CIWorkflowCheck{
		Provider: "gitlab",
		Repo:     "team/app",
		Workflow: "pipeline",
		RunID:    "444",
		Status:   delivery.CIStatusFailed,
	}
	summary, logText, err := conn.FetchRunFailureLog(context.Background(), check)
	if err != nil {
		t.Fatalf("FetchRunFailureLog: %v", err)
	}
	if !strings.Contains(summary, "unit-test (test)") || !strings.Contains(summary, "lint (verify)") {
		t.Fatalf("unexpected failure summary: %q", summary)
	}
	if !strings.Contains(logText, "--- FAIL: TestGitLabPipeline") {
		t.Fatalf("expected failure excerpt in logText, got: %q", logText)
	}
	if strings.Contains(logText, "glpat-abcdefghijklmnop123456") || strings.Contains(logText, "super_secret_token_value_12345") {
		t.Fatalf("expected secrets to be redacted, got: %q", logText)
	}
	if !strings.Contains(logText, "[REDACTED]") {
		t.Fatalf("expected [REDACTED] marker in logText, got: %q", logText)
	}

	// Second call must hit cache without making new HTTP requests.
	summary2, logText2, err := conn.FetchRunFailureLog(context.Background(), check)
	if err != nil || summary2 != summary || logText2 != logText {
		t.Fatalf("cached FetchRunFailureLog mismatch: %q / %q err=%v", summary2, logText2, err)
	}
	if jobsCalls.Load() != 1 || traceCalls.Load() != 2 {
		t.Fatalf("expected cache hit on second call (jobs=%d trace=%d)", jobsCalls.Load(), traceCalls.Load())
	}
}
