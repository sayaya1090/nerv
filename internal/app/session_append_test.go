package app

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSessionSyncPreservesConcurrentHostTurn(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	host, local := filepath.Join(dir, "host"), filepath.Join(dir, "local")
	write := func(p, s string) {
		t.Helper()
		if err := os.WriteFile(p, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(host, "first\n")
	before, err := os.Stat(host)
	if err != nil {
		t.Fatal(err)
	}
	write(local, "first\nseat\n")
	write(host, "first\nterminal\n")
	if appendSessionSuffix(host, local, before) {
		t.Fatal("accepted divergent logs")
	}
	got, err := os.ReadFile(host)
	if err != nil || string(got) != "first\nterminal\n" {
		t.Fatalf("host = %q, %v", got, err)
	}
}
