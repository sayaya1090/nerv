package connector

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestGitHubPRChangeContract(t *testing.T) {
	g := budgetFixture(t, func(w http.ResponseWriter, r *http.Request) { t.Error("unexpected read") })
	g.prof.WebhookSecretEnv = "TEST_1443_KEY"
	t.Setenv(g.prof.WebhookSecretEnv, "test")
	for _, event := range []string{"pull_request", "workflow_run", "check_run", "check_suite", "status"} {
		t.Run(event, func(t *testing.T) {
			sha := strings.Repeat("a", 40)
			body := fmt.Sprintf(`{"repository":{"full_name":"org/repo"},"%s":{"number":12,"updated_at":"2026-12-31T10:39:52+09:00","pull_requests":[{"number":12},{"number":12}]},"sha":"%s","updated_at":"2026-12-31T10:39:52+09:00"}`, event, sha)
			headers := map[string]string{"X-GitHub-Event": event}
			if _, _, err := g.VerifyAndParseWebhook(headers, []byte(body)); err == nil {
				t.Fatal("unsigned")
			}
			headers["X-Hub-Signature-256"] = SignHMACSHA256("test", []byte(body))
			if _, _, err := g.VerifyAndParseWebhook(headers, []byte(body)); err != nil {
				t.Fatal(err)
			}
			changes := g.PullRequestChanges(headers, []byte(body))
			if len(changes) != 1 || changes[0].CIOnly != (event != "pull_request") || changes[0].ProviderAt.UTC().Format(time.RFC3339) != "2026-12-31T01:39:52Z" {
				t.Fatal(changes)
			}
			if event == "status" && changes[0].HeadSHA != sha || event != "status" && changes[0].Number != 12 {
				t.Fatal(changes)
			}
			foreign := []byte(strings.Replace(body, "org/repo", "another/repo", 1))
			headers["X-Hub-Signature-256"] = SignHMACSHA256("test", foreign)
			if _, _, err := g.VerifyAndParseWebhook(headers, foreign); err == nil || len(g.PullRequestChanges(headers, foreign)) != 0 {
				t.Fatal("foreign repo")
			}
		})
	}
}
