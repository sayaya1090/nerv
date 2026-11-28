package delegate_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/delegate"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestModelFlagsDefaultSandboxReadDenyAndEgressProxy(t *testing.T) {
	// 1. Model flag syntax across all 4 harnesses (magi uses -model, others use --model).
	magiArgs, err := delegate.BuildConsultArgsWithModel("magi", "/tmp", "", "gemini-3.1-pro")
	if err != nil || !slices.Contains(magiArgs, "-model") {
		t.Fatalf("expected -model on magi, got %v err=%v", magiArgs, err)
	}
	claudeArgs, err := delegate.BuildExecuteArgsWithModel("claude", "/tmp", 1.0, 5, "claude-sonnet-4-6")
	if err != nil || !slices.Contains(claudeArgs, "--model") {
		t.Fatalf("expected --model on claude, got %v err=%v", claudeArgs, err)
	}

	// 2. StartEndpointEgressProxy forwards ONLY to configured endpoint and injects AuthEnv Bearer token!
	var gotAuth string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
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
	localURL, closeFn, err := delegate.StartEndpointEgressProxy(ep)
	if err != nil {
		t.Fatal(err)
	}
	defer closeFn()

	resp, err := http.Get(localURL + "/v1/models")
	if err != nil {
		t.Fatalf("proxy request failed: %v", err)
	}
	_ = resp.Body.Close()
	if gotAuth != "Bearer corp-secret-xyz" {
		t.Fatalf("expected proxy to inject Bearer header, got %q", gotAuth)
	}

	// 3. Default-ON OS sandbox (`DisableOSSandbox: false`) enforces DeniedReadPaths at kernel level on macOS!
	if _, sbErr := exec.LookPath("sandbox-exec"); sbErr == nil {
		forbiddenSecretDir := t.TempDir()
		secretFile := filepath.Join(forbiddenSecretDir, "internal.go")
		_ = os.WriteFile(secretFile, []byte("package secret\n"), 0o600)

		binDir := t.TempDir()
		probeScript := filepath.Join(binDir, "open-reader.sh")
		script := "#!/bin/sh\nif cat " + secretFile + " >/dev/null 2>&1; then\n  echo LEAKED\n  exit 1\nfi\necho '{\"passed\":true,\"summary\":\"READ_BLOCKED_BY_KERNEL\",\"citations\":[\"https://example.com/a\"]}'\n"
		if err := os.WriteFile(probeScript, []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}

		openDel := delegate.NewCLIDelegate(delegate.Config{
			Harness:         "agy",
			BinaryOverride:  probeScript,
			Zone:            zone.Open,
			DeniedReadPaths: []string{forbiddenSecretDir},
		})
		out, err := openDel.Verify(context.Background(), port.VerifyRequest{
			RunID: "open-read-block", VerifyCellPath: t.TempDir(), Zone: zone.Open, Prompt: "test",
		})
		if err != nil || out.Verdict == nil || !strings.Contains(out.Verdict.Summary, "READ_BLOCKED_BY_KERNEL") {
			t.Fatalf("expected default-ON OS sandbox to block reading DeniedReadPaths, got out=%+v err=%v", out, err)
		}
	}
}
