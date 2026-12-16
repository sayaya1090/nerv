package delegate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseBwrapVersionAndPermsSupport(t *testing.T) {
	t.Parallel()
	cases := []struct {
		out        string
		wantRaw    string
		wantOK     bool
		wantPerms  bool
	}{
		{"bubblewrap 0.4.0\n", "0.4.0", true, false},
		{"bubblewrap 0.4.1\n", "0.4.1", true, false},
		{"bubblewrap 0.5.0\n", "0.5.0", true, true},
		{"bubblewrap 0.11.0\n", "0.11.0", true, true},
		{"bubblewrap 1.0.0-rc1\n", "1.0.0-rc1", true, true},
		{"unknown output\n", "", false, false},
	}
	for _, tc := range cases {
		maj, min, _, raw, ok := parseBwrapVersion(tc.out)
		if ok != tc.wantOK || raw != tc.wantRaw {
			t.Fatalf("parseBwrapVersion(%q) = (%d,%d,%q,%v), want raw=%q ok=%v", tc.out, maj, min, raw, ok, tc.wantRaw, tc.wantOK)
		}
		if ok && bwrapVersionSupportsPerms(maj, min) != tc.wantPerms {
			t.Fatalf("bwrapVersionSupportsPerms(%d,%d) = %v, want %v", maj, min, !tc.wantPerms, tc.wantPerms)
		}
	}
}

func writeFakeBwrap(t *testing.T, script string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "bwrap")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatalf("write fake bwrap: %v", err)
	}
	return p
}

func TestCheckBwrapSupport_RejectsOldVersionWithActionableError(t *testing.T) {
	t.Parallel()
	bin := writeFakeBwrap(t, `if [ "$1" = "--version" ]; then echo "bubblewrap 0.4.0"; exit 0; fi; exit 1`)
	ver, ok, err := CheckBwrapSupport(bin)
	if ok || err == nil {
		t.Fatalf("expected error for bubblewrap 0.4.0, got ver=%q ok=%v err=%v", ver, ok, err)
	}
	if ver != "0.4.0" {
		t.Fatalf("expected version 0.4.0, got %q", ver)
	}
	msg := err.Error()
	if !strings.Contains(msg, "bubblewrap >= 0.5.0") || !strings.Contains(msg, "found 0.4.0") {
		t.Fatalf("expected actionable version error, got %q", msg)
	}
}

func TestCheckBwrapSupport_AcceptsModernVersionAndHelpFallback(t *testing.T) {
	t.Parallel()
	modern := writeFakeBwrap(t, `if [ "$1" = "--version" ]; then echo "bubblewrap 0.11.0"; exit 0; fi; exit 1`)
	ver, ok, err := CheckBwrapSupport(modern)
	if err != nil || !ok || ver != "0.11.0" {
		t.Fatalf("expected bubblewrap 0.11.0 to pass, got ver=%q ok=%v err=%v", ver, ok, err)
	}
	// Second call hits cache cleanly.
	ver2, ok2, err2 := CheckBwrapSupport(modern)
	if err2 != nil || !ok2 || ver2 != "0.11.0" {
		t.Fatalf("cached CheckBwrapSupport failed: ver=%q ok=%v err=%v", ver2, ok2, err2)
	}

	helpOnly := writeFakeBwrap(t, `if [ "$1" = "--help" ]; then echo "  --perms OCTAL"; exit 0; fi; echo "custom-bwrap"; exit 0`)
	_, ok3, err3 := CheckBwrapSupport(helpOnly)
	if err3 != nil || !ok3 {
		t.Fatalf("expected --help --perms fallback to pass, got ok=%v err=%v", ok3, err3)
	}
}
