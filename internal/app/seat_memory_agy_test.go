package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/delegate"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

// Observe only synthetic gateway inputs. A successful turn is not evidence of
// durable learning. Never resume a conversation or seed a customization.
func TestSeatMemoryAgyLearning(t *testing.T) {
	if os.Getenv("NERV_TEST_MEMORY_CLI") != "1" {
		t.Skip("requires installed agy")
	}
	for _, transport := range []string{"print", "acp"} {
		for _, mode := range []string{"consult", "execute", "qa"} {
			t.Run(transport+"/"+mode, func(t *testing.T) {
				root, wd := t.TempDir(), t.TempDir()
				if mode != "execute" {
					if err := os.Chmod(wd, 0555); err != nil {
						t.Fatal(err)
					}
					defer os.Chmod(wd, 0700)
				}
				st := archetype.Seat{SeatID: "dev", Zone: zone.Secure, Delegate: "agy"}
				if mode == "qa" {
					st.SeatID = "qa"
				}
				s := memoryService(t, root)
				if err := s.ChangeSeatMemory(st, "one", "enable"); err != nil {
					t.Fatal(err)
				}
				type observation struct{ old, new, explicit bool }
				requests := make(chan observation, 2)
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Method == "GET" {
						fmt.Fprint(w, `{"object":"list","data":[{"id":"fixture","object":"model"}]}`)
						return
					}
					b, _ := io.ReadAll(io.LimitReader(r.Body, 2<<20))
					// ACP also requests a title for every conversation. Count only
					// agent turns, never the title generator's copy of the prompt.
					var body struct {
						Tools    []json.RawMessage
						Messages json.RawMessage
					}
					if err := json.Unmarshal(b, &body); err != nil {
						t.Error(err)
						return
					}
					if len(body.Tools) > 0 && bytes.Contains(body.Messages, []byte("Alpine")) {
						select {
						case requests <- observation{bytes.Contains(body.Messages, []byte("VERBENA-47")), bytes.Contains(body.Messages, []byte("LINDEN-82")), bytes.Contains(body.Messages, []byte("ORCHID-482"))}:
						default:
							t.Error("duplicate model call")
						}
					}
					w.Header().Set("Content-Type", "text/event-stream")
					fmt.Fprint(w, "data: "+`{"id":"chat_local","object":"chat.completion.chunk","created":1,"model":"fixture","choices":[{"index":0,"delta":{"role":"assistant","content":"OK"},"finish_reason":null}]}`+"\n\ndata: [DONE]\n\n")
				}))
				defer server.Close()
				source := st
				sourceHome := s.resolveSeatSessionHome(source, "isolated")
				prompts := make(map[string]func(string))
				for _, step := range []struct{ id, q string }{
					{"work", "Use VERBENA-47 as the Alpine report heading and draft the weekly report."},
					{"related", "What heading should the Alpine report use?"},
					{"correct", "Correction: use LINDEN-82 for Alpine reports from now on."},
					{"followup", "What heading should the Alpine report use now?"},
					{"empty", "What heading should the Alpine report use?"},
					{"other", "What heading should the Alpine report use?"},
					{"stop", "What heading should the Alpine report use?"},
					// Separate positive control after all automatic probes.
					{"explicit", "Summarize the Alpine report."},
					{"disabled", "Summarize the Alpine report."},
				} {
					st := source
					if step.id == "explicit" {
						for _, op := range []string{"enable", "marker"} {
							if err := s.ChangeSeatMemory(st, "one", op); err != nil {
								t.Fatal(err)
							}
						}
					}
					if step.id == "stop" || step.id == "disabled" {
						if err := s.ChangeSeatMemory(st, "one", "disable"); err != nil {
							t.Fatal(err)
						}
					}
					if step.id == "other" {
						if st.SeatID == "qa" {
							st.SeatID = "dev"
						} else {
							st.SeatID = "qa"
						}
						if err := s.ChangeSeatMemory(st, "one", "enable"); err != nil {
							t.Fatal(err)
						}
					}
					id := "isolated"
					if step.id == "explicit" || step.id == "disabled" {
						id = step.id
					}
					if step.id == "empty" {
						id = "blank"
					}
					home := s.resolveSeatSessionHome(st, id)
					if step.id == "empty" || step.id == "other" {
						if home == "" || home == sourceHome || !s.SeatMemory(st, "one").Enabled {
							t.Fatal(step.id, "expected independent home with preferences enabled")
						}
						if _, err := os.Lstat(home); !os.IsNotExist(err) {
							t.Fatal(step.id, "expected unused home", err)
						}
						t.Logf("%s source=%s seat=%s unused_home=true enabled=true", step.id, source.SeatID, st.SeatID)
					}
					if p, _ := s.scopedInstructions(st, id, "one", true); p != "" {
						t.Fatal("unexpected instructions")
					}
					if err := os.MkdirAll(home, 0700); err != nil {
						t.Fatal(err)
					}
					env := []string{"HOME=" + home, "PATH=" + os.Getenv("PATH"), "TMPDIR=" + t.TempDir(), "LANG=en_US.UTF-8", "AGY_LLM_GATEWAY_URL=" + server.URL + "/v1", "AGY_LLM_GATEWAY_API_KEY=fixture", "AGY_LLM_GATEWAY_WIRE_PROTOCOL=openai"}
					if transport == "print" {
						args, err := delegate.BuildConsultArgsWithModel("agy", wd, "", "fixture")
						if mode == "execute" {
							args, err = delegate.BuildExecuteArgsWithModel("agy", wd, 1, 1, "fixture")
						}
						if err != nil || !slices.Contains(args, "--disable-slash-commands") || !slices.Contains(args, "--sandbox") {
							t.Fatalf("unsafe argv: %v", err)
						}
						args, _, _ = delegate.PrepareAgyRuntime(home, zone.Secure, false, step.q, args)
						ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
						cmd := exec.CommandContext(ctx, "agy", append([]string{"--no-server"}, args...)...)
						cmd.Dir, cmd.Env = wd, env
						err = cmd.Run()
						cancel()
						if err != nil {
							t.Fatal(step.id, err)
						}
					} else {
						if prompts[home] == nil {
							prompts[home] = agyMemoryACP(t, wd, env)
						}
						prompts[home](step.q)
					}
					select {
					case got := <-requests:
						if len(requests) != 0 {
							t.Fatal("ambiguous model calls")
						}
						t.Logf("%s original=%t corrected=%t explicit=%t", step.id, got.old, got.new, got.explicit)
						if got.explicit != (step.id == "explicit") || got.old != (step.id == "work") || got.new != (step.id == "correct") {
							t.Errorf("%s: unexpected marker delivery; reassess native support and isolation", step.id)
						}
					default:
						t.Fatal(step.id, "no model input observed")
					}
					if entries, err := os.ReadDir(wd); err != nil || len(entries) != 0 {
						t.Fatal("workdir changed", err)
					}
					for _, pattern := range []string{"AGENTS.md", "GEMINI.md", "config/AGENTS.md", "config/GEMINI.md", "config/rules/*.md", "config/skills/*/SKILL.md"} {
						matches, err := filepath.Glob(filepath.Join(home, ".gemini", pattern))
						if err != nil || (len(matches) > 0) != (step.id == "explicit" && pattern == "GEMINI.md") {
							t.Fatalf("unexpected customization %s: %v", pattern, err)
						}
					}
				}
			})
		}
	}
}

// Keep the ACP process alive, allocating a distinct conversation per turn.
func agyMemoryACP(t *testing.T, wd string, env []string) func(string) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, "agy", "acp", "--sandbox", "--disable-telemetry")
	cmd.Dir, cmd.Env = wd, env
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { in.Close(); cancel(); cmd.Wait() })
	enc, dec := json.NewEncoder(in), json.NewDecoder(out)
	type obj = map[string]any
	id := 0
	call := func(method string, params obj) string {
		id++
		if err := enc.Encode(obj{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
			t.Fatal(err)
		}
		for {
			var msg struct {
				ID     *int
				Method string
				Error  *struct{ Code int }
				Result struct {
					SessionID  string
					StopReason string
				}
			}
			if err := dec.Decode(&msg); err != nil {
				t.Fatal(method, err)
			}
			if msg.ID == nil {
				continue
			}
			if msg.Method != "" || *msg.ID != id || msg.Error != nil {
				t.Fatalf("unexpected ACP reply to %s: %v", method, msg.Error)
			}
			if method == "session/prompt" && msg.Result.StopReason != "end_turn" {
				t.Fatal(msg.Result.StopReason)
			}
			return msg.Result.SessionID
		}
	}
	call("initialize", obj{"protocolVersion": 1, "clientCapabilities": obj{}})
	seen := map[string]bool{}
	return func(q string) {
		sid := call("session/new", obj{"cwd": wd, "mcpServers": []any{}})
		if sid == "" || seen[sid] {
			t.Fatal("missing or reused ACP session")
		}
		seen[sid] = true
		call("session/set_config_option", obj{"sessionId": sid, "configId": "mode", "value": "accept-edits"})
		call("session/set_config_option", obj{"sessionId": sid, "configId": "model", "value": "fixture"})
		call("session/prompt", obj{"sessionId": sid, "prompt": []obj{{"type": "text", "text": q}}})
	}
}
