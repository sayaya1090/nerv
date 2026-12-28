package app

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/delegate"
	"github.com/sayaya1090/nerv/internal/adapter/store/jsonl"
	"github.com/sayaya1090/nerv/internal/core/archetype"
	"github.com/sayaya1090/nerv/internal/core/workspace"
	"github.com/sayaya1090/nerv/internal/core/zone"
)

func memoryService(t *testing.T, root string) *Service {
	t.Helper()
	store, err := jsonl.New(root)
	if err != nil {
		t.Fatal(err)
	}
	s := NewService(store, nil)
	s.WithWorkspaces(map[string]workspace.Workspace{"one": {ID: "one", Seats: []string{"qa", "dev", "shared"}}, "two": {ID: "two", Seats: []string{"shared"}}})
	return s
}

func TestSeatMemoryScopes(t *testing.T) {
	for _, h := range []string{"codex", "agy"} {
		t.Run(h, func(t *testing.T) {
			root := t.TempDir()
			st := archetype.Seat{SeatID: "qa", Zone: zone.Secure, Delegate: h, Instructions: "Keep read-only."}
			s := memoryService(t, root)
			change := func(op, status string) {
				t.Helper()
				if err := s.ChangeSeatMemory(st, "one", op); err != nil {
					t.Fatal(err)
				}
				if got := s.SeatMemory(st, "one"); got.Status != status {
					t.Fatal(got)
				}
			}
			change("enable", "empty")
			if s.ChangeSeatMemory(st, "one", "arbitrary prompt") == nil {
				t.Fatal("untrusted preference")
			}
			if h == "codex" {
				change("native_on", "empty")
			} else if s.ChangeSeatMemory(st, "one", "native_on") == nil {
				t.Fatal("unsupported")
			}
			change("marker", "configured")
			stage := func(seat archetype.Seat, ws, id string, want bool) {
				t.Helper()
				if prompt, _ := s.scopedInstructions(seat, id, ws, true); prompt != "" {
					t.Fatal("preference in prompt")
				}
				home := s.resolveSeatSessionHome(seat, id)
				path, _ := sessionHomeInstructionsPath(home, h)
				b, err := os.ReadFile(path)
				if err != nil || strings.Contains(string(b), "ORCHID-482") != want || !strings.Contains(string(b), "Keep read-only.") {
					t.Fatalf("%s %s %s: %q %v", ws, seat.SeatID, id, b, err)
				}
				if _, err := os.Stat(filepath.Join(home, ".nerv-session-binding.json")); !os.IsNotExist(err) {
					t.Fatal("resumed")
				}
			}
			bad := s.resolveSeatSessionHome(st, "blocked")
			if err := os.MkdirAll(filepath.Dir(bad), 0700); err != nil {
				t.Fatal(err)
			}
			outside := t.TempDir()
			if err := os.Symlink(outside, bad); err != nil {
				t.Fatal(err)
			}
			prompt, _ := s.scopedInstructions(st, "blocked", "one", true)
			if strings.Contains(prompt, "ORCHID") || s.SeatMemory(st, "one").Status != "stage_failed" {
				t.Fatal("unsafe stage fallback")
			}
			if entries, e := os.ReadDir(outside); e != nil || len(entries) > 0 {
				t.Fatal("wrote outside home", e)
			}
			stage(st, "one", "old", true)
			if h == "codex" {
				grant := memoryGrant(s.stateRoot, s.resolveSeatSessionHome(st, "old"))
				b, e := os.ReadFile(grant)
				if e != nil || string(b) != filepath.Base(s.memoryFile(st, "one")) {
					t.Fatal("missing launch authorization", e)
				}
				probe := s.memoryFile(st, "one") + ".probe"
				if err := os.WriteFile(probe, []byte(`{"runtime":"enabled","summary":"absent","checked_at":"2026-12-28T03:15:00Z"}`), 0600); err != nil {
					t.Fatal(err)
				}
				if m := s.SeatMemory(st, "one"); m.Runtime != "enabled" || m.Summary != "absent" || m.CheckedAt == "" {
					t.Fatal(m)
				}
				if m := s.SeatMemory(st, "two"); m.Summary != "" || m.CheckedAt != "" {
					t.Fatal("probe leaked")
				}
			}
			if s.SeatMemory(st, "one").Status != "configured" {
				t.Fatal("stale staging error")
			}
			s = memoryService(t, root)
			stage(st, "one", "new", true)
			other := st
			other.SeatID = "dev"
			stage(other, "one", "dev", false)
			other.SeatID = "shared"
			stage(other, "one", "shared", false)
			if s.ChangeSeatMemory(other, "one", "enable") == nil {
				t.Fatal("shared")
			}
			stage(st, "two", "wrong", false)
			other = st
			other.Zone = zone.Open
			stage(other, "one", "open", false)
			change("disable", "disabled")
			if m := s.SeatMemory(st, "one"); m.Runtime != "" || m.Summary != "" || m.CheckedAt != "" {
				t.Fatal("stale status", m)
			}
			if _, e := os.Stat(memoryGrant(s.stateRoot, s.resolveSeatSessionHome(st, "old"))); !os.IsNotExist(e) {
				t.Fatal("stale grant")
			}
			path, _ := sessionHomeInstructionsPath(s.resolveSeatSessionHome(st, "old"), h)
			if b, e := os.ReadFile(path); e != nil || strings.Contains(string(b), "ORCHID") {
				t.Fatal("stale staged rule")
			}
			stage(st, "one", "off", false)
			change("enable", "configured")
			change("delete", "disabled")
			stage(st, "one", "deleted", false)
			if s.SeatMemory(st, "one").Preference != "" {
				t.Fatal("stale preference")
			}
		})
	}
}

// Optional real CLI transport test. The loopback model only emits a marker if
// the new process supplied it. No host login, resume ID, tools or remote model.
func TestSeatMemoryLocalCLI(t *testing.T) {
	if os.Getenv("NERV_TEST_MEMORY_CLI") != "1" {
		t.Skip("requires installed codex and agy")
	}
	for _, h := range []string{"codex", "agy"} {
		for _, mode := range []string{"consult", "execute", "qa"} {
			t.Run(h+"/"+mode, func(t *testing.T) {
				root, wd := t.TempDir(), t.TempDir()
				if mode != "execute" {
					if err := os.Chmod(wd, 0555); err != nil {
						t.Fatal(err)
					}
					defer os.Chmod(wd, 0700)
				}
				st := archetype.Seat{SeatID: "dev", Zone: zone.Secure, Delegate: h}
				if mode == "qa" {
					st.SeatID = "qa"
				}
				var seen, summarySeen atomic.Bool
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if strings.HasSuffix(r.URL.Path, "/models") {
						fmt.Fprint(w, `{"object":"list","data":[{"id":"fixture","object":"model"}]}`)
						return
					}
					b, _ := io.ReadAll(io.LimitReader(r.Body, 2<<20))
					if !bytes.Contains(b, []byte("recall-probe")) {
						http.NotFound(w, r)
						return
					}
					if strings.Contains(string(b), "fresh-question") && bytes.Contains(b, []byte("seed-private")) {
						t.Error("old conversation replayed")
					}
					ok := bytes.Contains(b, []byte("ORCHID-482"))
					if bytes.Contains(b, []byte("NATIVE-SUMMARY-781")) {
						summarySeen.Store(true)
					}
					seen.Store(ok)
					answer := "unknown"
					if ok {
						answer = "ORCHID-482"
					}
					w.Header().Set("Content-Type", "text/event-stream")
					if strings.HasSuffix(r.URL.Path, "/responses") {
						fmt.Fprintf(w, "data: %s\n\n", `{"type":"response.created","response":{"id":"resp_a","object":"response","status":"in_progress","output":[]}}`)
						fmt.Fprintf(w, "data: %s\n\n", `{"type":"response.output_item.done","output_index":0,"item":{"type":"message","id":"msg_1","role":"assistant","status":"completed","content":[{"type":"output_text","text":"`+answer+`","annotations":[]}]}}`)
						fmt.Fprintf(w, "data: %s\n\n", `{"type":"response.completed","response":{"id":"resp_a","object":"response","status":"completed","output":[],"usage":{"input_tokens":10,"output_tokens":1,"total_tokens":11}}}`)
					} else {
						fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", `{"id":"chat_local","object":"chat.completion.chunk","created":1,"model":"fixture","choices":[{"index":0,"delta":{"role":"assistant","content":"`+answer+`"},"finish_reason":null}]}`)
					}
				}))
				defer server.Close()
				s := memoryService(t, root)
				for _, op := range []string{"enable", "marker"} {
					if err := s.ChangeSeatMemory(st, "one", op); err != nil {
						t.Fatal(err)
					}
				}
				if h == "codex" {
					if err := s.ChangeSeatMemory(st, "one", "native_on"); err != nil {
						t.Fatal(err)
					}
				}
				for _, id := range []string{"first", "fresh", "disabled", "deleted"} {
					s = memoryService(t, root)
					if id == "disabled" {
						if err := s.ChangeSeatMemory(st, "one", "disable"); err != nil {
							t.Fatal(err)
						}
					}
					if id == "deleted" {
						if err := s.ChangeSeatMemory(st, "one", "enable"); err != nil {
							t.Fatal(err)
						}
						if err := s.ChangeSeatMemory(st, "one", "delete"); err != nil {
							t.Fatal(err)
						}
					}
					want := id == "first" || id == "fresh"
					prompt, _ := s.scopedInstructions(st, id, "one", true)
					if prompt != "" {
						t.Fatal("unexpected prompt")
					}
					home := s.resolveSeatSessionHome(st, id)
					if err := os.MkdirAll(home, 0700); err != nil {
						t.Fatal(err)
					}
					q := "recall-probe What is the memory test marker?"
					if id == "first" {
						q += " seed-private"
					} else {
						q += " fresh-question"
					}
					env := []string{"HOME=" + home, "PATH=" + os.Getenv("PATH"), "TMPDIR=" + t.TempDir(), "LANG=en_US.UTF-8"}
					args, argErr := delegate.BuildConsultArgsWithModel(h, wd, "", "fixture")
					if mode == "execute" {
						args, argErr = delegate.BuildExecuteArgsWithModel(h, wd, 1, 1, "fixture")
					}
					if argErr != nil {
						t.Fatal(argErr)
					}
					if h == "codex" {
						args = slices.DeleteFunc(args, func(a string) bool { return a == "--ephemeral" })
						args = append([]string{"-c", `model_provider="fixture"`, "-c", `model_providers.fixture={name="fixture",base_url="` + server.URL + `/v1",wire_api="responses"}`}, args...)
						args = append(args, "--skip-git-repo-check", q)
						_, grantErr := os.Stat(memoryGrant(s.stateRoot, home))
						if (grantErr == nil) != want {
							t.Fatal("unexpected native launch grant", id, grantErr)
						}
						if grantErr == nil {
							args = append([]string{"--enable", "memories"}, args...)
						} else {
							args = append([]string{"-c", "features.memories=false"}, args...)
						}
						// Seed a separate synthetic summary, never the previous
						// session's DB or prompt. Verify the native reader independently.
						if id == "first" || id == "disabled" {
							dir := filepath.Join(home, ".codex", "memories")
							if err := os.MkdirAll(dir, 0700); err != nil {
								t.Fatal(err)
							}
							if err := os.WriteFile(filepath.Join(dir, "memory_summary.md"), []byte("NATIVE-SUMMARY-781"), 0600); err != nil {
								t.Fatal(err)
							}
						}
						if err := os.MkdirAll(filepath.Join(home, ".codex"), 0700); err != nil {
							t.Fatal(err)
						}
						env = append(env, "CODEX_HOME="+filepath.Join(home, ".codex"))
					} else {
						args, _, _ = delegate.PrepareAgyRuntime(home, zone.Secure, false, q, args)
						args = append([]string{"--no-server"}, args...)
						env = append(env, "AGY_LLM_GATEWAY_URL="+server.URL+"/v1", "AGY_LLM_GATEWAY_API_KEY=fixture", "AGY_LLM_GATEWAY_WIRE_PROTOCOL=openai")
					}
					ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
					cmd := exec.CommandContext(ctx, h, args...)
					cmd.Dir = wd
					cmd.Env = env
					seen.Store(false)
					summarySeen.Store(false)
					out, err := cmd.CombinedOutput()
					if entries, e := os.ReadDir(wd); e != nil || len(entries) != 0 {
						t.Errorf("unexpected workdir changes: %v", e)
					}
					if h == "codex" {
						t.Logf("%s native fixture summary supplied=%t", id, summarySeen.Load())
						if summarySeen.Load() != (id == "first") {
							t.Fatalf("%s: unexpected native summary delivery", id)
						}
					}
					if h == "codex" && want {
						if _, e := exec.LookPath("sqlite3"); e == nil {
							for _, pattern := range []string{"state_*.sqlite", "memories*.sqlite"} {
								dbs, _ := filepath.Glob(filepath.Join(home, ".codex", pattern))
								if len(dbs) == 0 {
									t.Logf("%s %s: no database observed", id, pattern)
								}
								for _, db := range dbs {
									query := "SELECT memory_mode,count(*) FROM threads GROUP BY memory_mode;"
									if pattern == "memories*.sqlite" {
										query = "SELECT count(*) FROM stage1_outputs; SELECT count(*) FROM jobs;"
									}
									counts, e := exec.Command("sqlite3", "-readonly", db, query).Output()
									if e != nil {
										t.Errorf("cannot verify %s: %v", pattern, e)
									}
									if pattern == "state_*.sqlite" && strings.TrimSpace(string(counts)) != "enabled|1" {
										t.Error("native memory mode not enabled")
									}
									t.Logf("%s %s immediate counts %q", id, filepath.Base(db), counts)
								}
							}
						}
					}
					cancel()
					if err != nil || seen.Load() != want || !bytes.Contains(out, []byte(map[bool]string{true: "ORCHID-482", false: "unknown"}[want])) {
						t.Fatalf("%s err=%v request marker=%v response marker=%v", id, err, seen.Load(), bytes.Contains(out, []byte("ORCHID-482")))
					}
				}
			})
		}
	}
}
