package delegate

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// Real native clients, a local model fixture, and the normal OS sandbox.
// Set NERV_TEST_RESIDENT_CLI=1 and NERV_TEST_OMC to the absolute oh-my-codemate package path for memory checks.
func TestResidentLocalProvider(t *testing.T) {
	t.Parallel()
	if os.Getenv("NERV_TEST_RESIDENT_CLI") != "1" {
		t.Skip("requires installed native clients and OS sandbox")
	}
	for _, name := range []string{"codex", "codex-open", "opencode", "agy", "claude", "magi"} {
		t.Run(name, func(t *testing.T) {
			h := strings.TrimSuffix(name, "-open")
			var observed, codexResponseRequested, fixtureModel atomic.Bool
			var block, recalled, personal, project, leaked, caseRecall atomic.Bool
			entered := make(chan struct{}, 1)
			release := make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/models") {
					w.Header().Set("Content-Type", "application/json")
					fmt.Fprint(w, `{"object":"list","data":[{"id":"fixture","object":"model"}]}`)
					return
				}
				if !(strings.HasSuffix(r.URL.Path, "/messages") || strings.HasSuffix(r.URL.Path, "/responses") || strings.HasSuffix(r.URL.Path, "/chat/completions")) {
					http.NotFound(w, r)
					return
				}
				body, _ := io.ReadAll(r.Body)
				if bytes.Contains(body, []byte(recallMarker)) && bytes.Contains(body, []byte("followup-8368")) {
					recalled.Store(true)
				}
				if bytes.Contains(body, []byte("followup-8368")) {
					if bytes.Contains(body, []byte(personalMark)) {
						personal.Store(true)
					}
					if bytes.Contains(body, []byte(projectMark)) {
						project.Store(true)
					}
				}
				if bytes.Contains(body, []byte("other-scope-384")) {
					observed.Store(true)
				}
				if bytes.Contains(body, []byte("other-scope-384")) && (bytes.Contains(body, []byte(recallMarker)) || bytes.Contains(body, []byte(personalMark))) {
					leaked.Store(true)
				}
				if bytes.Contains(body, []byte("case-next-834")) && bytes.Contains(body, []byte(recallMarker)) {
					caseRecall.Store(true)
				}
				if block.Load() {
					select {
					case entered <- struct{}{}:
					default:
					}
					select {
					case <-r.Context().Done():
					case <-release:
					}
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				if strings.HasSuffix(r.URL.Path, "/messages") {
					for _, event := range []struct{ kind, data string }{
						{"message_start", `{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"fixture","content":[],"stop_reason":null,"usage":{"input_tokens":5,"output_tokens":0}}}`},
						{"content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`},
						{"content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"PONG"}}`},
						{"content_block_stop", `{"type":"content_block_stop","index":0}`}, {"message_delta", `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":1}}`}, {"message_stop", `{"type":"message_stop"}`},
					} {
						fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event.kind, event.data)
					}
				} else if strings.HasSuffix(r.URL.Path, "/responses") {
					codexResponseRequested.Store(true)
					var request struct{ Model string }
					if json.Unmarshal(body, &request) == nil && request.Model == "fixture" {
						fixtureModel.Store(true)
					}
					for _, ev := range []string{
						`{"type":"response.created","response":{"id":"resp_local","object":"response","status":"in_progress","output":[]}}`,
						`{"type":"response.output_item.done","output_index":0,"item":{"type":"message","id":"msg_1","role":"assistant","status":"completed","content":[{"type":"output_text","text":"PONG","annotations":[]}]}}`,
						`{"type":"response.completed","response":{"id":"resp_local","object":"response","status":"completed","output":[],"usage":{"input_tokens":10,"output_tokens":1,"total_tokens":11}}}`,
					} {
						fmt.Fprintf(w, "data: %s\n\n", ev)
					}
				} else {
					fmt.Fprint(w, "data: {\"id\":\"chat_local\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"fixture\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"PONG\"},\"finish_reason\":null}]}\n\ndata: {\"id\":\"chat_local\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"fixture\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
				}
			}))
			defer srv.Close()
			defer close(release)
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			var starts atomic.Int32
			wd := t.TempDir()
			if name == "codex-open" {
				if runtime.GOOS != "darwin" {
					t.Skip("requires macOS Seatbelt")
				}
				for _, layout := range []string{"temporary", "host-home"} {
					t.Run(layout, func(t *testing.T) {
						root := t.TempDir()
						if layout == "host-home" {
							host, err := os.UserHomeDir()
							if err != nil {
								t.Fatal(err)
							}
							base, err := os.MkdirTemp(host, "nerv-probe-")
							if err != nil {
								t.Fatal(err)
							}
							defer os.RemoveAll(base)
							root = filepath.Join(base, "node", "state")
						}
						observed.Store(false)
						recalled.Store(false)
						leaked.Store(false)
						var firstBinding string
						prompts := []string{recallMarker, "followup-8368", "other-scope-384"}
						for n, session := range []string{"first", "first", "other"} {
							codexResponseRequested.Store(false)
							fixtureModel.Store(false)
							d := NewCLIDelegate(Config{Harness: h, Zone: zone.Open, StateRoot: root, WorkerContext: ctx})
							ep := zone.EndpointProfile{Name: "fixture", Zone: zone.Open, BaseURL: srv.URL + "/v1", FallbackModel: "fixture"}
							out, err := d.Consult(ctx, port.ConsultRequest{RunID: fmt.Sprintf("open-%d", n), SeatID: "seat", SessionID: session, Workdir: wd, Zone: zone.Open, Endpoint: &ep, Model: "fixture", Prompt: prompts[n] + " Reply PONG"})
							d.CloseWorkers()
							phase := []string{"first", "restart", "other"}[n]
							if err != nil || !codexResponseRequested.Load() || !fixtureModel.Load() || !strings.Contains(out.Text, "PONG") {
								t.Fatalf("%s: responses=%t model=%t PONG=%t cause=%s", phase, codexResponseRequested.Load(), fixtureModel.Load(), strings.Contains(out.Text, "PONG"), openProbeCause(err))
							}
							home := d.resolvePersistentSessionHome(zone.Open, "seat", session)
							if home == "" {
								t.Fatal("persistent session home missing")
							}
							files, err := filepath.Glob(filepath.Join(home, ".codex", "state_*.sqlite"))
							if err != nil || len(files) != 1 {
								t.Fatalf("%s: expected a single fresh state DB, got %d", phase, len(files))
							}
							db, err := os.Open(files[0])
							if err != nil {
								t.Fatalf("%s: state DB unavailable", phase)
							}
							var header [16]byte
							_, err = io.ReadFull(db, header[:])
							db.Close()
							if err != nil || string(header[:]) != "SQLite format 3\x00" {
								t.Fatalf("%s: invalid state DB", phase)
							}
							binding := readPersistedNativeSessionID(home, h)
							if binding == "" || n == 1 && binding != firstBinding || n == 2 && binding == firstBinding {
								t.Fatalf("%s: wrong native session binding", phase)
							}
							if n == 0 {
								firstBinding = binding
							}
							t.Logf("%s: SQLite header valid, native binding verified, model=fixture PONG", phase)
						}
						if !observed.Load() || leaked.Load() || !recalled.Load() {
							t.Fatalf("restart recall=%v other session observed=%v leak=%v", recalled.Load(), observed.Load(), leaked.Load())
						}
					})
				}
				return
			}
			d := NewCLIDelegate(Config{Harness: h, Zone: zone.Secure, RepoRoot: wd, StateRoot: t.TempDir(), WorkerContext: ctx, WorkerChanged: func(_ zone.Zone, _, _ string, on bool) {
				if on {
					starts.Add(1)
				}
			}})
			defer d.CloseWorkers()
			ep := zone.EndpointProfile{Name: "fixture", Zone: zone.Secure, BaseURL: srv.URL + "/v1", FallbackModel: "fixture", ApprovedForSecure: true}
			req := port.ConsultRequest{RunID: "test", SeatID: "seat", SessionID: workspace.SeatSessionID("demo", "seat"), Workdir: wd, Zone: zone.Secure, Endpoint: &ep, Model: "fixture", Prompt: "followup-8368 deployment rules Reply PONG"}
			ask := func() {
				t.Helper()
				out, err := d.Consult(ctx, req)
				if err != nil || !strings.Contains(out.Text, "PONG") {
					t.Fatalf("turn returned %q, %v", out.Text, err)
				}
			}
			home := d.resolvePersistentSessionHome(zone.Secure, req.SeatID, req.SessionID)
			plugin := os.Getenv("NERV_TEST_OMC")
			setupPlugin := func(home string) {
				if h != "opencode" || plugin == "" {
					return
				}
				b, _ := json.Marshal(map[string]any{"plugins": []any{map[string]string{"package": plugin}}})
				seedMemory(t, filepath.Join(home, ".config/opencode/opencode.json"), string(b))
				seedMemory(t, filepath.Join(home, ".omc/omc.jsonc"), `{"[opencode]":{"memory":{"reflection":{"enabled":false},"dream":{"enabled":false},"facts":{"enabled":false},"project":{"auto_pull":false,"auto_push":false}}}}`)
			}
			setupPlugin(home)
			if h == "opencode" && plugin != "" {
				// OMC pins the persona on the first turn. Match its directory-based identity.
				dir, err := filepath.EvalSymlinks(wd)
				if err != nil {
					t.Fatal(err)
				}
				id := fmt.Sprintf("%s-%.4x", filepath.Base(dir), sha256.Sum256([]byte(dir)))
				seedMemory(t, filepath.Join(home, ".omc/memory/agents", id, "repo/system/persona.md"), "---\ndescription: persona\n---\n"+personalMark+"\n")
				seedMemory(t, filepath.Join(wd, ".omc/memory/reference/deploy.md"), "---\ndescription: deployment rules\n---\ndeployment rules "+projectMark+"\n")
			}
			child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestRecallSeedProcess$")
			child.Env = append(os.Environ(), "NERV_RECALL_SEED="+h, "NERV_RECALL_WD="+wd, "NERV_RECALL_STATE="+d.cfg.StateRoot, "NERV_RECALL_URL="+ep.BaseURL)
			if out, err := child.CombinedOutput(); err != nil {
				t.Fatalf("seed: %v %s", err, out)
			}
			req.RunID = "test-restarted"
			ask()
			if !recalled.Load() {
				t.Fatal("prior input missing in provider request after restart")
			}
			t.Log("prior turn reached local model after restart")
			if h == "opencode" && plugin != "" {
				t.Logf("OMC personal=%t project=%t", personal.Load(), project.Load())
				if !personal.Load() || !project.Load() {
					t.Error("missing OMC memory")
				}
			}
			block.Store(true)
			done := make(chan error, 1)
			go func() { _, err := d.Consult(ctx, req); done <- err }()
			select {
			case <-entered:
			case err := <-done:
				t.Fatalf("blocked turn: %v", err)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			if err := d.Interrupt(ctx, req.RunID); err != nil {
				t.Fatal(err)
			}
			if err := <-done; err == nil {
				t.Fatal("interrupted turn succeeded")
			}
			block.Store(false)
			ask()
			if starts.Load() != 1 {
				t.Fatalf("server started %d times", starts.Load())
			}
			d.CloseWorkers()
			runCase := func(ws, seat, prompt string) {
				t.Helper()
				r := port.ExecuteRequest{CellPath: wd, RunID: ws + "-" + seat, Zone: zone.Secure, DirectPrompt: prompt, Model: "fixture", Endpoint: &ep, ResidentSession: true}
				r.Task.Seat = seat
				r.Task.SessionID = workspace.SeatSessionID(ws, seat)
				setupPlugin(d.resolvePersistentSessionHome(zone.Secure, seat, r.Task.SessionID))
				out, err := d.Execute(ctx, r)
				if err != nil || !strings.Contains(out.Text, "PONG") {
					t.Fatalf("case %s: %q %v", ws, out.Text, err)
				}
				d.CloseWorkers()
			}
			runCase("demo", "seat", "case-next-834 Reply PONG")
			if !caseRecall.Load() {
				t.Error("new case did not receive prior turn")
			}
			runCase("other", "seat", "other-scope-384 Reply PONG")
			if !observed.Swap(false) {
				t.Error("missing cross-workspace request")
			}
			runCase("demo", "peer", "other-scope-384 Reply PONG")
			if !observed.Load() {
				t.Error("missing cross-seat request")
			}
			if leaked.Load() {
				t.Error("private context leaked to other scope")
			}

		})
	}
}

const recallMarker = "NERV-recall-7bc33c9a"
const personalMark = "OMC_PRIVATE_8281"
const projectMark = "OMC_TEAM_1372"

func seedMemory(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}
func TestRecallSeedProcess(t *testing.T) {
	t.Parallel()
	h := os.Getenv("NERV_RECALL_SEED")
	if h == "" {
		t.Skip("subprocess only")
	}
	wd := os.Getenv("NERV_RECALL_WD")
	d := NewCLIDelegate(Config{Harness: h, Zone: zone.Secure, RepoRoot: wd, StateRoot: os.Getenv("NERV_RECALL_STATE"), WorkerContext: t.Context()})
	defer d.CloseWorkers()
	ep := zone.EndpointProfile{Name: "fixture", Zone: zone.Secure, BaseURL: os.Getenv("NERV_RECALL_URL"), FallbackModel: "fixture", ApprovedForSecure: true}
	out, err := d.Consult(t.Context(), port.ConsultRequest{RunID: "seed", SeatID: "seat", SessionID: workspace.SeatSessionID("demo", "seat"), Workdir: wd, Zone: zone.Secure, Endpoint: &ep, Model: "fixture", Prompt: recallMarker + " Reply PONG"})
	if err != nil || !strings.Contains(out.Text, "PONG") {
		t.Fatalf("seed %q %v", out.Text, err)
	}
}

// Storage survival is independent of whether the harness chooses to recall a file.
func TestSessionMemorySurvivesCredentialCleanup(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ h, memory, secret string }{
		{"claude", ".claude/projects/demo/memory/MEMORY.md", ".claude/.credentials.json"},
		{"codex", ".codex/memories/MEMORY.md", ".codex/auth.json"},
		{"agy", ".gemini/antigravity-cli/brain/demo/task.md", ".gemini/antigravity-cli/antigravity-oauth-token"},
		{"opencode", ".omc/memory/agents/demo/repo/system/persona.md", ".local/share/opencode/auth.json"},
		{"magi", ".magi-cfg/plugin-data/" + routineStore, ".magi-cfg/config.toml"},
	} {
		t.Run(tc.h, func(t *testing.T) {
			cfg := Config{Harness: tc.h, Zone: zone.Secure, RepoRoot: t.TempDir(), StateRoot: t.TempDir()}
			home := func(ws, seat string) string {
				d := NewCLIDelegate(cfg)
				defer d.CloseWorkers()
				return d.resolvePersistentSessionHome(zone.Secure, seat, workspace.SeatSessionID(ws, seat))
			}
			dir := home("demo", "seat")
			seedMemory(t, filepath.Join(dir, tc.memory), `{"routine_shapes":{"local":1}}`)
			secret := filepath.Join(dir, tc.secret)
			seedMemory(t, secret, "test-only")
			scrubEphemeralSessionSecrets(dir, tc.h == "magi")
			if _, err := os.Stat(secret); !os.IsNotExist(err) {
				t.Fatalf("credential cleanup: %v", err)
			}
			data, err := os.ReadFile(filepath.Join(home("demo", "seat"), tc.memory))
			if err != nil || !bytes.Contains(data, []byte("local")) {
				t.Fatalf("missing memory: %v", err)
			}
			for _, other := range []string{home("demo", "peer"), home("other", "seat")} {
				if _, err := os.Stat(filepath.Join(other, tc.memory)); !os.IsNotExist(err) {
					t.Fatalf("memory isolation: %v", err)
				}
			}
		})
	}
}

// Keep the opt-in probe report shareable without exposing raw stderr or paths.
func openProbeCause(err error) string {
	if err == nil {
		return "unexpected_response"
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "create darwin sandbox temp"):
		return "sandbox_temp_failed"
	case strings.Contains(msg, "sandbox_apply"):
		return "sandbox_apply_failed"
	case strings.Contains(msg, "sqlite"):
		return "sqlite_init_failed"
	case strings.Contains(msg, "unexpected eof"):
		return "rpc_eof"
	default:
		return "runtime_error"
	}
}
