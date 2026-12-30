package main

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/sdk/pluginmanifest"
)

func TestStandalone(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "external project")
	if err := run([]string{"init", dir, "ext-demo"}); err != nil {
		t.Fatal(err)
	}
	if err := initProject(dir, "ext-demo"); err == nil {
		t.Fatal("overwrite")
	}
	for _, op := range []string{"validate", "test", "pack"} {
		if err := run([]string{op, dir}); err != nil {
			t.Fatalf("%s: %v", op, err)
		}
	}
	dist := filepath.Join(dir, "dist")
	if err := run([]string{"inspect", dist}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dist, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	artifact, err := os.ReadFile(filepath.Join(dist, "artifact.bin"))
	if err != nil {
		t.Fatal(err)
	}
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	pin := pluginmanifest.Pin{Source: "local", ID: "ext-demo", KeyID: "development", PublicKey: pub}
	if _, err = pluginmanifest.Verify(raw, ed25519.Sign(priv, raw), bytes.NewReader(artifact), pin, "1.0.0"); err != nil {
		t.Fatal(err)
	}
	artifact[0] ^= 1
	if err = os.WriteFile(filepath.Join(dist, "artifact.bin"), artifact, 0644); err != nil {
		t.Fatal(err)
	}
	if err = run([]string{"inspect", dist}); !errors.Is(err, pluginmanifest.ErrIntegrity) {
		t.Fatal(err)
	}
}

func TestInvalidProject(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "project")
	if err := initProject(dir, "../bad"); err == nil {
		t.Fatal("invalid id")
	}
	if err := initProject(dir, "ext-demo"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "manifest.json")
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		from, to string
		want     error
	}{
		{`"sdk_version": "1.0.0"`, `"sdk_version": "1.1.0"`, pluginmanifest.ErrVersion},
		{"workspace.read", "secret.read", pluginmanifest.ErrInvalid},
	} {
		if err := os.WriteFile(path, bytes.Replace(original, []byte(tc.from), []byte(tc.to), 1), 0644); err != nil {
			t.Fatal(err)
		}
		if err := run([]string{"pack", dir}); !errors.Is(err, tc.want) {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(path, original, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ui.js"), []byte("const messages = {};"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"validate", dir}); err == nil || !strings.Contains(err.Error(), "missing_ui_entrypoint") {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "ui.js")); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"pack", dir}); err == nil || !strings.Contains(err.Error(), "missing_input ui.js") {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "dist")); !os.IsNotExist(err) {
		t.Fatal("partial publication")
	}
}
