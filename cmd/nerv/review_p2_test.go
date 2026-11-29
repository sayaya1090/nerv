package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/adapter/declass"
	"github.com/sayaya1090/nerv/internal/adapter/delegate"
	"github.com/sayaya1090/nerv/internal/adapter/engine"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/adapter/web"
	"github.com/sayaya1090/nerv/internal/app"
)

func TestReviewP2Fixes(t *testing.T) {
	// 1. fd53143 P2: `nerv init` rejects directory NERV_CONFIG BEFORE creating ledger directories,
	//    and creates missing parent directories when NERV_CONFIG points to a nested new file.
	existingCfgDir := t.TempDir()
	uncreatedLedgerDir := filepath.Join(t.TempDir(), "should-not-exist-state")
	t.Setenv("NERV_CONFIG", existingCfgDir)
	code, _, errStr := captureRun(t, uncreatedLedgerDir, "init")
	if code == 0 {
		t.Fatalf("expected nerv init to fail when NERV_CONFIG is an existing directory")
	}
	if _, statErr := os.Stat(uncreatedLedgerDir); !os.IsNotExist(statErr) {
		t.Fatalf("expected ledger directory not to be created when NERV_CONFIG is invalid, got statErr=%v (stderr=%s)", statErr, errStr)
	}

	nestedCfgFile := filepath.Join(t.TempDir(), "nested", "conf", "nerv.toml")
	validStateDir := filepath.Join(t.TempDir(), "valid-state")
	t.Setenv("NERV_CONFIG", nestedCfgFile)
	code, _, errStr = captureRun(t, validStateDir, "init")
	if code != 0 {
		t.Fatalf("expected nerv init with nested NERV_CONFIG to succeed, got code=%d stderr=%s", code, errStr)
	}
	if info, err := os.Stat(nestedCfgFile); err != nil || info.IsDir() {
		t.Fatalf("expected nested config file %s to exist, got err=%v", nestedCfgFile, err)
	}

	// 2. d39b3f5 P2: `nerv seat add` rejects `-repo undefined` when `[repos]` is empty AND rejects invalid `-model`.
	code, _, errStr = captureRun(t, validStateDir,
		"seat", "add", "-id", "orders-api", "-archetype", "backend-dev", "-ns", "services/orders/**", "-repo", "undefined")
	if code == 0 || !strings.Contains(errStr, "repo") {
		t.Fatalf("expected seat add -repo undefined without [repos] to fail, got code=%d stderr=%s", code, errStr)
	}
	code, _, errStr = captureRun(t, validStateDir,
		"seat", "add", "-id", "orders-api", "-archetype", "backend-dev", "-ns", "services/orders/**", "-model", "demo model")
	if code == 0 || !strings.Contains(errStr, "invalid model identifier") {
		t.Fatalf("expected seat add -model 'demo model' to fail, got code=%d stderr=%s", code, errStr)
	}

	// 3. 1b0d3f2 P2 (CLI): `nerv sync ci` returns non-zero exit code on invalid `-sha`, missing auth env,
	//    and GitLab-only config without `-sha` (preserving per-connector error instead of printing no connectors).
	ghCfgPath := filepath.Join(t.TempDir(), "ci-github.toml")
	ghCfg := `deployment_tier = "hybrid-zones"
[endpoints.local-ollama]
zone = "secure"
base_url = "http://127.0.0.1:11434/v1"
approved_for_secure = true

[integrations.gh-main]
provider = "github"
repo = "acme/orders"
zone = "secure"
sync_mode = "envelope_only"
allow_outbound_push = true
auth_env = "NERV_TEST_MISSING_GH_TOKEN"
`
	if err := os.WriteFile(ghCfgPath, []byte(ghCfg), 0o600); err != nil {
		t.Fatal(err)
	}
	ciStateDir := filepath.Join(t.TempDir(), "ci-state")
	t.Setenv("NERV_CONFIG", ghCfgPath)
	t.Setenv("NERV_TEST_MISSING_GH_TOKEN", "")

	// Missing auth_env -> non-zero exit code + error message preserved
	code, outStr, errStr := captureRun(t, ciStateDir, "sync", "ci")
	if code == 0 || !strings.Contains(outStr+errStr, "NERV_TEST_MISSING_GH_TOKEN") {
		t.Fatalf("expected nerv sync ci with missing auth_env to exit non-zero and name env var, got code=%d out=%q err=%q", code, outStr, errStr)
	}
	// Invalid -sha -> non-zero exit code
	t.Setenv("NERV_TEST_MISSING_GH_TOKEN", "dummy-tok")
	code, outStr, errStr = captureRun(t, ciStateDir, "sync", "ci", "-sha", "not-a-valid-sha!!")
	if code == 0 || !strings.Contains(outStr+errStr, "invalid commit SHA") {
		t.Fatalf("expected nerv sync ci with invalid -sha to exit non-zero, got code=%d out=%q err=%q", code, outStr, errStr)
	}

	// GitLab-only config without -sha -> full scan MUST preserve `-sha` error and exit non-zero!
	glCfgPath := filepath.Join(t.TempDir(), "ci-gitlab.toml")
	glCfg := `deployment_tier = "hybrid-zones"
[endpoints.local-ollama]
zone = "secure"
base_url = "http://127.0.0.1:11434/v1"
approved_for_secure = true

[integrations.gl-only]
provider = "gitlab"
repo = "acme/payments"
zone = "secure"
sync_mode = "envelope_only"
allow_outbound_push = true
auth_env = "NERV_TEST_MISSING_GH_TOKEN"
`
	if err := os.WriteFile(glCfgPath, []byte(glCfg), 0o600); err != nil {
		t.Fatal(err)
	}
	glStateDir := filepath.Join(t.TempDir(), "gl-state")
	t.Setenv("NERV_CONFIG", glCfgPath)
	code, outStr, errStr = captureRun(t, glStateDir, "sync", "ci")
	if code == 0 || !strings.Contains(outStr+errStr, "-sha") || strings.Contains(outStr, "커넥터가 없습니다") {
		t.Fatalf("expected GitLab-only nerv sync ci without -sha to preserve -sha error and exit non-zero, got code=%d out=%q err=%q", code, outStr, errStr)
	}

	// 4. 1b0d3f2 P2 (Web): `/api/releases` responds immediately (<250ms) even with 3 unresponsive GitHub connectors!
	unblock := make(chan struct{})
	defer close(unblock)
	slowSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-unblock:
		case <-r.Context().Done():
		}
		w.WriteHeader(http.StatusGatewayTimeout)
	}))
	defer slowSrv.Close()

	slowCfgPath := filepath.Join(t.TempDir(), "slow-gh.toml")
	slowTOML := `deployment_tier = "hybrid-zones"
[endpoints.local-ollama]
zone = "secure"
base_url = "http://127.0.0.1:11434/v1"
approved_for_secure = true

[integrations.gh-1]
provider = "github"
repo = "acme/svc1"
api_base_url = "` + slowSrv.URL + `"
zone = "secure"
sync_mode = "envelope_only"

[integrations.gh-2]
provider = "github"
repo = "acme/svc2"
api_base_url = "` + slowSrv.URL + `"
zone = "secure"
sync_mode = "envelope_only"

[integrations.gh-3]
provider = "github"
repo = "acme/svc3"
api_base_url = "` + slowSrv.URL + `"
zone = "secure"
sync_mode = "envelope_only"
`
	if err := os.WriteFile(slowCfgPath, []byte(slowTOML), 0o600); err != nil {
		t.Fatal(err)
	}
	loadedSlowCfg, err := config.Load(slowCfgPath)
	if err != nil {
		t.Fatal(err)
	}
	slowState, err := jsonl.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svcWeb := newAppForWebTest(t, slowState, loadedSlowCfg)
	webSrv, err := web.NewServer(svcWeb, slowState, web.Config{})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18180/api/releases?zone=secure", nil)
	req.Header.Set("X-Nerv-Token", webSrv.Token())
	rec := httptest.NewRecorder()
	webSrv.ServeHTTP(rec, req)
	elapsed := time.Since(start)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK from /api/releases, got %d (%s)", rec.Code, rec.Body.String())
	}
	if elapsed > 400*time.Millisecond {
		t.Fatalf("expected /api/releases not to block on slow GitHub connectors, took %v", elapsed)
	}
	if !strings.Contains(rec.Body.String(), `"has_connector_ci":true`) {
		t.Fatalf("expected has_connector_ci:true in /api/releases body: %s", rec.Body.String())
	}

	// 5. Harness JSON/JSONL output normalizers (Codex, Agy, Magi):
	codexTxt, codexTok := delegate.NormalizeHarnessOutput("codex",
		`{"type":"thread.started","thread_id":"t1"}`+"\n"+
			`{"type":"item.completed","item":{"id":"i0","type":"agent_message","text":"CODEX_CLEAN"}}`+"\n"+
			`{"type":"turn.completed","usage":{"input_tokens":100,"output_tokens":12}}`, false)
	if codexTxt != "CODEX_CLEAN" || codexTok != 112 {
		t.Fatalf("NormalizeHarnessOutput(codex) = (%q, %d)", codexTxt, codexTok)
	}
	agyTxt, agyTok := delegate.NormalizeHarnessOutput("agy",
		`{"conversation_id":"c1","status":"SUCCESS","response":"AGY_CLEAN\n","usage":{"total_tokens":88}}`, false)
	if agyTxt != "AGY_CLEAN" || agyTok != 88 {
		t.Fatalf("NormalizeHarnessOutput(agy) = (%q, %d)", agyTxt, agyTok)
	}
	magiTxt, magiTok := delegate.NormalizeHarnessOutput("magi",
		`{"seq":3,"sessionId":"s_1","type":"part.appended","data":{"role":"assistant","part":{"kind":"text","text":"MAGI_CLEAN"}}}`+"\n"+
			`{"seq":4,"sessionId":"s_1","type":"turn.finished","data":{"usage":{"in":200,"out":15}}}`, false)
	if magiTxt != "MAGI_CLEAN" || magiTok != 215 {
		t.Fatalf("NormalizeHarnessOutput(magi) = (%q, %d)", magiTxt, magiTok)
	}
}

func newAppForWebTest(t *testing.T, st *jsonl.Store, cfg *config.Config) *app.Service {
	t.Helper()
	svc := app.NewService(st, declass.New())
	if err := engine.WireConnectors(svc, cfg, true); err != nil {
		t.Fatal(err)
	}
	return svc
}
