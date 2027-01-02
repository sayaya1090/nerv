package connector_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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

func TestConnectorTargetAndSecretGuards(t *testing.T) {
	// SSRF & Config Security Guards:
	//    - Open connector MUST block loopback and AWS/GCP link-local metadata IP 169.254.169.254!
	if err := connector.ValidateExternalTargetURL("http://169.254.169.254/latest/meta-data", zone.Open, false); !errors.Is(err, connector.ErrConnectorTargetBlocked) {
		t.Fatalf("expected metadata IP 169.254.169.254 blocked for open connector, got %v", err)
	}
	if err := connector.ValidateExternalTargetURL("http://127.0.0.1:8080/api", zone.Open, false); !errors.Is(err, connector.ErrConnectorTargetBlocked) {
		t.Fatalf("expected loopback IP blocked for open connector, got %v", err)
	}
	//    - Inline secret in nerv.toml MUST fail closed!
	badSecretToml := filepath.Join(t.TempDir(), "inline-secret.toml")
	_ = os.WriteFile(badSecretToml, []byte("[integrations.github]\nrepo = \"acme/orders\"\ntoken = \"ghp_leak\"\n"), 0o600)
	if _, err := config.Load(badSecretToml); err == nil {
		t.Fatal("expected inline secret token in [integrations.github] to fail config.Load")
	}
	//    - Airgapped tier MUST reject [integrations.github] fail-closed!
	badAirgapToml := filepath.Join(t.TempDir(), "airgap-conn.toml")
	_ = os.WriteFile(badAirgapToml, []byte("deployment_tier = \"airgapped\"\n[integrations.github]\nrepo = \"acme/orders\"\n"), 0o600)
	if _, err := config.Load(badAirgapToml); !errors.Is(err, config.ErrDeploymentTierViolation) {
		t.Fatalf("expected airgapped tier to reject external integration with ErrDeploymentTierViolation, got %v", err)
	}
}

func jiraFixture(t *testing.T) port.ExternalConnector {
	t.Helper()
	t.Setenv("TEST_JIRA_WEBHOOK_SECRET", "jira_hmac_key")
	jiraConn, err := connector.NewWebhookConnector(config.IntegrationProfile{
		Name:             "jira",
		Provider:         "jira",
		Project:          "ORD",
		Zone:             zone.Open,
		SyncMode:         "envelope_only",
		WebhookSecretEnv: "TEST_JIRA_WEBHOOK_SECRET",
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	return jiraConn
}

func checkJiraWebhook(t *testing.T, svc *app.Service) {
	t.Helper()
	ctx := t.Context()
	// Jira webhook payload with valid HMAC signature opens `jira:ORD-99`!
	jiraBody := []byte(`{"issue":{"key":"ORD-99","fields":{"summary":"Checkout timeout","issuetype":{"name":"Bug"},"priority":{"name":"Highest"},"status":{"name":"Open"},"reporter":{"displayName":"Ops"}}}}`)
	jiraSig := connector.SignHMACSHA256("jira_hmac_key", jiraBody)
	jiraSum, err := svc.HandleExternalWebhook(ctx, "jira", map[string]string{"X-Nerv-Signature-256": jiraSig}, jiraBody)
	if err != nil || jiraSum.IssuesOpened != 1 {
		t.Fatalf("expected Jira webhook to open 1 issue, got sum=%+v err=%v", jiraSum, err)
	}
}

func TestJiraGitLabAlertmanagerAndSlack(t *testing.T) {
	ctx := t.Context()
	st, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, declass.New()).WithConnectors(map[string]port.ExternalConnector{"jira": jiraFixture(t)})
	checkJiraWebhook(t, svc)
	if _, err := svc.OpenCaseWithExternalRef(ctx, "CASE-SEC-99", "사내 기밀 케이스", "jira:ORD-99", zone.Secure, 30, 2.0); err != nil {
		t.Fatal(err)
	}
	checkOtherConnectors(t, svc, nil)
}

func checkOtherConnectors(t *testing.T, svc *app.Service, peers map[string]port.ExternalConnector) {
	t.Helper()
	ctx := t.Context()
	var mu sync.Mutex
	// GitLab issues, Alertmanager incidents and Slack zone policy.
	var glNotes []string
	var slackPushes []string
	glSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/issues"):
			_, _ = w.Write([]byte(`[{"iid":9,"title":"GitLab DB timeout","description":"See !14","state":"opened","labels":["critical","perf"],"author":{"username":"gl-ops"}}]`))
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/merge_requests"):
			_, _ = w.Write([]byte(`[{"iid":14,"title":"Tune pool for #9","description":"Closes #9","state":"opened","sha":"abcdef123456","source_branch":"fix-9","target_branch":"main","author":{"username":"gl-dev"}}]`))
		case r.Method == http.MethodPost && strings.Contains(r.URL.Path, "/notes"):
			var b map[string]any
			_ = json.NewDecoder(r.Body).Decode(&b)
			mu.Lock()
			glNotes = append(glNotes, fmt.Sprint(b["body"]))
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":1}`))
		case r.Method == http.MethodPost && r.URL.Path == "/slack-hook":
			var b map[string]any
			_ = json.NewDecoder(r.Body).Decode(&b)
			mu.Lock()
			slackPushes = append(slackPushes, fmt.Sprint(b["text"]))
			mu.Unlock()
			_, _ = w.Write([]byte(`ok`))
		default:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer glSrv.Close()

	t.Setenv("TEST_GL_SEC", "gl_wh_secret")
	t.Setenv("TEST_AM_SEC", "am_wh_secret")
	t.Setenv("TEST_SLACK_SEC", "slack_signing_secret")

	glConn, err := connector.NewGitLabConnector(config.IntegrationProfile{
		Name: "gitlab", Provider: "gitlab", Repo: "platform/orders-svc",
		Zone: zone.Secure, APIBaseURL: glSrv.URL, SyncMode: "envelope_only", WebhookSecretEnv: "TEST_GL_SEC",
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	amConn, err := connector.NewIncidentConnector(config.IntegrationProfile{
		Name: "alertmanager", Provider: "alertmanager", Project: "orders-svc",
		Zone: zone.Secure, APIBaseURL: glSrv.URL, SyncMode: "envelope_only", WebhookSecretEnv: "TEST_AM_SEC",
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	slackOpenConn, err := connector.NewSlackConnector(config.IntegrationProfile{
		Name: "slack-open", Provider: "slack", Project: "#public-status",
		Zone: zone.Open, APIBaseURL: glSrv.URL + "/slack-hook", SyncMode: "envelope_only", WebhookSecretEnv: "TEST_SLACK_SEC",
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	slackSecConn, err := connector.NewSlackConnector(config.IntegrationProfile{
		Name: "slack-sec", Provider: "slack", Project: "#sec-ops",
		Zone: zone.Secure, APIBaseURL: glSrv.URL + "/slack-hook", SyncMode: "envelope_only", WebhookSecretEnv: "TEST_SLACK_SEC",
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	conns := map[string]port.ExternalConnector{
		"gitlab":       glConn,
		"alertmanager": amConn,
		"slack-open":   slackOpenConn,
		"slack-sec":    slackSecConn,
	}
	for name, c := range peers {
		conns[name] = c
	}
	svc.WithConnectors(conns)

	glSum, err := svc.PullExternalConnector(ctx, "gitlab")
	if err != nil || glSum.IssuesOpened != 1 || glSum.PRsLinked == 0 {
		t.Fatalf("expected GitLab pull to open 1 issue & link MR !14, got %+v err=%v", glSum, err)
	}
	if err := svc.PushExternalGovernanceStatus(ctx, "gitlab", glSum.SyncedIssueID[0], ""); err != nil {
		t.Fatalf("GitLab status push failed: %v", err)
	}
	mu.Lock()
	gotGLNotes := len(glNotes)
	mu.Unlock()
	if gotGLNotes != 1 {
		t.Fatalf("expected 1 GitLab governance note, got %d", gotGLNotes)
	}

	// Alertmanager firing -> opens untainted secure `incident` Issue (`canary_slo`), then resolved -> `verified`!
	amFiring := []byte(`{"status":"firing","alerts":[{"status":"firing","fingerprint":"fp9001","labels":{"alertname":"HighOrderLatency","severity":"critical","service":"orders-svc"},"annotations":{"summary":"p99 > 500ms"}}]}`)
	amSum, err := svc.HandleExternalWebhook(ctx, "alertmanager", map[string]string{
		"X-Nerv-Signature-256": connector.SignHMACSHA256("am_wh_secret", amFiring),
	}, amFiring)
	if err != nil || amSum.IssuesOpened != 1 {
		t.Fatalf("expected Alertmanager firing webhook to open 1 incident issue, got %+v err=%v", amSum, err)
	}
	secIssues, _ := svc.ListIssues(ctx, zone.Secure)
	amIss := secIssues[amSum.SyncedIssueID[0]]
	if amIss.Kind != "incident" || amIss.Severity != delivery.SeverityCritical {
		t.Fatalf("expected critical incident issue from Alertmanager, got %+v", amIss)
	}
	amResolved := []byte(`{"status":"resolved","alerts":[{"status":"resolved","fingerprint":"fp9001","labels":{"alertname":"HighOrderLatency","severity":"critical","service":"orders-svc"},"annotations":{"summary":"p99 > 500ms"}}]}`)
	if _, err := svc.HandleExternalWebhook(ctx, "alertmanager", map[string]string{
		"X-Nerv-Signature-256": connector.SignHMACSHA256("am_wh_secret", amResolved),
	}, amResolved); err != nil {
		t.Fatal(err)
	}
	secIssuesAfter, _ := svc.ListIssues(ctx, zone.Secure)
	if secIssuesAfter[amSum.SyncedIssueID[0]].Status != delivery.IssueVerified {
		t.Fatalf("expected Alertmanager resolved webhook to transition issue to verified, got %s", secIssuesAfter[amSum.SyncedIssueID[0]].Status)
	}

	// Slack No-Write-Down: secure Case blocked on open Slack channel, permitted on secure Slack channel!
	if err := svc.PushExternalGovernanceStatus(ctx, "slack-open", "", "CASE-SEC-99"); !errors.Is(err, zone.ErrZoneWriteDownDenied) {
		t.Fatalf("expected secure -> open Slack push to fail with ErrZoneWriteDownDenied, got %v", err)
	}
	if err := svc.PushExternalGovernanceStatus(ctx, "slack-sec", "", "CASE-SEC-99"); err != nil {
		t.Fatalf("expected secure -> secure Slack push to succeed, got %v", err)
	}
	mu.Lock()
	gotSlack := len(slackPushes)
	mu.Unlock()
	if gotSlack != 1 {
		t.Fatalf("expected 1 Slack governance card delivered, got %d", gotSlack)
	}
}

func TestGitLabPaginationAndPrometheusConfig(t *testing.T) {
	ctx := t.Context()
	// GitLab multi-page X-Next-Page header:
	glPages := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page := r.URL.Query().Get("page")
		switch {
		case strings.HasSuffix(r.URL.Path, "/issues"):
			if page == "" || page == "1" {
				w.Header().Set("X-Next-Page", "2")
				_ = json.NewEncoder(w).Encode([]map[string]any{
					{"iid": 101, "title": "GL Issue p1", "state": "opened", "author": map[string]any{"username": "u1"}},
				})
				return
			}
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"iid": 102, "title": "GL Issue p2", "state": "opened", "author": map[string]any{"username": "u2"}},
			})
		case strings.HasSuffix(r.URL.Path, "/merge_requests"):
			if page == "" || page == "1" {
				w.Header().Set("X-Next-Page", "2")
				_ = json.NewEncoder(w).Encode([]map[string]any{
					{"iid": 201, "title": "GL MR p1 #102", "description": "Refs #102", "state": "opened", "author": map[string]any{"username": "u3"}},
				})
				return
			}
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"iid": 202, "title": "GL MR p2 #101", "description": "Refs #101", "state": "opened", "author": map[string]any{"username": "u4"}},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer glPages.Close()

	glConn, err := connector.NewGitLabConnector(config.IntegrationProfile{
		Name: "gl-paged", Provider: "gitlab", Repo: "corp/billing", Zone: zone.Secure,
		APIBaseURL: glPages.URL + "/api/v4", SyncMode: "envelope_only",
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	glIss, glMRs, err := glConn.FetchOpenItems(ctx)
	if err != nil {
		t.Fatalf("GitLab paginated FetchOpenItems: %v", err)
	}
	if len(glIss) != 2 || len(glMRs) != 2 {
		t.Fatalf("expected 2 paginated GitLab issues and 2 MRs, got issues=%d mrs=%d", len(glIss), len(glMRs))
	}

	// Prometheus empty PromQL query must be rejected by NewPrometheusConnector!
	if _, err := connector.NewPrometheusConnector(config.IntegrationProfile{
		Name:       "prom-empty-query",
		Provider:   "prometheus",
		Zone:       zone.Secure,
		APIBaseURL: "http://127.0.0.1:9090",
		Metrics: map[string]config.CanaryMetricSpec{
			"err_rate": {Key: "err_rate", Query: "sum(rate(http_5xx[5m]))", Threshold: 0.5},
			"p95":      {Key: "p95", Query: "   ", Threshold: 200},
		},
	}, true); err == nil {
		t.Fatalf("expected NewPrometheusConnector to reject empty PromQL query")
	}
}

func TestGitLabIssueCommentSyncAndWebhooks(t *testing.T) {
	ctx := t.Context()
	// GitLab: polling fetches user notes (skipping system notes) and Note Hook parses partial comment.
	glSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/issues"):
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"iid": 9, "title": "결제 지연", "description": "느립니다.", "state": "opened", "user_notes_count": 2, "web_url": "https://gitlab.example/corp/pay/-/issues/9", "author": map[string]any{"username": "dana"}},
			})
		case strings.HasSuffix(r.URL.Path, "/merge_requests"):
			_ = json.NewEncoder(w).Encode([]map[string]any{})
		case strings.HasSuffix(r.URL.Path, "/issues/9/notes"):
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"id": 501, "body": "added label ~bug", "system": true, "created_at": "2026-12-04T01:00:00Z", "author": map[string]any{"username": "dana"}},
				{"id": 502, "body": "ETIMEDOUT 로그가 10초마다 발생합니다.", "system": false, "created_at": "2026-12-04T01:10:00Z", "author": map[string]any{"username": "erin"}},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer glSrv.Close()

	t.Setenv("TEST_GL_COMMENT_SECRET", "gl-secret")
	glConn, err := connector.NewGitLabConnector(config.IntegrationProfile{
		Name: "gl-comments", Provider: "gitlab", Repo: "corp/pay", Zone: zone.Secure,
		APIBaseURL: glSrv.URL + "/api/v4", WebhookSecretEnv: "TEST_GL_COMMENT_SECRET", SyncMode: "envelope_only",
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	glIss, _, err := glConn.FetchOpenItems(ctx)
	if err != nil {
		t.Fatalf("GitLab FetchOpenItems: %v", err)
	}
	if len(glIss) != 1 || len(glIss[0].Comments) != 1 || glIss[0].Comments[0].Author != "erin" {
		t.Fatalf("expected 1 non-system GitLab note, got %+v", glIss)
	}

	glNoteHook := []byte(`{"object_kind":"note","user":{"username":"frank"},"object_attributes":{"id":503,"note":"재시도 시 중복 결제됩니다.","noteable_type":"Issue","system":false,"created_at":"2026-12-04T02:10:00Z","url":"https://gitlab.example/corp/pay/-/issues/9#note_503"},"issue":{"iid":9,"title":"결제 지연","description":"느립니다.","state":"opened","url":"https://gitlab.example/corp/pay/-/issues/9"}}`)
	glWh, _, err := glConn.VerifyAndParseWebhook(map[string]string{"X-Gitlab-Token": "gl-secret"}, glNoteHook)
	if err != nil {
		t.Fatalf("GitLab Note Hook: %v", err)
	}
	if len(glWh) != 1 || !glWh[0].CommentsPartial || len(glWh[0].Comments) != 1 || glWh[0].Comments[0].ID != "503" {
		t.Fatalf("unexpected GitLab Note Hook result: %+v", glWh)
	}
}
