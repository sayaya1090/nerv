package delegate

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/webcred"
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
	if i := slices.Index(wrapped, webcred.Directory()); i < 1 || wrapped[i-1] != "--tmpfs" {
		t.Fatal("credential vault is visible")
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

func TestOpenNetworkRequiresIsolatedPublicEgress(t *testing.T) {
	binDir := t.TempDir()
	t.Setenv("PATH", binDir)
	if _, _, err := wrapOpenNetwork("bwrap", nil); err == nil {
		t.Fatal("missing network isolation helper accepted")
	}
	if err := os.WriteFile(filepath.Join(binDir, "rootlesskit"), []byte("#!/bin/sh\n"), 0700); err != nil {
		t.Fatal(err)
	}
	_, argv, err := wrapOpenNetwork("bwrap", []string{"--", "delegate"})
	if err != nil || !slices.Equal(argv, []string{"--net=slirp4netns", "--disable-host-loopback", "--copy-up=/etc", "--", "bwrap", "--", "delegate"}) {
		t.Fatalf("unexpected isolated network command: %v %v", argv, err)
	}
}

func TestLinuxBwrapOpenZoneMasksEntireHostHomeEvenWhenWorkdirIsUnderHome(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	nestedWork := filepath.Join(fakeHome, "IdeaProjects", "nerv", "cells", "open-1")
	siblingSecret := filepath.Join(fakeHome, "IdeaProjects", "secret-repo")
	if err := os.MkdirAll(nestedWork, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(siblingSecret, 0o700); err != nil {
		t.Fatal(err)
	}
	runHome := t.TempDir()
	runTmp := t.TempDir()

	_, wrapped, err := buildLinuxBwrapCommand(
		"/usr/bin/bwrap",
		"/usr/bin/sh",
		[]string{"-c", "true"},
		evalOrAbs(nestedWork), evalOrAbs(runHome), evalOrAbs(runTmp),
		nil, nil,
		SandboxSpec{
			Workdir:     nestedWork,
			SandboxHome: runHome,
			SandboxTmp:  runTmp,
			Zone:        zone.Open,
		},
	)
	if err != nil {
		t.Fatalf("buildLinuxBwrapCommand: %v", err)
	}
	realFakeHome := evalOrAbs(fakeHome)
	homeTmpfsIdx := -1
	workBindIdx := -1
	for i := 0; i+1 < len(wrapped); i++ {
		if wrapped[i] == "--tmpfs" && wrapped[i+1] == realFakeHome {
			homeTmpfsIdx = i
		}
		if wrapped[i] == "--bind" && wrapped[i+1] == evalOrAbs(nestedWork) {
			workBindIdx = i
		}
	}
	if homeTmpfsIdx < 0 || workBindIdx <= homeTmpfsIdx {
		t.Fatalf("expected entire host HOME %s to be masked with --tmpfs BEFORE re-binding nested Workdir (preventing sibling ~/IdeaProjects leak), got %v", realFakeHome, wrapped)
	}
}
