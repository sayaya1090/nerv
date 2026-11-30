package delegate

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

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
		out, err := d.consultResident(ctx, home, [32]byte{}, "run", "hello", nil, start)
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
