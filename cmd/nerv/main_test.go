package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/ledger"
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
}
