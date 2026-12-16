package delegate

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestStreamTapPublishesCodexTodo(t *testing.T) {
	t.Parallel()
	var display strings.Builder
	var raw bytes.Buffer
	tap := newStreamTapWriter(&raw, []string{"private-value"}, func(s string) { display.WriteString(s) })
	_, err := tap.Write([]byte(`{"type":"item.updated","item":{"type":"todo_list","items":[{"text":"Investigate","completed":true},{"text":"Check private-value","completed":false}]}}` + "\n"))
	if err != nil || !strings.Contains(display.String(), `"completed":true,"text":"Investigate"`) || strings.Contains(display.String(), "private-value") {
		t.Fatalf("unexpected Todo display %q, err=%v", display.String(), err)
	}
}

func TestResidentConsultReusesChildAndReapsOnClose(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	d := NewCLIDelegate(Config{Harness: "claude", WorkerContext: ctx})
	defer d.CloseWorkers()
	home := t.TempDir()
	start := func(w *consultWorker) error {
		cmd := exec.Command("sh", "-c", `n=0
while IFS= read -r turn; do
 n=$((n+1))
 printf '{"type":"result","result":"authentication required example %s/%s","usage":{"input_tokens":2,"cache_read_input_tokens":3}}\n' "$$" "$n"
done`)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		return d.serveResident(w, cmd, "", home, nil)
	}
	var pid string
	for _, n := range []string{"1", "2"} {
		out, err := d.consultResident(ctx, home, [32]byte{}, residentTurn{id: "run", prompt: "hello"}, true, start)
		if err != nil {
			t.Fatal(err)
		}
		child, turn, ok := strings.Cut(out.Text, "/")
		if !ok || turn != n || (pid != "" && pid != child) {
			t.Fatalf("unexpected child response %q", out.Text)
		}
		if out.CacheUsage == nil || out.CacheUsage.InputTokens != 5 || out.CacheUsage.ReadTokens != 3 {
			t.Fatalf("usage = %+v", out.CacheUsage)
		}
		pid = child
	}
	d.CloseWorkers()
	if len(d.workers) != 0 {
		t.Fatal("worker still registered after shutdown")
	}
}

func TestAgyUsageStartsAtTurnOffset(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "transcript.jsonl")
	old := "{\"step_index\":1,\"input_tokens\":1000,\"cache_read_tokens\":0}\n"
	step := "{\"step_index\":2,\"input_tokens\":20,\"cache_read_tokens\":80}\n"
	if err := os.WriteFile(path, []byte(old+step+step), 0600); err != nil {
		t.Fatal(err)
	}
	usage := agyTranscriptUsage(path, int64(len(old)))
	if usage == nil || usage.InputTokens != 100 || usage.ReadTokens != 80 || usage.LastInputTokens != 100 {
		t.Fatalf("usage = %+v", usage)
	}
}

func TestResidentClaudeLiveUsageTracksLastInputAndOutput(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	d := NewCLIDelegate(Config{Harness: "claude", WorkerContext: ctx})
	defer d.CloseWorkers()
	home := t.TempDir()
	start := func(w *consultWorker) error {
		cmd := exec.Command("sh", "-c", `while IFS= read -r turn; do
 printf '{"type":"assistant","message":{"id":"m1","usage":{"input_tokens":500,"cache_creation_input_tokens":1500,"cache_read_input_tokens":10000,"output_tokens":120}}}\n'
 printf '{"type":"assistant","message":{"id":"m2","usage":{"input_tokens":400,"cache_creation_input_tokens":600,"cache_read_input_tokens":14000,"output_tokens":230}}}\n'
 printf '{"type":"result","result":"ok","usage":{"input_tokens":900,"cache_creation_input_tokens":2100,"cache_read_input_tokens":24000,"output_tokens":350}}\n'
done`)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		return d.serveResident(w, cmd, "", home, nil)
	}
	var live []*port.CacheUsage
	turnCtx := port.WithLiveUsage(ctx, func(_ int, cu *port.CacheUsage) {
		if cu != nil {
			cp := *cu
			live = append(live, &cp)
		}
	})
	out, err := d.consultResident(turnCtx, home, [32]byte{}, residentTurn{id: "run-live", prompt: "hello"}, false, start)
	if err != nil {
		t.Fatal(err)
	}
	if len(live) < 2 {
		t.Fatalf("expected >=2 live usage reports, got %d", len(live))
	}
	// Step 1: 500+1500+10000 = 12000
	if live[0].LastInputTokens != 12000 || live[0].OutputTokens != 120 {
		t.Fatalf("step 1 live usage = %+v", live[0])
	}
	// Step 2: cumulative input 27000, last step context 15000, cumulative output 350
	if live[1].InputTokens != 27000 || live[1].LastInputTokens != 15000 || live[1].OutputTokens != 350 {
		t.Fatalf("step 2 live usage = %+v", live[1])
	}
	// Final output: cumulative input 27000, last step context preserved at 15000 (not 27000), output 350
	if out.CacheUsage == nil || out.CacheUsage.LastInputTokens != 15000 || out.CacheUsage.OutputTokens != 350 || out.CacheUsage.InputTokens != 27000 {
		t.Fatalf("final output CacheUsage = %+v", out.CacheUsage)
	}
}

func TestACPStreamsToolAndText(t *testing.T) {
	t.Parallel()
	frames := make(chan rpcMessage, 3)
	frames <- rpcMessage{Method: "session/update", Params: json.RawMessage(`{"sessionId":"s","update":{"sessionUpdate":"tool_call","title":"go test ./..."}}`)}
	frames <- rpcMessage{Method: "session/update", Params: json.RawMessage(`{"sessionId":"s","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"완료했습니다."}}}`)}
	frames <- rpcMessage{ID: json.RawMessage("1"), Result: json.RawMessage(`{"stopReason":"end_turn"}`)}
	var input, display bytes.Buffer
	r := nativeRPC{input: json.NewEncoder(&input), frames: frames}
	out, err := r.turn(t.Context(), t.Context(), "agy", "s", nil, residentTurn{prompt: "hello", output: func(s string) { display.WriteString(s) }}, nil)
	if err != nil || out.Text != "완료했습니다." || !strings.Contains(display.String(), "go test ./...") {
		t.Fatalf("turn=%+v err=%v display=%s", out, err, display.String())
	}
}

func TestMagiOSSandboxedConsultAllowsReadCommandsWhileDenyingWriteTools(t *testing.T) {
	t.Parallel()
	sbHome := t.TempDir()
	baseArgv, err := BuildConsultArgsWithModel("magi", "/repo", "", "")
	if err != nil {
		t.Fatal(err)
	}
	adjArgv, _, _, err := PrepareMagiRuntimeWithOptions(sbHome, "", Config{}.Endpoint, true, false, "", "", baseArgv, nil)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(adjArgv, " ")
	if !strings.Contains(joined, "-profile yolo") || !strings.Contains(joined, "-permission allow") {
		t.Fatalf("expected OS-sandboxed magi consult to allow read/bash commands (-profile yolo -permission allow), got %v", adjArgv)
	}
	cfgRaw, err := os.ReadFile(filepath.Join(sbHome, ".magi-cfg", "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(cfgRaw), `deny = ["Write(*)", "Edit(*)", "MultiEdit(*)", "CodingTask(*)"]`) {
		t.Fatalf("expected config.toml to deny write/edit tools while allowing read/bash inspection, got:\n%s", string(cfgRaw))
	}
}

func TestDetectHarnessUserInputRequestAllFiveHarnesses(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		raw  string
		want bool
	}{
		{
			name: "magi question.requested event",
			raw:  `{"type":"question.requested","data":{"callId":"c1","question":"Which branch?"}}` + "\n",
			want: true,
		},
		{
			name: "claude AskUserQuestion tool_use",
			raw:  `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"AskUserQuestion","input":{"question":"Confirm?"}}]}}` + "\n",
			want: true,
		},
		{
			name: "agy ask_question function_call",
			raw:  `{"event":"assistant","message":{"content":[{"type":"function_call","name":"ask_question"}]}}` + "\n",
			want: true,
		},
		{
			name: "codex request_user_input item",
			raw:  `{"type":"item.completed","item":{"type":"tool_call","name":"request_user_input"}}` + "\n",
			want: true,
		},
		{
			name: "opencode question tool part",
			raw:  `{"type":"tool_use","part":{"tool":"question","state":{"status":"completed"}}}` + "\n",
			want: true,
		},
		{
			name: "normal read/edit/bash tools do not trigger user input",
			raw:  `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Read"},{"type":"tool_use","name":"Edit"}]}}` + "\n" + `{"type":"tool.started","data":{"tool":"bash"}}` + "\n",
			want: false,
		},
		{
			name: "plain text completion does not trigger",
			raw:  "커밋 검토 완료했습니다.\n",
			want: false,
		},
	}
	for _, tc := range cases {
		if got := DetectHarnessUserInputRequest(tc.raw); got != tc.want {
			t.Errorf("%s: DetectHarnessUserInputRequest() = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestSupportsResidentExecutionIncludesCodexAndOpenCode(t *testing.T) {
	t.Parallel()
	stateRoot := t.TempDir()
	for _, harness := range []string{"codex", "opencode"} {
		d := NewCLIDelegate(Config{Harness: harness, StateRoot: stateRoot})
		if !d.SupportsResidentExecution() {
			t.Errorf("expected %s to support shared session cell execution when StateRoot is set", harness)
		}
	}
	dNoState := NewCLIDelegate(Config{Harness: "codex"})
	if dNoState.SupportsResidentExecution() {
		t.Errorf("expected codex without StateRoot to return false")
	}
}

func TestMagiQuestionAnswersOriginalCall(t *testing.T) {
	t.Parallel()
	dir, err := makeMagiRuntimeDir()
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "daemon-session-"+strings.Repeat("a", 64)+"-12345678.sock")
	if len(socket) > 100 {
		t.Fatal("socket exceeds Magi limit")
	}
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	calls := make(chan map[string]string, 2)
	go func() {
		for range 2 {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			var payload map[string]string
			if err := json.NewDecoder(conn).Decode(&payload); err == nil {
				calls <- payload
				_ = json.NewEncoder(conn).Encode(map[string]bool{"ok": true})
			}
			conn.Close()
		}
	}()
	frames := strings.NewReader(`{"ok":true,"event":{"seq":1,"type":"prompt.submitted","sessionId":"agent"}}
{"ok":true,"event":{"seq":2,"type":"question.requested","sessionId":"agent","data":{"callId":"c#1","question":"범위","options":["부분","전체"]}}}
{"ok":true,"event":{"seq":3,"type":"question.answered","sessionId":"agent","data":{"callId":"c#1"}}}
{"ok":true,"event":{"seq":4,"type":"turn.finished","sessionId":"agent"}}
`)
	m := magiConversation{socket: socket, id: "agent", events: bufio.NewScanner(frames)}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	withdrawn := 0
	var qText string
	_, _, needs, handledLive, err := m.turn(ctx, "작업", true, func(string) {}, func(id, question string, options []string, reply func(context.Context, string) error) (func(), error) {
		if id != "c#1" || question != "범위" || len(options) != 2 {
			t.Fatalf("question %q %q %v", id, question, options)
		}
		return func() { withdrawn++ }, reply(ctx, options[1])
	}, &qText, nil)
	if err != nil || needs || !handledLive || withdrawn != 1 {
		t.Fatalf("turn: %v, awaiting: %v, handledLive: %v, withdrawn: %d", err, needs, handledLive, withdrawn)
	}
	if first := <-calls; first["method"] != "submit" {
		t.Fatal(first)
	}
	if answer := <-calls; answer["answer"] != "전체" || answer["callId"] != "c#1" || answer["session"] != "agent" || answer["method"] != "answer" {
		t.Fatal(answer)
	}
}

func TestOpenMagiConversationFallsBackOnWorkspaceMismatch(t *testing.T) {
	t.Parallel()
	dir, err := makeMagiRuntimeDir()
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "daemon-test.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if err := os.WriteFile(socket+".session", []byte(`{"session":"s_fresh_cell"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var transcriptSession string
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			var payload map[string]string
			if err := json.NewDecoder(conn).Decode(&payload); err != nil {
				conn.Close()
				return
			}
			switch payload["method"] {
			case "resume":
				_ = json.NewEncoder(conn).Encode(map[string]any{
					"ok":    false,
					"error": payload["session"] + " is not a conversation of this workspace",
				})
				conn.Close()
			case "transcript":
				transcriptSession = payload["session"]
				_ = json.NewEncoder(conn).Encode(map[string]any{"ok": true, "live": true})
				// Keep connection open until test closes it.
			default:
				conn.Close()
			}
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	m, err := openMagiConversation(ctx, dir, "s_consult_other_workspace", make(chan struct{}))
	if err != nil {
		t.Fatalf("openMagiConversation unexpected error: %v", err)
	}
	defer m.close()
	if m.id != "s_fresh_cell" || !m.detachedWorkspace || transcriptSession != "s_fresh_cell" {
		t.Fatalf("got id=%q detached=%v transcript=%q, want s_fresh_cell / true / s_fresh_cell", m.id, m.detachedWorkspace, transcriptSession)
	}
}

func TestJudgeQueueCancellationAndRetirement(t *testing.T) {
	t.Parallel()
	runner := NewAntigravityJudgeRunner(zone.EndpointProfile{}, "", ProxySandboxPolicy{})
	runner.gate <- struct{}{}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if _, err := runner.Complete(ctx, "", ""); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("queued judgment: %v", err)
	}
	<-runner.gate
	runner.Close()
	if _, err := runner.Complete(context.Background(), "", ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("retired runner accepted work: %v", err)
	}
}

func TestRetiringJudgeReapsUnresponsiveWorker(t *testing.T) {
	t.Parallel()
	runner := NewAntigravityJudgeRunner(zone.EndpointProfile{}, "", ProxySandboxPolicy{})
	cmd := exec.Command("sh", "-c", `read -r turn; touch "$1"; exec sleep 30`, "sh", filepath.Join(t.TempDir(), "received"))
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var err error
	runner.stdin, err = cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	runner.cmd = cmd
	runner.startedAt = time.Now()
	runner.scanner = bufio.NewScanner(stdout)
	t.Cleanup(runner.Close)
	done := make(chan error, 1)
	go func() { _, err := runner.Complete(context.Background(), "", ""); done <- err }()
	for {
		if _, err := os.Stat(cmd.Args[4]); err == nil {
			break
		}
		if time.Since(runner.startedAt) > 2*time.Second {
			t.Fatal("worker did not receive turn")
		}
		time.Sleep(5 * time.Millisecond)
	}
	runner.Close()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("in-flight judgment: %v", err)
	}
	if cmd.ProcessState == nil {
		t.Fatal("worker was not reaped")
	}
}

func TestResidentClaudeReturnsUsageWithQuotaError(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	d := NewCLIDelegate(Config{Harness: "claude", WorkerContext: ctx})
	defer d.CloseWorkers()
	home := t.TempDir()
	out, err := d.consultResident(ctx, home, [32]byte{}, residentTurn{id: "quota", prompt: "review"}, false, func(w *consultWorker) error {
		cmd := exec.Command("sh", "-c", `read -r turn
printf '%s\n' '{"type":"assistant","message":{"id":"m","usage":{"input_tokens":20,"cache_read_input_tokens":80,"output_tokens":4}}}' '{"type":"result","is_error":true,"result":"5-hour limit","usage":{}}'
`)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		return d.serveResident(w, cmd, "", home, nil)
	})
	if err == nil || !strings.Contains(err.Error(), "5-hour limit") || out.TokensUsed != 104 || out.CacheUsage == nil || out.CacheUsage.ReadTokens != 80 {
		t.Fatalf("out=%+v err=%v", out, err)
	}
}

func TestIsAntigravityAuthFailure(t *testing.T) {
	t.Parallel()
	for _, msg := range []string{
		"oauth2: token expired and refresh token is not set",
		"Print mode: not logged in and no controlling terminal",
		"session/load: Authentication required",
	} {
		if !isAntigravityAuthFailure(errors.New(msg)) {
			t.Fatalf("expected auth failure detection for err %q", msg)
		}

	}
	if isAntigravityAuthFailure(nil) || isAntigravityAuthFailure(errors.New("5-hour limit")) {
		t.Fatal("unrelated error must not be treated as antigravity auth failure")
	}
}
