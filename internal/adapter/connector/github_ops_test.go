package connector

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestGitHubConnectorOperationsFullSuite(t *testing.T) {
	t.Setenv("TEST_GH_OPS_TOKEN", "ghp_ops_secret")
	var lastGQLQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer ghp_ops_secret" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/nerv":
			_ = json.NewEncoder(w).Encode(map[string]string{"full_name": "acme/nerv", "default_branch": "stable/v3"})
		case r.Method == http.MethodPost && r.URL.Path == "/repos/acme/nerv/issues/10/comments":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": 901, "html_url": "https://github.com/acme/nerv/issues/10#issuecomment-901",
				"body": "확인했습니다", "user": map[string]any{"login": "nerv-bot"},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/repos/acme/nerv/issues":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"number": 11, "title": "새 이슈", "state": "open", "html_url": "https://github.com/acme/nerv/issues/11",
				"labels": []map[string]any{{"name": "bug"}}, "assignees": []map[string]any{{"login": "alice"}},
			})
		case r.Method == http.MethodPatch && r.URL.Path == "/repos/acme/nerv/issues/10":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"number": 10, "title": "수정된 제목", "state": "closed", "html_url": "https://github.com/acme/nerv/issues/10",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/repos/acme/nerv/issues/10/labels":
			_ = json.NewEncoder(w).Encode([]map[string]any{{"name": "bug"}, {"name": "ux"}})
		case r.Method == http.MethodDelete && r.URL.Path == "/repos/acme/nerv/issues/10/labels/bug":
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && r.URL.Path == "/repos/acme/nerv/issues/10/assignees":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"number": 10, "title": "이슈", "state": "open", "assignees": []map[string]any{{"login": "bob"}},
			})
		case r.Method == http.MethodDelete && r.URL.Path == "/repos/acme/nerv/issues/10/assignees":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"number": 10, "title": "이슈", "state": "open", "assignees": []map[string]any{},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/nerv/issues/10":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"node_id": "I_kwDO12345", "number": 10, "title": "이슈", "state": "open", "html_url": "https://github.com/acme/nerv/issues/10",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/graphql":
			var body struct {
				Query string `json:"query"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			lastGQLQuery = body.Query
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"pinIssue": map[string]any{"issue": map[string]any{"id": "I_kwDO12345"}}}})
		case r.Method == http.MethodGet && r.URL.EscapedPath() == "/repos/acme/nerv/branches/release%2Fstable":
			_ = json.NewEncoder(w).Encode(map[string]any{"commit": map[string]string{"sha": "deadbeef"}})
		case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/nerv/pulls/12":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"number": 12, "title": "UI 개편", "state": "open", "html_url": "https://github.com/acme/nerv/pull/12",
				"user": map[string]any{"login": "agy"}, "head": map[string]any{"repo": map[string]string{"full_name": "acme/nerv"}, "ref": "nerv/case-25", "sha": "abc1234"}, "base": map[string]any{"ref": "main"},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/nerv/pulls/12/files":
			_ = json.NewEncoder(w).Encode([]map[string]any{{
				"filename": "console.js", "status": "modified", "additions": 10, "deletions": 2, "changes": 12, "patch": "@@ -1 +1 @@\n-old\n+new",
			}})
		case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/nerv/pulls/12/reviews":
			_ = json.NewEncoder(w).Encode([]map[string]any{{"id": 1, "state": "COMMENTED", "user": map[string]any{"login": "rev"}}})
		case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/nerv/pulls/12/comments":
			_ = json.NewEncoder(w).Encode([]map[string]any{{"id": 2, "path": "console.js", "line": 10, "side": "RIGHT", "body": "좋습니다", "user": map[string]any{"login": "rev"}}})
		case r.Method == http.MethodPost && r.URL.Path == "/repos/acme/nerv/pulls/12/reviews":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": 77, "state": "APPROVED", "body": "LGTM", "user": map[string]any{"login": "nerv-bot"}})
		case r.Method == http.MethodPost && r.URL.Path == "/repos/acme/nerv/pulls/12/requested_reviewers":
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodPatch && r.URL.Path == "/repos/acme/nerv/pulls/12":
			_ = json.NewEncoder(w).Encode(map[string]any{"number": 12, "title": "수정된 PR", "state": "open"})
		case r.Method == http.MethodPut && r.URL.Path == "/repos/acme/nerv/pulls/12/merge":
			_ = json.NewEncoder(w).Encode(map[string]any{"merged": true, "sha": "deadbeef", "message": "Pull Request successfully merged"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	conn, err := NewGitHubConnector(config.IntegrationProfile{
		Name: "gh-nerv", Provider: "github", Repo: "acme/nerv", Zone: zone.Secure,
		APIBaseURL: srv.URL, AuthEnv: "TEST_GH_OPS_TOKEN", AllowOutboundPush: true,
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	if branch, err := conn.RepositoryDefaultBranch(ctx); err != nil || branch != "stable/v3" {
		t.Fatalf("metadata: %s %v", branch, err)
	}
	if sha, err := conn.BranchHead(ctx, "release/stable"); err != nil || sha != "deadbeef" {
		t.Fatalf("BranchHead: %s, %v", sha, err)
	}

	cm, err := conn.CommentOnIssue(ctx, 10, "확인했습니다")
	if err != nil || cm.ID != 901 {
		t.Fatalf("CommentOnIssue failed: %+v err=%v", cm, err)
	}
	cr, err := conn.CreateIssue(ctx, port.GitHubIssueCreateRequest{Title: "새 이슈", Labels: []string{"bug"}, Assignees: []string{"alice"}})
	if err != nil || cr.Number != 11 {
		t.Fatalf("CreateIssue failed: %+v err=%v", cr, err)
	}
	title := "수정된 제목"
	st := "closed"
	up, err := conn.UpdateIssue(ctx, 10, port.GitHubIssueUpdateRequest{Title: &title, State: &st})
	if err != nil || up.State != "closed" {
		t.Fatalf("UpdateIssue failed: %+v err=%v", up, err)
	}
	lbls, err := conn.AddIssueLabels(ctx, 10, []string{"ux"})
	if err != nil || len(lbls) != 2 {
		t.Fatalf("AddIssueLabels failed: %v err=%v", lbls, err)
	}
	if err := conn.RemoveIssueLabel(ctx, 10, "bug"); err != nil {
		t.Fatalf("RemoveIssueLabel failed: %v", err)
	}
	as, err := conn.AssignIssue(ctx, 10, []string{"bob"})
	if err != nil || len(as.Assignees) != 1 || as.Assignees[0] != "bob" {
		t.Fatalf("AssignIssue failed: %+v err=%v", as, err)
	}
	un, err := conn.UnassignIssue(ctx, 10, []string{"bob"})
	if err != nil || len(un.Assignees) != 0 {
		t.Fatalf("UnassignIssue failed: %+v err=%v", un, err)
	}
	pinRes, err := conn.SetIssuePinned(ctx, 10, true)
	if err != nil || pinRes.Pinned == nil || !*pinRes.Pinned || !strings.Contains(lastGQLQuery, "pinIssue") {
		t.Fatalf("SetIssuePinned(true) failed: %+v err=%v query=%s", pinRes, err, lastGQLQuery)
	}
	unpinRes, err := conn.SetIssuePinned(ctx, 10, false)
	if err != nil || unpinRes.Pinned == nil || *unpinRes.Pinned || !strings.Contains(lastGQLQuery, "unpinIssue") {
		t.Fatalf("SetIssuePinned(false) failed: %+v err=%v query=%s", unpinRes, err, lastGQLQuery)
	}

	detail, err := conn.GetPullRequestDetail(ctx, 12)
	if err != nil || detail.HeadRepo != "acme/nerv" || detail.Number != 12 || len(detail.Files) != 1 || len(detail.Reviews) != 1 || len(detail.Comments) != 1 {
		t.Fatalf("GetPullRequestDetail failed: %+v err=%v", detail, err)
	}
	rev, err := conn.SubmitPRReview(ctx, 12, port.GitHubPRReviewRequest{
		Event: "APPROVE", Body: "LGTM",
		Comments: []port.GitHubInlineComment{{Path: "console.js", Line: 10, Body: "깔끔합니다"}},
	})
	if err != nil || rev.State != "APPROVED" {
		t.Fatalf("SubmitPRReview failed: %+v err=%v", rev, err)
	}
	if err := conn.RequestPRReviewers(ctx, 12, []string{"alice"}, nil); err != nil {
		t.Fatalf("RequestPRReviewers failed: %v", err)
	}
	prTitle := "수정된 PR"
	updPR, err := conn.UpdatePullRequest(ctx, 12, port.GitHubPRUpdateRequest{Title: &prTitle})
	if err != nil || updPR.Title != "수정된 PR" {
		t.Fatalf("UpdatePullRequest failed: %+v err=%v", updPR, err)
	}
	merged, err := conn.MergePullRequest(ctx, 12, port.GitHubPRMergeRequest{MergeMethod: "squash"})
	if err != nil || !merged.Merged || merged.SHA != "deadbeef" {
		t.Fatalf("MergePullRequest failed: %+v err=%v", merged, err)
	}

	// Read-only connector (AllowOutboundPush=false) must deny writes fail-closed.
	roConn, err := NewGitHubConnector(config.IntegrationProfile{
		Name: "gh-ro", Provider: "github", Repo: "acme/nerv", Zone: zone.Secure,
		APIBaseURL: srv.URL, AuthEnv: "TEST_GH_OPS_TOKEN", AllowOutboundPush: false,
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := roConn.CommentOnIssue(ctx, 10, "blocked"); err == nil {
		t.Fatalf("expected CommentOnIssue to fail when allow_outbound_push=false")
	}
	if _, err := roConn.GetPullRequestDetail(ctx, 12); err != nil {
		t.Fatalf("expected read-only GetPullRequestDetail to succeed, got %v", err)
	}
}
