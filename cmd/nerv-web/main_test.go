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
}
