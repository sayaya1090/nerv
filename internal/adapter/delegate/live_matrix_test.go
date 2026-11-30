package delegate_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/delegate"
	"github.com/sayaya1090/nerv/internal/core/pact"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

func TestLiveAllAgentsMatrix(t *testing.T) {
	if os.Getenv("NERV_LIVE_MATRIX") != "1" {
		t.Skip("set NERV_LIVE_MATRIX=1 to run live end-to-end CLI harness matrix")
	}
	origUser, hadUser := os.LookupEnv("USER")
	origLogname, hadLogname := os.LookupEnv("LOGNAME")
	_ = os.Unsetenv("USER")
	_ = os.Unsetenv("LOGNAME")
	t.Cleanup(func() {
		if hadUser {
			_ = os.Setenv("USER", origUser)
		}
		if hadLogname {
			_ = os.Setenv("LOGNAME", origLogname)
		}
	})

	cases := []struct {
		name      string
		harness   string
		model     string
		runVerify bool
	}{
		{name: "claude-native", harness: "claude", model: "haiku", runVerify: true},
		{name: "codex-native", harness: "codex", model: "", runVerify: true},
		{name: "agy-native", harness: "agy", model: "Gemini 4 Neon (Low)", runVerify: true},
		{name: "opencode-magi-claude", harness: "opencode", model: "magi-claude/claude-haiku-5-5"},
		{name: "magi-claudecode", harness: "magi", model: "claudecode/haiku"},
		{name: "magi-codex", harness: "magi", model: "codex"},
		{name: "magi-antigravity", harness: "magi", model: "antigravity/Gemini 4 Neon (Low)"},
		{name: "magi-default-ollama", harness: "magi", model: "default/qwen3-coder:30b"},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			stateRoot := t.TempDir()
			workRepo := t.TempDir()
			runGit := func(dir string, args ...string) {
				cmd := exec.Command("git", args...)
				cmd.Dir = dir
				cmd.Env = append(os.Environ(),
					"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.com",
					"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.com",
				)
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("git %v: %v (%s)", args, err, string(out))
				}
			}
			runGit(workRepo, "init", "-b", "main")
			if err := os.WriteFile(filepath.Join(workRepo, "hello.txt"), []byte("HELLO_NERV_42\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			runGit(workRepo, "add", "hello.txt")
			runGit(workRepo, "commit", "-m", "init")

			del := delegate.NewCLIDelegate(delegate.Config{
				Harness:          tc.harness,
				Zone:             zone.Secure,
				RepoRoot:         workRepo,
				StateRoot:        stateRoot,
				DisableOSSandbox: false,
			})

			ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
			defer cancel()

			cOut, cErr := del.Consult(ctx, port.ConsultRequest{
				RunID:     "consult-" + tc.name,
				SeatID:    "seat-" + tc.name,
				SessionID: "sess-1",
				Workdir:   workRepo,
				Zone:      zone.Secure,
				Model:     tc.model,
				Prompt:    "Reply with the single word PONG and nothing else. Do not modify any files.",
			})
			if cErr != nil {
				t.Errorf("[%s] Consult FAILED: %v\nstdout=%q", tc.name, cErr, cOut.Text)
			} else if strings.TrimSpace(cOut.Text) == "" {
				t.Errorf("[%s] Consult returned EMPTY text", tc.name)
			} else {
				t.Logf("[%s] Consult OK (%dms): %q", tc.name, cOut.DurationMS, truncateStr(cOut.Text, 120))
			}

			cellDir := t.TempDir()
			runGit(cellDir, "init", "-b", "main")
			if err := os.WriteFile(filepath.Join(cellDir, "note.txt"), []byte("before\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			runGit(cellDir, "add", "note.txt")
			runGit(cellDir, "commit", "-m", "init")

			eCtx, eCancel := context.WithTimeout(context.Background(), 120*time.Second)
			defer eCancel()
			eOut, eErr := del.Execute(eCtx, port.ExecuteRequest{
				RunID:        "exec-" + tc.name,
				CellPath:     cellDir,
				Zone:         zone.Secure,
				Model:        tc.model,
				MaxCostUSD:   1.0,
				DirectPrompt: "Write the exact string DONE_OK into note.txt in the current directory and finish immediately.",
				Task: pact.Task{
					TaskID:    "T-1",
					Seat:      "seat-" + tc.name,
					SessionID: "sess-exec-1",
					Budget:    pact.Budget{MaxMinutes: 2},
				},
			})
			if eErr != nil {
				t.Errorf("[%s] Execute FAILED: %v\nstdout=%q", tc.name, eErr, eOut.Text)
			} else {
				gotBytes, _ := os.ReadFile(filepath.Join(cellDir, "note.txt"))
				if strings.HasPrefix(strings.TrimSpace(eOut.Text), `{"type":"system"`) {
					t.Errorf("[%s] Execute text was not normalized from stream-json: %q", tc.name, truncateStr(eOut.Text, 160))
				}
				if strings.TrimSpace(string(gotBytes)) != "DONE_OK" {
					t.Errorf("[%s] Execute did not write DONE_OK into note.txt: got %q (text=%q)", tc.name, string(gotBytes), truncateStr(eOut.Text, 160))
				} else {
					t.Logf("[%s] Execute OK (%dms, %d tok): text=%q note.txt=%q", tc.name, eOut.DurationMS, eOut.TokensUsed, truncateStr(eOut.Text, 120), strings.TrimSpace(string(gotBytes)))
				}
			}

			if tc.runVerify {
				schemaPath := filepath.Join(t.TempDir(), "verdict.schema.json")
				const verdictSchema = `{"type":"object","properties":{"passed":{"type":"boolean"},"summary":{"type":"string"},"citations":{"type":"array","items":{"type":"string"}}},"required":["passed","summary","citations"],"additionalProperties":false}`
				if err := os.WriteFile(schemaPath, []byte(verdictSchema), 0o600); err != nil {
					t.Fatal(err)
				}
				vCtx, vCancel := context.WithTimeout(context.Background(), 60*time.Second)
				defer vCancel()
				vOut, vErr := del.Verify(vCtx, port.VerifyRequest{
					RunID:          "verify-" + tc.name,
					VerifyCellPath: workRepo,
					Zone:           zone.Secure,
					SchemaPath:     schemaPath,
					Model:          tc.model,
					Prompt:         `Return strict JSON matching the schema with passed=true, summary="verified ok", citations=["hello.txt:1"]. Do not modify any files.`,
				})
				if vErr != nil || vOut.Verdict == nil || !vOut.Verdict.Passed {
					t.Errorf("[%s] Verify FAILED: err=%v verdict=%+v text=%q", tc.name, vErr, vOut.Verdict, vOut.Text)
				} else {
					t.Logf("[%s] Verify OK (%dms): passed=%v summary=%q", tc.name, vOut.DurationMS, vOut.Verdict.Passed, vOut.Verdict.Summary)
				}
			}
		})
	}
}

func truncateStr(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
