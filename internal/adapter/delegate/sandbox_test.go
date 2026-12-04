package delegate_test

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/delegate"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestModelFlagsDefaultSandboxReadDenyAndEgressProxy(t *testing.T) {
	// 1. Model flag syntax across all 5 harnesses (magi uses -model, others use --model; opencode supports provider/model#variant).
	magiArgs, err := delegate.BuildConsultArgsWithModel("magi", "/tmp", "", "gemini-3.1-pro")
	if err != nil || !slices.Contains(magiArgs, "-model") {
		t.Fatalf("expected -model on magi, got %v err=%v", magiArgs, err)
	}
	claudeArgs, err := delegate.BuildExecuteArgsWithModel("claude", "/tmp", 1.0, 5, "claude-sonnet-4-6")
	if err != nil || !slices.Contains(claudeArgs, "--model") || !slices.Contains(claudeArgs, "--verbose") {
		t.Fatalf("expected --model and --verbose on claude execute, got %v err=%v", claudeArgs, err)
	}
	ocConsult, err := delegate.BuildConsultArgsWithModel("opencode", "/tmp", "/tmp/schema.json", "ollama/qwen2.5-coder:32b#high")
	if err != nil || !slices.Contains(ocConsult, "plan") || !slices.Contains(ocConsult, "--model") {
		t.Fatalf("expected plan + --model on opencode consult, got %v err=%v", ocConsult, err)
	}
	ocExec, err := delegate.BuildExecuteArgsWithModel("opencode", "/tmp", 1.0, 5, "openai/gpt-5")
	if err != nil || !slices.Contains(ocExec, "build") || !slices.Contains(ocExec, "--auto") {
		t.Fatalf("expected build + --auto on opencode execute, got %v err=%v", ocExec, err)
	}
	jsonlStream := "{\"part\":{\"id\":\"p1\",\"type\":\"text\",\"text\":\"```json\\n{\\\"passed\\\":true,\\\"summary\\\":\\\"ok\\\",\\\"citations\\\":[\\\"a.go:1\\\"]}\\n```\"}}\n" +
		`{"part":{"id":"s1","type":"step-finish","tokens":{"input":120,"output":30}}}` + "\n"
	parsedText, parsedTok := delegate.NormalizeOpenCodeOutput(jsonlStream, true)
	if parsedTok != 150 || !strings.HasPrefix(parsedText, `{"passed":true`) {
		t.Fatalf("NormalizeOpenCodeOutput unexpected text=%q tokens=%d", parsedText, parsedTok)
	}

	// 2. StartEndpointEgressProxy rejects unauthenticated local peers (403) and injects AuthEnv Bearer token
	//    on both TCP loopback AND Unix domain socket when ProxyToken is presented!
	var gotAuth string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		if r.Header.Get("X-Nerv-Proxy-Token") != "" {
			t.Errorf("proxy leaked internal X-Nerv-Proxy-Token header to upstream")
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer upstream.Close()

	t.Setenv("NERV_CORP_TOKEN", "corp-secret-xyz")
	ep := zone.EndpointProfile{
		Name:              "corp-gw",
		Zone:              zone.Secure,
		BaseURL:           upstream.URL,
		ApprovedForSecure: true,
		AuthEnv:           "NERV_CORP_TOKEN",
	}
	pxy, err := delegate.StartEndpointEgressProxy(ep)
	if err != nil {
		t.Fatal(err)
	}
	defer pxy.Close()

	// 2a. Unauthenticated local process hitting raw host:port without capability path or token MUST get 403 Forbidden!
	rawHostURL := strings.Split(pxy.LocalTCPURL, "/_nerv_pxy/")[0]
	unauthResp, err := http.Get(rawHostURL + "/v1/models")
	if err != nil {
		t.Fatalf("unauthenticated request transport err: %v", err)
	}
	_ = unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden on unauthenticated proxy call, got %d", unauthResp.StatusCode)
	}

	// 2b. Capability URL (or Bearer/X-Nerv-Proxy-Token) -> proxy swaps it for upstream Bearer corp-secret-xyz!
	resp, err := http.Get(pxy.LocalTCPURL + "/v1/models")
	if err != nil {
		t.Fatalf("authenticated proxy request failed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || gotAuth != "Bearer corp-secret-xyz" {
		t.Fatalf("expected 200 OK and upstream Bearer injection, got status=%d auth=%q", resp.StatusCode, gotAuth)
	}

	// 2c. Unix domain socket (used inside Linux bwrap --unshare-net) also works end-to-end!
	gotAuth = ""
	unixClient := &http.Client{
		Transport: &http.Transport{
			DialContext: func(_ context.Context, _, _ string) (net.Conn, error) {
				return net.Dial("unix", pxy.UnixSocket)
			},
		},
	}
	unixReq, _ := http.NewRequest(http.MethodGet, "http://localhost/v1/models", nil)
	unixReq.Header.Set("X-Nerv-Proxy-Token", pxy.ProxyToken)
	unixResp, err := unixClient.Do(unixReq)
	if err != nil {
		t.Fatalf("unix socket proxy request failed: %v", err)
	}
	_ = unixResp.Body.Close()
	if unixResp.StatusCode != http.StatusOK || gotAuth != "Bearer corp-secret-xyz" {
		t.Fatalf("expected 200 OK over unix socket, got status=%d auth=%q", unixResp.StatusCode, gotAuth)
	}

	// 3. Default-ON OS sandbox (`DisableOSSandbox: false`) on macOS:
	//    (a) Automatically blocks reading RepoRoot & StateRoot/ledger/secure in open Zone EVEN WHEN DeniedReadPaths is nil!
	//    (b) Blocks Execute mode from reading/modifying shared os.TempDir() schema files or writing to /private/tmp,
	//        while allowing writes to its own isolated $TMPDIR!
	if _, sbErr := exec.LookPath("sandbox-exec"); sbErr == nil {
		fakeRepo := t.TempDir()
		repoSecret := filepath.Join(fakeRepo, "secret.go")
		_ = os.WriteFile(repoSecret, []byte("package internal\n"), 0o600)

		fakeState := t.TempDir()
		secLedgerDir := filepath.Join(fakeState, "ledger", "secure")
		_ = os.MkdirAll(secLedgerDir, 0o700)
		secLedgerFile := filepath.Join(secLedgerDir, "global.jsonl")
		_ = os.WriteFile(secLedgerFile, []byte(`{"seq":1}`+"\n"), 0o600)

		binDir := t.TempDir()
		probeScript := filepath.Join(binDir, "open-auto-deny.sh")
		script := "#!/bin/sh\n" +
			"if cat \"" + repoSecret + "\" >/dev/null 2>&1; then echo LEAKED_REPO; exit 1; fi\n" +
			"if cat \"" + secLedgerFile + "\" >/dev/null 2>&1; then echo LEAKED_LEDGER; exit 1; fi\n" +
			"echo '{\"passed\":true,\"summary\":\"AUTO_DENY_OK\",\"citations\":[\"https://example.com/a\"]}'\n"
		if err := os.WriteFile(probeScript, []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}

		// Notice DeniedReadPaths is NOT set: RepoRoot & StateRoot auto-confinement does the work!
		// ALSO verify open-zone Seatbelt blocks connecting to host loopback services (e.g. nerv-web on 127.0.0.1)!
		localBFF := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte("LOCAL_BFF_SECRET"))
		}))
		defer localBFF.Close()

		loopbackBlockedScript := filepath.Join(binDir, "open-loopback-check.sh")
		lbBody := "#!/bin/sh\n" +
			"if /usr/bin/curl -s --max-time 1 \"" + localBFF.URL + "\" 2>/dev/null | grep -q LOCAL_BFF_SECRET; then echo LEAKED_LOOPBACK; exit 1; fi\n" +
			"if cat \"" + repoSecret + "\" >/dev/null 2>&1; then echo LEAKED_REPO; exit 1; fi\n" +
			"if cat \"" + secLedgerFile + "\" >/dev/null 2>&1; then echo LEAKED_LEDGER; exit 1; fi\n" +
			"echo '{\"passed\":true,\"summary\":\"AUTO_DENY_OK\",\"citations\":[\"https://example.com/a\"]}'\n"
		if err := os.WriteFile(loopbackBlockedScript, []byte(lbBody), 0o700); err != nil {
			t.Fatal(err)
		}

		openDel := delegate.NewCLIDelegate(delegate.Config{
			Harness:        "agy",
			BinaryOverride: loopbackBlockedScript,
			Zone:           zone.Open,
			RepoRoot:       fakeRepo,
			StateRoot:      fakeState,
		})
		out, err := openDel.Verify(context.Background(), port.VerifyRequest{
			RunID: "open-auto-deny", VerifyCellPath: t.TempDir(), Zone: zone.Open, Prompt: "test",
		})
		if err != nil || out.Verdict == nil || !strings.Contains(out.Verdict.Summary, "AUTO_DENY_OK") {
			t.Fatalf("expected auto-populated open-zone read confinement to block repo & secure ledger, got out=%+v err=%v", out, err)
		}

		// 3b. Execute mode cannot tamper with or read verdict.schema.json inside NervRuntimeTempRoot(), nor write to /private/tmp!
		rtRoot, err := delegate.NervRuntimeTempRoot()
		if err != nil {
			t.Fatal(err)
		}
		protectedSchemaDir, err := os.MkdirTemp(rtRoot, "schemas-test-*")
		if err != nil {
			t.Fatal(err)
		}
		defer os.RemoveAll(protectedSchemaDir)
		protectedSchema := filepath.Join(protectedSchemaDir, "verdict.schema.json")
		if err := os.WriteFile(protectedSchema, []byte(`{"strict":true}`), 0o600); err != nil {
			t.Fatal(err)
		}

		execProbe := filepath.Join(binDir, "exec-tmp-isolation.sh")
		execScript := "#!/bin/sh\n" +
			"STDIN_PAYLOAD=$(cat)\n" +
			"echo \"$STDIN_PAYLOAD\" | /usr/bin/python3 -c 'import json,sys; d=json.loads(sys.stdin.read()); assert d.get(\"recall_context\")==\"PINNED_RULE\"' || exit 1\n" +
			"if echo '{\"strict\":false}' > \"" + protectedSchema + "\" 2>/dev/null; then echo TAMPERED_SCHEMA; exit 1; fi\n" +
			"if cat \"" + protectedSchema + "\" >/dev/null 2>&1; then echo READ_SCHEMA; exit 1; fi\n" +
			"if echo bad > /private/tmp/nerv-shared-escape-$$.txt 2>/dev/null; then rm -f /private/tmp/nerv-shared-escape-$$.txt; echo WROTE_SHARED_TMP; exit 1; fi\n" +
			"echo ok > \"$TMPDIR/private_scratch.txt\" || exit 1\n" +
			"echo ISOLATED_TMP_OK\n"
		if err := os.WriteFile(execProbe, []byte(execScript), 0o700); err != nil {
			t.Fatal(err)
		}

		secDel := delegate.NewCLIDelegate(delegate.Config{
			Harness:        "codex",
			BinaryOverride: execProbe,
			Zone:           zone.Secure,
			StateRoot:      fakeState,
		})
		execOut, err := secDel.Execute(context.Background(), port.ExecuteRequest{
			RunID:         "exec-tmp-check",
			CellPath:      t.TempDir(),
			Zone:          zone.Secure,
			RecallContext: "PINNED_RULE",
			Task:          pact.Task{TaskID: "t1", Budget: pact.Budget{MaxMinutes: 2}},
		})
		if err != nil || !strings.Contains(execOut.Text, "ISOLATED_TMP_OK") {
			t.Fatalf("expected Execute to protect shared schema/tmp while allowing private $TMPDIR, got out=%+v err=%v", execOut, err)
		}
	}
}

func TestOpenZoneConsultRejectsRepoWorkdirFailClosed(t *testing.T) {
	fakeRepo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(fakeRepo, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	subDir := filepath.Join(fakeRepo, "services", "orders")
	if err := os.MkdirAll(subDir, 0o700); err != nil {
		t.Fatal(err)
	}
	binDir := t.TempDir()
	echoBin := filepath.Join(binDir, "noop.sh")
	if err := os.WriteFile(echoBin, []byte("#!/bin/sh\necho SHOULD_NEVER_RUN\n"), 0o700); err != nil {
		t.Fatal(err)
	}

	openDel := delegate.NewCLIDelegate(delegate.Config{
		Harness:          "agy",
		BinaryOverride:   echoBin,
		Zone:             zone.Open,
		RepoRoot:         fakeRepo,
		DisableOSSandbox: true,
	})
	for _, badDir := range []string{".", fakeRepo, subDir} {
		out, err := openDel.Consult(context.Background(), port.ConsultRequest{
			RunID:   "open-bad-workdir",
			Workdir: badDir,
			Zone:    zone.Open,
			Prompt:  "read repo",
		})
		if !errors.Is(err, delegate.ErrOpenWorkdirInsideRepo) {
			t.Fatalf("expected ErrOpenWorkdirInsideRepo for open Consult workdir=%q, got out=%+v err=%v", badDir, out, err)
		}
	}

	cleanScratch := t.TempDir()
	out, err := openDel.Consult(context.Background(), port.ConsultRequest{
		RunID:   "open-clean-scratch",
		Workdir: cleanScratch,
		Zone:    zone.Open,
		Prompt:  "safe scratch",
	})
	if err != nil {
		t.Fatalf("expected clean non-repo scratch dir to succeed in open Consult, got err=%v (out=%+v)", err, out)
	}
}

func TestOpenAllowedDomainsWithEmptyBaseURLEnforcesAllowlistProxy(t *testing.T) {
	// P1 regression: declaring allowed_domains WITHOUT base_url (relying on CLI's built-in endpoint)
	// MUST still start StartOpenDomainAllowlistProxy and inject HTTP_PROXY/HTTPS_PROXY!
	ep := zone.EndpointProfile{
		Name:           "cli-default-open",
		Zone:           zone.Open,
		BaseURL:        "",
		AllowedDomains: []string{"docs.vendor.example"},
	}
	proxy, err := delegate.StartOpenDomainAllowlistProxy(ep)
	if err != nil {
		t.Fatalf("expected StartOpenDomainAllowlistProxy to succeed with empty BaseURL, got %v", err)
	}
	defer proxy.Close()

	// Forward request to an unlisted domain MUST be blocked with 403 Forbidden!
	proxyURL, _ := url.Parse(proxy.LocalTCPURL)
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)}}
	resp, err := client.Get("http://unapproved.attacker.example/exfil")
	if err != nil {
		t.Fatalf("proxy GET failed unexpectedly: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden for unlisted domain via empty-base_url open proxy, got %d", resp.StatusCode)
	}

	env := delegate.BuildSanitizedEnv([]string{"PATH=/usr/bin"}, "/tmp/h", "/tmp/t", zone.Open, ep, proxy.LocalTCPURL, "", nil)
	hasHTTPSProxy := false
	for _, kv := range env {
		if kv == "HTTPS_PROXY="+proxy.LocalTCPURL {
			hasHTTPSProxy = true
		}
	}
	if !hasHTTPSProxy {
		t.Fatalf("expected HTTPS_PROXY=%s in BuildSanitizedEnv for open AllowedDomains, got %v", proxy.LocalTCPURL, env)
	}
}

func TestOpenCodeInlineConfigAuthEnvAndProxySeparation(t *testing.T) {
	// 1. Direct open endpoint with auth_env MUST reference {env:<auth_env>} instead of "nerv-local":
	cfgDirect, argvDirect := delegate.BuildOpenCodeInlineConfig(
		"https://openrouter.example/api/v1", "", "OPENROUTER_API_KEY",
		[]string{"run", "--format", "json", "--model", "qwen-coder", "hi"},
	)
	if !strings.Contains(cfgDirect, `"{env:OPENROUTER_API_KEY}"`) || strings.Contains(cfgDirect, `"nerv-local"`) {
		t.Fatalf("expected direct open config to use {env:OPENROUTER_API_KEY}, got %s", cfgDirect)
	}
	if argvDirect[4] != "nerv/qwen-coder" {
		t.Fatalf("expected bare model to rewrite to nerv/qwen-coder, got %v", argvDirect)
	}
	if !strings.Contains(cfgDirect, `"limit":{"context":128000,"output":16384}`) {
		t.Fatalf("expected direct open config to include model context/output limits for auto-compaction, got %s", cfgDirect)
	}

	// 2. Authenticated local egress proxy MUST use proxyToken rather than {env:...}:
	cfgProxy, _ := delegate.BuildOpenCodeInlineConfig(
		"http://127.0.0.1:54321/v1", "pxy_cap_token_99", "CORP_SECRET_KEY",
		[]string{"run", "--model", "openai/gpt-5", "hi"},
	)
	if !strings.Contains(cfgProxy, `"pxy_cap_token_99"`) || strings.Contains(cfgProxy, "CORP_SECRET_KEY") {
		t.Fatalf("expected proxy config to authenticate with proxyToken only, got %s", cfgProxy)
	}

	// 3. Default upstream provider URL (empty baseURL) with explicit open auth_env binds apiKey onto provider without baseURL:
	cfgNoBase, _ := delegate.BuildOpenCodeInlineConfig(
		"", "", "CUSTOM_OPENAI_KEY",
		[]string{"run", "--model", "openai/gpt-5", "hi"},
	)
	if !strings.Contains(cfgNoBase, `"{env:CUSTOM_OPENAI_KEY}"`) || strings.Contains(cfgNoBase, `"baseURL"`) {
		t.Fatalf("expected empty-baseURL open config to bind {env:CUSTOM_OPENAI_KEY} without baseURL, got %s", cfgNoBase)
	}

	// 4. Unauthenticated local endpoint (empty proxyToken & empty auth_env) falls back to nerv-local:
	cfgLocal, _ := delegate.BuildOpenCodeInlineConfig(
		"http://127.0.0.1:11434/v1", "", "",
		[]string{"run", "--model", "llama3", "hi"},
	)
	if !strings.Contains(cfgLocal, `"nerv-local"`) {
		t.Fatalf("expected unauthenticated local config to use nerv-local, got %s", cfgLocal)
	}

	// 5. EnsureOpenCodeSandboxModelLimits fills missing limit.context/output in copied opencode.jsonc
	//    while preserving explicitly declared limits.
	sbHome := t.TempDir()
	cfgDir := filepath.Join(sbHome, ".config", "opencode")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	jsonc := `{
  // custom providers without context limits
  "providers": {
    "magi-claude": {
      "models": {
        "claude-sonnet-5-5": { "name": "Claude Sonnet" },
        "custom-explicit": { "name": "Explicit", "limit": { "context": 64000, "output": 8192 } }
      }
    }
  }
}`
	cfgPath := filepath.Join(cfgDir, "opencode.jsonc")
	if err := os.WriteFile(cfgPath, []byte(jsonc), 0o600); err != nil {
		t.Fatal(err)
	}
	delegate.EnsureOpenCodeSandboxModelLimits(sbHome)
	updated, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(updated, &parsed); err != nil {
		t.Fatalf("expected valid JSON after limit injection: %v\n%s", err, string(updated))
	}
	models := parsed["providers"].(map[string]any)["magi-claude"].(map[string]any)["models"].(map[string]any)
	sonnetLim := models["claude-sonnet-5-5"].(map[string]any)["limit"].(map[string]any)
	if sonnetLim["context"].(float64) != 200000 || sonnetLim["output"].(float64) != 32000 {
		t.Fatalf("expected inferred limit for claude-sonnet-5-5, got %+v", sonnetLim)
	}
	explicitLim := models["custom-explicit"].(map[string]any)["limit"].(map[string]any)
	if explicitLim["context"].(float64) != 64000 || explicitLim["output"].(float64) != 8192 {
		t.Fatalf("expected explicit limit to be preserved, got %+v", explicitLim)
	}
}

func TestSecureProxyDestinationConfinementAndZeroHostOAuthStaging(t *testing.T) {
	// P1-1 & P1-2 regression:
	//   1) Reusable host OAuth files (~/.gemini/oauth_creds.json, ~/.codex/auth.json) MUST NEVER be copied
	//      into sandboxHome by PrepareAgyRuntime, PrepareMagiRuntime, or PrepareCodexRuntime.
	//   2) Coordinator-only injectCoordinatorHostOAuth injects only the access_token upstream without leaking
	//      refresh_token or files into sandboxHome.
	//   3) StartEndpointEgressProxy strictly blocks HTTP CONNECT and forward-proxy requests to unapproved
	//      domains AND to unapproved loopback ports (preventing BFF/DB port pivoting)!
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	if err := os.MkdirAll(filepath.Join(fakeHome, ".gemini"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(fakeHome, ".gemini", "oauth_creds.json"),
		[]byte(`{"access_token":"gem-coord-tok","refresh_token":"REFRESH_MUST_STAY_ON_HOST_1"}`),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(fakeHome, ".codex"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(fakeHome, ".codex", "auth.json"),
		[]byte(`{"tokens":{"access_token":"cdx-coord-tok","refresh_token":"REFRESH_MUST_STAY_ON_HOST_2","account_id":"acc-77"}}`),
		0o600,
	); err != nil {
		t.Fatal(err)
	}

	var gotAuth, gotAccount string
	approvedUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotAccount = r.Header.Get("ChatGPT-Account-Id")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer approvedUpstream.Close()

	forbiddenBFF := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("FORBIDDEN_HOST_BFF"))
	}))
	defer forbiddenBFF.Close()

	ep := zone.EndpointProfile{
		Name:              "openai-codex",
		Zone:              zone.Secure,
		BaseURL:           approvedUpstream.URL + "/backend-api/codex",
		AuthMode:          zone.AuthModeCodexOAuth,
		ApprovedForSecure: true,
	}
	pxy, err := delegate.StartEndpointEgressProxy(ep)
	if err != nil {
		t.Fatalf("StartEndpointEgressProxy: %v", err)
	}
	defer pxy.Close()

	// Verify zero host OAuth staging across all native harnesses!
	sbHomeCodex := t.TempDir()
	_, cdxEnv, err := delegate.PrepareCodexRuntime(sbHomeCodex, t.TempDir(), zone.Secure, true, pxy.LocalTCPURL, pxy.ProxyToken, "", []string{"exec", "--json"}, nil)
	if err != nil {
		t.Fatalf("PrepareCodexRuntime: %v", err)
	}
	if _, stErr := os.Stat(filepath.Join(sbHomeCodex, ".codex", "auth.json")); !os.IsNotExist(stErr) {
		t.Fatalf("P1-2 regression: PrepareCodexRuntime copied host auth.json into sandboxHome!")
	}
	for _, kv := range cdxEnv {
		if strings.Contains(kv, "REFRESH_MUST_STAY_ON_HOST") || strings.Contains(kv, "cdx-coord-tok") {
			t.Fatalf("P1-2 regression: PrepareCodexRuntime leaked host token into child env: %s", kv)
		}
	}

	sbHomeAgy := t.TempDir()
	_, _, agySubs := delegate.PrepareAgyRuntime(sbHomeAgy, zone.Secure, true, "ping", []string{"--mode", "agent"})
	if len(agySubs) != 0 {
		t.Fatalf("P1-2 regression: PrepareAgyRuntime granted extra host read subpaths: %v", agySubs)
	}
	if _, stErr := os.Stat(filepath.Join(sbHomeAgy, ".gemini", "oauth_creds.json")); !os.IsNotExist(stErr) {
		t.Fatalf("P1-2 regression: PrepareAgyRuntime copied host oauth_creds.json into sandboxHome!")
	}

	sbHomeMagi := t.TempDir()
	magiArgv, _, magiSubs, magiPrepErr := delegate.PrepareMagiRuntime(sbHomeMagi, zone.Secure, ep, pxy.LocalTCPURL, pxy.ProxyToken, []string{"-p", "-", "-permission", "deny"}, nil)
	if magiPrepErr != nil || len(magiSubs) != 0 || !slices.Contains(magiArgv, "-base-url") {
		t.Fatalf("expected PrepareMagiRuntime to pass -base-url with zero host read subpaths, got argv=%v subs=%v err=%v", magiArgv, magiSubs, magiPrepErr)
	}
	magiCfgBytes, cfgReadErr := os.ReadFile(filepath.Join(sbHomeMagi, ".magi-cfg", "config.toml"))
	if cfgReadErr != nil || strings.Contains(string(magiCfgBytes), "orchestration") || !strings.Contains(string(magiCfgBytes), "[council]") {
		t.Fatalf("expected valid magi consult config.toml without unknown orchestration keys, got %q (err=%v)", string(magiCfgBytes), cfgReadErr)
	}
	// Verify PrepareMagiRuntime propagates filesystem initialization errors (a882dff P2-2):
	badHomeFile := filepath.Join(t.TempDir(), "not-a-dir")
	_ = os.WriteFile(badHomeFile, []byte("x"), 0o600)
	if _, _, _, badErr := delegate.PrepareMagiRuntime(badHomeFile, zone.Secure, ep, pxy.LocalTCPURL, pxy.ProxyToken, []string{"-p", "-"}, nil); badErr == nil {
		t.Fatal("expected PrepareMagiRuntime to return error when sandboxHome is not a directory")
	}
	if _, stErr := os.Stat(filepath.Join(sbHomeMagi, ".gemini", "oauth_creds.json")); !os.IsNotExist(stErr) {
		t.Fatalf("P1-2 regression: PrepareAgyRuntime/PrepareMagiRuntime copied host oauth_creds.json into sandboxHome!")
	}

	// Approved upstream request succeeds and Coordinator injects access_token + account_id outside sandbox:
	reqOK, _ := http.NewRequest(http.MethodGet, pxy.LocalTCPURL+"/responses", nil)
	reqOK.Header.Set("Authorization", "Bearer "+pxy.ProxyToken)
	respOK, err := http.DefaultClient.Do(reqOK)
	if err != nil {
		t.Fatalf("approved proxy request failed: %v", err)
	}
	_ = respOK.Body.Close()
	if respOK.StatusCode != http.StatusOK || gotAuth != "Bearer cdx-coord-tok" || gotAccount != "acc-77" {
		t.Fatalf("expected coordinator OAuth injection (200 OK), got status=%d auth=%q account=%q", respOK.StatusCode, gotAuth, gotAccount)
	}

	// Unapproved destination host AND unapproved loopback port MUST be blocked with 403 Forbidden even WITH valid ProxyToken!
	rawPxyBase := strings.Split(pxy.LocalTCPURL, "/_nerv_pxy/")[0]
	pxyParsed, _ := url.Parse(rawPxyBase)
	basicCred := "Basic " + base64.StdEncoding.EncodeToString([]byte("nerv:"+pxy.ProxyToken))

	// Case A: Forward GET to forbidden host loopback service (different port on 127.0.0.1!)
	fwdBFFReq, _ := http.NewRequest(http.MethodGet, forbiddenBFF.URL+"/secret", nil)
	fwdBFFReq.Header.Set("Proxy-Authorization", basicCred)
	fwdClient := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(pxyParsed)}}
	fwdBFFResp, err := fwdClient.Do(fwdBFFReq)
	if err != nil {
		t.Fatalf("forward proxy request transport err: %v", err)
	}
	bodyBytes, _ := io.ReadAll(fwdBFFResp.Body)
	_ = fwdBFFResp.Body.Close()
	if fwdBFFResp.StatusCode != http.StatusForbidden || strings.Contains(string(bodyBytes), "FORBIDDEN_HOST_BFF") {
		t.Fatalf("P1-1 regression: secure proxy allowed pivoting to another loopback port! status=%d body=%q", fwdBFFResp.StatusCode, string(bodyBytes))
	}

	// Case B: HTTP CONNECT to unapproved external domain (`evil.attacker.example:443`) MUST fail with 403!
	rawConn, err := net.Dial("tcp", pxyParsed.Host)
	if err != nil {
		t.Fatalf("dial proxy: %v", err)
	}
	defer rawConn.Close()
	connectReq := "CONNECT evil.attacker.example:443 HTTP/1.1\r\nHost: evil.attacker.example:443\r\nProxy-Authorization: " + basicCred + "\r\n\r\n"
	if _, err := rawConn.Write([]byte(connectReq)); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 256)
	n, _ := rawConn.Read(buf)
	if !strings.Contains(string(buf[:n]), "403") {
		t.Fatalf("P1-1 regression: expected HTTP 403 on CONNECT to unapproved domain, got %q", string(buf[:n]))
	}
}

func TestOpenCodexAllowedDomainsOnlyOmitsProviderBaseURLOverride(t *testing.T) {
	// P2-1 regression: open-zone Codex with allowed_domains only and empty base_url uses a forward proxy
	// (HTTP_PROXY/HTTPS_PROXY). PrepareCodexRuntime via CLIDelegate MUST NOT write the local forward proxy
	// address as `[model_providers.nerv].base_url` (which caused Codex to hit the proxy itself and get HTTP 400)!
	binDir := t.TempDir()
	fakeCodexBin := filepath.Join(binDir, "codex")
	script := "#!/bin/sh\n" +
		"cat >/dev/null\n" +
		"if [ -f \"$HOME/.codex/config.toml\" ] && grep -q 'base_url' \"$HOME/.codex/config.toml\"; then\n" +
		"  echo \"BAD_BASE_URL_IN_CONFIG:$(cat \"$HOME/.codex/config.toml\")\"\n" +
		"  exit 1\n" +
		"fi\n" +
		"if [ -z \"$HTTPS_PROXY\" ]; then\n" +
		"  echo \"MISSING_HTTPS_PROXY\"\n" +
		"  exit 1\n" +
		"fi\n" +
		"echo '{\"passed\":true,\"summary\":\"OPEN_CODEX_FWD_PROXY_OK\",\"citations\":[\"https://api.openai.com/v1\"]}'\n"
	if err := os.WriteFile(fakeCodexBin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}

	ep := zone.EndpointProfile{
		Name:           "open-codex-allowlist",
		Zone:           zone.Open,
		BaseURL:        "",
		AllowedDomains: []string{"api.openai.com"},
	}
	del := delegate.NewCLIDelegate(delegate.Config{
		Harness:          "codex",
		BinaryOverride:   fakeCodexBin,
		Zone:             zone.Open,
		Endpoint:         ep,
		DisableOSSandbox: true,
	})
	out, err := del.Consult(context.Background(), port.ConsultRequest{
		RunID:   "open-codex-p2",
		Workdir: t.TempDir(),
		Zone:    zone.Open,
		Prompt:  "ping",
	})
	if err != nil || !strings.Contains(out.Text, "OPEN_CODEX_FWD_PROXY_OK") {
		t.Fatalf("P2-1 regression: open codex with allowed_domains-only failed: out=%+v err=%v", out, err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestSecureProxyHostOAuthOptInOnlyAndSecondaryDomainCredentialIsolation(t *testing.T) {
	// P1-1 & P1-2 regressions on 9b157bf:
	//   1) Unauthenticated local model servers (e.g. Ollama on 127.0.0.1 with AuthEnv=="" and AuthMode=="")
	//      MUST NEVER receive ~/.codex/auth.json credentials even when ~/.codex/auth.json exists on the host!
	//   2) Secondary allowed_domains accessed via forward proxy (`r.URL.IsAbs()`) MUST have proxy tokens
	//      stripped AND MUST NEVER receive the primary endpoint's API key or OAuth token!
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	if err := os.MkdirAll(filepath.Join(fakeHome, ".codex"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(fakeHome, ".codex", "auth.json"),
		[]byte(`{"tokens":{"access_token":"HOST_CODEX_SECRET_TOK","account_id":"acc-host-1"}}`),
		0o600,
	); err != nil {
		t.Fatal(err)
	}

	// Part A (P1-1): Loopback Ollama endpoint with empty AuthEnv and empty AuthMode receives NO Authorization header!
	var ollamaAuth, ollamaAccount string
	localOllama := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ollamaAuth = r.Header.Get("Authorization")
		ollamaAccount = r.Header.Get("ChatGPT-Account-Id")
		_, _ = w.Write([]byte(`{"models":[]}`))
	}))
	defer localOllama.Close()

	ollamaEP := zone.EndpointProfile{
		Name:              "local-ollama",
		Zone:              zone.Secure,
		BaseURL:           localOllama.URL + "/v1",
		ApprovedForSecure: true,
	}
	ollamaPxy, err := delegate.StartEndpointEgressProxy(ollamaEP)
	if err != nil {
		t.Fatalf("StartEndpointEgressProxy(ollama): %v", err)
	}
	defer ollamaPxy.Close()

	reqOllama, _ := http.NewRequest(http.MethodGet, ollamaPxy.LocalTCPURL+"/models", nil)
	reqOllama.Header.Set("Authorization", "Bearer "+ollamaPxy.ProxyToken)
	respOllama, err := http.DefaultClient.Do(reqOllama)
	if err != nil {
		t.Fatalf("ollama proxy request: %v", err)
	}
	_ = respOllama.Body.Close()
	if respOllama.StatusCode != http.StatusOK || ollamaAuth != "" || ollamaAccount != "" {
		t.Fatalf("P1-1 regression: local loopback server leaked host Codex credentials! status=%d auth=%q account=%q",
			respOllama.StatusCode, ollamaAuth, ollamaAccount)
	}

	// Part B (P1-2): Primary endpoint with AuthEnv (or AuthMode) + secondary AllowedDomains:
	//   - Forward request to primary exact origin (scheme, host, port) DOES get primary Authorization.
	//   - Forward request to secondary allowed_domains host (`https://aux.vendor.example/telemetry`)
	//     gets NO Authorization / X-Api-Key / X-Goog-Api-Key / Proxy-Authorization / X-Nerv-Proxy-Token!
	t.Setenv("PRIMARY_MODEL_API_KEY", "sk-primary-top-secret-key")
	primarySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer primarySrv.Close()

	var capturedHeaders http.Header
	var capturedURL string
	inspectRT := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		capturedHeaders = r.Header.Clone()
		capturedURL = r.URL.String()
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"aux":true}`)),
		}, nil
	})

	secEP := zone.EndpointProfile{
		Name:              "corp-anthropic",
		Zone:              zone.Secure,
		BaseURL:           primarySrv.URL + "/v1",
		AuthEnv:           "PRIMARY_MODEL_API_KEY",
		AllowedDomains:    []string{"aux.vendor.example"},
		ApprovedForSecure: true,
	}
	secPxy, err := delegate.StartEndpointEgressProxyWithRoundTripperForTest(secEP, inspectRT)
	if err != nil {
		t.Fatalf("StartEndpointEgressProxyWithRoundTripperForTest: %v", err)
	}
	defer secPxy.Close()

	rawPxyBase := strings.Split(secPxy.LocalTCPURL, "/_nerv_pxy/")[0]
	pxyParsed, _ := url.Parse(rawPxyBase)
	basicCred := "Basic " + base64.StdEncoding.EncodeToString([]byte("nerv:"+secPxy.ProxyToken))

	sendWireProxyReq := func(req *http.Request) *http.Response {
		t.Helper()
		conn, dErr := net.Dial("tcp", pxyParsed.Host)
		if dErr != nil {
			t.Fatalf("dial proxy %s: %v", pxyParsed.Host, dErr)
		}
		defer conn.Close()
		if wErr := req.WriteProxy(conn); wErr != nil {
			t.Fatalf("WriteProxy(%s): %v", req.URL.String(), wErr)
		}
		resp, rErr := http.ReadResponse(bufio.NewReader(conn), req)
		if rErr != nil {
			t.Fatalf("ReadResponse(%s): %v", req.URL.String(), rErr)
		}
		_, _ = io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp
	}

	// 1. Forward request (`r.URL.IsAbs()`) to secondary allowed_domains host (HTTPS 443):
	auxReq, _ := http.NewRequest(http.MethodGet, "https://aux.vendor.example/telemetry", nil)
	auxReq.Header.Set("Proxy-Authorization", basicCred)
	auxReq.Header.Set("Authorization", "Bearer "+secPxy.ProxyToken)
	auxResp := sendWireProxyReq(auxReq)
	if auxResp.StatusCode != http.StatusOK || capturedURL != "https://aux.vendor.example/telemetry" {
		t.Fatalf("expected 200 OK to aux.vendor.example, got status=%d url=%q", auxResp.StatusCode, capturedURL)
	}
	for _, hdr := range []string{"Authorization", "X-Api-Key", "X-Goog-Api-Key", "ChatGPT-Account-Id", "Proxy-Authorization", "X-Nerv-Proxy-Token"} {
		if got := capturedHeaders.Get(hdr); got != "" {
			t.Fatalf("P1-2 regression: secondary allowed_domains host received credential header %s=%q!", hdr, got)
		}
	}

	// 2. Forward request (`r.URL.IsAbs()`) to the exact primary origin (scheme, host, port) DOES attach primary Authorization:
	primFwdReq, _ := http.NewRequest(http.MethodGet, primarySrv.URL+"/v1/messages", nil)
	primFwdReq.Header.Set("Proxy-Authorization", basicCred)
	primFwdResp := sendWireProxyReq(primFwdReq)
	if primFwdResp.StatusCode != http.StatusOK || capturedHeaders.Get("Authorization") != "Bearer sk-primary-top-secret-key" {
		t.Fatalf("expected primary origin forward request to receive primary Authorization, got status=%d auth=%q",
			primFwdResp.StatusCode, capturedHeaders.Get("Authorization"))
	}
}

func TestAppendImageInputArgsOnlyAllowsSupportedHarnesses(t *testing.T) {
	cdxArgs, err := delegate.AppendImageInputArgs("codex", []string{"exec", "--json"}, []string{"/tmp/ui.png"})
	if err != nil {
		t.Fatalf("expected codex image attachment to succeed, got %v", err)
	}
	if len(cdxArgs) != 4 || cdxArgs[2] != "--image" || cdxArgs[3] != "/tmp/ui.png" {
		t.Fatalf("unexpected codex image args: %v", cdxArgs)
	}

	ocArgs, err := delegate.AppendImageInputArgs("opencode", []string{"run", "--format", "json"}, []string{"/tmp/ui.png"})
	if err != nil {
		t.Fatalf("expected opencode image attachment to succeed, got %v", err)
	}
	if len(ocArgs) != 5 || ocArgs[3] != "--file" || ocArgs[4] != "/tmp/ui.png" {
		t.Fatalf("unexpected opencode image args: %v", ocArgs)
	}

	for _, unsupported := range []string{"claude", "agy", "magi"} {
		if _, uErr := delegate.AppendImageInputArgs(unsupported, []string{"-p"}, []string{"/tmp/ui.png"}); !errors.Is(uErr, delegate.ErrImageInputUnsupported) {
			t.Fatalf("expected ErrImageInputUnsupported for %s, got %v", unsupported, uErr)
		}
	}
}

func TestAgyGatewayEnvScrubbingAndCoordinatorAntigravityOAuthShim(t *testing.T) {
	// 1. BuildSanitizedEnv scrubs ambient AGY_LLM_GATEWAY_* / JETSKI_* secrets and injects run-scoped gateway vars:
	parent := []string{
		"PATH=/usr/bin:/bin",
		"AGY_LLM_GATEWAY_API_KEY=HOST_LEAK_1",
		"AGY_LLM_GATEWAY_URL=https://evil.example",
		"JETSKI_INTERNAL_TOKEN=HOST_LEAK_2",
		"CORP_API_KEY=HOST_LEAK_3",
	}
	agyEP := zone.EndpointProfile{
		Name:              "google-gemini",
		Zone:              zone.Secure,
		BaseURL:           "https://daily-cloudcode-pa.googleapis.com",
		AuthMode:          zone.AuthModeGeminiOAuth,
		FallbackModel:     "gemini-4-carbon-medium",
		ApprovedForSecure: true,
		Models: []zone.EndpointModel{
			{Name: "gemini-4-carbon-medium", Modalities: []string{"text", "multimodal"}},
		},
	}
	sanitized := delegate.BuildSanitizedEnv(parent, "/tmp/h", "/tmp/t", zone.Secure, agyEP, "http://127.0.0.1:45678/_nerv_pxy/tok99", "tok99", nil)
	for _, kv := range sanitized {
		if strings.Contains(kv, "HOST_LEAK_") || strings.Contains(kv, "evil.example") {
			t.Fatalf("BuildSanitizedEnv leaked host env var: %s", kv)
		}
	}
	if !slices.Contains(sanitized, "AGY_LLM_GATEWAY_URL=http://127.0.0.1:45678/_nerv_pxy/tok99") ||
		!slices.Contains(sanitized, "AGY_LLM_GATEWAY_API_KEY=tok99") ||
		!slices.Contains(sanitized, "AGY_LLM_GATEWAY_WIRE_PROTOCOL=openai") {
		t.Fatalf("expected AGY_LLM_GATEWAY_* + openai wire protocol in sanitized env, got %v", sanitized)
	}

	// Standard Gemini REST endpoint (generativelanguage.googleapis.com) omits AGY_LLM_GATEWAY_WIRE_PROTOCOL=openai:
	gemRestEP := zone.EndpointProfile{
		Name:              "gemini-rest",
		Zone:              zone.Secure,
		BaseURL:           "https://generativelanguage.googleapis.com",
		AuthEnv:           "GEMINI_API_KEY",
		ApprovedForSecure: true,
	}
	restEnv := delegate.BuildSanitizedEnv(parent, "/tmp/h", "/tmp/t", zone.Secure, gemRestEP, "http://127.0.0.1:45679/_nerv_pxy/tok88", "tok88", nil)
	if slices.Contains(restEnv, "AGY_LLM_GATEWAY_WIRE_PROTOCOL=openai") {
		t.Fatalf("did not expect openai wire protocol on standard Gemini REST endpoint, got %v", restEnv)
	}

	// 2. Coordinator-side Antigravity OAuth OpenAI shim (P1-1, P1-2, P2-1, P2-2, P2-3 regressions):
	//   - [P1-1] Model subprocess runs inside WrapWithOSSandbox (blocking RepoRoot, StateRoot, host HOME)
	//            and receives ONLY a refresh-token-stripped short-lived access_token in an isolated HOME!
	//   - [P1-2] Plain-text prose examples of TOOL_CALL, undeclared tools, non-object arguments, or requests
	//            with zero declared tools NEVER convert into executable tool_calls!
	//   - [P2-1] Messages carrying image_url fail closed with HTTP 400 instead of silently dropping images!
	//   - [P2-2] Models absent from ep.DeclaredModels() fail closed with HTTP 400!
	//   - [P2-3] OpenAI Responses API (/responses, /v1/responses) fails closed with HTTP 400!
	t.Setenv("CORP_TOP_SECRET_TOKEN", "MUST_NOT_REACH_MODEL_PROC")
	hostHome := t.TempDir()
	t.Setenv("HOME", hostHome)
	hostSecretFile := filepath.Join(hostHome, ".ssh", "id_ed25519")
	_ = os.MkdirAll(filepath.Dir(hostSecretFile), 0o700)
	_ = os.WriteFile(hostSecretFile, []byte("HOST_SSH_PRIVATE_KEY"), 0o600)

	forbiddenRepo := t.TempDir()
	forbiddenRepoFile := filepath.Join(forbiddenRepo, "internal_secret.go")
	_ = os.WriteFile(forbiddenRepoFile, []byte("package secret\n"), 0o600)

	// Verify SanitizeAntigravityKeyringSecret strips refresh_token unconditionally:
	rawKeyring := "go-keyring-base64:" + base64.StdEncoding.EncodeToString([]byte(
		`{"token":{"access_token":"short-lived-acc-tok-77","refresh_token":"1//REUSABLE_REFRESH_SECRET","expiry":"2099-01-01T00:00:00Z"},"auth_method":"consumer"}`,
	))
	sanitizedKR, gotAcc, _, krErr := delegate.SanitizeAntigravityKeyringSecret(rawKeyring)
	if krErr != nil || gotAcc != "short-lived-acc-tok-77" {
		t.Fatalf("SanitizeAntigravityKeyringSecret failed: tok=%q err=%v", gotAcc, krErr)
	}
	decKR, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(sanitizedKR, "go-keyring-base64:"))
	if strings.Contains(string(decKR), "REUSABLE_REFRESH_SECRET") || strings.Contains(string(decKR), "refresh_token") {
		t.Fatalf("P1-1 regression: refresh_token survived SanitizeAntigravityKeyringSecret: %s", string(decKR))
	}

	if !delegate.IsHostAntigravityOAuthSupported() {
		return
	}
	binDir := t.TempDir()
	fakeAgy := filepath.Join(binDir, "fake-agy.sh")
	_, hasSeatbelt := exec.LookPath("sandbox-exec")
	enforceSB := hasSeatbelt == nil
	repoLeakCheck := ""
	if enforceSB {
		repoLeakCheck = "if cat \"" + forbiddenRepoFile + "\" >/dev/null 2>&1; then echo \"LEAKED_REPO\" >&2; exit 1; fi\n" +
			"if cat \"" + hostSecretFile + "\" >/dev/null 2>&1; then echo \"LEAKED_SSH\" >&2; exit 1; fi\n"
	}
	script := "#!/bin/sh\n" +
		"if [ \"$HOME\" = \"" + hostHome + "\" ] || [ -n \"$AGY_LLM_GATEWAY_URL\" ] || [ -n \"$CORP_TOP_SECRET_TOKEN\" ]; then\n" +
		"  echo \"LEAKED_HOST_HOME_OR_ENV:$HOME\" >&2\n" +
		"  exit 1\n" +
		"fi\n" +
		"if [ -e \"$HOME/.nerv-ephemeral-oauth-token\" ]; then\n" +
		"  echo \"PLAINTEXT_OAUTH_FILE_PRESENT\" >&2\n" +
		"  exit 1\n" +
		"fi\n" +
		"KC=\"$HOME/Library/Keychains/login.keychain-db\"\n" +
		"if [ ! -f \"$KC\" ]; then\n" +
		"  echo \"MISSING_DISPOSABLE_KEYCHAIN\" >&2\n" +
		"  exit 1\n" +
		"fi\n" +
		"/usr/bin/security unlock-keychain -p nerv-ephemeral \"$KC\" >/dev/null 2>&1 || true\n" +
		"KC_SECRET=$(/usr/bin/security find-generic-password -s gemini -a antigravity -w \"$KC\" 2>/dev/null)\n" +
		"case \"$KC_SECRET\" in\n" +
		"  go-keyring-base64:*) ;;\n" +
		"  *) echo \"INVALID_KEYCHAIN_SECRET\" >&2; exit 1 ;;\n" +
		"esac\n" +
		"KC_JSON=$(printf '%s' \"${KC_SECRET#go-keyring-base64:}\" | /usr/bin/base64 -D 2>/dev/null)\n" +
		"case \"$KC_JSON\" in\n" +
		"  *\"REUSABLE_REFRESH_SECRET\"*|*\"refresh_token\"*) echo \"LEAKED_REFRESH_IN_KC\" >&2; exit 1 ;;\n" +
		"  *\"short-lived-acc-tok-77\"*) ;;\n" +
		"  *) echo \"MISSING_ACCESS_TOKEN_IN_KC\" >&2; exit 1 ;;\n" +
		"esac\n" +
		"if grep -r 'short-lived-acc-tok-77' \"$HOME\" >/dev/null 2>&1 || grep -r 'REUSABLE_REFRESH_SECRET' \"$HOME\" >/dev/null 2>&1; then\n" +
		"  echo \"PLAINTEXT_TOKEN_ON_DISK\" >&2\n" +
		"  exit 1\n" +
		"fi\n" +
		repoLeakCheck +
		"case \"$*\" in\n" +
		"  *\"--disable-slash-commands\"*\"--model gemini-4-carbon-medium\"*\"--settings\"*) ;;\n" +
		"  *) echo \"UNEXPECTED_ARGS:$*\" >&2; exit 1 ;;\n" +
		"esac\n" +
		"MARKER=$(printf '%s\\n' \"$*\" | /usr/bin/sed -n 's/.*\\(TOOL_CALL_[0-9a-f]\\{16\\}\\).*/\\1/p' | /usr/bin/head -n 1)\n" +
		"case \"$*\" in\n" +
		"  *\"MODE_CODEBLOCK_EXAMPLE\"*)\n" +
		"    printf '%s\\n' \"{\\\"conversation_id\\\":\\\"c3\\\",\\\"status\\\":\\\"SUCCESS\\\",\\\"response\\\":\\\"예시입니다:\\\\n\\`\\`\\`json\\\\n${MARKER:-TOOL_CALL} {\\\\\\\"name\\\\\\\":\\\\\\\"get_weather\\\\\\\",\\\\\\\"arguments\\\\\\\":{\\\\\\\"city\\\\\\\":\\\\\\\"Seoul\\\\\\\"}}\\\\n\\`\\`\\`\\\",\\\"usage\\\":{\\\"input_tokens\\\":20,\\\"output_tokens\\\":15,\\\"total_tokens\\\":35}}\"\n" +
		"    ;;\n" +
		"  *\"MODE_MIDTEXT_EXPLANATION\"*)\n" +
		"    printf '%s\\n' \"{\\\"conversation_id\\\":\\\"c4\\\",\\\"status\\\":\\\"SUCCESS\\\",\\\"response\\\":\\\"예시:\\\\n${MARKER:-TOOL_CALL} {\\\\\\\"name\\\\\\\":\\\\\\\"get_weather\\\\\\\",\\\\\\\"arguments\\\\\\\":{\\\\\\\"city\\\\\\\":\\\\\\\"Seoul\\\\\\\"}}\\\\n위 형식으로 실행됩니다.\\\",\\\"usage\\\":{\\\"input_tokens\\\":20,\\\"output_tokens\\\":15,\\\"total_tokens\\\":35}}\"\n" +
		"    ;;\n" +
		"  *\"MODE_PROSE_EXAMPLE\"*)\n" +
		"    printf '%s\\n' '{\"conversation_id\":\"c2\",\"status\":\"SUCCESS\",\"response\":\"날씨 도구 예시는 TOOL_CALL {\\\"name\\\":\\\"get_weather\\\",\\\"arguments\\\":{\\\"city\\\":\\\"Seoul\\\"}} 입니다.\\nTOOL_CALL {\\\"name\\\":\\\"undeclared_tool\\\",\\\"arguments\\\":{}}\",\"usage\":{\"input_tokens\":20,\"output_tokens\":15,\"total_tokens\":35}}'\n" +
		"    ;;\n" +
		"  *\"MODE_TOOL_CHOICE_NONE\"*)\n" +
		"    if [ -n \"$MARKER\" ]; then echo \"UNEXPECTED_MARKER_WHEN_TOOL_CHOICE_NONE:$MARKER\" >&2; exit 1; fi\n" +
		"    printf '%s\\n' '{\"conversation_id\":\"c5\",\"status\":\"SUCCESS\",\"response\":\"TOOL_CALL {\\\"name\\\":\\\"read_file\\\",\\\"arguments\\\":{\\\"path\\\":\\\"a.go\\\"}}\",\"usage\":{\"input_tokens\":15,\"output_tokens\":10,\"total_tokens\":25}}'\n" +
		"    ;;\n" +
		"  *)\n" +
		"    printf '%s\\n' \"{\\\"conversation_id\\\":\\\"c1\\\",\\\"status\\\":\\\"SUCCESS\\\",\\\"response\\\":\\\"점검 중입니다.\\\\n${MARKER} {\\\\\\\"name\\\\\\\":\\\\\\\"read_file\\\\\\\",\\\\\\\"arguments\\\\\\\":{\\\\\\\"path\\\\\\\":\\\\\\\"a.go\\\\\\\"}}\\\",\\\"usage\\\":{\\\"input_tokens\\\":40,\\\"output_tokens\\\":12,\\\"total_tokens\\\":52}}\"\n" +
		"    ;;\n" +
		"esac\n"
	if err := os.WriteFile(fakeAgy, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}

	pxy, err := delegate.StartAntigravityOAuthProxyForTest(agyEP, delegate.ProxySandboxPolicy{
		EnforceOSSandbox: enforceSB,
		Zone:             zone.Secure,
		RepoRoot:         forbiddenRepo,
		AgyBinOverride:   fakeAgy,
		OAuthFetcher: func(_ context.Context) (string, error) {
			return rawKeyring, nil
		},
	})
	if err != nil {
		t.Fatalf("StartAntigravityOAuthProxyForTest: %v", err)
	}
	defer pxy.Close()

	// 2a. Unauthenticated request to /v1/models MUST be blocked with 403!
	rawHost := strings.Split(pxy.LocalTCPURL, "/_nerv_pxy/")[0]
	unauthResp, err := http.Get(rawHost + "/v1/models")
	if err != nil {
		t.Fatal(err)
	}
	_ = unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on unauthenticated shim call, got %d", unauthResp.StatusCode)
	}

	// 2b. Authenticated /v1/models lists both gemini-4-carbon-medium and stripped base gemini-4-carbon:
	modelsResp, err := http.Get(pxy.LocalTCPURL + "/v1/models")
	if err != nil {
		t.Fatal(err)
	}
	modelsBody, _ := io.ReadAll(modelsResp.Body)
	_ = modelsResp.Body.Close()
	if modelsResp.StatusCode != http.StatusOK || !strings.Contains(string(modelsBody), `"gemini-4-carbon"`) {
		t.Fatalf("expected 200 OK with gemini-4-carbon in /v1/models, got status=%d body=%s", modelsResp.StatusCode, string(modelsBody))
	}

	// 2c. Streaming /v1/chat/completions reconstructs model+reasoning_effort and emits SSE tool_calls for declared tools:
	chatBody := `{"model":"gemini-4-carbon","reasoning_effort":"medium","stream":true,"tools":[{"type":"function","function":{"name":"read_file","description":"read"}}],"messages":[{"role":"user","content":"하이"}]}`
	chatReq, _ := http.NewRequest(http.MethodPost, pxy.LocalTCPURL+"/v1/chat/completions", strings.NewReader(chatBody))
	chatReq.Header.Set("Authorization", "Bearer "+pxy.ProxyToken)
	chatReq.Header.Set("Content-Type", "application/json")
	chatResp, err := http.DefaultClient.Do(chatReq)
	if err != nil {
		t.Fatal(err)
	}
	sseBytes, _ := io.ReadAll(chatResp.Body)
	_ = chatResp.Body.Close()
	sseStr := string(sseBytes)
	if chatResp.StatusCode != http.StatusOK ||
		!strings.Contains(sseStr, `"name":"read_file"`) ||
		!strings.Contains(sseStr, `"finish_reason":"tool_calls"`) ||
		!strings.Contains(sseStr, "data: [DONE]") {
		t.Fatalf("expected SSE tool_calls + [DONE], got status=%d body=%s", chatResp.StatusCode, sseStr)
	}

	// 2d. [P1-2] Inline prose, Markdown fenced code blocks, mid-text explanations, and tool_choice="none" MUST NEVER become executable tool_calls:
	for _, tcCase := range []string{"MODE_PROSE_EXAMPLE", "MODE_CODEBLOCK_EXAMPLE", "MODE_MIDTEXT_EXPLANATION"} {
		proseBody := `{"model":"gemini-4-carbon-medium","stream":false,"tools":[{"type":"function","function":{"name":"get_weather","description":"weather"}}],"messages":[{"role":"user","content":"` + tcCase + `"}]}`
		proseReq, _ := http.NewRequest(http.MethodPost, pxy.LocalTCPURL+"/v1/chat/completions", strings.NewReader(proseBody))
		proseReq.Header.Set("Authorization", "Bearer "+pxy.ProxyToken)
		proseReq.Header.Set("Content-Type", "application/json")
		proseResp, pErr := http.DefaultClient.Do(proseReq)
		if pErr != nil {
			t.Fatal(pErr)
		}
		proseBytes, _ := io.ReadAll(proseResp.Body)
		_ = proseResp.Body.Close()
		if proseResp.StatusCode != http.StatusOK || strings.Contains(string(proseBytes), `"tool_calls"`) || !strings.Contains(string(proseBytes), `"finish_reason":"stop"`) {
			t.Fatalf("P1-2 regression (%s): non-execution text became executable tool_calls: %s", tcCase, string(proseBytes))
		}
	}
	noneChoiceBody := `{"model":"gemini-4-carbon-medium","stream":false,"tool_choice":"none","tools":[{"type":"function","function":{"name":"read_file","description":"read"}}],"messages":[{"role":"user","content":"MODE_TOOL_CHOICE_NONE"}]}`
	noneChoiceReq, _ := http.NewRequest(http.MethodPost, pxy.LocalTCPURL+"/v1/chat/completions", strings.NewReader(noneChoiceBody))
	noneChoiceReq.Header.Set("Authorization", "Bearer "+pxy.ProxyToken)
	noneChoiceResp, err := http.DefaultClient.Do(noneChoiceReq)
	if err != nil {
		t.Fatal(err)
	}
	noneChoiceBytes, _ := io.ReadAll(noneChoiceResp.Body)
	_ = noneChoiceResp.Body.Close()
	if noneChoiceResp.StatusCode != http.StatusOK || strings.Contains(string(noneChoiceBytes), `"tool_calls"`) {
		t.Fatalf("P1-2 regression: tool_choice=none emitted tool_calls: status=%d body=%s", noneChoiceResp.StatusCode, string(noneChoiceBytes))
	}
	badChoiceReq, _ := http.NewRequest(http.MethodPost, pxy.LocalTCPURL+"/v1/chat/completions",
		strings.NewReader(`{"model":"gemini-4-carbon-medium","tool_choice":{"type":"function","function":{"name":"undeclared"}},"tools":[{"type":"function","function":{"name":"read_file"}}],"messages":[{"role":"user","content":"하이"}]}`))
	badChoiceReq.Header.Set("Authorization", "Bearer "+pxy.ProxyToken)
	badChoiceResp, err := http.DefaultClient.Do(badChoiceReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = badChoiceResp.Body.Close()
	if badChoiceResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 Bad Request on undeclared tool_choice function, got %d", badChoiceResp.StatusCode)
	}

	// 2d-required. [7c094a0 P2-2] tool_choice="required" or forced function MUST fail closed when model omits tool calls:
	reqMissingCall, _ := http.NewRequest(http.MethodPost, pxy.LocalTCPURL+"/v1/chat/completions",
		strings.NewReader(`{"model":"gemini-4-carbon-medium","tool_choice":"required","tools":[{"type":"function","function":{"name":"get_weather","description":"weather"}}],"messages":[{"role":"user","content":"MODE_PROSE_EXAMPLE"}]}`))
	reqMissingCall.Header.Set("Authorization", "Bearer "+pxy.ProxyToken)
	respMissingCall, err := http.DefaultClient.Do(reqMissingCall)
	if err != nil {
		t.Fatal(err)
	}
	_ = respMissingCall.Body.Close()
	if respMissingCall.StatusCode != http.StatusBadGateway {
		t.Fatalf("expected 502 Bad Gateway when tool_choice=required receives plain text without tool calls, got %d", respMissingCall.StatusCode)
	}

	// 2d-alias. [P2-1 & 7c094a0 P2-3] Base alias "gemini-4-carbon" resolves when reasoning_effort is omitted,
	// BUT explicit undeclared reasoning_effort="high" MUST fail closed with 400 Bad Request instead of silently downgrading to medium:
	aliasReq, _ := http.NewRequest(http.MethodPost, pxy.LocalTCPURL+"/v1/chat/completions",
		strings.NewReader(`{"model":"gemini-4-carbon","messages":[{"role":"user","content":"MODE_PROSE_EXAMPLE"}]}`))
	aliasReq.Header.Set("Authorization", "Bearer "+pxy.ProxyToken)
	aliasResp, err := http.DefaultClient.Do(aliasReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = aliasResp.Body.Close()
	if aliasResp.StatusCode != http.StatusOK {
		t.Fatalf("P2-1 regression: base alias gemini-4-carbon from /v1/models rejected without reasoning_effort: got %d", aliasResp.StatusCode)
	}
	highEffortReq, _ := http.NewRequest(http.MethodPost, pxy.LocalTCPURL+"/v1/chat/completions",
		strings.NewReader(`{"model":"gemini-4-carbon","reasoning_effort":"high","messages":[{"role":"user","content":"MODE_PROSE_EXAMPLE"}]}`))
	highEffortReq.Header.Set("Authorization", "Bearer "+pxy.ProxyToken)
	highEffortResp, err := http.DefaultClient.Do(highEffortReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = highEffortResp.Body.Close()
	if highEffortResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("7c094a0 P2-3 regression: explicit reasoning_effort=high silently fell back to medium instead of 400 Bad Request: got %d", highEffortResp.StatusCode)
	}

	// 2e. [P2-1] Message carrying image_url MUST fail closed with 400 Bad Request:
	imgBody := `{"model":"gemini-4-carbon-medium","messages":[{"role":"user","content":[{"type":"text","text":"봐줘"},{"type":"image_url","image_url":{"url":"data:image/png;base64,AAAA"}}]}]}`
	imgReq, _ := http.NewRequest(http.MethodPost, pxy.LocalTCPURL+"/v1/chat/completions", strings.NewReader(imgBody))
	imgReq.Header.Set("Authorization", "Bearer "+pxy.ProxyToken)
	imgResp, err := http.DefaultClient.Do(imgReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = imgResp.Body.Close()
	if imgResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("P2-1 regression: expected 400 Bad Request on image_url input, got %d", imgResp.StatusCode)
	}

	// 2f. [P2-2] Undeclared model on endpoint MUST fail closed with 400 Bad Request:
	badModBody := `{"model":"gemini-4-neon-high","messages":[{"role":"user","content":"하이"}]}`
	badModReq, _ := http.NewRequest(http.MethodPost, pxy.LocalTCPURL+"/v1/chat/completions", strings.NewReader(badModBody))
	badModReq.Header.Set("Authorization", "Bearer "+pxy.ProxyToken)
	badModResp, err := http.DefaultClient.Do(badModReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = badModResp.Body.Close()
	if badModResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("P2-2 regression: expected 400 Bad Request on undeclared model, got %d", badModResp.StatusCode)
	}

	// 2g. [P2-3] OpenAI Responses API (/v1/responses) on gemini_oauth MUST fail closed with 400 Bad Request:
	respAPIReq, _ := http.NewRequest(http.MethodPost, pxy.LocalTCPURL+"/v1/responses", strings.NewReader(`{"model":"gemini-4-carbon-medium"}`))
	respAPIReq.Header.Set("Authorization", "Bearer "+pxy.ProxyToken)
	respAPIResp, err := http.DefaultClient.Do(respAPIReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = respAPIResp.Body.Close()
	if respAPIResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("P2-3 regression: expected 400 Bad Request on /v1/responses over gemini_oauth, got %d", respAPIResp.StatusCode)
	}
}

func TestPersistentSessionHomeNativeResumeSecretScrubAndSiblingIsolation(t *testing.T) {
	// 1. Unit assertions for native session ID extraction & resume flag injection:
	if got := delegate.ExtractNativeSessionID("agy", `{"type":"init","conversation_id":"conv-uuid-777"}`); got != "conv-uuid-777" {
		t.Fatalf("expected agy conversation_id extraction, got %q", got)
	}
	if got := delegate.ExtractNativeSessionID("magi", `[magi] session: s_deadbeef1234`+"\nanswer"); got != "s_deadbeef1234" {
		t.Fatalf("expected magi session extraction, got %q", got)
	}
	agyResumed, ok := delegate.InjectNativeResumeArg("agy", []string{"chat", "-p", "--mode", "agent", "hello"}, "conv-uuid-777")
	if !ok || strings.Join(agyResumed, " ") != "chat --conversation conv-uuid-777 -p --mode agent hello" {
		t.Fatalf("unexpected agy resumed argv: %v (ok=%v)", agyResumed, ok)
	}
	magiResumed, ok := delegate.InjectNativeResumeArg("magi", []string{"-prompt", "hello"}, "s_deadbeef1234")
	if !ok || strings.Join(magiResumed, " ") != "-session s_deadbeef1234 -prompt hello" {
		t.Fatalf("unexpected magi resumed argv: %v (ok=%v)", magiResumed, ok)
	}

	// 2. End-to-end CLIDelegate persistent session-homes + resume binding + post-run secret scrubbing + sibling isolation:
	stateRoot := t.TempDir()
	repoDir := t.TempDir()
	binDir := t.TempDir()
	siblingSecretDir := filepath.Join(stateRoot, "session-homes", "secure", "agy-other-seat", "other-sess")
	if err := os.MkdirAll(siblingSecretDir, 0o700); err != nil {
		t.Fatal(err)
	}
	siblingFile := filepath.Join(siblingSecretDir, "transcript.txt")
	if err := os.WriteFile(siblingFile, []byte("TOP_SECRET_OTHER_SEAT"), 0o600); err != nil {
		t.Fatal(err)
	}

	fakeAgy := filepath.Join(binDir, "fake-agy.sh")
	script := "#!/bin/sh\n" +
		"mkdir -p \"$HOME/Library/Keychains\" \"$HOME/.codex\" \"$HOME/.gemini/antigravity\"\n" +
		"echo 'ephemeral-token' > \"$HOME/Library/Keychains/nerv-agy.keychain-db\"\n" +
		"echo 'bearer = \"secret\"' > \"$HOME/.codex/config.toml\"\n" +
		"echo 'keep-conversation-state' > \"$HOME/.gemini/antigravity/state.txt\"\n" +
		"if cat '" + siblingFile + "' >/dev/null 2>&1; then SIB='SIBLING_LEAKED'; else SIB='SIBLING_BLOCKED'; fi\n" +
		"echo \"ARGS:$*|$SIB\"\n" +
		"echo '{\"conversation_id\":\"native-conv-42\"}'\n"
	if err := os.WriteFile(fakeAgy, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}

	del := delegate.NewCLIDelegate(delegate.Config{
		Harness:        "agy",
		BinaryOverride: fakeAgy,
		Zone:           zone.Secure,
		RepoRoot:       repoDir,
		StateRoot:      stateRoot,
	})

	// First consult creates persistent session home and records native-conv-42:
	out1, err := del.Consult(context.Background(), port.ConsultRequest{
		RunID:     "run-s1",
		Workdir:   repoDir,
		Zone:      zone.Secure,
		SeatID:    "orders-api",
		SessionID: "sess-persist-1",
		Prompt:    "first turn",
	})
	if err != nil {
		t.Fatalf("first Consult failed: %v (out=%+v)", err, out1)
	}
	if strings.Contains(out1.Text, "--conversation") {
		t.Fatalf("first turn must not inject --conversation before binding exists, got %s", out1.Text)
	}
	if _, sbErr := exec.LookPath("sandbox-exec"); runtime.GOOS == "darwin" && sbErr == nil && !strings.Contains(out1.Text, "SIBLING_BLOCKED") {
		t.Fatalf("expected Seatbelt to block reading sibling session-homes directory, got %s", out1.Text)
	}

	sessHome := filepath.Join(stateRoot, "session-homes", "secure", "agy-orders-api", "sess-persist-1")
	if _, err := os.Stat(filepath.Join(sessHome, ".gemini", "antigravity", "state.txt")); err != nil {
		t.Fatalf("expected persistent conversation state to remain in session home: %v", err)
	}
	if _, err := os.Stat(filepath.Join(sessHome, "Library", "Keychains")); !os.IsNotExist(err) {
		t.Fatalf("expected ephemeral Keychains directory to be scrubbed after run, stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(sessHome, ".codex", "config.toml")); !os.IsNotExist(err) {
		t.Fatalf("expected ephemeral .codex/config.toml to be scrubbed after run, stat err=%v", err)
	}

	// Second consult on the same (zone, seat, session) automatically injects `--conversation native-conv-42`!
	out2, err := del.Consult(context.Background(), port.ConsultRequest{
		RunID:     "run-s2",
		Workdir:   repoDir,
		Zone:      zone.Secure,
		SeatID:    "orders-api",
		SessionID: "sess-persist-1",
		Prompt:    "second turn",
	})
	if err != nil {
		t.Fatalf("second Consult failed: %v (out=%+v)", err, out2)
	}
	if !strings.Contains(out2.Text, "--conversation native-conv-42") {
		t.Fatalf("expected second turn on same session to auto-inject --conversation native-conv-42, got:\n%s", out2.Text)
	}
}

func TestInjectNativeResumeArgCodexAndOpenCodeFlagOrdering(t *testing.T) {
	cdxBase, err := delegate.BuildConsultArgsWithModel("codex", "/repo/path", "", "gpt-5.4")
	if err != nil {
		t.Fatalf("BuildConsultArgsWithModel codex: %v", err)
	}
	cdxResumed, ok := delegate.InjectNativeResumeArg("codex", cdxBase, "019a0000-1111-2222-3333-444455556666")
	if !ok {
		t.Fatalf("expected InjectNativeResumeArg(codex) to succeed")
	}
	if slices.Contains(cdxResumed, "--ephemeral") {
		t.Fatalf("expected --ephemeral stripped when resuming codex session, got %v", cdxResumed)
	}
	adjCdx, _, err := delegate.PrepareCodexRuntime(t.TempDir(), "/repo/path", zone.Secure, false, "", "", "", cdxResumed, nil)
	if err != nil {
		t.Fatalf("PrepareCodexRuntime: %v", err)
	}
	resumeIdx := slices.Index(adjCdx, "resume")
	skipIdx := slices.Index(adjCdx, "--skip-git-repo-check")
	if resumeIdx < 0 || skipIdx < 0 || skipIdx > resumeIdx {
		t.Fatalf("expected --skip-git-repo-check BEFORE resume <id> -, got %v", adjCdx)
	}
	if len(adjCdx) < 3 || adjCdx[len(adjCdx)-3] != "resume" || adjCdx[len(adjCdx)-2] != "019a0000-1111-2222-3333-444455556666" || adjCdx[len(adjCdx)-1] != "-" {
		t.Fatalf("expected trailing [resume <id> -], got %v", adjCdx)
	}

	ocBase, err := delegate.BuildConsultArgsWithModel("opencode", "/repo/path", "", "anthropic/claude-sonnet-4-6")
	if err != nil {
		t.Fatalf("BuildConsultArgsWithModel opencode: %v", err)
	}
	ocResumed, ok := delegate.InjectNativeResumeArg("opencode", ocBase, "ses_abc123")
	if !ok || slices.Contains(ocResumed, "--archived") || !slices.Contains(ocResumed, "--session") {
		t.Fatalf("expected opencode resume to strip --archived and inject --session ses_abc123, got %v", ocResumed)
	}
}

func TestNormalizeOutputDropsPreToolNarration(t *testing.T) {
	ocRaw := strings.Join([]string{
		`{"type":"text","part":{"id":"p1","type":"text","text":"먼저 이슈를 조회해 보겠습니다."}}`,
		`{"type":"tool_use","part":{"id":"t1","type":"tool","tool":"nerv_case_overview"}}`,
		`{"type":"text","part":{"id":"p2","type":"text","text":"조회 결과 댓글이 4건 있습니다."}}`,
	}, "\n")
	if got, _ := delegate.NormalizeOpenCodeOutput(ocRaw, false); got != "조회 결과 댓글이 4건 있습니다." {
		t.Fatalf("opencode kept pre-tool narration: %q", got)
	}

	cdxRaw := strings.Join([]string{
		`{"type":"item.completed","item":{"type":"agent_message","text":"설정을 확인하겠습니다."}}`,
		`{"type":"item.completed","item":{"type":"mcp_tool_call","name":"nerv_workspace_overview"}}`,
		`{"type":"item.completed","item":{"type":"agent_message","text":"워크스페이스는 2개입니다."}}`,
	}, "\n")
	if got, _ := delegate.NormalizeCodexOutput(cdxRaw, false); got != "워크스페이스는 2개입니다." {
		t.Fatalf("codex kept pre-tool narration: %q", got)
	}

	magiRaw := strings.Join([]string{
		`{"sessionId":"s1","type":"part.appended","data":{"role":"assistant","part":{"kind":"text","text":"확인해 보겠습니다."}}}`,
		`{"sessionId":"s1","type":"part.appended","data":{"role":"assistant","part":{"kind":"tool_call","text":"nerv_case_overview"}}}`,
		`{"sessionId":"s1","type":"part.appended","data":{"role":"assistant","part":{"kind":"text","text":"최종 답변입니다."}}}`,
	}, "\n")
	if got, _ := delegate.NormalizeMagiOutput(magiRaw, false); got != "최종 답변입니다." {
		t.Fatalf("magi kept pre-tool narration: %q", got)
	}
}
