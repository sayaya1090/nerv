package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/pluginruntime"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/adapter/web"
	"github.com/sayaya1090/nerv/internal/app"
	c "github.com/sayaya1090/nerv/internal/core/capability"
	"github.com/sayaya1090/nerv/sdk/pluginbundle"
	"github.com/sayaya1090/nerv/sdk/pluginmanifest"
)

func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == pluginruntime.WorkerArg {
		os.Exit(pluginruntime.Worker())
	}
	os.Exit(m.Run())
}

func TestExternalCatalog(t *testing.T) {
	dir := t.TempDir()
	reg := new(c.Registry)
	st, err := jsonl.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	svc := app.NewService(st, nil)
	svc.WithCapabilities(reg)
	s, err := web.NewServer(svc, st, web.Config{Capabilities: reg, SessionToken: "manager"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	wasm := []byte("\x00asm\x01\x00\x00\x00\x01\x04\x01\x60\x00\x00\x03\x02\x01\x00\x07\x0a\x01\x06_start\x00\x00\x0a\x04\x01\x02\x00\x0b")
	write := func(name string, b []byte) {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	m := pluginmanifest.Manifest{Contract: 1, SDK: pluginmanifest.SDKVersion, Runtime: "wasm", Kind: "external", ID: "ext-demo", Source: "demo", KeyID: "dev", Version: "1.0.0", DataVersion: 1, Installation: "workspace", Extensions: []string{"api.read"}, Permissions: []string{"workspace.read"}}
	artifact, err := pluginbundle.Build(m, wasm, nil)
	if err != nil {
		t.Fatal(err)
	}
	m.SHA256 = fmt.Sprintf("%x", sha256.Sum256(artifact))
	raw, _ := json.Marshal(m)
	write("manifest.json", raw)
	write("manifest.sig", ed25519.Sign(priv, raw))
	write("artifact.bin", artifact)
	pin := releasePin{ID: m.ID, Source: m.Source, KeyID: m.KeyID, PublicKey: pub, Directory: dir, Version: m.Version, ManifestHash: fmt.Sprintf("%x", sha256.Sum256(raw))}
	loaded := releaseSet{}
	sync := func(pins []releasePin, want int) {
		t.Helper()
		data, _ := json.Marshal(pins)
		write("pins.json", data)
		parsed, err := readPins(filepath.Join(dir, "pins.json"))
		if err != nil {
			t.Fatal(err)
		}
		loaded.sync(t.Context(), s, parsed)
		if len(loaded) != want || len(reg.Catalog(c.Workspace, map[string]bool{"workspace.read": true})) != want {
			t.Fatalf("loaded %d, want %d", len(loaded), want)
		}
	}
	sync([]releasePin{pin}, 1)
	sync([]releasePin{pin}, 1)
	bad := pin
	bad.ManifestHash = strings.Repeat("0", 64)
	sync([]releasePin{bad}, 0)
	sync([]releasePin{pin}, 1)
	sync([]releasePin{}, 0)
}
