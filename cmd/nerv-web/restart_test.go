//go:build !windows

package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestResolveReexecExecutable_PrefersStartupPathOverPrevOrDeleted(t *testing.T) {
	dir := t.TempDir()
	binPath := filepath.Join(dir, "nerv-web")
	if err := os.WriteFile(binPath, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	// 1. After AtomicReplaceBinary on Linux, /proc/self/exe resolves to "<path>.prev" or "<path> (deleted)".
	// When startupExe still exists (newly swapped binary), resolveReexecExecutable must return startupExe.
	got, err := resolveReexecExecutable(binPath, func() (string, error) {
		return binPath + ".prev", nil
	}, os.Stat)
	if err != nil {
		t.Fatalf("resolveReexecExecutable: %v", err)
	}
	if got != binPath {
		t.Fatalf("expected startup binary path %q, got %q", binPath, got)
	}

	// 2. Even if startupExe was empty, a Linux "(deleted)" or ".prev" path falls back to the swapped binary.
	gotDeleted, err := resolveReexecExecutable("", func() (string, error) {
		return binPath + " (deleted)", nil
	}, os.Stat)
	if err != nil {
		t.Fatalf("resolveReexecExecutable(deleted): %v", err)
	}
	if gotDeleted != binPath {
		t.Fatalf("expected trimmed path %q, got %q", binPath, gotDeleted)
	}

	gotPrev, err := resolveReexecExecutable("", func() (string, error) {
		return binPath + ".prev", nil
	}, os.Stat)
	if err != nil {
		t.Fatalf("resolveReexecExecutable(.prev): %v", err)
	}
	if gotPrev != binPath {
		t.Fatalf("expected .prev stripped to %q, got %q", binPath, gotPrev)
	}
}

func TestRestartUpdatedBinary_ReexecsInPlaceEvenUnderSupervisors(t *testing.T) {
	dir := t.TempDir()
	binPath := filepath.Join(dir, "nerv-web")
	if err := os.WriteFile(binPath, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Simulate systemd + launchd supervisor environment variables.
	t.Setenv("INVOCATION_ID", "systemd-invocation-123")
	t.Setenv("NOTIFY_SOCKET", "/run/systemd/notify")
	t.Setenv("XPC_SERVICE_NAME", "dev.sayaya.nerv")

	origExec := execSelfFunc
	origExit := exitAfterRestartFailureFunc
	t.Cleanup(func() {
		execSelfFunc = origExec
		exitAfterRestartFailureFunc = origExit
	})

	var execPath string
	execCalled := false
	exitCalled := false
	execSelfFunc = func(argv0 string, _ []string, _ []string) error {
		execCalled = true
		execPath = argv0
		return nil
	}
	exitAfterRestartFailureFunc = func(_ int) {
		exitCalled = true
	}

	restartUpdatedBinary(binPath)

	if !execCalled {
		t.Fatal("expected restartUpdatedBinary to re-exec in-place even under systemd/launchd, instead of clean exit(0)")
	}
	if execPath != binPath {
		t.Fatalf("expected exec path %q, got %q", binPath, execPath)
	}
	if exitCalled {
		t.Fatal("unexpected os.Exit call when in-place re-exec succeeded")
	}
}

func TestRestartUpdatedBinary_ExitsNonZeroWhenReexecFails(t *testing.T) {
	dir := t.TempDir()
	binPath := filepath.Join(dir, "nerv-web")
	if err := os.WriteFile(binPath, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	origExec := execSelfFunc
	origExit := exitAfterRestartFailureFunc
	t.Cleanup(func() {
		execSelfFunc = origExec
		exitAfterRestartFailureFunc = origExit
	})

	execSelfFunc = func(_ string, _ []string, _ []string) error {
		return errors.New("exec format error")
	}
	exitCode := 0
	exitAfterRestartFailureFunc = func(code int) {
		exitCode = code
	}

	restartUpdatedBinary(binPath)

	if exitCode == 0 {
		t.Fatal("expected non-zero exit code on re-exec failure so Restart=on-failure can recover")
	}
}
