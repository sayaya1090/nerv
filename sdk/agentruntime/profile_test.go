package agentruntime

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"os"
	"slices"
	"testing"
)

func TestRuntimePackage(t *testing.T) {
	for _, runtime := range []string{"magi", "codex", "opencode"} {
		t.Run(runtime, func(t *testing.T) {
			raw, err := os.ReadFile("bundled/" + runtime + "/runtime.json")
			if err != nil {
				t.Fatal(err)
			}
			pub, priv, err := ed25519.GenerateKey(nil)
			if err != nil {
				t.Fatal(err)
			}
			pin := Pin{runtime, "ext-" + runtime, "1.0.0", pub, sha256.Sum256(raw)}
			sig := ed25519.Sign(priv, raw)
			p, err := pin.Verify(raw, sig)
			if err != nil {
				t.Fatal(err)
			}
			sig[0] ^= 1
			if _, err = pin.Verify(raw, sig); err == nil {
				t.Fatal("bad signature")
			}
			for _, pair := range [][2]string{{`"read": [`, `"read": ["--dangerously-skip-permissions",`}, {"AgentRuntime@1", "AgentRuntime@2"}, {"interrupt", "probe"}, {"resume", "tools"}, {`"interface":`, `"interface":"x","interface":`}, {`"read":`, `"env":{},"read":`}} {
				bad := bytes.Replace(raw, []byte(pair[0]), []byte(pair[1]), 1)
				pin.Digest = sha256.Sum256(bad)
				if _, err = pin.Verify(bad, ed25519.Sign(priv, bad)); err == nil {
					t.Fatal(pair)
				}
			}
			args := p.Args(false, "/repo/path", "", "model", 0)
			if !slices.Contains(args, "model") {
				t.Fatal(args)
			}
			a, ok := p.Resume(args, "ses_abc123")
			if !ok || !slices.Contains(a, "ses_abc123") {
				t.Fatal(a)
			}
			fixture := map[string]string{"magi": "[magi] session: s_deadbeef1234\nanswer", "codex": `{"type":"thread.started","thread_id":"s_deadbeef1234"}`, "opencode": "{\"sessionID\":\"old\"}\n" + `{"sessionID":"s_deadbeef1234"}`}
			if got := p.SessionID(fixture[runtime]); got != "s_deadbeef1234" {
				t.Fatal(got)
			}
			switch runtime {
			case "opencode":
				if slices.Contains(a, "--archived") || a[1] != "--session" || slices.Contains(args, "--auto") {
					t.Fatal(a)
				}
			case "codex":
				if slices.Contains(a, "--ephemeral") || !slices.Contains(a, "read-only") || !slices.Equal(a[len(a)-3:], []string{"resume", "ses_abc123", "-"}) {
					t.Fatal(a)
				}
			case "magi":
				if a[0] != "-session" || !slices.Contains(a, "deny") || !slices.Contains(p.Args(true, "", "", "", 2), "2m") {
					t.Fatal(a)
				}
			}
		})
	}
}
func TestRuntimeStream(t *testing.T) {
	p := Bundled("codex")
	req := `{"interface":"AgentRuntime@1","operation":"consult","run_id":"r1"}`
	r, err := p.Request([]byte(req))
	if err != nil {
		t.Fatal(err)
	}
	for _, extra := range []string{`"disable_sandbox":true`, `"operation":"execute"`, `"tools":[]`, `"MODEL":"x"`, `"prompt":null`} {
		if _, err := p.Request([]byte(req[:len(req)-1] + "," + extra + "}")); err == nil {
			t.Fatal(extra)
		}
	}
	first := `{"run_id":"r1","seq":1,"type":"output","text":"ok"}`
	last := `{"run_id":"r1","seq":2,"type":"completed","usage":{"input_tokens":1,"output_tokens":2}}`
	for _, bad := range []string{last, `{"run_id":"x","seq":1,"type":"completed"}`, `{"run_id":"r1","seq":1,"type":"tool"}`} {
		if _, err := r.Stream().Accept([]byte(bad)); err == nil {
			t.Fatal(bad)
		}
	}
	s := r.Stream()
	if _, err = s.Accept([]byte(first)); err != nil || s.Finish() == nil {
		t.Fatal("output")
	}
	if _, err = s.Accept([]byte(last)); err != nil || s.Finish() != nil {
		t.Fatal("completion")
	}
	if _, err = s.Accept([]byte(last)); err == nil {
		t.Fatal("late event")
	}
}
