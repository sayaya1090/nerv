package delegate

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/zone"
)

func TestLinuxBwrapAlwaysUnsharesNetworkInSecureZone(t *testing.T) {
	work := t.TempDir()
	home := t.TempDir()
	runTmp := t.TempDir()
	deniedRepo := t.TempDir()
	sockDir := t.TempDir()
	sockPath := filepath.Join(sockDir, "egress.sock")
	if err := os.WriteFile(sockPath, []byte{}, 0o600); err != nil {
		t.Fatal(err)
	}

	// Even when AllowedLocalURL is non-empty (local Ollama or remote VPC proxy), Linux secure-zone
	// bwrap MUST unconditionally include --unshare-net and bridge ONLY the Unix socket!
	_, wrapped, err := buildLinuxBwrapCommand(
		"/usr/bin/bwrap",
		"/usr/local/bin/codex",
		[]string{"exec", "--json"},
		work, home, runTmp,
		nil,
		[]string{deniedRepo},
		SandboxSpec{
			Workdir:         work,
			SandboxHome:     home,
			SandboxTmp:      runTmp,
			Zone:            zone.Secure,
			AllowedLocalURL: "http://127.0.0.1:54321",
			ProxyUnixSocket: sockPath,
			DeniedReadPaths: []string{deniedRepo},
		},
	)
	if err != nil {
		t.Fatalf("buildLinuxBwrapCommand: %v", err)
	}
	if !slices.Contains(wrapped, "--unshare-net") {
		t.Fatalf("CRITICAL regression: Linux secure bwrap omitted --unshare-net when AllowedLocalURL was set: %v", wrapped)
	}
	if !slices.Contains(wrapped, evalOrAbs(sockDir)) {
		t.Fatalf("expected Unix socket directory %s to be bind-mounted into bwrap, got %v", evalOrAbs(sockDir), wrapped)
	}

	// Verify deniedRepo is masked with --tmpfs!
	masked := false
	realDenied := evalOrAbs(deniedRepo)
	for i := 0; i+1 < len(wrapped); i++ {
		if wrapped[i] == "--tmpfs" && (wrapped[i+1] == deniedRepo || wrapped[i+1] == realDenied) {
			masked = true
			break
		}
	}
	if !masked {
		t.Fatalf("expected deniedRepo %s to be masked by --tmpfs, got %v", deniedRepo, wrapped)
	}
}
