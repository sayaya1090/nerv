package delegate

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestCLIDelegateConsult_DisableSandboxOptInAndDefaultEnforced(t *testing.T) {
	workDir := t.TempDir()
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "host-marker.txt")
	if err := os.WriteFile(outsideFile, []byte("HOST_DISCOVERY_OK"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Stub codex binary that reads the outside file and prints its content.
	// It also touches a marker in workdir only when TOUCH_WORKDIR=1 is set in env.
	binDir := t.TempDir()
	stubBin := filepath.Join(binDir, "codex-stub")
	script := `#!/bin/sh
cat "` + outsideFile + `"
printf '\n'
`
	if err := os.WriteFile(stubBin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	// Default delegate keeps OS sandbox enabled (DisableOSSandbox: false).
	del := NewCLIDelegate(Config{
		Harness:        "codex",
		BinaryOverride: stubBin,
		Zone:           zone.Secure,
		StateRoot:      t.TempDir(),
	})

	wantDefaultEnforced := OSSandboxSupported()
	if del.OSSandboxEnforced() != wantDefaultEnforced {
		t.Fatalf("expected default OSSandboxEnforced=%v, got %v", wantDefaultEnforced, del.OSSandboxEnforced())
	}

	// 1. With DisableSandbox: true, OS sandbox wrapping and tree-hash guard are bypassed for this consult call.
	out, err := del.Consult(context.Background(), port.ConsultRequest{
		RunID:          "setup-discover-1",
		Workdir:        workDir,
		Zone:           zone.Secure,
		Prompt:         "inspect host",
		DisableSandbox: true,
	})
	if err != nil {
		t.Fatalf("Consult with DisableSandbox=true failed: %v (output=%q)", err, out.Text)
	}
	if !strings.Contains(out.Text, "HOST_DISCOVERY_OK") {
		t.Fatalf("expected host file content in output when DisableSandbox=true, got %q", out.Text)
	}

	// 2. Original delegate instance must remain fail-closed (DisableOSSandbox not mutated).
	if del.OSSandboxEnforced() != wantDefaultEnforced {
		t.Fatalf("Consult with DisableSandbox=true must not mutate delegate's default OSSandboxEnforced=%v", wantDefaultEnforced)
	}

	// 3. Default Consult (DisableSandbox: false) still enforces tree-hash immutability when workdir is mutated.
	mutatingBin := filepath.Join(binDir, "codex-mutator")
	mutScript := `#!/bin/sh
echo mutated > "` + filepath.Join(workDir, "touched.txt") + `"
echo DONE
`
	if err := os.WriteFile(mutatingBin, []byte(mutScript), 0o755); err != nil {
		t.Fatal(err)
	}
	nonSandboxedDefault := NewCLIDelegate(Config{
		Harness:          "codex",
		BinaryOverride:   mutatingBin,
		Zone:             zone.Secure,
		StateRoot:        t.TempDir(),
		DisableOSSandbox: true,
	})
	if _, err := nonSandboxedDefault.Consult(context.Background(), port.ConsultRequest{
		RunID:   "normal-consult-mut",
		Workdir: workDir,
		Zone:    zone.Secure,
		Prompt:  "do not mutate",
	}); err == nil {
		t.Fatal("expected ErrConsultMutatedTree when DisableSandbox=false and workdir is mutated")
	}
}
