package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/web"
	"github.com/sayaya1090/nerv/internal/adapter/webcred"
)

func TestFailedBindPreservesPublishedCredentials(t *testing.T) {
	state := t.TempDir()
	first, err := web.NewServer(nil, nil, web.Config{})
	if err != nil {
		t.Fatal(err)
	}
	l, err := listenWithCredentials("127.0.0.1:0", state, first)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	link := filepath.Join(state, "web-session.token")
	target, err := os.Readlink(link)
	if err != nil || filepath.Dir(target) != webcred.Directory() {
		t.Fatalf("unexpected credential location %s: %v", target, err)
	}
	defer os.Remove(target)
	info, err := os.Stat(target)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("credential permissions")
	}
	second, err := web.NewServer(nil, nil, web.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if other, err := listenWithCredentials(l.Addr().String(), state, second); err == nil {
		other.Close()
		t.Fatal("second bind succeeded")
	}
	data, err := os.ReadFile(link)
	if err != nil || !bytes.Contains(data, []byte(first.Token())) || bytes.Contains(data, []byte(second.Token())) {
		t.Fatal("active credentials changed")
	}
	if bytes.Contains(data, []byte(first.OpenToken())) {
		t.Fatal("manager web-session.token must not bundle open_token in the same file")
	}
	openLink := filepath.Join(state, "web-open.token")
	openTarget, err := os.Readlink(openLink)
	if err != nil || filepath.Dir(openTarget) != webcred.Directory() {
		t.Fatalf("unexpected open credential location %s: %v", openTarget, err)
	}
	defer os.Remove(openTarget)
	openData, err := os.ReadFile(openLink)
	if err != nil || !bytes.Contains(openData, []byte(first.OpenToken())) || bytes.Contains(openData, []byte(first.Token())) {
		t.Fatal("open viewer token file missing open_token or leaked manager secure_token")
	}
}

func TestListenUnixSocketSafelyPreservesFilesAndActiveSockets(t *testing.T) {
	// 1. Regular file MUST NOT be deleted or overwritten!
	dir := t.TempDir()
	regFile := filepath.Join(dir, "important.toml")
	if err := os.WriteFile(regFile, []byte("keep=true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if ln, err := listenUnixSocketSafely(regFile); err == nil {
		ln.Close()
		t.Fatal("expected listenUnixSocketSafely to reject regular file path")
	}
	gotBytes, err := os.ReadFile(regFile)
	if err != nil || string(gotBytes) != "keep=true\n" {
		t.Fatalf("regular file was deleted or modified: err=%v content=%q", err, string(gotBytes))
	}

	// 2. Active Unix socket listener MUST NOT be unlinked or hijacked!
	// Use os.TempDir() (writable under Darwin Seatbelt and Linux) while keeping
	// the socket path short enough for Darwin's 104-byte sockaddr_un.sun_path limit.
	sockDir, err := os.MkdirTemp("", "nvu")
	if err != nil {
		t.Fatal(err)
	}
	sockPath := filepath.Join(sockDir, "w.sock")
	if len(sockPath) >= 104 {
		_ = os.RemoveAll(sockDir)
		sockDir, err = os.MkdirTemp("/tmp", "nvu")
		if err != nil {
			t.Fatalf("socket path exceeded 104-byte limit and /tmp fallback failed: %v", err)
		}
		sockPath = filepath.Join(sockDir, "w.sock")
	}
	defer os.RemoveAll(sockDir)
	activeLn, err := listenUnixSocketSafely(sockPath)
	if err != nil {
		t.Fatalf("first listenUnixSocketSafely failed: %v", err)
	}
	if dupLn, err := listenUnixSocketSafely(sockPath); err == nil {
		dupLn.Close()
		activeLn.Close()
		t.Fatal("expected second listenUnixSocketSafely on active socket to fail without unlinking")
	}
	_ = activeLn.Close()
}

func TestLocalBuildVersionInfo(t *testing.T) {
	origVer, origCommit := buildVersion, buildCommit
	t.Cleanup(func() {
		buildVersion, buildCommit = origVer, origCommit
	})

	buildVersion = "v0.10.69-gauss88"
	buildCommit = "abc1234"
	info := localBuildVersionInfo()
	if info.Version != "v0.10.69-gauss88" || info.CommitSHA != "abc1234" || info.ReleaseChannel != "stable" || info.IsDevBuild {
		t.Fatalf("unexpected release NodeVersionInfo: %+v", info)
	}

	buildVersion = "dev"
	buildCommit = "none"
	devInfo := localBuildVersionInfo()
	if devInfo.Version != "dev" || devInfo.CommitSHA != "" || !devInfo.IsDevBuild {
		t.Fatalf("unexpected dev NodeVersionInfo: %+v", devInfo)
	}
}
