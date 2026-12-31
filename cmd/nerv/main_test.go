package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/caseflow"
	"github.com/sayaya1090/nerv/internal/core/delivery"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func captureRun(t *testing.T, dataDir string, args ...string) (int, string, string) {
	t.Helper()
	t.Setenv("NERV_DATA_DIR", dataDir)
	oldOut, oldErr := os.Stdout, os.Stderr
	rOut, wOut, _ := os.Pipe()
	rErr, wErr, _ := os.Pipe()
	os.Stdout, os.Stderr = wOut, wErr

	code := run(args)

	_ = wOut.Close()
	_ = wErr.Close()
	os.Stdout, os.Stderr = oldOut, oldErr

	var outBuf, errBuf bytes.Buffer
	_, _ = io.Copy(&outBuf, rOut)
	_, _ = io.Copy(&errBuf, rErr)
	return code, outBuf.String(), errBuf.String()
}

func TestCLIHighRiskDecideRequiresOneTimeEvidenceTokenAndBootstrapReceiptDistinction(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()

	// 1. Seed a canonical bootstrap artifact via `nerv hub publish -bootstrap`:
	//    ReceiptID MUST be "operator_bootstrap", VerifierDelegate MUST be empty, and IsVerifiedGate() MUST be false!
	code, out, errStr := captureRun(t, dataDir, "hub", "publish", "-uri", "specs/internal", "-title", "Internal", "-content", "내부 설계 원문", "-bootstrap")
	if code != 0 {
		t.Fatalf("hub publish -bootstrap failed: code=%d stderr=%s", code, errStr)
	}
	st, err := jsonl.New(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	rec, found, err := st.Lookup(ctx, zone.Secure, "specs/internal@v1")
	if err != nil || !found {
		t.Fatalf("Lookup specs/internal@v1: found=%v err=%v", found, err)
	}
	if rec.GateReceipt.ReceiptID != port.OperatorBootstrapReceiptID || rec.GateReceipt.VerifierDelegate != "" || rec.GateReceipt.IsVerifiedGate() {
		t.Fatalf("bootstrap receipt must not impersonate verified cross-model GateReceipt: %+v", rec.GateReceipt)
	}

	// 2. Open a case and queue a high-risk declassification card via CLI.
	if c, _, e := captureRun(t, dataDir, "case", "new", "-id", "CASE-CLI", "-goal", "CLI 근거 열람 토큰 검증"); c != 0 {
		t.Fatalf("case new failed: %s", e)
	}
	if c, _, e := captureRun(t, dataDir, "declass", "-case", "CASE-CLI", "-id", "dec_cli_01", "-src", "specs/internal@v1", "-summary", "공개 요약"); c != 0 {
		t.Fatalf("declass failed: %s", e)
	}

	// 3. `nerv decide` WITHOUT an inspected one-time evidence token MUST fail on high-risk approval!
	code, _, errStr = captureRun(t, dataDir, "decide", "-case", "CASE-CLI", "-id", "dec_cli_01", "-pick", "approve_public")
	if code == 0 || !strings.Contains(errStr, "nerv decide inspect") {
		t.Fatalf("expected nerv decide without evidence token to fail with inspect hint, got code=%d stderr=%q", code, errStr)
	}

	// 4. `nerv decide inspect 1` prints evidence and mints a one-time `evtok_*`.
	code, out, errStr = captureRun(t, dataDir, "decide", "inspect", "1")
	if code != 0 {
		t.Fatalf("nerv decide inspect 1 failed: code=%d stderr=%s", code, errStr)
	}
	var tok string
	for _, field := range strings.Fields(out) {
		if strings.HasPrefix(field, "evtok_") {
			tok = field
			break
		}
	}
	if tok == "" {
		t.Fatalf("expected evtok_* in inspect output:\n%s", out)
	}

	// 5. Approving with the minted one-time token succeeds and records `one_time_token:cli` in the ledger!
	code, _, errStr = captureRun(t, dataDir, "decide", "-case", "CASE-CLI", "-id", "dec_cli_01", "-pick", "approve_public", "-evidence-token", tok)
	if code != 0 {
		t.Fatalf("nerv decide with valid evidence token failed: code=%d stderr=%s", code, errStr)
	}
	evs, _ := st.ReadCase(ctx, "CASE-CLI", 0)
	foundTokenAudit := false
	for _, ev := range evs {
		if ev.Type == ledger.DecisionResolved {
			var p map[string]any
			if json.Unmarshal(ev.Data, &p) == nil && p["evidence_verification"] == "one_time_token:cli" && p["evidence_token_sha256"] != "" {
				foundTokenAudit = true
			}
		}
	}
	if !foundTokenAudit {
		t.Fatalf("expected decision.resolved event to record evidence_verification=one_time_token:cli")
	}

	// 6. Replaying the consumed `tok` on a second high-risk card MUST fail!
	if c, _, e := captureRun(t, dataDir, "declass", "-case", "CASE-CLI", "-id", "dec_cli_02", "-src", "specs/internal@v1", "-summary", "공개 요약 2"); c != 0 {
		t.Fatalf("second declass failed: %s", e)
	}
	code, _, _ = captureRun(t, dataDir, "decide", "-case", "CASE-CLI", "-id", "dec_cli_02", "-pick", "approve_public", "-evidence-token", tok)
	if code == 0 {
		t.Fatal("expected replayed one-time evidence token to be rejected")
	}
}

func TestCLIAirgappedDeploymentTierBlocksOpenSeatsAndOpenCases(t *testing.T) {
	dataDir := t.TempDir()
	cfgPath := filepath.Join(t.TempDir(), "airgapped.toml")
	raw := `deployment_tier = "airgapped"
[endpoints.local-ollama]
zone = "secure"
base_url = "http://127.0.0.1:11434/v1"
approved_for_secure = true
`
	if err := os.WriteFile(cfgPath, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NERV_CONFIG", cfgPath)

	// Attempting to register an open Seat bound to local-ollama under airgapped tier MUST fail!
	code, _, errStr := captureRun(t, dataDir, "seat", "add", "-id", "ext-mkt", "-archetype", "growth-marketer", "-zone", "open", "-endpoint", "local-ollama", "-ns", "marketing/**")
	if code == 0 || !strings.Contains(errStr, "airgapped") {
		t.Fatalf("expected nerv seat add -zone open to fail under airgapped tier, got code=%d stderr=%q", code, errStr)
	}

	// Attempting to open an open-zone Case under airgapped tier MUST fail!
	code, _, errStr = captureRun(t, dataDir, "case", "new", "-id", "CASE-OPEN", "-goal", "외부 조사", "-zone", "open")
	if code == 0 || !strings.Contains(errStr, "airgapped") {
		t.Fatalf("expected nerv case new -zone open to fail under airgapped tier, got code=%d stderr=%q", code, errStr)
	}

	// Secure Seat on local-ollama under airgapped tier succeeds cleanly!
	code, _, errStr = captureRun(t, dataDir, "seat", "add", "-id", "orders-sec", "-archetype", "backend-dev", "-zone", "secure", "-endpoint", "local-ollama", "-ns", "services/orders/**")
	if code != 0 {
		t.Fatalf("expected secure seat add under airgapped tier to succeed, got code=%d stderr=%q", code, errStr)
	}

	// Missing explicit NERV_CONFIG path MUST fail closed instead of starting with an empty tier!
	t.Setenv("NERV_CONFIG", filepath.Join(t.TempDir(), "missing-nerv.toml"))
	code, _, errStr = captureRun(t, dataDir, "case", "new", "-id", "CASE-MISSING-CFG", "-goal", "설정 누락 차단", "-zone", "open")
	if code == 0 {
		t.Fatalf("expected missing NERV_CONFIG file to fail closed, got code=0 stderr=%q", errStr)
	}

	// Malformed nerv.toml with syntax error MUST fail closed instead of dropping deployment_tier!
	corruptCfg := filepath.Join(t.TempDir(), "corrupt.toml")
	_ = os.WriteFile(corruptCfg, []byte("deployment_tier = \"airgapped\"\nBROKEN_LINE_WITHOUT_EQUALS\n"), 0o600)
	t.Setenv("NERV_CONFIG", corruptCfg)
	code, _, errStr = captureRun(t, dataDir, "case", "new", "-id", "CASE-CORRUPT-CFG", "-goal", "파싱 실패 차단", "-zone", "open")
	if code == 0 {
		t.Fatalf("expected malformed NERV_CONFIG to fail closed, got code=0 stderr=%q", errStr)
	}
}

func TestCLIEndToEndInvestigatePactSubmitRatifyRunAndReleaseDeployRollback(t *testing.T) {
	ctx := context.Background()
	dataDir := filepath.Join(t.TempDir(), ".nerv", "state")
	repoDir := filepath.Join(t.TempDir(), "orders-repo")
	ordersPkg := filepath.Join(repoDir, "services", "orders")
	if err := os.MkdirAll(ordersPkg, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ordersPkg, "go.mod"), []byte("module example.com/orders\n\ngo 1.22\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ordersPkg, "orders.go"), []byte("package orders\n\nfunc BatchLimit() int { return 1 }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ordersPkg, "orders_test.go"), []byte("package orders\n\nimport \"testing\"\n\nfunc TestBatchLimit(t *testing.T) {\n\tif BatchLimit() != 500 {\n\t\tt.Fatalf(\"want 500, got %d\", BatchLimit())\n\t}\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, gitArgs := range [][]string{
		{"init", "-b", "main"},
		{"config", "user.name", "Test"},
		{"config", "user.email", "test@local.invalid"},
		{"add", "."},
		{"commit", "-m", "initial orders service"},
	} {
		cmd := exec.Command("git", gitArgs...)
		cmd.Dir = repoDir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v (%s)", gitArgs, err, string(out))
		}
	}

	binDir := t.TempDir()
	mockCodex := filepath.Join(binDir, "mock-codex")
	codexScript := "#!/bin/sh\n" +
		"is_write=0\n" +
		"for arg in \"$@\"; do\n" +
		"  if [ \"$arg\" = \"workspace-write\" ]; then is_write=1; fi\n" +
		"done\n" +
		"if [ \"$is_write\" = \"1\" ]; then\n" +
		"  printf 'package orders\\n\\nfunc BatchLimit() int { return 500 }\\n' > services/orders/orders.go\n" +
		"  printf '{\"ok\":true}\\n'\n" +
		"else\n" +
		"  printf '병목 원인 확인: 단건 조회를 500건 배치로 전환해야 합니다.\\n'\n" +
		"fi\n"
	if err := os.WriteFile(mockCodex, []byte(codexScript), 0o700); err != nil {
		t.Fatal(err)
	}
	mockClaude := filepath.Join(binDir, "mock-claude")
	claudeScript := "#!/bin/sh\n" +
		"printf '{\"passed\":true,\"summary\":\"verified batch 500\",\"citations\":[\"services/orders/orders.go\"]}\\n'\n"
	if err := os.WriteFile(mockClaude, []byte(claudeScript), 0o700); err != nil {
		t.Fatal(err)
	}

	cfgPath := filepath.Join(t.TempDir(), "nerv.toml")
	cfgRaw := `[endpoints.local-ollama]
zone = "secure"
base_url = "http://127.0.0.1:11434/v1"
approved_for_secure = true

[delegates.codex]
binary = "` + mockCodex + `"

[delegates.claude]
binary = "` + mockClaude + `"
`
	if err := os.WriteFile(cfgPath, []byte(cfgRaw), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NERV_CONFIG", cfgPath)
	t.Setenv("NERV_DISABLE_OS_SANDBOX", "1")

	// 1. Provision Seat & open Case
	if code, _, errStr := captureRun(t, dataDir, "seat", "add", "-id", "orders-api", "-archetype", "backend-dev", "-delegate", "codex", "-endpoint", "local-ollama", "-ns", "services/orders/**"); code != 0 {
		t.Fatalf("seat add failed: %s", errStr)
	}
	if code, _, errStr := captureRun(t, dataDir, "case", "new", "-id", "CASE-E2E", "-goal", "주문 배치 크기 500 상향"); code != 0 {
		t.Fatalf("case new failed: %s", errStr)
	}

	// 2. Uphill Investigation via CLI (`nerv case investigate`)
	code, out, errStr := captureRun(t, dataDir, "case", "investigate", "-id", "CASE-E2E", "-seat", "orders-api", "-question", "지연 원인은?", "-evidence", "repro_n1", "-repo", repoDir)
	if code != 0 || !strings.Contains(out, "병목 원인 확인") {
		t.Fatalf("case investigate failed: code=%d out=%q stderr=%q", code, out, errStr)
	}

	// 3. Submit Loop 2 Pact -> Approve -> Ratify -> Execute (`nerv pact submit` / `ratify` / `nerv case run`)
	p := pact.Pact{
		SchemaVersion:   1,
		PactID:          "pact_e2e_orders",
		Revision:        1,
		CaseID:          "CASE-E2E",
		Zone:            zone.Secure,
		OutcomeForecast: pact.OutcomeForecast{BlastRadius: []string{"orders"}, Compatibility: "internal", Rollback: "manual_migration"},
		Tasks: []pact.Task{{
			TaskID: "t_orders_batch", TaskClass: pact.TaskPatchSmall, Seat: "orders-api",
			Zone: zone.Secure, Mode: pact.ModeCellExecute, Delegate: "codex",
			DependsOn: []string{}, HubInputs: []string{}, LocalInputs: []string{},
			NonGoals: []string{"none"}, LocalOutputs: []string{}, PublishArtifacts: []string{},
			Handoff:    pact.HandoffSpec{AnswerAs: "diff", SoThat: "500건 배치 상향"},
			Budget:     pact.Budget{MaxMinutes: 5, MaxTokens: 2000},
			VerifyCmds: []pact.VerifyCmd{{RunnerID: "go-test", Cwd: "services/orders", Args: map[string]any{"pkg": "./..."}}},
		}},
	}
	pactFile := filepath.Join(t.TempDir(), "pact.json")
	pBytes, _ := json.Marshal(p)
	_ = os.WriteFile(pactFile, pBytes, 0o600)

	if code, _, errStr := captureRun(t, dataDir, "pact", "submit", "-file", pactFile, "-id", "dec_rat_e2e"); code != 0 {
		t.Fatalf("pact submit failed: %s", errStr)
	}
	if code, _, errStr := captureRun(t, dataDir, "decide", "-case", "CASE-E2E", "-id", "dec_rat_e2e", "-pick", "approve_pact"); code != 0 {
		t.Fatalf("decide pact_ratify failed: %s", errStr)
	}
	if code, _, errStr := captureRun(t, dataDir, "pact", "ratify", "-file", pactFile, "-decision", "dec_rat_e2e"); code != 0 {
		t.Fatalf("pact ratify failed: %s", errStr)
	}

	// Execute ratified Pact directly from the Case ledger without passing `-file`!
	code, out, errStr = captureRun(t, dataDir, "case", "run", "-id", "CASE-E2E", "-repo", repoDir)
	if code != 0 || !strings.Contains(out, "executed case CASE-E2E") {
		t.Fatalf("case run failed: code=%d out=%q stderr=%q", code, out, errStr)
	}
	mergedOrders, err := os.ReadFile(filepath.Join(ordersPkg, "orders.go"))
	if err != nil || !strings.Contains(string(mergedOrders), "return 500") {
		t.Fatalf("expected verified Cell commit merged onto main branch, got %q (err=%v)", string(mergedOrders), err)
	}

	// 4. End-to-end Release Plan -> Milestones -> Request-Deploy -> Inspect/Approve -> Deploy -> Rollback!
	if code, _, errStr := captureRun(t, dataDir, "release", "plan", "-milestones", "unit_regression,staging_e2e,security_audit", "-id", "REL-E2E", "-version", "v1.2.0", "-title", "배치 500 릴리즈", "-cases", "CASE-E2E", "-deploy-case", "CASE-E2E", "-deploy-decision", "dec_dep_e2e"); code != 0 {
		t.Fatalf("release plan failed: %s", errStr)
	}
	for _, ms := range []string{"unit_regression", "staging_e2e", "security_audit"} {
		if code, _, errStr := captureRun(t, dataDir, "release", "test", "-id", "REL-E2E", "-milestone", ms, "-status", "passed"); code != 0 {
			t.Fatalf("release test %s failed: %s", ms, errStr)
		}
	}
	if code, _, errStr := captureRun(t, dataDir, "release", "request-deploy", "-id", "REL-E2E", "-case", "CASE-E2E", "-sha", "cafebabe", "-decision", "dec_dep_e2e"); code != 0 {
		t.Fatalf("release request-deploy failed: %s", errStr)
	}
	code, inspOut, errStr := captureRun(t, dataDir, "decide", "inspect", "-case", "CASE-E2E", "-id", "dec_dep_e2e")
	if code != 0 {
		t.Fatalf("decide inspect deploy failed: %s", errStr)
	}
	var depTok string
	for _, f := range strings.Fields(inspOut) {
		if strings.HasPrefix(f, "evtok_") {
			depTok = f
			break
		}
	}
	if code, _, errStr := captureRun(t, dataDir, "decide", "-case", "CASE-E2E", "-id", "dec_dep_e2e", "-pick", "approve_deploy", "-evidence-token", depTok); code != 0 {
		t.Fatalf("decide approve_deploy failed: %s", errStr)
	}
	// Attempting to deploy a swapped candidate SHA after approval MUST fail!
	if code, _, _ := captureRun(t, dataDir, "release", "deploy", "-id", "REL-E2E", "-sha", "swapped_sha"); code == 0 {
		t.Fatal("expected release deploy with unapproved candidate SHA to fail")
	}
	if code, out, errStr = captureRun(t, dataDir, "release", "deploy", "-id", "REL-E2E", "-sha", "cafebabe"); code != 0 || !strings.Contains(out, string(delivery.ReleaseReleased)) {
		t.Fatalf("release deploy failed: code=%d out=%q stderr=%q", code, out, errStr)
	}
	if code, out, errStr = captureRun(t, dataDir, "release", "rollback", "-id", "REL-E2E", "-reason", "canary latency spike"); code != 0 || !strings.Contains(out, string(delivery.ReleaseRolledBack)) {
		t.Fatalf("release rollback failed: code=%d out=%q stderr=%q", code, out, errStr)
	}

	st, _ := jsonl.New(dataDir)
	evs, _ := st.ReadCase(ctx, "CASE-E2E", 0)
	closedFound := false
	for _, ev := range evs {
		if ev.Type == ledger.CaseClosed {
			closedFound = true
		}
	}
	if !closedFound {
		t.Fatalf("expected CASE-E2E closed in ledger (last state check via events=%d)", len(evs))
	}
	_ = caseflow.Closed

	// 5. CLI External Connector (`nerv sync list` / `nerv sync pull` / `nerv sync push`) E2E:
	ghMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/orders/issues":
			_, _ = w.Write([]byte(`[{"number":12,"title":"CLI synced issue","state":"open","user":{"login":"ext"},"labels":[{"name":"bug"}]}]`))
		case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/orders/pulls":
			_, _ = w.Write([]byte(`[{"number":15,"title":"Fix #12","body":"Closes #12","state":"open","merged":false,"user":{"login":"dev"},"head":{"ref":"fix-12","sha":"11223344"},"base":{"ref":"main"}}]`))
		case r.Method == http.MethodPost && r.URL.Path == "/repos/acme/orders/issues/12/comments":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":99}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ghMock.Close()

	connCfgPath := filepath.Join(t.TempDir(), "conn-nerv.toml")
	connCfgRaw := cfgRaw + "\n[integrations.github]\nprovider = \"github\"\nrepo = \"acme/orders\"\nzone = \"open\"\napi_base_url = \"" + ghMock.URL + "\"\nsync_mode = \"envelope_only\"\n"
	if err := os.WriteFile(connCfgPath, []byte(connCfgRaw), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NERV_CONFIG", connCfgPath)
	t.Setenv("NERV_ALLOW_LOOPBACK_CONNECTOR", "1")

	if code, out, errStr := captureRun(t, dataDir, "sync", "list"); code != 0 || !strings.Contains(out, "acme/orders") {
		t.Fatalf("nerv sync list failed: code=%d out=%q stderr=%q", code, out, errStr)
	}
	code, pullOut, errStr := captureRun(t, dataDir, "sync", "pull", "-connector", "github")
	if code != 0 || !strings.Contains(pullOut, "opened=1") || !strings.Contains(pullOut, "prs_linked=1") {
		t.Fatalf("nerv sync pull failed: code=%d out=%q stderr=%q", code, pullOut, errStr)
	}
	// Pushing secure CASE-E2E to open github connector MUST fail with No-Write-Down!
	if code, _, _ := captureRun(t, dataDir, "sync", "push", "-connector", "github", "-case", "CASE-E2E"); code == 0 {
		t.Fatal("expected nerv sync push of secure Case to open GitHub connector to fail")
	}
}

func TestReleaseAssignmentsCLI(t *testing.T) {
	dir := t.TempDir()
	if code, out, _ := captureRun(t, dir, "release", "assignments", "-snapshot", "CASE-MISSING"); code != 1 || out != "" {
		t.Fatal(code, out)
	}
	if code, _, _ := captureRun(t, dir, "release", "assignments", "-snapshot", "CASE-MISSING", "-apply", "digest"); code != 2 {
		t.Fatal(code)
	}
	code, out, stderr := captureRun(t, dir, "release", "assignments")
	var preview struct {
		Preview string `json:"preview"`
	}
	if code != 0 || json.Unmarshal([]byte(out), &preview) != nil || len(preview.Preview) != 64 {
		t.Fatal(code, out, stderr)
	}
	if code, _, stderr := captureRun(t, dir, "release", "assignments", "-apply", "stale"); code != 1 || !strings.Contains(stderr, "preview changed") {
		t.Fatal(code, stderr)
	}
	if code, _, stderr := captureRun(t, dir, "release", "assignments", "-apply", preview.Preview); code != 0 {
		t.Fatal(code, stderr)
	}
}
