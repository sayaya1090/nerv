package connector_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/adapter/connector"
	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/app"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestGitHubAndJiraConnectorsTaintWebhookHMACSSRFAndNoWriteDown(t *testing.T) {
	ctx := context.Background()

	// Mock GitHub REST API Server (Issues + Pull Requests + Comment/Status Push)
	var mu sync.Mutex
	var postedComments []string
	var postedStatuses []string
	var sawAuthHeader string

	ghSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		sawAuthHeader = r.Header.Get("Authorization")
		mu.Unlock()

		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/orders/issues":
			// GitHub's /issues endpoint includes both real issues AND pull_request stubs;
			// GitHubConnector MUST skip the pull_request stub (#108) on /issues!
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{
					"number":   42,
					"title":    "N+1 query latency on team billing",
					"state":    "open",
					"html_url": "https://github.com/acme/orders/issues/42",
					"user":     map[string]any{"login": "alice"},
					"labels":   []map[string]any{{"name": "perf"}, {"name": "high"}},
				},
				{
					"number":       108,
					"title":        "PR stub returned by /issues",
					"state":        "open",
					"pull_request": map[string]any{"url": "https://api.github.com/repos/acme/orders/pulls/108"},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/orders/pulls":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{
					"number":   108,
					"title":    "Batch query chunking for #42",
					"body":     "Fixes #42 with 500-row IN batches",
					"state":    "open",
					"merged":   false,
					"html_url": "https://github.com/acme/orders/pull/108",
					"user":     map[string]any{"login": "bob"},
					"head":     map[string]any{"ref": "fix/batch-42", "sha": "deadbeef1234"},
					"base":     map[string]any{"ref": "main"},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/repos/acme/orders/issues/42/comments":
			b, _ := io.ReadAll(r.Body)
			mu.Lock()
			postedComments = append(postedComments, string(b))
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":1}`))
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/repos/acme/orders/statuses/"):
			b, _ := io.ReadAll(r.Body)
			mu.Lock()
			postedStatuses = append(postedStatuses, string(b))
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":2}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ghSrv.Close()

	t.Setenv("TEST_GH_TOKEN", "ghs_unit_test_tok")
	t.Setenv("TEST_GH_WEBHOOK_SECRET", "topsecret_hmac_key")

	ghConn, err := connector.NewExternalConnector(config.IntegrationProfile{
		Name:             "github",
		Provider:         "github",
		Repo:             "acme/orders",
		Zone:             zone.Open,
		APIBaseURL:       ghSrv.URL,
		SyncMode:         "envelope_only",
		AuthEnv:          "TEST_GH_TOKEN",
		WebhookSecretEnv: "TEST_GH_WEBHOOK_SECRET",
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	jiraConn := jiraFixture(t)
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, declass.New()).WithConnectors(map[string]port.ExternalConnector{
		"github": ghConn,
		"jira":   jiraConn,
	})

	// Pull Sync: imports Issue #42 into `open` zone, links PR #108, and marks `IsTainted == true`!
	sum1, err := svc.PullExternalConnector(ctx, "github")
	if err != nil {
		t.Fatalf("PullExternalConnector failed: %v", err)
	}
	if sum1.IssuesOpened != 1 || len(sum1.SyncedIssueID) != 1 {
		t.Fatalf("expected 1 issue opened with cross-linked PR, got %+v", sum1)
	}
	mu.Lock()
	gotAuth := sawAuthHeader
	mu.Unlock()
	if gotAuth != "Bearer ghs_unit_test_tok" {
		t.Fatalf("expected Authorization Bearer header from auth_env, got %q", gotAuth)
	}

	openIssues, err := svc.ListIssues(ctx, zone.Open)
	if err != nil {
		t.Fatal(err)
	}
	syncedID := sum1.SyncedIssueID[0]
	syncedIss, ok := openIssues[syncedID]
	if !ok || syncedIss.ExternalRef != "github:acme/orders#42" || !slices.Contains(syncedIss.ExternalPRRefs, "github:acme/orders#108") {
		t.Fatalf("unexpected synced issue envelope: %+v", syncedIss)
	}
	fbs, _ := svc.ListFeedback(ctx, zone.Open)
	fbMap := make(map[string]delivery.Feedback, len(fbs))
	for _, fb := range fbs {
		fbMap[fb.FeedbackID] = fb
	}
	if !syncedIss.IsTainted(fbMap) {
		t.Fatal("expected external open-zone GitHub issue to be automatically tainted")
	}

	// Re-pulling unchanged items MUST be idempotent (0 opened, 0 updated)!
	sum2, err := svc.PullExternalConnector(ctx, "github")
	if err != nil || sum2.IssuesOpened != 0 || sum2.IssuesUpdated != 0 {
		t.Fatalf("expected idempotent re-pull, got sum=%+v err=%v", sum2, err)
	}

	// Signed Webhook Verification: unsigned/wrong-secret webhooks MUST fail with ErrInvalidWebhookSignature;
	//    valid GitHub `pull_request` merged webhook transitions Issue #42 to `verified`!
	mergedPRPayload := []byte(`{
		"action": "closed",
		"pull_request": {
			"number": 108,
			"title": "Batch query chunking for #42",
			"body": "Fixes #42",
			"state": "closed",
			"merged": true,
			"user": {"login": "bob"},
			"head": {"ref": "fix/batch-42", "sha": "deadbeef1234"},
			"base": {"ref": "main"}
		}
	}`)
	if _, err := svc.HandleExternalWebhook(ctx, "github", map[string]string{
		"X-GitHub-Event":      "pull_request",
		"X-Hub-Signature-256": "sha256=" + strings.Repeat("0", 64),
	}, mergedPRPayload); !errors.Is(err, port.ErrInvalidWebhookSignature) {
		t.Fatalf("expected invalid HMAC signature to fail with ErrInvalidWebhookSignature, got %v", err)
	}

	validSig := connector.SignHMACSHA256("topsecret_hmac_key", mergedPRPayload)
	if _, err := svc.HandleExternalWebhook(ctx, "github", map[string]string{
		"X-GitHub-Event":      "pull_request",
		"X-Hub-Signature-256": validSig,
	}, mergedPRPayload); err != nil {
		t.Fatalf("valid signed GitHub PR webhook failed: %v", err)
	}
	afterMerge, _ := svc.ListIssues(ctx, zone.Open)
	if afterMerge[syncedID].Status != delivery.IssueVerified {
		t.Fatalf("expected merged PR webhook to advance issue #42 to verified, got %s", afterMerge[syncedID].Status)
	}

	checkJiraWebhook(t, svc)
	// No-Write-Down Enforcement:
	//    - A `secure` Case MUST NEVER push status out to an `open` GitHub connector!
	if _, err := svc.OpenCaseWithExternalRef(ctx, "CASE-SEC-99", "사내 기밀 케이스", "github:acme/orders#42", zone.Secure, 30, 2.0); err != nil {
		t.Fatal(err)
	}
	if err := svc.PushExternalGovernanceStatus(ctx, "github", "", "CASE-SEC-99"); !errors.Is(err, zone.ErrZoneWriteDownDenied) {
		t.Fatalf("expected secure -> open connector push to be blocked by ErrZoneWriteDownDenied, got %v", err)
	}
	//    - Pushing the `open` Issue status to the `open` GitHub connector succeeds cleanly!
	if err := svc.PushExternalGovernanceStatus(ctx, "github", syncedID, ""); err != nil {
		t.Fatalf("expected open -> open status push to succeed, got %v", err)
	}
	mu.Lock()
	commentCount := len(postedComments)
	mu.Unlock()
	if commentCount != 1 {
		t.Fatalf("expected 1 governance comment posted to GitHub issue #42, got %d", commentCount)
	}

	checkOtherConnectors(t, svc, map[string]port.ExternalConnector{"github": ghConn})
}

func TestGitHubPaginationFetchesAllPagesAndBlocksCrossOriginLinkSSRF(t *testing.T) {
	ctx := context.Background()

	// GitHub multi-page Link header + cross-origin Link SSRF rejection:
	var ghSrvURL string
	ghPages := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page := r.URL.Query().Get("page")
		switch r.URL.Path {
		case "/repos/acme/paged/issues":
			switch page {
			case "", "1":
				w.Header().Set("Link", fmt.Sprintf("<%s/repos/acme/paged/issues?state=open&per_page=100&page=2>; rel=\"next\"", ghSrvURL))
				_ = json.NewEncoder(w).Encode([]map[string]any{
					{"number": 1, "title": "Issue page 1", "state": "open", "user": map[string]any{"login": "a"}},
				})
			case "2":
				// Attempt cross-origin SSRF in page 2's Link header — must be ignored!
				w.Header().Set("Link", `<http://169.254.169.254/latest/meta-data>; rel="next"`)
				_ = json.NewEncoder(w).Encode([]map[string]any{
					{"number": 2, "title": "Issue page 2 (#10)", "state": "open", "user": map[string]any{"login": "b"}},
				})
			default:
				_ = json.NewEncoder(w).Encode([]any{})
			}
		case "/repos/acme/paged/pulls":
			switch page {
			case "", "1":
				w.Header().Set("Link", fmt.Sprintf("<%s/repos/acme/paged/pulls?state=open&per_page=100&page=2>; rel=\"next\"", ghSrvURL))
				_ = json.NewEncoder(w).Encode([]map[string]any{
					{"number": 10, "title": "PR page 1 for #2", "body": "Closes #2", "state": "open", "user": map[string]any{"login": "c"}},
				})
			case "2":
				_ = json.NewEncoder(w).Encode([]map[string]any{
					{"number": 11, "title": "PR page 2 for #1", "body": "Fixes #1", "state": "open", "user": map[string]any{"login": "d"}},
				})
			default:
				_ = json.NewEncoder(w).Encode([]any{})
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ghPages.Close()
	ghSrvURL = ghPages.URL

	ghConn, err := connector.NewExternalConnector(config.IntegrationProfile{
		Name: "gh-paged", Provider: "github", Repo: "acme/paged", Zone: zone.Open,
		APIBaseURL: ghPages.URL, SyncMode: "envelope_only",
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	ghIss, ghPRs, err := ghConn.FetchOpenItems(ctx)
	if err != nil {
		t.Fatalf("GitHub paginated FetchOpenItems: %v", err)
	}
	if len(ghIss) != 2 || len(ghPRs) != 2 {
		t.Fatalf("expected 2 paginated GitHub issues and 2 PRs, got issues=%d prs=%d", len(ghIss), len(ghPRs))
	}
}

func TestGitHubIssueCommentSyncAndWebhooks(t *testing.T) {
	ctx := context.Background()

	// GitHub: polling fetches issue comments when comments > 0 and filters [NERV Governance] noise.
	ghSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/acme/web/issues":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"number": 7, "title": "로그인 실패", "body": "가끔 실패합니다.", "state": "open", "comments": 2, "html_url": "https://github.com/acme/web/issues/7", "user": map[string]any{"login": "alice"}},
			})
		case "/repos/acme/web/pulls":
			_ = json.NewEncoder(w).Encode([]map[string]any{})
		case "/repos/acme/web/issues/7/comments":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"id": 101, "body": "Safari 17에서 HTTP 502가 뜨며 세션이 풀립니다.", "created_at": "2026-12-04T01:00:00Z", "html_url": "https://github.com/acme/web/issues/7#issuecomment-101", "user": map[string]any{"login": "bob"}},
				{"id": 102, "body": "[NERV Governance] `CASE-1` - 상태=`active`", "created_at": "2026-12-04T01:05:00Z", "user": map[string]any{"login": "nerv-bot"}},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ghSrv.Close()

	t.Setenv("TEST_GH_COMMENT_SECRET", "top-secret")
	ghConn, err := connector.NewExternalConnector(config.IntegrationProfile{
		Name: "gh-comments", Provider: "github", Repo: "acme/web", Zone: zone.Secure,
		APIBaseURL: ghSrv.URL, WebhookSecretEnv: "TEST_GH_COMMENT_SECRET", SyncMode: "envelope_only",
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	issues, _, err := ghConn.FetchOpenItems(ctx)
	if err != nil {
		t.Fatalf("GitHub FetchOpenItems: %v", err)
	}
	if len(issues) != 1 || len(issues[0].Comments) != 1 || issues[0].Comments[0].Author != "bob" || !strings.Contains(issues[0].Comments[0].Body, "HTTP 502") {
		t.Fatalf("expected 1 filtered GitHub user comment, got %+v", issues)
	}

	// GitHub issue_comment webhook produces partial comment update.
	ghHookBody := []byte(`{"action":"created","issue":{"number":7,"title":"로그인 실패","body":"가끔 실패합니다.","state":"open","html_url":"https://github.com/acme/web/issues/7","user":{"login":"alice"}},"comment":{"id":103,"body":"크롬에서도 재현됩니다.","created_at":"2026-12-04T02:00:00Z","html_url":"https://github.com/acme/web/issues/7#issuecomment-103","user":{"login":"carol"}}}`)
	mac := hmac.New(sha256.New, []byte("top-secret"))
	_, _ = mac.Write(ghHookBody)
	sig := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	whIss, _, err := ghConn.VerifyAndParseWebhook(map[string]string{
		"X-GitHub-Event":      "issue_comment",
		"X-Hub-Signature-256": sig,
	}, ghHookBody)
	if err != nil {
		t.Fatalf("GitHub issue_comment webhook: %v", err)
	}
	if len(whIss) != 1 || !whIss[0].CommentsPartial || len(whIss[0].Comments) != 1 || whIss[0].Comments[0].ID != "103" {
		t.Fatalf("unexpected GitHub issue_comment webhook result: %+v", whIss)
	}
}

func TestGitHubPushGovernanceStatus_ClosesIssueEvenWhenCommentFails(t *testing.T) {
	ctx := context.Background()
	var commentAttempts, patchAttempts int
	var gotPatchState string

	ghSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/web/issues/77":
			if patchAttempts == 0 {
				fmt.Fprint(w, `{"number":77,"state":"open"}`)
			} else {
				fmt.Fprint(w, `{"number":77,"state":"closed","state_reason":"completed"}`)
			}
		case r.Method == http.MethodPost && r.URL.Path == "/repos/acme/web/issues/77/comments":
			commentAttempts++
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"message":"secondary rate limit"}`))
		case r.Method == http.MethodPatch && r.URL.Path == "/repos/acme/web/issues/77":
			patchAttempts++
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			gotPatchState = body["state"]
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"number":77,"state":"closed"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ghSrv.Close()

	t.Setenv("TEST_GH_CLOSE_TOK", "tok-close")
	ghConn, err := connector.NewExternalConnector(config.IntegrationProfile{
		Name: "gh-close", Provider: "github", Repo: "acme/web", Zone: zone.Secure,
		APIBaseURL: ghSrv.URL, AuthEnv: "TEST_GH_CLOSE_TOK", SyncMode: "envelope_only",
	}, true)
	if err != nil {
		t.Fatal(err)
	}

	err = ghConn.PushGovernanceStatus(ctx, port.ExternalStatusPush{
		TargetRef:   "github:acme/web#77",
		EntityKind:  "issue",
		EntityID:    "ISS-77",
		SourceZone:  zone.Secure,
		State:       "released",
		CommentBody: "릴리즈 반영 완료",
		CloseIssue:  true,
	})
	if err != nil {
		t.Fatalf("expected CloseIssue=true to succeed when PATCH succeeds despite comment 429, got err=%v", err)
	}
	if commentAttempts != 1 || patchAttempts != 1 || gotPatchState != "closed" {
		t.Fatalf("expected 1 comment attempt + 1 PATCH state=closed, got comment=%d patch=%d state=%q", commentAttempts, patchAttempts, gotPatchState)
	}
}

func TestGitHubReleaseCloseReadback(t *testing.T) {
	t.Setenv("TEST_GH_CLOSE_TOK", "fixture")
	for _, tc := range []struct {
		name, before, after string
		patches, comments   int
		wantErr             bool
	}{
		{"already completed", `{"number":7,"state":"closed","state_reason":"completed"}`, "", 0, 0, false},
		{"different resolution", `{"number":7,"state":"closed","state_reason":"not_planned"}`, "", 0, 0, true},
		{"pull request", `{"number":7,"state":"open","pull_request":{}}`, "", 0, 0, true},
		{"wrong target", `{"number":8,"state":"open"}`, "", 0, 0, true},
		{"stale readback", `{"number":7,"state":"open"}`, `{"number":7,"state":"open"}`, 1, 0, true},
		{"confirmed", `{"number":7,"state":"open"}`, `{"number":7,"state":"closed","state_reason":"completed"}`, 1, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			patches, comments := 0, 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.Method {
				case http.MethodGet:
					if patches == 0 {
						fmt.Fprint(w, tc.before)
					} else {
						fmt.Fprint(w, tc.after)
					}
				case http.MethodPatch:
					patches++
					var body map[string]string
					if json.NewDecoder(r.Body).Decode(&body) != nil || body["state"] != "closed" || body["state_reason"] != "completed" {
						t.Error(body)
					}
					fmt.Fprint(w, `{"number":7,"state":"closed","state_reason":"completed"}`)
				case http.MethodPost:
					comments++
				default:
					t.Error(r.Method)
				}
			}))
			defer srv.Close()
			g, err := connector.NewExternalConnector(config.IntegrationProfile{Name: "gh-close", Provider: "github", Repo: "acme/web", Zone: zone.Secure, APIBaseURL: srv.URL, AuthEnv: "TEST_GH_CLOSE_TOK", SyncMode: "envelope_only"}, true)
			if err != nil {
				t.Fatal(err)
			}
			req := port.ExternalStatusPush{TargetRef: "github:acme/web#7", EntityKind: "issue", SourceZone: zone.Secure, State: "released", CloseIssue: true}
			err = g.PushGovernanceStatus(t.Context(), req)
			if !tc.wantErr && err == nil {
				err = g.PushGovernanceStatus(t.Context(), req)
			}
			if (err != nil) != tc.wantErr || patches != tc.patches || comments != tc.comments {
				t.Fatal(err, patches, comments)
			}
		})
	}
}
