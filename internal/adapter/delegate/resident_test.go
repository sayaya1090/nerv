package delegate

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/sayaya1090/nerv/internal/core/zone"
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
	var display strings.Builder
	var raw bytes.Buffer
	tap := newStreamTapWriter(&raw, []string{"private-value"}, func(s string) { display.WriteString(s) })
	_, err := tap.Write([]byte(`{"type":"item.updated","item":{"type":"todo_list","items":[{"text":"Investigate","completed":true},{"text":"Check private-value","completed":false}]}}` + "\n"))
	if err != nil || !strings.Contains(display.String(), "- [x] Investigate\n- [ ] Check ") || strings.Contains(display.String(), "private-value") {
		t.Fatalf("unexpected Todo display %q, err=%v", display.String(), err)
	}
}

func TestResidentConsultReusesChildAndReapsOnClose(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	d := NewCLIDelegate(Config{Harness: "claude", WorkerContext: ctx})
	defer d.CloseWorkers()
	home := t.TempDir()
	start := func(w *consultWorker) error {
		cmd := exec.Command("sh", "-c", `n=0
while IFS= read -r turn; do
 n=$((n+1))
 printf '{"type":"result","result":"%s/%s","usage":{"input_tokens":2,"cache_read_input_tokens":3}}\n' "$$" "$n"
done`)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		return d.serveResident(w, cmd, "", home, nil)
	}
	var pid string
	for _, n := range []string{"1", "2"} {
		out, err := d.consultResident(ctx, home, [32]byte{}, "run", "hello", nil, nil, start)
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
	path := filepath.Join(t.TempDir(), "transcript.jsonl")
	old := "{\"step_index\":1,\"input_tokens\":1000,\"cache_read_tokens\":0}\n"
	step := "{\"step_index\":2,\"input_tokens\":20,\"cache_read_tokens\":80}\n"
	if err := os.WriteFile(path, []byte(old+step+step), 0600); err != nil {
		t.Fatal(err)
	}
	usage := agyTranscriptUsage(path, int64(len(old)))
	if usage == nil || usage.InputTokens != 100 || usage.ReadTokens != 80 {
		t.Fatalf("usage = %+v", usage)
	}
}

func TestStreamTurnEmitsAgyStepUpdates(t *testing.T) {
	wire := strings.Join([]string{
		`{"event":"init","conversation_id":"conv-1"}`,
		`{"event":"step_update","step_update":{"step_index":0,"state":"DONE","step_type":"user_input"}}`,
		`{"event":"step_update","step_update":{"step_index":1,"state":"ACTIVE","step_type":"run_command","summary":"go test ./..."}}`,
		`{"event":"step_update","step_update":{"step_index":2,"state":"ACTIVE","step_type":"agent_response","text_delta":"완료했습니다."}}`,
		`{"event":"result","result":{"conversation_id":"conv-1","status":"SUCCESS","response":"완료했습니다."}}`,
	}, "\n") + "\n"
	var stdin bytes.Buffer
	sc := bufio.NewScanner(strings.NewReader(wire))
	var chunks []string
	var qText string
	raw, sid, needsInput, err := streamTurn("agy", &stdin, sc, "hello", func(s string) {
		chunks = append(chunks, s)
	}, true, &qText)
	if err != nil {
		t.Fatalf("streamTurn failed: %v", err)
	}
	if sid != "conv-1" || needsInput || !strings.Contains(raw, "완료했습니다.") {
		t.Fatalf("unexpected result: sid=%q needsInput=%v raw=%q", sid, needsInput, raw)
	}
	joined := strings.Join(chunks, "")
	if !strings.Contains(joined, "[run_command] go test ./...") || !strings.Contains(joined, "완료했습니다.") {
		t.Fatalf("expected live step_update emissions for agy, got %q", joined)
	}
}

func TestMagiOSSandboxedConsultAllowsReadCommandsWhileDenyingWriteTools(t *testing.T) {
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
	_, _, needs, err := m.turn(ctx, "작업", true, func(string) {}, func(id, question string, options []string, reply func(context.Context, string) error) (func(), error) {
		if id != "c#1" || question != "범위" || len(options) != 2 {
			t.Fatalf("question %q %q %v", id, question, options)
		}
		return func() { withdrawn++ }, reply(ctx, options[1])
	})
	if err != nil || needs || withdrawn != 1 {
		t.Fatalf("turn: %v, awaiting: %v, withdrawn: %d", err, needs, withdrawn)
	}
	if first := <-calls; first["method"] != "submit" {
		t.Fatal(first)
	}
	if answer := <-calls; answer["answer"] != "전체" || answer["callId"] != "c#1" || answer["session"] != "agent" || answer["method"] != "answer" {
		t.Fatal(answer)
	}
}

func TestJudgeQueueCancellationAndRetirement(t *testing.T) {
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
