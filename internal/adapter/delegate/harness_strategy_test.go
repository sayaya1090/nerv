package delegate

import (
	"io"
	"slices"
	"strings"
	"testing"
)

func TestHarnessStrategyContracts(t *testing.T) {
	for _, tc := range []struct{ name, family, modelFlag, raw string }{
		{"codex", "openai-gpt", "--model", `{"type":"item.completed","item":{"type":"agent_message","text":"ok"}}
{"type":"turn.completed","usage":{"input_tokens":3,"output_tokens":2}}`},
		{"claude", "anthropic-claude", "--model", `{"type":"result","result":"ok","usage":{"input_tokens":3,"output_tokens":2}}`},
		{"agy", "google-gemini", "--model", `{"status":"SUCCESS","response":"ok","usage":{"total_tokens":5}}`},
		{"magi", "magi-council", "-model", `{"type":"part.appended","sessionId":"s","data":{"role":"assistant","part":{"kind":"text","text":"ok"}}}
{"type":"turn.finished","sessionId":"s","data":{"usage":{"in":3,"out":2}}}`},
		{"opencode", "opencode-multi", "--model", `{"part":{"type":"text","text":"ok","tokens":{"input":3,"output":2}}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := DefaultModelFamily(tc.name); got != tc.family {
				t.Fatalf("family = %q", got)
			}
			consult, err := BuildConsultArgsWithModel(tc.name, "work", "", "model1")
			if err != nil {
				t.Fatal(err)
			}
			execute, err := BuildExecuteArgsWithModel(tc.name, "cell", 0, 0, "model1")
			if err != nil {
				t.Fatal(err)
			}
			for _, args := range [][]string{consult, execute} {
				i := slices.Index(args, tc.modelFlag)
				if i < 0 || i+1 >= len(args) || args[i+1] != "model1" {
					t.Fatalf("model flag missing in %q", args)
				}
			}
			if text, tokens := NormalizeHarnessOutput(tc.name, tc.raw, false); text != "ok" || tokens != 5 {
				t.Fatalf("output = %q, tokens = %d", text, tokens)
			}
		})
	}
}

func TestHarnessStrategyFallback(t *testing.T) {
	if _, ok := harnessStrategies["gemini"]; !ok {
		t.Fatal("missing Gemini compatibility strategy")
	}
	for _, name := range []string{"gemini", "unknown", "CODEX"} {
		if _, err := BuildConsultArgs(name, "work", ""); err == nil {
			t.Errorf("unexpected consult support for %q", name)
		}
		if _, err := BuildExecuteArgs(name, "work", 0, 0); err == nil {
			t.Errorf("unexpected execute support for %q", name)
		}
		if text, n := NormalizeHarnessOutput(name, "  raw  ", false); text != "raw" || n != 0 {
			t.Errorf("%s: %q, %d", name, text, n)
		}
	}
}

func TestHarnessStrategyMixedStreams(t *testing.T) {
	for name := range harnessStrategies {
		var display strings.Builder
		tap := newStreamTapWriter(io.Discard, nil, func(s string) { display.WriteString(s) }).withLiveUsage(name, nil)
		// Unknown Magi data suppresses fallback text. OpenCode parts take
		// precedence over Claude deltas, which precede Codex items.
		_, err := io.WriteString(tap, `{"type":"unknown","data":{},"text":"hidden"}
{"part":{"text":"first"},"delta":{"text":"ignored"}}
{"delta":{"text":"second"},"item":{"text":"ignored"}}
{"item":{"text":"third"}}
plain`)
		if err != nil {
			t.Fatal(err)
		}
		tap.flush()
		if got := display.String(); got != "first\nsecond\nthird\nplain\n" {
			t.Errorf("%s: %q", name, got)
		}
	}
}

func TestHarnessResidentArgs(t *testing.T) {
	for _, tc := range []struct {
		name       string
		sandbox    bool
		args, want []string
	}{
		{"codex", true, []string{"exec"}, []string{"app-server", "--listen", "stdio://"}},
		{"agy", true, []string{"--sandbox"}, []string{"acp", "--sandbox"}},
		{"agy", false, nil, []string{"acp"}},
		{"opencode", true, []string{"run", "--auto"}, []string{"run", "--auto"}},
		{"opencode", false, []string{"run"}, []string{"acp"}},
		{"claude", false, []string{"-p", "--verbose", "--output-format", "json"}, []string{"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose"}},
		{"magi", false, []string{"-p", "-", "-output", "json", "-session", "s", "-profile", "safe"}, []string{"-profile", "safe", "-daemon", "-client-owned", "-no-update-check"}},
	} {
		if got := strategyFor(tc.name).residentArgs(tc.args, tc.sandbox); !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}
