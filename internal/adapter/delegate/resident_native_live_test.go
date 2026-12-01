package delegate

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

// Real native clients, a local model fixture, and the normal OS sandbox.
func TestResidentLocalProvider(t *testing.T) {
	if os.Getenv("NERV_TEST_RESIDENT_CLI") != "1" {
		t.Skip("requires installed native clients and OS sandbox")
	}
	for _, h := range []string{"codex", "opencode", "agy", "claude", "magi"} {
		t.Run(h, func(t *testing.T) {
			var block atomic.Bool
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
			d := NewCLIDelegate(Config{Harness: h, Zone: zone.Secure, RepoRoot: wd, StateRoot: t.TempDir(), WorkerContext: ctx, WorkerChanged: func(_ zone.Zone, _, _ string, on bool) {
				if on {
					starts.Add(1)
				}
			}})
			defer d.CloseWorkers()
			ep := zone.EndpointProfile{Name: "fixture", Zone: zone.Secure, BaseURL: srv.URL + "/v1", FallbackModel: "fixture", ApprovedForSecure: true}
			req := port.ConsultRequest{RunID: "test", SeatID: "seat", SessionID: "test-session", Workdir: wd, Zone: zone.Secure, Endpoint: &ep, Model: "fixture", Prompt: "Reply PONG"}
			ask := func() {
				t.Helper()
				out, err := d.Consult(ctx, req)
				if err != nil || !strings.Contains(out.Text, "PONG") {
					t.Fatalf("turn returned %q, %v", out.Text, err)
				}
			}
			ask()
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
		})
	}
}
