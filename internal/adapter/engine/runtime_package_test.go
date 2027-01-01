package engine_test

import (
	"crypto/ed25519"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/sayaya1090/nerv/internal/adapter/config"
	"github.com/sayaya1090/nerv/internal/adapter/engine"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestRuntimePackageSelection(t *testing.T) {
	root := t.TempDir()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Delegates: map[string]config.DelegateProfile{}}
	names := []string{"magi", "opencode", "codex"}
	for _, name := range names {
		raw, e := os.ReadFile("../../../sdk/agentruntime/bundled/" + name + "/runtime.json")
		if e != nil {
			t.Fatal(e)
		}
		hash := sha256.Sum256(raw)
		dir := filepath.Join(root, "runtime-packages", fmt.Sprintf("%x", hash))
		if e = os.MkdirAll(dir, 0700); e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(filepath.Join(dir, "runtime.json"), raw, 0600); e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(filepath.Join(dir, "runtime.sig"), ed25519.Sign(priv, raw), 0600); e != nil {
			t.Fatal(e)
		}
		cfg.Delegates[name] = config.DelegateProfile{Binary: "/bin/sh", Protocol: "agentruntime@1", RuntimePin: fmt.Sprintf("ext-%s:1.0.0:%x:%x", name, pub, hash)}
	}
	cfg, err = config.ValidateRoundTrip(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, mask := range []int{0, 1, 2, 4, 7, 6, 0} {
		selected := &config.Config{Delegates: map[string]config.DelegateProfile{}}
		for i, name := range names {
			dp := cfg.Delegates[name]
			if mask&(1<<i) == 0 {
				dp.RuntimePin = ""
			}
			selected.Delegates[name] = dp
		}
		ds := engine.BuildDelegates(engine.Options{StateDir: root}, selected, "", nil)
		for i, name := range names {
			st, ok := ds[name].(port.RuntimeReporter).RuntimePlugin()
			if !ok || st.Available != (mask&(1<<i) != 0) {
				t.Fatalf("mask %d %s %+v", mask, name, st)
			}
		}
		t.Logf("installed mask=%d", mask)
	}
}
