package delegate

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
	"github.com/sayaya1090/nerv/sdk/agentruntime"
)

func TestRuntimeSlot(t *testing.T) {
	root := t.TempDir()
	binary := filepath.Join(root, "fixture")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\necho fixture-v1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	slots := map[string]*RuntimeSlot{}
	for _, runtime := range []string{"codex", "magi", "opencode"} {
		t.Run(runtime, func(t *testing.T) {
			cfg := Config{Harness: runtime, StateRoot: root, BinaryOverride: binary}
			s := NewRuntimeSlot(cfg)
			slots[runtime] = s
			check := func(slot *RuntimeSlot, want bool) {
				t.Helper()
				st, ok := NewConsultOnlyDelegate(slot).(port.RuntimeReporter).RuntimePlugin()
				if !ok || st.Available != want {
					t.Fatal(st)
				}
				out, e := slot.Probe(t.Context())
				if want && (e != nil || out.Version != "fixture-v1") || !want && !errors.Is(e, ErrRuntimeUnavailable) {
					t.Fatal(out, e)
				}
			}
			check(s, false)
			data, err := os.ReadFile("../../../sdk/agentruntime/bundled/" + runtime + "/runtime.json")
			if err != nil {
				t.Fatal(err)
			}
			pub, priv, err := ed25519.GenerateKey(nil)
			if err != nil {
				t.Fatal(err)
			}
			install := func(version string) {
				t.Helper()
				b := bytes.Replace(data, []byte("1.0.0"), []byte(version), 1)
				pin := agentruntime.Pin{Runtime: runtime, ID: "ext-" + runtime, Version: version, Publisher: pub, Digest: sha256.Sum256(b)}
				if err := s.Install(pin, b, ed25519.Sign(priv, b)); err != nil {
					t.Fatal(err)
				}
			}
			install("1.0.0")
			check(s, true)
			if s.Install(agentruntime.Pin{}, data, nil) == nil {
				t.Fatal("unapproved")
			}
			check(s, true)
			if _, e := s.Consult(t.Context(), port.ConsultRequest{DisableSandbox: true}); !errors.Is(e, ErrRuntimeUnavailable) {
				t.Fatal(e)
			}
			if _, e := s.Execute(t.Context(), port.ExecuteRequest{Zone: zone.Open}); !errors.Is(e, ErrMissingOpenProjection) {
				t.Fatal(e)
			}
			started := make(chan struct{})
			done := make(chan error, 1)
			id := "run-" + runtime
			run := func(id string, f func(context.Context, *CLIDelegate) (port.RunOutput, error)) error {
				out, e := s.run(t.Context(), id, zone.Secure, runtime, "session", f)
				if out.Text != "" {
					return errors.New("late output")
				}
				return e
			}
			go func() {
				done <- run(id, func(ctx context.Context, d *CLIDelegate) (port.RunOutput, error) {
					close(started)
					<-ctx.Done()
					return port.RunOutput{Text: "late"}, nil
				})
			}()
			<-started
			never := func(context.Context, *CLIDelegate) (port.RunOutput, error) {
				t.Fatal("duplicate run or rebound session")
				return port.RunOutput{}, nil
			}
			if run(id, never) == nil || run(id+"2", never) == nil {
				t.Fatal("concurrent")
			}
			install("1.1.0")
			if !errors.Is(<-done, ErrRuntimeUnavailable) {
				t.Fatal("stale result")
			}
			if run(id+"2", never) == nil {
				t.Fatal("rebound session")
			}
			install("1.0.0")
			if run(id, never) == nil {
				t.Fatal("replay")
			}
			if err := run(id+"2", func(context.Context, *CLIDelegate) (port.RunOutput, error) { return port.RunOutput{}, nil }); err != nil {
				t.Fatal(err)
			}
			s.Remove()
			check(s, false)
			s = NewRuntimeSlot(cfg)
			check(s, false)
			install("1.0.0")
			if run(id, never) == nil {
				t.Fatal("restart replay")
			}
			slots[runtime] = s
			for _, other := range slots {
				check(other, true)
			}
		})
	}
	for _, s := range slots {
		s.Remove()
	}
}
