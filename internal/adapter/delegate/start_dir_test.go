package delegate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestSeatStartDirRunsHarnessInsideWorkspace(t *testing.T) {
	t.Parallel()
	repo := t.TempDir()
	sub := filepath.Join(repo, "services", "payment")
	if err := os.MkdirAll(sub, 0700); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), "probe")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\npwd -P\n"), 0700); err != nil {
		t.Fatal(err)
	}
	d := NewCLIDelegate(Config{Harness: "codex", BinaryOverride: bin, DisableOSSandbox: true})
	req := port.ConsultRequest{Workdir: repo, StartDir: "services/payment", Zone: zone.Secure, Prompt: "cwd"}
	out, err := d.Consult(t.Context(), req)
	want, _ := filepath.EvalSymlinks(sub)
	if err != nil || strings.TrimSpace(out.Text) != want {
		t.Fatalf("cwd=%q want %q err=%v", out.Text, want, err)
	}
	out, err = d.Execute(t.Context(), port.ExecuteRequest{CellPath: repo, StartDir: req.StartDir, Zone: zone.Secure, DirectPrompt: "cwd"})
	if err != nil || strings.TrimSpace(out.Text) != want {
		t.Fatalf("execute cwd=%q err=%v", out.Text, err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(repo, "outside")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "file"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	// Replace the previously validated directory before the next launch.
	if err := os.Remove(sub); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), sub); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"../elsewhere", "/", "outside", "missing", "file", "services/payment"} {
		if _, err := d.Execute(t.Context(), port.ExecuteRequest{CellPath: repo, StartDir: bad, Zone: zone.Secure, DirectPrompt: "cwd"}); err == nil {
			t.Errorf("execute accepted %q", bad)
		}
		req.StartDir = bad
		if _, err := d.Consult(t.Context(), req); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}
